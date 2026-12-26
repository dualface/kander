package servicecmd

import (
	"context"
	"encoding/json"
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
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/servicectl"
	"github.com/dualface/kander/v2/internal/svcinstall"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestInstallServerStartupWaitOutlivesDeadlineAndRefreshesLinger(t *testing.T) {
	h := newWorkerHost(t)
	readyTimeout = 20 * time.Millisecond

	probe, err := net.Listen("tcp", "127.0.0.1:0")
	testassert.NoErr(t, err)
	listen := probe.Addr().String()
	probe.Close()

	base := t.TempDir()
	t.Chdir(base)
	data := filepath.Join(base, "data")
	testassert.NoErr(t, os.MkdirAll(data, 0o700))

	shortCtx, cancel := context.WithTimeout(t.Context(), 120*time.Millisecond)
	defer cancel()

	var (
		mu             sync.Mutex
		server         *httptest.Server
		lockFile       *os.File
		lock           *fs.ExclusiveLock
		lingerCtxAlive atomic.Bool
		progressCalls  atomic.Int32
	)
	t.Cleanup(func() {
		mu.Lock()
		defer mu.Unlock()
		if server != nil {
			server.Close()
		}
		if lock != nil {
			_ = lock.Unlock()
		}
		if lockFile != nil {
			_ = lockFile.Close()
		}
	})

	run := h.run
	svcinstall.UseForTest(t, svcinstall.TestPlatform{GOOS: "linux", Dir: h.unitDir, User: "alice", Run: func(ctx context.Context, name string, args ...string) ([]byte, error) {
		joined := strings.Join(args, " ")
		if joined == "--user start kander-server.service" {
			f, err := fs.OpenLockFile(data, filepath.Join(data, servicectl.DataLockName))
			if err != nil {
				return nil, err
			}
			lk, err := fs.LockExclusive(f)
			if err != nil {
				_ = f.Close()
				return nil, err
			}
			mu.Lock()
			lockFile, lock = f, lk
			mu.Unlock()

			now := time.Now().UTC().Format(time.RFC3339Nano)
			prog, _ := json.Marshal(servicectl.StartupProgress{
				Schema: 1, PID: 101, StartedAt: now, UpdatedAt: now,
				Step: servicectl.StartupStepProjects, ProjectIndex: 1, ProjectTotal: 1, Project: "slow",
			})
			_ = fs.WriteTextAtomicPrivate(data, filepath.Join(data, servicectl.StartupProgressName), string(prog)+"\n", true)

			go func() {
				<-shortCtx.Done()
				time.Sleep(40 * time.Millisecond)
				l, err := net.Listen("tcp", listen)
				if err != nil {
					return
				}
				srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
					switch req.URL.Path {
					case "/api/v1/server":
						_ = json.NewEncoder(w).Encode(api.ServerInfo{DataDir: data, PID: 101})
					case "/api/v1/health":
						_ = json.NewEncoder(w).Encode(api.Health{Ready: true})
					}
				}))
				srv.Listener.Close()
				srv.Listener = l
				srv.Start()
				mu.Lock()
				server = srv
				mu.Unlock()
				record, _ := json.Marshal(servicectl.ListenRecord{Listen: listen, PID: 101, Managed: true})
				_ = os.WriteFile(filepath.Join(data, servicectl.ListenRecordName), record, 0o600)
				doneProg, _ := json.Marshal(servicectl.StartupProgress{
					Schema: 1, PID: 101, StartedAt: now, UpdatedAt: time.Now().UTC().Format(time.RFC3339Nano),
					Step:     servicectl.StartupStepReady,
					Migrated: []servicectl.StartupMigratedProject{{Project: "slow", Cards: 1, Files: 2, Seconds: 1}},
				})
				_ = fs.WriteTextAtomicPrivate(data, filepath.Join(data, servicectl.StartupProgressName), string(doneProg)+"\n", true)
			}()
			return nil, nil
		}
		if name == "loginctl" {
			lingerCtxAlive.Store(ctx.Err() == nil)
		}
		return run(ctx, name, args...)
	}})

	result, err := Install(shortCtx, svcinstall.KindServer, ServerOptions{
		Listen:  listen,
		DataDir: "data",
		TTL:     2 * time.Minute,
		Renew:   20 * time.Second,
		Progress: func(p servicectl.StartupProgress) {
			if p.Project == "slow" || (p.Step == servicectl.StartupStepReady && len(p.Migrated) == 1 && p.Migrated[0].Project == "slow") {
				progressCalls.Add(1)
			}
		},
	})
	testassert.NoErr(t, err)
	testassert.ErrIs(t, shortCtx.Err(), context.DeadlineExceeded, "caller deadline must have expired during startup wait")
	testassert.True(t, lingerCtxAlive.Load(), "Linger check must receive a fresh non-expired context")
	testassert.Eq(t, result.Linger, "no", "linger status")
	testassert.True(t, progressCalls.Load() >= 1, "Progress callback must be invoked during server startup")
}

