package tui

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/focus"
	"github.com/dualface/kander/v2/internal/issue"
	"github.com/dualface/kander/v2/internal/launch"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/server"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

func actionTestReadSnapshot(t *testing.T, source taskActionSource, id string) (board.Snapshot, error) {
	t.Helper()
	task, err := source.service.Project.Show(t.Context(), id)
	if err != nil {
		return board.Snapshot{}, err
	}
	return remoteSnapshot(source.service, task), nil
}

func actionTestSource(t *testing.T, state string, ready bool) taskActionSource {
	t.Helper()
	v1 := t.TempDir()
	for _, st := range board.States {
		testassert.NoErr(t, os.Mkdir(filepath.Join(v1, st), 0700))
	}
	const id = "20260914-action-task"
	text := "# Task actions\n\n- TYPE: Feature\n- SIZE: small\n- LANGUAGE: en\n- WINDOW: herdr:w1:t2:w1:p3\n- RESULT: "
	if state == "done" {
		text += "completed"
	}
	text += "\n\n## GOAL\n\nGoal\n\n## EXPECTED_OUTCOME\n\nOutcome\n\n## ACCEPTANCE_CRITERIA\n\n- [ ] Test\n\n## OUT_OF_SCOPE\n\nOther work\n\n## DISCUSSION\n\nSELF_REVIEW: passed\n\n## SUMMARY\n\nCompleted\n"
	if !ready {
		text = strings.Replace(text, "Goal", "<FILL_IN>", 1)
	}
	testkit.WriteConfig(t, filepath.Join(v1, state, id, "spec.md"), text)
	srv, err := server.Open(server.Options{DataDir: t.TempDir(), Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	testassert.NoErr(t, err)
	t.Cleanup(func() { _ = srv.Close() })
	imported, err := srv.Import("action-test", "", v1)
	testassert.NoErr(t, err)
	httpServer := httptest.NewServer(srv.Handler())
	t.Cleanup(httpServer.Close)
	cli, err := client.New(httpServer.URL, "test-host")
	testassert.NoErr(t, err)
	cli.Retries = 0
	session := &remote.Session{Client: cli, Project: cli.Project(imported.Project.ID), Info: imported.Project, Home: t.TempDir(), ServerURL: httpServer.URL}
	task, err := session.Project.Show(t.Context(), id)
	testassert.NoErr(t, err)
	return taskActionSource{service: session, snapshot: remoteSnapshot(session, task)}
}

func actionTestApp(t *testing.T, source taskActionSource) *App {
	t.Helper()
	app := startTestApp(source.snapshot.Entry.State)
	attachRemoteBoard(app, source.service)
	app.cancelBoardEvents()
	app.boardEvents = boardEventWatch{}
	load := app.LoadTaskActions
	app.LoadTaskActions = func(id string) (taskActionSource, error) {
		loaded, err := load(id)
		loaded.localExecution = true
		return loaded, err
	}
	app.refreshBoard()
	return app
}

func chooseTaskAction(t *testing.T, app *App, action taskAction) tea.Cmd {
	t.Helper()
	app.Update(keyMsg("m"))
	testassert.NotNil(t, app.TaskActions, "menu did not open")
	runPendingWork(t, app)
	testassert.NotNil(t, app.TaskActions, "menu did not load")
	for i, item := range app.TaskActions.items {
		if item == action {
			app.TaskActions.cursor = i
			return app.Update(keyMsg("enter"))
		}
	}
	t.Fatalf("missing action %s", action)
	return nil
}

func pumpActionForm(app *App, cmd tea.Cmd) {
	for i := 0; i < 24 && cmd != nil && app.TaskActions != nil; i++ {
		msg, ok := runCmd(cmd)
		if !ok || msg == nil {
			return
		}
		if batch, ok := msg.(tea.BatchMsg); ok {
			for _, item := range batch {
				pumpActionForm(app, item)
			}
			return
		}
		cmd = app.Update(msg)
	}
}

func TestTaskActionsAvailability(t *testing.T) {
	expected := map[string][]taskAction{
		"backlog": {actionStart, actionPick, actionArchive, actionTrash},
		"todo":    {actionStart, actionBacklog, actionArchive, actionTrash},
		"working": nil, "review": nil, "done": {actionArchive}, "archived": nil, "trash": nil,
	}
	for state, want := range expected {
		for _, window := range []string{"", "herdr:w1:t2:w1:p3"} {
			for _, blocked := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/%s/%t", state, window, blocked), func(t *testing.T) {
					expected := append([]taskAction(nil), want...)
					if blocked && state == "backlog" {
						expected[0] = actionTalk
					}
					if window != "" {
						expected = append(expected, actionFocus)
					}
					testassert.DeepEq(t, availableTaskActions(state, window, blocked), expected)
				})
			}
		}
	}
}

