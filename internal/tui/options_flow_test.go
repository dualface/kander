package tui

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/flow"
	"github.com/dualface/kander/v2/internal/i18n"
	"github.com/dualface/kander/v2/internal/i18n/langtest"
	"github.com/dualface/kander/v2/internal/install/installtest"
	"github.com/dualface/kander/v2/internal/menu"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestFlowRootAndReadOnlySession(t *testing.T) {
	app, panel := openPanel(t)
	root := ansi.Strip(panel.form.View())
	if a, b, c := strings.Index(root, config.Text("tui.workflow")), strings.Index(root, config.Text("flow.title")), strings.Index(root, config.Text("tui.environment_check")); a < 0 || b <= a || c <= b {
		t.Fatalf("wrong root order: %s", root)
	}
	before := config.Clone(panel.session.Config)
	path := os.Getenv(config.EnvConfig)
	disk, err := os.ReadFile(path)
	testassert.NoErr(t, err)
	moveRootTo(t, panel, sectionFlow)
	drivePanel(panel, keyMsg("enter"))
	testassert.False(t, panel.report == nil || panel.report.title != config.Text("flow.title") || panel.dirty || app.pendingWork != nil || app.pendingShell != nil, "flow must open a synchronous, clean, read-only report")
	testassert.Eq(t, panel.flowScale, "large", "default scale=%q", panel.flowScale)
	drivePanel(panel, keyMsg("esc"))
	testassert.False(t, panel.report != nil || panel.form == nil || panel.section != sectionFlow || panel.current != "" || panel.flowScale != "", "Escape must restore the root and selected flow entry")
	testassert.DeepEq(t, before, panel.session.Config, "viewing changed configuration")
	pumpPanel(panel, panel.dispatch(sectionWorkflow))
	*panel.bind.gitBranchMode = config.GitBranchModeMainOnly
	panel.bind.apply(panel)
	drivePanel(panel, keyMsg("esc"))
	panel.dispatch(sectionFlow)
	testassert.False(t, !panel.dirty || !strings.Contains(panel.report.title, config.Text("tui.unsaved")), "unsaved state must be retained and visible")
	text := flowReportText(panel)
	testassert.False(t, !strings.Contains(text, config.Text("flow.stage_plan")) || !strings.Contains(text, config.Text("flow.stage_integrate")), "expected the plan and integration stages: %s", text)
	after, err := os.ReadFile(path)
	testassert.False(t, err != nil || string(disk) != string(after), "read-only flow wrote disk configuration")
}

func TestFlowScaleTabsAndChart(t *testing.T) {
	_, panel := openPanel(t)
	panel.session.Config.KanbanAgents["frontier"] = "codex"
	panel.session.Config.KanbanAgents["hard"] = "codex"
	panel.session.Config.KanbanAgents["standard"] = "claude"
	panel.session.Config.KanbanAgents["routine"] = "claude"
	panel.session.Config.Models.Kanban["codex"]["frontier_model"] = "frontier-only"
	panel.session.Config.Models.Kanban["codex"]["frontier_effort"] = "max"
	panel.session.Config.Models.Kanban["codex"]["hard_model"] = "hard-only"
	panel.session.Config.Models.Kanban["codex"]["hard_effort"] = "high"
	panel.session.Config.Models.Kanban["claude"]["standard_model"] = "standard-only"
	panel.session.Config.Models.Kanban["claude"]["standard_effort"] = "medium"
	panel.session.Config.Models.Kanban["claude"]["routine_model"] = "routine-only"
	panel.session.Config.Models.Kanban["claude"]["routine_effort"] = "low"
	panel.dispatch(sectionFlow)

	text := flowReportText(panel)
	testassert.Contains(t, text, "▸ "+config.Text("tui.review_group_large"), "missing large tab: %s", text)
	for _, want := range []string{"frontier: frontier-only (max)", "hard: hard-only (high)", "standard: standard-only (medium)", "routine: routine-only (low)"} {
		testassert.Contains(t, text, want, "large chart missing %q: %s", want, text)
	}
	testassert.False(t, !strings.Contains(text, "┌") || !strings.Contains(text, "└"), "expected flowchart boxes: %s", text)

	drivePanel(panel, keyMsg("right"))
	testassert.Eq(t, panel.flowScale, "small", "right scale=%q", panel.flowScale)
	text = flowReportText(panel)
	testassert.Contains(t, text, "▸ "+config.Text("tui.review_group_small"), "missing small tab: %s", text)
	testassert.False(t, !strings.Contains(text, "standard: standard-only (medium)") || !strings.Contains(text, "routine: routine-only (low)") ||
		strings.Contains(text, "frontier-only") || strings.Contains(text, "hard-only"), "small chart should show standard and routine only: %s", text)
	drivePanel(panel, keyMsg("left"))
	testassert.Eq(t, panel.flowScale, "large", "left scale=%q", panel.flowScale)
}

