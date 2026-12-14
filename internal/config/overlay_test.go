package config

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

func writeJSONFile(t *testing.T, path string, payload any) []byte {
	t.Helper()
	testkit.WriteConfig(t, path, payload)
	return []byte(testkit.ReadFile(t, path))
}

func writeScopeFile(t *testing.T, path string) *Config {
	t.Helper()
	t.Setenv(EnvConfig, path)
	cfg := DefaultConfig()
	cfg.WelcomeComplete = true
	testassert.NoErr(t, testassert.ErrOf(Save(cfg)))
	return cfg
}

func TestDeepMergeObjectsScalarsAndArrays(t *testing.T) {
	base := map[string]any{
		"kanban_agent": "codex",
		"review_stages": map[string]any{
			"large": map[string]any{"PM": "auto", "QA": "auto"},
			"small": map[string]any{"PM": "auto", "QA": "skip"},
		},
		"agents": map[string]any{
			"helper": map[string]any{"args": []any{"old", "keep"}},
		},
	}
	overlay := map[string]any{
		"kanban_agent": "claude",
		"review_stages": map[string]any{
			"large": map[string]any{"PM": "required"},
		},
		"agents": map[string]any{
			"helper": map[string]any{"args": []any{"new"}},
		},
	}
	merged := deepMerge(base, overlay)
	if merged["kanban_agent"] != "claude" {
		t.Fatalf("scalar replace: %v", merged["kanban_agent"])
	}
	stages := merged["review_stages"].(map[string]any)
	large := stages["large"].(map[string]any)
	small := stages["small"].(map[string]any)
	testassert.False(t, large["PM"] != "required" || large["QA"] != "auto", "nested object merge: %#v", large)
	testassert.False(t, small["PM"] != "auto" || small["QA"] != "skip", "untouched nested object: %#v", small)
	args := merged["agents"].(map[string]any)["helper"].(map[string]any)["args"].([]any)
	testassert.False(t, len(args) != 1 || args[0] != "new", "array replace: %#v", args)
	testassert.Eq(t, base["kanban_agent"], "codex", "deepMerge must not mutate the base map")
	full := deepMerge(minimalPayload(nil), map[string]any{
		"kanban_agent": "claude",
		"review_stages": map[string]any{
			"large": map[string]any{"PM": "required"},
		},
	})
	testassert.NoErr(t, testassert.ErrOf(Validate(full)), "merged payload must validate")
}

func TestOverlayPathGitAndNonGitLookup(t *testing.T) {
	setupHome(t)
	root := t.TempDir()
	main := initGitRepo(t, filepath.Join(root, "repo"))
	overlay := filepath.Join(main, OverlayFilename)
	writeJSONFile(t, overlay, map[string]any{"kanban_agent": "claude"})
	scope := filepath.Join(root, "config.json")
	writeScopeFile(t, scope)

	subdir := filepath.Join(main, "internal", "pkg")
	testassert.NoErr(t, os.MkdirAll(subdir, 0o755))
	worktree := filepath.Join(root, "task-wt")
	runGit(t, main, "worktree", "add", "-q", worktree)

	for _, dir := range []string{main, subdir, worktree} {
		t.Chdir(dir)
		got, err := OverlayPath("")
		testassert.NoErr(t, err, "%s", dir)
		assertSameRealPath(t, got, overlay)
		cfg, err := Load(true)
		testassert.NoErr(t, err, "%s load", dir)
		testassert.Eq(t, cfg.KanbanAgent, "claude", "%s merged agent=%s", dir, cfg.KanbanAgent)
		scopeCfg, err := LoadScope(true)
		testassert.NoErr(t, err)
		testassert.Eq(t, scopeCfg.KanbanAgent, "codex", "scope agent leaked overlay: %s", scopeCfg.KanbanAgent)
	}
	testassert.NoErr(t, os.Remove(overlay))
	t.Chdir(main)
	cfg, err := Load(true)
	testassert.NoErr(t, err)
	testassert.Eq(t, cfg.KanbanAgent, "codex", "after delete want scope agent, got %s", cfg.KanbanAgent)

	nongit := filepath.Join(root, "plain", "nested")
	testassert.NoErr(t, os.MkdirAll(nongit, 0o755))
	plainOverlay := filepath.Join(root, "plain", OverlayFilename)
	writeJSONFile(t, plainOverlay, map[string]any{"kanban_agent": "grok"})
	t.Chdir(nongit)
	got, err := OverlayPath("")
	testassert.NoErr(t, err)
	assertSameRealPath(t, got, plainOverlay)
	cfg, err = Load(true)
	testassert.NoErr(t, err)
	testassert.Eq(t, cfg.KanbanAgent, "grok", "non-git walk agent=%s", cfg.KanbanAgent)
}

