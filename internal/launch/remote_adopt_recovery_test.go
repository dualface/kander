package launch

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/probe"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/terminal"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

type paneAdoptionFixture struct {
	service    *remote.Session
	task       string
	cwd        string
	prompt     string
	markerPath string
	setOptPath string
	credential remote.Credential
}

func setupPaneAdoption(t *testing.T, launcher, sessionValue string, worktree bool) paneAdoptionFixture {
	t.Helper()
	skipOnWindows(t)
	t.Setenv(remote.EnvExecutionID, "")
	if launcher == "" {
		launcher = registerAdoptionProgramBackend(t)
	}
	_, service, task, _, fakeRoot := remoteLifecycleFixture(t, "repair-pane")
	agent, _, _ := strings.Cut(sessionValue, " ")
	t.Setenv("KANBAN_TMUX_CURRENT_COMMAND", agent)
	if agent == "opencode" {
		def := config.AgentFor(agent)
		def.Session = config.AgentSessionDefinition{Mode: "none"}
		def.ProgramStatus = &config.ProgramStatus{Reports: true, App: agent}
		installGlobalAgentDef(t, agent, def)
	}
	window := launcher + ":$42:@9:%9"
	grant, err := service.Project.Claim(t.Context(), client.NewKey(), task.TaskID, api.ClaimRequest{BranchMode: "main-develop", PolicyRevision: service.PolicyRevision(),
		ClientID: service.Client.ClientID(), ExecutionID: "pane-adoption", Owner: agent,
		Start: &api.StartInput{Session: sessionValue, Window: window},
	})
	testassert.NoErr(t, err)
	credential := remote.Credential{
		ServerURL: service.ServerURL, ClientID: service.Client.ClientID(), ProjectID: service.Info.ID,
		TaskID: task.TaskID, ExecutionID: grant.Claim.ExecutionID, Generation: grant.Claim.Generation,
		Token: grant.Token, Session: sessionValue, Window: window,
	}
	cwd, err := os.Getwd()
	testassert.NoErr(t, err)
	if worktree {
		cwd = t.TempDir()
		credential.Worktree = cwd
	}
	testassert.NoErr(t, service.SaveCredential(credential))
	testassert.NoErr(t, testassert.ErrOf(service.Project.Execution(t.Context(), client.NewKey(), task.TaskID, api.ExecutionUpdate{Action: api.ExecutionUnresolve, Window: window, Reason: "session discovery expired"}, *credential.Claim())))
	prompt := codexPromptPrefixes(task.TaskID)[0]
	if !worktree && sessionValue == "codex" {
		receipt, _, err := service.BeginAction("task-launch", task.TaskID)
		testassert.NoErr(t, err)
		receipt.Value.TaskID, receipt.Value.ExecutionID = task.TaskID, credential.ExecutionID
		receipt.Value.Window, receipt.Value.TaskFile = window, filepath.Join(t.TempDir(), "this-execution.md")
		err = errors.Join(receipt.Save(), receipt.Close())
		testassert.NoErr(t, err)
		prompt = testAdoptionLaunchPrompt(t, service, credential, "start")
	}
	return paneAdoptionFixture{service: service, task: task.TaskID, cwd: cwd, prompt: prompt, credential: credential,
		markerPath: filepath.Join(fakeRoot, "tmux.log.pane-session"), setOptPath: filepath.Join(fakeRoot, "tmux.log.pane-setopt")}
}

func (f paneAdoptionFixture) rollout(t *testing.T, id string) {
	t.Helper()
	writeTestRollout(t, id, f.cwd, f.prompt, time.Now().UTC())
}

func (f paneAdoptionFixture) assertMarker(t *testing.T, want string, wrote bool) {
	t.Helper()
	data, err := os.ReadFile(f.markerPath)
	if want == "" {
		testassert.ErrIs(t, err, os.ErrNotExist, "expected no marker, got %q, error = %v", data, err)
	} else if err != nil || strings.TrimSpace(string(data)) != want {
		t.Fatalf("marker = %q, error = %v, want %q", data, err, want)
	}
	_, err = os.Stat(f.setOptPath)
	testassert.False(t, (wrote && err != nil) || (!wrote && !errors.Is(err, os.ErrNotExist)), "expected marker write = %t, set-option log error = %v", wrote, err)
}

func (f paneAdoptionFixture) assertNoAdoptionWrites(t *testing.T, before api.ExecutionState) {
	t.Helper()
	after, credential := adoptionState(t, f.service, f.task)
	testassert.False(t, before.Task.Revision != after.Task.Revision || before.Task.Text != after.Task.Text || !reflect.DeepEqual(before.Record, after.Record) || !reflect.DeepEqual(credential, f.credential), "refused adoption changed card, execution, or credential")
}

