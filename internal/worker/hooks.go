package worker

import (
	"cmp"
	"context"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/dualface/kander/v2/internal/hooks"
	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/version"
)

const (
	defaultHookEventWait       = 30 * time.Second
	defaultHookShutdownTimeout = 5 * time.Second
	defaultPerProjectPollPause = time.Second
	hookEventMinBackoff        = 2 * time.Second
	hookEventMaxBackoff        = 60 * time.Second
	hookPendingPollPause       = 100 * time.Millisecond
	staleProjectRetryInterval  = 30 * time.Second
)

type hookServerEntry struct {
	rawURL   string
	projects []remote.ProjectRegistration
}

type hookServerLoop struct {
	cancel      context.CancelFunc
	done        chan struct{}
	projectsSig string
}

type hookAgent struct {
	o          Options
	log        *slog.Logger
	reg        *hooks.Registry
	store      *hooks.Store
	dispatcher *hooks.Dispatcher

	mu      sync.Mutex
	servers map[string]hookServerEntry
	loops   map[string]*hookServerLoop
	loopWG  sync.WaitGroup
	wg      sync.WaitGroup
}

func (w *loop) startHooks(ctx context.Context) {
	if w.hooksStop != nil {
		return
	}
	o := w.o
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Version == nil {
		o.Version = version.String
	}
	if o.HostRescan <= 0 {
		o.HostRescan = defaultHostRescan
	}
	if o.HookEventWait <= 0 {
		o.HookEventWait = defaultHookEventWait
	}
	if o.HookRetryInterval <= 0 {
		o.HookRetryInterval = staleProjectRetryInterval
	}
	hooksDir := strings.TrimSpace(o.HooksDir)
	if hooksDir == "" {
		resolved, err := hooks.UserHooksDir()
		if err != nil {
			o.Logger.Warn("workstation hooks directory could not be resolved; hooks disabled", "error", err)
			return
		}
		hooksDir = resolved
	}
	reg := hooks.NewRegistry("", hooksDir, hooks.LoadOptions{
		Role:           hooks.HostRoleWorker,
		AllowExecHooks: true,
	})
	h := &hookAgent{
		o:       o,
		log:     o.Logger.With("component", "hooks"),
		reg:     reg,
		servers: map[string]hookServerEntry{},
		loops:   map[string]*hookServerLoop{},
	}
	for _, rep := range reg.Load() {
		if rep.Err != nil {
			h.log.Warn("workstation hook definition load error", "hook", rep.Name, "path", rep.Path, "error", rep.Err)
		}
	}
	w.hooks = h
	hookCtx, cancel := context.WithCancel(ctx)
	h.wg.Add(1)
	go h.supervise(hookCtx)
	w.hooksStop = func() {
		cancel()
		h.wg.Wait()
	}
}

func (h *hookAgent) ensureDispatcher(ctx context.Context) bool {
	if h.dispatcher != nil {
		return true
	}
	store, err := hooks.OpenStore(filepath.Join(h.o.Home, hooks.DispatchDBName), h.o.Now)
	if err != nil {
		h.log.Error("workstation hook dispatch store could not be opened; hooks disabled", "error", err)
		return false
	}
	execDriver := hooks.NewExecDriver(hooks.ExecDriverOptions{
		BaseEnv: process.Environ,
		Now:     h.o.Now,
	})
	disp, err := hooks.NewDispatcher(hooks.DispatcherOptions{
		Store:                store,
		Registry:             h.reg,
		Exec:                 execDriver,
		RescanInterval:       h.o.HostRescan,
		ProjectRoot:          h.resolveProjectRoot,
		ServerURL:            h.resolveServerURL,
		Logger:               h.log,
		Now:                  h.o.Now,
		CloseStoreOnShutdown: false,
	})
	if err != nil {
		_ = store.Close()
		h.log.Error("workstation hook dispatcher could not be created; hooks disabled", "error", err)
		return false
	}
	if err := disp.Start(ctx); err != nil {
		_ = store.Close()
		h.log.Error("workstation hook dispatcher could not be started; hooks disabled", "error", err)
		return false
	}
	h.mu.Lock()
	h.store = store
	h.dispatcher = disp
	h.mu.Unlock()
	return true
}

func (h *hookAgent) snapshotState(serverKey string) (*hooks.Store, <-chan struct{}) {
	normKey := hooks.NormalizeServerKey(serverKey)
	h.mu.Lock()
	defer h.mu.Unlock()
	var done <-chan struct{}
	if running, ok := h.loops[normKey]; ok {
		done = running.done
	}
	return h.store, done
}

func (h *hookAgent) dispatchDBExists() bool {
	_, err := os.Lstat(filepath.Join(h.o.Home, hooks.DispatchDBName))
	return err == nil
}

func (w *loop) stopHooks() {
	if w.hooksStop != nil {
		w.hooksStop()
		w.hooksStop = nil
		w.hooks = nil
	}
}

func (h *hookAgent) resolveProjectRoot(serverKey, projectID, projectName string) string {
	normKey := hooks.NormalizeServerKey(serverKey)
	h.mu.Lock()
	entry, ok := h.servers[normKey]
	projects := slices.Clone(entry.projects)
	h.mu.Unlock()
	if !ok {
		return ""
	}
	if projectID != "" {
		if i := slices.IndexFunc(projects, func(reg remote.ProjectRegistration) bool { return reg.EffectiveProjectID() == projectID }); i >= 0 {
			return projects[i].Root
		}
		return ""
	}
	named := slices.DeleteFunc(projects, func(reg remote.ProjectRegistration) bool { return projectName == "" || reg.Project != projectName })
	if len(named) != 1 {
		return ""
	}
	return named[0].Root
}

