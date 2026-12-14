package tui

import (
	"errors"
	"io"
	"log/slog"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/launch"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/server"
	"github.com/dualface/kander/v2/internal/terminal"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/muesli/termenv"
)

func startTestApp(state string) *App {
	app := focusTestApp()
	task := Task{TaskID: "start-task", Title: "Start", State: state, Kind: "small"}
	app.GetTask = func(string) (Task, error) { return task, nil }
	app.GetBoard = func() (BoardPayload, error) { return BoardPayload{Tasks: []Task{task}}, nil }
	app.refreshBoard()
	app.Model.ShowArchived = true
	app.Model.ColumnIndex = indexOf(app.Model.States(), state)
	app.PrepareStart = func(id string) (startRequest, error) {
		return startRequest{StartPreview: launch.StartPreview{TaskID: id, State: state, Size: "small", Agent: "claude", Launcher: "herdr"}}, nil
	}
	app.StartTask = func(startRequest) (launch.StartResult, error) { panic("unexpected launch") }
	return app
}

func TestStartConfirmationStatesAndCancellation(t *testing.T) {
	for _, state := range []string{"backlog", "todo", "working", "review", "done", "archived", "trash"} {
		t.Run(state, func(t *testing.T) {
			app := startTestApp(state)
			app.confirmSelectedStart()
			finishStartPreview(app)
			if state != "backlog" && state != "todo" {
				testassert.False(t, app.StartConfirmation != nil || app.pendingWork != nil || app.CopyNotice == "", "invalid state must only show notice")
				return
			}
			testassert.NotNil(t, app.StartConfirmation, "missing confirmation")
			text := ansi.Strip(app.View())
			for _, want := range []string{"start-task", "claude", "herdr"} {
				testassert.Contains(t, text, want, "missing %s: %s", want, text)
			}
			testassert.False(t, state == "backlog" && !strings.Contains(text, "todo"), "missing backlog move warning")
			for _, key := range []string{"esc", "n", "N"} {
				app.HandleKey(key)
				testassert.False(t, app.StartConfirmation != nil || app.pendingWork != nil || !app.Running, "cancel %q produced side effect", key)
				app.confirmSelectedStart()
				finishStartPreview(app)
			}
			for _, key := range []string{"q", "s", "enter", "ctrl-c"} {
				app.HandleKey(key)
				testassert.False(t, app.StartConfirmation == nil || app.pendingWork != nil || !app.Running, "ignored %q closed the dialog", key)
			}
		})
	}
	app := startTestApp("todo")
	app.Model.SetBoard(BoardPayload{})
	app.confirmSelectedStart()
	finishStartPreview(app)
	testassert.False(t, app.StartConfirmation != nil || app.CopyNotice == "", "empty selection must show notice")
}

func TestStartKeyContexts(t *testing.T) {
	app := startTestApp("todo")
	app.HandleKey("/")
	app.HandleKey("s")
	finishStartPreview(app)
	testassert.False(t, app.Model.Query != "s" || app.StartConfirmation != nil, "s must remain search input")
	app.HandleKey("esc")
	app.HandleKey("enter")
	app.HandleKey("s")
	finishStartPreview(app)
	testassert.False(t, app.Detail == nil || app.StartConfirmation != nil, "detail s must not start")
}

