package server

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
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
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/hooks"
	"github.com/dualface/kander/v2/internal/server/eventstore"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestServerHookExecHelperProcess(t *testing.T) {
	if os.Getenv("KANDER_SERVER_HOOK_HELPER") != "1" {
		return
	}
	idx := slices.Index(os.Args, "--")
	if idx < 0 || idx+1 >= len(os.Args) {
		os.Exit(2)
	}
	outPath := os.Args[idx+1]
	stdinBytes, _ := io.ReadAll(os.Stdin)
	cwd, _ := os.Getwd()
	envMap := make(map[string]string)
	for _, kv := range os.Environ() {
		if k, v, ok := strings.Cut(kv, "="); ok {
			envMap[k] = v
		}
	}
	payload, _ := json.Marshal(struct {
		Args  []string          `json:"args"`
		CWD   string            `json:"cwd"`
		Stdin string            `json:"stdin"`
		Env   map[string]string `json:"env"`
	}{
		Args:  os.Args[idx+2:],
		CWD:   cwd,
		Stdin: string(stdinBytes),
		Env:   envMap,
	})
	if err := os.WriteFile(outPath, payload, 0o600); err != nil {
		os.Exit(3)
	}
	os.Exit(0)
}

func writeHookJSONFile(t *testing.T, dir, name string, def any) string {
	t.Helper()
	testassert.NoErr(t, os.MkdirAll(dir, 0o700))

	raw, err := json.MarshalIndent(def, "", "  ")
	testassert.NoErr(t, err)

	path := filepath.Join(dir, name+".json")
	testassert.NoErr(t, os.WriteFile(path, raw, 0o600))

	return path
}

func waitForHookCondition(t *testing.T, timeout time.Duration, desc string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", desc)
}

func registerProjectAndCreateTask(t *testing.T, s *Server, projectName, slug string) (api.Project, api.Task) {
	t.Helper()
	ts := httptest.NewServer(s.Handler())
	defer ts.Close()
	cl, err := client.New(ts.URL, "c-hook-test")
	testassert.NoErr(t, err)

	info, err := cl.Register(t.Context(), projectName, "")
	testassert.NoErr(t, err, "register project")

	task, err := cl.Project(info.ID).NewTask(t.Context(), client.NewKey(), api.NewTask{Type: "feature", Slug: slug, Title: "Hook test " + slug, Difficulty: "routine", Risk: "low", Scale: "S"})
	testassert.NoErr(t, err, "newTask")

	return info, task
}

func moveTaskToTodo(t *testing.T, s *Server, projectID, taskID string) api.Task {
	t.Helper()
	ts := httptest.NewServer(s.Handler())
	defer ts.Close()
	cl, err := client.New(ts.URL, "c-hook-test")
	testassert.NoErr(t, err)

	proj := cl.Project(projectID)
	spec, err := proj.Document(t.Context(), taskID, "spec.md")
	testassert.NoErr(t, err)

	body := strings.ReplaceAll(spec.Text, "<FILL_IN>", "filled value")
	body = strings.Replace(body, "## DISCUSSION\n", "## DISCUSSION\n\n- SELF_REVIEW: ok\n- CARD_REVIEW: PASS\n", 1)
	testassert.NoErr(t, testassert.ErrOf(proj.PutDocument(t.Context(), client.NewKey(), taskID, api.Document{Path: "spec.md", Text: body, ExpectedRevision: spec.ExpectedRevision}, nil)), "putDocument")

	task, err := proj.Move(t.Context(), client.NewKey(), taskID, api.Move{State: "todo"}, nil)
	testassert.NoErr(t, err, "move to todo")

	return task
}

