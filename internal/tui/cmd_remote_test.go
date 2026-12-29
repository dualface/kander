package tui

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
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
	"github.com/dualface/kander/v2/internal/testkit"
)

func stubStartupInstall(t *testing.T, check menu.StartupInstall, confirmed bool) *int {
	t.Helper()
	runs := new(int)
	oldCheck, oldRun := checkStartupInstall, runStartupInstall
	checkStartupInstall = func() menu.StartupInstall { return check }
	runStartupInstall = func() bool { *runs++; return confirmed }
	t.Cleanup(func() { checkStartupInstall, runStartupInstall = oldCheck, oldRun })
	return runs
}

func stampStartupVersion(t *testing.T) {
	t.Helper()
	stubStartupInstall(t, menu.StartupInstall{}, false)
}

func stubDoctorAck(t *testing.T) {
	t.Helper()
	old := confirmDoctorContinue
	confirmDoctorContinue = func() {}
	t.Cleanup(func() { confirmDoctorContinue = old })
}

type startupRunOpts struct {
	writeConfig bool
	language    string
	skipInstall bool
	postInstall bool
	stampVer    bool
	checkCopy   func() (bool, int)
}

func setupStartupRun(t *testing.T, opts startupRunOpts) (cfgPath, cwd string, captured **App) {
	t.Helper()
	preserveLanguageSelection(t)
	if opts.checkCopy != nil {
		prev := checkStartupCopy
		checkStartupCopy = opts.checkCopy
		t.Cleanup(func() { checkStartupCopy = prev })
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv(config.EnvClientHome, filepath.Join(home, ".local", "share", "kander", "client"))
	installtest.IsolateAgentConfigEnv(t)
	if opts.language != "" {
		t.Setenv(config.EnvLang, opts.language)
	}
	if opts.skipInstall {
		t.Setenv(install.EnvSkipInstall, "1")
	} else {
		t.Setenv(install.EnvSkipInstall, "")
		_ = os.Unsetenv(install.EnvSkipInstall)
	}
	if opts.postInstall {
		t.Setenv(install.EnvPostInstall, "1")
	} else {
		t.Setenv(install.EnvPostInstall, "")
		_ = os.Unsetenv(install.EnvPostInstall)
	}
	t.Setenv(board.EnvBoardDir, "")
	_ = os.Unsetenv(board.EnvBoardDir)
	cfgPath = filepath.Join(home, ".config", "kander", "config.json")
	if opts.writeConfig {
		cfg := welcomeConfig(func(c *config.Config) {
			if opts.language != "" {
				c.Language = opts.language
			}
		})
		testkit.WriteConfig(t, cfgPath, cfg, testkit.SetConfigEnv())
	} else {
		t.Setenv(config.EnvConfig, cfgPath)
	}
	config.ApplyLanguageArgument(nil)
	config.BindConfigLanguage(nil)
	if opts.stampVer {
		stampStartupVersion(t)
	}
	cwd = t.TempDir()
	t.Chdir(cwd)
	origTTY := isInteractiveTerminal
	isInteractiveTerminal = func() bool { return true }
	t.Cleanup(func() { isInteractiveTerminal = origTTY })
	captured = new(*App)
	origRun := runBoardTUI
	runBoardTUI = func(app *App) error { *captured = app; return nil }
	t.Cleanup(func() { runBoardTUI = origRun })
	return cfgPath, cwd, captured
}

func TestPostInstallOpensInterfaceWithoutBoard(t *testing.T) {
	_, _, capturedPtr := setupStartupRun(t, startupRunOpts{
		writeConfig: true, language: "cn", skipInstall: true, postInstall: true, stampVer: true,
		checkCopy: func() (bool, int) { t.Fatal("post-install startup repeated PATH confirmation"); return true, 1 },
	})
	bindStartupService(t)
	testassert.Eq(t, Run(), 0, "Run exit")
	testassert.Eq(t, os.Getenv(install.EnvPostInstall), "", "KANDER_POST_INSTALL should be cleared before any child can inherit it")
	captured := *capturedPtr
	testassert.False(t, captured == nil || captured.Options == nil, "expected options panel")
	testassert.False(t, captured.Options.initial != sectionInterface && captured.Options.current != sectionInterface, "want interface section, initial=%q current=%q", captured.Options.initial, captured.Options.current)
	testassert.False(t, captured.shouldShowWelcome(), "welcome must wait until the first-launch options close")
	captured.Options.close()
	testassert.Nil(t, captured.Options, "options close failed")
	testassert.True(t, captured.shouldShowWelcome(), "empty board should show welcome after options close")
}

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

func TestMissingConfigOpensInterfaceWithoutWizard(t *testing.T) {
	cfgPath, _, capturedPtr := setupStartupRun(t, startupRunOpts{
		language: "cn",
		checkCopy: func() (bool, int) {
			t.Fatal("missing-config startup must not offer PATH confirmation")
			return true, 1
		},
	})
	t.Setenv("PATH", t.TempDir())
	stubDoctorAck(t)
	bindStartupService(t)
	testassert.Eq(t, Run(), 0, "Run exit")
	testassert.NoErr(t, testassert.ErrOf(os.Stat(cfgPath)), "doctor should create config")
	captured := *capturedPtr
	testassert.False(t, captured == nil || captured.Options == nil, "expected options panel")
	testassert.False(t, captured.Options.initial != sectionInterface && captured.Options.current != sectionInterface, "want interface section, initial=%q current=%q", captured.Options.initial, captured.Options.current)
	testassert.False(t, captured.shouldShowWelcome(), "welcome must wait until the missing-config options close")
	captured.Options.close()
	testassert.True(t, captured.shouldShowWelcome(), "empty board should show welcome after options close")
}

func TestExistingConfigWithEmptyServiceShowsWelcome(t *testing.T) {
	_, _, capturedPtr := setupStartupRun(t, startupRunOpts{
		writeConfig: true, language: "cn", skipInstall: true, stampVer: true,
		checkCopy: func() (bool, int) { return false, 0 },
	})
	bindStartupService(t)
	testassert.Eq(t, Run(), 0, "Run exit")
	captured := *capturedPtr
	testassert.NotNil(t, captured, "expected board app")
	testassert.Nil(t, captured.Options, "existing config must not auto-open options")
	testassert.True(t, captured.shouldShowWelcome(), "missing board with an existing config should show welcome")
	testassert.False(t, captured.StartChat == nil || !strings.HasPrefix(captured.boardRoot, "kander-server:"), "an empty service project must remain bound without a local board")
	captured.HandleKey("c")
	testassert.NotNil(t, captured.Chat, "c must open chat without offering local board initialization")
	testassert.Err(t, testassert.ErrOf(captured.GetTask("any")), "detail lookup must refuse without a board")
}

func TestExistingConfigDoesNotOpenOptions(t *testing.T) {
	_, cwd, capturedPtr := setupStartupRun(t, startupRunOpts{
		writeConfig: true, language: "cn", skipInstall: true, stampVer: true,
		checkCopy: func() (bool, int) { return false, 0 },
	})
	assertNotExist(t, filepath.Join(cwd, "kanban"), "fixture unexpectedly has a local board")
	bindStartupService(t)
	testassert.Eq(t, Run(), 0, "Run exit")
	captured := *capturedPtr
	testassert.NotNil(t, captured, "expected board app")
	testassert.Nil(t, captured.Options, "existing config must not auto-open options")
	testassert.True(t, captured.shouldShowWelcome(), "empty board with an existing config should show welcome")
}

func startupGateTestEnv(t *testing.T) (doctorRan, ackRan *bool) {
	t.Helper()
	setupStartupRun(t, startupRunOpts{writeConfig: true, skipInstall: true})
	doctorRan, ackRan = new(bool), new(bool)
	origDoctor := runStartupDoctor
	runStartupDoctor = func() { *doctorRan = true }
	t.Cleanup(func() { runStartupDoctor = origDoctor })
	origAck := confirmDoctorContinue
	confirmDoctorContinue = func() { *ackRan = true }
	t.Cleanup(func() { confirmDoctorContinue = origAck })
	return doctorRan, ackRan
}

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
			testassert.False(t, *runs != tc.runs || *ackRan != tc.ack || *doctorRan || !opened, "runs=%d ack=%v doctor=%v opened=%v", *runs, *ackRan, *doctorRan, opened)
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
	testassert.False(t, Run() == 0 || called, "unconfigured TUI opened a board")
	assertNotExist(t, root, "unconfigured TUI used KANBAN_DIR")
}

