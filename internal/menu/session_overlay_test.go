package menu

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/testassert"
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
	testassert.NoErr(t, testassert.ErrOf(config.Save(cfg)))
	session, err := NewSessionForTest(cfg)
	testassert.NoErr(t, err)
	dir := t.TempDir()
	loc := config.OverlayLocation{ProjectRoot: dir, Path: filepath.Join(dir, config.OverlayFilename)}
	testassert.NoErr(t, session.AttachOverlay(loc, nil))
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
	testassert.Eq(t, config.BoundConfigLanguage(), "en", "BoundConfigLanguage()")
}

// tempProjectTabSession is tempOverlaySession switched to the Project tab.
func tempProjectTabSession(t *testing.T) (*Session, string) {
	t.Helper()
	session, path := tempOverlaySession(t)
	testassert.NoErr(t, session.SetTarget(config.TargetOverlay))
	return session, path
}

func TestNoteModelOverridePinsExecutionAgent(t *testing.T) {
	session, _ := tempOverlaySession(t)
	testassert.NoErr(t, session.SetTarget(config.TargetOverlay))
	fields := session.ExecutionModelFieldsFor("hard")
	testassert.NotEq(t, len(fields), 0, "expected model fields")
	testassert.False(t, session.FieldOverridden("kanban_agents", "hard"), "agent already overridden")
	agent := fields[0].Agent
	session.NoteModelOverride(fields[0], "project-model")
	testassert.True(t, session.FieldOverridden("models", "kanban", agent, fields[0].FieldName()), "model override missing")
	testassert.True(t, session.FieldOverridden("kanban_agents", "hard"), "editing a model should pin the Agent into the project overlay")
	if session.Config.KanbanAgents["hard"] != agent {
		t.Fatalf("agent=%s want %s", session.Config.KanbanAgents["hard"], agent)
	}
}

func TestSetExecutionAgentMaterializesScaleModels(t *testing.T) {
	session, _ := tempOverlaySession(t)
	testassert.NoErr(t, session.SetTarget(config.TargetOverlay))
	current := session.Config.KanbanAgents["hard"]
	next := "claude"
	if current == next {
		next = "codex"
	}
	session.SetExecutionAgent("hard", next)
	testassert.True(t, session.FieldOverridden("kanban_agents", "hard"), "agent was not written to the overlay")
	fields := session.ExecutionModelFieldsFor("hard")
	testassert.NotEq(t, len(fields), 0, "expected model fields")
	for _, field := range fields {
		path := []string{"models", "kanban", field.Agent, field.FieldName()}
		testassert.True(t, session.FieldOverridden(path...), "expected materialized override for %v", path)
		if got := field.Value(); got == "" && field.FieldName() != "hard_model" && field.FieldName() != "standard_model" {
			t.Fatalf("empty effort after materialize: %s", field.FieldName())
		}
	}
}

func TestRestoreExecutionAgentClearsScaleModels(t *testing.T) {
	session, _ := tempOverlaySession(t)
	testassert.NoErr(t, session.SetTarget(config.TargetOverlay))
	current := session.Config.KanbanAgents["hard"]
	next := "claude"
	if current == next {
		next = "codex"
	}
	session.SetExecutionAgent("hard", next)
	fields := session.ExecutionModelFieldsFor("hard")
	agent := fields[0].Agent
	session.NoteModelOverride(fields[0], "project-model")
	testassert.NoErr(t, session.RestoreInherit("kanban_agents", "hard"))
	testassert.False(t, session.FieldOverridden("kanban_agents", "hard"), "agent override remained")
	for _, field := range fields {
		path := []string{"models", "kanban", agent, field.FieldName()}
		testassert.False(t, session.FieldOverridden(path...), "model override remained for %v", path)
	}
	if session.Config.KanbanAgents["hard"] != current {
		t.Fatalf("effective agent=%s want %s", session.Config.KanbanAgents["hard"], current)
	}
}

func TestPreferProjectTabIfPresent(t *testing.T) {
	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	testassert.NoErr(t, testassert.ErrOf(config.Save(cfg)))
	session, err := NewSessionForTest(cfg)
	testassert.NoErr(t, err)
	dir := t.TempDir()
	loc := config.OverlayLocation{ProjectRoot: dir, Path: filepath.Join(dir, config.OverlayFilename)}
	testassert.NoErr(t, session.AttachOverlay(loc, nil))
	testassert.NoErr(t, session.PreferProjectTabIfPresent())
	testassert.Eq(t, session.Target, config.TargetScope, "empty overlay opened %s", session.Target)
	testassert.NoErr(t, session.AttachOverlay(loc, map[string]any{"language": "ja"}))
	testassert.Eq(t, session.Target, config.TargetScope, "AttachOverlay should leave Global selected, got %s", session.Target)
	testassert.NoErr(t, session.PreferProjectTabIfPresent())
	testassert.Eq(t, session.Target, config.TargetOverlay, "populated overlay opened %s", session.Target)
	testassert.Eq(t, session.Config.Language, "ja", "language=%s", session.Config.Language)
}

