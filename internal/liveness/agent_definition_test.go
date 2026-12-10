package liveness

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
)

func installGlobalAgent(t *testing.T, name, body string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, name+".json"), []byte(body), 0o600); err != nil {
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
}

func TestConfiguredProcessNameReverseLookup(t *testing.T) {
	installPOSIXFakes(t, true)
	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))
	installGlobalAgent(t, "wrapped", `{
  "schema_version": 2,
  "name": "wrapped",
  "path": "wrapped",
  "process_name": "node",
  "args": {"start": ["--session-id", "{session}"], "resume": ["--resume", "{session}"]},
  "session": {"mode": "generated"}
}`)
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	if _, err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	t.Setenv("KANBAN_TMUX_LIST_PANES", "%9\t$9\tnine\t@9\tnode\t0\twanted\t")
	got, err := ReverseLookup(context.Background(), backendFor(t, "tmux"), "tmux", TaskSession{Agent: "wrapped", Reference: "wanted"})
	if err != nil || got.Pane != "%9" {
		t.Fatalf("%+v %v", got, err)
	}
	if ParseTaskSession("- SESSION: wrapped wanted\n") == nil {
		t.Fatal("custom metadata rejected")
	}
}

func TestBuiltinPiProcessNameReverseLookup(t *testing.T) {
	installPOSIXFakes(t, true)
	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	if _, err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	t.Setenv("KANBAN_TMUX_LIST_PANES", "%8\t$8\teight\t@8\tnode\t0\twanted\t\n%9\t$9\tnine\t@9\tpi\t0\twanted\t")
	got, err := ReverseLookup(context.Background(), backendFor(t, "tmux"), "tmux", TaskSession{Agent: "pi", Reference: "wanted"})
	if err != nil || got.Pane != "%9" {
		t.Fatalf("%+v %v", got, err)
	}
}
