package tui

import (
	"errors"
	"io"
	"log/slog"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/launch"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/server"
	"github.com/dualface/kander/v2/internal/terminal"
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
				if app.StartConfirmation != nil || app.pendingWork != nil || app.CopyNotice == "" {
					t.Fatal("invalid state must only show notice")
				}
				return
			}
			if app.StartConfirmation == nil {
				t.Fatal("missing confirmation")
			}
			text := ansi.Strip(app.View())
			for _, want := range []string{"start-task", "claude", "herdr"} {
				if !strings.Contains(text, want) {
					t.Fatalf("missing %s: %s", want, text)
				}
			}
			if state == "backlog" && !strings.Contains(text, "todo") {
				t.Fatal("missing backlog move warning")
			}
			for _, key := range []string{"esc", "n", "N"} {
				app.HandleKey(key)
				if app.StartConfirmation != nil || app.pendingWork != nil || !app.Running {
					t.Fatalf("cancel %q produced side effect", key)
				}
				app.confirmSelectedStart()
				finishStartPreview(app)
			}
			for _, key := range []string{"q", "s", "enter", "ctrl-c"} {
				app.HandleKey(key)
				if app.StartConfirmation == nil || app.pendingWork != nil || !app.Running {
					t.Fatalf("ignored %q closed the dialog", key)
				}
			}
		})
	}
	app := startTestApp("todo")
	app.Model.SetBoard(BoardPayload{})
	app.confirmSelectedStart()
	finishStartPreview(app)
	if app.StartConfirmation != nil || app.CopyNotice == "" {
		t.Fatal("empty selection must show notice")
	}
}

func TestStartKeyContexts(t *testing.T) {
	app := startTestApp("todo")
	app.HandleKey("/")
	app.HandleKey("s")
	finishStartPreview(app)
	if app.Model.Query != "s" || app.StartConfirmation != nil {
		t.Fatal("s must remain search input")
	}
	app.HandleKey("esc")
	app.HandleKey("enter")
	app.HandleKey("s")
	finishStartPreview(app)
	if app.Detail == nil || app.StartConfirmation != nil {
		t.Fatal("detail s must not start")
	}
}