func adminRequest(t *testing.T, handler http.Handler, method, path, peer, token string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		testassert.NoErr(t, err)

		reader = bytes.NewReader(raw)
	}
	req := httptest.NewRequest(method, path, reader)
	req.RemoteAddr = peer
	if token != "" {
		req.Header.Set(api.HeaderAdminToken, token)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func TestServerEventHooksWebhookAndExecEndToEnd(t *testing.T) {
	t.Parallel()
	dataDir := FastTempDir(t)
	testassert.NoErr(t, writeRegistryState(dataDir, registry{}, true))
	hooksDir := filepath.Join(dataDir, hooks.HooksDirName)
	testassert.NoErr(t, os.MkdirAll(hooksDir, 0o700))

	const webhookSecret = "super-secret-signing-key"
	secretPath := filepath.Join(hooksDir, "webhook.secret")
	testassert.NoErr(t, os.WriteFile(secretPath, []byte(webhookSecret+"\n"), 0o600))

	var (
		whMu      sync.Mutex
		whHeaders http.Header
		whBody    []byte
		whCount   atomic.Int32
	)
	whServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		whMu.Lock()
		whHeaders = r.Header.Clone()
		whBody = body
		whMu.Unlock()
		whCount.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer whServer.Close()

	writeHookJSONFile(t, hooksDir, "move-webhook", map[string]any{
		"schema_version": 1,
		"name":           "move-webhook",
		"mode":           "webhook",
		"match":          map[string]any{"events": []string{"task.moved"}},

		"webhook": map[string]any{"url": whServer.URL + "/hook", "signing": map[string]any{"algorithm": "hmac-sha256", "secret_file": "{def_dir}/webhook.secret"}},
	})

	execBin, err := os.Executable()
	testassert.NoErr(t, err)

	execOutPath := filepath.Join(FastTempDir(t), "exec-capture.json")
	writeHookJSONFile(t, hooksDir, "move-exec", map[string]any{
		"schema_version": 1,
		"name":           "move-exec",
		"mode":           "exec",
		"match":          map[string]any{"events": []string{"task.moved"}},

		"exec": map[string]any{"command": []string{execBin, "-test.run=^TestServerHookExecHelperProcess$", "--", execOutPath, "{task_id}", "{state}"}, "env": map[string]string{"KANDER_SERVER_HOOK_HELPER": "1"}},
	})

	s, err := Open(Options{DataDir: dataDir, Version: "test-v2", Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), HooksPolicy: ServerHooksPolicy{Enabled: true, AllowExecHooks: true, AllowPrivateWebhookTargets: true}})
	testassert.NoErr(t, err, "Open")

	defer s.Close()

	proj, task := registerProjectAndCreateTask(t, s, "hook-demo", "e2e-move")
	moveTaskToTodo(t, s, proj.ID, task.TaskID)

	waitForHookCondition(t, 10*time.Second, "webhook delivery", func() bool {
		return whCount.Load() >= 1
	})
	waitForHookCondition(t, 10*time.Second, "exec capture file", func() bool {
		_, statErr := os.Stat(execOutPath)
		return statErr == nil
	})

	whMu.Lock()
	gotHeaders := whHeaders.Clone()
	gotBody := append([]byte(nil), whBody...)
	whMu.Unlock()
	testassert.NotEq(t, gotHeaders.Get(hooks.HeaderHookEventID), "", "missing %s header", hooks.HeaderHookEventID)
	testassert.Eq(t, gotHeaders.Get(api.HeaderEventSource), "hook:move-webhook", "event source header = %q, want hook:move-webhook", gotHeaders.Get(api.HeaderEventSource))
	testassert.Eq(t, gotHeaders.Get(api.HeaderEventHop), "1", "event hop header = %q, want 1", gotHeaders.Get(api.HeaderEventHop))

	ts := gotHeaders.Get(hooks.HeaderWebhookTimestamp)
	sig := gotHeaders.Get(hooks.HeaderWebhookSignature)
	mac := hmac.New(sha256.New, []byte(webhookSecret))
	mac.Write([]byte(ts))
	mac.Write([]byte("."))
	mac.Write(gotBody)
	wantSig := "sha256=" + hex.EncodeToString(mac.Sum(nil))
	testassert.Eq(t, sig, wantSig, "webhook signature = %q, want %q", sig, wantSig)

	rawCapture, err := os.ReadFile(execOutPath)
	testassert.NoErr(t, err)

	var capData struct {
		Args  []string          `json:"args"`
		Stdin string            `json:"stdin"`
		Env   map[string]string `json:"env"`
	}
	testassert.NoErr(t, json.Unmarshal(rawCapture, &capData))
	testassert.True(t, slices.Equal(capData.Args, []string{task.TaskID, "todo"}), "exec args = %v, want [%s todo]", capData.Args, task.TaskID)
	testassert.False(t, capData.Env["KANDER_EVENT_SOURCE"] != "hook:move-exec" || capData.Env["KANDER_EVENT_HOP"] != "1", "unexpected exec loop env: source=%q hop=%q", capData.Env["KANDER_EVENT_SOURCE"], capData.Env["KANDER_EVENT_HOP"])

	handler := s.Handler()
	waitForHookCondition(t, 10*time.Second, "both deliveries settled succeeded", func() bool {
		rec := adminRequest(t, handler, http.MethodGet, api.ServerHookDeliveriesRoute+"?status=succeeded", "127.0.0.1:4567", s.adminToken, nil)
		if rec.Code != http.StatusOK {
			return false
		}
		var page api.ServerHookDeliveryPage
		if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
			return false
		}
		return len(page.Deliveries) == 2
	})
}

