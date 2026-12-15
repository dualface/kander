package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/i18n"
	"github.com/dualface/kander/v2/internal/menu"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

func resetTestLocale(t *testing.T, envLang string, clearPOSIX bool) {
	t.Helper()
	config.ApplyLanguageArgument(nil)
	t.Setenv(config.EnvLangCLI, "")
	t.Setenv(config.EnvLang, envLang)
	if clearPOSIX {
		for _, k := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
			t.Setenv(k, "")
		}
	}
	t.Cleanup(func() { config.BindConfigLanguage(nil) })
}

func TestOpenOptionsReloadsScopeFromDisk(t *testing.T) {
	app := newPanelApp(t)
	stale := newTestSession(t, welcomeConfig(func(c *config.Config) { c.KanbanAgent = "codex" }))
	stale.Config.KanbanAgent = "claude"
	useTestOptionsSession(t)
	app.Session = stale
	app.openOptions()
	finishOptionsLoad(t, app)
	testassert.NotEq(t, app.Session, stale, "open reused the in-memory session")
	testassert.Eq(t, app.Session.Config.KanbanAgent, "codex", "session agent")
	app.Options.close()
	loaded := mustLoadScope(t, true)
	loaded.KanbanAgent = "grok"
	testassert.NoErr(t, testassert.ErrOf(config.Save(loaded)))
	app.openOptions()
	finishOptionsLoad(t, app)
	testassert.Eq(t, app.Session.Config.KanbanAgent, "grok", "reopen agent")
}

func TestOpenOptionsReloadsOverlayNoticeAndLanguage(t *testing.T) {
	resetTestLocale(t, "en_US.UTF-8", false)
	dir := t.TempDir()
	t.Chdir(dir)
	app := openLoadedOptions(t, welcomeConfig(func(c *config.Config) { c.Language, c.KanbanAgent = "en", "codex" }))
	testassert.Eq(t, app.Options.overlayNotice, "", "notice without overlay")
	testassert.Eq(t, app.Session.Config.Language, "en", "scope language")
	app.Options.close()

	writeTempOverlay(t, dir, map[string]any{"language": "ja", "kanban_agent": "claude"})
	app.openOptions()
	finishOptionsLoad(t, app)
	testassert.False(t, app.Session.Config.KanbanAgent != "codex" || app.Session.Config.Language != "en", "overlay leaked into session: agent=%s lang=%s", app.Session.Config.KanbanAgent, app.Session.Config.Language)
	testassert.Contains(t, app.Options.overlayNotice, ".kander-config", "missing overlay notice")
	testassert.Eq(t, app.Options.overlayNotice, config.Text("tui.overlay_file", filepath.Join(dir, config.OverlayFilename)), "notice language")
	testassert.Eq(t, config.ResolveLanguage(), "ja", "bound language")
	app.Options.close()

	writeTempOverlay(t, dir, map[string]any{"language": "cn"})
	app.openOptions()
	finishOptionsLoad(t, app)
	testassert.Eq(t, config.ResolveLanguage(), "cn", "updated overlay language")
	testassert.Eq(t, app.Options.overlayNotice, config.Text("tui.overlay_file", filepath.Join(dir, config.OverlayFilename)), "notice did not follow overlay language")
	app.Options.close()
	testassert.NoErr(t, os.Remove(filepath.Join(dir, config.OverlayFilename)))
	app.openOptions()
	finishOptionsLoad(t, app)
	testassert.Eq(t, app.Options.overlayNotice, "", "notice after overlay delete")
	testassert.Eq(t, config.ResolveLanguage(), "en", "language after overlay delete")
}

func TestOpenOptionsDiscardsUnsavedEditsOnReopen(t *testing.T) {
	app := openLoadedOptions(t, welcomeConfig(func(c *config.Config) { c.KanbanAgent = "codex" }))
	app.Session.Config.KanbanAgent = "claude"
	app.Options.markDirty()
	app.Options.close()
	testassert.Eq(t, app.Session.Config.KanbanAgent, "claude", "precondition: closed session still holds the edit")
	app.openOptions()
	finishOptionsLoad(t, app)
	testassert.Eq(t, app.Session.Config.KanbanAgent, "codex", "reopen kept unsaved agent")
}

