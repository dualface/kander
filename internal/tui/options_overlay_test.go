package tui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/huh"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/flow"
	"github.com/dualface/kander/v2/internal/i18n/langtest"
	"github.com/dualface/kander/v2/internal/menu"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/version"
	"github.com/muesli/termenv"
)

func uiText(id string) string {
	return t(id)
}

func hasInheritedMarker(plain string) bool {
	return strings.Contains(plain, "(inherited ") ||
		strings.Contains(plain, "(继承 ") ||
		strings.Contains(plain, "(継承 ")
}

// confirmPageRestore selects the page-level restore control and confirms clearing.
func confirmPageRestore(t *testing.T, panel *optionsPanel) {
	t.Helper()
	testassert.False(t, panel.bind == nil || panel.bind.restoreFlag == nil, "missing page restore control")
	*panel.bind.restoreFlag = true
	panel.bind.apply(panel)
	testassert.True(t, panel.wantRestoreConfirm, "restore did not request confirmation")
	panel.wantRestoreConfirm = false
	pumpPanel(panel, panel.openRestoreConfirm())
	testassert.NotNil(t, panel.confirm, "restore did not open the shared dialog")
	drivePanel(panel, keyMsg("y"))
}

func attachTempOverlay(t *testing.T, session *menu.Session) (string, string) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, config.OverlayFilename)
	testassert.NoErr(t, session.AttachOverlay(config.OverlayLocation{ProjectRoot: dir, Path: path}, nil))
	return dir, path
}

// attachProjectTab is attachTempOverlay switched to the Project tab.
func attachProjectTab(t *testing.T, session *menu.Session) (string, string) {
	t.Helper()
	dir, path := attachTempOverlay(t, session)
	testassert.NoErr(t, session.SetTarget(config.TargetOverlay))
	return dir, path
}

func TestPadTabLabelRight(t *testing.T) {
	testassert.Eq(t, padTabLabelRight("dev", 10), "      dev ", "wide")
	testassert.Eq(t, padTabLabelRight("dev", 5), " dev ", "tight")
	if got := padTabLabelRight("dev", 2); displayWidth(got) != 2 {
		t.Fatalf("narrow=%q width=%d", got, displayWidth(got))
	}
}

func TestOptionsTabHeaderVersionIsRightAligned(t *testing.T) {
	_, panel := openPanel(t)
	attachTempOverlay(t, panel.session)
	pumpPanel(panel, panel.openRoot())
	_, view := panel.view()
	lines := strings.Split(ansi.Strip(view), "\n")
	testassert.False(t, len(lines) < 2, "missing header row")
	row := lines[1]
	ver := version.String()
	idx := strings.LastIndex(row, ver)
	testassert.False(t, idx < 0, "missing version %q in %q", ver, row)
	after := strings.TrimSpace(row[idx+len(ver):])
	testassert.Eq(t, after, "│", "version not right-aligned in header: %q", row)
}

func TestOptionsTabsFollowInstallMode(t *testing.T) {
	_, panel := openPanel(t)
	attachTempOverlay(t, panel.session)
	pumpPanel(panel, panel.openRoot())
	_, view := panel.view()
	plain := ansi.Strip(view)
	testassert.False(t, !strings.Contains(plain, uiText("tui.tab_global")) || !strings.Contains(plain, uiText("tui.tab_project")), "global install should show both tabs:\n%s", plain)
	activeRoot := uiText("tui.tab_global") + " - " + uiText("tui.kander_options")
	testassert.Contains(t, plain, activeRoot, "active global tab should include the page name:\n%s", plain)
	testassert.NotContains(t, plain, uiText("tui.tab_project")+" - ", "inactive project tab should not include the page name:\n%s", plain)
	testassert.False(t, !strings.Contains(plain, "╭") || !strings.Contains(plain, "┬") || !strings.Contains(plain, "╮"), "tabs should use a rounded boxed header:\n%s", plain)
	basePath := panel.session.BasePath
	testassert.NotEq(t, basePath, "", "missing session base path")
	testassert.False(t, !strings.Contains(plain, basePath) && !strings.Contains(plain, filepath.Base(basePath)), "global tab should show the base config path:\n%s", plain)
	testassert.NotContains(t, plain, config.OverlayFilename, "global tab should hide the overlay path:\n%s", plain)

	pumpPanel(panel, panel.dispatch(sectionInterface))
	_, view = panel.view()
	plain = ansi.Strip(view)
	activeInterface := uiText("tui.tab_global") + " - " + uiText("tui.interface")
	testassert.Contains(t, plain, activeInterface, "active global tab should follow the open section:\n%s", plain)

	pumpPanel(panel, panel.switchTab(config.TargetOverlay))
	_, view = panel.view()
	plain = ansi.Strip(view)
	activeProject := uiText("tui.tab_project") + " - " + uiText("tui.interface")
	testassert.Contains(t, plain, activeProject, "active project tab should include the page name:\n%s", plain)
	testassert.NotContains(t, plain, uiText("tui.tab_global")+" - ", "inactive global tab should not include the page name:\n%s", plain)
	missing := config.Text("tui.overlay_missing")
	testassert.Contains(t, plain, missing, "project tab should show the missing overlay placeholder:\n%s", plain)
	testassert.NotContains(t, plain, config.OverlayFilename, "missing overlay should not show the filename:\n%s", plain)

}