func (h *hookAgent) resolveServerURL(serverKey string) string {
	normKey := hooks.NormalizeServerKey(serverKey)
	h.mu.Lock()
	entry, ok := h.servers[normKey]
	h.mu.Unlock()
	if ok && entry.rawURL != "" {
		return entry.rawURL
	}
	return serverKey
}

func (h *hookAgent) updateRegistrations(projects []remote.ProjectRegistration) map[string]hookServerEntry {
	grouped := make(map[string]hookServerEntry)
	for _, reg := range projects {
		key := hooks.NormalizeServerKey(reg.ServerURL)
		if key == "" {
			continue
		}
		entry := grouped[key]
		if entry.rawURL == "" {
			entry.rawURL = reg.ServerURL
		}
		entry.projects = append(entry.projects, reg)
		grouped[key] = entry
	}
	for key, entry := range grouped {
		slices.SortFunc(entry.projects, func(a, b remote.ProjectRegistration) int {
			if c := cmp.Compare(a.Project, b.Project); c != 0 {
				return c
			}
			return cmp.Compare(a.Root, b.Root)
		})
		grouped[key] = entry
	}
	h.mu.Lock()
	h.servers = grouped
	h.mu.Unlock()
	return grouped
}

func (h *hookAgent) hasEnabledHooks() bool {
	for _, def := range h.reg.Active() {
		if def.IsEnabled() {
			return true
		}
	}
	return false
}

func (h *hookAgent) supervise(ctx context.Context) {
	defer func() {
		h.mu.Lock()
		for key, running := range h.loops {
			running.cancel()
			delete(h.loops, key)
		}
		h.mu.Unlock()
		h.loopWG.Wait()
		if h.dispatcher != nil {
			drainCtx, drainCancel := context.WithTimeout(context.Background(), defaultHookShutdownTimeout)
			defer drainCancel()
			if err := h.dispatcher.Shutdown(drainCtx); err != nil {
				h.log.Warn("workstation hook dispatcher shutdown failed", "error", err)
			}
		}
		if h.store != nil {
			if err := h.store.Close(); err != nil {
				h.log.Warn("workstation hook dispatch store close failed", "error", err)
			}
		}
		h.wg.Done()
	}()
	ticker := time.NewTicker(h.o.HostRescan)
	defer ticker.Stop()
	for {
		if h.dispatcher == nil {
			if changed, reports := h.reg.ReloadIfChanged(); changed {
				for _, rep := range reports {
					if rep.Err != nil {
						h.log.Warn("workstation hook definition load error", "hook", rep.Name, "path", rep.Path, "error", rep.Err)
					}
				}
			}
		}
		enabled := h.hasEnabledHooks()
		needDispatcher := enabled || h.dispatchDBExists()
		if needDispatcher || h.dispatcher != nil {
			record, err := remote.ReadHostRecord(h.o.Home)
			if err != nil {
				h.log.Warn("host.json could not be read for hooks", "error", err)
			} else {
				grouped := h.updateRegistrations(record.Projects)
				if needDispatcher && !h.ensureDispatcher(ctx) {
					enabled = false
				}
				if h.dispatcher != nil {
					if enabled {
						h.reconcileLoops(ctx, grouped)
					} else {
						h.reconcileLoops(ctx, nil)
					}
				}
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func hookProjectsSignature(projects []remote.ProjectRegistration) string {
	keys := make([]string, 0, len(projects))
	for _, p := range projects {
		keys = append(keys, p.EffectiveProjectID()+"\x00"+p.Project)
	}
	slices.Sort(keys)
	keys = slices.Compact(keys)
	return strings.Join(keys, "\x00")
}

func (h *hookAgent) reconcileLoops(ctx context.Context, desired map[string]hookServerEntry) {
	var stopped []*hookServerLoop
	h.mu.Lock()
	for key, running := range h.loops {
		entry, ok := desired[key]
		if !ok || hookProjectsSignature(entry.projects) != running.projectsSig {
			running.cancel()
			stopped = append(stopped, running)
			delete(h.loops, key)
		}
	}
	h.mu.Unlock()

	for _, running := range stopped {
		<-running.done
	}

	if ctx.Err() != nil || len(desired) == 0 {
		return
	}

	h.mu.Lock()
	defer h.mu.Unlock()
	for _, key := range slices.Sorted(maps.Keys(desired)) {
		if _, running := h.loops[key]; running {
			continue
		}
		entry := desired[key]
		sig := hookProjectsSignature(entry.projects)
		if sig == "" {
			continue
		}
		loopCtx, stop := context.WithCancel(ctx)
		done := make(chan struct{})
		h.loops[key] = &hookServerLoop{
			cancel:      stop,
			done:        done,
			projectsSig: sig,
		}
		h.loopWG.Add(1)
		go h.watchServer(loopCtx, key, entry, done)
	}
}

func (h *hookAgent) waitBackoff(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return ctx.Err() == nil
	}
	after := h.o.After
	if after == nil {
		after = time.After
	}
	select {
	case <-ctx.Done():
		return false
	case <-after(d):
		return true
	}
}
