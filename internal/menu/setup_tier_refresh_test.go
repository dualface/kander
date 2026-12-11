package menu

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
)

func TestSetupRefreshRewritesLegacyConfigWithBackup(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))
	t.Setenv("KANDER_CLIENT_HOME", filepath.Join(home, ".local", "share", "kander", "client"))
	cfgPath := filepath.Join(home, ".config", "kander", "config.json")
	t.Setenv(config.EnvConfig, cfgPath)
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o755); err != nil {
		t.Fatal(err)
	}
	original := []byte(`{
  "schema_version": 1,
  "welcome_complete": true,
  "kanban_agent": "claude",
  "kanban_agents": {
    "large": "claude",
    "small": "codex"
  },
  "chat_agent": "claude",
  "launcher": "foreground",
  "reviewers": {
    "large": {"PMQA": "codex", "Security": "codex"},
    "small": {"PMQA": "codex", "Security": "codex"}
  },
  "models": {
    "kanban": {
      "claude": {
        "model": "",
        "large_model": "opus",
        "small_model": "sonnet",
        "large_effort": "high",
        "small_effort": "medium"
      }
    }
  },
  "language": "en",
  "agent_language": "en"
}
`)
	if err := os.WriteFile(cfgPath, original, 0o600); err != nil {
		t.Fatal(err)
	}

	outcome := RunInstallSteps(SetupOptions{Source: SetupRefresh})
	foundUpdate := false
	for _, file := range outcome.Files {
		if file.Path == cfgPath && file.Op == FileUpdate {
			foundUpdate = true
		}
	}
	if !foundUpdate {
		t.Fatalf("expected update record for %s, got %+v", cfgPath, outcome.Files)
	}

	entries, err := os.ReadDir(filepath.Dir(cfgPath))
	if err != nil {
		t.Fatal(err)
	}
	backupFound := false
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "config.json.bak.") {
			backupData, err := os.ReadFile(filepath.Join(filepath.Dir(cfgPath), entry.Name()))
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(backupData, original) {
				t.Fatalf("backup content mismatch")
			}
			backupFound = true
		}
	}
	if !backupFound {
		t.Fatalf("missing config.json.bak.* backup next to %s", cfgPath)
	}

	rewritten, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(rewritten, &doc); err != nil {
		t.Fatal(err)
	}
	agents := doc["kanban_agents"].(map[string]any)
	for _, legacy := range []string{"large", "small"} {
		if _, exists := agents[legacy]; exists {
			t.Fatalf("legacy key kanban_agents.%s remained after SetupRefresh", legacy)
		}
	}
	for _, tier := range config.ExecutionTiers {
		if _, exists := agents[tier]; !exists {
			t.Fatalf("missing tier kanban_agents.%s after SetupRefresh", tier)
		}
	}
	claude := doc["models"].(map[string]any)["kanban"].(map[string]any)["claude"].(map[string]any)
	for _, legacy := range []string{"large_model", "small_model", "large_effort", "small_effort"} {
		if _, exists := claude[legacy]; exists {
			t.Fatalf("legacy key models.kanban.claude.%s remained after SetupRefresh", legacy)
		}
	}
}