func TestRestoreSectionClearsPageOverrides(t *testing.T) {
	session, _ := tempOverlaySession(t)
	testassert.NoErr(t, session.SetTarget(config.TargetOverlay))
	session.SetLanguage("ja")
	session.SetTUIField("theme", "dark")
	session.SetLauncher("foreground")
	testassert.False(t, !session.SectionHasOverrides("interface") || !session.SectionHasOverrides("execution"), "expected section overrides")
	testassert.NoErr(t, session.RestoreSection("interface"))
	testassert.False(t, session.SectionHasOverrides("interface") || session.FieldOverridden("language") || session.FieldOverridden("tui"), "interface overrides remained")
	testassert.True(t, session.FieldOverridden("launcher"), "execution override was cleared by interface restore")
}

func TestRestoreWorkflowSectionClearsGitBranchMode(t *testing.T) {
	session, _ := tempOverlaySession(t)
	testassert.NoErr(t, session.SetTarget(config.TargetOverlay))
	testassert.NoErr(t, session.SetGitBranchMode(config.GitBranchModeMainOnly))
	testassert.True(t, session.SectionHasOverrides("workflow"), "a git.branch_mode override alone must offer the workflow page restore")
	testassert.NoErr(t, session.SetIssueResultOnDone(config.IssueResultOff))
	testassert.NoErr(t, session.RestoreSection("workflow"))
	testassert.False(t, session.SectionHasOverrides("workflow") || session.FieldOverridden("git") || session.FieldOverridden("issue"), "workflow page overrides remained after restore")
	testassert.Eq(t, session.Config.Git.BranchMode, config.GitBranchModeMainDevelop, "restored branch mode = %q", session.Config.Git.BranchMode)
}

func TestSessionOverlaySaveIsSparseAndIsolated(t *testing.T) {
	session, path := tempOverlaySession(t)
	testassert.NoErr(t, session.SetTarget(config.TargetOverlay))
	session.SetLanguage("ja")
	session.SetTUIField("theme", "dark")
	saved, err := session.Save()
	testassert.NoErr(t, err)
	testassert.Eq(t, saved, path, "saved %s", saved)
	raw, err := config.ReadOverlayFile(path)
	testassert.NoErr(t, err)
	testassert.Eq(t, raw["language"], "ja", "overlay %#v", raw)
	testassert.NoKey(t, raw, "kanban_agent", "inherited key copied")
	scopeCfg, err := config.LoadScope(true)
	testassert.NoErr(t, err)
	testassert.False(t, scopeCfg.Language == "ja" || scopeCfg.TUI.Theme == "dark", "scope leaked: %+v", scopeCfg)
}

func TestSessionRestoreInheritDeletesOnlyThatKey(t *testing.T) {
	session, path := tempProjectTabSession(t)
	session.SetLanguage("ja")
	session.SetTUIField("theme", "dark")
	testassert.NoErr(t, testassert.ErrOf(session.Save()))
	testassert.NoErr(t, session.RestoreInherit("language"))
	testassert.Eq(t, session.Config.Language, "en", "effective language=%s", session.Config.Language)
	testassert.True(t, session.FieldOverridden("tui", "theme"), "theme override lost")
	testassert.NoErr(t, testassert.ErrOf(session.Save()))
	raw, err := config.ReadOverlayFile(path)
	testassert.NoErr(t, err)
	testassert.NoKey(t, raw, "language", "language key remained")
	theme, ok := raw["tui"].(map[string]any)
	testassert.False(t, !ok || theme["theme"] != "dark", "theme override missing: %#v", raw)
}

func TestSessionSeedReviewDoesNotCreateOverlay(t *testing.T) {
	session, path := tempOverlaySession(t)
	testassert.NoErr(t, session.SetTarget(config.TargetOverlay))
	_ = session.ReviewModelFieldsFor("PMQA", "large")
	testassert.Eq(t, len(session.overlayRaw), 0, "seed wrote overlay: %#v", session.overlayRaw)
	testassert.NoErr(t, testassert.ErrOf(session.Save()))
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("browse/save created an overlay file")
	}
}