func TestFlowNarrowReportScrolling(t *testing.T) {
	for _, lang := range []string{"en", "cn", "ja"} {
		t.Run(lang, func(t *testing.T) {
			langtest.PreserveSelection(t, config.CLILanguage, config.ApplyLanguageArgument)
			config.ApplyLanguageArgument([]string{"--lang", lang})
			app, panel := openPanel(t)
			app.Width, app.Height = 72, 12
			panel.session.Config.Models.Kanban["codex"]["large_model"] = strings.Repeat("model-", 8)
			panel.dispatch(sectionFlow)
			if panel.innerWidth() != 60 {
				t.Fatalf("inner width %d", panel.innerWidth())
			}
			panel.view()
			for _, line := range strings.Split(panel.report.view.View(), "\n") {
				testassert.False(t, !utf8.ValidString(line) || ansi.StringWidth(line) > 60 || strings.Contains(line, "�"), "broken narrow output: %q", line)
			}
			for _, msg := range []tea.Msg{tea.KeyMsg{Type: tea.KeyDown}, tea.KeyMsg{Type: tea.KeyPgDown}} {
				old := panel.report.view.YOffset
				panel.Update(msg)
				testassert.False(t, panel.report.view.YOffset <= old, "keyboard must scroll report")
			}
			old := panel.report.view.YOffset
			panel.Update(tea.KeyMsg{Type: tea.KeyPgUp})
			testassert.False(t, panel.report.view.YOffset >= old, "PgUp must scroll upward")
			old = panel.report.view.YOffset
			panel.Update(tea.MouseMsg{Button: tea.MouseButtonWheelDown})
			testassert.False(t, panel.report.view.YOffset <= old, "wheel must scroll report")
			panel.report.view.Height = panel.report.view.TotalLineCount()
			panel.report.view.GotoTop()
			text := ansi.Strip(panel.report.view.View())
			for _, line := range strings.Split(text, "\n") {
				testassert.False(t, !utf8.ValidString(line) || ansi.StringWidth(line) > 60, "broken wrapped line: %q", line)
			}
			testassert.Contains(t, text, i18n.Text(lang, "tui.review_group_large"), "missing localized large-task tab")
		})
	}
}

func TestFlowShowsUnsavedModelsAndCLIDefault(t *testing.T) {
	_, panel := openPanel(t)
	panel.session.Config.Models.Kanban["codex"]["hard_model"] = "unsaved-hard"
	panel.session.Config.Models.ReviewRoles["PMQA"]["large_model"] = "unsaved-pm"
	panel.session.Config.Models.Kanban["codex"]["standard_model"] = ""
	panel.session.Config.Models.Kanban["codex"]["routine_model"] = ""
	panel.session.Config.Models.Kanban["codex"]["model"] = ""
	panel.session.Config.ReviewStages["large"]["PMQA"] = "required"
	panel.session.Config.ReviewStages["large"]["Security"] = "skip"
	panel.dispatch(sectionFlow)
	text := flowReportText(panel)
	for _, want := range []string{"unsaved-hard", "unsaved-pm"} {
		testassert.Contains(t, text, want, "missing %q: %s", want, text)
	}
	drivePanel(panel, keyMsg("right"))
	text = flowReportText(panel)
	testassert.Contains(t, text, config.Text("flow.cli_default"), "small empty model should show CLI default: %s", text)
}

