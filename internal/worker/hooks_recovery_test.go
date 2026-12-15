package worker

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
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

func TestWorkerHooksIsolatedRecoveryPersistsAcrossWorkerRestart(t *testing.T) {
	var (
		aRevoked   atomic.Bool
		projAPath  atomic.Value
		revokedHit atomic.Int32
	)
	_, srv := startHookTestServer(t, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet && r.URL.Path == "/api/v1/events" {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusForbidden)
				_ = json.NewEncoder(w).Encode(api.Error{Code: api.CodeForbidden, Message: "forbidden"})
				return
			}
			if pA, _ := projAPath.Load().(string); pA != "" && r.Method == http.MethodGet && r.URL.Path == pA && aRevoked.Load() {
				revokedHit.Add(1)
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusForbidden)
				_ = json.NewEncoder(w).Encode(api.Error{Code: api.CodeForbidden, Message: "project access temporarily revoked"})
				return
			}
			next.ServeHTTP(w, r)
		})
	})

	cl, err := client.New(srv.URL, "c-test-persist-recovery")
	if err != nil {
		t.Fatal(err)
	}
	projA, err := cl.Register(t.Context(), "rec-a", "")
	if err != nil {
		t.Fatal(err)
	}
	projB, err := cl.Register(t.Context(), "rec-b", "")
	if err != nil {
		t.Fatal(err)
	}
	projAPath.Store("/api/v1/projects/" + projA.ID + "/events")

	home := t.TempDir()
	if _, err := remote.RegisterProject(home, srv.URL, "rec-a", t.TempDir(), time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := remote.RegisterProject(home, srv.URL, "rec-b", t.TempDir(), time.Now()); err != nil {
		t.Fatal(err)
	}

	hooksDir := filepath.Join(t.TempDir(), "hooks")
	outDir := t.TempDir()
	writeWorkerExecHookFile(t, hooksDir, "rec-exec", outDir, "project", nil)

	serverKey := hooks.NormalizeServerKey(srv.URL)
	startWorker := func(ctx context.Context) <-chan error {
		ch := make(chan error, 1)
		go func() {
			ch <- Serve(ctx, Options{
				Home:              home,
				HooksDir:          hooksDir,
				HookEventWait:     50 * time.Millisecond,
				HookRetryInterval: 80 * time.Millisecond,
				HostRescan:        50 * time.Millisecond,
				Tick:              50 * time.Millisecond,
				Managed:           true,
				Logger:            slog.New(slog.NewTextHandler(io.Discard, nil)),
			})
		}()
		return ch
	}

	ctx1, cancel1 := context.WithCancel(t.Context())
	done1 := startWorker(ctx1)

	waitForWorkerCondition(t, 10*time.Second, "worker 1 initialized cursors", func() bool {
		snap, snapErr := hooks.InspectReadOnly(t.Context(), filepath.Join(home, hooks.DispatchDBName), hooks.InspectOptions{ServerKey: serverKey})
		return snapErr == nil && snap.Exists && len(snap.Cursors) >= 1
	})

	taskA0, err := cl.Project(projA.ID).NewTask(t.Context(), client.NewKey(), api.NewTask{
		Type: "feature", Slug: "rec-a0", Title: "A0",
	})
	if err != nil {
		cancel1()
		<-done1
		t.Fatal(err)
	}
	waitForWorkerCondition(t, 10*time.Second, "worker 1 delivered taskA0", func() bool {
		for _, c := range readAllHookCaptures(t, outDir) {
			var ev api.Event
			if json.Unmarshal([]byte(c.Stdin), &ev) == nil && ev.TaskID == taskA0.TaskID {
				return true
			}
		}
		return false
	})

	aRevoked.Store(true)
	waitForWorkerCondition(t, 10*time.Second, "proj-a isolated before restart", func() bool {
		return revokedHit.Load() >= 1
	})

	taskA11, err := cl.Project(projA.ID).NewTask(t.Context(), client.NewKey(), api.NewTask{
		Type: "feature", Slug: "rec-a11", Title: "A11",
	})
	if err != nil {
		cancel1()
		<-done1
		t.Fatal(err)
	}
	taskB12, err := cl.Project(projB.ID).NewTask(t.Context(), client.NewKey(), api.NewTask{
		Type: "feature", Slug: "rec-b12", Title: "B12",
	})
	if err != nil {
		cancel1()
		<-done1
		t.Fatal(err)
	}
	waitForWorkerCondition(t, 10*time.Second, "worker 1 delivered taskB12 while proj-a isolated", func() bool {
		for _, c := range readAllHookCaptures(t, outDir) {
			var ev api.Event
			if json.Unmarshal([]byte(c.Stdin), &ev) == nil && ev.TaskID == taskB12.TaskID {
				return true
			}
		}
		return false
	})

	cancel1()
	if err := <-done1; err != nil {
		t.Fatalf("worker 1 exit: %v", err)
	}

	aRevoked.Store(false)
	ctx2, cancel2 := context.WithCancel(t.Context())
	defer cancel2()
	done2 := startWorker(ctx2)

	waitForWorkerCondition(t, 10*time.Second, "worker 2 backfilled taskA11 after restart", func() bool {
		for _, c := range readAllHookCaptures(t, outDir) {
			var ev api.Event
			if json.Unmarshal([]byte(c.Stdin), &ev) == nil && ev.TaskID == taskA11.TaskID {
				return true
			}
		}
		return false
	})

	time.Sleep(150 * time.Millisecond)
	cancel2()
	if err := <-done2; err != nil {
		t.Fatalf("worker 2 exit: %v", err)
	}

	st, err := hooks.OpenStore(filepath.Join(home, hooks.DispatchDBName), time.Now)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	remainingRecovery, err := st.ListProjectRecoveryCursors(t.Context(), serverKey)
	if err != nil {
		t.Fatal(err)
	}
	if len(remainingRecovery) != 0 {
		t.Fatalf("expected persisted recovery cursors cleared after backfill, got %+v", remainingRecovery)
	}
	dels, _, _, err := st.ListDeliveries(t.Context(), hooks.DeliveryFilter{
		ServerKey: serverKey,
		HookName:  "rec-exec",
		Limit:     20,
	})
	if err != nil {
		t.Fatal(err)
	}
	counts := map[string]int{}
	for _, del := range dels {
		var ev api.Event
		if json.Unmarshal([]byte(del.Payload), &ev) == nil {
			counts[ev.TaskID]++
		}
	}
	for _, id := range []string{taskA0.TaskID, taskA11.TaskID, taskB12.TaskID} {
		if counts[id] != 1 {
			t.Fatalf("delivery count for %s = %d, want 1 (all counts=%v)", id, counts[id], counts)
		}
	}
}