func TestSessionTabSwitchKeepsUnsavedEdits(t *testing.T) {
	session, _ := tempOverlaySession(t)
	session.SetLanguage("ja")
	testassert.True(t, session.ScopeDirty, "scope edit should be dirty")
	testassert.NoErr(t, session.SetTarget(config.TargetOverlay))
	session.SetLauncher("foreground")
	testassert.NoErr(t, session.SetTarget(config.TargetScope))
	testassert.Eq(t, session.Config.Language, "ja", "scope language lost: %s", session.Config.Language)
	testassert.NoErr(t, session.SetTarget(config.TargetOverlay))
	testassert.Eq(t, session.Config.Launcher, "foreground", "overlay launcher lost: %s", session.Config.Launcher)
	testassert.True(t, config.OverlayHas(session.overlayRaw, "launcher"), "overlay key missing after tab switch")
	testassert.False(t, config.OverlayHas(session.overlayRaw, "language"), "scope language copied into overlay")
}

func TestSessionExplicitEqualOverrideIsKept(t *testing.T) {
	session, path := tempProjectTabSession(t)
	session.SetLanguage("en")
	testassert.True(t, session.FieldOverridden("language"), "equal value must still be an override")
	testassert.NoErr(t, testassert.ErrOf(session.Save()))
	raw, err := config.ReadOverlayFile(path)
	testassert.NoErr(t, err)
	testassert.Eq(t, raw["language"], "en", "explicit equal override dropped: %#v", raw)
}

func TestProjectTabSaveDoesNotWriteScopeFile(t *testing.T) {
	session, overlay := tempProjectTabSession(t)
	scopePath := os.Getenv(config.EnvConfig)
	before, err := os.ReadFile(scopePath)
	testassert.NoErr(t, err)
	session.SetLanguage("ja")
	testassert.NoErr(t, testassert.ErrOf(session.Save()))
	after, err := os.ReadFile(scopePath)
	testassert.NoErr(t, err)
	testassert.Eq(t, string(before), string(after), "project-tab save rewrote scope:\n%s", after)
	raw, err := config.ReadOverlayFile(overlay)
	testassert.NoErr(t, err)
	testassert.Eq(t, raw["language"], "ja", "overlay %#v", raw)
}

func TestSaveAllDirtyWritesBothTabs(t *testing.T) {
	session, overlay := tempOverlaySession(t)
	session.SetLanguage("ja")
	testassert.NoErr(t, session.SetTarget(config.TargetOverlay))
	session.SetLauncher("foreground")
	testassert.NoErr(t, testassert.ErrOf(session.SaveAllDirty()))
	testassert.False(t, session.HasUnsaved(), "explicit save left a dirty tab")
	scopeCfg, err := config.LoadScope(true)
	testassert.NoErr(t, err)
	testassert.Eq(t, scopeCfg.Language, "ja", "scope language=%s", scopeCfg.Language)
	raw, err := config.ReadOverlayFile(overlay)
	testassert.NoErr(t, err)
	testassert.Eq(t, raw["launcher"], "foreground", "overlay %#v", raw)
	testassert.Nil(t, raw["language"], "scope language copied into overlay")
}

func TestGlobalAgentPathOverrideDoesNotTouchOverlay(t *testing.T) {
	session, _ := tempOverlaySession(t)
	testassert.NoErr(t, session.SetTarget(config.TargetOverlay))
	executable, err := os.Executable()
	testassert.NoErr(t, err)
	config.OverlaySet(session.overlayRaw, executable, "agents", "codex", "path")
	session.OverlayDirty = true
	testassert.True(t, session.FieldOverridden("agents", "codex", "path"), "overlay path missing")
	testassert.NoErr(t, session.SetTarget(config.TargetScope))
	session.NoteModelOverride(ModelField{Agent: "codex", field: "path"}, "")
	session.Config.Agents = nil
	testassert.NoErr(t, testassert.ErrOf(session.Save()))
	testassert.NoErr(t, session.SetTarget(config.TargetOverlay))
	testassert.True(t, session.FieldOverridden("agents", "codex", "path"), "scope save cleared the project overlay agents path")
}

