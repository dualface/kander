package tui

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/install"
	"github.com/dualface/kander/v2/internal/install/installtest"
	"github.com/dualface/kander/v2/internal/issue"
	"github.com/dualface/kander/v2/internal/launch"
	"github.com/dualface/kander/v2/internal/menu"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/server"
	"github.com/dualface/kander/v2/internal/testassert"
)

// stubStartupInstall makes the startup install check of Run decide check, so a test decides
// whether the install flow runs; the flow itself answers confirmed.
func stubStartupInstall(t *testing.T, check menu.StartupInstall, confirmed bool) *int {
	t.Helper()
	runs := new(int)
	oldCheck, oldRun := checkStartupInstall, runStartupInstall
	checkStartupInstall = func() menu.StartupInstall { return check }
	runStartupInstall = func() bool { *runs++; return confirmed }
	t.Cleanup(func() { checkStartupInstall, runStartupInstall = oldCheck, oldRun })
	return runs
}

// stampStartupVersion makes the startup install check find nothing to do, so Run opens the board
// directly, matching the behavior these tests assert.
func stampStartupVersion(t *testing.T) {
	t.Helper()
	stubStartupInstall(t, menu.StartupInstall{}, false)
}

// stubDoctorAck replaces the Enter wait so a TTY-backed test run never blocks
// on os.Stdin; the real doctor still runs where the test needs it.
func stubDoctorAck(t *testing.T) {
	t.Helper()
	old := confirmDoctorContinue
	confirmDoctorContinue = func() {}
	t.Cleanup(func() { confirmDoctorContinue = old })
}

func TestPostInstallOpensInterfaceWithoutBoard(t *testing.T) {
	preserveLanguageSelection(t)
	previousCheck := checkStartupCopy
	checkStartupCopy = func() (bool, int) { t.Fatal("post-install startup repeated PATH confirmation"); return true, 1 }
	t.Cleanup(func() { checkStartupCopy = previousCheck })
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	installtest.IsolateAgentConfigEnv(t)
	t.Setenv(config.EnvLang, "cn")
	t.Setenv(install.EnvSkipInstall, "1")
	_ = os.Unsetenv(board.EnvBoardDir)
	stampStartupVersion(t)

	cfgPath := filepath.Join(home, ".config", "kander", "config.json")
	testassert.NoErr(t, os.MkdirAll(filepath.Dir(cfgPath), 0o755))
	t.Setenv(config.EnvConfig, cfgPath)
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	cfg.Language = "cn"
	payload, err := json.Marshal(cfg)
	testassert.NoErr(t, err)
	testassert.NoErr(t, os.WriteFile(cfgPath, payload, 0o600))
	config.ApplyLanguageArgument(nil)
	config.BindConfigLanguage(nil)

	cwd := t.TempDir()
	t.Chdir(cwd)

	t.Setenv(install.EnvPostInstall, "1")
	origTTY := isInteractiveTerminal
	isInteractiveTerminal = func() bool { return true }
	t.Cleanup(func() { isInteractiveTerminal = origTTY })

	var captured *App
	origRun := runBoardTUI
	runBoardTUI = func(app *App) error {
		captured = app
		return nil
	}
	t.Cleanup(func() { runBoardTUI = origRun })

	bindStartupService(t)
	testassert.Eq(t, Run(), 0, "Run exit")
	testassert.Eq(t, os.Getenv(install.EnvPostInstall), "", "KANDER_POST_INSTALL should be cleared before any child can inherit it")
	testassert.False(t, captured == nil || captured.Options == nil, "expected options panel")
	testassert.False(t, captured.Options.initial != sectionInterface && captured.Options.current != sectionInterface, "want interface section, initial=%q current=%q", captured.Options.initial, captured.Options.current)
	testassert.False(t, captured.shouldShowWelcome(), "welcome must wait until the first-launch options close")
	captured.Options.close()
	testassert.Nil(t, captured.Options, "options close failed")
	testassert.True(t, captured.shouldShowWelcome(), "empty board should show welcome after options close")
}

