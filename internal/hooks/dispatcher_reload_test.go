package hooks

import (
	"context"
	"encoding/json"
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

func TestDispatcherRescanReloadAndIngestInterleavingNeverKillsValidExecDelivery(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	hooksDir := filepath.Join(root, "hooks")
	if err := os.MkdirAll(hooksDir, 0o700); err != nil {
		t.Fatal(err)
	}
	helperName := copyTestBinaryToDefDir(t, hooksDir, "rescan-interleave-helper")
	captureFile := filepath.Join(root, "rescan-interleave-capture.json")

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	hookPath := filepath.Join(hooksDir, "race-hook.json")
	webhookV1 := fmt.Sprintf(`{
		"schema_version": 1, "name": "race-hook", "mode": "webhook",
		"match": {"events": ["task.moved"]},
		"webhook": {"url": %q}
	}`, srv.URL+"/v1")
	webhookV2 := fmt.Sprintf(`{
		"schema_version": 1, "name": "race-hook", "mode": "webhook",
		"match": {"events": ["task.moved"]},
		"webhook": {"url": %q}
	}`, srv.URL+"/v2")
	execV3 := fmt.Sprintf(`{
		"schema_version": 1, "name": "race-hook", "mode": "exec",
		"match": {"events": ["task.moved"]},
		"exec": {"command": ["{def_dir}/%s", %q, "{event_id}"]}
	}`, helperName, captureFile)

	if err := os.WriteFile(hookPath, []byte(webhookV1), 0o600); err != nil {
		t.Fatal(err)
	}

	store, err := OpenStore(filepath.Join(root, DispatchDBName), nil)
	if err != nil {
		t.Fatal(err)
	}
	reg := NewRegistry(root, hooksDir, LoadOptions{Role: HostRoleServer, AllowExecHooks: true})
	disp, err := NewDispatcher(DispatcherOptions{
		Store:    store,
		Registry: reg,
		Webhook:  NewWebhookDriver(WebhookDriverOptions{AllowPrivateWebhookTargets: true}),
		Exec: NewExecDriver(ExecDriverOptions{
			BaseEnv: func() []string {
				return append(os.Environ(), execHelperModeEnv+"=capture")
			},
		}),
		PollInterval:         25 * time.Millisecond,
		RescanInterval:       25 * time.Millisecond,
		PruneInterval:        time.Hour,
		CloseStoreOnShutdown: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := disp.EnsureTail(ctx, "local", "ep1", 0); err != nil {
		t.Fatal(err)
	}

	// Register the hook BEFORE Start so there is no data race with loop().
	var armed atomic.Bool
	cleanupPaused := make(chan struct{})
	releaseCleanup := make(chan struct{})
	var pauseOnce sync.Once
	disp.beforeModeCleanupHook = func() {
		if !armed.Load() {
			return
		}
		pauseOnce.Do(func() {
			close(cleanupPaused)
			<-releaseCleanup
		})
	}

	if err := disp.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer func() {
		select {
		case <-releaseCleanup:
		default:
			close(releaseCleanup)
		}
		_ = disp.Shutdown(ctx)
	}()

	// Arm pause and trigger automatic rescan with webhookV2 (different mtime/size).
	armed.Store(true)
	future := time.Now().Add(2 * time.Second)
	if err := os.WriteFile(hookPath, []byte(webhookV2+" "), 0o600); err != nil {
		t.Fatal(err)
	}
	_ = os.Chtimes(hookPath, future, future)

	select {
	case <-cleanupPaused:
	case <-time.After(5 * time.Second):
		t.Fatal("automatic rescan did not reach mode cleanup in time")
	}

	// While rescan holds defMu during webhookV2 cleanup, write execV3 and start
	// concurrent manual Reload() + Ingest(). Because defMu serializes definition
	// publication, cleanup, and Ingest, manual Reload() + Ingest() cannot slip in
	// ahead of webhookV2's cleanup and get killed by it.
	if err := os.WriteFile(hookPath, []byte(execV3), 0o600); err != nil {
		t.Fatal(err)
	}
	reloadDone := make(chan struct{})
	go func() {
		defer close(reloadDone)
		disp.Reload()
		if _, err := disp.Ingest(ctx, "local", "ep1", []api.Event{{
			EventID: "ep1:1",
			Seq:     1,
			Type:    api.EventTypeTaskMoved,
			At:      time.Now().UTC(),
		}}); err != nil {
			t.Errorf("concurrent Ingest failed: %v", err)
		}
	}()

	time.Sleep(30 * time.Millisecond)
	close(releaseCleanup)

	select {
	case <-reloadDone:
	case <-time.After(5 * time.Second):
		t.Fatal("concurrent Reload+Ingest did not complete in time")
	}

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		list, _, _, err := store.ListDeliveries(ctx, DeliveryFilter{ServerKey: "local", HookName: "race-hook", Status: DeliveryStatusSucceeded})
		if err != nil {
			t.Fatal(err)
		}
		if len(list) == 1 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}

	list, _, _, err := store.ListDeliveries(ctx, DeliveryFilter{ServerKey: "local", HookName: "race-hook", Limit: 10})
	if err != nil || len(list) != 1 || list[0].Status != DeliveryStatusSucceeded || list[0].Mode != ModeExec {
		t.Fatalf("exec delivery after rescan/reload/ingest interleaving = (%+v, %v), want 1 succeeded exec row", list, err)
	}
	raw, err := os.ReadFile(captureFile)
	if err != nil {
		t.Fatalf("read exec capture file: %v", err)
	}
	var capData execHelperCapture
	if err := json.Unmarshal(raw, &capData); err != nil || !slices.Equal(capData.Args, []string{"ep1:1"}) {
		t.Fatalf("exec capture = (%+v, %v), want args=[ep1:1]", capData, err)
	}
}

func TestDispatcherInFlightWebhook503AfterHotSwapToStrictExecDoesNotBlockNewExec(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	hooksDir := filepath.Join(root, "hooks")
	if err := os.MkdirAll(hooksDir, 0o700); err != nil {
		t.Fatal(err)
	}
	helperName := copyTestBinaryToDefDir(t, hooksDir, "inflight-swap-helper")
	captureFile := filepath.Join(root, "inflight-swap-capture.json")

	inFlightEntered := make(chan struct{})
	release503 := make(chan struct{})
	var enterOnce sync.Once
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		enterOnce.Do(func() { close(inFlightEntered) })
		<-release503
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer srv.Close()

	hookPath := filepath.Join(hooksDir, "swap-live.json")
	webhookJSON := fmt.Sprintf(`{
		"schema_version": 1, "name": "swap-live", "mode": "webhook",
		"match": {"events": ["task.moved"]},
		"concurrency": 1,
		"webhook": {"url": %q},
		"retry": {"max_attempts": 5, "initial_backoff": "5m", "max_backoff": "5m"}
	}`, srv.URL)
	if err := os.WriteFile(hookPath, []byte(webhookJSON), 0o600); err != nil {
		t.Fatal(err)
	}

	execJSON := fmt.Sprintf(`{
		"schema_version": 1, "name": "swap-live", "mode": "exec",
		"match": {"events": ["task.moved"]},
		"concurrency": 1,
		"exec": {"command": ["{def_dir}/%s", %q, "{event_id}"]}
	}`, helperName, captureFile)

	store, err := OpenStore(filepath.Join(root, DispatchDBName), nil)
	if err != nil {
		t.Fatal(err)
	}
	reg := NewRegistry(root, hooksDir, LoadOptions{Role: HostRoleServer, AllowExecHooks: true})
	disp, err := NewDispatcher(DispatcherOptions{
		Store:    store,
		Registry: reg,
		Webhook:  NewWebhookDriver(WebhookDriverOptions{AllowPrivateWebhookTargets: true}),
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
	if err := disp.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer func() {
		select {
		case <-release503:
		default:
			close(release503)
		}
		_ = disp.Shutdown(ctx)
	}()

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

	select {
	case <-inFlightEntered:
	case <-time.After(5 * time.Second):
		t.Fatal("in-flight webhook delivery did not start in time")
	}

	// Hot-swap swap-live to default strict-order Exec and enqueue ep1:2 while
	// ep1:1 is still running.
	if err := os.WriteFile(hookPath, []byte(execJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	disp.Reload()
	if _, err := disp.Ingest(ctx, "local", "ep1", []api.Event{{
		EventID: "ep1:2",
		Seq:     2,
		Type:    api.EventTypeTaskMoved,
		At:      time.Now().UTC(),
	}}); err != nil {
		t.Fatal(err)
	}

	// Release in-flight webhook 503. ep1:1 MUST NOT wedge head-of-line in
	// retry_wait; ep1:2 MUST execute via ExecDriver and succeed.
	close(release503)

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		list, _, _, err := store.ListDeliveries(ctx, DeliveryFilter{ServerKey: "local", HookName: "swap-live", Limit: 10})
		if err != nil {
			t.Fatal(err)
		}
		if len(list) == 2 && list[0].Status == DeliveryStatusSucceeded && list[1].Status == DeliveryStatusDead {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}

	list, _, _, err := store.ListDeliveries(ctx, DeliveryFilter{ServerKey: "local", HookName: "swap-live", Limit: 10})
	if err != nil || len(list) != 2 {
		t.Fatalf("deliveries after in-flight 503 hot-swap = (%+v, %v)", list, err)
	}
	byEv := map[string]Delivery{}
	for _, d := range list {
		byEv[d.EventID] = d
	}
	if byEv["ep1:1"].Status != DeliveryStatusDead || !strings.Contains(byEv["ep1:1"].LastError, "hook mode changed") {
		t.Fatalf("in-flight webhook ep1:1 = %+v, want dead with mode-change reason", byEv["ep1:1"])
	}
	if byEv["ep1:2"].Status != DeliveryStatusSucceeded || byEv["ep1:2"].Mode != ModeExec {
		t.Fatalf("new strict-order exec ep1:2 = %+v, want succeeded", byEv["ep1:2"])
	}
	raw, err := os.ReadFile(captureFile)
	if err != nil {
		t.Fatalf("read exec capture file: %v", err)
	}
	var capData execHelperCapture
	if err := json.Unmarshal(raw, &capData); err != nil || !slices.Equal(capData.Args, []string{"ep1:2"}) {
		t.Fatalf("exec capture = (%+v, %v), want args=[ep1:2]", capData, err)
	}
}

func TestDispatcherInFlightStreamHeadsDoesNotAssignStaleCursorToNewHook(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	hooksDir := filepath.Join(root, "hooks")
	if err := os.MkdirAll(hooksDir, 0o700); err != nil {
		t.Fatal(err)
	}

	var (
		mu       sync.Mutex
		hookBGot []string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/hook-b" {
			mu.Lock()
			hookBGot = append(hookBGot, r.Header.Get(HeaderHookEventID))
			mu.Unlock()
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	writeHook := func(name string) {
		t.Helper()
		body := fmt.Sprintf(`{
			"schema_version": 1, "name": %q, "mode": "webhook",
			"match": {"events": ["task.moved"]},
			"webhook": {"url": %q}
		}`, name, srv.URL+"/"+name)
		if err := os.WriteFile(filepath.Join(hooksDir, name+".json"), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	writeHook("hook-a")

	store, err := OpenStore(filepath.Join(root, DispatchDBName), nil)
	if err != nil {
		t.Fatal(err)
	}

	call1Started := make(chan struct{})
	releaseCall1 := make(chan struct{})
	var callNum atomic.Int32
	var headSeq atomic.Uint64
	headSeq.Store(100)

	reg := NewRegistry(root, hooksDir, LoadOptions{Role: HostRoleServer})
	disp, err := NewDispatcher(DispatcherOptions{
		Store:    store,
		Registry: reg,
		Webhook:  NewWebhookDriver(WebhookDriverOptions{AllowPrivateWebhookTargets: true}),
		StreamHeads: func(callCtx context.Context) ([]StreamHead, error) {
			n := callNum.Add(1)
			seq := headSeq.Load()
			if n == 1 {
				close(call1Started)
				select {
				case <-releaseCall1:
				case <-callCtx.Done():
					return nil, callCtx.Err()
				}
			}
			return []StreamHead{{ServerKey: "local", Epoch: "ep1", HeadSeq: seq}}, nil
		},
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
	defer func() {
		select {
		case <-releaseCall1:
		default:
			close(releaseCall1)
		}
		_ = disp.Shutdown(ctx)
	}()

	select {
	case <-call1Started:
	case <-time.After(5 * time.Second):
		t.Fatal("StreamHeads call #1 did not start in time")
	}

	// Stream advances to 110, user adds hook-b and reloads while call #1 is in-flight.
	headSeq.Store(110)
	writeHook("hook-b")
	disp.Reload()

	// Release stale call #1 (returning headSeq=100). Stale result MUST be rejected
	// so hook-b receives cursor 110 from call #2, never 100.
	close(releaseCall1)

	curDeadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(curDeadline) {
		if cur, found, err := store.GetCursor(ctx, "local", "hook-b"); err == nil && found {
			if cur.LastSeq != 110 {
				t.Fatalf("hook-b received stale cursor last_seq=%d, want 110", cur.LastSeq)
			}
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	cur, found, err := store.GetCursor(ctx, "local", "hook-b")
	if err != nil || !found || cur.LastSeq != 110 {
		t.Fatalf("hook-b cursor = (%+v, found=%v, err=%v), want last_seq=110", cur, found, err)
	}

	// Ingest catch-up 101..110 + live 111: hook-b MUST receive ONLY ep1:111.
	if _, err := disp.Ingest(ctx, "local", "ep1", []api.Event{
		{EventID: "ep1:101", Seq: 101, Type: api.EventTypeTaskMoved, At: time.Now().UTC()},
		{EventID: "ep1:110", Seq: 110, Type: api.EventTypeTaskMoved, At: time.Now().UTC()},
		{EventID: "ep1:111", Seq: 111, Type: api.EventTypeTaskMoved, At: time.Now().UTC()},
	}); err != nil {
		t.Fatal(err)
	}

	deliverDeadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deliverDeadline) {
		mu.Lock()
		n := len(hookBGot)
		mu.Unlock()
		if n >= 1 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	mu.Lock()
	gotB := slices.Clone(hookBGot)
	mu.Unlock()
	if !slices.Equal(gotB, []string{"ep1:111"}) {
		t.Fatalf("hook-b delivered = %v, want ONLY [ep1:111]", gotB)
	}
}

func TestDispatcherReloadConcurrencyShrinkSerializesNewTarget(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	hooksDir := filepath.Join(root, "hooks")
	if err := os.MkdirAll(hooksDir, 0o700); err != nil {
		t.Fatal(err)
	}

	var (
		mu          sync.Mutex
		oldHits     atomic.Int32
		newInFlight atomic.Int32
		newPeak     atomic.Int32
		newOrder    []string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/old" {
			oldHits.Add(1)
			w.WriteHeader(http.StatusOK)
			return
		}
		cur := newInFlight.Add(1)
		for {
			prev := newPeak.Load()
			if cur <= prev || newPeak.CompareAndSwap(prev, cur) {
				break
			}
		}
		evID := r.Header.Get(HeaderHookEventID)
		if evID == "ep1:1" {
			time.Sleep(80 * time.Millisecond)
		}
		mu.Lock()
		newOrder = append(newOrder, evID)
		mu.Unlock()
		newInFlight.Add(-1)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	hookPath := filepath.Join(hooksDir, "shrink-hook.json")
	v1JSON := fmt.Sprintf(`{
		"schema_version": 1, "name": "shrink-hook", "mode": "webhook",
		"match": {"events": ["task.moved"]},
		"concurrency": 2,
		"webhook": {"url": %q}
	}`, srv.URL+"/old")
	v2JSON := fmt.Sprintf(`{
		"schema_version": 1, "name": "shrink-hook", "mode": "webhook",
		"match": {"events": ["task.moved"]},
		"concurrency": 1,
		"webhook": {"url": %q}
	}`, srv.URL+"/new")
	if err := os.WriteFile(hookPath, []byte(v1JSON), 0o600); err != nil {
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
	if err := disp.EnsureTail(ctx, "local", "ep1", 0); err != nil {
		t.Fatal(err)
	}
	if _, err := disp.Ingest(ctx, "local", "ep1", []api.Event{
		{EventID: "ep1:1", Seq: 1, Type: api.EventTypeTaskMoved, At: time.Now().UTC()},
		{EventID: "ep1:2", Seq: 2, Type: api.EventTypeTaskMoved, At: time.Now().UTC()},
	}); err != nil {
		t.Fatal(err)
	}

	// Right after dispatchAvailable snapshots v1 (concurrency=2, /old) and before
	// ClaimDue claims 2 rows, reload shrink-hook to v2 (concurrency=1, /new).
	// Stale claimed rows MUST be released and re-claimed serially under v2.
	var shrunk atomic.Bool
	disp.beforeClaimHook = func() {
		if !shrunk.CompareAndSwap(false, true) {
			return
		}
		if err := os.WriteFile(hookPath, []byte(v2JSON), 0o600); err != nil {
			t.Errorf("write v2 shrink hook: %v", err)
			return
		}
		disp.Reload()
	}

	if err := disp.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer disp.Shutdown(ctx)

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		list, _, _, err := store.ListDeliveries(ctx, DeliveryFilter{ServerKey: "local", HookName: "shrink-hook", Status: DeliveryStatusSucceeded})
		if err != nil {
			t.Fatal(err)
		}
		if len(list) == 2 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}

	if !shrunk.Load() {
		t.Fatal("beforeClaimHook shrink trigger did not fire")
	}
	if oldHits.Load() != 0 {
		t.Fatalf("/old target received %d unexpected hits", oldHits.Load())
	}
	if peak := newPeak.Load(); peak != 1 {
		t.Fatalf("/new target peak concurrency = %d, want strictly 1 after concurrency shrink", peak)
	}
	mu.Lock()
	gotOrder := slices.Clone(newOrder)
	mu.Unlock()
	if !slices.Equal(gotOrder, []string{"ep1:1", "ep1:2"}) {
		t.Fatalf("/new delivery order = %v, want [ep1:1 ep1:2]", gotOrder)
	}
	list, _, _, err := store.ListDeliveries(ctx, DeliveryFilter{ServerKey: "local", HookName: "shrink-hook", Limit: 10})
	if err != nil || len(list) != 2 {
		t.Fatalf("ListDeliveries = (%+v, %v)", list, err)
	}
	for _, d := range list {
		if d.Status != DeliveryStatusSucceeded || d.Attempts != 1 {
			t.Fatalf("delivery %s = (status=%s attempts=%d), want (succeeded, 1)", d.EventID, d.Status, d.Attempts)
		}
	}
}
