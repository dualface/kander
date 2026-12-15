package config

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

func TestDeepMergeObjectsScalarsAndArrays(t *testing.T) {
	base := map[string]any{
		"kanban_agent": "codex",
		"review_stages": map[string]any{
			"large": map[string]any{"PM": "auto", "QA": "auto"},
			"small": map[string]any{"PM": "auto", "QA": "skip"},
		},
		"agents": map[string]any{"helper": map[string]any{"args": []any{"old", "keep"}}},
	}
	overlay := map[string]any{
		"kanban_agent":  "claude",
		"review_stages": map[string]any{"large": map[string]any{"PM": "required"}},
		"agents":        map[string]any{"helper": map[string]any{"args": []any{"new"}}},
	}
	merged := deepMerge(base, overlay)
	testassert.Eq(t, merged["kanban_agent"], any("claude"), "scalar replace")
	stages := merged["review_stages"].(map[string]any)
	large, small := stages["large"].(map[string]any), stages["small"].(map[string]any)
	testassert.False(t, large["PM"] != "required" || large["QA"] != "auto", "nested object merge: %#v", large)
	testassert.False(t, small["PM"] != "auto" || small["QA"] != "skip", "untouched nested object: %#v", small)
	args := merged["agents"].(map[string]any)["helper"].(map[string]any)["args"].([]any)
	testassert.DeepEq(t, args, []any{"new"}, "array replace")
	testassert.Eq(t, base["kanban_agent"], any("codex"), "deepMerge must not mutate the base map")
	full := deepMerge(minimalPayload(nil), map[string]any{
		"kanban_agent":  "claude",
		"review_stages": map[string]any{"large": map[string]any{"PM": "required"}},
	})
	testassert.NoErr(t, testassert.ErrOf(Validate(full)), "merged payload must validate")
}

func TestOverlayPathGitAndNonGitLookup(t *testing.T) {
	r := setupRepoScope(t)
	writeJSONFile(t, r.overlay, map[string]any{"kanban_agent": "claude"})
	subdir := filepath.Join(r.main, "internal", "pkg")
	testassert.NoErr(t, os.MkdirAll(subdir, 0o755))
	worktree := filepath.Join(r.root, "task-wt")
	runGit(t, r.main, "worktree", "add", "-q", worktree)

	for _, dir := range []string{r.main, subdir, worktree} {
		t.Chdir(dir)
		got, err := OverlayPath("")
		testassert.NoErr(t, err, "%s", dir)
		assertSameRealPath(t, got, r.overlay)
		testassert.Eq(t, mustLoad(t, true).KanbanAgent, "claude", "%s merged agent", dir)
		testassert.Eq(t, mustLoadScope(t, true).KanbanAgent, "codex", "scope agent leaked overlay")
	}
	testassert.NoErr(t, os.Remove(r.overlay))
	t.Chdir(r.main)
	testassert.Eq(t, mustLoad(t, true).KanbanAgent, "codex", "after delete want scope agent")

	nongit := filepath.Join(r.root, "plain", "nested")
	testassert.NoErr(t, os.MkdirAll(nongit, 0o755))
	plainOverlay := filepath.Join(r.root, "plain", OverlayFilename)
	writeJSONFile(t, plainOverlay, map[string]any{"kanban_agent": "grok"})
	t.Chdir(nongit)
	got, err := OverlayPath("")
	testassert.NoErr(t, err)
	assertSameRealPath(t, got, plainOverlay)
	testassert.Eq(t, mustLoad(t, true).KanbanAgent, "grok", "non-git walk agent")
}

