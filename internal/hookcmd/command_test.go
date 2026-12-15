package hookcmd

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/hooks"
	"github.com/dualface/kander/v2/internal/install"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/server/eventstore"
	"github.com/dualface/kander/v2/internal/servicectl"
)

func runHookCmd(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var outBuf, errBuf bytes.Buffer
	code, stdout, stderr := commandtest.Capture(func() int {
		root := command.NewRoot()
		root.AddCommand(newCommand(&outBuf, &errBuf))
		return command.Execute(root, append([]string{"hook"}, args...))
	})
	return code, stdout + outBuf.String(), stderr + errBuf.String()
}

func setupHookDirs(t *testing.T) (userDir, dataDir, clientHome string) {
	t.Helper()
	userDir = filepath.Join(t.TempDir(), "user-hooks")
	dataDir = filepath.Join(t.TempDir(), "server-data")
	clientHome = filepath.Join(t.TempDir(), "client-home")
	if err := os.MkdirAll(userDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dataDir, hooks.HooksDirName), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(clientHome, 0o700); err != nil {
		t.Fatal(err)
	}

	prevUser := userHooksDir
	prevHome := clientHomeDir
	prevWorker := workerServiceActive
	prevPolicy := hostInstallPolicy
	t.Cleanup(func() {
		userHooksDir = prevUser
		clientHomeDir = prevHome
		workerServiceActive = prevWorker
		hostInstallPolicy = prevPolicy
	})
	userHooksDir = func() (string, error) { return userDir, nil }
	clientHomeDir = func() (string, error) { return clientHome, nil }
	workerServiceActive = func(context.Context, string) (bool, error) { return true, nil }
	hostInstallPolicy = func() install.HostInstallPolicy { return install.HostInstallPolicy{} }
	return userDir, dataDir, clientHome
}