func startFakeServer(t *testing.T, listen, data string, pid int, managed bool, onShutdown func()) *httptest.Server {
	t.Helper()
	l, err := net.Listen("tcp", listen)
	testassert.NoErr(t, err)
	var srv *httptest.Server
	srv = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		switch req.URL.Path {
		case "/api/v1/server":
			_ = json.NewEncoder(w).Encode(api.ServerInfo{DataDir: data, PID: pid, Listen: listen, URL: "http://" + listen})
		case "/api/v1/health":
			_ = json.NewEncoder(w).Encode(api.Health{Ready: true})
		case "/api/v1/server/shutdown":
			w.WriteHeader(http.StatusAccepted)
			if onShutdown != nil {
				go onShutdown()
			}
		}
	}))
	srv.Listener.Close()
	srv.Listener = l
	srv.Start()
	record, err := json.Marshal(servicectl.ListenRecord{Listen: listen, PID: pid, Managed: managed})
	testassert.NoErr(t, err)
	testassert.NoErr(t, os.WriteFile(filepath.Join(data, servicectl.ListenRecordName), record, 0o600))
	return srv
}

func TestInstallServerHandsOffFromMigratingDetachedServerToManagedService(t *testing.T) {
	h := newWorkerHost(t)

	probe, err := net.Listen("tcp", "127.0.0.1:0")
	testassert.NoErr(t, err)
	listen := probe.Addr().String()
	probe.Close()

	base := t.TempDir()
	t.Chdir(base)
	data := filepath.Join(base, "data")
	testassert.NoErr(t, os.MkdirAll(data, 0o700))
	tokenDoc, _ := json.Marshal(struct {
		Token string `json:"token"`
	}{Token: strings.Repeat("a", 64)})
	testassert.NoErr(t, os.WriteFile(filepath.Join(data, api.AdminTokenFile), tokenDoc, 0o600))

	f, err := fs.OpenLockFile(data, filepath.Join(data, servicectl.DataLockName))
	testassert.NoErr(t, err)
	lk, err := fs.LockExclusive(f)
	testassert.NoErr(t, err)

	var (
		mu              sync.Mutex
		detachedSrv     *httptest.Server
		managedSrv      *httptest.Server
		detachedStopped atomic.Bool
		startWhileWait  atomic.Bool
		detachedReady   atomic.Bool
		startOnce       sync.Once
	)
	unlockDetached := func() {
		mu.Lock()
		defer mu.Unlock()
		if detachedSrv != nil {
			detachedSrv.Close()
			detachedSrv = nil
		}
		if lk != nil {
			_ = lk.Unlock()
			lk = nil
		}
		if f != nil {
			_ = f.Close()
			f = nil
		}
	}
	t.Cleanup(func() {
		unlockDetached()
		mu.Lock()
		defer mu.Unlock()
		if managedSrv != nil {
			managedSrv.Close()
		}
	})

	now := time.Now().UTC().Format(time.RFC3339Nano)
	prog, _ := json.Marshal(servicectl.StartupProgress{
		Schema: 1, PID: 202, StartedAt: now, UpdatedAt: now,
		Step: servicectl.StartupStepProjects, ProjectIndex: 1, ProjectTotal: 1, Project: "detached-mig",
	})
	testassert.NoErr(t, fs.WriteTextAtomicPrivate(data, filepath.Join(data, servicectl.StartupProgressName), string(prog)+"\n", true))

	run := h.run
	svcinstall.UseForTest(t, svcinstall.TestPlatform{GOOS: "linux", Dir: h.unitDir, User: "alice", Run: func(ctx context.Context, name string, args ...string) ([]byte, error) {
		if strings.Join(args, " ") == "--user start kander-server.service" {
			if !detachedReady.Load() {
				startWhileWait.Store(true)
			}
			srv := startFakeServer(t, listen, data, 303, true, nil)
			mu.Lock()
			managedSrv = srv
			mu.Unlock()
			doneProg, _ := json.Marshal(servicectl.StartupProgress{
				Schema: 1, PID: 303, StartedAt: time.Now().UTC().Format(time.RFC3339Nano), UpdatedAt: time.Now().UTC().Format(time.RFC3339Nano),
				Step: servicectl.StartupStepReady,
			})
			_ = fs.WriteTextAtomicPrivate(data, filepath.Join(data, servicectl.StartupProgressName), string(doneProg)+"\n", true)
			return nil, nil
		}
		return run(ctx, name, args...)
	}})

	result, err := Install(t.Context(), svcinstall.KindServer, ServerOptions{
		Listen:  listen,
		DataDir: "data",
		TTL:     2 * time.Minute,
		Renew:   20 * time.Second,
		Progress: func(servicectl.StartupProgress) {
			startOnce.Do(func() {
				go func() {
					srv := startFakeServer(t, listen, data, 202, false, func() {
						detachedStopped.Store(true)
						unlockDetached()
					})
					mu.Lock()
					detachedSrv = srv
					mu.Unlock()
					detachedReady.Store(true)
					doneProg, _ := json.Marshal(servicectl.StartupProgress{
						Schema: 1, PID: 202, StartedAt: now, UpdatedAt: time.Now().UTC().Format(time.RFC3339Nano),
						Step: servicectl.StartupStepReady,
					})
					_ = fs.WriteTextAtomicPrivate(data, filepath.Join(data, servicectl.StartupProgressName), string(doneProg)+"\n", true)
				}()
			})
		},
	})
	testassert.NoErr(t, err)
	testassert.False(t, startWhileWait.Load(), "service manager must not start while detached server is migrating")
	testassert.True(t, detachedStopped.Load(), "detached server must be stopped after migration finishes")
	testassert.Contains(t, result.Stopped, "202")
	st := Inspect(t.Context(), []svcinstall.Kind{svcinstall.KindServer})[0]
	testassert.True(t, st.Running && st.Managed && st.PID == 303, "expected managed service pid 303, got %+v", st)
}

