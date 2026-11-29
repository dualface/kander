package tui

import (
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/install/installtest"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/menu"
)

func TestDoctorSyncPreservesPendingSettings(t *testing.T) {
	app, panel := openPanel(t)
	panel.dirty = true
	panel.session.Config.Language = "en"
	panel.session.Config.Models.ReviewRoles["PMQA"]["model"] = "pending-model"
	before := config.DefaultConfig()
	after := config.DefaultConfig()
	after.WelcomeComplete = true
	for _, scale := range config.TaskScales {
		after.Reviewers[scale]["Security"] = "claude"
	}
	after.Models.ReviewRoles["Security"]["model"] = "opus"
	_ = app
	panel.finishDoctor(doctorResult{before: before, after: after})
	got := panel.session.Config
	if got.Language != "en" || got.Models.ReviewRoles["PMQA"]["model"] != "pending-model" {
		t.Fatal("doctor discarded pending edits")
	}
	if got.Reviewers["large"]["Security"] != "claude" || got.Models.ReviewRoles["Security"]["model"] != "opus" || !got.WelcomeComplete {
		t.Fatal("settings still contain stale values after repair")
	}
}

func TestDoctorInstallDecision(t *testing.T) {
	for _, action := range []string{"default", "escape", "confirm", "available", "offpath"} {
		t.Run(action, func(t *testing.T) {
			// An empty PATH guarantees the confirmation flow only ever meets a missing installer and never performs a real download.
			home := t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("USERPROFILE", home)
			installtest.IsolateAgentConfigEnv(t)
			t.Setenv("KANDER_CONFIG", filepath.Join(home, "config.json"))
			t.Setenv("PATH", t.TempDir())
			app, panel := openPanel(t)
			tools := menu.TerminalTools{}
			switch action {
			case "available":
				tools.Tmux.Path = "tmux"
			case "offpath":
				// Installed by the official installer but not yet on PATH: no install prompt.
				tools.Herdr.OffPath = filepath.Join(home, ".local", "bin", "herdr")
			}
			pumpPanel(panel, app.applyWork(terminalToolsResult{tools: tools}))
			if action == "available" || action == "offpath" {
				if app.pendingWork == nil || app.pendingShell != nil {
					t.Fatal("usable tools should proceed without installation")
				}
				return
			}
			if panel.current != sectionDoctor || panel.installHerdr || app.pendingShell != nil {
				t.Fatal("must wait for explicit installation confirmation")
			}
			switch action {
			case "escape":
				drivePanel(panel, keyMsg("esc"))
			case "confirm":
				drivePanel(panel, keyMsg("y"))
			default:
				drivePanel(panel, keyMsg("n"))
			}
			if action == "confirm" {
				if app.pendingShell == nil || app.pendingWork != nil {
					t.Fatal("installation must finish before further checks")
				}
				run := app.pendingShell
				app.pendingShell = nil
				run()
			} else if app.pendingShell != nil {
				t.Fatal("skipping installation must not execute the installer")
			}
			if app.pendingWork == nil {
				t.Fatal("doctor must continue after the installation decision")
			}
			wait := app.pendingCmd
			app.pendingCmd = nil
			app.applyWork(app.pendingWork())
			drainCheck(t, app, wait)
			if panel.report == nil || panel.current != "" {
				t.Fatal("doctor must show its report")
			}
			if action == "confirm" {
				failed := false
				for _, line := range panel.report.lines {
					if line.Level == menu.LevelWarning && strings.Contains(line.Text, "herdr") {
						failed = true
					}
				}
				if !failed {
					t.Fatal("installation failure must be retained in the report")
				}
			}
			drivePanel(panel, keyMsg("enter"))
			if panel.form == nil || panel.report != nil || app.Options == nil {
				t.Fatal("must return to settings after the report")
			}
		})
	}
}

// fakeDoctor replaces the doctor of the environment check: it shows the lines of first, waits
// for release, shows the lines of then, and reports when it returned.
type fakeDoctor struct {
	first, then []menu.ReportLine
	release     chan struct{}
	returned    chan struct{}
}

func stubDoctor(t *testing.T, first, then []menu.ReportLine) *fakeDoctor {
	t.Helper()
	fake := &fakeDoctor{first: first, then: then, release: make(chan struct{}), returned: make(chan struct{})}
	old := doctorReport
	doctorReport = func(_ menu.TerminalTools, show func(menu.ReportLine)) bool {
		defer close(fake.returned)
		for _, line := range fake.first {
			show(line)
		}
		<-fake.release
		for _, line := range fake.then {
			show(line)
		}
		return true
	}
	t.Cleanup(func() { doctorReport = old })
	return fake
}