func TestRenderFlowChartReviewLoops(t *testing.T) {
	text := newFlowText()
	chartFor := func(primary, security string) flow.Chart {
		cfg := config.DefaultConfig()
		cfg.ReviewStages["large"] = map[string]string{"PMQA": primary, "Security": security}
		return flow.BuildChart(cfg, "large")
	}
	for _, tc := range []struct {
		name         string
		chart        flow.Chart
		width        int
		want, absent []string
		returns      int
	}{
		{"rail", chartFor("required", "required"), 120,
			[]string{text.plan, text.execute, "PMQA · " + text.required, "Security · " + text.required,
				text.needsFix, text.decideFix, text.fix, text.securityFix, text.rereview, text.integrate, text.done},
			[]string{"↺", "◆"}, 2},
		{"compact", chartFor("required", "required"), 40,
			[]string{text.needsFix, text.fix, "↺ PMQA", "↺ Security", text.done},
			[]string{"◀", "◆"}, 0},
		{"security skipped", chartFor("required", "skip"), 120,
			[]string{"PMQA", text.needsFix, text.integrate},
			[]string{"Security", text.decideFix, text.securityFix}, 1},
		{"primary skipped", chartFor("skip", "required"), 120,
			[]string{"Security", text.decideFix, text.integrate},
			[]string{"PMQA", text.needsFix}, 1},
		{"both skipped", chartFor("skip", "skip"), 120,
			[]string{text.plan, text.execute, text.integrate, text.done},
			[]string{"PMQA", "Security", text.needsFix, text.decideFix, text.rereview}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			lines := renderFlowChart(tc.chart, tc.width, text)
			joined := strings.Join(lines, "\n")
			for _, line := range lines {
				testassert.False(t, displayWidth(line) > tc.width, "line wider than %d: %q", tc.width, line)
			}
			for _, want := range tc.want {
				testassert.Contains(t, joined, want, "missing %q:\n%s", want, joined)
			}
			for _, absent := range tc.absent {
				testassert.NotContains(t, joined, absent, "unexpected %q:\n%s", absent, joined)
			}
			testassert.Eq(t, strings.Count(joined, "◀"), tc.returns, "loop returns")
		})
	}
}

func TestFlowMainPathOrder(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.ReviewStages["large"] = map[string]string{"PMQA": "required", "Security": "required"}
	text := newFlowText()
	joined := strings.Join(renderFlowChart(flow.BuildChart(cfg, "large"), 120, text), "\n")
	previous := -1
	for _, label := range []string{text.plan, text.execute, "PMQA", "Security", text.integrate, text.done} {
		index := strings.Index(joined, label)
		testassert.False(t, index <= previous, "main path out of order at %q:\n%s", label, joined)
		previous = index
	}
	primary := strings.Index(joined, "PMQA")
	security := strings.Index(joined, "Security")
	delivery := strings.Index(joined, text.integrate)
	for _, segment := range []string{joined[primary:security], joined[security:delivery]} {
		testassert.False(t, strings.Count(segment, "◀") != 1 || strings.Count(segment, text.rereview) != 1, "each role needs exactly one local return:\n%s", segment)
	}
}

func TestFlowWidthsAndLocales(t *testing.T) {
	for _, lang := range []string{"en", "cn", "ja"} {
		t.Run(lang, func(t *testing.T) {
			langtest.PreserveSelection(t, config.CLILanguage, config.ApplyLanguageArgument)
			config.ApplyLanguageArgument([]string{"--lang", lang})
			cfg := config.DefaultConfig()
			agent := cfg.KanbanAgents["hard"]
			cfg.Models.Kanban[agent]["hard_model"] = strings.Repeat("model-長い-", 12)
			text := newFlowText()
			for _, modes := range [][2]string{{"required", "required"}, {"skip", "required"}, {"required", "skip"}, {"skip", "skip"}} {
				cfg.ReviewStages["large"] = map[string]string{"PMQA": modes[0], "Security": modes[1]}
				for _, width := range []int{24, 40, 72, 120} {
					lines := renderFlowChart(flow.BuildChart(cfg, "large"), width, text)
					for _, line := range lines {
						testassert.False(t, !utf8.ValidString(line) || displayWidth(line) > width || strings.Contains(line, "�"), "locale=%s width=%d broken line: %q", lang, width, line)
						testassert.NotContains(t, line, "flow.", "untranslated label: %q", line)
					}
				}
			}
		})
	}
}