// TestPostInstallFirstLaunchCreatesConfigInInstallLanguage covers a fresh install:
// the handoff carries the wizard language only as KANDER_LANG, and the config
// doctor creates must still use it without leaving a CLI override behind.
// A process started by the install handoff runs neither the startup install check nor the
// first-launch doctor: the install steps just ran.
func TestPostInstallSkipsStartupInstallAndDoctor(t *testing.T) {
	startupGateTestEnv(t)
	t.Setenv(install.EnvPostInstall, "1")
	old := checkStartupInstall
	checkStartupInstall = func() menu.StartupInstall {
		t.Fatal("the post-install start ran the startup install check")
		return menu.StartupInstall{}
	}
	t.Cleanup(func() { checkStartupInstall = old })
	oldDoctor := runStartupDoctor
	runStartupDoctor = func() { t.Fatal("the post-install start ran the first-launch doctor") }
	t.Cleanup(func() { runStartupDoctor = oldDoctor })
	bindStartupService(t)
	testassert.Eq(t, Run(), 0, "Run exit")
}

// TestMissingConfigOpensInterfaceWithoutWizard covers a bare first launch with no
// scope config: skip the install wizard and PATH copy prompt, tolerate a missing
// board, run doctor, and open the interface options section.
func TestMissingConfigOpensInterfaceWithoutWizard(t *testing.T) {
	previousCheck := checkStartupCopy
	checkStartupCopy = func() (bool, int) {
		t.Fatal("missing-config startup must not offer PATH confirmation")
		return true, 1
	}
	t.Cleanup(func() { checkStartupCopy = previousCheck })

	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	installtest.IsolateAgentConfigEnv(t)
	t.Setenv("PATH", t.TempDir())
	t.Setenv(config.EnvLang, "cn")
	_ = os.Unsetenv(install.EnvSkipInstall)
	_ = os.Unsetenv(install.EnvPostInstall)
	_ = os.Unsetenv(board.EnvBoardDir)

	cfgPath := filepath.Join(home, ".config", "kander", "config.json")
	t.Setenv(config.EnvConfig, cfgPath)
	config.ApplyLanguageArgument(nil)
	config.BindConfigLanguage(nil)
	t.Cleanup(func() { config.BindConfigLanguage(nil) })
	t.Chdir(t.TempDir())
	stubDoctorAck(t)

	origTTY := isInteractiveTerminal
	isInteractiveTerminal = func() bool { return true }
	t.Cleanup(func() { isInteractiveTerminal = origTTY })

	var captured *App
	origRun := runBoardTUI
	runBoardTUI = func(app *App) error {
		captured = app
		return nil
	}
	t.Cleanup(func() { runBoardTUI = origRun })

	bindStartupService(t)
	testassert.Eq(t, Run(), 0, "Run exit")
	testassert.NoErr(t, testassert.ErrOf(os.Stat(cfgPath)), "doctor should create config")
	testassert.False(t, captured == nil || captured.Options == nil, "expected options panel")
	testassert.False(t, captured.Options.initial != sectionInterface && captured.Options.current != sectionInterface, "want interface section, initial=%q current=%q", captured.Options.initial, captured.Options.current)
	testassert.False(t, captured.shouldShowWelcome(), "welcome must wait until the missing-config options close")
	captured.Options.close()
	testassert.True(t, captured.shouldShowWelcome(), "empty board should show welcome after options close")
}

// TestExistingConfigWithEmptyServiceShowsWelcome covers a normal launch with a
// scope config already present but no kanban/ in the CWD: the TUI must still
// start and show the empty-board welcome instead of exiting.
func TestExistingConfigWithEmptyServiceShowsWelcome(t *testing.T) {
	preserveLanguageSelection(t)
	previousCheck := checkStartupCopy
	checkStartupCopy = func() (bool, int) { return false, 0 }
	t.Cleanup(func() { checkStartupCopy = previousCheck })

	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	installtest.IsolateAgentConfigEnv(t)
	t.Setenv(config.EnvLang, "cn")
	t.Setenv(install.EnvSkipInstall, "1")
	_ = os.Unsetenv(install.EnvPostInstall)
	_ = os.Unsetenv(board.EnvBoardDir)

	cfgPath := filepath.Join(home, ".config", "kander", "config.json")
	testassert.NoErr(t, os.MkdirAll(filepath.Dir(cfgPath), 0o755))
	t.Setenv(config.EnvConfig, cfgPath)
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	cfg.Language = "cn"
	payload, err := json.Marshal(cfg)
	testassert.NoErr(t, err)
	testassert.NoErr(t, os.WriteFile(cfgPath, payload, 0o600))
	config.ApplyLanguageArgument(nil)
	config.BindConfigLanguage(nil)
	stampStartupVersion(t)

	t.Chdir(t.TempDir())

	origTTY := isInteractiveTerminal
	isInteractiveTerminal = func() bool { return true }
	t.Cleanup(func() { isInteractiveTerminal = origTTY })

	var captured *App
	origRun := runBoardTUI
	runBoardTUI = func(app *App) error {
		captured = app
		return nil
	}
	t.Cleanup(func() { runBoardTUI = origRun })

	bindStartupService(t)
	testassert.Eq(t, Run(), 0, "Run exit")
	testassert.NotNil(t, captured, "expected board app")
	testassert.Nil(t, captured.Options, "existing config must not auto-open options")
	testassert.True(t, captured.shouldShowWelcome(), "missing board with an existing config should show welcome")
	testassert.False(t, captured.StartChat == nil || !strings.HasPrefix(captured.boardRoot, "kander-server:"), "an empty service project must remain bound without a local board")
	captured.HandleKey("c")
	testassert.NotNil(t, captured.Chat, "c must open chat without offering local board initialization")
	testassert.Err(t, testassert.ErrOf(captured.GetTask("any")), "detail lookup must refuse without a board")
}