// startCheck starts the environment check with usable tools and runs its background work; the
// result arrives on the returned channel.
func startCheck(t *testing.T, app *App, panel *optionsPanel) chan any {
	t.Helper()
	tools := menu.TerminalTools{}
	tools.Tmux.Path = "tmux"
	pumpPanel(panel, app.applyWork(terminalToolsResult{tools: tools}))
	if app.pendingWork == nil || app.pendingCmd == nil {
		t.Fatal("the check did not start")
	}
	work := app.pendingWork
	app.pendingWork = nil
	result := make(chan any, 1)
	go func() { result <- work() }()
	return result
}

// nextBatch runs the panel's wait for doctor lines and hands the batch to the app.
func nextBatch(t *testing.T, app *App, cmd teaCmd) teaCmd {
	t.Helper()
	msg, ok := runCmd(cmd)
	if !ok {
		t.Fatal("no doctor lines arrived")
	}
	work, isWork := msg.(workMsg)
	if !isWork {
		t.Fatalf("unexpected message %T", msg)
	}
	return app.applyWork(work.payload)
}

func reportTexts(panel *optionsPanel) []string {
	var texts []string
	for _, line := range panel.report.lines {
		texts = append(texts, line.Text)
	}
	return texts
}

// drainCheck follows the panel's waits for doctor lines until the check ended.
func drainCheck(t *testing.T, app *App, wait teaCmd) {
	t.Helper()
	for i := 0; wait != nil; i++ {
		if i > 1000 {
			t.Fatal("the check never ended")
		}
		wait = nextBatch(t, app, wait)
	}
}

// The report opens when the check starts and shows each doctor line before doctor ended; the
// last batch ends the check and applies the repaired configuration.
func TestEnvironmentCheckShowsDoctorLinesWhileItRuns(t *testing.T) {
	app, panel := openPanel(t)
	fake := stubDoctor(t, []menu.ReportLine{{Level: menu.LevelOK, Text: "worker running"}}, []menu.ReportLine{{Level: menu.LevelOK, Text: "Claude  2.1"}})
	applied := false
	oldApply := applyDoctorConfig
	applyDoctorConfig = func(*menu.Session, *config.Config, *config.Config, bool) error { applied = true; return nil }
	t.Cleanup(func() { applyDoctorConfig = oldApply })
	result := startCheck(t, app, panel)
	if panel.report == nil || panel.report.title != config.Text("tui.environment_check") {
		t.Fatal("the report did not open when the check started")
	}
	wait := app.pendingCmd
	app.pendingCmd = nil
	wait = nextBatch(t, app, wait)
	if !slices.Contains(reportTexts(panel), "worker running") {
		t.Fatalf("the first doctor line is missing while doctor runs: %v", reportTexts(panel))
	}
	select {
	case <-fake.returned:
		t.Fatal("doctor ended before the test released it")
	default:
	}
	pumpPanel(panel, panel.Update(keyMsg("esc")))
	if panel.report == nil {
		t.Fatal("the running check report closed")
	}
	close(fake.release)
	if cmd := app.applyWork(<-result); cmd != nil {
		t.Fatal("the background work answered for the feed")
	}
	if panel.doctorFeed == nil {
		t.Fatal("the check ended before its last lines arrived")
	}
	drainCheck(t, app, wait)
	if panel.doctorFeed != nil || panel.status != "" {
		t.Fatal("the check still runs after its last batch")
	}
	if texts := reportTexts(panel); !slices.Equal(texts, []string{"worker running", "Claude  2.1"}) {
		t.Fatalf("report lines %v", texts)
	}
	if !applied {
		t.Fatal("the repaired configuration was not applied")
	}
}

// A batch already taken from the feed when doctor ends still reaches the report, once and in
// order, before the check ends.
func TestEnvironmentCheckKeepsABatchTakenBeforeTheEnd(t *testing.T) {
	app, panel := openPanel(t)
	fake := stubDoctor(t, []menu.ReportLine{{Level: menu.LevelOK, Text: "first"}}, []menu.ReportLine{{Level: menu.LevelOK, Text: "last"}})
	result := startCheck(t, app, panel)
	wait := app.pendingCmd
	app.pendingCmd = nil
	taken, ok := runCmd(wait)
	if !ok {
		t.Fatal("no first batch")
	}
	close(fake.release)
	app.applyWork(<-result)
	// The batch taken before doctor ended arrives after the background work finished.
	wait = app.applyWork(taken.(workMsg).payload)
	drainCheck(t, app, wait)
	if texts := reportTexts(panel); !slices.Equal(texts, []string{"first", "last"}) {
		t.Fatalf("report lines %v", texts)
	}
	if panel.doctorFeed != nil {
		t.Fatal("the check did not end")
	}
}

