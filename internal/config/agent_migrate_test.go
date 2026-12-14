package config

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

func migrationItemsByName(items []LegacyAgentMigrationItem) map[string]LegacyAgentMigrationItem {
	out := make(map[string]LegacyAgentMigrationItem, len(items))
	for _, item := range items {
		out[item.Name] = item
	}
	return out
}

func TestLegacyAgentInlineFieldClassificationAndPreservation(t *testing.T) {
	setupHome(t)
	withTempAgentDir(t)
	doc := scopeDocument(t)
	doc["agents"] = map[string]any{
		"claude": map[string]any{"executor_code_mode": true, "future_flag": "keep-me"},
		"legacyall": map[string]any{
			"schema_version": 1, "dialect": "agy", "path": filepath.Join(t.TempDir(), "custom", "agy"),
			"process_name": "agy", "args": map[string]any{"start": []string{"--x"}},
			"session": map[string]any{"mode": "none"}, "prompt_delivery": map[string]any{"mode": "argv"},
			"review": map[string]any{"cwd": "root"}, "exit_command": "/exit",
			"rename_command": "/rename {name}", "rename_delivery": map[string]any{"complete": "ok"},
			"program_status": map[string]any{"reports": false}, "session_settings": map[string]any{"k": "v"},
			"future_extra": 42,
		},
	}
	path := writeScope(t, doc)

	cfg := mustLoad(t, false)
	kinds, notices := map[string]string{}, map[string]string{}
	for _, item := range cfg.Ignored {
		kinds[item.PathString()] = item.Kind
		notices[item.PathString()] = IgnoredNotice(item)
	}

	retired := []string{
		"schema_version", "dialect", "path", "process_name", "args", "session",
		"prompt_delivery", "review", "exit_command", "rename_command",
		"rename_delivery", "program_status", "session_settings",
	}
	for _, key := range retired {
		p := "agents.legacyall." + key
		testassert.Eq(t, kinds[p], IgnoredLegacyAgentField, p)
		testassert.Contains(t, notices[p], "kander agent migrate", p)
		testassert.Contains(t, notices[p], "legacyall.json", p)
	}
	for _, p := range []string{"agents.claude.future_flag", "agents.legacyall.future_extra"} {
		testassert.Eq(t, kinds[p], IgnoredField, p)
		testassert.NotContains(t, notices[p], "kander agent migrate", p)
	}

	// Overlay-sourced legacy keys must not suggest running global `kander agent migrate`.
	overlayNotice := IgnoredNotice(Ignored{
		Path: []string{"agents", "legacyall", "path"}, Kind: IgnoredLegacyAgentField,
		Source: filepath.Join(t.TempDir(), OverlayFilename),
	})
	testassert.NotContains(t, overlayNotice, "kander agent migrate")

	// Save and Repair must preserve both retired legacy keys and future keys.
	testassert.NoErr(t, testassert.ErrOf(Save(cfg)), "Save")
	mustRepair(t)
	after := readScope(t, path)
	for _, key := range append(retired, "future_extra") {
		testassert.True(t, testassert.OkOf(jsonPath(after, "agents", "legacyall", key)), "lost agents.legacyall.%s", key)
	}
	got, ok := jsonPath(after, "agents", "claude", "future_flag")
	testassert.True(t, ok)
	testassert.Eq(t, got, any("keep-me"))
}

