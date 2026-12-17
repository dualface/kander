package web

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/hookcmd"
	"github.com/dualface/kander/v2/internal/hooks"
	"github.com/dualface/kander/v2/internal/install"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/servicectl"
	"github.com/dualface/kander/v2/internal/svcinstall"
)

const (
	hookScopeWorker = "worker"
	hookScopeServer = "server"
	hookScopeAll    = "all"
	hookServerKey   = "local"

	hookOpTimeout    = 20 * time.Second
	hookProbeTimeout = 3 * time.Second
)

var hookWriteMu sync.Mutex

type hookAdmin interface {
	Resolve(ctx context.Context, dataDir, fallbackURL string) (api.ServerInfo, bool, error)
	List(ctx context.Context, info api.ServerInfo) (api.ServerHookList, error)
	Deliveries(ctx context.Context, info api.ServerInfo, opts client.ServerHookDeliveriesOptions) (api.ServerHookDeliveryPage, error)
	Retry(ctx context.Context, info api.ServerInfo, req api.ServerHookRetryRequest) (api.ServerHookRetryResult, error)
	Reload(ctx context.Context, info api.ServerInfo) (api.ServerHookReloadResult, error)
}

type servicectlAdmin struct{}

func (servicectlAdmin) Resolve(ctx context.Context, dataDir, fallbackURL string) (api.ServerInfo, bool, error) {
	info, err := servicectl.ResolveLocalServer(ctx, dataDir, fallbackURL)
	if errors.Is(err, servicectl.ErrNoServer) {
		return api.ServerInfo{}, false, nil
	}
	if err != nil {
		return api.ServerInfo{}, false, err
	}
	return info, true, nil
}

func (servicectlAdmin) List(ctx context.Context, info api.ServerInfo) (api.ServerHookList, error) {
	return servicectl.Hooks(ctx, info)
}

func (servicectlAdmin) Deliveries(ctx context.Context, info api.ServerInfo, opts client.ServerHookDeliveriesOptions) (api.ServerHookDeliveryPage, error) {
	return servicectl.HookDeliveries(ctx, info, opts)
}

func (servicectlAdmin) Retry(ctx context.Context, info api.ServerInfo, req api.ServerHookRetryRequest) (api.ServerHookRetryResult, error) {
	return servicectl.HookRetry(ctx, info, req)
}

func (servicectlAdmin) Reload(ctx context.Context, info api.ServerInfo) (api.ServerHookReloadResult, error) {
	return servicectl.HookReload(ctx, info)
}

type hookManager struct {
	serverURL string
	project   ProjectInfo

	workerHooksDir       func() (string, error)
	clientHome           func() (string, error)
	serverDataDir        func() (string, error)
	checkAdminToken      func(dataDir string) error
	serverConfig         func(dataDir string) (hookcmd.ServerHookConfig, error)
	lockServer           func(dataDir string) (func() error, bool, error)
	admin                hookAdmin
	workerServiceManaged func(ctx context.Context, home string) (bool, error)
	noWorkerService      func() bool
	lookupEnv            func(string) (string, bool)
	baseEnv              func() []string
	now                  func() time.Time
}

func newHookManager(project ProjectInfo) *hookManager {
	return &hookManager{
		serverURL:       project.ServerURL,
		project:         project,
		workerHooksDir:  func() (string, error) { return hooks.UserHooksDir() },
		clientHome:      remote.Home,
		serverDataDir:   func() (string, error) { return servicectl.DataDir("") },
		checkAdminToken: servicectl.CheckAdminToken,
		serverConfig:    hookcmd.ResolveServerHookConfig,
		lockServer:      hookcmd.AcquireServerLock,
		admin:           servicectlAdmin{},
		workerServiceManaged: func(ctx context.Context, home string) (bool, error) {
			_, managed, err := svcinstall.ManagedForHome(ctx, svcinstall.KindWorker, home)
			return managed, err
		},
		noWorkerService: func() bool { return install.CurrentHostInstallPolicy().NoWorkerService },
		lookupEnv:       os.LookupEnv,
		now:             time.Now,
	}
}

type hooksBackend interface {
	Hooks() *hookManager
}

type hookServerState struct {
	Available  bool
	Reason     string
	Online     bool
	ProbeError string
	DataDir    string
	Config     hookcmd.ServerHookConfig
	Info       api.ServerInfo
}

