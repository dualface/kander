package menu

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
)

// preserveBoundLanguage restores the bound config language when t ends:
// Session.SetLanguage and the commands run in this process bind it for the whole
// process.
func preserveBoundLanguage(t *testing.T) {
	t.Helper()
	bound := config.BoundConfigLanguage()
	t.Cleanup(func() {
		if bound == "" {
			config.BindConfigLanguage(nil)
			return
		}
		config.BindConfigLanguage(&config.Config{Language: bound})
	})
}

func tempOverlaySession(t *testing.T) (*Session, string) {
	t.Helper()
	preserveBoundLanguage(t)
	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	cfg.Language = "en"
	cfg.TUI.Theme = "light"
	if _, err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	session, err := NewSessionForTest(cfg)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	loc := config.OverlayLocation{ProjectRoot: dir, Path: filepath.Join(dir, config.OverlayFilename)}
	if err := session.AttachOverlay(loc, nil); err != nil {
		t.Fatal(err)
	}
	return session, loc.Path
}

func TestTempOverlaySessionRestoresTheBoundLanguage(t *testing.T) {
	// Start from a known binding, whatever ran before this test.
	preserveBoundLanguage(t)
	config.BindConfigLanguage(&config.Config{Language: "en"})
	t.Run("switch", func(t *testing.T) {
		session, _ := tempOverlaySession(t)
		session.SetLanguage("ja")
	})
	if got := config.BoundConfigLanguage(); got != "en" {
		t.Fatalf("BoundConfigLanguage() = %q after the subtest, want en", got)
	}
}

// tempProjectTabSession is tempOverlaySession switched to the Project tab.
func tempProjectTabSession(t *testing.T) (*Session, string) {
	t.Helper()
	session, path := tempOverlaySession(t)
	if err := session.SetTarget(config.TargetOverlay); err != nil {
		t.Fatal(err)
	}
	return session, path
}

func TestNoteModelOverridePinsExecutionAgent(t *testing.T) {
	session, _ := tempOverlaySession(t)
	if err := session.SetTarget(config.TargetOverlay); err != nil {
		t.Fatal(err)
	}
	fields := session.ExecutionModelFieldsFor("large")
	if len(fields) == 0 {
		t.Fatal("expected model fields")
	}
	if session.FieldOverridden("kanban_agents", "large") {
		t.Fatal("agent already overridden")
	}
	agent := fields[0].Agent
	session.NoteModelOverride(fields[0], "project-model")
	if !session.FieldOverridden("models", "kanban", agent, fields[0].FieldName()) {
		t.Fatal("model override missing")
	}
	if !session.FieldOverridden("kanban_agents", "large") {
		t.Fatal("editing a model should pin the Agent into the project overlay")
	}
	if session.Config.KanbanAgents["large"] != agent {
		t.Fatalf("agent=%s want %s", session.Config.KanbanAgents["large"], agent)
	}
}

func TestSetExecutionAgentMaterializesScaleModels(t *testing.T) {
	session, _ := tempOverlaySession(t)
	if err := session.SetTarget(config.TargetOverlay); err != nil {
		t.Fatal(err)
	}
	current := session.Config.KanbanAgents["large"]
	next := "claude"
	if current == next {
		next = "codex"
	}
	session.SetExecutionAgent("large", next)
	if !session.FieldOverridden("kanban_agents", "large") {
		t.Fatal("agent was not written to the overlay")
	}
	fields := session.ExecutionModelFieldsFor("large")
	if len(fields) == 0 {
		t.Fatal("expected model fields")
	}
	for _, field := range fields {
		path := []string{"models", "kanban", field.Agent, field.FieldName()}
		if !session.FieldOverridden(path...) {
			t.Fatalf("expected materialized override for %v", path)
		}
		if got := field.Value(); got == "" && field.FieldName() != "large_model" && field.FieldName() != "small_model" {
			t.Fatalf("empty effort after materialize: %s", field.FieldName())
		}
	}
}