func TestLoadMergesReviewStagesAfterNormalizingFlatScope(t *testing.T) {
	setupHome(t)
	root := t.TempDir()
	main := initGitRepo(t, filepath.Join(root, "repo"))
	t.Chdir(main)
	scope := filepath.Join(root, "config.json")
	t.Setenv(EnvConfig, scope)
	payload := minimalPayload(map[string]any{
		"review_stages": map[string]any{"PM": "auto", "QA": "skip", "CSA": "auto", "Hacker": "auto"},
	})
	writeJSONFile(t, scope, payload)
	writeJSONFile(t, filepath.Join(main, OverlayFilename), map[string]any{
		"review_stages": map[string]any{"large": map[string]any{"PM": "required"}},
	})
	cfg, err := Load(false)
	testassert.NoErr(t, err)
	if cfg.ReviewStages["large"]["PMQA"] != "required" {
		t.Fatalf("overlay large.PMQA=%s", cfg.ReviewStages["large"]["PMQA"])
	}
	if cfg.ReviewStages["small"]["PMQA"] != "auto" {
		t.Fatalf("small.PMQA should stay the normalized scope value: %s", cfg.ReviewStages["small"]["PMQA"])
	}
}

func TestLoadMergesReviewStagesAfterNormalizingFlatOverlay(t *testing.T) {
	setupHome(t)
	root := t.TempDir()
	main := initGitRepo(t, filepath.Join(root, "repo"))
	t.Chdir(main)
	scope := filepath.Join(root, "config.json")
	writeScopeFile(t, scope)
	writeJSONFile(t, filepath.Join(main, OverlayFilename), map[string]any{
		"review_stages": map[string]any{"PM": "required"},
	})
	cfg, err := Load(false)
	testassert.NoErr(t, err)
	testassert.False(t, cfg.ReviewStages["large"]["PMQA"] != "required" || cfg.ReviewStages["small"]["PMQA"] != "required", "flat overlay PM should apply to both scales: %+v", cfg.ReviewStages)
	for _, scale := range []string{"large", "small"} {
		testassert.Eq(t, cfg.ReviewStages[scale]["Security"], "auto", "%s.Security should stay the scope default: %+v", scale, cfg.ReviewStages)
	}
	scopeCfg, err := LoadScope(false)
	testassert.NoErr(t, err)
	testassert.False(t, scopeCfg.ReviewStages["large"]["PMQA"] != "auto" || scopeCfg.ReviewStages["small"]["PMQA"] != "auto", "flat overlay must not rewrite scope review_stages: %+v", scopeCfg.ReviewStages)
}