func TestStartConfirmationErrors(t *testing.T) {
	for _, launcher := range []string{"foreground", "console"} {
		app := startTestApp("backlog")
		prepare := app.PrepareStart
		app.PrepareStart = func(id string) (startRequest, error) { r, e := prepare(id); r.Launcher = launcher; return r, e }
		app.confirmSelectedStart()
		finishStartPreview(app)
		testassert.False(t, app.StartConfirmation != nil || app.pendingWork != nil || !strings.Contains(app.CopyNotice, "kander start"), "unsupported launcher must require CLI")
		_, err := runTaskStart(startRequest{StartPreview: launch.StartPreview{State: "backlog", Launcher: launcher}})
		testassert.ErrContains(t, err, "kander start", "launcher must reject before board access")
	}
	testassert.Err(t, testassert.ErrOf(runTaskStart(startRequest{StartPreview: launch.StartPreview{State: "backlog", Launcher: "herdr"}})), "unbound service must be rejected")
	app := startTestApp("todo")
	app.PrepareStart = func(string) (startRequest, error) { return startRequest{}, errors.New("config unreadable") }
	app.confirmSelectedStart()
	finishStartPreview(app)
	testassert.False(t, app.StartConfirmation == nil || !app.StartConfirmation.failed || !strings.Contains(app.StartConfirmation.message, "config unreadable"), "config error must stay in the start dialog")
	testassert.Nil(t, app.pendingWork, "config error must not claim the task")
	testassert.Contains(t, ansi.Strip(app.View()), "config unreadable", "start dialog must show the config error")
	app.HandleKey("esc")
	testassert.Nil(t, app.StartConfirmation, "closing the error dialog must not launch")
}

func TestStartBackgroundCompletion(t *testing.T) {
	for _, launcher := range []string{"herdr", "tmux", "tmux-session"} {
		for _, failed := range []bool{false, true} {
			app := startTestApp("todo")
			prepare := app.PrepareStart
			app.PrepareStart = func(id string) (startRequest, error) { r, e := prepare(id); r.Launcher = launcher; return r, e }
			calls, refreshes := 0, 0
			app.GetBoard = func() (BoardPayload, error) {
				refreshes++
				return BoardPayload{Tasks: []Task{{TaskID: "start-task", State: "working"}}}, nil
			}
			app.StartTask = func(r startRequest) (launch.StartResult, error) {
				calls++
				testassert.False(t, r.TaskID != "start-task" || r.Agent != "claude" || r.Launcher != launcher, "wrong confirmed request: %+v", r)
				if failed {
					return launch.StartResult{}, errors.New("launch broke")
				}
				return launch.StartResult{TaskID: r.TaskID, Agent: r.Agent, Plan: launch.LaunchPlan{Launcher: launcher, Target: terminal.Target{Session: "$4"}}, Outcome: launch.LaunchOutcome{Container: "@9", Pane: "%9"}, Warnings: []string{"identity warning"}}, nil
			}
			p := program{app: app}
			app.confirmSelectedStart()
			finishStartPreview(app)
			_, cmd := p.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
			testassert.False(t, cmd == nil || calls != 0 || refreshes != 0 || app.StartConfirmation == nil || app.StartConfirmation.phase != confirmRunning, "start must be asynchronous")
			app.HandleKey("/")
			testassert.False(t, app.Searching || app.StartConfirmation.phase != confirmRunning, "starting dialog must retain input")
			_, next := p.Update(cmd())
			testassert.False(t, calls != 1 || refreshes != 0 || app.StartConfirmation.phase != confirmFinished, "calls=%d refreshes=%d", calls, refreshes)
			applyWorkCmd(t, app, next)
			testassert.Eq(t, refreshes, 1, "start result did not refresh: %d", refreshes)
			if failed {
				testassert.Contains(t, app.CopyNotice, "launch broke", app.CopyNotice)
			} else {
				for _, want := range []string{"start-task", "claude", launcher, "%9", "identity warning"} {
					testassert.Contains(t, app.CopyNotice, want, app.CopyNotice)
				}
				testassert.Eq(t, app.Model.Tasks[0].State, "working", "board not refreshed")
			}
		}
	}
}