func TestRestoreExecutionAgentClearsScaleModels(t *testing.T) {
	session, _ := tempOverlaySession(t)
	if err := session.SetTarget(config.TargetOverlay); err != nil {
		t.Fatal(err)
	}
	current := session.Config.KanbanAgents["large"]
	next := "claude"
	if current == next {
		next = "codex"
	}
	session.SetExecutionAgent("large", next)
	fields := session.ExecutionModelFieldsFor("large")
	agent := fields[0].Agent
	session.NoteModelOverride(fields[0], "project-model")
	if err := session.RestoreInherit("kanban_agents", "large"); err != nil {
		t.Fatal(err)
	}
	if session.FieldOverridden("kanban_agents", "large") {
		t.Fatal("agent override remained")
	}
	for _, field := range fields {
		path := []string{"models", "kanban", agent, field.FieldName()}
		if session.FieldOverridden(path...) {
			t.Fatalf("model override remained for %v", path)
		}
	}
	if session.Config.KanbanAgents["large"] != current {
		t.Fatalf("effective agent=%s want %s", session.Config.KanbanAgents["large"], current)
	}
}

func TestPreferProjectTabIfPresent(t *testing.T) {
	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	if _, err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	session, err := NewSessionForTest(cfg)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	loc := config.OverlayLocation{ProjectRoot: dir, Path: filepath.Join(dir, config.OverlayFilename)}
	if err := session.AttachOverlay(loc, nil); err != nil {
		t.Fatal(err)
	}
	if err := session.PreferProjectTabIfPresent(); err != nil {
		t.Fatal(err)
	}
	if session.Target != config.TargetScope {
		t.Fatalf("empty overlay opened %s", session.Target)
	}
	if err := session.AttachOverlay(loc, map[string]any{"language": "ja"}); err != nil {
		t.Fatal(err)
	}
	if session.Target != config.TargetScope {
		t.Fatalf("AttachOverlay should leave Global selected, got %s", session.Target)
	}
	if err := session.PreferProjectTabIfPresent(); err != nil {
		t.Fatal(err)
	}
	if session.Target != config.TargetOverlay {
		t.Fatalf("populated overlay opened %s", session.Target)
	}
	if session.Config.Language != "ja" {
		t.Fatalf("language=%s", session.Config.Language)
	}
}

func TestRestoreSectionClearsPageOverrides(t *testing.T) {
	session, _ := tempOverlaySession(t)
	if err := session.SetTarget(config.TargetOverlay); err != nil {
		t.Fatal(err)
	}
	session.SetLanguage("ja")
	session.SetTUIField("theme", "dark")
	session.SetLauncher("foreground")
	if !session.SectionHasOverrides("interface") || !session.SectionHasOverrides("execution") {
		t.Fatal("expected section overrides")
	}
	if err := session.RestoreSection("interface"); err != nil {
		t.Fatal(err)
	}
	if session.SectionHasOverrides("interface") || session.FieldOverridden("language") || session.FieldOverridden("tui") {
		t.Fatal("interface overrides remained")
	}
	if !session.FieldOverridden("launcher") {
		t.Fatal("execution override was cleared by interface restore")
	}
}

func TestRestoreWorkflowSectionClearsGitBranchMode(t *testing.T) {
	session, _ := tempOverlaySession(t)
	if err := session.SetTarget(config.TargetOverlay); err != nil {
		t.Fatal(err)
	}
	if err := session.SetGitBranchMode(config.GitBranchModeMainOnly); err != nil {
		t.Fatal(err)
	}
	if !session.SectionHasOverrides("workflow") {
		t.Fatal("a git.branch_mode override alone must offer the workflow page restore")
	}
	if err := session.SetIssueResultOnDone(config.IssueResultOff); err != nil {
		t.Fatal(err)
	}
	if err := session.RestoreSection("workflow"); err != nil {
		t.Fatal(err)
	}
	if session.SectionHasOverrides("workflow") || session.FieldOverridden("git") || session.FieldOverridden("issue") {
		t.Fatal("workflow page overrides remained after restore")
	}
	if session.Config.Git.BranchMode != config.GitBranchModeMainDevelop {
		t.Fatalf("restored branch mode = %q", session.Config.Git.BranchMode)
	}
}