func TestFlowScopeTabsAndScaleKeys(t *testing.T) {
	_, panel := openPanel(t)
	agent := panel.session.Config.KanbanAgents["hard"]
	dir := t.TempDir()
	path := filepath.Join(dir, config.OverlayFilename)
	raw := map[string]any{
		"models": map[string]any{
			"kanban": map[string]any{
				agent: map[string]any{
					"hard_model": "project-flow-model",
				},
			},
		},
	}
	testassert.NoErr(t, panel.session.AttachOverlay(config.OverlayLocation{ProjectRoot: dir, Path: path}, raw))
	panel.dispatch(sectionFlow)

	text := flowReportText(panel)
	testassert.NotContains(t, text, "project-flow-model", "global chart leaked project model: %s", text)
	plain := ansi.Strip(panelView(panel))
	testassert.False(t, !strings.Contains(plain, uiText("tui.tab_global")) || !strings.Contains(plain, uiText("tui.tab_project")), "flow missing Global/Project tabs:\n%s", plain)
	testassert.False(t, !strings.Contains(plain, uiText("tui.flow_scale_scroll_esc")) || !strings.Contains(plain, uiText("tui.switch_scope_tabs")), "flow status bar missing keys:\n%s", plain)
	testassert.True(t, flowHintHasBlankLine(panel, uiText("tui.flow_scale_scroll_esc")), "need a blank line between the chart and the status bar")

	drivePanel(panel, keyMsg("tab"))
	testassert.Eq(t, panel.session.Target, config.TargetOverlay, "tab target=%s", panel.session.Target)
	testassert.False(t, panel.flowScale != "large" || panel.report == nil, "tab must keep the flowchart open, scale=%q report=%v", panel.flowScale, panel.report != nil)
	text = flowReportText(panel)
	testassert.Contains(t, text, "project-flow-model", "project chart missing overlay model: %s", text)

	drivePanel(panel, keyMsg("right"))
	testassert.Eq(t, panel.flowScale, "small", "right scale=%q", panel.flowScale)
	drivePanel(panel, keyMsg("left"))
	testassert.Eq(t, panel.flowScale, "large", "left scale=%q", panel.flowScale)

	drivePanel(panel, keyMsg("shift-tab"))
	testassert.Eq(t, panel.session.Target, config.TargetScope, "shift-tab target=%s", panel.session.Target)
	testassert.Eq(t, panel.flowScale, "large", "shift-tab changed scale to %s", panel.flowScale)
	text = flowReportText(panel)
	testassert.NotContains(t, text, "project-flow-model", "global chart kept project model: %s", text)

	panel.view()
	if len(panel.tabHits) < 2 {
		t.Fatalf("tabHits=%d", len(panel.tabHits))
	}
	hit := panel.tabHits[1]
	x := panel.headerX + (hit.x0+hit.x1)/2
	y := panel.headerY + panel.tabLabelRow
	pumpPanel(panel, panel.HandleMouse(x, y, mouseBtn1Clicked))
	testassert.Eq(t, panel.session.Target, config.TargetOverlay, "click target=%s", panel.session.Target)
	testassert.False(t, panel.report == nil || panel.flowScale != "large", "clicking a scope tab closed the flowchart")
}

func flowHintHasBlankLine(panel *optionsPanel, hint string) bool {
	inner := panel.innerWidth()
	_, body := panel.content(themePalette(panel.app.Theme), inner, 24)
	plain := ansi.Strip(body)
	idx := strings.LastIndex(plain, hint)
	if idx < 0 {
		return false
	}
	before := strings.TrimRight(plain[:idx], " ")
	return strings.HasSuffix(before, "\n\n")
}

func flowReportText(panel *optionsPanel) string {
	var text string
	for _, line := range panel.report.lines {
		text += line.Text + "\n"
	}
	return text
}