func TestRemoteAdoptsUnmarkedForegroundProcessPane(t *testing.T) {
	f := setupPaneAdoption(t, "tmux", "codex", true)
	f.rollout(t, "tmux-codex")
	code, out, diagnostics := runTestAdoption(f.task, "--json")
	want := `{"action":"adopt","task_id":"` + f.task + `"}` + "\n"
	testassert.False(t, code != 0 || out != want || diagnostics != "", "adopt did not keep its JSON result while writing the marker: (%d) %q %q", code, out, diagnostics)
	f.assertMarker(t, "tmux-codex", true)
	state, credential := adoptionState(t, f.service, f.task)
	requireRepairedAdoption(t, f.service, state, credential, "tmux-codex")
}

func TestRemoteAdoptionRequiresOneMatchingRollout(t *testing.T) {
	tests := []struct {
		name   string
		change func(*testing.T, paneAdoptionFixture, api.ExecutionState)
		key    string
		detail string
	}{
		{name: "missing", key: "launch.adopt_session_unproven", detail: "0"},
		{name: "shared launch directory has two candidates", change: func(t *testing.T, f paneAdoptionFixture, _ api.ExecutionState) {
			f.rollout(t, "first")
			f.rollout(t, "second")
		}, key: "launch.adopt_session_unproven", detail: "2"},
		{name: "other directory", change: func(t *testing.T, f paneAdoptionFixture, _ api.ExecutionState) {
			writeTestRollout(t, "other-cwd", t.TempDir(), f.prompt, time.Now().UTC())
		}, key: "launch.adopt_session_unproven", detail: "0"},
		{name: "other task", change: func(t *testing.T, f paneAdoptionFixture, _ api.ExecutionState) {
			path := writeTestRollout(t, "other-task", f.cwd, "A different task prompt", time.Now().UTC())
			appendRolloutPrompt(t, path, f.prompt)
		}, key: "launch.adopt_session_unproven", detail: "0"},
		{name: "before floor", change: func(t *testing.T, f paneAdoptionFixture, state api.ExecutionState) {
			floor, err := remoteAdoptSessionFloor(board.MetadataFrom(state.Task.Text, board.FieldStartedAt))
			testassert.NoErr(t, err)
			writeTestRollout(t, "old", f.cwd, f.prompt, floor.Add(-time.Minute))
		}, key: "launch.adopt_session_unproven", detail: "0"},
		{name: "read failure", change: func(t *testing.T, _ paneAdoptionFixture, _ api.ExecutionState) {
			dir := filepath.Join(codexSessionsRoot(), filepath.FromSlash(time.Now().UTC().Format("2006/01/02")))
			testassert.NoErr(t, os.MkdirAll(filepath.Dir(dir), 0o700))
			testassert.NoErr(t, os.WriteFile(dir, nil, 0o600))
		}, key: "launch.adopt_session_scan_failed"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			f := setupPaneAdoption(t, "", "codex", false)
			before, _ := adoptionState(t, f.service, f.task)
			if test.change != nil {
				test.change(t, f, before)
			}
			code, _, diagnostics := runTestAdoption(f.task)
			stop := tTextStop(f)
			testassert.False(t, code == 0 || !strings.Contains(diagnostics, stop), "expected refusal to stop first, got (%d) %q", code, diagnostics)
			if test.detail != "" {
				want := config.Text(test.key, f.task, test.detail, stop)
				testassert.Contains(t, diagnostics, want)
			}
			f.assertMarker(t, "", false)
			f.assertNoAdoptionWrites(t, before)
		})
	}
}

func tTextStop(f paneAdoptionFixture) string {
	return t("launch.unmarked_executor_stop_first", f.credential.Window)
}

func TestRemoteAdoptSessionFloor(t *testing.T) {
	for _, bad := range []string{"", "not a local timestamp"} {
		testassert.Err(t, testassert.ErrOf(remoteAdoptSessionFloor(bad)), "accepted invalid STARTED_AT %q", bad)
	}
	floor, err := remoteAdoptSessionFloor("2026-11-27 00:15")
	want := time.Date(2026, 11, 25, 22, 15, 0, 0, time.Local)
	testassert.False(t, err != nil || !floor.Equal(want), "floor = %v, error = %v, want %v", floor, err, want)
}

