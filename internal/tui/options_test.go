package tui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/install/installtest"

	"github.com/charmbracelet/bubbles/spinner"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/huh"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/muesli/termenv"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/menu"
	"github.com/dualface/kander/v2/internal/testassert"
)

type teaMsg = tea.Msg
type teaCmd = tea.Cmd
type teaBatchMsg = tea.BatchMsg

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
	testassert.NoErr(t, os.WriteFile(external, []byte(sentinel), 0o600))
	t.Setenv(config.EnvConfig, external)
	_ = newTestSession(t)
	testassert.NotEq(t, os.Getenv(config.EnvConfig), external, "test session retained inherited KANDER_CONFIG")
	data, err := os.ReadFile(external)
	testassert.NoErr(t, err)
	testassert.Eq(t, string(data), sentinel, "inherited config changed: %q", data)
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
				testassert.NoErr(t, os.WriteFile(path, []byte(tc.body), 0o600))
			}
			app.openOptions()
			runOptionsLoad(t, app)
			testassert.False(t, app.Options == nil || app.Options.loadErr == "" || app.Options.form != nil || app.Options.session != nil, "Load failure must stay on the error frame without opening the form")
			switch tc.name {
			case "missing":
				requireErrorFrame(t, app, "config does not exist", "配置不存在", "設定が存在しません")
			case "invalid-json":
				requireErrorFrame(t, app, "failed to read config", "读取配置失败", "設定の読み取りに失敗しました")
			default:
				plain := strings.ReplaceAll(ansi.Strip(app.View()), "\n", "")
				if !strings.Contains(plain, "schema") && !strings.Contains(plain, "language") {
					t.Fatalf("invalid schema frame:\n%s", ansi.Strip(app.View()))
				}
			}
		})
	}
}

func TestReopenOptionsRequiresCompleteConfig(t *testing.T) {
	app := newPanelApp(t)
	_ = newTestSession(t)
	useTestOptionsSession(t)
	app.openOptions()
	finishOptionsLoad(t, app)
	testassert.False(t, app.Options == nil || app.Options.form == nil || app.Options.loadErr != "", "valid config should open the form")
	app.Options.close()
	testassert.False(t, app.Options != nil || app.Session == nil, "close should keep the cached session")
	path := os.Getenv(config.EnvConfig)
	testassert.NoErr(t, os.WriteFile(path, []byte("{broken"), 0o600))
	app.openOptions()
	runOptionsLoad(t, app)
	testassert.False(t, app.Options == nil || app.Options.loadErr == "" || app.Options.form != nil, "reopen after a broken config must stay on the error frame")
	requireErrorFrame(t, app, "failed to read config", "读取配置失败", "設定の読み取りに失敗しました")
}

func TestOpenOptionsFromBoardKey(t *testing.T) {
	app := newPanelApp(t)
	_ = newTestSession(t)
	useTestOptionsSession(t)
	app.HandleKey("o")
	finishOptionsLoad(t, app)
	testassert.NotNil(t, app.Options, "o should open the options panel")
	testassert.NotNil(t, app.Options.form, "panel should start on the root form")
}

func TestOpenOptionsAtInterface(t *testing.T) {
	app := newPanelApp(t)
	_ = newTestSession(t)
	useTestOptionsSession(t)
	app.openOptionsAt(sectionInterface)
	finishOptionsLoad(t, app)
	testassert.False(t, app.Options == nil || app.Options.current != sectionInterface, "panel should start in the interface section")
	testassert.False(t, app.Options.form == nil || app.Options.form.GetFocusedField() != app.Options.bind.formFields[0], "default language should have initial focus")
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
	testassert.Eq(t, panel.current, sectionReview, "section=%q", panel.current)
	before := panel.session.Config.Reviewers["large"]["PMQA"]
	drivePanel(panel, keyMsg("down"))
	// ←→ edits in place, with no need to Enter through the whole section.
	drivePanel(panel, keyMsg("right"))
	after := panel.session.Config.Reviewers["large"]["PMQA"]
	testassert.NotEq(t, after, before, "right arrow did not change the reviewer (%s)", after)
	// Esc only returns one level up and must not drop the values already changed.
	drivePanel(panel, keyMsg("esc"))
	testassert.Eq(t, panel.current, "", "esc should return to the root menu, got %q", panel.current)
	if panel.session.Config.Reviewers["large"]["PMQA"] != after {
		t.Fatalf("esc discarded the edit: %s", panel.session.Config.Reviewers["large"]["PMQA"])
	}
	testassert.True(t, panel.dirty, "changed config must be marked unsaved")
	testassert.NotNil(t, app.Options, "panel must stay open")
}