func TestServerEventHooksMinPinnedEventSeqAndExpiry(t *testing.T) {
	t.Parallel()
	dataDir := FastTempDir(t)
	testassert.NoErr(t, writeRegistryState(dataDir, registry{}, true))
	hooksDir := filepath.Join(dataDir, hooks.HooksDirName)

	whServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer whServer.Close()
	writeHookJSONFile(t, hooksDir, "pin-hook", map[string]any{"schema_version": 1, "name": "pin-hook", "mode": "webhook", "match": map[string]any{"events": []string{"task.*"}}, "webhook": map[string]any{"url": whServer.URL}})

	baseTime := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	var nowNS atomic.Int64
	nowNS.Store(baseTime.UnixNano())
	clock := func() time.Time { return time.Unix(0, nowNS.Load()).UTC() }

	s, err := Open(Options{DataDir: dataDir, Version: "test-v2", Now: clock, EventMaxAge: time.Hour, Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), HooksPolicy: ServerHooksPolicy{Enabled: true, AllowPrivateWebhookTargets: true, PinMaxAge: 7 * 24 * time.Hour}})
	testassert.NoErr(t, err, "Open")

	defer s.Close()

	proj, _ := registerProjectAndCreateTask(t, s, "pin-proj", "t1")
	for _, slug := range []string{"t2", "t3", "t4"} {
		registerProjectAndCreateTask(t, s, proj.Name, slug)
	}

	_, headSeq, err := s.events.headCursor(t.Context())
	testassert.NoErr(t, err)

	waitForHookCondition(t, 5*time.Second, "hook cursor reaches head", func() bool {
		cur, found, getErr := s.eventHooks.Store().GetCursor(t.Context(), serverHookKey, "pin-hook")
		return getErr == nil && found && cur.LastSeq >= headSeq
	})

	pinSeq := headSeq - 2
	testassert.NoErr(t, testassert.ErrOf(s.eventHooks.Store().RecordCursorReset(t.Context(), serverHookKey, "pin-hook", s.events.epoch(), pinSeq)))

	nowNS.Store(baseTime.Add(2 * time.Hour).UnixNano())
	s.pruneEventsOnce(t.Context())

	histAfterPin, err := s.events.queryHistory(t.Context(), eventstore.HistoryRequest{Order: "asc", Limit: 100})
	testassert.NoErr(t, err)
	testassert.False(t, histAfterPin.PrunedThrough >= pinSeq, "pruned_through_seq=%d should stay below pinned seq %d", histAfterPin.PrunedThrough, pinSeq)

	foundPinned := false
	for _, ev := range histAfterPin.Events {
		if ev.Seq == pinSeq {
			foundPinned = true
			break
		}
	}
	testassert.True(t, foundPinned, "expected event seq %d to remain protected by MinPinnedEventSeq", pinSeq)

	nowNS.Store(baseTime.Add(7*24*time.Hour + 2*time.Hour).UnixNano())
	s.pruneEventsOnce(t.Context())

	histAfterExpiry, err := s.events.queryHistory(t.Context(), eventstore.HistoryRequest{Order: "asc", Limit: 100})
	testassert.NoErr(t, err)
	testassert.False(t, histAfterExpiry.PrunedThrough < headSeq, "expected expired hook pin to allow pruning through %d, got pruned_through=%d", headSeq, histAfterExpiry.PrunedThrough)
}