func TestRemoteAdoptionWithKnownOrAbsentSessionID(t *testing.T) {
	tests := []struct {
		name, session, existing, marker string
		writes, reject                  bool
	}{
		{name: "Claude reference", session: "claude 00000000-0000-4000-8000-000000000001", marker: "00000000-0000-4000-8000-000000000001", writes: true},
		{name: "already marked", session: "codex recorded", existing: "recorded", marker: "recorded"},
		{name: "no session mode", session: "opencode"},
		{name: "undiscoverable after launch", session: "devin", reject: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			updates := observeExecutionUpdates(t, nil)
			f := setupPaneAdoption(t, "", test.session, false)
			if test.existing != "" {
				testassert.NoErr(t, os.WriteFile(f.markerPath, []byte(test.existing), 0o600))
			}
			before, _ := adoptionState(t, f.service, f.task)
			code, _, diagnostics := runTestAdoption(f.task)
			if test.reject {
				testassert.False(t, code == 0 || !strings.Contains(diagnostics, tTextStop(f)), "expected refusal to stop first, got (%d) %q", code, diagnostics)
				f.assertNoAdoptionWrites(t, before)
			} else {
				after, credential := adoptionState(t, f.service, f.task)
				testassert.False(t, code != 0 || after.Record.Status != board.ExecutionRunning || after.Task.Revision != before.Task.Revision || after.Record.Session != test.session || credential.Session != test.session, "unexpected adoption (%d) %q, status = %s, revision = %d", code, diagnostics, after.Record.Status, after.Task.Revision)
			}
			updates.mu.Lock()
			defer updates.mu.Unlock()
			for _, update := range updates.updates {
				testassert.NotEq(t, update.Action, api.ExecutionSession, "unexpected session update")
			}
			f.assertMarker(t, test.marker, test.writes)
		})
	}
}

func TestRemoteAdoptionRefusesMarkerWriteFailureOrConflict(t *testing.T) {
	for _, conflict := range []bool{false, true} {
		name := "write failure"
		if conflict {
			name = "conflict"
		}
		t.Run(name, func(t *testing.T) {
			f := setupPaneAdoption(t, "", "codex", false)
			f.rollout(t, "proven-session")
			marker := ""
			if conflict {
				marker = "another-session"
				testassert.NoErr(t, os.WriteFile(f.markerPath, []byte(marker), 0o600))
			} else {
				t.Setenv("KANBAN_TMUX_PANE_SETOPT_FAIL", "1")
			}
			before, _ := adoptionState(t, f.service, f.task)
			code, _, diagnostics := runTestAdoption(f.task)
			testassert.False(t, code == 0 || !strings.Contains(diagnostics, tTextStop(f)), "expected refusal to stop first, got (%d) %q", code, diagnostics)
			f.assertMarker(t, marker, !conflict)
			f.assertNoAdoptionWrites(t, before)
			if !conflict {
				t.Setenv("KANBAN_TMUX_PANE_SETOPT_FAIL", "")
				code, _, diagnostics := runTestAdoption(f.task)
				testassert.Eq(t, code, 0, "retry after marker write failure: (%d) %q", code, diagnostics)
				f.assertMarker(t, "proven-session", true)
				after, credential := adoptionState(t, f.service, f.task)
				requireRepairedAdoption(t, f.service, after, credential, "proven-session")
			}
		})
	}
}

func TestRemoteAdoptionRechecksSessionAfterRolloutScan(t *testing.T) {
	var armed atomic.Bool
	var reads atomic.Int32
	var f paneAdoptionFixture
	changeResult := make(chan error, 1)
	remoteFixtureMiddleware = func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if armed.Load() && r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/execution") && reads.Add(1) == 2 {
				_, err := f.service.Project.Execution(r.Context(), client.NewKey(), f.task, api.ExecutionUpdate{
					Action: api.ExecutionSession, SessionBefore: "codex", SessionAfter: "codex concurrent-change",
				}, *f.credential.Claim())
				changeResult <- err
			}
			next.ServeHTTP(w, r)
		})
	}
	t.Cleanup(func() { remoteFixtureMiddleware = nil })
	f = setupPaneAdoption(t, "", "codex", false)
	f.rollout(t, "proven-session")
	armed.Store(true)
	code, _, diagnostics := runTestAdoption(f.task)
	select {
	case err := <-changeResult:
		testassert.NoErr(t, err)
	default:
		t.Fatal("adoption did not recheck the execution")
	}
	testassert.False(t, code == 0 || !strings.Contains(diagnostics, config.Text("launch.adopt_changed_before_marker", f.task)), "expected changed-before-marker refusal, got (%d) %q", code, diagnostics)
	f.assertMarker(t, "", false)
	state, credential := adoptionState(t, f.service, f.task)
	testassert.False(t, state.Record.Session != "codex concurrent-change" || state.Record.Status != board.ExecutionUnresolved || credential.Session != "codex", "refused adoption did not preserve the concurrent update")
}

