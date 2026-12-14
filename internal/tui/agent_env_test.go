package tui

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/install"
	"github.com/dualface/kander/v2/internal/launch"
	"github.com/dualface/kander/v2/internal/liveness"
	"github.com/dualface/kander/v2/internal/menu"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/terminal"
	"github.com/dualface/kander/v2/internal/testassert"
)

const (
	agentWindowOne = "herdr:w1:t1:w1:p1"
	agentWindowTwo = "herdr:w1:t2:w1:p2"
)

// agentObserver is a fake ObserveAgents that records every call and answers
// with the reports its reply function builds.
type agentObserver struct {
	mu    sync.Mutex
	calls [][]liveness.AgentStatusInput
	reply func(liveness.AgentStatusInput) liveness.Report
}

func (o *agentObserver) observe(_ context.Context, inputs []liveness.AgentStatusInput) []liveness.Report {
	o.mu.Lock()
	o.calls = append(o.calls, inputs)
	o.mu.Unlock()
	reports := make([]liveness.Report, len(inputs))
	for index, input := range inputs {
		reports[index] = o.reply(input)
	}
	return reports
}

func (o *agentObserver) callCount() int {
	o.mu.Lock()
	defer o.mu.Unlock()
	return len(o.calls)
}

func aliveReport(runtime string) liveness.Report {
	return liveness.Report{Status: liveness.Alive, RuntimeState: runtime, Detail: "Agent status=" + runtime, ObservedAt: time.Unix(1_700_000_000, 0)}
}

// agentTestApp shows the given cards and observes them with fake reports.
func agentTestApp(tasks []Task, reply func(liveness.AgentStatusInput) liveness.Report) (*App, *agentObserver, *time.Time) {
	app := refreshTestApp(func() (BoardPayload, error) { return BoardPayload{Tasks: tasks}, nil }, nil)
	app.Model.SetBoard(BoardPayload{Tasks: tasks})
	app.LastRefresh = app.Now()
	now := app.Now()
	app.Now = func() time.Time { return now }
	observer := &agentObserver{reply: reply}
	app.ObserveAgents = observer.observe
	return app, observer, &now
}

// working answers every input with a working agent.
func working(liveness.AgentStatusInput) liveness.Report { return aliveReport("working") }

func inFlightTasks() []Task {
	return []Task{
		{TaskID: "20260915-working-task", Title: "working", State: "working", Session: "claude s1", Window: agentWindowOne},
		{TaskID: "20260915-review-task", Title: "review", State: "review", Session: "claude s2", Window: agentWindowTwo},
	}
}

func TestAgentStatusClassifiesReports(t *testing.T) {
	for _, tc := range []struct {
		report liveness.Report
		want   agentClass
	}{
		{aliveReport("working"), agentWorking},
		{aliveReport("blocked"), agentBlocked},
		{aliveReport("idle"), agentWaiting},
		{aliveReport("done"), agentWaiting},
		{aliveReport("unknown"), agentUnknown},
		{aliveReport(liveness.RuntimeUnreported), agentUnreported},
		{liveness.Report{Status: liveness.Unknown, RuntimeState: liveness.RuntimeUnreported}, agentUnknown},
		{liveness.Report{Status: liveness.Stopped}, agentLost},
		{liveness.Report{Status: liveness.Unknown}, agentUnknown},
	} {
		if got := agentClassOf(tc.report); got != tc.want {
			t.Fatalf("%+v: class %d, want %d", tc.report, got, tc.want)
		}
	}
	glyphs := map[string]bool{}
	for _, glyph := range agentClassGlyphs {
		glyphs[glyph] = true
	}
	testassert.Eq(t, len(glyphs), 6, "display classes share glyphs: %v", agentClassGlyphs)
}