func TestEnterSavesReviewSection(t *testing.T) {
	_, panel := openPanel(t)
	configPath := os.Getenv(config.EnvConfig)
	pumpPanel(panel, panel.dispatch(sectionReview))
	before := panel.session.Config.Reviewers["large"]["PMQA"]
	drivePanel(panel, keyMsg("down"))
	drivePanel(panel, keyMsg("right"))
	after := panel.session.Config.Reviewers["large"]["PMQA"]
	testassert.NotEq(t, after, before, "right arrow did not change the reviewer")
	drivePanel(panel, keyMsg("enter"))
	testassert.Eq(t, panel.current, "", "enter should return to the root menu, got %q", panel.current)
	testassert.False(t, panel.dirty, "enter should save and clear unsaved state")
	loaded, err := config.Load(true)
	testassert.NoErr(t, err)
	if loaded.Reviewers["large"]["PMQA"] != after {
		t.Fatalf("disk PMQA=%s want %s", loaded.Reviewers["large"]["PMQA"], after)
	}
	_, err = os.Stat(configPath)
	testassert.NoErr(t, err)
}

func TestBlurredInlineSelectKeepsValueColumn(t *testing.T) {
	theme := huhTheme(themePalette("dark"))
	focused := lipgloss.Width(theme.Focused.PrevIndicator.String())
	blurred := lipgloss.Width(theme.Blurred.PrevIndicator.String())
	testassert.False(t, focused != 2 || blurred != 2, "prev indicator widths focused=%d blurred=%d want 2", focused, blurred)
	testassert.Eq(t, focused, blurred, "blurred prev indicator %d must match focused %d so ←→ values do not jump", blurred, focused)
}

func TestOptionsThemeSelectListsAllThemes(t *testing.T) {
	app, panel := openPanel(t)
	pumpPanel(panel, panel.dispatch(sectionInterface))
	want := []string{"auto", "light", "light-warm", "light-contrast", "dark", "dark-soft", "dark-contrast", "tide", "dusk", "slate-dark", "slate-light", "matcha-zen", "bamboo-multiplex"}
	testassert.Eq(t, strings.Join(themes, ","), strings.Join(want, ","), "themes=%v", themes)
	drivePanel(panel, keyMsg("down"))
	drivePanel(panel, keyMsg("down"))
	for _, name := range want {
		if app.Theme != name {
			// Walk until this theme is selected so its label is visible.
			for i := 0; i < len(want) && app.Theme != name; i++ {
				drivePanel(panel, keyMsg("right"))
			}
		}
		testassert.Eq(t, app.Theme, name, "could not select %s, stuck at %s", name, app.Theme)
		_, popup := panel.view()
		if !strings.Contains(ansi.Strip(popup), app.Context.themeLabel(name)) {
			t.Fatalf("dropdown missing %s label %q in %q", name, app.Context.themeLabel(name), ansi.Strip(popup))
		}
	}
	previous := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	defer lipgloss.SetColorProfile(previous)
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
	testassert.False(t, panel.bind == nil || panel.bind.theme != "light", "theme binding=%q", panel.bind.theme)
	testassert.False(t, panel.form.GetFocusedField() != panel.bind.formFields[0] || panel.bind.fieldIndex[interfaceFocusKey("language")] != 0, "default language should be the first interface option")
	// Change a neighboring field first, then switch themes repeatedly, verifying that the refresh loses no setting and does not move focus.
	// The interface section is ordered language, agent language, theme, the two auto variants, refresh.
	for range 5 {
		drivePanel(panel, keyMsg("down"))
	}
	drivePanel(panel, keyMsg("right"))
	refresh := app.RefreshSecs
	for range 3 {
		drivePanel(panel, keyMsg("up"))
	}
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
		drivePanel(panel, keyMsg(step.key))
		testassert.False(t, app.Theme != step.theme || panel.bind.theme != step.theme, "theme=%q binding=%q want %q", app.Theme, panel.bind.theme, step.theme)
		testassert.False(t, panel.current != sectionInterface || panel.form.GetFocusedField() != panel.bind.formFields[4], "theme change should keep the interface section and theme focus")
		testassert.False(t, app.RefreshSecs != refresh || panel.bind.refresh != refresh, "theme change lost the refresh setting")
		if prefs := loadPrefs(); prefs.Theme != step.theme || prefs.Refresh != refresh {
			t.Fatalf("preferences=%+v", prefs)
		}
	}
	drivePanel(panel, keyMsg("esc"))
	pumpPanel(panel, panel.dispatch(sectionInterface))
	testassert.False(t, panel.bind.theme != "light" || panel.bind.refresh != refresh, "reopening the interface section lost the settings")
}

