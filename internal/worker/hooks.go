package worker

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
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
	if projectName != "" {
		for _, reg := range projects {
			if reg.Project == projectName {
				return reg.Root
			}
		}
	}
	if projectID != "" {
		for _, reg := range projects {
			if api.ProjectID(reg.Project) == projectID {
				return reg.Root
			}
		}
	}
	return ""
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
	names := make([]string, 0, len(projects))
	for _, p := range projects {
		names = append(names, p.Project)
	}
	slices.Sort(names)
	names = slices.Compact(names)
	return strings.Join(names, "\x00")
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

func (h *hookAgent) watchServer(ctx context.Context, serverKey string, entry hookServerEntry, done chan struct{}) {
	defer h.loopWG.Done()
	defer close(done)

	log := h.log.With("server", serverKey)
	projectNames := make([]string, 0, len(entry.projects))
	projectIDs := make([]string, 0, len(entry.projects))
	seenName := make(map[string]struct{}, len(entry.projects))
	for _, reg := range entry.projects {
		if reg.Project == "" {
			continue
		}
		if _, dup := seenName[reg.Project]; dup {
			continue
		}
		seenName[reg.Project] = struct{}{}
		projectNames = append(projectNames, reg.Project)
		projectIDs = append(projectIDs, api.ProjectID(reg.Project))
	}
	if len(projectNames) == 0 {
		return
	}

	var (
		cl             *client.Client
		perProject     = len(projectNames) > api.MaxEventProjectFilters
		cursor         string
		currentEpoch   string
		knownRegVer    uint64
		backoff        time.Duration
		resetTargetSeq uint64
		projectCursors = map[string]string{}
		projectSeqs    = map[string]uint64{}
		isolatedAt     = map[string]time.Time{}
		pending        = map[uint64]api.Event{}
	)

	for ctx.Err() == nil {
		if !h.waitBackoff(ctx, backoff) {
			return
		}
		if cl == nil {
			clientID, err := remote.ClientID(h.o.Home)
			if err != nil {
				backoff = nextHookBackoff(backoff)
				log.Warn("read client identity for hooks failed", "error", err)
				continue
			}
			c, err := client.New(entry.rawURL, clientID)
			if err != nil {
				backoff = nextHookBackoff(backoff)
				log.Warn("create hook event client failed", "error", err)
				continue
			}
			c.Retries = 0
			cl = c
		}

		regVer := h.dispatcher.Registry().Version()
		if !perProject {
			if cursor == "" || regVer != knownRegVer {
				if cursor == "" || h.needsTailInit(ctx, serverKey) {
					page, err := h.pollGlobalEvents(ctx, cl, "", 0, projectNames)
					if shouldFallbackToPerProject(err) {
						perProject = true
						backoff = 0
						log.Info("global event stream rejected filter or forbidden; falling back to per-project event streams", "error", err)
						continue
					}
					if err != nil {
						if ctx.Err() != nil {
							return
						}
						backoff = nextHookBackoff(backoff)
						log.Debug("probe global event tip failed", "error", err)
						continue
					}
					epoch, headSeq, ok := parseEventCursor(page.Cursor)
					if ok {
						if err := h.dispatcher.EnsureTail(ctx, serverKey, epoch, headSeq); err != nil {
							backoff = nextHookBackoff(backoff)
							log.Warn("ensure workstation hook tail cursor failed", "error", err)
							continue
						}
						nextCursor, err := h.minHookCursor(ctx, serverKey, epoch, headSeq)
						if err != nil {
							backoff = nextHookBackoff(backoff)
							log.Warn("compute workstation hook cursor failed", "error", err)
							continue
						}
						cursor = nextCursor
						currentEpoch = epoch
					} else {
						cursor = page.Cursor
					}
				}
				knownRegVer = regVer
			}

			page, err := h.pollGlobalEvents(ctx, cl, cursor, h.o.HookEventWait, projectNames)
			if shouldFallbackToPerProject(err) {
				perProject = true
				backoff = 0
				log.Info("global event stream rejected filter or forbidden; falling back to per-project event streams", "error", err)
				continue
			}
			if err != nil {
				if ctx.Err() != nil {
					return
				}
				backoff = nextHookBackoff(backoff)
				log.Debug("global event poll failed", "error", err)
				continue
			}
			backoff = 0
			if page.Reset {
				resetEpoch, resetSeq, ok := parseEventCursor(page.Cursor)
				if ok {
					if err := h.dispatcher.HandleReset(ctx, serverKey, resetEpoch, resetSeq); err != nil {
						backoff = nextHookBackoff(backoff)
						log.Warn("record workstation hook cursor reset failed", "error", err)
						continue
					}
					currentEpoch = resetEpoch
				}
				cursor = page.Cursor
				continue
			}
			if len(page.Events) > 0 {
				epoch, _, ok := parseEventCursor(page.Cursor)
				if !ok {
					epoch = currentEpoch
				}
				if _, err := h.dispatcher.Ingest(ctx, serverKey, epoch, page.Events); err != nil {
					backoff = nextHookBackoff(backoff)
					log.Warn("ingest workstation hook events failed", "error", err)
					continue
				}
				currentEpoch = epoch
				cursor = page.Cursor
				continue
			}
			cursor = page.Cursor
			if h.o.HookEventWait < time.Second {
				if !h.waitBackoff(ctx, h.o.HookEventWait) {
					return
				}
			}
			continue
		}

		now := h.o.Now()
		if regVer != knownRegVer && h.needsTailInit(ctx, serverKey) {
			synced := false
			for _, pid := range projectIDs {
				if isoTime, iso := isolatedAt[pid]; iso && now.Sub(isoTime) < staleProjectRetryInterval {
					continue
				}
				page, err := h.pollProjectEvents(ctx, cl, pid, "", 0)
				if err != nil {
					if isIsolatableProjectError(err) {
						isolatedAt[pid] = now
						delete(projectCursors, pid)
						delete(projectSeqs, pid)
						log.Debug("isolated unavailable project during hook tail init", "project", pid, "error", err)
					}
					continue
				}
				delete(isolatedAt, pid)
				epoch, headSeq, ok := parseEventCursor(page.Cursor)
				if ok {
					if err := h.dispatcher.EnsureTail(ctx, serverKey, epoch, headSeq); err != nil {
						backoff = nextHookBackoff(backoff)
						log.Warn("ensure workstation hook tail cursor failed", "error", err)
						break
					}
					minCur, err := h.minHookCursor(ctx, serverKey, epoch, headSeq)
					if err != nil {
						backoff = nextHookBackoff(backoff)
						log.Warn("compute workstation hook cursor failed", "error", err)
						break
					}
					currentEpoch = epoch
					_, minSeq, minOK := parseEventCursor(minCur)
					for _, id := range projectIDs {
						if _, iso := isolatedAt[id]; iso {
							continue
						}
						if projectCursors[id] == "" {
							projectCursors[id] = minCur
							if minOK {
								projectSeqs[id] = minSeq
							}
						}
					}
					synced = true
					break
				}
			}
			if !synced {
				if ctx.Err() != nil {
					return
				}
				backoff = nextHookBackoff(backoff)
				continue
			}
			knownRegVer = regVer
		}

		var (
			anySucceeded bool
			gotEvents    bool
			epochRotated bool
		)
		nonIsolated := len(projectIDs) - len(isolatedAt)
		for _, pid := range projectIDs {
			if ctx.Err() != nil {
				return
			}
			if isoTime, iso := isolatedAt[pid]; iso && now.Sub(isoTime) < staleProjectRetryInterval {
				continue
			}
			callWait := time.Duration(0)
			if nonIsolated == 1 && len(pending) == 0 && projectCursors[pid] != "" {
				callWait = h.o.HookEventWait
			}
			for {
				page, err := h.pollProjectEvents(ctx, cl, pid, projectCursors[pid], callWait)
				if err != nil {
					if ctx.Err() != nil {
						return
					}
					if isIsolatableProjectError(err) {
						isolatedAt[pid] = h.o.Now()
						delete(projectCursors, pid)
						delete(projectSeqs, pid)
						log.Debug("isolated unavailable project from per-project hook stream", "project", pid, "error", err)
					} else {
						log.Debug("per-project event poll failed", "project", pid, "error", err)
					}
					break
				}
				delete(isolatedAt, pid)
				anySucceeded = true
				pageEpoch, pageSeq, ok := parseEventCursor(page.Cursor)
				if page.Reset {
					if projectCursors[pid] == "" {
						if ok {
							if currentEpoch != "" && pageEpoch != currentEpoch {
								clear(pending)
								clear(projectSeqs)
								resetTargetSeq = 0
								if err := h.dispatcher.HandleReset(ctx, serverKey, pageEpoch, pageSeq); err != nil {
									log.Warn("record per-project epoch reset failed", "project", pid, "error", err)
								}
								for _, id := range projectIDs {
									if _, iso := isolatedAt[id]; !iso {
										projectCursors[id] = page.Cursor
										projectSeqs[id] = pageSeq
									}
								}
								currentEpoch = pageEpoch
								epochRotated = true
								break
							}
							if err := h.dispatcher.EnsureTail(ctx, serverKey, pageEpoch, pageSeq); err != nil {
								log.Warn("ensure per-project hook tail failed", "project", pid, "error", err)
								break
							}
							minCur, err := h.minHookCursor(ctx, serverKey, pageEpoch, pageSeq)
							if err == nil {
								projectCursors[pid] = minCur
								_, minSeq, _ := parseEventCursor(minCur)
								projectSeqs[pid] = minSeq
							} else {
								projectCursors[pid] = page.Cursor
								projectSeqs[pid] = pageSeq
							}
							if currentEpoch == "" {
								currentEpoch = pageEpoch
							}
						} else {
							projectCursors[pid] = page.Cursor
						}
						break
					}
					if ok && currentEpoch != "" && pageEpoch != currentEpoch {
						clear(pending)
						clear(projectSeqs)
						resetTargetSeq = 0
						if err := h.dispatcher.HandleReset(ctx, serverKey, pageEpoch, pageSeq); err != nil {
							log.Warn("record per-project epoch reset failed", "project", pid, "error", err)
						}
						for _, id := range projectIDs {
							if _, iso := isolatedAt[id]; !iso {
								projectCursors[id] = page.Cursor
								projectSeqs[id] = pageSeq
							}
						}
						currentEpoch = pageEpoch
						epochRotated = true
						break
					}
					if ok {
						projectSeqs[pid] = pageSeq
						if pageSeq > resetTargetSeq {
							resetTargetSeq = pageSeq
						}
						if currentEpoch == "" {
							currentEpoch = pageEpoch
						}
					}
					projectCursors[pid] = page.Cursor
					break
				}
				for _, ev := range page.Events {
					pending[ev.Seq] = ev
					gotEvents = true
				}
				projectCursors[pid] = page.Cursor
				if ok {
					projectSeqs[pid] = pageSeq
					if currentEpoch == "" {
						currentEpoch = pageEpoch
					}
				}
				if !page.HasMore {
					break
				}
				callWait = 0
			}
			if epochRotated {
				break
			}
		}

		if epochRotated {
			backoff = 0
			continue
		}
		if !anySucceeded {
			backoff = nextHookBackoff(backoff)
			continue
		}
		backoff = 0

		var (
			activeCount int
			allHaveSeq  = true
			minSafeSeq  uint64
			hasSafeSeq  bool
		)
		for _, pid := range projectIDs {
			if _, iso := isolatedAt[pid]; iso {
				continue
			}
			activeCount++
			seq, ok := projectSeqs[pid]
			if !ok {
				allHaveSeq = false
				continue
			}
			if !hasSafeSeq || seq < minSafeSeq {
				minSafeSeq = seq
				hasSafeSeq = true
			}
		}

		if activeCount > 0 && allHaveSeq && hasSafeSeq && currentEpoch != "" {
			if len(pending) > 0 {
				var readySeqs []uint64
				for seq := range pending {
					if seq <= minSafeSeq {
						readySeqs = append(readySeqs, seq)
					}
				}
				if len(readySeqs) > 0 {
					slices.Sort(readySeqs)
					ready := make([]api.Event, 0, len(readySeqs))
					for _, seq := range readySeqs {
						ready = append(ready, pending[seq])
					}
					if _, err := h.dispatcher.Ingest(ctx, serverKey, currentEpoch, ready); err != nil {
						backoff = nextHookBackoff(backoff)
						log.Warn("ingest per-project workstation hook events failed", "error", err)
						continue
					}
					for _, seq := range readySeqs {
						delete(pending, seq)
					}
				}
			}
			if resetTargetSeq > 0 {
				if err := h.advanceCursorsToWatermark(ctx, serverKey, currentEpoch, minSafeSeq); err != nil {
					backoff = nextHookBackoff(backoff)
					log.Warn("advance workstation hook cursors to safe watermark failed", "error", err)
					continue
				}
				if minSafeSeq >= resetTargetSeq {
					resetTargetSeq = 0
				}
			}
		}

		if !gotEvents {
			switch {
			case len(pending) > 0:
				if !h.waitBackoff(ctx, min(hookPendingPollPause, h.o.HookEventWait)) {
					return
				}
			case activeCount > 1:
				if !h.waitBackoff(ctx, min(defaultPerProjectPollPause, h.o.HookEventWait)) {
					return
				}
			case h.o.HookEventWait < time.Second:
				if !h.waitBackoff(ctx, h.o.HookEventWait) {
					return
				}
			}
		}
	}
}

