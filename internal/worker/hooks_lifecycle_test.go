package worker

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/hooks"
	"github.com/dualface/kander/v2/internal/remote"
)

func TestWorkerHooksRestartPreservesProjectRootForPersistedDueExec(t *testing.T) {
	_, srv := startHookTestServer(t, nil)
	cl, err := client.New(srv.URL, "c-test-restart-root")
	if err != nil {
		t.Fatal(err)
	}
	proj, err := cl.Register(t.Context(), "restart-proj", "")
	if err != nil {
		t.Fatal(err)
	}

	home := t.TempDir()
	projectRoot := t.TempDir()
	if _, err := remote.RegisterProject(home, srv.URL, api.ProjectID("restart-proj"), "restart-proj", projectRoot, time.Now()); err != nil {
		t.Fatal(err)
	}

	hooksDir := filepath.Join(t.TempDir(), "hooks")
	outDir := t.TempDir()
	writeWorkerExecHookFile(t, hooksDir, "persisted-exec", outDir, "project", nil)

	serverKey := hooks.NormalizeServerKey(srv.URL)
	store, err := hooks.OpenStore(filepath.Join(home, hooks.DispatchDBName), time.Now)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.EnsureCursorTail(t.Context(), serverKey, "persisted-exec", "ep-restart", 1); err != nil {
		_ = store.Close()
		t.Fatal(err)
	}
	ev := api.Event{
		EventID:     "ep-restart:2",
		Seq:         2,
		Type:        api.EventTypeTaskCreated,
		ProjectID:   proj.ID,
		ProjectName: "restart-proj",
		TaskID:      "20261215-persisted-task",
		At:          time.Now().UTC(),
	}
	inserted, err := store.IngestBatch(t.Context(), serverKey, "ep-restart", map[string]uint64{"persisted-exec": 2}, []hooks.IngestEntry{{
		HookName:    "persisted-exec",
		Mode:        hooks.ModeExec,
		Event:       ev,
		MaxAttempts: 1,
	}})
	if err != nil || inserted != 1 {
		_ = store.Close()
		t.Fatalf("seed persisted delivery = (%d, %v), want (1, nil)", inserted, err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	serveDone := make(chan error, 1)
	go func() {
		serveDone <- Serve(ctx, Options{
			Home:          home,
			HooksDir:      hooksDir,
			HookEventWait: 50 * time.Millisecond,
			HostRescan:    50 * time.Millisecond,
			Tick:          50 * time.Millisecond,
			Managed:       true,
			Logger:        slog.New(slog.NewTextHandler(io.Discard, nil)),
		})
	}()

	waitForWorkerCondition(t, 10*time.Second, "persisted due exec delivered after restart", func() bool {
		return len(readAllHookCaptures(t, outDir)) >= 1
	})

	caps := readAllHookCaptures(t, outDir)
	gotCWD, _ := filepath.EvalSymlinks(caps[0].CWD)
	wantRoot, _ := filepath.EvalSymlinks(projectRoot)
	if gotCWD != wantRoot {
		t.Fatalf("restarted persisted exec cwd = %q, want %q", gotCWD, wantRoot)
	}

	waitForWorkerCondition(t, 10*time.Second, "persisted delivery settled as succeeded", func() bool {
		snap, snapErr := hooks.InspectReadOnly(t.Context(), filepath.Join(home, hooks.DispatchDBName), hooks.InspectOptions{
			ServerKey: serverKey,
			HookName:  "persisted-exec",
			Limit:     10,
		})
		return snapErr == nil && len(snap.Deliveries) == 1 && snap.Deliveries[0].Status == hooks.DeliveryStatusSucceeded
	})

	cancel()
	if err := <-serveDone; err != nil {
		t.Fatalf("Serve exit: %v", err)
	}
}

func TestWorkerHooksGlobal404AndFilterLimitIsolateStaleProject(t *testing.T) {
	t.Run("stale_project_404_isolated", func(t *testing.T) {
		var global404Hits atomic.Int32
		_, srv := startHookTestServer(t, func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodGet && r.URL.Path == "/api/v1/events" {
					global404Hits.Add(1)
				}
				next.ServeHTTP(w, r)
			})
		})

		cl, err := client.New(srv.URL, "c-test-404")
		if err != nil {
			t.Fatal(err)
		}
		alpha, err := cl.Register(t.Context(), "alpha-live", "")
		if err != nil {
			t.Fatal(err)
		}

		home := t.TempDir()
		if _, err := remote.RegisterProject(home, srv.URL, api.ProjectID("alpha-live"), "alpha-live", t.TempDir(), time.Now()); err != nil {
			t.Fatal(err)
		}
		if _, err := remote.RegisterProject(home, srv.URL, api.ProjectID("ghost-deleted"), "ghost-deleted", t.TempDir(), time.Now()); err != nil {
			t.Fatal(err)
		}

		hooksDir := filepath.Join(t.TempDir(), "hooks")
		outDir := t.TempDir()
		writeWorkerExecHookFile(t, hooksDir, "iso-exec", outDir, "project", nil)

		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		serveDone := make(chan error, 1)
		go func() {
			serveDone <- Serve(ctx, Options{
				Home:          home,
				HooksDir:      hooksDir,
				HookEventWait: 50 * time.Millisecond,
				HostRescan:    50 * time.Millisecond,
				Tick:          50 * time.Millisecond,
				Managed:       true,
				Logger:        slog.New(slog.NewTextHandler(io.Discard, nil)),
			})
		}()

		waitForWorkerCondition(t, 10*time.Second, "fallback initialized after 404 on stale registration", func() bool {
			snap, snapErr := hooks.InspectReadOnly(t.Context(), filepath.Join(home, hooks.DispatchDBName), hooks.InspectOptions{})
			return snapErr == nil && snap.Exists && len(snap.Cursors) >= 1 && global404Hits.Load() >= 1
		})

		if _, err := cl.Project(alpha.ID).NewTask(t.Context(), client.NewKey(), api.NewTask{
			Type: "feature", Slug: "live-1", Title: "Live 1",
		}); err != nil {
			t.Fatal(err)
		}
		waitForWorkerCondition(t, 10*time.Second, "alpha-live event delivered while ghost-deleted isolated", func() bool {
			return len(readAllHookCaptures(t, outDir)) >= 1
		})

		cancel()
		if err := <-serveDone; err != nil {
			t.Fatalf("Serve exit: %v", err)
		}
	})

	t.Run("over_64_projects_bypasses_global_filter_limit", func(t *testing.T) {
		var globalHits atomic.Int32
		_, srv := startHookTestServer(t, func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodGet && r.URL.Path == "/api/v1/events" {
					globalHits.Add(1)
				}
				next.ServeHTTP(w, r)
			})
		})

		cl, err := client.New(srv.URL, "c-test-65")
		if err != nil {
			t.Fatal(err)
		}
		alpha, err := cl.Register(t.Context(), "alpha-65", "")
		if err != nil {
			t.Fatal(err)
		}

		home := t.TempDir()
		if _, err := remote.RegisterProject(home, srv.URL, api.ProjectID("alpha-65"), "alpha-65", t.TempDir(), time.Now()); err != nil {
			t.Fatal(err)
		}
		for i := range api.MaxEventProjectFilters {
			name := fmt.Sprintf("stale-%02d", i)
			if _, err := remote.RegisterProject(home, srv.URL, api.ProjectID(name), name, t.TempDir(), time.Now()); err != nil {
				t.Fatal(err)
			}
		}

		hooksDir := filepath.Join(t.TempDir(), "hooks")
		outDir := t.TempDir()
		writeWorkerExecHookFile(t, hooksDir, "limit-exec", outDir, "project", nil)

		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		serveDone := make(chan error, 1)
		go func() {
			serveDone <- Serve(ctx, Options{
				Home:          home,
				HooksDir:      hooksDir,
				HookEventWait: 50 * time.Millisecond,
				HostRescan:    50 * time.Millisecond,
				Tick:          50 * time.Millisecond,
				Managed:       true,
				Logger:        slog.New(slog.NewTextHandler(io.Discard, nil)),
			})
		}()

		waitForWorkerCondition(t, 10*time.Second, "cursor initialized for >64 registrations", func() bool {
			snap, snapErr := hooks.InspectReadOnly(t.Context(), filepath.Join(home, hooks.DispatchDBName), hooks.InspectOptions{})
			return snapErr == nil && snap.Exists && len(snap.Cursors) >= 1
		})

		if _, err := cl.Project(alpha.ID).NewTask(t.Context(), client.NewKey(), api.NewTask{
			Type: "feature", Slug: "live-65", Title: "Live 65",
		}); err != nil {
			t.Fatal(err)
		}
		waitForWorkerCondition(t, 10*time.Second, "alpha-65 delivered via bounded per-project polling", func() bool {
			return len(readAllHookCaptures(t, outDir)) >= 1
		})

		if got := globalHits.Load(); got != 0 {
			t.Fatalf("expected 0 global /api/v1/events hits when >%d projects registered, got %d", api.MaxEventProjectFilters, got)
		}

		cancel()
		if err := <-serveDone; err != nil {
			t.Fatalf("Serve exit: %v", err)
		}
	})
}

