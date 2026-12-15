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
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	raw, err := json.MarshalIndent(def, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, name+".json")
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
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
	if err != nil {
		t.Fatal(err)
	}
	info, err := cl.Register(t.Context(), projectName, "")
	if err != nil {
		t.Fatalf("register project: %v", err)
	}
	task, err := cl.Project(info.ID).NewTask(t.Context(), client.NewKey(), api.NewTask{
		Type:       "feature",
		Slug:       slug,
		Title:      "Hook test " + slug,
		Difficulty: "routine",
		Risk:       "low",
		Scale:      "S",
	})
	if err != nil {
		t.Fatalf("newTask: %v", err)
	}
	return info, task
}

func moveTaskToTodo(t *testing.T, s *Server, projectID, taskID string) api.Task {
	t.Helper()
	ts := httptest.NewServer(s.Handler())
	defer ts.Close()
	cl, err := client.New(ts.URL, "c-hook-test")
	if err != nil {
		t.Fatal(err)
	}
	proj := cl.Project(projectID)
	spec, err := proj.Document(t.Context(), taskID, "spec.md")
	if err != nil {
		t.Fatal(err)
	}
	body := strings.ReplaceAll(spec.Text, "<FILL_IN>", "filled value")
	body = strings.Replace(body, "## DISCUSSION\n", "## DISCUSSION\n\n- SELF_REVIEW: ok\n- CARD_REVIEW: PASS\n", 1)
	if _, err := proj.PutDocument(t.Context(), client.NewKey(), taskID, api.Document{
		Path:             "spec.md",
		Text:             body,
		ExpectedRevision: spec.ExpectedRevision,
	}, nil); err != nil {
		t.Fatalf("putDocument: %v", err)
	}
	task, err := proj.Move(t.Context(), client.NewKey(), taskID, api.Move{State: "todo"}, nil)
	if err != nil {
		t.Fatalf("move to todo: %v", err)
	}
	return task
}

