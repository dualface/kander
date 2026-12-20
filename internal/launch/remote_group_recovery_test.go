package launch

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/terminal"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
	"github.com/dualface/kander/v2/internal/version"
)

type projectKeyBackend struct {
	terminal.Backend
	mu       sync.Mutex
	prepared []recordedPrepare
	created  []recordedCreate
}

type recordedPrepare struct {
	project string
	target  terminal.Target
}

type recordedCreate struct {
	project string
	session string
	cwd     string
}

func (b *projectKeyBackend) Name() string { return "tmux-session-project-key-test" }

func (b *projectKeyBackend) AutoDetect(func(string) string) bool { return false }

func (b *projectKeyBackend) ParseAddress(value string) (terminal.Address, bool) {
	rest, ok := strings.CutPrefix(value, b.Name()+":")
	if !ok {
		return terminal.Address{}, false
	}
	return b.Backend.ParseAddress("tmux-session:" + rest)
}

func (b *projectKeyBackend) ParseFocusAddress(fields []string) (terminal.Address, bool) {
	if len(fields) == 0 || fields[0] != b.Name() {
		return terminal.Address{}, false
	}
	return b.Backend.ParseFocusAddress(append([]string{"tmux-session"}, fields[1:]...))
}

func (b *projectKeyBackend) Prepare(req terminal.PrepareRequest) (terminal.Target, error) {
	target, err := b.Backend.Prepare(req)
	if err == nil {
		b.mu.Lock()
		b.prepared = append(b.prepared, recordedPrepare{project: req.Project, target: target})
		b.mu.Unlock()
	}
	return target, err
}

func (b *projectKeyBackend) CreateContainer(conn terminal.Conn, target terminal.Target, cwd, label string) (terminal.Address, error) {
	b.mu.Lock()
	b.created = append(b.created, recordedCreate{project: target.Project, session: target.Session, cwd: cwd})
	b.mu.Unlock()
	return b.Backend.CreateContainer(conn, target, cwd, label)
}

func (b *projectKeyBackend) reset() {
	b.mu.Lock()
	b.prepared = nil
	b.created = nil
	b.mu.Unlock()
}

var projectKeyProbe = &projectKeyBackend{}

func useProjectKeyBackend(t *testing.T) *projectKeyBackend {
	t.Helper()
	backend, ok := terminal.Lookup("tmux-session")
	testassert.True(t, ok, "tmux-session backend missing")
	projectKeyProbe.mu.Lock()
	projectKeyProbe.Backend = backend
	projectKeyProbe.prepared = nil
	projectKeyProbe.created = nil
	projectKeyProbe.mu.Unlock()
	terminal.Register(projectKeyProbe)
	return projectKeyProbe
}

func TestRemoteStartUsesProjectDirForSessionKeyAndWorktreeForCWD(t *testing.T) {
	skipOnWindows(t)
	isolateExecutionDirTest(t)
	session, first, _ := remoteGitFixture(t, "project-key-first")
	terminal.ReloadDefinitions()
	probe := useProjectKeyBackend(t)

	checkout, err := os.Getwd()
	testassert.NoErr(t, err)
	projectDir := realDir(t, checkout)
	wantSession := "kb-" + terminal.ProjectKey(projectDir)

	firstWorktree := taskWorktreePath(t, first.TaskID, "g1")
	t.Setenv("KANBAN_LAUNCH_CWD", firstWorktree)
	enterSubdirectory(t, checkout)
	testassert.NoErr(t, testassert.ErrOf(StartRemote("claude", probe.Name(), first.TaskID)))
	testassert.False(t, len(probe.prepared) < 2, "prepared calls = %d, want at least 2 (pre-claim and post-worktree)", len(probe.prepared))
	for i, call := range probe.prepared {
		testassert.Eq(t, realDir(t, call.project), projectDir, "first card prepare[%d].project = %q, want project dir %q", i, call.project, projectDir)
		testassert.Eq(t, call.target.Session, wantSession, "first card prepare[%d].session = %q, want %q", i, call.target.Session, wantSession)
	}
	testassert.Eq(t, len(probe.created), 1, "first card CreateContainer calls")
	testassert.Eq(t, realDir(t, probe.created[0].cwd), realDir(t, firstWorktree), "first card CreateContainer cwd")
	testassert.Eq(t, probe.created[0].session, wantSession, "first card CreateContainer session")
	firstSession := probe.created[0].session

	probe.reset()
	second := remoteLifecycleTodo(t, session, "project-key-second")
	secondWorktree := taskWorktreePath(t, second.TaskID, "g1")
	t.Setenv("KANBAN_LAUNCH_CWD", secondWorktree)
	testassert.NoErr(t, testassert.ErrOf(StartRemote("claude", probe.Name(), second.TaskID)))
	testassert.False(t, len(probe.prepared) < 2, "second card prepared calls = %d, want at least 2", len(probe.prepared))
	for i, call := range probe.prepared {
		testassert.Eq(t, realDir(t, call.project), projectDir, "second card prepare[%d].project = %q, want project dir %q", i, call.project, projectDir)
	}
	testassert.Eq(t, len(probe.created), 1, "second card CreateContainer calls")
	testassert.Eq(t, realDir(t, probe.created[0].cwd), realDir(t, secondWorktree), "second card CreateContainer cwd")
	testassert.Eq(t, probe.created[0].session, firstSession, "second card session")
}