func TestRemoteAdoptionKeepsCheckHintOnTakeoverResponse(t *testing.T) {
	var armed atomic.Bool
	var reads atomic.Int32
	remoteFixtureMiddleware = func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if armed.Load() && r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/execution") && reads.Add(1) == 2 {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusConflict)
				_ = json.NewEncoder(w).Encode(api.Error{Code: api.CodeTakenOver, Message: "another generation owns the execution"})
				return
			}
			next.ServeHTTP(w, r)
		})
	}
	t.Cleanup(func() { remoteFixtureMiddleware = nil })
	f := setupPaneAdoption(t, "", "codex", false)
	before, _ := adoptionState(t, f.service, f.task)
	f.rollout(t, "proven-session")
	armed.Store(true)
	code, out, diagnostics := runTestAdoption(f.task, "--json")
	result := testkit.UnmarshalJSON[struct{ Error api.Error }](t, []byte(diagnostics))
	testassert.False(t, code != 1 || out != "" || result.Error.Code != api.CodeTakenOver || !strings.Contains(result.Error.Message, config.Text("launch.adopt_changed_before_marker", f.task)), "adopt lost the check hint or changed the error code: (%d) %q %q", code, out, diagnostics)
	f.assertMarker(t, "", false)
	f.assertNoAdoptionWrites(t, before)
}

func TestRemoteAdoptionBindsSharedDirectoryTakeoverToItsTaskFile(t *testing.T) {
	skipOnWindows(t)
	t.Setenv(remote.EnvExecutionID, "")
	launcher := registerAdoptionProgramBackend(t)
	_, service, task, _, fakeRoot := remoteLifecycleFixture(t, "shared-directory-takeover")
	simulateLateCodexRollout(t)
	cwd, err := os.Getwd()
	testassert.NoErr(t, err)
	_, err = StartRemote("codex", launcher, task.TaskID)
	requireUnresolved(t, err)
	old := markRemoteExecutorStopped(t, service, task.TaskID)
	oldPrompt := testAdoptionLaunchPrompt(t, service, old, "start")
	oldCreated := time.Now().UTC()
	code, out, diagnostics := commandtest.Capture(func() int {
		return RunResumeRemote([]string{task.TaskID, "--agent", "codex", "--launcher", launcher, "--decision", "old executor stopped", "--message", "Take over after the stop"})
	})
	testassert.False(t, code != 3 || !strings.Contains(out+diagnostics, "started-unresolved:"), "takeover did not reach an unresolved start: (%d) %q %q", code, out, diagnostics)
	before, current := adoptionState(t, service, task.TaskID)
	currentPrompt := testAdoptionLaunchPrompt(t, service, current, "takeover")
	testassert.False(t, current.Generation != old.Generation+1 || current.Worktree != "", "the fixture did not start the next generation in the shared directory")
	writeTestRollout(t, "old-rollout", cwd, oldPrompt, oldCreated)
	code, _, diagnostics = runTestAdoption(task.TaskID)
	testassert.False(t, code == 0 || !strings.Contains(diagnostics, config.Text("launch.unmarked_executor_stop_first", current.Window)), "the old rollout was not refused: (%d) %q", code, diagnostics)
	f := paneAdoptionFixture{service: service, task: task.TaskID, cwd: cwd, credential: current,
		markerPath: filepath.Join(fakeRoot, "tmux.log.pane-session"), setOptPath: filepath.Join(fakeRoot, "tmux.log.pane-setopt")}
	f.assertMarker(t, "", false)
	f.assertNoAdoptionWrites(t, before)
	writeTestRollout(t, "current-rollout", cwd, currentPrompt, time.Now().UTC())
	code, _, diagnostics = runTestAdoption(task.TaskID)
	testassert.Eq(t, code, 0, "current rollout was not adopted: (%d) %q", code, diagnostics)
	f.assertMarker(t, "current-rollout", true)
	after, credential := adoptionState(t, service, task.TaskID)
	requireRepairedAdoption(t, service, after, credential, "current-rollout")
}

