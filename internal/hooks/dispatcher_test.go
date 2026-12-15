package hooks

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
)

func TestDispatcherConcurrencyIsolationOrderingAndShutdown(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	hooksDir := filepath.Join(root, "hooks")
	if err := os.MkdirAll(hooksDir, 0o700); err != nil {
		t.Fatal(err)
	}

	slowGate := make(chan struct{})
	slowStarted := make(chan struct{}, 1)
	var (
		mu              sync.Mutex
		fastOrder       []string
		fastFirstFailed atomic.Bool
		globalCurrent   atomic.Int32
		globalPeak      atomic.Int32
		burstDone       atomic.Int32
	)
	burstAllDone := make(chan struct{})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cur := globalCurrent.Add(1)
		for {
			prev := globalPeak.Load()
			if cur <= prev || globalPeak.CompareAndSwap(prev, cur) {
				break
			}
		}
		defer globalCurrent.Add(-1)

		switch r.URL.Path {
		case "/slow":
			select {
			case slowStarted <- struct{}{}:
			default:
			}
			<-slowGate
			w.WriteHeader(http.StatusOK)
		case "/fast-ordered":
			evID := r.Header.Get(HeaderHookEventID)
			if evID == "ep1:1" && fastFirstFailed.CompareAndSwap(false, true) {
				// Fail seq=1 once so seq=2..4 MUST wait until seq=1 succeeds!
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			mu.Lock()
			fastOrder = append(fastOrder, evID)
			mu.Unlock()
			w.WriteHeader(http.StatusOK)
		case "/burst":
			time.Sleep(40 * time.Millisecond)
			w.WriteHeader(http.StatusOK)
			if burstDone.Add(1) == 6 {
				close(burstAllDone)
			}
		default:
			w.WriteHeader(http.StatusOK)
		}
	}))
	defer srv.Close()

	writeHook := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(hooksDir, name+".json"), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	writeHook("slow-a", fmt.Sprintf(`{
		"schema_version": 1, "name": "slow-a", "mode": "webhook",
		"match": {"events": ["task.moved"]},
		"concurrency": 1,
		"webhook": {"url": %q, "timeout": "10s"}
	}`, srv.URL+"/slow"))
	writeHook("fast-b", fmt.Sprintf(`{
		"schema_version": 1, "name": "fast-b", "mode": "webhook",
		"match": {"events": ["task.moved"]},
		"concurrency": 1,
		"webhook": {"url": %q, "timeout": "5s"},
		"retry": {"max_attempts": 3, "initial_backoff": "100ms", "max_backoff": "200ms"}
	}`, srv.URL+"/fast-ordered"))
	writeHook("burst-c", fmt.Sprintf(`{
		"schema_version": 1, "name": "burst-c", "mode": "webhook",
		"match": {"events": ["task.created"]},
		"concurrency": 8,
		"webhook": {"url": %q, "timeout": "5s"}
	}`, srv.URL+"/burst"))

	store, err := OpenStore(filepath.Join(root, DispatchDBName), nil)
	if err != nil {
		t.Fatal(err)
	}
	reg := NewRegistry(root, hooksDir, LoadOptions{Role: HostRoleServer})
	disp, err := NewDispatcher(DispatcherOptions{
		Store:                   store,
		Registry:                reg,
		Webhook:                 NewWebhookDriver(WebhookDriverOptions{AllowPrivateWebhookTargets: true}),
		MaxConcurrentDeliveries: 3, // global cap smaller than burst-c's 8
		PollInterval:            50 * time.Millisecond,
		RescanInterval:          time.Hour,
		PruneInterval:           time.Hour,
		JitterSource:            func() float64 { return 0 },
		CloseStoreOnShutdown:    true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := disp.Start(ctx); err != nil {
		t.Fatal(err)
	}

	// Ingest 4 task.moved events: slow-a blocks on seq=1, fast-b fails seq=1 once then delivers 1,2,3,4 in exact order!
	movedEvents := make([]api.Event, 4)
	for i := range 4 {
		seq := uint64(i + 1)
		movedEvents[i] = api.Event{
			EventID: fmt.Sprintf("ep1:%d", seq),
			Seq:     seq,
			Type:    api.EventTypeTaskMoved,
			At:      time.Now().UTC(),
		}
	}
	if _, err := disp.Ingest(ctx, "local", "ep1", movedEvents); err != nil {
		t.Fatal(err)
	}

	// Wait until slow-a is actively blocked in-flight.
	select {
	case <-slowStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("slow-a did not start in time")
	}

	// While slow-a is still blocked on seq=1, fast-b MUST finish all 4 events in strict seq order!
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		n := len(fastOrder)
		mu.Unlock()
		if n == 4 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	mu.Lock()
	gotOrder := slices.Clone(fastOrder)
	mu.Unlock()
	wantOrder := []string{"ep1:1", "ep1:2", "ep1:3", "ep1:4"}
	if !slices.Equal(gotOrder, wantOrder) {
		close(slowGate)
		_ = disp.Shutdown(ctx)
		t.Fatalf("fast-b order = %v, want %v (slow-a must not block fast-b, concurrency:1 must keep strict seq order)", gotOrder, wantOrder)
	}

	// Enqueue 6 burst-c events while slow-a still holds 1 global slot; peak concurrency across ALL hooks must stay <= 3.
	burstEvents := make([]api.Event, 6)
	for i := range 6 {
		seq := uint64(10 + i)
		burstEvents[i] = api.Event{
			EventID: fmt.Sprintf("ep1:%d", seq),
			Seq:     seq,
			Type:    api.EventTypeTaskCreated,
			At:      time.Now().UTC(),
		}
	}
	if _, err := disp.Ingest(ctx, "local", "ep1", burstEvents); err != nil {
		t.Fatal(err)
	}
	select {
	case <-burstAllDone:
	case <-time.After(5 * time.Second):
		close(slowGate)
		_ = disp.Shutdown(ctx)
		t.Fatal("burst-c deliveries did not finish in time")
	}
	if peak := globalPeak.Load(); peak > 3 {
		close(slowGate)
		_ = disp.Shutdown(ctx)
		t.Fatalf("global concurrent peak = %d, exceeded MaxConcurrentDeliveries=3", peak)
	}

	// Exercise HandleReset and HookSummaries before shutdown.
	if err := disp.HandleReset(ctx, "local", "ep2", 100); err != nil {
		t.Fatal(err)
	}
	summaries, err := disp.HookSummaries(ctx, "local", "ep2", 110)
	if err != nil || len(summaries) != 3 {
		t.Fatalf("HookSummaries = (%+v, %v)", summaries, err)
	}
	for _, s := range summaries {
		if s.Epoch != "ep2" || s.LastSeq != 100 || s.Lag != 10 || s.ResetCount != 1 {
			t.Errorf("summary %s after reset = %+v", s.Name, s)
		}
	}

	// Release slow-a while Shutdown drains gracefully.
	go func() {
		time.Sleep(50 * time.Millisecond)
		close(slowGate)
	}()
	shutCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := disp.Shutdown(shutCtx); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}

	// Verify slow-a's in-flight delivery was persisted as succeeded before store closed.
	snap, err := InspectReadOnly(ctx, filepath.Join(root, DispatchDBName), InspectOptions{
		ServerKey: "local",
		HookName:  "slow-a",
		Status:    DeliveryStatusSucceeded,
	})
	if err != nil || len(snap.Deliveries) < 1 {
		t.Fatalf("expected slow-a in-flight delivery to drain and succeed, got %+v (err=%v)", snap.Deliveries, err)
	}
}

