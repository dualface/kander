package tui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/i18n"
	"github.com/dualface/kander/v2/internal/menu"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestOpenOptionsReloadsScopeFromDisk(t *testing.T) {
	app := newPanelApp(t)
	initial := config.DefaultConfig()
	initial.WelcomeComplete = true
	initial.KanbanAgent = "codex"
	stale := newTestSession(t, initial)
	stale.Config.KanbanAgent = "claude"
	useTestOptionsSession(t)
	app.Session = stale
	app.openOptions()
	finishOptionsLoad(t, app)
	testassert.NotEq(t, app.Session, stale, "open reused the in-memory session")
	testassert.Eq(t, app.Session.Config.KanbanAgent, "codex", "session agent=%s", app.Session.Config.KanbanAgent)
	app.Options.close()
	loaded, err := config.LoadScope(true)
	testassert.NoErr(t, err)
	loaded.KanbanAgent = "grok"
	testassert.NoErr(t, testassert.ErrOf(config.Save(loaded)))
	app.openOptions()
	finishOptionsLoad(t, app)
	testassert.Eq(t, app.Session.Config.KanbanAgent, "grok", "reopen agent=%s", app.Session.Config.KanbanAgent)
}

func TestOpenOptionsReloadsOverlayNoticeAndLanguage(t *testing.T) {
	config.ApplyLanguageArgument(nil)
	t.Setenv(config.EnvLangCLI, "")
	t.Setenv(config.EnvLang, "en_US.UTF-8")
	t.Cleanup(func() { config.BindConfigLanguage(nil) })
	dir := t.TempDir()
	t.Chdir(dir)
	initial := config.DefaultConfig()
	initial.WelcomeComplete = true
	initial.Language = "en"
	initial.KanbanAgent = "codex"
	app := newPanelApp(t)
	_ = newTestSession(t, initial)
	useTestOptionsSession(t)
	app.openOptions()
	finishOptionsLoad(t, app)
	testassert.Eq(t, app.Options.overlayNotice, "", "notice without overlay: %q", app.Options.overlayNotice)
	testassert.Eq(t, app.Session.Config.Language, "en", "scope language=%s", app.Session.Config.Language)
	app.Options.close()

	writeTempOverlay(t, dir, map[string]any{"language": "ja", "kanban_agent": "claude"})
	app.openOptions()
	finishOptionsLoad(t, app)
	testassert.False(t, app.Session.Config.KanbanAgent != "codex" || app.Session.Config.Language != "en", "overlay leaked into session: agent=%s lang=%s", app.Session.Config.KanbanAgent, app.Session.Config.Language)
	testassert.Contains(t, app.Options.overlayNotice, ".kander-config", "missing overlay notice: %q", app.Options.overlayNotice)
	testassert.Eq(t, app.Options.overlayNotice, config.Text("tui.overlay_file", filepath.Join(dir, config.OverlayFilename)), "notice language=%q", app.Options.overlayNotice)
	if config.ResolveLanguage() != "ja" {
		t.Fatalf("bound language=%s", config.ResolveLanguage())
	}
	app.Options.close()

	writeTempOverlay(t, dir, map[string]any{"language": "cn"})
	app.openOptions()
	finishOptionsLoad(t, app)
	if config.ResolveLanguage() != "cn" {
		t.Fatalf("updated overlay language=%s", config.ResolveLanguage())
	}
	testassert.Eq(t, app.Options.overlayNotice, config.Text("tui.overlay_file", filepath.Join(dir, config.OverlayFilename)), "notice did not follow overlay language: %q", app.Options.overlayNotice)
	app.Options.close()
	testassert.NoErr(t, os.Remove(filepath.Join(dir, config.OverlayFilename)))
	app.openOptions()
	finishOptionsLoad(t, app)
	testassert.Eq(t, app.Options.overlayNotice, "", "notice after overlay delete: %q", app.Options.overlayNotice)
	if config.ResolveLanguage() != "en" {
		t.Fatalf("language after overlay delete=%s", config.ResolveLanguage())
	}
}

