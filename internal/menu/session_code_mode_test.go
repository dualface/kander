package menu

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
)

// codeModeSession is a Global-tab session over a scope file that holds agents.
func codeModeSession(t *testing.T, agents map[string]any) (*Session, string, string) {
	t.Helper()
	scope := filepath.Join(t.TempDir(), "config.json")
	t.Setenv(config.EnvConfig, scope)
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete, cfg.Language = true, "en"
	if _, err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	if agents != nil {
		var doc map[string]any
		data, _ := os.ReadFile(scope)
		if err := json.Unmarshal(data, &doc); err != nil {
			t.Fatal(err)
		}
		doc["agents"] = agents
		data, _ = json.Marshal(doc)
		if err := os.WriteFile(scope, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	loaded, err := config.LoadScope(false)
	if err != nil {
		t.Fatal(err)
	}
	session, err := NewSessionForTest(loaded)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	loc := config.OverlayLocation{ProjectRoot: dir, Path: filepath.Join(dir, config.OverlayFilename)}
	if err := session.AttachOverlay(loc, nil); err != nil {
		t.Fatal(err)
	}
	return session, scope, loc.Path
}

func savedAgents(t *testing.T, path string) map[string]any {
	t.Helper()
	var doc map[string]any
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	agents, _ := doc["agents"].(map[string]any)
	return agents
}

// The Global tab writes agents.claude.executor_code_mode and leaves every other
// key of agents.* as the file has it.
func TestOptionsWriteOnlyTheCodeModeKeyOfAgents(t *testing.T) {
	// Absolute paths of this platform: Windows does not take /opt/... as one.
	root := t.TempDir()
	agents := map[string]any{
		"claude": map[string]any{"path": filepath.Join(root, "claude", "bin", "claude"), "process_name": "claude", "config_dir": "~/.claude-work",
			"args": map[string]any{"start": []any{"--model", "{model}"}, "resume": []any{"--resume", "{session}"}}},
		"codex": map[string]any{"path": filepath.Join(root, "codex")},
	}
	session, scope, _ := codeModeSession(t, agents)
	before := savedAgents(t, scope)
	session.SetExecutorCodeMode(true)
	if _, err := session.Save(); err != nil {
		t.Fatal(err)
	}
	after := savedAgents(t, scope)
	claude, _ := after["claude"].(map[string]any)
	if claude["executor_code_mode"] != true {
		t.Fatalf("the switch was not saved: %v", after)
	}
	delete(claude, "executor_code_mode")
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("a Code Mode save changed agents.*:\nbefore %v\nafter  %v", before, after)
	}
}

// Without an agents.claude entry the save creates one that holds only the key,
// and turning the switch off again removes that entry.
func TestOptionsCreateACodeModeOnlyClaudeEntry(t *testing.T) {
	session, scope, _ := codeModeSession(t, map[string]any{"codex": map[string]any{"path": filepath.Join(t.TempDir(), "codex")}})
	session.SetExecutorCodeMode(true)
	if _, err := session.Save(); err != nil {
		t.Fatal(err)
	}
	agents := savedAgents(t, scope)
	if !reflect.DeepEqual(agents["claude"], map[string]any{"executor_code_mode": true}) {
		t.Fatalf("claude entry=%v", agents["claude"])
	}
	session.SetExecutorCodeMode(false)
	if _, err := session.Save(); err != nil {
		t.Fatal(err)
	}
	if agents := savedAgents(t, scope); agents["claude"] != nil || agents["codex"] == nil {
		t.Fatalf("agents after turning the switch off=%v", agents)
	}
}

// The Project tab never writes the host switch into the overlay.
func TestProjectTabNeverWritesCodeMode(t *testing.T) {
	session, scope, overlay := codeModeSession(t, nil)
	if err := session.SetTarget(config.TargetOverlay); err != nil {
		t.Fatal(err)
	}
	session.SetExecutorCodeMode(true)
	session.SetExtendedLaunchTimeouts(true)
	if _, err := session.Save(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(overlay)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	if _, found := doc["agents"]; found || doc["extended_launch_timeouts"] != true {
		t.Fatalf("overlay=%s", data)
	}
	if savedAgents(t, scope) != nil || session.ScopeDirty {
		t.Fatalf("the Project tab edit reached the scope: dirty=%t agents=%v", session.ScopeDirty, savedAgents(t, scope))
	}
}