func TestStartDialogShowsTheOtherResults(t *testing.T) {
	unresolved := &launch.UnresolvedError{TaskID: "start-task", Window: "herdr:w1:p9", Reason: "discovery failed", Command: "kander"}
	cases := map[string]struct {
		result launch.StartResult
		err    error
		failed bool
		want   []string
	}{
		"unresolved": {err: unresolved, failed: true, want: []string{"started-unresolved: start-task window=herdr:w1:p9 reason=discovery failed", "--adopt --decision", "--agent <agent> --decision"}},
		"superseded": {result: launch.StartResult{TaskID: "start-task", Superseded: true}, want: []string{"start-task"}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			app := startTestApp("todo")
			app.StartTask = func(startRequest) (launch.StartResult, error) { return c.result, c.err }
			p := program{app: app}
			app.confirmSelectedStart()
			finishStartPreview(app)
			_, cmd := p.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
			p.Update(cmd())
			dialog := app.StartConfirmation
			testassert.False(t, dialog == nil || dialog.phase != confirmFinished || dialog.failed != c.failed, "dialog %+v", dialog)
			for _, want := range c.want {
				testassert.Contains(t, dialog.message, want, "missing %q: %s", want, dialog.message)
			}
			testassert.Nil(t, app.startNotice, "a start that did not succeed left the success notice")
		})
	}
}

func startRemoteTestSession(t *testing.T) *remote.Session {
	t.Helper()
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
	return &remote.Session{Client: cli, Project: cli.Project(project.ID), Info: project, Home: t.TempDir(), ServerURL: httpServer.URL}
}

func TestBacklogStartUsesControlledGate(t *testing.T) {
	session := startRemoteTestSession(t)
	before, err := session.Project.NewTask(t.Context(), "", api.NewTask{Type: "feature", Slug: "start-gate", Title: "Start gate", Language: "en"})
	testassert.NoErr(t, err)
	request := startRequest{service: session, StartPreview: launch.StartPreview{TaskID: before.TaskID, State: "backlog", Agent: "claude", Launcher: "herdr"}}
	_, err = runTaskStart(request)
	testassert.Err(t, err, "incomplete backlog contract accepted")
	after, e := session.Project.Show(t.Context(), before.TaskID)
	testassert.Nil(t, e, e)
	testassert.False(t, after.State != "backlog" || after.Revision != before.Revision || after.Text != before.Text, "failed gate changed card")
	app := startTestApp("backlog")
	app.applyStartResult(confirmWork{err: err})
	testassert.Contains(t, app.CopyNotice, strings.ReplaceAll(err.Error(), "\n", " "), "gate error not visible")
}

func TestBacklogStartMovesToTodoBeforeLaunchPreflight(t *testing.T) {
	session := startRemoteTestSession(t)
	before, err := session.Project.NewTask(t.Context(), "", api.NewTask{Type: "feature", Slug: "start-ready", Title: "Ready", Language: "en"})
	testassert.NoErr(t, err)
	text := strings.ReplaceAll(before.Text, "<FILL_IN>", "Ready")
	text = strings.Replace(text, "- SIZE: small\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: small\n- DIFFICULTY: standard\n- RISK: low\n- SCALE: S\n", 1)
	text = strings.Replace(text, "- SIZE: large\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: large\n- DIFFICULTY: hard\n- RISK: high\n- SCALE: M\n", 1)
	text = strings.Replace(text, "## DISCUSSION\n", "## DISCUSSION\n\nSELF_REVIEW: Ready\n", 1)
	testassert.NoErr(t, testassert.ErrOf(session.Project.PutDocument(t.Context(), "", before.TaskID, api.Document{Path: "spec.md", Text: text, ExpectedRevision: before.Revision}, nil)))
	t.Chdir(t.TempDir())
	t.Setenv("KANDER_CONFIG", filepath.Join(t.TempDir(), "config.json"))
	t.Setenv("HERDR_ENV", "")
	t.Setenv("HERDR_WORKSPACE_ID", "")
	_, err = runTaskStart(startRequest{service: session, StartPreview: launch.StartPreview{TaskID: before.TaskID, State: "backlog", Agent: "claude", Launcher: "herdr"}})
	testassert.Err(t, err, "missing launcher preflight failure")
	after, e := session.Project.Show(t.Context(), before.TaskID)
	testassert.Nil(t, e, e)
	testassert.False(t, after.State != "todo" || after.Text != text, "failed start must retain migrated todo: %s", after.State)
}