func TestInstallServerWaitsForMigratingManagedServerWithoutDoubleStart(t *testing.T) {
	h := newWorkerHost(t)

	probe, err := net.Listen("tcp", "127.0.0.1:0")
	testassert.NoErr(t, err)
	listen := probe.Addr().String()
	probe.Close()

	base := t.TempDir()
	t.Chdir(base)
	data := filepath.Join(base, "data")
	testassert.NoErr(t, os.MkdirAll(data, 0o700))

	opts := ServerOptions{Listen: listen, DataDir: "data", TTL: 2 * time.Minute, Renew: 20 * time.Second}
	s, err := spec(svcinstall.KindServer, opts)
	testassert.NoErr(t, err)
	prepared, err := svcinstall.Prepare(t.Context(), s)
	testassert.NoErr(t, err)
	testassert.NoErr(t, prepared.Write(t.Context()))
	h.commands()

	f, err := fs.OpenLockFile(data, filepath.Join(data, servicectl.DataLockName))
	testassert.NoErr(t, err)
	defer f.Close()
	lk, err := fs.LockExclusive(f)
	testassert.NoErr(t, err)
	defer lk.Unlock()

	now := time.Now().UTC().Format(time.RFC3339Nano)
	prog, _ := json.Marshal(servicectl.StartupProgress{
		Schema: 1, PID: 202, StartedAt: now, UpdatedAt: now,
		Step: servicectl.StartupStepProjects, ProjectIndex: 1, ProjectTotal: 1, Project: "existing",
	})
	testassert.NoErr(t, fs.WriteTextAtomicPrivate(data, filepath.Join(data, servicectl.StartupProgressName), string(prog)+"\n", true))

	var (
		mu        sync.Mutex
		server    *httptest.Server
		startOnce sync.Once
	)
	t.Cleanup(func() {
		mu.Lock()
		defer mu.Unlock()
		if server != nil {
			server.Close()
		}
	})

	opts.Progress = func(servicectl.StartupProgress) {
		startOnce.Do(func() {
			go func() {
				srv := startFakeServer(t, listen, data, 202, true, nil)
				mu.Lock()
				server = srv
				mu.Unlock()
				doneProg, _ := json.Marshal(servicectl.StartupProgress{
					Schema: 1, PID: 202, StartedAt: now, UpdatedAt: time.Now().UTC().Format(time.RFC3339Nano),
					Step: servicectl.StartupStepReady,
				})
				_ = fs.WriteTextAtomicPrivate(data, filepath.Join(data, servicectl.StartupProgressName), string(doneProg)+"\n", true)
			}()
		})
	}
	_, err = Install(t.Context(), svcinstall.KindServer, opts)
	testassert.NoErr(t, err)
	cmds := h.commands()
	testassert.False(t, slices.Contains(cmds, "systemctl --user start kander-server.service"), "must not start while managed server is migrating: %v", cmds)
	testassert.False(t, slices.Contains(cmds, "systemctl --user restart kander-server.service"), "must not restart unchanged managed server: %v", cmds)
	st := Inspect(t.Context(), []svcinstall.Kind{svcinstall.KindServer})[0]
	testassert.True(t, st.Running && st.Managed && st.PID == 202, "expected managed service pid 202, got %+v", st)
}