func TestServerEventHooksAdminRoutesAuthAndOperations(t *testing.T) {
	t.Parallel()
	dataDir := FastTempDir(t)
	testassert.NoErr(t, writeRegistryState(dataDir, registry{}, true))
	hooksDir := filepath.Join(dataDir, hooks.HooksDirName)

	var (
		failWebhook atomic.Bool
		hits        atomic.Int32
	)
	failWebhook.Store(true)
	whServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		if failWebhook.Load() {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer whServer.Close()

	writeHookJSONFile(t, hooksDir, "retry-hook", map[string]any{"schema_version": 1, "name": "retry-hook", "mode": "webhook", "match": map[string]any{"events": []string{"task.created"}}, "webhook": map[string]any{"url": whServer.URL}, "retry": map[string]any{"max_attempts": 1}})

	s, err := Open(Options{DataDir: dataDir, Version: "test-v2", Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), HooksPolicy: ServerHooksPolicy{Enabled: true, AllowPrivateWebhookTargets: true}})
	testassert.NoErr(t, err)

	defer s.Close()
	handler := s.Handler()

	routes := []struct {
		method string
		path   string
		body   any
	}{
		{http.MethodGet, api.ServerHooksRoute, nil},
		{http.MethodGet, api.ServerHookDeliveriesRoute, nil},
		{http.MethodPost, api.ServerHookRetryRoute, api.ServerHookRetryRequest{Dead: true}},
		{http.MethodPost, api.ServerHookReloadRoute, nil},
	}
	for _, rt := range routes {
		for _, tc := range []struct {
			peer, token string
		}{{"192.0.2.1:4567", s.adminToken}, {"127.0.0.1:4567", ""}, {"127.0.0.1:4567", strings.Repeat("b", 64)}} {
			rec := adminRequest(t, handler, rt.method, rt.path, tc.peer, tc.token, rt.body)
			testassert.Eq(t, rec.Code, http.StatusForbidden, "%s %s peer=%s tokenLen=%d: status=%d want 403 body=%s", rt.method, rt.path, tc.peer, len(tc.token), rec.Code, rec.Body.String())
			testassert.NotContains(t, rec.Body.String(), s.adminToken, "admin token leaked in 403 response")
		}
	}

	registerProjectAndCreateTask(t, s, "admin-proj", "dead-1")

	var deadID int64
	waitForHookCondition(t, 10*time.Second, "delivery marked dead", func() bool {
		rec := adminRequest(t, handler, http.MethodGet, api.ServerHookDeliveriesRoute+"?hook=retry-hook&status=dead", "127.0.0.1:4567", s.adminToken, nil)
		if rec.Code != http.StatusOK {
			return false
		}
		var page api.ServerHookDeliveryPage
		if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
			return false
		}
		if len(page.Deliveries) == 1 {
			deadID = page.Deliveries[0].ID
			return true
		}
		return false
	})

	badStatus := adminRequest(t, handler, http.MethodGet, api.ServerHookDeliveriesRoute+"?status=invalid", "127.0.0.1:4567", s.adminToken, nil)
	testassert.Eq(t, badStatus.Code, http.StatusBadRequest, "invalid status code = %d, want 400", badStatus.Code)

	badRetry := adminRequest(t, handler, http.MethodPost, api.ServerHookRetryRoute, "127.0.0.1:4567", s.adminToken, api.ServerHookRetryRequest{})
	testassert.Eq(t, badRetry.Code, http.StatusBadRequest, "empty retry code = %d, want 400", badRetry.Code)

	listRec := adminRequest(t, handler, http.MethodGet, api.ServerHooksRoute, "[::1]:4567", s.adminToken, nil)
	testassert.Eq(t, listRec.Code, http.StatusOK, "GET /server/hooks status=%d body=%s", listRec.Code, listRec.Body.String())

	var list api.ServerHookList
	testassert.NoErr(t, json.Unmarshal(listRec.Body.Bytes(), &list))
	testassert.False(t, len(list.Hooks) != 1 || list.Hooks[0].Name != "retry-hook" || list.Hooks[0].DeadCount != 1, "unexpected hook list: %+v", list)

	failWebhook.Store(false)
	retryRec := adminRequest(t, handler, http.MethodPost, api.ServerHookRetryRoute, "127.0.0.1:4567", s.adminToken, api.ServerHookRetryRequest{DeliveryIDs: []int64{deadID}})
	testassert.Eq(t, retryRec.Code, http.StatusOK, "POST /server/hooks/retry status=%d body=%s", retryRec.Code, retryRec.Body.String())

	var retryRes api.ServerHookRetryResult
	testassert.NoErr(t, json.Unmarshal(retryRec.Body.Bytes(), &retryRes))
	testassert.False(t, retryRes.Requeued != 1 || !slices.Equal(retryRes.DeliveryIDs, []int64{deadID}), "unexpected retry result: %+v", retryRes)

	waitForHookCondition(t, 10*time.Second, "retried delivery succeeded", func() bool {
		rec := adminRequest(t, handler, http.MethodGet, api.ServerHookDeliveriesRoute+"?hook=retry-hook&status=succeeded", "127.0.0.1:4567", s.adminToken, nil)
		if rec.Code != http.StatusOK {
			return false
		}
		var page api.ServerHookDeliveryPage
		return json.Unmarshal(rec.Body.Bytes(), &page) == nil && len(page.Deliveries) == 1 && page.Deliveries[0].ID == deadID
	})

	var reloadedHits atomic.Int32
	wh2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		reloadedHits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer wh2.Close()
	writeHookJSONFile(t, hooksDir, "hot-hook", map[string]any{"schema_version": 1, "name": "hot-hook", "mode": "webhook", "match": map[string]any{"events": []string{"task.created"}}, "webhook": map[string]any{"url": wh2.URL}})
	testassert.NoErr(t, os.WriteFile(filepath.Join(hooksDir, "broken.json"), []byte(`{"schema_version":99}`), 0o600))

	reloadRec := adminRequest(t, handler, http.MethodPost, api.ServerHookReloadRoute, "127.0.0.1:4567", s.adminToken, nil)
	testassert.Eq(t, reloadRec.Code, http.StatusOK, "POST /server/hooks/reload status=%d body=%s", reloadRec.Code, reloadRec.Body.String())

	var reloadRes api.ServerHookReloadResult
	testassert.NoErr(t, json.Unmarshal(reloadRec.Body.Bytes(), &reloadRes))
	testassert.False(t, reloadRes.Loaded != 2 || reloadRes.Failed != 1, "unexpected reload result: %+v", reloadRes)

	registerProjectAndCreateTask(t, s, "admin-proj", "after-reload")
	waitForHookCondition(t, 10*time.Second, "hot-reloaded hook receives event", func() bool {
		return reloadedHits.Load() >= 1
	})
}

