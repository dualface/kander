package menu

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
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
	saveConfig(t, cfg)
	session := mustSession(t, cfg)
	dir := t.TempDir()
	loc := config.OverlayLocation{ProjectRoot: dir, Path: filepath.Join(dir, config.OverlayFilename)}
	testassert.NoErr(t, session.AttachOverlay(loc, nil))
	return session, loc.Path
}

// tempProjectTabSession is tempOverlaySession switched to the Project tab.
func tempProjectTabSession(t *testing.T) (*Session, string) {
	t.Helper()
	session, path := tempOverlaySession(t)
	testassert.NoErr(t, session.SetTarget(config.TargetOverlay))
	return session, path
}

func dropScopeSection(t *testing.T, session *Session, key string) {
	t.Helper()
	delete(session.scopeRaw, key)
	testkit.WriteConfig(t, os.Getenv(config.EnvConfig), session.scopeRaw)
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

func TestExecutionAgentOverlayLifecycle(t *testing.T) {
	otherAgent := func(current string) string {
		if current == "claude" {
			return "codex"
		}
		return "claude"
	}

	t.Run("note model override pins execution agent", func(t *testing.T) {
		session, _ := tempProjectTabSession(t)
		fields := session.ExecutionModelFieldsFor("hard")
		testassert.NotEq(t, len(fields), 0, "expected model fields")
		testassert.False(t, session.FieldOverridden("kanban_agents", "hard"), "agent already overridden")
		agent := fields[0].Agent
		session.NoteModelOverride(fields[0], "project-model")
		testassert.True(t, session.FieldOverridden("models", "kanban", agent, fields[0].FieldName()), "model override missing")
		testassert.True(t, session.FieldOverridden("kanban_agents", "hard"), "editing a model should pin the Agent into the project overlay")
		testassert.Eq(t, session.Config.KanbanAgents["hard"], agent)
	})

	t.Run("set execution agent materializes scale models", func(t *testing.T) {
		session, _ := tempProjectTabSession(t)
		next := otherAgent(session.Config.KanbanAgents["hard"])
		session.SetExecutionAgent("hard", next)
		testassert.True(t, session.FieldOverridden("kanban_agents", "hard"), "agent was not written to the overlay")
		fields := session.ExecutionModelFieldsFor("hard")
		testassert.NotEq(t, len(fields), 0, "expected model fields")
		for _, field := range fields {
			path := []string{"models", "kanban", field.Agent, field.FieldName()}
			testassert.True(t, session.FieldOverridden(path...), "expected materialized override for %v", path)
			if field.FieldName() != "hard_model" && field.FieldName() != "standard_model" {
				testassert.NotEq(t, field.Value(), "", "empty effort after materialize: %s", field.FieldName())
			}
		}
	})

	t.Run("restore execution agent clears scale models", func(t *testing.T) {
		session, _ := tempProjectTabSession(t)
		current := session.Config.KanbanAgents["hard"]
		session.SetExecutionAgent("hard", otherAgent(current))
		fields := session.ExecutionModelFieldsFor("hard")
		agent := fields[0].Agent
		session.NoteModelOverride(fields[0], "project-model")
		testassert.NoErr(t, session.RestoreInherit("kanban_agents", "hard"))
		testassert.False(t, session.FieldOverridden("kanban_agents", "hard"), "agent override remained")
		for _, field := range fields {
			path := []string{"models", "kanban", agent, field.FieldName()}
			testassert.False(t, session.FieldOverridden(path...), "model override remained for %v", path)
		}
		testassert.Eq(t, session.Config.KanbanAgents["hard"], current)
	})
}

func TestPreferProjectTabIfPresent(t *testing.T) {
	session, path := tempOverlaySession(t)
	loc := config.OverlayLocation{ProjectRoot: filepath.Dir(path), Path: path}
	testassert.NoErr(t, session.PreferProjectTabIfPresent())
	testassert.Eq(t, session.Target, config.TargetScope, "empty overlay target")
	testassert.NoErr(t, session.AttachOverlay(loc, map[string]any{"language": "ja"}))
	testassert.Eq(t, session.Target, config.TargetScope, "AttachOverlay should leave Global selected")
	testassert.NoErr(t, session.PreferProjectTabIfPresent())
	testassert.Eq(t, session.Target, config.TargetOverlay, "populated overlay target")
	testassert.Eq(t, session.Config.Language, "ja")
}

func TestRestoreSectionClearsPageOverrides(t *testing.T) {
	t.Run("interface", func(t *testing.T) {
		session, _ := tempProjectTabSession(t)
		session.SetLanguage("ja")
		session.SetTUIField("theme", "dark")
		session.SetLauncher("foreground")
		testassert.True(t, session.SectionHasOverrides("interface") && session.SectionHasOverrides("execution"), "expected section overrides")
		testassert.NoErr(t, session.RestoreSection("interface"))
		testassert.False(t, session.SectionHasOverrides("interface") || session.FieldOverridden("language") || session.FieldOverridden("tui"), "interface overrides remained")
		testassert.True(t, session.FieldOverridden("launcher"), "execution override was cleared by interface restore")
	})

	t.Run("workflow git branch mode", func(t *testing.T) {
		session, _ := tempProjectTabSession(t)
		testassert.NoErr(t, session.SetGitBranchMode(config.GitBranchModeMainOnly))
		testassert.True(t, session.SectionHasOverrides("workflow"), "a git.branch_mode override alone must offer the workflow page restore")
		testassert.NoErr(t, session.SetIssueResultOnDone(config.IssueResultOff))
		testassert.NoErr(t, session.RestoreSection("workflow"))
		testassert.False(t, session.SectionHasOverrides("workflow") || session.FieldOverridden("git") || session.FieldOverridden("issue"), "workflow page overrides remained after restore")
		testassert.Eq(t, session.Config.Git.BranchMode, config.GitBranchModeMainDevelop)
	})
}

func TestSessionOverlaySaveIsSparseAndIsolated(t *testing.T) {
	session, path := tempProjectTabSession(t)
	session.SetLanguage("ja")
	session.SetTUIField("theme", "dark")
	saved, err := session.Save()
	testassert.NoErr(t, err)
	testassert.Eq(t, saved, path)
	raw := mustReadOverlay(t, path)
	testassert.Eq[any](t, raw["language"], "ja", "overlay %#v", raw)
	testassert.NoKey(t, raw, "kanban_agent", "inherited key copied")
	scopeCfg := mustLoadScope(t, true)
	testassert.False(t, scopeCfg.Language == "ja" || scopeCfg.TUI.Theme == "dark", "scope leaked: %+v", scopeCfg)
}

func TestSessionRestoreInheritDeletesOnlyThatKey(t *testing.T) {
	session, path := tempProjectTabSession(t)
	session.SetLanguage("ja")
	session.SetTUIField("theme", "dark")
	saveSession(t, session)
	testassert.NoErr(t, session.RestoreInherit("language"))
	testassert.Eq(t, session.Config.Language, "en")
	testassert.True(t, session.FieldOverridden("tui", "theme"), "theme override lost")
	saveSession(t, session)
	raw := mustReadOverlay(t, path)
	testassert.NoKey(t, raw, "language", "language key remained")
	assertOverlayEq(t, raw, "dark", "tui", "theme")
}

func TestSessionSeedReviewDoesNotCreateOverlay(t *testing.T) {
	session, path := tempProjectTabSession(t)
	_ = session.ReviewModelFieldsFor("PMQA", "large")
	testassert.MapLen(t, session.overlayRaw, 0, "seed wrote overlay")
	saveSession(t, session)
	assertNotExists(t, path, "browse/save created an overlay file")
}

func TestSessionTabSwitchKeepsUnsavedEdits(t *testing.T) {
	session, _ := tempOverlaySession(t)
	session.SetLanguage("ja")
	testassert.True(t, session.ScopeDirty, "scope edit should be dirty")
	testassert.NoErr(t, session.SetTarget(config.TargetOverlay))
	session.SetLauncher("foreground")
	testassert.NoErr(t, session.SetTarget(config.TargetScope))
	testassert.Eq(t, session.Config.Language, "ja", "scope language lost")
	testassert.NoErr(t, session.SetTarget(config.TargetOverlay))
	testassert.Eq(t, session.Config.Launcher, "foreground", "overlay launcher lost")
	testassert.True(t, config.OverlayHas(session.overlayRaw, "launcher"), "overlay key missing after tab switch")
	testassert.False(t, config.OverlayHas(session.overlayRaw, "language"), "scope language copied into overlay")
}

func TestSessionExplicitEqualOverrideIsKept(t *testing.T) {
	session, path := tempProjectTabSession(t)
	session.SetLanguage("en")
	testassert.True(t, session.FieldOverridden("language"), "equal value must still be an override")
	saveSession(t, session)
	assertOverlayEq(t, mustReadOverlay(t, path), "en", "language")
}

func TestProjectTabSaveDoesNotWriteScopeFile(t *testing.T) {
	session, overlay := tempProjectTabSession(t)
	scopePath := os.Getenv(config.EnvConfig)
	before := testkit.ReadFile(t, scopePath)
	session.SetLanguage("ja")
	saveSession(t, session)
	testassert.Eq(t, testkit.ReadFile(t, scopePath), before, "project-tab save rewrote scope")
	assertOverlayEq(t, mustReadOverlay(t, overlay), "ja", "language")
}

func TestSaveAllDirtyWritesBothTabs(t *testing.T) {
	session, overlay := tempOverlaySession(t)
	session.SetLanguage("ja")
	testassert.NoErr(t, session.SetTarget(config.TargetOverlay))
	session.SetLauncher("foreground")
	testassert.NoErr(t, testassert.ErrOf(session.SaveAllDirty()))
	testassert.False(t, session.HasUnsaved(), "explicit save left a dirty tab")
	testassert.Eq(t, mustLoadScope(t, true).Language, "ja")
	raw := mustReadOverlay(t, overlay)
	assertOverlayEq(t, raw, "foreground", "launcher")
	testassert.NoKey(t, raw, "language", "scope language copied into overlay")
}

func TestGlobalAgentPathOverrideDoesNotTouchOverlay(t *testing.T) {
	session, _ := tempProjectTabSession(t)
	executable, err := os.Executable()
	testassert.NoErr(t, err)
	config.OverlaySet(session.overlayRaw, executable, "agents", "codex", "path")
	session.OverlayDirty = true
	testassert.True(t, session.FieldOverridden("agents", "codex", "path"), "overlay path missing")
	testassert.NoErr(t, session.SetTarget(config.TargetScope))
	session.NoteModelOverride(ModelField{Agent: "codex", field: "path"}, "")
	session.Config.Agents = nil
	saveSession(t, session)
	testassert.NoErr(t, session.SetTarget(config.TargetOverlay))
	testassert.True(t, session.FieldOverridden("agents", "codex", "path"), "scope save cleared the project overlay agents path")
}

func TestSaveScopePreservesCustomAgents(t *testing.T) {
	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))
	codexDir := filepath.Join(t.TempDir(), "codex-home")
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	cfg.Launcher = "herdr"
	cfg.Agents = map[string]config.AgentHostSettings{"codex": {ConfigDir: codexDir}}
	saveConfig(t, cfg)
	session := mustSession(t, mustLoadScope(t, true))
	session.SetLauncher("tmux")
	session.Config.Agents = map[string]config.AgentHostSettings{"codex": {ConfigDir: "/should-not-persist"}}
	saveSession(t, session)
	got := mustLoadScope(t, true)
	testassert.Eq(t, got.Launcher, "tmux")
	testassert.Eq(t, got.Agents["codex"].ConfigDir, codexDir, "agents clobbered: %+v", got.Agents)
}