func TestOptionsTabSwitchKeepsEditsAndDoesNotSave(t *testing.T) {
	_, panel := openPanel(t)
	_, path := attachTempOverlay(t, panel.session)
	pumpPanel(panel, panel.openRoot())
	panel.session.SetLauncher("foreground")
	panel.markDirty()
	drivePanel(panel, keyMsg("tab"))
	testassert.Eq(t, panel.session.Target, config.TargetOverlay, "target=%s", panel.session.Target)
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("tab switch created an overlay")
	}
	panel.session.SetLauncher("herdr")
	drivePanel(panel, keyMsg("shift-tab"))
	testassert.Eq(t, panel.session.Target, config.TargetScope, "target=%s", panel.session.Target)
	testassert.Eq(t, panel.session.Config.Launcher, "foreground", "scope edit lost: %s", panel.session.Config.Launcher)
	testassert.NoErr(t, panel.session.SetTarget(config.TargetOverlay))
	testassert.Eq(t, panel.session.Config.Launcher, "herdr", "overlay edit lost: %s", panel.session.Config.Launcher)
	testassert.True(t, panel.session.FieldOverridden("launcher"), "overlay key missing after tab switch")
}

func TestProjectTabSaveWritesOverlayOnly(t *testing.T) {
	_, panel := openPanel(t)
	_, path := attachTempOverlay(t, panel.session)
	testassert.NoErr(t, panel.session.SetTarget(config.TargetOverlay))
	panel.session.SetLauncher("foreground")
	panel.markDirty()
	testassert.NoErr(t, panel.persistNow())
	raw, err := config.ReadOverlayFile(path)
	testassert.NoErr(t, err)
	testassert.Eq(t, raw["launcher"], "foreground", "overlay %#v", raw)
	testassert.NoKey(t, raw, "kanban_agent", "inherited key copied")
	scopeCfg, err := config.LoadScope(true)
	testassert.NoErr(t, err)
	testassert.NotEq(t, scopeCfg.Launcher, "foreground", "project save wrote launcher into the scope file")
}

func TestProjectBrowseAndReviewDoesNotCreateOverlay(t *testing.T) {
	_, panel := openPanel(t)
	_, path := attachTempOverlay(t, panel.session)
	testassert.NoErr(t, panel.session.SetTarget(config.TargetOverlay))
	pumpPanel(panel, panel.dispatch(sectionReview))
	drivePanel(panel, keyMsg("esc"))
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("opening review created an overlay")
	}
}

func TestInheritedPrefixOnProjectTab(t *testing.T) {
	_, panel := openPanel(t)
	attachTempOverlay(t, panel.session)
	testassert.NoErr(t, panel.session.SetTarget(config.TargetOverlay))
	pumpPanel(panel, panel.dispatch(sectionInterface))
	_, view := panel.view()
	plain := ansi.Strip(view)
	testassert.True(t, hasInheritedMarker(plain), "missing inherit prefix:\n%s", plain)
}

func TestProjectInstallInheritPrefixUsesDefault(t *testing.T) {
	_, panel := openPanel(t)
	attachProjectTab(t, panel.session)
	pumpPanel(panel, panel.dispatch(sectionInterface))
	_, view := panel.view()
	plain := ansi.Strip(view)
	testassert.True(t, hasInheritedMarker(plain), "missing inherit prefix:\n%s", plain)
}

func TestModelInputShowsInheritedValue(t *testing.T) {
	_, panel := openPanel(t, freeTextConfig(t))
	attachTempOverlay(t, panel.session)
	testassert.NoErr(t, panel.session.SetTarget(config.TargetOverlay))
	pumpPanel(panel, panel.dispatch(sectionExecution))
	field := panel.bind.modelFields[0]
	path := modelOverlayPath(field)
	testassert.False(t, panel.session.FieldOverridden(path...), "model already overridden")
	want := panel.session.FormatInherited(field.Value())
	testassert.Eq(t, *panel.bind.modelValues[0], want, "input")
	title := optionTitle(modelIndent + field.Short)
	testassert.False(t, hasInheritedMarker(title), "input label should stay plain: %q", title)
	view := ansi.Strip(panel.bind.modelInputs[field.Key()].input.View())
	testassert.Contains(t, view, want, "input view missing %q:\n%s", want, view)
}

