package hooks

import (
	"context"
	"encoding/json"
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

func TestDispatcherRetriesTailSyncAfterTransientStreamHeadsFailure(t *testing.T) {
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
		"schema_version": 1, "name": "flaky-init", "mode": "webhook",
		"match": {"events": ["task.moved"]},
		"webhook": {"url": %q}
	}`, srv.URL)
	if err := os.WriteFile(filepath.Join(hooksDir, "flaky-init.json"), []byte(hookJSON), 0o600); err != nil {
		t.Fatal(err)
	}

	store, err := OpenStore(filepath.Join(root, DispatchDBName), nil)
	if err != nil {
		t.Fatal(err)
	}

	var headCalls atomic.Int32
	reg := NewRegistry(root, hooksDir, LoadOptions{Role: HostRoleServer})
	disp, err := NewDispatcher(DispatcherOptions{
		Store:    store,
		Registry: reg,
		Webhook:  NewWebhookDriver(WebhookDriverOptions{AllowPrivateWebhookTargets: true}),
		StreamHeads: func(context.Context) ([]StreamHead, error) {
			if headCalls.Add(1) == 1 {
				return nil, errors.New("simulated transient stream head failure")
			}
			return []StreamHead{{ServerKey: "local", Epoch: "ep1", HeadSeq: 50}}, nil
		},
		PollInterval:         25 * time.Millisecond,
		RescanInterval:       time.Hour, // directory fingerprint never changes!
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

	// Without touching any hook files, bounded tail-sync retry MUST recover from
	// the initial StreamHeads error and initialize the cursor at head_seq=50.
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if cur, found, err := store.GetCursor(ctx, "local", "flaky-init"); err == nil && found && cur.LastSeq == 50 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	cur, found, err := store.GetCursor(ctx, "local", "flaky-init")
	if err != nil || !found || cur.LastSeq != 50 {
		t.Fatalf("cursor after transient StreamHeads failure = (%+v, found=%v, err=%v), calls=%d", cur, found, err, headCalls.Load())
	}

	// Historical seq=50 must be skipped; new seq=51 must deliver.
	if _, err := disp.Ingest(ctx, "local", "ep1", []api.Event{
		{EventID: "ep1:50", Seq: 50, Type: api.EventTypeTaskMoved, At: time.Now().UTC()},
		{EventID: "ep1:51", Seq: 51, Type: api.EventTypeTaskMoved, At: time.Now().UTC()},
	}); err != nil {
		t.Fatal(err)
	}

	deliverDeadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deliverDeadline) {
		mu.Lock()
		n := len(received)
		mu.Unlock()
		if n == 1 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	mu.Lock()
	got := slices.Clone(received)
	mu.Unlock()
	if !slices.Equal(got, []string{"ep1:51"}) {
		t.Fatalf("delivered = %v, want [ep1:51]", got)
	}
}

func TestDispatcherSlowStreamHeadsDoesNotBlockOtherDeliveriesOrSettlements(t *testing.T) {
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
		received = append(received, r.URL.Path+":"+r.Header.Get(HeaderHookEventID))
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	writeHook := func(name string) {
		t.Helper()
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
	writeHook("active-hook")

	store, err := OpenStore(filepath.Join(root, DispatchDBName), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.EnsureCursorTail(ctx, "local", "active-hook", "ep1", 0); err != nil {
		t.Fatal(err)
	}

	// Inject one transient MarkSucceeded failure so we also prove settlement
	// retries continue progressing while StreamHeads is blocked.
	var markFailures atomic.Int32
	store.beforeMarkHook = func(op string, _ int64) error {
		if op == DeliveryStatusSucceeded && markFailures.Add(1) == 1 {
			return errors.New("simulated transient settlement error")
		}
		return nil
	}

	headBlocked := make(chan struct{})
	releaseHead := make(chan struct{})
	var blockOnce sync.Once
	var headCalls atomic.Int32

	reg := NewRegistry(root, hooksDir, LoadOptions{Role: HostRoleServer})
	disp, err := NewDispatcher(DispatcherOptions{
		Store:    store,
		Registry: reg,
		Webhook:  NewWebhookDriver(WebhookDriverOptions{AllowPrivateWebhookTargets: true}),
		StreamHeads: func(callCtx context.Context) ([]StreamHead, error) {
			if headCalls.Add(1) >= 2 {
				blockOnce.Do(func() { close(headBlocked) })
				select {
				case <-releaseHead:
				case <-callCtx.Done():
					return nil, callCtx.Err()
				}
			}
			return []StreamHead{{ServerKey: "local", Epoch: "ep1", HeadSeq: 20}}, nil
		},
		StreamHeadTimeout:    5 * time.Second,
		PollInterval:         25 * time.Millisecond,
		RescanInterval:       25 * time.Millisecond,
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
		case <-releaseHead:
		default:
			close(releaseHead)
		}
		_ = disp.Shutdown(ctx)
	}()

	// Wait for the initial Start tail-sync pass to complete, then hot-add a new
	// hook so rescanTicker triggers a slow/blocking StreamHeads call.
	initDeadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(initDeadline) && headCalls.Load() < 1 {
		time.Sleep(10 * time.Millisecond)
	}
	writeHook("new-slow-head-hook")
	select {
	case <-headBlocked:
	case <-time.After(5 * time.Second):
		t.Fatal("background rescan did not invoke blocking StreamHeads in time")
	}

	// WHILE StreamHeads is blocked, active-hook MUST deliver AND settle BOTH
	// events (including retrying the injected transient MarkSucceeded error).
	if _, err := disp.Ingest(ctx, "local", "ep1", []api.Event{
		{EventID: "ep1:1", Seq: 1, Type: api.EventTypeTaskMoved, At: time.Now().UTC()},
		{EventID: "ep1:2", Seq: 2, Type: api.EventTypeTaskMoved, At: time.Now().UTC()},
	}); err != nil {
		t.Fatal(err)
	}
	activeDeadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(activeDeadline) {
		list, _, _, err := store.ListDeliveries(ctx, DeliveryFilter{
			ServerKey: "local",
			HookName:  "active-hook",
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
		HookName:  "active-hook",
		Status:    DeliveryStatusSucceeded,
	})
	if err != nil || len(list) != 2 {
		t.Fatalf("active-hook stalled while StreamHeads was blocked: succeeded=%d err=%v", len(list), err)
	}

	// Unblock StreamHeads and confirm the hot-added hook finishes tail init at head_seq=20.
	close(releaseHead)
	curDeadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(curDeadline) {
		if cur, found, err := store.GetCursor(ctx, "local", "new-slow-head-hook"); err == nil && found && cur.LastSeq == 20 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	cur, found, err := store.GetCursor(ctx, "local", "new-slow-head-hook")
	if err != nil || !found || cur.LastSeq != 20 {
		t.Fatalf("new-slow-head-hook cursor after unblocking StreamHeads = (%+v, found=%v, err=%v)", cur, found, err)
	}
}

func TestDispatcherReloadIngestClaimInterleavingDoesNotKillValidNewDelivery(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	hooksDir := filepath.Join(root, "hooks")
	if err := os.MkdirAll(hooksDir, 0o700); err != nil {
		t.Fatal(err)
	}
	helperName := copyTestBinaryToDefDir(t, hooksDir, "interleave-helper")
	captureFile := filepath.Join(root, "interleave-capture.json")

	// Start with swap-hook configured as webhook.
	var webhookHits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		webhookHits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	hookPath := filepath.Join(hooksDir, "swap-hook.json")
	webhookJSON := fmt.Sprintf(`{
		"schema_version": 1, "name": "swap-hook", "mode": "webhook",
		"match": {"events": ["task.moved"]},
		"concurrency": 1,
		"webhook": {"url": %q}
	}`, srv.URL)
	if err := os.WriteFile(hookPath, []byte(webhookJSON), 0o600); err != nil {
		t.Fatal(err)
	}

	execJSON := fmt.Sprintf(`{
		"schema_version": 1, "name": "swap-hook", "mode": "exec",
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
	if err := disp.EnsureTail(ctx, "local", "ep1", 0); err != nil {
		t.Fatal(err)
	}

	// Deterministic interleaving: right after dispatchAvailable captures the
	// stale webhook snapshot and BEFORE it calls ClaimDue, hot-swap swap-hook
	// to exec, Reload(), and Ingest() a legitimate exec delivery (ep1:2) while
	// an older webhook delivery (ep1:1) was also queued.
	if _, err := store.IngestBatch(ctx, "local", "ep1", map[string]uint64{"swap-hook": 1}, []IngestEntry{{
		HookName:    "swap-hook",
		Mode:        ModeWebhook,
		Event:       api.Event{EventID: "ep1:1", Seq: 1, Type: api.EventTypeTaskMoved, At: time.Now().UTC()},
		MaxAttempts: 5,
	}}); err != nil {
		t.Fatal(err)
	}

	var interleaved atomic.Bool
	disp.beforeClaimHook = func() {
		if !interleaved.CompareAndSwap(false, true) {
			return
		}
		if err := os.WriteFile(hookPath, []byte(execJSON), 0o600); err != nil {
			t.Errorf("write exec hook during interleave: %v", err)
			return
		}
		disp.Reload()
		if _, err := disp.Ingest(ctx, "local", "ep1", []api.Event{{
			EventID: "ep1:2",
			Seq:     2,
			Type:    api.EventTypeTaskMoved,
			At:      time.Now().UTC(),
		}}); err != nil {
			t.Errorf("ingest exec event during interleave: %v", err)
		}
	}

	if err := disp.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer disp.Shutdown(ctx)

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		list, _, _, err := store.ListDeliveries(ctx, DeliveryFilter{ServerKey: "local", HookName: "swap-hook", Limit: 10})
		if err != nil {
			t.Fatal(err)
		}
		if len(list) == 2 && list[0].Status == DeliveryStatusSucceeded && list[1].Status == DeliveryStatusDead {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}

	if !interleaved.Load() {
		t.Fatal("beforeClaimHook interleaving did not fire")
	}
	list, _, _, err := store.ListDeliveries(ctx, DeliveryFilter{ServerKey: "local", HookName: "swap-hook", Limit: 10})
	if err != nil || len(list) != 2 {
		t.Fatalf("deliveries after interleave = (%+v, %v), want 2", list, err)
	}
	byEvent := map[string]Delivery{}
	for _, d := range list {
		byEvent[d.EventID] = d
	}
	// Legacy webhook row ep1:1 MUST be marked dead (mode mismatch), never run.
	if byEvent["ep1:1"].Status != DeliveryStatusDead || !strings.Contains(byEvent["ep1:1"].LastError, "hook mode changed") {
		t.Fatalf("legacy webhook ep1:1 = %+v, want dead with mode-change reason", byEvent["ep1:1"])
	}
	// New legitimate exec row ep1:2 MUST NOT be killed by the stale webhook snapshot; it must succeed via ExecDriver!
	if byEvent["ep1:2"].Status != DeliveryStatusSucceeded || byEvent["ep1:2"].Mode != ModeExec {
		t.Fatalf("new exec ep1:2 = %+v, want succeeded under mode=exec", byEvent["ep1:2"])
	}
	if webhookHits.Load() != 0 {
		t.Fatalf("webhook endpoint received %d unexpected hits", webhookHits.Load())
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