func TestRestoreFlatReviewStageKeepsOtherScale(t *testing.T) {
	session, _ := tempProjectTabSession(t)
	session.overlayRaw["review_stages"] = map[string]any{"PM": "skip"}
	testassert.NoErr(t, session.RestoreInherit("review_stages", "large", "PMQA"))
	testassert.False(t, session.FieldOverridden("review_stages", "large", "PMQA"), "large PMQA still overridden: %#v", session.overlayRaw)
	testassert.True(t, session.FieldOverridden("review_stages", "small", "PMQA"), "small PMQA override lost: %#v", session.overlayRaw)
	large, err := config.ReviewStageFor(session.Config, "large", "PMQA")
	testassert.NoErr(t, err)
	small, err := config.ReviewStageFor(session.Config, "small", "PMQA")
	testassert.NoErr(t, err)
	testassert.Eq(t, large, "auto")
	testassert.Eq(t, small, "skip")
}

// A scope without tui needs a complete tui overlay: restoring one of its
// fields would leave a partial one, so the restore is refused and rolled back.
func TestRestoreInheritRollsBackAnInvalidResult(t *testing.T) {
	session, _ := tempOverlaySession(t)
	dropScopeSection(t, session, "tui")
	testassert.NoErr(t, session.SetTarget(config.TargetOverlay))
	doc, err := config.DocumentFromConfig(config.DefaultConfig())
	testassert.NoErr(t, err)
	tui := doc["tui"].(map[string]any)
	tui["theme"] = "dark"
	session.overlayRaw["tui"] = tui
	testassert.NoErr(t, session.rebuildOverlayConfig())
	testassert.Err(t, session.RestoreInherit("tui", "theme"), "restoring one field of a complete tui overlay over a scope without tui should fail")
	assertOverlayEq(t, session.overlayRaw, "dark", "tui", "theme")
}

