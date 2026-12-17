package main

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/server"
)

func TestEventsEndToEndAndHookTestPipe(t *testing.T) {
	dataDir := filepath.Join(t.TempDir(), "server-data")
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	srv, err := server.Open(server.Options{
		DataDir:       dataDir,
		TTL:           20 * time.Second,
		RenewInterval: time.Second,
		Logger:        logger,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Close() })

	livePolling := make(chan struct{})
	var notifyLive sync.Once
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/events") && r.URL.Query().Get("cursor") != "" {
			notifyLive.Do(func() { close(livePolling) })
		}
		srv.Handler().ServeHTTP(w, r)
	})
	httpSrv := httptest.NewServer(handler)
	t.Cleanup(httpSrv.Close)

	adminClient, err := client.New(httpSrv.URL, "e2e-admin")
	if err != nil {
		t.Fatal(err)
	}
	proj, err := adminClient.Register(t.Context(), "events-demo", "https://example.com/events-demo.git")
	if err != nil {
		t.Fatal(err)
	}
	pClient := adminClient.Project(proj.ID)
	task, err := pClient.NewTask(t.Context(), "", api.NewTask{
		Type:     "chore",
		Slug:     "events-e2e",
		Title:    "Events E2E",
		Language: "en",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pClient.Assign(t.Context(), "", task.TaskID, api.Assign{Assignee: "alice"}); err != nil {
		t.Fatal(err)
	}

	since := time.Now().UTC().Add(-time.Minute).Format(time.RFC3339)

	home := t.TempDir()
	clientHome := filepath.Join(home, "fresh-client-home")
	unboundDir := t.TempDir()
	t.Chdir(unboundDir)
	emptyOverlayPath := filepath.Join(unboundDir, config.OverlayFilename)
	const emptyOverlayBytes = "{}\n"
	if err := os.WriteFile(emptyOverlayPath, []byte(emptyOverlayBytes), 0o600); err != nil {
		t.Fatal(err)
	}
	assertEmptyOverlayIntact := func(step string) {
		t.Helper()
		data, err := os.ReadFile(emptyOverlayPath)
		if err != nil {
			t.Fatalf("%s removed or corrupted empty overlay %s: %v", step, emptyOverlayPath, err)
		}
		if string(data) != emptyOverlayBytes {
			t.Fatalf("%s modified empty overlay: got %q, want %q", step, string(data), emptyOverlayBytes)
		}
	}
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))
	t.Setenv(config.EnvConfig, filepath.Join(home, "config.json"))
	t.Setenv(remote.EnvClientHome, clientHome)
	t.Setenv(config.EnvLang, "")
	t.Setenv(config.EnvLangCLI, "")

	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	cfg.Language = "en"
	cfg.Server.URL = httpSrv.URL
	if _, err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}

	unboundRes := runKander(t, "events", "list", "--json")
	if unboundRes.code != 1 || !strings.Contains(unboundRes.stderr, `"code":"not_configured"`) {
		t.Fatalf("unbound events list without flags: code=%d stderr=%q", unboundRes.code, unboundRes.stderr)
	}
	assertEmptyOverlayIntact("unbound default-scope events list")

	listRes := runKander(t, "events", "list", "--all-projects", "--type", "task.*", "--order", "asc", "--json")
	if listRes.code != 0 || listRes.stderr != "" {
		t.Fatalf("events list --all-projects: code=%d stdout=%q stderr=%q", listRes.code, listRes.stdout, listRes.stderr)
	}
	assertEmptyOverlayIntact("explicit global events list")
	var page api.EventHistoryPage
	if err := json.Unmarshal([]byte(listRes.stdout), &page); err != nil {
		t.Fatalf("unmarshal list page: %v\n%s", err, listRes.stdout)
	}
	if len(page.Events) < 2 {
		t.Fatalf("expected >= 2 task events, got %d: %+v", len(page.Events), page.Events)
	}
	if _, err := os.Stat(clientHome); !os.IsNotExist(err) {
		t.Fatalf("read-only events list must not create client home %q, err=%v", clientHome, err)
	}

	page1Res := runKander(t, "events", "list", "--project", "events-demo", "--type", "task.*", "--order", "asc", "--limit", "1", "--json")
	if page1Res.code != 0 {
		t.Fatalf("page1 code=%d stderr=%q", page1Res.code, page1Res.stderr)
	}
	var p1 api.EventHistoryPage
	if err := json.Unmarshal([]byte(page1Res.stdout), &p1); err != nil {
		t.Fatal(err)
	}
	if len(p1.Events) != 1 || !p1.HasMore || p1.NextAfterSeq == 0 {
		t.Fatalf("unexpected page1: %+v", p1)
	}
	page2Res := runKander(t, "events", "list", "--project", "events-demo", "--type", "task.*", "--order", "asc", "--after-seq", strconv.FormatUint(p1.NextAfterSeq, 10), "--limit", "10", "--json")
	if page2Res.code != 0 {
		t.Fatalf("page2 code=%d stderr=%q", page2Res.code, page2Res.stderr)
	}
	var p2 api.EventHistoryPage
	if err := json.Unmarshal([]byte(page2Res.stdout), &p2); err != nil {
		t.Fatal(err)
	}
	if len(p2.Events) < 1 || p2.Events[0].Seq <= p1.Events[0].Seq {
		t.Fatalf("unexpected page2: %+v", p2)
	}

	tailRes := runKander(t, "events", "tail", "--all-projects", "--type", "task.*", "--since", since, "--limit", "2", "--timeout", "10", "--json")
	if tailRes.code != 0 || tailRes.stderr != "" {
		t.Fatalf("tail --since: code=%d stdout=%q stderr=%q", tailRes.code, tailRes.stdout, tailRes.stderr)
	}
	ndjsonLines := strings.Split(strings.TrimSpace(tailRes.stdout), "\n")
	if len(ndjsonLines) != 2 {
		t.Fatalf("want 2 NDJSON lines, got %d: %q", len(ndjsonLines), tailRes.stdout)
	}
	var tailEv0 api.Event
	if err := json.Unmarshal([]byte(ndjsonLines[0]), &tailEv0); err != nil {
		t.Fatalf("unmarshal tail event: %v", err)
	}
	if tailEv0.TaskID != task.TaskID {
		t.Fatalf("tail event task_id=%q, want %q", tailEv0.TaskID, task.TaskID)
	}

	liveDone := make(chan commandResult, 1)
	go func() {
		liveDone <- runKander(t, "events", "tail", "--server", httpSrv.URL, "--project", "events-demo", "--task", task.TaskID, "--limit", "1", "--timeout", "10", "--json")
	}()
	select {
	case <-livePolling:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for live tail long-poll request")
	}
	if _, err := pClient.Assign(t.Context(), "", task.TaskID, api.Assign{Assignee: "bob"}); err != nil {
		t.Fatal(err)
	}
	liveRes := <-liveDone
	if liveRes.code != 0 {
		t.Fatalf("live tail: code=%d stdout=%q stderr=%q", liveRes.code, liveRes.stdout, liveRes.stderr)
	}
	if liveRes.stderr != "" {
		t.Fatalf("live head anchor must not emit reset notice: stderr=%q", liveRes.stderr)
	}
	var liveEv api.Event
	if err := json.Unmarshal([]byte(strings.TrimSpace(liveRes.stdout)), &liveEv); err != nil {
		t.Fatalf("live event json %q: %v", liveRes.stdout, err)
	}
	if liveEv.Type != api.EventTypeTaskAssigned || liveEv.TaskID != task.TaskID {
		t.Fatalf("unexpected live event: %+v", liveEv)
	}
	assertEmptyOverlayIntact("after events tail runs")

	hookDataDir := filepath.Join(t.TempDir(), "hook-server-data")
	serverHooks := filepath.Join(hookDataDir, "hooks")
	if err := os.MkdirAll(serverHooks, 0o700); err != nil {
		t.Fatal(err)
	}
	hookDef := `{
  "schema_version": 1,
  "name": "pipe-hook",
  "mode": "webhook",
  "match": {"events": ["task.*"]},
  "webhook": {"url": "https://hooks.example.com/events"}
}`
	if err := os.WriteFile(filepath.Join(serverHooks, "pipe-hook.json"), []byte(hookDef), 0o600); err != nil {
		t.Fatal(err)
	}

	restoreListStdin := command.SetStdin(strings.NewReader(page1Res.stdout))
	pipeListRes := runKander(t, "hook", "test", "pipe-hook", "--scope", "server", "--data", hookDataDir, "--event-file", "-", "--json")
	restoreListStdin()
	if pipeListRes.code != 0 || pipeListRes.stderr != "" {
		t.Fatalf("hook test piped from raw events list --limit 1 --json: code=%d stdout=%q stderr=%q", pipeListRes.code, pipeListRes.stdout, pipeListRes.stderr)
	}
	var hookOut struct {
		Matched bool      `json:"matched"`
		Hook    string    `json:"hook"`
		Event   api.Event `json:"event"`
	}
	if err := json.Unmarshal([]byte(pipeListRes.stdout), &hookOut); err != nil || !hookOut.Matched || hookOut.Hook != "pipe-hook" {
		t.Fatalf("unexpected hook test result from raw list stdout: %q err=%v", pipeListRes.stdout, err)
	}
	if hookOut.Event.EventID != p1.Events[0].EventID || hookOut.Event.Type != p1.Events[0].Type || hookOut.Event.TaskID != task.TaskID {
		t.Fatalf("hook test event mismatch from raw list stdout: got %+v, want %+v", hookOut.Event, p1.Events[0])
	}

	restoreTailStdin := command.SetStdin(strings.NewReader(strings.TrimSpace(liveRes.stdout)))
	pipeTailRes := runKander(t, "hook", "test", "pipe-hook", "--scope", "server", "--data", hookDataDir, "--event-file", "-", "--json")
	restoreTailStdin()
	if pipeTailRes.code != 0 || pipeTailRes.stderr != "" {
		t.Fatalf("hook test piped from raw events tail --limit 1 --json: code=%d stdout=%q stderr=%q", pipeTailRes.code, pipeTailRes.stdout, pipeTailRes.stderr)
	}
	hookOut = struct {
		Matched bool      `json:"matched"`
		Hook    string    `json:"hook"`
		Event   api.Event `json:"event"`
	}{}
	if err := json.Unmarshal([]byte(pipeTailRes.stdout), &hookOut); err != nil || !hookOut.Matched || hookOut.Hook != "pipe-hook" {
		t.Fatalf("unexpected hook test result from raw tail stdout: %q err=%v", pipeTailRes.stdout, err)
	}
	if hookOut.Event.EventID != liveEv.EventID || hookOut.Event.Type != liveEv.Type || hookOut.Event.TaskID != task.TaskID {
		t.Fatalf("hook test event mismatch from raw tail stdout: got %+v, want %+v", hookOut.Event, liveEv)
	}

	if _, err := os.Stat(clientHome); !os.IsNotExist(err) {
		t.Fatalf("client home %q should still not exist after read-only events runs, err=%v", clientHome, err)
	}
}