func (m *hookManager) serverState(ctx context.Context) hookServerState {
	var st hookServerState
	if !servicectl.Local(m.serverURL) {
		st.Reason = "remote_server"
		return st
	}
	dataDir, err := m.serverDataDir()
	if err != nil || strings.TrimSpace(dataDir) == "" {
		st.Reason = "data_dir_unresolved"
		return st
	}
	exists, err := fs.DirectoryExists(filepath.Dir(dataDir), dataDir)
	if err != nil || !exists {
		st.Reason = "data_dir_missing"
		return st
	}
	if err := m.checkAdminToken(dataDir); err != nil {
		st.Reason = "admin_token_unavailable"
		return st
	}
	cfg, err := m.serverConfig(dataDir)
	if err != nil {
		st.Reason = "server_config_invalid"
		return st
	}
	st.DataDir, st.Config, st.Available = dataDir, cfg, true
	probe, cancel := context.WithTimeout(ctx, hookProbeTimeout)
	defer cancel()
	info, online, err := m.admin.Resolve(probe, dataDir, m.serverURL)
	switch {
	case err != nil:
		st.ProbeError = m.scrubber().text(err.Error())
	case online:
		st.Online, st.Info = true, info
	}
	return st
}

func (m *hookManager) scrubber() *hookScrubber { return &hookScrubber{} }

var errServerHooksUnavailable = func(reason string) error {
	return newStatusError(http.StatusForbidden, "server_hooks_unavailable", "server-scope hooks can only be managed for a local kander server with a readable admin token ("+reason+")")
}

type hookTarget struct {
	scope  string
	dir    string
	root   string
	opts   hooks.LoadOptions
	dbPath string
	state  hookServerState
}

func (t hookTarget) registry() *hooks.Registry { return hooks.NewRegistry(t.root, t.dir, t.opts) }

func (t hookTarget) path(name string) string { return filepath.Join(t.dir, name+".json") }

func (t hookTarget) serverKey() string {
	if t.scope == hookScopeServer {
		return hookServerKey
	}
	return ""
}

func (m *hookManager) target(ctx context.Context, scope string) (hookTarget, error) {
	switch scope {
	case hookScopeWorker:
		dir, err := m.workerHooksDir()
		if err != nil {
			return hookTarget{}, err
		}
		home, err := m.clientHome()
		if err != nil {
			return hookTarget{}, err
		}
		dir = filepath.Clean(dir)
		return hookTarget{
			scope: scope, dir: dir, root: dir,
			opts:   hooks.LoadOptions{Role: hooks.HostRoleWorker, AllowExecHooks: true},
			dbPath: filepath.Join(home, hooks.DispatchDBName),
		}, nil
	case hookScopeServer:
		return m.serverTarget(m.serverState(ctx))
	}
	return hookTarget{}, newStatusError(http.StatusBadRequest, "invalid_scope", "scope must be worker or server")
}

func (m *hookManager) serverTarget(st hookServerState) (hookTarget, error) {
	if !st.Available {
		return hookTarget{}, errServerHooksUnavailable(st.Reason)
	}
	return hookTarget{
		scope: hookScopeServer, dir: filepath.Clean(st.Config.Dir), root: filepath.Clean(st.Config.Root),
		opts:   hooks.LoadOptions{Role: hooks.HostRoleServer, AllowExecHooks: st.Config.AllowExec},
		dbPath: filepath.Join(st.DataDir, hooks.DispatchDBName),
		state:  st,
	}, nil
}

func (t hookTarget) entryKind(name string) (fs.Kind, bool, error) {
	info, err := os.Lstat(t.dir)
	if os.IsNotExist(err) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fs.KindLink, true, nil
	}
	entries, err := fs.ListDirectoryWithLinks(t.root, t.dir)
	if err != nil {
		return "", false, err
	}
	for _, entry := range entries {
		if entry.Name == name+".json" {
			return entry.Kind, true, nil
		}
	}
	return "", false, nil
}

type hookCountsView struct {
	Pending   int64 `json:"pending"`
	Running   int64 `json:"running"`
	RetryWait int64 `json:"retry_wait"`
	Succeeded int64 `json:"succeeded"`
	Dead      int64 `json:"dead"`
}

type hookRuntime struct {
	counts  map[string]hookCountsView
	cursors map[string][]hookCursorView
	lastSeq map[string]uint64
	lag     map[string]uint64
	resets  map[string]uint64
}

type hookCursorView struct {
	ServerKey   string    `json:"server_key,omitempty"`
	Epoch       string    `json:"epoch,omitempty"`
	LastSeq     uint64    `json:"last_seq"`
	Lag         uint64    `json:"lag,omitempty"`
	ResetCount  uint64    `json:"reset_count"`
	LastResetAt time.Time `json:"last_reset_at,omitzero"`
}

func newHookRuntime() hookRuntime {
	return hookRuntime{
		counts: map[string]hookCountsView{}, cursors: map[string][]hookCursorView{},
		lastSeq: map[string]uint64{}, lag: map[string]uint64{}, resets: map[string]uint64{},
	}
}