func TestStartupInstallV1GuidedUnboundExitsCleanly(t *testing.T) {
	spacedWant := "cd '/tmp/old projects/v1 demo' && kander"
	if runtime.GOOS == "windows" {
		spacedWant = `cd "/tmp/old projects/v1 demo" && kander`
	}
	for _, tc := range []struct {
		name     string
		imported []string
		wantSub  string
	}{
		{"with imported projects", []string{"/tmp/v1-demo"}, "cd /tmp/v1-demo && kander"},
		{"with spaced project path", []string{"/tmp/old projects/v1 demo"}, spacedWant},
		{"without imported projects", nil, "kander migrate"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, ackRan := startupGateTestEnv(t)
			oldCheck, oldRun, oldRes, oldOut := checkStartupInstall, runStartupInstall, runStartupInstallResult, doctorAckOut
			checkStartupInstall = func() menu.StartupInstall { return menu.StartupInstall{Enter: true, StepsPending: true} }
			runStartupInstall = nil
			runStartupInstallResult = func() menu.StartupInstallOutcome {
				return menu.StartupInstallOutcome{
					Confirmed: true,
					V1Guided:  true,
					BoundCWD:  false,
					Imported:  tc.imported,
				}
			}
			var out strings.Builder
			doctorAckOut = &out
			t.Cleanup(func() {
				checkStartupInstall, runStartupInstall, runStartupInstallResult, doctorAckOut = oldCheck, oldRun, oldRes, oldOut
			})
			opened := false
			oldBoard := runBoardTUI
			runBoardTUI = func(*App) error { opened = true; return nil }
			t.Cleanup(func() { runBoardTUI = oldBoard })

			testassert.Eq(t, Run(), 0, "unbound v1 first-run must exit 0 cleanly")
			testassert.False(t, *ackRan, "v1 guided flow must not ask for extra doctor ack")
			testassert.False(t, opened, "unbound directory must not open TUI")
			testassert.Contains(t, out.String(), tc.wantSub)
		})
	}
}

