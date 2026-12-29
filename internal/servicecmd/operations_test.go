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
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/servicectl"
	"github.com/dualface/kander/v2/internal/svcinstall"
)

func unitQuote(value string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(value) + `"`
}

type workerHost struct {
	t       *testing.T
	home    string
	unitDir string
	mu      sync.Mutex
	calls   []string
	lock    *fs.ExclusiveLock
	file    *os.File
	linger  string
	down    bool
}

func newWorkerHost(t *testing.T) *workerHost {
	h := &workerHost{t: t, home: filepath.Join(t.TempDir(), "client"), unitDir: t.TempDir(), linger: "no"}
	t.Setenv("KANDER_CLIENT_HOME", h.home)
	t.Setenv("KANDER_MANAGED", "")
	svcinstall.UseForTest(t, svcinstall.TestPlatform{GOOS: "linux", Dir: h.unitDir, Run: h.run, User: "alice"})
	entry := filepath.Join(t.TempDir(), "kander")
	if err := os.WriteFile(entry, []byte("binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	saved := []any{globalEntry, packaged, workerStopPoll, workerStopTimeout, readyTimeout, readyPoll}
	globalEntry = func() (string, error) { return entry, nil }
	packaged = func() bool { return false }
	workerStopPoll, workerStopTimeout, readyTimeout, readyPoll = 5*time.Millisecond, 5*time.Second, 5*time.Second, 5*time.Millisecond
	t.Cleanup(func() {
		globalEntry = saved[0].(func() (string, error))
		packaged = saved[1].(func() bool)
		workerStopPoll, workerStopTimeout = saved[2].(time.Duration), saved[3].(time.Duration)
		readyTimeout, readyPoll = saved[4].(time.Duration), saved[5].(time.Duration)
		h.release()
	})
	return h
}

func (h *workerHost) run(_ context.Context, name string, args ...string) ([]byte, error) {
	line := strings.Join(append([]string{name}, args...), " ")
	h.mu.Lock()
	h.calls = append(h.calls, line)
	down := h.down
	h.mu.Unlock()
	if down && name == "systemctl" {
		return []byte("Failed to connect to bus"), errors.New("exit status 1")
	}
	switch line {
	case "systemctl --user start kander-worker.service", "systemctl --user restart kander-worker.service":
		h.release()
		h.hold(true)
	case "systemctl --user stop kander-worker.service", "systemctl --user disable --now kander-worker.service":
		h.release()
	case "loginctl show-user alice --property=Linger":
		return []byte("Linger=" + h.linger + "\n"), nil
	}
	return nil, nil
}

func (h *workerHost) hold(managed bool) {
	h.t.Helper()
	h.mu.Lock()
	defer h.mu.Unlock()
	if err := os.MkdirAll(h.home, 0o700); err != nil {
		h.t.Fatal(err)
	}
	file, err := fs.OpenLockFile(h.home, filepath.Join(h.home, remote.WorkerLockName))
	if err != nil {
		h.t.Fatal(err)
	}
	lock, taken, err := fs.TryLockExclusive(file)
	if err != nil || !taken {
		h.t.Fatalf("worker.lock: %v %v", taken, err)
	}
	h.file, h.lock = file, lock
	if err := remote.WriteWorkerRecord(h.home, remote.WorkerRecord{Version: "v", PID: 4242, Managed: managed, StartedAt: time.Now()}); err != nil {
		h.t.Fatal(err)
	}
}

func (h *workerHost) release() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.file != nil {
		_ = h.lock.Unlock()
		_ = h.file.Close()
		h.file, h.lock = nil, nil
	}
}

func (h *workerHost) commands() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := slices.Clone(h.calls)
	h.calls = nil
	return out
}