func useStartCheck(t *testing.T, problem error) *bool {
	t.Helper()
	called := new(bool)
	old := checkStartProblem
	checkStartProblem = func(board.Entry, string) error {
		*called = true
		return problem
	}
	t.Cleanup(func() { checkStartProblem = old })
	return called
}

func TestTaskActionSourceStartProblem(t *testing.T) {
	notReady := actionTestSource(t, "backlog", false)
	notReadyApp := actionTestApp(t, notReady)
	source, err := notReadyApp.LoadTaskActions(notReady.snapshot.Entry.TaskID)
	testassert.False(t, err != nil || source.startProblem == nil || !strings.Contains(source.startProblem.Error(), "GOAL"), "todo gate problem missing: %v %v", source.startProblem, err)
	for _, tc := range []struct {
		name    string
		state   string
		problem error
		want    error
		checked bool
	}{
		{"problem", "backlog", errors.New("blocked"), errors.New("blocked"), true},
		{"startable", "backlog", nil, nil, true},
		{"todo is not checked", "todo", errors.New("blocked"), nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixture := actionTestSource(t, tc.state, true)
			app := actionTestApp(t, fixture)
			called := useStartCheck(t, tc.problem)
			source, err := app.LoadTaskActions(fixture.snapshot.Entry.TaskID)
			testassert.NoErr(t, err)
			testassert.Eq(t, *called, tc.checked, "checked")
			testassert.DeepEq(t, source.startProblem, tc.want, "startProblem")
		})
	}
}

func talkTestApp(t *testing.T, problem error) (*App, taskActionSource, *[]string) {
	t.Helper()
	source := actionTestSource(t, "backlog", false)
	app := actionTestApp(t, source)
	app.LoadTaskActions = func(id string) (taskActionSource, error) {
		snapshot, err := actionTestReadSnapshot(t, source, id)
		return taskActionSource{service: source.service, snapshot: snapshot, startProblem: problem}, err
	}
	sent := &[]string{}
	app.PrepareChat = func() (launch.ChatPreview, error) { return launch.ChatPreview{Agent: "claude", Launcher: "herdr"}, nil }
	app.StartChat = func(message string) (launch.ChatResult, error) {
		*sent = append(*sent, message)
		return launch.ChatResult{Agent: "claude", Launcher: "herdr", Address: "herdr:w9"}, nil
	}
	app.FocusWindow = func(context.Context, string) focus.Result { return focus.Result{Success: true} }
	return app, source, sent
}

func TestTaskActionTalkPrefillsChat(t *testing.T) {
	problem := errors.New("contract incomplete")
	app, source, sent := talkTestApp(t, problem)
	app.chatDraft = "old draft"
	chooseTaskAction(t, app, actionTalk)
	entry := source.snapshot.Entry
	prompt := uiText("actions.talk_prompt", entry.TaskID, entry.Path, problem.Error())
	testassert.False(t, app.TaskActions != nil || app.Chat == nil || app.Chat.input.Value() != prompt, "chat not prefilled: %#v", app.Chat)
	for _, part := range []string{entry.TaskID, entry.Path, problem.Error()} {
		testassert.Contains(t, prompt, part, "prompt misses %q", part)
	}
	runPendingWork(t, app)
	testassert.False(t, app.Chat.phase != chatReady || app.Chat.agent != "claude", "chat preview not reused")
	app.Update(tea.KeyMsg{Type: tea.KeyCtrlS})
	runPendingWork(t, app)
	testassert.DeepEq(t, *sent, []string{prompt}, "chat start not reused")
	testassert.Nil(t, app.Chat, "chat did not close")
}

func TestTaskActionTalkLegacyGroupPrefillsSharedPrompt(t *testing.T) {
	group := "20261219-tui-legacy-group"
	problem := board.CheckLegacyGroupCard("20260914-action-task", "- TASK_GROUP: "+group+"\n")
	app, source, sent := talkTestApp(t, problem)
	app.projectName = "demo"
	source.startProblem = problem
	source.snapshot.Text = "# Legacy\n\n- TASK_GROUP: " + group + "\n"
	app.LoadTaskActions = func(string) (taskActionSource, error) { return source, nil }
	chooseTaskAction(t, app, actionTalk)
	want := config.LegacyGroupConversionPrompt("", "demo", []string{group})
	testassert.False(t, app.Chat == nil || app.Chat.input.Value() != want, "legacy group chat draft mismatch: got %q want %q", app.Chat.input.Value(), want)
	runPendingWork(t, app)
	app.Update(tea.KeyMsg{Type: tea.KeyCtrlS})
	runPendingWork(t, app)
	testassert.DeepEq(t, *sent, []string{want})
}

func TestTaskActionTalkSelectionChanged(t *testing.T) {
	app, _, sent := talkTestApp(t, errors.New("blocked"))
	app.Update(keyMsg("m"))
	runPendingWork(t, app)
	app.Model.SetBoard(BoardPayload{Tasks: []Task{{TaskID: "20260914-other-task", Title: "Other", State: "backlog"}}})
	app.TaskActions.cursor = 0
	testassert.Eq(t, app.TaskActions.items[0], actionTalk, "menu %v", app.TaskActions.items)
	app.Update(keyMsg("enter"))
	testassert.False(t, app.TaskActions != nil || app.Chat != nil || len(*sent) != 0 || app.CopyNotice != uiText("actions.selection_changed"), "changed selection opened chat")
}