func TestOpenOptionsDiscardsUnsavedEditsOnReopen(t *testing.T) {
	app := newPanelApp(t)
	initial := config.DefaultConfig()
	initial.WelcomeComplete = true
	initial.KanbanAgent = "codex"
	_ = newTestSession(t, initial)
	useTestOptionsSession(t)
	app.openOptions()
	finishOptionsLoad(t, app)
	app.Session.Config.KanbanAgent = "claude"
	app.Options.markDirty()
	app.Options.close()
	testassert.Eq(t, app.Session.Config.KanbanAgent, "claude", "precondition: closed session still holds the edit")
	app.openOptions()
	finishOptionsLoad(t, app)
	testassert.Eq(t, app.Session.Config.KanbanAgent, "codex", "reopen kept unsaved agent=%s", app.Session.Config.KanbanAgent)
}

func TestOpenOptionsKeepsOverlayOutOfScopeSave(t *testing.T) {
	dir := t.TempDir()
	_, original := writeTempOverlay(t, dir, map[string]any{
		"kanban_agent": "claude",
		"language":     "ja",
	})
	t.Chdir(dir)
	initial := config.DefaultConfig()
	initial.WelcomeComplete = true
	initial.KanbanAgent = "codex"
	initial.Language = "en"
	app := newPanelApp(t)
	_ = newTestSession(t, initial)
	useTestOptionsSession(t)
	app.openOptions()
	finishOptionsLoad(t, app)
	testassert.False(t, app.Session.Config.KanbanAgent != "codex" || app.Session.Config.Language != "en", "editable session used overlay: agent=%s lang=%s", app.Session.Config.KanbanAgent, app.Session.Config.Language)
	testassert.NoErr(t, testassert.ErrOf(app.Session.Save()))
	data, err := os.ReadFile(filepath.Join(dir, config.OverlayFilename))
	testassert.False(t, err != nil || string(data) != string(original), "overlay bytes changed: %s", data)
	scopeCfg, err := config.LoadScope(true)
	testassert.NoErr(t, err)
	testassert.False(t, scopeCfg.KanbanAgent == "claude" || scopeCfg.Language == "ja", "save wrote overlay keys into scope: agent=%s lang=%s", scopeCfg.KanbanAgent, scopeCfg.Language)
}

func TestOpenOptionsLoadErrorsClearSession(t *testing.T) {
	t.Run("scope", func(t *testing.T) {
		app := newPanelApp(t)
		stale := newTestSession(t)
		app.Session = stale
		useTestOptionsSession(t)
		testassert.NoErr(t, os.WriteFile(os.Getenv(config.EnvConfig), []byte("{"), 0o600))
		app.openOptions()
		runOptionsLoad(t, app)
		testassert.NotEq(t, app.Options.loadErr, "", "expected scope loadErr")
		testassert.False(t, app.Session != nil || app.Options.session != nil, "failed load kept the old session")
	})
	t.Run("overlay", func(t *testing.T) {
		dir := t.TempDir()
		t.Chdir(dir)
		app := newPanelApp(t)
		stale := newTestSession(t)
		app.Session = stale
		useTestOptionsSession(t)
		testassert.NoErr(t, os.WriteFile(filepath.Join(dir, config.OverlayFilename), []byte("{"), 0o600))
		app.openOptions()
		runOptionsLoad(t, app)
		testassert.NotEq(t, app.Options.loadErr, "", "expected overlay loadErr")
		testassert.False(t, app.Session != nil || app.Options.session != nil, "failed overlay load kept the old session")
	})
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
	initial := config.DefaultConfig()
	initial.WelcomeComplete = true
	initial.KanbanAgent = "codex"
	_ = newTestSession(t, initial)
	useTestOptionsSession(t)
	app.openOptions()
	staleLoad := app.pendingWork
	testassert.NotNil(t, staleLoad, "first load")
	app.pendingWork = nil
	staleResult := staleLoad()
	app.Options.close()
	loaded, err := config.LoadScope(true)
	testassert.NoErr(t, err)
	loaded.KanbanAgent = "grok"
	testassert.NoErr(t, testassert.ErrOf(config.Save(loaded)))
	app.openOptions()
	freshLoad := app.pendingWork
	testassert.NotNil(t, freshLoad, "second load")
	app.pendingWork = nil
	cmd := app.applyWork(freshLoad())
	if cmd != nil {
		pumpPanel(app.Options, cmd)
	}
	freshSession := app.Session
	testassert.False(t, freshSession == nil || freshSession.Config.KanbanAgent != "grok", "fresh agent=%v", app.Session)
	app.applyWork(staleResult)
	testassert.False(t, app.Session != freshSession || app.Session.Config.KanbanAgent != "grok", "stale result overwrote session agent=%s", app.Session.Config.KanbanAgent)
}