func (m *hookManager) runtime(ctx context.Context, t hookTarget, warnings *[]string) hookRuntime {
	rt := newHookRuntime()
	sc := m.scrubber()
	if t.scope == hookScopeServer && t.state.Online {
		list, err := m.admin.List(ctx, t.state.Info)
		if err == nil {
			for _, item := range list.Hooks {
				rt.counts[item.Name] = hookCountsView{Pending: item.PendingCount, RetryWait: item.RetryWaitCount, Dead: item.DeadCount}
				rt.lastSeq[item.Name], rt.lag[item.Name], rt.resets[item.Name] = item.LastSeq, item.Lag, item.ResetCount
				rt.cursors[item.Name] = []hookCursorView{{ServerKey: hookServerKey, Epoch: item.Epoch, LastSeq: item.LastSeq, Lag: item.Lag, ResetCount: item.ResetCount, LastResetAt: item.LastResetAt}}
			}
			return rt
		}
		*warnings = append(*warnings, "server hook runtime state is unavailable: "+sc.text(err.Error()))
	}
	snap, err := hooks.InspectReadOnly(ctx, t.dbPath, hooks.InspectOptions{ServerKey: t.serverKey(), Limit: 1})
	if err != nil {
		*warnings = append(*warnings, t.scope+" hook runtime state is unavailable: "+sc.text(err.Error()))
		return rt
	}
	for _, byHook := range snap.CountsByHook {
		for name, c := range byHook {
			prev := rt.counts[name]
			prev.Pending += c.Pending
			prev.Running += c.Running
			prev.RetryWait += c.RetryWait
			prev.Succeeded += c.Succeeded
			prev.Dead += c.Dead
			rt.counts[name] = prev
		}
	}
	for _, cur := range snap.Cursors {
		rt.cursors[cur.HookName] = append(rt.cursors[cur.HookName], hookCursorView{
			ServerKey: sc.text(cur.ServerKey), Epoch: cur.Epoch, LastSeq: cur.LastSeq, ResetCount: cur.ResetCount, LastResetAt: cur.LastResetAt,
		})
		if cur.LastSeq >= rt.lastSeq[cur.HookName] {
			rt.lastSeq[cur.HookName], rt.resets[cur.HookName] = cur.LastSeq, cur.ResetCount
		}
	}
	return rt
}

type hookSummaryView struct {
	Scope       string         `json:"scope"`
	Name        string         `json:"name"`
	File        string         `json:"file"`
	DisplayName string         `json:"display_name,omitempty"`
	Mode        string         `json:"mode,omitempty"`
	Enabled     bool           `json:"enabled"`
	Active      bool           `json:"active"`
	Error       string         `json:"error,omitempty"`
	Events      []string       `json:"events"`
	Projects    []string       `json:"projects"`
	Counts      hookCountsView `json:"counts"`
	LastSeq     uint64         `json:"last_seq"`
	Lag         uint64         `json:"lag"`
	ResetCount  uint64         `json:"reset_count"`
}

func (m *hookManager) summaryOf(scope string, rep hooks.LoadReport, rt hookRuntime, sc *hookScrubber) hookSummaryView {
	view := hookSummaryView{
		Scope: scope, Name: rep.Name, File: rep.Name + ".json", DisplayName: sc.clean(rep.DisplayName),
		Mode: rep.Mode, Enabled: rep.Enabled, Active: rep.Active,
		Events: []string{}, Projects: []string{},
		Counts: rt.counts[rep.Name], LastSeq: rt.lastSeq[rep.Name], Lag: rt.lag[rep.Name], ResetCount: rt.resets[rep.Name],
	}
	if rep.Err != nil {
		view.Error = sc.text(strings.TrimPrefix(rep.Err.Error(), rep.Path+": "))
	}
	if rep.Def != nil {
		view.Events = slices.Clone(rep.Def.Match.Events)
		view.Projects = nonNilStrings(rep.Def.Match.Projects)
	}
	return view
}

func nonNilStrings(in []string) []string {
	if in == nil {
		return []string{}
	}
	return slices.Clone(in)
}

func (m *hookManager) scrubberFor(reports []hooks.LoadReport) *hookScrubber {
	sc := m.scrubber()
	for _, rep := range reports {
		if rep.Def != nil {
			sc.add(hookSecretValues(*rep.Def, m.lookupEnv)...)
		}
	}
	return sc
}

type hookList struct {
	Hooks            []hookSummaryView `json:"hooks"`
	ServerScopeAvail bool              `json:"server_scope_available"`
	ServerScope      hookServerView    `json:"server_scope"`
	WorkerService    hookWorkerService `json:"worker_service"`
	Hints            []hookHint        `json:"hints"`
	Warnings         []string          `json:"warnings"`
	Directories      map[string]string `json:"directories"`
}

