package web

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/hookcmd"
	"github.com/dualface/kander/v2/internal/hooks"
)

type hookTestBackend struct {
	Backend
	mgr *hookManager
}

func (b *hookTestBackend) Hooks() *hookManager { return b.mgr }

type fakeHookAdmin struct {
	mu sync.Mutex

	online     bool
	info       api.ServerInfo
	resolveErr error

	list       api.ServerHookList
	listErr    error
	deliveries api.ServerHookDeliveryPage
	delivErr   error

	retryResult  api.ServerHookRetryResult
	retryErr     error
	retryCalls   []api.ServerHookRetryRequest
	reloadResult api.ServerHookReloadResult
	reloadErr    error
	reloadCalls  int
}

func (a *fakeHookAdmin) Resolve(_ context.Context, _, _ string) (api.ServerInfo, bool, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.resolveErr != nil {
		return api.ServerInfo{}, false, a.resolveErr
	}
	return a.info, a.online, nil
}

func (a *fakeHookAdmin) List(_ context.Context, _ api.ServerInfo) (api.ServerHookList, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.list, a.listErr
}

func (a *fakeHookAdmin) Deliveries(_ context.Context, _ api.ServerInfo, _ client.ServerHookDeliveriesOptions) (api.ServerHookDeliveryPage, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.deliveries, a.delivErr
}

func (a *fakeHookAdmin) Retry(_ context.Context, _ api.ServerInfo, req api.ServerHookRetryRequest) (api.ServerHookRetryResult, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.retryCalls = append(a.retryCalls, req)
	return a.retryResult, a.retryErr
}

func (a *fakeHookAdmin) Reload(_ context.Context, _ api.ServerInfo) (api.ServerHookReloadResult, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.reloadCalls++
	return a.reloadResult, a.reloadErr
}

type hookEnv struct {
	harness       *harness
	mgr           *hookManager
	admin         *fakeHookAdmin
	workerDir     string
	clientHome    string
	serverDataDir string
	serverHookDir string
	envVars       map[string]string
}

