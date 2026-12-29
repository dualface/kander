package servicecmd

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/install"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/servicectl"
	"github.com/dualface/kander/v2/internal/svcinstall"
	"github.com/dualface/kander/v2/internal/version"
)

type stubMSIXStartupAPI struct {
	mu           sync.Mutex
	state        svcinstall.MSIXStartupState
	stateErr     error
	enableErr    error
	disableErr   error
	stateCalls   int
	enableCalls  int
	disableCalls int
}

func (s *stubMSIXStartupAPI) State(_ context.Context, _ string) (svcinstall.MSIXStartupState, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stateCalls++
	if s.stateErr != nil {
		return svcinstall.MSIXStartupUnknown, s.stateErr
	}
	return s.state, nil
}

func (s *stubMSIXStartupAPI) Enable(_ context.Context, _ string) (svcinstall.MSIXStartupState, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.enableCalls++
	if s.enableErr != nil {
		return svcinstall.MSIXStartupUnknown, s.enableErr
	}
	if s.state.DisabledBySystem() || s.state.AllowsLoginStart() {
		return s.state, nil
	}
	s.state = svcinstall.MSIXStartupEnabled
	return s.state, nil
}

func (s *stubMSIXStartupAPI) Disable(_ context.Context, taskID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.disableCalls++
	if s.disableErr != nil {
		return s.disableErr
	}
	if s.state == svcinstall.MSIXStartupEnabledByPolicy {
		return &svcinstall.MSIXStartupBlockedError{TaskID: taskID, State: s.state, Action: "disable"}
	}
	if s.state == svcinstall.MSIXStartupEnabled {
		s.state = svcinstall.MSIXStartupDisabled
	}
	return nil
}

type fakeMSIXChild struct {
	pid      int
	release  chan struct{}
	once     sync.Once
	exitCode int
	exitErr  error
}

func newFakeMSIXChild(pid int) *fakeMSIXChild {
	return &fakeMSIXChild{pid: pid, release: make(chan struct{})}
}

func (c *fakeMSIXChild) PID() int { return c.pid }

func (c *fakeMSIXChild) Wait() (int, error) {
	<-c.release
	return c.exitCode, c.exitErr
}

func (c *fakeMSIXChild) Finish(code int, err error) {
	c.once.Do(func() {
		c.exitCode = code
		c.exitErr = err
		close(c.release)
	})
}

func (c *fakeMSIXChild) Terminate() error {
	c.Finish(1, errors.New("terminated"))
	return nil
}

type msixCommandHarness struct {
	t           *testing.T
	pfn         string
	root        string
	clientHome  string
	dataDir     string
	exe         string
	api         *stubMSIXStartupAPI
	mgr         *svcinstall.MSIXManager
	srv         *httptest.Server
	listenAddr  string
	serverUp    atomic.Bool
	serverMgd   atomic.Bool
	serverOwner atomic.Value
	serverPID   atomic.Int32
	shutdownHit atomic.Int32
	spawnCount  atomic.Int32
	supWG       sync.WaitGroup
	mu          sync.Mutex
	workerLock  *os.File
	workerHeld  *fs.ExclusiveLock
	children    map[svcinstall.Kind]*fakeMSIXChild
	nextPID     atomic.Int32
	stopFail    atomic.Bool
}