func TestAgentLanguageSelectUpdatesSession(t *testing.T) {
	stored := config.DefaultConfig()
	stored.WelcomeComplete = true
	stored.Language = "en"
	stored.AgentLanguage = "en"
	_, panel := openPanel(t, stored)
	pumpPanel(panel, panel.dispatch(sectionInterface))
	testassert.Eq(t, panel.bind.fieldIndex[interfaceFocusKey("language")], 0, "language should be first")
	testassert.Eq(t, panel.bind.fieldIndex[interfaceFocusKey("agent_language")], 1, "agent language should follow language")
	testassert.Eq(t, panel.bind.fieldIndex[interfaceFocusKey("theme")], 2, "theme should follow agent language")
	// language (0) -> agent language (1)
	drivePanel(panel, keyMsg("down"))
	testassert.Eq(t, panel.form.GetFocusedField(), panel.bind.formFields[2], "focus should be on agent language (formFields[2] after language spacer)")
	before := panel.session.Config.AgentLanguage
	drivePanel(panel, keyMsg("right"))
	after := panel.session.Config.AgentLanguage
	testassert.False(t, after == before || after == "", "right arrow should change agent language: before=%q after=%q", before, after)
	testassert.True(t, panel.dirty, "agent language change must mark the panel dirty")
	drivePanel(panel, keyMsg("enter"))
	loaded, err := config.Load(true)
	testassert.NoErr(t, err)
	testassert.Eq(t, loaded.AgentLanguage, after, "disk agent_language=%q want %q", loaded.AgentLanguage, after)
	pumpPanel(panel, panel.dispatch(sectionInterface))
	testassert.False(t, panel.bind.agentLanguage != after || panel.session.Config.AgentLanguage != after, "reopen lost agent language: bind=%q session=%q", panel.bind.agentLanguage, panel.session.Config.AgentLanguage)
}

func TestInterfaceWriteDoesNotCommitOtherSessionEdits(t *testing.T) {
	stored := config.DefaultConfig()
	stored.WelcomeComplete = true
	app, panel := openPanel(t, stored)
	panel.session.SetReviewer("large", "PMQA", "claude")
	panel.session.SetReviewer("small", "PMQA", "claude")
	panel.markDirty()
	app.Theme = "light"
	panel.session.Config.TUI.Theme = "light"
	panel.persistUI()
	testassert.Eq(t, app.PrefsError, "", app.PrefsError)
	loaded, err := config.Load(true)
	testassert.NoErr(t, err)
	if loaded.Reviewers["large"]["PMQA"] != stored.Reviewers["large"]["PMQA"] {
		t.Fatalf("interface write committed reviewer=%s", loaded.Reviewers["large"]["PMQA"])
	}
	testassert.Eq(t, loaded.TUI.Theme, "light", "stored theme=%s", loaded.TUI.Theme)
	testassert.False(t, panel.session.Config.Reviewers["large"]["PMQA"] != "claude" || panel.session.Config.TUI.Theme != "light", "session lost edits: %+v", panel.session.Config)
}