func TestRemoteAdoptionCannotUseAnotherProjectsRollout(t *testing.T) {
	skipOnWindows(t)
	t.Setenv(remote.EnvExecutionID, "")
	const slug = "same-task-across-projects"
	launcher := registerAdoptionProgramBackend(t)
	cfg, first, task, _, fakeRoot := remoteLifecycleFixture(t, slug)
	simulateLateCodexRollout(t)
	cwd, err := os.Getwd()
	testassert.NoErr(t, err)
	_, err = StartRemote("codex", launcher, task.TaskID)
	requireUnresolved(t, err)
	_, old := adoptionState(t, first, task.TaskID)
	oldPrompt := testAdoptionLaunchPrompt(t, first, old, "start")
	oldCreated := time.Now().UTC()

	// cfg carries the fixture's project policy now; the scope file changes through Update.
	cfg.Project.Name = "rebound-project"
	testassert.NoErr(t, testassert.ErrOf(config.Update(func(scope *config.Config) error { scope.Project.Name = cfg.Project.Name; return nil })))
	second, err := remote.Open(t.Context(), cfg, cwd)
	testassert.NoErr(t, err)
	next := remoteLifecycleTodo(t, second, slug)
	testassert.False(t, task.TaskID != next.TaskID || first.Info.ID == second.Info.ID, "expected the same task ID in two projects")
	_, err = StartRemote("codex", launcher, next.TaskID)
	requireUnresolved(t, err)
	before, current := adoptionState(t, second, next.TaskID)
	currentPrompt := testAdoptionLaunchPrompt(t, second, current, "start")
	testassert.False(t, current.Generation != 1 || current.Worktree != "" || currentPrompt == oldPrompt, "expected the first execution on the rebound project to have its own task file")
	f := paneAdoptionFixture{service: second, task: next.TaskID, cwd: cwd, prompt: currentPrompt, credential: current,
		markerPath: filepath.Join(fakeRoot, "tmux.log.pane-session"), setOptPath: filepath.Join(fakeRoot, "tmux.log.pane-setopt")}
	writeTestRollout(t, "other-project-rollout", cwd, oldPrompt, oldCreated)
	code, _, diagnostics := runTestAdoption(next.TaskID)
	testassert.False(t, code == 0 || !strings.Contains(diagnostics, config.Text("launch.unmarked_executor_stop_first", current.Window)), "another project's rollout was not refused: (%d) %q", code, diagnostics)
	f.assertMarker(t, "", false)
	f.assertNoAdoptionWrites(t, before)
	f.rollout(t, "rebound-project-rollout")
	code, _, diagnostics = runTestAdoption(next.TaskID)
	testassert.Eq(t, code, 0, "current project's rollout was not adopted: (%d) %q", code, diagnostics)
	f.assertMarker(t, "rebound-project-rollout", true)
	after, credential := adoptionState(t, second, next.TaskID)
	requireRepairedAdoption(t, second, after, credential, "rebound-project-rollout")
}

func testAdoptionLaunchPrompt(t *testing.T, service *remote.Session, credential remote.Credential, kind string) string {
	t.Helper()
	file, err := service.TaskLaunchFile(t.Context(), credential)
	testassert.False(t, err != nil || file == "", "launch receipt found = %v, error = %v", file != "", err)
	paths, err := currentInstallPaths()
	testassert.NoErr(t, err)
	head, err := promptHead(paths, kind, credential.TaskID, "", 0)
	testassert.NoErr(t, err)
	instruction, err := taskFileInstruction(paths, head, file)
	testassert.NoErr(t, err)
	return instruction
}

func TestRemoteAdoptionRetriesWithoutRepeatingCompletedWrites(t *testing.T) {
	t.Run("server session write failed", func(t *testing.T) {
		var refuse atomic.Bool
		observeExecutionUpdates(t, func(u api.ExecutionUpdate) bool {
			return u.Action == api.ExecutionSession && refuse.CompareAndSwap(true, false)
		})
		f := setupPaneAdoption(t, "", "codex", false)
		f.rollout(t, "retry-server")
		before, _ := adoptionState(t, f.service, f.task)
		refuse.Store(true)
		code, _, _ := runTestAdoption(f.task)
		testassert.NotEq(t, code, 0, "adopt succeeded when the server refused session repair")
		f.assertMarker(t, "retry-server", true)
		f.assertNoAdoptionWrites(t, before)
		requireRetryAdoption(t, f, "retry-server")
	})
	t.Run("local credential write failed", func(t *testing.T) {
		f := setupPaneAdoption(t, "", "codex", false)
		f.rollout(t, "retry-local")
		lock := findAdoptionCredentialLock(t, f)
		testassert.NoErr(t, os.Remove(lock))
		testassert.NoErr(t, os.Mkdir(lock, 0o700))
		code, _, _ := runTestAdoption(f.task)
		testassert.NotEq(t, code, 0, "adopt succeeded when the credential write failed")
		state, credential := adoptionState(t, f.service, f.task)
		testassert.False(t, state.Record.Session != "codex retry-local" || state.Record.Status != board.ExecutionUnresolved || credential.Session != "codex", "expected server repair without local repair or adoption")
		f.assertMarker(t, "retry-local", true)
		testassert.NoErr(t, os.Remove(lock))
		requireRetryAdoption(t, f, "retry-local")
	})
	t.Run("adopt update refused", func(t *testing.T) {
		var refuse atomic.Bool
		observeExecutionUpdates(t, func(u api.ExecutionUpdate) bool {
			return u.Action == api.ExecutionAdopt && refuse.CompareAndSwap(true, false)
		})
		f := setupPaneAdoption(t, "", "codex", false)
		f.rollout(t, "retry-adopt")
		refuse.Store(true)
		code, _, _ := runTestAdoption(f.task)
		testassert.NotEq(t, code, 0, "adopt succeeded even though the server refused it")
		state, credential := adoptionState(t, f.service, f.task)
		testassert.False(t, state.Record.Session != "codex retry-adopt" || state.Record.Status != board.ExecutionUnresolved || credential.Session != "codex retry-adopt", "expected completed session repair without adoption")
		f.assertMarker(t, "retry-adopt", true)
		requireRetryAdoption(t, f, "retry-adopt")
	})
}