func TestOverlayRejectsForbiddenUnknownInvalidAndUnsafeFiles(t *testing.T) {
	setupHome(t)
	root := t.TempDir()
	main := initGitRepo(t, filepath.Join(root, "repo"))
	t.Chdir(main)
	writeScopeFile(t, filepath.Join(root, "config.json"))
	overlay := filepath.Join(main, OverlayFilename)

	writeJSONFile(t, overlay, map[string]any{"schema_version": 1, "kanban_agent": "claude"})
	_, err := Load(true)
	testassert.False(t, err == nil || !strings.Contains(err.Error(), overlay) || !strings.Contains(err.Error(), "schema_version"), "forbidden key: %v", err)

	writeJSONFile(t, overlay, map[string]any{"welcome_complete": true})
	_, err = Load(true)
	testassert.False(t, err == nil || !strings.Contains(err.Error(), overlay) || !strings.Contains(err.Error(), "welcome_complete"), "forbidden welcome: %v", err)

	writeJSONFile(t, overlay, map[string]any{"retired_feature": true})
	if _, err = Load(true); err != nil {
		t.Fatalf("an unknown overlay key must not fail the load: %v", err)
	}
	testassert.NoErr(t, os.WriteFile(overlay, []byte("{"), 0o600))
	_, err = Load(true)
	testassert.ErrContains(t, err, overlay, "invalid json")
	testassert.NoErr(t, os.Remove(overlay))
	testassert.NoErr(t, os.Mkdir(overlay, 0o755))
	_, err = OverlayPath("")
	testassert.ErrContains(t, err, overlay, "directory overlay")
	testassert.NoErr(t, os.Remove(overlay))

	if runtime.GOOS == "windows" {
		return
	}
	target := filepath.Join(main, "target.json")
	writeJSONFile(t, target, map[string]any{"kanban_agent": "claude"})
	testassert.NoErr(t, os.Symlink(target, overlay))
	_, err = OverlayPath("")
	testassert.ErrContains(t, err, overlay, "symlink overlay")
}

func TestWritesDoNotCopyOverlayValuesIntoScope(t *testing.T) {
	setupHome(t)
	root := t.TempDir()
	main := initGitRepo(t, filepath.Join(root, "repo"))
	t.Chdir(main)
	scope := filepath.Join(root, "config.json")
	writeScopeFile(t, scope)
	overlay := filepath.Join(main, OverlayFilename)
	originalOverlay := writeJSONFile(t, overlay, map[string]any{"kanban_agent": "claude"})

	assertIsolated := func(t *testing.T) {
		t.Helper()
		data, err := os.ReadFile(overlay)
		testassert.False(t, err != nil || !bytes.Equal(data, originalOverlay), "overlay bytes changed: %s", data)
		scopeCfg, err := LoadScope(true)
		testassert.NoErr(t, err)
		testassert.NotEq(t, scopeCfg.KanbanAgent, "claude", "overlay-only kanban_agent written back into the scope file")
		merged, err := Load(true)
		testassert.NoErr(t, err)
		testassert.Eq(t, merged.KanbanAgent, "claude", "runtime merge lost overlay: %s", merged.KanbanAgent)
	}

	scopeCfg, err := LoadScope(true)
	testassert.NoErr(t, err)
	scopeCfg.Language = "ja"
	testassert.NoErr(t, testassert.ErrOf(Save(scopeCfg)))
	assertIsolated(t)
	testassert.NoErr(t, testassert.ErrOf(Update(func(cfg *Config) error {
		cfg.Launcher = "foreground"
		return nil
	})))
	assertIsolated(t)

	baseline, err := LoadScope(true)
	testassert.NoErr(t, err)
	edited := Clone(baseline)
	edited.TUI.Theme = "dark"
	testassert.NoErr(t, testassert.ErrOf(SaveIfUnchanged(edited, baseline)))
	assertIsolated(t)
}

func TestRepairLeavesOverlayBytesAndValuesOutOfScope(t *testing.T) {
	setupHome(t)
	root := t.TempDir()
	main := initGitRepo(t, filepath.Join(root, "repo"))
	t.Chdir(main)
	scope := filepath.Join(root, "config.json")
	t.Setenv(EnvConfig, scope)
	original := []byte(`{
		"schema_version": 999, "welcome_complete": true, "kanban_agent": "codex",
		"launcher": "foreground", "language": "en",
		"reviewers": {"PM":"codex","QA":"bad","CSA":"codex","Hacker":"codex"}
	}`)
	testassert.NoErr(t, os.WriteFile(scope, original, 0o644))
	overlay := filepath.Join(main, OverlayFilename)
	originalOverlay := writeJSONFile(t, overlay, map[string]any{"kanban_agent": "claude", "language": "ja"})

	cfg, result, err := Repair(nil)
	testassert.NoErr(t, err)
	testassert.True(t, result.Changed, "expected a repaired scope file")
	testassert.False(t, cfg.KanbanAgent != "codex" || cfg.Language != "en", "repair used overlay values: agent=%s language=%s", cfg.KanbanAgent, cfg.Language)
	data, err := os.ReadFile(overlay)
	testassert.False(t, err != nil || !bytes.Equal(data, originalOverlay), "repair changed overlay bytes: %s", data)
	scopeCfg, err := LoadScope(false)
	testassert.NoErr(t, err)
	testassert.False(t, scopeCfg.KanbanAgent == "claude" || scopeCfg.Language == "ja", "repaired scope contains overlay-only values: %+v", scopeCfg)
}