func TestStartConfirmationErrors(t *testing.T) {
	for _, launcher := range []string{"foreground", "console"} {
		app := startTestApp("backlog")
		prepare := app.PrepareStart
		app.PrepareStart = func(id string) (startRequest, error) { r, e := prepare(id); r.Launcher = launcher; return r, e }
		app.confirmSelectedStart()
		finishStartPreview(app)
		if app.StartConfirmation != nil || app.pendingWork != nil || !strings.Contains(app.CopyNotice, "kander start") {
			t.Fatal("unsupported launcher must require CLI")
		}
		_, err := runTaskStart(startRequest{StartPreview: launch.StartPreview{State: "backlog", Launcher: launcher}})
		if err == nil || !strings.Contains(err.Error(), "kander start") {
			t.Fatalf("launcher must reject before board access: %v", err)
		}
	}
	if _, err := runTaskStart(startRequest{StartPreview: launch.StartPreview{State: "backlog", Launcher: "herdr"}}); err == nil {
		t.Fatal("unbound service must be rejected")
	}
	app := startTestApp("todo")
	app.PrepareStart = func(string) (startRequest, error) { return startRequest{}, errors.New("config unreadable") }
	app.confirmSelectedStart()
	finishStartPreview(app)
	if app.StartConfirmation == nil || !app.StartConfirmation.failed || !strings.Contains(app.StartConfirmation.message, "config unreadable") {
		t.Fatal("config error must stay in the start dialog")
	}
	if app.pendingWork != nil {
		t.Fatal("config error must not claim the task")
	}
	if !strings.Contains(ansi.Strip(app.View()), "config unreadable") {
		t.Fatal("start dialog must show the config error")
	}
	app.HandleKey("esc")
	if app.StartConfirmation != nil {
		t.Fatal("closing the error dialog must not launch")
	}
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
				if r.TaskID != "start-task" || r.Agent != "claude" || r.Launcher != launcher {
					t.Fatalf("wrong confirmed request: %+v", r)
				}
				if failed {
					return launch.StartResult{}, errors.New("launch broke")
				}
				return launch.StartResult{TaskID: r.TaskID, Agent: r.Agent, Plan: launch.LaunchPlan{Launcher: launcher, Target: terminal.Target{Session: "$4"}}, Outcome: launch.LaunchOutcome{Container: "@9", Pane: "%9"}, Warnings: []string{"identity warning"}}, nil
			}
			p := program{app: app}
			app.confirmSelectedStart()
			finishStartPreview(app)
			_, cmd := p.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
			if cmd == nil || calls != 0 || refreshes != 0 || app.StartConfirmation == nil || app.StartConfirmation.phase != confirmRunning {
				t.Fatal("start must be asynchronous")
			}
			app.HandleKey("/")
			if app.Searching || app.StartConfirmation.phase != confirmRunning {
				t.Fatal("starting dialog must retain input")
			}
			_, next := p.Update(cmd())
			if calls != 1 || refreshes != 0 || app.StartConfirmation.phase != confirmFinished {
				t.Fatalf("calls=%d refreshes=%d", calls, refreshes)
			}
			applyWorkCmd(t, app, next)
			if refreshes != 1 {
				t.Fatalf("start result did not refresh: %d", refreshes)
			}
			if failed {
				if !strings.Contains(app.CopyNotice, "launch broke") {
					t.Fatal(app.CopyNotice)
				}
			} else {
				for _, want := range []string{"start-task", "claude", launcher, "%9", "identity warning"} {
					if !strings.Contains(app.CopyNotice, want) {
						t.Fatal(app.CopyNotice)
					}
				}
				if app.Model.Tasks[0].State != "working" {
					t.Fatal("board not refreshed")
				}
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
			if dialog == nil || dialog.phase != confirmFinished || dialog.failed != c.failed {
				t.Fatalf("dialog %+v", dialog)
			}
			for _, want := range c.want {
				if !strings.Contains(dialog.message, want) {
					t.Fatalf("missing %q: %s", want, dialog.message)
				}
			}
			if app.startNotice != nil {
				t.Fatal("a start that did not succeed left the success notice")
			}
		})
	}
}