func TestOpenOptionsFormUsesScopeTUINotApp(t *testing.T) {
	app := newPanelApp(t)
	initial := config.DefaultConfig()
	initial.WelcomeComplete = true
	initial.TUI.Theme = "light"
	initial.TUI.Columns = 3
	initial.TUI.Compact = true
	_ = newTestSession(t, initial)
	useTestOptionsSession(t)
	app.Theme = "dark"
	app.Columns = 7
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
	initial := config.DefaultConfig()
	initial.WelcomeComplete = true
	initial.TUI.Theme = "light"
	initial.TUI.Columns = 4
	app := newPanelApp(t)
	_ = newTestSession(t, initial)
	useTestOptionsSession(t)
	app.openOptions()
	finishOptionsLoad(t, app)
	pumpPanel(app.Options, app.Options.dispatch(sectionInterface))
	testassert.False(t, app.Options.bind == nil || app.Options.bind.theme != "light" || app.Options.bind.columns != 4, "overlay leaked into form: theme=%s columns=%d", app.Options.bind.theme, app.Options.bind.columns)
}

func TestOpenOptionsBindsExplicitLanguageNotSchemaDefault(t *testing.T) {
	config.ApplyLanguageArgument(nil)
	t.Setenv(config.EnvLangCLI, "")
	t.Setenv(config.EnvLang, "ja_JP.UTF-8")
	t.Setenv("LC_ALL", "")
	t.Setenv("LC_MESSAGES", "")
	t.Setenv("LANG", "")
	t.Cleanup(func() { config.BindConfigLanguage(nil) })
	app := newPanelApp(t)
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	session := newTestSession(t, cfg)
	_ = session
	path := os.Getenv(config.EnvConfig)
	raw, err := os.ReadFile(path)
	testassert.NoErr(t, err)
	var obj map[string]any
	testassert.NoErr(t, json.Unmarshal(raw, &obj))
	delete(obj, "language")
	encoded, err := json.MarshalIndent(obj, "", "  ")
	testassert.NoErr(t, err)
	testassert.NoErr(t, os.WriteFile(path, append(encoded, '\n'), 0o600))
	useTestOptionsSession(t)
	app.openOptions()
	finishOptionsLoad(t, app)
	if config.ResolveLanguage() != "ja" {
		t.Fatalf("missing language bound %q, want ja locale fallback", config.ResolveLanguage())
	}
}

func TestOpenOptionsInvalidOverlayLanguageIsLoadError(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	writeTempOverlay(t, dir, map[string]any{"language": "invalid"})
	app := newPanelApp(t)
	stale := newTestSession(t)
	app.Session = stale
	useTestOptionsSession(t)
	app.openOptions()
	runOptionsLoad(t, app)
	testassert.NotEq(t, app.Options.loadErr, "", "invalid overlay language should set loadErr")
	testassert.False(t, app.Session != nil || app.Options.session != nil, "invalid overlay language kept the old session")
}