func TestFlowCombinedReviewIsOneNode(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.ReviewMode["large"] = config.ReviewModeCombined
	cfg.ReviewStages["large"] = map[string]string{"PMQA": "required", "Security": "required"}
	text := newFlowText()
	joined := strings.Join(renderFlowChart(flow.BuildChart(cfg, "large"), 120, text), "\n")
	testassert.False(t, !strings.Contains(joined, flow.CombinedRole) || strings.Count(joined, "◀") != 1 || strings.Contains(joined, text.securityFix), "combined chart:\n%s", joined)
	previous := -1
	for _, label := range []string{text.plan, text.execute, flow.CombinedRole, text.integrate, text.done} {
		index := strings.Index(joined, label)
		testassert.False(t, index <= previous, "main path out of order at %q:\n%s", label, joined)
		previous = index
	}
}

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
	testassert.False(t, got.Language != "en" || got.Models.ReviewRoles["PMQA"]["model"] != "pending-model", "doctor discarded pending edits")
	testassert.False(t, got.Reviewers["large"]["Security"] != "claude" || got.Models.ReviewRoles["Security"]["model"] != "opus" || !got.WelcomeComplete, "settings still contain stale values after repair")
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
				testassert.False(t, app.pendingWork == nil || app.pendingShell != nil, "usable tools should proceed without installation")
				return
			}
			testassert.False(t, panel.current != sectionDoctor || panel.installHerdr || app.pendingShell != nil, "must wait for explicit installation confirmation")
			switch action {
			case "escape":
				drivePanel(panel, keyMsg("esc"))
			case "confirm":
				drivePanel(panel, keyMsg("y"))
			default:
				drivePanel(panel, keyMsg("n"))
			}
			if action == "confirm" {
				testassert.False(t, app.pendingShell == nil || app.pendingWork != nil, "installation must finish before further checks")
				run := app.pendingShell
				app.pendingShell = nil
				run()
			} else if app.pendingShell != nil {
				t.Fatal("skipping installation must not execute the installer")
			}
			testassert.NotNil(t, app.pendingWork, "doctor must continue after the installation decision")
			wait := app.pendingCmd
			app.pendingCmd = nil
			app.applyWork(app.pendingWork())
			drainCheck(t, app, wait)
			testassert.False(t, panel.report == nil || panel.current != "", "doctor must show its report")
			if action == "confirm" {
				failed := false
				for _, line := range panel.report.lines {
					if line.Level == menu.LevelWarning && strings.Contains(line.Text, "herdr") {
						failed = true
					}
				}
				testassert.True(t, failed, "installation failure must be retained in the report")
			}
			drivePanel(panel, keyMsg("enter"))
			testassert.False(t, panel.form == nil || panel.report != nil || app.Options == nil, "must return to settings after the report")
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
	testassert.False(t, app.pendingWork == nil || app.pendingCmd == nil, "the check did not start")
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
	testassert.True(t, ok, "no doctor lines arrived")
	work, isWork := msg.(workMsg)
	testassert.True(t, isWork, "unexpected message %T", msg)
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
		testassert.False(t, i > 1000, "the check never ended")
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
	testassert.False(t, panel.report == nil || panel.report.title != config.Text("tui.environment_check"), "the report did not open when the check started")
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
	testassert.NotNil(t, panel.report, "the running check report closed")
	close(fake.release)
	testassert.Nil(t, app.applyWork(<-result), "the background work answered for the feed")
	testassert.NotNil(t, panel.doctorFeed, "the check ended before its last lines arrived")
	drainCheck(t, app, wait)
	testassert.False(t, panel.doctorFeed != nil || panel.status != "", "the check still runs after its last batch")
	if texts := reportTexts(panel); !slices.Equal(texts, []string{"worker running", "Claude  2.1"}) {
		t.Fatalf("report lines %v", texts)
	}
	testassert.True(t, applied, "the repaired configuration was not applied")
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
	testassert.True(t, ok, "no first batch")
	close(fake.release)
	app.applyWork(<-result)
	// The batch taken before doctor ended arrives after the background work finished.
	wait = app.applyWork(taken.(workMsg).payload)
	drainCheck(t, app, wait)
	if texts := reportTexts(panel); !slices.Equal(texts, []string{"first", "last"}) {
		t.Fatalf("report lines %v", texts)
	}
	testassert.Nil(t, panel.doctorFeed, "the check did not end")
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
	testassert.False(t, last.Level != menu.LevelWarning || last.Text != "repair failed", "last line %+v", last)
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
	testassert.True(t, panel.report.view.AtBottom(), "the report does not show its newest lines")
	close(fake.release)
	app.applyWork(<-result)
	drainCheck(t, app, wait)
	renderReport(panel)
	testassert.True(t, panel.report.view.AtBottom(), "the lines of the last batch are below the window")
	panel.Update(keyMsg("up"))
	panel.appendReport(many("more"))
	renderReport(panel)
	testassert.False(t, panel.report.view.AtBottom(), "the report jumped to the end after the reader scrolled up")
	panel.report.view.GotoBottom()
	panel.report.keepFollowing()
	panel.appendReport(many("again"))
	renderReport(panel)
	testassert.True(t, panel.report.view.AtBottom(), "the report did not follow again at its end")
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
	testassert.Nil(t, app.applyWork(<-result), "a closed panel took the result")
	msg, ok := runCmd(wait)
	testassert.False(t, !ok || msg == nil, "the wait for doctor lines did not end")
	testassert.Nil(t, app.applyWork(msg.(workMsg).payload), "a closed panel kept waiting for doctor lines")
}

