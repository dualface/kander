package servicecmd

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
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

func TestInstallServerDoesNotStartSecondServerWhenLockHeldAndStarting(t *testing.T) {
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

	now := time.Now().UTC().Format(time.RFC3339Nano)
	prog, _ := json.Marshal(servicectl.StartupProgress{
		Schema: 1, PID: 202, StartedAt: now, UpdatedAt: now,
		Step: servicectl.StartupStepProjects, ProjectIndex: 1, ProjectTotal: 1, Project: "existing",
	})
	testassert.NoErr(t, fs.WriteTextAtomicPrivate(data, filepath.Join(data, servicectl.StartupProgressName), string(prog)+"\n", true))

	var startCalled atomic.Bool
	run := h.run
	svcinstall.UseForTest(t, svcinstall.TestPlatform{GOOS: "linux", Dir: h.unitDir, User: "alice", Run: func(ctx context.Context, name string, args ...string) ([]byte, error) {
		if strings.Join(args, " ") == "--user start kander-server.service" {
			startCalled.Store(true)
		}
		return run(ctx, name, args...)
	}})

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

	_, err = Install(t.Context(), svcinstall.KindServer, ServerOptions{
		Listen:  listen,
		DataDir: "data",
		TTL:     2 * time.Minute,
		Renew:   20 * time.Second,
		Progress: func(servicectl.StartupProgress) {
			startOnce.Do(func() {
				go func() {
					l, err := net.Listen("tcp", listen)
					if err != nil {
						return
					}
					srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
						switch req.URL.Path {
						case "/api/v1/server":
							_ = json.NewEncoder(w).Encode(api.ServerInfo{DataDir: data, PID: 202})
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
	testassert.False(t, startCalled.Load(), "must not start a second server when lock is already held and starting")
}