// TestExistingConfigDoesNotOpenOptions keeps the normal board entry when a scope
// config already exists and this is not a post-install handoff.
func TestExistingConfigDoesNotOpenOptions(t *testing.T) {
	preserveLanguageSelection(t)
	previousCheck := checkStartupCopy
	checkStartupCopy = func() (bool, int) { return false, 0 }
	t.Cleanup(func() { checkStartupCopy = previousCheck })

	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	installtest.IsolateAgentConfigEnv(t)
	t.Setenv(config.EnvLang, "cn")
	t.Setenv(install.EnvSkipInstall, "1")
	_ = os.Unsetenv(install.EnvPostInstall)
	_ = os.Unsetenv(board.EnvBoardDir)

	cfgPath := filepath.Join(home, ".config", "kander", "config.json")
	testassert.NoErr(t, os.MkdirAll(filepath.Dir(cfgPath), 0o755))
	t.Setenv(config.EnvConfig, cfgPath)
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	cfg.Language = "cn"
	payload, err := json.Marshal(cfg)
	testassert.NoErr(t, err)
	testassert.NoErr(t, os.WriteFile(cfgPath, payload, 0o600))
	config.ApplyLanguageArgument(nil)
	config.BindConfigLanguage(nil)
	stampStartupVersion(t)

	cwd := t.TempDir()
	t.Chdir(cwd)
	if _, err := os.Lstat(filepath.Join(cwd, "kanban")); !os.IsNotExist(err) {
		t.Fatal("fixture unexpectedly has a local board")
	}

	origTTY := isInteractiveTerminal
	isInteractiveTerminal = func() bool { return true }
	t.Cleanup(func() { isInteractiveTerminal = origTTY })

	var captured *App
	origRun := runBoardTUI
	runBoardTUI = func(app *App) error {
		captured = app
		return nil
	}
	t.Cleanup(func() { runBoardTUI = origRun })

	bindStartupService(t)
	testassert.Eq(t, Run(), 0, "Run exit")
	testassert.NotNil(t, captured, "expected board app")
	testassert.Nil(t, captured.Options, "existing config must not auto-open options")
	testassert.True(t, captured.shouldShowWelcome(), "empty board with an existing config should show welcome")
}