func TestStartConfirmationNarrowTerminalAndMouse(t *testing.T) {
	app := startTestApp("todo")
	app.confirmSelectedStart()
	finishStartPreview(app)
	for _, width := range []int{12, 40, 80} {
		app.Width, app.Height = width, 24
		view := app.View()
		for _, line := range strings.Split(view, "\n") {
			testassert.False(t, ansi.StringWidth(line) > width, "overflow at width %d", width)
		}
	}
	selected := app.Model.CurrentState()
	app.HandleMouse(1, 1, mouseBtn1Double)
	testassert.False(t, app.StartConfirmation == nil || app.Detail != nil || app.Model.CurrentState() != selected, "mouse escaped confirmation")
	app.Update(tea.KeyMsg{Type: tea.KeyCtrlC})
	testassert.False(t, app.StartConfirmation == nil || !app.Running, "Ctrl+C must be ignored on the ready dialog")
	app.HandleKey("n")
	testassert.False(t, app.StartConfirmation != nil || !app.Running, "n must cancel confirmation")
}

func TestStartResultRendersCompleteContainerAddress(t *testing.T) {
	app := startTestApp("todo")
	app.Width = 80
	const address = "kb-board-start-task-key-12345678:@9:%9"
	app.applyStartResult(confirmWork{payload: launch.StartResult{
		TaskID: "20260908-options-workflow-flowchart-task", Agent: "claude",
		Plan:    launch.LaunchPlan{Launcher: "tmux-session", Target: terminal.Target{Session: "kb-board-start-task-key-12345678"}},
		Outcome: launch.LaunchOutcome{Container: "@9", Pane: "%9"},
	}})
	lines := strings.Split(ansi.Strip(app.View()), "\n")
	footer := lines[len(lines)-1]
	for _, want := range []string{"claude", "tmux-session", address} {
		testassert.Contains(t, footer, want, "missing %q in footer %q", want, footer)
	}
	app.Width = 40
	lines = strings.Split(ansi.Strip(app.View()), "\n")
	for i, line := range lines {
		lines[i] = strings.Trim(line, " │")
	}
	testassert.Contains(t, strings.Join(lines, ""), address, "narrow result must show complete wrapped address")
	app.HandleKey("/")
	testassert.False(t, !app.Searching || app.StartConfirmation != nil, "result overlay must not capture input")
	app.CopyNoticeUntil = app.Now()
	testassert.False(t, app.startNoticeOverflows(app.Width), "expired result overlay remained")
}

func finishStartPreview(app *App) {
	if app.pendingWork != nil {
		app.applyWork(app.takePending()().(workMsg).payload)
	}
}

func TestStartPreviewUpdateDoesNoIOAndRemainsResponsive(test *testing.T) {
	app := startTestApp("todo")
	prepare := app.PrepareStart
	entered, release := make(chan struct{}), make(chan struct{})

	app.PrepareStart = func(id string) (startRequest, error) {
		close(entered)
		<-release
		return prepare(id)
	}
	app.GetTask = func(string) (Task, error) { test.Fatal("key path read card"); return Task{}, nil }
	refreshes := 0
	app.GetBoard = func() (BoardPayload, error) { refreshes++; return BoardPayload{Tasks: app.Model.Tasks}, nil }
	p := program{app: app}
	app.TaskActions = &taskActions{id: "start-task", items: []taskAction{actionStart}}
	_, cmd := p.Update(tea.KeyMsg{Type: tea.KeyEnter})
	testassert.False(test, cmd == nil || refreshes != 0 || app.StartConfirmation == nil || app.StartConfirmation.phase != confirmLoading, "same Update must open loading dialog without reading")
	select {
	case <-entered:
		test.Fatal("Update called preview synchronously")
	default:
	}
	view := ansi.Strip(app.View())
	for _, want := range []string{"start-task", "todo", t("dialog.loading")} {
		testassert.Contains(test, view, want, "missing %q: %s", want, view)
	}
	done := make(chan tea.Msg, 1)
	defer func() { close(release); <-done }()
	go func() { done <- cmd() }()
	<-entered
	p.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
	testassert.False(test, app.StartConfirmation.phase != confirmLoading || !strings.Contains(app.CopyNotice, t("dialog.loading_keys")), "loading confirmation must wait")
	app.LastRefresh = app.Now().Add(-time.Hour)
	p.Update(tickMsg(app.Now()))
	testassert.Eq(test, refreshes, 0, "preview Update must not read the board")
	testassert.False(test, app.boardInFlightSeq == 0 && !app.boardReadQueued, "preview blocked refresh")
	p.Update(tea.WindowSizeMsg{Width: 90, Height: 26})
	p.Update(tea.KeyMsg{Type: tea.KeyEsc})
	p.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'/'}})
	testassert.False(test, app.StartConfirmation != nil || !app.Searching || app.Width != 90, "background read blocked cancellation or input")
}