func TestSaveScopePreservesCustomAgents(t *testing.T) {
	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))
	codexDir := filepath.Join(t.TempDir(), "codex-home")
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	cfg.Launcher = "herdr"
	cfg.Agents = map[string]config.AgentHostSettings{
		"codex": {ConfigDir: codexDir},
	}
	testassert.NoErr(t, testassert.ErrOf(config.Save(cfg)))
	loaded, err := config.LoadScope(true)
	testassert.NoErr(t, err)
	session, err := NewSessionForTest(loaded)
	testassert.NoErr(t, err)
	session.SetLauncher("tmux")
	session.Config.Agents = map[string]config.AgentHostSettings{
		"codex": {ConfigDir: "/should-not-persist"},
	}
	testassert.NoErr(t, testassert.ErrOf(session.Save()))
	got, err := config.LoadScope(true)
	testassert.NoErr(t, err)
	testassert.Eq(t, got.Launcher, "tmux", "launcher=%s", got.Launcher)
	testassert.Eq(t, got.Agents["codex"].ConfigDir, codexDir, "agents clobbered: %+v", got.Agents)
}

func TestRestoreFlatReviewStageKeepsOtherScale(t *testing.T) {
	session, _ := tempOverlaySession(t)
	testassert.NoErr(t, session.SetTarget(config.TargetOverlay))
	session.overlayRaw["review_stages"] = map[string]any{"PM": "skip"}
	testassert.NoErr(t, session.RestoreInherit("review_stages", "large", "PMQA"))
	testassert.False(t, session.FieldOverridden("review_stages", "large", "PMQA"), "large PMQA still overridden: %#v", session.overlayRaw)
	testassert.True(t, session.FieldOverridden("review_stages", "small", "PMQA"), "small PMQA override lost: %#v", session.overlayRaw)
	large, err := config.ReviewStageFor(session.Config, "large", "PMQA")
	testassert.NoErr(t, err)
	small, err := config.ReviewStageFor(session.Config, "small", "PMQA")
	testassert.NoErr(t, err)
	testassert.False(t, large != "auto" || small != "skip", "large=%s small=%s", large, small)
}

// A scope without tui needs a complete tui overlay: restoring one of its
// fields would leave a partial one, so the restore is refused and rolled back.
func TestRestoreInheritRollsBackAnInvalidResult(t *testing.T) {
	session, _ := tempOverlaySession(t)
	delete(session.scopeRaw, "tui")
	data, _ := json.Marshal(session.scopeRaw)
	testassert.NoErr(t, os.WriteFile(os.Getenv(config.EnvConfig), data, 0o600))
	testassert.NoErr(t, session.SetTarget(config.TargetOverlay))
	doc, err := config.DocumentFromConfig(config.DefaultConfig())
	testassert.NoErr(t, err)
	tui := doc["tui"].(map[string]any)
	tui["theme"] = "dark"
	session.overlayRaw["tui"] = tui
	testassert.NoErr(t, session.rebuildOverlayConfig())
	testassert.Err(t, session.RestoreInherit("tui", "theme"), "restoring one field of a complete tui overlay over a scope without tui should fail")
	if got, _ := config.OverlayGet(session.overlayRaw, "tui", "theme"); got != "dark" {
		t.Fatalf("failed restore changed the theme: %#v", session.overlayRaw["tui"])
	}
}

func TestSetTargetRollsBackWhenOverlayInvalid(t *testing.T) {
	session, _ := tempOverlaySession(t)
	session.overlayRaw["review_stages"] = map[string]any{"large": map[string]any{"PMQA": "always"}}
	testassert.Err(t, session.SetTarget(config.TargetOverlay), "invalid overlay should keep the global tab")
	testassert.Eq(t, session.Target, config.TargetScope, "target=%s", session.Target)
}

func TestFlatReviewStagesSaveDoesNotConflict(t *testing.T) {
	session, path := tempOverlaySession(t)
	flat := map[string]any{"review_stages": map[string]any{"PM": "skip"}}
	testassert.NoErr(t, testassert.ErrOf(config.SaveOverlayIfUnchanged(path, flat, map[string]any{})))
	testassert.NoErr(t, session.AttachOverlay(config.OverlayLocation{ProjectRoot: filepath.Dir(path), Path: path, Exists: true}, flat))
	testassert.NoErr(t, session.SetTarget(config.TargetOverlay))
	session.SetLauncher("foreground")
	testassert.NoErr(t, testassert.ErrOf(session.Save()))
}

func TestSaveAllDirtySetsWelcomeComplete(t *testing.T) {
	session, _ := tempOverlaySession(t)
	session.scopeConfig.WelcomeComplete = false
	session.Config.WelcomeComplete = false
	session.SetLanguage("ja")
	testassert.NoErr(t, testassert.ErrOf(session.SaveAllDirty()))
	scopeCfg, err := config.LoadScope(true)
	testassert.NoErr(t, err)
	testassert.True(t, scopeCfg.WelcomeComplete, "scope save left welcome_complete false")
}