func TestConfiguredLanguageUsesOverlay(t *testing.T) {
	setupHome(t)
	root := t.TempDir()
	main := initGitRepo(t, filepath.Join(root, "repo"))
	t.Chdir(main)
	scope := filepath.Join(root, "config.json")
	t.Setenv(EnvConfig, scope)
	payload := minimalPayload(map[string]any{
		"welcome_complete": true,
		"language":         "en",
	})
	writeJSONFile(t, scope, payload)
	if ConfiguredLanguage() != "en" {
		t.Fatalf("scope language=%q", ConfiguredLanguage())
	}
	writeJSONFile(t, filepath.Join(main, OverlayFilename), map[string]any{"language": "ja"})
	if ConfiguredLanguage() != "ja" {
		t.Fatalf("overlay language=%q", ConfiguredLanguage())
	}
	if ConfiguredScopeLanguage() != "en" {
		t.Fatalf("scope language accessor=%q", ConfiguredScopeLanguage())
	}
	scopeCfg, err := LoadScope(true)
	testassert.NoErr(t, err)
	testassert.Eq(t, scopeCfg.Language, "en", "overlay language written back to scope: %s", scopeCfg.Language)
}

func TestApplyOverlayMergesLanguageWithoutMutatingScope(t *testing.T) {
	scope := DefaultConfig()
	scope.WelcomeComplete = true
	scope.Language = "en"
	scope.KanbanAgent = "codex"
	merged, err := ApplyOverlay(scope, map[string]any{"language": "ja", "kanban_agent": "claude"})
	testassert.NoErr(t, err)
	testassert.False(t, merged.Language != "ja" || merged.KanbanAgent != "claude", "merged lang=%s agent=%s", merged.Language, merged.KanbanAgent)
	testassert.False(t, scope.Language != "en" || scope.KanbanAgent != "codex", "scope mutated: lang=%s agent=%s", scope.Language, scope.KanbanAgent)
	cloned, err := ApplyOverlay(scope, nil)
	testassert.NoErr(t, err)
	testassert.False(t, cloned.Language != "en" || cloned == scope, "nil overlay should clone the scope")
}

func TestFormatConfigLinesIncludesOverlayPath(t *testing.T) {
	setupHome(t)
	root := t.TempDir()
	main := initGitRepo(t, filepath.Join(root, "repo"))
	t.Chdir(main)
	writeScopeFile(t, filepath.Join(root, "config.json"))
	overlay := filepath.Join(main, OverlayFilename)
	writeJSONFile(t, overlay, map[string]any{"kanban_agent": "claude"})

	cfg, err := Load(true)
	testassert.NoErr(t, err)
	lines, err := FormatConfigLines(cfg, "")
	testassert.NoErr(t, err)
	joined := strings.Join(lines, "\n")
	testassert.False(t, !strings.Contains(joined, Text("config.overlay_file")+": ") || !strings.Contains(joined, overlay), "missing overlay path:\n%s", joined)
}

// After KeepEmptyOverlay, reads leave an empty overlay and take no lock: a run that promised to
// write nothing only reads the configuration.
func TestKeepEmptyOverlayLeavesItInPlace(t *testing.T) {
	setupHome(t)
	root := t.TempDir()
	main := initGitRepo(t, filepath.Join(root, "repo"))
	t.Chdir(main)
	writeScopeFile(t, filepath.Join(root, "config.json"))
	overlay := filepath.Join(main, OverlayFilename)
	writeJSONFile(t, overlay, map[string]any{})
	t.Cleanup(KeepEmptyOverlay())
	before, err := os.ReadDir(root)
	testassert.NoErr(t, err)
	testassert.NoErr(t, testassert.ErrOf(Load(false)))
	BindEffectiveLanguage()
	testassert.NoErr(t, testassert.ErrOf(os.Stat(overlay)), "the empty overlay was removed")
	if after, err := os.ReadDir(root); err != nil || len(after) != len(before) {
		t.Fatalf("a read left a file beside the scope config: %v %v", after, err)
	}
}

