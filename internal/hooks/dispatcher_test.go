package hooks

import (
	"context"
	"errors"
	"fmt"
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
	if err := disp.EnsureTail(ctx, "local", "ep1", 0); err != nil {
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

	if err := disp.EnsureTail(ctx, "local", "ep-replay", 41); err != nil {
		t.Fatal(err)
	}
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

	if _, err := store.EnqueueReplay(ctx, "local", "replay-hook", ModeWebhook, []api.Event{ev}, 3); err != nil {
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

func TestDispatcherHotReloadDuringBacklogStartsFromHeadSeq(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	hooksDir := filepath.Join(root, "hooks")
	if err := os.MkdirAll(hooksDir, 0o700); err != nil {
		t.Fatal(err)
	}

	var (
		mu       sync.Mutex
		existing []string
		hotAdded []string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		evID := r.Header.Get(HeaderHookEventID)
		mu.Lock()
		switch r.URL.Path {
		case "/existing":
			existing = append(existing, evID)
		case "/hot-added":
			hotAdded = append(hotAdded, evID)
		}
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	writeHook := func(name, path string) {
		t.Helper()
		body := fmt.Sprintf(`{
			"schema_version": 1, "name": %q, "mode": "webhook",
			"match": {"events": ["task.moved"]},
			"webhook": {"url": %q}
		}`, name, srv.URL+path)
		if err := os.WriteFile(filepath.Join(hooksDir, name+".json"), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	writeHook("existing-hook", "/existing")

	store, err := OpenStore(filepath.Join(root, DispatchDBName), nil)
	if err != nil {
		t.Fatal(err)
	}
	// Existing hook has a prior cursor at seq=10 while stream head is already at seq=100.
	if _, _, err := store.EnsureCursorTail(ctx, "local", "existing-hook", "ep1", 10); err != nil {
		t.Fatal(err)
	}

	var currentHead atomic.Uint64
	currentHead.Store(100)

	reg := NewRegistry(root, hooksDir, LoadOptions{Role: HostRoleServer})
	disp, err := NewDispatcher(DispatcherOptions{
		Store:    store,
		Registry: reg,
		Webhook:  NewWebhookDriver(WebhookDriverOptions{AllowPrivateWebhookTargets: true}),
		StreamHeads: func(context.Context) ([]StreamHead, error) {
			return []StreamHead{{ServerKey: "local", Epoch: "ep1", HeadSeq: currentHead.Load()}}, nil
		},
		PollInterval:         25 * time.Millisecond,
		RescanInterval:       30 * time.Millisecond,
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

	// Hot-add a second hook WITHOUT StreamHeads first (loaded directly into registry
	// before tail initialization) and ingest catch-up backlog seq=11..12.
	writeHook("hot-uninitialized", "/hot-added")
	reg.Load()
	backlog1 := []api.Event{
		{EventID: "ep1:11", Seq: 11, Type: api.EventTypeTaskMoved, At: time.Now().UTC()},
		{EventID: "ep1:12", Seq: 12, Type: api.EventTypeTaskMoved, At: time.Now().UTC()},
	}
	if _, err := disp.Ingest(ctx, "local", "ep1", backlog1); err != nil {
		t.Fatal(err)
	}

	// Now trigger Reload (which schedules async tail sync using headSeq=100) and
	// wait for the cursor to initialize, then ingest more historical catch-up
	// seq=13..100; hot-uninitialized MUST still skip them!
	disp.Reload()
	reloadDeadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(reloadDeadline) {
		if cur, found, err := store.GetCursor(ctx, "local", "hot-uninitialized"); err == nil && found && cur.LastSeq == 100 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	cur, found, err := store.GetCursor(ctx, "local", "hot-uninitialized")
	if err != nil || !found || cur.LastSeq != 100 {
		t.Fatalf("hot-uninitialized cursor = (%+v, found=%v, err=%v), want last_seq=100", cur, found, err)
	}
	// Also drop a third hook on disk and let background rescanTicker pick it up
	// automatically while backlog seq=13..100 is ingested.
	writeHook("hot-rescanned", "/hot-added")
	rescanDeadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(rescanDeadline) {
		if cur, found, err := store.GetCursor(ctx, "local", "hot-rescanned"); err == nil && found && cur.LastSeq == 100 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	curAuto, foundAuto, err := store.GetCursor(ctx, "local", "hot-rescanned")
	if err != nil || !foundAuto || curAuto.LastSeq != 100 {
		t.Fatalf("hot-rescanned cursor = (%+v, found=%v, err=%v), want last_seq=100", curAuto, foundAuto, err)
	}

	backlog2 := []api.Event{
		{EventID: "ep1:13", Seq: 13, Type: api.EventTypeTaskMoved, At: time.Now().UTC()},
		{EventID: "ep1:100", Seq: 100, Type: api.EventTypeTaskMoved, At: time.Now().UTC()},
	}
	if _, err := disp.Ingest(ctx, "local", "ep1", backlog2); err != nil {
		t.Fatal(err)
	}

	// Emit one genuinely new live event at seq=101 (> head_seq=100).
	currentHead.Store(101)
	if _, err := disp.Ingest(ctx, "local", "ep1", []api.Event{
		{EventID: "ep1:101", Seq: 101, Type: api.EventTypeTaskMoved, At: time.Now().UTC()},
	}); err != nil {
		t.Fatal(err)
	}

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		done := len(existing) == 5 && len(hotAdded) == 2
		mu.Unlock()
		if done {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	mu.Lock()
	gotExisting := slices.Clone(existing)
	gotHot := slices.Clone(hotAdded)
	mu.Unlock()

	wantExisting := []string{"ep1:11", "ep1:12", "ep1:13", "ep1:100", "ep1:101"}
	wantHot := []string{"ep1:101", "ep1:101"}
	if !slices.Equal(gotExisting, wantExisting) {
		t.Fatalf("existing-hook delivered = %v, want %v", gotExisting, wantExisting)
	}
	if !slices.Equal(gotHot, wantHot) {
		t.Fatalf("hot-added hooks delivered = %v, want ONLY live event %v (must not receive pre-existing backlog)", gotHot, wantHot)
	}
}

func TestDispatcherSaturatedGlobalConcurrencyFairness(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	hooksDir := filepath.Join(root, "hooks")
	if err := os.MkdirAll(hooksDir, 0o700); err != nil {
		t.Fatal(err)
	}

	var (
		mu       sync.Mutex
		order    []string
		betaDone atomic.Int32
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hook := strings.TrimPrefix(r.URL.Path, "/")
		mu.Lock()
		order = append(order, hook)
		mu.Unlock()
		if hook == "beta-hook" {
			betaDone.Add(1)
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	for _, name := range []string{"alpha-hook", "beta-hook"} {
		body := fmt.Sprintf(`{
			"schema_version": 1, "name": %q, "mode": "webhook",
			"match": {"events": ["task.moved"]},
			"concurrency": 1,
			"webhook": {"url": %q}
		}`, name, srv.URL+"/"+name)
		if err := os.WriteFile(filepath.Join(hooksDir, name+".json"), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	store, err := OpenStore(filepath.Join(root, DispatchDBName), nil)
	if err != nil {
		t.Fatal(err)
	}
	reg := NewRegistry(root, hooksDir, LoadOptions{Role: HostRoleServer})
	disp, err := NewDispatcher(DispatcherOptions{
		Store:                   store,
		Registry:                reg,
		Webhook:                 NewWebhookDriver(WebhookDriverOptions{AllowPrivateWebhookTargets: true}),
		MaxConcurrentDeliveries: 1, // saturated global cap
		PollInterval:            25 * time.Millisecond,
		RescanInterval:          time.Hour,
		PruneInterval:           time.Hour,
		CloseStoreOnShutdown:    true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := disp.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer disp.Shutdown(ctx)

	if err := disp.EnsureTail(ctx, "local", "ep1", 0); err != nil {
		t.Fatal(err)
	}
	// Enqueue 6 due events for BOTH alpha-hook and beta-hook simultaneously.
	events := make([]api.Event, 6)
	for i := range 6 {
		seq := uint64(i + 1)
		events[i] = api.Event{EventID: fmt.Sprintf("ep1:%d", seq), Seq: seq, Type: api.EventTypeTaskMoved, At: time.Now().UTC()}
	}
	if _, err := disp.Ingest(ctx, "local", "ep1", events); err != nil {
		t.Fatal(err)
	}

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		n := len(order)
		mu.Unlock()
		if n == 12 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	mu.Lock()
	got := slices.Clone(order)
	mu.Unlock()
	if len(got) != 12 {
		t.Fatalf("expected 12 total deliveries, got %d (%v)", len(got), got)
	}
	// Verify beta-hook was NOT starved behind alpha-hook's entire 6-item backlog:
	// with fair cross-round rotation, the first 6 deliveries must include both hooks.
	firstHalfAlpha, firstHalfBeta := 0, 0
	for _, h := range got[:6] {
		if h == "alpha-hook" {
			firstHalfAlpha++
		} else {
			firstHalfBeta++
		}
	}
	if firstHalfAlpha == 0 || firstHalfBeta == 0 {
		t.Fatalf("saturated scheduling starved a hook in first 6 deliveries: %v", got)
	}
}

func TestDispatcherHotSwapWebhookToDefaultExecDoesNotReuseRetryBudget(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	hooksDir := filepath.Join(root, "hooks")
	if err := os.MkdirAll(hooksDir, 0o700); err != nil {
		t.Fatal(err)
	}
	helperName := copyTestBinaryToDefDir(t, hooksDir, "swap-helper")
	captureFile := filepath.Join(root, "exec-capture.json")

	// Start with a webhook hook whose endpoint is unreachable, leaving a queued
	// webhook row carrying max_attempts=5 in dispatch.sqlite.
	deadSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	deadURL := deadSrv.URL
	deadSrv.Close()

	webhookJSON := fmt.Sprintf(`{
		"schema_version": 1, "name": "shared-hook", "mode": "webhook",
		"match": {"events": ["task.moved"]},
		"webhook": {"url": %q},
		"retry": {"max_attempts": 5, "initial_backoff": "5m", "max_backoff": "5m"}
	}`, deadURL)
	hookPath := filepath.Join(hooksDir, "shared-hook.json")
	if err := os.WriteFile(hookPath, []byte(webhookJSON), 0o600); err != nil {
		t.Fatal(err)
	}

	dbPath := filepath.Join(root, DispatchDBName)
	store, err := OpenStore(dbPath, nil)
	if err != nil {
		t.Fatal(err)
	}
	reg := NewRegistry(root, hooksDir, LoadOptions{Role: HostRoleServer, AllowExecHooks: true})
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
	if err := disp.EnsureTail(ctx, "local", "ep1", 0); err != nil {
		t.Fatal(err)
	}
	if _, err := disp.Ingest(ctx, "local", "ep1", []api.Event{{
		EventID: "ep1:1",
		Seq:     1,
		Type:    api.EventTypeTaskMoved,
		At:      time.Now().UTC(),
	}}); err != nil {
		t.Fatal(err)
	}
	// Simulate the legacy webhook row being interrupted while running (attempts=1, max_attempts=5).
	claimed, err := store.ClaimDue(ctx, ClaimDueOptions{Limit: 1, Now: time.Now().UTC()})
	if err != nil || len(claimed) != 1 || claimed[0].Mode != ModeWebhook || claimed[0].MaxAttempts != 5 {
		t.Fatalf("ClaimDue legacy webhook = (%+v, %v)", claimed, err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	// Hot-swap shared-hook.json to a default Exec hook (max_attempts=1) BEFORE restart!
	execJSON := fmt.Sprintf(`{
		"schema_version": 1, "name": "shared-hook", "mode": "exec",
		"match": {"events": ["task.moved"]},
		"exec": {"command": ["{def_dir}/%s", %q]}
	}`, helperName, captureFile)
	if err := os.WriteFile(hookPath, []byte(execJSON), 0o600); err != nil {
		t.Fatal(err)
	}

	// Restart dispatcher: RecoverInterrupted transitions legacy webhook row, and
	// Dispatcher MUST stop it as dead (mode mismatch) without ever running Exec!
	store2, err := OpenStore(dbPath, nil)
	if err != nil {
		t.Fatal(err)
	}
	reg2 := NewRegistry(root, hooksDir, LoadOptions{Role: HostRoleServer, AllowExecHooks: true})
	disp2, err := NewDispatcher(DispatcherOptions{
		Store:    store2,
		Registry: reg2,
		Exec: NewExecDriver(ExecDriverOptions{
			BaseEnv: func() []string {
				return append(os.Environ(), execHelperModeEnv+"=capture")
			},
		}),
		PollInterval:         25 * time.Millisecond,
		RescanInterval:       time.Hour,
		PruneInterval:        time.Hour,
		CloseStoreOnShutdown: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := disp2.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer disp2.Shutdown(ctx)

	list, _, _, err := store2.ListDeliveries(ctx, DeliveryFilter{ServerKey: "local", HookName: "shared-hook"})
	if err != nil || len(list) != 1 {
		t.Fatalf("ListDeliveries after restart = (%+v, %v)", list, err)
	}
	if list[0].Status != DeliveryStatusDead || !strings.Contains(list[0].LastError, "hook mode changed") {
		t.Fatalf("legacy webhook row after hot-swap to exec = %+v, want dead with mode-change reason", list[0])
	}
	if _, err := os.Stat(captureFile); !os.IsNotExist(err) {
		t.Fatalf("exec hook MUST NOT execute legacy webhook row after hot-swap/restart (capture file exists: %v)", err)
	}
}

func TestDispatcherRetriesTransientSettlementFailureWithoutReexecutingDelivery(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	hooksDir := filepath.Join(root, "hooks")
	if err := os.MkdirAll(hooksDir, 0o700); err != nil {
		t.Fatal(err)
	}

	var (
		mu       sync.Mutex
		received []string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		received = append(received, r.Header.Get(HeaderHookEventID))
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	hookJSON := fmt.Sprintf(`{
		"schema_version": 1, "name": "strict-settle", "mode": "webhook",
		"match": {"events": ["task.moved"]},
		"concurrency": 1,
		"webhook": {"url": %q}
	}`, srv.URL)
	if err := os.WriteFile(filepath.Join(hooksDir, "strict-settle.json"), []byte(hookJSON), 0o600); err != nil {
		t.Fatal(err)
	}

	store, err := OpenStore(filepath.Join(root, DispatchDBName), nil)
	if err != nil {
		t.Fatal(err)
	}

	// Inject a transient SQLite failure on the very first MarkSucceeded write.
	var injectedFailures atomic.Int32
	store.beforeMarkHook = func(op string, _ int64) error {
		if op == DeliveryStatusSucceeded && injectedFailures.Add(1) == 1 {
			return errors.New("simulated transient sqlite write error")
		}
		return nil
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

	if err := disp.EnsureTail(ctx, "local", "ep1", 0); err != nil {
		t.Fatal(err)
	}
	if _, err := disp.Ingest(ctx, "local", "ep1", []api.Event{
		{EventID: "ep1:1", Seq: 1, Type: api.EventTypeTaskMoved, At: time.Now().UTC()},
		{EventID: "ep1:2", Seq: 2, Type: api.EventTypeTaskMoved, At: time.Now().UTC()},
	}); err != nil {
		t.Fatal(err)
	}

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		list, _, _, err := store.ListDeliveries(ctx, DeliveryFilter{
			ServerKey: "local",
			HookName:  "strict-settle",
			Status:    DeliveryStatusSucceeded,
		})
		if err != nil {
			t.Fatal(err)
		}
		if len(list) == 2 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}

	list, _, _, err := store.ListDeliveries(ctx, DeliveryFilter{
		ServerKey: "local",
		HookName:  "strict-settle",
		Status:    DeliveryStatusSucceeded,
	})
	if err != nil || len(list) != 2 {
		t.Fatalf("expected both deliveries to settle succeeded after transient write failure, got %+v (err=%v)", list, err)
	}
	if injectedFailures.Load() < 2 {
		t.Fatalf("expected fault injection to fire once then retry, saw %d calls", injectedFailures.Load())
	}

	mu.Lock()
	got := slices.Clone(received)
	mu.Unlock()
	want := []string{"ep1:1", "ep1:2"}
	if !slices.Equal(got, want) {
		t.Fatalf("external HTTP deliveries = %v, want %v (must never re-execute ep1:1 on settlement retry)", got, want)
	}
}