func TestUnsavedGlobalLauncherUpdatesProjectInherit(t *testing.T) {
	session, _ := tempOverlaySession(t)
	session.SetLauncher("foreground")
	testassert.NoErr(t, session.SetTarget(config.TargetOverlay))
	testassert.Eq(t, session.Config.Launcher, "foreground", "project inherit launcher=%s", session.Config.Launcher)
	testassert.False(t, config.OverlayHas(session.overlayRaw, "launcher"), "unsaved global launcher copied into overlay")
}

func TestReviewerSwitchOnOverlayBindsAgentDefaults(t *testing.T) {
	session, _ := tempOverlaySession(t)
	testassert.NoErr(t, session.SetTarget(config.TargetOverlay))
	session.overlayRaw["models"] = map[string]any{"review_roles": map[string]any{"PM": map[string]any{
		"model": "old", "large_model": "old-large",
	}}}
	session.SetReviewer("large", "PMQA", "claude")
	testassert.True(t, session.FieldOverridden("models", "review_roles", "PMQA", "large_model"), "switch did not replace large_model: %#v", session.overlayRaw)
	reviewer := config.ReviewerFor(session.Config, "large", "PMQA")
	model, effort := config.ReviewModelFor(session.Config, reviewer, "PMQA", "large")
	defaults := session.Config.Models.Review[reviewer]
	testassert.False(t, model != defaults["model"] || effort != defaults["effort"] || session.Config.Models.ReviewRoles["PMQA"]["large_agent"] != reviewer, "switch kept old role values: %s/%s", model, effort)
	testassert.True(t, session.FieldOverridden("models", "review_roles", "PMQA", "model"), "switch must not clear unrelated shared model override")
}

func TestGlobalTUISyncUpdatesProjectInheritance(t *testing.T) {
	session, _ := tempOverlaySession(t)
	value := session.Config.TUI
	value.Theme = "dark"
	value.Compact = true
	session.SyncTUI(value, true)
	testassert.NoErr(t, session.SetTarget(config.TargetOverlay))
	testassert.False(t, session.Config.TUI.Theme != "dark" || !session.Config.TUI.Compact, "project kept old global TUI: %+v", session.Config.TUI)
	session.SetTUIField("theme", "light")
	testassert.NoErr(t, session.RestoreInherit("tui", "theme"))
	testassert.Eq(t, session.Config.TUI.Theme, "dark", "restore kept old global theme")
}

func TestSetTUICompactFieldCreatesSparseOverlay(t *testing.T) {
	session, _ := tempOverlaySession(t)
	testassert.NoErr(t, session.SetTarget(config.TargetOverlay))
	testassert.NoErr(t, session.SetTUIField("compact", true))
	testassert.False(t, !session.Config.TUI.Compact || !session.FieldOverridden("tui", "compact"), "compact override not applied: %+v", session.Config.TUI)
	testassert.False(t, session.FieldOverridden("tui", "columns"), "compact edit copied unrelated TUI fields")
}

func TestSetTUIAutoVariantFieldCreatesSparseOverlay(t *testing.T) {
	session, _ := tempOverlaySession(t)
	testassert.NoErr(t, session.SetTarget(config.TargetOverlay))
	testassert.NoErr(t, session.SetTUIField("theme_dark", "tide"))
	testassert.False(t, session.Config.TUI.ThemeDark != "tide" || !session.FieldOverridden("tui", "theme_dark"), "theme_dark override not applied: %+v", session.Config.TUI)
	testassert.False(t, session.FieldOverridden("tui", "theme_light") || session.FieldOverridden("tui", "theme"), "theme_dark edit copied unrelated TUI fields")
}

func TestGlobalTUISyncKeepsAutoVariantThemes(t *testing.T) {
	session, _ := tempOverlaySession(t)
	value := session.Config.TUI
	value.ThemeLight = "slate-light"
	value.ThemeDark = "dusk"
	session.SyncTUI(value, true)
	value.Columns = 4
	session.SyncTUI(value, true)
	testassert.NoErr(t, session.SetTarget(config.TargetOverlay))
	testassert.False(t, session.Config.TUI.ThemeLight != "slate-light" || session.Config.TUI.ThemeDark != "dusk", "project lost global auto variants: %+v", session.Config.TUI)
}

