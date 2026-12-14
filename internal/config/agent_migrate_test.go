package config

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/process"
)

func TestLegacyAgentInlineFieldClassificationAndPreservation(t *testing.T) {
	setupHome(t)
	withTempAgentDir(t)
	customAgyPath := filepath.Join(t.TempDir(), "custom", "agy")
	doc := scopeDocument(t)
	doc["agents"] = map[string]any{
		"claude": map[string]any{
			"executor_code_mode": true,
			"future_flag":        "keep-me",
		},
		"legacyall": map[string]any{
			"schema_version":   1,
			"dialect":          "agy",
			"path":             customAgyPath,
			"process_name":     "agy",
			"args":             map[string]any{"start": []string{"--x"}},
			"session":          map[string]any{"mode": "none"},
			"prompt_delivery":  map[string]any{"mode": "argv"},
			"review":           map[string]any{"cwd": "root"},
			"exit_command":     "/exit",
			"rename_command":   "/rename {name}",
			"rename_delivery":  map[string]any{"complete": "ok"},
			"program_status":   map[string]any{"reports": false},
			"session_settings": map[string]any{"k": "v"},
			"future_extra":     42,
		},
	}
	path := writeScope(t, doc)

	cfg, err := Load(false)
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	kinds := map[string]string{}
	notices := map[string]string{}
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
		if kinds[p] != IgnoredLegacyAgentField {
			t.Fatalf("kinds[%q]=%q, want %q", p, kinds[p], IgnoredLegacyAgentField)
		}
		if !strings.Contains(notices[p], "kander agent migrate") || !strings.Contains(notices[p], "legacyall.json") {
			t.Fatalf("notice[%q]=%q lacks migration guidance", p, notices[p])
		}
	}
	for _, p := range []string{"agents.claude.future_flag", "agents.legacyall.future_extra"} {
		if kinds[p] != IgnoredField {
			t.Fatalf("kinds[%q]=%q, want %q", p, kinds[p], IgnoredField)
		}
		if strings.Contains(notices[p], "kander agent migrate") {
			t.Fatalf("future key notice[%q]=%q should not claim legacy migration", p, notices[p])
		}
	}

	// Overlay-sourced legacy keys must not suggest running global `kander agent migrate`.
	overlayNotice := IgnoredNotice(Ignored{
		Path:   []string{"agents", "legacyall", "path"},
		Kind:   IgnoredLegacyAgentField,
		Source: filepath.Join(t.TempDir(), OverlayFilename),
	})
	if strings.Contains(overlayNotice, "kander agent migrate") {
		t.Fatalf("overlay legacy notice should not suggest global migrate: %q", overlayNotice)
	}

	// Save and Repair must preserve both retired legacy keys and future keys.
	if _, err := Save(cfg); err != nil {
		t.Fatalf("Save failed: %v", err)
	}
	if _, _, err := Repair(nil); err != nil {
		t.Fatalf("Repair failed: %v", err)
	}
	after := readScope(t, path)
	for _, key := range append(retired, "future_extra") {
		if _, ok := jsonPath(after, "agents", "legacyall", key); !ok {
			t.Fatalf("key agents.legacyall.%s was lost after Save/Repair", key)
		}
	}
	if got, ok := jsonPath(after, "agents", "claude", "future_flag"); !ok || got != "keep-me" {
		t.Fatalf("agents.claude.future_flag=%v (ok=%v), want keep-me", got, ok)
	}
}

