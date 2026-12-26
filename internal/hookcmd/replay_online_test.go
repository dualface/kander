package hookcmd

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/hooks"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/servicectl"
	"github.com/dualface/kander/v2/internal/testkit"
)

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

	envUserPath := writeHookFile(t, filepath.Join(dataDir, hooks.HooksDirName), "env-user-wh", `{
  "schema_version": 1,
  "name": "env-user-wh",
  "mode": "webhook",
  "match": {"events": ["task.moved"]},
  "webhook": {
    "url": "https://${ENV_USER}:lit-pass-999@hooks.example.com/a%2Fb?token=lit-q-999"
  }
}`)
	_ = envUserPath
	t.Setenv("ENV_USER", "env-user-val")
	code, stdout, stderr := runHookCmd(t, "test", "env-user-wh", "--scope", "server", "--data", dataDir, "--type", "task.moved", "--json")
	if code != 0 {
		t.Fatalf("env-user-wh test: code=%d stderr=%q", code, stderr)
	}
	if strings.Contains(stdout, "lit-pass-999") || strings.Contains(stdout, "lit-q-999") || strings.Contains(stdout, "env-user-val") {
		t.Fatalf("env-user-wh leaked credential: %s", stdout)
	}
	if !strings.Contains(stdout, `https://\u003credacted\u003e@hooks.example.com/a%2Fb?token=\u003credacted\u003e`) &&
		!strings.Contains(stdout, `https://<redacted>@hooks.example.com/a%2Fb?token=<redacted>`) {
		t.Fatalf("expected preserved %%2F and redacted userinfo/query, got: %s", stdout)
	}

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

	if runtime.GOOS != "windows" {
		secretFile := filepath.Join(customDir, "hook.secret")
		if err := os.WriteFile(secretFile, []byte("topsecret"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(secretFile, 0o644); err != nil {
			t.Fatal(err)
		}
		writeHookFile(t, customDir, "custom-wh", `{
  "schema_version": 1,
  "name": "custom-wh",
  "mode": "webhook",
  "match": {"events": ["task.moved"]},
  "webhook": {
    "url": "https://hooks.example.com/custom",
    "signing": {"secret_file": "{def_dir}/hook.secret"}
  }
}`)
		code, stdout, stderr = runHookCmd(t, "check", "custom-wh", "--scope", "server", "--data", dataDir, "--json")
		if code != 1 {
			t.Fatalf("expected online check to propagate secret_file 0644 error: code=%d stdout=%s stderr=%s", code, stdout, stderr)
		}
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

	remoteRoot := t.TempDir()
	writeHookFile(t, userDir, "remote-exec", `{
  "schema_version": 1,
  "name": "remote-exec",
  "mode": "exec",
  "match": {"events": ["task.moved"]},
  "exec": {"command": [`+testExecPathJSON(t)+`, "{project_root}"], "cwd": "project"}
}`)
	if err := remote.UpdateHostRecord(clientHome, func(r *remote.HostRecord) error {
		r.Projects = append(r.Projects, remote.ProjectRegistration{
			ServerURL:    "https://remote.example.com",
			Project:      "remote-only",
			Root:         remoteRoot,
			RegisteredAt: time.Now().UTC(),
		})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	code, stdout, stderr = runHookCmd(t, "test", "remote-exec", "--scope", "worker", "--data", dataDir, "--type", "task.moved", "--project", "remote-only", "--json")
	if code != 0 {
		t.Fatalf("remote-only project test failed: code=%d stderr=%q stdout=%q", code, stderr, stdout)
	}
	var remoteRes testResult
	if err := json.Unmarshal([]byte(stdout), &remoteRes); err != nil {
		t.Fatalf("unmarshal remoteRes: %v", err)
	}
	if remoteRes.Exec == nil || remoteRes.Exec.CWD != remoteRoot {
		t.Fatalf("expected remote project CWD=%q, got %+v", remoteRoot, remoteRes.Exec)
	}
}

func TestHookTestUnmatchedDryRunAndFireWithMissingSigningEnv(t *testing.T) {
	_, dataDir, _ := setupHookDirs(t)
	writeHookFile(t, filepath.Join(dataDir, hooks.HooksDirName), "signed-wh", `{
  "schema_version": 1,
  "name": "signed-wh",
  "mode": "webhook",
  "match": {"events": ["task.moved"], "states": ["done"]},
  "webhook": {
    "url": "https://hooks.example.com/signed",
    "signing": {"secret_env": "UNSET_SIGNING_SECRET_FOR_TEST"}
  }
}`)

	code, stdout, stderr := runHookCmd(t, "test", "signed-wh", "--scope", "server", "--data", dataDir, "--type", "task.moved", "--state", "review", "--json")
	if code != 0 {
		t.Fatalf("unmatched dry-run should succeed with matched=false: code=%d stderr=%q stdout=%q", code, stderr, stdout)
	}
	var dryRes testResult
	if err := json.Unmarshal([]byte(stdout), &dryRes); err != nil {
		t.Fatalf("unmarshal dryRes: %v", err)
	}
	if dryRes.Matched || dryRes.Reason == "" {
		t.Fatalf("expected matched=false with reason, got %+v", dryRes)
	}

	code, stdout, stderr = runHookCmd(t, "test", "signed-wh", "--scope", "server", "--data", dataDir, "--type", "task.moved", "--state", "done", "--fire", "--json")
	if code != 1 {
		t.Fatalf("--fire with missing signing env should exit 1: code=%d stderr=%q stdout=%q", code, stderr, stdout)
	}
	var fireRes testResult
	if err := json.Unmarshal([]byte(stdout), &fireRes); err != nil {
		t.Fatalf("unmarshal fireRes: %v (stdout=%q stderr=%q)", err, stdout, stderr)
	}
	if fireRes.Delivery == nil || fireRes.Delivery.Succeeded || !strings.Contains(fireRes.Delivery.Error, "UNSET_SIGNING_SECRET_FOR_TEST") {
		t.Fatalf("expected structured delivery failure for missing signing env, got %+v", fireRes)
	}
}

func TestHookServerReplayZeroHTTPRequestsWhileLocked(t *testing.T) {
	_, dataDir, _ := setupHookDirs(t)
	writeHookFile(t, filepath.Join(dataDir, hooks.HooksDirName), "wh", `{
  "schema_version": 1,
  "name": "wh",
  "mode": "webhook",
  "match": {"events": ["task.moved"]},
  "webhook": {"url": "https://hooks.example.com/wh"}
}`)

	httpHits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		httpHits++
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()
	recBytes, _ := json.Marshal(servicectl.ListenRecord{Listen: strings.TrimPrefix(srv.URL, "http://"), PID: os.Getpid()})
	if err := os.WriteFile(filepath.Join(dataDir, servicectl.ListenRecordName), recBytes, 0o600); err != nil {
		t.Fatal(err)
	}

	lockFile, err := fs.OpenLockFile(dataDir, filepath.Join(dataDir, servicectl.DataLockName))
	if err != nil {
		t.Fatal(err)
	}
	lock, held, err := fs.TryLockExclusive(lockFile)
	if err != nil || !held {
		t.Fatalf("failed to lock server.lock: held=%v err=%v", held, err)
	}
	defer func() {
		_ = lock.Unlock()
		_ = lockFile.Close()
	}()

	code, _, stderr := runHookCmd(t, "replay", "wh", "--scope", "server", "--data", dataDir, "--event-id", "ep-1:1", "--json")
	if code != 1 || !strings.Contains(stderr, "server_in_use") {
		t.Fatalf("expected server_in_use refusal: code=%d stderr=%q", code, stderr)
	}
	if httpHits != 0 {
		t.Fatalf("offline server replay made %d HTTP requests, want 0", httpHits)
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
	var srv1Hits, srv2Hits int
	var failFirst, failSecond bool
	handler := func(hits *int, shouldFail *bool) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set(api.HeaderProtocol, strconv.Itoa(api.ProtocolVersion))
			switch r.URL.Path {
			case "/api/v1/version":
				_ = json.NewEncoder(w).Encode(api.VersionInfo{Protocol: api.ProtocolVersion, MinProtocol: api.MinProtocolVersion})
			case "/api/v1/events/history":
				*hits++
				if *shouldFail {
					w.WriteHeader(http.StatusInternalServerError)
					_ = json.NewEncoder(w).Encode(api.Error{Code: api.CodeInternal, Message: "srv2 boom"})
					return
				}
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
		}
	}
	srvA := httptest.NewServer(handler(&srv1Hits, &failFirst))
	defer srvA.Close()
	srvB := httptest.NewServer(handler(&srv2Hits, &failSecond))
	defer srvB.Close()
	if srvA.URL < srvB.URL {
		failFirst = false
		failSecond = true
	} else {
		failFirst = true
		failSecond = false
	}

	if err := remote.UpdateHostRecord(clientHome, func(r *remote.HostRecord) error {
		r.Projects = []remote.ProjectRegistration{
			{ServerURL: srvA.URL, Project: "p1", Root: t.TempDir(), RegisteredAt: t0},
			{ServerURL: srvB.URL, Project: "p2", Root: t.TempDir(), RegisteredAt: t0},
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	code, _, stderr := runHookCmd(t, "replay", "multi", "--scope", "worker", "--since", "2026-12-14T00:00:00Z", "--data", dataDir, "--json")
	if code != 1 {
		t.Fatalf("expected failure when second server fails: code=%d stderr=%q", code, stderr)
	}
	if srv1Hits != 1 || srv2Hits != 1 {
		t.Fatalf("expected both servers to be queried in order (1, 1), got (%d, %d)", srv1Hits, srv2Hits)
	}
	if _, err := os.Stat(filepath.Join(clientHome, hooks.DispatchDBName)); !os.IsNotExist(err) {
		t.Fatalf("partial replay wrote dispatch.sqlite despite second server failure: %v", err)
	}
}

func TestHookInvalidURLErrorRedactionInFireShowAndCheck(t *testing.T) {
	_, dataDir, _ := setupHookDirs(t)
	writeHookFile(t, filepath.Join(dataDir, hooks.HooksDirName), "bad-expand", `{
  "schema_version": 1,
  "name": "bad-expand",
  "mode": "webhook",
  "match": {"events": ["task.moved"]},
  "webhook": {"url": "https://${BAD_HOST}:lit-fire-secret@hooks.example.com/services/T00/B00/lit-path-secret-888?token=lit-fire-q"}
}`)
	t.Setenv("BAD_HOST", "bad host\x7f")

	code, stdout, stderr := runHookCmd(t, "test", "bad-expand", "--scope", "server", "--data", dataDir, "--type", "task.moved", "--fire")
	if code != 1 {
		t.Fatalf("hook test --fire text: expected exit 1, got %d stdout=%q stderr=%q", code, stdout, stderr)
	}
	for _, secret := range []string{"lit-fire-secret", "lit-fire-q", "lit-path-secret-888"} {
		if strings.Contains(stdout, secret) || strings.Contains(stderr, secret) {
			t.Fatalf("text --fire leaked %q in stdout=%q stderr=%q", secret, stdout, stderr)
		}
	}

	code, stdout, stderr = runHookCmd(t, "test", "bad-expand", "--scope", "server", "--data", dataDir, "--type", "task.moved", "--fire", "--json")
	if code != 1 {
		t.Fatalf("hook test --fire --json: expected exit 1, got %d stdout=%q stderr=%q", code, stdout, stderr)
	}
	for _, secret := range []string{"lit-fire-secret", "lit-fire-q", "lit-path-secret-888"} {
		if strings.Contains(stdout, secret) || strings.Contains(stderr, secret) {
			t.Fatalf("json --fire leaked %q in stdout=%q stderr=%q", secret, stdout, stderr)
		}
	}
	var fireRes testResult
	if err := json.Unmarshal([]byte(stdout), &fireRes); err != nil {
		t.Fatalf("unmarshal fireRes: %v (stdout=%q)", err, stdout)
	}
	if fireRes.Delivery == nil || fireRes.Delivery.Succeeded {
		t.Fatalf("expected failed delivery result, got %+v", fireRes)
	}

	writeHookFile(t, filepath.Join(dataDir, hooks.HooksDirName), "bad-schema-url", `{
  "schema_version": 1,
  "name": "bad-schema-url",
  "mode": "webhook",
  "match": {"events": ["task.moved"]},
  "webhook": {"url": "ftp://alice:lit-schema-secret@hooks.example.com/services/T00/B00/lit-schema-path-888?token=lit-schema-q"}
}`)
	for _, args := range [][]string{
		{"show", "bad-schema-url", "--scope", "server", "--data", dataDir},
		{"show", "bad-schema-url", "--scope", "server", "--data", dataDir, "--json"},
		{"check", "bad-schema-url", "--scope", "server", "--data", dataDir},
		{"check", "bad-schema-url", "--scope", "server", "--data", dataDir, "--json"},
	} {
		_, stdout, stderr := runHookCmd(t, args...)
		for _, secret := range []string{"lit-schema-secret", "lit-schema-q", "lit-schema-path-888"} {
			if strings.Contains(stdout, secret) || strings.Contains(stderr, secret) {
				t.Fatalf("hook %v leaked %q in stdout=%q stderr=%q", args, secret, stdout, stderr)
			}
		}
	}
}

func TestHookReplayOmittedScopeDetectsCustomServerHooksDirConflict(t *testing.T) {
	userDir, dataDir, clientHome := setupHookDirs(t)
	customDir := filepath.Join(t.TempDir(), "custom-hooks")
	if err := os.MkdirAll(customDir, 0o700); err != nil {
		t.Fatal(err)
	}
	writeHookFile(t, userDir, "shared-name", `{
  "schema_version": 1,
  "name": "shared-name",
  "mode": "exec",
  "match": {"events": ["task.moved"]},
  "exec": {"command": [`+testExecPathJSON(t)+`]}
}`)
	customPath := writeHookFile(t, customDir, "shared-name", `{
  "schema_version": 1,
  "name": "shared-name",
  "mode": "webhook",
  "match": {"events": ["task.moved"]},
  "webhook": {"url": "https://hooks.example.com/shared"}
}`)

	token := strings.Repeat("c", 64)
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
				Hooks: []api.ServerHookSummary{{Name: "shared-name", Path: customPath, Mode: "webhook", Enabled: true, Active: true}},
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

	code, _, stderr := runHookCmd(t, "replay", "shared-name", "--since", "2026-12-14T00:00:00Z", "--data", dataDir, "--json")
	if code != 2 {
		t.Fatalf("expected exit 2 on custom HooksDir ambiguity: code=%d stderr=%q", code, stderr)
	}
	if _, err := os.Stat(filepath.Join(clientHome, hooks.DispatchDBName)); !os.IsNotExist(err) {
		t.Fatalf("ambiguous replay wrote worker dispatch.sqlite: %v", err)
	}
}

func TestHookTestWorkerPreservesCallingServerContextOnMismatch(t *testing.T) {
	cases := []struct {
		name         string
		writeConfig  bool
		serverURL    string
		matchServer  string
		wantInjected string
	}{
		{
			name:         "empty_config",
			writeConfig:  false,
			serverURL:    "",
			matchServer:  "https://prod.example.com",
			wantInjected: "",
		},
		{
			name:         "valid_config_empty_server_url_default_loopback",
			writeConfig:  true,
			serverURL:    "",
			matchServer:  config.DefaultServerURL,
			wantInjected: "",
		},
		{
			name:         "mismatched_server_url",
			writeConfig:  true,
			serverURL:    "http://127.0.0.1:7979",
			matchServer:  "https://prod.example.com",
			wantInjected: "http://127.0.0.1:7979",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			userDir, dataDir, _ := setupHookDirs(t)
			t.Chdir(t.TempDir())
			cfgPath := filepath.Join(t.TempDir(), "config.json")
			t.Setenv(config.EnvConfig, cfgPath)
			if tc.writeConfig {
				cfg := config.DefaultConfig()
				cfg.Server.URL = tc.serverURL
				if _, err := config.Save(cfg); err != nil {
					t.Fatal(err)
				}
			}
			writeHookFile(t, userDir, "prod-only", `{
  "schema_version": 1,
  "name": "prod-only",
  "mode": "exec",
  "match": {"events": ["task.moved"], "servers": ["`+tc.matchServer+`"]},
  "exec": {"command": [`+testExecPathJSON(t)+`]}
}`)

			code, stdout, stderr := runHookCmd(t, "test", "prod-only", "--scope", "worker", "--data", dataDir, "--type", "task.moved", "--json")
			if code != 0 {
				t.Fatalf("prod-only test exit=%d stderr=%q stdout=%q", code, stderr, stdout)
			}
			var res testResult
			if err := json.Unmarshal([]byte(stdout), &res); err != nil {
				t.Fatalf("unmarshal testResult: %v", err)
			}
			if res.Matched {
				t.Fatalf("expected matched=false when calling server does not match match.servers, got %+v", res)
			}
			if res.Exec != nil && res.Exec.InjectedEnv["KANDER_SERVER_URL"] == tc.matchServer {
				t.Fatalf("unexpectedly fabricated matched server URL in KANDER_SERVER_URL: %+v", res.Exec.InjectedEnv)
			}
			if res.Exec != nil && res.Exec.InjectedEnv["KANDER_SERVER_URL"] != tc.wantInjected {
				t.Fatalf("KANDER_SERVER_URL = %q, want %q", res.Exec.InjectedEnv["KANDER_SERVER_URL"], tc.wantInjected)
			}
		})
	}
}

func TestHookReplayOfflinePersistedCustomHooksDirDisambiguation(t *testing.T) {
	userDir, dataDir, clientHome := setupHookDirs(t)
	customDir := filepath.Join(t.TempDir(), "persisted-custom-hooks")
	if err := os.MkdirAll(customDir, 0o700); err != nil {
		t.Fatal(err)
	}
	writeHookFile(t, userDir, "same-hook", `{
  "schema_version": 1,
  "name": "same-hook",
  "mode": "exec",
  "match": {"events": ["task.moved"]},
  "exec": {"command": [`+testExecPathJSON(t)+`]}
}`)
	writeHookFile(t, customDir, "same-hook", `{
  "schema_version": 1,
  "name": "same-hook",
  "mode": "webhook",
  "match": {"events": ["task.moved"]},
  "webhook": {"url": "https://hooks.example.com/persisted"}
}`)

	policyBytes, err := json.Marshal(offlineServerRetentionPolicy{
		Schema:         1,
		HooksDir:       customDir,
		HooksAllowExec: false,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dataDir, "event-retention.json"), policyBytes, 0o600); err != nil {
		t.Fatal(err)
	}

	code, _, stderr := runHookCmd(t, "replay", "same-hook", "--since", "2026-12-14T00:00:00Z", "--data", dataDir, "--json")
	if code != 2 {
		t.Fatalf("expected exit 2 on offline persisted custom HooksDir ambiguity: code=%d stderr=%q", code, stderr)
	}
	if _, err := os.Stat(filepath.Join(clientHome, hooks.DispatchDBName)); !os.IsNotExist(err) {
		t.Fatalf("ambiguous offline replay wrote worker dispatch.sqlite: %v", err)
	}

	if err := os.WriteFile(filepath.Join(dataDir, "event-retention.json"), []byte(`{corrupt`), 0o600); err != nil {
		t.Fatal(err)
	}
	code, _, stderr = runHookCmd(t, "replay", "same-hook", "--since", "2026-12-14T00:00:00Z", "--data", dataDir, "--json")
	if code != 2 {
		t.Fatalf("expected exit 2 when event-retention.json is corrupt: code=%d stderr=%q", code, stderr)
	}
	if _, err := os.Stat(filepath.Join(clientHome, hooks.DispatchDBName)); !os.IsNotExist(err) {
		t.Fatalf("corrupt retention replay wrote worker dispatch.sqlite: %v", err)
	}

	notADir := filepath.Join(t.TempDir(), "regular-file-not-dir")
	if err := os.WriteFile(notADir, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	badDirPolicy, err := json.Marshal(offlineServerRetentionPolicy{
		Schema:         1,
		HooksDir:       notADir,
		HooksAllowExec: false,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dataDir, "event-retention.json"), badDirPolicy, 0o600); err != nil {
		t.Fatal(err)
	}
	code, _, stderr = runHookCmd(t, "replay", "same-hook", "--since", "2026-12-14T00:00:00Z", "--data", dataDir, "--json")
	if code != 2 {
		t.Fatalf("expected exit 2 when persisted hooks_dir cannot be enumerated: code=%d stderr=%q", code, stderr)
	}
	if strings.Contains(stderr, "running server") {
		t.Fatalf("offline replay scope ambiguity should not claim server is running: %q", stderr)
	}
	if _, err := os.Stat(filepath.Join(clientHome, hooks.DispatchDBName)); !os.IsNotExist(err) {
		t.Fatalf("unreadable hooks_dir replay wrote worker dispatch.sqlite: %v", err)
	}

	code, stdout, stderr := runHookCmd(t, "check", "--scope", "server", "--data", dataDir, "--json")
	if code != 1 {
		t.Fatalf("expected exit 1 on offline check with unreadable persisted hooks_dir: code=%d stdout=%s stderr=%q", code, stdout, stderr)
	}
	var checkRes checkResult
	if err := json.Unmarshal([]byte(stdout), &checkRes); err != nil {
		t.Fatalf("unmarshal offline check json: %v (stdout=%s)", err, stdout)
	}
	if checkRes.OK || checkRes.Checked != 1 || checkRes.Errors != 1 || len(checkRes.Results) != 1 {
		t.Fatalf("expected 1 failed check result for unreadable persisted hooks_dir, got %+v", checkRes)
	}
	if checkRes.Results[0].Path != notADir || checkRes.Results[0].Status != "fail" || checkRes.Results[0].Detail == "" {
		t.Fatalf("expected check failure pointing at %q, got %+v", notADir, checkRes.Results[0])
	}

	code, _, stderr = runHookCmd(t, "replay", "same-hook", "--scope", "server", "--since", "2026-12-14T00:00:00Z", "--data", dataDir, "--json")
	if code != 1 {
		t.Fatalf("expected exit 1 on explicit offline server replay with unreadable persisted hooks_dir: code=%d stderr=%q", code, stderr)
	}
	var errResp struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(stderr), &errResp); err != nil {
		t.Fatalf("unmarshal explicit offline server replay error json: %v (stderr=%q)", err, stderr)
	}
	if strings.Contains(errResp.Error.Message, "not found") {
		t.Fatalf("explicit offline server replay misreported directory read error as not found: %q", errResp.Error.Message)
	}
	if !strings.Contains(errResp.Error.Message, checkRes.Results[0].Detail) {
		t.Fatalf("expected explicit offline server replay error %q to contain directory error %q", errResp.Error.Message, checkRes.Results[0].Detail)
	}
	if _, err := os.Stat(filepath.Join(dataDir, "events.sqlite")); !os.IsNotExist(err) {
		t.Fatalf("explicit offline server replay with unreadable hooks_dir touched events.sqlite: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dataDir, hooks.DispatchDBName)); !os.IsNotExist(err) {
		t.Fatalf("explicit offline server replay with unreadable hooks_dir wrote server dispatch.sqlite: %v", err)
	}
	if _, err := os.Stat(filepath.Join(clientHome, hooks.DispatchDBName)); !os.IsNotExist(err) {
		t.Fatalf("explicit offline server replay with unreadable hooks_dir wrote worker dispatch.sqlite: %v", err)
	}

	readableDir := filepath.Join(t.TempDir(), "readable-hooks")
	if err := os.MkdirAll(readableDir, 0o700); err != nil {
		t.Fatal(err)
	}
	writeHookFile(t, readableDir, "valid-hook", `{
  "schema_version": 1,
  "name": "valid-hook",
  "mode": "webhook",
  "match": {"events": ["task.moved"]},
  "webhook": {"url": "https://hooks.example.com/valid"}
}`)
	if err := os.WriteFile(filepath.Join(readableDir, ".json"), []byte(`{invalid`), 0o600); err != nil {
		t.Fatal(err)
	}
	readablePolicy, err := json.Marshal(offlineServerRetentionPolicy{
		Schema:         1,
		HooksDir:       readableDir,
		HooksAllowExec: false,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dataDir, "event-retention.json"), readablePolicy, 0o600); err != nil {
		t.Fatal(err)
	}
	code, stdout, stderr = runHookCmd(t, "replay", "valid-hook", "--scope", "server", "--since", "2026-12-14T00:00:00Z", "--data", dataDir, "--json")
	if code != 0 {
		t.Fatalf("stray .json file should not block explicit offline server replay of valid hook: code=%d stdout=%s stderr=%q", code, stdout, stderr)
	}
}

func TestHookTestResolvesARenamedProjectOffline(t *testing.T) {
	_, dataDir, clientHome := setupHookDirs(t)
	const renamed, reused = "p-00000000000000aa", "p-00000000000000bb"
	testassert := func(ok bool, format string, args ...any) {
		t.Helper()
		if !ok {
			t.Fatalf(format, args...)
		}
	}
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		t.Fatal(err)
	}
	registry := filepath.Join(dataDir, "projects.json")
	if err := os.WriteFile(registry, []byte(`{"projects":[{"id":"`+renamed+`","name":"tennis"},{"id":"`+reused+`","name":"golf"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := remote.UpdateHostRecord(clientHome, func(r *remote.HostRecord) error {
		r.Projects = []remote.ProjectRegistration{{ServerURL: "http://127.0.0.1:7979", ProjectID: renamed, Project: "tennis", Root: "/w/old"}, {ServerURL: "http://127.0.0.1:7979", ProjectID: reused, Project: "golf", Root: "/w/new"}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	for _, scope := range []string{scopeWorker, "server"} {
		for project, want := range map[string][2]string{"tennis": {renamed, "tennis"}, "golf": {reused, "golf"}, renamed: {renamed, "tennis"}, "demo": {api.ProjectID("demo"), "demo"}, "p-00000000000000cc": {"p-00000000000000cc", "p-00000000000000cc"}} {
			id, name, err := resolveTestProject(project, hooks.Definition{}, scope, dataDir)
			testassert(err == nil && id == want[0] && name == want[1], "%s %s: got %s %s %v", scope, project, id, name, err)
		}
	}
	_, root, err := resolveWorkerTarget(hooks.Definition{}, api.Event{ProjectID: renamed, ProjectName: "golf"})
	testassert(err == nil && root == "/w/old", "root=%s err=%v", root, err)
	if err := os.WriteFile(registry, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, _, err = resolveTestProject("golf", hooks.Definition{}, "server", dataDir)
	testassert(err != nil, "a corrupt registry was ignored")
}

func TestHookTestRefusesAReusedNameWithTwoRegistrations(t *testing.T) {
	testkit.IsolatedHome(t)
	const sentinel = "{\"language\":\"cn\",\"agent_language\":\"zh-CN\"}\n"
	outerConfigPath, err := config.ConfigPath()
	if err != nil {
		t.Fatal(err)
	}
	testkit.WriteFile(t, outerConfigPath, sentinel)

	_, dataDir, clientHome := setupHookDirs(t)
	const stale, current, url = "p-00000000000000aa", "p-00000000000000bb", "http://127.0.0.1:7979"
	cfg := config.DefaultConfig()
	cfg.Server.URL = url
	if _, err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	if got := testkit.ReadFile(t, outerConfigPath); got != sentinel {
		t.Fatalf("outer config.json was modified: got %q, want %q", got, sentinel)
	}
	if err := remote.UpdateHostRecord(clientHome, func(r *remote.HostRecord) error {
		r.Projects = []remote.ProjectRegistration{{ServerURL: url, ProjectID: stale, Project: "golf", Root: "/w/old"}, {ServerURL: url, ProjectID: current, Project: "golf", Root: "/w/new"}, {ServerURL: "http://127.0.0.1:9", ProjectID: "p-00000000000000cc", Project: "chess", Root: "/w/far"}, {ServerURL: url, ProjectID: "p-00000000000000dd", Project: "chess", Root: "/w/near"}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	id, _, err := resolveTestProject("golf", hooks.Definition{}, scopeWorker, dataDir)
	if err == nil || !strings.Contains(err.Error(), config.Text("hook.test_project_root_ambiguous", "golf")) {
		t.Fatalf("golf resolved to %s: %v", id, err)
	}
	if id, _, err := resolveTestProject("chess", hooks.Definition{}, scopeWorker, dataDir); err != nil || id != "p-00000000000000dd" {
		t.Fatalf("the configured server did not win: %s %v", id, err)
	}
	id, name, err := resolveTestProject(current, hooks.Definition{}, scopeWorker, dataDir)
	if err != nil || id != current || name != "golf" {
		t.Fatalf("id=%s name=%s err=%v", id, name, err)
	}
	if _, root, err := resolveWorkerTarget(hooks.Definition{}, api.Event{ProjectID: id, ProjectName: name}); err != nil || root != "/w/new" {
		t.Fatalf("root=%s err=%v", root, err)
	}
}