func TestSetTargetRollsBackWhenOverlayInvalid(t *testing.T) {
	session, _ := tempOverlaySession(t)
	session.overlayRaw["review_stages"] = map[string]any{"large": map[string]any{"PMQA": "always"}}
	testassert.Err(t, session.SetTarget(config.TargetOverlay), "invalid overlay should keep the global tab")
	testassert.Eq(t, session.Target, config.TargetScope)
}

func TestFlatReviewStagesSaveDoesNotConflict(t *testing.T) {
	session, path := tempOverlaySession(t)
	flat := map[string]any{"review_stages": map[string]any{"PM": "skip"}}
	testassert.NoErr(t, testassert.ErrOf(config.SaveOverlayIfUnchanged(path, flat, map[string]any{})))
	testassert.NoErr(t, session.AttachOverlay(config.OverlayLocation{ProjectRoot: filepath.Dir(path), Path: path, Exists: true}, flat))
	testassert.NoErr(t, session.SetTarget(config.TargetOverlay))
	session.SetLauncher("foreground")
	saveSession(t, session)
}

func TestSaveAllDirtySetsWelcomeComplete(t *testing.T) {
	session, _ := tempOverlaySession(t)
	session.scopeConfig.WelcomeComplete = false
	session.Config.WelcomeComplete = false
	session.SetLanguage("ja")
	testassert.NoErr(t, testassert.ErrOf(session.SaveAllDirty()))
	testassert.True(t, mustLoadScope(t, true).WelcomeComplete, "scope save left welcome_complete false")
}