func requireRetryAdoption(t *testing.T, f paneAdoptionFixture, reference string) {
	t.Helper()
	testassert.NoErr(t, os.Remove(f.setOptPath))
	code, out, diagnostics := runTestAdoption(f.task, "--json")
	want := `{"action":"adopt","task_id":"` + f.task + `"}` + "\n"
	testassert.False(t, code != 0 || out != want || diagnostics != "", "retry failed or changed JSON output: (%d) stdout=%q stderr=%q", code, out, diagnostics)
	f.assertMarker(t, reference, false)
	state, credential := adoptionState(t, f.service, f.task)
	requireRepairedAdoption(t, f.service, state, credential, reference)
}

func findAdoptionCredentialLock(t *testing.T, f paneAdoptionFixture) string {
	t.Helper()
	var lock string
	err := filepath.WalkDir(f.service.Home, func(path string, entry os.DirEntry, err error) error {
		if err == nil && entry.Name() == f.credential.ExecutionID+".lock" {
			lock = path
			return filepath.SkipAll
		}
		return err
	})
	testassert.False(t, err != nil || lock == "", "missing execution lock in the fixture: %v", err)
	return lock
}

// paneStatusBackend answers the pane reads that follow session discovery with
// a fixed result and counts them; earlier reads reach the fake tmux.
type paneStatusBackend struct {
	capsBackend
	state *paneStatusState
}

type paneStatusState struct {
	mu         sync.Mutex
	discovered bool
	reads      int
	facts      terminal.PaneFacts
	err        error
	// outlastDeadline answers only after the read context ended.
	outlastDeadline bool
}

func (b paneStatusBackend) PaneFacts(ctx context.Context, conn terminal.Conn, pane string) (terminal.PaneFacts, error) {
	s := b.state
	s.mu.Lock()
	if !s.discovered {
		s.mu.Unlock()
		return b.capsBackend.PaneFacts(ctx, conn, pane)
	}
	s.reads++
	facts, err, outlast := s.facts, s.err, s.outlastDeadline
	s.mu.Unlock()
	if outlast {
		// Like a declarative step that absorbs its timeout: wait out the
		// bound, then answer the earlier facts without an error.
		<-ctx.Done()
	}
	return facts, err
}

func (s *paneStatusState) afterDiscovery() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.reads
}

// paneStatusLaunchers makes every registration name unique: the registry
// keeps the first backend of a name, so a repeated run (go test -count=2)
// would otherwise reach the backend and state of an earlier run.
var paneStatusLaunchers atomic.Int64

// registerPaneStatusLauncher registers a launcher named after prefix over the
// fake tmux with caps and pane reads that answer facts and err once session
// discovery has run. It returns the registered name and the read state.
func registerPaneStatusLauncher(t *testing.T, prefix string, caps terminal.Capabilities, facts terminal.PaneFacts, err error) (string, *paneStatusState) {
	t.Helper()
	tmux, ok := terminal.Lookup("tmux")
	testassert.True(t, ok, "tmux backend is not registered")
	name := fmt.Sprintf("%s-%d", prefix, paneStatusLaunchers.Add(1))
	state := &paneStatusState{facts: facts, err: err}
	terminal.Register(paneStatusBackend{capsBackend: capsBackend{Backend: tmux, name: name, caps: caps}, state: state})
	return name, state
}

// missingCodexRollout stands in for a Codex that never writes its rollout:
// discovery finds nothing within a short budget and marks the end of the
// discovery on state.
type missingCodexRollout struct {
	sessionDiscoverer
	state *paneStatusState
}

func (m missingCodexRollout) Scan(sessionLaunch, map[string]struct{}) (sessionScan, error) {
	return m, nil
}

func (m missingCodexRollout) Candidates(context.Context) ([]string, error) {
	m.state.mu.Lock()
	m.state.discovered = true
	m.state.mu.Unlock()
	return nil, nil
}

func (missingCodexRollout) Wait(sessionLaunch) time.Duration     { return 10 * time.Millisecond }
func (missingCodexRollout) Interval(sessionLaunch) time.Duration { return time.Millisecond }