func TestInvalidOverlayEditRemainsDirtyAndCannotSave(t *testing.T) {
	session, path := tempProjectTabSession(t)
	delete(session.scopeRaw, "tui")
	data, _ := json.Marshal(session.scopeRaw)
	testassert.NoErr(t, os.WriteFile(os.Getenv(config.EnvConfig), data, 0600))
	testassert.Err(t, session.SetTUIField("theme", "dark"), "missing merge error")
	testassert.False(t, !session.OverlayDirty || session.Config.TUI.Theme != "dark" || !session.FieldOverridden("tui", "theme"), "failed edit lost")
	testassert.Err(t, testassert.ErrOf(session.Save()), "invalid edit reported saved")
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("invalid edit created overlay")
	}
	testassert.True(t, session.OverlayDirty, "failed save cleared dirty state")
	testassert.NoErr(t, session.RestoreInherit("tui", "theme"))
	testassert.NoErr(t, testassert.ErrOf(session.Save()))
}

func TestInvalidOverlayDraftRestoresFieldsAcrossTabs(t *testing.T) {
	session, path := tempOverlaySession(t)
	delete(session.scopeRaw, "tui")
	data, _ := json.Marshal(session.scopeRaw)
	testassert.NoErr(t, os.WriteFile(os.Getenv(config.EnvConfig), data, 0600))
	testassert.NoErr(t, session.SetTarget(config.TargetOverlay))
	inherited := session.Config.TUI
	testassert.Err(t, session.SetTUIField("theme", "dark"), "expected incomplete section error")
	testassert.Err(t, session.SetTUIField("refresh", 17), "expected second incomplete section error")
	testassert.NoErr(t, session.SetTarget(config.TargetScope))
	session.SetLauncher("foreground")
	testassert.NoErr(t, session.SetTarget(config.TargetOverlay), "cannot reopen invalid draft")
	testassert.False(t, session.Config.Launcher != "foreground" || session.FieldOverridden("launcher"), "draft did not inherit the latest Global launcher")
	testassert.False(t, session.Config.TUI.Refresh != 17 || session.Config.TUI.Theme != "dark", "tab switch discarded draft values")
	testassert.NoErr(t, session.RestoreInherit("tui", "theme"))
	testassert.False(t, session.FieldOverridden("tui", "theme") || session.Config.TUI.Theme != inherited.Theme, "theme did not return to inheritance")
	testassert.False(t, !session.FieldOverridden("tui", "refresh") || session.Config.TUI.Refresh != 17, "restoring theme lost the other rejected edit")
	testassert.Err(t, testassert.ErrOf(session.Save()), "partial restoration made invalid draft saveable")
	testassert.NoErr(t, session.RestoreInherit("tui", "refresh"))
	testassert.False(t, session.Config.TUI != inherited || session.overlayDraft, "final restoration did not return to the valid view")
	testassert.NoErr(t, testassert.ErrOf(session.Save()))
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("restoring all draft edits created an overlay")
	}
}

func TestDraftProjectionPreservesExplicitLanguage(t *testing.T) {
	session, _ := tempOverlaySession(t)
	delete(session.scopeRaw, "tui")
	data, _ := json.Marshal(session.scopeRaw)
	testassert.NoErr(t, os.WriteFile(os.Getenv(config.EnvConfig), data, 0600))
	testassert.NoErr(t, session.SetTarget(config.TargetOverlay))
	session.SetLanguage("ja")
	testassert.Err(t, session.SetTUIField("theme", "dark"), "expected invalid TUI draft")
	testassert.NoErr(t, session.SetTarget(config.TargetScope))
	session.SetLauncher("foreground")
	testassert.NoErr(t, session.SetTarget(config.TargetOverlay))
	testassert.False(t, session.Config.Language != "ja" || !session.FieldOverridden("language"), "draft projection lost explicit language")
	testassert.False(t, session.Config.Launcher != "foreground" || session.FieldOverridden("launcher"), "draft projection froze inherited launcher")
	testassert.Eq(t, session.Config.TUI.Theme, "dark", "draft projection lost rejected input")
	testassert.Err(t, testassert.ErrOf(session.Save()), "presentation bypassed raw validation")
}