func TestStartPreviewDiscardsLateResults(test *testing.T) {
	for _, mode := range []string{"closed", "same-card-reopened", "other-card", "selection-changed"} {
		test.Run(mode, func(test *testing.T) {
			app := startTestApp("todo")
			app.confirmSelectedStart()
			old := app.takePending()
			if mode != "selection-changed" {
				app.HandleKey("esc")
			}
			if mode == "other-card" || mode == "selection-changed" {
				app.Model.SetBoard(BoardPayload{Tasks: []Task{{TaskID: "other-task", State: "todo"}}})
			}
			if mode == "same-card-reopened" || mode == "other-card" {
				app.confirmSelectedStart()
			}
			dialog, notice := app.StartConfirmation, app.CopyNotice
			app.applyWork(old().(workMsg).payload)
			if mode == "selection-changed" {
				testassert.Nil(test, app.StartConfirmation, "changed selection retained old dialog")
			} else if app.StartConfirmation != dialog || (dialog != nil && dialog.phase != confirmLoading) {
				test.Fatal("stale preview replaced current dialog")
			}
			testassert.Eq(test, app.CopyNotice, notice, "stale preview overwrote notice")
			if dialog != nil && mode != "selection-changed" {
				finishStartPreview(app)
				testassert.Eq(test, dialog.phase, confirmReady, "current preview discarded")
			}
		})
	}
}

func TestStartPreviewChangedStateClosesWithReason(test *testing.T) {
	app := startTestApp("todo")
	prepare := app.PrepareStart
	app.PrepareStart = func(id string) (startRequest, error) { r, e := prepare(id); r.State = "working"; return r, e }
	app.confirmSelectedStart()
	finishStartPreview(app)
	testassert.False(test, app.StartConfirmation != nil || app.CopyNotice != t("tui.start_invalid_state", "working"), "changed state must reject before launch")
}