func TestOverlaySaveFailureKeepsEdits(t *testing.T) {
	_, panel := openPanel(t)
	dir := t.TempDir()
	// A regular file in the parent position blocks the save on every
	// platform; a read-only directory does not stop writes on Windows.
	blocked := filepath.Join(dir, "blocked")
	testassert.NoErr(t, os.WriteFile(blocked, nil, 0o600))
	path := filepath.Join(blocked, config.OverlayFilename)
	testassert.NoErr(t, panel.session.AttachOverlay(config.OverlayLocation{ProjectRoot: dir, Path: path}, nil))
	testassert.NoErr(t, panel.session.SetTarget(config.TargetOverlay))
	panel.session.SetLauncher("foreground")
	panel.markDirty()
	testassert.Err(t, panel.persistNow(), "expected save failure")
	testassert.Eq(t, panel.session.Config.Launcher, "foreground", "failed save dropped the edit")
	testassert.True(t, panel.session.OverlayDirty, "failed save cleared overlay dirty")
}

func TestScopeChromeFitsNarrowScreen(t *testing.T) {
	app, panel := openPanel(t)
	attachTempOverlay(t, panel.session)
	app.Width, app.Height = 72, 12
	pumpPanel(panel, panel.openRoot())
	_, view := panel.view()
	plain := ansi.Strip(view)
	testassert.NotEq(t, panel.session.OverlayLocation.ProjectRoot, "", "missing project root")
	testassert.False(t, !strings.Contains(plain, filepath.Base(panel.session.OverlayLocation.ProjectRoot)) &&
		!strings.Contains(plain, panel.session.OverlayLocation.ProjectRoot), "narrow view dropped project path:\n%s", plain)
}

func TestSaveAndApplyPersistsBothDirtyTabs(t *testing.T) {
	_, panel := openPanel(t)
	_, path := attachTempOverlay(t, panel.session)
	panel.session.SetLanguage("ja")
	panel.markDirty()
	testassert.NoErr(t, panel.session.SetTarget(config.TargetOverlay))
	panel.session.SetLauncher("foreground")
	panel.markDirty()
	panel.save()
	testassert.False(t, panel.session.HasUnsaved(), "save-and-apply left a dirty tab")
	raw, err := config.ReadOverlayFile(path)
	testassert.NoErr(t, err)
	testassert.Eq(t, raw["launcher"], "foreground", "overlay %#v", raw)
	scopeCfg, err := config.LoadScope(true)
	testassert.NoErr(t, err)
	testassert.Eq(t, scopeCfg.Language, "ja", "scope language=%s", scopeCfg.Language)
}

func TestRestoreTUIInheritRevertsAppTheme(t *testing.T) {
	app, panel := openPanel(t)
	attachTempOverlay(t, panel.session)
	testassert.NoErr(t, panel.session.SetTarget(config.TargetOverlay))
	inherited := panel.session.Config.TUI.Theme
	override := "light"
	if inherited == "light" {
		override = "dark"
	}
	app.Theme = override
	panel.session.SetTUIField("theme", override)
	testassert.NoErr(t, panel.session.RestoreInherit("tui", "theme"))
	panel.syncAppFromSession()
	testassert.False(t, panel.session.FieldOverridden("tui", "theme"), "theme still overridden")
	testassert.False(t, app.Theme != inherited || panel.session.Config.TUI.Theme != inherited, "app theme=%s effective=%s inherited=%s", app.Theme, panel.session.Config.TUI.Theme, inherited)
}

func TestCompactOverrideRefreshesInheritanceChrome(t *testing.T) {
	app, panel := openPanel(t)
	attachTempOverlay(t, panel.session)
	testassert.NoErr(t, panel.session.SetTarget(config.TargetOverlay))
	pumpPanel(panel, panel.openSection(sectionInterface))
	panel.bind.compact = !panel.loadedTUI.Compact
	panel.bind.applyInterface(panel)
	testassert.True(t, panel.session.FieldOverridden("tui", "compact"), "compact override not recorded")
	testassert.Eq(t, panel.rebuildFocus, interfaceFocusKey("compact"), "rebuildFocus=%q", panel.rebuildFocus)
	testassert.Eq(t, app.Compact, panel.bind.compact, "app compact=%v want %v", app.Compact, panel.bind.compact)
}