func testExecPathJSON(t *testing.T) string {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(exe)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func writeHookFile(t *testing.T, dir, name, content string) string {
	t.Helper()
	p := filepath.Join(dir, name+".json")
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestHookCLIUsageErrors(t *testing.T) {
	_, dataDir, _ := setupHookDirs(t)
	cases := [][]string{
		{"list", "--scope", "bogus"},
		{"show", "x", "--scope", "all"},
		{"deliveries", "--limit", "0"},
		{"deliveries", "--limit", "501"},
		{"deliveries", "--status", "bogus"},
		{"test", "x", "--event-file", "a.json", "--type", "task.moved"},
		{"retry"},
		{"retry", "--hook", "x"},
		{"retry", "12", "--hook", "x", "--dead"},
		{"retry", "abc", "--scope", "worker"},
		{"retry", "12"},
		{"replay", "x"},
		{"replay", "x", "--event-id", "not-an-event-id"},
		{"replay", "x", "--event-id", "ep:0"},
		{"replay", "x", "--event-id", "e:1", "--since", "2026-12-14T00:00:00Z"},
		{"replay", "x", "--event-id", "e:1", "--until", "2026-12-15T00:00:00Z"},
		{"replay", "x", "--since", "not-a-time"},
		{"replay", "x", "--since", "2026-12-15T00:00:00Z", "--until", "2026-12-14T00:00:00Z"},
		{"replay", "x", "--since", "2026-12-14T00:00:00Z", "--scope", "server", "--server", "http://127.0.0.1:7979", "--data", dataDir},
		{"replay", "x", "--since", "2026-12-14T00:00:00Z", "--limit", "1001"},
	}
	for _, args := range cases {
		code, _, stderr := runHookCmd(t, args...)
		if code != 2 {
			t.Errorf("hook %v: exit=%d, want 2; stderr=%q", args, code, stderr)
		}
	}
}

func TestHookListShowCheckDeliveriesReloadOfflineZeroWrite(t *testing.T) {
	userDir, dataDir, clientHome := setupHookDirs(t)

	writeHookFile(t, userDir, "desk", `{
  "schema_version": 1,
  "name": "desk",
  "mode": "exec",
  "match": {"events": ["task.moved"]},
  "exec": {"command": [`+testExecPathJSON(t)+`], "env": {"API_KEY": "${MY_SECRET_KEY}"}}
}`)
	writeHookFile(t, filepath.Join(dataDir, hooks.HooksDirName), "slack", `{
  "schema_version": 1,
  "name": "slack",
  "mode": "webhook",
  "match": {"events": ["task.moved"]},
  "webhook": {
    "url": "https://hooks.example.com/${SLACK_TOKEN}",
    "headers": {"Authorization": "Bearer ${SLACK_AUTH}"},
    "signing": {"secret_env": "SLACK_SIGNING_SECRET"}
  }
}`)

	t.Setenv("MY_SECRET_KEY", "top-secret-worker-val")
	t.Setenv("SLACK_TOKEN", "top-secret-slack-token")
	t.Setenv("SLACK_AUTH", "top-secret-slack-auth")
	t.Setenv("SLACK_SIGNING_SECRET", "top-secret-signing")

	code, stdout, stderr := runHookCmd(t, "list", "--data", dataDir, "--json")
	if code != 0 {
		t.Fatalf("list --json exit=%d stderr=%q", code, stderr)
	}
	var listResp struct {
		Hooks []hookListEntry `json:"hooks"`
	}
	if err := json.Unmarshal([]byte(stdout), &listResp); err != nil {
		t.Fatalf("unmarshal list: %v\n%s", err, stdout)
	}
	if len(listResp.Hooks) != 2 {
		t.Fatalf("expected 2 hooks, got %d: %+v", len(listResp.Hooks), listResp.Hooks)
	}

	code, stdout, stderr = runHookCmd(t, "show", "slack", "--data", dataDir, "--json")
	if code != 0 {
		t.Fatalf("show slack exit=%d stderr=%q", code, stderr)
	}
	for _, secret := range []string{"top-secret-worker-val", "top-secret-slack-token", "top-secret-slack-auth", "top-secret-signing"} {
		if strings.Contains(stdout, secret) || strings.Contains(stderr, secret) {
			t.Fatalf("show leaked secret %q", secret)
		}
	}

	writeHookFile(t, filepath.Join(dataDir, hooks.HooksDirName), "desk", `{
  "schema_version": 1,
  "name": "desk",
  "mode": "webhook",
  "match": {"events": ["task.moved"]},
  "webhook": {"url": "https://hooks.example.com/desk"}
}`)
	code, _, _ = runHookCmd(t, "show", "desk", "--data", dataDir)
	if code != 2 {
		t.Fatalf("ambiguous show desk exit=%d, want 2", code)
	}
	_ = os.Remove(filepath.Join(dataDir, hooks.HooksDirName, "desk.json"))

	workerServiceActive = func(context.Context, string) (bool, error) { return false, nil }
	code, stdout, stderr = runHookCmd(t, "check", "--data", dataDir, "--json")
	if code != 0 {
		t.Fatalf("check --json exit=%d stderr=%q stdout=%q", code, stderr, stdout)
	}
	var chk checkResult
	if err := json.Unmarshal([]byte(stdout), &chk); err != nil {
		t.Fatalf("unmarshal check: %v", err)
	}
	if !chk.OK || chk.Warnings != 1 || len(chk.Notices) != 1 || !strings.Contains(chk.Notices[0], "kander service install worker") {
		t.Fatalf("unexpected check result: %+v", chk)
	}

	code, stdout, stderr = runHookCmd(t, "deliveries", "--data", dataDir, "--json")
	if code != 0 {
		t.Fatalf("deliveries --json exit=%d stderr=%q", code, stderr)
	}
	if _, err := os.Stat(filepath.Join(dataDir, hooks.DispatchDBName)); !os.IsNotExist(err) {
		t.Fatalf("offline read-only deliveries created server dispatch.sqlite: %v", err)
	}
	if _, err := os.Stat(filepath.Join(clientHome, hooks.DispatchDBName)); !os.IsNotExist(err) {
		t.Fatalf("offline read-only deliveries created worker dispatch.sqlite: %v", err)
	}

	code, stdout, stderr = runHookCmd(t, "reload", "--data", dataDir, "--json")
	if code != 0 {
		t.Fatalf("reload --json exit=%d stderr=%q stdout=%q", code, stderr, stdout)
	}
}

func TestHookTestDryRunAndFireRedaction(t *testing.T) {
	_, dataDir, _ := setupHookDirs(t)

	var gotSig, gotSource string
	var gotHop int
	called := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called++
		gotSig = r.Header.Get(hooks.HeaderWebhookSignature)
		var ev api.Event
		_ = json.NewDecoder(r.Body).Decode(&ev)
		gotSource = ev.Source
		gotHop = ev.Hop
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	t.Setenv("TEST_URL_SECRET", "url-secret-xyz")
	t.Setenv("TEST_HEADER_SECRET", "header-secret-xyz")
	t.Setenv("TEST_SIGNING_SECRET", "signing-secret-xyz")

	writeHookFile(t, filepath.Join(dataDir, hooks.HooksDirName), "wh", `{
  "schema_version": 1,
  "name": "wh",
  "mode": "webhook",
  "match": {"events": ["task.moved"], "states": ["review"]},
  "webhook": {
    "url": "`+srv.URL+`/${TEST_URL_SECRET}",
    "headers": {"Authorization": "Bearer ${TEST_HEADER_SECRET}"},
    "signing": {"secret_env": "TEST_SIGNING_SECRET"}
  }
}`)

	code, stdout, stderr := runHookCmd(t, "test", "wh", "--scope", "server", "--data", dataDir, "--type", "task.moved", "--state", "review", "--json")
	if code != 0 {
		t.Fatalf("test dry-run exit=%d stderr=%q", code, stderr)
	}
	if called != 0 {
		t.Fatalf("dry-run made %d HTTP requests, want 0", called)
	}
	for _, secret := range []string{"url-secret-xyz", "header-secret-xyz", "signing-secret-xyz"} {
		if strings.Contains(stdout, secret) || strings.Contains(stderr, secret) {
			t.Fatalf("dry-run leaked secret %q", secret)
		}
	}
	if !strings.Contains(stdout, "<redacted>") {
		t.Fatalf("expected <redacted> in dry-run preview: %s", stdout)
	}

	code, stdout, stderr = runHookCmd(t, "test", "wh", "--scope", "server", "--data", dataDir, "--type", "task.moved", "--state", "review", "--fire", "--json")
	if code != 0 {
		t.Fatalf("test --fire exit=%d stderr=%q stdout=%q", code, stderr, stdout)
	}
	if called != 1 {
		t.Fatalf("test --fire made %d HTTP requests, want 1", called)
	}
	if !strings.HasPrefix(gotSig, "sha256=") || gotSource != "hook-test" || gotHop != 0 {
		t.Fatalf("unexpected live webhook request: sig=%q source=%q hop=%d", gotSig, gotSource, gotHop)
	}
	for _, secret := range []string{"url-secret-xyz", "header-secret-xyz", "signing-secret-xyz"} {
		if strings.Contains(stdout, secret) || strings.Contains(stderr, secret) {
			t.Fatalf("test --fire leaked secret %q", secret)
		}
	}
}

func TestHookOfflineServerReplayAndLockRefusal(t *testing.T) {
	_, dataDir, _ := setupHookDirs(t)
	writeHookFile(t, filepath.Join(dataDir, hooks.HooksDirName), "wh", `{
  "schema_version": 1,
  "name": "wh",
  "mode": "webhook",
  "match": {"events": ["task.moved"]},
  "webhook": {"url": "https://hooks.example.com/wh"}
}`)

	evStore, err := eventstore.Open(dataDir, time.Now)
	if err != nil {
		t.Fatal(err)
	}
	t0 := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	_, err = evStore.AppendBatch(context.Background(), []eventstore.Record{{
		OutboxID: "ob-1",
		Event: api.Event{
			At:          t0,
			ProjectID:   "p-demo",
			ProjectName: "demo",
			Kind:        api.EventTaskChanged,
			Type:        api.EventTypeTaskMoved,
			TaskID:      "20261214-a-task",
			State:       "review",
		},
	}})
	if err != nil {
		t.Fatal(err)
	}
	wantEventID := evStore.Epoch() + ":1"
	if err := evStore.Close(); err != nil {
		t.Fatal(err)
	}

	lockFile, err := fs.OpenLockFile(dataDir, filepath.Join(dataDir, servicectl.DataLockName))
	if err != nil {
		t.Fatal(err)
	}
	lock, held, err := fs.TryLockExclusive(lockFile)
	if err != nil || !held {
		t.Fatalf("failed to hold server.lock: held=%v err=%v", held, err)
	}

	code, stdout, stderr := runHookCmd(t, "replay", "wh", "--scope", "server", "--data", dataDir, "--event-id", wantEventID, "--json")
	if code != 1 {
		t.Fatalf("replay while server.lock held: exit=%d, want 1; stdout=%s stderr=%s", code, stdout, stderr)
	}
	if !strings.Contains(stderr, "server_in_use") {
		t.Fatalf("expected server_in_use error code, got stdout=%s stderr=%s", stdout, stderr)
	}

	_ = lock.Unlock()
	_ = lockFile.Close()

	code, stdout, stderr = runHookCmd(t, "replay", "wh", "--scope", "server", "--data", dataDir, "--event-id", wantEventID, "--json")
	if code != 0 {
		t.Fatalf("offline server replay exit=%d stderr=%q stdout=%q", code, stderr, stdout)
	}
	var repRes replayResult
	if err := json.Unmarshal([]byte(stdout), &repRes); err != nil {
		t.Fatalf("unmarshal replay: %v", err)
	}
	if repRes.Enqueued != 1 || len(repRes.DeliveryIDs) != 1 {
		t.Fatalf("unexpected replay result: %+v", repRes)
	}

	snap, err := hooks.InspectReadOnly(context.Background(), filepath.Join(dataDir, hooks.DispatchDBName), hooks.InspectOptions{
		ServerKey: serverHookKey,
		HookName:  "wh",
		Limit:     10,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Deliveries) != 1 || snap.Deliveries[0].EventID != wantEventID {
		t.Fatalf("expected replayed delivery with original event_id %q, got %+v", wantEventID, snap.Deliveries)
	}

	store, err := hooks.OpenStore(filepath.Join(dataDir, hooks.DispatchDBName), time.Now)
	if err != nil {
		t.Fatal(err)
	}
	claimed, err := store.ClaimDue(context.Background(), hooks.ClaimDueOptions{Limit: 10})
	if err != nil || len(claimed) != 1 {
		t.Fatalf("ClaimDue: len=%d err=%v", len(claimed), err)
	}
	if err := store.MarkDead(context.Background(), claimed[0].ID, 500, "boom"); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	code, stdout, stderr = runHookCmd(t, "retry", "--hook", "wh", "--dead", "--scope", "server", "--data", dataDir, "--json")
	if code != 0 {
		t.Fatalf("offline server retry --dead exit=%d stderr=%q stdout=%q", code, stderr, stdout)
	}
	var retryRes retryResult
	if err := json.Unmarshal([]byte(stdout), &retryRes); err != nil {
		t.Fatalf("unmarshal retry: %v", err)
	}
	if retryRes.Requeued != 1 || retryRes.Online {
		t.Fatalf("unexpected offline retry result: %+v", retryRes)
	}
}

func TestHookWorkerReplayWithServerAnd403Fallback(t *testing.T) {
	userDir, dataDir, clientHome := setupHookDirs(t)
	writeHookFile(t, userDir, "desk", `{
  "schema_version": 1,
  "name": "desk",
  "mode": "exec",
  "match": {"events": ["task.moved"]},
  "exec": {"command": [`+testExecPathJSON(t)+`]}
}`)

	projID := api.ProjectID("demo")
	t0 := time.Date(2026, 12, 14, 15, 0, 0, 0, time.UTC)
	globalForbidden := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set(api.HeaderProtocol, strconv.Itoa(api.ProtocolVersion))
		switch r.URL.Path {
		case "/api/v1/version":
			_ = json.NewEncoder(w).Encode(api.VersionInfo{Protocol: api.ProtocolVersion, MinProtocol: api.MinProtocolVersion})
		case "/api/v1/health":
			_ = json.NewEncoder(w).Encode(api.Health{Status: "ok", Ready: true})
		case "/api/v1/server":
			_ = json.NewEncoder(w).Encode(api.ServerInfo{Version: "test"})
		case "/api/v1/events/history":
			if globalForbidden {
				w.WriteHeader(http.StatusForbidden)
				_ = json.NewEncoder(w).Encode(api.Error{Code: api.CodeForbidden, Message: "forbidden"})
				return
			}
			_ = json.NewEncoder(w).Encode(api.EventHistoryPage{
				Epoch:   "ep-w",
				HeadSeq: 1,
				Events: []api.Event{{
					EventID:     "ep-w:1",
					Seq:         1,
					At:          t0,
					ProjectID:   projID,
					ProjectName: "demo",
					Type:        api.EventTypeTaskMoved,
					TaskID:      "20261214-w-task",
					State:       "review",
				}},
			})
		case "/api/v1/projects/" + projID + "/events/history":
			_ = json.NewEncoder(w).Encode(api.EventHistoryPage{
				Epoch:   "ep-w",
				HeadSeq: 2,
				Events: []api.Event{{
					EventID:     "ep-w:2",
					Seq:         2,
					At:          t0.Add(time.Minute),
					ProjectID:   projID,
					ProjectName: "demo",
					Type:        api.EventTypeTaskMoved,
					TaskID:      "20261214-w2-task",
					State:       "done",
				}},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	if err := remote.UpdateHostRecord(clientHome, func(r *remote.HostRecord) error {
		r.Projects = []remote.ProjectRegistration{{
			ServerURL:    srv.URL,
			Project:      "demo",
			Root:         t.TempDir(),
			RegisteredAt: t0,
		}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	code, stdout, stderr := runHookCmd(t, "replay", "desk", "--scope", "worker", "--server", srv.URL, "--since", "2026-12-14T00:00:00Z", "--data", dataDir, "--json")
	if code != 0 {
		t.Fatalf("worker replay exit=%d stderr=%q stdout=%q", code, stderr, stdout)
	}
	var res1 replayResult
	if err := json.Unmarshal([]byte(stdout), &res1); err != nil {
		t.Fatalf("unmarshal worker replay: %v", err)
	}
	if res1.Enqueued != 1 {
		t.Fatalf("expected 1 enqueued delivery, got %+v", res1)
	}

	globalForbidden = true
	code, stdout, stderr = runHookCmd(t, "replay", "desk", "--scope", "worker", "--since", "2026-12-14T00:00:00Z", "--data", dataDir, "--json")
	if code != 0 {
		t.Fatalf("worker replay 403 fallback exit=%d stderr=%q stdout=%q", code, stderr, stdout)
	}
	var res2 replayResult
	if err := json.Unmarshal([]byte(stdout), &res2); err != nil {
		t.Fatalf("unmarshal worker replay 403 fallback: %v", err)
	}
	if res2.Enqueued != 1 {
		t.Fatalf("expected 1 enqueued delivery on 403 fallback, got %+v", res2)
	}
}

func TestHookOnlineServerAdminRoutes(t *testing.T) {
	_, dataDir, _ := setupHookDirs(t)
	writeHookFile(t, filepath.Join(dataDir, hooks.HooksDirName), "srv-hook", `{
  "schema_version": 1,
  "name": "srv-hook",
  "mode": "webhook",
  "match": {"events": ["task.moved"]},
  "webhook": {"url": "https://hooks.example.com/srv"}
}`)

	token := strings.Repeat("a", 64)
	if err := os.WriteFile(filepath.Join(dataDir, api.AdminTokenFile), []byte(`{"token":"`+token+`"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	var srvURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set(api.HeaderProtocol, strconv.Itoa(api.ProtocolVersion))
		switch r.URL.Path {
		case "/api/v1/server":
			_ = json.NewEncoder(w).Encode(api.ServerInfo{URL: srvURL, DataDir: dataDir, Version: "test"})
		case api.ServerHooksRoute:
			if r.Header.Get(api.HeaderAdminToken) != token {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(api.ServerHookList{
				HeadSeq: 10,
				Epoch:   "ep-online",
				Hooks: []api.ServerHookSummary{{
					Name:         "srv-hook",
					Mode:         "webhook",
					Enabled:      true,
					Active:       true,
					LastSeq:      10,
					PendingCount: 2,
				}},
			})
		case api.ServerHookDeliveriesRoute:
			if r.Header.Get(api.HeaderAdminToken) != token {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(api.ServerHookDeliveryPage{
				Deliveries: []api.ServerHookDelivery{{
					ID:        7,
					HookName:  "srv-hook",
					EventType: api.EventTypeTaskMoved,
					Status:    hooks.DeliveryStatusDead,
				}},
			})
		case api.ServerHookRetryRoute:
			if r.Header.Get(api.HeaderAdminToken) != token {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(api.ServerHookRetryResult{
				Requeued:    1,
				DeliveryIDs: []int64{7},
			})
		case api.ServerHookReloadRoute:
			if r.Header.Get(api.HeaderAdminToken) != token {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(api.ServerHookReloadResult{
				Loaded: 1,
				Failed: 0,
				Hooks:  []api.ServerHookSummary{{Name: "srv-hook", Mode: "webhook", Enabled: true, Active: true}},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	srvURL = srv.URL

	listenAddr := strings.TrimPrefix(srv.URL, "http://")
	recBytes, _ := json.Marshal(servicectl.ListenRecord{Listen: listenAddr, PID: os.Getpid()})
	if err := os.WriteFile(filepath.Join(dataDir, servicectl.ListenRecordName), recBytes, 0o600); err != nil {
		t.Fatal(err)
	}

	code, stdout, stderr := runHookCmd(t, "list", "--scope", "server", "--data", dataDir, "--json")
	if code != 0 || !strings.Contains(stdout, `"online":true`) {
		t.Fatalf("online list: code=%d stdout=%s stderr=%s", code, stdout, stderr)
	}

	code, stdout, stderr = runHookCmd(t, "deliveries", "--scope", "server", "--data", dataDir, "--json")
	if code != 0 || !strings.Contains(stdout, `"id":7`) {
		t.Fatalf("online deliveries: code=%d stdout=%s stderr=%s", code, stdout, stderr)
	}

	code, stdout, stderr = runHookCmd(t, "retry", "7", "--scope", "server", "--data", dataDir, "--json")
	if code != 0 || !strings.Contains(stdout, `"online":true`) || !strings.Contains(stdout, `"requeued":1`) {
		t.Fatalf("online retry: code=%d stdout=%s stderr=%s", code, stdout, stderr)
	}

	code, stdout, stderr = runHookCmd(t, "reload", "--scope", "server", "--data", dataDir, "--json")
	if code != 0 || !strings.Contains(stdout, `"online":true`) || !strings.Contains(stdout, `"loaded":1`) {
		t.Fatalf("online reload: code=%d stdout=%s stderr=%s", code, stdout, stderr)
	}
}

func TestHookLiteralCredentialRedactionInShowAndTest(t *testing.T) {
	userDir, dataDir, _ := setupHookDirs(t)

	writeHookFile(t, filepath.Join(dataDir, hooks.HooksDirName), "lit-wh", `{
  "schema_version": 1,
  "name": "lit-wh",
  "mode": "webhook",
  "match": {"events": ["task.moved"]},
  "webhook": {
    "url": "https://alice:lit-url-pass@hooks.example.com/ingest?token=lit-query-secret&env=${ENV_Q}",
    "headers": {
      "Authorization": "Bearer lit-auth-secret",
      "X-Api-Key": "lit-api-key",
      "X-Custom": "plain-ok"
    }
  }
}`)
	writeHookFile(t, userDir, "lit-exec", `{
  "schema_version": 1,
  "name": "lit-exec",
  "mode": "exec",
  "match": {"events": ["task.moved"]},
  "exec": {
    "command": [`+testExecPathJSON(t)+`, "{event_type}", "{task_id}"],
    "env": {
      "API_TOKEN": "lit-exec-token",
      "PUBLIC_MODE": "verbose"
    }
  }
}`)

	code, _, stderr := runHookCmd(t, "test", "lit-wh", "--scope", "server", "--data", dataDir, "--type", "task.moved", "--json")
	if code != 1 || !strings.Contains(stderr, "ENV_Q") {
		t.Fatalf("expected dry-run failure on missing ENV_Q, got code=%d stderr=%q", code, stderr)
	}

	t.Setenv("ENV_Q", "env-query-secret-val")

	secrets := []string{"lit-url-pass", "lit-query-secret", "env-query-secret-val", "lit-auth-secret", "lit-api-key", "lit-exec-token"}
	for _, args := range [][]string{
		{"show", "lit-wh", "--scope", "server", "--data", dataDir},
		{"show", "lit-wh", "--scope", "server", "--data", dataDir, "--json"},
		{"test", "lit-wh", "--scope", "server", "--data", dataDir, "--type", "task.moved"},
		{"test", "lit-wh", "--scope", "server", "--data", dataDir, "--type", "task.moved", "--json"},
		{"show", "lit-exec", "--scope", "worker", "--data", dataDir, "--json"},
		{"test", "lit-exec", "--scope", "worker", "--data", dataDir, "--type", "task.moved", "--task", "20261214-a-task"},
		{"test", "lit-exec", "--scope", "worker", "--data", dataDir, "--type", "task.moved", "--task", "20261214-a-task", "--json"},
	} {
		code, stdout, stderr := runHookCmd(t, args...)
		if code != 0 {
			t.Fatalf("hook %v: exit=%d stderr=%q stdout=%q", args, code, stderr, stdout)
		}
		for _, s := range secrets {
			if strings.Contains(stdout, s) || strings.Contains(stderr, s) {
				t.Fatalf("hook %v leaked secret %q in stdout=%q stderr=%q", args, s, stdout, stderr)
			}
		}
	}

	_, textWH, _ := runHookCmd(t, "test", "lit-wh", "--scope", "server", "--data", dataDir, "--type", "task.moved")
	if !strings.Contains(textWH, "Authorization=Bearer <redacted>") || !strings.Contains(textWH, "X-Api-Key=<redacted>") || !strings.Contains(textWH, "X-Custom=plain-ok") {
		t.Fatalf("expected redacted headers in text preview, got:\n%s", textWH)
	}
	_, textExec, _ := runHookCmd(t, "test", "lit-exec", "--scope", "worker", "--data", dataDir, "--type", "task.moved", "--task", "20261214-a-task")
	if !strings.Contains(textExec, "API_TOKEN=<redacted>") || !strings.Contains(textExec, "PUBLIC_MODE=verbose") || !strings.Contains(textExec, "task.moved 20261214-a-task") {
		t.Fatalf("expected redacted env and expanded placeholders in exec text preview, got:\n%s", textExec)
	}
}

func TestHookOnlineServerCustomHooksDirAndDisallowedExec(t *testing.T) {
	_, dataDir, _ := setupHookDirs(t)
	customDir := filepath.Join(t.TempDir(), "custom-server-hooks")
	if err := os.MkdirAll(customDir, 0o700); err != nil {
		t.Fatal(err)
	}
	customPath := writeHookFile(t, customDir, "custom-wh", `{
  "schema_version": 1,
  "name": "custom-wh",
  "mode": "webhook",
  "match": {"events": ["task.moved"]},
  "webhook": {"url": "https://hooks.example.com/custom"}
}`)
	disallowedPath := writeHookFile(t, customDir, "blocked-exec", `{
  "schema_version": 1,
  "name": "blocked-exec",
  "mode": "exec",
  "match": {"events": ["task.moved"]},
  "exec": {"command": [`+testExecPathJSON(t)+`]}
}`)

	token := strings.Repeat("b", 64)
	if err := os.WriteFile(filepath.Join(dataDir, api.AdminTokenFile), []byte(`{"token":"`+token+`"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	var srvURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set(api.HeaderProtocol, strconv.Itoa(api.ProtocolVersion))
		switch r.URL.Path {
		case "/api/v1/server":
			_ = json.NewEncoder(w).Encode(api.ServerInfo{URL: srvURL, DataDir: dataDir, Version: "test"})
		case api.ServerHooksRoute:
			_ = json.NewEncoder(w).Encode(api.ServerHookList{
				HeadSeq: 3,
				Epoch:   "ep-c",
				Hooks: []api.ServerHookSummary{
					{Name: "custom-wh", Path: customPath, Mode: "webhook", Enabled: true, Active: true, LastSeq: 3},
					{Name: "blocked-exec", Path: disallowedPath, Mode: "exec", Enabled: false, Active: false, Error: "exec hooks are disabled by server policy"},
				},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	srvURL = srv.URL

	recBytes, _ := json.Marshal(servicectl.ListenRecord{Listen: strings.TrimPrefix(srv.URL, "http://"), PID: os.Getpid()})
	if err := os.WriteFile(filepath.Join(dataDir, servicectl.ListenRecordName), recBytes, 0o600); err != nil {
		t.Fatal(err)
	}

	code, stdout, stderr := runHookCmd(t, "show", "custom-wh", "--scope", "server", "--data", dataDir, "--json")
	if code != 0 || !strings.Contains(stdout, `"online":true`) || !strings.Contains(stdout, `"name":"custom-wh"`) {
		t.Fatalf("online show custom-wh: code=%d stdout=%s stderr=%s", code, stdout, stderr)
	}

	code, stdout, stderr = runHookCmd(t, "check", "--scope", "server", "--data", dataDir, "--json")
	if code != 1 {
		t.Fatalf("online check with disallowed exec: code=%d, want 1; stdout=%s stderr=%s", code, stdout, stderr)
	}
	if !strings.Contains(stdout, "exec hooks are disabled by server policy") || !strings.Contains(stdout, `"name":"custom-wh"`) {
		t.Fatalf("expected online check results for both custom-wh and blocked-exec: %s", stdout)
	}
}

func TestHookTestWorkerProjectCWDResolution(t *testing.T) {
	userDir, dataDir, clientHome := setupHookDirs(t)
	projectRoot := t.TempDir()
	otherDir := t.TempDir()
	t.Chdir(otherDir)

	writeHookFile(t, userDir, "proj-exec", `{
  "schema_version": 1,
  "name": "proj-exec",
  "mode": "exec",
  "match": {"events": ["task.moved"], "servers": ["http://127.0.0.1:7979"]},
  "exec": {"command": [`+testExecPathJSON(t)+`, "{project_root}"], "cwd": "project"}
}`)

	code, _, stderr := runHookCmd(t, "test", "proj-exec", "--scope", "worker", "--data", dataDir, "--type", "task.moved", "--project", "demo", "--json")
	if code != 1 || !strings.Contains(stderr, "host.json") {
		t.Fatalf("expected missing project registration error, got code=%d stderr=%q", code, stderr)
	}

	if err := remote.UpdateHostRecord(clientHome, func(r *remote.HostRecord) error {
		r.Projects = []remote.ProjectRegistration{{
			ServerURL:    "http://127.0.0.1:7979",
			Project:      "demo",
			Root:         projectRoot,
			RegisteredAt: time.Now().UTC(),
		}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	code, stdout, stderr := runHookCmd(t, "test", "proj-exec", "--scope", "worker", "--data", dataDir, "--type", "task.moved", "--project", "demo", "--json")
	if code != 0 {
		t.Fatalf("expected project cwd preview to pass: code=%d stderr=%q stdout=%q", code, stderr, stdout)
	}
	var res testResult
	if err := json.Unmarshal([]byte(stdout), &res); err != nil {
		t.Fatalf("unmarshal testResult: %v", err)
	}
	if res.Exec == nil || res.Exec.CWD != projectRoot {
		t.Fatalf("expected resolved CWD=%q, got %+v", projectRoot, res.Exec)
	}
}

func TestHookWorkerReplayMultiServerAtomicOnFailure(t *testing.T) {
	userDir, dataDir, clientHome := setupHookDirs(t)
	writeHookFile(t, userDir, "multi", `{
  "schema_version": 1,
  "name": "multi",
  "mode": "exec",
  "match": {"events": ["task.moved"]},
  "exec": {"command": [`+testExecPathJSON(t)+`]}
}`)

	t0 := time.Date(2026, 12, 14, 16, 0, 0, 0, time.UTC)
	srv1 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set(api.HeaderProtocol, strconv.Itoa(api.ProtocolVersion))
		switch r.URL.Path {
		case "/api/v1/version":
			_ = json.NewEncoder(w).Encode(api.VersionInfo{Protocol: api.ProtocolVersion, MinProtocol: api.MinProtocolVersion})
		case "/api/v1/events/history":
			_ = json.NewEncoder(w).Encode(api.EventHistoryPage{
				Epoch:   "ep-1",
				HeadSeq: 1,
				Events: []api.Event{{
					EventID:     "ep-1:1",
					Seq:         1,
					At:          t0,
					ProjectID:   api.ProjectID("p1"),
					ProjectName: "p1",
					Type:        api.EventTypeTaskMoved,
					TaskID:      "20261214-t1-task",
				}},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv1.Close()

	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set(api.HeaderProtocol, strconv.Itoa(api.ProtocolVersion))
		switch r.URL.Path {
		case "/api/v1/version":
			_ = json.NewEncoder(w).Encode(api.VersionInfo{Protocol: api.ProtocolVersion, MinProtocol: api.MinProtocolVersion})
		default:
			w.WriteHeader(http.StatusInternalServerError)
			_ = json.NewEncoder(w).Encode(api.Error{Code: api.CodeInternal, Message: "srv2 boom"})
		}
	}))
	defer srv2.Close()

	if err := remote.UpdateHostRecord(clientHome, func(r *remote.HostRecord) error {
		r.Projects = []remote.ProjectRegistration{
			{ServerURL: srv1.URL, Project: "p1", Root: t.TempDir(), RegisteredAt: t0},
			{ServerURL: srv2.URL, Project: "p2", Root: t.TempDir(), RegisteredAt: t0},
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	code, _, stderr := runHookCmd(t, "replay", "multi", "--scope", "worker", "--since", "2026-12-14T00:00:00Z", "--data", dataDir, "--json")
	if code != 1 {
		t.Fatalf("expected failure when second server fails: code=%d stderr=%q", code, stderr)
	}
	if _, err := os.Stat(filepath.Join(clientHome, hooks.DispatchDBName)); !os.IsNotExist(err) {
		t.Fatalf("partial replay wrote dispatch.sqlite despite second server failure: %v", err)
	}
}
