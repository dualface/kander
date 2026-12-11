package menu

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
)

func TestProjectTabHardSwitchMirrorsKanbanAgentAndRestores(t *testing.T) {
	s, path := projectSession(t, func(cfg *config.Config) {
		cfg.KanbanAgent = "claude"
		for _, tier := range config.ExecutionTiers {
			cfg.KanbanAgents[tier] = "claude"
		}
	}, "")

	s.SetExecutionAgent("hard", "codex")
	if s.Config.KanbanAgent != "codex" {
		t.Fatalf("in-memory kanban_agent=%q want codex", s.Config.KanbanAgent)
	}
	saved := savedOverlay(t, s, path)
	if got, _ := config.OverlayGet(saved, "kanban_agent"); got != "codex" {
		t.Fatalf("overlay kanban_agent=%v want codex", got)
	}
	reloaded, err := config.MergeOverlayOnRaw(s.scopeRaw, saved)
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.KanbanAgent != "codex" || reloaded.KanbanAgents["hard"] != "codex" {
		t.Fatalf("reloaded kanban_agent=%q hard=%q", reloaded.KanbanAgent, reloaded.KanbanAgents["hard"])
	}

	// Restoring hard inheritance clears the mirrored kanban_agent too.
	if err := s.RestoreInherit("kanban_agents", "hard"); err != nil {
		t.Fatal(err)
	}
	if config.OverlayHas(s.overlayRaw, "kanban_agent") {
		t.Fatalf("RestoreInherit left kanban_agent in overlay: %#v", s.overlayRaw)
	}
	if s.Config.KanbanAgent != "claude" {
		t.Fatalf("after RestoreInherit kanban_agent=%q want claude", s.Config.KanbanAgent)
	}

	// Restoring the execution section also clears kanban_agent.
	s.SetExecutionAgent("hard", "codex")
	if err := s.RestoreSection("execution"); err != nil {
		t.Fatal(err)
	}
	if config.OverlayHas(s.overlayRaw, "kanban_agent") {
		t.Fatalf("RestoreSection left kanban_agent in overlay: %#v", s.overlayRaw)
	}
	if s.Config.KanbanAgent != "claude" {
		t.Fatalf("after RestoreSection kanban_agent=%q want claude", s.Config.KanbanAgent)
	}
}