func TestStartDialogRetainsAsyncProgressAndResultUntilKey(test *testing.T) {
	for _, failed := range []bool{false, true} {
		app := startTestApp("todo")
		app.confirmSelectedStart()
		finishStartPreview(app)
		calls := 0
		entered, release := make(chan struct{}), make(chan struct{})
		app.StartTask = func(r startRequest) (launch.StartResult, error) {
			calls++
			close(entered)
			<-release
			result := launch.StartResult{TaskID: r.TaskID, Agent: r.Agent, Plan: launch.LaunchPlan{Launcher: r.Launcher}, Warnings: []string{"session warning"}}
			if failed {
				return result, errors.New("launch failed and rolled back")
			}
			return result, nil
		}
		p := program{app: app}
		_, cmd := p.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
		testassert.False(test, calls != 0 || app.StartConfirmation.phase != confirmRunning || !strings.Contains(ansi.Strip(app.View()), t("dialog.running_keys")), "confirmation must retain asynchronous progress dialog")
		done := make(chan tea.Msg, 1)
		joined := false
		defer func() {
			if !joined {
				close(release)
				<-done
			}
		}()
		go func() { done <- cmd() }()
		<-entered
		for _, key := range []string{"y", "q", "esc", "ctrl-c", "s"} {
			app.HandleKey(key)
		}
		testassert.False(test, app.StartConfirmation.phase != confirmRunning || !app.Running || app.pendingWork != nil, "key closed progress dialog or queued another launch")
		p.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
		close(release)
		p.Update(<-done)
		joined = true
		testassert.False(test, calls != 1 || app.StartConfirmation.phase != confirmFinished, "completion lost")
		want := t("tui.start_success", "start-task", "claude", "herdr", ":")
		if failed {
			want = "launch failed and rolled back"
		}
		view := ansi.Strip(app.View())
		for _, text := range []string{want, "session warning", t("dialog.result_keys")} {
			testassert.Contains(test, view, text, "missing result %q: %s", text, view)
		}
		app.CopyNoticeUntil = app.Now()
		p.Update(tickMsg(app.Now()))
		testassert.NotNil(test, app.StartConfirmation, "result expired without key")
		p.Update(tea.KeyMsg{Type: tea.KeyCtrlC})
		testassert.False(test, app.StartConfirmation != nil || !app.Running, "result key must only close dialog")
	}
}

func TestStartDialogParagraphAndFooterLayout(test *testing.T) {
	profile := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	defer lipgloss.SetColorProfile(profile)
	p := themePalette("dark")
	for _, tc := range []struct {
		height int
		want   string
	}{
		{6, "task\n\nsettings\n\nbacklog\nkeys"},
		{7, "task\n\nsettings\n\nbacklog\n\nkeys"},
		{4, "task\nsettings\nbacklog\nkeys"},
		{3, "task\nsettings\nkeys"},
	} {
		view := viewport.New(40, tc.height)
		got := fitConfirmDialog([]string{"task", "settings", "backlog"}, "keys", 40, tc.height, p, &view)
		lines := strings.Split(ansi.Strip(got), "\n")
		for i := range lines {
			lines[i] = strings.TrimRight(lines[i], " ")
		}
		testassert.Eq(test, strings.Join(lines, "\n"), tc.want, "height %d: %q", tc.height, got)
		testassert.True(test, strings.HasSuffix(got, styleFor("popup-dim", p).Render("keys")), "hint lost dim style")
	}
	app := startTestApp("backlog")
	app.confirmSelectedStart()
	finishStartPreview(app)
	_, popup := app.renderStartConfirmation()
	lines := strings.Split(ansi.Strip(popup), "\n")
	testassert.False(test, !strings.Contains(lines[1], t("tui.start_confirm")) || !strings.Contains(lines[2], "─"), "missing options-style title and separator")
	app.Width, app.Height = 22, 60
	_, popup = app.renderStartConfirmation()
	var content strings.Builder
	for _, line := range strings.Split(ansi.Strip(popup), "\n") {
		testassert.False(test, ansi.StringWidth(line) > app.Width, "horizontal overflow")
		content.WriteString(strings.Trim(line, " │"))
	}
	testassert.False(test, !strings.Contains(content.String(), "start-task") || !strings.Contains(content.String(), "claude"), "horizontal content truncated")
}