func TestOpenOptionsKeepsOverlayOutOfScopeSave(t *testing.T) {
	dir := t.TempDir()
	_, original := writeTempOverlay(t, dir, map[string]any{"kanban_agent": "claude", "language": "ja"})
	t.Chdir(dir)
	app := openLoadedOptions(t, welcomeConfig(func(c *config.Config) { c.KanbanAgent, c.Language = "codex", "en" }))
	testassert.False(t, app.Session.Config.KanbanAgent != "codex" || app.Session.Config.Language != "en", "editable session used overlay: agent=%s lang=%s", app.Session.Config.KanbanAgent, app.Session.Config.Language)
	testassert.NoErr(t, testassert.ErrOf(app.Session.Save()))
	testassert.Eq(t, testkit.ReadFile(t, filepath.Join(dir, config.OverlayFilename)), string(original), "overlay bytes changed")
	scopeCfg := mustLoadScope(t, true)
	testassert.False(t, scopeCfg.KanbanAgent == "claude" || scopeCfg.Language == "ja", "save wrote overlay keys into scope: agent=%s lang=%s", scopeCfg.KanbanAgent, scopeCfg.Language)
}

func TestOpenOptionsLoadErrorsClearSession(t *testing.T) {
	for _, tc := range []struct {
		name    string
		corrupt func(*testing.T, string)
	}{
		{"scope", func(t *testing.T, _ string) { testkit.WriteConfig(t, os.Getenv(config.EnvConfig), "{") }},
		{"overlay", func(t *testing.T, dir string) {
			testkit.WriteConfig(t, filepath.Join(dir, config.OverlayFilename), "{")
		}},
		{"invalid-overlay-language", func(t *testing.T, dir string) { writeTempOverlay(t, dir, map[string]any{"language": "invalid"}) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			t.Chdir(dir)
			app := newPanelApp(t)
			app.Session = newTestSession(t)
			useTestOptionsSession(t)
			tc.corrupt(t, dir)
			app.openOptions()
			runOptionsLoad(t, app)
			testassert.NotEq(t, app.Options.loadErr, "", "expected loadErr")
			testassert.False(t, app.Session != nil || app.Options.session != nil, "failed load kept the old session")
		})
	}
}

func TestOpenOptionsAtDoesNotReloadWhileOpen(t *testing.T) {
	app := newPanelApp(t)
	_ = newTestSession(t)
	useTestOptionsSession(t)
	app.openOptions()
	testassert.NotNil(t, app.pendingWork, "first open should load")
	app.pendingWork = nil
	app.openOptions()
	testassert.Nil(t, app.pendingWork, "open while the panel exists must not reload")
}

func TestOpenOptionsIgnoresStaleReload(t *testing.T) {
	app := newPanelApp(t)
	_ = newTestSession(t, welcomeConfig(func(c *config.Config) { c.KanbanAgent = "codex" }))
	useTestOptionsSession(t)
	app.openOptions()
	staleLoad := app.pendingWork
	testassert.NotNil(t, staleLoad, "first load")
	app.pendingWork = nil
	staleResult := staleLoad()
	app.Options.close()
	loaded := mustLoadScope(t, true)
	loaded.KanbanAgent = "grok"
	testassert.NoErr(t, testassert.ErrOf(config.Save(loaded)))
	app.openOptions()
	freshLoad := app.pendingWork
	testassert.NotNil(t, freshLoad, "second load")
	app.pendingWork = nil
	if cmd := app.applyWork(freshLoad()); cmd != nil {
		pumpPanel(app.Options, cmd)
	}
	freshSession := app.Session
	testassert.False(t, freshSession == nil || freshSession.Config.KanbanAgent != "grok", "fresh agent=%v", app.Session)
	app.applyWork(staleResult)
	testassert.False(t, app.Session != freshSession || app.Session.Config.KanbanAgent != "grok", "stale result overwrote session agent=%s", app.Session.Config.KanbanAgent)
}