func newMSIXCommandHarness(t *testing.T) *msixCommandHarness {
	t.Helper()
	base := t.TempDir()
	h := &msixCommandHarness{
		t:          t,
		pfn:        "Kander.LocalTest_cmdtest",
		root:       filepath.Join(base, "msix-services"),
		clientHome: filepath.Join(base, "client-home"),
		dataDir:    filepath.Join(base, "server-data"),
		exe:        filepath.Join(base, "WindowsApps", "Kander.LocalTest_1.0.0.0_x64", "kander.exe"),
		api:        &stubMSIXStartupAPI{state: svcinstall.MSIXStartupDisabled},
		children:   map[svcinstall.Kind]*fakeMSIXChild{},
	}
	h.nextPID.Store(5000)
	h.serverOwner.Store("")
	for _, d := range []string{h.clientHome, h.dataDir, filepath.Dir(h.exe)} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(h.exe, []byte("kander"), 0o700); err != nil {
		t.Fatal(err)
	}
	tokenJSON := `{"token":"0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"}`
	if err := os.WriteFile(filepath.Join(h.dataDir, api.AdminTokenFile), []byte(tokenJSON), 0o600); err != nil {
		t.Fatal(err)
	}

	h.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !h.serverUp.Load() {
			if hj, ok := w.(http.Hijacker); ok {
				if conn, _, err := hj.Hijack(); err == nil {
					_ = conn.Close()
					return
				}
			}
			http.Error(w, "down", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/health":
			_, _ = w.Write([]byte(`{"ready":true}`))
		case "/api/v1/server":
			_ = json.NewEncoder(w).Encode(api.ServerInfo{
				Version: version.String(),
				DataDir: h.dataDir,
				Listen:  h.listenAddr,
				PID:     int(h.serverPID.Load()),
			})
		case "/api/v1/server/shutdown":
			h.shutdownHit.Add(1)
			if h.stopFail.Load() {
				http.Error(w, "stop refused", http.StatusInternalServerError)
				return
			}
			h.stopFakeServer()
			w.WriteHeader(http.StatusAccepted)
		default:
			http.NotFound(w, r)
		}
	}))
	h.listenAddr = strings.TrimPrefix(h.srv.URL, "http://")

	cfgPath := filepath.Join(base, "config.json")
	t.Setenv("KANDER_CLIENT_HOME", h.clientHome)
	t.Setenv("KANDER_CONFIG", cfgPath)
	t.Setenv("XDG_DATA_HOME", filepath.Join(base, "xdg-data"))
	cfg := config.DefaultConfig()
	cfg.Server.URL = h.srv.URL
	if _, err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}

	prevPkg := packaged
	prevAwait := awaitServerReady
	prevReady := readyTimeout
	prevPoll := readyPoll
	prevWorkerStop := workerStopTimeout
	prevWorkerPoll := workerStopPoll
	packaged = func() bool { return true }
	readyTimeout = 3 * time.Second
	readyPoll = 20 * time.Millisecond
	workerStopPoll = 20 * time.Millisecond
	workerStopTimeout = 500 * time.Millisecond
	awaitServerReady = func(ctx context.Context, s svcinstall.Spec, refTime time.Time, _ bool, _ func(servicectl.StartupProgress)) error {
		wait, cancel := context.WithTimeout(ctx, readyTimeout)
		defer cancel()
		for {
			if h.serverUp.Load() && h.serverMgd.Load() {
				return nil
			}
			select {
			case <-wait.Done():
				return errors.New("server not ready")
			case <-time.After(20 * time.Millisecond):
			}
		}
	}

	h.mgr = NewMSIXManager()
	h.mgr.RootDir = h.root
	h.mgr.PackageFamilyName = func() (string, bool) { return h.pfn, true }
	h.mgr.PackageFullName = func() (string, bool) { return h.pfn + "_1.0.0.0_x64", true }
	h.mgr.Executable = func() (string, error) { return h.exe, nil }
	h.mgr.DefaultClientHome = func() (string, error) { return h.clientHome, nil }
	h.mgr.StartupAPI = h.api
	h.mgr.Backoff = svcinstall.MSIXBackoffPolicy{
		InitialBackoff:         20 * time.Millisecond,
		MaxBackoff:             50 * time.Millisecond,
		MaxConsecutiveFailures: 3,
		StableUptime:           time.Minute,
		ControlPollInterval:    10 * time.Millisecond,
		GracefulStopTimeout:    300 * time.Millisecond,
	}
	h.mgr.StopWaitTimeout = 3 * time.Second

	h.mgr.ChildStarter = func(_ context.Context, s svcinstall.Spec) (svcinstall.MSIXChildProcess, error) {
		pid := int(h.nextPID.Add(1))
		child := newFakeMSIXChild(pid)
		h.mu.Lock()
		h.children[s.Kind] = child
		h.mu.Unlock()
		if s.Kind == svcinstall.KindServer {
			h.startFakeServer(pid, true, h.pfn)
		} else {
			home, _ := svcinstall.SpecHome(s)
			h.startFakeWorker(home, pid, true, h.pfn)
		}
		return child, nil
	}

	h.mgr.Runtime = map[svcinstall.Kind]svcinstall.MSIXRoleRuntime{
		svcinstall.KindServer: {
			Probe: func(ctx context.Context, s svcinstall.Spec) (svcinstall.MSIXProcessStatus, error) {
				if !h.serverUp.Load() {
					return svcinstall.MSIXProcessStatus{}, nil
				}
				owner, _ := h.serverOwner.Load().(string)
				return svcinstall.MSIXProcessStatus{
					Running:   true,
					Managed:   h.serverMgd.Load(),
					MSIXOwner: owner,
					PID:       int(h.serverPID.Load()),
				}, nil
			},
			Stop: func(ctx context.Context, s svcinstall.Spec) error {
				if h.stopFail.Load() {
					return errors.New("stop failed")
				}
				h.stopFakeServer()
				return nil
			},
		},
		svcinstall.KindWorker: {
			Probe: probeMSIXRole,
			Stop: func(ctx context.Context, s svcinstall.Spec) error {
				if h.stopFail.Load() {
					return errors.New("worker stop failed")
				}
				h.stopFakeWorker()
				return nil
			},
		},
	}

	supCtx, supCancel := context.WithCancel(context.Background())
	h.mgr.SupervisorSpawner = func(_ context.Context, _ string, kind svcinstall.Kind, seq uint64) error {
		h.spawnCount.Add(1)
		h.supWG.Go(func() {
			_ = h.mgr.SuperviseRole(supCtx, kind, seq)
		})
		return nil
	}

	svcinstall.UseMSIXForTest(t, h.mgr)

	t.Cleanup(func() {
		supCancel()
		h.stopFakeServer()
		h.stopFakeWorker()
		h.supWG.Wait()
		h.srv.Close()
		packaged = prevPkg
		awaitServerReady = prevAwait
		readyTimeout = prevReady
		readyPoll = prevPoll
		workerStopTimeout = prevWorkerStop
		workerStopPoll = prevWorkerPoll
	})
	return h
}