func TestProjectTabEditingHardPreservesInheritedFrontierOnSparseConfig(t *testing.T) {
	dir := t.TempDir()
	globalPath := filepath.Join(dir, "config.json")
	projectPath := filepath.Join(dir, ".kander-config.json")
	t.Setenv(config.EnvConfig, globalPath)
	sparseGlobal := `{
  "schema_version": 1,
  "welcome_complete": true,
  "kanban_agent": "claude",
  "kanban_agents": {
    "routine": "claude",
    "standard": "claude"
  },
  "launcher": "foreground",
  "reviewers": {
    "large": {"PMQA": "codex", "Security": "codex"},
    "small": {"PMQA": "codex", "Security": "codex"}
  }
}
`
	if err := os.WriteFile(globalPath, []byte(sparseGlobal), 0o600); err != nil {
		t.Fatal(err)
	}
	sparseProject := `{
  "kanban_agents": {
    "hard": "claude"
  },
  "models": {
    "kanban": {
      "claude": {
        "hard_model": "claude-opus-custom",
        "hard_effort": "high"
      }
    }
  }
}
`
	if err := os.WriteFile(projectPath, []byte(sparseProject), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, err := config.Load(false)
	if err != nil {
		t.Fatal(err)
	}
	s, err := NewSession(cfg, false)
	if err != nil {
		t.Fatal(err)
	}
	overlay, err := config.ReadOverlayFile(projectPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AttachOverlay(config.OverlayLocation{Path: projectPath, Exists: true}, overlay); err != nil {
		t.Fatal(err)
	}
	setTarget(t, s, config.TargetOverlay)

	// Before editing hard, frontier inherits claude + claude-opus-custom + high from hard.
	if s.Config.KanbanAgents["frontier"] != "claude" ||
		s.Config.Models.Kanban["claude"]["frontier_model"] != "claude-opus-custom" ||
		s.Config.Models.Kanban["claude"]["frontier_effort"] != "high" {
		t.Fatalf("unexpected initial frontier: agent=%q claude=%v", s.Config.KanbanAgents["frontier"], s.Config.Models.Kanban["claude"])
	}

	// Switching hard to codex must preserve frontier's agent, model, and effort.
	s.SetExecutionAgent("hard", "codex")
	if s.Config.KanbanAgents["hard"] != "codex" {
		t.Fatalf("hard=%q want codex", s.Config.KanbanAgents["hard"])
	}
	if s.Config.KanbanAgents["frontier"] != "claude" ||
		s.Config.Models.Kanban["claude"]["frontier_model"] != "claude-opus-custom" ||
		s.Config.Models.Kanban["claude"]["frontier_effort"] != "high" {
		t.Fatalf("frontier drifted after switching hard: agent=%q claude=%v", s.Config.KanbanAgents["frontier"], s.Config.Models.Kanban["claude"])
	}

	saved := savedOverlay(t, s, projectPath)
	reloaded, err := config.MergeOverlayOnRaw(s.scopeRaw, saved)
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.KanbanAgents["hard"] != "codex" || reloaded.KanbanAgent != "codex" {
		t.Fatalf("reloaded hard=%q kanban_agent=%q", reloaded.KanbanAgents["hard"], reloaded.KanbanAgent)
	}
	if reloaded.KanbanAgents["frontier"] != "claude" ||
		reloaded.Models.Kanban["claude"]["frontier_model"] != "claude-opus-custom" ||
		reloaded.Models.Kanban["claude"]["frontier_effort"] != "high" {
		t.Fatalf("reloaded frontier drifted: agent=%q claude=%v", reloaded.KanbanAgents["frontier"], reloaded.Models.Kanban["claude"])
	}

	// Also verify editing hard's model directly when frontier shares the same agent and inherits model.
	s2, err := NewSession(cfg, false)
	if err != nil {
		t.Fatal(err)
	}
	sameAgentProject := `{"kanban_agents":{"hard":"codex"},"models":{"kanban":{"codex":{"hard_model":"codex-m1"}}}}`
	projectPath2 := filepath.Join(dir, ".kander-config-2.json")
	if err := os.WriteFile(projectPath2, []byte(sameAgentProject), 0o600); err != nil {
		t.Fatal(err)
	}
	overlay2, err := config.ReadOverlayFile(projectPath2)
	if err != nil {
		t.Fatal(err)
	}
	if err := s2.AttachOverlay(config.OverlayLocation{Path: projectPath2, Exists: true}, overlay2); err != nil {
		t.Fatal(err)
	}
	setTarget(t, s2, config.TargetOverlay)
	if s2.Config.Models.Kanban["codex"]["frontier_model"] != "codex-m1" {
		t.Fatalf("initial frontier_model=%q want codex-m1", s2.Config.Models.Kanban["codex"]["frontier_model"])
	}
	for _, f := range s2.ExecutionModelFieldsFor("hard") {
		if f.field == "hard_model" {
			s2.NoteModelOverride(f, "codex-m2")
		}
	}
	saved2 := savedOverlay(t, s2, projectPath2)
	reloaded2, err := config.MergeOverlayOnRaw(s2.scopeRaw, saved2)
	if err != nil {
		t.Fatal(err)
	}
	if reloaded2.Models.Kanban["codex"]["hard_model"] != "codex-m2" {
		t.Fatalf("hard_model=%q want codex-m2", reloaded2.Models.Kanban["codex"]["hard_model"])
	}
	if reloaded2.Models.Kanban["codex"]["frontier_model"] != "codex-m1" {
		t.Fatalf("frontier_model=%q want codex-m1", reloaded2.Models.Kanban["codex"]["frontier_model"])
	}
}

func TestRestoreExecutionSectionPreservesUnknownKanbanAgentAndClearsKnownMirror(t *testing.T) {
	t.Run("preserves unknown kanban_agent reference", func(t *testing.T) {
		s, path := projectSession(t, func(cfg *config.Config) {
			cfg.KanbanAgent = "claude"
			for _, tier := range config.ExecutionTiers {
				cfg.KanbanAgents[tier] = "claude"
			}
		}, `{"kanban_agent":"custom-host-agent","launcher":"foreground"}`)

		if !s.SectionHasOverrides("execution") {
			t.Fatal("expected launcher override to make execution section restorable")
		}
		if err := s.RestoreSection("execution"); err != nil {
			t.Fatal(err)
		}
		if s.SectionHasOverrides("execution") {
			t.Fatal("unknown kanban_agent alone must not count as a restorable execution override")
		}
		saved := savedOverlay(t, s, path)
		if got, ok := config.OverlayGet(saved, "kanban_agent"); !ok || got != "custom-host-agent" {
			t.Fatalf("saved kanban_agent=%v (present=%v), want custom-host-agent", got, ok)
		}
		if config.OverlayHas(saved, "launcher") {
			t.Fatalf("launcher override should have been removed: %#v", saved)
		}
		reloaded, err := config.MergeOverlayOnRaw(s.scopeRaw, saved)
		if err != nil {
			t.Fatal(err)
		}
		if reloaded.KanbanAgent != "custom-host-agent" {
			t.Fatalf("reloaded kanban_agent=%q want custom-host-agent", reloaded.KanbanAgent)
		}
	})

	t.Run("clears known mirrored kanban_agent", func(t *testing.T) {
		s, path := projectSession(t, func(cfg *config.Config) {
			cfg.KanbanAgent = "claude"
			for _, tier := range config.ExecutionTiers {
				cfg.KanbanAgents[tier] = "claude"
			}
		}, "")
		s.SetExecutionAgent("hard", "codex")
		if err := s.RestoreSection("execution"); err != nil {
			t.Fatal(err)
		}
		saved := savedOverlay(t, s, path)
		if config.OverlayHas(saved, "kanban_agent") {
			t.Fatalf("known mirrored kanban_agent should be cleared: %#v", saved)
		}
		reloaded, err := config.MergeOverlayOnRaw(s.scopeRaw, saved)
		if err != nil {
			t.Fatal(err)
		}
		if reloaded.KanbanAgent != "claude" || reloaded.KanbanAgents["hard"] != "claude" {
			t.Fatalf("reloaded kanban_agent=%q hard=%q want claude", reloaded.KanbanAgent, reloaded.KanbanAgents["hard"])
		}
	})
}