func TestOpenOptionsBindsCapturedOverlayLanguage(t *testing.T) {
	config.ApplyLanguageArgument(nil)
	t.Setenv(config.EnvLangCLI, "")
	t.Setenv(config.EnvLang, "en_US.UTF-8")
	t.Cleanup(func() { config.BindConfigLanguage(nil) })
	dir := t.TempDir()
	t.Chdir(dir)
	writeTempOverlay(t, dir, map[string]any{"language": "ja"})
	initial := config.DefaultConfig()
	initial.WelcomeComplete = true
	initial.Language = "en"
	app := newPanelApp(t)
	_ = newTestSession(t, initial)
	useTestOptionsSession(t)
	app.openOptions()
	load := app.pendingWork
	testassert.NotNil(t, load, "load")
	app.pendingWork = nil
	result := load()
	testassert.NoErr(t, os.WriteFile(filepath.Join(dir, config.OverlayFilename), []byte("{"), 0o600))
	cmd := app.applyWork(result)
	if cmd != nil {
		pumpPanel(app.Options, cmd)
	}
	testassert.Eq(t, app.Options.loadErr, "", "captured load failed: %s", app.Options.loadErr)
	if config.ResolveLanguage() != "ja" {
		t.Fatalf("language=%s, want captured overlay ja", config.ResolveLanguage())
	}
}

func TestOpenOptionsBindsCapturedScopeLanguage(t *testing.T) {
	config.ApplyLanguageArgument(nil)
	t.Setenv(config.EnvLangCLI, "")
	t.Setenv(config.EnvLang, "en_US.UTF-8")
	t.Cleanup(func() { config.BindConfigLanguage(nil) })
	initial := config.DefaultConfig()
	initial.WelcomeComplete = true
	initial.Language = "ja"
	app := newPanelApp(t)
	_ = newTestSession(t, initial)
	original := newOptionsSession
	newOptionsSession = func(existing *config.Config, valid bool) (*menu.Session, error) {
		testassert.NoErr(t, os.WriteFile(os.Getenv(config.EnvConfig), []byte("{"), 0o600))
		return menu.NewSessionForTest(existing)
	}
	t.Cleanup(func() { newOptionsSession = original })
	app.openOptions()
	finishOptionsLoad(t, app)
	if config.ResolveLanguage() != "ja" {
		t.Fatalf("language=%s, want captured scope ja", config.ResolveLanguage())
	}
}

func TestOpenOptionsIgnoresOverlayLanguageBeforeWelcome(t *testing.T) {
	config.ApplyLanguageArgument(nil)
	t.Setenv(config.EnvLangCLI, "")
	t.Setenv(config.EnvLang, "en_US.UTF-8")
	t.Setenv("LC_ALL", "")
	t.Setenv("LC_MESSAGES", "")
	t.Setenv("LANG", "")
	t.Cleanup(func() { config.BindConfigLanguage(nil) })
	dir := t.TempDir()
	t.Chdir(dir)
	writeTempOverlay(t, dir, map[string]any{"language": "ja"})
	initial := config.DefaultConfig()
	initial.WelcomeComplete = false
	app := newPanelApp(t)
	_ = newTestSession(t, initial)
	useTestOptionsSession(t)
	app.openOptions()
	finishOptionsLoad(t, app)
	if config.ResolveLanguage() != "en" {
		t.Fatalf("unwelcome overlay language bound %q", config.ResolveLanguage())
	}
}

func TestOpenOptionsAcceptsLegacyRulesOverlay(t *testing.T) {
	app := newPanelApp(t)
	_ = newTestSession(t)
	useTestOptionsSession(t)
	path := os.Getenv(config.EnvConfig)
	raw, err := os.ReadFile(path)
	testassert.NoErr(t, err)
	var obj map[string]any
	testassert.NoErr(t, json.Unmarshal(raw, &obj))
	delete(obj, "rules")
	encoded, err := json.MarshalIndent(obj, "", "  ")
	testassert.NoErr(t, err)
	testassert.NoErr(t, os.WriteFile(path, append(encoded, '\n'), 0o600))
	dir := t.TempDir()
	t.Chdir(dir)
	writeTempOverlay(t, dir, map[string]any{"rules": map[string]any{"git": false}})
	app.openOptions()
	finishOptionsLoad(t, app)
}