func TestArrowsMoveBetweenFields(t *testing.T) {
	_, panel := openPanel(t)
	pumpPanel(panel, panel.dispatch(sectionReview))
	first, _, ok := focusRange(panel.currentBodyLines())
	testassert.True(t, ok, "no focused field")
	drivePanel(panel, keyMsg("down"))
	second, _, ok := focusRange(panel.currentBodyLines())
	testassert.False(t, !ok || second == first, "down should move to the next field: %d -> %d", first, second)
	drivePanel(panel, keyMsg("up"))
	back, _, _ := focusRange(panel.currentBodyLines())
	testassert.Eq(t, back, first, "up should return to the previous field: %d != %d", back, first)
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
	lo, _, ok := focusRange(panel.currentBodyLines())
	testassert.True(t, ok, "no focused row")
	target := lo + 2
	if target >= len(panel.currentBodyLines()) {
		t.Skip("popup too short for this assertion")
	}
	pumpPanel(panel, panel.HandleMouse(panel.bodyX+1, panel.bodyY+panel.chromeLines+target, mouseBtn1Clicked))
	testassert.Eq(t, panel.current, sectionReview, "click should open Review, got %q", panel.current)
}

// TestMeasureFormDropsViewportPadding makes sure the measured value is the content height, not the padding Huh's viewport adds.
func TestMeasureFormDropsViewportPadding(t *testing.T) {
	_, panel := openPanel(t)
	pumpPanel(panel, panel.dispatch(sectionReview))
	raw := strings.Split(panel.form.View(), "\n")
	trimmed := trimTrailingBlank(raw)
	if panel.formNatural != len(trimmed) {
		t.Fatalf("formNatural=%d trimmed=%d raw=%d", panel.formNatural, len(trimmed), len(raw))
	}
	if len(raw) <= len(trimmed) {
		t.Fatalf("expected Huh viewport padding, raw=%d trimmed=%d", len(raw), len(trimmed))
	}
}