func TestDispatcherReplayPreservesAuthenticEventIDOnWire(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	hooksDir := filepath.Join(root, "hooks")
	if err := os.MkdirAll(hooksDir, 0o700); err != nil {
		t.Fatal(err)
	}

	received := make(chan string, 4)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		received <- r.Header.Get(HeaderHookEventID)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	hookJSON := fmt.Sprintf(`{
		"schema_version": 1, "name": "replay-hook", "mode": "webhook",
		"match": {"events": ["task.moved"]},
		"webhook": {"url": %q}
	}`, srv.URL)
	if err := os.WriteFile(filepath.Join(hooksDir, "replay-hook.json"), []byte(hookJSON), 0o600); err != nil {
		t.Fatal(err)
	}

	store, err := OpenStore(filepath.Join(root, DispatchDBName), nil)
	if err != nil {
		t.Fatal(err)
	}
	reg := NewRegistry(root, hooksDir, LoadOptions{Role: HostRoleServer})
	disp, err := NewDispatcher(DispatcherOptions{
		Store:                store,
		Registry:             reg,
		Webhook:              NewWebhookDriver(WebhookDriverOptions{AllowPrivateWebhookTargets: true}),
		PollInterval:         25 * time.Millisecond,
		RescanInterval:       time.Hour,
		PruneInterval:        time.Hour,
		CloseStoreOnShutdown: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := disp.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer disp.Shutdown(ctx)

	ev := api.Event{EventID: "ep-replay:42", Seq: 42, Type: api.EventTypeTaskMoved, At: time.Now().UTC()}
	if _, err := disp.Ingest(ctx, "local", "ep-replay", []api.Event{ev}); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-received:
		if got != "ep-replay:42" {
			t.Fatalf("initial delivery Kander-Event-Id = %q, want %q", got, "ep-replay:42")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("initial delivery timed out")
	}

	if _, err := store.EnqueueReplay(ctx, "local", "replay-hook", []api.Event{ev}, 3); err != nil {
		t.Fatal(err)
	}
	disp.Wake()

	select {
	case got := <-received:
		if got != "ep-replay:42" {
			t.Fatalf("replayed delivery Kander-Event-Id = %q, want authentic %q", got, "ep-replay:42")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("replayed delivery timed out")
	}
}

func TestComputeBackoffBoundsAndJitter(t *testing.T) {
	initial := 2 * time.Second
	maxB := 30 * time.Second

	// Deterministic zero jitter: 2s, 4s, 8s, 16s, 30s (capped).
	wants := []time.Duration{2 * time.Second, 4 * time.Second, 8 * time.Second, 16 * time.Second, 30 * time.Second, 30 * time.Second}
	for i, want := range wants {
		if got := ComputeBackoff(i+1, initial, maxB, 0, 0); got != want {
			t.Errorf("attempt %d: got %s, want %s", i+1, got, want)
		}
	}

	// ±20% jitter on 10s base -> [8s, 12s].
	low := ComputeBackoff(1, 10*time.Second, maxB, 0, -1)
	high := ComputeBackoff(1, 10*time.Second, maxB, 0, 1)
	if low != 8*time.Second || high != 12*time.Second {
		t.Fatalf("jitter range = [%s, %s], want [8s, 12s]", low, high)
	}

	// Retry-After acts as a floor capped by maxBackoff.
	if got := ComputeBackoff(1, 2*time.Second, maxB, 25*time.Second, 0); got != 25*time.Second {
		t.Fatalf("Retry-After floor = %s, want 25s", got)
	}
	if got := ComputeBackoff(1, 2*time.Second, maxB, 90*time.Second, 0); got != maxB {
		t.Fatalf("Retry-After cap = %s, want %s", got, maxB)
	}
}
