package tui

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/flow"
	"github.com/dualface/kander/v2/internal/i18n"
	"github.com/dualface/kander/v2/internal/i18n/langtest"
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
	if err != nil {
		t.Fatal(err)
	}
	moveRootTo(t, panel, sectionFlow)
	drivePanel(panel, keyMsg("enter"))
	if panel.report == nil || panel.report.title != config.Text("flow.title") || panel.dirty || app.pendingWork != nil || app.pendingShell != nil {
		t.Fatal("flow must open a synchronous, clean, read-only report")
	}
	if panel.flowScale != "large" {
		t.Fatalf("default scale=%q", panel.flowScale)
	}
	drivePanel(panel, keyMsg("esc"))
	if panel.report != nil || panel.form == nil || panel.section != sectionFlow || panel.current != "" || panel.flowScale != "" {
		t.Fatal("Escape must restore the root and selected flow entry")
	}
	if !reflect.DeepEqual(before, panel.session.Config) {
		t.Fatal("viewing changed configuration")
	}
	pumpPanel(panel, panel.dispatch(sectionWorkflow))
	*panel.bind.gitBranchMode = config.GitBranchModeMainOnly
	panel.bind.apply(panel)
	drivePanel(panel, keyMsg("esc"))
	panel.dispatch(sectionFlow)
	if !panel.dirty || !strings.Contains(panel.report.title, config.Text("tui.unsaved")) {
		t.Fatal("unsaved state must be retained and visible")
	}
	text := flowReportText(panel)
	if !strings.Contains(text, config.Text("flow.stage_plan")) || !strings.Contains(text, config.Text("flow.stage_integrate")) {
		t.Fatalf("expected the plan and integration stages: %s", text)
	}
	after, err := os.ReadFile(path)
	if err != nil || string(disk) != string(after) {
		t.Fatal("read-only flow wrote disk configuration")
	}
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
	if !strings.Contains(text, "▸ "+config.Text("tui.review_group_large")) {
		t.Fatalf("missing large tab: %s", text)
	}
	for _, want := range []string{"frontier: frontier-only (max)", "hard: hard-only (high)", "standard: standard-only (medium)", "routine: routine-only (low)"} {
		if !strings.Contains(text, want) {
			t.Fatalf("large chart missing %q: %s", want, text)
		}
	}
	if !strings.Contains(text, "┌") || !strings.Contains(text, "└") {
		t.Fatalf("expected flowchart boxes: %s", text)
	}

	drivePanel(panel, keyMsg("right"))
	if panel.flowScale != "small" {
		t.Fatalf("right scale=%q", panel.flowScale)
	}
	text = flowReportText(panel)
	if !strings.Contains(text, "▸ "+config.Text("tui.review_group_small")) {
		t.Fatalf("missing small tab: %s", text)
	}
	if !strings.Contains(text, "standard: standard-only (medium)") || !strings.Contains(text, "routine: routine-only (low)") ||
		strings.Contains(text, "frontier-only") || strings.Contains(text, "hard-only") {
		t.Fatalf("small chart should show standard and routine only: %s", text)
	}
	drivePanel(panel, keyMsg("left"))
	if panel.flowScale != "large" {
		t.Fatalf("left scale=%q", panel.flowScale)
	}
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
				if !utf8.ValidString(line) || ansi.StringWidth(line) > 60 || strings.Contains(line, "�") {
					t.Fatalf("broken narrow output: %q", line)
				}
			}
			for _, msg := range []tea.Msg{tea.KeyMsg{Type: tea.KeyDown}, tea.KeyMsg{Type: tea.KeyPgDown}} {
				old := panel.report.view.YOffset
				panel.Update(msg)
				if panel.report.view.YOffset <= old {
					t.Fatal("keyboard must scroll report")
				}
			}
			old := panel.report.view.YOffset
			panel.Update(tea.KeyMsg{Type: tea.KeyPgUp})
			if panel.report.view.YOffset >= old {
				t.Fatal("PgUp must scroll upward")
			}
			old = panel.report.view.YOffset
			panel.Update(tea.MouseMsg{Button: tea.MouseButtonWheelDown})
			if panel.report.view.YOffset <= old {
				t.Fatal("wheel must scroll report")
			}
			panel.report.view.Height = panel.report.view.TotalLineCount()
			panel.report.view.GotoTop()
			text := ansi.Strip(panel.report.view.View())
			for _, line := range strings.Split(text, "\n") {
				if !utf8.ValidString(line) || ansi.StringWidth(line) > 60 {
					t.Fatalf("broken wrapped line: %q", line)
				}
			}
			if !strings.Contains(text, i18n.Text(lang, "tui.review_group_large")) {
				t.Fatal("missing localized large-task tab")
			}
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
		if !strings.Contains(text, want) {
			t.Fatalf("missing %q: %s", want, text)
		}
	}
	drivePanel(panel, keyMsg("right"))
	text = flowReportText(panel)
	if !strings.Contains(text, config.Text("flow.cli_default")) {
		t.Fatalf("small empty model should show CLI default: %s", text)
	}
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
				if displayWidth(line) > tc.width {
					t.Fatalf("line wider than %d: %q", tc.width, line)
				}
			}
			for _, want := range tc.want {
				if !strings.Contains(joined, want) {
					t.Fatalf("missing %q:\n%s", want, joined)
				}
			}
			for _, absent := range tc.absent {
				if strings.Contains(joined, absent) {
					t.Fatalf("unexpected %q:\n%s", absent, joined)
				}
			}
			if got := strings.Count(joined, "◀"); got != tc.returns {
				t.Fatalf("loop returns=%d want %d:\n%s", got, tc.returns, joined)
			}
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
		if index <= previous {
			t.Fatalf("main path out of order at %q:\n%s", label, joined)
		}
		previous = index
	}
	primary := strings.Index(joined, "PMQA")
	security := strings.Index(joined, "Security")
	delivery := strings.Index(joined, text.integrate)
	for _, segment := range []string{joined[primary:security], joined[security:delivery]} {
		if strings.Count(segment, "◀") != 1 || strings.Count(segment, text.rereview) != 1 {
			t.Fatalf("each role needs exactly one local return:\n%s", segment)
		}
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
						if !utf8.ValidString(line) || displayWidth(line) > width || strings.Contains(line, "�") {
							t.Fatalf("locale=%s width=%d broken line: %q", lang, width, line)
						}
						if strings.Contains(line, "flow.") {
							t.Fatalf("untranslated label: %q", line)
						}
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
	if err := panel.session.AttachOverlay(config.OverlayLocation{ProjectRoot: dir, Path: path}, raw); err != nil {
		t.Fatal(err)
	}
	panel.dispatch(sectionFlow)

	text := flowReportText(panel)
	if strings.Contains(text, "project-flow-model") {
		t.Fatalf("global chart leaked project model: %s", text)
	}
	plain := ansi.Strip(panelView(panel))
	if !strings.Contains(plain, uiText("tui.tab_global")) || !strings.Contains(plain, uiText("tui.tab_project")) {
		t.Fatalf("flow missing Global/Project tabs:\n%s", plain)
	}
	if !strings.Contains(plain, uiText("tui.flow_scale_scroll_esc")) || !strings.Contains(plain, uiText("tui.switch_scope_tabs")) {
		t.Fatalf("flow status bar missing keys:\n%s", plain)
	}
	if !flowHintHasBlankLine(panel, uiText("tui.flow_scale_scroll_esc")) {
		t.Fatal("need a blank line between the chart and the status bar")
	}

	drivePanel(panel, keyMsg("tab"))
	if panel.session.Target != config.TargetOverlay {
		t.Fatalf("tab target=%s", panel.session.Target)
	}
	if panel.flowScale != "large" || panel.report == nil {
		t.Fatalf("tab must keep the flowchart open, scale=%q report=%v", panel.flowScale, panel.report != nil)
	}
	text = flowReportText(panel)
	if !strings.Contains(text, "project-flow-model") {
		t.Fatalf("project chart missing overlay model: %s", text)
	}

	drivePanel(panel, keyMsg("right"))
	if panel.flowScale != "small" {
		t.Fatalf("right scale=%q", panel.flowScale)
	}
	drivePanel(panel, keyMsg("left"))
	if panel.flowScale != "large" {
		t.Fatalf("left scale=%q", panel.flowScale)
	}

	drivePanel(panel, keyMsg("shift-tab"))
	if panel.session.Target != config.TargetScope {
		t.Fatalf("shift-tab target=%s", panel.session.Target)
	}
	if panel.flowScale != "large" {
		t.Fatalf("shift-tab changed scale to %s", panel.flowScale)
	}
	text = flowReportText(panel)
	if strings.Contains(text, "project-flow-model") {
		t.Fatalf("global chart kept project model: %s", text)
	}

	panel.view()
	if len(panel.tabHits) < 2 {
		t.Fatalf("tabHits=%d", len(panel.tabHits))
	}
	hit := panel.tabHits[1]
	x := panel.headerX + (hit.x0+hit.x1)/2
	y := panel.headerY + panel.tabLabelRow
	pumpPanel(panel, panel.HandleMouse(x, y, mouseBtn1Clicked))
	if panel.session.Target != config.TargetOverlay {
		t.Fatalf("click target=%s", panel.session.Target)
	}
	if panel.report == nil || panel.flowScale != "large" {
		t.Fatal("clicking a scope tab closed the flowchart")
	}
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
	if !strings.Contains(joined, flow.CombinedRole) || strings.Count(joined, "◀") != 1 || strings.Contains(joined, text.securityFix) {
		t.Fatalf("combined chart:\n%s", joined)
	}
	previous := -1
	for _, label := range []string{text.plan, text.execute, flow.CombinedRole, text.integrate, text.done} {
		index := strings.Index(joined, label)
		if index <= previous {
			t.Fatalf("main path out of order at %q:\n%s", label, joined)
		}
		previous = index
	}
}