func TestSessionOverlaySaveIsSparseAndIsolated(t *testing.T) {
	session, path := tempOverlaySession(t)
	if err := session.SetTarget(config.TargetOverlay); err != nil {
		t.Fatal(err)
	}
	session.SetLanguage("ja")
	session.SetTUIField("theme", "dark")
	saved, err := session.Save()
	if err != nil {
		t.Fatal(err)
	}
	if saved != path {
		t.Fatalf("saved %s", saved)
	}
	raw, err := config.ReadOverlayFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if raw["language"] != "ja" {
		t.Fatalf("overlay %#v", raw)
	}
	if _, ok := raw["kanban_agent"]; ok {
		t.Fatal("inherited key copied")
	}
	scopeCfg, err := config.LoadScope(true)
	if err != nil {
		t.Fatal(err)
	}
	if scopeCfg.Language == "ja" || scopeCfg.TUI.Theme == "dark" {
		t.Fatalf("scope leaked: %+v", scopeCfg)
	}
}

func TestSessionRestoreInheritDeletesOnlyThatKey(t *testing.T) {
	session, path := tempProjectTabSession(t)
	session.SetLanguage("ja")
	session.SetTUIField("theme", "dark")
	if _, err := session.Save(); err != nil {
		t.Fatal(err)
	}
	if err := session.RestoreInherit("language"); err != nil {
		t.Fatal(err)
	}
	if session.Config.Language != "en" {
		t.Fatalf("effective language=%s", session.Config.Language)
	}
	if !session.FieldOverridden("tui", "theme") {
		t.Fatal("theme override lost")
	}
	if _, err := session.Save(); err != nil {
		t.Fatal(err)
	}
	raw, err := config.ReadOverlayFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := raw["language"]; ok {
		t.Fatal("language key remained")
	}
	theme, ok := raw["tui"].(map[string]any)
	if !ok || theme["theme"] != "dark" {
		t.Fatalf("theme override missing: %#v", raw)
	}
}

func TestSessionSeedReviewDoesNotCreateOverlay(t *testing.T) {
	session, path := tempOverlaySession(t)
	if err := session.SetTarget(config.TargetOverlay); err != nil {
		t.Fatal(err)
	}
	_ = session.ReviewModelFieldsFor("PMQA", "large")
	if len(session.overlayRaw) != 0 {
		t.Fatalf("seed wrote overlay: %#v", session.overlayRaw)
	}
	if _, err := session.Save(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("browse/save created an overlay file")
	}
}

func TestSessionTabSwitchKeepsUnsavedEdits(t *testing.T) {
	session, _ := tempOverlaySession(t)
	session.SetLanguage("ja")
	if !session.ScopeDirty {
		t.Fatal("scope edit should be dirty")
	}
	if err := session.SetTarget(config.TargetOverlay); err != nil {
		t.Fatal(err)
	}
	session.SetLauncher("foreground")
	if err := session.SetTarget(config.TargetScope); err != nil {
		t.Fatal(err)
	}
	if session.Config.Language != "ja" {
		t.Fatalf("scope language lost: %s", session.Config.Language)
	}
	if err := session.SetTarget(config.TargetOverlay); err != nil {
		t.Fatal(err)
	}
	if session.Config.Launcher != "foreground" {
		t.Fatalf("overlay launcher lost: %s", session.Config.Launcher)
	}
	if !config.OverlayHas(session.overlayRaw, "launcher") {
		t.Fatal("overlay key missing after tab switch")
	}
	if config.OverlayHas(session.overlayRaw, "language") {
		t.Fatal("scope language copied into overlay")
	}
}

func TestSessionExplicitEqualOverrideIsKept(t *testing.T) {
	session, path := tempProjectTabSession(t)
	session.SetLanguage("en")
	if !session.FieldOverridden("language") {
		t.Fatal("equal value must still be an override")
	}
	if _, err := session.Save(); err != nil {
		t.Fatal(err)
	}
	raw, err := config.ReadOverlayFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if raw["language"] != "en" {
		t.Fatalf("explicit equal override dropped: %#v", raw)
	}
}

