package config

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/rules"
)

func defaultRaw(t *testing.T) map[string]any {
	t.Helper()
	data, err := json.Marshal(DefaultConfig())
	testassert.NoErr(t, err)
	raw, err := decodeJSON(data)
	testassert.NoErr(t, err)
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
	}
	path := writeScope(t, doc)

	cfg, err := Load(false)
	testassert.NoErr(t, err, "Load failed on legacy install_rules")
	testassert.Eq(t, len(cfg.Ignored), 0, "legacy install_rules must not produce config_ignored notices: %+v", cfg.Ignored)
	if def := cfg.Agents["pi"]; def.ConfigDir != "~/my-pi" {
		t.Fatalf("pi config_dir lost: %+v", def)
	}
	if _, ok := cfg.Agents["codex"]; ok {
		t.Fatalf("built-in agent entry holding only legacy install_rules stayed: %+v", cfg.Agents["codex"])
	}
	encoded, err := json.Marshal(cfg)
	testassert.NoErr(t, err)
	testassert.NotContains(t, string(encoded), "install_rules", "config JSON emitted install_rules: %s", encoded)

	// Display view also produces zero ignored notices and no install_rules output.
	display, err := LoadWithDisplay(false)
	testassert.NoErr(t, err)
	testassert.False(t, len(display.Loaded.Ignored) != 0 || len(display.Display.Ignored) != 0, "display ignored: loaded=%+v shown=%+v", display.Loaded.Ignored, display.Display.Ignored)
	shownJSON, err := json.Marshal(display.Display)
	testassert.NoErr(t, err)
	testassert.NotContains(t, string(shownJSON), "install_rules", "display JSON emitted install_rules: %s", shownJSON)
	lines, err := FormatConfigLines(display.Display, "")
	testassert.NoErr(t, err)
	testassert.NotContains(t, strings.Join(lines, "\n"), "install_rules", "FormatConfigLines mentioned install_rules: %v", lines)

	// Repair drops legacy install_rules from config.json when rewriting.
	doc["launcher"] = "invalid-launcher"
	writeJSONFile(t, path, doc)
	if _, res, err := Repair(nil); err != nil || !res.Changed {
		t.Fatalf("Repair res=%+v err=%v", res, err)
	}
	repairedBytes, err := os.ReadFile(path)
	testassert.NoErr(t, err)
	testassert.NotContains(t, string(repairedBytes), "install_rules", "Repair kept install_rules in config.json: %s", repairedBytes)
	repaired, err := Load(false)
	testassert.False(t, err != nil || repaired.Agents["pi"].ConfigDir != "~/my-pi", "Repair damaged surviving agents: cfg=%+v err=%v", repaired, err)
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
		"codex": map[string]any{"install_rules": false},
		"pi":    map[string]any{"config_dir": "~/my-pi", "install_rules": false},
	}
	writeJSONFile(t, scopePath, scopeDoc)

	overlayPath := filepath.Join(main, OverlayFilename)
	overlayDoc := map[string]any{
		"install_rules": false,
		"launcher":      "tmux",
		"agents": map[string]any{
			"codex": map[string]any{"install_rules": false},
			"pi":    map[string]any{"install_rules": "bad"},
		},
	}
	writeJSONFile(t, overlayPath, overlayDoc)

	// Loading with the overlay produces no ignored notices.
	loaded, err := Load(false)
	testassert.NoErr(t, err)
	testassert.Eq(t, len(loaded.Ignored), 0, "loaded ignored=%+v", loaded.Ignored)

	// Saving the scope config drops legacy install_rules while keeping wrapper.
	scopeCfg, err := LoadScope(false)
	testassert.NoErr(t, err)
	testassert.NoErr(t, testassert.ErrOf(Save(scopeCfg)))
	savedScope, err := os.ReadFile(scopePath)
	testassert.NoErr(t, err)
	testassert.NotContains(t, string(savedScope), "install_rules", "Save kept install_rules in config.json: %s", savedScope)

	// Saving the overlay drops legacy install_rules while keeping launcher.
	rawOverlay, err := ReadOverlayFile(overlayPath)
	testassert.NoErr(t, err)
	updatedOverlay := cloneMap(rawOverlay)
	updatedOverlay["launcher"] = "foreground"
	testassert.NoErr(t, testassert.ErrOf(SaveOverlayIfUnchanged(overlayPath, updatedOverlay, rawOverlay)))
	savedOverlay, err := os.ReadFile(overlayPath)
	testassert.NoErr(t, err)
	testassert.NotContains(t, string(savedOverlay), "install_rules", "SaveOverlayIfUnchanged kept install_rules in overlay: %s", savedOverlay)
	testassert.Contains(t, string(savedOverlay), `"foreground"`, "SaveOverlayIfUnchanged lost overlay edit: %s", savedOverlay)
}

