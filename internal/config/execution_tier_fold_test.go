package config

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestExecutionTierLegacyFoldingAndPrecedence(t *testing.T) {
	setupHome(t)
	cases := []struct {
		name       string
		agents     map[string]any
		claude     map[string]any
		wantAgents map[string]string
		wantModels map[string]string
		wantEffort map[string]string
	}{
		{
			name:   "legacy_only_folds_to_four_tiers",
			agents: map[string]any{"large": "claude", "small": "codex"},
			claude: map[string]any{
				"large_model": "opus", "large_effort": "high",
				"small_model": "sonnet", "small_effort": "low",
			},
			wantAgents: map[string]string{"routine": "codex", "standard": "codex", "hard": "claude", "frontier": "claude"},
			wantModels: map[string]string{"routine": "sonnet", "standard": "sonnet", "hard": "opus", "frontier": "opus"},
			wantEffort: map[string]string{"routine": "low", "standard": "low", "hard": "high", "frontier": "high"},
		},
		{
			name:   "new_key_wins_over_legacy_key_in_same_doc",
			agents: map[string]any{"large": "claude", "frontier": "agy", "small": "codex", "routine": "cursor"},
			claude: map[string]any{
				"large_model": "opus", "frontier_model": "opus-max",
				"large_effort": "high", "frontier_effort": "max",
				"small_model": "sonnet", "routine_model": "haiku",
				"small_effort": "medium", "routine_effort": "low",
			},
			wantAgents: map[string]string{"routine": "cursor", "standard": "codex", "hard": "claude", "frontier": "agy"},
			wantModels: map[string]string{"routine": "haiku", "standard": "sonnet", "hard": "opus", "frontier": "opus-max"},
			wantEffort: map[string]string{"routine": "low", "standard": "medium", "hard": "high", "frontier": "max"},
		},
		{
			name:   "adjacent_tier_fallback_routine_from_standard_and_frontier_from_hard",
			agents: map[string]any{"standard": "codex", "hard": "claude"},
			claude: map[string]any{
				"standard_model": "std-m", "standard_effort": "low",
				"hard_model": "hard-m", "hard_effort": "max",
			},
			wantAgents: map[string]string{"routine": "codex", "standard": "codex", "hard": "claude", "frontier": "claude"},
			wantModels: map[string]string{"routine": "std-m", "standard": "std-m", "hard": "hard-m", "frontier": "hard-m"},
			wantEffort: map[string]string{"routine": "low", "standard": "low", "hard": "max", "frontier": "max"},
		},
		{
			name:   "missing_hard_and_standard_fall_back_to_kanban_agent_and_defaults",
			agents: map[string]any{"routine": "cursor"},
			claude: map[string]any{"routine_model": "haiku"},
			wantAgents: map[string]string{
				"routine": "cursor", "standard": "cursor", "hard": "cursor", "frontier": "cursor",
			},
			wantModels: map[string]string{
				"routine":  "haiku",
				"standard": DefaultModels().Kanban["claude"]["standard_model"],
				"hard":     DefaultModels().Kanban["claude"]["hard_model"],
				"frontier": DefaultModels().Kanban["claude"]["frontier_model"],
			},
			wantEffort: map[string]string{
				"routine":  DefaultModels().Kanban["claude"]["routine_effort"],
				"standard": DefaultModels().Kanban["claude"]["standard_effort"],
				"hard":     DefaultModels().Kanban["claude"]["hard_effort"],
				"frontier": DefaultModels().Kanban["claude"]["frontier_effort"],
			},
		},
		{
			name:   "explicit_empty_effort_and_model_do_not_trigger_adjacent_fallback",
			agents: map[string]any{"standard": "claude", "hard": "claude"},
			claude: map[string]any{
				"model":           "shared-m",
				"standard_model":  "std-m",
				"standard_effort": "medium",
				"routine_model":   "",
				"routine_effort":  "",
				"hard_model":      "hard-m",
				"hard_effort":     "high",
				"frontier_model":  "",
				"frontier_effort": "",
			},
			wantAgents: map[string]string{"routine": "claude", "standard": "claude", "hard": "claude", "frontier": "claude"},
			wantModels: map[string]string{"routine": "shared-m", "standard": "std-m", "hard": "hard-m", "frontier": "shared-m"},
			wantEffort: map[string]string{"routine": "", "standard": "medium", "hard": "high", "frontier": ""},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw := minimalPayload(map[string]any{
				"kanban_agents": tc.agents,
				"models":        map[string]any{"kanban": map[string]any{"claude": tc.claude}},
			})
			cfg, err := Validate(raw)
			if err != nil {
				t.Fatalf("Validate failed: %v", err)
			}
			if len(cfg.Ignored) != 0 {
				t.Fatalf("legacy keys must not be reported as ignored: %+v", cfg.Ignored)
			}
			for _, tier := range ExecutionTiers {
				if got := cfg.KanbanAgents[tier]; got != tc.wantAgents[tier] {
					t.Errorf("agent[%s]=%q want %q", tier, got, tc.wantAgents[tier])
				}
				if got := KanbanModelFor(cfg.Models.Kanban["claude"], tier); got != tc.wantModels[tier] {
					t.Errorf("model[%s]=%q want %q", tier, got, tc.wantModels[tier])
				}
				if got := KanbanEffortFor(cfg.Models.Kanban["claude"], tier); got != tc.wantEffort[tier] {
					t.Errorf("effort[%s]=%q want %q", tier, got, tc.wantEffort[tier])
				}
			}
		})
	}
}