func TestLoadDeletesEmptyOverlay(t *testing.T) {
	setupHome(t)
	root := t.TempDir()
	main := initGitRepo(t, filepath.Join(root, "repo"))
	t.Chdir(main)
	writeScopeFile(t, filepath.Join(root, "config.json"))
	overlay := filepath.Join(main, OverlayFilename)

	writeJSONFile(t, overlay, map[string]any{})
	testassert.NoErr(t, testassert.ErrOf(Load(false)))
	if _, err := os.Stat(overlay); !os.IsNotExist(err) {
		t.Fatal("empty overlay object must be deleted on load")
	}
	testassert.NoErr(t, os.WriteFile(overlay, []byte(" \n"), 0o600))
	testassert.NoErr(t, testassert.ErrOf(Load(false)))
	if _, err := os.Stat(overlay); !os.IsNotExist(err) {
		t.Fatal("whitespace-only overlay must be deleted on load")
	}

	writeJSONFile(t, overlay, map[string]any{"language": "ja"})
	cfg, err := Load(false)
	testassert.NoErr(t, err)
	testassert.Eq(t, cfg.Language, "ja", "non-empty overlay override lost: %s", cfg.Language)
	testassert.NoErr(t, testassert.ErrOf(os.Stat(overlay)), "non-empty overlay must be kept")
}

func TestOptionsTargetsAreScopeAndOverlay(t *testing.T) {
	got := OptionsTargets()
	testassert.False(t, len(got) != 2 || got[0] != TargetScope || got[1] != TargetOverlay, "targets: %#v", got)
}

