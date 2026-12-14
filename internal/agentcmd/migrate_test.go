package agentcmd

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
)

func writeMigrateConfig(t *testing.T, agents map[string]any) string {
	t.Helper()
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	t.Setenv(config.EnvConfig, cfgPath)
	base := config.DefaultConfig()
	base.WelcomeComplete = true
	base.Language = "en"
	raw, err := json.Marshal(base)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	if agents != nil {
		doc["agents"] = agents
	}
	out, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfgPath, append(out, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	return cfgPath
}

func stubMigrateTTY(t *testing.T, isTTY bool, input string) {
	t.Helper()
	prevTerm, prevIn, prevOut := migrateTerminal, migratePromptIn, migratePromptOut
	migrateTerminal = func() bool { return isTTY }
	migratePromptIn = strings.NewReader(input)
	migratePromptOut = &bytes.Buffer{}
	t.Cleanup(func() {
		migrateTerminal = prevTerm
		migratePromptIn = prevIn
		migratePromptOut = prevOut
	})
}

func TestAgentMigrateInteractiveGateAtEntry(t *testing.T) {
	shareDir := t.TempDir()
	isolateAgentDirs(t, shareDir)
	writeMigrateConfig(t, nil)
	stubMigrateTTY(t, false, "")

	// Non-interactive without --yes exits 2 even when there are no legacy entries.
	code, _, stderr := runAgentCmd(t, "migrate")
	if code != 2 {
		t.Fatalf("non-interactive migrate exit=%d, want 2; stderr=%s", code, stderr)
	}

	// --json without --yes exits 2 with interactive_required on stderr and empty stdout.
	stubMigrateTTY(t, true, "y\n")
	code, stdout, stderr := runAgentCmd(t, "migrate", "--json")
	if code != 2 || stdout != "" {
		t.Fatalf("migrate --json without --yes exit=%d, want 2; out=%q err=%q", code, stdout, stderr)
	}
	var errResp struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(stderr), &errResp); err != nil {
		t.Fatalf("unmarshal error json: %v\n%s", err, stderr)
	}
	if errResp.Error.Code != "interactive_required" {
		t.Fatalf("error code=%q, want interactive_required; err=%s", errResp.Error.Code, stderr)
	}
}

func TestAgentMigrateDryRunZeroWritesTextAndJSON(t *testing.T) {
	shareDir := t.TempDir()
	agentsDir := filepath.Join(shareDir, "agents")
	binRoot := t.TempDir()
	isolateAgentDirs(t, shareDir)
	writeCustomAgentDef(t, agentsDir, "taken", `{"schema_version":2,"name":"taken","path":"sh","args":{"start":["-c"]},"session":{"mode":"none"}}`)
	config.ReloadAgentDefinitions()

	cfgPath := writeMigrateConfig(t, map[string]any{
		"agy-1": map[string]any{
			"dialect": "agy",
			"path":    filepath.Join(binRoot, "agy-1"),
		},
		"opencode": map[string]any{
			"schema_version": 1,
		},
		"taken": map[string]any{
			"dialect": "agy",
			"path":    filepath.Join(binRoot, "taken"),
		},
		"broken": map[string]any{
			"dialect": "no-such-builtin",
		},
	})
	beforeCfg, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}

	stubMigrateTTY(t, false, "")
	code, out, errOut := runAgentCmd(t, "migrate", "--dry-run", "--clean-config", "--json")
	if code != 1 {
		t.Fatalf("dry-run with conflict/error exit=%d, want 1; out=%s err=%s", code, out, errOut)
	}

	var res migrateJSONResult
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		t.Fatalf("unmarshal dry-run json: %v\n%s", err, out)
	}
	if !res.DryRun || !res.CleanConfig {
		t.Fatalf("expected dry_run=true clean_config=true: %+v", res)
	}
	if res.Summary.Total != 4 || res.Summary.Migrate != 1 || res.Summary.CleanOnly != 1 || res.Summary.Conflict != 1 || res.Summary.Error != 1 || res.Summary.Written != 0 || res.Summary.Cleaned != 0 {
		t.Fatalf("unexpected summary: %+v", res.Summary)
	}

	// Text-mode --dry-run must also show target path, base built-in, and Schema v2
	// validation state consistently across conflict/clean_only/error items.
	code, textOut, _ := runAgentCmd(t, "migrate", "--dry-run", "--clean-config")
	if code != 1 {
		t.Fatalf("text dry-run exit=%d, want 1; out=%s", code, textOut)
	}
	takenTarget := filepath.Join(agentsDir, "taken.json")
	for _, want := range []string{
		"conflict taken:",
		takenTarget,
		"base=agy",
		"schema v2: valid",
		"schema v2: invalid",
	} {
		if !strings.Contains(textOut, want) {
			t.Fatalf("text dry-run output missing %q:\n%s", want, textOut)
		}
	}

	// Zero writes: agy-1.json must not exist and config.json must be byte-identical.
	if _, err := os.Stat(filepath.Join(agentsDir, "agy-1.json")); !os.IsNotExist(err) {
		t.Fatalf("dry-run created agy-1.json: err=%v", err)
	}
	afterCfg, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(afterCfg) != string(beforeCfg) {
		t.Fatal("dry-run modified config.json")
	}
}