func (h *hookAgent) advanceCursorsToWatermark(ctx context.Context, serverKey, epoch string, safeSeq uint64) error {
	cursors, err := h.dispatcher.Store().ListCursors(ctx, serverKey)
	if err != nil {
		return err
	}
	cursorByHook := make(map[string]hooks.Cursor, len(cursors))
	for _, c := range cursors {
		cursorByHook[c.HookName] = c
	}
	for _, def := range h.dispatcher.Registry().Active() {
		if !def.IsEnabled() {
			continue
		}
		cur, ok := cursorByHook[def.Name]
		if !ok {
			continue
		}
		if cur.Epoch == epoch && cur.LastSeq < safeSeq {
			if _, err := h.dispatcher.Store().RecordCursorReset(ctx, serverKey, def.Name, epoch, safeSeq); err != nil {
				return err
			}
		}
	}
	return nil
}

func (h *hookAgent) pollGlobalEvents(ctx context.Context, cl *client.Client, cursor string, wait time.Duration, projects []string) (api.EventPage, error) {
	callCtx, cancel := context.WithTimeout(ctx, wait+30*time.Second)
	defer cancel()
	return cl.Events(callCtx, api.EventStreamOptions{
		Cursor:   cursor,
		Wait:     wait,
		Limit:    api.DefaultEventLimit,
		Projects: projects,
	})
}