func TestWorkerHooksUnmanagedIdleExitUnchanged(t *testing.T) {
	_, srv := startHookTestServer(t, nil)
	cl, err := client.New(srv.URL, "c-test-idle")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cl.Register(t.Context(), "idle-proj", ""); err != nil {
		t.Fatal(err)
	}

	home := t.TempDir()
	if _, err := remote.RegisterProject(home, srv.URL, api.ProjectID("idle-proj"), "idle-proj", t.TempDir(), time.Now()); err != nil {
		t.Fatal(err)
	}

	hooksDir := filepath.Join(t.TempDir(), "hooks")
	outDir := t.TempDir()
	writeWorkerExecHookFile(t, hooksDir, "idle-exec", outDir, "project", nil)

	done := make(chan error, 1)
	go func() {
		done <- Serve(t.Context(), Options{
			Home:          home,
			HooksDir:      hooksDir,
			HookEventWait: 50 * time.Millisecond,
			HostRescan:    50 * time.Millisecond,
			Tick:          20 * time.Millisecond,
			IdleExit:      100 * time.Millisecond,
			Managed:       false,
			Logger:        slog.New(slog.NewTextHandler(io.Discard, nil)),
		})
	}()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("unmanaged Serve exited with error: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("unmanaged worker did not exit on idle timeout while hooks were active")
	}

	reopened, err := hooks.OpenStore(filepath.Join(home, hooks.DispatchDBName), nil)
	if err != nil {
		t.Fatalf("reopen dispatch.sqlite after unmanaged idle exit: %v", err)
	}
	_ = reopened.Close()
}