func TestInstallServerFailsOnHeldLockWithoutStartingProgress(t *testing.T) {
	for _, tc := range []struct {
		name  string
		write bool
	}{
		{name: "no_progress_file", write: false},
		{name: "ready_progress_file", write: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newWorkerHost(t)
			probe, err := net.Listen("tcp", "127.0.0.1:0")
			testassert.NoErr(t, err)
			listen := probe.Addr().String()
			probe.Close()

			base := t.TempDir()
			t.Chdir(base)
			data := filepath.Join(base, "data")
			testassert.NoErr(t, os.MkdirAll(data, 0o700))

			f, err := fs.OpenLockFile(data, filepath.Join(data, servicectl.DataLockName))
			testassert.NoErr(t, err)
			defer f.Close()
			lk, err := fs.LockExclusive(f)
			testassert.NoErr(t, err)
			defer lk.Unlock()

			if tc.write {
				now := time.Now().UTC().Format(time.RFC3339Nano)
				prog, _ := json.Marshal(servicectl.StartupProgress{
					Schema: 1, PID: 555, StartedAt: now, UpdatedAt: now,
					Step: servicectl.StartupStepReady,
				})
				testassert.NoErr(t, fs.WriteTextAtomicPrivate(data, filepath.Join(data, servicectl.StartupProgressName), string(prog)+"\n", true))
			}

			_, err = Install(t.Context(), svcinstall.KindServer, ServerOptions{
				Listen:  listen,
				DataDir: "data",
				TTL:     2 * time.Minute,
				Renew:   20 * time.Second,
			})
			testassert.NotNil(t, err, "held lock without starting progress must fail")
			testassert.Contains(t, err.Error(), servicectl.DataLockName)
			cmds := h.commands()
			testassert.False(t, slices.Contains(cmds, "systemctl --user start kander-server.service"), "must not start on lock conflict: %v", cmds)
			testassert.False(t, slices.Contains(cmds, "systemctl --user restart kander-server.service"), "must not restart on lock conflict: %v", cmds)
			_, statErr := os.Stat(filepath.Join(h.unitDir, "kander-server.service"))
			testassert.True(t, os.IsNotExist(statErr), "refused install must not write unit file")
		})
	}
}