func TestGlobalReviewerSwitchUpdatesProjectModelInheritance(t *testing.T) {
	session, _ := tempOverlaySession(t)
	session.Config.Models.Review["claude"] = map[string]string{"model": "claude-model", "effort": "high"}
	session.Config.Models.ReviewRoles["PMQA"] = map[string]string{"model": "old-codex", "effort": "low"}
	session.scopeRaw, _ = config.DocumentFromConfig(session.Config)
	session.SetReviewer("large", "PMQA", "claude")
	testassert.NoErr(t, session.SetTarget(config.TargetOverlay))
	entry := session.Config.Models.ReviewRoles["PMQA"]
	testassert.False(t, entry["large_model"] != "claude-model" || entry["large_effort"] != "high", "inherited stale role defaults: %#v", entry)
	testassert.False(t, session.FieldOverridden("models"), "global switch created project overrides")
	fields := session.ReviewModelFieldsFor("PMQA", "large")
	fields[0].Set("project-model")
	session.NoteModelOverride(fields[0], "project-model")
	testassert.NoErr(t, session.RestoreInherit("models", "review_roles", "PMQA", "large_model"))
	testassert.Eq(t, session.Config.Models.ReviewRoles["PMQA"]["large_model"], "claude-model", "restore used old reviewer defaults")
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
			testassert.NoErr(t, testassert.ErrOf(config.Save(cfg)))
			session, err := NewSessionForTest(cfg)
			testassert.NoErr(t, err)
			dir := t.TempDir()
			loc := config.OverlayLocation{ProjectRoot: dir, Path: filepath.Join(dir, config.OverlayFilename)}
			testassert.NoErr(t, session.AttachOverlay(loc, tc.raw))
			before := config.CloneOverlay(session.overlayRaw)
			testassert.NoErr(t, session.PreferProjectTabIfPresent())
			testassert.Eq(t, session.Target, tc.want, "target=%s want %s", session.Target, tc.want)
			testassert.False(t, tc.want == config.TargetScope && !reflect.DeepEqual(before, session.overlayRaw), "overlayRaw changed: %#v -> %#v", before, session.overlayRaw)
		})
	}
}

func TestSetChatAgentWritesOnlyChatAgentOnProjectTab(t *testing.T) {
	session, _ := tempOverlaySession(t)
	testassert.NoErr(t, session.SetTarget(config.TargetOverlay))
	next := "claude"
	if session.Config.ChatAgent == next {
		next = "grok"
	}
	session.SetChatAgent(next)
	testassert.Eq(t, session.Config.ChatAgent, next, "effective chat_agent=%s", session.Config.ChatAgent)
	testassert.True(t, session.FieldOverridden("chat_agent"), "chat_agent was not written")
	testassert.False(t, config.OverlayHas(session.overlayRaw, "models", "chat"), "switching agent wrote models.chat: %#v", session.overlayRaw)
}

func TestChatModelEditPinsChatAgent(t *testing.T) {
	session, _ := tempOverlaySession(t)
	testassert.NoErr(t, session.SetTarget(config.TargetOverlay))
	fields := session.ChatModelFieldsFor()
	testassert.NotEq(t, len(fields), 0, "no chat model fields")
	testassert.False(t, session.FieldOverridden("chat_agent"), "chat_agent already overridden")
	session.NoteModelOverride(fields[0], "project-chat-model")
	testassert.True(t, session.FieldOverridden("chat_agent"), "model edit did not pin chat_agent")
	testassert.True(t, session.FieldOverridden("models", "chat", fields[0].Agent, "model"), "chat model overlay missing")
}

func TestRestoreChatFieldAndSection(t *testing.T) {
	session, _ := tempOverlaySession(t)
	testassert.NoErr(t, session.SetTarget(config.TargetOverlay))
	scopeAgent := session.Config.ChatAgent
	session.SetChatAgent("claude")
	fields := session.ChatModelFieldsFor()
	session.NoteModelOverride(fields[0], "overlay-only")
	testassert.NoErr(t, session.RestoreInherit("models", "chat", fields[0].Agent, "model"))
	testassert.False(t, session.FieldOverridden("models", "chat", fields[0].Agent, "model"), "single field restore left the overlay key")
	testassert.True(t, session.FieldOverridden("chat_agent"), "single field restore cleared chat_agent")
	testassert.NoErr(t, session.RestoreSection("execution"))
	testassert.False(t, session.FieldOverridden("chat_agent") || config.OverlayHas(session.overlayRaw, "models", "chat"), "section restore left chat overrides: %#v", session.overlayRaw)
	testassert.Eq(t, session.Config.ChatAgent, scopeAgent, "effective chat_agent=%s want %s", session.Config.ChatAgent, scopeAgent)
}