func TestAgentStatusSkipsCardsWithoutObservableAgent(t *testing.T) {
	app, observer, _ := agentTestApp([]Task{
		{TaskID: "20260915-todo-task", State: "todo", Session: "claude s1", Window: agentWindowOne},
		{TaskID: "20260915-tmux-task", State: "working", Session: "claude s1", Window: "tmux:$1:@1:%1"},
		{TaskID: "20260915-self-task", State: "working"},
	}, working)
	program{app: app}.Update(tickMsg(app.Now()))
	finishQueuedWork(t, app)
	testassert.Eq(t, observer.callCount(), 0, "observed without observable cards: %v", observer.calls)
}

func TestAgentStatusObservesOnIntervalAndShowsMarks(t *testing.T) {
	app, observer, now := agentTestApp(inFlightTasks(), func(input liveness.AgentStatusInput) liveness.Report {
		if input.TaskID == "20260915-review-task" {
			return aliveReport("blocked")
		}
		return aliveReport("working")
	})
	program{app: app}.Update(tickMsg(*now))
	testassert.NotEq(t, app.agents.inFlight, 0, "tick Update did not start an observation")
	app.cancelAgentStatus()
	app.agents.last = time.Time{}
	app.agentStatusTick()
	finishQueuedWork(t, app)
	testassert.False(t, observer.callCount() != 1 || len(observer.calls[0]) != 2, "calls=%v", observer.calls)
	if got := observer.calls[0][0]; got.Session != "claude s1" || got.Window != agentWindowOne {
		t.Fatalf("input=%+v", got)
	}
	for _, step := range []time.Duration{time.Second, 3 * time.Second} {
		*now = now.Add(step)
		app.agentStatusTick()
		finishQueuedWork(t, app)
	}
	if observer.callCount() != 1 {
		t.Fatalf("observed before the interval: %d", observer.callCount())
	}
	*now = now.Add(time.Second)
	app.agentStatusTick()
	finishQueuedWork(t, app)
	if observer.callCount() != 2 {
		t.Fatalf("did not observe after the interval: %d", observer.callCount())
	}

	working, review := app.Model.Tasks[0], app.Model.Tasks[1]
	if !strings.HasPrefix(app.boardCardLines(working, 40)[0], agentClassGlyphs[agentWorking]+" working") {
		t.Fatalf("title=%q", app.boardCardLines(working, 40)[0])
	}
	testassert.Eq(t, app.blockedCount([]Task{working, review}), 1, "blocked card not counted")
	app.Model.FocusState("review")
	if view := ansi.Strip(app.View()); !strings.Contains(view, "1 "+agentClassGlyphs[agentBlocked]+"1") {
		t.Fatalf("panel title lacks the blocked count:\n%s", view)
	}
}

func TestAgentStatusRefreshKeyAndInFlightLimit(t *testing.T) {
	started, release := make(chan struct{}, 4), make(chan struct{})
	app, observer, now := agentTestApp(inFlightTasks(), working)
	app.ObserveAgents = func(ctx context.Context, inputs []liveness.AgentStatusInput) []liveness.Report {
		started <- struct{}{}
		<-release
		return observer.observe(ctx, inputs)
	}
	p := program{app: app}
	app.agentStatusTick()
	cmd := app.takeAgentStatus()
	testassert.NotNil(t, cmd, "tick did not start an observation")
	done := make(chan tea.Msg, 1)
	go func() { done <- cmd() }()
	<-started
	p.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'/'}})
	testassert.True(t, app.Searching, "observation blocked Update")
	p.Update(tea.KeyMsg{Type: tea.KeyEsc})
	*now = now.Add(agentStatusInterval)
	app.agentStatusTick()
	p.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'r'}})
	testassert.Nil(t, app.takeAgentStatus(), "a second observation started while one was in flight")
	first := app.agents.inFlight
	close(release)
	p.Update(<-done)
	testassert.True(t, testassert.OkOf(app.agentStatusFor(app.Model.Tasks[0])), "result was not applied")
	testassert.False(t, app.agents.inFlight == 0 || app.agents.inFlight == first, "r did not start an observation after the in-flight one")
}