func TestStartDialogTitleFollowsPhase(test *testing.T) {
	app := startTestApp("todo")
	app.confirmSelectedStart()
	if title := startDialogTitleText(app); !strings.Contains(title, t("dialog.loading")) || strings.Contains(title, t("tui.start_confirm")) {
		test.Fatalf("loading title: %q", title)
	}
	finishStartPreview(app)
	testassert.Contains(test, startDialogTitleText(app), t("tui.start_confirm"), "ready title")
	app.HandleKey("y")
	if title := startDialogTitleText(app); !strings.Contains(title, t("dialog.title_starting")) || strings.Contains(title, "start-task") {
		test.Fatalf("running title: %q", title)
	}
	app.applyStartResult(confirmWork{
		sequence: app.StartConfirmation.sequence,
		payload:  launch.StartResult{TaskID: "start-task", Agent: "claude", Plan: launch.LaunchPlan{Launcher: "herdr"}},
	})
	if title := startDialogTitleText(app); !strings.Contains(title, t("dialog.title_done")) || strings.Contains(title, t("tui.start_confirm")) {
		test.Fatalf("success title: %q", title)
	}

	app = startTestApp("todo")
	app.confirmSelectedStart()
	finishStartPreview(app)
	app.HandleKey("y")
	app.applyStartResult(confirmWork{sequence: app.StartConfirmation.sequence, err: errors.New("boom")})
	if title := startDialogTitleText(app); !strings.Contains(title, t("dialog.title_failed")) || strings.Contains(title, t("tui.start_confirm")) {
		test.Fatalf("failure title: %q", title)
	}
	app.StartConfirmation.message = t("tui.start_success", "start-task", "claude", "herdr", ":")
	if title := startDialogTitleText(app); !strings.Contains(title, t("dialog.title_failed")) || strings.Contains(title, t("dialog.title_done")) {
		test.Fatalf("failed flag ignored: %q", title)
	}
	app.StartConfirmation.failed = false
	app.StartConfirmation.message = t("tui.start_failed", "boom")
	if title := startDialogTitleText(app); !strings.Contains(title, t("dialog.title_done")) || strings.Contains(title, t("dialog.title_failed")) {
		test.Fatalf("success flag ignored: %q", title)
	}

	app.Width, app.Height = 12, 24
	for _, phase := range []confirmPhase{confirmLoading, confirmReady, confirmRunning, confirmFinished} {
		app.StartConfirmation.phase = phase
		_, popup := app.renderStartConfirmation()
		for _, line := range strings.Split(ansi.Strip(popup), "\n") {
			testassert.False(test, ansi.StringWidth(line) > app.Width, "overflow phase %d: %q", phase, line)
		}
	}
}

func startDialogTitleText(app *App) string {
	_, popup := app.renderStartConfirmation()
	lines := strings.Split(ansi.Strip(popup), "\n")
	if len(lines) < 2 {
		return ""
	}
	return strings.TrimSpace(strings.Trim(lines[1], " │"))
}

func TestLoadingStartWheelChangesSelectionAndDiscardsPreview(t *testing.T) {
	app := startTestApp("todo")
	app.Model.SetBoard(BoardPayload{Tasks: []Task{
		{TaskID: "start-task", State: "todo"}, {TaskID: "second-task", State: "todo"},
	}})
	app.Model.SelectTaskIndex("todo", 0)
	selected := app.Model.SelectedTask().TaskID
	app.confirmSelectedStart()
	old := app.takePending()
	app.HandleMouse(0, 0, mouseBtn5Pressed)
	testassert.False(t, app.Model.SelectedTask().TaskID == selected || app.StartConfirmation != nil, "loading dialog blocked board wheel or retained stale selection")
	app.confirmSelectedStart()
	dialog := app.StartConfirmation
	app.applyWork(old().(workMsg).payload)
	testassert.False(t, app.StartConfirmation != dialog || dialog.phase != confirmLoading, "old wheel selection overwrote new preview")
	finishStartPreview(app)
	testassert.False(t, dialog.phase != confirmReady || dialog.TaskID != app.Model.SelectedTask().TaskID, "new selection preview lost")
}

