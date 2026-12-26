package worker

import (
	"context"
	"encoding/json"
	"fmt"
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
	if _, err := remote.RegisterProject(home, srv.URL, api.ProjectID("rec-a"), "rec-a", t.TempDir(), time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := remote.RegisterProject(home, srv.URL, api.ProjectID("rec-b"), "rec-b", t.TempDir(), time.Now()); err != nil {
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
		aRevoked      atomic.Bool
		projAPath     atomic.Value
		projBPath     atomic.Value
		revokedHit    atomic.Int32
		gateMu        sync.Mutex
		bPaused       bool
		bBlocked      = make(chan struct{})
		bBlockedOnce  sync.Once
		bRelease      = make(chan struct{})
		aPaused       bool
		aBlocked      = make(chan struct{})
		aBlockedOnce  sync.Once
		aRelease      = make(chan struct{})
		pollOrderMu   sync.Mutex
		afterARelease bool
		pollSequence  []string
	)
	_, srv := startHookTestServer(t, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet && r.URL.Path == "/api/v1/events" {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusForbidden)
				_ = json.NewEncoder(w).Encode(api.Error{Code: api.CodeForbidden, Message: "forbidden"})
				return
			}
			if pA, _ := projAPath.Load().(string); pA != "" && r.Method == http.MethodGet && r.URL.Path == pA {
				if aRevoked.Load() {
					revokedHit.Add(1)
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(http.StatusForbidden)
					_ = json.NewEncoder(w).Encode(api.Error{Code: api.CodeForbidden, Message: "revoked"})
					return
				}
				gateMu.Lock()
				pausedA := aPaused
				chA := aRelease
				gateMu.Unlock()
				if pausedA && r.URL.Query().Get("cursor") != "" {
					aBlockedOnce.Do(func() { close(aBlocked) })
					select {
					case <-chA:
					case <-r.Context().Done():
						return
					}
					pollOrderMu.Lock()
					afterARelease = true
					pollSequence = append(pollSequence, "A")
					pollOrderMu.Unlock()
				} else {
					pollOrderMu.Lock()
					if afterARelease {
						pollSequence = append(pollSequence, "A")
					}
					pollOrderMu.Unlock()
				}
			}
			if pB, _ := projBPath.Load().(string); pB != "" && r.Method == http.MethodGet && r.URL.Path == pB && r.URL.Query().Get("cursor") != "" {
				gateMu.Lock()
				pausedB := bPaused
				chB := bRelease
				gateMu.Unlock()
				if pausedB {
					bBlockedOnce.Do(func() { close(bBlocked) })
					select {
					case <-chB:
					case <-r.Context().Done():
						return
					}
				}
				pollOrderMu.Lock()
				if afterARelease {
					pollSequence = append(pollSequence, "B")
				}
				pollOrderMu.Unlock()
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
	if _, err := remote.RegisterProject(home, srv.URL, api.ProjectID("sr-a"), "sr-a", t.TempDir(), time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := remote.RegisterProject(home, srv.URL, api.ProjectID("sr-b"), "sr-b", t.TempDir(), time.Now()); err != nil {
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
	select {
	case <-bBlocked:
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for proj-b poll barrier")
	}

	time.Sleep(120 * time.Millisecond)
	gateMu.Lock()
	aPaused = true
	aRevoked.Store(false)
	bPaused = false
	close(bRelease)
	gateMu.Unlock()

	select {
	case <-aBlocked:
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for proj-a recovery poll barrier at start of same round")
	}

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

	gateMu.Lock()
	aPaused = false
	close(aRelease)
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

	pollOrderMu.Lock()
	firstTwo := append([]string(nil), pollSequence...)
	pollOrderMu.Unlock()
	if len(firstTwo) < 2 || firstTwo[0] != "A" || firstTwo[1] != "B" {
		t.Fatalf("expected same-round poll sequence starting with [A, B], got %v", firstTwo)
	}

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

func TestWorkerHooksStaleRecoveryCursorFallsBackToSharedCursorBeforeHeadReset(t *testing.T) {
	var (
		projAPath      atomic.Value
		staleCursor    atomic.Value
		sharedCursor   atomic.Value
		headCursor     atomic.Value
		sawStaleReset  atomic.Bool
		sawSharedRetry atomic.Bool
	)
	_, srv := startHookTestServer(t, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet && r.URL.Path == "/api/v1/events" {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusForbidden)
				_ = json.NewEncoder(w).Encode(api.Error{Code: api.CodeForbidden, Message: "forbidden"})
				return
			}
			if pA, _ := projAPath.Load().(string); pA != "" && r.Method == http.MethodGet && r.URL.Path == pA {
				cur := r.URL.Query().Get("cursor")
				if sc, _ := staleCursor.Load().(string); sc != "" && cur == sc {
					sawStaleReset.Store(true)
					hc, _ := headCursor.Load().(string)
					w.Header().Set("Content-Type", "application/json")
					_ = json.NewEncoder(w).Encode(api.EventPage{
						Cursor: hc,
						Reset:  true,
					})
					return
				}
				if sh, _ := sharedCursor.Load().(string); sh != "" && cur == sh {
					sawSharedRetry.Store(true)
				}
			}
			next.ServeHTTP(w, r)
		})
	})

	cl, err := client.New(srv.URL, "c-test-stale-rec")
	if err != nil {
		t.Fatal(err)
	}
	projA, err := cl.Register(t.Context(), "stale-a", "")
	if err != nil {
		t.Fatal(err)
	}
	projB, err := cl.Register(t.Context(), "stale-b", "")
	if err != nil {
		t.Fatal(err)
	}
	projAPath.Store("/api/v1/projects/" + projA.ID + "/events")

	oldPage, err := cl.Project(projA.ID).EventsWithOptions(t.Context(), api.EventStreamOptions{})
	if err != nil {
		t.Fatal(err)
	}
	ep, oldSeq, ok := parseEventCursor(oldPage.Cursor)
	if !ok {
		t.Fatalf("parse old cursor %q failed", oldPage.Cursor)
	}

	if _, err := cl.Project(projB.ID).NewTask(t.Context(), client.NewKey(), api.NewTask{
		Type: "feature", Slug: "b-before-shared", Title: "B before shared",
	}); err != nil {
		t.Fatal(err)
	}
	sharedPage, err := cl.Project(projB.ID).EventsWithOptions(t.Context(), api.EventStreamOptions{})
	if err != nil {
		t.Fatal(err)
	}
	_, sharedSeq, ok := parseEventCursor(sharedPage.Cursor)
	if !ok || sharedSeq <= oldSeq {
		t.Fatalf("expected sharedSeq > oldSeq, got shared=%q old=%q", sharedPage.Cursor, oldPage.Cursor)
	}

	taskA101, err := cl.Project(projA.ID).NewTask(t.Context(), client.NewKey(), api.NewTask{
		Type: "feature", Slug: "a-101-retained", Title: "A101 retained after shared",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cl.Project(projB.ID).NewTask(t.Context(), client.NewKey(), api.NewTask{
		Type: "feature", Slug: "b-110-head", Title: "B110 head",
	}); err != nil {
		t.Fatal(err)
	}
	finalHeadPage, err := cl.Project(projB.ID).EventsWithOptions(t.Context(), api.EventStreamOptions{})
	if err != nil {
		t.Fatal(err)
	}

	staleCursor.Store(fmt.Sprintf("%s:%d", ep, oldSeq))
	sharedCursor.Store(fmt.Sprintf("%s:%d", ep, sharedSeq))
	headCursor.Store(finalHeadPage.Cursor)

	home := t.TempDir()
	if _, err := remote.RegisterProject(home, srv.URL, api.ProjectID("stale-a"), "stale-a", t.TempDir(), time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := remote.RegisterProject(home, srv.URL, api.ProjectID("stale-b"), "stale-b", t.TempDir(), time.Now()); err != nil {
		t.Fatal(err)
	}

	hooksDir := filepath.Join(t.TempDir(), "hooks")
	outDir := t.TempDir()
	writeWorkerExecHookFile(t, hooksDir, "stale-exec", outDir, "project", nil)

	serverKey := hooks.NormalizeServerKey(srv.URL)
	st, err := hooks.OpenStore(filepath.Join(home, hooks.DispatchDBName), time.Now)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.EnsureCursorTail(t.Context(), serverKey, "stale-exec", ep, sharedSeq); err != nil {
		_ = st.Close()
		t.Fatal(err)
	}
	if err := st.EnsureProjectRecoveryCursor(t.Context(), serverKey, projA.ID, ep, oldSeq); err != nil {
		_ = st.Close()
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}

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

	waitForWorkerCondition(t, 10*time.Second, "taskA101 delivered via shared cursor fallback", func() bool {
		for _, c := range readAllHookCaptures(t, outDir) {
			var ev api.Event
			if json.Unmarshal([]byte(c.Stdin), &ev) == nil && ev.TaskID == taskA101.TaskID {
				return true
			}
		}
		return false
	})

	if !sawStaleReset.Load() {
		t.Fatal("expected initial stale recovery cursor to receive reset")
	}
	if !sawSharedRetry.Load() {
		t.Fatal("expected recovery path to retry with shared cursor before accepting head reset")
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
	if _, err := remote.RegisterProject(home, srv.URL, api.ProjectID("fl-a"), "fl-a", t.TempDir(), time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := remote.RegisterProject(home, srv.URL, api.ProjectID("fl-b"), "fl-b", t.TempDir(), time.Now()); err != nil {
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