func startRemoteTestSession(t *testing.T) *remote.Session {
	t.Helper()
	store, err := server.Open(server.Options{DataDir: t.TempDir(), Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	httpServer := httptest.NewServer(store.Handler())
	t.Cleanup(httpServer.Close)
	cli, err := client.New(httpServer.URL, "test-host")
	if err != nil {
		t.Fatal(err)
	}
	cli.Retries = 0
	project, err := cli.Register(t.Context(), "test", "")
	if err != nil {
		t.Fatal(err)
	}
	return &remote.Session{Client: cli, Project: cli.Project(project.ID), Info: project, Home: t.TempDir(), ServerURL: httpServer.URL}
}

func TestBacklogStartUsesControlledGate(t *testing.T) {
	session := startRemoteTestSession(t)
	before, err := session.Project.NewTask(t.Context(), "", api.NewTask{Type: "feature", Slug: "start-gate", Title: "Start gate", Language: "en"})
	if err != nil {
		t.Fatal(err)
	}
	request := startRequest{service: session, StartPreview: launch.StartPreview{TaskID: before.TaskID, State: "backlog", Agent: "claude", Launcher: "herdr"}}
	_, err = runTaskStart(request)
	if err == nil {
		t.Fatal("incomplete backlog contract accepted")
	}
	after, e := session.Project.Show(t.Context(), before.TaskID)
	if e != nil {
		t.Fatal(e)
	}
	if after.State != "backlog" || after.Revision != before.Revision || after.Text != before.Text {
		t.Fatal("failed gate changed card")
	}
	app := startTestApp("backlog")
	app.applyStartResult(confirmWork{err: err})
	if !strings.Contains(app.CopyNotice, strings.ReplaceAll(err.Error(), "\n", " ")) {
		t.Fatal("gate error not visible")
	}
}

func TestBacklogStartMovesToTodoBeforeLaunchPreflight(t *testing.T) {
	session := startRemoteTestSession(t)
	before, err := session.Project.NewTask(t.Context(), "", api.NewTask{Type: "feature", Slug: "start-ready", Title: "Ready", Language: "en"})
	if err != nil {
		t.Fatal(err)
	}
	text := strings.ReplaceAll(before.Text, "<FILL_IN>", "Ready")
	text = strings.Replace(text, "- SIZE: small\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: small\n- DIFFICULTY: standard\n- RISK: low\n- SCALE: S\n", 1)
	text = strings.Replace(text, "- SIZE: large\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: large\n- DIFFICULTY: hard\n- RISK: high\n- SCALE: M\n", 1)
	text = strings.Replace(text, "## DISCUSSION\n", "## DISCUSSION\n\nSELF_REVIEW: Ready\n", 1)
	if _, err := session.Project.PutDocument(t.Context(), "", before.TaskID, api.Document{Path: "spec.md", Text: text, ExpectedRevision: before.Revision}, nil); err != nil {
		t.Fatal(err)
	}
	t.Chdir(t.TempDir())
	t.Setenv("KANDER_CONFIG", filepath.Join(t.TempDir(), "config.json"))
	t.Setenv("HERDR_ENV", "")
	t.Setenv("HERDR_WORKSPACE_ID", "")
	_, err = runTaskStart(startRequest{service: session, StartPreview: launch.StartPreview{TaskID: before.TaskID, State: "backlog", Agent: "claude", Launcher: "herdr"}})
	if err == nil {
		t.Fatal("missing launcher preflight failure")
	}
	after, e := session.Project.Show(t.Context(), before.TaskID)
	if e != nil {
		t.Fatal(e)
	}
	if after.State != "todo" || after.Text != text {
		t.Fatalf("failed start must retain migrated todo: %s", after.State)
	}
}

func TestStartConfirmationNarrowTerminalAndMouse(t *testing.T) {
	app := startTestApp("todo")
	app.confirmSelectedStart()
	finishStartPreview(app)
	for _, width := range []int{12, 40, 80} {
		app.Width, app.Height = width, 24
		view := app.View()
		for _, line := range strings.Split(view, "\n") {
			if ansi.StringWidth(line) > width {
				t.Fatalf("overflow at width %d", width)
			}
		}
	}
	selected := app.Model.CurrentState()
	app.HandleMouse(1, 1, mouseBtn1Double)
	if app.StartConfirmation == nil || app.Detail != nil || app.Model.CurrentState() != selected {
		t.Fatal("mouse escaped confirmation")
	}
	app.Update(tea.KeyMsg{Type: tea.KeyCtrlC})
	if app.StartConfirmation == nil || !app.Running {
		t.Fatal("Ctrl+C must be ignored on the ready dialog")
	}
	app.HandleKey("n")
	if app.StartConfirmation != nil || !app.Running {
		t.Fatal("n must cancel confirmation")
	}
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
		if !strings.Contains(footer, want) {
			t.Fatalf("missing %q in footer %q", want, footer)
		}
	}
	app.Width = 40
	lines = strings.Split(ansi.Strip(app.View()), "\n")
	for i, line := range lines {
		lines[i] = strings.Trim(line, " │")
	}
	if !strings.Contains(strings.Join(lines, ""), address) {
		t.Fatal("narrow result must show complete wrapped address")
	}
	app.HandleKey("/")
	if !app.Searching || app.StartConfirmation != nil {
		t.Fatal("result overlay must not capture input")
	}
	app.CopyNoticeUntil = app.Now()
	if app.startNoticeOverflows(app.Width) {
		t.Fatal("expired result overlay remained")
	}
}

func finishStartPreview(app *App) {
	if app.pendingWork != nil {
		app.applyWork(app.takePending()().(workMsg).payload)
	}
}