func TestPostCopyStillEntersStartupInstallAndV1Guide(t *testing.T) {
	setupStartupRun(t, startupRunOpts{
		writeConfig: true,
		language:    "en",
		skipInstall: true,
		checkCopy: func() (bool, int) {
			t.Fatal("post-copy startup must not repeat startup binary copy")
			return true, 1
		},
	})
	t.Setenv(install.EnvPostCopy, "1")
	oldCheck, oldRun, oldRes, oldOut := checkStartupInstall, runStartupInstall, runStartupInstallResult, doctorAckOut
	installChecked := false
	installRan := false
	checkStartupInstall = func() menu.StartupInstall {
		installChecked = true
		return menu.StartupInstall{Enter: true, StepsPending: true}
	}
	runStartupInstall = nil
	runStartupInstallResult = func() menu.StartupInstallOutcome {
		installRan = true
		return menu.StartupInstallOutcome{
			Confirmed: true,
			V1Guided:  true,
			BoundCWD:  false,
		}
	}
	var out strings.Builder
	doctorAckOut = &out
	t.Cleanup(func() {
		checkStartupInstall, runStartupInstall, runStartupInstallResult, doctorAckOut = oldCheck, oldRun, oldRes, oldOut
	})
	testassert.Eq(t, Run(), 0, "post-copy v1 first-run must exit 0 cleanly in unbound cwd")
	testassert.True(t, installChecked, "post-copy must still run CheckStartupInstall")
	testassert.True(t, installRan, "post-copy must still enter startup install and v1 guide")
	testassert.Eq(t, os.Getenv(install.EnvPostCopy), "", "KANDER_POST_COPY must be cleared")
	testassert.Contains(t, out.String(), "kander migrate")
}