func adminRequest(t *testing.T, handler http.Handler, method, path, peer, token string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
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
	dataDir := t.TempDir()
	hooksDir := filepath.Join(dataDir, hooks.HooksDirName)
	if err := os.MkdirAll(hooksDir, 0o700); err != nil {
		t.Fatal(err)
	}

	const webhookSecret = "super-secret-signing-key"
	secretPath := filepath.Join(hooksDir, "webhook.secret")
	if err := os.WriteFile(secretPath, []byte(webhookSecret+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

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
		"match": map[string]any{
			"events": []string{"task.moved"},
		},
		"webhook": map[string]any{
			"url": whServer.URL + "/hook",
			"signing": map[string]any{
				"algorithm":   "hmac-sha256",
				"secret_file": "{def_dir}/webhook.secret",
			},
		},
	})

	execBin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	execOutPath := filepath.Join(t.TempDir(), "exec-capture.json")
	writeHookJSONFile(t, hooksDir, "move-exec", map[string]any{
		"schema_version": 1,
		"name":           "move-exec",
		"mode":           "exec",
		"match": map[string]any{
			"events": []string{"task.moved"},
		},
		"exec": map[string]any{
			"command": []string{execBin, "-test.run=^TestServerHookExecHelperProcess$", "--", execOutPath, "{task_id}", "{state}"},
			"env": map[string]string{
				"KANDER_SERVER_HOOK_HELPER": "1",
			},
		},
	})

	s, err := Open(Options{
		DataDir: dataDir,
		Version: "test-v2",
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
		HooksPolicy: ServerHooksPolicy{
			Enabled:                    true,
			AllowExecHooks:             true,
			AllowPrivateWebhookTargets: true,
		},
	})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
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

	if gotHeaders.Get(hooks.HeaderHookEventID) == "" {
		t.Fatalf("missing %s header", hooks.HeaderHookEventID)
	}
	if gotHeaders.Get(api.HeaderEventSource) != "hook:move-webhook" {
		t.Fatalf("event source header = %q, want hook:move-webhook", gotHeaders.Get(api.HeaderEventSource))
	}
	if gotHeaders.Get(api.HeaderEventHop) != "1" {
		t.Fatalf("event hop header = %q, want 1", gotHeaders.Get(api.HeaderEventHop))
	}
	ts := gotHeaders.Get(hooks.HeaderWebhookTimestamp)
	sig := gotHeaders.Get(hooks.HeaderWebhookSignature)
	mac := hmac.New(sha256.New, []byte(webhookSecret))
	mac.Write([]byte(ts))
	mac.Write([]byte("."))
	mac.Write(gotBody)
	wantSig := "sha256=" + hex.EncodeToString(mac.Sum(nil))
	if sig != wantSig {
		t.Fatalf("webhook signature = %q, want %q", sig, wantSig)
	}

	rawCapture, err := os.ReadFile(execOutPath)
	if err != nil {
		t.Fatal(err)
	}
	var capData struct {
		Args  []string          `json:"args"`
		Stdin string            `json:"stdin"`
		Env   map[string]string `json:"env"`
	}
	if err := json.Unmarshal(rawCapture, &capData); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(capData.Args, []string{task.TaskID, "todo"}) {
		t.Fatalf("exec args = %v, want [%s todo]", capData.Args, task.TaskID)
	}
	if capData.Env["KANDER_EVENT_SOURCE"] != "hook:move-exec" || capData.Env["KANDER_EVENT_HOP"] != "1" {
		t.Fatalf("unexpected exec loop env: source=%q hop=%q", capData.Env["KANDER_EVENT_SOURCE"], capData.Env["KANDER_EVENT_HOP"])
	}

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
	dataDir := t.TempDir()
	hooksDir := filepath.Join(dataDir, hooks.HooksDirName)

	whServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer whServer.Close()

	writeHookJSONFile(t, hooksDir, "pin-hook", map[string]any{
		"schema_version": 1,
		"name":           "pin-hook",
		"mode":           "webhook",
		"match": map[string]any{
			"events": []string{"task.*"},
		},
		"webhook": map[string]any{
			"url": whServer.URL,
		},
	})

	baseTime := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	var nowNS atomic.Int64
	nowNS.Store(baseTime.UnixNano())
	clock := func() time.Time { return time.Unix(0, nowNS.Load()).UTC() }

	s, err := Open(Options{
		DataDir:     dataDir,
		Version:     "test-v2",
		Now:         clock,
		EventMaxAge: time.Hour,
		Logger:      slog.New(slog.NewTextHandler(io.Discard, nil)),
		HooksPolicy: ServerHooksPolicy{
			Enabled:                    true,
			AllowPrivateWebhookTargets: true,
			PinMaxAge:                  7 * 24 * time.Hour,
		},
	})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer s.Close()

	proj, _ := registerProjectAndCreateTask(t, s, "pin-proj", "t1")
	for _, slug := range []string{"t2", "t3", "t4"} {
		registerProjectAndCreateTask(t, s, proj.Name, slug)
	}

	_, headSeq, err := s.events.headCursor(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	waitForHookCondition(t, 5*time.Second, "hook cursor reaches head", func() bool {
		cur, found, getErr := s.eventHooks.Store().GetCursor(t.Context(), serverHookKey, "pin-hook")
		return getErr == nil && found && cur.LastSeq >= headSeq
	})

	pinSeq := headSeq - 2
	if _, err := s.eventHooks.Store().RecordCursorReset(t.Context(), serverHookKey, "pin-hook", s.events.epoch(), pinSeq); err != nil {
		t.Fatal(err)
	}

	nowNS.Store(baseTime.Add(2 * time.Hour).UnixNano())
	s.pruneEventsOnce(t.Context())

	histAfterPin, err := s.events.queryHistory(t.Context(), eventstore.HistoryRequest{Order: "asc", Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	if histAfterPin.PrunedThrough >= pinSeq {
		t.Fatalf("pruned_through_seq=%d should stay below pinned seq %d", histAfterPin.PrunedThrough, pinSeq)
	}
	foundPinned := false
	for _, ev := range histAfterPin.Events {
		if ev.Seq == pinSeq {
			foundPinned = true
			break
		}
	}
	if !foundPinned {
		t.Fatalf("expected event seq %d to remain protected by MinPinnedEventSeq", pinSeq)
	}

	nowNS.Store(baseTime.Add(7*24*time.Hour + 2*time.Hour).UnixNano())
	s.pruneEventsOnce(t.Context())

	histAfterExpiry, err := s.events.queryHistory(t.Context(), eventstore.HistoryRequest{Order: "asc", Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	if histAfterExpiry.PrunedThrough < headSeq {
		t.Fatalf("expected expired hook pin to allow pruning through %d, got pruned_through=%d", headSeq, histAfterExpiry.PrunedThrough)
	}
}

func TestServerEventHooksAdminRoutesAuthAndOperations(t *testing.T) {
	dataDir := t.TempDir()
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

	writeHookJSONFile(t, hooksDir, "retry-hook", map[string]any{
		"schema_version": 1,
		"name":           "retry-hook",
		"mode":           "webhook",
		"match": map[string]any{
			"events": []string{"task.created"},
		},
		"webhook": map[string]any{
			"url": whServer.URL,
		},
		"retry": map[string]any{
			"max_attempts": 1,
		},
	})

	s, err := Open(Options{
		DataDir: dataDir,
		Version: "test-v2",
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
		HooksPolicy: ServerHooksPolicy{
			Enabled:                    true,
			AllowPrivateWebhookTargets: true,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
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
		for _, tc := range []struct{ peer, token string }{
			{"192.0.2.1:4567", s.adminToken},
			{"127.0.0.1:4567", ""},
			{"127.0.0.1:4567", strings.Repeat("b", 64)},
		} {
			rec := adminRequest(t, handler, rt.method, rt.path, tc.peer, tc.token, rt.body)
			if rec.Code != http.StatusForbidden {
				t.Fatalf("%s %s peer=%s tokenLen=%d: status=%d want 403 body=%s", rt.method, rt.path, tc.peer, len(tc.token), rec.Code, rec.Body.String())
			}
			if strings.Contains(rec.Body.String(), s.adminToken) {
				t.Fatalf("admin token leaked in 403 response")
			}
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
	if badStatus.Code != http.StatusBadRequest {
		t.Fatalf("invalid status code = %d, want 400", badStatus.Code)
	}
	badRetry := adminRequest(t, handler, http.MethodPost, api.ServerHookRetryRoute, "127.0.0.1:4567", s.adminToken, api.ServerHookRetryRequest{})
	if badRetry.Code != http.StatusBadRequest {
		t.Fatalf("empty retry code = %d, want 400", badRetry.Code)
	}

	listRec := adminRequest(t, handler, http.MethodGet, api.ServerHooksRoute, "[::1]:4567", s.adminToken, nil)
	if listRec.Code != http.StatusOK {
		t.Fatalf("GET /server/hooks status=%d body=%s", listRec.Code, listRec.Body.String())
	}
	var list api.ServerHookList
	if err := json.Unmarshal(listRec.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Hooks) != 1 || list.Hooks[0].Name != "retry-hook" || list.Hooks[0].DeadCount != 1 {
		t.Fatalf("unexpected hook list: %+v", list)
	}

	failWebhook.Store(false)
	retryRec := adminRequest(t, handler, http.MethodPost, api.ServerHookRetryRoute, "127.0.0.1:4567", s.adminToken, api.ServerHookRetryRequest{
		DeliveryIDs: []int64{deadID},
	})
	if retryRec.Code != http.StatusOK {
		t.Fatalf("POST /server/hooks/retry status=%d body=%s", retryRec.Code, retryRec.Body.String())
	}
	var retryRes api.ServerHookRetryResult
	if err := json.Unmarshal(retryRec.Body.Bytes(), &retryRes); err != nil {
		t.Fatal(err)
	}
	if retryRes.Requeued != 1 || !slices.Equal(retryRes.DeliveryIDs, []int64{deadID}) {
		t.Fatalf("unexpected retry result: %+v", retryRes)
	}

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

	writeHookJSONFile(t, hooksDir, "hot-hook", map[string]any{
		"schema_version": 1,
		"name":           "hot-hook",
		"mode":           "webhook",
		"match": map[string]any{
			"events": []string{"task.created"},
		},
		"webhook": map[string]any{
			"url": wh2.URL,
		},
	})
	if err := os.WriteFile(filepath.Join(hooksDir, "broken.json"), []byte(`{"schema_version":99}`), 0o600); err != nil {
		t.Fatal(err)
	}

	reloadRec := adminRequest(t, handler, http.MethodPost, api.ServerHookReloadRoute, "127.0.0.1:4567", s.adminToken, nil)
	if reloadRec.Code != http.StatusOK {
		t.Fatalf("POST /server/hooks/reload status=%d body=%s", reloadRec.Code, reloadRec.Body.String())
	}
	var reloadRes api.ServerHookReloadResult
	if err := json.Unmarshal(reloadRec.Body.Bytes(), &reloadRes); err != nil {
		t.Fatal(err)
	}
	if reloadRes.Loaded != 2 || reloadRes.Failed != 1 {
		t.Fatalf("unexpected reload result: %+v", reloadRes)
	}

	registerProjectAndCreateTask(t, s, "admin-proj", "after-reload")
	waitForHookCondition(t, 10*time.Second, "hot-reloaded hook receives event", func() bool {
		return reloadedHits.Load() >= 1
	})
}

func TestServerEventHooksGracefulShutdownAndCleanClose(t *testing.T) {
	dataDir := t.TempDir()
	hooksDir := filepath.Join(dataDir, hooks.HooksDirName)

	var hits atomic.Int32
	whServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer whServer.Close()

	writeHookJSONFile(t, hooksDir, "close-hook", map[string]any{
		"schema_version": 1,
		"name":           "close-hook",
		"mode":           "webhook",
		"match": map[string]any{
			"events": []string{"task.created"},
		},
		"webhook": map[string]any{
			"url": whServer.URL,
		},
	})

	s, err := Open(Options{
		DataDir: dataDir,
		Version: "test-v2",
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
		HooksPolicy: ServerHooksPolicy{
			Enabled:                    true,
			AllowPrivateWebhookTargets: true,
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	registerProjectAndCreateTask(t, s, "shutdown-proj", "clean-1")
	waitForHookCondition(t, 10*time.Second, "delivery completed before close", func() bool {
		return hits.Load() >= 1
	})

	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	reopened, err := hooks.OpenStore(filepath.Join(dataDir, hooks.DispatchDBName), nil)
	if err != nil {
		t.Fatalf("reopen dispatch.sqlite after Close: %v", err)
	}
	defer reopened.Close()
	cursors, err := reopened.ListCursors(t.Context(), serverHookKey)
	if err != nil || len(cursors) != 1 || cursors[0].LastSeq == 0 {
		t.Fatalf("expected persisted cursor after clean shutdown, got cursors=%+v err=%v", cursors, err)
	}
	_, pinnedSeq, err := loadOfflineEventRetention(t.Context(), dataDir, time.Now().UTC())
	if err != nil {
		t.Fatalf("loadOfflineEventRetention after clean shutdown: %v", err)
	}
	if pinnedSeq != cursors[0].LastSeq {
		t.Fatalf("saved clean-shutdown pinned_seq = %d, want %d", pinnedSeq, cursors[0].LastSeq)
	}
	_, expiredPin, err := loadOfflineEventRetention(t.Context(), dataDir, time.Now().UTC().Add(hooks.DefaultPinMaxAge+time.Hour))
	if err != nil {
		t.Fatalf("loadOfflineEventRetention after pin_max_age: %v", err)
	}
	if expiredPin != 0 {
		t.Fatalf("offline pinned_seq after pin_max_age = %d, want 0", expiredPin)
	}
}

func TestServerEventHooksOfflineGCRetentionAndExpiry(t *testing.T) {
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

		dataDir := t.TempDir()
		s, err := Open(Options{
			DataDir: dataDir,
			Version: "test-v2",
			Now:     clock,
			Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
			HooksPolicy: ServerHooksPolicy{
				Enabled:                    true,
				AllowExecHooks:             true,
				AllowPrivateWebhookTargets: true,
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		registerProjectAndCreateTask(t, s, "gc-nohook", "t1")
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}

		if err := writeEventRetentionPolicy(dataDir, eventRetentionPolicy{
			Schema:          1,
			MaxRows:         DefaultEventMaxRows,
			CleanShutdown:   false,
			HooksEnabled:    true,
			HooksAllowExec:  true,
			HookPinMaxAgeNS: int64(hooks.DefaultPinMaxAge),
		}); err != nil {
			t.Fatal(err)
		}

		advance(10 * 24 * time.Hour)
		offline, err := OpenOfflineGC(dataDir, "test-v2")
		if err != nil {
			t.Fatal(err)
		}
		offline.run.now = clock
		rep, err := offline.Run(t.Context(), api.ServerGCRequest{
			DryRun:    false,
			OlderThan: (24 * time.Hour).String(),
			LogKeep:   64 << 20,
		})
		_ = offline.Close()
		if err != nil {
			t.Fatal(err)
		}
		if rep.Events == nil || len(rep.Events.Kept) > 0 || rep.Events.Pruned == 0 {
			t.Fatalf("standalone no-hooks unclean offline GC should prune events, got %+v", rep.Events)
		}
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

		dataDir := t.TempDir()
		hooksDir := filepath.Join(dataDir, hooks.HooksDirName)
		wh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusOK)
		}))
		defer wh.Close()
		writeHookJSONFile(t, hooksDir, "offline-pin", map[string]any{
			"schema_version": 1,
			"name":           "offline-pin",
			"mode":           "webhook",
			"match":          map[string]any{"events": []string{"task.created"}},
			"webhook":        map[string]any{"url": wh.URL},
		})

		s, err := Open(Options{
			DataDir: dataDir,
			Version: "test-v2",
			Now:     clock,
			Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
			HooksPolicy: ServerHooksPolicy{
				Enabled:                    true,
				AllowPrivateWebhookTargets: true,
				PinMaxAge:                  7 * 24 * time.Hour,
			},
		})
		if err != nil {
			t.Fatal(err)
		}

		pin0 := s.minPinnedEventSeq()
		if pin0 != 1 {
			_ = s.Close()
			t.Fatalf("empty-store active hook pin = %d, want 1", pin0)
		}

		registerProjectAndCreateTask(t, s, "gc-hook", "t1")
		waitForHookCondition(t, 10*time.Second, "cursor advanced past first task", func() bool {
			return s.minPinnedEventSeq() >= 2
		})
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}

		st, err := hooks.OpenStore(filepath.Join(dataDir, hooks.DispatchDBName), clock)
		if err != nil {
			t.Fatal(err)
		}
		ep, found, err := eventstore.ReadEpochReadOnly(t.Context(), dataDir)
		if err != nil || !found {
			_ = st.Close()
			t.Fatalf("ReadEpochReadOnly = (%q, %v, %v)", ep, found, err)
		}
		if _, err := st.RecordCursorReset(t.Context(), serverHookKey, "offline-pin", ep, 1); err != nil {
			_ = st.Close()
			t.Fatal(err)
		}
		if err := st.Close(); err != nil {
			t.Fatal(err)
		}

		if err := writeEventRetentionPolicy(dataDir, eventRetentionPolicy{
			Schema:          1,
			MaxRows:         DefaultEventMaxRows,
			CleanShutdown:   false,
			HooksEnabled:    true,
			HookPinMaxAgeNS: int64(7 * 24 * time.Hour),
		}); err != nil {
			t.Fatal(err)
		}

		advance(3 * 24 * time.Hour)
		offline1, err := OpenOfflineGC(dataDir, "test-v2")
		if err != nil {
			t.Fatal(err)
		}
		offline1.run.now = clock
		dryRep, err := offline1.Run(t.Context(), api.ServerGCRequest{
			DryRun:    true,
			OlderThan: (24 * time.Hour).String(),
			LogKeep:   64 << 20,
		})
		_ = offline1.Close()
		if err != nil {
			t.Fatal(err)
		}
		if dryRep.Events == nil || len(dryRep.Events.Kept) > 0 || dryRep.Events.Pruned != 0 {
			t.Fatalf("offline dry-run within pin_max_age must protect pinned events, got %+v", dryRep.Events)
		}

		advance(5 * 24 * time.Hour)
		offline2, err := OpenOfflineGC(dataDir, "test-v2")
		if err != nil {
			t.Fatal(err)
		}
		offline2.run.now = clock
		expRep, err := offline2.Run(t.Context(), api.ServerGCRequest{
			DryRun:    false,
			OlderThan: (24 * time.Hour).String(),
			LogKeep:   64 << 20,
		})
		_ = offline2.Close()
		if err != nil {
			t.Fatal(err)
		}
		if expRep.Events == nil || len(expRep.Events.Kept) > 0 || expRep.Events.Pruned == 0 {
			t.Fatalf("offline GC after pin_max_age must expire hook pin and prune events, got %+v", expRep.Events)
		}
	})

	t.Run("embedded_host_callback_unclean_still_refused", func(t *testing.T) {
		dataDir := t.TempDir()
		s, err := Open(Options{
			DataDir: dataDir,
			Version: "test-v2",
			Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
			MinPinnedEventSeq: func() uint64 {
				return 1
			},
			HooksPolicy: ServerHooksPolicy{
				Enabled: true,
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		registerProjectAndCreateTask(t, s, "gc-embed", "t1")
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		if err := writeEventRetentionPolicy(dataDir, eventRetentionPolicy{
			Schema:            1,
			MaxRows:           DefaultEventMaxRows,
			HasPinnedCallback: true,
			CleanShutdown:     false,
			HooksEnabled:      true,
			HookPinMaxAgeNS:   int64(hooks.DefaultPinMaxAge),
		}); err != nil {
			t.Fatal(err)
		}
		offline, err := OpenOfflineGC(dataDir, "test-v2")
		if err != nil {
			t.Fatal(err)
		}
		rep, err := offline.Run(t.Context(), api.ServerGCRequest{
			DryRun:    false,
			OlderThan: time.Hour.String(),
			LogKeep:   64 << 20,
		})
		_ = offline.Close()
		if err != nil {
			t.Fatal(err)
		}
		if rep.Events == nil || len(rep.Events.Kept) == 0 || rep.Events.Pruned != 0 {
			t.Fatalf("embedded host callback after unclean shutdown must still refuse offline prune, got %+v", rep.Events)
		}
	})
}