func TestAgentStatusDropsStaleAndCancelsOnQuit(t *testing.T) {
	app, _, _ := agentTestApp(inFlightTasks(), working)
	canceled := make(chan struct{})
	app.ObserveAgents = func(ctx context.Context, inputs []liveness.AgentStatusInput) []liveness.Report {
		<-ctx.Done()
		close(canceled)
		return []liveness.Report{aliveReport("working"), aliveReport("working")}
	}
	app.requestAgentStatus()
	cmd := app.takeAgentStatus()
	result := make(chan tea.Msg, 1)
	go func() { result <- cmd() }()
	app.requestQuit()
	select {
	case <-canceled:
	case <-time.After(2 * time.Second):
		t.Fatal("quit left the observation running")
	}
	app.applyWork((<-result).(workMsg).payload)
	testassert.Eq(t, len(app.agents.statuses), 0, "a canceled observation was applied")
}

func TestAgentStatusMarkFollowsWindowAndKeepsGeometry(t *testing.T) {
	app, _, _ := agentTestApp(inFlightTasks(), working)
	app.requestAgentStatus()
	finishQueuedWork(t, app)
	task := app.Model.Tasks[0]
	p := themePalette(app.themeName())
	marked := app.renderCard(p, task.State, task, 30, false, groupRail{})
	plain := task
	plain.Window = agentWindowTwo
	unmarked := app.renderCard(p, plain.State, plain, 30, false, groupRail{})
	testassert.NotContains(t, ansi.Strip(unmarked[0]), agentClassGlyphs[agentWorking], "a status observed at another WINDOW was shown")
	for index := range marked {
		if displayWidth(ansi.Strip(marked[index])) != displayWidth(ansi.Strip(unmarked[index])) {
			t.Fatalf("line %d width %q vs %q", index, ansi.Strip(marked[index]), ansi.Strip(unmarked[index]))
		}
	}
	if line := ansi.Strip(marked[0]); !strings.HasPrefix(line, " "+agentClassGlyphs[agentWorking]+" ") {
		t.Fatalf("mark line %q", line)
	}
	if narrow := app.boardCardLines(task, 1)[0]; displayWidth(narrow) > 1 {
		t.Fatalf("narrow card overflowed: %q", narrow)
	}
}

// An agent that does not report OSC 7501 shows its own mark on the title and
// in the detail line, not the unknown mark.
func TestAgentStatusShowsUnreportedMark(t *testing.T) {
	app, _, _ := agentTestApp(inFlightTasks(), func(liveness.AgentStatusInput) liveness.Report {
		return aliveReport(liveness.RuntimeUnreported)
	})
	app.requestAgentStatus()
	finishQueuedWork(t, app)
	task := app.Model.Tasks[0]
	if title := app.boardCardLines(task, 40)[0]; !strings.HasPrefix(title, "◌ working") {
		t.Fatalf("title=%q", title)
	}
	testassert.Contains(t, app.agentStatusLine(task), "◌ "+config.Text("tui.agent_status_unreported"), "line")
}

func TestAgentStatusDetailLineIsSanitized(t *testing.T) {
	app, _, _ := agentTestApp(inFlightTasks(), func(liveness.AgentStatusInput) liveness.Report {
		report := aliveReport("idle")
		report.Detail = "pane\x1b[31m red\x1b[0m\x07 gone\nnext"
		return report
	})
	app.requestAgentStatus()
	finishQueuedWork(t, app)
	line := app.agentStatusLine(app.Model.Tasks[0])
	testassert.False(t, !strings.Contains(line, "pane red gone next") || strings.ContainsAny(line, "\x1b\x07\n"), "line=%q", line)
	rule := ansi.Strip(app.detailRule(themePalette(app.themeName()), app.Model.Tasks[0], 60))
	testassert.False(t, displayWidth(rule) != 60 || !strings.Contains(rule, agentClassGlyphs[agentWaiting]), "rule=%q", rule)
}