func TestRemoteNativeResumeUsesProjectDirForSessionKey(t *testing.T) {
	skipOnWindows(t)
	isolateExecutionDirTest(t)
	session, card, _ := remoteGitFixture(t, "project-key-native-resume")
	terminal.ReloadDefinitions()
	probe := useProjectKeyBackend(t)

	checkout, err := os.Getwd()
	testassert.NoErr(t, err)
	projectDir := realDir(t, checkout)
	wantSession := "kb-" + terminal.ProjectKey(projectDir)

	worktreeG1 := taskWorktreePath(t, card.TaskID, "g1")
	t.Setenv("KANBAN_LAUNCH_CWD", worktreeG1)
	testassert.NoErr(t, testassert.ErrOf(StartRemote("claude", probe.Name(), card.TaskID)))
	markRemoteExecutorStopped(t, session, card.TaskID)

	probe.reset()
	worktreeG2 := taskWorktreePath(t, card.TaskID, "g2")
	t.Setenv("KANBAN_LAUNCH_CWD", worktreeG2)
	testassert.NoErr(t, testassert.ErrOf(ResumeRemote("claude", probe.Name(), card.TaskID, "Continue work", "user-approved", "", true)))
	testassert.False(t, len(probe.prepared) < 2, "native resume prepared calls = %d, want at least 2", len(probe.prepared))
	for i, call := range probe.prepared {
		testassert.Eq(t, realDir(t, call.project), projectDir, "native resume prepare[%d].project = %q, want project dir %q", i, call.project, projectDir)
		testassert.Eq(t, call.target.Session, wantSession, "native resume prepare[%d].session = %q, want %q", i, call.target.Session, wantSession)
	}
	testassert.Eq(t, len(probe.created), 1, "native resume CreateContainer calls")
	testassert.Eq(t, realDir(t, probe.created[0].cwd), realDir(t, worktreeG2), "native resume CreateContainer cwd")
	testassert.Eq(t, probe.created[0].session, wantSession, "native resume CreateContainer session")
}

func TestRemoteResultLaunchUsesFrozenCardAndPreservesUnknownTaskFile(t *testing.T) {
	testkit.SkipOnWindows(t, "POSIX terminal fixture")
	root, _, _ := setupBoard(t)
	request := triageRequest(t, root)
	request.ResultSync, request.CardID, request.Agent, request.Launcher = true, "20261112-result-source-task", "claude", "tmux"
	request.CardSnapshot = &board.TaskSummary{TaskID: request.CardID, State: "done", Document: "# Result evidence\n\n- LANGUAGE: ja\n\n## SUMMARY\n\nCompleted.\n"}
	session := &remote.Session{Home: t.TempDir(), ServerURL: "http://127.0.0.1:1", Info: api.Project{ID: "p-result-action"}}
	journal, _, err := session.BeginAction("issue-result-start", "frozen-result-source")
	testassert.NoErr(t, err)
	defer journal.Close()
	request.Action = journal
	t.Setenv("KANBAN_TMUX_RESPAWN_FAIL", "1")
	t.Setenv(remote.EnvExecutionID, "predecessor-execution")
	t.Setenv(remote.EnvCoordinatorExecutionID, "predecessor-coordinator")
	testassert.Err(t, testassert.ErrOf(StartTriage(request)), "terminal failure was not reported")
	testassert.NotEq(t, journal.Value.Window, "", "unknown result launch lost its created scene address")
	testassert.NotEq(t, journal.Value.TaskFile, "", "no retained task file identity")
	t.Cleanup(func() { _ = os.Remove(journal.Value.TaskFile) })
	body := []byte(testkit.ReadFile(t, journal.Value.TaskFile))
	testassert.Contains(t, string(body), "ja", "frozen card language was not used")
	before := []byte(testkit.ReadFile(t, os.Getenv("KANBAN_TMUX_LOG")))
	testassert.Err(t, testassert.ErrOf(StartTriage(request)), "unknown result launch was repeated")
	after, err := os.ReadFile(os.Getenv("KANBAN_TMUX_LOG"))
	testassert.False(t, err != nil || string(after) != string(before), "recovery attempted another terminal operation")
	command := lastCommand(t, root)
	assertTaskLanguage(t, command, journal.Value.TaskFile, "ja")
	testassert.Contains(t, command, remote.EnvExecutionID+"="+journal.Value.ExecutionID, "result session inherited task authority")
}

