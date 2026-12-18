package remote

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/servicectl"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/version"
)

func TestSessionOpenStartupWaitOutlivesDeadlineAndRefreshesBudget(t *testing.T) {
	t.Run("self-start outlives short deadline and refreshes subsequent budget", func(t *testing.T) {
		cfg, available, _, _ := serverGateFixture(t)
		createBoard(t, cfg)
		serverTerminal = func() bool { return false }

		shortCtx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
		defer cancel()
		startLocalServer = func(ctx context.Context, o servicectl.StartOptions) (api.ServerInfo, error) {
			testassert.Nil(t, ctx.Err(), "start context must not inherit expired deadline")
			<-shortCtx.Done()
			time.Sleep(20 * time.Millisecond)
			testassert.Nil(t, ctx.Err(), "start context must stay alive past caller deadline")
			available.Store(true)
			return api.ServerInfo{}, nil
		}
		s, err := Open(shortCtx, cfg, t.TempDir())
		testassert.NoErr(t, err)
		testassert.ErrIs(t, shortCtx.Err(), context.DeadlineExceeded, "caller deadline should have elapsed during wait")
		testassert.True(t, s.afterQuestion, "self-start must enable fresh OperationContext budget")
		opCtx, opCancel := s.OperationContext(shortCtx)
		defer opCancel()
		testassert.Nil(t, opCtx.Err(), "subsequent OperationContext must have fresh budget")
	})

	t.Run("held lock with starting progress waits without starting and refreshes budget", func(t *testing.T) {
		cfg, available, _, _ := serverGateFixture(t)
		dir := createBoard(t, cfg)
		starts := countStarts()

		lockFile, err := fs.OpenLockFile(dir, filepath.Join(dir, servicectl.DataLockName))
		testassert.NoErr(t, err)
		defer lockFile.Close()
		lock, err := fs.LockExclusive(lockFile)
		testassert.NoErr(t, err)
		defer lock.Unlock()

		now := time.Now().UTC().Format(time.RFC3339Nano)
		prog := servicectl.StartupProgress{
			Schema: 1, PID: 123, StartedAt: now, UpdatedAt: now,
			Step: servicectl.StartupStepProjects, ProjectIndex: 1, ProjectTotal: 1, Project: "gate",
		}
		raw, err := json.Marshal(prog)
		testassert.NoErr(t, err)
		testassert.NoErr(t, fs.WriteTextAtomicPrivate(dir, filepath.Join(dir, servicectl.StartupProgressName), string(raw)+"\n", true))

		shortCtx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
		defer cancel()
		oldWait := waitLocalServer
		t.Cleanup(func() { waitLocalServer = oldWait })
		var waited atomic.Int32
		waitLocalServer = func(ctx context.Context, gotDir, gotTarget string, gotProg servicectl.StartupProgress) (api.ServerInfo, error) {
			waited.Add(1)
			testassert.Eq(t, gotDir, dir, "data dir")
			testassert.Eq(t, gotProg.Project, "gate", "progress project")
			<-shortCtx.Done()
			time.Sleep(20 * time.Millisecond)
			testassert.Nil(t, ctx.Err(), "wait context must ignore caller deadline")
			available.Store(true)
			return api.ServerInfo{}, nil
		}

		s, err := Open(shortCtx, cfg, t.TempDir())
		testassert.NoErr(t, err)
		testassert.ErrIs(t, shortCtx.Err(), context.DeadlineExceeded, "caller deadline should have elapsed during wait")
		testassert.Eq(t, starts.Load(), int32(0), "must not start a second server when lock held and starting")
		testassert.Eq(t, waited.Load(), int32(1), "must wait for starting server")
		testassert.True(t, s.afterQuestion, "waiting for starting server must refresh subsequent operation budget")
		opCtx, opCancel := s.OperationContext(shortCtx)
		defer opCancel()
		testassert.Nil(t, opCtx.Err(), "subsequent OperationContext must have fresh budget")
	})

	t.Run("version mismatch restart outlives short caller deadline", func(t *testing.T) {
		cfg, available, v, _ := serverGateFixture(t)
		available.Store(true)
		v.ServerVersion = "old-version"
		serverPromptInput = strings.NewReader("y\n")
		restartLocalServer = func(ctx context.Context, target string) (api.ServerInfo, error) {
			time.Sleep(80 * time.Millisecond)
			testassert.Nil(t, ctx.Err(), "restart context must not be cut off")
			v.ServerVersion = version.String()
			return api.ServerInfo{}, nil
		}

		shortCtx, cancel := context.WithTimeout(t.Context(), 30*time.Millisecond)
		defer cancel()
		prompted, err := prepareServer(shortCtx, gateClient(t, cfg), cfg)
		testassert.NoErr(t, err)
		testassert.True(t, prompted, "restart should mark prompted")
	})

	t.Run("explicit cancellation cancels startup wait", func(t *testing.T) {
		cfg, _, _, _ := serverGateFixture(t)
		createBoard(t, cfg)
		serverTerminal = func() bool { return false }
		ctx, cancel := context.WithCancel(t.Context())
		startLocalServer = func(startCtx context.Context, _ servicectl.StartOptions) (api.ServerInfo, error) {
			cancel()
			<-startCtx.Done()
			return api.ServerInfo{}, startCtx.Err()
		}
		_, err := prepareServer(ctx, gateClient(t, cfg), cfg)
		testassert.ErrIs(t, err, context.Canceled, "explicit cancellation must cancel startup wait")
	})

	t.Run("parent signal cancellation cancels startup wait after probe timeout expires", func(t *testing.T) {
		cfg, _, _, _ := serverGateFixture(t)
		createBoard(t, cfg)
		serverTerminal = func() bool { return false }

		sigCtx, sigCancel := context.WithCancel(t.Context())
		defer sigCancel()
		timeoutCtx, timeoutCancel := context.WithTimeout(sigCtx, 2*time.Second)
		defer timeoutCancel()
		openCtx := servicectl.WithCancelParent(timeoutCtx, sigCtx)

		startLocalServer = func(startCtx context.Context, _ servicectl.StartOptions) (api.ServerInfo, error) {
			<-timeoutCtx.Done()
			time.Sleep(20 * time.Millisecond)
			testassert.Nil(t, startCtx.Err(), "startup wait must survive probe deadline")
			sigCancel()
			select {
			case <-startCtx.Done():
				return api.ServerInfo{}, startCtx.Err()
			case <-time.After(time.Second):
				t.Fatal("startup wait did not receive parent signal cancellation after deadline")
				return api.ServerInfo{}, nil
			}
		}

		_, err := Open(openCtx, cfg, t.TempDir())
		testassert.ErrIs(t, err, context.Canceled, "parent signal cancellation after deadline must cancel Open")
	})
}