func TestMouseClickAccountsForScopeChrome(t *testing.T) {
	_, panel := openPanel(t)
	attachTempOverlay(t, panel.session)
	pumpPanel(panel, panel.openRoot())
	panel.view()
	testassert.False(t, panel.chromeLines < 1, "expected scope chrome")
	formLines := panel.currentBodyLines()
	lo, _, ok := focusRange(formLines)
	testassert.True(t, ok, "no focused row")
	target := lo + 2
	if target >= len(formLines) {
		t.Skip("popup too short for this assertion")
	}
	pumpPanel(panel, panel.HandleMouse(panel.bodyX+1, panel.bodyY+panel.chromeLines+target, mouseBtn1Clicked))
	testassert.Eq(t, panel.current, sectionReview, "click through chrome should open Review, got %q", panel.current)
}

func TestCloseConfirmDoesNotPaintFallbackNotice(t *testing.T) {
	_, panel := openPanel(t)
	attachTempOverlay(t, panel.session)
	panel.overlayNotice = config.Text("tui.overlay_file", panel.session.OverlayLocation.Path)
	panel.confirming = true
	panel.view()
	testassert.Eq(t, panel.chromeLines, 0, "confirm chromeLines=%d", panel.chromeLines)
}

func TestCloseConfirmClearsTabHits(t *testing.T) {
	_, panel := openPanel(t)
	attachTempOverlay(t, panel.session)
	pumpPanel(panel, panel.openRoot())
	panel.view()
	if len(panel.tabHits) < 2 {
		t.Fatalf("tabHits=%d", len(panel.tabHits))
	}
	hit := panel.tabHits[1]
	x := panel.bodyX + (hit.x0+hit.x1)/2
	y := panel.bodyY
	panel.confirming = true
	panel.closeChoice = closeSave
	panel.view()
	if len(panel.tabHits) != 0 {
		t.Fatalf("confirm left tabHits=%d", len(panel.tabHits))
	}
	pumpPanel(panel, panel.HandleMouse(x, y, mouseBtn1Clicked))
	testassert.Eq(t, panel.session.Target, config.TargetScope, "confirm click switched tab to %s", panel.session.Target)
}

func TestProjectLauncherChangeRefreshesInherit(t *testing.T) {
	app, panel := openPanel(t)
	app.Height = 80
	attachTempOverlay(t, panel.session)
	testassert.NoErr(t, panel.session.SetTarget(config.TargetOverlay))
	pumpPanel(panel, panel.openSection(sectionExecution))
	_, view := panel.view()
	plain := ansi.Strip(view)
	inherited := panel.session.FormatInherited(panel.session.Config.Launcher)
	testassert.Contains(t, plain, inherited, "missing inherit prefix:\n%s", plain)
	testassert.NotNil(t, panel.bind, "no bind")
	next := "foreground"
	if panel.bind.launcher == next {
		next = "herdr"
	}
	panel.bind.launcher = next
	panel.bind.apply(panel)
	testassert.Eq(t, panel.rebuildFocus, launcherFocusKey(), "rebuildFocus=%q", panel.rebuildFocus)
	pumpPanel(panel, panel.rebuildSection())
	_, view = panel.view()
	plain = ansi.Strip(view)
	testassert.NotContains(t, plain, inherited, "inherit prefix remained:\n%s", plain)
	testassert.Contains(t, plain, uiText("tui.restore_field_inherit"), "missing restore control:\n%s", plain)
}

func TestModelEditPinsAgentOnProjectTab(t *testing.T) {
	_, panel := openPanel(t)
	attachTempOverlay(t, panel.session)
	testassert.NoErr(t, panel.session.SetTarget(config.TargetOverlay))
	pumpPanel(panel, panel.openSection(sectionExecution))
	testassert.False(t, panel.session.FieldOverridden("kanban_agents", "frontier"), "agent already overridden")
	setModelValue(panel, 0, "project-model")
	panel.bind.apply(panel)
	pumpPanel(panel, panel.rebuildSection())
	testassert.True(t, panel.session.FieldOverridden("kanban_agents", "frontier"), "model edit did not pin kanban_agents.frontier")
	_, view := panel.view()
	plain := ansi.Strip(view)
	frontierTitle := optionTitle(uiText("tiers.agent_frontier"))
	for _, line := range strings.Split(plain, "\n") {
		testassert.False(t, strings.Contains(line, frontierTitle) && hasInheritedMarker(line), "frontier agent still looks inherited:\n%s", line)
	}
}