func TestOpenOptionsFormUsesScopeTUINotApp(t *testing.T) {
	app := newPanelApp(t)
	_ = newTestSession(t, welcomeConfig(func(c *config.Config) {
		c.TUI.Theme, c.TUI.Columns, c.TUI.Compact = "light", 3, true
	}))
	useTestOptionsSession(t)
	app.Theme, app.Columns = "dark", 7
	app.openOptions()
	finishOptionsLoad(t, app)
	pumpPanel(app.Options, app.Options.dispatch(sectionInterface))
	testassert.False(t, app.Options.bind == nil || app.Options.bind.theme != "light" || app.Options.bind.columns != 3 || !app.Options.bind.compact, "form theme=%v columns=%v compact=%v", app.Options.bind.theme, app.Options.bind.columns, app.Options.bind.compact)
	testassert.False(t, app.Theme != "dark" || app.Columns != 7, "board theme=%s columns=%d", app.Theme, app.Columns)
}

func TestOpenOptionsFormIgnoresOverlayTUI(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	writeTempOverlay(t, dir, map[string]any{"tui": map[string]any{"theme": "dark", "columns": 2}})
	app := openLoadedOptions(t, welcomeConfig(func(c *config.Config) { c.TUI.Theme, c.TUI.Columns = "light", 4 }))
	pumpPanel(app.Options, app.Options.dispatch(sectionInterface))
	testassert.False(t, app.Options.bind == nil || app.Options.bind.theme != "light" || app.Options.bind.columns != 4, "overlay leaked into form: theme=%s columns=%d", app.Options.bind.theme, app.Options.bind.columns)
}

func TestOpenOptionsBindsExplicitLanguageNotSchemaDefault(t *testing.T) {
	resetTestLocale(t, "ja_JP.UTF-8", true)
	app := newPanelApp(t)
	_ = newTestSession(t, welcomeConfig())
	editJSONFile(t, os.Getenv(config.EnvConfig), func(obj map[string]any) { delete(obj, "language") })
	useTestOptionsSession(t)
	app.openOptions()
	finishOptionsLoad(t, app)
	testassert.Eq(t, config.ResolveLanguage(), "ja", "missing language should fall back to ja locale")
}

func TestOpenOptionsBindsCapturedOverlayLanguage(t *testing.T) {
	resetTestLocale(t, "en_US.UTF-8", false)
	dir := t.TempDir()
	t.Chdir(dir)
	writeTempOverlay(t, dir, map[string]any{"language": "ja"})
	app := newPanelApp(t)
	_ = newTestSession(t, englishConfig())
	useTestOptionsSession(t)
	app.openOptions()
	load := app.pendingWork
	testassert.NotNil(t, load, "load")
	app.pendingWork = nil
	result := load()
	testkit.WriteConfig(t, filepath.Join(dir, config.OverlayFilename), "{")
	if cmd := app.applyWork(result); cmd != nil {
		pumpPanel(app.Options, cmd)
	}
	testassert.Eq(t, app.Options.loadErr, "", "captured load failed")
	testassert.Eq(t, config.ResolveLanguage(), "ja", "want captured overlay ja")
}

func TestOpenOptionsBindsCapturedScopeLanguage(t *testing.T) {
	resetTestLocale(t, "en_US.UTF-8", false)
	app := newPanelApp(t)
	_ = newTestSession(t, welcomeConfig(func(c *config.Config) { c.Language = "ja" }))
	original := newOptionsSession
	newOptionsSession = func(existing *config.Config, valid bool) (*menu.Session, error) {
		testkit.WriteConfig(t, os.Getenv(config.EnvConfig), "{")
		return menu.NewSessionForTest(existing)
	}
	t.Cleanup(func() { newOptionsSession = original })
	app.openOptions()
	finishOptionsLoad(t, app)
	testassert.Eq(t, config.ResolveLanguage(), "ja", "want captured scope ja")
}