func (h *msixCommandHarness) startFakeServer(pid int, managed bool, owner string) {
	h.serverPID.Store(int32(pid))
	h.serverMgd.Store(managed)
	h.serverOwner.Store(owner)
	rec, _ := json.Marshal(servicectl.ListenRecord{
		Listen:    h.listenAddr,
		PID:       pid,
		Managed:   managed,
		MSIXOwner: owner,
	})
	_ = os.WriteFile(filepath.Join(h.dataDir, servicectl.ListenRecordName), rec, 0o600)
	h.serverUp.Store(true)
}

func (h *msixCommandHarness) stopFakeServer() {
	h.serverUp.Store(false)
	h.mu.Lock()
	child := h.children[svcinstall.KindServer]
	delete(h.children, svcinstall.KindServer)
	h.mu.Unlock()
	if child != nil {
		child.Finish(0, nil)
	}
}

func (h *msixCommandHarness) startFakeWorker(home string, pid int, managed bool, owner string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.workerHeld != nil {
		_ = h.workerHeld.Unlock()
		h.workerHeld = nil
	}
	if h.workerLock != nil {
		_ = h.workerLock.Close()
		h.workerLock = nil
	}
	_ = os.MkdirAll(home, 0o700)
	file, err := fs.OpenLockFile(home, filepath.Join(home, remote.WorkerLockName))
	if err != nil {
		h.t.Errorf("open worker lock: %v", err)
		return
	}
	lock, locked, err := fs.TryLockExclusive(file)
	if err != nil || !locked {
		_ = file.Close()
		h.t.Errorf("lock worker: locked=%v err=%v", locked, err)
		return
	}
	h.workerLock = file
	h.workerHeld = lock
	_ = remote.WriteWorkerRecord(home, remote.WorkerRecord{
		Version:   version.String(),
		PID:       pid,
		Managed:   managed,
		MSIXOwner: owner,
		StartedAt: time.Now().UTC(),
	})
}

func (h *msixCommandHarness) stopFakeWorker() {
	h.mu.Lock()
	if h.workerHeld != nil {
		_ = h.workerHeld.Unlock()
		h.workerHeld = nil
	}
	if h.workerLock != nil {
		_ = h.workerLock.Close()
		h.workerLock = nil
	}
	child := h.children[svcinstall.KindWorker]
	delete(h.children, svcinstall.KindWorker)
	h.mu.Unlock()
	if child != nil {
		child.Finish(0, nil)
	}
}