func TestModelOverrideRefreshKeepsCursorAndRestore(t *testing.T) {
	_, panel := openPanel(t, freeTextConfig(t))
	attachTempOverlay(t, panel.session)
	testassert.NoErr(t, panel.session.SetTarget(config.TargetOverlay))
	pumpPanel(panel, panel.openSection(sectionExecution))
	field := panel.bind.modelFields[0]
	input := panel.bind.modelInputs[field.Key()]
	if !strings.HasPrefix(*input.value, "(") {
		t.Fatalf("setup: want inherited input, got %q", *input.value)
	}
	pumpPanel(panel, repeatCmd(panel.bind.fieldIndex[modelFocusKey(field)], huh.NextField))
	// Replace the inherited marker with a concrete override.
	*panel.bind.modelValues[0] = ""
	panel.bind.modelInputs[field.Key()].input.Value(panel.bind.modelValues[0])
	drivePanel(panel, keyMsg("x"))
	drivePanel(panel, keyMsg("y"))
	testassert.Eq(t, *panel.bind.modelValues[0], "xy", "cursor or text lost")
	testassert.Eq(t, panel.session.Config.Models.Kanban[field.Agent][field.FieldName()], "xy", "effective model did not follow input")
	testassert.Eq(t, panel.bind.modelInputs[field.Key()].input, input.input, "input replaced")
	view := ansi.Strip(input.input.View())
	testassert.False(t, hasInheritedMarker(view), "stale inheritance: %s", view)
	confirmPageRestore(t, panel)
	testassert.False(t, panel.session.FieldOverridden(modelOverlayPath(field)...), "restore did not remove model override")
}

func TestSwitchTabSyncsAppFromSession(t *testing.T) {
	app, panel := openPanel(t)
	attachTempOverlay(t, panel.session)
	inherited := panel.session.Config.TUI.Theme
	override := "light"
	if inherited == "light" {
		override = "dark"
	}
	pumpPanel(panel, panel.switchTab(config.TargetOverlay))
	app.Theme = override
	panel.session.SetTUIField("theme", override)
	pumpPanel(panel, panel.switchTab(config.TargetScope))
	testassert.Eq(t, app.Theme, inherited, "global tab kept overlay theme %s, want %s", app.Theme, inherited)
}

func TestSwitchTabKeepsFocusedField(t *testing.T) {
	_, panel := openPanel(t)
	attachTempOverlay(t, panel.session)
	pumpPanel(panel, panel.openSection(sectionInterface))
	agentIndex := panel.bind.fieldIndex[interfaceFocusKey("agent_language")]
	testassert.False(t, agentIndex < 1, "agent language index=%d", agentIndex)
	pumpPanel(panel, repeatCmd(agentIndex, huh.NextField))
	testassert.Eq(t, panel.form.GetFocusedField(), focusableFieldAt(panel.bind, agentIndex), "setup: focus not on agent language")
	for _, target := range []string{config.TargetOverlay, config.TargetScope, config.TargetOverlay} {
		pumpPanel(panel, panel.switchTab(target))
		testassert.Eq(t, panel.session.Target, target, "target=%s want %s", panel.session.Target, target)
		wantIndex := panel.bind.fieldIndex[interfaceFocusKey("agent_language")]
		if panel.form.GetFocusedField() != focusableFieldAt(panel.bind, wantIndex) {
			key, index := panel.currentFocus()
			t.Fatalf("after switch to %s focus key=%q index=%d, want agent language at %d", target, key, index, wantIndex)
		}
	}
}

func focusableFieldAt(bind *formBinding, index int) huh.Field {
	i := 0
	for _, field := range bind.formFields {
		if field.Skip() {
			continue
		}
		if i == index {
			return field
		}
		i++
	}
	return nil
}

func TestAppUpdateRoutesOptionsClick(t *testing.T) {
	app, panel := openPanel(t)
	attachTempOverlay(t, panel.session)
	pumpPanel(panel, panel.openRoot())
	panel.view()
	testassert.False(t, panel.chromeLines < 1, "expected scope chrome")
	formLines := panel.currentBodyLines()
	lo, _, ok := focusRange(formLines)
	testassert.True(t, ok, "no focused row")
	target := lo + 2
	if target >= len(formLines) {
		t.Skip("popup too short for this assertion")
	}
	x := panel.bodyX + 1
	y := panel.bodyY + panel.chromeLines + target
	_ = app.Update(tea.MouseMsg{X: x, Y: y, Button: tea.MouseButtonLeft, Action: tea.MouseActionPress})
	cmd := app.Update(tea.MouseMsg{X: x, Y: y, Button: tea.MouseButtonLeft, Action: tea.MouseActionRelease})
	pumpPanel(panel, cmd)
	testassert.Eq(t, panel.current, sectionReview, "App.Update click should open Review, got %q", panel.current)
}