func TestAgentMigrateExplicitEmptyNameRefusesWithoutWrites(t *testing.T) {
	shareDir := t.TempDir()
	binRoot := t.TempDir()
	isolateAgentDirs(t, shareDir)

	cfgPath := writeMigrateConfig(t, map[string]any{
		"agy-1": map[string]any{
			"dialect": "agy",
			"path":    filepath.Join(binRoot, "agy-1"),
		},
		"agy-2": map[string]any{
			"dialect": "agy",
			"path":    filepath.Join(binRoot, "agy-2"),
		},
	})
	beforeCfg, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	stubMigrateTTY(t, false, "")

	code, _, stderr := runAgentCmd(t, "migrate", "--yes", "--clean-config", "")
	if code != 1 {
		t.Fatalf("migrate with explicit empty name exit=%d, want 1; stderr=%s", code, stderr)
	}
	if _, err := os.Stat(filepath.Join(shareDir, "agents")); !os.IsNotExist(err) {
		t.Fatalf("empty name must not create agents dir: err=%v", err)
	}
	afterCfg, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(afterCfg) != string(beforeCfg) {
		t.Fatal("empty name modified config.json")
	}
}

func TestAgentMigrateSingleNameEndToEndAndCheck(t *testing.T) {
	shareDir := t.TempDir()
	binDir := t.TempDir()
	binPath := buildHelperBinary(t, binDir, "agy-1")
	isolateAgentDirs(t, shareDir)

	cfgPath := writeMigrateConfig(t, map[string]any{
		"agy-1": map[string]any{
			"dialect": "agy",
			"path":    binPath,
		},
		"agy-2": map[string]any{
			"dialect": "agy",
			"path":    binPath,
		},
	})
	stubMigrateTTY(t, false, "")

	// Unknown name exits 1.
	code, _, _ := runAgentCmd(t, "migrate", "--yes", "missing-agent")
	if code != 1 {
		t.Fatalf("migrate missing-agent exit=%d, want 1", code)
	}

	// Migrate only agy-1 with --clean-config --json.
	code, out, errOut := runAgentCmd(t, "migrate", "--yes", "--clean-config", "--json", "agy-1")
	if code != 0 {
		t.Fatalf("migrate agy-1 exit=%d, want 0; out=%s err=%s", code, out, errOut)
	}
	var res migrateJSONResult
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		t.Fatalf("unmarshal migrate json: %v\n%s", err, out)
	}
	if res.Summary.Written != 1 || res.Summary.Cleaned != 1 || !res.ConfigCleaned || res.BackupPath == "" {
		t.Fatalf("unexpected migrate result: %+v", res)
	}

	// agy-2 must remain untouched in config.json and not written yet.
	if _, err := os.Stat(filepath.Join(shareDir, "agents", "agy-2.json")); !os.IsNotExist(err) {
		t.Fatalf("single-name migrate should not write agy-2.json: err=%v", err)
	}
	cfgBytes, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(cfgBytes), `"agy-1"`) || !strings.Contains(string(cfgBytes), `"agy-2"`) {
		t.Fatalf("config.json did not clean only agy-1:\n%s", string(cfgBytes))
	}

	// End-to-end: kander agent list and kander agent check recognize agy-1.
	code, listOut, _ := runAgentCmd(t, "list", "--json")
	if code != 0 || !strings.Contains(listOut, `"name":"agy-1"`) {
		t.Fatalf("agent list did not show migrated agy-1 (code=%d):\n%s", code, listOut)
	}
	code, checkOut, checkErr := runAgentCmd(t, "check", "agy-1", "--json")
	if code != 0 {
		t.Fatalf("agent check agy-1 failed (code=%d): out=%s err=%s", code, checkOut, checkErr)
	}
}

func TestAgentMigrateInteractivePromptAndNoEntries(t *testing.T) {
	shareDir := t.TempDir()
	binRoot := t.TempDir()
	isolateAgentDirs(t, shareDir)

	// No legacy entries with --yes --json returns empty list and exits 0.
	writeMigrateConfig(t, nil)
	stubMigrateTTY(t, false, "")
	code, out, _ := runAgentCmd(t, "migrate", "--yes", "--json")
	if code != 0 {
		t.Fatalf("empty migrate --yes --json exit=%d, want 0; out=%s", code, out)
	}
	var emptyRes migrateJSONResult
	if err := json.Unmarshal([]byte(out), &emptyRes); err != nil {
		t.Fatalf("unmarshal empty json: %v\n%s", err, out)
	}
	if len(emptyRes.Items) != 0 || emptyRes.Summary.Total != 0 {
		t.Fatalf("unexpected empty result: %+v", emptyRes)
	}

	// Interactive cancel ("n") writes nothing and exits 1.
	writeMigrateConfig(t, map[string]any{
		"agy-1": map[string]any{
			"dialect": "agy",
			"path":    filepath.Join(binRoot, "agy-1"),
		},
	})
	stubMigrateTTY(t, true, "n\n")
	code, _, _ = runAgentCmd(t, "migrate")
	if code != 1 {
		t.Fatalf("cancelled interactive migrate exit=%d, want 1", code)
	}
	if _, err := os.Stat(filepath.Join(shareDir, "agents", "agy-1.json")); !os.IsNotExist(err) {
		t.Fatalf("cancelled migrate should not write agy-1.json: err=%v", err)
	}

	// Interactive confirm ("y") writes the file, exits 0, and gives accurate manual-clean guidance.
	stubMigrateTTY(t, true, "y\n")
	code, out, errOut := runAgentCmd(t, "migrate")
	if code != 0 {
		t.Fatalf("confirmed interactive migrate exit=%d, want 0; out=%s err=%s", code, out, errOut)
	}
	if _, err := os.Stat(filepath.Join(shareDir, "agents", "agy-1.json")); err != nil {
		t.Fatalf("confirmed migrate did not write agy-1.json: %v", err)
	}
	if strings.Contains(out, "re-run with --clean-config") {
		t.Fatalf("post-write hint must not instruct re-running --clean-config on already written files:\n%s", out)
	}
}