func TestLoadMergesNormalizedFlatReviewStages(t *testing.T) {
	t.Run("flat scope", func(t *testing.T) {
		r := setupRepo(t)
		writeJSONFile(t, r.scope, minimalPayload(map[string]any{
			"review_stages": map[string]any{"PM": "auto", "QA": "skip", "CSA": "auto", "Hacker": "auto"},
		}))
		writeJSONFile(t, r.overlay, map[string]any{"review_stages": map[string]any{"large": map[string]any{"PM": "required"}}})
		cfg := mustLoad(t, false)
		testassert.Eq(t, cfg.ReviewStages["large"]["PMQA"], "required", "overlay large.PMQA")
		testassert.Eq(t, cfg.ReviewStages["small"]["PMQA"], "auto", "small.PMQA should stay normalized scope value")
	})
	t.Run("flat overlay", func(t *testing.T) {
		r := setupRepoScope(t)
		writeJSONFile(t, r.overlay, map[string]any{"review_stages": map[string]any{"PM": "required"}})
		cfg := mustLoad(t, false)
		testassert.Eq(t, cfg.ReviewStages["large"]["PMQA"], "required")
		testassert.Eq(t, cfg.ReviewStages["small"]["PMQA"], "required")
		for _, scale := range TaskScales {
			testassert.Eq(t, cfg.ReviewStages[scale]["Security"], "auto", "%s.Security", scale)
		}
		scopeCfg := mustLoadScope(t, false)
		testassert.Eq(t, scopeCfg.ReviewStages["large"]["PMQA"], "auto")
		testassert.Eq(t, scopeCfg.ReviewStages["small"]["PMQA"], "auto")
	})
}

func TestOverlayRejectsForbiddenUnknownInvalidAndUnsafeFiles(t *testing.T) {
	r := setupRepoScope(t)
	for _, tc := range []struct {
		key     string
		payload map[string]any
	}{
		{"schema_version", map[string]any{"schema_version": 1, "kanban_agent": "claude"}},
		{"welcome_complete", map[string]any{"welcome_complete": true}},
	} {
		writeJSONFile(t, r.overlay, tc.payload)
		err := testassert.ErrOf(Load(true))
		testassert.ErrContains(t, err, r.overlay, "forbidden %s", tc.key)
		testassert.ErrContains(t, err, tc.key, "forbidden %s", tc.key)
	}

	writeJSONFile(t, r.overlay, map[string]any{"retired_feature": true})
	testassert.NoErr(t, testassert.ErrOf(Load(true)), "unknown overlay key must not fail the load")

	testkit.WriteFile(t, r.overlay, "{")
	testassert.ErrContains(t, testassert.ErrOf(Load(true)), r.overlay, "invalid json")
	testassert.NoErr(t, os.Remove(r.overlay))
	testassert.NoErr(t, os.Mkdir(r.overlay, 0o755))
	testassert.ErrContains(t, testassert.ErrOf(OverlayPath("")), r.overlay, "directory overlay")
	testassert.NoErr(t, os.Remove(r.overlay))

	if runtime.GOOS == "windows" {
		return
	}
	target := filepath.Join(r.main, "target.json")
	writeJSONFile(t, target, map[string]any{"kanban_agent": "claude"})
	testassert.NoErr(t, os.Symlink(target, r.overlay))
	testassert.ErrContains(t, testassert.ErrOf(OverlayPath("")), r.overlay, "symlink overlay")
}

func TestWritesDoNotCopyOverlayValuesIntoScope(t *testing.T) {
	r := setupRepoScope(t)
	originalOverlay := string(writeJSONFile(t, r.overlay, map[string]any{"kanban_agent": "claude"}))

	assertIsolated := func(t *testing.T) {
		t.Helper()
		testassert.Eq(t, testkit.ReadFile(t, r.overlay), originalOverlay, "overlay bytes changed")
		testassert.NotEq(t, mustLoadScope(t, true).KanbanAgent, "claude", "overlay-only kanban_agent written back into scope")
		testassert.Eq(t, mustLoad(t, true).KanbanAgent, "claude", "runtime merge lost overlay")
	}

	scopeCfg := mustLoadScope(t, true)
	scopeCfg.Language = "ja"
	testassert.NoErr(t, testassert.ErrOf(Save(scopeCfg)))
	assertIsolated(t)
	testassert.NoErr(t, testassert.ErrOf(Update(func(cfg *Config) error {
		cfg.Launcher = "foreground"
		return nil
	})))
	assertIsolated(t)

	baseline := mustLoadScope(t, true)
	edited := Clone(baseline)
	edited.TUI.Theme = "dark"
	testassert.NoErr(t, testassert.ErrOf(SaveIfUnchanged(edited, baseline)))
	assertIsolated(t)
}