func TestOverlayHasTreatsFalseEmptyAndEqualAsOverride(t *testing.T) {
	overlay := map[string]any{
		"tui": map[string]any{
			"single": false,
			"theme":  "",
		},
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
	testassert.False(t, !OverlayHas(overlay, "tui", "theme") || !OverlayHas(overlay, "tui", "columns"), "set: %#v", overlay)
	OverlayDelete(overlay, "tui", "theme")
	testassert.False(t, OverlayHas(overlay, "tui", "theme") || !OverlayHas(overlay, "tui", "columns"), "partial delete: %#v", overlay)
	testassert.True(t, OverlayHas(overlay, "language"), "unrelated key was removed")
	OverlayDelete(overlay, "tui", "columns")
	testassert.False(t, OverlayHas(overlay, "tui"), "empty tui parent should be pruned: %#v", overlay)
	testassert.True(t, OverlayHas(overlay, "language"), "language should remain")
}

func TestResolveOverlayLocationGitWorktreeAndNonGit(t *testing.T) {
	setupHome(t)
	root := t.TempDir()
	main := initGitRepo(t, filepath.Join(root, "repo"))
	subdir := filepath.Join(main, "internal", "pkg")
	testassert.NoErr(t, os.MkdirAll(subdir, 0o755))
	worktree := filepath.Join(root, "task-wt")
	runGit(t, main, "worktree", "add", "-q", worktree)
	want := filepath.Join(main, OverlayFilename)

	for _, dir := range []string{main, subdir, worktree} {
		loc, err := ResolveOverlayLocation(dir)
		testassert.NoErr(t, err, "%s", dir)
		assertSameRealPath(t, loc.ProjectRoot, main)
		assertSameRealPath(t, loc.Path, want)
		testassert.False(t, loc.Exists, "%s: missing overlay should not exist yet", dir)
	}

	writeJSONFile(t, want, map[string]any{"kanban_agent": "claude"})
	loc, err := ResolveOverlayLocation(worktree)
	testassert.NoErr(t, err)
	testassert.True(t, loc.Exists, "existing overlay should be reported")

	plain := filepath.Join(root, "plain", "nested")
	testassert.NoErr(t, os.MkdirAll(plain, 0o755))
	loc, err = ResolveOverlayLocation(plain)
	testassert.NoErr(t, err)
	assertSameRealPath(t, loc.ProjectRoot, plain)
	assertSameRealPath(t, loc.Path, filepath.Join(plain, OverlayFilename))
	testassert.False(t, loc.Exists, "non-git create target must not claim the file exists")

	existing := filepath.Join(root, "plain", OverlayFilename)
	writeJSONFile(t, existing, map[string]any{"language": "ja"})
	loc, err = ResolveOverlayLocation(plain)
	testassert.NoErr(t, err)
	assertSameRealPath(t, loc.Path, existing)
	testassert.True(t, loc.Exists, "walk-up should reuse the existing overlay")
}

func TestSaveOverlayCreatesSparseFileAndDeletesWhenEmpty(t *testing.T) {
	setupHome(t)
	root := t.TempDir()
	main := initGitRepo(t, filepath.Join(root, "repo"))
	t.Chdir(main)
	scope := filepath.Join(root, "config.json")
	writeScopeFile(t, scope)
	path := filepath.Join(main, OverlayFilename)

	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("overlay should not exist before first override: %v", err)
	}
	saved, err := SaveOverlayIfUnchanged(path, map[string]any{}, map[string]any{})
	testassert.NoErr(t, err)
	testassert.Eq(t, saved, path, "empty save path=%s", saved)
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("empty overlay must not create a file")
	}

	overlay := map[string]any{"language": "ja", "tui": map[string]any{"theme": "dark"}}
	testassert.NoErr(t, testassert.ErrOf(SaveOverlayIfUnchanged(path, overlay, map[string]any{})))
	if _, err := os.Stat(path + ".lock"); !os.IsNotExist(err) {
		t.Fatal("overlay save left a lock sidecar in the project root")
	}
	raw, err := ReadOverlayFile(path)
	testassert.NoErr(t, err)
	if raw["language"] != "ja" {
		t.Fatalf("saved language=%v", raw["language"])
	}
	testassert.NoKey(t, raw, "kanban_agent", "save copied an inherited key")
	if _, ok := raw["schema_version"]; ok || raw["welcome_complete"] != nil {
		t.Fatal("save wrote forbidden keys")
	}
	scopeCfg, err := LoadScope(true)
	testassert.NoErr(t, err)
	testassert.False(t, scopeCfg.Language == "ja" || scopeCfg.TUI.Theme == "dark", "overlay leaked into scope: %+v", scopeCfg)
	merged, err := Load(true)
	testassert.NoErr(t, err)
	testassert.False(t, merged.Language != "ja" || merged.TUI.Theme != "dark", "merged %#v", merged)
	testassert.NoErr(t, testassert.ErrOf(SaveOverlayIfUnchanged(path, map[string]any{}, overlay)))
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("restoring every key should delete the overlay file")
	}
}

func TestSaveOverlayRejectsConflictAndInvalidMerge(t *testing.T) {
	setupHome(t)
	root := t.TempDir()
	main := initGitRepo(t, filepath.Join(root, "repo"))
	t.Chdir(main)
	writeScopeFile(t, filepath.Join(root, "config.json"))
	path := filepath.Join(main, OverlayFilename)

	_, err := SaveOverlayIfUnchanged(path, map[string]any{"welcome_complete": true}, map[string]any{})
	testassert.Err(t, err, "forbidden key must fail before write")
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("failed save created a file")
	}

	first := map[string]any{"language": "ja"}
	testassert.NoErr(t, testassert.ErrOf(SaveOverlayIfUnchanged(path, first, map[string]any{})))
	_, err = SaveOverlayIfUnchanged(path, map[string]any{"language": "en"}, map[string]any{})
	testassert.Err(t, err, "stale baseline should conflict")
	data, err := os.ReadFile(path)
	testassert.NoErr(t, err)
	var onDisk map[string]any
	testassert.NoErr(t, json.Unmarshal(data, &onDisk))
	testassert.Eq(t, onDisk["language"], "ja", "conflict overwrote disk: %s", data)
}