// startupGateTestEnv builds the common fixture: temp HOME, an existing config,
// interactive TTY stubs, and stubbed doctor/ack hooks. It returns flags recording
// whether the startup doctor and the report acknowledgement ran.
func startupGateTestEnv(t *testing.T) (doctorRan, ackRan *bool) {
	t.Helper()
	preserveLanguageSelection(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	installtest.IsolateAgentConfigEnv(t)
	t.Setenv(install.EnvSkipInstall, "1")
	_ = os.Unsetenv(board.EnvBoardDir)
	cfgPath := filepath.Join(home, ".config", "kander", "config.json")
	testassert.NoErr(t, os.MkdirAll(filepath.Dir(cfgPath), 0o755))
	t.Setenv(config.EnvConfig, cfgPath)
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	payload, err := json.Marshal(cfg)
	testassert.NoErr(t, err)
	testassert.NoErr(t, os.WriteFile(cfgPath, payload, 0o600))
	config.ApplyLanguageArgument(nil)
	config.BindConfigLanguage(nil)
	t.Chdir(t.TempDir())

	origTTY := isInteractiveTerminal
	isInteractiveTerminal = func() bool { return true }
	t.Cleanup(func() { isInteractiveTerminal = origTTY })
	origRun := runBoardTUI
	runBoardTUI = func(*App) error { return nil }
	t.Cleanup(func() { runBoardTUI = origRun })

	doctorRan, ackRan = new(bool), new(bool)
	origDoctor := runStartupDoctor
	runStartupDoctor = func() { *doctorRan = true }
	t.Cleanup(func() { runStartupDoctor = origDoctor })
	origAck := confirmDoctorContinue
	confirmDoctorContinue = func() { *ackRan = true }
	t.Cleanup(func() { confirmDoctorContinue = origAck })
	return doctorRan, ackRan
}

// The install flow runs when the startup check enters it, and the board opens afterwards whether
// the person confirmed or cancelled; the report waits for the acknowledgement only after a
// confirmed install. A binary that is not the global entry only reports the version mismatch.
func TestStartupInstallRunsTheFlowAndOpensTheBoard(t *testing.T) {
	for _, tc := range []struct {
		name      string
		check     menu.StartupInstall
		confirmed bool
		runs      int
		ack       bool
	}{
		{"steps pending, confirmed", menu.StartupInstall{Enter: true, StepsPending: true}, true, 1, true},
		{"cancelled", menu.StartupInstall{Enter: true, NoServices: true}, false, 1, false},
		{"nothing to do", menu.StartupInstall{}, false, 0, false},
		{"not the global entry", menu.StartupInstall{NotGlobalEntry: true}, false, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doctorRan, ackRan := startupGateTestEnv(t)
			runs := stubStartupInstall(t, tc.check, tc.confirmed)
			refreshed := false
			old := refreshForVersion
			refreshForVersion = func() menu.VersionRefresh { refreshed = true; return menu.VersionRefresh{} }
			t.Cleanup(func() { refreshForVersion = old })
			opened := false
			runBoardTUI = func(*App) error { opened = true; return nil }
			bindStartupService(t)
			testassert.Eq(t, Run(), 0, "Run exit")
			if *runs != tc.runs || *ackRan != tc.ack || *doctorRan || !opened {
				t.Fatalf("runs=%d ack=%v doctor=%v opened=%v", *runs, *ackRan, *doctorRan, opened)
			}
			testassert.Eq(t, refreshed, tc.check.NotGlobalEntry, "version refresh reported=%v", refreshed)
		})
	}
}

func TestUnconfiguredTUIDoesNotOpenLocalBoard(t *testing.T) {
	startupGateTestEnv(t)
	stampStartupVersion(t)
	root := filepath.Join(t.TempDir(), "forbidden-board")
	t.Setenv(board.EnvBoardDir, root)
	called := false
	old := runBoardTUI
	runBoardTUI = func(*App) error { called = true; return nil }
	t.Cleanup(func() { runBoardTUI = old })
	if code := Run(); code == 0 || called {
		t.Fatal("unconfigured TUI opened a board")
	}
	if _, err := os.Lstat(root); !os.IsNotExist(err) {
		t.Fatal("unconfigured TUI used KANBAN_DIR")
	}
}