func TestOpenOptionsIgnoresOverlayLanguageBeforeWelcome(t *testing.T) {
	resetTestLocale(t, "en_US.UTF-8", true)
	dir := t.TempDir()
	t.Chdir(dir)
	writeTempOverlay(t, dir, map[string]any{"language": "ja"})
	openLoadedOptions(t, welcomeConfig(func(c *config.Config) { c.WelcomeComplete = false }))
	testassert.Eq(t, config.ResolveLanguage(), "en", "unwelcome overlay language bound")
}

func TestOpenOptionsAcceptsLegacyRulesOverlay(t *testing.T) {
	app := newPanelApp(t)
	_ = newTestSession(t)
	useTestOptionsSession(t)
	editJSONFile(t, os.Getenv(config.EnvConfig), func(obj map[string]any) { delete(obj, "rules") })
	dir := t.TempDir()
	t.Chdir(dir)
	writeTempOverlay(t, dir, map[string]any{"rules": map[string]any{"git": false}})
	app.openOptions()
	finishOptionsLoad(t, app)
}

func TestOpenOptionsRefreshesThemeLabelsAfterLanguageReload(t *testing.T) {
	resetTestLocale(t, "en_US.UTF-8", false)
	dir := t.TempDir()
	t.Chdir(dir)
	app := openLoadedOptions(t, englishConfig())
	testassert.Eq(t, app.Context.themeLabel("auto"), "auto", "english theme label")
	app.Options.close()
	writeTempOverlay(t, dir, map[string]any{"language": "ja"})
	app.openOptions()
	finishOptionsLoad(t, app)
	testassert.Eq(t, app.Context.themeLabel("auto"), "自動", "reloaded theme label")
	pumpPanel(app.Options, app.Options.dispatch(sectionInterface))
	testassert.NotNil(t, app.Options.bind, "interface bind")
	testassert.Eq(t, app.Context.themeLabel("light"), "ライト", "interface theme label")
}

func TestOpenOptionsPersistsSingleWhenAppAlreadyMatches(t *testing.T) {
	app := newPanelApp(t)
	_ = newTestSession(t, welcomeConfig(func(c *config.Config) { c.TUI.Single = true }))
	useTestOptionsSession(t)
	app.Model.Single = false
	app.openOptions()
	finishOptionsLoad(t, app)
	pumpPanel(app.Options, app.Options.dispatch(sectionInterface))
	testassert.False(t, app.Options.bind == nil || !app.Options.bind.single, "form should show scope single=true")
	app.Options.bind.single = false
	app.Options.bind.applyInterface(app.Options)
	testassert.Eq(t, app.Options.rebuildFocus, interfaceFocusKey("single"), "rebuildFocus")
	testassert.False(t, loadPrefs().Single, "scope TUI single should be persisted as false")
}

// The panel opens on Project only when the overlay customizes the project; a
// file that holds just the server binding keeps Global.
func TestOpenOptionsInitialTabFollowsOverlayContent(t *testing.T) {
	cases := []struct {
		name    string
		overlay map[string]any
		want    string
	}{
		{"binding only", map[string]any{
			"server":  map[string]any{"url": "http://127.0.0.1:7878"},
			"project": map[string]any{"name": "x"},
		}, config.TargetScope},
		{"binding and kanban_agents", map[string]any{
			"project":       map[string]any{"name": "x"},
			"kanban_agents": map[string]any{"large": "codex"},
		}, config.TargetOverlay},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			t.Chdir(dir)
			initial := config.DefaultConfig()
			initial.WelcomeComplete = true
			app := newPanelApp(t)
			_ = newTestSession(t, initial)
			raw := tc.overlay
			writeTempOverlay(t, dir, raw)
			original := newOptionsSession
			newOptionsSession = func(existing *config.Config, _ bool) (*menu.Session, error) {
				session, err := menu.NewSessionForTest(existing)
				if err != nil {
					return nil, err
				}
				loc := config.OverlayLocation{ProjectRoot: dir, Path: filepath.Join(dir, config.OverlayFilename), Exists: true}
				return session, session.AttachOverlay(loc, raw)
			}
			t.Cleanup(func() { newOptionsSession = original; config.BindConfigLanguage(nil) })
			app.openOptions()
			finishOptionsLoad(t, app)
			testassert.Eq(t, app.Session.Target, tc.want, "initial tab=%s want %s", app.Session.Target, tc.want)
		})
	}
}