func TestAgentStatusHelpLegendListsEveryMark(t *testing.T) {
	app, _, _ := agentTestApp(inFlightTasks(), working)
	groups := app.boardHelpGroups()
	legend := groups[len(groups)-1].Entries
	testassert.Eq(t, len(legend), len(agentClassGlyphs), "legend=%v", legend)
	for index, class := range []agentClass{agentWorking, agentBlocked, agentWaiting, agentLost, agentUnreported, agentUnknown} {
		if legend[index].Keys != agentClassGlyphs[class] || legend[index].Desc == "" {
			t.Fatalf("entry %d=%+v", index, legend[index])
		}
	}
}

func TestAgentStatusBlockedCountOnNarrowTabs(t *testing.T) {
	for _, compact := range []bool{false, true} {
		app := stripBoardApp(t, 64, 20)
		app.Compact = compact
		for index := range app.Model.Tasks {
			if app.Model.Tasks[index].State == "working" {
				app.Model.Tasks[index].Window = agentWindowOne
				app.agents.statuses = map[string]agentStatus{
					app.Model.Tasks[index].TaskID: {class: agentBlocked, window: agentWindowOne},
				}
			}
		}
		testassert.True(t, app.columnStripVisible(), "width 64 should show tabs")
		testassert.Contains(t, viewLine(app, panelTopRow), "working 1 "+agentClassGlyphs[agentBlocked]+"1", "compact=%v: tab lacks the blocked count", compact)
	}
}

const labelClientID = "c-42f1216e5b1c-lab5900"

func labelTestApp() *App {
	app := refreshTestApp(nil, nil)
	app.Context.Unassigned = "unassigned"
	return app
}

func claimedTask(owner, status, client string) Task {
	return Task{TaskID: "20261127-label-task", Title: "label", State: "working", Owner: owner, ClaimStatus: status, ClaimClientID: client}
}

func TestExecutionLabel(t *testing.T) {
	app := labelTestApp()
	for _, tc := range []struct {
		name string
		task Task
		want string
	}{
		{"active", claimedTask("claude", api.ClaimActive, labelClientID), "claude@lab5900"},
		{"lapsed", claimedTask("codex", api.ClaimLapsed, labelClientID), "codex@lab5900"},
		{"lost", claimedTask("claude", api.ClaimLost, labelClientID), "claude@lab5900"},
		{"no host in id", claimedTask("claude", api.ClaimActive, "c-42f1216e5b1c"), "claude@c-42f1216e5b1c"},
		{"foreign id", claimedTask("claude", api.ClaimActive, "worker-7"), "claude@worker-7"},
		{"empty owner", claimedTask("", api.ClaimActive, labelClientID), "unassigned@lab5900"},
		{"released", claimedTask("claude", api.ClaimReleased, labelClientID), "claude"},
		{"no claim", claimedTask("claude", "", ""), "claude"},
		{"empty client id", claimedTask("claude", api.ClaimActive, ""), "claude"},
		{"no claim no owner", claimedTask("", "", ""), "unassigned"},
	} {
		testassert.CheckEq(t, app.executionLabel(tc.task), tc.want, "%s: executionLabel", tc.name)
	}
}

func TestCardMetaLineShowsExecutionHost(t *testing.T) {
	app := labelTestApp()
	claimed := claimedTask("claude", api.ClaimActive, labelClientID)
	if line := app.cardMetaLine(claimed, app.Width); !strings.Contains(line, " claude@lab5900 ") {
		t.Fatalf("card meta line %q has no execution host", line)
	}
	plain := claimedTask("claude", "", "")
	if line := app.cardMetaLine(plain, app.Width); !strings.Contains(line, " claude ") || strings.Contains(line, "@") {
		t.Fatalf("card meta line without claim changed: %q", line)
	}
}