func TestCursorChatFieldsOmitEffort(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	cfg.ChatAgent = "cursor"
	session, err := NewSessionForTest(cfg)
	testassert.NoErr(t, err)
	fields := session.ChatModelFieldsFor()
	testassert.False(t, len(fields) != 1 || fields[0].FieldName() != "model" || fields[0].Kind() != "chat", "cursor fields=%+v", fields)
}

func TestGlobalChatAgentSwitchWithoutAnEntryUsesTheBuiltinDefault(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	cfg.ChatAgent = "codex"
	cfg.Models.Chat = map[string]map[string]string{
		"codex": {"model": "codex-chat", "effort": "high"},
	}
	cfg.Models.Kanban["claude"]["hard_model"] = "custom-claude-hard"
	cfg.Models.Kanban["claude"]["hard_effort"] = "high"
	session, err := NewSessionForTest(cfg)
	testassert.NoErr(t, err)
	// Without a switch, Chat on claude would run the hard execution values.
	unswitched := config.Clone(session.Config)
	unswitched.ChatAgent = "claude"
	if got := config.ChatSettingsFor(unswitched); got.Model != "custom-claude-hard" || got.Effort != "high" {
		t.Fatalf("unswitched chat settings=%+v", got)
	}
	session.SetChatAgent("claude")
	want := config.DefaultModels().Chat["claude"]
	got := config.ChatSettingsFor(session.Config)
	testassert.False(t, got.Agent != "claude" || got.Model != want["model"] || got.Effort != want["effort"], "chat settings=%+v", got)
	fields := session.ChatModelFieldsFor()
	testassert.NotEq(t, len(fields), 0, "no chat model fields after agent switch")
	if fields[0].Value() != want["model"] {
		t.Fatalf("displayed model=%q", fields[0].Value())
	}
}

func TestAdvanceLanguageKeepsDirtyTabBaseline(t *testing.T) {
	session, _ := tempOverlaySession(t)
	t.Cleanup(func() { config.BindConfigLanguage(nil) })
	base := session.CaptureLanguage()
	session.SetLanguage("ja")
	testassert.NoErr(t, session.SetTarget(config.TargetOverlay))
	session.SetLanguage("cn")
	testassert.NoErr(t, testassert.ErrOf(session.Save()))
	testassert.False(t, !session.ScopeDirty || session.OverlayDirty, "setup: scope dirty=%v overlay dirty=%v", session.ScopeDirty, session.OverlayDirty)

	base = session.AdvanceLanguage(base)
	testassert.NoErr(t, session.RestoreLanguage(base))
	testassert.False(t, session.Config.Language != "cn" || !session.FieldOverridden("language"), "saved overlay language restored away: %s", session.Config.Language)
	testassert.NoErr(t, session.SetTarget(config.TargetScope))
	testassert.Eq(t, session.Config.Language, "en", "unsaved scope language=%s want en", session.Config.Language)
}

func TestReviewModeIsHostConfigurationOnBothTabs(t *testing.T) {
	session, overlay := tempOverlaySession(t)
	session.AttachPolicy(serverPolicy(2))
	session.SetReviewMode("large", config.ReviewModeCombined)
	if session.PolicyDirty() || !session.ScopeDirty {
		t.Fatalf("a Global edit: policy dirty %v, scope dirty %v", session.PolicyDirty(), session.ScopeDirty)
	}
	testassert.Eq(t, session.PolicyLabel("review_mode", "large"), "", "review_mode carries a policy label")
	testassert.NoErr(t, testassert.ErrOf(session.Save()))
	saved, err := config.LoadScope(true)
	testassert.False(t, err != nil || config.ReviewModeFor(saved, "large") != config.ReviewModeCombined || config.ReviewModeFor(saved, "small") != config.ReviewModeSeparate, "config.json review_mode %v: %v", saved.ReviewMode, err)
	testassert.NoErr(t, session.SetTarget(config.TargetOverlay))
	session.SetReviewMode("small", config.ReviewModeCombined)
	if session.PolicyDirty() || !session.OverlayDirty || !session.FieldOverridden("review_mode", "small") {
		t.Fatalf("a Project edit: policy dirty %v, overlay dirty %v", session.PolicyDirty(), session.OverlayDirty)
	}
	testassert.True(t, session.SectionHasOverrides("review"), "the review page does not own the review_mode override")
	testassert.NoErr(t, testassert.ErrOf(session.Save()))
	data, err := os.ReadFile(overlay)
	testassert.False(t, err != nil || !strings.Contains(string(data), `"review_mode"`) || !strings.Contains(string(data), `"combined"`), "overlay %s: %v", data, err)
}