func TestExtendedLaunchTimeoutsSwitchFollowsLauncherAndSaves(t *testing.T) {
	app, panel := openPanel(t)
	app.Height = 80
	pumpPanel(panel, panel.openSection(sectionExecution))
	_, view := panel.view()
	plain := ansi.Strip(view)
	launcher := strings.Index(plain, optionTitle(uiText("menu.launcher")))
	timeouts := strings.Index(plain, optionTitle(uiText("tui.extended_launch_timeouts")))
	testassert.False(t, launcher < 0 || timeouts < launcher, "launcher=%d timeouts=%d\n%s", launcher, timeouts, plain)
	panel.bind.launchTimeouts = true
	panel.bind.apply(panel)
	testassert.True(t, panel.session.Config.ExtendedLaunchTimeouts, "switch edit did not reach the session")
	testassert.NoErr(t, testassert.ErrOf(panel.session.Save()))
	data, err := os.ReadFile(os.Getenv(config.EnvConfig))
	testassert.NoErr(t, err)
	saved, err := config.ValidateJSON(data)
	testassert.False(t, err != nil || !saved.ExtendedLaunchTimeouts, "saved extended=%v err=%v", saved != nil && saved.ExtendedLaunchTimeouts, err)
}

func TestExtendedLaunchTimeoutsChineseTitle(t *testing.T) {
	langtest.PreserveSelection(t, config.CLILanguage, config.ApplyLanguageArgument)
	config.ApplyLanguageArgument([]string{"--lang", "cn"})
	testassert.Eq(t, uiText("tui.extended_launch_timeouts"), "延长启动超时", "cn title")
}

func TestExtendedLaunchTimeoutsSeparatedByBlankLines(t *testing.T) {
	langtest.PreserveSelection(t, config.CLILanguage, config.ApplyLanguageArgument)
	config.ApplyLanguageArgument([]string{"--lang", "cn"})
	testassert.Eq(t, uiText("tui.extended_launch_timeouts_tip"), "延长启动超时为 120s", "cn tip")
	app, panel := openPanel(t)
	app.Height = 80
	pumpPanel(panel, panel.openSection(sectionExecution))
	_, view := panel.view()
	lines := strings.Split(ansi.Strip(view), "\n")
	title := optionTitle(uiText("tui.extended_launch_timeouts"))
	blank := func(line string) bool {
		return strings.TrimSpace(strings.Trim(strings.TrimSpace(line), "│┃")) == ""
	}
	for i, line := range lines {
		if !strings.Contains(line, title) {
			continue
		}
		if i == 0 || i+1 >= len(lines) || !blank(lines[i-1]) || !blank(lines[i+1]) {
			t.Fatalf("switch not separated by blank lines:\n%s", strings.Join(lines, "\n"))
		}
		return
	}
	t.Fatalf("switch missing:\n%s", strings.Join(lines, "\n"))
}

// The workflow page holds the branch mode and the issue completion handoff and
// nothing else: no workflow preset, no rule module switch, no note.
func TestWorkflowPageHasOnlyBranchModeAndIssueResult(t *testing.T) {
	useInterfaceLanguage(t, "cn")
	_, panel := openPanel(t)
	var labels []string
	for _, option := range panel.menuOptions {
		labels = append(labels, option.Key)
	}
	joined := strings.Join(labels, "\n")
	testassert.False(t, !strings.Contains(joined, "流程设置") || strings.Contains(joined, "规则模块"), "root menu entries:\n%s", joined)
	pumpPanel(panel, panel.dispatch(sectionWorkflow))
	if panel.current != sectionWorkflow || panel.bind.focusable != 2 || len(panel.bind.formFields) != 2 {
		t.Fatalf("workflow page: section %q, %d focusable of %d fields", panel.current, panel.bind.focusable, len(panel.bind.formFields))
	}
	testassert.False(t, len(panel.bind.fieldIndex) != 2 || panel.bind.fieldIndex[gitBranchModeFocusKey] != 0 || panel.bind.fieldIndex[issueResultFocusKey] != 1, "workflow page fields %v", panel.bind.fieldIndex)
	testassert.False(t, panel.bind.gitBranchMode == nil || panel.bind.issueResult == nil, "workflow page lacks the branch mode or the issue result field")
}