func TestRepairLeavesOverlayBytesAndValuesOutOfScope(t *testing.T) {
	r := setupRepo(t)
	testkit.WriteFile(t, r.scope, `{
		"schema_version": 999, "welcome_complete": true, "kanban_agent": "codex",
		"launcher": "foreground", "language": "en",
		"reviewers": {"PM":"codex","QA":"bad","CSA":"codex","Hacker":"codex"}
	}`)
	originalOverlay := string(writeJSONFile(t, r.overlay, map[string]any{"kanban_agent": "claude", "language": "ja"}))

	cfg, result := mustRepair(t)
	testassert.True(t, result.Changed, "expected a repaired scope file")
	testassert.Eq(t, cfg.KanbanAgent, "codex", "repair used overlay agent")
	testassert.Eq(t, cfg.Language, "en", "repair used overlay language")
	testassert.Eq(t, testkit.ReadFile(t, r.overlay), originalOverlay, "repair changed overlay bytes")
	scopeCfg := mustLoadScope(t, false)
	testassert.NotEq(t, scopeCfg.KanbanAgent, "claude", "repaired scope contains overlay agent")
	testassert.NotEq(t, scopeCfg.Language, "ja", "repaired scope contains overlay language")
}

func TestConfiguredLanguageUsesOverlay(t *testing.T) {
	r := setupRepo(t)
	writeJSONFile(t, r.scope, minimalPayload(map[string]any{"welcome_complete": true, "language": "en"}))
	testassert.Eq(t, ConfiguredLanguage(), "en", "scope language")
	writeJSONFile(t, r.overlay, map[string]any{"language": "ja"})
	testassert.Eq(t, ConfiguredLanguage(), "ja", "overlay language")
	testassert.Eq(t, ConfiguredScopeLanguage(), "en", "scope language accessor")
	testassert.Eq(t, mustLoadScope(t, true).Language, "en", "overlay language written back to scope")
}

func TestApplyOverlayMergesLanguageWithoutMutatingScope(t *testing.T) {
	scope := completeDefaultConfig()
	scope.Language = "en"
	scope.KanbanAgent = "codex"
	merged := mustApplyOverlay(t, scope, map[string]any{"language": "ja", "kanban_agent": "claude"})
	testassert.Eq(t, merged.Language, "ja")
	testassert.Eq(t, merged.KanbanAgent, "claude")
	testassert.Eq(t, scope.Language, "en", "scope mutated")
	testassert.Eq(t, scope.KanbanAgent, "codex", "scope mutated")
	cloned := mustApplyOverlay(t, scope, nil)
	testassert.Eq(t, cloned.Language, "en")
	testassert.NotEq(t, cloned, scope, "nil overlay should clone the scope")
}

func TestFormatConfigLinesIncludesOverlayPath(t *testing.T) {
	r := setupRepoScope(t)
	writeJSONFile(t, r.overlay, map[string]any{"kanban_agent": "claude"})
	joined := mustFormatLines(t, mustLoad(t, true))
	testassert.Contains(t, joined, Text("config.overlay_file")+": ")
	testassert.Contains(t, joined, r.overlay)
}

// After KeepEmptyOverlay, reads leave an empty overlay and take no lock: a run that promised to
// write nothing only reads the configuration.
func TestKeepEmptyOverlayLeavesItInPlace(t *testing.T) {
	r := setupRepoScope(t)
	writeJSONFile(t, r.overlay, map[string]any{})
	t.Cleanup(KeepEmptyOverlay())
	before, err := os.ReadDir(r.root)
	testassert.NoErr(t, err)
	testassert.NoErr(t, testassert.ErrOf(Load(false)))
	BindEffectiveLanguage()
	testassert.NoErr(t, testassert.ErrOf(os.Stat(r.overlay)), "the empty overlay was removed")
	after, err := os.ReadDir(r.root)
	testassert.NoErr(t, err)
	testassert.Len(t, after, len(before), "a read left a file beside the scope config")
}