func TestTaskActionsShortcutContexts(t *testing.T) {
	app := actionTestApp(t, actionTestSource(t, "backlog", false))
	app.Update(keyMsg("m"))
	runPendingWork(t, app)
	testassert.False(t, app.TaskActions == nil || app.TaskActions.loading, "m must open the loaded task actions menu")
	app.Update(keyMsg("m"))
	testassert.False(t, app.TaskActions != nil || app.pendingWork != nil, "m must close the task actions menu")
	app.Update(keyMsg("/"))
	app.Update(keyMsg("m"))
	testassert.False(t, app.Model.Query != "m" || app.TaskActions != nil || app.pendingWork != nil, "search m must remain input")
}

func TestTaskActionsEmptyAndStaleLoads(t *testing.T) {
	app := startTestApp("working")
	app.Model.SetBoard(BoardPayload{})
	app.HandleKey("esc")
	app.Update(keyMsg("m"))
	testassert.False(t, app.TaskActions != nil || app.pendingWork != nil || app.CopyNotice != uiText("actions.no_selection"), "empty selection opened menu")
	app = startTestApp("archived")
	app.LoadTaskActions = func(string) (taskActionSource, error) {
		return taskActionSource{snapshot: board.Snapshot{Entry: board.Entry{State: "archived"}}}, nil
	}
	app.Update(keyMsg("m"))
	runPendingWork(t, app)
	testassert.False(t, app.TaskActions != nil || app.CopyNotice != uiText("actions.none"), "empty menu remained open")
	app.Update(keyMsg("m"))
	stale := app.takePending()
	app.Update(keyMsg("esc"))
	app.Update(keyMsg("m"))
	current := app.TaskActions
	app.applyWork(stale().(workMsg).payload)
	testassert.False(t, app.TaskActions != current || !current.loading, "stale load replaced dialog")
	app.LoadTaskActions = func(string) (taskActionSource, error) { return taskActionSource{}, errors.New("read failed") }
	app.Update(keyMsg("esc"))
	runPendingWork(t, app)
	app.Update(keyMsg("m"))
	runPendingWork(t, app)
	testassert.False(t, app.TaskActions != nil || app.CopyNotice != "read failed", "load failure hidden")
}

func TestTaskActionsReuseStartAndFocus(t *testing.T) {
	source := actionTestSource(t, "todo", true)
	app := actionTestApp(t, source)
	app.PrepareStart = func(id string) (startRequest, error) { return startRequest{}, errors.New("preview reached " + id) }
	chooseTaskAction(t, app, actionStart)
	testassert.False(t, app.TaskActions != nil || app.StartConfirmation == nil || app.pendingWork == nil, "start confirmation not reused")
	app = actionTestApp(t, source)
	called := false
	app.FocusWindow = func(_ context.Context, address string) focus.Result {
		called = true
		testassert.Eq(t, address, "herdr:w1:t2:w1:p3", address)
		return focus.Result{Success: true, Message: "focused"}
	}
	chooseTaskAction(t, app, actionFocus)
	testassert.False(t, called || !app.focusRunning, "focus was not queued")
	runPendingWork(t, app)
	testassert.False(t, !called || app.CopyNotice != "focused", "focus flow not reused")
	for _, key := range []string{"s", "f", "F"} {
		app = actionTestApp(t, source)
		app.Update(keyMsg(key))
		testassert.False(t, app.TaskActions != nil || app.StartConfirmation != nil || app.pendingWork != nil, "old key %s still active", key)
	}
}

func TestTaskActionMoves(t *testing.T) {
	for _, tc := range []struct {
		state  string
		action taskAction
		ready  bool
		target string
	}{
		{"backlog", actionPick, true, "todo"}, {"backlog", actionPick, false, "backlog"}, {"todo", actionBacklog, true, "backlog"},
	} {
		t.Run(tc.state+"/"+string(tc.action)+"/"+tc.target, func(t *testing.T) {
			source := actionTestSource(t, tc.state, tc.ready)
			app := actionTestApp(t, source)
			chooseTaskAction(t, app, tc.action)
			before, _ := actionTestReadSnapshot(t, source, source.snapshot.Entry.TaskID)
			testassert.False(t, before.Entry.State != tc.state || !app.TaskActions.running, "move ran on UI goroutine")
			work := app.takePending()
			result := work().(workMsg).payload.(taskActionResult)
			app.applyWork(result)
			after, _ := actionTestReadSnapshot(t, source, source.snapshot.Entry.TaskID)
			testassert.False(t, after.Entry.State != tc.target || app.TaskActions != nil, "move result: %s", after.Entry.State)
			testassert.False(t, !tc.ready && (result.err == nil || !strings.Contains(app.CopyNotice, result.err.Error())), "board error not passed through")
			testassert.False(t, tc.ready && (result.err != nil || app.Model.Tasks[0].State != tc.target || app.CopyNotice == ""), "successful move not refreshed")
		})
	}

	source := actionTestSource(t, "todo", true)
	app := actionTestApp(t, source)
	chooseTaskAction(t, app, actionBacklog)
	_, err := source.service.Project.PutDocument(t.Context(), "", source.snapshot.Entry.TaskID, api.Document{Path: "spec.md", Text: source.snapshot.Text + "\nNew note\n", ExpectedRevision: source.snapshot.Revision}, nil)
	testassert.NoErr(t, err)
	runPendingWork(t, app)
	after, _ := actionTestReadSnapshot(t, source, source.snapshot.Entry.TaskID)
	testassert.False(t, after.Entry.State != "todo" || app.CopyNotice == "", "stale reverse move was accepted")
}