func TestRemoteBoardReadsAndActionsWithoutLocalBoard(t *testing.T) {
	store, err := server.Open(server.Options{DataDir: t.TempDir(), Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	testassert.NoErr(t, err)
	t.Cleanup(func() { _ = store.Close() })
	httpServer := httptest.NewServer(store.Handler())
	t.Cleanup(httpServer.Close)
	cli, err := client.New(httpServer.URL, "test-host")
	testassert.NoErr(t, err)
	cli.Retries = 0
	project, err := cli.Register(t.Context(), "test", "")
	testassert.NoErr(t, err)
	session := &remote.Session{Client: cli, Project: cli.Project(project.ID), Info: project, Home: t.TempDir(), ServerURL: httpServer.URL}
	task, err := session.Project.NewTask(t.Context(), "", api.NewTask{Type: "feature", Slug: "remote-tui", Title: "Remote task", Language: "en"})
	testassert.NoErr(t, err)
	text := strings.ReplaceAll(task.Text, "<FILL_IN>", "confirmed")
	text = strings.Replace(text, "- SIZE: small\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: small\n- DIFFICULTY: standard\n- RISK: low\n- SCALE: S\n", 1)
	text = strings.Replace(text, "- SIZE: large\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: large\n- DIFFICULTY: hard\n- RISK: high\n- SCALE: M\n", 1)
	text = strings.Replace(text, "## DISCUSSION\n", "## DISCUSSION\n\nSELF_REVIEW: PASS\n", 1)
	testassert.NoErr(t, testassert.ErrOf(session.Project.PutDocument(t.Context(), "", task.TaskID, api.Document{Path: "spec.md", Text: text, ExpectedRevision: task.Revision}, nil)))
	app := newPanelApp(t)
	attachRemoteBoard(app, session)
	payload, err := app.GetBoardCtx(t.Context())
	testassert.False(t, err != nil || len(payload.Tasks) != 1 || payload.Stale, "server board: %+v %v", payload, err)
	detail, err := app.GetTaskCtx(t.Context(), task.TaskID)
	testassert.False(t, err != nil || detail.Document != text, "server detail: %+v %v", detail, err)
	source, err := app.LoadTaskActions(task.TaskID)
	testassert.NoErr(t, err)
	if _, _, err := runTaskAction(source, actionPick, board.MoveOptions{}); err != nil {
		t.Fatal(err)
	}
	// The dialog's captured revision must fence a later action.
	if _, _, err := runTaskAction(source, actionBacklog, board.MoveOptions{}); !api.IsCode(err, api.CodeRevisionConflict) {
		t.Fatalf("stale action was not rejected: %v", err)
	}
	payload, err = app.GetBoardCtx(t.Context())
	testassert.False(t, err != nil || payload.Tasks[0].State != "todo", "updated server state: %+v %v", payload, err)
	httpServer.Close()
	stale, err := app.GetBoardCtx(t.Context())
	testassert.False(t, err != nil || !stale.Stale || len(stale.Warnings) == 0 || stale.Tasks[0].State != "todo", "offline snapshot must be visibly stale: %+v %v", stale, err)
	app.Model.SetBoard(stale)
	testassert.True(t, app.Model.Stale, "model discarded offline status")
	if _, _, err := runTaskAction(source, actionBacklog, board.MoveOptions{}); err == nil {
		t.Fatal("offline action succeeded")
	}
}

type resultViewService struct {
	remote.ProjectService
	state        api.IssueResultState
	reads, saves int
}

func (s *resultViewService) IssueResult(context.Context, api.IssueResultQuery) (api.IssueResultState, error) {
	s.reads++
	return s.state, nil
}
func (s *resultViewService) SaveIssueResult(_ context.Context, _ string, input api.IssueResultWrite) (api.IssueResultState, error) {
	if input.ExpectedRevision != s.state.Revision {
		return s.state, errors.New("stale fake result version")
	}
	s.saves++
	s.state.Revision++
	s.state.Store = input.Store
	return s.state, nil
}

type resultViewProvider struct {
	*fakeIssues
	value issue.ResultRemote
}

func (p *resultViewProvider) ReadResult(context.Context, issue.Repository, int) (issue.ResultRemote, error) {
	return p.value, nil
}
func (p *resultViewProvider) PostResult(context.Context, issue.Repository, int, string) (issue.ResultComment, error) {
	return issue.ResultComment{}, errors.New("unexpected publication")
}
func (p *resultViewProvider) CloseResult(context.Context, issue.Repository, int) error {
	return errors.New("unexpected closure")
}

func TestRemoteResultUIUsesServiceEvidenceAndLaunchReceipt(t *testing.T) {
	cwd := t.TempDir()
	t.Chdir(cwd)
	forbidden := filepath.Join(cwd, "forbidden-board")
	t.Setenv(board.EnvBoardDir, forbidden)
	provider := &resultViewProvider{fakeIssues: newFakeIssues()}
	key, err := provider.repository.IssueSourceKey(42)
	testassert.NoErr(t, err)
	id := "20261112-remote-result-task"
	spec := "# Completed\n\n- LANGUAGE: ja\n\n## SUMMARY\n\nCompleted result evidence.\n"
	work := issue.ResultWork{Cards: []issue.ResultCard{{TaskID: id, State: "done", Spec: spec, Digest: "work-digest", EvidenceVersion: "work-evidence"}}, TaskKey: id, Digest: "work-digest", EvidenceVersion: "work-evidence", Excluded: []issue.WorkCard{}}
	rawWork, err := json.Marshal(work)
	testassert.NoErr(t, err)
	rawStore, err := json.Marshal(issue.ResultStore{Schema: 1, SourceKey: key, TaskID: id, Records: map[string]*issue.ResultRecord{}})
	testassert.NoErr(t, err)
	service := &resultViewService{state: api.IssueResultState{Work: rawWork, Store: rawStore}}
	provider.value = issue.ResultRemote{SourceKey: key, IssueID: 42, ActorID: 7, Revision: "revision", State: "open", StateVersion: "state"}
	session := &remote.Session{Project: service, Info: api.Project{ID: "p-remote-result"}, ServerURL: "http://127.0.0.1:1", Home: t.TempDir()}
	app := newPanelApp(t)
	app.IssueProvider = func() issue.IssueProvider { return provider }
	attachRemoteBoard(app, session)
	calls := 0
	issue.SetTriageStarter(func(request issue.TriageLaunch) (issue.TriageOutcome, error) {
		calls++
		testassert.False(t, request.CardSnapshot == nil || request.CardSnapshot.Document != spec || request.ProjectDir != cwd || request.Root == forbidden || request.Action == nil, "TUI result used local card data")
		testassert.NoErr(t, testassert.ErrOf(os.Stat(request.JSONPath)))
		return issue.TriageOutcome{Address: "tmux:$1:@1:%1", Agent: "codex", Launcher: "tmux"}, nil
	})
	t.Cleanup(func() { issue.SetTriageStarter(launch.StartTriage) })
	options := issue.TriageOptions{CardID: id}
	for range 2 {
		value, err := app.ResultIssue(t.Context(), provider.repository, 42, options)
		testassert.False(t, err != nil || value.Address == "", "remote result callback: %+v %v", value, err)
	}
	testassert.False(t, calls != 1 || service.reads == 0 || service.saves == 0, "result adapter/receipt: launches=%d reads=%d saves=%d", calls, service.reads, service.saves)
	for _, path := range []string{forbidden, filepath.Join(cwd, "kanban")} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("TUI result created local board: %v", err)
		}
	}
}