func TestMSIXInstallStatusUninstallAndRepeatBehavior(t *testing.T) {
	h := newMSIXCommandHarness(t)
	ctx := t.Context()

	srvOpts := ServerOptions{DataDir: h.dataDir, Listen: h.listenAddr, TTL: 2 * time.Minute, Renew: 20 * time.Second}
	resSrv, err := Install(ctx, svcinstall.KindServer, srvOpts)
	if err != nil {
		t.Fatalf("install server: %v", err)
	}
	if resSrv.Manager != svcinstall.MSIXManagerName || !resSrv.Changed || resSrv.StartupState != string(svcinstall.MSIXStartupEnabled) || resSrv.LoginStartAllowed == nil || !*resSrv.LoginStartAllowed {
		t.Fatalf("unexpected server install result: %+v", resSrv)
	}
	if !strings.Contains(strings.Join(resSrv.Args, " "), "--ttl 2m0s --renew 20s") {
		t.Fatalf("server flags not preserved: %v", resSrv.Args)
	}

	resWrk, err := Install(ctx, svcinstall.KindWorker, ServerOptions{})
	if err != nil {
		t.Fatalf("install worker: %v", err)
	}
	if resWrk.Manager != svcinstall.MSIXManagerName || !resWrk.Changed {
		t.Fatalf("unexpected worker install result: %+v", resWrk)
	}

	spawnsBefore := h.spawnCount.Load()
	repeatRes, err := Install(ctx, svcinstall.KindWorker, ServerOptions{})
	if err != nil || repeatRes.Changed || repeatRes.Restarted || h.spawnCount.Load() != spawnsBefore {
		t.Fatalf("sequential repeat install must not restart or spawn duplicate: res=%+v spawns=%d->%d err=%v", repeatRes, spawnsBefore, h.spawnCount.Load(), err)
	}

	code, stdout, stderr := commandtest.Capture(func() int { return commandtest.Run(NewCommand(), "status", "--json") })
	if code != 0 {
		t.Fatalf("status --json failed: code=%d stdout=%s stderr=%s", code, stdout, stderr)
	}
	var payload struct {
		Services []Status `json:"services"`
	}
	if err := json.Unmarshal([]byte(stdout), &payload); err != nil || len(payload.Services) != 2 {
		t.Fatalf("invalid status json: %v\n%s", err, stdout)
	}
	for _, st := range payload.Services {
		if !st.Installed || !st.Running || !st.Managed || st.StartupState != "enabled" || st.LoginStartAllowed == nil || !*st.LoginStartAllowed {
			t.Fatalf("unexpected active msix status: %+v", st)
		}
	}

	codeSingle, stdoutSingle, _ := commandtest.Capture(func() int { return commandtest.Run(NewCommand(), "status", "server") })
	if codeSingle != 0 || !strings.Contains(stdoutSingle, "msix") || !strings.Contains(stdoutSingle, svcinstall.MSIXStartupTaskID) {
		t.Fatalf("single role text status unexpected: code=%d out=%s", codeSingle, stdoutSingle)
	}

	loc, removed, err := Uninstall(ctx, svcinstall.KindServer)
	if err != nil || !removed || loc == "" {
		t.Fatalf("uninstall server: loc=%q removed=%v err=%v", loc, removed, err)
	}
	if h.serverUp.Load() {
		t.Fatal("server should be stopped after uninstall")
	}
	if h.api.state != svcinstall.MSIXStartupEnabled {
		t.Fatalf("StartupTask must remain enabled while worker stays active: %s", h.api.state)
	}
	ws, err := remote.InspectWorker(h.clientHome)
	if err != nil || ws.Run != remote.WorkerRunning {
		t.Fatalf("worker must stay running after uninstall server: %+v %v", ws, err)
	}

	_, removedAgain, err := Uninstall(ctx, svcinstall.KindServer)
	if err != nil || removedAgain {
		t.Fatalf("repeated uninstall must be idempotent: removed=%v err=%v", removedAgain, err)
	}

	_, removedWrk, err := Uninstall(ctx, svcinstall.KindWorker)
	if err != nil || !removedWrk {
		t.Fatalf("uninstall worker: removed=%v err=%v", removedWrk, err)
	}
	if h.api.state != svcinstall.MSIXStartupDisabled {
		t.Fatalf("StartupTask must be disabled after last role removed: %s", h.api.state)
	}
}