func TestTaskActionLifecycleForms(t *testing.T) {
	for _, tc := range []struct {
		state  string
		action taskAction
		result string
	}{
		{"backlog", actionArchive, "cancelled"}, {"todo", actionArchive, "duplicate"}, {"backlog", actionArchive, "wontfix"}, {"done", actionArchive, "completed"},
		{"backlog", actionTrash, "trashed"}, {"todo", actionTrash, "trashed"},
	} {
		t.Run(tc.state+"/"+tc.result, func(t *testing.T) {
			source := actionTestSource(t, tc.state, true)
			app := actionTestApp(t, source)
			pumpActionForm(app, chooseTaskAction(t, app, tc.action))
			dialog := app.TaskActions
			testassert.False(t, dialog == nil || dialog.form == nil || app.pendingWork != nil, "missing lifecycle form")
			send := func(key string) { pumpActionForm(app, app.Update(keyMsg(key))) }
			if tc.result == "cancelled" || tc.result == "duplicate" || tc.result == "wontfix" {
				count := map[string]int{"cancelled": 0, "duplicate": 1, "wontfix": 2}[tc.result]
				for i := 0; i < count; i++ {
					send("down")
				}
				send("enter")
			}
			if tc.result == "duplicate" {
				send("enter")
				testassert.False(t, app.pendingWork != nil || dialog.options.DuplicateOf != "", "blank replacement accepted")
				replacement, err := source.service.Project.NewTask(t.Context(), "", api.NewTask{Type: "feature", Slug: "replacement", Title: "Replacement", Language: "en"})
				testassert.NoErr(t, err)
				send(replacement.TaskID)
				send("enter")
			}
			send("enter")
			testassert.False(t, app.pendingWork != nil || dialog.running, "blank reason submitted")
			warning := string([]rune(uiText("actions.archive_final_warning"))[:6])
			testassert.Eq(t, strings.Contains(dialog.form.View(), warning), tc.action == actionArchive, "archive warning shown")
			send("User reason")
			send("enter")
			send("enter")
			testassert.False(t, app.pendingWork != nil || dialog.running, "blank decision submitted")
			send("User decision reference")
			send("enter")
			testassert.False(t, !dialog.running || app.pendingWork == nil, "form did not submit: %s", dialog.form.View())
			testassert.Eq(t, dialog.options.Result, tc.result, "result")
			runPendingWork(t, app)
			after, err := actionTestReadSnapshot(t, source, source.snapshot.Entry.TaskID)
			testassert.NoErr(t, err)
			target := "archived"
			if tc.action == actionTrash {
				target = "trash"
			}
			for _, want := range []string{"LIFECYCLE_DECISION", "User reason", "User decision reference", "RESULT: " + tc.result} {
				testassert.Contains(t, after.Text, want, "missing %s; notice: %s", want, app.CopyNotice)
			}
			testassert.Eq(t, after.Entry.State, target, "state; notice: %s", app.CopyNotice)
			testassert.Contains(t, app.CopyNotice, target, "notice: %s", app.CopyNotice)
			testassert.False(t, tc.result == "duplicate" && !strings.Contains(after.Text, "replacement-task"), "replacement lost")
		})
	}
}

func TestTaskActionLifecycleRejectionAndCancel(t *testing.T) {
	for _, action := range []taskAction{actionArchive, actionTrash} {
		t.Run(string(action), func(t *testing.T) {
			source := actionTestSource(t, "backlog", true)
			result := "cancelled"
			if action == actionTrash {
				result = "trashed"
			}
			for _, options := range []board.MoveOptions{
				{Result: result, Reason: " ", Decision: "decision"},
				{Result: result, Reason: "reason", Decision: " "},
			} {
				_, _, err := runTaskAction(source, action, options)
				testassert.Err(t, err, "board accepted missing authorization fields")
				after, _ := actionTestReadSnapshot(t, source, source.snapshot.Entry.TaskID)
				testassert.False(t, after.Revision != source.snapshot.Revision || after.Entry.State != "backlog", "failed lifecycle changed card")
			}
			app := actionTestApp(t, source)
			pumpActionForm(app, chooseTaskAction(t, app, action))
			app.Update(keyMsg("esc"))
			testassert.False(t, app.TaskActions != nil || app.pendingWork != nil, "cancel submitted form")
		})
	}
}