// An error of the configuration repair ends the report as a warning.
func TestEnvironmentCheckReportsTheRepairError(t *testing.T) {
	app, panel := openPanel(t)
	fake := stubDoctor(t, []menu.ReportLine{{Level: menu.LevelOK, Text: "worker running"}}, nil)
	oldApply := applyDoctorConfig
	applyDoctorConfig = func(*menu.Session, *config.Config, *config.Config, bool) error { return errors.New("repair failed") }
	t.Cleanup(func() { applyDoctorConfig = oldApply })
	result := startCheck(t, app, panel)
	wait := app.pendingCmd
	app.pendingCmd = nil
	close(fake.release)
	app.applyWork(<-result)
	drainCheck(t, app, wait)
	last := panel.report.lines[len(panel.report.lines)-1]
	if last.Level != menu.LevelWarning || last.Text != "repair failed" {
		t.Fatalf("last line %+v", last)
	}
}

// The herdr install output comes before the doctor lines.
func TestEnvironmentCheckKeepsTheHerdrOutputFirst(t *testing.T) {
	app, panel := openPanel(t)
	fake := stubDoctor(t, nil, []menu.ReportLine{{Level: menu.LevelOK, Text: "doctor line"}})
	panel.doctorLines = []menu.ReportLine{{Level: menu.LevelInfo, Text: "herdr installed"}}
	panel.startDoctor(func() menu.TerminalTools { return menu.TerminalTools{} })
	work, wait := app.pendingWork, app.pendingCmd
	app.pendingWork, app.pendingCmd = nil, nil
	close(fake.release)
	app.applyWork(work())
	drainCheck(t, app, wait)
	if texts := reportTexts(panel); !slices.Equal(texts, []string{"herdr installed", "doctor line"}) {
		t.Fatalf("report lines %v", texts)
	}
}

// renderReport lays the options panel out in a small window, as a frame does.
func renderReport(panel *optionsPanel) {
	panel.content(themePalette(panel.app.Theme), 60, 8)
}

// A growing report stays at its newest lines, also for the lines of the last batch, unless the
// reader scrolled up; scrolling back to the end follows again.
func TestEnvironmentCheckReportFollowsItsNewestLines(t *testing.T) {
	app, panel := openPanel(t)
	many := func(text string) []menu.ReportLine {
		lines := make([]menu.ReportLine, 30)
		for i := range lines {
			lines[i] = menu.ReportLine{Level: menu.LevelInfo, Text: text}
		}
		return lines
	}
	fake := stubDoctor(t, many("early"), many("late"))
	result := startCheck(t, app, panel)
	wait := app.pendingCmd
	app.pendingCmd = nil
	wait = nextBatch(t, app, wait)
	renderReport(panel)
	if !panel.report.view.AtBottom() {
		t.Fatal("the report does not show its newest lines")
	}
	close(fake.release)
	app.applyWork(<-result)
	drainCheck(t, app, wait)
	renderReport(panel)
	if !panel.report.view.AtBottom() {
		t.Fatal("the lines of the last batch are below the window")
	}
	panel.Update(keyMsg("up"))
	panel.appendReport(many("more"))
	renderReport(panel)
	if panel.report.view.AtBottom() {
		t.Fatal("the report jumped to the end after the reader scrolled up")
	}
	panel.report.view.GotoBottom()
	panel.report.keepFollowing()
	panel.appendReport(many("again"))
	renderReport(panel)
	if !panel.report.view.AtBottom() {
		t.Fatal("the report did not follow again at its end")
	}
}

// Closing the options panel while doctor runs never blocks doctor: it ends, and the pending wait
// for its lines ends too.
func TestEnvironmentCheckEndsAfterThePanelClosed(t *testing.T) {
	app, panel := openPanel(t)
	many := make([]menu.ReportLine, 500)
	for i := range many {
		many[i] = menu.ReportLine{Level: menu.LevelInfo, Text: "line"}
	}
	fake := stubDoctor(t, nil, many)
	result := startCheck(t, app, panel)
	wait := app.pendingCmd
	app.pendingCmd = nil
	app.Options = nil
	close(fake.release)
	select {
	case <-fake.returned:
	case <-time.After(10 * time.Second):
		t.Fatal("doctor blocked after the panel closed")
	}
	if cmd := app.applyWork(<-result); cmd != nil {
		t.Fatal("a closed panel took the result")
	}
	msg, ok := runCmd(wait)
	if !ok || msg == nil {
		t.Fatal("the wait for doctor lines did not end")
	}
	if cmd := app.applyWork(msg.(workMsg).payload); cmd != nil {
		t.Fatal("a closed panel kept waiting for doctor lines")
	}
}