func TestUnsavedGlobalLauncherUpdatesProjectInherit(t *testing.T) {
	session, _ := tempOverlaySession(t)
	session.SetLauncher("foreground")
	testassert.NoErr(t, session.SetTarget(config.TargetOverlay))
	testassert.Eq(t, session.Config.Launcher, "foreground")
	testassert.False(t, config.OverlayHas(session.overlayRaw, "launcher"), "unsaved global launcher copied into overlay")
}

func TestReviewerSwitchOnOverlayBindsAgentDefaults(t *testing.T) {
	session, _ := tempProjectTabSession(t)
	session.overlayRaw["models"] = map[string]any{"review_roles": map[string]any{"PM": map[string]any{
		"model": "old", "large_model": "old-large",
	}}}
	session.SetReviewer("large", "PMQA", "claude")
	testassert.True(t, session.FieldOverridden("models", "review_roles", "PMQA", "large_model"), "switch did not replace large_model: %#v", session.overlayRaw)
	reviewer := config.ReviewerFor(session.Config, "large", "PMQA")
	model, effort := config.ReviewModelFor(session.Config, reviewer, "PMQA", "large")
	defaults := session.Config.Models.Review[reviewer]
	testassert.Eq(t, model, defaults["model"])
	testassert.Eq(t, effort, defaults["effort"])
	testassert.Eq(t, session.Config.Models.ReviewRoles["PMQA"]["large_agent"], reviewer)
	testassert.True(t, session.FieldOverridden("models", "review_roles", "PMQA", "model"), "switch must not clear unrelated shared model override")
}

