package worker

import (
	"context"
	"encoding/json"
	"errors"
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
	if _, err := remote.RegisterProject(home, srvA.URL, "alpha", rootA, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := remote.RegisterProject(home, srvB.URL, "beta", rootB, time.Now()); err != nil {
		t.Fatal(err)
	}

	hooksDir := filepath.Join(t.TempDir(), "hooks")
	outDir := t.TempDir()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	writeWorkerHookFile(t, hooksDir, "ws-exec", map[string]any{
		"schema_version": 1,
		"name":           "ws-exec",
		"mode":           "exec",
		"match": map[string]any{
			"events": []string{"task.created"},
		},
		"exec": map[string]any{
			"command": []string{exe, "-test.run=^TestWorkerHookExecHelperProcess$", "--", outDir, "{project}", "{task_id}"},
			"cwd":     "project",
			"env": map[string]string{
				"KANDER_WORKER_HOOK_HELPER": "1",
			},
		},
	})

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
	if _, err := remote.RegisterProject(home, srv.URL, "proj-one", t.TempDir(), time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := remote.RegisterProject(home, srv.URL, "proj-two", t.TempDir(), time.Now()); err != nil {
		t.Fatal(err)
	}

	var (
		recvMu   sync.Mutex
		received []api.Event
	)
	wh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var ev api.Event
		if json.NewDecoder(r.Body).Decode(&ev) == nil {
			recvMu.Lock()
			received = append(received, ev)
			recvMu.Unlock()
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer wh.Close()

	hooksDir := filepath.Join(t.TempDir(), "hooks")
	writeWorkerHookFile(t, hooksDir, "fallback-wh", map[string]any{
		"schema_version": 1,
		"name":           "fallback-wh",
		"mode":           "webhook",
		"match": map[string]any{
			"events": []string{"task.created"},
		},
		"webhook": map[string]any{
			"url": wh.URL,
		},
	})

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
		recvMu.Lock()
		defer recvMu.Unlock()
		return len(received) >= 2
	})

	recvMu.Lock()
	gotProjects := []string{received[0].ProjectName, received[1].ProjectName}
	gotSeqs := []uint64{received[0].Seq, received[1].Seq}
	recvMu.Unlock()
	if !slices.Contains(gotProjects, "proj-one") || !slices.Contains(gotProjects, "proj-two") {
		t.Fatalf("expected events from both projects, got %v", gotProjects)
	}
	if gotSeqs[0] >= gotSeqs[1] {
		t.Fatalf("expected ascending seq order across fallback projects, got %v", gotSeqs)
	}

	cancel()
	if err := <-serveDone; err != nil {
		t.Fatalf("Serve exit: %v", err)
	}
}

func TestWorkerHooksUnmanagedIdleExitUnchanged(t *testing.T) {
	_, srv := startHookTestServer(t, nil)
	cl, err := client.New(srv.URL, "c-test-idle")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cl.Register(t.Context(), "idle-proj", ""); err != nil {
		t.Fatal(err)
	}

	home := t.TempDir()
	if _, err := remote.RegisterProject(home, srv.URL, "idle-proj", t.TempDir(), time.Now()); err != nil {
		t.Fatal(err)
	}

	wh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer wh.Close()

	hooksDir := filepath.Join(t.TempDir(), "hooks")
	writeWorkerHookFile(t, hooksDir, "idle-wh", map[string]any{
		"schema_version": 1,
		"name":           "idle-wh",
		"mode":           "webhook",
		"match":          map[string]any{"events": []string{"task.created"}},
		"webhook":        map[string]any{"url": wh.URL},
	})

	done := make(chan error, 1)
	go func() {
		done <- Serve(t.Context(), Options{
			Home:          home,
			HooksDir:      hooksDir,
			HookEventWait: 50 * time.Millisecond,
			HostRescan:    50 * time.Millisecond,
			Tick:          20 * time.Millisecond,
			IdleExit:      100 * time.Millisecond,
			Managed:       false,
			Logger:        slog.New(slog.NewTextHandler(io.Discard, nil)),
		})
	}()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("unmanaged Serve exited with error: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("unmanaged worker did not exit on idle timeout while hooks were active")
	}

	reopened, err := hooks.OpenStore(filepath.Join(home, hooks.DispatchDBName), nil)
	if err != nil {
		t.Fatalf("reopen dispatch.sqlite after unmanaged idle exit: %v", err)
	}
	_ = reopened.Close()
}

func TestWorkerHooksHandoverStopsBeforeLockReleaseAndRestartsOnFailure(t *testing.T) {
	_, srv := startHookTestServer(t, nil)
	cl, err := client.New(srv.URL, "c-test-ho")
	if err != nil {
		t.Fatal(err)
	}
	proj, err := cl.Register(t.Context(), "ho-proj", "")
	if err != nil {
		t.Fatal(err)
	}

	home := t.TempDir()
	if _, err := remote.RegisterProject(home, srv.URL, "ho-proj", t.TempDir(), time.Now()); err != nil {
		t.Fatal(err)
	}

	var hits atomic.Int32
	wh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer wh.Close()

	hooksDir := filepath.Join(t.TempDir(), "hooks")
	writeWorkerHookFile(t, hooksDir, "ho-wh", map[string]any{
		"schema_version": 1,
		"name":           "ho-wh",
		"mode":           "webhook",
		"match":          map[string]any{"events": []string{"task.created"}},
		"webhook":        map[string]any{"url": wh.URL},
	})

	exeDir := t.TempDir()
	exePath := filepath.Join(exeDir, "kander")
	if err := os.WriteFile(exePath, []byte("v1"), 0o700); err != nil {
		t.Fatal(err)
	}
	v1Info, err := fileIdentity(exePath)
	if err != nil {
		t.Fatal(err)
	}

	var (
		failSpawn       atomic.Bool
		spawnCalls      atomic.Int32
		hooksStoppedAt  atomic.Bool
		dbClosedAtSpawn atomic.Bool
		w               *loop
	)
	failSpawn.Store(true)

	o := Options{
		Home:           home,
		HooksDir:       hooksDir,
		HookEventWait:  50 * time.Millisecond,
		HostRescan:     50 * time.Millisecond,
		Tick:           50 * time.Millisecond,
		AcceptOrders:   false,
		Managed:        false,
		Logger:         slog.New(slog.NewTextHandler(io.Discard, nil)),
		Now:            time.Now,
		Version:        func() string { return "test-v2" },
		PID:            os.Getpid,
		Executable:     func() (string, error) { return exePath, nil },
		Identity:       fileIdentity,
		Probe:          func(context.Context, string) error { return nil },
		ConfirmTimeout: 200 * time.Millisecond,
		ConfirmPoll:    20 * time.Millisecond,
		Spawn: func(h, _ string) (Successor, error) {
			spawnCalls.Add(1)
			hooksStoppedAt.Store(w.hooksStop == nil)
			if st, openErr := hooks.OpenStore(filepath.Join(h, hooks.DispatchDBName), nil); openErr == nil {
				dbClosedAtSpawn.Store(true)
				_ = st.Close()
			}
			if failSpawn.Load() {
				return nil, errors.New("simulated spawn failure")
			}
			return &fakeSuccessor{pid: 99999}, nil
		},
		Held: func(string) (bool, error) { return !failSpawn.Load(), nil },
	}
	o.defaultHandover()

	lock := &workerLock{home: home}
	if err := lock.acquire(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer lock.release()

	w = newLoop(o)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	w.startLogCap(ctx)
	defer w.stopLogCap()
	w.startRenewals(ctx)
	defer w.stopRenewals()
	w.startPolicyRefresh(ctx)
	defer w.stopPolicyRefresh()
	w.startReclaim(ctx)
	defer w.stopReclaim()
	w.startHost(ctx)
	defer w.stopHost()
	w.startHooks(ctx)
	defer w.stopHooks()

	waitForWorkerCondition(t, 10*time.Second, "initial hook cursor synced", func() bool {
		snap, snapErr := hooks.InspectReadOnly(t.Context(), filepath.Join(home, hooks.DispatchDBName), hooks.InspectOptions{})
		return snapErr == nil && snap.Exists && len(snap.Cursors) >= 1
	})

	if _, err := cl.Project(proj.ID).NewTask(t.Context(), client.NewKey(), api.NewTask{
		Type: "feature", Slug: "before-ho", Title: "Before handover",
	}); err != nil {
		t.Fatal(err)
	}
	waitForWorkerCondition(t, 10*time.Second, "delivery before handover", func() bool {
		return hits.Load() >= 1
	})

	v2Path := filepath.Join(exeDir, "kander.v2")
	if err := os.WriteFile(v2Path, []byte("v2"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(v2Path, exePath); err != nil {
		t.Fatal(err)
	}
	ho := &handover{executable: exePath, identity: v1Info}

	res, err := w.tryHandover(ctx, ho, lock)
	if err != nil {
		t.Fatalf("failed handover returned error: %v", err)
	}
	if res != handoverNone {
		t.Fatalf("failed handover result = %v, want handoverNone", res)
	}
	if spawnCalls.Load() != 1 {
		t.Fatalf("spawnCalls = %d, want 1", spawnCalls.Load())
	}
	if !hooksStoppedAt.Load() {
		t.Fatal("hooks were not stopped before lock release and Spawn")
	}
	if !dbClosedAtSpawn.Load() {
		t.Fatal("dispatch.sqlite was not cleanly closed before Spawn")
	}
	if w.hooksStop == nil {
		t.Fatal("hooks were not restarted after failed handover recovery (with AcceptOrders=false)")
	}

	if _, err := cl.Project(proj.ID).NewTask(t.Context(), client.NewKey(), api.NewTask{
		Type: "feature", Slug: "after-ho-fail", Title: "After failed handover",
	}); err != nil {
		t.Fatal(err)
	}
	waitForWorkerCondition(t, 10*time.Second, "delivery after failed handover restart", func() bool {
		return hits.Load() >= 2
	})

	ho.failed = nil
	failSpawn.Store(false)
	res, err = w.tryHandover(ctx, ho, lock)
	if err != nil {
		t.Fatalf("successful handover returned error: %v", err)
	}
	if res != handoverDone {
		t.Fatalf("successful handover result = %v, want handoverDone", res)
	}
	if w.hooksStop != nil {
		t.Fatal("hooks still running after successful handover")
	}
}

func TestWorkerHooksDefaultsToUserHooksDir(t *testing.T) {
	_, srv := startHookTestServer(t, nil)
	cl, err := client.New(srv.URL, "c-test-userdir")
	if err != nil {
		t.Fatal(err)
	}
	proj, err := cl.Register(t.Context(), "userdir-proj", "")
	if err != nil {
		t.Fatal(err)
	}

	home := t.TempDir()
	if _, err := remote.RegisterProject(home, srv.URL, "userdir-proj", t.TempDir(), time.Now()); err != nil {
		t.Fatal(err)
	}

	var hits atomic.Int32
	wh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer wh.Close()

	customUserHooksDir := filepath.Join(t.TempDir(), "user-hooks")
	writeWorkerHookFile(t, customUserHooksDir, "userdir-wh", map[string]any{
		"schema_version": 1,
		"name":           "userdir-wh",
		"mode":           "webhook",
		"match":          map[string]any{"events": []string{"task.created"}},
		"webhook":        map[string]any{"url": wh.URL},
	})

	origUserHooksDir := hooks.UserHooksDir
	hooks.UserHooksDir = func() (string, error) { return customUserHooksDir, nil }
	t.Cleanup(func() { hooks.UserHooksDir = origUserHooksDir })

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	serveDone := make(chan error, 1)
	go func() {
		serveDone <- Serve(ctx, Options{
			Home:          home,
			HookEventWait: 50 * time.Millisecond,
			HostRescan:    50 * time.Millisecond,
			Tick:          50 * time.Millisecond,
			Managed:       true,
			Logger:        slog.New(slog.NewTextHandler(io.Discard, nil)),
		})
	}()

	waitForWorkerCondition(t, 10*time.Second, "user hooks dir cursor synced", func() bool {
		snap, snapErr := hooks.InspectReadOnly(t.Context(), filepath.Join(home, hooks.DispatchDBName), hooks.InspectOptions{})
		return snapErr == nil && snap.Exists && len(snap.Cursors) >= 1
	})

	if _, err := cl.Project(proj.ID).NewTask(t.Context(), client.NewKey(), api.NewTask{
		Type: "feature", Slug: "ud-1", Title: "UserDir 1",
	}); err != nil {
		t.Fatal(err)
	}
	waitForWorkerCondition(t, 10*time.Second, "user hooks dir delivery", func() bool {
		return hits.Load() >= 1
	})

	cancel()
	if err := <-serveDone; err != nil {
		t.Fatalf("Serve exit: %v", err)
	}
}