func TestOpenOptionsRefreshesThemeLabelsAfterLanguageReload(t *testing.T) {
	config.ApplyLanguageArgument(nil)
	t.Setenv(config.EnvLangCLI, "")
	t.Setenv(config.EnvLang, "en_US.UTF-8")
	t.Cleanup(func() { config.BindConfigLanguage(nil) })
	dir := t.TempDir()
	t.Chdir(dir)
	initial := config.DefaultConfig()
	initial.WelcomeComplete = true
	initial.Language = "en"
	app := newPanelApp(t)
	_ = newTestSession(t, initial)
	useTestOptionsSession(t)
	app.openOptions()
	finishOptionsLoad(t, app)
	if app.Context.themeLabel("auto") != "auto" {
		t.Fatalf("english theme label=%q", app.Context.themeLabel("auto"))
	}
	app.Options.close()
	writeTempOverlay(t, dir, map[string]any{"language": "ja"})
	app.openOptions()
	finishOptionsLoad(t, app)
	if app.Context.themeLabel("auto") != "自動" {
		t.Fatalf("reloaded theme label=%q", app.Context.themeLabel("auto"))
	}
	pumpPanel(app.Options, app.Options.dispatch(sectionInterface))
	if app.Options.bind == nil || app.Context.themeLabel("light") != "ライト" {
		t.Fatalf("interface theme label=%q", app.Context.themeLabel("light"))
	}
}

func TestOpenOptionsPersistsSingleWhenAppAlreadyMatches(t *testing.T) {
	app := newPanelApp(t)
	initial := config.DefaultConfig()
	initial.WelcomeComplete = true
	initial.TUI.Single = true
	_ = newTestSession(t, initial)
	useTestOptionsSession(t)
	app.Model.Single = false
	app.openOptions()
	finishOptionsLoad(t, app)
	pumpPanel(app.Options, app.Options.dispatch(sectionInterface))
	testassert.False(t, app.Options.bind == nil || !app.Options.bind.single, "form should show scope single=true")
	app.Options.bind.single = false
	app.Options.bind.applyInterface(app.Options)
	testassert.Eq(t, app.Options.rebuildFocus, interfaceFocusKey("single"), "rebuildFocus=%q", app.Options.rebuildFocus)
	prefs := loadPrefs()
	testassert.False(t, prefs.Single, "scope TUI single should be persisted as false")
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
	config.ApplyLanguageArgument(nil)
	t.Setenv(config.EnvLangCLI, "")
	t.Setenv(config.EnvLang, "en_US.UTF-8")
	config.BindConfigLanguage(&config.Config{Language: bound})
	t.Cleanup(func() { config.BindConfigLanguage(nil) })
}

func englishConfig() *config.Config {
	stored := config.DefaultConfig()
	stored.WelcomeComplete = true
	stored.Language = "en"
	return stored
}

// openLanguageField opens the interface page with focus on the language selector and moves it one step right.
func openLanguageField(t *testing.T, panel *optionsPanel) {
	t.Helper()
	pumpPanel(panel, panel.dispatch(sectionInterface))
	testassert.Eq(t, panel.bind.fieldIndex[interfaceFocusKey("language")], 0, "setup: language is not the first interface field")
	drivePanel(panel, keyMsg("right"))
}

func panelText(panel *optionsPanel) string {
	_, view := panel.view()
	return ansi.Strip(view)
}

func assertLanguageCopy(t *testing.T, app *App, language string) {
	t.Helper()
	testassert.Eq(t, config.ResolveLanguage(), language, "resolved language")
	if want := i18n.Text(language, "tui.task_board"); app.Context.Title != want {
		t.Fatalf("page context title=%q want %q", app.Context.Title, want)
	}
}

