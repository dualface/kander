package config

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestLegacyAgentInlineFieldClassificationAndPreservation(t *testing.T) {
	setupHome(t)
	withTempAgentDir(t)
	doc := scopeDocument(t)
	doc["agents"] = map[string]any{
		"claude": map[string]any{
			"executor_code_mode": true,
			"future_flag":        "keep-me",
		},
		"legacyall": map[string]any{
			"schema_version":   1,
			"dialect":          "agy",
			"path":             "/custom/agy",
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
	claudeDir := filepath.Join(t.TempDir(), "my-claude")

	opencodeDef, _, ok := LookupBuiltinAgent("opencode")
	if !ok {
		t.Fatal("builtin opencode missing")
	}

	doc := scopeDocument(t)
	doc["agents"] = map[string]any{
		"agy-1": map[string]any{
			"dialect":      "agy",
			"path":         "/custom/bin/agy-1",
			"args":         map[string]any{"start": []string{"--model", "{model}", "--custom"}},
			"exit_command": "",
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
				"json_field": "session_id",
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
			"path":           "/custom/bin/pi",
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

	plan, err := PlanLegacyAgentMigration("", true)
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
	if len(byName) != 5 {
		t.Fatalf("planned %d items, want 5: %+v", len(byName), plan.Items)
	}
	if _, hasClaude := byName["claude"]; hasClaude {
		t.Fatal("claude has no legacy keys and must not be planned")
	}
	if byName["agy-1"].Status != AgentMigrationStatusMigrate || byName["agy-1"].BaseBuiltin != "agy" || !byName["agy-1"].Valid {
		t.Fatalf("unexpected agy-1 plan: %+v", byName["agy-1"])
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
	if agy1.Path != "/custom/bin/agy-1" || agy1.ProcessName != "agy" {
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

	// Verify alloc-agent mapping.
	allocDef, ok := LookupAgent("alloc-agent")
	if !ok {
		t.Fatal("alloc-agent not loaded")
	}
	if allocDef.Session.Allocate == nil || !slices.Equal(allocDef.Session.Allocate.Command, []string{"my-alloc-cli", "new-session", "--cwd", "{cwd}"}) {
		t.Fatalf("alloc-agent allocate=%+v", allocDef.Session.Allocate)
	}
	if allocDef.Session.Allocate.Output == nil || allocDef.Session.Allocate.Output.Source != "stdout" || allocDef.Session.Allocate.Output.Parse != "json_field:session_id" {
		t.Fatalf("alloc-agent output=%+v", allocDef.Session.Allocate.Output)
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
	for _, gone := range []string{"agy-1", "alloc-agent", "disc-agent", "opencode"} {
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

	// Pre-create an existing file to trigger conflict.
	if err := os.MkdirAll(agentsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	existingPath := filepath.Join(agentsDir, "existing-alias.json")
	if err := os.WriteFile(existingPath, []byte("{\"keep\":true}\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	doc := scopeDocument(t)
	doc["agents"] = map[string]any{
		"../escape": map[string]any{
			"dialect": "agy",
			"path":    "/bin/escape",
		},
		"bad-dialect": map[string]any{
			"dialect": "does-not-exist",
			"path":    "/bin/foo",
		},
		"missing-req": map[string]any{
			"path": "/bin/only-path",
		},
		"bad-types": map[string]any{
			"dialect": "agy",
			"args":    "not-an-object",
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
		"existing-alias": map[string]any{
			"dialect": "agy",
			"path":    "/custom/existing",
		},
		"toctou-alias": map[string]any{
			"dialect": "agy",
			"path":    "/custom/toctou",
		},
		"drift-alias": map[string]any{
			"dialect": "agy",
			"path":    "/custom/drift",
		},
	}
	cfgPath := writeScope(t, doc)

	plan, err := PlanLegacyAgentMigration("", true)
	if err != nil {
		t.Fatalf("PlanLegacyAgentMigration failed: %v", err)
	}
	byName := map[string]LegacyAgentMigrationItem{}
	for _, item := range plan.Items {
		byName[item.Name] = item
	}

	for _, errName := range []string{"../escape", "bad-dialect", "missing-req", "bad-types", "both-disc"} {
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
	if byName["existing-alias"].Status != AgentMigrationStatusConflict {
		t.Fatalf("existing-alias status=%q, want conflict", byName["existing-alias"].Status)
	}

	// Simulate TOCTOU race: create toctou-alias.json after Plan and before Apply.
	toctouPath := filepath.Join(agentsDir, "toctou-alias.json")
	if err := os.WriteFile(toctouPath, []byte("{\"raced\":true}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Simulate concurrent drift on drift-alias in config.json before Apply cleans it.
	driftedDoc := readScope(t, cfgPath)
	driftedDoc["agents"].(map[string]any)["drift-alias"].(map[string]any)["path"] = "/custom/drift-v2"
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
	for _, kept := range []string{"../escape", "bad-dialect", "missing-req", "bad-types", "both-disc", "existing-alias", "toctou-alias", "drift-alias"} {
		if _, ok := agentsAfter[kept]; !ok {
			t.Fatalf("config.json lost uncleaned entry %q", kept)
		}
	}
}

func TestLegacyAgentMigrationRejectsSymlinkTarget(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation requires elevated privileges on Windows")
	}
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
			"path":    "/custom/agy-1",
		},
	}
	writeScope(t, doc)

	plan, err := PlanLegacyAgentMigration("", false)
	if err != nil {
		t.Fatalf("Plan failed: %v", err)
	}
	if len(plan.Items) != 1 || plan.Items[0].Status != AgentMigrationStatusError {
		t.Fatalf("symlink agents dir must produce error item: %+v", plan.Items)
	}
	entries, err := os.ReadDir(realOutside)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("symlink target directory was written to: %v", entries)
	}
}