func TestServerEventHooksGracefulShutdownAndCleanClose(t *testing.T) {
	t.Parallel()
	dataDir := FastTempDir(t)
	testassert.NoErr(t, writeRegistryState(dataDir, registry{}, true))
	hooksDir := filepath.Join(dataDir, hooks.HooksDirName)

	var hits atomic.Int32
	whServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer whServer.Close()
	writeHookJSONFile(t, hooksDir, "close-hook", map[string]any{"schema_version": 1, "name": "close-hook", "mode": "webhook", "match": map[string]any{"events": []string{"task.created"}}, "webhook": map[string]any{"url": whServer.URL}})

	s, err := Open(Options{DataDir: dataDir, Version: "test-v2", Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), HooksPolicy: ServerHooksPolicy{Enabled: true, AllowPrivateWebhookTargets: true}})
	testassert.NoErr(t, err)

	registerProjectAndCreateTask(t, s, "shutdown-proj", "clean-1")
	waitForHookCondition(t, 10*time.Second, "delivery completed before close", func() bool {
		return hits.Load() >= 1
	})
	testassert.NoErr(t, s.Close(), "Close")

	reopened, err := hooks.OpenStore(filepath.Join(dataDir, hooks.DispatchDBName), nil)
	testassert.NoErr(t, err, "reopen dispatch.sqlite after Close")

	defer reopened.Close()
	cursors, err := reopened.ListCursors(t.Context(), serverHookKey)
	testassert.False(t, err != nil || len(cursors) != 1 || cursors[0].LastSeq == 0, "expected persisted cursor after clean shutdown, got cursors=%+v err=%v", cursors, err)

	_, pinnedSeq, err := loadOfflineEventRetention(t.Context(), dataDir, time.Now().UTC())
	testassert.NoErr(t, err, "loadOfflineEventRetention after clean shutdown")
	testassert.Eq(t, pinnedSeq, cursors[0].LastSeq, "saved clean-shutdown pinned_seq = %d, want %d", pinnedSeq, cursors[0].LastSeq)

	_, expiredPin, err := loadOfflineEventRetention(t.Context(), dataDir, time.Now().UTC().Add(hooks.DefaultPinMaxAge+time.Hour))
	testassert.NoErr(t, err, "loadOfflineEventRetention after pin_max_age")
	testassert.Eq(t, expiredPin, 0, "offline pinned_seq after pin_max_age = %d, want 0", expiredPin)
}