// useInterfaceLanguage pins the language inputs so only the bound config language decides the copy.
func useInterfaceLanguage(t *testing.T, bound string) {
	t.Helper()
	resetTestLocale(t, "en_US.UTF-8", false)
	config.BindConfigLanguage(&config.Config{Language: bound})
}

func englishConfig() *config.Config {
	return welcomeConfig(func(c *config.Config) { c.Language = "en" })
}

// openLanguageField opens the interface page with focus on the language selector and moves it one step right.
func openLanguageField(t *testing.T, panel *optionsPanel) {
	t.Helper()
	pumpPanel(panel, panel.dispatch(sectionInterface))
	testassert.Eq(t, panel.bind.fieldIndex[interfaceFocusKey("language")], 0, "setup: language is not the first interface field")
	driveKeys(panel, "right")
}

func panelText(panel *optionsPanel) string {
	_, view := panel.view()
	return ansi.Strip(view)
}

func assertLanguageCopy(t *testing.T, app *App, language string) {
	t.Helper()
	testassert.Eq(t, config.ResolveLanguage(), language, "resolved language")
	testassert.Eq(t, app.Context.Title, i18n.Text(language, "tui.task_board"), "page context title")
}

func TestLanguageChangeRedrawsFormAndPersistsOnSubmit(t *testing.T) {
	useInterfaceLanguage(t, "en")
	app, panel := openPanel(t, englishConfig())
	attachTempOverlay(t, panel.session)
	openLanguageField(t, panel)
	testassert.Eq(t, panel.session.Config.Language, "ja", "session language")
	assertLanguageCopy(t, app, "ja")
	testassert.Contains(t, ansi.Strip(panel.form.View()), i18n.Text("ja", "menu.default_language"), "current form kept the old language")
	testassert.Eq(t, panel.form.GetFocusedField(), focusableFieldAt(panel.bind, panel.bind.fieldIndex[interfaceFocusKey("language")]), "focus left the language selector after the redraw")

	driveKeys(panel, "enter")
	plain := panelText(panel)
	for _, id := range []string{"tui.interface", "tui.tab_global", "tui.tab_project"} {
		testassert.Contains(t, plain, i18n.Text("ja", id), "root menu or tabs missing %s in the new language", id)
	}
	testassert.Eq(t, mustLoadScope(t, true).Language, "ja", "disk language")

	pumpPanel(panel, panel.dispatch(sectionInterface))
	driveKeys(panel, "esc")
	testassert.Eq(t, panel.session.Config.Language, "ja", "esc after submit restored language")
	assertLanguageCopy(t, app, "ja")
}

func TestLanguageChangeRefreshesAgentChoiceCopy(t *testing.T) {
	useInterfaceLanguage(t, "en")
	t.Chdir(t.TempDir())
	// An empty PATH makes every probed agent "not currently installed" without running any CLI.
	t.Setenv("PATH", t.TempDir())
	for _, name := range config.ExecutionAgents {
		t.Setenv(strings.ToUpper(name)+"_REVIEW_BIN", "")
	}
	_ = newTestSession(t, englishConfig())
	app := newPanelApp(t)
	app.openOptions()
	finishOptionsLoad(t, app)
	panel := app.Options
	agentLabel := func() string {
		current := panel.session.Config.KanbanAgents["hard"]
		for _, choice := range panel.session.ExecutionChoicesFor(current) {
			if choice.Value == current {
				return choice.Label
			}
		}
		t.Fatalf("no execution choice for %q", current)
		return ""
	}
	testassert.True(t, strings.HasSuffix(agentLabel(), i18n.Text("en", "menu.not_currently_installed")), "setup: agent label=%q", agentLabel())
	openLanguageField(t, panel)
	testassert.True(t, strings.HasSuffix(agentLabel(), i18n.Text("ja", "menu.not_currently_installed")), "agent label kept the old language: %q", agentLabel())
}

