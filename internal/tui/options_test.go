package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/install/installtest"

	"github.com/charmbracelet/bubbles/spinner"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/menu"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

type teaMsg = tea.Msg
type teaCmd = tea.Cmd
type teaBatchMsg = tea.BatchMsg

func focusedKey(panel *optionsPanel) string {
	if row := panel.focusedRow(); row != nil {
		return row.key
	}
	return ""
}

func focusKey(t *testing.T, panel *optionsPanel, key string) {
	t.Helper()
	idx := panel.rowIndexByKey(key)
	testassert.True(t, idx >= 0, "missing field %q", key)
	panel.setFocusIndex(idx)
}

func fieldIndex(panel *optionsPanel, key string) int {
	idx := panel.rowIndexByKey(key)
	if idx < 0 {
		return -1
	}
	return panel.focusablePosOf(idx)
}

func rowByKey(panel *optionsPanel, key string) *optionRow {
	if idx := panel.rowIndexByKey(key); idx >= 0 {
		return &panel.rows[idx]
	}
	return nil
}

func setFieldValue(t *testing.T, panel *optionsPanel, key, value string) {
	t.Helper()
	row := rowByKey(panel, key)
	testassert.NotNil(t, row, "missing field %q", key)
	switch row.kind {
	case optSelect:
		row.selected = value
		if row.onSelect != nil {
			row.onSelect(value)
		}
	case optInput:
		testassert.NotNil(t, row.input, "missing textinput for %q", key)
		row.input.SetValue(value)
		if !row.isCustom && row.onInput != nil {
			row.onInput(value)
		}
	default:
		t.Fatalf("field %q has kind %d", key, row.kind)
	}
}

func setFieldBool(t *testing.T, panel *optionsPanel, key string, value bool) {
	t.Helper()
	row := rowByKey(panel, key)
	testassert.NotNil(t, row, "missing toggle %q", key)
	testassert.Eq(t, row.kind, optToggle, "field %q is not a toggle", key)
	row.checked = value
	if row.onToggle != nil {
		row.onToggle(value)
	}
}

func hasRestoreRow(panel *optionsPanel) bool {
	for i := range panel.rows {
		if panel.rows[i].isRestore {
			return true
		}
	}
	return false
}

func panelFormText(panel *optionsPanel) string {
	lines, _ := panel.renderRows(themePalette(panel.app.themeName()), max(40, panel.innerWidth()))
	return ansi.Strip(strings.Join(lines, "\n"))
}

func menuOptionRows(panel *optionsPanel) []optionRow {
	var out []optionRow
	for _, r := range panel.rows {
		if r.kind == optMenu {
			out = append(out, r)
		}
	}
	return out
}

func keyMsg(name string) tea.KeyMsg {
	switch name {
	case "esc":
		return tea.KeyMsg{Type: tea.KeyEsc}
	case "enter":
		return tea.KeyMsg{Type: tea.KeyEnter}
	case "up":
		return tea.KeyMsg{Type: tea.KeyUp}
	case "down":
		return tea.KeyMsg{Type: tea.KeyDown}
	case "left":
		return tea.KeyMsg{Type: tea.KeyLeft}
	case "right":
		return tea.KeyMsg{Type: tea.KeyRight}
	case "tab":
		return tea.KeyMsg{Type: tea.KeyTab}
	case "shift-tab":
		return tea.KeyMsg{Type: tea.KeyShiftTab}
	}
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(name)}
}

func newPanelSpinner(app *App) spinner.Model {
	model := spinner.New()
	model.Spinner = spinner.Dot
	return model
}

func newPanelApp(t *testing.T) *App {
	t.Helper()
	app := newApp(true, 30, tuiPageContext(),
		func() (BoardPayload, error) { return BoardPayload{}, nil },
		func(string) (Task, error) { return Task{}, nil },
		"dark", 40, func(int) (config.TUI, error) { return config.TUI{}, nil }, func(string) (bool, string) { return true, "" })
	// Tall enough for the execution page, whose model and effort Selects take two lines each.
	app.Width, app.Height = 120, 44
	return app
}