func TestProjectTabSaveDoesNotWriteScopeFile(t *testing.T) {
	session, overlay := tempProjectTabSession(t)
	scopePath := os.Getenv(config.EnvConfig)
	before, err := os.ReadFile(scopePath)
	if err != nil {
		t.Fatal(err)
	}
	session.SetLanguage("ja")
	if _, err := session.Save(); err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(scopePath)
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Fatalf("project-tab save rewrote scope:\n%s", after)
	}
	raw, err := config.ReadOverlayFile(overlay)
	if err != nil {
		t.Fatal(err)
	}
	if raw["language"] != "ja" {
		t.Fatalf("overlay %#v", raw)
	}
}

func TestSaveAllDirtyWritesBothTabs(t *testing.T) {
	session, overlay := tempOverlaySession(t)
	session.SetLanguage("ja")
	if err := session.SetTarget(config.TargetOverlay); err != nil {
		t.Fatal(err)
	}
	session.SetLauncher("foreground")
	if _, err := session.SaveAllDirty(); err != nil {
		t.Fatal(err)
	}
	if session.HasUnsaved() {
		t.Fatal("explicit save left a dirty tab")
	}
	scopeCfg, err := config.LoadScope(true)
	if err != nil {
		t.Fatal(err)
	}
	if scopeCfg.Language != "ja" {
		t.Fatalf("scope language=%s", scopeCfg.Language)
	}
	raw, err := config.ReadOverlayFile(overlay)
	if err != nil {
		t.Fatal(err)
	}
	if raw["launcher"] != "foreground" {
		t.Fatalf("overlay %#v", raw)
	}
	if raw["language"] != nil {
		t.Fatal("scope language copied into overlay")
	}
}

func TestGlobalAgentPathOverrideDoesNotTouchOverlay(t *testing.T) {
	session, _ := tempOverlaySession(t)
	if err := session.SetTarget(config.TargetOverlay); err != nil {
		t.Fatal(err)
	}
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	config.OverlaySet(session.overlayRaw, executable, "agents", "codex", "path")
	session.OverlayDirty = true
	if !session.FieldOverridden("agents", "codex", "path") {
		t.Fatal("overlay path missing")
	}
	if err := session.SetTarget(config.TargetScope); err != nil {
		t.Fatal(err)
	}
	session.NoteModelOverride(ModelField{Agent: "codex", field: "path"}, "")
	session.Config.Agents = nil
	if _, err := session.Save(); err != nil {
		t.Fatal(err)
	}
	if err := session.SetTarget(config.TargetOverlay); err != nil {
		t.Fatal(err)
	}
	if !session.FieldOverridden("agents", "codex", "path") {
		t.Fatal("scope save cleared the project overlay agents path")
	}
}

func TestSaveScopePreservesCustomAgents(t *testing.T) {
	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	cfg.Launcher = "herdr"
	cfg.Agents = map[string]config.AgentDefinition{
		"codex": {Path: exe, ProcessName: "node"},
	}
	if _, err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	loaded, err := config.LoadScope(true)
	if err != nil {
		t.Fatal(err)
	}
	session, err := NewSessionForTest(loaded)
	if err != nil {
		t.Fatal(err)
	}
	session.SetLauncher("tmux")
	session.Config.Agents = map[string]config.AgentDefinition{
		"codex": {Path: "should-not-persist"},
	}
	if _, err := session.Save(); err != nil {
		t.Fatal(err)
	}
	got, err := config.LoadScope(true)
	if err != nil {
		t.Fatal(err)
	}
	if got.Launcher != "tmux" {
		t.Fatalf("launcher=%s", got.Launcher)
	}
	if got.Agents["codex"].Path != exe || got.Agents["codex"].ProcessName != "node" {
		t.Fatalf("agents clobbered: %+v", got.Agents)
	}
}