func TestTaskActionRunningIgnoresInputAndRefresh(t *testing.T) {
	source := actionTestSource(t, "backlog", true)
	app := actionTestApp(t, source)
	chooseTaskAction(t, app, actionPick)
	calls := 0
	app.GetBoard = func() (BoardPayload, error) { calls++; return BoardPayload{}, nil }
	testassert.False(t, app.refreshBoard() || calls != 0, "UI refresh can block behind write transaction")
	for _, key := range []string{"enter", "m", "q", "esc"} {
		app.Update(keyMsg(key))
	}
	app.Update(tea.MouseMsg{X: 10, Y: 10, Button: tea.MouseButtonLeft, Action: tea.MouseActionPress})
	testassert.False(t, !app.Running || !app.TaskActions.running || app.pendingWork == nil, "input discarded active move")
	app.Update(tea.KeyMsg{Type: tea.KeyCtrlC})
	testassert.True(t, app.Running, "quit discarded active write")

	dialog := app.TaskActions
	app.applyTaskActionResult(taskActionResult{id: dialog.id, sequence: dialog.sequence + 1})
	testassert.Eq(t, app.TaskActions, dialog, "stale completion consumed move")
	runPendingWork(t, app)
}

type takeoverCall struct {
	repository issue.Repository
	number     int
	options    issue.TriageOptions
}

func takeoverApp(t *testing.T, fake *fakeIssues, tasks []Task, index issue.Index, runner func(context.Context, issue.Repository, int, issue.TriageOptions) (issue.TriageOutcome, error)) (*App, *[]takeoverCall) {
	t.Helper()
	app := newApp(true, 30, tuiPageContext(), func() (BoardPayload, error) {
		return BoardPayload{Tasks: tasks}, nil
	}, func(string) (Task, error) { return Task{}, errors.New("no detail") }, "dark", 1, nil, nil)
	app.Width, app.Height = 120, 30
	app.IssueProvider = func() issue.IssueProvider { return fake }
	app.ImportIndex = func() (issue.Index, error) { return index, nil }
	app.PrepareTriage = func() (launch.TriagePreview, error) {
		return launch.TriagePreview{Agent: "claude", Launcher: "tmux"}, nil
	}
	calls := &[]takeoverCall{}
	app.TriageIssue = func(ctx context.Context, repository issue.Repository, number int, options issue.TriageOptions) (issue.TriageOutcome, error) {
		*calls = append(*calls, takeoverCall{repository: repository, number: number, options: options})
		return runner(ctx, repository, number, options)
	}
	app.refreshBoard()
	return app, calls
}

func takeoverListApp(t *testing.T, runner func(context.Context, issue.Repository, int, issue.TriageOptions) (issue.TriageOutcome, error)) (*App, *fakeIssues, *[]takeoverCall) {
	t.Helper()
	fake := newFakeIssues()
	fake.listResult = defaultPage(issuesListLimit)
	app, calls := takeoverApp(t, fake, nil, nil, runner)
	sendKeys(t, app, "g")
	return app, fake, calls
}

func TestIssuesTakeoverUnboundStartsThroughTheSharedPath(t *testing.T) {
	app, fake, calls := takeoverListApp(t, func(context.Context, issue.Repository, int, issue.TriageOptions) (issue.TriageOutcome, error) {
		return issue.TriageOutcome{Agent: "claude", Launcher: "tmux", Address: "session:win:pane"}, nil
	})

	view := appView(app)
	testassert.Contains(t, view, "i import", "unbound hint missing")
	testassert.NotContains(t, view, "g jump to card", "bound hint shown for an unbound issue")
	app.HandleKey("g")
	testassert.NotNil(t, app.Issues, "g must not jump when the issue is unbound")

	app.HandleKey("s")
	dialog := app.Takeover
	testassert.False(t, dialog == nil || dialog.phase != confirmLoading, "dialog=%+v", dialog)
	testassert.Eq(t, dialog.number, 42, "dialog=%+v", dialog)
	testassert.Contains(t, appView(app), config.Text("tui.issues_takeover_loading"), "loading dialog missing")
	testassert.Len(t, *calls, 0, "the session must not start before the confirmation")

	runPendingWork(t, app)
	testassert.False(t, dialog.phase != confirmReady || dialog.agent != "claude" || dialog.launcher != "tmux", "dialog=%+v", dialog)
	view = appView(app)
	for _, want := range []string{
		config.Text("tui.issues_takeover_title", "42"),
		"dualface/kander#42",
		config.Text("dialog.settings", "claude", "tmux"),
		config.Text("dialog.keys"),
	} {
		testassert.Contains(t, view, want, "dialog missing %q", want)
	}

	app.HandleKey("y")
	testassert.Eq(t, dialog.phase, confirmRunning, "dialog=%+v", dialog)
	runPendingWork(t, app)
	testassert.False(t, dialog.phase != confirmFinished || dialog.failed, "dialog=%+v", dialog)
	testassert.Eq(t, dialog.message, config.Text("tui.issues_takeover_started", "claude", "tmux", "session:win:pane"), "message")
	testassert.Contains(t, appView(app), config.Text("dialog.title_done"), "result dialog missing")
	testassert.Len(t, *calls, 1, "calls")
	call := (*calls)[0]

	testassert.False(t, call.number != 42 || call.options.CardID != "" || call.repository.Name != fake.repository.Name ||
		call.options.Agent != "claude" || call.options.Launcher != "tmux", "call=%+v", call)
	app.HandleKey("x")
	testassert.False(t, app.Takeover != nil || app.Issues == nil, "any key must close the result and keep the overlay: %+v", app.Takeover)
}