// newTestSession builds a config session directly, without any environment probing.
// It overrides KANDER_CONFIG and every agent config directory variable with a
// missing directory, so saving options cannot reach the user's config or the
// rules of an agent that honors one of those variables. It restores the language
// selection when t ends, because loading and saving the panel bind a language.
func newTestSession(t *testing.T, initial ...*config.Config) *menu.Session {
	t.Helper()
	preserveLanguageSelection(t)
	isolateTestConfig(t)
	missing := t.TempDir()
	for _, name := range installtest.AgentConfigEnvNames() {
		t.Setenv(name, filepath.Join(missing, name))
	}
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	if len(initial) > 0 {
		cfg = config.Clone(initial[0])
	}
	testassert.NoErr(t, testassert.ErrOf(config.Save(cfg)))
	session, err := menu.NewSessionForTest(cfg)
	testassert.NoErr(t, err)
	return session
}

func TestNewTestSessionForcesTemporaryConfig(t *testing.T) {
	external := filepath.Join(t.TempDir(), "user-config.json")
	const sentinel = "do not overwrite\n"
	testkit.WriteConfig(t, external, sentinel)
	t.Setenv(config.EnvConfig, external)
	_ = newTestSession(t)
	testassert.NotEq(t, os.Getenv(config.EnvConfig), external, "test session retained inherited KANDER_CONFIG")
	testassert.Eq(t, testkit.ReadFile(t, external), sentinel, "inherited config changed")
}

func useTestOptionsSession(t *testing.T) {
	t.Helper()
	original := newOptionsSession
	newOptionsSession = func(existing *config.Config, _ bool) (*menu.Session, error) {
		return menu.NewSessionForTest(existing)
	}
	t.Cleanup(func() { newOptionsSession = original })
}

func runOptionsLoad(t *testing.T, app *App) {
	t.Helper()
	testassert.NotNil(t, app.pendingWork, "openOptions should reload from disk")
	work := app.pendingWork
	app.pendingWork = nil
	cmd := app.applyWork(work())
	testassert.NotNil(t, app.Options, "options panel")
	if app.Options.loadErr != "" {
		return
	}
	if cmd != nil {
		pumpPanel(app.Options, cmd)
	}
}

func finishOptionsLoad(t *testing.T, app *App) {
	t.Helper()
	runOptionsLoad(t, app)
	testassert.Eq(t, app.Options.loadErr, "", "load: %s", app.Options.loadErr)
	testassert.NotNil(t, app.Options.session, "session")
}

func requireErrorFrame(t *testing.T, app *App, needles ...string) {
	t.Helper()
	plain := strings.ReplaceAll(ansi.Strip(app.View()), "\n", "")
	for _, needle := range needles {
		if strings.Contains(plain, needle) {
			return
		}
	}
	t.Fatalf("error frame missing %q:\n%s", needles, ansi.Strip(app.View()))
}