func TestStartResultViewportRetainsNarrowContent(t *testing.T) {
	t.Setenv("KANDER_LANG", "en")
	t.Setenv("KANDER_LANG_CLI", "1")
	const id = "20260908-options-workflow-flowchart-task"
	const address = "kb-board-start-task-key-12345678:@9:%9"
	const warning = "final-warning-must-remain-readable-after-notice-expires"
	for _, height := range []int{8, 10} {
		for _, failed := range []bool{false, true} {
			app := startTestApp("todo")
			app.Width, app.Height = 40, height
			prepare := app.PrepareStart
			app.PrepareStart = func(id string) (startRequest, error) { r, e := prepare(id); r.Launcher = "tmux-session"; return r, e }
			app.Model.SetBoard(BoardPayload{Tasks: []Task{{TaskID: id, State: "todo"}}})
			app.StartTask = func(r startRequest) (launch.StartResult, error) {
				result := launch.StartResult{TaskID: r.TaskID, Agent: r.Agent,
					Plan:    launch.LaunchPlan{Launcher: "tmux-session", Target: terminal.Target{Session: "kb-board-start-task-key-12345678"}},
					Outcome: launch.LaunchOutcome{Container: "@9", Pane: "%9"}, Warnings: []string{strings.Repeat("warning-prefix-", 4) + warning}}
				if failed {
					return result, errors.New("launch-rolled-back-for-" + address)
				}
				return result, nil
			}
			app.confirmSelectedStart()
			finishStartPreview(app)
			app.HandleKey("y")
			app.applyWork(app.takePending()().(workMsg).payload)
			app.CopyNoticeUntil = app.Now()
			dialog := app.StartConfirmation
			rows := map[int]string{}
			for i := 0; i < 100; i++ {
				app.View()
				for row, text := range strings.Split(ansi.Strip(dialog.bodyView.View()), "\n") {
					rows[dialog.bodyView.YOffset+row] = strings.TrimSpace(text)
				}
				before := dialog.bodyView.YOffset
				app.HandleMouse(0, 0, mouseBtn5Pressed)
				if dialog.bodyView.YOffset == before {
					break
				}
			}
			var all strings.Builder
			for i := 0; i < len(rows); i++ {
				all.WriteString(rows[i])
			}
			for _, want := range []string{address, warning} {
				if !strings.Contains(all.String(), want) {
					t.Fatalf("height=%d failed=%v missing %q: %s", height, failed, want, all.String())
				}
			}
			if app.StartConfirmation != dialog || dialog.bodyView.YOffset == 0 {
				t.Fatalf("result did not persist and scroll: height=%d failed=%v phase=%v offset=%d viewHeight=%d lines=%d", height, failed, dialog.phase, dialog.bodyView.YOffset, dialog.bodyView.Height, len(rows))
			}
			app.Width, app.Height = 100, 30
			app.View()
			testassert.Eq(t, dialog.bodyView.YOffset, 0, "resize did not clamp result scroll")
			app.HandleKey("y")
			testassert.False(t, app.StartConfirmation != nil || app.pendingWork != nil, "result key did not only close dialog")
		}
	}
}

func TestStartConfirmationShowsTierSeparately(test *testing.T) {
	useInterfaceLanguage(test, "en")
	app := newPanelApp(test)
	app.StartConfirmation = &startDialog{
		confirmDialog: confirmDialog{phase: confirmReady},
		startRequest: startRequest{
			StartPreview: launch.StartPreview{
				TaskID:   "20261208-example-task",
				State:    "todo",
				Size:     "large",
				Tier:     "frontier",
				Agent:    "agy",
				Launcher: "herdr-core",
			},
		},
	}
	_, rendered := app.renderStartConfirmation()
	plain := ansi.Strip(rendered)
	settings := confirmSettings("agy", "herdr-core")
	tierLine := t("tiers.tui_start_tier", "frontier")
	si := strings.Index(plain, "agy")
	li := strings.Index(plain, "herdr-core")
	ti := strings.Index(plain, tierLine)
	testassert.False(test, si < 0 || li < 0 || ti < 0 || !(si < ti && li < ti), "start dialog did not show tier after agent/launcher:\n%s", plain)
	testassert.NotContains(test, settings, tierLine, "confirmSettings must not include tier so issue takeover dialog stays unchanged: %q", settings)
}