func newHookEnv(t *testing.T, serverURL string, adminTokenOK bool) *hookEnv {
	t.Helper()
	root := t.TempDir()
	workerDir := filepath.Join(root, "worker-hooks")
	clientHome := filepath.Join(root, "client-home")
	serverDataDir := filepath.Join(root, "server-data")
	serverHookDir := filepath.Join(serverDataDir, "hooks")
	for _, dir := range []string{clientHome, serverDataDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	admin := &fakeHookAdmin{
		info: api.ServerInfo{URL: serverURL},
	}
	envVars := map[string]string{}
	fixedNow := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	mgr := &hookManager{
		serverURL: serverURL,
		project:   ProjectInfo{Name: "demo", ID: "p-demo", ServerURL: serverURL, Root: root},
		workerHooksDir: func() (string, error) {
			return workerDir, nil
		},
		clientHome: func() (string, error) {
			return clientHome, nil
		},
		serverDataDir: func() (string, error) {
			return serverDataDir, nil
		},
		checkAdminToken: func(string) error {
			if !adminTokenOK {
				return errors.New("admin token missing")
			}
			return nil
		},
		serverConfig: func(dataDir string) (hookcmd.ServerHookConfig, error) {
			return hookcmd.ServerHookConfig{Root: dataDir, Dir: filepath.Join(dataDir, "hooks"), AllowExec: false}, nil
		},
		lockServer: func(string) (func() error, bool, error) {
			return func() error { return nil }, true, nil
		},
		admin: admin,
		workerServiceManaged: func(context.Context, string) (bool, error) {
			return false, nil
		},
		noWorkerService: func() bool { return false },
		lookupEnv: func(k string) (string, bool) {
			v, ok := envVars[k]
			return v, ok
		},
		baseEnv: func() []string {
			out := append([]string{}, os.Environ()...)
			for k, v := range envVars {
				out = append(out, k+"="+v)
			}
			return out
		},
		now: func() time.Time { return fixedNow },
	}
	h := newHarnessWrapped(t, func(b *fakeBackend) Backend {
		b.project.ServerURL = serverURL
		b.project.Root = root
		return &hookTestBackend{Backend: b, mgr: mgr}
	})
	h.login()
	return &hookEnv{
		harness:       h,
		mgr:           mgr,
		admin:         admin,
		workerDir:     workerDir,
		clientHome:    clientHome,
		serverDataDir: serverDataDir,
		serverHookDir: serverHookDir,
		envVars:       envVars,
	}
}

func (e *hookEnv) authWrite(method, path, body string) *http.Response {
	e.harness.t.Helper()
	return e.harness.do(method, path, body, map[string]string{
		"Content-Type": "application/json",
		csrfHeader:     e.harness.guard.csrfToken,
		"Origin":       e.harness.server.URL,
	})
}

func readBodyString(t *testing.T, resp *http.Response) string {
	t.Helper()
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func seedDeliveryStore(t *testing.T, dbPath, serverKey, hookName, mode, deadErr string) (deadID, succeededID int64) {
	t.Helper()
	now := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	store, err := hooks.OpenStore(dbPath, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	ctx := t.Context()
	entries := []hooks.IngestEntry{
		{
			HookName:    hookName,
			Mode:        mode,
			MaxAttempts: 1,
			Event: api.Event{
				EventID:     "e1:1",
				Seq:         1,
				Type:        api.EventTypeTaskMoved,
				ProjectName: "demo",
				ProjectID:   "p-demo",
				TaskID:      "t-1",
				At:          now,
			},
		},
		{
			HookName:    hookName,
			Mode:        mode,
			MaxAttempts: 1,
			Event: api.Event{
				EventID:     "e1:2",
				Seq:         2,
				Type:        api.EventTypeTaskMoved,
				ProjectName: "demo",
				ProjectID:   "p-demo",
				TaskID:      "t-2",
				At:          now.Add(time.Second),
			},
		},
	}
	if _, err := store.IngestBatch(ctx, serverKey, "e1", map[string]uint64{hookName: 2}, entries); err != nil {
		t.Fatal(err)
	}
	claimed, err := store.ClaimDue(ctx, hooks.ClaimDueOptions{
		Limit:        10,
		Now:          now.Add(2 * time.Second),
		AllowedHooks: map[string]int{hookName: 4},
		HookModes:    map[string]string{hookName: mode},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(claimed) != 2 {
		t.Fatalf("claimed = %d, want 2", len(claimed))
	}
	deadID = claimed[0].ID
	succeededID = claimed[1].ID
	if err := store.MarkDead(ctx, deadID, 502, deadErr); err != nil {
		t.Fatal(err)
	}
	if err := store.MarkSucceeded(ctx, succeededID, 200); err != nil {
		t.Fatal(err)
	}
	return deadID, succeededID
}

func TestHooksWorkerCRUDValidationAndSymlinkRefusal(t *testing.T) {
	env := newHookEnv(t, "http://127.0.0.1:7979", false)

	resp := env.harness.do(http.MethodGet, "/api/hooks?scope=worker", "", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("initial list status = %d", resp.StatusCode)
	}
	rawEmpty := readBodyString(t, resp)
	if !strings.Contains(rawEmpty, `"hooks":[]`) {
		t.Fatalf("expected empty hooks array, got %s", rawEmpty)
	}

	invalidBody := `{"definition":{"schema_version":99,"name":"bad","mode":"webhook","match":{"events":[]}}}`
	resp = env.authWrite(http.MethodPut, "/api/hooks/worker/bad", invalidBody)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("invalid schema status = %d, want 400", resp.StatusCode)
	}
	if code := errorCode(t, resp); code != "invalid_definition" {
		t.Fatalf("invalid schema code = %q, want invalid_definition", code)
	}
	if _, err := os.Stat(filepath.Join(env.workerDir, "bad.json")); !os.IsNotExist(err) {
		t.Fatalf("invalid definition wrote file to disk: err=%v", err)
	}

	resp = env.authWrite(http.MethodPut, "/api/hooks/worker/BadName", invalidBody)
	if resp.StatusCode != http.StatusBadRequest || errorCode(t, resp) != "invalid_name" {
		t.Fatalf("expected 400 invalid_name for uppercase hook name")
	}
	resp = env.authWrite(http.MethodPut, "/api/hooks/worker/foo..bar", invalidBody)
	if resp.StatusCode != http.StatusBadRequest || errorCode(t, resp) != "invalid_name" {
		t.Fatalf("expected 400 invalid_name for traversal dots in hook name")
	}

	validCreate := `{
		"definition": {
			"schema_version": 1,
			"name": "notify",
			"display_name": "Notify Hook",
			"enabled": true,
			"mode": "exec",
			"match": {"events": ["task.moved"]},
			"exec": {
				"command": ["echo", "ok"],
				"env": {"NOTIFY_TOKEN": "${NOTIFY_TOKEN}"}
			}
		}
	}`
	resp = env.authWrite(http.MethodPut, "/api/hooks/worker/notify", validCreate)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create status = %d, body = %s", resp.StatusCode, readBodyString(t, resp))
	}
	var putRes hookPutResult
	if err := decodeJSON(resp, &putRes); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if !putRes.Created || putRes.Reload != "worker_poll" || putRes.Hook.Name != "notify" {
		t.Fatalf("unexpected put result: %+v", putRes)
	}

	resp = env.harness.do(http.MethodGet, "/api/hooks?scope=worker", "", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("list after create status = %d", resp.StatusCode)
	}
	var listRes hookList
	if err := decodeJSON(resp, &listRes); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if len(listRes.Hooks) != 1 || listRes.Hooks[0].Name != "notify" {
		t.Fatalf("unexpected list hooks: %+v", listRes.Hooks)
	}
	if len(listRes.Hints) != 1 || listRes.Hints[0].Code != "worker_service_not_installed" {
		t.Fatalf("expected H4 worker_service_not_installed hint, got %+v", listRes.Hints)
	}

	resp = env.harness.do(http.MethodGet, "/api/hooks/worker/notify", "", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("get status = %d", resp.StatusCode)
	}
	var detail hookDetail
	if err := decodeJSON(resp, &detail); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if !detail.Valid || detail.Definition == nil || detail.Definition.Exec == nil {
		t.Fatalf("unexpected detail: %+v", detail)
	}
	if detail.Definition.Exec.Env["NOTIFY_TOKEN"] != "<redacted>" {
		t.Fatalf("expected redacted env value, got %q", detail.Definition.Exec.Env["NOTIFY_TOKEN"])
	}

	detail.Definition.DisplayName = "Notify Hook Updated"
	updatePayload, err := json.Marshal(map[string]any{"definition": detail.Definition})
	if err != nil {
		t.Fatal(err)
	}
	resp = env.authWrite(http.MethodPut, "/api/hooks/worker/notify", string(updatePayload))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("update status = %d, body = %s", resp.StatusCode, readBodyString(t, resp))
	}
	var updateRes hookPutResult
	if err := decodeJSON(resp, &updateRes); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if updateRes.Created || updateRes.Hook.DisplayName != "Notify Hook Updated" {
		t.Fatalf("unexpected update result: %+v", updateRes)
	}
	savedRaw, err := os.ReadFile(filepath.Join(env.workerDir, "notify.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(savedRaw), "${NOTIFY_TOKEN}") {
		t.Fatalf("expected unchanged redacted env value to preserve ${NOTIFY_TOKEN}, got %s", string(savedRaw))
	}

	outsideFile := filepath.Join(t.TempDir(), "outside.json")
	if err := os.WriteFile(outsideFile, []byte("original-content"), 0o600); err != nil {
		t.Fatal(err)
	}
	symlinkHook := filepath.Join(env.workerDir, "linked.json")
	if err := os.Symlink(outsideFile, symlinkHook); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("symlink creation unsupported: %v", err)
		}
		t.Fatal(err)
	}
	resp = env.authWrite(http.MethodPut, "/api/hooks/worker/linked", strings.ReplaceAll(validCreate, `"notify"`, `"linked"`))
	if resp.StatusCode != http.StatusConflict || errorCode(t, resp) != "unsafe_path" {
		t.Fatalf("expected 409 unsafe_path when writing symlinked hook file")
	}
	resp = env.authWrite(http.MethodDelete, "/api/hooks/worker/linked", "{}")
	if resp.StatusCode != http.StatusConflict || errorCode(t, resp) != "unsafe_path" {
		t.Fatalf("expected 409 unsafe_path when deleting symlinked hook file")
	}
	afterOutside, err := os.ReadFile(outsideFile)
	if err != nil || string(afterOutside) != "original-content" {
		t.Fatalf("outside symlink target was modified: err=%v content=%q", err, string(afterOutside))
	}

	resp = env.authWrite(http.MethodDelete, "/api/hooks/worker/notify", "{}")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("delete status = %d", resp.StatusCode)
	}
	var delRes hookDeleteResult
	if err := decodeJSON(resp, &delRes); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if !delRes.Deleted || delRes.Reload != "worker_poll" {
		t.Fatalf("unexpected delete result: %+v", delRes)
	}
	resp = env.harness.do(http.MethodGet, "/api/hooks/worker/notify", "", nil)
	if resp.StatusCode != http.StatusNotFound || errorCode(t, resp) != "not_found" {
		t.Fatalf("expected 404 not_found after delete")
	}

	realTargetDir := t.TempDir()
	symlinkDir := filepath.Join(t.TempDir(), "hooks-link")
	if err := os.Symlink(realTargetDir, symlinkDir); err == nil {
		env.mgr.workerHooksDir = func() (string, error) { return symlinkDir, nil }
		resp = env.authWrite(http.MethodPut, "/api/hooks/worker/notify", validCreate)
		if resp.StatusCode != http.StatusConflict || errorCode(t, resp) != "unsafe_path" {
			t.Fatalf("expected 409 unsafe_path when hooks directory is a symlink")
		}
		if _, err := os.Stat(filepath.Join(realTargetDir, "notify.json")); !os.IsNotExist(err) {
			t.Fatalf("file was written through symlinked hooks dir")
		}
	}
}

