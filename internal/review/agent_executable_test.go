package review

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
)

func TestReviewExecutableUsesRegistryAndEnvOverride(t *testing.T) {
	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	if _, err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, agent := range config.ReviewAgentNames() {
		key := strings.ToUpper(agent) + "_REVIEW_BIN"
		t.Setenv(key, "")
		settings, err := agentSettingsFor(agent, "PMQA", "large")
		if err != nil {
			t.Fatal(err)
		}
		if settings.executable != config.AgentExecutableName(agent) {
			t.Fatal(settings.executable)
		}
		t.Setenv(key, "review-only-wrapper")
		settings, err = agentSettingsFor(agent, "PMQA", "large")
		if err != nil || settings.executable != "review-only-wrapper" {
			t.Fatalf("%+v %v", settings, err)
		}
	}
	if _, err := agentSettingsFor("custom", "PMQA", "large"); err == nil {
		t.Fatal("custom reviewer accepted")
	}
	dir := t.TempDir()
	helperDef, err := json.Marshal(map[string]any{
		"schema_version": 2,
		"name":           "helper",
		"path":           exe,
		"args":           map[string]any{"start": []string{}, "resume": []string{}, "review": []string{"--review"}},
		"session":        map[string]any{"mode": "none"},
		"review": map[string]any{
			"cwd":                 config.ReviewCWDRuntime,
			"output_name":         "out.txt",
			"last_message_report": true,
			"output":              map[string]any{"source": "file", "parse": "raw"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "helper.json"), helperDef, 0o600); err != nil {
		t.Fatal(err)
	}
	prev := config.AgentDefinitionDirs
	config.AgentDefinitionDirs = func() []config.AgentDefinitionDir {
		return []config.AgentDefinitionDir{{Source: config.AgentSourceGlobal, Path: dir}}
	}
	config.ReloadAgentDefinitions()
	t.Cleanup(func() {
		config.AgentDefinitionDirs = prev
		config.ReloadAgentDefinitions()
	})
	settings, err := agentSettingsFor("helper", "PMQA", "large")
	if err != nil || settings.executable != exe {
		t.Fatalf("custom path fallback %+v %v", settings, err)
	}
	if !config.ReviewLastMessageReport("helper") {
		t.Fatal("ReviewLastMessageReport(helper) = false, want true")
	}
}