func TestLoadDeletesEmptyOverlay(t *testing.T) {
	r := setupRepoScope(t)
	writeJSONFile(t, r.overlay, map[string]any{})
	testassert.NoErr(t, testassert.ErrOf(Load(false)))
	assertNotExist(t, r.overlay, "empty overlay object must be deleted on load")

	testkit.WriteFile(t, r.overlay, " \n")
	testassert.NoErr(t, testassert.ErrOf(Load(false)))
	assertNotExist(t, r.overlay, "whitespace-only overlay must be deleted on load")

	writeJSONFile(t, r.overlay, map[string]any{"language": "ja"})
	testassert.Eq(t, mustLoad(t, false).Language, "ja", "non-empty overlay override lost")
	testassert.NoErr(t, testassert.ErrOf(os.Stat(r.overlay)), "non-empty overlay must be kept")
}

func TestOptionsTargetsAreScopeAndOverlay(t *testing.T) {
	testassert.DeepEq(t, OptionsTargets(), []string{TargetScope, TargetOverlay})
}

func TestOverlayHasTreatsFalseEmptyAndEqualAsOverride(t *testing.T) {
	overlay := map[string]any{
		"tui":    map[string]any{"single": false, "theme": ""},
		"rules":  map[string]any{"code": false},
		"agents": map[string]any{"helper": map[string]any{"args": []any{}}},
	}
	testassert.True(t, OverlayHas(overlay, "tui", "single"), "false must be an explicit override")
	testassert.True(t, OverlayHas(overlay, "tui", "theme"), "empty string must be an explicit override")
	testassert.True(t, OverlayHas(overlay, "rules", "code"), "false rule must be an explicit override")
	testassert.True(t, OverlayHas(overlay, "agents", "helper", "args"), "empty array must be an explicit override")
	testassert.False(t, OverlayHas(overlay, "language"), "missing key is inherit")
	testassert.False(t, OverlayHas(overlay, "tui", "columns"), "missing nested key is inherit")
}

func TestOverlaySetAndDeletePruneEmptyParents(t *testing.T) {
	overlay := map[string]any{"language": "ja"}
	OverlaySet(overlay, "dark", "tui", "theme")
	OverlaySet(overlay, 3, "tui", "columns")
	testassert.True(t, OverlayHas(overlay, "tui", "theme"))
	testassert.True(t, OverlayHas(overlay, "tui", "columns"))
	OverlayDelete(overlay, "tui", "theme")
	testassert.False(t, OverlayHas(overlay, "tui", "theme"))
	testassert.True(t, OverlayHas(overlay, "tui", "columns"))
	testassert.True(t, OverlayHas(overlay, "language"), "unrelated key was removed")
	OverlayDelete(overlay, "tui", "columns")
	testassert.False(t, OverlayHas(overlay, "tui"), "empty tui parent should be pruned")
	testassert.True(t, OverlayHas(overlay, "language"), "language should remain")
}