func TestMSIXConcurrentInstallSameRoleSingleManagedInstance(t *testing.T) {
	h := newMSIXCommandHarness(t)
	ctx := t.Context()

	var (
		wg      sync.WaitGroup
		results [2]InstallResult
		errs    [2]error
		gate    = make(chan struct{})
	)
	for i := range 2 {
		wg.Go(func() {
			<-gate
			results[i], errs[i] = Install(ctx, svcinstall.KindWorker, ServerOptions{})
		})
	}
	close(gate)
	wg.Wait()

	for i := range 2 {
		if errs[i] != nil {
			t.Fatalf("concurrent install[%d] failed: %v", i, errs[i])
		}
	}
	if got := h.spawnCount.Load(); got != 1 {
		t.Fatalf("concurrent install spawned %d supervisors, want 1", got)
	}
	changedCount := 0
	for _, r := range results {
		if r.Changed {
			changedCount++
		}
	}
	if changedCount != 1 {
		t.Fatalf("expected exactly one install to report Changed=true, got %d (%+v)", changedCount, results)
	}
	st := Inspect(ctx, []svcinstall.Kind{svcinstall.KindWorker})[0]
	if !st.Installed || !st.Running || !st.Managed {
		t.Fatalf("expected single running managed worker after concurrent install: %+v", st)
	}
}

func TestMSIXDisabledByUserAndPolicyNotBypassedAndReported(t *testing.T) {
	for _, tc := range []struct {
		name       string
		state      svcinstall.MSIXStartupState
		wantCode   string
		wantReason string
	}{
		{"user", svcinstall.MSIXStartupDisabledByUser, "service_startup_disabled_by_user", "user"},
		{"policy", svcinstall.MSIXStartupDisabledByPolicy, "service_startup_disabled_by_policy", "policy"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newMSIXCommandHarness(t)
			h.api.state = tc.state
			h.startFakeServer(6100, false, "")

			code, stdout, stderr := commandtest.Capture(func() int {
				return commandtest.Run(NewCommand(), "install", "server", "--data", h.dataDir, "--listen", h.listenAddr, "--json")
			})
			if code != 1 {
				t.Fatalf("expected exit 1, got %d stdout=%s stderr=%s", code, stdout, stderr)
			}
			rawJSON := strings.TrimSpace(stdout)
			if rawJSON == "" {
				rawJSON = strings.TrimSpace(stderr)
			}
			var errObj struct {
				Error struct {
					Code    string `json:"code"`
					Message string `json:"message"`
				} `json:"error"`
			}
			if err := json.Unmarshal([]byte(rawJSON), &errObj); err != nil {
				t.Fatalf("parse error json: %v\nstdout=%s\nstderr=%s", err, stdout, stderr)
			}
			if errObj.Error.Code != tc.wantCode {
				t.Fatalf("error code=%q want %q (msg=%q)", errObj.Error.Code, tc.wantCode, errObj.Error.Message)
			}
			if h.api.enableCalls != 0 {
				t.Fatalf("must not bypass disablement: enableCalls=%d", h.api.enableCalls)
			}
			if !h.serverUp.Load() {
				t.Fatal("blocked install must not stop running detached server")
			}

			st := Inspect(t.Context(), []svcinstall.Kind{svcinstall.KindServer})[0]
			if st.Installed || st.StartupState != string(tc.state) || st.StartupBlockedReason != tc.wantReason || !st.Running || st.Managed || st.PID != 6100 {
				t.Fatalf("status must distinguish uninstalled, disabled (%s), and running detached: %+v", tc.state, st)
			}
		})
	}
}