func TestIssueResultDoneDispatchAndConfirmation(t *testing.T) {
	app, _, triageCalls := takeoverListApp(t, func(context.Context, issue.Repository, int, issue.TriageOptions) (issue.TriageOutcome, error) {
		return issue.TriageOutcome{}, errors.New("wrong path")
	})
	repository := *app.issuesRepository()
	key, _ := repository.IssueSourceKey(42)
	app.Issues.index = issue.Index{key: {TaskID: "completed", State: "done", WorkDone: 1, WorkTotal: 1, WorkReady: true}}
	calls := 0
	app.ResultIssue = func(_ context.Context, got issue.Repository, n int, options issue.TriageOptions) (issue.TriageOutcome, error) {
		calls++
		testassert.False(t, got != repository || n != 42 || options.CardID != "completed" || options.Agent != "claude", "wrong target/options: %+v", options)
		return issue.TriageOutcome{}, errors.New("simulated launch failure")
	}
	testassert.Eq(t, app.issuesActionHint(), config.Text("tui.issues_hint_done"), "done hint missing")
	for _, key := range []string{"i", "I"} {
		app.HandleKey(key)
		testassert.Nil(t, app.pendingWork, "hidden import ran")
	}
	app.HandleKey("s")
	runPendingWork(t, app)
	testassert.False(t, app.Takeover == nil || app.Takeover.cardID != "completed", "missing result dialog")
	_, body := app.renderTakeover()
	testassert.False(t, !strings.Contains(body, "confirmation") && !strings.Contains(body, "确认"), "missing separate consent: %s", body)
	app.HandleKey("y")
	app.HandleKey("s")
	runPendingWork(t, app)
	testassert.False(t, calls != 1 || len(*triageCalls) != 0 || !app.Takeover.failed, "calls=%d dialog=%+v", calls, app.Takeover)
}