func TestPlanAndApplyLegacyAgentMigrationAndCleanConfig(t *testing.T) {
	setupHome(t)
	_, agentsDir := withTempAgentDir(t)
	binRoot := t.TempDir()
	claudeDir := filepath.Join(binRoot, "my-claude")
	customAgy1 := filepath.Join(binRoot, "agy-1")
	customPi := filepath.Join(binRoot, "pi")

	opencodeDef, _, ok := LookupBuiltinAgent("opencode")
	testassert.True(t, ok, "builtin opencode missing")

	doc := scopeDocument(t)
	doc["agents"] = map[string]any{
		"agy-1": map[string]any{
			"dialect": "agy", "path": customAgy1,
			"args": map[string]any{"start": []string{"--model", "{model}", "--custom"}}, "exit_command": "",
		},
		// Dialect alias omitting path keeps legacy PATH-wrapper resolution (path == name)
		// while inheriting built-in process_name ("agy").
		"agy-wrapper": map[string]any{"dialect": "agy"},
		"alloc-agent": map[string]any{
			"path": "my-alloc-cli",
			"args": map[string]any{"start": []string{"--session", "{session}", "{prompt}"}, "resume": []string{"--resume", "{session}", "{prompt}"}},
			"session": map[string]any{
				"mode": "allocated", "allocate": []string{"my-alloc-cli", "new-session", "--cwd", "{cwd}"}, "json_field": "session.id",
			},
		},
		"disc-agent": map[string]any{
			"path": "my-disc-cli",
			"args": map[string]any{"start": []string{"--model", "{model}"}, "resume": []string{"--resume", "{session}"}},
			"session": map[string]any{
				"mode": "discovered",
				"discovery": map[string]any{
					"args": []string{"session", "list", "--json"}, "format": "json", "id_field": "id",
					"match": []map[string]any{{"field": "cwd", "equals": "{cwd}"}},
				},
			},
		},
		// Equivalent to built-in opencode using legacy discovery.args -> clean_only.
		"opencode": map[string]any{
			"schema_version": 1, "path": opencodeDef.Path,
			"session": map[string]any{
				"mode": "discovered",
				"discovery": map[string]any{
					"args": []string{"session", "list", "--format", "json"}, "format": "json", "id_field": "id",
					"match": []map[string]any{{"field": "directory", "equals": "{cwd}"}},
				},
			},
		},
		// Built-in pi with substantive override + future unknown key.
		"pi": map[string]any{"path": customPi, "future_pi_flag": "keep-pi"},
		// Host settings + future key only: not touched by migration.
		"claude": map[string]any{"config_dir": claudeDir, "executor_code_mode": true, "future_claude_flag": true},
	}
	cfgPath := writeScope(t, doc)
	origBytes := testkit.ReadFile(t, cfgPath)

	plan, err := PlanLegacyAgentMigration("", false, true)
	testassert.NoErr(t, err, "PlanLegacyAgentMigration")
	testassert.False(t, plan.HasFailures(), "unexpected failures: %+v", plan.Items)
	byName := migrationItemsByName(plan.Items)
	testassert.MapLen(t, byName, 6)
	testassert.NoKey(t, byName, "claude", "claude has no legacy keys and must not be planned")
	testassert.False(t, byName["agy-1"].Status != AgentMigrationStatusMigrate || byName["agy-1"].BaseBuiltin != "agy" || !byName["agy-1"].Valid, "agy-1: %+v", byName["agy-1"])
	testassert.False(t, byName["agy-wrapper"].Status != AgentMigrationStatusMigrate || byName["agy-wrapper"].BaseBuiltin != "agy" || !byName["agy-wrapper"].Valid, "agy-wrapper: %+v", byName["agy-wrapper"])
	testassert.False(t, byName["opencode"].Status != AgentMigrationStatusCleanOnly || byName["opencode"].TargetPath != "" || !byName["opencode"].Valid, "opencode: %+v", byName["opencode"])
	testassert.False(t, byName["pi"].Status != AgentMigrationStatusMigrate || !byName["pi"].OverridesBuiltin || byName["pi"].Warning == "", "pi: %+v", byName["pi"])

	res, err := ApplyLegacyAgentMigration(plan, true)
	testassert.NoErr(t, err, "ApplyLegacyAgentMigration")
	testassert.False(t, res.HasFailures() || !res.ConfigCleaned || res.BackupPath == "", "apply result: %+v", res)

	// Backup matches original config.json byte-for-byte.
	testassert.Eq(t, testkit.ReadFile(t, res.BackupPath), origBytes, "backup content differs")
	testassert.True(t, strings.HasPrefix(filepath.Base(res.BackupPath), "config.json.bak."), "backup filename: %s", res.BackupPath)
	// opencode must NOT have a redundant global file.
	assertNotExist(t, filepath.Join(agentsDir, "opencode.json"), "clean_only opencode should not write global file")

	// Verify migrated agy-1 loaded by registry.
	agy1, src, _, ok := LookupAgentEntry("agy-1")
	testassert.True(t, ok && src == AgentSourceGlobal, "agy-1 not loaded as global (ok=%v src=%q)", ok, src)
	testassert.Eq(t, agy1.Path, customAgy1)
	testassert.Eq(t, agy1.ProcessName, "agy")
	testassert.Eq(t, agy1.ExitCommand, "", "exit_command must stay cleared")
	testassert.DeepEq(t, agy1.Args.Start, []string{"--model", "{model}", "--custom"})
	testassert.False(t, len(agy1.Args.Resume) == 0 || len(agy1.Args.Review) == 0 || agy1.Review == nil, "agy-1 lost inherited resume/review fields: %+v", agy1.Args)

	// Verify dialect alias omitting path resolves executable by entry name and inherits process_name.
	wrapperDef, ok := LookupAgent("agy-wrapper")
	testassert.True(t, ok, "agy-wrapper not loaded")
	testassert.Eq(t, wrapperDef.Path, "agy-wrapper")
	testassert.Eq(t, wrapperDef.ProcessName, "agy")

	// Verify alloc-agent mapping and literal dotted json_field escaping against the real output parser.
	allocDef, ok := LookupAgent("alloc-agent")
	testassert.True(t, ok, "alloc-agent not loaded")
	testassert.NotNil(t, allocDef.Session.Allocate)
	testassert.DeepEq(t, allocDef.Session.Allocate.Command, []string{"my-alloc-cli", "new-session", "--cwd", "{cwd}"})
	testassert.NotNil(t, allocDef.Session.Allocate.Output)
	testassert.Eq(t, allocDef.Session.Allocate.Output.Source, "stdout")
	testassert.Eq(t, allocDef.Session.Allocate.Output.Parse, `json_field:session\.id`)
	parsedID, err := process.ParseAllocateOutput(*allocDef.Session.Allocate.Output, `{"session.id":"sess-literal-dot"}`)
	testassert.NoErr(t, err)
	testassert.Eq(t, parsedID, "sess-literal-dot")

	// Verify disc-agent discovery.args -> discovery.command prefixed with "{path}".
	discDef, ok := LookupAgent("disc-agent")
	testassert.True(t, ok, "disc-agent not loaded")
	testassert.NotNil(t, discDef.Session.Discovery)
	testassert.DeepEq(t, discDef.Session.Discovery.Command, []string{"{path}", "session", "list", "--json"})

	// Verify config.json cleanup preserved host settings and future keys and dropped cleaned entries.
	agentsAfter, _ := readScope(t, cfgPath)["agents"].(map[string]any)
	for _, gone := range []string{"agy-1", "agy-wrapper", "alloc-agent", "disc-agent", "opencode"} {
		testassert.NoKey(t, agentsAfter, gone, "agents.%s should have been removed", gone)
	}
	piAfter, _ := agentsAfter["pi"].(map[string]any)
	testassert.NoKey(t, piAfter, "path")
	testassert.Eq(t, piAfter["future_pi_flag"], any("keep-pi"))
	claudeAfter, _ := agentsAfter["claude"].(map[string]any)
	testassert.Eq(t, claudeAfter["config_dir"], any(claudeDir))
	testassert.Eq(t, claudeAfter["executor_code_mode"], any(true))
	testassert.Eq(t, claudeAfter["future_claude_flag"], any(true))
}