type hookServerView struct {
	Available  bool   `json:"available"`
	Reason     string `json:"reason,omitempty"`
	Online     bool   `json:"online"`
	ProbeError string `json:"probe_error,omitempty"`
}

type hookWorkerService struct {
	Checked   bool   `json:"checked"`
	Installed bool   `json:"installed"`
	Error     string `json:"error,omitempty"`
}

type hookHint struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

const workerServiceHint = "Enabled workstation hooks were found, but the Kander worker service is not installed. Run `kander service install worker` in a terminal to keep workstation hooks active."

func (m *hookManager) list(ctx context.Context, scope string) (hookList, error) {
	out := hookList{Hooks: []hookSummaryView{}, Hints: []hookHint{}, Warnings: []string{}, Directories: map[string]string{}}
	wantWorker := scope == hookScopeWorker || scope == hookScopeAll
	wantServer := scope == hookScopeServer || scope == hookScopeAll
	st := m.serverState(ctx)
	out.ServerScopeAvail = st.Available
	out.ServerScope = hookServerView{Available: st.Available, Reason: st.Reason, Online: st.Online, ProbeError: st.ProbeError}
	if !st.Available && scope == hookScopeServer {
		return out, errServerHooksUnavailable(st.Reason)
	}
	if wantWorker {
		t, err := m.target(ctx, hookScopeWorker)
		if err != nil {
			return out, err
		}
		out.Directories[hookScopeWorker] = t.dir
		reports := t.registry().Load()
		rt := m.runtime(ctx, t, &out.Warnings)
		sc := m.scrubberFor(reports)
		enabled := 0
		for _, rep := range reports {
			if rep.Name == "" {
				if rep.Err != nil {
					out.Warnings = append(out.Warnings, sc.text(rep.Err.Error()))
				}
				continue
			}
			if rep.Err == nil && rep.Enabled {
				enabled++
			}
			out.Hooks = append(out.Hooks, m.summaryOf(hookScopeWorker, rep, rt, sc))
		}
		m.checkWorkerService(ctx, enabled, &out)
	}
	if wantServer && st.Available {
		t, err := m.serverTarget(st)
		if err != nil {
			return out, err
		}
		out.Directories[hookScopeServer] = t.dir
		reports := t.registry().Load()
		rt := m.runtime(ctx, t, &out.Warnings)
		sc := m.scrubberFor(reports)
		for _, rep := range reports {
			if rep.Name == "" {
				if rep.Err != nil {
					out.Warnings = append(out.Warnings, sc.text(rep.Err.Error()))
				}
				continue
			}
			out.Hooks = append(out.Hooks, m.summaryOf(hookScopeServer, rep, rt, sc))
		}
	}
	return out, nil
}

func (m *hookManager) checkWorkerService(ctx context.Context, enabled int, out *hookList) {
	if enabled == 0 || m.noWorkerService() {
		return
	}
	home, err := m.clientHome()
	if err != nil {
		return
	}
	managed, err := m.workerServiceManaged(ctx, home)
	if err != nil {
		out.WorkerService = hookWorkerService{Error: m.scrubber().text(err.Error())}
		return
	}
	out.WorkerService = hookWorkerService{Checked: true, Installed: managed}
	if !managed {
		out.Hints = append(out.Hints, hookHint{Code: "worker_service_not_installed", Message: workerServiceHint})
	}
}

type hookDetail struct {
	hookSummaryView
	Valid         bool                `json:"valid"`
	Definition    *hooks.Definition   `json:"definition"`
	EnvReferences map[string][]string `json:"env_references"`
	Cursors       []hookCursorView    `json:"cursors"`
	Warnings      []string            `json:"warnings"`
}

func (m *hookManager) detailOf(ctx context.Context, t hookTarget, name string) (hookDetail, error) {
	reports := t.registry().Load()
	var found *hooks.LoadReport
	for i := range reports {
		if reports[i].Name == name {
			found = &reports[i]
		}
	}
	if found == nil {
		return hookDetail{}, newStatusError(http.StatusNotFound, "not_found", "hook not found in scope "+t.scope)
	}
	detail := hookDetail{EnvReferences: map[string][]string{}, Cursors: []hookCursorView{}, Warnings: []string{}}
	sc := m.scrubberFor([]hooks.LoadReport{*found})
	rt := m.runtime(ctx, t, &detail.Warnings)
	detail.hookSummaryView = m.summaryOf(t.scope, *found, rt, sc)
	detail.Valid = found.Err == nil && found.Def != nil
	if found.Def != nil {
		view := sc.definition(*found.Def)
		detail.Definition = &view
		detail.EnvReferences = hookEnvReferences(*found.Def)
	}
	if cursors := rt.cursors[name]; cursors != nil {
		detail.Cursors = cursors
	}
	return detail, nil
}