func TestIssueResultChangedTargetNeverLaunches(t *testing.T) {
	for _, change := range []string{"state", "binding", "selection", "repository"} {
		t.Run(change, func(t *testing.T) {
			app, _, _ := takeoverListApp(t, func(context.Context, issue.Repository, int, issue.TriageOptions) (issue.TriageOutcome, error) {
				t.Fatal("triage called")
				return issue.TriageOutcome{}, nil
			})
			key, _ := app.issuesRepository().IssueSourceKey(42)
			app.Issues.index = issue.Index{key: {TaskID: "completed", State: "done", WorkDone: 1, WorkTotal: 1, WorkReady: true}}
			app.ResultIssue = func(context.Context, issue.Repository, int, issue.TriageOptions) (issue.TriageOutcome, error) {
				t.Fatal("stale result launched")
				return issue.TriageOutcome{}, nil
			}
			app.HandleKey("s")
			runPendingWork(t, app)
			switch change {
			case "state":
				// A sibling added after the dialog opened makes the work set incomplete.
				app.Issues.index[key] = issue.LocalCard{TaskID: "completed", State: "done", WorkDone: 1, WorkTotal: 2}
			case "binding":
				app.Issues.index[key] = issue.LocalCard{TaskID: "other", State: "done", WorkDone: 1, WorkTotal: 1, WorkReady: true}
			case "selection":
				app.Takeover.number = 99
			case "repository":
				app.Takeover.repository.Name = "other"
			}
			app.HandleKey("y")
			testassert.False(t, app.Takeover != nil || app.pendingWork != nil, "stale dialog retained/launched")
		})
	}
}

func TestIssueResultWaitsForWholeWorkSet(t *testing.T) {
	app, _, _ := takeoverListApp(t, func(context.Context, issue.Repository, int, issue.TriageOptions) (issue.TriageOutcome, error) {
		t.Fatal("triage called")
		return issue.TriageOutcome{}, nil
	})
	key, _ := app.issuesRepository().IssueSourceKey(42)
	app.Issues.index = issue.Index{key: {TaskID: "completed", State: "done", WorkDone: 1, WorkTotal: 3}}
	app.ResultIssue = func(context.Context, issue.Repository, int, issue.TriageOptions) (issue.TriageOutcome, error) {
		t.Fatal("result launched before the work set is complete")
		return issue.TriageOutcome{}, nil
	}
	testassert.NotEq(t, app.issuesActionHint(), config.Text("tui.issues_hint_done"), "result hint shown for an incomplete work set")
	app.HandleKey("s")
	testassert.False(t, app.Takeover != nil || app.pendingWork != nil, "result dialog opened for an incomplete work set")
	testassert.Eq(t, app.issuesNotice(), config.Text("tui.issues_work_incomplete", 1, 3), "notice")
}

func TestIssueResultOpensForCompletedArchivedAnchor(t *testing.T) {
	app, _, _ := takeoverListApp(t, func(context.Context, issue.Repository, int, issue.TriageOptions) (issue.TriageOutcome, error) {
		t.Fatal("triage called")
		return issue.TriageOutcome{}, nil
	})
	key, _ := app.issuesRepository().IssueSourceKey(42)
	app.Issues.index = issue.Index{key: {TaskID: "completed", State: "archived", WorkDone: 2, WorkTotal: 2, WorkReady: true}}
	app.HandleKey("s")
	runPendingWork(t, app)
	testassert.False(t, app.Takeover == nil || app.Takeover.cardID != "completed", "missing result dialog for a completed archived anchor")
}

func TestIssueWorkMarker(t *testing.T) {
	cases := []struct {
		card issue.LocalCard
		want string
	}{
		{issue.LocalCard{WorkDone: 1, WorkTotal: 1}, ""},
		{issue.LocalCard{WorkDone: 1, WorkTotal: 3}, " · " + config.Text("tui.issues_work_progress", 1, 3)},
		{issue.LocalCard{WorkDone: 1, WorkTotal: 1, WorkReady: true, ResultPending: true}, " · " + config.Text("tui.issues_result_pending")},
		{issue.LocalCard{WorkDone: 2, WorkTotal: 2, WorkReady: true, ResultPending: true}, " · " + config.Text("tui.issues_work_progress", 2, 2) + " · " + config.Text("tui.issues_result_pending")},
		{issue.LocalCard{WorkDone: 2, WorkTotal: 2, WorkReady: true}, " · " + config.Text("tui.issues_work_progress", 2, 2)},
	}
	for _, c := range cases {
		if got := issuesWorkMarker(c.card); got != c.want {
			t.Fatalf("%+v: got %q want %q", c.card, got, c.want)
		}
	}
}
