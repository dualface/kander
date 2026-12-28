package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

func loadBeforeProbe(t *testing.T, app *App) (*optionsPanel, tea.Cmd) {
	t.Helper()
	app.openOptions()
	load := app.pendingWork
	app.pendingWork = nil
	probe := app.applyWork(load())
	p := app.Options
	testassert.True(t, p.hasForm(), "root did not open: %s", p.loadErr)
	testassert.True(t, p.session.ProbingAgents(), "probe ran before the root opened")
	testassert.NotNil(t, probe, "missing background probe")
	return p, probe
}

func TestOptionsBackgroundProbePreservesEdits(t *testing.T) {
	for _, section := range []string{sectionExecution, sectionReview} {
		t.Run(section, func(t *testing.T) {
			t.Chdir(t.TempDir())
			newTestSession(t)
			t.Setenv("PATH", t.TempDir())
			app := newPanelApp(t)
			p, probe := loadBeforeProbe(t, app)
			attachProjectTab(t, p.session)
			p.dispatch(section)
			key := reviewerFocusKey("PMQA", "large")
			if section == sectionExecution {
				key = chatFocusKey()
			}
			focusKey(t, p, key)
			if section == sectionExecution {
				driveKeys(p, "right")
			} else {
				testassert.Contains(t, p.focusedRow().choices[0].Label, uiText("tui.detecting_environment"))
				p.session.SetReviewMode("small", "combined")
			}
			row := p.focusedRow()
			selected, label := row.selected, row.choices[0].Label
			testassert.True(t, p.session.OverlayDirty, "missing pending edit")
			app.handleWorkMsg(probe().(workMsg))
			testassert.False(t, p.session.ProbingAgents(), "probe pending")
			testassert.Eq(t, p.session.Target, config.TargetOverlay)
			testassert.Eq(t, p.focusedRow(), row, "rebuilt the active form")
			testassert.Eq(t, row.selected, selected)
			testassert.NotEq(t, row.choices[0].Label, label, "stale choices")
			testassert.True(t, p.session.OverlayDirty, "pending edit lost")
			if section == sectionReview {
				testassert.Eq(t, config.ReviewModeFor(p.session.Config, "small"), "combined")
			} else {
				testassert.Eq(t, p.session.Config.ChatAgent, selected)
			}
		})
	}
}

func TestOptionsBackgroundProbeLifetime(t *testing.T) {
	t.Chdir(t.TempDir())
	newTestSession(t)
	t.Setenv("PATH", t.TempDir())
	app := newPanelApp(t)
	first, old := loadBeforeProbe(t, app)
	first.close()
	testassert.True(t, first.probeCancel == nil, "probe survived close")
	second, current := loadBeforeProbe(t, app)
	app.handleWorkMsg(old().(workMsg))
	testassert.True(t, second.session.ProbingAgents(), "stale result applied")
	app.requestQuit()
	testassert.True(t, second.probeCancel == nil, "probe survived quit")
	app.handleWorkMsg(current().(workMsg))
	testassert.True(t, second.session.ProbingAgents(), "cancelled result applied")
}