func TestIssuesTakeoverCancelKeepsTheBoard(t *testing.T) {
	app, _, calls := takeoverListApp(t, func(context.Context, issue.Repository, int, issue.TriageOptions) (issue.TriageOutcome, error) {
		return issue.TriageOutcome{}, nil
	})
	sendKeys(t, app, "s")
	app.HandleKey("n")
	testassert.False(t, app.Takeover != nil || app.Issues == nil, "cancel must only close the dialog: %+v", app.Takeover)
	testassert.Len(t, *calls, 0, "cancel started a session")
}

func TestIssuesBacklogSelectionOffersRefinement(t *testing.T) {
	fake := newFakeIssues()
	fake.listResult = defaultPage(issuesListLimit)
	task := Task{TaskID: "task-1", Title: "Task", State: "backlog", Document: "- WINDOW: herdr:w1:t2:w1:p3\n"}
	index := importTestIndex(fake.repository, 42, "task-1",
		time.Date(2026, 9, 10, 0, 0, 0, 0, time.UTC), time.Date(2026, 9, 10, 1, 0, 0, 0, time.UTC))
	app, _ := takeoverApp(t, fake, []Task{task}, index, func(context.Context, issue.Repository, int, issue.TriageOptions) (issue.TriageOutcome, error) {
		t.Fatal("bound issues must not start takeover from the overlay")
		return issue.TriageOutcome{}, nil
	})
	sendKeys(t, app, "g")
	keys := issuesHelpMap(app)
	testassert.Eq(t, keys["g"], config.Text("tui.jump_to_local_card"), "help missing jump key: %+v", keys)
	testassert.Eq(t, keys["s"], config.Text("tui.issues_refine_help"), "help missing refinement: %+v", keys)
	for _, unexpected := range []string{"i", "I"} {
		testassert.NoKey(t, keys, unexpected, "help still shows %s: %+v", unexpected, keys)
	}
	testassert.Contains(t, appView(app), "g jump to card", "bound footer hint missing")
}

func TestIssuesHintFollowsSelection(t *testing.T) {
	fake := newFakeIssues()
	fake.listResult = func(_ int, query issue.IssueQuery) (issue.IssuePage, error) {
		return issue.IssuePage{Limit: query.Limit, Issues: []issue.IssueSummary{
			{Number: 41, Title: "Unbound", State: "open", UpdatedAt: time.Now()},
			{Number: 42, Title: "Bound", State: "open", UpdatedAt: time.Now()},
		}}, nil
	}
	task := Task{TaskID: "task-1", Title: "Task", State: "working"}
	index := importTestIndex(fake.repository, 42, "task-1",
		time.Date(2026, 9, 10, 0, 0, 0, 0, time.UTC), time.Date(2026, 9, 10, 1, 0, 0, 0, time.UTC))
	app, _ := issuesImportApp(t, fake, []Task{task}, index, nil)
	sendKeys(t, app, "g")
	testassert.Contains(t, appView(app), "i import", "first unbound row should show import keys")
	app.HandleKey("j")
	testassert.Contains(t, appView(app), "g jump to card", "bound row should show jump key")
	app.HandleKey("k")
	testassert.Contains(t, appView(app), "i import", "returning to unbound should restore import keys")
}

func TestIssuesTakeoverRefusesForegroundLaunchers(t *testing.T) {
	app, _, calls := takeoverListApp(t, func(context.Context, issue.Repository, int, issue.TriageOptions) (issue.TriageOutcome, error) {
		return issue.TriageOutcome{}, nil
	})
	app.PrepareTriage = func() (launch.TriagePreview, error) {
		return launch.TriagePreview{Agent: "claude", Launcher: "foreground"}, nil
	}
	sendKeys(t, app, "s")
	testassert.Nil(t, app.Takeover, "foreground must not open a startable dialog: %+v", app.Takeover)
	testassert.False(t, app.Issues == nil || app.Issues.notice != config.Text("tui.start_use_cli", "foreground"), "notice=%q", app.Issues.notice)
	testassert.Len(t, *calls, 0, "calls")
}