func TestPlanAndApplyLegacyAgentMigrationAndCleanConfig(t *testing.T) {
	setupHome(t)
	_, agentsDir := withTempAgentDir(t)
	binRoot := t.TempDir()
	claudeDir := filepath.Join(binRoot, "my-claude")
	customAgy1 := filepath.Join(binRoot, "agy-1")
	customPi := filepath.Join(binRoot, "pi")

	opencodeDef, _, ok := LookupBuiltinAgent("opencode")
	if !ok {
		t.Fatal("builtin opencode missing")
	}

	doc := scopeDocument(t)
	doc["agents"] = map[string]any{
		"agy-1": map[string]any{
			"dialect":      "agy",
			"path":         customAgy1,
			"args":         map[string]any{"start": []string{"--model", "{model}", "--custom"}},
			"exit_command": "",
		},
		// Dialect alias omitting path keeps legacy PATH-wrapper resolution (path == name)
		// while inheriting built-in process_name ("agy").
		"agy-wrapper": map[string]any{
			"dialect": "agy",
		},
		"alloc-agent": map[string]any{
			"path": "my-alloc-cli",
			"args": map[string]any{
				"start":  []string{"--session", "{session}", "{prompt}"},
				"resume": []string{"--resume", "{session}", "{prompt}"},
			},
			"session": map[string]any{
				"mode":       "allocated",
				"allocate":   []string{"my-alloc-cli", "new-session", "--cwd", "{cwd}"},
				"json_field": "session.id",
			},
		},
		"disc-agent": map[string]any{
			"path": "my-disc-cli",
			"args": map[string]any{
				"start":  []string{"--model", "{model}"},
				"resume": []string{"--resume", "{session}"},
			},
			"session": map[string]any{
				"mode": "discovered",
				"discovery": map[string]any{
					"args":     []string{"session", "list", "--json"},
					"format":   "json",
					"id_field": "id",
					"match":    []map[string]any{{"field": "cwd", "equals": "{cwd}"}},
				},
			},
		},
		// Equivalent to built-in opencode using legacy discovery.args -> clean_only.
		"opencode": map[string]any{
			"schema_version": 1,
			"path":           opencodeDef.Path,
			"session": map[string]any{
				"mode": "discovered",
				"discovery": map[string]any{
					"args":     []string{"session", "list", "--format", "json"},
					"format":   "json",
					"id_field": "id",
					"match":    []map[string]any{{"field": "directory", "equals": "{cwd}"}},
				},
			},
		},
		// Built-in pi with substantive override + future unknown key.
		"pi": map[string]any{
			"path":           customPi,
			"future_pi_flag": "keep-pi",
		},
		// Host settings + future key only: not touched by migration.
		"claude": map[string]any{
			"config_dir":         claudeDir,
			"executor_code_mode": true,
			"future_claude_flag": true,
		},
	}
	cfgPath := writeScope(t, doc)
	origBytes, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}

	plan, err := PlanLegacyAgentMigration("", false, true)
	if err != nil {
		t.Fatalf("PlanLegacyAgentMigration failed: %v", err)
	}
	if plan.HasFailures() {
		t.Fatalf("unexpected failures in plan: %+v", plan.Items)
	}
	byName := map[string]LegacyAgentMigrationItem{}
	for _, item := range plan.Items {
		byName[item.Name] = item
	}
	if len(byName) != 6 {
		t.Fatalf("planned %d items, want 6: %+v", len(byName), plan.Items)
	}
	if _, hasClaude := byName["claude"]; hasClaude {
		t.Fatal("claude has no legacy keys and must not be planned")
	}
	if byName["agy-1"].Status != AgentMigrationStatusMigrate || byName["agy-1"].BaseBuiltin != "agy" || !byName["agy-1"].Valid {
		t.Fatalf("unexpected agy-1 plan: %+v", byName["agy-1"])
	}
	if byName["agy-wrapper"].Status != AgentMigrationStatusMigrate || byName["agy-wrapper"].BaseBuiltin != "agy" || !byName["agy-wrapper"].Valid {
		t.Fatalf("unexpected agy-wrapper plan: %+v", byName["agy-wrapper"])
	}
	if byName["opencode"].Status != AgentMigrationStatusCleanOnly || byName["opencode"].TargetPath != "" || !byName["opencode"].Valid {
		t.Fatalf("unexpected opencode plan: %+v", byName["opencode"])
	}
	if byName["pi"].Status != AgentMigrationStatusMigrate || !byName["pi"].OverridesBuiltin || byName["pi"].Warning == "" {
		t.Fatalf("unexpected pi plan: %+v", byName["pi"])
	}

	res, err := ApplyLegacyAgentMigration(plan, true)
	if err != nil {
		t.Fatalf("ApplyLegacyAgentMigration failed: %v", err)
	}
	if res.HasFailures() || !res.ConfigCleaned || res.BackupPath == "" {
		t.Fatalf("unexpected apply result: %+v", res)
	}

	// Backup matches original config.json byte-for-byte.
	backupBytes, err := os.ReadFile(res.BackupPath)
	if err != nil {
		t.Fatalf("read backup: %v", err)
	}
	if string(backupBytes) != string(origBytes) {
		t.Fatal("backup content differs from original config.json")
	}
	if !strings.HasPrefix(filepath.Base(res.BackupPath), "config.json.bak.") {
		t.Fatalf("unexpected backup filename: %s", res.BackupPath)
	}

	// opencode must NOT have a redundant global file.
	if _, err := os.Stat(filepath.Join(agentsDir, "opencode.json")); !os.IsNotExist(err) {
		t.Fatalf("clean_only opencode should not write global file, stat err=%v", err)
	}

	// Verify migrated agy-1 loaded by registry.
	agy1, src, _, ok := LookupAgentEntry("agy-1")
	if !ok || src != AgentSourceGlobal {
		t.Fatalf("agy-1 not loaded as global agent (ok=%v src=%q)", ok, src)
	}
	if agy1.Path != customAgy1 || agy1.ProcessName != "agy" {
		t.Fatalf("agy-1 path/process_name mismatch: path=%q process_name=%q", agy1.Path, agy1.ProcessName)
	}
	if agy1.ExitCommand != "" {
		t.Fatalf("agy-1 exit_command=%q, want empty (explicitly cleared)", agy1.ExitCommand)
	}
	if !slices.Equal(agy1.Args.Start, []string{"--model", "{model}", "--custom"}) {
		t.Fatalf("agy-1 args.start=%v", agy1.Args.Start)
	}
	if len(agy1.Args.Resume) == 0 || len(agy1.Args.Review) == 0 || agy1.Review == nil {
		t.Fatalf("agy-1 lost inherited resume/review fields: %+v", agy1.Args)
	}

	// Verify dialect alias omitting path resolves executable by entry name and inherits process_name.
	wrapperDef, ok := LookupAgent("agy-wrapper")
	if !ok {
		t.Fatal("agy-wrapper not loaded")
	}
	if wrapperDef.Path != "agy-wrapper" || wrapperDef.ProcessName != "agy" {
		t.Fatalf("agy-wrapper path=%q process_name=%q, want path=agy-wrapper process_name=agy", wrapperDef.Path, wrapperDef.ProcessName)
	}

	// Verify alloc-agent mapping and literal dotted json_field escaping against the real output parser.
	allocDef, ok := LookupAgent("alloc-agent")
	if !ok {
		t.Fatal("alloc-agent not loaded")
	}
	if allocDef.Session.Allocate == nil || !slices.Equal(allocDef.Session.Allocate.Command, []string{"my-alloc-cli", "new-session", "--cwd", "{cwd}"}) {
		t.Fatalf("alloc-agent allocate=%+v", allocDef.Session.Allocate)
	}
	if allocDef.Session.Allocate.Output == nil || allocDef.Session.Allocate.Output.Source != "stdout" || allocDef.Session.Allocate.Output.Parse != `json_field:session\.id` {
		t.Fatalf("alloc-agent output=%+v", allocDef.Session.Allocate.Output)
	}
	parsedID, err := process.ParseAllocateOutput(*allocDef.Session.Allocate.Output, `{"session.id":"sess-literal-dot"}`)
	if err != nil || parsedID != "sess-literal-dot" {
		t.Fatalf("ParseAllocateOutput=%q err=%v, want sess-literal-dot", parsedID, err)
	}

	// Verify disc-agent discovery.args -> discovery.command prefixed with "{path}".
	discDef, ok := LookupAgent("disc-agent")
	if !ok {
		t.Fatal("disc-agent not loaded")
	}
	if discDef.Session.Discovery == nil || !slices.Equal(discDef.Session.Discovery.Command, []string{"{path}", "session", "list", "--json"}) {
		t.Fatalf("disc-agent discovery=%+v", discDef.Session.Discovery)
	}

	// Verify config.json cleanup preserved host settings and future keys and dropped cleaned entries.
	cleaned := readScope(t, cfgPath)
	agentsAfter, _ := cleaned["agents"].(map[string]any)
	for _, gone := range []string{"agy-1", "agy-wrapper", "alloc-agent", "disc-agent", "opencode"} {
		if _, exists := agentsAfter[gone]; exists {
			t.Fatalf("agents.%s should have been removed after cleanup: %+v", gone, agentsAfter[gone])
		}
	}
	piAfter, _ := agentsAfter["pi"].(map[string]any)
	if _, hasPath := piAfter["path"]; hasPath || piAfter["future_pi_flag"] != "keep-pi" {
		t.Fatalf("agents.pi after cleanup=%+v", piAfter)
	}
	claudeAfter, _ := agentsAfter["claude"].(map[string]any)
	if claudeAfter["config_dir"] != claudeDir || claudeAfter["executor_code_mode"] != true || claudeAfter["future_claude_flag"] != true {
		t.Fatalf("agents.claude after cleanup=%+v", claudeAfter)
	}
}