func TestMSIXSwitchoverFromDetachedAndFailureGuards(t *testing.T) {
	t.Run("stops detached server then starts managed", func(t *testing.T) {
		h := newMSIXCommandHarness(t)
		h.startFakeServer(7001, false, "")

		res, err := Install(t.Context(), svcinstall.KindServer, ServerOptions{
			DataDir: h.dataDir, Listen: h.listenAddr, TTL: 90 * time.Second, Renew: 30 * time.Second,
		})
		if err != nil {
			t.Fatalf("install switchover failed: %v", err)
		}
		if !strings.Contains(res.Stopped, "7001") {
			t.Fatalf("expected stopped detached pid 7001, got %+v", res)
		}
		if !h.serverUp.Load() || !h.serverMgd.Load() || int(h.serverPID.Load()) == 7001 {
			t.Fatalf("expected managed replacement server running: up=%v mgd=%v pid=%d", h.serverUp.Load(), h.serverMgd.Load(), h.serverPID.Load())
		}
	})

	t.Run("stop failure aborts without starting second instance", func(t *testing.T) {
		h := newMSIXCommandHarness(t)
		h.startFakeServer(7002, false, "")
		h.stopFail.Store(true)

		_, err := Install(t.Context(), svcinstall.KindServer, ServerOptions{
			DataDir: h.dataDir, Listen: h.listenAddr, TTL: 90 * time.Second, Renew: 30 * time.Second,
		})
		if err == nil {
			t.Fatal("expected error when stopping detached server fails")
		}
		if h.spawnCount.Load() != 0 {
			t.Fatalf("must not spawn second instance on stop failure: spawns=%d", h.spawnCount.Load())
		}
		if st := Inspect(t.Context(), []svcinstall.Kind{svcinstall.KindServer})[0]; st.Installed {
			t.Fatalf("role must not be registered after failed stop: %+v", st)
		}
	})

	t.Run("foreign managed server is not stopped", func(t *testing.T) {
		h := newMSIXCommandHarness(t)
		h.startFakeServer(7003, true, "")

		_, err := Install(t.Context(), svcinstall.KindServer, ServerOptions{
			DataDir: h.dataDir, Listen: h.listenAddr, TTL: 90 * time.Second, Renew: 30 * time.Second,
		})
		var conflict *svcinstall.MSIXUnmanagedConflictError
		if !errors.As(err, &conflict) || conflict.PID != 7003 {
			t.Fatalf("expected conflict error for foreign managed server, got %v", err)
		}
		if h.shutdownHit.Load() != 0 || h.spawnCount.Load() != 0 {
			t.Fatalf("foreign managed server must not be stopped or duplicated: shutdown=%d spawns=%d", h.shutdownHit.Load(), h.spawnCount.Load())
		}
	})

	t.Run("startup timeout fails without reporting success", func(t *testing.T) {
		h := newMSIXCommandHarness(t)
		readyTimeout = 120 * time.Millisecond
		h.mgr.ChildStarter = func(context.Context, svcinstall.Spec) (svcinstall.MSIXChildProcess, error) {
			return newFakeMSIXChild(7099), nil
		}

		_, err := Install(t.Context(), svcinstall.KindWorker, ServerOptions{})
		if err == nil {
			t.Fatal("expected timeout error when worker never holds lock")
		}
	})
}

func TestMSIXClientHomeIsolationAndUninstallBoundary(t *testing.T) {
	h := newMSIXCommandHarness(t)
	ctx := t.Context()

	if _, err := Install(ctx, svcinstall.KindWorker, ServerOptions{}); err != nil {
		t.Fatal(err)
	}

	otherHome := filepath.Join(t.TempDir(), "other-client")
	if err := os.MkdirAll(otherHome, 0o700); err != nil {
		t.Fatal(err)
	}
	otherLock, err := fs.OpenLockFile(otherHome, filepath.Join(otherHome, remote.WorkerLockName))
	if err != nil {
		t.Fatal(err)
	}
	defer otherLock.Close()
	otherHeld, locked, err := fs.TryLockExclusive(otherLock)
	if err != nil || !locked {
		t.Fatalf("lock other worker: locked=%v err=%v", locked, err)
	}
	defer otherHeld.Unlock()

	t.Setenv("KANDER_CLIENT_HOME", otherHome)
	if _, ok, err := svcinstall.ManagedFor(ctx, svcinstall.KindWorker); err != nil || ok {
		t.Fatalf("ManagedFor must isolate other KANDER_CLIENT_HOME: ok=%v err=%v", ok, err)
	}
	otherServices, err := inspectUninstallServices(ctx)
	if err != nil || len(otherServices) != 0 {
		t.Fatalf("kander uninstall in other KANDER_CLIENT_HOME must not touch primary MSIX service: %+v %v", otherServices, err)
	}

	t.Setenv("KANDER_CLIENT_HOME", h.clientHome)
	ownServices, err := inspectUninstallServices(ctx)
	if err != nil || len(ownServices) != 1 || ownServices[0].Kind != install.UninstallWorker {
		t.Fatalf("expected own MSIX worker service in uninstall plan: %+v %v", ownServices, err)
	}
	if err := ownServices[0].Unregister(ctx); err != nil {
		t.Fatalf("unregister MSIX worker: %v", err)
	}
	if h.api.state != svcinstall.MSIXStartupDisabled {
		t.Fatalf("StartupTask must be disabled after uninstall: %s", h.api.state)
	}
	otherStatus, err := remote.InspectWorker(otherHome)
	if err != nil || otherStatus.Run != remote.WorkerRunning {
		t.Fatalf("other client home worker must stay untouched: %+v %v", otherStatus, err)
	}
}