func TestLegacyAgentMigrationRejectionsConflictsAndDrift(t *testing.T) {
	setupHome(t)
	_, agentsDir := withTempAgentDir(t)
	binRoot := t.TempDir()
	// Pre-create existing files to trigger conflict for both alias and built-in clean_only candidate.
	existingPath := filepath.Join(agentsDir, "existing-alias.json")
	testkit.WriteFile(t, existingPath, "{\"keep\":true}\n")
	testkit.WriteFile(t, filepath.Join(agentsDir, "opencode.json"), "{\"custom\":true}\n")

	doc := scopeDocument(t)
	doc["agents"] = map[string]any{
		"../escape":      map[string]any{"dialect": "agy", "path": filepath.Join(binRoot, "escape")},
		"bad-dialect":    map[string]any{"dialect": "does-not-exist", "path": filepath.Join(binRoot, "foo")},
		"missing-req":    map[string]any{"path": filepath.Join(binRoot, "only-path")},
		"bad-types":      map[string]any{"dialect": "agy", "args": "not-an-object"},
		"claude":         map[string]any{"path": nil},
		"null-args":      map[string]any{"dialect": "agy", "args": nil},
		"both-disc":      map[string]any{"path": "cli", "args": map[string]any{"start": []string{"run"}, "resume": []string{"resume", "{session}"}}, "session": map[string]any{"mode": "discovered", "discovery": map[string]any{"args": []string{"ls"}, "command": []string{"cli", "ls"}, "format": "lines"}}},
		"opencode":       map[string]any{"schema_version": 1},
		"pi":             map[string]any{"schema_version": 1},
		"existing-alias": map[string]any{"dialect": "agy", "path": filepath.Join(binRoot, "existing")},
		"toctou-alias":   map[string]any{"dialect": "agy", "path": filepath.Join(binRoot, "toctou")},
		"drift-alias":    map[string]any{"dialect": "agy", "path": filepath.Join(binRoot, "drift")},
	}
	cfgPath := writeScope(t, doc)
	// Explicit empty name filter must fail immediately without planning any item.
	testassert.Err(t, testassert.ErrOf(PlanLegacyAgentMigration("", true, true)), "filterByName=true with empty name must fail")

	plan, err := PlanLegacyAgentMigration("", false, true)
	testassert.NoErr(t, err, "PlanLegacyAgentMigration")
	byName := migrationItemsByName(plan.Items)
	for _, errName := range []string{"../escape", "bad-dialect", "missing-req", "bad-types", "claude", "null-args", "both-disc"} {
		testassert.Eq(t, byName[errName].Status, AgentMigrationStatusError, errName)
	}
	testassert.Eq(t, byName["../escape"].TargetPath, "", "invalid name must have empty target path")
	testassert.Contains(t, byName["missing-req"].Reason, "kander agent show --builtin")
	testassert.False(t, byName["existing-alias"].Status != AgentMigrationStatusConflict || !byName["existing-alias"].Valid || byName["existing-alias"].BaseBuiltin != "agy", "existing-alias: %+v", byName["existing-alias"])
	// opencode already has a user global file, so it must be conflict (never clean_only).
	testassert.Eq(t, byName["opencode"].Status, AgentMigrationStatusConflict)
	// pi starts as clean_only; simulate concurrent pi.json creation before Apply.
	testassert.Eq(t, byName["pi"].Status, AgentMigrationStatusCleanOnly)
	testkit.WriteFile(t, filepath.Join(agentsDir, "pi.json"), "{\"raced\":true}\n")

	// Simulate TOCTOU race: create toctou-alias.json after Plan and before Apply.
	toctouPath := filepath.Join(agentsDir, "toctou-alias.json")
	testkit.WriteFile(t, toctouPath, "{\"raced\":true}\n")
	// Simulate concurrent drift on drift-alias in config.json before Apply cleans it.
	driftedDoc := readScope(t, cfgPath)
	driftedDoc["agents"].(map[string]any)["drift-alias"].(map[string]any)["path"] = filepath.Join(binRoot, "drift-v2")
	writeJSONFile(t, cfgPath, driftedDoc)

	res, err := ApplyLegacyAgentMigration(plan, true)
	testassert.NoErr(t, err, "ApplyLegacyAgentMigration")
	resByName := migrationItemsByName(res.Items)
	testassert.False(t, resByName["toctou-alias"].Status != AgentMigrationStatusConflict || resByName["toctou-alias"].Written, "TOCTOU: %+v", resByName["toctou-alias"])
	testassert.False(t, resByName["pi"].Status != AgentMigrationStatusConflict || resByName["pi"].Cleaned, "pi race: %+v", resByName["pi"])
	testassert.Eq(t, testkit.ReadFile(t, toctouPath), "{\"raced\":true}\n", "TOCTOU file overwritten")
	testassert.Eq(t, testkit.ReadFile(t, existingPath), "{\"keep\":true}\n", "existing file overwritten")
	testassert.False(t, !resByName["drift-alias"].Written || resByName["drift-alias"].Cleaned || resByName["drift-alias"].CleanSkippedReason == "", "drift-alias: %+v", resByName["drift-alias"])
	testassert.True(t, slices.Contains(res.SkippedCleanAgents, "drift-alias"), "SkippedCleanAgents=%v", res.SkippedCleanAgents)
	testassert.False(t, res.ConfigCleaned || res.BackupPath != "", "no cleanable entry remained: %+v", res)

	// Failed/conflicting/drifted keys must still exist in config.json.
	agentsAfter := readScope(t, cfgPath)["agents"].(map[string]any)
	for _, kept := range []string{"../escape", "bad-dialect", "missing-req", "bad-types", "claude", "null-args", "both-disc", "opencode", "pi", "existing-alias", "toctou-alias", "drift-alias"} {
		testassert.HasKey(t, agentsAfter, kept, "config.json lost uncleaned entry %q", kept)
	}
}