func TestWorkerHooksSameRoundBackfillAndHealthyEventBothDelivered(t *testing.T) {
	var (
		aRevoked   atomic.Bool
		projAPath  atomic.Value
		projBPath  atomic.Value
		revokedHit atomic.Int32
		gateMu     sync.Mutex
		bPaused    bool
		bRelease   = make(chan struct{})
	)
	_, srv := startHookTestServer(t, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet && r.URL.Path == "/api/v1/events" {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusForbidden)
				_ = json.NewEncoder(w).Encode(api.Error{Code: api.CodeForbidden, Message: "forbidden"})
				return
			}
			if pA, _ := projAPath.Load().(string); pA != "" && r.Method == http.MethodGet && r.URL.Path == pA && aRevoked.Load() {
				revokedHit.Add(1)
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusForbidden)
				_ = json.NewEncoder(w).Encode(api.Error{Code: api.CodeForbidden, Message: "revoked"})
				return
			}
			if pB, _ := projBPath.Load().(string); pB != "" && r.Method == http.MethodGet && r.URL.Path == pB && r.URL.Query().Get("cursor") != "" {
				gateMu.Lock()
				paused := bPaused
				ch := bRelease
				gateMu.Unlock()
				if paused {
					select {
					case <-ch:
					case <-r.Context().Done():
						return
					}
				}
			}
			next.ServeHTTP(w, r)
		})
	})

	cl, err := client.New(srv.URL, "c-test-sameround")
	if err != nil {
		t.Fatal(err)
	}
	projA, err := cl.Register(t.Context(), "sr-a", "")
	if err != nil {
		t.Fatal(err)
	}
	projB, err := cl.Register(t.Context(), "sr-b", "")
	if err != nil {
		t.Fatal(err)
	}
	projAPath.Store("/api/v1/projects/" + projA.ID + "/events")
	projBPath.Store("/api/v1/projects/" + projB.ID + "/events")

	home := t.TempDir()
	if _, err := remote.RegisterProject(home, srv.URL, "sr-a", t.TempDir(), time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := remote.RegisterProject(home, srv.URL, "sr-b", t.TempDir(), time.Now()); err != nil {
		t.Fatal(err)
	}

	hooksDir := filepath.Join(t.TempDir(), "hooks")
	outDir := t.TempDir()
	writeWorkerExecHookFile(t, hooksDir, "sr-exec", outDir, "project", nil)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	serveDone := make(chan error, 1)
	go func() {
		serveDone <- Serve(ctx, Options{
			Home:              home,
			HooksDir:          hooksDir,
			HookEventWait:     50 * time.Millisecond,
			HookRetryInterval: 80 * time.Millisecond,
			HostRescan:        50 * time.Millisecond,
			Tick:              50 * time.Millisecond,
			Managed:           true,
			Logger:            slog.New(slog.NewTextHandler(io.Discard, nil)),
		})
	}()

	serverKey := hooks.NormalizeServerKey(srv.URL)
	waitForWorkerCondition(t, 10*time.Second, "same-round test cursors initialized", func() bool {
		snap, snapErr := hooks.InspectReadOnly(t.Context(), filepath.Join(home, hooks.DispatchDBName), hooks.InspectOptions{ServerKey: serverKey})
		return snapErr == nil && snap.Exists && len(snap.Cursors) >= 1
	})

	aRevoked.Store(true)
	waitForWorkerCondition(t, 10*time.Second, "proj-a isolated", func() bool {
		return revokedHit.Load() >= 1
	})

	gateMu.Lock()
	bPaused = true
	gateMu.Unlock()

	taskB11, err := cl.Project(projB.ID).NewTask(t.Context(), client.NewKey(), api.NewTask{
		Type: "feature", Slug: "sr-b11", Title: "B11 earlier",
	})
	if err != nil {
		t.Fatal(err)
	}
	taskA12, err := cl.Project(projA.ID).NewTask(t.Context(), client.NewKey(), api.NewTask{
		Type: "feature", Slug: "sr-a12", Title: "A12 later",
	})
	if err != nil {
		t.Fatal(err)
	}

	time.Sleep(120 * time.Millisecond)
	aRevoked.Store(false)
	gateMu.Lock()
	bPaused = false
	close(bRelease)
	gateMu.Unlock()

	waitForWorkerCondition(t, 10*time.Second, "both same-round B11 and A12 delivered", func() bool {
		var sawB, sawA bool
		for _, c := range readAllHookCaptures(t, outDir) {
			var ev api.Event
			if json.Unmarshal([]byte(c.Stdin), &ev) == nil {
				if ev.TaskID == taskB11.TaskID {
					sawB = true
				}
				if ev.TaskID == taskA12.TaskID {
					sawA = true
				}
			}
		}
		return sawB && sawA
	})

	time.Sleep(150 * time.Millisecond)
	snap, err := hooks.InspectReadOnly(t.Context(), filepath.Join(home, hooks.DispatchDBName), hooks.InspectOptions{
		ServerKey: serverKey,
		HookName:  "sr-exec",
		Limit:     20,
	})
	if err != nil {
		t.Fatal(err)
	}
	counts := map[string]int{}
	for _, del := range snap.Deliveries {
		var ev api.Event
		if json.Unmarshal([]byte(del.Payload), &ev) == nil {
			counts[ev.TaskID]++
		}
	}
	for _, id := range []string{taskB11.TaskID, taskA12.TaskID} {
		if counts[id] != 1 {
			t.Fatalf("delivery count for %s = %d, want 1 (all counts=%v)", id, counts[id], counts)
		}
	}

	cancel()
	if err := <-serveDone; err != nil {
		t.Fatalf("Serve exit: %v", err)
	}
}