func TestUpdateAtCreatesMissingConfig(t *testing.T) {
	file := filepath.Join(t.TempDir(), "kander", "config.json")
	testassert.NoErr(t, testassert.ErrOf(UpdateAt(file, func(cfg *Config) error {
		cfg.Launcher = "tmux"
		return nil
	})))
	cfg, err := loadValidated(file, false)
	testassert.NoErr(t, err)
	testassert.False(t, cfg.Launcher != "tmux" || cfg.WelcomeComplete, "launcher=%q welcome=%v", cfg.Launcher, cfg.WelcomeComplete)
}

func TestOnlyClaudeDeclaresAProjectRulesFallback(t *testing.T) {
	for _, agent := range ExecutionAgents {
		spec, ok := RulesSpec(agent)
		testassert.True(t, ok, "%s: no rules spec", agent)
		want := ""
		if agent == "claude" {
			want = "AGENTS.md"
		}
		testassert.Eq(t, spec.ProjectFallback, want, "%s: ProjectFallback = %q, want %q", agent, spec.ProjectFallback, want)
	}
}

func TestReadRulesFileWarnsOnlyOnFallback(t *testing.T) {
	paths := InstallPaths{RulesDir: t.TempDir()}
	var warn bytes.Buffer
	data, err := ReadRulesFile(paths, "snippets/README.md", &warn)
	testassert.NoErr(t, err)
	if want, _ := rules.File("snippets/README.md"); string(data) != string(want) {
		t.Fatal("fallback must return the embedded copy")
	}
	if !strings.Contains(warn.String(), "kander doctor") || !strings.Contains(warn.String(), "snippets/README.md") {
		t.Fatalf("fallback hint missing: %q", warn.String())
	}
	testassert.NoErr(t, os.MkdirAll(filepath.Join(paths.RulesDir, "snippets"), 0o700))
	testassert.NoErr(t, os.WriteFile(filepath.Join(paths.RulesDir, "snippets", "README.md"), []byte("installed\n"), 0o600))
	warn.Reset()
	data, err = ReadRulesFile(paths, "snippets/README.md", &warn)
	if err != nil || string(data) != "installed\n" || warn.Len() != 0 {
		t.Fatalf("installed read: data=%q warn=%q err=%v", data, warn.String(), err)
	}
}

func TestRenderRulesTemplateFailsWhole(t *testing.T) {
	paths := InstallPaths{RulesDir: t.TempDir()}
	testassert.NoErr(t, os.MkdirAll(filepath.Join(paths.RulesDir, "templates"), 0o700))
	testassert.NoErr(t, os.WriteFile(filepath.Join(paths.RulesDir, "templates", "probe.md"), []byte("{{.A}}-{{.B}}"), 0o600))
	var warn bytes.Buffer
	out, err := RenderRulesTemplate(paths, "templates/probe.md", map[string]string{"A": "1", "B": "2"}, &warn)
	if err != nil || out != "1-2" || warn.Len() != 0 {
		t.Fatalf("out=%q warn=%q err=%v", out, warn.String(), err)
	}
	testassert.Err(t, testassert.ErrOf(RenderRulesTemplate(paths, "templates/probe.md", map[string]string{"A": "1"}, &warn)), "missing key must fail")
	out, err = RenderRulesTemplate(paths, "templates/README.md", map[string]string{}, &warn)
	if err != nil || out == "" || !strings.Contains(warn.String(), "kander doctor") {
		t.Fatalf("embedded template fallback: err=%v warn=%q", err, warn.String())
	}
}

// retiredRulesValues are values earlier versions wrote, or could have written,
// for the retired rules key: an object of switches, one with an unknown module
// and a non-boolean switch, and values of the wrong type.
var retiredRulesValues = map[string]any{
	"switches": map[string]any{"git": false, "task_groups": true, "review": false},
	"unknown":  map[string]any{"future_module": true, "code": "yes"},
	"string":   "off",
	"number":   7,
}