// detailMetaLine renders the detail view of task and returns its metadata row.
func detailMetaLine(t *testing.T, app *App, task Task) string {
	t.Helper()
	app.Detail = &task
	rows := strings.Split(ansi.Strip(app.renderDetailView()), "\n")
	if len(rows) <= detailMetaRow {
		t.Fatalf("detail view has %d rows, want more than %d", len(rows), detailMetaRow)
	}
	return rows[detailMetaRow]
}

func TestDetailMetaShowsExecutionHost(t *testing.T) {
	app := labelTestApp()
	if line := detailMetaLine(t, app, claimedTask("claude", api.ClaimActive, labelClientID)); !strings.Contains(line, " claude@lab5900") {
		t.Fatalf("detail metadata row %q has no execution host", line)
	}
	line := detailMetaLine(t, app, claimedTask("claude", api.ClaimReleased, labelClientID))
	testassert.False(t, !strings.Contains(line, " claude") || strings.Contains(line, "@"), "detail metadata row of a released claim changed: %q", line)
}

// A herdr-core card is observed like a herdr or luvus card: its terminal
// reports the agent identity and status.
func TestAgentObservableHerdrCoreCard(t *testing.T) {
	for _, state := range []string{"working", "review"} {
		testassert.True(t, agentObservable(Task{State: state, Window: "herdr-core:t8"}), "%s herdr-core card is not observed", state)
	}
	testassert.False(t, agentObservable(Task{State: "done", Window: "herdr-core:t8"}), "done card observed")
}