func TestMSIXInvalidConfigAPIFailureAndRetryRecovery(t *testing.T) {
	t.Run("corrupt services.json fails status and install", func(t *testing.T) {
		h := newMSIXCommandHarness(t)
		dir := filepath.Join(h.root, h.pfn)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "services.json"), []byte(`{"schema":1,"unknown_field":true}`), 0o600); err != nil {
			t.Fatal(err)
		}

		st := Inspect(t.Context(), []svcinstall.Kind{svcinstall.KindWorker})[0]
		if st.Installed || st.ConfigError == "" || len(st.Warnings) == 0 {
			t.Fatalf("corrupt config must surface in status: %+v", st)
		}
		if _, err := Install(t.Context(), svcinstall.KindWorker, ServerOptions{}); err == nil {
			t.Fatal("install must reject corrupt services.json")
		}
	})

	t.Run("startup api read error is not treated as success and retry recovers", func(t *testing.T) {
		h := newMSIXCommandHarness(t)
		h.api.stateErr = errors.New("winrt unavailable")

		st := Inspect(t.Context(), []svcinstall.Kind{svcinstall.KindWorker})[0]
		if st.StartupState != string(svcinstall.MSIXStartupUnknown) || st.StartupError == "" || st.StartupBlockedReason != "api_error" {
			t.Fatalf("status must report startup api failure: %+v", st)
		}
		if _, err := Install(t.Context(), svcinstall.KindWorker, ServerOptions{}); err == nil {
			t.Fatal("install must fail when reading Windows startup state fails")
		}

		h.api.stateErr = nil
		h.api.enableErr = errors.New("interrupted enable")
		if _, err := Install(t.Context(), svcinstall.KindWorker, ServerOptions{}); err == nil {
			t.Fatal("install must fail when Enable is interrupted")
		}

		h.api.enableErr = nil
		res, err := Install(t.Context(), svcinstall.KindWorker, ServerOptions{})
		if err != nil || res.StartupState != string(svcinstall.MSIXStartupEnabled) {
			t.Fatalf("retry after interrupted registration must recover: res=%+v err=%v", res, err)
		}
	})
}

func TestMSIXInstallServerSupportsEmptyHostPortListen(t *testing.T) {
	h := newMSIXCommandHarness(t)
	_, port, err := net.SplitHostPort(h.listenAddr)
	if err != nil {
		t.Fatal(err)
	}
	wildcardListen := ":" + port
	res, err := Install(t.Context(), svcinstall.KindServer, ServerOptions{
		DataDir: h.dataDir,
		Listen:  wildcardListen,
		TTL:     90 * time.Second,
		Renew:   30 * time.Second,
	})
	if err != nil {
		t.Fatalf("install server with --listen %s failed: %v", wildcardListen, err)
	}
	if !slices.Contains(res.Args, wildcardListen) {
		t.Fatalf("server args did not preserve %s: %v", wildcardListen, res.Args)
	}
	probeURL, err := servicectl.ProbeURL(wildcardListen)
	if err != nil || probeURL != "http://127.0.0.1:"+port {
		t.Fatalf("ProbeURL(%s)=%q err=%v", wildcardListen, probeURL, err)
	}
	st := Inspect(t.Context(), []svcinstall.Kind{svcinstall.KindServer})[0]
	if !st.Installed || !st.Running || !st.Managed {
		t.Fatalf("expected running managed server for %s: %+v", wildcardListen, st)
	}
}