func TestLegacyAgentMigrationRejectionsConflictsAndDrift(t *testing.T) {
	setupHome(t)
	_, agentsDir := withTempAgentDir(t)
	binRoot := t.TempDir()

	// Pre-create existing files to trigger conflict for both alias and built-in clean_only candidate.
	if err := os.MkdirAll(agentsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	existingPath := filepath.Join(agentsDir, "existing-alias.json")
	if err := os.WriteFile(existingPath, []byte("{\"keep\":true}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	existingBuiltinPath := filepath.Join(agentsDir, "opencode.json")
	if err := os.WriteFile(existingBuiltinPath, []byte("{\"custom\":true}\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	doc := scopeDocument(t)
	doc["agents"] = map[string]any{
		"../escape": map[string]any{
			"dialect": "agy",
			"path":    filepath.Join(binRoot, "escape"),
		},
		"bad-dialect": map[string]any{
			"dialect": "does-not-exist",
			"path":    filepath.Join(binRoot, "foo"),
		},
		"missing-req": map[string]any{
			"path": filepath.Join(binRoot, "only-path"),
		},
		"bad-types": map[string]any{
			"dialect": "agy",
			"args":    "not-an-object",
		},
		"claude": map[string]any{
			"path": nil,
		},
		"null-args": map[string]any{
			"dialect": "agy",
			"args":    nil,
		},
		"both-disc": map[string]any{
			"path": "cli",
			"args": map[string]any{"start": []string{"run"}, "resume": []string{"resume", "{session}"}},
			"session": map[string]any{
				"mode": "discovered",
				"discovery": map[string]any{
					"args":    []string{"ls"},
					"command": []string{"cli", "ls"},
					"format":  "lines",
				},
			},
		},
		"opencode": map[string]any{
			"schema_version": 1,
		},
		"pi": map[string]any{
			"schema_version": 1,
		},
		"existing-alias": map[string]any{
			"dialect": "agy",
			"path":    filepath.Join(binRoot, "existing"),
		},
		"toctou-alias": map[string]any{
			"dialect": "agy",
			"path":    filepath.Join(binRoot, "toctou"),
		},
		"drift-alias": map[string]any{
			"dialect": "agy",
			"path":    filepath.Join(binRoot, "drift"),
		},
	}
	cfgPath := writeScope(t, doc)

	// Explicit empty name filter must fail immediately without planning any item.
	if _, err := PlanLegacyAgentMigration("", true, true); err == nil {
		t.Fatal("PlanLegacyAgentMigration with filterByName=true and empty name must fail")
	}

	plan, err := PlanLegacyAgentMigration("", false, true)
	if err != nil {
		t.Fatalf("PlanLegacyAgentMigration failed: %v", err)
	}
	byName := map[string]LegacyAgentMigrationItem{}
	for _, item := range plan.Items {
		byName[item.Name] = item
	}

	for _, errName := range []string{"../escape", "bad-dialect", "missing-req", "bad-types", "claude", "null-args", "both-disc"} {
		if byName[errName].Status != AgentMigrationStatusError {
			t.Fatalf("%s status=%q, want error (item=%+v)", errName, byName[errName].Status, byName[errName])
		}
	}
	if byName["../escape"].TargetPath != "" {
		t.Fatalf("invalid name must have empty target path: %+v", byName["../escape"])
	}
	if !strings.Contains(byName["missing-req"].Reason, "kander agent show --builtin") {
		t.Fatalf("missing-req reason=%q should guide user to show --builtin", byName["missing-req"].Reason)
	}
	if byName["existing-alias"].Status != AgentMigrationStatusConflict || !byName["existing-alias"].Valid || byName["existing-alias"].BaseBuiltin != "agy" {
		t.Fatalf("existing-alias plan=%+v, want conflict with valid=true base=agy", byName["existing-alias"])
	}
	// opencode already has a user global file, so it must be conflict (never clean_only).
	if byName["opencode"].Status != AgentMigrationStatusConflict {
		t.Fatalf("opencode with existing global file status=%q, want conflict", byName["opencode"].Status)
	}
	// pi starts as clean_only; simulate concurrent pi.json creation before Apply.
	if byName["pi"].Status != AgentMigrationStatusCleanOnly {
		t.Fatalf("pi status=%q, want clean_only", byName["pi"].Status)
	}
	piRacePath := filepath.Join(agentsDir, "pi.json")
	if err := os.WriteFile(piRacePath, []byte("{\"raced\":true}\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Simulate TOCTOU race: create toctou-alias.json after Plan and before Apply.
	toctouPath := filepath.Join(agentsDir, "toctou-alias.json")
	if err := os.WriteFile(toctouPath, []byte("{\"raced\":true}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Simulate concurrent drift on drift-alias in config.json before Apply cleans it.
	driftedDoc := readScope(t, cfgPath)
	driftedDoc["agents"].(map[string]any)["drift-alias"].(map[string]any)["path"] = filepath.Join(binRoot, "drift-v2")
	writeJSONFile(t, cfgPath, driftedDoc)

	res, err := ApplyLegacyAgentMigration(plan, true)
	if err != nil {
		t.Fatalf("ApplyLegacyAgentMigration failed: %v", err)
	}
	resByName := map[string]LegacyAgentMigrationItem{}
	for _, item := range res.Items {
		resByName[item.Name] = item
	}
	if resByName["toctou-alias"].Status != AgentMigrationStatusConflict || resByName["toctou-alias"].Written {
		t.Fatalf("TOCTOU race should fail closed as conflict: %+v", resByName["toctou-alias"])
	}
	if resByName["pi"].Status != AgentMigrationStatusConflict || resByName["pi"].Cleaned {
		t.Fatalf("concurrent file before clean_only must flip to conflict and skip cleanup: %+v", resByName["pi"])
	}
	gotToctou, _ := os.ReadFile(toctouPath)
	if string(gotToctou) != "{\"raced\":true}\n" {
		t.Fatalf("TOCTOU file was overwritten: %q", string(gotToctou))
	}
	gotExisting, _ := os.ReadFile(existingPath)
	if string(gotExisting) != "{\"keep\":true}\n" {
		t.Fatalf("existing file was overwritten: %q", string(gotExisting))
	}
	if !resByName["drift-alias"].Written || resByName["drift-alias"].Cleaned || resByName["drift-alias"].CleanSkippedReason == "" {
		t.Fatalf("drift-alias should be written but skipped for config cleanup: %+v", resByName["drift-alias"])
	}
	if !slices.Contains(res.SkippedCleanAgents, "drift-alias") {
		t.Fatalf("SkippedCleanAgents=%v, want drift-alias", res.SkippedCleanAgents)
	}
	if res.ConfigCleaned || res.BackupPath != "" {
		t.Fatalf("no cleanable entry remained, config.json should not be rewritten: %+v", res)
	}

	// Failed/conflicting/drifted keys must still exist in config.json.
	after := readScope(t, cfgPath)
	agentsAfter := after["agents"].(map[string]any)
	for _, kept := range []string{"../escape", "bad-dialect", "missing-req", "bad-types", "claude", "null-args", "both-disc", "opencode", "pi", "existing-alias", "toctou-alias", "drift-alias"} {
		if _, ok := agentsAfter[kept]; !ok {
			t.Fatalf("config.json lost uncleaned entry %q", kept)
		}
	}
}

func TestLegacyAgentMigrationRejectsSymlinkTargetAndSiblingSymlink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation requires elevated privileges on Windows")
	}
	t.Run("symlink-agents-dir", func(t *testing.T) {
		setupHome(t)
		shareDir := t.TempDir()
		realOutside := t.TempDir()
		agentsLink := filepath.Join(shareDir, AgentDefinitionsDirName)
		if err := os.Symlink(realOutside, agentsLink); err != nil {
			t.Fatal(err)
		}
		prev := AgentDefinitionDirs
		AgentDefinitionDirs = func() []AgentDefinitionDir {
			return []AgentDefinitionDir{{
				Source: AgentSourceGlobal,
				Root:   shareDir,
				Path:   agentsLink,
			}}
		}
		ReloadAgentDefinitions()
		t.Cleanup(func() {
			AgentDefinitionDirs = prev
			ReloadAgentDefinitions()
		})

		doc := scopeDocument(t)
		doc["agents"] = map[string]any{
			"agy-1": map[string]any{
				"dialect": "agy",
				"path":    filepath.Join(t.TempDir(), "agy-1"),
			},
			"opencode": map[string]any{
				"schema_version": 1,
			},
		}
		writeScope(t, doc)

		plan, err := PlanLegacyAgentMigration("", false, true)
		if err != nil {
			t.Fatalf("Plan failed: %v", err)
		}
		for _, item := range plan.Items {
			if item.Status != AgentMigrationStatusError {
				t.Fatalf("symlink agents dir must mark %s as error, got %+v", item.Name, item)
			}
		}
		entries, err := os.ReadDir(realOutside)
		if err != nil {
			t.Fatal(err)
		}
		if len(entries) != 0 {
			t.Fatalf("symlink target directory was written to: %v", entries)
		}
	})

	t.Run("sibling-symlink-in-agents-dir", func(t *testing.T) {
		setupHome(t)
		_, agentsDir := withTempAgentDir(t)
		if err := os.MkdirAll(agentsDir, 0o755); err != nil {
			t.Fatal(err)
		}
		outsideFile := filepath.Join(t.TempDir(), "other.json")
		if err := os.WriteFile(outsideFile, []byte("{}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outsideFile, filepath.Join(agentsDir, "other.json")); err != nil {
			t.Fatal(err)
		}

		doc := scopeDocument(t)
		doc["agents"] = map[string]any{
			"agy-1": map[string]any{
				"dialect": "agy",
				"path":    filepath.Join(t.TempDir(), "agy-1"),
			},
		}
		cfgPath := writeScope(t, doc)

		plan, err := PlanLegacyAgentMigration("", false, true)
		if err != nil {
			t.Fatalf("Plan failed: %v", err)
		}
		if len(plan.Items) != 1 || plan.Items[0].Status != AgentMigrationStatusError {
			t.Fatalf("sibling symlink must block migration as error: %+v", plan.Items)
		}
		res, err := ApplyLegacyAgentMigration(plan, true)
		if err != nil {
			t.Fatalf("Apply failed: %v", err)
		}
		if res.ConfigCleaned {
			t.Fatal("config.json must not be cleaned when agents dir has a sibling symlink")
		}
		after := readScope(t, cfgPath)
		if _, ok := jsonPath(after, "agents", "agy-1", "dialect"); !ok {
			t.Fatal("agents.agy-1 should remain in config.json")
		}
	})
}

func TestLegacyAgentMigrationCleanDuplicateKeysInRawJSON(t *testing.T) {
	setupHome(t)
	withTempAgentDir(t)
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	t.Setenv(EnvConfig, cfgPath)
	raw := `{
  "schema_version": 1,
  "welcome_complete": true,
  "agents": {
    "dup-alias": {
      "dialect": "agy",
      "path": "dup-one",
      "path": "dup-two",
      "future_keep": 1
    }
  }
}
`
	if err := os.WriteFile(cfgPath, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	plan, err := PlanLegacyAgentMigration("", false, true)
	if err != nil {
		t.Fatalf("Plan failed: %v", err)
	}
	res, err := ApplyLegacyAgentMigration(plan, true)
	if err != nil {
		t.Fatalf("Apply with duplicate keys failed: %v", err)
	}
	if !res.ConfigCleaned || res.HasFailures() {
		t.Fatalf("unexpected result for duplicate keys: %+v", res)
	}
	after := readScope(t, cfgPath)
	if _, hasPath := jsonPath(after, "agents", "dup-alias", "path"); hasPath {
		t.Fatalf("duplicate path key remained after cleanup: %+v", after["agents"])
	}
	if _, hasKeep := jsonPath(after, "agents", "dup-alias", "future_keep"); !hasKeep {
		t.Fatalf("future_keep was lost during duplicate-key cleanup: %+v", after["agents"])
	}
}

func TestLegacyAgentMigrationCrossDialectBuiltinAndNullableSessionFields(t *testing.T) {
	setupHome(t)
	withTempAgentDir(t)

	doc := scopeDocument(t)
	doc["agents"] = map[string]any{
		// Built-in name using another built-in dialect without explicit path:
		// keeps legacy AgentExecutableName("agy") == "agy" while inheriting claude's process_name.
		"agy": map[string]any{
			"dialect": "claude",
		},
		// Legacy-valid explicit nulls on optional session subfields remain equivalent to built-in claude -> clean_only.
		"claude": map[string]any{
			"session": map[string]any{
				"mode":       "generated",
				"allocate":   nil,
				"json_field": nil,
				"discovery":  nil,
				"file":       nil,
			},
		},
		// Legacy-invalid top-level null must still fail closed and stay in config.json.
		"invalid-null": map[string]any{
			"path": nil,
		},
		// allocate: null combined with non-empty json_field is invalid in legacy schema
		// and must fail closed instead of falling through to clean_only.
		"codex": map[string]any{
			"session": map[string]any{
				"mode":       "hook:codex-rollout",
				"allocate":   nil,
				"json_field": "session_id",
			},
		},
	}
	cfgPath := writeScope(t, doc)

	plan, err := PlanLegacyAgentMigration("", false, true)
	if err != nil {
		t.Fatalf("Plan failed: %v", err)
	}
	byName := map[string]LegacyAgentMigrationItem{}
	for _, item := range plan.Items {
		byName[item.Name] = item
	}
	if byName["agy"].Status != AgentMigrationStatusMigrate || !byName["agy"].OverridesBuiltin {
		t.Fatalf("agy cross-dialect plan=%+v, want migrate with overrides_builtin=true", byName["agy"])
	}
	if byName["claude"].Status != AgentMigrationStatusCleanOnly || !byName["claude"].Valid {
		t.Fatalf("claude nullable session plan=%+v, want clean_only", byName["claude"])
	}
	if byName["invalid-null"].Status != AgentMigrationStatusError {
		t.Fatalf("invalid-null plan=%+v, want error", byName["invalid-null"])
	}
	if byName["codex"].Status != AgentMigrationStatusError {
		t.Fatalf("codex allocate:null + json_field plan=%+v, want error", byName["codex"])
	}

	res, err := ApplyLegacyAgentMigration(plan, true)
	if err != nil {
		t.Fatalf("Apply failed: %v", err)
	}
	if !res.ConfigCleaned {
		t.Fatalf("expected config cleanup for agy and claude: %+v", res)
	}

	agyDef, src, _, ok := LookupAgentEntry("agy")
	if !ok || src != AgentSourceGlobal {
		t.Fatalf("migrated agy not loaded from global layer (ok=%v src=%q)", ok, src)
	}
	if agyDef.Path != "agy" || agyDef.ProcessName != "claude" {
		t.Fatalf("migrated agy path=%q process_name=%q, want path=agy process_name=claude", agyDef.Path, agyDef.ProcessName)
	}

	after := readScope(t, cfgPath)
	agentsAfter, _ := after["agents"].(map[string]any)
	if _, exists := agentsAfter["agy"]; exists {
		t.Fatalf("agents.agy should have been cleaned: %+v", agentsAfter["agy"])
	}
	if _, exists := agentsAfter["claude"]; exists {
		t.Fatalf("agents.claude should have been cleaned: %+v", agentsAfter["claude"])
	}
	if _, exists := agentsAfter["invalid-null"]; !exists {
		t.Fatalf("agents.invalid-null must be preserved in config.json")
	}
	if _, exists := jsonPath(after, "agents", "codex", "session"); !exists {
		t.Fatalf("agents.codex.session must be preserved in config.json")
	}
}