func TestServerEventHooksOfflineGCRetentionAndExpiry(t *testing.T) {
	t.Parallel()
	t.Run("standalone_no_hooks_unclean_shutdown_allows_offline_prune", func(t *testing.T) {
		base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
		var clockMu sync.Mutex
		now := base
		clock := func() time.Time {
			clockMu.Lock()
			defer clockMu.Unlock()
			return now
		}
		advance := func(d time.Duration) {
			clockMu.Lock()
			now = now.Add(d)
			clockMu.Unlock()
		}

		dataDir := FastTempDir(t)
		s, err := Open(Options{DataDir: dataDir, Version: "test-v2", Now: clock, Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), HooksPolicy: ServerHooksPolicy{Enabled: true, AllowExecHooks: true, AllowPrivateWebhookTargets: true}})
		testassert.NoErr(t, err)

		registerProjectAndCreateTask(t, s, "gc-nohook", "t1")
		testassert.NoErr(t, s.Close())
		testassert.NoErr(t, writeEventRetentionPolicy(dataDir, eventRetentionPolicy{Schema: 1, MaxRows: DefaultEventMaxRows, CleanShutdown: false, HooksEnabled: true, HooksAllowExec: true, HookPinMaxAgeNS: int64(hooks.DefaultPinMaxAge)}))

		advance(10 * 24 * time.Hour)
		offline, err := OpenOfflineGC(dataDir, "test-v2")
		testassert.NoErr(t, err)

		offline.run.now = clock
		rep, err := offline.Run(t.Context(), api.ServerGCRequest{DryRun: false, OlderThan: (24 * time.Hour).String(), LogKeep: 64 << 20})

		_ = offline.Close()
		testassert.NoErr(t, err)
		testassert.False(t, rep.Events == nil || len(rep.Events.Kept) > 0 || rep.Events.Pruned == 0, "standalone no-hooks unclean offline GC should prune events, got %+v", rep.Events)
	})

	t.Run("active_hook_unclean_protected_then_expires_offline", func(t *testing.T) {
		base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
		var clockMu sync.Mutex
		now := base
		clock := func() time.Time {
			clockMu.Lock()
			defer clockMu.Unlock()
			return now
		}
		advance := func(d time.Duration) {
			clockMu.Lock()
			now = now.Add(d)
			clockMu.Unlock()
		}

		dataDir := FastTempDir(t)
		testassert.NoErr(t, writeRegistryState(dataDir, registry{}, true))
		hooksDir := filepath.Join(dataDir, hooks.HooksDirName)
		wh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusOK)
		}))
		defer wh.Close()
		writeHookJSONFile(t, hooksDir, "offline-pin", map[string]any{"schema_version": 1, "name": "offline-pin", "mode": "webhook", "match": map[string]any{"events": []string{"task.created"}}, "webhook": map[string]any{"url": wh.URL}})

		s, err := Open(Options{DataDir: dataDir, Version: "test-v2", Now: clock, Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), HooksPolicy: ServerHooksPolicy{Enabled: true, AllowPrivateWebhookTargets: true, PinMaxAge: 7 * 24 * time.Hour}})
		testassert.NoErr(t, err)

		pin0 := s.minPinnedEventSeq()
		if pin0 != 1 {
			_ = s.Close()
			t.Fatalf("empty-store active hook pin = %d, want 1", pin0)
		}

		registerProjectAndCreateTask(t, s, "gc-hook", "t1")
		waitForHookCondition(t, 10*time.Second, "cursor advanced past first task", func() bool {
			return s.minPinnedEventSeq() >= 2
		})
		testassert.NoErr(t, s.Close())

		st, err := hooks.OpenStore(filepath.Join(dataDir, hooks.DispatchDBName), clock)
		testassert.NoErr(t, err)

		ep, found, err := eventstore.ReadEpochReadOnly(t.Context(), dataDir)
		if err != nil || !found {
			_ = st.Close()
			t.Fatalf("ReadEpochReadOnly = (%q, %v, %v)", ep, found, err)
		}
		if _, err := st.RecordCursorReset(t.Context(), serverHookKey, "offline-pin", ep, 1); err != nil {
			_ = st.Close()
			t.Fatal(err)
		}
		testassert.NoErr(t, st.Close())
		testassert.NoErr(t, writeEventRetentionPolicy(dataDir, eventRetentionPolicy{Schema: 1, MaxRows: DefaultEventMaxRows, CleanShutdown: false, HooksEnabled: true, HookPinMaxAgeNS: int64(7 * 24 * time.Hour)}))

		advance(3 * 24 * time.Hour)
		offline1, err := OpenOfflineGC(dataDir, "test-v2")
		testassert.NoErr(t, err)

		offline1.run.now = clock
		dryRep, err := offline1.Run(t.Context(), api.ServerGCRequest{DryRun: true, OlderThan: (24 * time.Hour).String(), LogKeep: 64 << 20})

		_ = offline1.Close()
		testassert.NoErr(t, err)
		testassert.False(t, dryRep.Events == nil || len(dryRep.Events.Kept) > 0 || dryRep.Events.Pruned != 0, "offline dry-run within pin_max_age must protect pinned events, got %+v", dryRep.Events)

		advance(5 * 24 * time.Hour)
		offline2, err := OpenOfflineGC(dataDir, "test-v2")
		testassert.NoErr(t, err)

		offline2.run.now = clock
		expRep, err := offline2.Run(t.Context(), api.ServerGCRequest{DryRun: false, OlderThan: (24 * time.Hour).String(), LogKeep: 64 << 20})

		_ = offline2.Close()
		testassert.NoErr(t, err)
		testassert.False(t, expRep.Events == nil || len(expRep.Events.Kept) > 0 || expRep.Events.Pruned == 0, "offline GC after pin_max_age must expire hook pin and prune events, got %+v", expRep.Events)
	})

	t.Run("embedded_host_callback_unclean_still_refused", func(t *testing.T) {
		dataDir := FastTempDir(t)
		s, err := Open(Options{
			DataDir: dataDir,
			Version: "test-v2",
			Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
			MinPinnedEventSeq: func() uint64 {
				return 1
			},
			HooksPolicy: ServerHooksPolicy{Enabled: true},
		})
		testassert.NoErr(t, err)

		registerProjectAndCreateTask(t, s, "gc-embed", "t1")
		testassert.NoErr(t, s.Close())
		testassert.NoErr(t, writeEventRetentionPolicy(dataDir, eventRetentionPolicy{Schema: 1, MaxRows: DefaultEventMaxRows, HasPinnedCallback: true, CleanShutdown: false, HooksEnabled: true, HookPinMaxAgeNS: int64(hooks.DefaultPinMaxAge)}))

		offline, err := OpenOfflineGC(dataDir, "test-v2")
		testassert.NoErr(t, err)

		rep, err := offline.Run(t.Context(), api.ServerGCRequest{DryRun: false, OlderThan: time.Hour.String(), LogKeep: 64 << 20})

		_ = offline.Close()
		testassert.NoErr(t, err)
		testassert.False(t, rep.Events == nil || len(rep.Events.Kept) == 0 || rep.Events.Pruned != 0, "embedded host callback after unclean shutdown must still refuse offline prune, got %+v", rep.Events)
	})
}