func TestIssuesTakeoverReportsPreviewAndStartFailures(t *testing.T) {
	app, _, _ := takeoverListApp(t, func(context.Context, issue.Repository, int, issue.TriageOptions) (issue.TriageOutcome, error) {
		return issue.TriageOutcome{}, errors.New("launch boom")
	})
	app.PrepareTriage = func() (launch.TriagePreview, error) {
		return launch.TriagePreview{}, errors.New("no config")
	}
	sendKeys(t, app, "s")
	testassert.False(t, app.Takeover != nil || app.Issues.notice != config.Text("tui.issues_takeover_preview_failed", "no config"), "takeover=%+v notice=%q", app.Takeover, app.Issues.notice)

	app.PrepareTriage = func() (launch.TriagePreview, error) {
		return launch.TriagePreview{Agent: "claude", Launcher: "tmux"}, nil
	}
	sendKeys(t, app, "s", "y")
	dialog := app.Takeover
	testassert.False(t, dialog == nil || dialog.phase != confirmFinished || !dialog.failed, "dialog=%+v", dialog)
	testassert.Eq(t, dialog.message, config.Text("tui.issues_takeover_failed", "launch boom"), "message")
}

func TestIssuesTakeoverWithoutRunnerExplainsItself(t *testing.T) {
	app, _, _ := takeoverListApp(t, func(context.Context, issue.Repository, int, issue.TriageOptions) (issue.TriageOutcome, error) {
		return issue.TriageOutcome{}, nil
	})
	app.TriageIssue = nil
	sendKeys(t, app, "s")
	app.HandleKey("y")
	dialog := app.Takeover
	testassert.False(t, dialog == nil || dialog.phase != confirmFinished || dialog.message != config.Text("tui.issues_takeover_unavailable"), "dialog=%+v", dialog)
}

func TestIssuesTakeoverDropsStaleResults(t *testing.T) {
	app, _, _ := takeoverListApp(t, func(context.Context, issue.Repository, int, issue.TriageOptions) (issue.TriageOutcome, error) {
		return issue.TriageOutcome{Agent: "claude", Launcher: "tmux", Address: "a:b:c"}, nil
	})
	app.HandleKey("s")
	stalePreview := app.Takeover.sequence
	app.Takeover = nil
	app.HandleKey("s")
	dialog := app.Takeover
	testassert.NotEq(t, dialog.sequence, stalePreview, "the second dialog reused the sequence")
	app.applyTakeoverPreview(confirmWork{sequence: stalePreview, payload: launch.TriagePreview{Agent: "old", Launcher: "old"}})
	testassert.False(t, dialog.agent != "" || dialog.launcher != "", "stale preview landed: %+v", dialog)
	runPendingWork(t, app)
	app.applyTakeoverResult(confirmWork{sequence: stalePreview, payload: issue.TriageOutcome{Agent: "old"}})
	testassert.False(t, dialog.failed || dialog.message != "", "stale result landed: %+v", dialog)
}

func TestIssuesIndexRefreshIsThrottled(t *testing.T) {
	fake := newFakeIssues()
	fake.listResult = defaultPage(issuesListLimit)
	app, _ := takeoverApp(t, fake, nil, nil, func(context.Context, issue.Repository, int, issue.TriageOptions) (issue.TriageOutcome, error) {
		return issue.TriageOutcome{}, nil
	})
	now := time.Date(2026, 9, 11, 4, 0, 0, 0, time.UTC)
	app.Now = func() time.Time { return now }
	scans := 0
	app.ImportIndex = func() (issue.Index, error) { scans++; return issue.Index{}, nil }
	sendKeys(t, app, "g")
	testassert.Eq(t, scans, 1, "the list load must read the index once")

	app.issuesTick()
	testassert.Nil(t, app.pendingWork, "no request is due on the very first tick")

	now = now.Add(uiTickInterval)
	app.issuesTick()
	testassert.NotNil(t, app.pendingWork, "the content refresh was not served")
	runPendingWork(t, app)

	now = now.Add(issuesIndexInterval - uiTickInterval - time.Millisecond)
	app.issuesTick()
	testassert.Nil(t, app.pendingWork, "a tick below the throttle window queued a scan")

	now = now.Add(2 * time.Millisecond)
	app.issuesTick()
	testassert.NotNil(t, app.pendingWork, "the index scan was not queued after the throttle window")
	runPendingWork(t, app)
	testassert.Eq(t, scans, 2, "scans")
}