// In the nested layout the small task agent sits behind the model fields of the large task, so its position is not a fixed 1.
// Focus has to be restored to that position after a section rebuild, otherwise it jumps back to the model input of the first agent.
func TestSelectorFieldIndexAccountsForNestedModels(t *testing.T) {
	_, panel := openPanel(t)
	pumpPanel(panel, panel.dispatch(sectionExecution))
	bind := panel.bind
	testassert.NotNil(t, bind, "no binding")
	frontier := bind.fieldIndex[scaleFocusKey("frontier")]
	hard := bind.fieldIndex[scaleFocusKey("hard")]
	standard := bind.fieldIndex[scaleFocusKey("standard")]
	routine := bind.fieldIndex[scaleFocusKey("routine")]
	testassert.Eq(t, frontier, 0, "frontier agent should be first, got %d", frontier)
	testassert.False(t, // Each tier agent carries its model and reasoning effort below it, so the next tier must be at least three positions further down.
		hard < frontier+3 || standard < hard+3 || routine < standard+3, "tier positions did not skip model fields: frontier=%d hard=%d standard=%d routine=%d", frontier, hard, standard, routine)
	testassert.NotEq(t, len(bind.modelFields), 0, "模型字段没有建出来")

	pumpPanel(panel, panel.dispatch(sectionReview))
	bind = panel.bind
	previous := -1
	for _, scale := range config.TaskScales {
		for _, role := range config.ReviewRoles {
			index := bind.fieldIndex[reviewerFocusKey(role, scale)]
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
	lines := panel.currentBodyLines()
	lo, _, ok := focusRange(lines)
	testassert.True(t, ok, "no focused root item")
	text := ansi.Strip(lines[lo])
	testassert.Contains(t, text, focusMarker, "row %d missing focus marker: %q", lo, text)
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

func TestRootCursorRestoredAfterEscapeFromSection(t *testing.T) {
	_, panel := openPanel(t)
	moveRootTo(t, panel, sectionReview)
	drivePanel(panel, keyMsg("enter"))
	testassert.Eq(t, panel.current, sectionReview, "enter should open the section, got %q", panel.current)
	drivePanel(panel, keyMsg("esc"))
	assertRootFocus(t, panel, sectionReview)
}

func TestRootCursorRestoredAfterSubmitFromSection(t *testing.T) {
	_, panel := openPanel(t)
	moveRootTo(t, panel, sectionReview)
	drivePanel(panel, keyMsg("enter"))
	testassert.Eq(t, panel.current, sectionReview, "enter should open the section, got %q", panel.current)
	drivePanel(panel, keyMsg("enter"))
	assertRootFocus(t, panel, sectionReview)
}

func TestNextFieldPastLastStaysInSection(t *testing.T) {
	_, panel := openPanel(t)
	pumpPanel(panel, panel.dispatch(sectionInterface))
	for i := 0; i < panel.bind.focusable+5; i++ {
		drivePanel(panel, huh.NextField())
		testassert.Eq(t, panel.current, sectionInterface, "NextField #%d left the section: current=%q", i, panel.current)
	}
	drivePanel(panel, keyMsg("enter"))
	testassert.Eq(t, panel.current, "", "enter should still submit the section, got %q", panel.current)
}

func TestRootCursorRestoredAfterCloseConfirmKeepEditing(t *testing.T) {
	_, panel := openPanel(t)
	moveRootTo(t, panel, sectionExecution)
	panel.markDirty()
	drivePanel(panel, keyMsg("q"))
	testassert.True(t, panel.confirming, "expected the close confirmation")
	panel.closeChoice = closeBack
	pumpPanel(panel, panel.finishCloseConfirm())
	assertRootFocus(t, panel, sectionExecution)
}

// typeRune sends one character into the current form as a keyboard event, through the real input path.
func typeRune(panel *optionsPanel, ch rune) {
	drivePanel(panel, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{ch}})
}

func assertTypedIntoView(t *testing.T, panel *optionsPanel, want string) {
	t.Helper()
	view := ansi.Strip(panel.form.View())
	testassert.Contains(t, view, want, "form view missing typed value %q:\n%s", want, view)
}

func TestReviewModelInputSavesPMRole(t *testing.T) {
	_, panel := openPanel(t, freeTextConfig(t))
	pumpPanel(panel, panel.dispatch(sectionReview))
	testassert.False(t, len(panel.bind.formFields) < 2, "review section should have reviewer and model fields per scale")
	before := panel.session.Config.Models.ReviewRoles["PMQA"]["large_model"]
	drivePanel(panel, keyMsg("down"))
	drivePanel(panel, keyMsg("down"))
	modelIndex := panel.bind.fieldIndex[modelFocusKey(panel.bind.modelFields[0])]
	testassert.Eq(t, panel.form.GetFocusedField(), focusableFieldAt(panel.bind, modelIndex), "one down should focus the PM large model input after agent")
	typeRune(panel, 'X')
	want := before + "X"
	assertTypedIntoView(t, panel, want)
	testassert.Eq(t, panel.session.Config.Models.ReviewRoles["PMQA"]["large_model"], want, "session PM large_model")
	testassert.True(t, panel.dirty, "typing into the PM model input must mark unsaved changes")
	drivePanel(panel, keyMsg("enter"))
	loaded, err := config.Load(true)
	testassert.NoErr(t, err)
	testassert.Eq(t, loaded.Models.ReviewRoles["PMQA"]["large_model"], want, "disk PM large_model")
}

func TestReviewStagePerScaleSaves(t *testing.T) {
	_, panel := openPanel(t)
	pumpPanel(panel, panel.dispatch(sectionReviewStages))
	before, err := config.ReviewStageFor(panel.session.Config, "large", "PMQA")
	testassert.NoErr(t, err)
	drivePanel(panel, keyMsg("right"))
	after, err := config.ReviewStageFor(panel.session.Config, "large", "PMQA")
	testassert.False(t, err != nil || after == before, "large PMQA stage did not change: %s -> %s (%v)", before, after, err)
	small, err := config.ReviewStageFor(panel.session.Config, "small", "PMQA")
	testassert.False(t, err != nil || small != before, "small PMQA stage changed unexpectedly: %s (%v)", small, err)
	drivePanel(panel, keyMsg("enter"))
	loaded, err := config.LoadScope(true)
	testassert.NoErr(t, err)
	got, err := config.ReviewStageFor(loaded, "large", "PMQA")
	testassert.False(t, err != nil || got != after, "disk large PMQA=%s want %s (%v)", got, after, err)
}

func TestReviewerAgentPerScaleIndependent(t *testing.T) {
	_, panel := openPanel(t)
	pumpPanel(panel, panel.dispatch(sectionReview))
	beforeLarge := config.ReviewerFor(panel.session.Config, "large", "PMQA")
	beforeSmall := config.ReviewerFor(panel.session.Config, "small", "PMQA")
	drivePanel(panel, keyMsg("down"))
	drivePanel(panel, keyMsg("right"))
	afterLarge := config.ReviewerFor(panel.session.Config, "large", "PMQA")
	afterSmall := config.ReviewerFor(panel.session.Config, "small", "PMQA")
	testassert.NotEq(t, afterLarge, beforeLarge, "large PMQA reviewer did not change")
	testassert.Eq(t, afterSmall, beforeSmall, "small PM reviewer changed unexpectedly: %s -> %s", beforeSmall, afterSmall)
}

func writeTempOverlay(t *testing.T, dir string, payload map[string]any) (string, []byte) {
	t.Helper()
	path := filepath.Join(dir, config.OverlayFilename)
	data, err := json.Marshal(payload)
	testassert.NoErr(t, err)
	testassert.NoErr(t, os.WriteFile(path, data, 0o600))
	return path, data
}

func TestOptionsPanelShowsOverlayNotice(t *testing.T) {
	dir := t.TempDir()
	writeTempOverlay(t, dir, map[string]any{"kanban_agent": "claude"})
	t.Chdir(dir)
	app := newPanelApp(t)
	_ = newTestSession(t)
	useTestOptionsSession(t)
	app.openOptions()
	finishOptionsLoad(t, app)
	testassert.Contains(t, app.Options.overlayNotice, ".kander-config.json", "missing overlay notice text: %q", app.Options.overlayNotice)
	_, view := app.Options.view()
	plain := ansi.Strip(view)
	basePath := app.Options.session.BasePath
	testassert.NotEq(t, basePath, "", "missing session base path")
	testassert.False(t, !strings.Contains(plain, basePath) && !strings.Contains(plain, filepath.Base(basePath)), "global tab should show the base config path:\n%s", plain)
	testassert.NotContains(t, plain, config.OverlayFilename, "global tab should hide the overlay path:\n%s", plain)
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
	drivePanel(panel, keyMsg("down"))
	drivePanel(panel, keyMsg("right"))
	after := panel.session.Config.Reviewers["large"]["PMQA"]
	testassert.NotEq(t, after, before, "right arrow did not change the reviewer")
	drivePanel(panel, keyMsg("enter"))
	data, err := os.ReadFile(filepath.Join(dir, config.OverlayFilename))
	testassert.False(t, err != nil || string(data) != string(original), "overlay bytes changed: %s", data)
	scopeCfg, err := config.LoadScope(true)
	testassert.NoErr(t, err)
	testassert.NotEq(t, scopeCfg.KanbanAgent, "claude", "TUI save wrote overlay-only kanban_agent into the scope file")
	testassert.False(t, scopeCfg.TUI.Theme == "dark" || scopeCfg.TUI.Columns == 2, "TUI save wrote overlay-only tui values into the scope file: %+v", scopeCfg.TUI)
	if scopeCfg.Reviewers["large"]["PMQA"] != after {
		t.Fatalf("scope PMQA=%s want %s", scopeCfg.Reviewers["large"]["PMQA"], after)
	}
	merged, err := config.Load(true)
	testassert.NoErr(t, err)
	testassert.Eq(t, merged.KanbanAgent, "claude", "runtime merge lost overlay: %s", merged.KanbanAgent)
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
	data, err := os.ReadFile(filepath.Join(dir, config.OverlayFilename))
	testassert.False(t, err != nil || string(data) != string(original), "overlay bytes changed: %s", data)
	scopeCfg, err := config.LoadScope(true)
	testassert.NoErr(t, err)
	testassert.NotEq(t, scopeCfg.TUI.Theme, "dark", "saveColumns wrote overlay-only theme into the scope file")
	testassert.Eq(t, scopeCfg.TUI.Columns, 2, "scope columns=%d", scopeCfg.TUI.Columns)
	merged, err := config.Load(true)
	testassert.NoErr(t, err)
	testassert.Eq(t, merged.TUI.Theme, "dark", "runtime merge lost overlay theme: %s", merged.TUI.Theme)
	testassert.Eq(t, merged.TUI.Columns, 6, "runtime merge lost overlay columns: %d", merged.TUI.Columns)
}

func TestFitOptionsFormKeepsFooterBlankLine(t *testing.T) {
	height, gap := fitOptionsForm(10, 8)
	testassert.Eq(t, gap, "\n\n", "footer gap=%q, want blank line before hint", gap)
	testassert.Eq(t, height, 6, "form height=%d, want 6 (available minus blank+hint)", height)
	height, gap = fitOptionsForm(3, 20)
	testassert.False(t, gap != "\n\n" || height != 3, "natural fit: height=%d gap=%q", height, gap)
}
