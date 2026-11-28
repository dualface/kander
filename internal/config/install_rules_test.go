package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func defaultRaw(t *testing.T) map[string]any {
	t.Helper()
	data, err := json.Marshal(DefaultConfig())
	if err != nil {
		t.Fatal(err)
	}
	raw, err := decodeJSON(data)
	if err != nil {
		t.Fatal(err)
	}
	return raw.(map[string]any)
}

func TestLegacyInstallRulesLoadCleanlyForBuiltinCustomAndInvalidTypes(t *testing.T) {
	setupHome(t)
	doc := defaultRaw(t)
	doc["welcome_complete"] = true
	doc["install_rules"] = "not-a-bool"
	doc["agents"] = map[string]any{
		"codex": map[string]any{"install_rules": false},
		"pi":    map[string]any{"install_rules": 123, "config_dir": "~/my-pi"},
		"wrapper": map[string]any{
			"path":          "claude",
			"dialect":       "claude",
			"install_rules": "invalid",
		},
	}
	path := writeScope(t, doc)

	cfg, err := Load(false)
	if err != nil {
		t.Fatalf("Load failed on legacy install_rules: %v", err)
	}
	if len(cfg.Ignored) != 0 {
		t.Fatalf("legacy install_rules must not produce config_ignored notices: %+v", cfg.Ignored)
	}
	if len(cfg.UnusableAgents) != 0 {
		t.Fatalf("legacy install_rules must not make custom agents unusable: %+v", cfg.UnusableAgents)
	}
	if !HasAgent(cfg, "wrapper") {
		t.Fatal("custom agent with legacy install_rules must stay usable")
	}
	if def := cfg.Agents["pi"]; def.ConfigDir != "~/my-pi" {
		t.Fatalf("pi config_dir lost: %+v", def)
	}
	if _, ok := cfg.Agents["codex"]; ok {
		t.Fatalf("built-in agent entry holding only legacy install_rules stayed: %+v", cfg.Agents["codex"])
	}
	encoded, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), "install_rules") {
		t.Fatalf("config JSON emitted install_rules: %s", encoded)
	}

	// Display view also produces zero ignored notices and no install_rules output.
	display, err := LoadWithDisplay(false)
	if err != nil {
		t.Fatal(err)
	}
	if len(display.Loaded.Ignored) != 0 || len(display.Display.Ignored) != 0 {
		t.Fatalf("display ignored: loaded=%+v shown=%+v", display.Loaded.Ignored, display.Display.Ignored)
	}
	shownJSON, err := json.Marshal(display.Display)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(shownJSON), "install_rules") {
		t.Fatalf("display JSON emitted install_rules: %s", shownJSON)
	}
	lines, err := FormatConfigLines(display.Display, "")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.Join(lines, "\n"), "install_rules") {
		t.Fatalf("FormatConfigLines mentioned install_rules: %v", lines)
	}

	// Repair drops legacy install_rules from config.json when rewriting.
	doc["launcher"] = "invalid-launcher"
	writeJSONFile(t, path, doc)
	if _, res, err := Repair(nil); err != nil || !res.Changed {
		t.Fatalf("Repair res=%+v err=%v", res, err)
	}
	repairedBytes, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(repairedBytes), "install_rules") {
		t.Fatalf("Repair kept install_rules in config.json: %s", repairedBytes)
	}
	repaired, err := Load(false)
	if err != nil || !HasAgent(repaired, "wrapper") || repaired.Agents["pi"].ConfigDir != "~/my-pi" {
		t.Fatalf("Repair damaged surviving agents: cfg=%+v err=%v", repaired, err)
	}
}

func TestLegacyInstallRulesDroppedOnSaveAndOverlaySave(t *testing.T) {
	setupHome(t)
	root := t.TempDir()
	main := initGitRepo(t, filepath.Join(root, "repo"))
	t.Chdir(main)
	scopePath := filepath.Join(root, "config.json")
	t.Setenv(EnvConfig, scopePath)

	scopeDoc := defaultRaw(t)
	scopeDoc["welcome_complete"] = true
	scopeDoc["install_rules"] = false
	scopeDoc["agents"] = map[string]any{
		"codex":   map[string]any{"install_rules": false},
		"wrapper": map[string]any{"path": "claude", "dialect": "claude", "install_rules": false},
	}
	writeJSONFile(t, scopePath, scopeDoc)

	overlayPath := filepath.Join(main, OverlayFilename)
	overlayDoc := map[string]any{
		"install_rules": false,
		"launcher":      "tmux",
		"agents": map[string]any{
			"codex":   map[string]any{"install_rules": false},
			"wrapper": map[string]any{"install_rules": "bad"},
		},
	}
	writeJSONFile(t, overlayPath, overlayDoc)

	// Loading with the overlay produces no ignored notices and keeps wrapper usable.
	loaded, err := Load(false)
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.Ignored) != 0 || len(loaded.UnusableAgents) != 0 || !HasAgent(loaded, "wrapper") {
		t.Fatalf("loaded ignored=%+v unusable=%+v hasWrapper=%v", loaded.Ignored, loaded.UnusableAgents, HasAgent(loaded, "wrapper"))
	}

	// Saving the scope config drops legacy install_rules while keeping wrapper.
	scopeCfg, err := LoadScope(false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Save(scopeCfg); err != nil {
		t.Fatal(err)
	}
	savedScope, err := os.ReadFile(scopePath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(savedScope), "install_rules") {
		t.Fatalf("Save kept install_rules in config.json: %s", savedScope)
	}

	// Saving the overlay drops legacy install_rules while keeping launcher.
	rawOverlay, err := ReadOverlayFile(overlayPath)
	if err != nil {
		t.Fatal(err)
	}
	updatedOverlay := cloneMap(rawOverlay)
	updatedOverlay["launcher"] = "foreground"
	if _, err := SaveOverlayIfUnchanged(overlayPath, updatedOverlay, rawOverlay); err != nil {
		t.Fatal(err)
	}
	savedOverlay, err := os.ReadFile(overlayPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(savedOverlay), "install_rules") {
		t.Fatalf("SaveOverlayIfUnchanged kept install_rules in overlay: %s", savedOverlay)
	}
	if !strings.Contains(string(savedOverlay), `"foreground"`) {
		t.Fatalf("SaveOverlayIfUnchanged lost overlay edit: %s", savedOverlay)
	}
}

func TestUpdateAtCreatesMissingConfig(t *testing.T) {
	file := filepath.Join(t.TempDir(), "kander", "config.json")
	if _, err := UpdateAt(file, func(cfg *Config) error {
		cfg.Launcher = "tmux"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	cfg, err := loadValidated(file, false)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Launcher != "tmux" || cfg.WelcomeComplete {
		t.Fatalf("launcher=%q welcome=%v", cfg.Launcher, cfg.WelcomeComplete)
	}
}