func (h *hookAgent) pollProjectEvents(ctx context.Context, cl *client.Client, projectID, cursor string, wait time.Duration) (api.EventPage, error) {
	callCtx, cancel := context.WithTimeout(ctx, wait+30*time.Second)
	defer cancel()
	return cl.Project(projectID).EventsWithOptions(callCtx, api.EventStreamOptions{
		Cursor: cursor,
		Wait:   wait,
		Limit:  api.DefaultEventLimit,
	})
}

func (h *hookAgent) needsTailInit(ctx context.Context, serverKey string) bool {
	defs := h.dispatcher.Registry().Active()
	if len(defs) == 0 {
		return false
	}
	cursors, err := h.dispatcher.Store().ListCursors(ctx, serverKey)
	if err != nil {
		return true
	}
	have := make(map[string]struct{}, len(cursors))
	for _, c := range cursors {
		have[c.HookName] = struct{}{}
	}
	for _, def := range defs {
		if !def.IsEnabled() {
			continue
		}
		if _, ok := have[def.Name]; !ok {
			return true
		}
	}
	return false
}

func (h *hookAgent) minHookCursor(ctx context.Context, serverKey, epoch string, headSeq uint64) (string, error) {
	cursors, err := h.dispatcher.Store().ListCursors(ctx, serverKey)
	if err != nil {
		return "", err
	}
	cursorByHook := make(map[string]hooks.Cursor, len(cursors))
	for _, c := range cursors {
		cursorByHook[c.HookName] = c
	}
	var (
		minSeq uint64
		hasMin bool
	)
	for _, def := range h.dispatcher.Registry().Active() {
		if !def.IsEnabled() {
			continue
		}
		cur, ok := cursorByHook[def.Name]
		if !ok {
			continue
		}
		if cur.Epoch != epoch {
			if _, err := h.dispatcher.Store().RecordCursorReset(ctx, serverKey, def.Name, epoch, headSeq); err != nil {
				return "", err
			}
			continue
		}
		if !hasMin || cur.LastSeq < minSeq {
			minSeq = cur.LastSeq
			hasMin = true
		}
	}
	if !hasMin {
		return fmt.Sprintf("%s:%d", epoch, headSeq), nil
	}
	return fmt.Sprintf("%s:%d", epoch, minSeq), nil
}