func TestWorkerHooksHandoverStopsBeforeLockReleaseAndRestartsOnFailure(t *testing.T) {
	_, srv := startHookTestServer(t, nil)
	cl, err := client.New(srv.URL, "c-test-ho")
	if err != nil {
		t.Fatal(err)
	}
	proj, err := cl.Register(t.Context(), "ho-proj", "")
	if err != nil {
		t.Fatal(err)
	}

	home := t.TempDir()
	if _, err := remote.RegisterProject(home, srv.URL, api.ProjectID("ho-proj"), "ho-proj", t.TempDir(), time.Now()); err != nil {
		t.Fatal(err)
	}

	hooksDir := filepath.Join(t.TempDir(), "hooks")
	outDir := t.TempDir()
	gateDir := t.TempDir()
	writeWorkerExecHookFile(t, hooksDir, "ho-exec", outDir, "project", map[string]string{
		"KANDER_WORKER_HOOK_GATE_DIR": gateDir,
	})

	exeDir := t.TempDir()
	exePath := filepath.Join(exeDir, "kander")
	if err := os.WriteFile(exePath, []byte("v1"), 0o700); err != nil {
		t.Fatal(err)
	}
	v1Info, err := fileIdentity(exePath)
	if err != nil {
		t.Fatal(err)
	}

	var (
		failSpawn           atomic.Bool
		spawnCalls          atomic.Int32
		hooksStoppedAtSpawn atomic.Bool
		oldStoreClosed      atomic.Bool
		lockFreeAtSpawn     atomic.Bool
		mu                  sync.Mutex
		expectedOldStore    *hooks.Store
		w                   *loop
	)
	failSpawn.Store(true)
	serverKey := hooks.NormalizeServerKey(srv.URL)

	o := Options{
		Home:           home,
		HooksDir:       hooksDir,
		HookEventWait:  50 * time.Millisecond,
		HostRescan:     50 * time.Millisecond,
		Tick:           50 * time.Millisecond,
		AcceptOrders:   false,
		Managed:        false,
		Logger:         slog.New(slog.NewTextHandler(io.Discard, nil)),
		Now:            time.Now,
		Version:        func() string { return "test-v2" },
		PID:            os.Getpid,
		Executable:     func() (string, error) { return exePath, nil },
		Identity:       fileIdentity,
		Probe:          func(context.Context, string) error { return nil },
		ConfirmTimeout: 200 * time.Millisecond,
		ConfirmPoll:    20 * time.Millisecond,
		Spawn: func(h, _ string) (Successor, error) {
			spawnCalls.Add(1)
			hooksStoppedAtSpawn.Store(w.hooksStop == nil && w.hooks == nil)
			mu.Lock()
			st := expectedOldStore
			mu.Unlock()
			if st != nil {
				_, listErr := st.ListCursors(t.Context(), serverKey)
				oldStoreClosed.Store(errors.Is(listErr, hooks.ErrStoreClosed))
			}
			contender := &workerLock{home: h}
			tryCtx, tryCancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
			if acqErr := contender.acquire(tryCtx); acqErr == nil {
				lockFreeAtSpawn.Store(true)
				contender.release()
			}
			tryCancel()
			if failSpawn.Load() {
				return nil, errors.New("simulated spawn failure")
			}
			return &fakeSuccessor{pid: 99999}, nil
		},
		Held: func(string) (bool, error) { return !failSpawn.Load(), nil },
	}
	o.defaultHandover()

	lock := &workerLock{home: home}
	if err := lock.acquire(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer lock.release()

	w = newLoop(o)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	w.startLogCap(ctx)
	defer w.stopLogCap()
	w.startRenewals(ctx)
	defer w.stopRenewals()
	w.startPolicyRefresh(ctx)
	defer w.stopPolicyRefresh()
	w.startReclaim(ctx)
	defer w.stopReclaim()
	w.startHost(ctx)
	defer w.stopHost()
	w.startHooks(ctx)
	defer w.stopHooks()

	var (
		oldStore  *hooks.Store
		watchDone <-chan struct{}
	)
	waitForWorkerCondition(t, 10*time.Second, "initial hook cursor and watch loop active", func() bool {
		snap, snapErr := hooks.InspectReadOnly(t.Context(), filepath.Join(home, hooks.DispatchDBName), hooks.InspectOptions{})
		if snapErr != nil || !snap.Exists || len(snap.Cursors) < 1 {
			return false
		}
		st, done := w.hooks.snapshotState(srv.URL)
		if st == nil || done == nil {
			return false
		}
		oldStore = st
		watchDone = done
		return true
	})

	if _, err := cl.Project(proj.ID).NewTask(t.Context(), client.NewKey(), api.NewTask{
		Type: "feature", Slug: "before-ho", Title: "Before handover",
	}); err != nil {
		t.Fatal(err)
	}
	waitForWorkerCondition(t, 10*time.Second, "in-flight exec delivery started", func() bool {
		_, statErr := os.Stat(filepath.Join(gateDir, "started"))
		return statErr == nil
	})

	v2Path := filepath.Join(exeDir, "kander.v2")
	if err := os.WriteFile(v2Path, []byte("v2"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(v2Path, exePath); err != nil {
		t.Fatal(err)
	}
	ho := &handover{executable: exePath, identity: v1Info}

	mu.Lock()
	expectedOldStore = oldStore
	mu.Unlock()

	type hoOutcome struct {
		res handoverResult
		err error
	}
	hoCh := make(chan hoOutcome, 1)
	go func() {
		res, hoErr := w.tryHandover(ctx, ho, lock)
		hoCh <- hoOutcome{res: res, err: hoErr}
	}()

	select {
	case <-watchDone:
	case <-time.After(5 * time.Second):
		t.Fatal("watchServer goroutine did not exit when tryHandover called stopHooks")
	}

	contenderDuringStop := &workerLock{home: home}
	tryCtx, tryCancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	acqDuringStopErr := contenderDuringStop.acquire(tryCtx)
	tryCancel()
	if acqDuringStopErr == nil {
		contenderDuringStop.release()
		t.Fatal("worker.lock was released before stopHooks finished draining in-flight delivery and closing store")
	}
	if spawnCalls.Load() != 0 {
		t.Fatalf("Spawn was invoked before stopHooks finished draining (calls=%d)", spawnCalls.Load())
	}

	if err := os.WriteFile(filepath.Join(gateDir, "release"), []byte("1"), 0o600); err != nil {
		t.Fatal(err)
	}

	out := <-hoCh
	if out.err != nil {
		t.Fatalf("failed handover returned error: %v", out.err)
	}
	if out.res != handoverNone {
		t.Fatalf("failed handover result = %v, want handoverNone", out.res)
	}
	if spawnCalls.Load() != 1 {
		t.Fatalf("spawnCalls = %d, want 1", spawnCalls.Load())
	}
	if !hooksStoppedAtSpawn.Load() {
		t.Fatal("hooks were not stopped before lock release and Spawn")
	}
	if !oldStoreClosed.Load() {
		t.Fatal("previous hooks.Store instance was not closed (ErrStoreClosed) before lock release and Spawn")
	}
	if !lockFreeAtSpawn.Load() {
		t.Fatal("worker.lock was not free for second holder at Spawn")
	}
	if w.hooksStop == nil || w.hooks == nil {
		t.Fatal("hooks were not restarted after failed handover recovery (with AcceptOrders=false)")
	}

	var (
		oldStore2  *hooks.Store
		watchDone2 <-chan struct{}
	)
	waitForWorkerCondition(t, 10*time.Second, "restarted hook loop active", func() bool {
		st, done := w.hooks.snapshotState(srv.URL)
		if st == nil || done == nil {
			return false
		}
		oldStore2 = st
		watchDone2 = done
		return true
	})

	if _, err := cl.Project(proj.ID).NewTask(t.Context(), client.NewKey(), api.NewTask{
		Type: "feature", Slug: "after-ho-fail", Title: "After failed handover",
	}); err != nil {
		t.Fatal(err)
	}
	waitForWorkerCondition(t, 10*time.Second, "delivery after failed handover restart", func() bool {
		return len(readAllHookCaptures(t, outDir)) >= 2
	})

	ho.failed = nil
	failSpawn.Store(false)
	oldStoreClosed.Store(false)
	lockFreeAtSpawn.Store(false)
	mu.Lock()
	expectedOldStore = oldStore2
	mu.Unlock()

	res, err := w.tryHandover(ctx, ho, lock)
	if err != nil {
		t.Fatalf("successful handover returned error: %v", err)
	}
	if res != handoverDone {
		t.Fatalf("successful handover result = %v, want handoverDone", res)
	}
	select {
	case <-watchDone2:
	default:
		t.Fatal("restarted watchServer goroutine did not join before successful handover completed")
	}
	if !oldStoreClosed.Load() {
		t.Fatal("restarted hooks.Store was not closed before successful handover Spawn")
	}
	if !lockFreeAtSpawn.Load() {
		t.Fatal("worker.lock was not free for second holder at successful handover Spawn")
	}
	if w.hooksStop != nil || w.hooks != nil {
		t.Fatal("hooks still running after successful handover")
	}
}

func TestWorkerHooksDefaultsToUserHooksDir(t *testing.T) {
	_, srv := startHookTestServer(t, nil)
	cl, err := client.New(srv.URL, "c-test-userdir")
	if err != nil {
		t.Fatal(err)
	}
	proj, err := cl.Register(t.Context(), "userdir-proj", "")
	if err != nil {
		t.Fatal(err)
	}

	home := t.TempDir()
	if _, err := remote.RegisterProject(home, srv.URL, api.ProjectID("userdir-proj"), "userdir-proj", t.TempDir(), time.Now()); err != nil {
		t.Fatal(err)
	}

	customUserHooksDir := filepath.Join(t.TempDir(), "user-hooks")
	outDir := t.TempDir()
	writeWorkerExecHookFile(t, customUserHooksDir, "userdir-exec", outDir, "project", nil)

	origUserHooksDir := hooks.UserHooksDir
	hooks.UserHooksDir = func() (string, error) { return customUserHooksDir, nil }
	t.Cleanup(func() { hooks.UserHooksDir = origUserHooksDir })

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	serveDone := make(chan error, 1)
	go func() {
		serveDone <- Serve(ctx, Options{
			Home:          home,
			HookEventWait: 50 * time.Millisecond,
			HostRescan:    50 * time.Millisecond,
			Tick:          50 * time.Millisecond,
			Managed:       true,
			Logger:        slog.New(slog.NewTextHandler(io.Discard, nil)),
		})
	}()

	waitForWorkerCondition(t, 10*time.Second, "user hooks dir cursor synced", func() bool {
		snap, snapErr := hooks.InspectReadOnly(t.Context(), filepath.Join(home, hooks.DispatchDBName), hooks.InspectOptions{})
		return snapErr == nil && snap.Exists && len(snap.Cursors) >= 1
	})

	if _, err := cl.Project(proj.ID).NewTask(t.Context(), client.NewKey(), api.NewTask{
		Type: "feature", Slug: "ud-1", Title: "UserDir 1",
	}); err != nil {
		t.Fatal(err)
	}
	waitForWorkerCondition(t, 10*time.Second, "user hooks dir delivery", func() bool {
		return len(readAllHookCaptures(t, outDir)) >= 1
	})

	cancel()
	if err := <-serveDone; err != nil {
		t.Fatalf("Serve exit: %v", err)
	}
}