func TestOptionsProjectReturnAfterSave(t *testing.T) {
	for _, tc := range []string{"enter", "save-all", "other", "policy", "conflict", "cancel", "browse"} {
		t.Run(tc, func(t *testing.T) {
			_, p := openPanel(t)
			s := p.session
			dir, path := attachTempOverlay(t, s)
			raw := map[string]any{"project": map[string]any{"name": "demo"}}
			if tc != "browse" {
				raw["review_mode"] = map[string]any{"large": "combined"}
			}
			if tc == "other" {
				raw["language"] = "ja"
			}
			if tc == "policy" {
				s.AttachPolicy(config.PolicySnapshot{Epoch: "e1", Revision: 1, Values: tuiPolicyValues(t, "main-only", "ask")})
			}
			testkit.WriteConfig(t, path, raw)
			testassert.NoErr(t, s.AttachOverlay(config.OverlayLocation{Path: path, ProjectRoot: dir, Exists: true}, raw))
			if tc == "enter" {
				s.SetLauncher("foreground")
			}
			p.switchTab(config.TargetOverlay)
			p.dispatch(sectionReview)
			if tc == "cancel" {
				p.openRestoreConfirm()
				p.finishOptionsConfirm(false)
			} else if tc != "browse" {
				confirmPageRestore(t, p)
				testassert.True(t, s.EditingOverlay() && s.OverlayDirty, "switched before save")
			}
			if tc == "conflict" {
				testkit.WriteConfig(t, path, map[string]any{"language": "cn"})
			}
			if tc == "save-all" {
				p.leaveSection()
				p.save()
			} else {
				p.finishSection()
			}
			if tc == "enter" || tc == "save-all" {
				testassert.Eq(t, s.Target, config.TargetScope)
				testassert.False(t, s.OverlayDirty, "save left pending overlay")
				saved := testkit.ReadFile(t, path)
				testassert.Contains(t, saved, "demo")
				testassert.NotContains(t, saved, "review_mode")
				if tc == "enter" {
					testassert.True(t, s.ScopeDirty && p.dirty, "submitted an unrelated global edit")
					testassert.Eq(t, s.Config.Launcher, "foreground")
				}
			} else {
				testassert.True(t, s.EditingOverlay(), "unexpected scope change")
				testassert.Eq(t, s.OverlayDirty, tc == "conflict")
				if tc == "conflict" {
					testassert.NotNil(t, p.report, "missing save error")
				}
			}
		})
	}
}

func TestOptionsProjectTheme(t *testing.T) {
	useTrueColor(t)
	_, p := openPanel(t)
	attachTempOverlay(t, p.session)
	for _, def := range themeTable {
		p.app.Theme = def.name
		base := def.palette
		project := projectOptionsPalette(base)
		testassert.NotEq(t, project.Bg, base.Bg, def.name)
		testassert.NotEq(t, project.ChromeBg, base.ChromeBg, def.name)
		testassert.NotEq(t, project.PopupEdge, base.PopupEdge, def.name)
		_, global := p.view()
		lines := strings.Split(global, "\n")
		testassert.Contains(t, lines[1], trueColorSeq(string(base.ChromeBg), false), def.name)
		testassert.Contains(t, lines[1], trueColorSeq(string(project.Bg), false), def.name)
		testassert.Contains(t, lines[3], trueColorSeq(string(base.Bg), false), def.name)
		driveKeys(p, "tab")
		p.app.Theme = def.name
		_, view := p.view()
		lines = strings.Split(view, "\n")
		testassert.Contains(t, lines[1], trueColorSeq(string(project.ChromeBg), false), def.name)
		testassert.Contains(t, lines[3], trueColorSeq(string(project.Bg), false), def.name)
		testassert.Contains(t, lines[0], trueColorSeq(string(project.PopupEdge), true), def.name)
		driveKeys(p, "tab")
	}
}

func TestOptionsProjectThemeWithoutTabs(t *testing.T) {
	useTrueColor(t)
	_, p := openPanel(t)
	attachProjectTab(t, p.session)
	p.dispatch(sectionReview)
	pal := projectOptionsPalette(themePalette(p.app.themeName()))
	check := func(state string) {
		t.Helper()
		_, view := p.view()
		testassert.Eq(t, len(p.tabHits), 0, state)
		testassert.Contains(t, view, trueColorSeq(string(pal.Bg), false), state)
		testassert.Contains(t, view, trueColorSeq(string(pal.PopupEdge), true), state)
	}
	p.openRestoreConfirm()
	check("restore")
	p.finishOptionsConfirm(false)
	p.showReport(uiText("tui.save_failed"), nil, "conflict")
	check("report")
	p.report = nil
	p.openCloseConfirm()
	check("close")
}