func TestExecutionTierOverlayMixedLegacyAndNewKeys(t *testing.T) {
	setupHome(t)
	t.Run("scope_legacy_overlay_new", func(t *testing.T) {
		scope := minimalPayload(map[string]any{
			"kanban_agents": map[string]any{"large": "claude", "small": "codex"},
			"models": map[string]any{"kanban": map[string]any{
				"claude": map[string]any{"large_model": "opus", "small_model": "sonnet"},
			}},
		})
		overlay := map[string]any{
			"kanban_agents": map[string]any{"frontier": "agy"},
			"models": map[string]any{"kanban": map[string]any{
				"claude": map[string]any{"frontier_model": "opus-frontier"},
			}},
		}
		cfg, _, err := validateLayers(scope, overlay)
		if err != nil {
			t.Fatal(err)
		}
		if cfg.KanbanAgents["frontier"] != "agy" || cfg.KanbanAgents["hard"] != "claude" ||
			cfg.KanbanAgents["standard"] != "codex" || cfg.KanbanAgents["routine"] != "codex" {
			t.Fatalf("agents=%v", cfg.KanbanAgents)
		}
		if cfg.Models.Kanban["claude"]["frontier_model"] != "opus-frontier" ||
			cfg.Models.Kanban["claude"]["hard_model"] != "opus" ||
			cfg.Models.Kanban["claude"]["standard_model"] != "sonnet" ||
			cfg.Models.Kanban["claude"]["routine_model"] != "sonnet" {
			t.Fatalf("claude=%v", cfg.Models.Kanban["claude"])
		}
	})

	t.Run("scope_new_overlay_legacy", func(t *testing.T) {
		scope := minimalPayload(map[string]any{
			"kanban_agents": map[string]any{"routine": "cursor", "standard": "codex", "hard": "claude", "frontier": "agy"},
			"models": map[string]any{"kanban": map[string]any{
				"claude": map[string]any{
					"routine_model": "haiku", "standard_model": "sonnet",
					"hard_model": "opus", "frontier_model": "opus-max",
				},
			}},
		})
		overlay := map[string]any{
			"kanban_agents": map[string]any{"large": "grok"},
			"models": map[string]any{"kanban": map[string]any{
				"claude": map[string]any{"small_model": "overlay-small"},
			}},
		}
		cfg, _, err := validateLayers(scope, overlay)
		if err != nil {
			t.Fatal(err)
		}
		if cfg.KanbanAgents["hard"] != "grok" || cfg.KanbanAgents["frontier"] != "grok" ||
			cfg.KanbanAgents["standard"] != "codex" || cfg.KanbanAgents["routine"] != "cursor" {
			t.Fatalf("agents=%v", cfg.KanbanAgents)
		}
		if cfg.Models.Kanban["claude"]["routine_model"] != "overlay-small" ||
			cfg.Models.Kanban["claude"]["standard_model"] != "overlay-small" ||
			cfg.Models.Kanban["claude"]["hard_model"] != "opus" ||
			cfg.Models.Kanban["claude"]["frontier_model"] != "opus-max" {
			t.Fatalf("claude=%v", cfg.Models.Kanban["claude"])
		}
	})
}