func TestLanguageChangeTranslatesAgentLanguageValue(t *testing.T) {
	useInterfaceLanguage(t, "en")
	stored := englishConfig()
	stored.AgentLanguage = "zh-CN"
	_, panel := openPanel(t, stored)
	pumpPanel(panel, panel.dispatch(sectionInterface))
	testassert.Contains(t, ansi.Strip(panel.form.View()), "Simplified Chinese", "setup: agent language value is not in English")

	openLanguageField(t, panel)
	form := ansi.Strip(panel.form.View())
	testassert.False(t, !strings.Contains(form, "簡体字中国語") || strings.Contains(form, "Simplified Chinese"), "agent language value kept the old interface language:\n%s", form)
	testassert.False(t, panel.bind.agentLanguage != "zh-CN" || panel.session.Config.AgentLanguage != "zh-CN", "stored agent language changed: bind=%q session=%q", panel.bind.agentLanguage, panel.session.Config.AgentLanguage)
}

func TestLanguageEscapeRestoresGlobalLanguage(t *testing.T) {
	useInterfaceLanguage(t, "en")
	app, panel := openPanel(t, englishConfig())
	openLanguageField(t, panel)
	assertLanguageCopy(t, app, "ja")

	driveKeys(panel, "esc")
	testassert.Eq(t, panel.current, "", "esc should return to the root menu")
	testassert.Eq(t, panel.session.Config.Language, "en", "session language")
	assertLanguageCopy(t, app, "en")
	testassert.Contains(t, panelText(panel), i18n.Text("en", "tui.interface"), "root menu not redrawn in the restored language")
	testassert.Eq(t, mustLoadScope(t, true).Language, "en", "cancel changed disk language")
}

func TestProjectLanguageCancelAndSubmit(t *testing.T) {
	t.Run("cancel keeps a missing overlay key missing", func(t *testing.T) {
		useInterfaceLanguage(t, "en")
		app, panel := openPanel(t, englishConfig())
		attachTempOverlay(t, panel.session)
		pumpPanel(panel, panel.switchTab(config.TargetOverlay))
		openLanguageField(t, panel)
		testassert.True(t, panel.session.FieldOverridden("language"), "setup: language edit did not create the overlay key")
		driveKeys(panel, "esc")
		testassert.False(t, panel.session.FieldOverridden("language"), "cancel left a language key in the overlay")
		testassert.Eq(t, panel.session.Config.Language, "en", "project language")
		assertLanguageCopy(t, app, "en")
	})

	t.Run("cancel restores an existing overlay value", func(t *testing.T) {
		useInterfaceLanguage(t, "cn")
		app, panel := openPanel(t, englishConfig())
		dir := t.TempDir()
		loc := config.OverlayLocation{ProjectRoot: dir, Path: filepath.Join(dir, config.OverlayFilename)}
		testassert.NoErr(t, panel.session.AttachOverlay(loc, map[string]any{"language": "cn"}))
		pumpPanel(panel, panel.switchTab(config.TargetOverlay))
		openLanguageField(t, panel)
		testassert.NotEq(t, panel.session.Config.Language, "cn", "setup: language did not change")
		driveKeys(panel, "esc")
		testassert.True(t, panel.session.FieldOverridden("language"), "overlay language overridden")
		testassert.Eq(t, panel.session.Config.Language, "cn", "overlay language")
		assertLanguageCopy(t, app, "cn")
	})

	t.Run("submit writes only the overlay", func(t *testing.T) {
		useInterfaceLanguage(t, "en")
		_, panel := openPanel(t, englishConfig())
		_, path := attachTempOverlay(t, panel.session)
		pumpPanel(panel, panel.switchTab(config.TargetOverlay))
		openLanguageField(t, panel)
		driveKeys(panel, "enter")
		testassert.Eq(t, mustReadOverlay(t, path)["language"], "ja", "overlay language")
		testassert.Eq(t, mustLoadScope(t, true).Language, "en", "project submit wrote scope language")
	})
}