func TestHooksServerScopeUnavailable(t *testing.T) {
	cases := []struct {
		name         string
		serverURL    string
		adminTokenOK bool
		wantReason   string
	}{
		{name: "remote_server", serverURL: "https://remote.example.com:7979", adminTokenOK: true, wantReason: "remote_server"},
		{name: "missing_admin_token", serverURL: "http://127.0.0.1:7979", adminTokenOK: false, wantReason: "admin_token_unavailable"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := newHookEnv(t, tc.serverURL, tc.adminTokenOK)

			resp := env.harness.do(http.MethodGet, "/api/hooks?scope=all", "", nil)
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("scope=all status = %d", resp.StatusCode)
			}
			var listRes hookList
			if err := decodeJSON(resp, &listRes); err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			if listRes.ServerScopeAvail || listRes.ServerScope.Reason != tc.wantReason {
				t.Fatalf("server_scope = %+v, want available=false reason=%q", listRes.ServerScope, tc.wantReason)
			}

			resp = env.harness.do(http.MethodGet, "/api/hooks?scope=server", "", nil)
			if resp.StatusCode != http.StatusForbidden || errorCode(t, resp) != "server_hooks_unavailable" {
				t.Fatalf("expected 403 server_hooks_unavailable on GET scope=server")
			}
			resp = env.authWrite(http.MethodPut, "/api/hooks/server/notify", `{"definition":{"schema_version":1,"name":"notify","mode":"webhook","match":{"events":["task.moved"]},"webhook":{"url":"https://hooks.example.com/a"}}}`)
			if resp.StatusCode != http.StatusForbidden || errorCode(t, resp) != "server_hooks_unavailable" {
				t.Fatalf("expected 403 server_hooks_unavailable on PUT server hook")
			}
			resp = env.authWrite(http.MethodDelete, "/api/hooks/server/notify", `{}`)
			if resp.StatusCode != http.StatusForbidden || errorCode(t, resp) != "server_hooks_unavailable" {
				t.Fatalf("expected 403 server_hooks_unavailable on DELETE server hook")
			}
			resp = env.authWrite(http.MethodPost, "/api/hooks/retry", `{"scope":"server","all_dlq":true}`)
			if resp.StatusCode != http.StatusForbidden || errorCode(t, resp) != "server_hooks_unavailable" {
				t.Fatalf("expected 403 server_hooks_unavailable on retry server")
			}
			resp = env.authWrite(http.MethodPost, "/api/hooks/reload", `{"scope":"server"}`)
			if resp.StatusCode != http.StatusForbidden || errorCode(t, resp) != "server_hooks_unavailable" {
				t.Fatalf("expected 403 server_hooks_unavailable on reload server")
			}
			resp = env.harness.do(http.MethodGet, "/api/hooks/deliveries?scope=all", "", nil)
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("deliveries scope=all status = %d", resp.StatusCode)
			}
			var deliv hookDeliveries
			if err := decodeJSON(resp, &deliv); err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			if deliv.ServerScopeAvailable {
				t.Fatalf("expected deliveries server_scope_available=false")
			}
		})
	}
}