func failCodexDiscovery(t *testing.T, state *paneStatusState) {
	t.Helper()
	const mode = "hook:codex-rollout"
	wrapped, ok := sessionProviders[mode].(sessionDiscoverer)
	testassert.True(t, ok, "%s is not a discovering provider", mode)
	sessionProviders[mode] = missingCodexRollout{sessionDiscoverer: wrapped, state: state}
	t.Cleanup(func() { sessionProviders[mode] = wrapped })
}

// startUnresolvedCodex starts Codex on launcher until discovery fails and
// returns the unresolved reason and the reason the server recorded.
func startUnresolvedCodex(t *testing.T, launcher string, state *paneStatusState, slug string) (reason, recorded string) {
	t.Helper()
	_, session, task, _, _ := remoteLifecycleFixture(t, slug)
	failCodexDiscovery(t, state)
	_, err := StartRemote("codex", launcher, task.TaskID)
	unresolved := requireUnresolved(t, err)
	testassert.False(t, !strings.HasPrefix(err.Error(), "started-unresolved: "+task.TaskID+" ") || !strings.HasSuffix(err.Error(), " reason="+unresolved.Reason), "err=%v", err)
	record, err := session.Project.ExecutionRecord(t.Context(), task.TaskID)
	testassert.NoErr(t, err)
	testassert.Eq(t, record.Status, board.ExecutionUnresolved, "execution record status")
	return unresolved.Reason, record.Failure
}

func noRolloutReason() string {
	return config.Text("launch.the_newly_started_codex_session_has_not_appeared_yet")
}

func TestRemoteUnresolvedStartNamesABlockedPane(t *testing.T) {
	skipOnWindows(t)
	launcher, state := registerPaneStatusLauncher(t, "status-blocked", herdrCoreCaps, terminal.PaneFacts{ProgramStatus: true, AgentApp: "codex", AgentStatus: "blocked"}, nil)
	reason, recorded := startUnresolvedCodex(t, launcher, state, "status-blocked")
	suffix := config.Text("launch.unresolved_pane_status", "blocked") + config.Text("launch.unresolved_pane_blocked_hint")
	testassert.Eq(t, reason, noRolloutReason()+suffix, "reason=%q, want %q", reason, noRolloutReason()+suffix)
	testassert.Eq(t, recorded, reason, "recorded reason")
}

func TestRemoteUnresolvedStartNamesAWorkingPaneWithoutTheHint(t *testing.T) {
	skipOnWindows(t)
	launcher, state := registerPaneStatusLauncher(t, "status-working", herdrCoreCaps, terminal.PaneFacts{ProgramStatus: true, AgentApp: "codex", AgentStatus: "working"}, nil)
	reason, recorded := startUnresolvedCodex(t, launcher, state, "status-working")
	want := noRolloutReason() + config.Text("launch.unresolved_pane_status", "working")
	testassert.False(t, reason != want || recorded != want, "reason=%q recorded=%q, want %q", reason, recorded, want)
	testassert.NotContains(t, reason, config.Text("launch.unresolved_pane_blocked_hint"), "reason")
}

// A pane read that fails, finds the pane gone, or reports no status leaves
// the reason as it was without the read.
func TestRemoteUnresolvedStartKeepsTheReasonWithoutAStatus(t *testing.T) {
	skipOnWindows(t)
	for _, tc := range []struct {
		name  string
		facts terminal.PaneFacts
		err   error
	}{
		{name: "error", err: errors.New("hc is not answering")},
		{name: "gone", facts: terminal.PaneFacts{Gone: true, AgentStatus: "blocked"}},
		{name: "empty", facts: terminal.PaneFacts{ProgramStatus: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			launcher, state := registerPaneStatusLauncher(t, "status-"+tc.name, herdrCoreCaps, tc.facts, tc.err)
			reason, recorded := startUnresolvedCodex(t, launcher, state, "status-"+tc.name)
			if reason != noRolloutReason() || recorded != noRolloutReason() {
				t.Fatalf("reason=%q recorded=%q, want %q", reason, recorded, noRolloutReason())
			}
			testassert.NotEq(t, state.afterDiscovery(), 0, "the failure branch did not read the pane")
		})
	}
}

// A pane read that returns a status only after its bound ran out leaves the
// reason as it was.
func TestRemoteUnresolvedStartIgnoresAStatusReadPastItsBound(t *testing.T) {
	skipOnWindows(t)
	previous := unresolvedPaneStatusTimeout
	unresolvedPaneStatusTimeout = 20 * time.Millisecond
	t.Cleanup(func() { unresolvedPaneStatusTimeout = previous })
	launcher, state := registerPaneStatusLauncher(t, "status-expired", herdrCoreCaps, terminal.PaneFacts{ProgramStatus: true, AgentApp: "codex", AgentStatus: "blocked"}, nil)
	state.outlastDeadline = true
	reason, recorded := startUnresolvedCodex(t, launcher, state, "status-expired")
	if reason != noRolloutReason() || recorded != noRolloutReason() {
		t.Fatalf("reason=%q recorded=%q, want %q", reason, recorded, noRolloutReason())
	}
	testassert.NotEq(t, state.afterDiscovery(), 0, "the failure branch did not read the pane")
}