func TestInstallServerChangedUnitWaitsForMigratingServerBeforeRestart(t *testing.T) {
	h := newWorkerHost(t)
	probeA, err := net.Listen("tcp", "127.0.0.1:0")
	testassert.NoErr(t, err)
	listenA := probeA.Addr().String()
	probeA.Close()

	probeB, err := net.Listen("tcp", "127.0.0.1:0")
	testassert.NoErr(t, err)
	listenB := probeB.Addr().String()
	probeB.Close()

	base := t.TempDir()
	t.Chdir(base)
	data := filepath.Join(base, "data")
	testassert.NoErr(t, os.MkdirAll(data, 0o700))

	oldOpts := ServerOptions{Listen: listenA, DataDir: "data", TTL: 2 * time.Minute, Renew: 20 * time.Second}
	s, err := spec(svcinstall.KindServer, oldOpts)
	testassert.NoErr(t, err)
	prepared, err := svcinstall.Prepare(t.Context(), s)
	testassert.NoErr(t, err)
	testassert.NoErr(t, prepared.Write(t.Context()))
	h.commands()

	f, err := fs.OpenLockFile(data, filepath.Join(data, servicectl.DataLockName))
	testassert.NoErr(t, err)
	lk, err := fs.LockExclusive(f)
	testassert.NoErr(t, err)
	defer func() {
		_ = lk.Unlock()
		_ = f.Close()
	}()

	now := time.Now().UTC().Format(time.RFC3339Nano)
	prog, _ := json.Marshal(servicectl.StartupProgress{
		Schema: 1, PID: 404, StartedAt: now, UpdatedAt: now,
		Step: servicectl.StartupStepProjects, ProjectIndex: 1, ProjectTotal: 1, Project: "upgrading",
	})
	testassert.NoErr(t, fs.WriteTextAtomicPrivate(data, filepath.Join(data, servicectl.StartupProgressName), string(prog)+"\n", true))

	var (
		mu                sync.Mutex
		oldSrv, newSrv    *httptest.Server
		migrationReady    atomic.Bool
		restartBeforeDone atomic.Bool
		startOnce         sync.Once
	)
	t.Cleanup(func() {
		mu.Lock()
		defer mu.Unlock()
		if oldSrv != nil {
			oldSrv.Close()
		}
		if newSrv != nil {
			newSrv.Close()
		}
	})

	run := h.run
	svcinstall.UseForTest(t, svcinstall.TestPlatform{GOOS: "linux", Dir: h.unitDir, User: "alice", Run: func(ctx context.Context, name string, args ...string) ([]byte, error) {
		if strings.Join(args, " ") == "--user restart kander-server.service" {
			if !migrationReady.Load() {
				restartBeforeDone.Store(true)
			}
			mu.Lock()
			if oldSrv != nil {
				oldSrv.Close()
				oldSrv = nil
			}
			mu.Unlock()
			srv := startFakeServer(t, listenB, data, 505, true, nil)
			mu.Lock()
			newSrv = srv
			mu.Unlock()
			doneProg, _ := json.Marshal(servicectl.StartupProgress{
				Schema: 1, PID: 505, StartedAt: time.Now().UTC().Format(time.RFC3339Nano), UpdatedAt: time.Now().UTC().Format(time.RFC3339Nano),
				Step: servicectl.StartupStepReady,
			})
			_ = fs.WriteTextAtomicPrivate(data, filepath.Join(data, servicectl.StartupProgressName), string(doneProg)+"\n", true)
			return nil, nil
		}
		return run(ctx, name, args...)
	}})

	newOpts := ServerOptions{
		Listen:  listenB,
		DataDir: "data",
		TTL:     2 * time.Minute,
		Renew:   20 * time.Second,
		Progress: func(servicectl.StartupProgress) {
			startOnce.Do(func() {
				go func() {
					srv := startFakeServer(t, listenA, data, 404, true, nil)
					mu.Lock()
					oldSrv = srv
					mu.Unlock()
					migrationReady.Store(true)
					doneProg, _ := json.Marshal(servicectl.StartupProgress{
						Schema: 1, PID: 404, StartedAt: now, UpdatedAt: time.Now().UTC().Format(time.RFC3339Nano),
						Step: servicectl.StartupStepReady,
					})
					_ = fs.WriteTextAtomicPrivate(data, filepath.Join(data, servicectl.StartupProgressName), string(doneProg)+"\n", true)
				}()
			})
		},
	}
	res, err := Install(t.Context(), svcinstall.KindServer, newOpts)
	testassert.NoErr(t, err)
	testassert.False(t, restartBeforeDone.Load(), "restart must not run before active migration on previous listen address finishes")
	testassert.True(t, res.Restarted, "changed listen address must restart after migration finishes")
	st := Inspect(t.Context(), []svcinstall.Kind{svcinstall.KindServer})[0]
	testassert.True(t, st.Running && st.Managed && st.PID == 505 && slices.Contains(st.Args, listenB), "expected restarted managed service pid 505 on %s, got %+v", listenB, st)
}