func TestHooksServerScopeOnlineAndOffline(t *testing.T) {
	env := newHookEnv(t, "http://127.0.0.1:7979", true)
	env.admin.online = true
	env.admin.list = api.ServerHookList{
		Hooks: []api.ServerHookSummary{
			{Name: "srv-hook", Mode: "webhook", Enabled: true, Active: true, PendingCount: 2, DeadCount: 1, LastSeq: 42},
		},
	}
	env.admin.reloadResult = api.ServerHookReloadResult{
		Loaded: 1,
		Hooks:  []api.ServerHookSummary{{Name: "srv-hook", Mode: "webhook", Enabled: true, Active: true}},
	}
	env.admin.retryResult = api.ServerHookRetryResult{Requeued: 1, DeliveryIDs: []int64{99}}
	env.admin.deliveries = api.ServerHookDeliveryPage{
		Deliveries: []api.ServerHookDelivery{
			{ID: 99, ServerKey: "local", HookName: "srv-hook", EventID: "e:1", EventType: "task.moved", Status: hooks.DeliveryStatusDead, Attempts: 1, MaxAttempts: 1},
		},
	}

	createBody := `{
		"definition": {
			"schema_version": 1,
			"name": "srv-hook",
			"mode": "webhook",
			"match": {"events": ["task.moved"]},
			"webhook": {"url": "https://hooks.example.com/srv"}
		}
	}`
	resp := env.authWrite(http.MethodPut, "/api/hooks/server/srv-hook", createBody)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("server put status = %d, body = %s", resp.StatusCode, readBodyString(t, resp))
	}
	var putRes hookPutResult
	if err := decodeJSON(resp, &putRes); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if putRes.Reload != "server_reloaded" || env.admin.reloadCalls != 1 {
		t.Fatalf("expected server_reloaded and 1 reload call, got %+v calls=%d", putRes, env.admin.reloadCalls)
	}

	resp = env.harness.do(http.MethodGet, "/api/hooks?scope=server", "", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("server list status = %d", resp.StatusCode)
	}
	var listRes hookList
	if err := decodeJSON(resp, &listRes); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if !listRes.ServerScopeAvail || !listRes.ServerScope.Online || len(listRes.Hooks) != 1 || listRes.Hooks[0].Counts.Dead != 1 || listRes.Hooks[0].LastSeq != 42 {
		t.Fatalf("unexpected server list: %+v", listRes)
	}

	resp = env.harness.do(http.MethodGet, "/api/hooks/deliveries?scope=server&status=dead", "", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("server deliveries status = %d", resp.StatusCode)
	}
	var deliv hookDeliveries
	if err := decodeJSON(resp, &deliv); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if !deliv.ServerScopeAvailable || len(deliv.Deliveries) != 1 || deliv.Deliveries[0].ID != 99 {
		t.Fatalf("unexpected server deliveries: %+v", deliv)
	}

	resp = env.authWrite(http.MethodPost, "/api/hooks/retry", `{"scope":"server","all_dlq":true}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("server online retry status = %d", resp.StatusCode)
	}
	var retryRes hookRetryResult
	if err := decodeJSON(resp, &retryRes); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if !retryRes.Online || retryRes.Requeued != 1 || len(retryRes.DeliveryIDs) != 1 || retryRes.DeliveryIDs[0] != 99 {
		t.Fatalf("unexpected server retry result: %+v", retryRes)
	}

	resp = env.authWrite(http.MethodPost, "/api/hooks/reload", `{"scope":"server"}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("server online reload status = %d", resp.StatusCode)
	}
	var reloadRes hookReloadResult
	if err := decodeJSON(resp, &reloadRes); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if !reloadRes.Online || reloadRes.Loaded != 1 {
		t.Fatalf("unexpected server reload result: %+v", reloadRes)
	}

	env.admin.online = false
	deadID, _ := seedDeliveryStore(t, filepath.Join(env.serverDataDir, hooks.DispatchDBName), hookServerKey, "srv-hook", hooks.ModeWebhook, "boom")
	env.mgr.lockServer = func(string) (func() error, bool, error) {
		return nil, false, nil
	}
	resp = env.authWrite(http.MethodPost, "/api/hooks/retry", `{"scope":"server","all_dlq":true}`)
	if resp.StatusCode != http.StatusConflict || errorCode(t, resp) != "server_in_use" {
		t.Fatalf("expected 409 server_in_use when offline server lock is held")
	}

	unlocked := false
	env.mgr.lockServer = func(string) (func() error, bool, error) {
		return func() error { unlocked = true; return nil }, true, nil
	}
	resp = env.authWrite(http.MethodPost, "/api/hooks/retry", `{"scope":"server","all_dlq":true}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("server offline retry status = %d", resp.StatusCode)
	}
	var offlineRetry hookRetryResult
	if err := decodeJSON(resp, &offlineRetry); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if offlineRetry.Online || offlineRetry.Requeued != 1 || !unlocked || offlineRetry.DeliveryIDs[0] != deadID {
		t.Fatalf("unexpected offline retry result: %+v unlocked=%v", offlineRetry, unlocked)
	}

	resp = env.authWrite(http.MethodDelete, "/api/hooks/server/srv-hook", `{}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("server offline delete status = %d", resp.StatusCode)
	}
	var delRes hookDeleteResult
	if err := decodeJSON(resp, &delRes); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if !delRes.Deleted || delRes.Reload != "server_offline" {
		t.Fatalf("unexpected offline delete result: %+v", delRes)
	}
}