func parseEventCursor(cursor string) (string, uint64, bool) {
	epoch, rawSeq, ok := strings.Cut(strings.TrimSpace(cursor), ":")
	if !ok || epoch == "" || rawSeq == "" {
		return "", 0, false
	}
	seq, err := strconv.ParseUint(rawSeq, 10, 64)
	if err != nil {
		return "", 0, false
	}
	return epoch, seq, true
}

func isForbiddenError(err error) bool {
	var apiErr *api.Error
	if errors.As(err, &apiErr) {
		return apiErr.Status == http.StatusForbidden || apiErr.Code == api.CodeForbidden
	}
	return false
}

func isNotFoundError(err error) bool {
	var apiErr *api.Error
	if errors.As(err, &apiErr) {
		return apiErr.Status == http.StatusNotFound || apiErr.Code == api.CodeNotFound
	}
	return false
}

func isInvalidRequestError(err error) bool {
	var apiErr *api.Error
	if errors.As(err, &apiErr) {
		return apiErr.Status == http.StatusBadRequest || apiErr.Code == api.CodeInvalidRequest
	}
	return false
}

func shouldFallbackToPerProject(err error) bool {
	return isForbiddenError(err) || isNotFoundError(err) || isInvalidRequestError(err)
}

func isIsolatableProjectError(err error) bool {
	return isNotFoundError(err) || isForbiddenError(err)
}

func nextHookBackoff(current time.Duration) time.Duration {
	if current <= 0 {
		return hookEventMinBackoff
	}
	return min(current*2, hookEventMaxBackoff)
}