func TestSaveOverlayIgnoresKANDERConfigPath(t *testing.T) {
	setupHome(t)
	root := t.TempDir()
	main := initGitRepo(t, filepath.Join(root, "repo"))
	t.Chdir(main)
	scope := filepath.Join(root, "alt-config.json")
	writeScopeFile(t, scope)
	overlay := filepath.Join(main, OverlayFilename)
	testassert.NoErr(t, testassert.ErrOf(SaveOverlayIfUnchanged(overlay, map[string]any{"launcher": "foreground"}, map[string]any{})))
	testassert.NoErr(t, testassert.ErrOf(os.Stat(scope)))
	scopeCfg, err := LoadScope(true)
	testassert.NoErr(t, err)
	testassert.NotEq(t, scopeCfg.Launcher, "foreground", "overlay save rewrote KANDER_CONFIG")
	raw, err := ReadOverlayFile(overlay)
	testassert.NoErr(t, err)
	if raw["launcher"] != "foreground" {
		t.Fatalf("overlay launcher=%v", raw["launcher"])
	}
}

func TestMergeScopeAndOverlayKeepsExplicitEqualOverride(t *testing.T) {
	scope := DefaultConfig()
	scope.WelcomeComplete = true
	scope.Language = "en"
	overlay := map[string]any{"language": "en"}
	merged, err := MergeScopeAndOverlay(scope, overlay)
	testassert.NoErr(t, err)
	testassert.Eq(t, merged.Language, "en", merged.Language)
	testassert.True(t, OverlayHas(overlay, "language"), "explicit equal value must stay an override")
}

func TestSaveOverlayRejectsPartialTUIOnLegacyScope(t *testing.T) {
	setupHome(t)
	root := t.TempDir()
	main := initGitRepo(t, filepath.Join(root, "repo"))
	t.Chdir(main)
	scope := filepath.Join(root, "config.json")
	cfg := DefaultConfig()
	cfg.WelcomeComplete = true
	raw, err := DocumentFromConfig(cfg)
	testassert.NoErr(t, err)
	delete(raw, "tui")
	writeJSONFile(t, scope, raw)
	t.Setenv(EnvConfig, scope)

	path := filepath.Join(main, OverlayFilename)
	_, err = SaveOverlayIfUnchanged(path, map[string]any{"tui": map[string]any{"theme": "dark"}}, map[string]any{})
	testassert.Err(t, err, "partial tui overlay must fail against a scope that omits tui")
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("failed save created a file")
	}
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
		{"server and project", map[string]any{
			"server":  map[string]any{"url": "http://127.0.0.1:7878"},
			"project": map[string]any{"name": "x"},
		}, false},
		{"binding and retired rules", map[string]any{
			"project": map[string]any{"name": "x"},
			"rules":   map[string]any{"code": false},
		}, false},
		{"binding and retired install_rules", map[string]any{
			"project":       map[string]any{"name": "x"},
			"install_rules": true,
		}, false},
		{"retired agent field only", map[string]any{
			"project": map[string]any{"name": "x"},
			"agents":  map[string]any{"helper": map[string]any{"install_rules": true}},
		}, false},
		{"binding and empty agents", map[string]any{
			"project": map[string]any{"name": "x"},
			"agents":  map[string]any{},
		}, false},
		{"kanban_agents", map[string]any{
			"project":       map[string]any{"name": "x"},
			"kanban_agents": map[string]any{"large": "codex"},
		}, true},
		{"models", map[string]any{
			"project": map[string]any{"name": "x"},
			"models":  map[string]any{"kanban": map[string]any{}},
		}, true},
		{"review_stages", map[string]any{
			"project":       map[string]any{"name": "x"},
			"review_stages": map[string]any{"large": map[string]any{"PMQA": "skip"}},
		}, true},
		{"agent with real field", map[string]any{
			"agents": map[string]any{"helper": map[string]any{"path": "helper", "install_rules": true}},
		}, true},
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