// A launcher without program status is never asked for the pane status.
func TestRemoteUnresolvedStartWithoutProgramStatusReadsNoStatus(t *testing.T) {
	skipOnWindows(t)
	caps := herdrCoreCaps
	caps.ProgramStatus = false
	launcher, state := registerPaneStatusLauncher(t, "status-unsupported", caps, terminal.PaneFacts{AgentStatus: "blocked"}, nil)
	reason, recorded := startUnresolvedCodex(t, launcher, state, "status-unsupported")
	if reason != noRolloutReason() || recorded != noRolloutReason() {
		t.Fatalf("reason=%q recorded=%q, want %q", reason, recorded, noRolloutReason())
	}
	testassert.Eq(t, state.afterDiscovery(), 0, "pane reads after discovery")
}

func TestUnresolvedReasonKeepsTheWholeSuffix(t *testing.T) {
	suffix := config.Text("launch.unresolved_pane_status", "blocked") + config.Text("launch.unresolved_pane_blocked_hint")
	long := strings.Repeat("界", 200)
	reason := unresolvedReason(long, suffix)
	testassert.False(t, !strings.HasSuffix(reason, unresolvedReasonEllipsis+suffix) || !utf8.ValidString(reason), "reason=%q", reason)
	testassert.False(t, len(reason) > unresolvedReasonMaxBytes+len(unresolvedReasonEllipsis), "reason has %d bytes", len(reason))
}

func TestUnresolvedPaneStatusCleansTheReportedValue(t *testing.T) {
	skipOnWindows(t)
	raw := "\x1b[31mblo\x07cked\x00" + strings.Repeat("状态", 20)
	launcher, state := registerPaneStatusLauncher(t, "status-dirty", herdrCoreCaps, terminal.PaneFacts{ProgramStatus: true, AgentStatus: raw}, nil)
	state.discovered = true
	suffix := unresolvedPaneStatus(LaunchPlan{Launcher: launcher}, "%1")
	prefix, _, _ := strings.Cut(config.Text("launch.unresolved_pane_status", "\x00"), "\x00")
	status, ok := strings.CutPrefix(suffix, prefix)
	testassert.False(t, !ok || !strings.HasPrefix(status, "blocked状态") || len(status) > unresolvedPaneStatusMaxBytes || !utf8.ValidString(status), "suffix=%q status=%q", suffix, status)
	for _, r := range status {
		testassert.False(t, r < 0x20 || r == 0x7f, "status=%q keeps a control character", status)
	}
	testassert.NotContains(t, suffix, config.Text("launch.unresolved_pane_blocked_hint"), "suffix")
}

func TestUnresolvedPaneStatusTimeoutStaysWithinTheProbeBudget(t *testing.T) {
	testassert.False(t, unresolvedPaneStatusTimeout <= 0 || unresolvedPaneStatusTimeout > probe.DefaultCommandTimeout, "timeout=%v, probe budget=%v", unresolvedPaneStatusTimeout, probe.DefaultCommandTimeout)
}

func TestRejectedPanePromptGuidanceSurvivesBlockedSuffix(t *testing.T) {
	t.Cleanup(func() { config.ApplyLanguageArgument([]string{"kander", "--lang", "cn"}) })
	for _, tc := range []struct {
		lang     string
		guidance string
		limit    int
	}{
		{"en", "If the agent's pane was kept, answer the dialog there and follow the next steps printed.", 203},
		{"cn", "pane 保留时，在 pane 中回答对话框，再按输出的下一步处理。", 225},
		{"ja", "pane が残っていればそこでダイアログに答え、次の手順に従ってください。", 164},
	} {
		t.Run(tc.lang, func(t *testing.T) {
			config.ApplyLanguageArgument([]string{"kander", "--lang", tc.lang})
			message := config.Text("launch.pane_prompt_rejected", strings.Repeat("e", 400), strings.Repeat("p", 400))
			suffix := config.Text("launch.unresolved_pane_status", "blocked") + config.Text("launch.unresolved_pane_blocked_hint")
			reason := unresolvedReason(message, suffix)
			testassert.False(t, !strings.Contains(reason, tc.guidance) || strings.Contains(reason, "kander start") || !strings.HasSuffix(reason, suffix), "reason=%q", reason)
			end := strings.Index(message, tc.guidance) + len(tc.guidance)
			testassert.False(t, end > tc.limit, "guidance ends at byte %d, limit %d", end, tc.limit)
		})
	}
}