func TestResolveOverlayLocationGitWorktreeAndNonGit(t *testing.T) {
	r := setupRepo(t)
	subdir := filepath.Join(r.main, "internal", "pkg")
	testassert.NoErr(t, os.MkdirAll(subdir, 0o755))
	worktree := filepath.Join(r.root, "task-wt")
	runGit(t, r.main, "worktree", "add", "-q", worktree)

	for _, dir := range []string{r.main, subdir, worktree} {
		loc, err := ResolveOverlayLocation(dir)
		testassert.NoErr(t, err, "%s", dir)
		assertSameRealPath(t, loc.ProjectRoot, r.main)
		assertSameRealPath(t, loc.Path, r.overlay)
		testassert.False(t, loc.Exists, "%s: missing overlay should not exist yet", dir)
	}

	writeJSONFile(t, r.overlay, map[string]any{"kanban_agent": "claude"})
	loc, err := ResolveOverlayLocation(worktree)
	testassert.NoErr(t, err)
	testassert.True(t, loc.Exists, "existing overlay should be reported")

	plain := filepath.Join(r.root, "plain", "nested")
	testassert.NoErr(t, os.MkdirAll(plain, 0o755))
	loc, err = ResolveOverlayLocation(plain)
	testassert.NoErr(t, err)
	assertSameRealPath(t, loc.ProjectRoot, plain)
	assertSameRealPath(t, loc.Path, filepath.Join(plain, OverlayFilename))
	testassert.False(t, loc.Exists, "non-git create target must not claim the file exists")

	existing := filepath.Join(r.root, "plain", OverlayFilename)
	writeJSONFile(t, existing, map[string]any{"language": "ja"})
	loc, err = ResolveOverlayLocation(plain)
	testassert.NoErr(t, err)
	assertSameRealPath(t, loc.Path, existing)
	testassert.True(t, loc.Exists, "walk-up should reuse the existing overlay")
}

func TestSaveOverlayCreatesSparseFileAndDeletesWhenEmpty(t *testing.T) {
	r := setupRepoScope(t)
	assertNotExist(t, r.overlay, "overlay should not exist before first override")
	saved, err := SaveOverlayIfUnchanged(r.overlay, map[string]any{}, map[string]any{})
	testassert.NoErr(t, err)
	testassert.Eq(t, saved, r.overlay, "empty save path")
	assertNotExist(t, r.overlay, "empty overlay must not create a file")

	overlay := map[string]any{"language": "ja", "tui": map[string]any{"theme": "dark"}}
	testassert.NoErr(t, testassert.ErrOf(SaveOverlayIfUnchanged(r.overlay, overlay, map[string]any{})))
	assertNotExist(t, r.overlay+".lock", "overlay save left a lock sidecar in the project root")
	raw := mustReadOverlay(t, r.overlay)
	testassert.Eq(t, raw["language"], any("ja"))
	testassert.NoKey(t, raw, "kanban_agent", "save copied an inherited key")
	testassert.NoKey(t, raw, "schema_version", "save wrote forbidden key")
	testassert.Nil(t, raw["welcome_complete"], "save wrote forbidden key")

	scopeCfg := mustLoadScope(t, true)
	testassert.NotEq(t, scopeCfg.Language, "ja", "overlay leaked into scope")
	testassert.NotEq(t, scopeCfg.TUI.Theme, "dark", "overlay leaked into scope")
	merged := mustLoad(t, true)
	testassert.Eq(t, merged.Language, "ja")
	testassert.Eq(t, merged.TUI.Theme, "dark")

	testassert.NoErr(t, testassert.ErrOf(SaveOverlayIfUnchanged(r.overlay, map[string]any{}, overlay)))
	assertNotExist(t, r.overlay, "restoring every key should delete the overlay file")
}

func TestSaveOverlayRejectsConflictAndInvalidMerge(t *testing.T) {
	r := setupRepoScope(t)
	testassert.Err(t, testassert.ErrOf(SaveOverlayIfUnchanged(r.overlay, map[string]any{"welcome_complete": true}, map[string]any{})), "forbidden key must fail before write")
	assertNotExist(t, r.overlay, "failed save created a file")

	first := map[string]any{"language": "ja"}
	testassert.NoErr(t, testassert.ErrOf(SaveOverlayIfUnchanged(r.overlay, first, map[string]any{})))
	testassert.Err(t, testassert.ErrOf(SaveOverlayIfUnchanged(r.overlay, map[string]any{"language": "en"}, map[string]any{})), "stale baseline should conflict")
	onDisk := testkit.ReadJSON[map[string]any](t, r.overlay)
	testassert.Eq(t, onDisk["language"], any("ja"), "conflict overwrote disk")
}