func TestGlobalTUISyncUpdatesProjectInheritance(t *testing.T) {
	t.Run("theme and compact", func(t *testing.T) {
		session, _ := tempOverlaySession(t)
		value := session.Config.TUI
		value.Theme = "dark"
		value.Compact = true
		session.SyncTUI(value, true)
		testassert.NoErr(t, session.SetTarget(config.TargetOverlay))
		testassert.Eq(t, session.Config.TUI.Theme, "dark")
		testassert.True(t, session.Config.TUI.Compact)
		session.SetTUIField("theme", "light")
		testassert.NoErr(t, session.RestoreInherit("tui", "theme"))
		testassert.Eq(t, session.Config.TUI.Theme, "dark", "restore kept old global theme")
	})

	t.Run("auto variant themes", func(t *testing.T) {
		session, _ := tempOverlaySession(t)
		value := session.Config.TUI
		value.ThemeLight = "slate-light"
		value.ThemeDark = "dusk"
		session.SyncTUI(value, true)
		value.Columns = 4
		session.SyncTUI(value, true)
		testassert.NoErr(t, session.SetTarget(config.TargetOverlay))
		testassert.Eq(t, session.Config.TUI.ThemeLight, "slate-light")
		testassert.Eq(t, session.Config.TUI.ThemeDark, "dusk")
	})
}

func TestSetTUIFieldCreatesSparseOverlay(t *testing.T) {
	for _, tc := range []struct {
		name      string
		field     string
		value     any
		check     func(*testing.T, config.TUI)
		untouched []string
	}{
		{"compact", "compact", true, func(t *testing.T, tui config.TUI) { testassert.True(t, tui.Compact) }, []string{"columns"}},
		{"theme_dark", "theme_dark", "tide", func(t *testing.T, tui config.TUI) { testassert.Eq(t, tui.ThemeDark, "tide") }, []string{"theme_light", "theme"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			session, _ := tempProjectTabSession(t)
			testassert.NoErr(t, session.SetTUIField(tc.field, tc.value))
			tc.check(t, session.Config.TUI)
			testassert.True(t, session.FieldOverridden("tui", tc.field))
			for _, other := range tc.untouched {
				testassert.False(t, session.FieldOverridden("tui", other), "edit copied unrelated TUI field %s", other)
			}
		})
	}
}

func TestInvalidOverlayEditRemainsDirtyAndCannotSave(t *testing.T) {
	session, path := tempProjectTabSession(t)
	dropScopeSection(t, session, "tui")
	testassert.Err(t, session.SetTUIField("theme", "dark"), "missing merge error")
	testassert.True(t, session.OverlayDirty)
	testassert.Eq(t, session.Config.TUI.Theme, "dark")
	testassert.True(t, session.FieldOverridden("tui", "theme"))
	testassert.Err(t, testassert.ErrOf(session.Save()), "invalid edit reported saved")
	assertNotExists(t, path, "invalid edit created overlay")
	testassert.True(t, session.OverlayDirty, "failed save cleared dirty state")
	testassert.NoErr(t, session.RestoreInherit("tui", "theme"))
	saveSession(t, session)
}

func TestInvalidOverlayDraftRestoresFieldsAcrossTabs(t *testing.T) {
	session, path := tempOverlaySession(t)
	dropScopeSection(t, session, "tui")
	testassert.NoErr(t, session.SetTarget(config.TargetOverlay))
	inherited := session.Config.TUI
	testassert.Err(t, session.SetTUIField("theme", "dark"), "expected incomplete section error")
	testassert.Err(t, session.SetTUIField("refresh", 17), "expected second incomplete section error")
	testassert.NoErr(t, session.SetTarget(config.TargetScope))
	session.SetLauncher("foreground")
	testassert.NoErr(t, session.SetTarget(config.TargetOverlay), "cannot reopen invalid draft")
	testassert.Eq(t, session.Config.Launcher, "foreground")
	testassert.False(t, session.FieldOverridden("launcher"))
	testassert.Eq(t, session.Config.TUI.Refresh, 17)
	testassert.Eq(t, session.Config.TUI.Theme, "dark")
	testassert.NoErr(t, session.RestoreInherit("tui", "theme"))
	testassert.False(t, session.FieldOverridden("tui", "theme"))
	testassert.Eq(t, session.Config.TUI.Theme, inherited.Theme)
	testassert.True(t, session.FieldOverridden("tui", "refresh"))
	testassert.Eq(t, session.Config.TUI.Refresh, 17)
	testassert.Err(t, testassert.ErrOf(session.Save()), "partial restoration made invalid draft saveable")
	testassert.NoErr(t, session.RestoreInherit("tui", "refresh"))
	testassert.Eq(t, session.Config.TUI, inherited)
	testassert.False(t, session.overlayDraft)
	saveSession(t, session)
	assertNotExists(t, path, "restoring all draft edits created an overlay")
}

