package remote

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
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