func TestRemoteResultForegroundRetainsProcessIdentityAndClearsInheritedRole(t *testing.T) {
	testkit.SkipOnWindows(t, "POSIX agent script")
	root, _, bin := setupBoard(t)
	request := triageRequest(t, root)
	request.ResultSync, request.CardID, request.Agent, request.Launcher = true, "20261112-foreground-result-task", "claude", "foreground"
	request.CardSnapshot = &board.TaskSummary{TaskID: request.CardID, State: "done", Document: "# Completed\n\n- LANGUAGE: en\n\n## SUMMARY\n\nCompleted.\n"}
	envFile := filepath.Join(t.TempDir(), "result-environment")
	t.Setenv("KANDER_TEST_RESULT_ENV", envFile)
	t.Setenv(remote.EnvExecutionID, "old-task-execution")
	t.Setenv(remote.EnvCoordinatorExecutionID, "old-coordinator")
	script := `#!/bin/sh
if [ "$1" = "--version" ]; then printf 'claude fixture\n'; exit 0; fi
printf '%s|%s' "$KANDER_EXECUTION_ID" "$KANDER_COORDINATOR_EXECUTION_ID" > "$KANDER_TEST_RESULT_ENV"
sleep 0.3
`
	foregroundClaude(t, bin, script)
	session := &remote.Session{Home: t.TempDir(), ServerURL: "http://127.0.0.1:1", Info: api.Project{ID: "p-result-process"}}
	journal, _, err := session.BeginAction("issue-result-start", "native-result-source")
	testassert.NoErr(t, err)
	defer journal.Close()
	request.Action = journal
	testassert.NoErr(t, testassert.ErrOf(StartTriage(request)))
	t.Cleanup(func() { _ = os.Remove(journal.Value.TaskFile) })
	testassert.False(t, journal.Value.AgentPID <= 0 || journal.Value.AgentStart == "" || journal.Value.BootID == "", "missing native process identity: %+v", journal.Value)
	data, err := os.ReadFile(envFile)
	testassert.False(t, err != nil || string(data) != journal.Value.ExecutionID+"|", "inherited execution authority: %q %v", data, err)
}

func TestRemoteStartAndPreviewSizeFallback(t *testing.T) {
	t.Setenv(remote.EnvClientHome, filepath.Join(t.TempDir(), "client"))
	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))
	t.Chdir(t.TempDir())

	binDir := t.TempDir()
	for _, name := range []string{"claude", "codex"} {
		file := filepath.Join(binDir, name)
		content := "#!/bin/sh\nexit 0\n"
		if runtime.GOOS == "windows" {
			file += ".cmd"
			content = "@echo off\r\nexit /b 0\r\n"
		}
		testassert.NoErr(t, os.WriteFile(file, []byte(content), 0o755))
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	const name = "launch-size"
	id := api.ProjectID(name)
	claimCalled := false
	cardTexts := map[string]string{
		"20261208-nosize-task":  "# Missing size\n\n- TYPE: Chore\n- LANGUAGE: en\n",
		"20261208-badsize-task": "# Invalid size\n\n- TYPE: Chore\n- SIZE: huge\n- LANGUAGE: en\n",
	}
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/v1/version":
			_ = json.NewEncoder(w).Encode(api.VersionInfo{Protocol: api.ProtocolVersion, MinProtocol: api.MinProtocolVersion, ServerVersion: version.String()})
		case r.URL.Path == "/api/v1/projects":
			_ = json.NewEncoder(w).Encode(api.Project{ID: id, Name: name})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/projects/"+id+"/tasks/20261208-badsize-task/claim":
			claimCalled = true
			w.WriteHeader(http.StatusInternalServerError)
		default:
			for tid, text := range cardTexts {
				if r.URL.Path == "/api/v1/projects/"+id+"/tasks/"+tid {
					_ = json.NewEncoder(w).Encode(api.Task{TaskID: tid, State: "todo", Revision: 1, Text: text})
					return
				}
			}
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(hs.Close)

	cfg := config.DefaultConfig()
	cfg.Language = "en"
	cfg.Launcher = "foreground"
	cfg.KanbanAgent = "claude"
	cfg.KanbanAgents = map[string]string{"routine": "claude", "standard": "claude", "hard": "claude", "frontier": "claude"}
	cfg.Server.URL, cfg.Project.Name = hs.URL, name
	testassert.NoErr(t, testassert.ErrOf(config.Save(cfg)))

	session, err := remote.Open(context.Background(), cfg, "")
	testassert.NoErr(t, err)

	preview, err := PreviewRemoteStart(context.Background(), session, "20261208-nosize-task")
	testassert.NoErr(t, err, "PreviewRemoteStart missing SIZE")
	testassert.Eq(t, preview.Size, "large", "PreviewRemoteStart missing SIZE")

	if _, err := PreviewRemoteStart(context.Background(), session, "20261208-badsize-task"); err == nil {
		t.Fatal("PreviewRemoteStart invalid SIZE should fail")
	} else {
		var berr *board.Error
		testassert.False(t, !errors.As(err, &berr) || berr.Code != "board.size_invalid", "PreviewRemoteStart invalid SIZE err = %v, want board.size_invalid", err)
	}

	_, err = StartRemote("", "foreground", "20261208-badsize-task")
	var berr *board.Error
	testassert.False(t, !errors.As(err, &berr) || berr.Code != "board.size_invalid", "StartRemote invalid SIZE err = %v, want board.size_invalid", err)
	testassert.False(t, claimCalled, "StartRemote should fail with board.size_invalid before claiming")
}