func TestDraftProjectionPreservesExplicitLanguage(t *testing.T) {
	session, _ := tempOverlaySession(t)
	dropScopeSection(t, session, "tui")
	testassert.NoErr(t, session.SetTarget(config.TargetOverlay))
	session.SetLanguage("ja")
	testassert.Err(t, session.SetTUIField("theme", "dark"), "expected invalid TUI draft")
	testassert.NoErr(t, session.SetTarget(config.TargetScope))
	session.SetLauncher("foreground")
	testassert.NoErr(t, session.SetTarget(config.TargetOverlay))
	testassert.Eq(t, session.Config.Language, "ja")
	testassert.True(t, session.FieldOverridden("language"))
	testassert.Eq(t, session.Config.Launcher, "foreground")
	testassert.False(t, session.FieldOverridden("launcher"))
	testassert.Eq(t, session.Config.TUI.Theme, "dark")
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
	testassert.Eq(t, entry["large_model"], "claude-model")
	testassert.Eq(t, entry["large_effort"], "high")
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
			session, path := tempOverlaySession(t)
			loc := config.OverlayLocation{ProjectRoot: filepath.Dir(path), Path: path}
			testassert.NoErr(t, session.AttachOverlay(loc, tc.raw))
			before := config.CloneOverlay(session.overlayRaw)
			testassert.NoErr(t, session.PreferProjectTabIfPresent())
			testassert.Eq(t, session.Target, tc.want)
			if tc.want == config.TargetScope {
				testassert.True(t, reflect.DeepEqual(before, session.overlayRaw), "overlayRaw changed: %#v -> %#v", before, session.overlayRaw)
			}
		})
	}
}

func TestChatOverlayOverridesAndRestore(t *testing.T) {
	t.Run("set chat agent writes only chat_agent", func(t *testing.T) {
		session, _ := tempProjectTabSession(t)
		next := "claude"
		if session.Config.ChatAgent == next {
			next = "grok"
		}
		session.SetChatAgent(next)
		testassert.Eq(t, session.Config.ChatAgent, next)
		testassert.True(t, session.FieldOverridden("chat_agent"), "chat_agent was not written")
		testassert.False(t, config.OverlayHas(session.overlayRaw, "models", "chat"), "switching agent wrote models.chat: %#v", session.overlayRaw)
	})

	t.Run("chat model edit pins chat_agent", func(t *testing.T) {
		session, _ := tempProjectTabSession(t)
		fields := session.ChatModelFieldsFor()
		testassert.NotEq(t, len(fields), 0, "no chat model fields")
		testassert.False(t, session.FieldOverridden("chat_agent"), "chat_agent already overridden")
		session.NoteModelOverride(fields[0], "project-chat-model")
		testassert.True(t, session.FieldOverridden("chat_agent"), "model edit did not pin chat_agent")
		testassert.True(t, session.FieldOverridden("models", "chat", fields[0].Agent, "model"), "chat model overlay missing")
	})

	t.Run("restore chat field and section", func(t *testing.T) {
		session, _ := tempProjectTabSession(t)
		scopeAgent := session.Config.ChatAgent
		session.SetChatAgent("claude")
		fields := session.ChatModelFieldsFor()
		session.NoteModelOverride(fields[0], "overlay-only")
		testassert.NoErr(t, session.RestoreInherit("models", "chat", fields[0].Agent, "model"))
		testassert.False(t, session.FieldOverridden("models", "chat", fields[0].Agent, "model"), "single field restore left the overlay key")
		testassert.True(t, session.FieldOverridden("chat_agent"), "single field restore cleared chat_agent")
		testassert.NoErr(t, session.RestoreSection("execution"))
		testassert.False(t, session.FieldOverridden("chat_agent") || config.OverlayHas(session.overlayRaw, "models", "chat"), "section restore left chat overrides: %#v", session.overlayRaw)
		testassert.Eq(t, session.Config.ChatAgent, scopeAgent)
	})
}