func TestRetiredRulesKeyLoadsCleanlyWithAnyValue(t *testing.T) {
	for name, value := range retiredRulesValues {
		t.Run(name, func(t *testing.T) {
			setupHome(t)
			doc := defaultRaw(t)
			doc["welcome_complete"] = true
			doc["rules"] = value
			path := writeScope(t, doc)

			cfg, err := Load(false)
			testassert.NoErr(t, err, "Load failed on a retired rules key")
			testassert.Eq(t, len(cfg.Ignored), 0, "a retired rules key must not produce ignored notices: %+v", cfg.Ignored)
			encoded, err := json.Marshal(cfg)
			testassert.NoErr(t, err)
			testassert.NotContains(t, string(encoded), `"rules"`, "config JSON emitted rules: %s", encoded)
			display, err := LoadWithDisplay(false)
			testassert.NoErr(t, err)
			testassert.False(t, len(display.Loaded.Ignored) != 0 || len(display.Display.Ignored) != 0, "display ignored: loaded=%+v shown=%+v", display.Loaded.Ignored, display.Display.Ignored)
			lines, err := FormatConfigLines(display.Display, "")
			testassert.NoErr(t, err)
			if text := strings.Join(lines, "\n"); strings.Contains(text, Text("tui.workflow")) || strings.Contains(text, "task_groups") {
				t.Fatalf("FormatConfigLines still shows rule modules: %v", lines)
			}

			// Repair rewrites the file without the retired key.
			doc["launcher"] = "invalid-launcher"
			writeJSONFile(t, path, doc)
			if _, res, err := Repair(nil); err != nil || !res.Changed {
				t.Fatalf("Repair res=%+v err=%v", res, err)
			}
			repaired, err := os.ReadFile(path)
			testassert.NoErr(t, err)
			testassert.NotContains(t, string(repaired), `"rules"`, "Repair kept rules in config.json: %s", repaired)
		})
	}
}

func TestRetiredRulesKeyDroppedOnSaveAndOverlaySave(t *testing.T) {
	setupHome(t)
	root := t.TempDir()
	main := initGitRepo(t, filepath.Join(root, "repo"))
	t.Chdir(main)
	scopePath := filepath.Join(root, "config.json")
	t.Setenv(EnvConfig, scopePath)

	scopeDoc := defaultRaw(t)
	scopeDoc["welcome_complete"] = true
	scopeDoc["rules"] = map[string]any{"git": false, "task_groups": false}
	scopeDoc["launcher"] = "tmux"
	writeJSONFile(t, scopePath, scopeDoc)

	overlayPath := filepath.Join(main, OverlayFilename)
	writeJSONFile(t, overlayPath, map[string]any{"rules": "bad", "launcher": "tmux"})

	loaded, err := Load(false)
	testassert.NoErr(t, err)
	testassert.Eq(t, len(loaded.Ignored), 0, "loaded ignored=%+v", loaded.Ignored)

	scopeCfg, err := LoadScope(false)
	testassert.NoErr(t, err)
	testassert.NoErr(t, testassert.ErrOf(Save(scopeCfg)))
	savedScope, err := os.ReadFile(scopePath)
	testassert.NoErr(t, err)
	testassert.NotContains(t, string(savedScope), `"rules"`, "Save kept rules in config.json: %s", savedScope)
	testassert.Contains(t, string(savedScope), `"tmux"`, "Save lost the launcher: %s", savedScope)

	rawOverlay, err := ReadOverlayFile(overlayPath)
	testassert.NoErr(t, err)
	updatedOverlay := cloneMap(rawOverlay)
	updatedOverlay["launcher"] = "foreground"
	testassert.NoErr(t, testassert.ErrOf(SaveOverlayIfUnchanged(overlayPath, updatedOverlay, rawOverlay)))
	savedOverlay, err := os.ReadFile(overlayPath)
	testassert.NoErr(t, err)
	testassert.NotContains(t, string(savedOverlay), `"rules"`, "SaveOverlayIfUnchanged kept rules in overlay: %s", savedOverlay)
	testassert.Contains(t, string(savedOverlay), `"foreground"`, "SaveOverlayIfUnchanged lost overlay edit: %s", savedOverlay)
}