// On the project tab an override adds the page restore control and nothing else.
func TestWorkflowPageRestoreControlOnTheProjectTab(t *testing.T) {
	_, panel := openPanel(t)
	attachProjectTab(t, panel.session)
	testassert.NoErr(t, panel.session.SetGitBranchMode(config.GitBranchModeMainOnly))
	pumpPanel(panel, panel.openSection(sectionWorkflow))
	testassert.False(t, panel.bind.restoreFlag == nil || panel.bind.focusable != 3 || len(panel.bind.fieldIndex) != 2, "project workflow page: restore %v, %d focusable, fields %v", panel.bind.restoreFlag != nil, panel.bind.focusable, panel.bind.fieldIndex)
}

func TestWorkflowPageSavesIssueResultOnDone(t *testing.T) {
	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))
	_, panel := openPanel(t)
	for _, mode := range []string{config.IssueResultAsk, config.IssueResultOff, config.IssueResultAuto} {
		pumpPanel(panel, panel.openSection(sectionWorkflow))
		testassert.NotNil(t, panel.bind.issueResult, "workflow page has no issue.result_on_done field")
		*panel.bind.issueResult = mode
		panel.bind.apply(panel)
		pumpPanel(panel, panel.finishSection())
		saved, err := config.Load(false)
		testassert.NoErr(t, err)
		testassert.Eq(t, saved.Issue.ResultOnDone, mode, "saved %q, want %q", saved.Issue.ResultOnDone, mode)
	}
}

func TestWorkflowPageHasNoInstallRulesFields(t *testing.T) {
	_, panel := openPanel(t)
	t.Setenv("CODEX_HOME", t.TempDir())
	pumpPanel(panel, panel.dispatch(sectionWorkflow))
	for key := range panel.bind.fieldIndex {
		testassert.False(t, key == "install_rules" || key == "install_rules:codex" || key == "install_rules:claude", "scope workflow page still exposes install_rules field %q", key)
	}
	attachProjectTab(t, panel.session)
	pumpPanel(panel, panel.openSection(sectionWorkflow))
	for key := range panel.bind.fieldIndex {
		testassert.False(t, key == "install_rules" || key == "install_rules:codex" || key == "install_rules:claude", "project workflow page exposes install_rules field %q", key)
	}
}

func TestWorkflowPageSavesGitBranchModeToScope(t *testing.T) {
	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))
	_, panel := openPanel(t)
	for _, mode := range []string{config.GitBranchModeMainOnly, config.GitBranchModeMainDevelop} {
		pumpPanel(panel, panel.openSection(sectionWorkflow))
		testassert.NotNil(t, panel.bind.gitBranchMode, "workflow page has no git.branch_mode field")
		*panel.bind.gitBranchMode = mode
		panel.bind.apply(panel)
		pumpPanel(panel, panel.finishSection())
		saved, err := config.LoadScope(false)
		testassert.NoErr(t, err)
		testassert.Eq(t, saved.Git.BranchMode, mode, "saved %q, want %q", saved.Git.BranchMode, mode)
	}
}

func TestWorkflowPageSavesGitBranchModeToProjectOverlay(t *testing.T) {
	_, panel := openPanel(t)
	_, path := attachTempOverlay(t, panel.session)
	testassert.NoErr(t, panel.session.SetTarget(config.TargetOverlay))
	pumpPanel(panel, panel.dispatch(sectionWorkflow))
	testassert.NotNil(t, panel.bind.gitBranchMode, "project workflow page has no git.branch_mode field")
	*panel.bind.gitBranchMode = config.GitBranchModeMainOnly
	panel.bind.apply(panel)
	testassert.NoErr(t, panel.persistNow())
	raw, err := config.ReadOverlayFile(path)
	testassert.NoErr(t, err)
	git, _ := raw["git"].(map[string]any)
	testassert.False(t, git["branch_mode"] != config.GitBranchModeMainOnly || len(raw) != 1, "overlay %#v", raw)
	scope, err := config.LoadScope(true)
	testassert.NoErr(t, err)
	testassert.Eq(t, scope.Git.BranchMode, config.GitBranchModeMainDevelop, "project save wrote %q into the scope file", scope.Git.BranchMode)
}