func TestOpenOptionsRequiresCompleteConfig(t *testing.T) {
	for _, tc := range []struct {
		name, body string
	}{
		{"missing", ""},
		{"invalid-json", "{broken"},
		{"invalid-schema", `{"language":"xx"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := newPanelApp(t)
			path := filepath.Join(t.TempDir(), "config.json")
			t.Setenv(config.EnvConfig, path)
			if tc.body != "" {
				testkit.WriteConfig(t, path, tc.body)
			}
			app.openOptions()
			runOptionsLoad(t, app)
			testassert.False(t, app.Options == nil || app.Options.loadErr == "" || app.Options.hasForm() || app.Options.session != nil, "Load failure must stay on the error frame without opening the form")
			switch tc.name {
			case "missing":
				requireErrorFrame(t, app, "config does not exist", "配置不存在", "設定が存在しません")
			case "invalid-json":
				requireErrorFrame(t, app, "failed to read config", "读取配置失败", "設定の読み取りに失敗しました")
			default:
				requireErrorFrame(t, app, "schema", "language")
			}
		})
	}
}

func TestReopenOptionsRequiresCompleteConfig(t *testing.T) {
	app := openLoadedOptions(t)
	testassert.False(t, app.Options == nil || !app.Options.hasForm() || app.Options.loadErr != "", "valid config should open the form")
	app.Options.close()
	testassert.False(t, app.Options != nil || app.Session == nil, "close should keep the cached session")
	testkit.WriteConfig(t, os.Getenv(config.EnvConfig), "{broken")
	app.openOptions()
	runOptionsLoad(t, app)
	testassert.False(t, app.Options == nil || app.Options.loadErr == "" || app.Options.hasForm(), "reopen after a broken config must stay on the error frame")
	requireErrorFrame(t, app, "failed to read config", "读取配置失败", "設定の読み取りに失敗しました")
}

func TestOpenOptionsFromBoardKey(t *testing.T) {
	app := newPanelApp(t)
	_ = newTestSession(t)
	useTestOptionsSession(t)
	app.HandleKey("o")
	finishOptionsLoad(t, app)
	testassert.NotNil(t, app.Options, "o should open the options panel")
	testassert.True(t, app.Options.hasForm(), "panel should start on the root form")
}

func TestOpenOptionsAtInterface(t *testing.T) {
	app := newPanelApp(t)
	_ = newTestSession(t)
	useTestOptionsSession(t)
	app.openOptionsAt(sectionInterface)
	finishOptionsLoad(t, app)
	testassert.False(t, app.Options == nil || app.Options.current != sectionInterface, "panel should start in the interface section")
	testassert.False(t, !app.Options.hasForm() || focusedKey(app.Options) != interfaceFocusKey("language"), "default language should have initial focus")
}

// openLoadedOptions creates a test app and session, opens options, and completes the initial load.
func openLoadedOptions(t *testing.T, initial ...*config.Config) *App {
	t.Helper()
	app := newPanelApp(t)
	_ = newTestSession(t, initial...)
	useTestOptionsSession(t)
	app.openOptions()
	finishOptionsLoad(t, app)
	return app
}

func driveKeys(panel *optionsPanel, keys ...string) {
	for _, k := range keys {
		drivePanel(panel, keyMsg(k))
	}
}

func driveRepeatKey(panel *optionsPanel, key string, n int) {
	for range n {
		drivePanel(panel, keyMsg(key))
	}
}

func mustReadOverlay(t *testing.T, path string) map[string]any {
	t.Helper()
	raw, err := config.ReadOverlayFile(path)
	testassert.NoErr(t, err)
	return raw
}

// Send one message to the panel and run the commands it returns, simulating the Bubble Tea event loop.
func drivePanel(panel *optionsPanel, msg teaMsg) {
	pumpPanel(panel, panel.Update(msg))
}

// pumpPanel runs one command chain in place of Bubble Tea. The chain may contain timer commands such as
// cursor blinking, which would really sleep when run synchronously, so each step gets a very short timeout.
func pumpPanel(panel *optionsPanel, cmd teaCmd) {
	for i := 0; i < 24 && cmd != nil; i++ {
		msg, ok := runCmd(cmd)
		if !ok || msg == nil {
			return
		}
		if batch, ok := msg.(teaBatchMsg); ok {
			for _, item := range batch {
				pumpPanel(panel, item)
			}
			return
		}
		cmd = panel.Update(msg)
	}
}

func runCmd(cmd teaCmd) (teaMsg, bool) {
	done := make(chan teaMsg, 1)
	go func() { done <- cmd() }()
	select {
	case msg := <-done:
		return msg, true
	case <-time.After(250 * time.Millisecond):
		return nil, false
	}
}

func openPanel(t *testing.T, initial ...*config.Config) (*App, *optionsPanel) {
	t.Helper()
	app := newPanelApp(t)
	panel := &optionsPanel{app: app, spinner: newPanelSpinner(app)}
	app.Options = panel
	panel.session = newTestSession(t, initial...)
	panel.loadedTUI = panel.session.Config.TUI
	panel.appliedTUI = nil
	pumpPanel(panel, panel.openRoot())
	return app, panel
}

func TestEscapeKeepsSectionEdits(t *testing.T) {
	app, panel := openPanel(t)
	pumpPanel(panel, panel.dispatch(sectionReview))
	testassert.Eq(t, panel.current, sectionReview, "section")
	before := panel.session.Config.Reviewers["large"]["PMQA"]
	// ←→ edits in place, with no need to Enter through the whole section.
	driveKeys(panel, "down", "right")
	after := panel.session.Config.Reviewers["large"]["PMQA"]
	testassert.NotEq(t, after, before, "right arrow did not change the reviewer")
	// Esc only returns one level up and must not drop the values already changed.
	driveKeys(panel, "esc")
	testassert.Eq(t, panel.current, "", "esc should return to the root menu")
	testassert.Eq(t, panel.session.Config.Reviewers["large"]["PMQA"], after, "esc discarded the edit")
	testassert.True(t, panel.dirty, "changed config must be marked unsaved")
	testassert.NotNil(t, app.Options, "panel must stay open")
}

func TestEnterSavesReviewSection(t *testing.T) {
	_, panel := openPanel(t)
	configPath := os.Getenv(config.EnvConfig)
	pumpPanel(panel, panel.dispatch(sectionReview))
	before := panel.session.Config.Reviewers["large"]["PMQA"]
	driveKeys(panel, "down", "right")
	after := panel.session.Config.Reviewers["large"]["PMQA"]
	testassert.NotEq(t, after, before, "right arrow did not change the reviewer")
	driveKeys(panel, "enter")
	testassert.Eq(t, panel.current, "", "enter should return to the root menu")
	testassert.False(t, panel.dirty, "enter should save and clear unsaved state")
	testassert.Eq(t, mustLoadConfig(t, true).Reviewers["large"]["PMQA"], after, "disk PMQA")
	testassert.NoErr(t, testassert.ErrOf(os.Stat(configPath)))
}

func TestBlurredInlineSelectKeepsValueColumn(t *testing.T) {
	_, panel := openPanel(t)
	pumpPanel(panel, panel.dispatch(sectionInterface))
	pal := themePalette("dark")
	lines, _ := panel.renderRows(pal, 80)
	var focusedCol, blurredCol int
	for _, line := range lines {
		plain := ansi.Strip(line)
		idx := strings.Index(plain, "← ")
		if idx < 0 {
			continue
		}
		col := displayWidth(plain[:idx])
		if strings.HasPrefix(plain, focusBorder) {
			focusedCol = col
		} else if blurredCol == 0 {
			blurredCol = col
		}
	}
	testassert.True(t, focusedCol > 0 && blurredCol > 0, "missing selector rows: focused=%d blurred=%d", focusedCol, blurredCol)
	testassert.Eq(t, focusedCol, blurredCol, "blurred selector must align with focused so ←→ values do not jump")
}

func TestOptionsThemeSelectListsAllThemes(t *testing.T) {
	app, panel := openPanel(t)
	pumpPanel(panel, panel.dispatch(sectionInterface))
	want := []string{"auto", "light", "light-warm", "light-contrast", "dark", "dark-soft", "dark-contrast", "tide", "dusk", "slate-dark", "slate-light", "matcha-zen", "bamboo-multiplex"}
	testassert.Eq(t, strings.Join(themes, ","), strings.Join(want, ","), "themes=%v", themes)
	driveKeys(panel, "down", "down")
	for _, name := range want {
		// Walk until this theme is selected so its label is visible.
		for i := 0; i < len(want) && app.Theme != name; i++ {
			driveKeys(panel, "right")
		}
		testassert.Eq(t, app.Theme, name, "could not select %s", name)
		testassert.Contains(t, panelText(panel), app.Context.themeLabel(name), "dropdown missing %s label", name)
	}
	useTrueColor(t)
	for _, name := range want {
		if name == "auto" {
			continue
		}
		app.Theme = name
		_, popup := panel.view()
		bg := trueColorSeq(string(themePalette(name).Bg), false)
		testassert.Contains(t, popup, bg, "options panel %s missing canvas %s", name, bg)
	}
}

func TestThemeChangeKeepsInterfaceState(t *testing.T) {
	app, panel := openPanel(t)
	panel.session.Config.TUI.Theme = "light"
	panel.loadedTUI = panel.session.Config.TUI
	app.Theme = "light"
	pumpPanel(panel, panel.dispatch(sectionInterface))
	testassert.Eq(t, rowByKey(panel, interfaceFocusKey("theme")).selected, "light", "theme row")
	testassert.False(t, focusedKey(panel) != interfaceFocusKey("language") || fieldIndex(panel, interfaceFocusKey("language")) != 0, "default language should be the first interface option")
	// Change a neighboring field first, then switch themes repeatedly, verifying that the refresh loses no setting and does not move focus.
	// The interface section is ordered language, agent language, theme, the two auto variants, refresh.
	driveRepeatKey(panel, "down", 5)
	driveKeys(panel, "right")
	refresh := app.RefreshSecs
	driveRepeatKey(panel, "up", 3)
	for _, step := range []struct{ key, theme string }{
		{"right", "light-warm"},
		{"right", "light-contrast"},
		{"right", "dark"},
		{"right", "dark-soft"},
		{"right", "dark-contrast"},
		{"right", "tide"},
		{"right", "dusk"},
		{"right", "slate-dark"},
		{"right", "slate-light"},
		{"right", "matcha-zen"},
		{"right", "bamboo-multiplex"},
		{"right", "auto"},
		{"right", "light"},
		{"left", "auto"},
		{"left", "bamboo-multiplex"},
		{"right", "auto"},
		{"right", "light"},
	} {
		driveKeys(panel, step.key)
		testassert.False(t, app.Theme != step.theme || rowByKey(panel, interfaceFocusKey("theme")).selected != step.theme, "theme=%q row=%q want %q", app.Theme, rowByKey(panel, interfaceFocusKey("theme")).selected, step.theme)
		testassert.False(t, panel.current != sectionInterface || focusedKey(panel) != interfaceFocusKey("theme"), "theme change should keep the interface section and theme focus")
		testassert.False(t, app.RefreshSecs != refresh || rowByKey(panel, interfaceFocusKey("refresh")).selected != formatInt(refresh), "theme change lost the refresh setting")
		prefs := loadPrefs()
		testassert.False(t, prefs.Theme != step.theme || prefs.Refresh != refresh, "preferences=%+v", prefs)
	}
	driveKeys(panel, "esc")
	pumpPanel(panel, panel.dispatch(sectionInterface))
	testassert.False(t, rowByKey(panel, interfaceFocusKey("theme")).selected != "light" || rowByKey(panel, interfaceFocusKey("refresh")).selected != formatInt(refresh), "reopening the interface section lost the settings")
}

func TestAgentLanguageSelectUpdatesSession(t *testing.T) {
	stored := welcomeConfig(func(c *config.Config) { c.Language, c.AgentLanguage = "en", "en" })
	_, panel := openPanel(t, stored)
	pumpPanel(panel, panel.dispatch(sectionInterface))
	testassert.Eq(t, fieldIndex(panel, interfaceFocusKey("language")), 0, "language should be first")
	testassert.Eq(t, fieldIndex(panel, interfaceFocusKey("agent_language")), 1, "agent language should follow language")
	testassert.Eq(t, fieldIndex(panel, interfaceFocusKey("theme")), 2, "theme should follow agent language")
	// language (0) -> agent language (1)
	driveKeys(panel, "down")
	testassert.Eq(t, focusedKey(panel), interfaceFocusKey("agent_language"), "focus should be on agent language")
	before := panel.session.Config.AgentLanguage
	driveKeys(panel, "right")
	after := panel.session.Config.AgentLanguage
	testassert.False(t, after == before || after == "", "right arrow should change agent language: before=%q after=%q", before, after)
	testassert.True(t, panel.dirty, "agent language change must mark the panel dirty")
	driveKeys(panel, "enter")
	testassert.Eq(t, mustLoadConfig(t, true).AgentLanguage, after, "disk agent_language")
	pumpPanel(panel, panel.dispatch(sectionInterface))
	testassert.False(t, rowByKey(panel, interfaceFocusKey("agent_language")).selected != after || panel.session.Config.AgentLanguage != after, "reopen lost agent language")
}

func TestInterfaceWriteDoesNotCommitOtherSessionEdits(t *testing.T) {
	stored := welcomeConfig()
	app, panel := openPanel(t, stored)
	panel.session.SetReviewer("large", "PMQA", "claude")
	panel.session.SetReviewer("small", "PMQA", "claude")
	panel.markDirty()
	app.Theme = "light"
	panel.session.Config.TUI.Theme = "light"
	panel.persistUI()
	testassert.Eq(t, app.PrefsError, "", app.PrefsError)
	loaded := mustLoadConfig(t, true)
	testassert.Eq(t, loaded.Reviewers["large"]["PMQA"], stored.Reviewers["large"]["PMQA"], "interface write committed reviewer")
	testassert.Eq(t, loaded.TUI.Theme, "light", "stored theme")
	testassert.False(t, panel.session.Config.Reviewers["large"]["PMQA"] != "claude" || panel.session.Config.TUI.Theme != "light", "session lost edits: %+v", panel.session.Config)
}

func TestArrowsMoveBetweenFields(t *testing.T) {
	_, panel := openPanel(t)
	pumpPanel(panel, panel.dispatch(sectionReview))
	first, ok := panel.focusedHit()
	testassert.True(t, ok, "no focused field")
	drivePanel(panel, keyMsg("down"))
	second, ok := panel.focusedHit()
	testassert.False(t, !ok || second.y0 == first.y0, "down should move to the next field: %d -> %d", first.y0, second.y0)
	drivePanel(panel, keyMsg("up"))
	back, _ := panel.focusedHit()
	testassert.Eq(t, back.y0, first.y0, "up should return to the previous field: %d != %d", back.y0, first.y0)
}

func TestUnsavedChangesGuardOnClose(t *testing.T) {
	app, panel := openPanel(t)
	// In a clean state q closes right away.
	drivePanel(panel, keyMsg("q"))
	testassert.Nil(t, app.Options, "q should close a clean panel")

	app, panel = openPanel(t)
	panel.markDirty()
	drivePanel(panel, keyMsg("o"))
	testassert.NotNil(t, app.Options, "unsaved changes must not close silently")
	testassert.True(t, panel.confirming, "expected the close confirmation")
	panel.closeChoice = closeDiscard
	pumpPanel(panel, panel.finishCloseConfirm())
	testassert.Nil(t, app.Options, "discard should close the panel")
}

func TestMouseClickOpensMenuRow(t *testing.T) {
	_, panel := openPanel(t)
	panel.view()
	hit, ok := panel.focusedHit()
	testassert.True(t, ok, "no focused row")
	target := hit.y0 + 2
	if target >= len(panel.formLines) {
		t.Skip("popup too short for this assertion")
	}
	pumpPanel(panel, panel.HandleMouse(panel.bodyX+1, panel.bodyY+panel.chromeLines+target, mouseBtn1Clicked))
	testassert.Eq(t, panel.current, sectionReview, "click should open Review, got %q", panel.current)
}

func TestMeasureFormMatchesRenderedLines(t *testing.T) {
	_, panel := openPanel(t)
	pumpPanel(panel, panel.dispatch(sectionReview))
	lines, _ := panel.renderRows(themePalette(panel.app.themeName()), panel.innerWidth())
	testassert.Eq(t, panel.formNatural, len(lines), "formNatural vs rendered lines")
	testassert.True(t, panel.formNatural > 1, "expected multi-line review section")
}

// In the nested layout the small task agent sits behind the model fields of the large task, so its position is not a fixed 1.
// Focus has to be restored to that position after a section rebuild, otherwise it jumps back to the model input of the first agent.
func TestSelectorFieldIndexAccountsForNestedModels(t *testing.T) {
	_, panel := openPanel(t)
	pumpPanel(panel, panel.dispatch(sectionExecution))
	frontier := fieldIndex(panel, scaleFocusKey("frontier"))
	hard := fieldIndex(panel, scaleFocusKey("hard"))
	standard := fieldIndex(panel, scaleFocusKey("standard"))
	routine := fieldIndex(panel, scaleFocusKey("routine"))
	testassert.Eq(t, frontier, 0, "frontier agent should be first, got %d", frontier)
	testassert.False(t, hard < frontier+3 || standard < hard+3 || routine < standard+3, "tier positions did not skip model fields: frontier=%d hard=%d standard=%d routine=%d", frontier, hard, standard, routine)

	pumpPanel(panel, panel.dispatch(sectionReview))
	previous := -1
	for _, scale := range config.TaskScales {
		for _, role := range config.ReviewRoles {
			index := fieldIndex(panel, reviewerFocusKey(role, scale))
			testassert.False(t, index <= previous, "%s %s Reviewer 位置 %d 未按规模分组递增", scale, role, index)
			previous = index
		}
	}
}

func moveRootTo(t *testing.T, panel *optionsPanel, section string) {
	t.Helper()
	for i := 0; i < 8 && panel.section != section; i++ {
		drivePanel(panel, keyMsg("down"))
	}
	testassert.Eq(t, panel.section, section, "could not move root cursor to %q, got %q", section, panel.section)
}

func assertRootFocus(t *testing.T, panel *optionsPanel, want string) {
	t.Helper()
	testassert.Eq(t, panel.current, "", "expected root menu, current=%q", panel.current)
	testassert.False(t, panel.confirming, "still on close confirmation")
	testassert.Eq(t, panel.section, want, "section binding=%q, want %q", panel.section, want)
	hit, ok := panel.focusedHit()
	testassert.True(t, ok, "no focused root item")
	text := ansi.Strip(panel.formLines[hit.y0])
	testassert.Contains(t, text, focusMarker, "row %d missing focus marker: %q", hit.y0, text)
	labels := map[string]string{
		sectionInterface:    uiText("tui.interface"),
		sectionExecution:    uiText("tui.execution_and_models"),
		sectionReview:       uiText("tui.review_and_models"),
		sectionReviewStages: uiText("tui.review_stages"),
		sectionDoctor:       uiText("tui.environment_check"),
		sectionSave:         uiText("tui.save_and_apply"),
		sectionClose:        uiText("tui.close_2"),
	}
	testassert.Contains(t, text, labels[want], "focus on %q, want section %s", text, want)
}

func TestRootCursorRestored(t *testing.T) {
	for _, key := range []string{"esc", "enter"} {
		t.Run(key, func(t *testing.T) {
			_, panel := openPanel(t)
			moveRootTo(t, panel, sectionReview)
			driveKeys(panel, "enter")
			testassert.Eq(t, panel.current, sectionReview, "enter should open the section")
			driveKeys(panel, key)
			assertRootFocus(t, panel, sectionReview)
		})
	}
	t.Run("keep-editing", func(t *testing.T) {
		_, panel := openPanel(t)
		moveRootTo(t, panel, sectionExecution)
		panel.markDirty()
		driveKeys(panel, "q")
		testassert.True(t, panel.confirming, "expected the close confirmation")
		panel.closeChoice = closeBack
		pumpPanel(panel, panel.finishCloseConfirm())
		assertRootFocus(t, panel, sectionExecution)
	})
}

func TestNextFieldPastLastStaysInSection(t *testing.T) {
	_, panel := openPanel(t)
	pumpPanel(panel, panel.dispatch(sectionInterface))
	for i := range len(panel.focusableIndices()) + 5 {
		drivePanel(panel, keyMsg("down"))
		testassert.Eq(t, panel.current, sectionInterface, "down #%d left the section", i)
	}
	driveKeys(panel, "enter")
	testassert.Eq(t, panel.current, "", "enter should still submit the section")
}

// typeRune sends one character into the current form as a keyboard event, through the real input path.
func typeRune(panel *optionsPanel, ch rune) {
	drivePanel(panel, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{ch}})
}

func assertTypedIntoView(t *testing.T, panel *optionsPanel, want string) {
	t.Helper()
	view := panelFormText(panel)
	testassert.Contains(t, view, want, "form view missing typed value %q:\n%s", want, view)
}

func TestReviewModelInputSavesPMRole(t *testing.T) {
	_, panel := openPanel(t, freeTextConfig(t))
	pumpPanel(panel, panel.dispatch(sectionReview))
	testassert.False(t, len(panel.rows) < 2, "review section should have reviewer and model fields per scale")
	before := panel.session.Config.Models.ReviewRoles["PMQA"]["large_model"]
	driveKeys(panel, "down", "down")
	testassert.Eq(t, focusedKey(panel), "model:PMQA.large_model", "down should focus the PM large model input after agent")
	typeRune(panel, 'X')
	want := before + "X"
	assertTypedIntoView(t, panel, want)
	testassert.Eq(t, panel.session.Config.Models.ReviewRoles["PMQA"]["large_model"], want, "session PM large_model")
	testassert.True(t, panel.dirty, "typing into the PM model input must mark unsaved changes")
	driveKeys(panel, "enter")
	testassert.Eq(t, mustLoadConfig(t, true).Models.ReviewRoles["PMQA"]["large_model"], want, "disk PM large_model")
}

func TestReviewStagePerScaleSaves(t *testing.T) {
	_, panel := openPanel(t)
	pumpPanel(panel, panel.dispatch(sectionReviewStages))
	before, err := config.ReviewStageFor(panel.session.Config, "large", "PMQA")
	testassert.NoErr(t, err)
	driveKeys(panel, "right")
	after, err := config.ReviewStageFor(panel.session.Config, "large", "PMQA")
	testassert.False(t, err != nil || after == before, "large PMQA stage did not change: %s -> %s (%v)", before, after, err)
	small, err := config.ReviewStageFor(panel.session.Config, "small", "PMQA")
	testassert.False(t, err != nil || small != before, "small PMQA stage changed unexpectedly: %s (%v)", small, err)
	driveKeys(panel, "enter")
	got, err := config.ReviewStageFor(mustLoadScope(t, true), "large", "PMQA")
	testassert.False(t, err != nil || got != after, "disk large PMQA=%s want %s (%v)", got, after, err)
}

func TestReviewerAgentPerScaleIndependent(t *testing.T) {
	_, panel := openPanel(t)
	pumpPanel(panel, panel.dispatch(sectionReview))
	beforeLarge := config.ReviewerFor(panel.session.Config, "large", "PMQA")
	beforeSmall := config.ReviewerFor(panel.session.Config, "small", "PMQA")
	driveKeys(panel, "down", "right")
	testassert.NotEq(t, config.ReviewerFor(panel.session.Config, "large", "PMQA"), beforeLarge, "large PMQA reviewer did not change")
	testassert.Eq(t, config.ReviewerFor(panel.session.Config, "small", "PMQA"), beforeSmall, "small PM reviewer changed unexpectedly")
}

func writeTempOverlay(t *testing.T, dir string, payload map[string]any) (string, []byte) {
	t.Helper()
	path := filepath.Join(dir, config.OverlayFilename)
	data := testkit.MarshalJSON(t, payload)
	testkit.WriteConfig(t, path, data)
	return path, data
}

func TestOptionsPanelShowsOverlayNotice(t *testing.T) {
	dir := t.TempDir()
	writeTempOverlay(t, dir, map[string]any{"kanban_agent": "claude"})
	t.Chdir(dir)
	app := openLoadedOptions(t)
	testassert.Contains(t, app.Options.overlayNotice, ".kander-config.json", "missing overlay notice text")
	plain := panelText(app.Options)
	basePath := app.Options.session.BasePath
	testassert.NotEq(t, basePath, "", "missing session base path")
	testassert.False(t, !strings.Contains(plain, basePath) && !strings.Contains(plain, filepath.Base(basePath)), "global tab should show the base config path:\n%s", plain)
	testassert.NotContains(t, plain, config.OverlayFilename, "global tab should hide the overlay path")
}

func TestOptionsSaveLeavesOverlayIsolated(t *testing.T) {
	dir := t.TempDir()
	_, original := writeTempOverlay(t, dir, map[string]any{
		"kanban_agent": "claude",
		"tui":          map[string]any{"theme": "dark", "columns": 2},
	})
	t.Chdir(dir)
	_, panel := openPanel(t)
	pumpPanel(panel, panel.dispatch(sectionReview))
	before := panel.session.Config.Reviewers["large"]["PMQA"]
	driveKeys(panel, "down", "right")
	after := panel.session.Config.Reviewers["large"]["PMQA"]
	testassert.NotEq(t, after, before, "right arrow did not change the reviewer")
	driveKeys(panel, "enter")
	testassert.Eq(t, testkit.ReadFile(t, filepath.Join(dir, config.OverlayFilename)), string(original), "overlay bytes changed")
	scopeCfg := mustLoadScope(t, true)
	testassert.NotEq(t, scopeCfg.KanbanAgent, "claude", "TUI save wrote overlay-only kanban_agent into the scope file")
	testassert.False(t, scopeCfg.TUI.Theme == "dark" || scopeCfg.TUI.Columns == 2, "TUI save wrote overlay-only tui values into the scope file: %+v", scopeCfg.TUI)
	testassert.Eq(t, scopeCfg.Reviewers["large"]["PMQA"], after, "scope PMQA")
	merged := mustLoadConfig(t, true)
	testassert.Eq(t, merged.KanbanAgent, "claude", "runtime merge lost overlay")
	testassert.False(t, merged.TUI.Theme != "dark" || merged.TUI.Columns != 2, "runtime merge lost overlay tui: %+v", merged.TUI)
}

func TestSaveColumnsLeavesOverlayTUIIsolated(t *testing.T) {
	dir := t.TempDir()
	_, original := writeTempOverlay(t, dir, map[string]any{
		"tui": map[string]any{"theme": "dark", "columns": 6},
	})
	t.Chdir(dir)
	_ = newTestSession(t)
	testassert.NoErr(t, testassert.ErrOf(saveColumns(2)))
	testassert.Eq(t, testkit.ReadFile(t, filepath.Join(dir, config.OverlayFilename)), string(original), "overlay bytes changed")
	scopeCfg := mustLoadScope(t, true)
	testassert.NotEq(t, scopeCfg.TUI.Theme, "dark", "saveColumns wrote overlay-only theme into the scope file")
	testassert.Eq(t, scopeCfg.TUI.Columns, 2, "scope columns")
	merged := mustLoadConfig(t, true)
	testassert.Eq(t, merged.TUI.Theme, "dark", "runtime merge lost overlay theme")
	testassert.Eq(t, merged.TUI.Columns, 6, "runtime merge lost overlay columns")
}

func TestFitOptionsFormKeepsFooterBlankLine(t *testing.T) {
	height, gap := fitOptionsForm(10, 8)
	testassert.Eq(t, gap, "\n\n", "footer gap=%q, want blank line before hint", gap)
	testassert.Eq(t, height, 6, "form height=%d, want 6 (available minus blank+hint)", height)
	height, gap = fitOptionsForm(3, 20)
	testassert.False(t, gap != "\n\n" || height != 3, "natural fit: height=%d gap=%q", height, gap)
}