func TestHooksDryRunZeroSideEffects(t *testing.T) {
	env := newHookEnv(t, "http://127.0.0.1:7979", true)

	var webhookHit atomic.Bool
	sink := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		webhookHit.Store(true)
		w.WriteHeader(http.StatusOK)
	}))
	defer sink.Close()

	whBody := `{
		"definition": {
			"schema_version": 1,
			"name": "wh-dry",
			"mode": "webhook",
			"match": {"events": ["task.moved"], "projects": ["demo"]},
			"webhook": {
				"url": "` + sink.URL + `/hook?k=v",
				"headers": {"X-Custom": "plain"}
			}
		}
	}`
	resp := env.authWrite(http.MethodPut, "/api/hooks/server/wh-dry", whBody)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create webhook status = %d, body = %s", resp.StatusCode, readBodyString(t, resp))
	}
	resp.Body.Close()

	for _, ev := range []string{`{"type":"task.moved","group_id":"legacy"}`, `{"type":"dispatch.changed"}`, `{"type":"group.claimed"}`} {
		resp = env.authWrite(http.MethodPost, "/api/hooks/server/wh-dry/test", `{"event":`+ev+`}`)
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("retired event %s status = %d", ev, resp.StatusCode)
		}
		resp.Body.Close()
	}

	resp = env.authWrite(http.MethodPost, "/api/hooks/server/wh-dry/test", `{"event":{"type":"task.moved","project":"demo","task_id":"t-1"}}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("webhook dryrun hit status = %d, body = %s", resp.StatusCode, readBodyString(t, resp))
	}
	var hitRes hookTestResult
	if err := decodeJSON(resp, &hitRes); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if !hitRes.DryRun || !hitRes.Matched || hitRes.Webhook == nil || hitRes.Webhook.Method != http.MethodPost {
		t.Fatalf("unexpected webhook dryrun hit: %+v", hitRes)
	}
	if webhookHit.Load() {
		t.Fatalf("dry-run webhook test made a real HTTP request")
	}

	resp = env.authWrite(http.MethodPost, "/api/hooks/server/wh-dry/test", `{"event":{"type":"review.closed","project":"demo"}}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("webhook dryrun miss status = %d", resp.StatusCode)
	}
	var missRes hookTestResult
	if err := decodeJSON(resp, &missRes); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if !missRes.DryRun || missRes.Matched || missRes.Reason == "" {
		t.Fatalf("expected dryrun miss with reason, got %+v", missRes)
	}
	if webhookHit.Load() {
		t.Fatalf("dry-run webhook miss test made a real HTTP request")
	}

	markerPath := filepath.Join(t.TempDir(), "should-not-exist")
	scriptName := "sideeffect.sh"
	scriptContent := "#!/bin/sh\necho ran > \"" + markerPath + "\"\n"
	if runtime.GOOS == "windows" {
		scriptName = "sideeffect.exe"
	}
	if err := os.MkdirAll(env.workerDir, 0o755); err != nil {
		t.Fatal(err)
	}
	scriptPath := filepath.Join(env.workerDir, scriptName)
	if err := os.WriteFile(scriptPath, []byte(scriptContent), 0o755); err != nil {
		t.Fatal(err)
	}

	execDef := hooks.Definition{
		SchemaVersion: hooks.SchemaVersion,
		Name:          "ex-dry",
		Mode:          hooks.ModeExec,
		Match:         hooks.MatchRule{Events: []string{"task.moved"}},
		Exec: &hooks.ExecConfig{
			Command: []string{"{def_dir}/" + scriptName, "--task", "{task_id}"},
			CWD:     hooks.CWDDefDir,
			Stdin:   hooks.StdinEventJSON,
		},
	}
	execPayload, err := json.Marshal(map[string]any{"definition": execDef})
	if err != nil {
		t.Fatal(err)
	}
	resp = env.authWrite(http.MethodPut, "/api/hooks/worker/ex-dry", string(execPayload))
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create exec hook status = %d, body = %s", resp.StatusCode, readBodyString(t, resp))
	}
	resp.Body.Close()

	resp = env.authWrite(http.MethodPost, "/api/hooks/worker/ex-dry/test", `{"event":{"type":"task.moved","project":"demo","task_id":"t-42"}}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("exec dryrun status = %d, body = %s", resp.StatusCode, readBodyString(t, resp))
	}
	var execRes hookTestResult
	if err := decodeJSON(resp, &execRes); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if !execRes.DryRun || !execRes.Matched || execRes.Exec == nil {
		t.Fatalf("unexpected exec dryrun result: %+v", execRes)
	}
	if _, err := os.Stat(markerPath); !os.IsNotExist(err) {
		t.Fatalf("dry-run exec test spawned child process and created %s", markerPath)
	}
}

func TestHooksSecretRedactionAcrossAllEndpoints(t *testing.T) {
	env := newHookEnv(t, "http://127.0.0.1:7979", true)

	sentinels := []string{
		"SENTINEL_URL_TOKEN_9911",
		"SENTINEL_BEARER_8822",
		"SENTINEL_API_KEY_7733",
		"SENTINEL_HMAC_ENV_6644",
		"SENTINEL_HMAC_FILE_5555",
		"SENTINEL_EXEC_ENV_4466",
		"SENTINEL_EXEC_LITERAL_2288",
		"SENTINEL_RAW_BEARER_1199",
		"0123456789abcdef0123456789abcdef",
	}
	env.envVars["HOOK_URL_TOKEN"] = "SENTINEL_URL_TOKEN_9911"
	env.envVars["HOOK_BEARER"] = "SENTINEL_BEARER_8822"
	env.envVars["HOOK_HMAC_ENV"] = "SENTINEL_HMAC_ENV_6644"
	env.envVars["HOOK_EXEC_ENV"] = "SENTINEL_EXEC_ENV_4466"

	for _, dir := range []string{env.workerDir, env.serverHookDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	secretFilePath := filepath.Join(env.serverHookDir, "hmac.secret")
	if err := os.WriteFile(secretFilePath, []byte("SENTINEL_HMAC_FILE_5555\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	whEnvDef := hooks.Definition{
		SchemaVersion: hooks.SchemaVersion,
		Name:          "wh-env",
		Mode:          hooks.ModeWebhook,
		Match:         hooks.MatchRule{Events: []string{"task.moved"}},
		Webhook: &hooks.WebhookConfig{
			URL: "https://hooks.example.com/in?token=${HOOK_URL_TOKEN}",
			Headers: map[string]string{
				"Authorization": "Bearer ${HOOK_BEARER}",
				"X-Api-Key":     "SENTINEL_API_KEY_7733",
			},
			Signing: &hooks.WebhookSigning{
				Algorithm: hooks.SigningAlgorithmHMACSHA256,
				SecretEnv: "HOOK_HMAC_ENV",
			},
		},
	}
	whFileDef := hooks.Definition{
		SchemaVersion: hooks.SchemaVersion,
		Name:          "wh-file",
		Mode:          hooks.ModeWebhook,
		Match:         hooks.MatchRule{Events: []string{"task.moved"}},
		Webhook: &hooks.WebhookConfig{
			URL: "https://hooks.example.com/signed",
			Signing: &hooks.WebhookSigning{
				Algorithm:  hooks.SigningAlgorithmHMACSHA256,
				SecretFile: "{def_dir}/hmac.secret",
			},
		},
	}
	exDef := hooks.Definition{
		SchemaVersion: hooks.SchemaVersion,
		Name:          "ex-sec",
		Mode:          hooks.ModeExec,
		Match:         hooks.MatchRule{Events: []string{"task.moved"}},
		Exec: &hooks.ExecConfig{
			Command: []string{"echo", "ok"},
			Env: map[string]string{
				"MY_SECRET_TOKEN": "${HOOK_EXEC_ENV}",
				"API_PASSWORD":    "SENTINEL_EXEC_LITERAL_2288",
			},
		},
	}

	for _, item := range []struct {
		scope string
		def   hooks.Definition
	}{
		{scope: hookScopeServer, def: whEnvDef},
		{scope: hookScopeServer, def: whFileDef},
		{scope: hookScopeWorker, def: exDef},
	} {
		payload, err := json.Marshal(map[string]any{"definition": item.def})
		if err != nil {
			t.Fatal(err)
		}
		resp := env.authWrite(http.MethodPut, "/api/hooks/"+item.scope+"/"+item.def.Name, string(payload))
		body := readBodyString(t, resp)
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("put %s/%s status = %d body = %s", item.scope, item.def.Name, resp.StatusCode, body)
		}
		assertNoSentinels(t, "PUT "+item.scope+"/"+item.def.Name, body, sentinels)
	}

	leakedServerErr := "failed calling https://user:pass@hooks.example.com/in?token=SENTINEL_URL_TOKEN_9911 " +
		"Authorization: Bearer SENTINEL_RAW_BEARER_1199 key=SENTINEL_API_KEY_7733 " +
		"hmac_env=SENTINEL_HMAC_ENV_6644 hmac_file=SENTINEL_HMAC_FILE_5555 " +
		"sig=sha256=0123456789abcdef0123456789abcdef"
	seedDeliveryStore(t, filepath.Join(env.serverDataDir, hooks.DispatchDBName), hookServerKey, "wh-env", hooks.ModeWebhook, leakedServerErr)

	leakedWorkerErr := "exec failed env=SENTINEL_EXEC_ENV_4466 lit=SENTINEL_EXEC_LITERAL_2288 " +
		"Authorization: Bearer SENTINEL_RAW_BEARER_1199"
	seedDeliveryStore(t, filepath.Join(env.clientHome, hooks.DispatchDBName), "http://127.0.0.1:7979", "ex-sec", hooks.ModeExec, leakedWorkerErr)

	checks := []struct {
		name   string
		method string
		path   string
		body   string
	}{
		{name: "list_all", method: http.MethodGet, path: "/api/hooks?scope=all"},
		{name: "get_wh_env", method: http.MethodGet, path: "/api/hooks/server/wh-env"},
		{name: "get_wh_file", method: http.MethodGet, path: "/api/hooks/server/wh-file"},
		{name: "get_ex_sec", method: http.MethodGet, path: "/api/hooks/worker/ex-sec"},
		{name: "test_wh_env", method: http.MethodPost, path: "/api/hooks/server/wh-env/test", body: `{"event":{"type":"task.moved"}}`},
		{name: "test_wh_file", method: http.MethodPost, path: "/api/hooks/server/wh-file/test", body: `{"event":{"type":"task.moved"}}`},
		{name: "test_ex_sec", method: http.MethodPost, path: "/api/hooks/worker/ex-sec/test", body: `{"event":{"type":"task.moved"}}`},
		{name: "deliveries", method: http.MethodGet, path: "/api/hooks/deliveries?scope=all"},
		{name: "reload_worker", method: http.MethodPost, path: "/api/hooks/reload", body: `{"scope":"worker"}`},
		{name: "reload_server", method: http.MethodPost, path: "/api/hooks/reload", body: `{"scope":"server"}`},
	}

	for _, tc := range checks {
		t.Run(tc.name, func(t *testing.T) {
			var resp *http.Response
			if tc.method == http.MethodGet {
				resp = env.harness.do(tc.method, tc.path, "", nil)
			} else {
				resp = env.authWrite(tc.method, tc.path, tc.body)
			}
			raw := readBodyString(t, resp)
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("%s status = %d body = %s", tc.name, resp.StatusCode, raw)
			}
			assertNoSentinels(t, tc.name, raw, sentinels)
		})
	}
}

func assertNoSentinels(t *testing.T, label, body string, sentinels []string) {
	t.Helper()
	for _, s := range sentinels {
		if strings.Contains(body, s) {
			t.Errorf("%s leaked sentinel secret %q in response: %s", label, s, body)
		}
	}
}

func TestHooksWorkerRetryAndReload(t *testing.T) {
	env := newHookEnv(t, "http://127.0.0.1:7979", false)
	deadID, _ := seedDeliveryStore(t, filepath.Join(env.clientHome, hooks.DispatchDBName), "http://127.0.0.1:7979", "notify", hooks.ModeWebhook, "502 bad gateway")

	resp := env.harness.do(http.MethodGet, "/api/hooks/deliveries?scope=worker&status=dead", "", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("deliveries status = %d", resp.StatusCode)
	}
	var deliv hookDeliveries
	if err := decodeJSON(resp, &deliv); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if len(deliv.Deliveries) != 1 || deliv.Deliveries[0].ID != deadID || !deliv.Deliveries[0].Dead {
		t.Fatalf("unexpected dead deliveries: %+v", deliv.Deliveries)
	}

	resp = env.authWrite(http.MethodPost, "/api/hooks/retry", `{"scope":"worker","all_dlq":true}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("worker retry status = %d", resp.StatusCode)
	}
	var retryRes hookRetryResult
	if err := decodeJSON(resp, &retryRes); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if retryRes.Requeued != 1 || len(retryRes.DeliveryIDs) != 1 || retryRes.DeliveryIDs[0] != deadID {
		t.Fatalf("unexpected worker retry result: %+v", retryRes)
	}

	resp = env.authWrite(http.MethodPost, "/api/hooks/reload", `{"scope":"worker"}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("worker reload status = %d", resp.StatusCode)
	}
	var reloadRes hookReloadResult
	if err := decodeJSON(resp, &reloadRes); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if reloadRes.Scope != "worker" || reloadRes.Online {
		t.Fatalf("unexpected worker reload result: %+v", reloadRes)
	}
}

func TestHooksGuardAuthAndCSRF(t *testing.T) {
	env := newHookEnv(t, "http://127.0.0.1:7979", false)
	anon := &http.Client{Timeout: 5 * time.Second}

	routes := []struct {
		method string
		path   string
		body   string
	}{
		{method: http.MethodGet, path: "/api/hooks"},
		{method: http.MethodGet, path: "/api/hooks/deliveries"},
		{method: http.MethodPut, path: "/api/hooks/worker/a", body: `{}`},
		{method: http.MethodDelete, path: "/api/hooks/worker/a", body: `{}`},
		{method: http.MethodPost, path: "/api/hooks/worker/a/test", body: `{}`},
		{method: http.MethodPost, path: "/api/hooks/retry", body: `{"scope":"worker","all_dlq":true}`},
		{method: http.MethodPost, path: "/api/hooks/reload", body: `{"scope":"worker"}`},
	}

	for _, rt := range routes {
		req, err := http.NewRequest(rt.method, env.harness.server.URL+rt.path, strings.NewReader(rt.body))
		if err != nil {
			t.Fatal(err)
		}
		resp, err := anon.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != http.StatusUnauthorized || errorCode(t, resp) != "unauthorized" {
			t.Fatalf("unauthenticated %s %s: status=%d, want 401 unauthorized", rt.method, rt.path, resp.StatusCode)
		}
	}

	writeRoutes := routes[2:]
	for _, rt := range writeRoutes {
		resp := env.harness.do(rt.method, rt.path, rt.body, map[string]string{
			"Content-Type": "application/json",
			"Origin":       env.harness.server.URL,
		})
		if resp.StatusCode != http.StatusForbidden || errorCode(t, resp) != "csrf" {
			t.Fatalf("missing CSRF on %s %s: status=%d, want 403 csrf", rt.method, rt.path, resp.StatusCode)
		}

		resp = env.harness.do(rt.method, rt.path, rt.body, map[string]string{
			"Content-Type": "application/json",
			csrfHeader:     env.harness.guard.csrfToken,
		})
		if resp.StatusCode != http.StatusForbidden || errorCode(t, resp) != "forbidden_origin" {
			t.Fatalf("missing Origin on %s %s: status=%d, want 403 forbidden_origin", rt.method, rt.path, resp.StatusCode)
		}

		resp = env.harness.do(rt.method, rt.path, rt.body, map[string]string{
			"Content-Type": "text/plain",
			csrfHeader:     env.harness.guard.csrfToken,
			"Origin":       env.harness.server.URL,
		})
		if resp.StatusCode != http.StatusUnsupportedMediaType || errorCode(t, resp) != "unsupported_media_type" {
			t.Fatalf("wrong Content-Type on %s %s: status=%d, want 415 unsupported_media_type", rt.method, rt.path, resp.StatusCode)
		}
	}
}