func TestPendingV1MigrationResumesAfterInterruptedFirstRun(t *testing.T) {
	setupStartupRun(t, startupRunOpts{writeConfig: true, language: "en", skipInstall: true})
	home, err := remote.Home()
	testassert.NoErr(t, err)
	testassert.NoErr(t, remote.UpdateHostRecord(home, func(r *remote.HostRecord) error {
		r.InstalledVersion = "2.0.0"
		r.V1MigrationPending = true
		return nil
	}))

	oldCheck, oldRun, oldRes, oldPending, oldOut := checkStartupInstall, runStartupInstall, runStartupInstallResult, runPendingV1Guide, doctorAckOut
	checkStartupInstall = func() menu.StartupInstall {
		return menu.StartupInstall{Enter: true, V1MigrationPending: true}
	}
	runStartupInstall = nil
	runStartupInstallResult = func() menu.StartupInstallOutcome {
		t.Fatal("pending v1 migration must resume guide directly without repeating base install")
		return menu.StartupInstallOutcome{}
	}
	pendingCalled := false
	runPendingV1Guide = func() menu.StartupInstallOutcome {
		pendingCalled = true
		_ = remote.UpdateHostRecord(home, func(r *remote.HostRecord) error {
			r.V1MigrationPending = false
			r.V1MigrationGuidedAt = "2026-12-23T12:00:00Z"
			return nil
		})
		return menu.StartupInstallOutcome{Confirmed: true, V1Guided: true, Cancelled: true, BoundCWD: false}
	}
	var out strings.Builder
	doctorAckOut = &out
	t.Cleanup(func() {
		checkStartupInstall, runStartupInstall, runStartupInstallResult, runPendingV1Guide, doctorAckOut = oldCheck, oldRun, oldRes, oldPending, oldOut
	})

	testassert.Eq(t, Run(), 0, "resumed pending v1 guide must exit 0 in unbound cwd")
	testassert.True(t, pendingCalled)
	testassert.Contains(t, out.String(), "kander migrate")
	rec, err := remote.ReadHostRecord(home)
	testassert.NoErr(t, err)
	testassert.False(t, rec.V1MigrationPending)
	testassert.NotEq(t, rec.V1MigrationGuidedAt, "")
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
	text := readySpecText(task.Text, "SELF_REVIEW: PASS")
	testassert.NoErr(t, testassert.ErrOf(session.Project.PutDocument(t.Context(), "", task.TaskID, api.Document{Path: "spec.md", Text: text, ExpectedRevision: task.Revision}, nil)))
	app := newPanelApp(t)
	attachRemoteBoard(app, session)
	payload, err := app.GetBoardCtx(t.Context())
	testassert.False(t, err != nil || len(payload.Tasks) != 1 || payload.Stale, "server board: %+v %v", payload, err)
	detail, err := app.GetTaskCtx(t.Context(), task.TaskID)
	testassert.False(t, err != nil || detail.Document != text, "server detail: %+v %v", detail, err)
	source, err := app.LoadTaskActions(task.TaskID)
	testassert.NoErr(t, err)
	testassert.NoErr(t, testassert.ErrOf3(runTaskAction(source, actionPick, board.MoveOptions{})))
	err = testassert.ErrOf3(runTaskAction(source, actionBacklog, board.MoveOptions{}))
	testassert.True(t, api.IsCode(err, api.CodeRevisionConflict), "stale action was not rejected: %v", err)
	payload, err = app.GetBoardCtx(t.Context())
	testassert.False(t, err != nil || payload.Tasks[0].State != "todo", "updated server state: %+v %v", payload, err)
	httpServer.Close()
	stale, err := app.GetBoardCtx(t.Context())
	testassert.False(t, err != nil || !stale.Stale || len(stale.Warnings) == 0 || stale.Tasks[0].State != "todo", "offline snapshot must be visibly stale: %+v %v", stale, err)
	app.Model.SetBoard(stale)
	testassert.True(t, app.Model.Stale, "model discarded offline status")
	testassert.Err(t, testassert.ErrOf3(runTaskAction(source, actionBacklog, board.MoveOptions{})), "offline action succeeded")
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
	rawWork := testkit.MarshalJSON(t, work)
	rawStore := testkit.MarshalJSON(t, issue.ResultStore{Schema: 1, SourceKey: key, TaskID: id, Records: map[string]*issue.ResultRecord{}})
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
		assertNotExist(t, path, "TUI result created local board")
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
	sendKeys(t, app, "s")
	testassert.False(t, app.Takeover == nil || app.Takeover.cardID != "completed", "missing result dialog")
	_, body := app.renderTakeover()
	testassert.False(t, !strings.Contains(body, "confirmation") && !strings.Contains(body, "确认"), "missing separate consent: %s", body)
	pressKeys(app, "y")
	sendKeys(t, app, "s")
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
			sendKeys(t, app, "s")
			switch change {
			case "state":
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
	sendKeys(t, app, "s")
	testassert.False(t, app.Takeover == nil || app.Takeover.cardID != "completed", "missing result dialog for a completed archived anchor")
}

func TestIssueWorkMarker(t *testing.T) {
	for _, c := range []struct {
		card issue.LocalCard
		want string
	}{
		{issue.LocalCard{WorkDone: 1, WorkTotal: 1}, ""},
		{issue.LocalCard{WorkDone: 1, WorkTotal: 3}, " · " + config.Text("tui.issues_work_progress", 1, 3)},
		{issue.LocalCard{WorkDone: 1, WorkTotal: 1, WorkReady: true, ResultPending: true}, " · " + config.Text("tui.issues_result_pending")},
		{issue.LocalCard{WorkDone: 2, WorkTotal: 2, WorkReady: true, ResultPending: true}, " · " + config.Text("tui.issues_work_progress", 2, 2) + " · " + config.Text("tui.issues_result_pending")},
		{issue.LocalCard{WorkDone: 2, WorkTotal: 2, WorkReady: true}, " · " + config.Text("tui.issues_work_progress", 2, 2)},
	} {
		testassert.Eq(t, issuesWorkMarker(c.card), c.want, "%+v", c.card)
	}
}

func TestStartupGitVersionWarning(t *testing.T) {
	_, _, captured := setupStartupRun(t, startupRunOpts{writeConfig: true, skipInstall: true, stampVer: true})
	bindStartupService(t)
	t.Setenv("PATH", t.TempDir())
	testassert.Eq(t, Run(), 0)
	app := *captured
	want := config.Text("remote.git_missing", "2.38")
	app.showFocusNotice("journal")
	app.takePending()
	testassert.Eq(t, app.transientNotice(), "journal")
	app.CopyNotice = ""
	app.takePending()
	testassert.Eq(t, app.transientNotice(), want)
	app.CopyNotice = ""
	app.takePending()
	testassert.Eq(t, app.transientNotice(), "")
}

func TestStartupGitVersionAfterImportWizard(t *testing.T) {
	for _, tc := range []struct {
		name    string
		outcome menu.StartupInstallOutcome
	}{
		{"cancelled", menu.StartupInstallOutcome{}},
		{"checked during install", menu.StartupInstallOutcome{Confirmed: true, RanDoctor: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, cwd, _ := setupStartupRun(t, startupRunOpts{writeConfig: true, skipInstall: true})
			bindStartupService(t)
			t.Setenv("PATH", t.TempDir())
			stubDoctorAck(t)
			stubImportHooks(t, func(context.Context, menu.AutoImportInspectOptions) (menu.AutoImportDecision, error) {
				return sampleAutoImportDecision(cwd), nil
			}, nil, nil, func(string) install.V1Detection { return install.V1Detection{Detected: true} })
			stubStartupInstall(t, menu.StartupInstall{Enter: true, StepsPending: true}, false)
			runStartupInstall = nil
			old := runStartupInstallResult
			t.Cleanup(func() { runStartupInstallResult = old })
			runStartupInstallResult = func() menu.StartupInstallOutcome { return tc.outcome }

			want := config.Text("remote.git_missing", "2.38")
			boards := 0
			runBoardTUI = func(app *App) error {
				boards++
				app.takePending()
				if boards == 1 {
					testassert.Eq(t, app.pendingGitWarning, want)
					app.HandleKey("o")
					return nil
				}
				if tc.outcome.RanDoctor {
					testassert.NotEq(t, app.transientNotice(), want)
				} else {
					testassert.Eq(t, app.transientNotice(), want)
				}
				return nil
			}
			testassert.Eq(t, Run(), 0)
			testassert.Eq(t, boards, 2)
		})
	}
}