// useSessionWithoutTUISection gives panel a session on a config.json without a
// tui section, where a TUI key edited on the Project tab does not merge.
func useSessionWithoutTUISection(t *testing.T, panel *optionsPanel) *menu.Session {
	t.Helper()
	raw, err := config.LoadScopeDocument(true)
	testassert.NoErr(t, err)
	delete(raw, "tui")
	data, _ := json.Marshal(raw)
	testassert.NoErr(t, os.WriteFile(os.Getenv(config.EnvConfig), data, 0600))
	session, err := menu.NewSessionForTest(panel.session.Config)
	testassert.NoErr(t, err)
	panel.session = session
	return session
}

// editThemeIntoInvalidDraft changes the theme on the Interface page and returns it.
func editThemeIntoInvalidDraft(t *testing.T, panel *optionsPanel) string {
	t.Helper()
	pumpPanel(panel, panel.openSection(sectionInterface))
	want := "dark"
	if panel.bind.theme == want {
		want = "light"
	}
	panel.bind.theme = want
	panel.bind.apply(panel)
	testassert.False(t, panel.report == nil || panel.report.extra == "", "missing edit validation error")
	return want
}

func TestInvalidProjectInterfaceEditReportsAndKeepsInput(t *testing.T) {
	_, panel := openPanel(t)
	session := useSessionWithoutTUISection(t, panel)
	_, path := attachProjectTab(t, session)
	panel.syncAppFromSession()
	want := editThemeIntoInvalidDraft(t, panel)
	testassert.False(t, panel.bind.theme != want || !session.OverlayDirty, "failed edit discarded")
	testassert.Err(t, panel.persistNow(), "invalid candidate reported saved")
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("invalid candidate created overlay")
	}
}

func TestInvalidProjectDraftKeepsTheChosenExecutionAgent(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	cfg.KanbanAgent, cfg.KanbanAgents["large"] = "codex", "codex"
	_, panel := openPanel(t, cfg)
	session := useSessionWithoutTUISection(t, panel)
	dir := t.TempDir()
	path := filepath.Join(dir, config.OverlayFilename)
	testassert.NoErr(t, os.WriteFile(path, []byte(`{"kanban_agents":{"large":"codex"}}`), 0600))
	overlay, err := config.ReadOverlayFile(path)
	testassert.NoErr(t, err)
	location := config.OverlayLocation{ProjectRoot: dir, Path: path, Exists: true}
	testassert.NoErr(t, session.AttachOverlay(location, overlay))
	testassert.NoErr(t, session.SetTarget(config.TargetOverlay))
	panel.syncAppFromSession()
	editThemeIntoInvalidDraft(t, panel)
	pumpPanel(panel, panel.openSection(sectionExecution))
	*panel.bind.tiers["hard"] = "grok"
	panel.bind.apply(panel)
	pumpPanel(panel, panel.rebuildSection())
	if got, shown := session.Config.KanbanAgents["hard"], *panel.bind.tiers["hard"]; got != "grok" || shown != "grok" {
		t.Fatalf("session=%q selector=%q", got, shown)
	}
}

func scopeSwitchHint() string {
	return t("tui.switch_scope_tabs")
}

func TestOptionsTabKeyCyclesScope(t *testing.T) {
	_, panel := openPanel(t)
	attachTempOverlay(t, panel.session)
	pumpPanel(panel, panel.openRoot())
	drivePanel(panel, keyMsg("tab"))
	testassert.Eq(t, panel.session.Target, config.TargetOverlay, "tab target=%s", panel.session.Target)
	drivePanel(panel, keyMsg("shift-tab"))
	testassert.Eq(t, panel.session.Target, config.TargetScope, "shift-tab target=%s", panel.session.Target)
	for _, key := range []string{"]", "["} {
		drivePanel(panel, keyMsg(key))
		testassert.Eq(t, panel.session.Target, config.TargetScope, "%s must not switch scope, target=%s", key, panel.session.Target)
	}
}

func TestOptionsHintShowsAvailableTabsAndKeys(t *testing.T) {
	want := scopeSwitchHint()
	_, panel := openPanel(t)
	attachTempOverlay(t, panel.session)
	pumpPanel(panel, panel.openRoot())
	_, view := panel.view()
	if !strings.Contains(ansi.Strip(view), want) {
		t.Fatalf("root hint missing %q:\n%s", want, ansi.Strip(view))
	}
	pumpPanel(panel, panel.openSection(sectionInterface))
	_, view = panel.view()
	if !strings.Contains(ansi.Strip(view), want) {
		t.Fatalf("section hint missing %q:\n%s", want, ansi.Strip(view))
	}
	pumpPanel(panel, panel.openSection(sectionExecution))
	_, view = panel.view()
	if !strings.Contains(ansi.Strip(view), want) {
		t.Fatalf("execution hint missing %q:\n%s", want, ansi.Strip(view))
	}
}

