package config

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"

	"github.com/dualface/kander/v2/internal/testassert"
)

func TestInspectV1ConfigMigration(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")

	missing, err := InspectV1ConfigMigrationAt(path)
	testassert.NoErr(t, err, "missing file")
	testassert.False(t, missing.Exists, "missing file should not exist")
	testassert.Eq(t, missing.Path, path, "missing path")

	raw := `{
  "schema_version": 1,
  "welcome_complete": true,
  "language": "cn",
  "agent_language": "zh-CN",
  "launcher": "tmux",
  "install_rules": true,
  "rules": {"foo": "bar"},
  "kanban_agents": {
    "large": "codex",
    "small": "claude"
  },
  "models": {
    "kanban": {
      "codex": {
        "large_model": "gpt-5",
        "small_effort": "medium"
      }
    }
  },
  "agents": {
    "claude": {
      "install_rules": false,
      "config_dir": "/tmp/claude-custom"
    },
    "custom1": {
      "path": "/usr/local/bin/custom1",
      "args": {"start": ["--prompt"]}
    }
  },
  "tui": {"theme": "dark"}
}`
	testassert.NoErr(t, os.WriteFile(path, []byte(raw), 0o600), "write config")
	beforeBytes, err := os.ReadFile(path)
	testassert.NoErr(t, err, "read before")

	summary, err := InspectV1ConfigMigrationAt(path)
	testassert.NoErr(t, err, "inspect v1 config")
	testassert.True(t, summary.Exists, "exists")
	testassert.False(t, summary.HasServerURL, "no server url")
	testassert.True(t, slices.Equal(summary.PreservedKeys, []string{
		"agent_language",
		"agents.claude.config_dir",
		"kanban_agents",
		"language",
		"launcher",
		"models",
		"tui",
		"welcome_complete",
	}), "preserved keys: %v", summary.PreservedKeys)
	testassert.True(t, slices.Equal(summary.LegacyExecutionTiers, []string{
		"kanban_agents.large",
		"kanban_agents.small",
		"models.kanban.codex.large_model",
		"models.kanban.codex.small_effort",
	}), "legacy execution tiers: %v", summary.LegacyExecutionTiers)
	testassert.True(t, slices.Equal(summary.RetiredKeys, []string{
		"agents.claude.install_rules",
		"install_rules",
		"rules",
	}), "retired keys: %v", summary.RetiredKeys)
	testassert.True(t, slices.Equal(summary.LegacyInlineAgents, []string{"custom1"}), "legacy inline agents: %v", summary.LegacyInlineAgents)

	afterBytes, err := os.ReadFile(path)
	testassert.NoErr(t, err, "read after")
	testassert.Eq(t, string(afterBytes), string(beforeBytes), "read-only inspection must not modify file")
}

func TestInspectV1ConfigMigrationErrors(t *testing.T) {
	dir := t.TempDir()

	badJSON := filepath.Join(dir, "bad.json")
	testassert.NoErr(t, os.WriteFile(badJSON, []byte(`{"language":`), 0o600), "write malformed")
	_, err := InspectV1ConfigMigrationAt(badJSON)
	testassert.Err(t, err, "malformed json must error")

	nonObj := filepath.Join(dir, "array.json")
	testassert.NoErr(t, os.WriteFile(nonObj, []byte(`["not", "an", "object"]`), 0o600), "write array")
	_, err = InspectV1ConfigMigrationAt(nonObj)
	testassert.Err(t, err, "non-object json must error")

	if runtime.GOOS != "windows" && os.Geteuid() != 0 {
		unreadable := filepath.Join(dir, "unreadable.json")
		testassert.NoErr(t, os.WriteFile(unreadable, []byte(`{"language":"en"}`), 0o000), "write unreadable")
		t.Cleanup(func() { _ = os.Chmod(unreadable, 0o600) })
		_, err = InspectV1ConfigMigrationAt(unreadable)
		testassert.Err(t, err, "unreadable file must error")
	}
}