func TestLanguageChangeRedrawsFormAndPersistsOnSubmit(t *testing.T) {
	useInterfaceLanguage(t, "en")
	app, panel := openPanel(t, englishConfig())
	attachTempOverlay(t, panel.session)
	openLanguageField(t, panel)
	testassert.Eq(t, panel.session.Config.Language, "ja", "session language=%s", panel.session.Config.Language)
	assertLanguageCopy(t, app, "ja")
	if form := ansi.Strip(panel.form.View()); !strings.Contains(form, i18n.Text("ja", "menu.default_language")) {
		t.Fatalf("current form kept the old language:\n%s", form)
	}
	testassert.Eq(t, panel.form.GetFocusedField(), focusableFieldAt(panel.bind, panel.bind.fieldIndex[interfaceFocusKey("language")]), "focus left the language selector after the redraw")

	drivePanel(panel, keyMsg("enter"))
	plain := panelText(panel)
	for _, id := range []string{"tui.interface", "tui.tab_global", "tui.tab_project"} {
		testassert.Contains(t, plain, i18n.Text("ja", id), "root menu or tabs missing %s in the new language:\n%s", id, plain)
	}
	scope, err := config.LoadScope(true)
	testassert.NoErr(t, err)
	testassert.Eq(t, scope.Language, "ja", "disk language=%s want ja", scope.Language)

	pumpPanel(panel, panel.dispatch(sectionInterface))
	drivePanel(panel, keyMsg("esc"))
	testassert.Eq(t, panel.session.Config.Language, "ja", "esc after submit restored language %s", panel.session.Config.Language)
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
	if !strings.HasSuffix(agentLabel(), i18n.Text("en", "menu.not_currently_installed")) {
		t.Fatalf("setup: agent label=%q", agentLabel())
	}
	openLanguageField(t, panel)
	if !strings.HasSuffix(agentLabel(), i18n.Text("ja", "menu.not_currently_installed")) {
		t.Fatalf("agent label kept the old language: %q", agentLabel())
	}
}

func TestLanguageChangeTranslatesAgentLanguageValue(t *testing.T) {
	useInterfaceLanguage(t, "en")
	stored := englishConfig()
	stored.AgentLanguage = "zh-CN"
	_, panel := openPanel(t, stored)
	pumpPanel(panel, panel.dispatch(sectionInterface))
	if form := ansi.Strip(panel.form.View()); !strings.Contains(form, "Simplified Chinese") {
		t.Fatalf("setup: agent language value is not in English:\n%s", form)
	}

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

	drivePanel(panel, keyMsg("esc"))
	testassert.Eq(t, panel.current, "", "esc should return to the root menu, got %q", panel.current)
	testassert.Eq(t, panel.session.Config.Language, "en", "session language=%s want en", panel.session.Config.Language)
	assertLanguageCopy(t, app, "en")
	if plain := panelText(panel); !strings.Contains(plain, i18n.Text("en", "tui.interface")) {
		t.Fatalf("root menu not redrawn in the restored language:\n%s", plain)
	}
	scope, err := config.LoadScope(true)
	testassert.NoErr(t, err)
	testassert.Eq(t, scope.Language, "en", "cancel changed disk language to %s", scope.Language)
}