func TestHeldLockGraceDuringSelfStart(t *testing.T) {
	withGrace := func(t *testing.T, grace, poll time.Duration) {
		t.Helper()
		oldGrace, oldPoll := lockHeldGrace, lockHeldPollInterval
		lockHeldGrace, lockHeldPollInterval = grace, poll
		t.Cleanup(func() { lockHeldGrace, lockHeldPollInterval = oldGrace, oldPoll })
	}

	writeProgress := func(t *testing.T, dir string, p servicectl.StartupProgress) {
		t.Helper()
		raw, err := json.Marshal(p)
		testassert.NoErr(t, err)
		testassert.NoErr(t, fs.WriteTextAtomicPrivate(dir, filepath.Join(dir, servicectl.StartupProgressName), string(raw)+"\n", true))
	}

	t.Run("stale ready progress transitions to new non-final progress and waits", func(t *testing.T) {
		cfg, _, _, _ := serverGateFixture(t)
		withGrace(t, 2*time.Second, 20*time.Millisecond)
		dir := createBoard(t, cfg)
		starts := countStarts()

		var available atomic.Bool
		var versionProbes atomic.Int32
		v := api.VersionInfo{Protocol: api.ProtocolVersion, MinProtocol: api.MinProtocolVersion, ServerVersion: version.String()}
		hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !available.Load() {
				if r.URL.Path == "/api/v1/version" && versionProbes.Add(1) == 2 {
					now := time.Now().UTC().Format(time.RFC3339Nano)
					writeProgress(t, dir, servicectl.StartupProgress{
						Schema: 1, PID: 124, StartedAt: now, UpdatedAt: now,
						Step: servicectl.StartupStepProjects, ProjectIndex: 1, ProjectTotal: 1, Project: "gate",
					})
				}
				conn, _, _ := w.(http.Hijacker).Hijack()
				conn.Close()
				return
			}
			switch r.URL.Path {
			case "/api/v1/version":
				_ = json.NewEncoder(w).Encode(v)
			case "/api/v1/projects":
				_ = json.NewEncoder(w).Encode(api.Project{ID: api.ProjectID("gate"), Name: "gate"})
			default:
				http.NotFound(w, r)
			}
		}))
		t.Cleanup(hs.Close)
		cfg.Server.URL = hs.URL

		lockFile, err := fs.OpenLockFile(dir, filepath.Join(dir, servicectl.DataLockName))
		testassert.NoErr(t, err)
		defer lockFile.Close()
		lock, err := fs.LockExclusive(lockFile)
		testassert.NoErr(t, err)
		defer lock.Unlock()

		old := time.Now().UTC().Add(-time.Minute).Format(time.RFC3339Nano)
		writeProgress(t, dir, servicectl.StartupProgress{
			Schema: 1, PID: 10, StartedAt: old, UpdatedAt: old, Step: servicectl.StartupStepReady,
		})

		oldWait := waitLocalServer
		t.Cleanup(func() { waitLocalServer = oldWait })
		var waited atomic.Int32
		waitLocalServer = func(ctx context.Context, gotDir, gotTarget string, gotProg servicectl.StartupProgress) (api.ServerInfo, error) {
			waited.Add(1)
			testassert.Eq(t, gotDir, dir, "data dir")
			testassert.Eq(t, gotProg.Project, "gate", "progress project")
			available.Store(true)
			return api.ServerInfo{}, nil
		}

		prompted, err := prepareServer(t.Context(), gateClient(t, cfg), cfg)
		testassert.NoErr(t, err)
		testassert.True(t, prompted, "waiting for starting server must mark prompted")
		testassert.True(t, versionProbes.Load() >= 2, "must observe stale ready before new progress is written, probes=%d", versionProbes.Load())
		testassert.Eq(t, starts.Load(), int32(0), "must not start a second server")
		testassert.Eq(t, waited.Load(), int32(1), "must wait for new starting server")
	})

	t.Run("held lock ready during grace refreshes operation budget after caller deadline", func(t *testing.T) {
		cfg, available, _, _ := serverGateFixture(t)
		withGrace(t, 2*time.Second, 20*time.Millisecond)
		dir := createBoard(t, cfg)
		starts := countStarts()

		lockFile, err := fs.OpenLockFile(dir, filepath.Join(dir, servicectl.DataLockName))
		testassert.NoErr(t, err)
		defer lockFile.Close()
		lock, err := fs.LockExclusive(lockFile)
		testassert.NoErr(t, err)
		defer lock.Unlock()

		shortCtx, cancel := context.WithTimeout(t.Context(), 1500*time.Millisecond)
		defer cancel()
		go func() {
			<-shortCtx.Done()
			time.Sleep(20 * time.Millisecond)
			available.Store(true)
		}()

		s, err := Open(shortCtx, cfg, t.TempDir())
		testassert.NoErr(t, err)
		testassert.ErrIs(t, shortCtx.Err(), context.DeadlineExceeded, "caller deadline should have elapsed during grace wait")
		testassert.Eq(t, starts.Load(), int32(0), "must not start a second server")
		testassert.True(t, s.afterQuestion, "LockHeldReady must refresh subsequent operation budget")
		opCtx, opCancel := s.OperationContext(shortCtx)
		defer opCancel()
		testassert.Nil(t, opCtx.Err(), "subsequent OperationContext must have fresh budget")
	})

	t.Run("held lock released during grace proceeds to self-start", func(t *testing.T) {
		cfg, _, _, _ := serverGateFixture(t)
		withGrace(t, 2*time.Second, 20*time.Millisecond)
		dir := createBoard(t, cfg)
		starts := countStarts()

		lockFile, err := fs.OpenLockFile(dir, filepath.Join(dir, servicectl.DataLockName))
		testassert.NoErr(t, err)
		defer lockFile.Close()
		lock, err := fs.LockExclusive(lockFile)
		testassert.NoErr(t, err)
		unlocked := make(chan struct{})
		time.AfterFunc(50*time.Millisecond, func() {
			_ = lock.Unlock()
			close(unlocked)
		})
		defer func() { <-unlocked }()

		_, err = prepareServer(t.Context(), gateClient(t, cfg), cfg)
		testassert.NoErr(t, err)
		testassert.Eq(t, starts.Load(), int32(1), "must start server once lock is released")
	})

	t.Run("held lock with stale ready progress and no readiness fails after grace with server_lock_held", func(t *testing.T) {
		cfg, _, _, _ := serverGateFixture(t)
		withGrace(t, 80*time.Millisecond, 20*time.Millisecond)
		dir := createBoard(t, cfg)
		starts := countStarts()

		lockPath := filepath.Join(dir, servicectl.DataLockName)
		lockFile, err := fs.OpenLockFile(dir, lockPath)
		testassert.NoErr(t, err)
		defer lockFile.Close()
		lock, err := fs.LockExclusive(lockFile)
		testassert.NoErr(t, err)
		defer lock.Unlock()

		old := time.Now().UTC().Add(-time.Minute).Format(time.RFC3339Nano)
		writeProgress(t, dir, servicectl.StartupProgress{
			Schema: 1, PID: 10, StartedAt: old, UpdatedAt: old, Step: servicectl.StartupStepReady,
		})

		started := time.Now()
		_, err = prepareServer(t.Context(), gateClient(t, cfg), cfg)
		testassert.Err(t, err)
		var failure *command.Failure
		testassert.True(t, errors.As(err, &failure) && failure.Code == CodeUnreachable, "expected unreachable failure, got %v", err)
		testassert.Contains(t, err.Error(), config.Text("remote.server_lock_held", lockPath))
		testassert.Eq(t, starts.Load(), int32(0), "must not start server")
		testassert.True(t, time.Since(started) >= 60*time.Millisecond, "must wait for grace, elapsed=%v", time.Since(started))
	})

	t.Run("context cancellation during held lock grace returns canceled immediately", func(t *testing.T) {
		cfg, _, _, _ := serverGateFixture(t)
		dir := createBoard(t, cfg)
		starts := countStarts()

		lockFile, err := fs.OpenLockFile(dir, filepath.Join(dir, servicectl.DataLockName))
		testassert.NoErr(t, err)
		defer lockFile.Close()
		lock, err := fs.LockExclusive(lockFile)
		testassert.NoErr(t, err)
		defer lock.Unlock()

		ctx, cancel := context.WithCancel(t.Context())
		time.AfterFunc(40*time.Millisecond, cancel)

		started := time.Now()
		_, err = prepareServer(ctx, gateClient(t, cfg), cfg)
		testassert.ErrIs(t, err, context.Canceled, "must return context.Canceled")
		testassert.Eq(t, starts.Load(), int32(0), "must not start server")
		testassert.True(t, time.Since(started) < time.Second, "must cancel immediately, elapsed=%v", time.Since(started))
	})
}