func TestInstallWorkerIsIdempotentAndRestartsOnAChange(t *testing.T) {
	h := newWorkerHost(t)
	ctx := t.Context()
	result, err := Install(ctx, svcinstall.KindWorker, ServerOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if !result.Changed || result.Restarted || result.Stopped != "" || result.Linger != "no" || result.ClientHome != h.home {
		t.Fatalf("first install: %+v", result)
	}
	want := []string{"systemctl --user show-environment", "systemctl --user daemon-reload", "systemctl --user enable kander-worker.service",
		"systemctl --user start kander-worker.service", "loginctl show-user alice --property=Linger"}
	if got := h.commands(); !slices.Equal(got, want) {
		t.Fatalf("commands\n%q\nwant\n%q", got, want)
	}
	unit, err := os.ReadFile(filepath.Join(h.unitDir, "kander-worker.service"))
	if err != nil || !strings.Contains(string(unit), `Environment=`+unitQuote("KANDER_CLIENT_HOME="+h.home)) || !strings.Contains(string(unit), "KillMode=process") {
		t.Fatalf("unit: %v\n%s", err, unit)
	}
	info, _ := os.Stat(filepath.Join(h.home, "worker.log"))
	if info == nil {
		t.Fatal("the log was not created before the service manager writes it")
	}

	before, _ := os.Stat(filepath.Join(h.unitDir, "kander-worker.service"))
	result, err = Install(ctx, svcinstall.KindWorker, ServerOptions{})
	if err != nil || result.Changed || result.Restarted {
		t.Fatalf("second install: %+v %v", result, err)
	}
	after, _ := os.Stat(filepath.Join(h.unitDir, "kander-worker.service"))
	if !after.ModTime().Equal(before.ModTime()) {
		t.Fatal("an unchanged unit was rewritten")
	}
	for _, c := range h.commands() {
		if strings.Contains(c, "start") || strings.Contains(c, "daemon-reload") {
			t.Fatalf("an unchanged install ran %q", c)
		}
	}

	entry := filepath.Join(t.TempDir(), "kander")
	if err := os.WriteFile(entry, []byte("binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	globalEntry = func() (string, error) { return entry, nil }
	result, err = Install(ctx, svcinstall.KindWorker, ServerOptions{})
	if err != nil || !result.Changed || !result.Restarted {
		t.Fatalf("changed install: %+v %v", result, err)
	}
	if got := h.commands(); !slices.Contains(got, "systemctl --user restart kander-worker.service") {
		t.Fatalf("commands %q", got)
	}
}

func TestInstallStopsADetachedWorkerFirst(t *testing.T) {
	h := newWorkerHost(t)
	h.hold(false)
	credential := filepath.Join(h.home, "credential-kept")
	if err := os.WriteFile(credential, []byte("lease"), 0o600); err != nil {
		t.Fatal(err)
	}
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		for {
			if _, found, _ := remote.ReadWorkerStopRequest(h.home); found {
				h.release()
				return
			}
			time.Sleep(2 * time.Millisecond)
		}
	}()
	result, err := Install(t.Context(), svcinstall.KindWorker, ServerOptions{})
	<-stopped
	if err != nil || !strings.Contains(result.Stopped, "4242") {
		t.Fatalf("install: %+v %v", result, err)
	}
	if data, err := os.ReadFile(credential); err != nil || string(data) != "lease" {
		t.Fatalf("the client home lost a file: %v", err)
	}
	if status, _ := remote.InspectWorker(h.home); status.Run != remote.WorkerRunning || !status.Record.Managed {
		t.Fatalf("the service worker does not run: %+v", status)
	}
}

func TestInstallRefusals(t *testing.T) {
	t.Run("msix", func(t *testing.T) {
		h := newWorkerHost(t)
		packaged = func() bool { return true }
		var notPkg *svcinstall.MSIXNotPackagedError
		if _, err := Install(t.Context(), svcinstall.KindWorker, ServerOptions{}); !errors.As(err, &notPkg) {
			t.Fatalf("expected MSIXNotPackagedError without package identity, got %v", err)
		}
		if _, err := os.Stat(filepath.Join(h.unitDir, "kander-worker.service")); !os.IsNotExist(err) {
			t.Fatal("a packaged install must not write a non-MSIX unit")
		}
	})
	t.Run("no systemd user instance", func(t *testing.T) {
		h := newWorkerHost(t)
		h.down = true
		_, err := Install(t.Context(), svcinstall.KindWorker, ServerOptions{})
		if err == nil || !strings.Contains(err.Error(), "automatic start") {
			t.Fatalf("a host without a user instance must be refused and keep the self-start: %v", err)
		}
	})
	t.Run("foreign unit", func(t *testing.T) {
		h := newWorkerHost(t)
		path := filepath.Join(h.unitDir, "kander-worker.service")
		if err := os.WriteFile(path, []byte("[Service]\nExecStart=/bin/true\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		var foreign *svcinstall.ForeignError
		if _, err := Install(t.Context(), svcinstall.KindWorker, ServerOptions{}); !errors.As(err, &foreign) || foreign.Location != path {
			t.Fatalf("install over a hand-written unit: %v", err)
		}
		if _, _, err := Uninstall(t.Context(), svcinstall.KindWorker); !errors.As(err, &foreign) {
			t.Fatalf("uninstall of a hand-written unit: %v", err)
		}
		if data, _ := os.ReadFile(path); string(data) != "[Service]\nExecStart=/bin/true\n" {
			t.Fatal("the hand-written unit changed")
		}
	})
}

func TestStatusUninstallAndKanderUninstall(t *testing.T) {
	h := newWorkerHost(t)
	ctx := t.Context()
	if _, err := Install(ctx, svcinstall.KindWorker, ServerOptions{}); err != nil {
		t.Fatal(err)
	}
	statuses := Inspect(ctx, svcinstall.Kinds)
	server, worker := statuses[0], statuses[1]
	if server.Installed || server.Foreign {
		t.Fatalf("server: %+v", server)
	}
	if !worker.Installed || !worker.Running || !worker.Managed || worker.PID != 4242 || worker.ClientHome != h.home || len(worker.Warnings) != 0 {
		t.Fatalf("worker: %+v", worker)
	}
	entry, _ := globalEntry()
	if err := os.Remove(entry); err != nil {
		t.Fatal(err)
	}
	if st := Inspect(ctx, []svcinstall.Kind{svcinstall.KindWorker})[0]; !st.MissingExecutable || len(st.Warnings) == 0 {
		t.Fatalf("a missing executable is a problem: %+v", st)
	}
	services, err := inspectUninstallServices(ctx)
	if err != nil || len(services) != 1 || services[0].Kind != "worker" {
		t.Fatalf("kander uninstall services: %+v %v", services, err)
	}
	h.commands()
	if err := services[0].Unregister(ctx); err != nil {
		t.Fatal(err)
	}
	if got := h.commands(); !slices.Equal(got, []string{"systemctl --user disable --now kander-worker.service", "systemctl --user daemon-reload"}) {
		t.Fatalf("commands %q", got)
	}
	if _, found, err := Uninstall(ctx, svcinstall.KindWorker); found || err != nil {
		t.Fatalf("a second uninstall finds nothing: %v %v", found, err)
	}
}

func TestInstallServerRecordsTheServerOptions(t *testing.T) {
	h := newWorkerHost(t)
	probe, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	listen := probe.Addr().String()
	probe.Close()
	base := t.TempDir()
	t.Chdir(base)
	data := filepath.Join(base, "data")
	var server *httptest.Server
	t.Cleanup(func() {
		if server != nil {
			server.Close()
		}
	})
	run := h.run
	svcinstall.UseForTest(t, svcinstall.TestPlatform{GOOS: "linux", Dir: h.unitDir, User: "alice", Run: func(ctx context.Context, name string, args ...string) ([]byte, error) {
		if strings.Join(args, " ") == "--user start kander-server.service" {
			l, err := net.Listen("tcp", listen)
			if err != nil {
				return nil, err
			}
			server = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				switch req.URL.Path {
				case "/api/v1/server":
					_ = json.NewEncoder(w).Encode(api.ServerInfo{DataDir: data, PID: 99})
				case "/api/v1/health":
					_ = json.NewEncoder(w).Encode(api.Health{Ready: true})
				}
			}))
			server.Listener.Close()
			server.Listener = l
			server.Start()
			record, _ := json.Marshal(servicectl.ListenRecord{Listen: listen, PID: 99, Managed: true})
			if err := os.WriteFile(filepath.Join(data, servicectl.ListenRecordName), record, 0o600); err != nil {
				return nil, err
			}
		}
		return run(ctx, name, args...)
	}})
	result, err := Install(t.Context(), svcinstall.KindServer, ServerOptions{Listen: listen, DataDir: "data", TTL: 2 * time.Minute, Renew: 20 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"server", "start", "--foreground", "--data", data, "--listen", listen, "--ttl", "2m0s", "--renew", "20s"}
	if !slices.Equal(result.Args, want) || !result.Changed {
		t.Fatalf("args %q, want %q (%+v)", result.Args, want, result)
	}
	unit, _ := os.ReadFile(filepath.Join(h.unitDir, "kander-server.service"))
	if !strings.Contains(string(unit), `"--data" `+unitQuote(data)) || strings.Contains(string(unit), "KillMode") {
		t.Fatalf("unit:\n%s", unit)
	}
	st := Inspect(t.Context(), []svcinstall.Kind{svcinstall.KindServer})[0]
	if !st.Running || !st.Managed || st.PID != 99 {
		t.Fatalf("status %+v", st)
	}
}

func TestInstallWindowsSchema1UpgradeStopsUnmanagedBeforeEnsureLogAndRetriesSharing(t *testing.T) {
	h := newWorkerHost(t)
	h.hold(false)

	entry := filepath.Join(t.TempDir(), "kander.exe")
	if err := os.WriteFile(entry, []byte("binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	globalEntry = func() (string, error) { return entry, nil }

	legacyMarker, err := json.Marshal(struct {
		Schema int `json:"schema"`
		svcinstall.Spec
	}{
		Schema: 1,
		Spec: svcinstall.Spec{
			Kind:       svcinstall.KindWorker,
			Executable: entry,
			Args:       remote.WorkerArguments(),
			ClientHome: h.home,
			WorkDir:    h.home,
			LogPath:    filepath.Join(h.home, "worker.log"),
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	registered := []byte("<?xml version=\"1.0\" encoding=\"UTF-16\"?>\n<Task><RegistrationInfo><Description>Kander worker. kander-service: " + string(legacyMarker) + "</Description></RegistrationInfo></Task>\n")
	var mu sync.Mutex
	svcinstall.UseForTest(t, svcinstall.TestPlatform{
		GOOS: "windows",
		User: `HOST\alice`,
		Temp: t.TempDir(),
		Run: func(_ context.Context, name string, args ...string) ([]byte, error) {
			line := strings.Join(append([]string{name}, args...), " ")
			switch {
			case strings.HasPrefix(line, "schtasks /Query /TN kander-worker /XML"):
				mu.Lock()
				defer mu.Unlock()
				return registered, nil
			case strings.HasPrefix(line, "schtasks /Create"):
				data, err := os.ReadFile(args[4])
				if err != nil {
					return nil, err
				}
				mu.Lock()
				registered = data
				mu.Unlock()
				return nil, nil
			case line == "schtasks /Run /TN kander-worker":
				h.release()
				h.hold(true)
				return nil, nil
			}
			return nil, nil
		},
	})

	var unmanagedStopped atomic.Bool
	watchCtx, cancelWatch := context.WithCancel(t.Context())
	defer cancelWatch()
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		for {
			if _, found, _ := remote.ReadWorkerStopRequest(h.home); found {
				h.release()
				unmanagedStopped.Store(true)
				return
			}
			select {
			case <-watchCtx.Done():
				return
			case <-time.After(2 * time.Millisecond):
			}
		}
	}()

	errSharing := errors.New("sharing violation")
	var attempts atomic.Int32
	savedOpen, savedCheck, savedTimeout, savedPoll := openAppendLog, isSharingViolation, logOpenRetryTimeout, logOpenRetryPoll
	t.Cleanup(func() {
		openAppendLog, isSharingViolation = savedOpen, savedCheck
		logOpenRetryTimeout, logOpenRetryPoll = savedTimeout, savedPoll
	})
	logOpenRetryTimeout = 2 * time.Second
	logOpenRetryPoll = 5 * time.Millisecond
	isSharingViolation = func(err error) bool { return errors.Is(err, errSharing) }
	openAppendLog = func(root, path string) (*fs.AppendFile, error) {
		if st, _ := remote.InspectWorker(h.home); st.Run == remote.WorkerRunning {
			t.Errorf("ensureLog called before unmanaged process released worker.lock")
			return nil, errSharing
		}
		if attempts.Add(1) <= 2 {
			return nil, errSharing
		}
		return fs.OpenAppendFile(root, path)
	}

	result, err := Install(t.Context(), svcinstall.KindWorker, ServerOptions{})
	cancelWatch()
	<-stopped
	if err != nil {
		t.Fatalf("upgrade install failed: %v", err)
	}
	if !unmanagedStopped.Load() {
		t.Fatal("unmanaged stop watcher did not observe stop request")
	}
	if !result.Changed || !result.Restarted || !strings.Contains(result.Stopped, "4242") {
		t.Fatalf("upgrade result=%+v", result)
	}
	if attempts.Load() != 3 {
		t.Fatalf("ensureLog attempts=%d want 3", attempts.Load())
	}
	if status, _ := remote.InspectWorker(h.home); status.Run != remote.WorkerRunning || !status.Record.Managed {
		t.Fatalf("upgraded worker status=%+v", status)
	}

	openAppendLog = fs.OpenAppendFile
	again, err := Install(t.Context(), svcinstall.KindWorker, ServerOptions{})
	if err != nil {
		t.Fatalf("idempotent install failed: %v", err)
	}
	if again.Changed || again.Restarted || again.Stopped != "" {
		t.Fatalf("idempotent result=%+v", again)
	}
}

func TestEnsureLogRetryBoundsAndImmediateNonSharingError(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "work")
	s := svcinstall.Spec{WorkDir: dir, LogPath: filepath.Join(dir, "worker.log")}
	errSharing := errors.New("sharing violation")
	errOther := errors.New("permission denied")

	savedOpen, savedCheck, savedTimeout, savedPoll := openAppendLog, isSharingViolation, logOpenRetryTimeout, logOpenRetryPoll
	t.Cleanup(func() {
		openAppendLog, isSharingViolation = savedOpen, savedCheck
		logOpenRetryTimeout, logOpenRetryPoll = savedTimeout, savedPoll
	})
	logOpenRetryTimeout = 40 * time.Millisecond
	logOpenRetryPoll = 5 * time.Millisecond
	isSharingViolation = func(err error) bool { return errors.Is(err, errSharing) }

	var otherCalls int
	openAppendLog = func(string, string) (*fs.AppendFile, error) {
		otherCalls++
		return nil, errOther
	}
	if err := ensureLog(t.Context(), s); !errors.Is(err, errOther) || otherCalls != 1 {
		t.Fatalf("non-sharing error: err=%v calls=%d want 1", err, otherCalls)
	}

	var shareCalls int
	openAppendLog = func(string, string) (*fs.AppendFile, error) {
		shareCalls++
		return nil, errSharing
	}
	if err := ensureLog(t.Context(), s); !errors.Is(err, errSharing) || shareCalls < 2 {
		t.Fatalf("sharing timeout: err=%v calls=%d want >=2", err, shareCalls)
	}
}

func TestInstallWindowsSchema1UpgradeAcrossClientHomesStopsOldHomeBeforeEnsureLog(t *testing.T) {
	oldHome := filepath.Join(t.TempDir(), "old-client")
	newHome := filepath.Join(t.TempDir(), "new-client")
	t.Setenv(config.EnvClientHome, newHome)
	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))
	t.Setenv("KANDER_MANAGED", "")

	savedEntry, savedPackaged := globalEntry, packaged
	savedPoll, savedReadyPoll, savedReady := workerStopPoll, readyPoll, readyTimeout
	savedOpen := openAppendLog
	t.Cleanup(func() {
		globalEntry, packaged = savedEntry, savedPackaged
		workerStopPoll, readyPoll, readyTimeout = savedPoll, savedReadyPoll, savedReady
		openAppendLog = savedOpen
	})
	packaged = func() bool { return false }
	workerStopPoll = 2 * time.Millisecond
	readyPoll = 2 * time.Millisecond
	readyTimeout = 2 * time.Second

	entry := filepath.Join(t.TempDir(), "kander.exe")
	if err := os.WriteFile(entry, []byte("binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	globalEntry = func() (string, error) { return entry, nil }

	var lockMu sync.Mutex
	type heldLock struct {
		lock *fs.ExclusiveLock
		file *os.File
	}
	var oldLock, newLock heldLock
	holdAt := func(home string, managed bool, target *heldLock) {
		lockMu.Lock()
		defer lockMu.Unlock()
		if err := os.MkdirAll(home, 0o700); err != nil {
			t.Fatal(err)
		}
		file, err := fs.OpenLockFile(home, filepath.Join(home, remote.WorkerLockName))
		if err != nil {
			t.Fatal(err)
		}
		l, taken, err := fs.TryLockExclusive(file)
		if err != nil || !taken {
			_ = file.Close()
			t.Fatalf("worker.lock: %v %v", taken, err)
		}
		target.lock = l
		target.file = file
		if err := remote.WriteWorkerRecord(home, remote.WorkerRecord{Version: "2.0.0-beta.30", PID: 4242, Executable: entry, Managed: managed}); err != nil {
			t.Fatal(err)
		}
	}
	releaseAt := func(target *heldLock) {
		lockMu.Lock()
		defer lockMu.Unlock()
		if target.lock != nil {
			_ = target.lock.Unlock()
			target.lock = nil
		}
		if target.file != nil {
			_ = target.file.Close()
			target.file = nil
		}
	}
	t.Cleanup(func() {
		releaseAt(&oldLock)
		releaseAt(&newLock)
	})
	holdAt(oldHome, false, &oldLock)

	legacyMarker, err := json.Marshal(struct {
		Schema int `json:"schema"`
		svcinstall.Spec
	}{
		Schema: 1,
		Spec: svcinstall.Spec{
			Kind:       svcinstall.KindWorker,
			Executable: entry,
			Args:       remote.WorkerArguments(),
			ClientHome: oldHome,
			WorkDir:    oldHome,
			LogPath:    filepath.Join(oldHome, "worker.log"),
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	registered := []byte("<?xml version=\"1.0\" encoding=\"UTF-16\"?>\n<Task><RegistrationInfo><Description>Kander worker. kander-service: " + string(legacyMarker) + "</Description></RegistrationInfo></Task>\n")
	var mu sync.Mutex
	var wroteSchema2 atomic.Bool
	svcinstall.UseForTest(t, svcinstall.TestPlatform{
		GOOS: "windows",
		User: `HOST\alice`,
		Temp: t.TempDir(),
		Run: func(_ context.Context, name string, args ...string) ([]byte, error) {
			line := strings.Join(append([]string{name}, args...), " ")
			switch {
			case strings.HasPrefix(line, "schtasks /Query /TN kander-worker /XML"):
				mu.Lock()
				defer mu.Unlock()
				return registered, nil
			case strings.HasPrefix(line, "schtasks /Create"):
				if st, _ := remote.InspectWorker(oldHome); st.Run != remote.WorkerRunning {
					t.Errorf("old schema 1 worker stopped before registration")
				}
				data, err := os.ReadFile(args[4])
				if err != nil {
					return nil, err
				}
				mu.Lock()
				registered = data
				mu.Unlock()
				wroteSchema2.Store(true)
				return nil, nil
			case line == "schtasks /Run /TN kander-worker":
				holdAt(newHome, true, &newLock)
				return nil, nil
			}
			return nil, nil
		},
	})

	var oldStopped atomic.Bool
	watchCtx, cancelWatch := context.WithCancel(t.Context())
	defer cancelWatch()
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		for {
			if _, found, _ := remote.ReadWorkerStopRequest(oldHome); found {
				releaseAt(&oldLock)
				oldStopped.Store(true)
				return
			}
			select {
			case <-watchCtx.Done():
				return
			case <-time.After(2 * time.Millisecond):
			}
		}
	}()

	var ensuredLog atomic.Bool
	openAppendLog = func(root, path string) (*fs.AppendFile, error) {
		ensuredLog.Store(true)
		return fs.OpenAppendFile(root, path)
	}

	result, err := Install(t.Context(), svcinstall.KindWorker, ServerOptions{})
	cancelWatch()
	<-stopped
	if err != nil {
		t.Fatalf("cross-home schema 1 upgrade failed: %v", err)
	}
	if !oldStopped.Load() || !ensuredLog.Load() || !wroteSchema2.Load() {
		t.Fatalf("stopped=%v ensuredLog=%v wroteSchema2=%v", oldStopped.Load(), ensuredLog.Load(), wroteSchema2.Load())
	}
	if recheck, err := svcinstall.Prepare(t.Context(), svcinstall.Spec{
		Kind:       svcinstall.KindWorker,
		Executable: entry,
		Args:       remote.WorkerArguments(),
		ClientHome: newHome,
		WorkDir:    newHome,
		LogPath:    filepath.Join(newHome, "worker.log"),
	}); err != nil || !recheck.Found || recheck.Changed || recheck.PreviousSchema != 2 {
		t.Fatalf("schema 2 recheck: %+v %v", recheck, err)
	}
	if !result.Changed || !result.Restarted || !strings.Contains(result.Stopped, "4242") {
		t.Fatalf("result=%+v", result)
	}
	if st, _ := remote.InspectWorker(oldHome); st.Run == remote.WorkerRunning {
		t.Fatalf("old home worker still running: %+v", st)
	}
	if st, _ := remote.InspectWorker(newHome); st.Run != remote.WorkerRunning || !st.Record.Managed {
		t.Fatalf("new home worker status=%+v", st)
	}
}

func TestInstallSystemdEnsureLogFailureKeepsRunningUnmanagedWorker(t *testing.T) {
	h := newWorkerHost(t)
	h.hold(false)

	errPerm := errors.New("permission denied")
	savedOpen := openAppendLog
	t.Cleanup(func() { openAppendLog = savedOpen })
	openAppendLog = func(string, string) (*fs.AppendFile, error) {
		return nil, errPerm
	}

	_, err := Install(t.Context(), svcinstall.KindWorker, ServerOptions{})
	if !errors.Is(err, errPerm) {
		t.Fatalf("err=%v want %v", err, errPerm)
	}
	if _, found, readErr := remote.ReadWorkerStopRequest(h.home); readErr != nil || found {
		t.Fatalf("stop request written on ensureLog failure: found=%v err=%v", found, readErr)
	}
	if st, err := remote.InspectWorker(h.home); err != nil || st.Run != remote.WorkerRunning {
		t.Fatalf("unmanaged worker did not keep lock: st=%+v err=%v", st, err)
	}
}

func TestInstallWindowsSchema1CrossPathEnsureLogFailureKeepsOldProcessesRunning(t *testing.T) {
	t.Run("worker", func(t *testing.T) {
		oldHome := filepath.Join(t.TempDir(), "old-client")
		newHome := filepath.Join(t.TempDir(), "new-client")
		t.Setenv(config.EnvClientHome, newHome)
		t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))
		t.Setenv("KANDER_MANAGED", "")

		savedEntry, savedPackaged, savedOpen := globalEntry, packaged, openAppendLog
		t.Cleanup(func() { globalEntry, packaged, openAppendLog = savedEntry, savedPackaged, savedOpen })
		packaged = func() bool { return false }

		entry := filepath.Join(t.TempDir(), "kander.exe")
		if err := os.WriteFile(entry, []byte("binary"), 0o755); err != nil {
			t.Fatal(err)
		}
		globalEntry = func() (string, error) { return entry, nil }

		if err := os.MkdirAll(oldHome, 0o700); err != nil {
			t.Fatal(err)
		}
		lockFile, err := fs.OpenLockFile(oldHome, filepath.Join(oldHome, remote.WorkerLockName))
		if err != nil {
			t.Fatal(err)
		}
		lock, taken, err := fs.TryLockExclusive(lockFile)
		if err != nil || !taken {
			_ = lockFile.Close()
			t.Fatalf("worker.lock: %v %v", taken, err)
		}
		t.Cleanup(func() {
			_ = lock.Unlock()
			_ = lockFile.Close()
		})
		if err := remote.WriteWorkerRecord(oldHome, remote.WorkerRecord{Version: "2.0.0-beta.30", PID: 4242, Executable: entry, Managed: false}); err != nil {
			t.Fatal(err)
		}

		legacyMarker, err := json.Marshal(struct {
			Schema int `json:"schema"`
			svcinstall.Spec
		}{
			Schema: 1,
			Spec: svcinstall.Spec{
				Kind:       svcinstall.KindWorker,
				Executable: entry,
				Args:       remote.WorkerArguments(),
				ClientHome: oldHome,
				WorkDir:    oldHome,
				LogPath:    filepath.Join(oldHome, "worker.log"),
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		registered := []byte("<?xml version=\"1.0\" encoding=\"UTF-16\"?>\n<Task><RegistrationInfo><Description>Kander worker. kander-service: " + string(legacyMarker) + "</Description></RegistrationInfo></Task>\n")
		var mutated atomic.Bool
		svcinstall.UseForTest(t, svcinstall.TestPlatform{
			GOOS: "windows",
			User: `HOST\alice`,
			Temp: t.TempDir(),
			Run: func(_ context.Context, name string, args ...string) ([]byte, error) {
				line := strings.Join(append([]string{name}, args...), " ")
				if strings.HasPrefix(line, "schtasks /Query /TN kander-worker /XML") {
					return registered, nil
				}
				if strings.HasPrefix(line, "schtasks /Create") || strings.HasPrefix(line, "schtasks /Run") {
					mutated.Store(true)
				}
				return nil, nil
			},
		})

		errPerm := errors.New("access denied")
		openAppendLog = func(string, string) (*fs.AppendFile, error) {
			return nil, errPerm
		}

		_, err = Install(t.Context(), svcinstall.KindWorker, ServerOptions{})
		if !errors.Is(err, errPerm) {
			t.Fatalf("err=%v want %v", err, errPerm)
		}
		if mutated.Load() {
			t.Fatal("task was mutated despite ensureLog failure")
		}
		if _, found, readErr := remote.ReadWorkerStopRequest(oldHome); readErr != nil || found {
			t.Fatalf("old worker received stop request: found=%v err=%v", found, readErr)
		}
		if st, err := remote.InspectWorker(oldHome); err != nil || st.Run != remote.WorkerRunning {
			t.Fatalf("old worker did not stay running: st=%+v err=%v", st, err)
		}
	})

	t.Run("server", func(t *testing.T) {
		oldData := filepath.Join(t.TempDir(), "old-data")
		newData := filepath.Join(t.TempDir(), "new-data")
		if err := os.MkdirAll(oldData, 0o700); err != nil {
			t.Fatal(err)
		}
		t.Setenv(config.EnvClientHome, filepath.Join(t.TempDir(), "client"))
		t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))
		t.Setenv("KANDER_MANAGED", "")

		savedEntry, savedPackaged, savedOpen := globalEntry, packaged, openAppendLog
		t.Cleanup(func() { globalEntry, packaged, openAppendLog = savedEntry, savedPackaged, savedOpen })
		packaged = func() bool { return false }

		entry := filepath.Join(t.TempDir(), "kander.exe")
		if err := os.WriteFile(entry, []byte("binary"), 0o755); err != nil {
			t.Fatal(err)
		}
		globalEntry = func() (string, error) { return entry, nil }

		var stopCalled atomic.Bool
		oldSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			switch req.URL.Path {
			case "/api/v1/server":
				_ = json.NewEncoder(w).Encode(api.ServerInfo{DataDir: oldData, PID: 777})
			case "/api/v1/health":
				_ = json.NewEncoder(w).Encode(api.Health{Ready: true})
			case "/api/v1/server/shutdown":
				stopCalled.Store(true)
				w.WriteHeader(http.StatusAccepted)
			}
		}))
		t.Cleanup(oldSrv.Close)
		if err := fs.WriteTextAtomic(oldData, filepath.Join(oldData, api.AdminTokenFile), `{"token":"`+strings.Repeat("a", 64)+`"}`, false); err != nil {
			t.Fatal(err)
		}
		oldListen := strings.TrimPrefix(oldSrv.URL, "http://")
		newProbe, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		newListen := newProbe.Addr().String()
		_ = newProbe.Close()

		record, _ := json.Marshal(servicectl.ListenRecord{Listen: oldListen, PID: 777, Managed: false})
		if err := os.WriteFile(filepath.Join(oldData, servicectl.ListenRecordName), record, 0o600); err != nil {
			t.Fatal(err)
		}

		legacyMarker, err := json.Marshal(struct {
			Schema int `json:"schema"`
			svcinstall.Spec
		}{
			Schema: 1,
			Spec: svcinstall.Spec{
				Kind:       svcinstall.KindServer,
				Executable: entry,
				Args:       servicectl.ServerStartArguments(oldData, servicectl.StartOptions{Listen: oldListen, TTL: api.DefaultTTL, Renew: api.DefaultRenewInterval}),
				WorkDir:    oldData,
				LogPath:    filepath.Join(oldData, "server.log"),
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		registered := []byte("<?xml version=\"1.0\" encoding=\"UTF-16\"?>\n<Task><RegistrationInfo><Description>Kander server. kander-service: " + string(legacyMarker) + "</Description></RegistrationInfo></Task>\n")
		var mutated atomic.Bool
		svcinstall.UseForTest(t, svcinstall.TestPlatform{
			GOOS: "windows",
			User: `HOST\alice`,
			Temp: t.TempDir(),
			Run: func(_ context.Context, name string, args ...string) ([]byte, error) {
				line := strings.Join(append([]string{name}, args...), " ")
				if strings.HasPrefix(line, "schtasks /Query /TN kander-server /XML") {
					return registered, nil
				}
				if strings.HasPrefix(line, "schtasks /Create") || strings.HasPrefix(line, "schtasks /Run") {
					mutated.Store(true)
				}
				return nil, nil
			},
		})

		errPerm := errors.New("access denied")
		openAppendLog = func(string, string) (*fs.AppendFile, error) {
			return nil, errPerm
		}

		_, err = Install(t.Context(), svcinstall.KindServer, ServerOptions{Listen: newListen, DataDir: newData, TTL: api.DefaultTTL, Renew: api.DefaultRenewInterval})
		if !errors.Is(err, errPerm) {
			t.Fatalf("err=%v want %v", err, errPerm)
		}
		if stopCalled.Load() {
			t.Fatal("old server received shutdown request despite ensureLog failure")
		}
		if mutated.Load() {
			t.Fatal("server task was mutated despite ensureLog failure")
		}
		if info, err := servicectl.Info(t.Context(), oldSrv.URL); err != nil || info.PID != 777 {
			t.Fatalf("old server did not stay reachable: info=%+v err=%v", info, err)
		}
	})
}

func TestWindowsFailedRegistrationPreservesDetachedWorker(t *testing.T) {
	h := newWorkerHost(t)
	h.hold(false)
	denied := errors.New("access denied")
	svcinstall.UseForTest(t, svcinstall.TestPlatform{GOOS: "windows", User: "alice", Temp: t.TempDir(), Run: func(_ context.Context, _ string, args ...string) ([]byte, error) {
		if args[0] == "/Create" {
			return nil, denied
		}
		if args[0] == "/Query" && args[1] == "/TN" {
			return nil, os.ErrNotExist
		}
		return nil, nil
	}})
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	if _, err := Install(ctx, svcinstall.KindWorker, ServerOptions{}); !errors.Is(err, denied) {
		t.Fatalf("install: %v", err)
	}
	if _, found, err := remote.ReadWorkerStopRequest(h.home); found || err != nil {
		t.Fatalf("unexpected stop: %v %v", found, err)
	}
}