func TestRepairRewritesLegacyExecutionKeysAndBacksUp(t *testing.T) {
	setupHome(t)
	path := filepath.Join(t.TempDir(), "config.json")
	t.Setenv(EnvConfig, path)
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
  }
}
`)
	if err := os.WriteFile(path, original, 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, result, err := Repair(nil)
	if err != nil {
		t.Fatal(err)
	}
	if !result.Changed || result.BackupPath == "" {
		t.Fatalf("expected rewrite with backup, got %+v", result)
	}
	backup, err := os.ReadFile(result.BackupPath)
	if err != nil || !bytes.Equal(backup, original) {
		t.Fatalf("backup mismatch: err=%v", err)
	}
	if cfg.KanbanAgents["hard"] != "claude" || cfg.KanbanAgents["frontier"] != "claude" ||
		cfg.KanbanAgents["standard"] != "codex" || cfg.KanbanAgents["routine"] != "codex" {
		t.Fatalf("agents=%v", cfg.KanbanAgents)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var saved map[string]any
	if err := json.Unmarshal(data, &saved); err != nil {
		t.Fatal(err)
	}
	agents := saved["kanban_agents"].(map[string]any)
	for _, legacy := range []string{"large", "small"} {
		if _, exists := agents[legacy]; exists {
			t.Fatalf("legacy kanban_agents.%s written back", legacy)
		}
	}
	claude := saved["models"].(map[string]any)["kanban"].(map[string]any)["claude"].(map[string]any)
	for _, legacy := range []string{"large_model", "small_model", "large_effort", "small_effort"} {
		if _, exists := claude[legacy]; exists {
			t.Fatalf("legacy models.kanban.claude.%s written back", legacy)
		}
	}
}

func TestFormatKanbanModelSummaryListsFourTiers(t *testing.T) {
	setupHome(t)
	cfg := DefaultConfig()
	summary := FormatKanbanModelSummary(cfg, "claude", cfg.Models.Kanban["claude"])
	for _, tier := range ExecutionTierDisplayOrder {
		if !strings.Contains(summary, tier+" ") {
			t.Fatalf("summary missing tier %s: %q", tier, summary)
		}
	}
	cursorSummary := FormatKanbanModelSummary(cfg, "cursor", cfg.Models.Kanban["cursor"])
	if strings.Contains(cursorSummary, "(") {
		t.Fatalf("effortless agent summary must omit effort: %q", cursorSummary)
	}
}

func TestRepairPreservesSparseExecutionExplicitnessForProjectOverlay(t *testing.T) {
	setupHome(t)
	path := filepath.Join(t.TempDir(), "config.json")
	t.Setenv(EnvConfig, path)
	original := []byte(`{
  "schema_version": 1,
  "welcome_complete": true,
  "kanban_agent": "claude",
  "kanban_agents": {
    "small": "codex"
  },
  "launcher": "foreground",
  "reviewers": {
    "large": {"PMQA": "codex", "Security": "codex"},
    "small": {"PMQA": "codex", "Security": "codex"}
  },
  "models": {
    "kanban": {
      "codex": {
        "small_model": "codex-small"
      }
    }
  }
}
`)
	if err := os.WriteFile(path, original, 0o644); err != nil {
		t.Fatal(err)
	}
	overlay := map[string]any{
		"kanban_agents": map[string]any{"hard": "codex"},
		"models": map[string]any{
			"kanban": map[string]any{
				"codex": map[string]any{"hard_model": "codex-hard"},
			},
		},
	}
	beforeRaw, err := decodeJSON(original)
	if err != nil {
		t.Fatal(err)
	}
	beforeMerged, err := MergeOverlayOnRaw(beforeRaw.(map[string]any), overlay)
	if err != nil {
		t.Fatal(err)
	}
	if beforeMerged.KanbanAgents["frontier"] != "codex" {
		t.Fatalf("before repair: frontier=%q want codex", beforeMerged.KanbanAgents["frontier"])
	}
	if beforeMerged.Models.Kanban["codex"]["frontier_model"] != "codex-hard" {
		t.Fatalf("before repair: frontier_model=%q want codex-hard", beforeMerged.Models.Kanban["codex"]["frontier_model"])
	}

	_, res, err := Repair(nil)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Changed || res.BackupPath == "" {
		t.Fatalf("expected repair with backup, got %+v", res)
	}
	afterBytes, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	afterRaw, err := decodeJSON(afterBytes)
	if err != nil {
		t.Fatal(err)
	}
	afterDoc := afterRaw.(map[string]any)
	savedAgents := afterDoc["kanban_agents"].(map[string]any)
	if _, exists := savedAgents["frontier"]; exists {
		t.Fatalf("repair materialized unprovided kanban_agents.frontier: %v", savedAgents)
	}
	if _, exists := savedAgents["hard"]; exists {
		t.Fatalf("repair materialized unprovided kanban_agents.hard: %v", savedAgents)
	}
	if savedAgents["routine"] != "codex" || savedAgents["standard"] != "codex" {
		t.Fatalf("expected folded routine/standard, got %v", savedAgents)
	}

	afterMerged, err := MergeOverlayOnRaw(afterDoc, overlay)
	if err != nil {
		t.Fatal(err)
	}
	if afterMerged.KanbanAgents["frontier"] != "codex" {
		t.Fatalf("after repair: frontier=%q want codex", afterMerged.KanbanAgents["frontier"])
	}
	if afterMerged.Models.Kanban["codex"]["frontier_model"] != "codex-hard" {
		t.Fatalf("after repair: frontier_model=%q want codex-hard", afterMerged.Models.Kanban["codex"]["frontier_model"])
	}

	_, second, err := Repair(nil)
	if err != nil || second.Changed {
		t.Fatalf("second repair must be a no-op: %+v, %v", second, err)
	}
}