func TestRemoteStartRefusesUnknownAgents(t *testing.T) {
	skipOnWindows(t)
	cfg, direct, task, _, _ := remoteLifecycleFixture(t, "remote-unavailable-agent")
	log := os.Getenv("KANBAN_TMUX_LOG")
	before, _ := os.ReadFile(log)
	for _, agent := range []string{"futureagent", "newagent"} {
		_, err := StartRemote(agent, "tmux", task.TaskID)
		testassert.Err(t, err, "%s: start succeeded", agent)
		testassert.Eq(t, err.Error(), unavailableAgentError(cfg, agent).Error())
		testassert.Contains(t, err.Error(), agent)
		testassert.NotContains(t, err.Error(), "Unsupported Agent", "%s: the generic refusal text leaked: %v", agent, err)
	}
	after, _ := os.ReadFile(log)
	testassert.Eq(t, string(before), string(after), "a refused start touched a terminal")
	current, err := direct.Project.Show(t.Context(), task.TaskID)
	testassert.False(t, err != nil || current.State != "todo" || current.Claim != nil, "a refused start changed the card: %+v %v", current, err)
}

func TestKanbanRulesKeepArgvPromisesAndDocumentPane(t *testing.T) {
	_, file, _, ok := runtime.Caller(0)
	testassert.True(t, ok, "caller")

	var text string
	for _, name := range []string{"KANDER-KANBAN-RULES.md", "snippets/commands/start.md", "snippets/execute-single.md"} {
		data := []byte(testkit.ReadFile(t, filepath.Join(filepath.Dir(file), "..", "..", "rules", filepath.FromSlash(name))))
		text += string(data) + "\n"
	}
	for _, keep := range []string{
		"Templates replace `{model}`, `{effort}`, `{session}` within argv elements; Kander appends the prompt last. No shell interpolation is used.",
		"The agent command line receives only one instruction containing that absolute path.",
		"The temporary task file of `start` contains only the task ID and fixed requirements; the agent command line receives only one instruction to read that file.",
		"herdr counts as started once `pane run` and any required exact-session discovery succeed; Codex discovers the unique task-bound rollout created after the launch began and persists its ID before best-effort reporting; an agent declaring `session.file` gets no proactive session identity report — its own integration reports the path-kind identity — while for other agents the subsequent session identity report and read-back are best-effort, failures only warn and do not enter the `LaunchFailure` tab close and card rollback path.",
		"tmux/tmux-session count as started only after session discovery and pane marker write succeed.",
	} {
		testassert.Contains(t, text, keep, "missing argv promise")
	}
	for _, added := range []string{
		"When `prompt_delivery.mode` is `pane`, the prompt is not appended to argv",
		"An agent whose `prompt_delivery.mode` is `pane` is rejected before claiming when the resolved launcher is `foreground` or `console`",
		"When `prompt_delivery.mode` is `pane`, herdr also requires prompt delivery to succeed.",
		"When `prompt_delivery.mode` is `pane`, tmux/tmux-session count as started only after prompt delivery succeeds and session discovery and pane marker write succeed.",
		"`blocked` match, prompt-delivery rejection, or ready timeout",
	} {
		testassert.Contains(t, text, added, "missing pane clause")
	}
}
