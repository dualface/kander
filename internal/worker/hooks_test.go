package worker

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"maps"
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
	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/server"
)

func TestWorkerHookExecHelperProcess(t *testing.T) {
	if os.Getenv("KANDER_WORKER_HOOK_HELPER") != "1" {
		return
	}
	idx := slices.Index(os.Args, "--")
	if idx < 0 || idx+1 >= len(os.Args) {
		os.Exit(2)
	}
	outDir := os.Args[idx+1]
	stdinBytes, _ := io.ReadAll(os.Stdin)
	cwd, _ := os.Getwd()
	if gateDir := os.Getenv("KANDER_WORKER_HOOK_GATE_DIR"); gateDir != "" {
		_ = os.WriteFile(filepath.Join(gateDir, "started"), []byte("1"), 0o600)
		deadline := time.Now().Add(15 * time.Second)
		for time.Now().Before(deadline) {
			if _, err := os.Stat(filepath.Join(gateDir, "release")); err == nil {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	envMap := make(map[string]string)
	for _, kv := range os.Environ() {
		if k, v, ok := strings.Cut(kv, "="); ok {
			envMap[k] = v
		}
	}
	var ev api.Event
	_ = json.Unmarshal(stdinBytes, &ev)
	name := strings.ReplaceAll(ev.EventID, ":", "_")
	if name == "" {
		name = "event"
	}
	payload, _ := json.Marshal(workerHookCapture{
		Args:  os.Args[idx+2:],
		CWD:   cwd,
		Stdin: string(stdinBytes),
		Env:   envMap,
	})
	if err := os.WriteFile(filepath.Join(outDir, name+".json"), payload, 0o600); err != nil {
		os.Exit(3)
	}
	os.Exit(0)
}

type workerHookCapture struct {
	Args  []string          `json:"args"`
	CWD   string            `json:"cwd"`
	Stdin string            `json:"stdin"`
	Env   map[string]string `json:"env"`
}

func startHookTestServer(t *testing.T, wrap func(http.Handler) http.Handler) (*server.Server, *httptest.Server) {
	t.Helper()
	s, err := server.Open(server.Options{
		DataDir: t.TempDir(),
		Version: "test-v2",
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	if err != nil {
		t.Fatal(err)
	}
	handler := s.Handler()
	if wrap != nil {
		handler = wrap(handler)
	}
	ts := httptest.NewServer(handler)
	t.Cleanup(func() {
		ts.Close()
		_ = s.Close()
	})
	return s, ts
}

func writeWorkerHookFile(t *testing.T, dir, name string, def any) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	raw, err := json.MarshalIndent(def, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name+".json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
}

func writeWorkerExecHookFile(t *testing.T, hooksDir, name, outDir, cwd string, extraEnv map[string]string) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	env := map[string]string{
		"KANDER_WORKER_HOOK_HELPER": "1",
	}
	maps.Copy(env, extraEnv)
	execCfg := map[string]any{
		"command": []string{exe, "-test.run=^TestWorkerHookExecHelperProcess$", "--", outDir, "{project}", "{task_id}"},
		"env":     env,
	}
	if cwd != "" {
		execCfg["cwd"] = cwd
	}
	writeWorkerHookFile(t, hooksDir, name, map[string]any{
		"schema_version": 1,
		"name":           name,
		"mode":           "exec",
		"match": map[string]any{
			"events": []string{"task.created"},
		},
		"exec": execCfg,
	})
}

func readAllHookCaptures(t *testing.T, outDir string) []workerHookCapture {
	t.Helper()
	entries, err := os.ReadDir(outDir)
	if err != nil {
		return nil
	}
	var out []workerHookCapture
	for _, ent := range entries {
		if !strings.HasSuffix(ent.Name(), ".json") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(outDir, ent.Name()))
		if err != nil {
			continue
		}
		var capData workerHookCapture
		if json.Unmarshal(raw, &capData) == nil {
			out = append(out, capData)
		}
	}
	return out
}

func waitForWorkerCondition(t *testing.T, timeout time.Duration, desc string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", desc)
}

func TestWorkerHooksRejectsWebhookOnLoadAndReload(t *testing.T) {
	_, srv := startHookTestServer(t, nil)
	cl, err := client.New(srv.URL, "c-test-nowh")
	if err != nil {
		t.Fatal(err)
	}
	proj, err := cl.Register(t.Context(), "nowh-proj", "")
	if err != nil {
		t.Fatal(err)
	}

	home := t.TempDir()
	if _, err := remote.RegisterProject(home, srv.URL, api.ProjectID("nowh-proj"), "nowh-proj", t.TempDir(), time.Now()); err != nil {
		t.Fatal(err)
	}

	var webhookHits atomic.Int32
	wh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		webhookHits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer wh.Close()

	hooksDir := filepath.Join(t.TempDir(), "hooks")
	outDir := t.TempDir()
	writeWorkerHookFile(t, hooksDir, "bad-wh-initial", map[string]any{
		"schema_version": 1,
		"name":           "bad-wh-initial",
		"mode":           "webhook",
		"match":          map[string]any{"events": []string{"task.created"}},
		"webhook":        map[string]any{"url": wh.URL},
	})
	writeWorkerExecHookFile(t, hooksDir, "good-exec", outDir, "project", nil)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	serveDone := make(chan error, 1)
	go func() {
		serveDone <- Serve(ctx, Options{
			Home:          home,
			HooksDir:      hooksDir,
			HookEventWait: 50 * time.Millisecond,
			HostRescan:    50 * time.Millisecond,
			Tick:          50 * time.Millisecond,
			Managed:       true,
			Logger:        slog.New(slog.NewTextHandler(io.Discard, nil)),
		})
	}()

	waitForWorkerCondition(t, 10*time.Second, "exec hook cursor initialized", func() bool {
		snap, snapErr := hooks.InspectReadOnly(t.Context(), filepath.Join(home, hooks.DispatchDBName), hooks.InspectOptions{})
		return snapErr == nil && snap.Exists && len(snap.Cursors) >= 1
	})

	if _, err := cl.Project(proj.ID).NewTask(t.Context(), client.NewKey(), api.NewTask{
		Type: "feature", Slug: "nowh-1", Title: "No webhook 1",
	}); err != nil {
		t.Fatal(err)
	}
	waitForWorkerCondition(t, 10*time.Second, "first exec delivery", func() bool {
		return len(readAllHookCaptures(t, outDir)) >= 1
	})

	writeWorkerHookFile(t, hooksDir, "bad-wh-reload", map[string]any{
		"schema_version": 1,
		"name":           "bad-wh-reload",
		"mode":           "webhook",
		"match":          map[string]any{"events": []string{"task.created"}},
		"webhook":        map[string]any{"url": wh.URL},
	})
	time.Sleep(150 * time.Millisecond)

	if _, err := cl.Project(proj.ID).NewTask(t.Context(), client.NewKey(), api.NewTask{
		Type: "feature", Slug: "nowh-2", Title: "No webhook 2",
	}); err != nil {
		t.Fatal(err)
	}
	waitForWorkerCondition(t, 10*time.Second, "second exec delivery", func() bool {
		return len(readAllHookCaptures(t, outDir)) >= 2
	})

	if got := webhookHits.Load(); got != 0 {
		t.Fatalf("worker dispatched %d webhook requests, want 0", got)
	}

	cancel()
	if err := <-serveDone; err != nil {
		t.Fatalf("Serve exit: %v", err)
	}
}

func TestWorkerHooksMultiServerProjectCWDAndProcessEnv(t *testing.T) {
	_, srvA := startHookTestServer(t, nil)
	_, srvB := startHookTestServer(t, nil)

	clA, err := client.New(srvA.URL, "c-test-a")
	if err != nil {
		t.Fatal(err)
	}
	clB, err := client.New(srvB.URL, "c-test-b")
	if err != nil {
		t.Fatal(err)
	}
	projA, err := clA.Register(t.Context(), "alpha", "")
	if err != nil {
		t.Fatal(err)
	}
	projB, err := clB.Register(t.Context(), "beta", "")
	if err != nil {
		t.Fatal(err)
	}

	home := t.TempDir()
	rootA := t.TempDir()
	rootB := t.TempDir()
	if _, err := remote.RegisterProject(home, srvA.URL, api.ProjectID("alpha"), "alpha", rootA, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := remote.RegisterProject(home, srvB.URL, api.ProjectID("beta"), "beta", rootB, time.Now()); err != nil {
		t.Fatal(err)
	}

	hooksDir := filepath.Join(t.TempDir(), "hooks")
	outDir := t.TempDir()
	writeWorkerExecHookFile(t, hooksDir, "ws-exec", outDir, "project", nil)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	serveDone := make(chan error, 1)
	go func() {
		serveDone <- Serve(ctx, Options{
			Home:          home,
			HooksDir:      hooksDir,
			HookEventWait: 50 * time.Millisecond,
			HostRescan:    50 * time.Millisecond,
			Tick:          50 * time.Millisecond,
			Managed:       true,
			Logger:        slog.New(slog.NewTextHandler(io.Discard, nil)),
			ResolveEnvironment: func(_ context.Context, service []string) (Resolution, error) {
				env := append(slices.Clone(service),
					"USER_LOGIN_SHELL_TOOL_VAR=from-login-shell",
					process.EnvExecutionID+"=secret-exec-id",
					process.EnvManaged+"=1",
				)
				return Resolution{Env: env, Source: envSourceLoginShell, Shell: "/bin/sh"}, nil
			},
		})
	}()

	waitForWorkerCondition(t, 10*time.Second, "both server hook cursors initialized", func() bool {
		snap, snapErr := hooks.InspectReadOnly(t.Context(), filepath.Join(home, hooks.DispatchDBName), hooks.InspectOptions{})
		return snapErr == nil && snap.Exists && len(snap.Cursors) >= 2
	})

	if _, err := clA.Project(projA.ID).NewTask(t.Context(), client.NewKey(), api.NewTask{
		Type: "feature", Slug: "alpha-one", Title: "Alpha one",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := clB.Project(projB.ID).NewTask(t.Context(), client.NewKey(), api.NewTask{
		Type: "feature", Slug: "beta-one", Title: "Beta one",
	}); err != nil {
		t.Fatal(err)
	}

	waitForWorkerCondition(t, 10*time.Second, "both workstation exec captures", func() bool {
		return len(readAllHookCaptures(t, outDir)) >= 2
	})

	captures := readAllHookCaptures(t, outDir)
	byProject := make(map[string]workerHookCapture, len(captures))
	for _, c := range captures {
		if len(c.Args) >= 1 {
			byProject[c.Args[0]] = c
		}
	}
	for _, want := range []struct {
		project string
		root    string
		srvURL  string
	}{
		{"alpha", rootA, srvA.URL},
		{"beta", rootB, srvB.URL},
	} {
		got, ok := byProject[want.project]
		if !ok {
			t.Fatalf("missing capture for project %s", want.project)
		}
		gotCWD, _ := filepath.EvalSymlinks(got.CWD)
		wantRoot, _ := filepath.EvalSymlinks(want.root)
		if gotCWD != wantRoot {
			t.Fatalf("project %s cwd = %q, want %q", want.project, gotCWD, wantRoot)
		}
		if got.Env["KANDER_PROJECT_ROOT"] != want.root {
			t.Fatalf("project %s KANDER_PROJECT_ROOT = %q, want %q", want.project, got.Env["KANDER_PROJECT_ROOT"], want.root)
		}
		if got.Env["KANDER_SERVER_URL"] != want.srvURL {
			t.Fatalf("project %s KANDER_SERVER_URL = %q, want %q", want.project, got.Env["KANDER_SERVER_URL"], want.srvURL)
		}
		if got.Env["USER_LOGIN_SHELL_TOOL_VAR"] != "from-login-shell" {
			t.Fatalf("project %s login shell env = %q, want from-login-shell", want.project, got.Env["USER_LOGIN_SHELL_TOOL_VAR"])
		}
		if got.Env[process.EnvExecutionID] != "" {
			t.Fatalf("project %s leaked %s=%q", want.project, process.EnvExecutionID, got.Env[process.EnvExecutionID])
		}
		if got.Env[process.EnvManaged] != "" {
			t.Fatalf("project %s leaked %s=%q", want.project, process.EnvManaged, got.Env[process.EnvManaged])
		}
		if got.Env["KANDER_EVENT_SOURCE"] != "hook:ws-exec" || got.Env["KANDER_EVENT_HOP"] != "1" {
			t.Fatalf("project %s loop env mismatch: source=%q hop=%q", want.project, got.Env["KANDER_EVENT_SOURCE"], got.Env["KANDER_EVENT_HOP"])
		}
	}

	cancel()
	if err := <-serveDone; err != nil {
		t.Fatalf("Serve exit: %v", err)
	}
}

func TestWorkerHooksFallbackToPerProjectOn403(t *testing.T) {
	var (
		global403Hits  atomic.Int32
		projectPollHit atomic.Int32
	)
	_, srv := startHookTestServer(t, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet && r.URL.Path == "/api/v1/events" {
				global403Hits.Add(1)
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusForbidden)
				_ = json.NewEncoder(w).Encode(api.Error{Code: api.CodeForbidden, Message: "global event stream forbidden"})
				return
			}
			if r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/events") && strings.HasPrefix(r.URL.Path, "/api/v1/projects/") {
				projectPollHit.Add(1)
			}
			next.ServeHTTP(w, r)
		})
	})

	cl, err := client.New(srv.URL, "c-test-403")
	if err != nil {
		t.Fatal(err)
	}
	proj1, err := cl.Register(t.Context(), "proj-one", "")
	if err != nil {
		t.Fatal(err)
	}
	proj2, err := cl.Register(t.Context(), "proj-two", "")
	if err != nil {
		t.Fatal(err)
	}

	home := t.TempDir()
	if _, err := remote.RegisterProject(home, srv.URL, api.ProjectID("proj-one"), "proj-one", t.TempDir(), time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := remote.RegisterProject(home, srv.URL, api.ProjectID("proj-two"), "proj-two", t.TempDir(), time.Now()); err != nil {
		t.Fatal(err)
	}

	hooksDir := filepath.Join(t.TempDir(), "hooks")
	outDir := t.TempDir()
	writeWorkerExecHookFile(t, hooksDir, "fallback-exec", outDir, "project", nil)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	serveDone := make(chan error, 1)
	go func() {
		serveDone <- Serve(ctx, Options{
			Home:          home,
			HooksDir:      hooksDir,
			HookEventWait: 50 * time.Millisecond,
			HostRescan:    50 * time.Millisecond,
			Tick:          50 * time.Millisecond,
			Managed:       true,
			Logger:        slog.New(slog.NewTextHandler(io.Discard, nil)),
		})
	}()

	waitForWorkerCondition(t, 10*time.Second, "per-project fallback activated", func() bool {
		return global403Hits.Load() >= 1 && projectPollHit.Load() >= 2
	})

	if _, err := cl.Project(proj1.ID).NewTask(t.Context(), client.NewKey(), api.NewTask{
		Type: "feature", Slug: "p1-task", Title: "P1 task",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := cl.Project(proj2.ID).NewTask(t.Context(), client.NewKey(), api.NewTask{
		Type: "feature", Slug: "p2-task", Title: "P2 task",
	}); err != nil {
		t.Fatal(err)
	}

	waitForWorkerCondition(t, 10*time.Second, "events from both projects delivered via fallback", func() bool {
		return len(readAllHookCaptures(t, outDir)) >= 2
	})

	captures := readAllHookCaptures(t, outDir)
	var (
		gotProjects []string
		gotSeqs     []uint64
	)
	for _, c := range captures {
		var ev api.Event
		if err := json.Unmarshal([]byte(c.Stdin), &ev); err != nil {
			t.Fatal(err)
		}
		gotProjects = append(gotProjects, ev.ProjectName)
		gotSeqs = append(gotSeqs, ev.Seq)
	}
	if !slices.Contains(gotProjects, "proj-one") || !slices.Contains(gotProjects, "proj-two") {
		t.Fatalf("expected events from both projects, got %v", gotProjects)
	}
	if len(gotSeqs) < 2 || gotSeqs[0] == gotSeqs[1] {
		t.Fatalf("expected distinct event seqs across fallback projects, got %v", gotSeqs)
	}

	cancel()
	if err := <-serveDone; err != nil {
		t.Fatalf("Serve exit: %v", err)
	}
}

func TestWorkerHooksPerProjectSameEpochResetDoesNotSkipSiblingEvents(t *testing.T) {
	var (
		gateMu       sync.Mutex
		gatePaused   bool
		gateReleased = make(chan struct{})
		resetOnce    atomic.Bool
		resetCursor  atomic.Value
		projAPath    atomic.Value
		polledBoth   atomic.Int32
	)
	_, srv := startHookTestServer(t, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet && r.URL.Path == "/api/v1/events" {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusForbidden)
				_ = json.NewEncoder(w).Encode(api.Error{Code: api.CodeForbidden, Message: "forbidden"})
				return
			}
			if r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/v1/projects/") && strings.HasSuffix(r.URL.Path, "/events") {
				polledBoth.Add(1)
				gateMu.Lock()
				paused := gatePaused
				ch := gateReleased
				gateMu.Unlock()
				if paused && r.URL.Query().Get("cursor") != "" {
					select {
					case <-ch:
					case <-r.Context().Done():
						return
					}
				}
				if pA, _ := projAPath.Load().(string); pA != "" && r.URL.Path == pA && r.URL.Query().Get("cursor") != "" {
					if rc, _ := resetCursor.Load().(string); rc != "" && resetOnce.CompareAndSwap(false, true) {
						w.Header().Set("Content-Type", "application/json")
						_ = json.NewEncoder(w).Encode(api.EventPage{
							Cursor: rc,
							Reset:  true,
						})
						return
					}
				}
			}
			next.ServeHTTP(w, r)
		})
	})

	cl, err := client.New(srv.URL, "c-test-reset-iso")
	if err != nil {
		t.Fatal(err)
	}
	projA, err := cl.Register(t.Context(), "proj-a", "")
	if err != nil {
		t.Fatal(err)
	}
	projB, err := cl.Register(t.Context(), "proj-b", "")
	if err != nil {
		t.Fatal(err)
	}
	projAPath.Store("/api/v1/projects/" + projA.ID + "/events")

	home := t.TempDir()
	if _, err := remote.RegisterProject(home, srv.URL, api.ProjectID("proj-a"), "proj-a", t.TempDir(), time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := remote.RegisterProject(home, srv.URL, api.ProjectID("proj-b"), "proj-b", t.TempDir(), time.Now()); err != nil {
		t.Fatal(err)
	}

	hooksDir := filepath.Join(t.TempDir(), "hooks")
	outDir := t.TempDir()
	writeWorkerExecHookFile(t, hooksDir, "sibling-exec", outDir, "project", nil)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	serveDone := make(chan error, 1)
	go func() {
		serveDone <- Serve(ctx, Options{
			Home:          home,
			HooksDir:      hooksDir,
			HookEventWait: 50 * time.Millisecond,
			HostRescan:    50 * time.Millisecond,
			Tick:          50 * time.Millisecond,
			Managed:       true,
			Logger:        slog.New(slog.NewTextHandler(io.Discard, nil)),
		})
	}()

	waitForWorkerCondition(t, 10*time.Second, "per-project fallback initialized", func() bool {
		snap, snapErr := hooks.InspectReadOnly(t.Context(), filepath.Join(home, hooks.DispatchDBName), hooks.InspectOptions{})
		return snapErr == nil && snap.Exists && len(snap.Cursors) >= 1 && polledBoth.Load() >= 4
	})

	gateMu.Lock()
	gatePaused = true
	gateMu.Unlock()

	if _, err := cl.Project(projB.ID).NewTask(t.Context(), client.NewKey(), api.NewTask{
		Type: "feature", Slug: "b-preserved", Title: "B preserved",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := cl.Project(projA.ID).NewTask(t.Context(), client.NewKey(), api.NewTask{
		Type: "feature", Slug: "a-import-head", Title: "A import head",
	}); err != nil {
		t.Fatal(err)
	}
	headPage, err := cl.Project(projA.ID).EventsWithOptions(t.Context(), api.EventStreamOptions{})
	if err != nil {
		t.Fatal(err)
	}
	resetCursor.Store(headPage.Cursor)

	gateMu.Lock()
	gatePaused = false
	close(gateReleased)
	gateMu.Unlock()

	waitForWorkerCondition(t, 10*time.Second, "proj-b event delivered despite proj-a same-epoch reset", func() bool {
		for _, c := range readAllHookCaptures(t, outDir) {
			var ev api.Event
			if json.Unmarshal([]byte(c.Stdin), &ev) == nil && ev.ProjectName == "proj-b" {
				return true
			}
		}
		return false
	})

	if !resetOnce.Load() {
		t.Fatal("expected proj-a same-epoch reset to be injected")
	}

	waitForWorkerCondition(t, 10*time.Second, "shared cursor recorded single reset diagnostic", func() bool {
		snap, snapErr := hooks.InspectReadOnly(t.Context(), filepath.Join(home, hooks.DispatchDBName), hooks.InspectOptions{
			ServerKey: hooks.NormalizeServerKey(srv.URL),
		})
		return snapErr == nil && len(snap.Cursors) == 1 && snap.Cursors[0].ResetCount == 1
	})

	cancel()
	if err := <-serveDone; err != nil {
		t.Fatalf("Serve exit: %v", err)
	}
}

func TestWorkerHooksNotReadyProjectIsolatedAndBackfillsOnRecovery(t *testing.T) {
	var (
		aNotReady   atomic.Bool
		projAPath   atomic.Value
		notReadyHit atomic.Int32
	)
	aNotReady.Store(true)
	_, srv := startHookTestServer(t, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet && r.URL.Path == "/api/v1/events" {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusForbidden)
				_ = json.NewEncoder(w).Encode(api.Error{Code: api.CodeForbidden, Message: "forbidden"})
				return
			}
			if pA, _ := projAPath.Load().(string); pA != "" && r.Method == http.MethodGet && r.URL.Path == pA && aNotReady.Load() {
				notReadyHit.Add(1)
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusServiceUnavailable)
				_ = json.NewEncoder(w).Encode(api.Error{Code: api.CodeNotReady, Message: "project temporarily unavailable"})
				return
			}
			next.ServeHTTP(w, r)
		})
	})

	cl, err := client.New(srv.URL, "c-test-notready")
	if err != nil {
		t.Fatal(err)
	}
	projA, err := cl.Register(t.Context(), "nr-a", "")
	if err != nil {
		t.Fatal(err)
	}
	projB, err := cl.Register(t.Context(), "nr-b", "")
	if err != nil {
		t.Fatal(err)
	}
	headPage, err := cl.Project(projB.ID).EventsWithOptions(t.Context(), api.EventStreamOptions{})
	if err != nil {
		t.Fatal(err)
	}
	ep, startSeq, ok := parseEventCursor(headPage.Cursor)
	if !ok {
		t.Fatalf("parse initial cursor %q failed", headPage.Cursor)
	}
	projAPath.Store("/api/v1/projects/" + projA.ID + "/events")

	home := t.TempDir()
	if _, err := remote.RegisterProject(home, srv.URL, api.ProjectID("nr-a"), "nr-a", t.TempDir(), time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := remote.RegisterProject(home, srv.URL, api.ProjectID("nr-b"), "nr-b", t.TempDir(), time.Now()); err != nil {
		t.Fatal(err)
	}

	hooksDir := filepath.Join(t.TempDir(), "hooks")
	outDir := t.TempDir()
	writeWorkerExecHookFile(t, hooksDir, "nr-exec", outDir, "project", nil)

	serverKey := hooks.NormalizeServerKey(srv.URL)
	st, err := hooks.OpenStore(filepath.Join(home, hooks.DispatchDBName), time.Now)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.EnsureCursorTail(t.Context(), serverKey, "nr-exec", ep, startSeq); err != nil {
		_ = st.Close()
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	serveDone := make(chan error, 1)
	go func() {
		serveDone <- Serve(ctx, Options{
			Home:              home,
			HooksDir:          hooksDir,
			HookEventWait:     50 * time.Millisecond,
			HookRetryInterval: 80 * time.Millisecond,
			HostRescan:        50 * time.Millisecond,
			Tick:              50 * time.Millisecond,
			Managed:           true,
			Logger:            slog.New(slog.NewTextHandler(io.Discard, nil)),
		})
	}()
	var stopChecked bool
	stopWorker := sync.OnceValue(func() error {
		cancel()
		timer := time.NewTimer(10 * time.Second)
		defer timer.Stop()
		select {
		case err := <-serveDone:
			return err
		case <-timer.C:
			return errors.New("timed out waiting for Serve exit")
		}
	})
	defer func() {
		if err := stopWorker(); err != nil && !stopChecked {
			t.Errorf("Serve exit: %v", err)
		}
	}()

	waitForWorkerCondition(t, 10*time.Second, "not_ready project hit during startup", func() bool {
		return notReadyHit.Load() >= 1
	})

	taskB1, err := cl.Project(projB.ID).NewTask(t.Context(), client.NewKey(), api.NewTask{
		Type: "feature", Slug: "b-while-a-notready", Title: "B while A not_ready",
	})
	if err != nil {
		t.Fatal(err)
	}
	waitForWorkerCondition(t, 10*time.Second, "healthy proj-b delivered while proj-a stays not_ready", func() bool {
		for _, c := range readAllHookCaptures(t, outDir) {
			var ev api.Event
			if json.Unmarshal([]byte(c.Stdin), &ev) == nil && ev.TaskID == taskB1.TaskID {
				return true
			}
		}
		return false
	})

	taskA1, err := cl.Project(projA.ID).NewTask(t.Context(), client.NewKey(), api.NewTask{
		Type: "feature", Slug: "a-during-outage", Title: "A during outage",
	})
	if err != nil {
		t.Fatal(err)
	}
	taskB2, err := cl.Project(projB.ID).NewTask(t.Context(), client.NewKey(), api.NewTask{
		Type: "feature", Slug: "b-advances-cursor", Title: "B advances cursor",
	})
	if err != nil {
		t.Fatal(err)
	}
	waitForWorkerCondition(t, 10*time.Second, "proj-b second event delivered and advanced cursor", func() bool {
		for _, c := range readAllHookCaptures(t, outDir) {
			var ev api.Event
			if json.Unmarshal([]byte(c.Stdin), &ev) == nil && ev.TaskID == taskB2.TaskID {
				return true
			}
		}
		return false
	})

	aNotReady.Store(false)
	waitForWorkerCondition(t, 10*time.Second, "proj-a backfilled retained event after recovery", func() bool {
		for _, c := range readAllHookCaptures(t, outDir) {
			var ev api.Event
			if json.Unmarshal([]byte(c.Stdin), &ev) == nil && ev.TaskID == taskA1.TaskID {
				return true
			}
		}
		return false
	})

	stopChecked = true
	if err := stopWorker(); err != nil {
		t.Fatalf("Serve exit: %v", err)
	}

	snap, err := hooks.InspectReadOnly(t.Context(), filepath.Join(home, hooks.DispatchDBName), hooks.InspectOptions{
		ServerKey: serverKey,
		HookName:  "nr-exec",
		Limit:     20,
	})
	if err != nil {
		t.Fatal(err)
	}
	counts := map[string]int{}
	for _, del := range snap.Deliveries {
		if del.Status != hooks.DeliveryStatusSucceeded {
			t.Fatalf("delivery %d status = %q, want %q", del.ID, del.Status, hooks.DeliveryStatusSucceeded)
		}
		var ev api.Event
		if json.Unmarshal([]byte(del.Payload), &ev) == nil {
			counts[ev.TaskID]++
		}
	}
	for _, id := range []string{taskA1.TaskID, taskB1.TaskID, taskB2.TaskID} {
		if counts[id] != 1 {
			t.Fatalf("delivery count for %s = %d, want 1 (all counts=%v)", id, counts[id], counts)
		}
	}
}

func TestWorkerHooksRevokedProjectPermissionBackfillsWithoutDuplicatingSibling(t *testing.T) {
	var (
		aRevoked   atomic.Bool
		projAPath  atomic.Value
		revokedHit atomic.Int32
	)
	_, srv := startHookTestServer(t, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet && r.URL.Path == "/api/v1/events" {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusForbidden)
				_ = json.NewEncoder(w).Encode(api.Error{Code: api.CodeForbidden, Message: "forbidden"})
				return
			}
			if pA, _ := projAPath.Load().(string); pA != "" && r.Method == http.MethodGet && r.URL.Path == pA && aRevoked.Load() {
				revokedHit.Add(1)
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusForbidden)
				_ = json.NewEncoder(w).Encode(api.Error{Code: api.CodeForbidden, Message: "project access temporarily revoked"})
				return
			}
			next.ServeHTTP(w, r)
		})
	})

	cl, err := client.New(srv.URL, "c-test-revoke")
	if err != nil {
		t.Fatal(err)
	}
	projA, err := cl.Register(t.Context(), "rev-a", "")
	if err != nil {
		t.Fatal(err)
	}
	projB, err := cl.Register(t.Context(), "rev-b", "")
	if err != nil {
		t.Fatal(err)
	}
	projAPath.Store("/api/v1/projects/" + projA.ID + "/events")

	home := t.TempDir()
	if _, err := remote.RegisterProject(home, srv.URL, api.ProjectID("rev-a"), "rev-a", t.TempDir(), time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := remote.RegisterProject(home, srv.URL, api.ProjectID("rev-b"), "rev-b", t.TempDir(), time.Now()); err != nil {
		t.Fatal(err)
	}

	hooksDir := filepath.Join(t.TempDir(), "hooks")
	outDir := t.TempDir()
	writeWorkerExecHookFile(t, hooksDir, "rev-exec", outDir, "project", nil)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	serveDone := make(chan error, 1)
	go func() {
		serveDone <- Serve(ctx, Options{
			Home:              home,
			HooksDir:          hooksDir,
			HookEventWait:     50 * time.Millisecond,
			HookRetryInterval: 80 * time.Millisecond,
			HostRescan:        50 * time.Millisecond,
			Tick:              50 * time.Millisecond,
			Managed:           true,
			Logger:            slog.New(slog.NewTextHandler(io.Discard, nil)),
		})
	}()

	serverKey := hooks.NormalizeServerKey(srv.URL)
	waitForWorkerCondition(t, 10*time.Second, "initial cursor synced before revocation", func() bool {
		snap, snapErr := hooks.InspectReadOnly(t.Context(), filepath.Join(home, hooks.DispatchDBName), hooks.InspectOptions{ServerKey: serverKey})
		return snapErr == nil && snap.Exists && len(snap.Cursors) >= 1
	})

	taskA0, err := cl.Project(projA.ID).NewTask(t.Context(), client.NewKey(), api.NewTask{
		Type: "feature", Slug: "a-before-revoke", Title: "A before revoke",
	})
	if err != nil {
		t.Fatal(err)
	}
	waitForWorkerCondition(t, 10*time.Second, "proj-a initial event delivered", func() bool {
		for _, c := range readAllHookCaptures(t, outDir) {
			var ev api.Event
			if json.Unmarshal([]byte(c.Stdin), &ev) == nil && ev.TaskID == taskA0.TaskID {
				return true
			}
		}
		return false
	})

	aRevoked.Store(true)
	waitForWorkerCondition(t, 10*time.Second, "proj-a isolated after 403", func() bool {
		return revokedHit.Load() >= 1
	})

	taskA11, err := cl.Project(projA.ID).NewTask(t.Context(), client.NewKey(), api.NewTask{
		Type: "feature", Slug: "a-during-revoke", Title: "A during revoke",
	})
	if err != nil {
		t.Fatal(err)
	}
	taskB12, err := cl.Project(projB.ID).NewTask(t.Context(), client.NewKey(), api.NewTask{
		Type: "feature", Slug: "b-after-a-event", Title: "B after A event",
	})
	if err != nil {
		t.Fatal(err)
	}

	waitForWorkerCondition(t, 10*time.Second, "proj-b event delivered while proj-a revoked", func() bool {
		for _, c := range readAllHookCaptures(t, outDir) {
			var ev api.Event
			if json.Unmarshal([]byte(c.Stdin), &ev) == nil && ev.TaskID == taskB12.TaskID {
				return true
			}
		}
		return false
	})

	aRevoked.Store(false)
	waitForWorkerCondition(t, 10*time.Second, "proj-a retained event backfilled after permission restored", func() bool {
		for _, c := range readAllHookCaptures(t, outDir) {
			var ev api.Event
			if json.Unmarshal([]byte(c.Stdin), &ev) == nil && ev.TaskID == taskA11.TaskID {
				return true
			}
		}
		return false
	})

	time.Sleep(200 * time.Millisecond)
	snap, err := hooks.InspectReadOnly(t.Context(), filepath.Join(home, hooks.DispatchDBName), hooks.InspectOptions{
		ServerKey: serverKey,
		HookName:  "rev-exec",
		Limit:     20,
	})
	if err != nil {
		t.Fatal(err)
	}
	counts := map[string]int{}
	for _, del := range snap.Deliveries {
		var ev api.Event
		if json.Unmarshal([]byte(del.Payload), &ev) == nil {
			counts[ev.TaskID]++
		}
	}
	for _, id := range []string{taskA0.TaskID, taskA11.TaskID, taskB12.TaskID} {
		if counts[id] != 1 {
			t.Fatalf("delivery count for %s = %d, want 1 (all counts=%v)", id, counts[id], counts)
		}
	}

	cancel()
	if err := <-serveDone; err != nil {
		t.Fatalf("Serve exit: %v", err)
	}
}