func TestOptionsHintOmitsTabSwitchWhenUnavailable(t *testing.T) {
	// The scope hint is appended after the page hint, so match it with its separator.
	keys := " · " + scopeSwitchHint()
	_, panel := openPanel(t)
	attachTempOverlay(t, panel.session)
	panel.markDirty()
	pumpPanel(panel, panel.openCloseConfirm())
	if strings.Contains(ansi.Strip(panelView(panel)), keys) {
		t.Fatalf("confirm showed tab switch:\n%s", ansi.Strip(panelView(panel)))
	}
	drivePanel(panel, keyMsg("tab"))
	testassert.Eq(t, panel.session.Target, config.TargetScope, "confirm tab switched to %s", panel.session.Target)

	_, panel = openPanel(t)
	attachTempOverlay(t, panel.session)
	pumpPanel(panel, panel.openRoot())
	panel.showReport("title", nil, "body")
	if strings.Contains(ansi.Strip(panelView(panel)), keys) {
		t.Fatalf("report showed tab switch:\n%s", ansi.Strip(panelView(panel)))
	}
}

func panelView(panel *optionsPanel) string {
	_, view := panel.view()
	return view
}

func TestOptionsTabKeyCyclesFromTextSection(t *testing.T) {
	_, panel := openPanel(t)
	attachTempOverlay(t, panel.session)
	pumpPanel(panel, panel.openSection(sectionExecution))
	testassert.True(t, panel.acceptsText(), "execution should accept text")
	drivePanel(panel, keyMsg("tab"))
	testassert.Eq(t, panel.session.Target, config.TargetOverlay, "tab in execution target=%s", panel.session.Target)
	drivePanel(panel, keyMsg("["))
	testassert.Eq(t, panel.session.Target, config.TargetOverlay, "[ in execution switched to %s", panel.session.Target)
}

func TestOptionsHintKeepsTabSwitchWhenNarrow(t *testing.T) {
	app, panel := openPanel(t)
	attachTempOverlay(t, panel.session)
	app.Width, app.Height = 48, 16
	pumpPanel(panel, panel.openSection(sectionExecution))
	plain := ansi.Strip(panelView(panel))
	testassert.False(t, !strings.Contains(plain, "Tab") || strings.Contains(plain, "Tab ["), "narrow hint must show only the Tab key:\n%s", plain)
}

// The Global tab shows the Code Mode switch below the launch switches and saves
// it to the scope config file; the Project tab does not show it.
func TestCodeModeSwitchOnTheGlobalTabOnly(t *testing.T) {
	app, panel := openPanel(t)
	app.Height = 80
	attachTempOverlay(t, panel.session)
	pumpPanel(panel, panel.openSection(sectionExecution))
	_, view := panel.view()
	plain := ansi.Strip(view)
	timeouts := strings.Index(plain, optionTitle(uiText("tui.extended_launch_timeouts")))
	codeMode := strings.Index(plain, optionTitle(uiText("tui.executor_code_mode")))
	testassert.False(t, timeouts < 0 || codeMode < timeouts, "timeouts=%d code mode=%d\n%s", timeouts, codeMode, plain)
	panel.bind.codeMode = true
	panel.bind.apply(panel)
	testassert.True(t, config.ExecutorCodeMode(panel.session.Config), "switch edit did not reach the session")
	testassert.NoErr(t, testassert.ErrOf(panel.session.Save()))
	data, err := os.ReadFile(os.Getenv(config.EnvConfig))
	testassert.NoErr(t, err)
	saved, err := config.ValidateJSON(data)
	if err != nil || !config.ExecutorCodeMode(saved) {
		t.Fatalf("saved code mode=%v err=%v", saved != nil && config.ExecutorCodeMode(saved), err)
	}

	pumpPanel(panel, panel.switchTab(config.TargetOverlay))
	pumpPanel(panel, panel.openSection(sectionExecution))
	_, view = panel.view()
	if plain := ansi.Strip(view); strings.Contains(plain, optionTitle(uiText("tui.executor_code_mode"))) {
		t.Fatalf("the Project tab shows the host switch:\n%s", plain)
	}
}

func TestCodeModeSwitchTitles(t *testing.T) {
	langtest.PreserveSelection(t, config.CLILanguage, config.ApplyLanguageArgument)
	for lang, want := range map[string]string{"en": "Claude executor Code Mode", "cn": "Claude 执行 Agent 的 Code Mode", "ja": "Claude 実行 Agent の Code Mode"} {
		config.ApplyLanguageArgument([]string{"--lang", lang})
		testassert.CheckEq(t, uiText("tui.executor_code_mode"), want, "%s title", lang)
	}
}