func TestCloseDiscardRestoresLanguage(t *testing.T) {
	useInterfaceLanguage(t, "en")
	app, panel := openPanel(t, englishConfig())
	openLanguageField(t, panel)
	pumpPanel(panel, panel.requestClose())
	testassert.True(t, panel.confirming, "setup: unsaved language did not ask before closing")
	panel.closeChoice = closeDiscard
	pumpPanel(panel, panel.finishCloseConfirm())
	testassert.Nil(t, app.Options, "discard should close the panel")
	testassert.Eq(t, panel.session.Config.Language, "en", "session language")
	assertLanguageCopy(t, app, "en")
}

func TestLanguageCancelIgnoresBindingFromPartialSave(t *testing.T) {
	t.Run("project submit leaves the unsaved global language cancellable", func(t *testing.T) {
		useInterfaceLanguage(t, "en")
		app, panel := openPanel(t, englishConfig())
		attachTempOverlay(t, panel.session)
		openLanguageField(t, panel)
		pumpPanel(panel, panel.switchTab(config.TargetOverlay))
		driveKeys(panel, "enter")
		testassert.False(t, !panel.session.ScopeDirty || panel.session.OverlayDirty, "setup: scope dirty=%v overlay dirty=%v", panel.session.ScopeDirty, panel.session.OverlayDirty)
		pumpPanel(panel, panel.requestClose())
		panel.closeChoice = closeDiscard
		pumpPanel(panel, panel.finishCloseConfirm())
		testassert.Nil(t, app.Options, "discard should close the panel")
		assertLanguageCopy(t, app, "en")
		testassert.Eq(t, mustLoadScope(t, true).Language, "en", "disk language")
	})

	t.Run("failed submit keeps the load baseline", func(t *testing.T) {
		useInterfaceLanguage(t, "en")
		app, panel := openPanel(t, englishConfig())
		openLanguageField(t, panel)
		path, err := config.ConfigPath()
		testassert.NoErr(t, err)
		testkit.WriteConfig(t, path, "{")
		driveKeys(panel, "enter")
		testassert.False(t, panel.report == nil || panel.current != sectionInterface, "setup: submit did not fail on the interface page")
		driveKeys(panel, "esc", "esc")
		testassert.Eq(t, panel.current, "", "esc should return to the root menu")
		testassert.Eq(t, panel.session.Config.Language, "en", "session language")
		assertLanguageCopy(t, app, "en")
	})
}

func TestLanguageCancelAfterSubmitRestoresSubmittedBinding(t *testing.T) {
	useInterfaceLanguage(t, "cn")
	app, panel := openPanel(t, englishConfig())
	dir := t.TempDir()
	loc := config.OverlayLocation{ProjectRoot: dir, Path: filepath.Join(dir, config.OverlayFilename)}
	testassert.NoErr(t, panel.session.AttachOverlay(loc, map[string]any{"language": "cn"}))
	openLanguageField(t, panel)
	driveKeys(panel, "enter")
	assertLanguageCopy(t, app, "ja")

	pumpPanel(panel, panel.dispatch(sectionInterface))
	driveKeys(panel, "left")
	testassert.NotEq(t, panel.session.Config.Language, "ja", "setup: second edit did not change the language")
	driveKeys(panel, "esc")
	testassert.Eq(t, panel.session.Config.Language, "ja", "session language")
	assertLanguageCopy(t, app, "ja")
}
