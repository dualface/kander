package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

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
			if err != nil {
				t.Fatalf("Load failed on a retired rules key: %v", err)
			}
			if len(cfg.Ignored) != 0 {
				t.Fatalf("a retired rules key must not produce ignored notices: %+v", cfg.Ignored)
			}
			encoded, err := json.Marshal(cfg)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(encoded), `"rules"`) {
				t.Fatalf("config JSON emitted rules: %s", encoded)
			}
			display, err := LoadWithDisplay(false)
			if err != nil {
				t.Fatal(err)
			}
			if len(display.Loaded.Ignored) != 0 || len(display.Display.Ignored) != 0 {
				t.Fatalf("display ignored: loaded=%+v shown=%+v", display.Loaded.Ignored, display.Display.Ignored)
			}
			lines, err := FormatConfigLines(display.Display, "")
			if err != nil {
				t.Fatal(err)
			}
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
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(repaired), `"rules"`) {
				t.Fatalf("Repair kept rules in config.json: %s", repaired)
			}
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
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.Ignored) != 0 {
		t.Fatalf("loaded ignored=%+v", loaded.Ignored)
	}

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
	if strings.Contains(string(savedScope), `"rules"`) {
		t.Fatalf("Save kept rules in config.json: %s", savedScope)
	}
	if !strings.Contains(string(savedScope), `"tmux"`) {
		t.Fatalf("Save lost the launcher: %s", savedScope)
	}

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
	if strings.Contains(string(savedOverlay), `"rules"`) {
		t.Fatalf("SaveOverlayIfUnchanged kept rules in overlay: %s", savedOverlay)
	}
	if !strings.Contains(string(savedOverlay), `"foreground"`) {
		t.Fatalf("SaveOverlayIfUnchanged lost overlay edit: %s", savedOverlay)
	}
}