func TestSaveOverlayIgnoresKANDERConfigPath(t *testing.T) {
	r := setupRepo(t)
	scope := filepath.Join(r.root, "alt-config.json")
	writeScopeFile(t, scope)
	testassert.NoErr(t, testassert.ErrOf(SaveOverlayIfUnchanged(r.overlay, map[string]any{"launcher": "foreground"}, map[string]any{})))
	testassert.NoErr(t, testassert.ErrOf(os.Stat(scope)))
	testassert.NotEq(t, mustLoadScope(t, true).Launcher, "foreground", "overlay save rewrote KANDER_CONFIG")
	testassert.Eq(t, mustReadOverlay(t, r.overlay)["launcher"], any("foreground"))
}

func TestMergeScopeAndOverlayKeepsExplicitEqualOverride(t *testing.T) {
	scope := completeDefaultConfig()
	scope.Language = "en"
	overlay := map[string]any{"language": "en"}
	merged, err := MergeScopeAndOverlay(scope, overlay)
	testassert.NoErr(t, err)
	testassert.Eq(t, merged.Language, "en")
	testassert.True(t, OverlayHas(overlay, "language"), "explicit equal value must stay an override")
}

func TestSaveOverlayRejectsPartialTUIOnLegacyScope(t *testing.T) {
	r := setupRepo(t)
	raw := mustDocument(t, completeDefaultConfig())
	delete(raw, "tui")
	writeJSONFile(t, r.scope, raw)

	testassert.Err(t, testassert.ErrOf(SaveOverlayIfUnchanged(r.overlay, map[string]any{"tui": map[string]any{"theme": "dark"}}, map[string]any{})), "partial tui overlay must fail against a scope that omits tui")
	assertNotExist(t, r.overlay, "failed save created a file")
	testassert.NoErr(t, testassert.ErrOf(LoadScope(true)), "legacy scope without tui should still load")
}

func TestOverlayHasCustomization(t *testing.T) {
	cases := []struct {
		name    string
		overlay map[string]any
		want    bool
	}{
		{"nil", nil, false},
		{"empty", map[string]any{}, false},
		{"project only", map[string]any{"project": map[string]any{"name": "x"}}, false},
		{"server and project", map[string]any{"server": map[string]any{"url": "http://127.0.0.1:7878"}, "project": map[string]any{"name": "x"}}, false},
		{"binding and retired rules", map[string]any{"project": map[string]any{"name": "x"}, "rules": map[string]any{"code": false}}, false},
		{"binding and retired install_rules", map[string]any{"project": map[string]any{"name": "x"}, "install_rules": true}, false},
		{"retired agent field only", map[string]any{"project": map[string]any{"name": "x"}, "agents": map[string]any{"helper": map[string]any{"install_rules": true}}}, false},
		{"binding and empty agents", map[string]any{"project": map[string]any{"name": "x"}, "agents": map[string]any{}}, false},
		{"kanban_agents", map[string]any{"project": map[string]any{"name": "x"}, "kanban_agents": map[string]any{"large": "codex"}}, true},
		{"models", map[string]any{"project": map[string]any{"name": "x"}, "models": map[string]any{"kanban": map[string]any{}}}, true},
		{"review_stages", map[string]any{"project": map[string]any{"name": "x"}, "review_stages": map[string]any{"large": map[string]any{"PMQA": "skip"}}}, true},
		{"agent with real field", map[string]any{"agents": map[string]any{"helper": map[string]any{"path": "helper", "install_rules": true}}}, true},
		{"customization without binding", map[string]any{"language": "ja"}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			before := CloneOverlay(tc.overlay)
			testassert.Eq(t, OverlayHasCustomization(tc.overlay), tc.want)
			testassert.True(t, overlayMapsEqual(before, CloneOverlay(tc.overlay)), "overlay modified: %#v", tc.overlay)
		})
	}
}