func TestOptionsLauncherOffersHerdrCore(t *testing.T) {
	savedDirs := terminal.DefinitionDirs
	terminal.DefinitionDirs = func() []terminal.DefinitionDir { return nil }
	terminal.ReloadDefinitions()
	t.Cleanup(func() {
		terminal.DefinitionDirs = savedDirs
		terminal.ReloadDefinitions()
	})
	bin := t.TempDir()
	name := "hc"
	if runtime.GOOS == "windows" {
		name += ".cmd"
	}
	t.Setenv("PATH", bin)
	offered := func(panel *optionsPanel) (string, bool) {
		for _, choice := range panel.session.LauncherChoices() {
			if choice.Value == "herdr-core" {
				return choice.Label, true
			}
		}
		return "", false
	}
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	// Another launcher is configured, so only detection can offer herdr-core:
	// a configured launcher stays listed whether it is installed or not.
	cfg.Launcher = "foreground"
	_, panel := openPanel(t, cfg)
	if label, ok := offered(panel); ok {
		t.Fatalf("herdr-core offered without hc: %q", label)
	}
	testassert.NoErr(t, os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\nexit 0\n"), 0o755))
	if label, ok := offered(panel); !ok || label != uiText("herdr_core.menu_choice") {
		t.Fatalf("installed hc is not offered: %q %t", label, ok)
	}

	cfg.Launcher = "herdr-core"
	app, panel := openPanel(t, cfg)
	app.Height = 80
	pumpPanel(panel, panel.openSection(sectionExecution))
	testassert.False(t, panel.bind == nil || panel.bind.launcher != "herdr-core", "launcher field: %+v", panel.bind)
	_, view := panel.view()
	if plain := ansi.Strip(view); !strings.Contains(plain, uiText("herdr_core.menu_choice")) {
		t.Fatalf("launcher field does not show herdr-core:\n%s", plain)
	}
}

// snapshotTerminal makes the test process a terminal without the execution variables of an
// agent session, with its own client home, and returns that home.
func snapshotTerminal(t *testing.T) string {
	t.Helper()
	for _, name := range []string{"KANDER_EXECUTION_ID", "KANDER_COORDINATOR_EXECUTION_ID", "KANDER_START_ORDER"} {
		t.Setenv(name, "")
		testassert.NoErr(t, os.Unsetenv(name))
	}
	t.Cleanup(remote.UseInteractiveTerminalForTest(func() bool { return true }))
	home := filepath.Join(t.TempDir(), "client")
	t.Setenv(remote.EnvClientHome, home)
	return home
}

// Bare kander records the interactive snapshot at its startup check, as the last entry of the
// run: after the install flow that may record one too.
func TestBareKanderRecordsTheSnapshot(t *testing.T) {
	startupGateTestEnv(t)
	home := snapshotTerminal(t)
	stubStartupInstall(t, menu.StartupInstall{Enter: true, StepsPending: true}, true)
	bindStartupService(t)
	testassert.Eq(t, Run(), 0, "Run exit")
	snapshot, ok, err := remote.ReadInteractiveEnv(home)
	testassert.False(t, !ok || err != nil || snapshot.Command != remote.InteractiveEnvTUI, "snapshot %+v ok=%v err=%v", snapshot, ok, err)
}

// A start that skips the startup check (right after install) records nothing, and neither does
// a process without a terminal.
func TestBareKanderSkipsTheSnapshot(t *testing.T) {
	t.Run("post install", func(t *testing.T) {
		startupGateTestEnv(t)
		home := snapshotTerminal(t)
		t.Setenv(install.EnvPostInstall, "1")
		bindStartupService(t)
		testassert.Eq(t, Run(), 0, "Run exit")
		if _, err := os.Stat(remote.InteractiveEnvPath(home)); !os.IsNotExist(err) {
			t.Fatalf("a snapshot after install: %v", err)
		}
	})
	t.Run("no terminal", func(t *testing.T) {
		startupGateTestEnv(t)
		home := snapshotTerminal(t)
		t.Cleanup(remote.UseInteractiveTerminalForTest(func() bool { return false }))
		stampStartupVersion(t)
		bindStartupService(t)
		testassert.Eq(t, Run(), 0, "Run exit")
		if _, err := os.Stat(remote.InteractiveEnvPath(home)); !os.IsNotExist(err) {
			t.Fatalf("a snapshot without a terminal: %v", err)
		}
	})
}

// stubRunningOtherBinary makes the running binary another binary beside a Homebrew kander.
func stubRunningOtherBinary(t *testing.T, inSourceTree bool) install.OtherBinary {
	t.Helper()
	other := install.OtherBinary{
		Running: "/home/u/.local/bin/kander", Version: "2.0.0-beta.4", InSourceTree: inSourceTree,
		Brew: install.BrewKander{Link: "/home/linuxbrew/.linuxbrew/bin/kander", Formula: install.BrewFormulaBeta, Version: "2.0.0-beta.4"},
	}
	old := runningOtherBinary
	runningOtherBinary = func() (install.OtherBinary, bool) { return other, true }
	t.Cleanup(func() { runningOtherBinary = old })
	return other
}

// enterReader records whether Run waited for Enter.
type enterReader struct{ read bool }

func (r *enterReader) Read(p []byte) (int, error) {
	if r.read {
		return 0, io.EOF
	}
	r.read = true
	return copy(p, "\n"), nil
}

// startupMustNotRun fails the test when Run reaches the copy question, the startup install
// check, or the version refresh.
func startupMustNotRun(t *testing.T) {
	t.Helper()
	oldCopy, oldCheck, oldRefresh := checkStartupCopy, checkStartupInstall, refreshForVersion
	checkStartupCopy = func() (bool, int) { t.Error("offered the binary copy"); return false, 0 }
	checkStartupInstall = func() menu.StartupInstall { t.Error("ran the startup install check"); return menu.StartupInstall{} }
	refreshForVersion = func() menu.VersionRefresh { t.Error("ran the version refresh"); return menu.VersionRefresh{} }
	t.Cleanup(func() { checkStartupCopy, checkStartupInstall, refreshForVersion = oldCopy, oldCheck, oldRefresh })
}

func captureAck(t *testing.T, in io.Reader) *bytes.Buffer {
	t.Helper()
	out := &bytes.Buffer{}
	oldIn, oldOut := doctorAckIn, doctorAckOut
	doctorAckIn, doctorAckOut = in, out
	t.Cleanup(func() { doctorAckIn, doctorAckOut = oldIn, oldOut })
	return out
}

// Another binary beside a Homebrew kander warns, waits for Enter, and opens the board without
// the install flow, the version refresh, or the copy question.
func TestOtherBinaryWarnsAndOpensTheBoard(t *testing.T) {
	startupGateTestEnv(t)
	other := stubRunningOtherBinary(t, false)
	startupMustNotRun(t)
	enter := &enterReader{}
	out := captureAck(t, enter)
	bindStartupService(t)
	testassert.Eq(t, Run(), 0, "Run exit")
	text := out.String()
	testassert.False(t, !enter.read || !strings.HasPrefix(text, other.StartupWarning()) || !strings.HasSuffix(text, config.Text("install.brew_press_enter")), "waited=%v output:\n%s", enter.read, text)
}

// A development build in a source tree only prints the warning; a missing configuration does
// not bring the first-launch doctor back either.
func TestOtherBinaryInSourceTreeDoesNotWait(t *testing.T) {
	doctorRan, _ := startupGateTestEnv(t)
	testassert.NoErr(t, os.Remove(os.Getenv(config.EnvConfig)))
	other := stubRunningOtherBinary(t, true)
	startupMustNotRun(t)
	enter := &enterReader{}
	out := captureAck(t, enter)
	bindStartupService(t)
	testassert.Eq(t, Run(), 0, "Run exit")
	if enter.read || *doctorRan || !strings.HasPrefix(out.String(), other.StartupWarning()) ||
		strings.Contains(out.String(), config.Text("install.brew_press_enter")) {
		t.Fatalf("waited=%v doctor=%v output:\n%s", enter.read, *doctorRan, out.String())
	}
}

func withoutJournalOutput(t *testing.T, run func()) {
	t.Helper()
	file, err := os.CreateTemp(t.TempDir(), "terminal")
	testassert.NoErr(t, err)
	out, stderr := os.Stdout, os.Stderr
	defer func() { os.Stdout, os.Stderr = out, stderr; _ = file.Close() }()
	os.Stdout, os.Stderr = file, file
	run()
	info, err := file.Stat()
	testassert.False(t, err != nil || info.Size() != 0, "journal bypassed TUI output channel: %v %v", info, err)
}

func TestJournalWarningsReachRefreshDetailAndBacklogStart(t *testing.T) {
	root := t.TempDir()
	for _, state := range board.States {
		testassert.NoErr(t, os.Mkdir(filepath.Join(root, state), 0700))
	}
	path, err := board.NewTask(root, "feature", "journal-notice", "Journal notice", "en", false)
	testassert.NoErr(t, err)
	id := filepath.Base(path)
	before, err := board.ReadSnapshot(root, id)
	testassert.NoErr(t, err)
	text := strings.ReplaceAll(before.Text, "<FILL_IN>", "Ready")
	text = strings.Replace(text, "- SIZE: small\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: small\n- DIFFICULTY: standard\n- RISK: low\n- SCALE: S\n", 1)
	text = strings.Replace(text, "- SIZE: large\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: large\n- DIFFICULTY: hard\n- RISK: high\n- SCALE: M\n", 1)
	text = strings.Replace(text, "## DISCUSSION\n", "## DISCUSSION\n\nSELF_REVIEW: Ready\n", 1)
	testassert.NoErr(t, os.WriteFile(filepath.Join(path, "spec.md"), []byte(text), 0600))
	testassert.NoErr(t, os.WriteFile(filepath.Join(root, ".kander", "operations", "legacy.json"), []byte(`{"schema":1,"operation_id":"legacy","phase":"committed"}`), 0600))
	testassert.NoErr(t, os.WriteFile(filepath.Join(root, ".kander", "migrations", "cleanup-blocked"), []byte("preserve"), 0600))
	t.Setenv("KANDER_CONFIG", filepath.Join(t.TempDir(), "config.json"))
	t.Setenv("HERDR_ENV", "")
	t.Setenv("HERDR_WORKSPACE_ID", "")
	app := startTestApp("backlog")
	app.GetBoard = func() (BoardPayload, error) { return board.BoardPayloadContext(t.Context(), root) }
	app.GetTask = func(id string) (Task, error) {
		var warnings board.WarningLog
		snapshot, err := board.ReadSnapshotWithWarnings(root, id, &warnings)
		if err != nil {
			return Task{}, err
		}
		summary := board.TaskSummaryOf(snapshot.Entry, snapshot.Text)
		summary.Document = snapshot.Text
		summary.Warnings = warnings.Messages()
		return summary, nil
	}
	withoutJournalOutput(t, func() {
		app.refreshBoard()
		testassert.Contains(t, app.CopyNotice, "kander server maintain --project NAME", "refresh warning not visible")
		app.openDetail()
		finishQueuedWork(t, app)
		testassert.False(t, app.Detail == nil || len(app.Detail.Warnings) != 1, "detail warning not retained")
		var startWarnings board.WarningLog
		testassert.NoErr(t, testassert.ErrOf(board.ReadSnapshotWithWarnings(root, id, &startWarnings)))
		app.applyStartResult(confirmWork{
			payload: launch.StartResult{TaskID: id, Warnings: append(startWarnings.Messages(), "cleanup-blocked")},
			err:     errors.New("launcher preflight failed"),
		})
		testassert.False(t, !strings.Contains(app.CopyNotice, "cleanup-blocked") || !strings.Contains(app.CopyNotice, "kander server maintain --project NAME"), "start warnings not visible: %s", app.CopyNotice)
	})
}

func TestTaskActionJournalWarningsUseNotice(t *testing.T) {
	for _, action := range []taskAction{actionPick, actionBacklog, actionArchive, actionTrash} {
		t.Run(string(action), func(t *testing.T) {
			state := "backlog"
			if action == actionBacklog {
				state = "todo"
			}
			source := actionTestSource(t, state, true)
			for _, dir := range []string{"operations", "migrations"} {
				testassert.NoErr(t, os.MkdirAll(filepath.Join(source.root, ".kander", dir), 0700))
			}
			testassert.NoErr(t, os.WriteFile(filepath.Join(source.root, ".kander", "operations", "legacy.json"), []byte(`{"schema":1,"operation_id":"legacy","phase":"committed"}`), 0600))
			testassert.NoErr(t, os.WriteFile(filepath.Join(source.root, ".kander", "migrations", "cleanup-blocked"), []byte("preserve"), 0600))
			t.Setenv(board.EnvBoardDir, source.root)
			app := actionTestApp(t, source)
			app.LoadTaskActions = loadTaskActionSource
			withoutJournalOutput(t, func() {
				chooseTaskAction(t, app, action)
				testassert.Contains(t, app.CopyNotice, "kander server maintain --project NAME", "load warning hidden")
				if action == actionArchive || action == actionTrash {
					result := "cancelled"
					if action == actionTrash {
						result = "trashed"
					}
					app.TaskActions.options = board.MoveOptions{Result: result, Reason: "User reason", Decision: "User reference"}
					app.queueTaskAction()
				}
				runPendingWork(t, app)
				testassert.False(t, !strings.Contains(app.CopyNotice, "cleanup-blocked") || !strings.Contains(app.CopyNotice, "kander server maintain --project NAME"), "move warning hidden: %s", app.CopyNotice)
			})
		})
	}
}
