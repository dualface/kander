package menu

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
)

func installGlobalAgentDefs(t *testing.T, defs map[string]map[string]any) {
	t.Helper()
	dir := t.TempDir()
	for name, doc := range defs {
		doc["schema_version"] = 2
		doc["name"] = name
		data, err := json.Marshal(doc)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name+".json"), data, 0o600); err != nil {
			t.Fatal(err)
		}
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

func TestCustomAgentChoicesAndDisplayName(t *testing.T) {
	isolateOverlay(t)
	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	installGlobalAgentDefs(t, map[string]map[string]any{
		"helper": {
			"display_name": "Helper Agent",
			"path":         executable,
			"process_name": "node",
			"args":         map[string]any{"start": []string{"--session-id", "{session}"}, "resume": []string{"--resume", "{session}"}},
			"session":      map[string]any{"mode": "generated"},
		},
	})
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	cfg.KanbanAgents["large"] = "helper"
	cfg.KanbanAgents["small"] = "helper"
	if _, err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	cfg, err = config.Load(false)
	if err != nil {
		t.Fatal(err)
	}
	s, err := NewSessionForTest(cfg)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, choice := range s.ExecutionChoices() {
		if choice.Value == "helper" {
			found = true
			if choice.Label != "Helper Agent" {
				t.Fatalf("choice label = %q, want Helper Agent", choice.Label)
			}
		}
	}
	if !found {
		t.Fatal("custom agent absent")
	}
	if config.AgentProcessName("helper") != "node" {
		t.Fatalf("process_name = %q", config.AgentProcessName("helper"))
	}
}

func TestReviewerChoicesFollowReviewTemplates(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	installGlobalAgentDefs(t, map[string]map[string]any{
		"helper": {
			"path":    exe,
			"args":    map[string]any{"start": []string{}, "resume": []string{}, "review": []string{"--x"}},
			"session": map[string]any{"mode": "none"},
			"review": map[string]any{
				"cwd":         config.ReviewCWDRuntime,
				"output_name": "out.txt",
				"output":      map[string]any{"source": "file", "parse": "raw"},
			},
		},
		"plain": {
			"path":    exe,
			"args":    map[string]any{"start": []string{}, "resume": []string{}},
			"session": map[string]any{"mode": "none"},
		},
	})
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	s, err := NewSessionForTest(cfg)
	if err != nil {
		t.Fatal(err)
	}
	foundHelper, foundPlain := false, false
	for _, choice := range s.ReviewerChoicesFor("codex") {
		if choice.Value == "helper" {
			foundHelper = true
		}
		if choice.Value == "plain" {
			foundPlain = true
		}
	}
	if !foundHelper || foundPlain {
		t.Fatalf("reviewer choices=%v", s.ReviewerChoicesFor("codex"))
	}
}

func TestReviewModelFieldsHideCursorEffort(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	for _, scale := range config.TaskScales {
		cfg.Reviewers[scale]["PMQA"] = "cursor"
	}
	s, err := NewSessionForTest(cfg)
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range s.ReviewModelFieldsFor("PMQA", "large") {
		if field.field == "large_effort" || field.field == "effort" {
			t.Fatal("review effort shown for cursor")
		}
	}
}

func TestModelFieldsOmitTheModelAStartTemplateDoesNotTake(t *testing.T) {
	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	cfg.KanbanAgents["large"] = "droid"
	cfg.KanbanAgents["small"] = "claude"
	cfg.ChatAgent = "droid"
	s, err := NewSessionForTest(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if fields := s.ExecutionModelFieldsFor("large"); len(fields) != 0 {
		t.Fatalf("droid execution fields=%v", fields)
	}
	if fields := s.ChatModelFieldsFor(); len(fields) != 0 {
		t.Fatalf("droid chat fields=%v", fields)
	}
	if fields := s.ExecutionModelFieldsFor("small"); len(fields) == 0 {
		t.Fatal("claude execution fields missing")
	}
	s.Config.ChatAgent = "claude"
	if fields := s.ChatModelFieldsFor(); len(fields) == 0 {
		t.Fatal("claude chat fields missing")
	}
	// An agent that takes an effort but no model keeps its effort field.
	installGlobalAgentDefs(t, map[string]map[string]any{
		"effort-only": {
			"path":    "effort-only",
			"args":    map[string]any{"start": []string{"--effort", "{effort}"}, "resume": []string{}},
			"session": map[string]any{"mode": "none"},
		},
	})
	s.Config.KanbanAgents["large"] = "effort-only"
	s.Config.ChatAgent = "effort-only"
	for name, fields := range map[string][]ModelField{"execution": s.ExecutionModelFieldsFor("large"), "chat": s.ChatModelFieldsFor()} {
		if len(fields) != 1 || fields[0].FieldName() != "large_effort" && fields[0].FieldName() != "effort" {
			t.Fatalf("%s fields=%v", name, fields)
		}
	}
}