func TestLegacyAgentMigrationRejectsSymlinkTargetAndSiblingSymlink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation requires elevated privileges on Windows")
	}
	t.Run("symlink-agents-dir", func(t *testing.T) {
		setupHome(t)
		shareDir, realOutside := t.TempDir(), t.TempDir()
		agentsLink := filepath.Join(shareDir, AgentDefinitionsDirName)
		testassert.NoErr(t, os.Symlink(realOutside, agentsLink))
		prev := AgentDefinitionDirs
		AgentDefinitionDirs = func() []AgentDefinitionDir {
			return []AgentDefinitionDir{{Source: AgentSourceGlobal, Root: shareDir, Path: agentsLink}}
		}
		ReloadAgentDefinitions()
		t.Cleanup(func() { AgentDefinitionDirs = prev; ReloadAgentDefinitions() })

		doc := scopeDocument(t)
		doc["agents"] = map[string]any{
			"agy-1":    map[string]any{"dialect": "agy", "path": filepath.Join(t.TempDir(), "agy-1")},
			"opencode": map[string]any{"schema_version": 1},
		}
		writeScope(t, doc)

		plan, err := PlanLegacyAgentMigration("", false, true)
		testassert.NoErr(t, err, "Plan")
		for _, item := range plan.Items {
			testassert.Eq(t, item.Status, AgentMigrationStatusError, "symlink agents dir for %s", item.Name)
		}
		entries, err := os.ReadDir(realOutside)
		testassert.NoErr(t, err)
		testassert.Len(t, entries, 0, "symlink target directory was written to")
	})

	t.Run("sibling-symlink-in-agents-dir", func(t *testing.T) {
		setupHome(t)
		_, agentsDir := withTempAgentDir(t)
		outsideFile := filepath.Join(t.TempDir(), "other.json")
		testkit.WriteFile(t, outsideFile, "{}\n")
		testassert.NoErr(t, os.Symlink(outsideFile, filepath.Join(agentsDir, "other.json")))

		doc := scopeDocument(t)
		doc["agents"] = map[string]any{"agy-1": map[string]any{"dialect": "agy", "path": filepath.Join(t.TempDir(), "agy-1")}}
		cfgPath := writeScope(t, doc)

		plan, err := PlanLegacyAgentMigration("", false, true)
		testassert.NoErr(t, err, "Plan")
		testassert.Len(t, plan.Items, 1)
		testassert.Eq(t, plan.Items[0].Status, AgentMigrationStatusError)
		res, err := ApplyLegacyAgentMigration(plan, true)
		testassert.NoErr(t, err, "Apply")
		testassert.False(t, res.ConfigCleaned, "config.json must not be cleaned when agents dir has a sibling symlink")
		testassert.True(t, testassert.OkOf(jsonPath(readScope(t, cfgPath), "agents", "agy-1", "dialect")), "agents.agy-1 should remain")
	})
}