func TestCursorChatFieldsOmitEffort(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	cfg.ChatAgent = "cursor"
	fields := mustSession(t, cfg).ChatModelFieldsFor()
	testassert.Len(t, fields, 1)
	testassert.Eq(t, fields[0].FieldName(), "model")
	testassert.Eq(t, fields[0].Kind(), "chat")
}

func TestGlobalChatAgentSwitchWithoutAnEntryUsesTheBuiltinDefault(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	cfg.ChatAgent = "codex"
	cfg.Models.Chat = map[string]map[string]string{"codex": {"model": "codex-chat", "effort": "high"}}
	cfg.Models.Kanban["claude"]["hard_model"] = "custom-claude-hard"
	cfg.Models.Kanban["claude"]["hard_effort"] = "high"
	session := mustSession(t, cfg)
	// Without a switch, Chat on claude would run the hard execution values.
	unswitched := config.Clone(session.Config)
	unswitched.ChatAgent = "claude"
	got := config.ChatSettingsFor(unswitched)
	testassert.Eq(t, got.Model, "custom-claude-hard")
	testassert.Eq(t, got.Effort, "high")
	session.SetChatAgent("claude")
	want := config.DefaultModels().Chat["claude"]
	got = config.ChatSettingsFor(session.Config)
	testassert.Eq(t, got.Agent, "claude")
	testassert.Eq(t, got.Model, want["model"])
	testassert.Eq(t, got.Effort, want["effort"])
	fields := session.ChatModelFieldsFor()
	testassert.NotEq(t, len(fields), 0, "no chat model fields after agent switch")
	testassert.Eq(t, fields[0].Value(), want["model"])
}

func TestAdvanceLanguageKeepsDirtyTabBaseline(t *testing.T) {
	session, _ := tempOverlaySession(t)
	t.Cleanup(func() { config.BindConfigLanguage(nil) })
	base := session.CaptureLanguage()
	session.SetLanguage("ja")
	testassert.NoErr(t, session.SetTarget(config.TargetOverlay))
	session.SetLanguage("cn")
	saveSession(t, session)
	testassert.True(t, session.ScopeDirty && !session.OverlayDirty, "setup: scope dirty=%v overlay dirty=%v", session.ScopeDirty, session.OverlayDirty)

	base = session.AdvanceLanguage(base)
	testassert.NoErr(t, session.RestoreLanguage(base))
	testassert.Eq(t, session.Config.Language, "cn")
	testassert.True(t, session.FieldOverridden("language"))
	testassert.NoErr(t, session.SetTarget(config.TargetScope))
	testassert.Eq(t, session.Config.Language, "en")
}

func TestReviewModeIsHostConfigurationOnBothTabs(t *testing.T) {
	session, overlay := tempOverlaySession(t)
	session.AttachPolicy(serverPolicy(2))
	session.SetReviewMode("large", config.ReviewModeCombined)
	testassert.False(t, session.PolicyDirty())
	testassert.True(t, session.ScopeDirty)
	testassert.Eq(t, session.PolicyLabel("review_mode", "large"), "", "review_mode carries a policy label")
	saveSession(t, session)
	saved := mustLoadScope(t, true)
	testassert.Eq(t, config.ReviewModeFor(saved, "large"), config.ReviewModeCombined)
	testassert.Eq(t, config.ReviewModeFor(saved, "small"), config.ReviewModeSeparate)
	testassert.NoErr(t, session.SetTarget(config.TargetOverlay))
	session.SetReviewMode("small", config.ReviewModeCombined)
	testassert.False(t, session.PolicyDirty())
	testassert.True(t, session.OverlayDirty)
	testassert.True(t, session.FieldOverridden("review_mode", "small"))
	testassert.True(t, session.SectionHasOverrides("review"), "the review page does not own the review_mode override")
	saveSession(t, session)
	data := testkit.ReadFile(t, overlay)
	testassert.Contains(t, data, `"review_mode"`)
	testassert.Contains(t, data, `"combined"`)
}