func TestTaskActionFormBidirectionalNavigationAndDrafts(t *testing.T) {
	t.Run("archive round trip with tab and shift-tab", func(t *testing.T) {
		source := actionTestSource(t, "todo", true)
		replacement, err := source.service.Project.NewTask(t.Context(), "", api.NewTask{Type: "feature", Slug: "replacement", Title: "Replacement", Language: "en"})
		testassert.NoErr(t, err)
		replID := replacement.TaskID
		app := actionTestApp(t, source)
		pumpActionForm(app, chooseTaskAction(t, app, actionArchive))
		dialog := app.TaskActions
		testassert.NotNil(t, dialog, "missing task actions dialog")
		send := func(key string) { pumpActionForm(app, app.Update(keyMsg(key))) }

		send("down")
		send("tab")
		testassert.Eq(t, dialog.form.step, stepActionDuplicateOf, "tab from duplicate result")
		send(replID)
		send("tab")
		testassert.Eq(t, dialog.form.step, stepActionReason, "tab from duplicate_of")
		send("initial reason")
		send("tab")
		testassert.Eq(t, dialog.form.step, stepActionDecision, "tab from reason")
		send("draft decision")

		send("shift-tab")
		testassert.Eq(t, dialog.form.step, stepActionReason, "shift-tab from decision")
		testassert.Eq(t, dialog.form.input.Value(), "initial reason", "reason draft preserved")
		send(" revised")

		send("shift-tab")
		testassert.Eq(t, dialog.form.step, stepActionDuplicateOf, "shift-tab from reason")
		testassert.Eq(t, dialog.form.input.Value(), replID, "duplicate_of draft preserved")

		send("shift-tab")
		testassert.Eq(t, dialog.form.step, stepActionResult, "shift-tab from duplicate_of")
		testassert.Eq(t, dialog.options.Result, "duplicate", "result preserved")

		send("tab")
		testassert.Eq(t, dialog.form.step, stepActionDuplicateOf, "re-enter duplicate_of")
		testassert.Eq(t, dialog.form.input.Value(), replID, "duplicate_of kept")
		send("tab")
		testassert.Eq(t, dialog.form.step, stepActionReason, "re-enter reason")
		testassert.Eq(t, dialog.form.input.Value(), "initial reason revised", "edited reason kept")
		send("tab")
		testassert.Eq(t, dialog.form.step, stepActionDecision, "re-enter decision")
		testassert.Eq(t, dialog.form.input.Value(), "draft decision", "decision draft preserved")
		send(" confirmed")
		send("tab")
		testassert.False(t, dialog.running || app.pendingWork != nil || dialog.form.done, "tab on last step must not submit")
		testassert.Eq(t, dialog.form.step, stepActionDecision, "tab on last step stays on decision")
		send(" final")
		send("enter")
		testassert.True(t, dialog.running && app.pendingWork != nil, "enter on last step must submit")
		runPendingWork(t, app)

		after, err := actionTestReadSnapshot(t, source, source.snapshot.Entry.TaskID)
		testassert.NoErr(t, err)
		testassert.Eq(t, after.Entry.State, "archived", "state")
		for _, want := range []string{"RESULT: duplicate", replID, "initial reason revised", "draft decision confirmed final"} {
			testassert.Contains(t, after.Text, want, "missing %q", want)
		}
	})

	t.Run("trash round trip keeps drafts and stays on first step", func(t *testing.T) {
		source := actionTestSource(t, "backlog", true)
		app := actionTestApp(t, source)
		pumpActionForm(app, chooseTaskAction(t, app, actionTrash))
		dialog := app.TaskActions
		send := func(key string) { pumpActionForm(app, app.Update(keyMsg(key))) }

		testassert.Eq(t, dialog.form.step, stepActionReason, "trash starts at reason")
		send("shift-tab")
		testassert.Eq(t, dialog.form.step, stepActionReason, "shift-tab at first step stays")
		send("first reason")
		send("tab")
		testassert.Eq(t, dialog.form.step, stepActionDecision, "tab advances to decision")
		send("shift-tab")
		testassert.Eq(t, dialog.form.step, stepActionReason, "shift-tab returns to reason even when decision is empty")
		testassert.Eq(t, dialog.form.input.Value(), "first reason", "reason draft preserved")
		send(" updated")
		send("enter")
		testassert.Eq(t, dialog.form.step, stepActionDecision, "enter advances to decision")
		send("user approved")
		send("tab")
		testassert.False(t, dialog.running || app.pendingWork != nil || dialog.form.done, "tab on trash last step must not submit")
		testassert.Eq(t, dialog.form.step, stepActionDecision, "tab on trash last step stays on decision")
		send("enter")
		testassert.True(t, dialog.running && app.pendingWork != nil, "enter on trash last step must submit")
		runPendingWork(t, app)

		after, err := actionTestReadSnapshot(t, source, source.snapshot.Entry.TaskID)
		testassert.NoErr(t, err)
		testassert.Eq(t, after.Entry.State, "trash", "state")
		for _, want := range []string{"RESULT: trashed", "first reason updated", "user approved"} {
			testassert.Contains(t, after.Text, want, "missing %q", want)
		}
	})
}