func TestWorkerHooksBackfillRespectsNewHookActivationFloor(t *testing.T) {
	var (
		aRevoked   atomic.Bool
		projAPath  atomic.Value
		revokedHit atomic.Int32
	)
	_, srv := startHookTestServer(t, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet && r.URL.Path == "/api/v1/events" {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusForbidden)
				_ = json.NewEncoder(w).Encode(api.Error{Code: api.CodeForbidden, Message: "forbidden"})
				return
			}
			if pA, _ := projAPath.Load().(string); pA != "" && r.Method == http.MethodGet && r.URL.Path == pA && aRevoked.Load() {
				revokedHit.Add(1)
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusForbidden)
				_ = json.NewEncoder(w).Encode(api.Error{Code: api.CodeForbidden, Message: "revoked"})
				return
			}
			next.ServeHTTP(w, r)
		})
	})

	cl, err := client.New(srv.URL, "c-test-floor")
	if err != nil {
		t.Fatal(err)
	}
	projA, err := cl.Register(t.Context(), "fl-a", "")
	if err != nil {
		t.Fatal(err)
	}
	projB, err := cl.Register(t.Context(), "fl-b", "")
	if err != nil {
		t.Fatal(err)
	}
	projAPath.Store("/api/v1/projects/" + projA.ID + "/events")

	home := t.TempDir()
	if _, err := remote.RegisterProject(home, srv.URL, "fl-a", t.TempDir(), time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := remote.RegisterProject(home, srv.URL, "fl-b", t.TempDir(), time.Now()); err != nil {
		t.Fatal(err)
	}

	hooksDir := filepath.Join(t.TempDir(), "hooks")
	oldOutDir := t.TempDir()
	newOutDir := t.TempDir()
	writeWorkerExecHookFile(t, hooksDir, "old-exec", oldOutDir, "project", nil)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	serveDone := make(chan error, 1)
	go func() {
		serveDone <- Serve(ctx, Options{
			Home:              home,
			HooksDir:          hooksDir,
			HookEventWait:     50 * time.Millisecond,
			HookRetryInterval: 80 * time.Millisecond,
			HostRescan:        50 * time.Millisecond,
			Tick:              50 * time.Millisecond,
			Managed:           true,
			Logger:            slog.New(slog.NewTextHandler(io.Discard, nil)),
		})
	}()

	serverKey := hooks.NormalizeServerKey(srv.URL)
	waitForWorkerCondition(t, 10*time.Second, "old-exec initialized", func() bool {
		snap, snapErr := hooks.InspectReadOnly(t.Context(), filepath.Join(home, hooks.DispatchDBName), hooks.InspectOptions{ServerKey: serverKey})
		return snapErr == nil && snap.Exists && len(snap.Cursors) >= 1
	})

	aRevoked.Store(true)
	waitForWorkerCondition(t, 10*time.Second, "proj-a isolated", func() bool {
		return revokedHit.Load() >= 1
	})

	taskA11, err := cl.Project(projA.ID).NewTask(t.Context(), client.NewKey(), api.NewTask{
		Type: "feature", Slug: "fl-a11-hist", Title: "A11 historical",
	})
	if err != nil {
		t.Fatal(err)
	}
	taskB12, err := cl.Project(projB.ID).NewTask(t.Context(), client.NewKey(), api.NewTask{
		Type: "feature", Slug: "fl-b12-head", Title: "B12 advances head",
	})
	if err != nil {
		t.Fatal(err)
	}
	waitForWorkerCondition(t, 10*time.Second, "old-exec delivered taskB12", func() bool {
		for _, c := range readAllHookCaptures(t, oldOutDir) {
			var ev api.Event
			if json.Unmarshal([]byte(c.Stdin), &ev) == nil && ev.TaskID == taskB12.TaskID {
				return true
			}
		}
		return false
	})

	writeWorkerExecHookFile(t, hooksDir, "new-exec", newOutDir, "project", nil)
	waitForWorkerCondition(t, 10*time.Second, "new-exec tail cursor initialized", func() bool {
		snap, snapErr := hooks.InspectReadOnly(t.Context(), filepath.Join(home, hooks.DispatchDBName), hooks.InspectOptions{ServerKey: serverKey})
		if snapErr != nil {
			return false
		}
		for _, c := range snap.Cursors {
			if c.HookName == "new-exec" && c.InitialSeq > 0 {
				return true
			}
		}
		return false
	})

	aRevoked.Store(false)
	taskA13, err := cl.Project(projA.ID).NewTask(t.Context(), client.NewKey(), api.NewTask{
		Type: "feature", Slug: "fl-a13-fresh", Title: "A13 after new-exec",
	})
	if err != nil {
		t.Fatal(err)
	}

	waitForWorkerCondition(t, 10*time.Second, "old-exec delivered both A11 and A13", func() bool {
		var saw11, saw13 bool
		for _, c := range readAllHookCaptures(t, oldOutDir) {
			var ev api.Event
			if json.Unmarshal([]byte(c.Stdin), &ev) == nil {
				if ev.TaskID == taskA11.TaskID {
					saw11 = true
				}
				if ev.TaskID == taskA13.TaskID {
					saw13 = true
				}
			}
		}
		return saw11 && saw13
	})
	waitForWorkerCondition(t, 10*time.Second, "new-exec delivered A13", func() bool {
		for _, c := range readAllHookCaptures(t, newOutDir) {
			var ev api.Event
			if json.Unmarshal([]byte(c.Stdin), &ev) == nil && ev.TaskID == taskA13.TaskID {
				return true
			}
		}
		return false
	})

	for _, c := range readAllHookCaptures(t, newOutDir) {
		var ev api.Event
		if json.Unmarshal([]byte(c.Stdin), &ev) == nil && ev.TaskID == taskA11.TaskID {
			t.Fatalf("new-exec unexpectedly executed pre-activation historical event %s", taskA11.TaskID)
		}
	}

	cancel()
	if err := <-serveDone; err != nil {
		t.Fatalf("Serve exit: %v", err)
	}
}