func TestRestoreFlatReviewStageKeepsOtherScale(t *testing.T) {
	session, _ := tempOverlaySession(t)
	if err := session.SetTarget(config.TargetOverlay); err != nil {
		t.Fatal(err)
	}
	session.overlayRaw["review_stages"] = map[string]any{"PM": "skip"}
	if err := session.RestoreInherit("review_stages", "large", "PMQA"); err != nil {
		t.Fatal(err)
	}
	if session.FieldOverridden("review_stages", "large", "PMQA") {
		t.Fatalf("large PMQA still overridden: %#v", session.overlayRaw)
	}
	if !session.FieldOverridden("review_stages", "small", "PMQA") {
		t.Fatalf("small PMQA override lost: %#v", session.overlayRaw)
	}
	large, err := config.ReviewStageFor(session.Config, "large", "PMQA")
	if err != nil {
		t.Fatal(err)
	}
	small, err := config.ReviewStageFor(session.Config, "small", "PMQA")
	if err != nil {
		t.Fatal(err)
	}
	if large != "auto" || small != "skip" {
		t.Fatalf("large=%s small=%s", large, small)
	}
}

// A scope without tui needs a complete tui overlay: restoring one of its
// fields would leave a partial one, so the restore is refused and rolled back.
func TestRestoreInheritRollsBackAnInvalidResult(t *testing.T) {
	session, _ := tempOverlaySession(t)
	delete(session.scopeRaw, "tui")
	data, _ := json.Marshal(session.scopeRaw)
	if err := os.WriteFile(os.Getenv(config.EnvConfig), data, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := session.SetTarget(config.TargetOverlay); err != nil {
		t.Fatal(err)
	}
	doc, err := config.DocumentFromConfig(config.DefaultConfig())
	if err != nil {
		t.Fatal(err)
	}
	tui := doc["tui"].(map[string]any)
	tui["theme"] = "dark"
	session.overlayRaw["tui"] = tui
	if err := session.rebuildOverlayConfig(); err != nil {
		t.Fatal(err)
	}
	if err := session.RestoreInherit("tui", "theme"); err == nil {
		t.Fatal("restoring one field of a complete tui overlay over a scope without tui should fail")
	}
	if got, _ := config.OverlayGet(session.overlayRaw, "tui", "theme"); got != "dark" {
		t.Fatalf("failed restore changed the theme: %#v", session.overlayRaw["tui"])
	}
}

func TestSetTargetRollsBackWhenOverlayInvalid(t *testing.T) {
	session, _ := tempOverlaySession(t)
	session.overlayRaw["review_stages"] = map[string]any{"large": map[string]any{"PMQA": "always"}}
	if err := session.SetTarget(config.TargetOverlay); err == nil {
		t.Fatal("invalid overlay should keep the global tab")
	}
	if session.Target != config.TargetScope {
		t.Fatalf("target=%s", session.Target)
	}
}

func TestFlatReviewStagesSaveDoesNotConflict(t *testing.T) {
	session, path := tempOverlaySession(t)
	flat := map[string]any{"review_stages": map[string]any{"PM": "skip"}}
	if _, err := config.SaveOverlayIfUnchanged(path, flat, map[string]any{}); err != nil {
		t.Fatal(err)
	}
	if err := session.AttachOverlay(config.OverlayLocation{ProjectRoot: filepath.Dir(path), Path: path, Exists: true}, flat); err != nil {
		t.Fatal(err)
	}
	if err := session.SetTarget(config.TargetOverlay); err != nil {
		t.Fatal(err)
	}
	session.SetLauncher("foreground")
	if _, err := session.Save(); err != nil {
		t.Fatal(err)
	}
}

func TestSaveAllDirtySetsWelcomeComplete(t *testing.T) {
	session, _ := tempOverlaySession(t)
	session.scopeConfig.WelcomeComplete = false
	session.Config.WelcomeComplete = false
	session.SetLanguage("ja")
	if _, err := session.SaveAllDirty(); err != nil {
		t.Fatal(err)
	}
	scopeCfg, err := config.LoadScope(true)
	if err != nil {
		t.Fatal(err)
	}
	if !scopeCfg.WelcomeComplete {
		t.Fatal("scope save left welcome_complete false")
	}
}

func TestUnsavedGlobalLauncherUpdatesProjectInherit(t *testing.T) {
	session, _ := tempOverlaySession(t)
	session.SetLauncher("foreground")
	if err := session.SetTarget(config.TargetOverlay); err != nil {
		t.Fatal(err)
	}
	if session.Config.Launcher != "foreground" {
		t.Fatalf("project inherit launcher=%s", session.Config.Launcher)
	}
	if config.OverlayHas(session.overlayRaw, "launcher") {
		t.Fatal("unsaved global launcher copied into overlay")
	}
}

func TestReviewerSwitchOnOverlayBindsAgentDefaults(t *testing.T) {
	session, _ := tempOverlaySession(t)
	if err := session.SetTarget(config.TargetOverlay); err != nil {
		t.Fatal(err)
	}
	session.overlayRaw["models"] = map[string]any{"review_roles": map[string]any{"PM": map[string]any{
		"model": "old", "large_model": "old-large",
	}}}
	session.SetReviewer("large", "PMQA", "claude")
	if !session.FieldOverridden("models", "review_roles", "PMQA", "large_model") {
		t.Fatalf("switch did not replace large_model: %#v", session.overlayRaw)
	}
	reviewer := config.ReviewerFor(session.Config, "large", "PMQA")
	model, effort := config.ReviewModelFor(session.Config, reviewer, "PMQA", "large")
	defaults := session.Config.Models.Review[reviewer]
	if model != defaults["model"] || effort != defaults["effort"] || session.Config.Models.ReviewRoles["PMQA"]["large_agent"] != reviewer {
		t.Fatalf("switch kept old role values: %s/%s", model, effort)
	}
	if !session.FieldOverridden("models", "review_roles", "PMQA", "model") {
		t.Fatal("switch must not clear unrelated shared model override")
	}
}

func TestGlobalTUISyncUpdatesProjectInheritance(t *testing.T) {
	session, _ := tempOverlaySession(t)
	value := session.Config.TUI
	value.Theme = "dark"
	value.Compact = true
	session.SyncTUI(value, true)
	if err := session.SetTarget(config.TargetOverlay); err != nil {
		t.Fatal(err)
	}
	if session.Config.TUI.Theme != "dark" || !session.Config.TUI.Compact {
		t.Fatalf("project kept old global TUI: %+v", session.Config.TUI)
	}
	session.SetTUIField("theme", "light")
	if err := session.RestoreInherit("tui", "theme"); err != nil {
		t.Fatal(err)
	}
	if session.Config.TUI.Theme != "dark" {
		t.Fatal("restore kept old global theme")
	}
}

func TestSetTUICompactFieldCreatesSparseOverlay(t *testing.T) {
	session, _ := tempOverlaySession(t)
	if err := session.SetTarget(config.TargetOverlay); err != nil {
		t.Fatal(err)
	}
	if err := session.SetTUIField("compact", true); err != nil {
		t.Fatal(err)
	}
	if !session.Config.TUI.Compact || !session.FieldOverridden("tui", "compact") {
		t.Fatalf("compact override not applied: %+v", session.Config.TUI)
	}
	if session.FieldOverridden("tui", "columns") {
		t.Fatal("compact edit copied unrelated TUI fields")
	}
}

func TestSetTUIAutoVariantFieldCreatesSparseOverlay(t *testing.T) {
	session, _ := tempOverlaySession(t)
	if err := session.SetTarget(config.TargetOverlay); err != nil {
		t.Fatal(err)
	}
	if err := session.SetTUIField("theme_dark", "tide"); err != nil {
		t.Fatal(err)
	}
	if session.Config.TUI.ThemeDark != "tide" || !session.FieldOverridden("tui", "theme_dark") {
		t.Fatalf("theme_dark override not applied: %+v", session.Config.TUI)
	}
	if session.FieldOverridden("tui", "theme_light") || session.FieldOverridden("tui", "theme") {
		t.Fatal("theme_dark edit copied unrelated TUI fields")
	}
}

func TestGlobalTUISyncKeepsAutoVariantThemes(t *testing.T) {
	session, _ := tempOverlaySession(t)
	value := session.Config.TUI
	value.ThemeLight = "slate-light"
	value.ThemeDark = "dusk"
	session.SyncTUI(value, true)
	value.Columns = 4
	session.SyncTUI(value, true)
	if err := session.SetTarget(config.TargetOverlay); err != nil {
		t.Fatal(err)
	}
	if session.Config.TUI.ThemeLight != "slate-light" || session.Config.TUI.ThemeDark != "dusk" {
		t.Fatalf("project lost global auto variants: %+v", session.Config.TUI)
	}
}

func TestInvalidOverlayEditRemainsDirtyAndCannotSave(t *testing.T) {
	session, path := tempProjectTabSession(t)
	delete(session.scopeRaw, "tui")
	data, _ := json.Marshal(session.scopeRaw)
	if err := os.WriteFile(os.Getenv(config.EnvConfig), data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := session.SetTUIField("theme", "dark"); err == nil {
		t.Fatal("missing merge error")
	}
	if !session.OverlayDirty || session.Config.TUI.Theme != "dark" || !session.FieldOverridden("tui", "theme") {
		t.Fatal("failed edit lost")
	}
	if _, err := session.Save(); err == nil {
		t.Fatal("invalid edit reported saved")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("invalid edit created overlay")
	}
	if !session.OverlayDirty {
		t.Fatal("failed save cleared dirty state")
	}
	if err := session.RestoreInherit("tui", "theme"); err != nil {
		t.Fatal(err)
	}
	if _, err := session.Save(); err != nil {
		t.Fatal(err)
	}
}

func TestInvalidOverlayDraftRestoresFieldsAcrossTabs(t *testing.T) {
	session, path := tempOverlaySession(t)
	delete(session.scopeRaw, "tui")
	data, _ := json.Marshal(session.scopeRaw)
	if err := os.WriteFile(os.Getenv(config.EnvConfig), data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := session.SetTarget(config.TargetOverlay); err != nil {
		t.Fatal(err)
	}
	inherited := session.Config.TUI
	if err := session.SetTUIField("theme", "dark"); err == nil {
		t.Fatal("expected incomplete section error")
	}
	if err := session.SetTUIField("refresh", 17); err == nil {
		t.Fatal("expected second incomplete section error")
	}
	if err := session.SetTarget(config.TargetScope); err != nil {
		t.Fatal(err)
	}
	session.SetLauncher("foreground")
	if err := session.SetTarget(config.TargetOverlay); err != nil {
		t.Fatalf("cannot reopen invalid draft: %v", err)
	}
	if session.Config.Launcher != "foreground" || session.FieldOverridden("launcher") {
		t.Fatal("draft did not inherit the latest Global launcher")
	}
	if session.Config.TUI.Refresh != 17 || session.Config.TUI.Theme != "dark" {
		t.Fatal("tab switch discarded draft values")
	}
	if err := session.RestoreInherit("tui", "theme"); err != nil {
		t.Fatal(err)
	}
	if session.FieldOverridden("tui", "theme") || session.Config.TUI.Theme != inherited.Theme {
		t.Fatal("theme did not return to inheritance")
	}
	if !session.FieldOverridden("tui", "refresh") || session.Config.TUI.Refresh != 17 {
		t.Fatal("restoring theme lost the other rejected edit")
	}
	if _, err := session.Save(); err == nil {
		t.Fatal("partial restoration made invalid draft saveable")
	}
	if err := session.RestoreInherit("tui", "refresh"); err != nil {
		t.Fatal(err)
	}
	if session.Config.TUI != inherited || session.overlayDraft {
		t.Fatal("final restoration did not return to the valid view")
	}
	if _, err := session.Save(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("restoring all draft edits created an overlay")
	}
}

func TestDraftProjectionPreservesExplicitLanguage(t *testing.T) {
	session, _ := tempOverlaySession(t)
	delete(session.scopeRaw, "tui")
	data, _ := json.Marshal(session.scopeRaw)
	if err := os.WriteFile(os.Getenv(config.EnvConfig), data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := session.SetTarget(config.TargetOverlay); err != nil {
		t.Fatal(err)
	}
	session.SetLanguage("ja")
	if err := session.SetTUIField("theme", "dark"); err == nil {
		t.Fatal("expected invalid TUI draft")
	}
	if err := session.SetTarget(config.TargetScope); err != nil {
		t.Fatal(err)
	}
	session.SetLauncher("foreground")
	if err := session.SetTarget(config.TargetOverlay); err != nil {
		t.Fatal(err)
	}
	if session.Config.Language != "ja" || !session.FieldOverridden("language") {
		t.Fatal("draft projection lost explicit language")
	}
	if session.Config.Launcher != "foreground" || session.FieldOverridden("launcher") {
		t.Fatal("draft projection froze inherited launcher")
	}
	if session.Config.TUI.Theme != "dark" {
		t.Fatal("draft projection lost rejected input")
	}
	if _, err := session.Save(); err == nil {
		t.Fatal("presentation bypassed raw validation")
	}
}

func TestGlobalReviewerSwitchUpdatesProjectModelInheritance(t *testing.T) {
	session, _ := tempOverlaySession(t)
	session.Config.Models.Review["claude"] = map[string]string{"model": "claude-model", "effort": "high"}
	session.Config.Models.ReviewRoles["PMQA"] = map[string]string{"model": "old-codex", "effort": "low"}
	session.scopeRaw, _ = config.DocumentFromConfig(session.Config)
	session.SetReviewer("large", "PMQA", "claude")
	if err := session.SetTarget(config.TargetOverlay); err != nil {
		t.Fatal(err)
	}
	entry := session.Config.Models.ReviewRoles["PMQA"]
	if entry["large_model"] != "claude-model" || entry["large_effort"] != "high" {
		t.Fatalf("inherited stale role defaults: %#v", entry)
	}
	if session.FieldOverridden("models") {
		t.Fatal("global switch created project overrides")
	}
	fields := session.ReviewModelFieldsFor("PMQA", "large")
	fields[0].Set("project-model")
	session.NoteModelOverride(fields[0], "project-model")
	if err := session.RestoreInherit("models", "review_roles", "PMQA", "large_model"); err != nil {
		t.Fatal(err)
	}
	if got := session.Config.Models.ReviewRoles["PMQA"]["large_model"]; got != "claude-model" {
		t.Fatalf("restore used old reviewer defaults: %q", got)
	}
}

func TestPreferProjectTabIfPresentByOverlayContent(t *testing.T) {
	binding := map[string]any{
		"server":  map[string]any{"url": "http://127.0.0.1:7878"},
		"project": map[string]any{"name": "x"},
	}
	with := func(key string, value any) map[string]any {
		raw := config.CloneOverlay(binding)
		raw[key] = value
		return raw
	}
	cases := []struct {
		name string
		raw  map[string]any
		want string
	}{
		{"missing", nil, config.TargetScope},
		{"empty object", map[string]any{}, config.TargetScope},
		{"project binding only", map[string]any{"project": map[string]any{"name": "x"}}, config.TargetScope},
		{"server and project binding", binding, config.TargetScope},
		{"binding and retired rules", with("rules", map[string]any{"code": false}), config.TargetScope},
		{"binding and kanban_agents", with("kanban_agents", map[string]any{"large": "codex"}), config.TargetOverlay},
		{"binding and models", with("models", map[string]any{"kanban": map[string]any{"claude": map[string]any{"large_model": "opus"}}}), config.TargetOverlay},
		{"binding and review_stages", with("review_stages", map[string]any{"large": map[string]any{"PMQA": "skip"}}), config.TargetOverlay},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))
			cfg := config.DefaultConfig()
			cfg.WelcomeComplete = true
			if _, err := config.Save(cfg); err != nil {
				t.Fatal(err)
			}
			session, err := NewSessionForTest(cfg)
			if err != nil {
				t.Fatal(err)
			}
			dir := t.TempDir()
			loc := config.OverlayLocation{ProjectRoot: dir, Path: filepath.Join(dir, config.OverlayFilename)}
			if err := session.AttachOverlay(loc, tc.raw); err != nil {
				t.Fatal(err)
			}
			before := config.CloneOverlay(session.overlayRaw)
			if err := session.PreferProjectTabIfPresent(); err != nil {
				t.Fatal(err)
			}
			if session.Target != tc.want {
				t.Fatalf("target=%s want %s", session.Target, tc.want)
			}
			if tc.want == config.TargetScope && !reflect.DeepEqual(before, session.overlayRaw) {
				t.Fatalf("overlayRaw changed: %#v -> %#v", before, session.overlayRaw)
			}
		})
	}
}