func TestProjectLanguageCancelAndSubmit(t *testing.T) {
	t.Run("cancel keeps a missing overlay key missing", func(t *testing.T) {
		useInterfaceLanguage(t, "en")
		app, panel := openPanel(t, englishConfig())
		attachTempOverlay(t, panel.session)
		pumpPanel(panel, panel.switchTab(config.TargetOverlay))
		openLanguageField(t, panel)
		testassert.True(t, panel.session.FieldOverridden("language"), "setup: language edit did not create the overlay key")
		drivePanel(panel, keyMsg("esc"))
		testassert.False(t, panel.session.FieldOverridden("language"), "cancel left a language key in the overlay")
		testassert.Eq(t, panel.session.Config.Language, "en", "project language=%s want inherited en", panel.session.Config.Language)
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
		drivePanel(panel, keyMsg("esc"))
		if !panel.session.FieldOverridden("language") || panel.session.Config.Language != "cn" {
			t.Fatalf("overlay language=%s overridden=%v want cn", panel.session.Config.Language, panel.session.FieldOverridden("language"))
		}
		assertLanguageCopy(t, app, "cn")
	})

	t.Run("submit writes only the overlay", func(t *testing.T) {
		useInterfaceLanguage(t, "en")
		_, panel := openPanel(t, englishConfig())
		_, path := attachTempOverlay(t, panel.session)
		pumpPanel(panel, panel.switchTab(config.TargetOverlay))
		openLanguageField(t, panel)
		drivePanel(panel, keyMsg("enter"))
		raw, err := config.ReadOverlayFile(path)
		testassert.NoErr(t, err)
		testassert.Eq(t, raw["language"], "ja", "overlay %#v", raw)
		scope, err := config.LoadScope(true)
		testassert.NoErr(t, err)
		testassert.Eq(t, scope.Language, "en", "project submit wrote scope language %s", scope.Language)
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
	testassert.Eq(t, panel.session.Config.Language, "en", "session language=%s want en", panel.session.Config.Language)
	assertLanguageCopy(t, app, "en")
}

func TestLanguageCancelIgnoresBindingFromPartialSave(t *testing.T) {
	t.Run("project submit leaves the unsaved global language cancellable", func(t *testing.T) {
		useInterfaceLanguage(t, "en")
		app, panel := openPanel(t, englishConfig())
		attachTempOverlay(t, panel.session)
		openLanguageField(t, panel)
		pumpPanel(panel, panel.switchTab(config.TargetOverlay))
		drivePanel(panel, keyMsg("enter"))
		testassert.False(t, !panel.session.ScopeDirty || panel.session.OverlayDirty, "setup: scope dirty=%v overlay dirty=%v", panel.session.ScopeDirty, panel.session.OverlayDirty)
		pumpPanel(panel, panel.requestClose())
		panel.closeChoice = closeDiscard
		pumpPanel(panel, panel.finishCloseConfirm())
		testassert.Nil(t, app.Options, "discard should close the panel")
		assertLanguageCopy(t, app, "en")
		scope, err := config.LoadScope(true)
		testassert.NoErr(t, err)
		testassert.Eq(t, scope.Language, "en", "disk language=%s want en", scope.Language)
	})

	t.Run("failed submit keeps the load baseline", func(t *testing.T) {
		useInterfaceLanguage(t, "en")
		app, panel := openPanel(t, englishConfig())
		openLanguageField(t, panel)
		path, err := config.ConfigPath()
		testassert.NoErr(t, err)
		testassert.NoErr(t, os.WriteFile(path, []byte("{"), 0o600))
		drivePanel(panel, keyMsg("enter"))
		testassert.False(t, panel.report == nil || panel.current != sectionInterface, "setup: submit did not fail on the interface page")
		drivePanel(panel, keyMsg("esc"))
		drivePanel(panel, keyMsg("esc"))
		testassert.Eq(t, panel.current, "", "esc should return to the root menu, got %q", panel.current)
		testassert.Eq(t, panel.session.Config.Language, "en", "session language=%s want en", panel.session.Config.Language)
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
	drivePanel(panel, keyMsg("enter"))
	assertLanguageCopy(t, app, "ja")

	pumpPanel(panel, panel.dispatch(sectionInterface))
	drivePanel(panel, keyMsg("left"))
	testassert.NotEq(t, panel.session.Config.Language, "ja", "setup: second edit did not change the language")
	drivePanel(panel, keyMsg("esc"))
	testassert.Eq(t, panel.session.Config.Language, "ja", "session language=%s want submitted ja", panel.session.Config.Language)
	assertLanguageCopy(t, app, "ja")
}