func TestInlineConfirmKeepsOneSpaceBeforeButtons(t *testing.T) {
	profile := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	defer lipgloss.SetColorProfile(profile)

	p := themePalette("light")
	theme := huhThemeForTest(p)
	marker := "(inherited On)"
	title := "Show only the current column:  " + marker
	v := true
	f := inlineConfirm().Title(title).Value(&v).WithTheme(theme).WithWidth(100)
	_ = f.Init()
	plain := ansi.Strip(f.View())
	line := strings.Split(plain, "\n")[0]
	idx := strings.Index(line, marker)
	testassert.False(t, idx < 0, "marker missing: %q", line)
	after := line[idx+len(marker):]
	n := 0
	for _, r := range after {
		if r == ' ' {
			n++
			continue
		}
		break
	}
	testassert.Eq(t, n, 1, "spaces after inherited marker=%d, want 1; line=%q", n, line)
}

func huhThemeForTest(p palette) *huh.Theme {
	theme := huh.ThemeBase()
	applyHuhPalette(theme, p)
	return theme
}

func TestExecutionModelInputSavesWhenAgentsMatch(t *testing.T) {
	// This scope-save assertion must not inherit the developer project overlay.
	t.Chdir(t.TempDir())
	_, panel := openPanel(t, freeTextConfig(t))
	pumpPanel(panel, panel.dispatch(sectionExecution))
	frontier := panel.session.Config.KanbanAgents["frontier"]
	routine := panel.session.Config.KanbanAgents["routine"]
	testassert.False(t, frontier == "" || frontier != routine, "need the same agent for frontier and routine, got frontier=%q routine=%q", frontier, routine)
	testassert.False(t, len(panel.bind.modelFields) < 2, "need multiple model fields so later appends can grow the binding slice")
	before := panel.session.Config.Models.Kanban[frontier]["frontier_model"]
	drivePanel(panel, keyMsg("down"))
	testassert.Eq(t, panel.form.GetFocusedField(), panel.bind.formFields[1], "down should focus the frontier-task model input")
	typeRune(panel, 'X')
	want := before + "X"
	assertTypedIntoView(t, panel, want)
	testassert.Eq(t, panel.session.Config.Models.Kanban[frontier]["frontier_model"], want, "session frontier_model")
	testassert.True(t, panel.dirty, "typing into the model input must mark unsaved changes")
	drivePanel(panel, keyMsg("enter"))
	loaded, err := config.Load(true)
	testassert.NoErr(t, err)
	testassert.Eq(t, loaded.Models.Kanban[frontier]["frontier_model"], want, "disk frontier_model")
}

func TestExistingOptionsFormsIncludeIntegratedRoles(t *testing.T) {
	_, panel := openPanel(t)
	roles := []string{"PMQA", "Security"}
	pumpPanel(panel, panel.dispatch(sectionReview))
	for _, scale := range []string{"large", "small"} {
		for _, role := range roles {
			testassert.NotNil(t, panel.bind.reviewers[reviewerFocusKey(role, scale)], "missing reviewer %s.%s", scale, role)
		}
	}
	drivePanel(panel, keyMsg("esc"))
	pumpPanel(panel, panel.dispatch(sectionReviewStages))
	for _, scale := range []string{"large", "small"} {
		for _, role := range roles {
			value := panel.bind.stages[stageFocusKey(role, scale)]
			testassert.False(t, value == nil || *value != "auto", "missing stage or unexpected default %s.%s: %v", scale, role, value)
		}
	}
}

func TestExistingFlowRendererSupportsIntegratedRoles(t *testing.T) {
	for _, mode := range []string{"required", "auto", "skip"} {
		cfg := config.DefaultConfig()
		cfg.ReviewStages["large"] = map[string]string{"PMQA": "required", "Security": mode}
		chart := flow.BuildChart(cfg, "large")
		testassert.False(t, len(chart.Stages) != 2 || chart.Stages[0].Name != flow.StagePrimary || len(chart.Stages[0].Nodes) != 1 || chart.Stages[0].Nodes[0].Role != "PMQA" || chart.Stages[1].Name != flow.StageSecurity, "incorrect integrated stage assignment: %+v", chart.Stages)
		text := newFlowText()
		joined := strings.Join(renderFlowChart(chart, 120, text), "\n")
		if !strings.Contains(joined, "PMQA") {
			t.Fatal("missing integrated primary node", joined)
		}
		if mode == "skip" {
			if len(chart.Stages[1].Nodes) != 0 || strings.Contains(joined, "Security") || strings.Contains(joined, text.securityFix) {
				t.Fatal("skipped security stage and its loop must be hidden", joined)
			}
		} else if len(chart.Stages[1].Nodes) != 1 || chart.Stages[1].Nodes[0].Role != "Security" || !strings.Contains(joined, "Security") || !strings.Contains(joined, text.decideFix) {
			t.Fatal("missing integrated security node or decision", joined)
		}
	}
}