func TestLegacyAgentMigrationCleanDuplicateKeysInRawJSON(t *testing.T) {
	setupHome(t)
	withTempAgentDir(t)
	cfgPath := writeRawScope(t, `{
  "schema_version": 1, "welcome_complete": true,
  "agents": {"dup-alias": {"dialect": "agy", "path": "dup-one", "path": "dup-two", "future_keep": 1}}
}
`)
	plan, err := PlanLegacyAgentMigration("", false, true)
	testassert.NoErr(t, err, "Plan")
	res, err := ApplyLegacyAgentMigration(plan, true)
	testassert.NoErr(t, err, "Apply with duplicate keys")
	testassert.True(t, res.ConfigCleaned && !res.HasFailures(), "duplicate keys result: %+v", res)
	after := readScope(t, cfgPath)
	testassert.False(t, testassert.OkOf(jsonPath(after, "agents", "dup-alias", "path")), "duplicate path key remained")
	testassert.True(t, testassert.OkOf(jsonPath(after, "agents", "dup-alias", "future_keep")), "future_keep lost")
}

func TestLegacyAgentMigrationCrossDialectBuiltinAndNullableSessionFields(t *testing.T) {
	setupHome(t)
	withTempAgentDir(t)

	doc := scopeDocument(t)
	doc["agents"] = map[string]any{
		// Built-in name using another built-in dialect without explicit path:
		// keeps legacy AgentExecutableName("agy") == "agy" while inheriting claude's process_name.
		"agy": map[string]any{"dialect": "claude"},
		// Legacy-valid explicit nulls on optional session subfields remain equivalent to built-in claude -> clean_only.
		"claude": map[string]any{"session": map[string]any{"mode": "generated", "allocate": nil, "json_field": nil, "discovery": nil, "file": nil}},
		// Legacy-invalid top-level null must still fail closed and stay in config.json.
		"invalid-null": map[string]any{"path": nil},
		// allocate: null combined with non-empty json_field is invalid in legacy schema
		// and must fail closed instead of falling through to clean_only.
		"codex": map[string]any{"session": map[string]any{"mode": "hook:codex-rollout", "allocate": nil, "json_field": "session_id"}},
	}
	cfgPath := writeScope(t, doc)

	plan, err := PlanLegacyAgentMigration("", false, true)
	testassert.NoErr(t, err, "Plan")
	byName := migrationItemsByName(plan.Items)
	testassert.True(t, byName["agy"].Status == AgentMigrationStatusMigrate && byName["agy"].OverridesBuiltin, "agy: %+v", byName["agy"])
	testassert.True(t, byName["claude"].Status == AgentMigrationStatusCleanOnly && byName["claude"].Valid, "claude: %+v", byName["claude"])
	testassert.Eq(t, byName["invalid-null"].Status, AgentMigrationStatusError)
	testassert.Eq(t, byName["codex"].Status, AgentMigrationStatusError)

	res, err := ApplyLegacyAgentMigration(plan, true)
	testassert.NoErr(t, err, "Apply")
	testassert.True(t, res.ConfigCleaned, "expected config cleanup: %+v", res)

	agyDef, src, _, ok := LookupAgentEntry("agy")
	testassert.True(t, ok && src == AgentSourceGlobal, "migrated agy not global (ok=%v src=%q)", ok, src)
	testassert.Eq(t, agyDef.Path, "agy")
	testassert.Eq(t, agyDef.ProcessName, "claude")

	after := readScope(t, cfgPath)
	agentsAfter, _ := after["agents"].(map[string]any)
	testassert.NoKey(t, agentsAfter, "agy")
	testassert.NoKey(t, agentsAfter, "claude")
	testassert.HasKey(t, agentsAfter, "invalid-null")
	testassert.True(t, testassert.OkOf(jsonPath(after, "agents", "codex", "session")))
}
