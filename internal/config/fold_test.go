package config

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/testassert"
)

func TestReviewRolesArePMQAAndSecurityWithAutoDefaults(t *testing.T) {
	setupHome(t)
	testassert.DeepEq(t, ReviewRoles, []string{"PMQA", "Security"}, "ReviewRoles=%v", ReviewRoles)
	cfg, err := Validate(minimalPayload(nil))
	testassert.NoErr(t, err)
	for _, scale := range TaskScales {
		if len(cfg.ReviewStages[scale]) != 2 {
			t.Fatalf("%s stages=%v", scale, cfg.ReviewStages[scale])
		}
		for _, role := range ReviewRoles {
			got, err := ReviewStageFor(cfg, scale, role)
			testassert.False(t, err != nil || got != "auto", "%s.%s=%s %v", scale, role, got, err)
			testassert.HasKey(t, cfg.Reviewers[scale], role, "missing reviewer %s.%s", scale, role)
			testassert.HasKey(t, cfg.Models.ReviewRoles, role, "missing models.review_roles.%s", role)
		}
		for _, legacy := range []string{"PM", "QA", "CSA", "Hacker"} {
			testassert.NoKey(t, cfg.ReviewStages[scale], legacy, "legacy role materialized: %s.%s", scale, legacy)
		}
	}
}

func TestSavedSixKeyConfigFoldsIntegratedSkipToAuto(t *testing.T) {
	setupHome(t)
	six := map[string]any{}
	for _, role := range []string{"PM", "QA", "CSA", "Hacker"} {
		six[role] = "auto"
	}
	six["PMQA"] = "skip"
	six["Security"] = "skip"
	cfg, err := Validate(minimalPayload(map[string]any{
		"review_stages": map[string]any{"large": cloneRawObject(six), "small": cloneRawObject(six)},
	}))
	testassert.NoErr(t, err)
	for _, scale := range TaskScales {
		if cfg.ReviewStages[scale]["PMQA"] != "auto" || cfg.ReviewStages[scale]["Security"] != "auto" {
			t.Fatalf("%s folded to skip: %v", scale, cfg.ReviewStages[scale])
		}
	}
}

func TestLegacyRoleKeysFoldByFixedRulesAndSaveWritesTwoRoles(t *testing.T) {
	root := setupHome(t)
	t.Setenv(EnvConfig, filepath.Join(root, "config.json"))
	cfg, err := Validate(minimalPayload(map[string]any{
		"review_stages": map[string]any{
			"large": map[string]any{"PM": "required", "PMQA": "skip"},
			"small": map[string]any{"CSA": "auto", "Hacker": "skip", "Security": "skip"},
		},
		"reviewers": map[string]any{
			"large": map[string]any{"QA": "claude", "PMQA": defaultAgentName()},
			"small": map[string]any{"CSA": "cursor"},
		},
		"models": map[string]any{"review_roles": map[string]any{
			"CSA": map[string]any{
				"model": "csa-model", "effort": "high",
				"large_model": "csa-large", "small_model": "csa-small",
				"large_effort": "xhigh", "small_effort": "low",
				"large_agent": "cursor", "small_agent": "grok",
			},
			"Security": map[string]any{"model": ""},
		}},
	}))
	testassert.NoErr(t, err)
	if cfg.ReviewStages["large"]["PMQA"] != "required" {
		t.Fatalf("stages large=%v", cfg.ReviewStages["large"])
	}
	if cfg.ReviewStages["small"]["Security"] != "auto" {
		t.Fatalf("stages small=%v", cfg.ReviewStages["small"])
	}
	if ReviewerFor(cfg, "large", "PMQA") != "claude" {
		t.Fatalf("reviewers large=%v", cfg.Reviewers["large"])
	}
	if ReviewerFor(cfg, "small", "Security") != "cursor" {
		t.Fatalf("reviewers small=%v", cfg.Reviewers["small"])
	}
	entry := cfg.Models.ReviewRoles["Security"]
	want := map[string]string{
		"model": "csa-model", "effort": "high",
		"large_model": "csa-large", "small_model": "csa-small",
		"large_effort": "xhigh", "small_effort": "low",
		"large_agent": "cursor", "small_agent": "grok",
	}
	for field, value := range want {
		if entry[field] != value {
			t.Fatalf("models.%s=%q want %q in %+v", field, entry[field], value, entry)
		}
	}
	testassert.NoErr(t, testassert.ErrOf(Save(cfg)))
	data, err := os.ReadFile(filepath.Join(root, "config.json"))
	testassert.NoErr(t, err)
	var raw map[string]any
	testassert.NoErr(t, json.Unmarshal(data, &raw))
	assertSavedTwoRoles(t, raw)
}

func TestConflictingConstituentReviewersAndModelsUseSourceOrder(t *testing.T) {
	setupHome(t)
	cfg, err := Validate(minimalPayload(map[string]any{
		"reviewers": map[string]any{
			"PM": "codex", "QA": "claude",
			"CSA": "cursor", "Hacker": "grok",
		},
		"models": map[string]any{"review_roles": map[string]any{
			"PM":     map[string]any{"model": "pm-model", "large_agent": "codex"},
			"QA":     map[string]any{"model": "qa-model", "large_agent": "claude"},
			"CSA":    map[string]any{"effort": "high"},
			"Hacker": map[string]any{"effort": "low"},
		}},
	}))
	testassert.NoErr(t, err)
	// First non-default wins. defaultAgentName is codex, so PM:codex is skipped and QA:claude wins.
	if ReviewerFor(cfg, "large", "PMQA") != "claude" {
		t.Fatalf("PMQA reviewer=%s", ReviewerFor(cfg, "large", "PMQA"))
	}
	if ReviewerFor(cfg, "large", "Security") != "cursor" {
		t.Fatalf("Security reviewer=%s", ReviewerFor(cfg, "large", "Security"))
	}
	if cfg.Models.ReviewRoles["PMQA"]["model"] != "pm-model" || cfg.Models.ReviewRoles["PMQA"]["large_agent"] != "codex" {
		t.Fatalf("PMQA models=%v", cfg.Models.ReviewRoles["PMQA"])
	}
	if cfg.Models.ReviewRoles["Security"]["effort"] != "high" {
		t.Fatalf("Security models=%v", cfg.Models.ReviewRoles["Security"])
	}
	cfg, err = Validate(minimalPayload(map[string]any{
		"reviewers": map[string]any{"PM": "grok", "QA": "cursor"},
	}))
	testassert.NoErr(t, err)
	if ReviewerFor(cfg, "small", "PMQA") != "grok" {
		t.Fatalf("first constituent should win: %s", ReviewerFor(cfg, "small", "PMQA"))
	}
}

func TestFlatLegacyReviewKeysFoldTheSameWay(t *testing.T) {
	setupHome(t)
	cfg, err := Validate(minimalPayload(map[string]any{
		"review_stages": map[string]any{"PM": "required", "QA": "skip", "CSA": "auto", "Hacker": "required"},
		"reviewers":     map[string]any{"PM": "claude", "QA": "codex", "CSA": "cursor", "Hacker": "codex"},
	}))
	testassert.NoErr(t, err)
	for _, scale := range TaskScales {
		if cfg.ReviewStages[scale]["PMQA"] != "required" || cfg.ReviewStages[scale]["Security"] != "required" {
			t.Fatalf("%s stages=%v", scale, cfg.ReviewStages[scale])
		}
		if ReviewerFor(cfg, scale, "PMQA") != "claude" || ReviewerFor(cfg, scale, "Security") != "cursor" {
			t.Fatalf("%s reviewers=%v", scale, cfg.Reviewers[scale])
		}
	}
}

func TestOverlayLegacyRolesFoldHasOverrideAndSaveTwoKeys(t *testing.T) {
	root := setupHome(t)
	t.Setenv(EnvConfig, filepath.Join(root, "config.json"))
	scope, err := Validate(minimalPayload(nil))
	testassert.NoErr(t, err)
	testassert.NoErr(t, testassert.ErrOf(Save(scope)))
	overlay := map[string]any{
		"review_stages": map[string]any{"large": map[string]any{"PM": "required", "QA": "auto"}},
		"reviewers":     map[string]any{"large": map[string]any{"QA": "claude"}},
		"models":        map[string]any{"review_roles": map[string]any{"CSA": map[string]any{"model": "from-csa"}}},
	}
	testassert.True(t, OverlayHasReviewPath(overlay, "review_stages", "large", "PMQA"), "PM overlay must count as PMQA override")
	testassert.True(t, OverlayHasReviewPath(overlay, "reviewers", "large", "PMQA"), "QA overlay must count as PMQA reviewer override")
	testassert.True(t, OverlayHasReviewPath(overlay, "models", "review_roles", "Security", "model"), "CSA model overlay must count as Security override")
	merged, err := MergeOverlayOnRaw(mustDocument(t, scope), overlay)
	testassert.NoErr(t, err)
	if merged.ReviewStages["large"]["PMQA"] != "required" {
		t.Fatalf("merged stages=%v", merged.ReviewStages["large"])
	}
	if ReviewerFor(merged, "large", "PMQA") != "claude" {
		t.Fatalf("merged reviewers=%v", merged.Reviewers["large"])
	}
	if merged.Models.ReviewRoles["Security"]["model"] != "from-csa" {
		t.Fatalf("merged models=%v", merged.Models.ReviewRoles["Security"])
	}
	path := filepath.Join(root, OverlayFilename)
	testassert.NoErr(t, testassert.ErrOf(SaveOverlayIfUnchanged(path, overlay, map[string]any{})))
	data, err := os.ReadFile(path)
	testassert.NoErr(t, err)
	var saved map[string]any
	testassert.NoErr(t, json.Unmarshal(data, &saved))
	assertSavedTwoRoles(t, saved)
}

func TestRepositoryStyleSixKeyOverlayLoads(t *testing.T) {
	setupHome(t)
	overlay := map[string]any{
		"review_stages": map[string]any{
			"large": map[string]any{
				"CSA": "skip", "Hacker": "skip", "PM": "skip",
				"PMQA": "required", "QA": "skip", "Security": "skip",
			},
			"small": map[string]any{
				"CSA": "skip", "Hacker": "skip", "PM": "skip",
				"PMQA": "required", "QA": "skip", "Security": "skip",
			},
		},
	}
	cfg, err := MergeOverlayOnRaw(minimalPayload(nil), overlay)
	testassert.NoErr(t, err)
	if cfg.ReviewStages["large"]["PMQA"] != "required" || cfg.ReviewStages["large"]["Security"] != "skip" {
		t.Fatalf("repo overlay fold=%v", cfg.ReviewStages["large"])
	}
}

func TestFormatConfigLinesListOnlyTwoRoles(t *testing.T) {
	setupHome(t)
	cfg := DefaultConfig()
	cfg.WelcomeComplete = true
	lines, err := FormatConfigLines(cfg, "")
	testassert.NoErr(t, err)
	joined := strings.Join(lines, "\n")
	for _, legacy := range []string{"CSA=", "Hacker="} {
		testassert.NotContains(t, joined, legacy, "legacy role in summary: %s\n%s", legacy, joined)
	}
	testassert.False(t, !strings.Contains(joined, "PMQA=") || !strings.Contains(joined, "Security="), "missing current roles:\n%s", joined)
	raw, err := json.Marshal(cfg)
	testassert.NoErr(t, err)
	var encoded map[string]any
	testassert.NoErr(t, json.Unmarshal(raw, &encoded))
	assertSavedTwoRoles(t, encoded)
}

func mustDocument(t *testing.T, cfg *Config) map[string]any {
	t.Helper()
	raw, err := DocumentFromConfig(cfg)
	testassert.NoErr(t, err)
	return raw
}

func assertSavedTwoRoles(t *testing.T, raw map[string]any) {
	t.Helper()
	legacy := []string{"PM", "QA", "CSA", "Hacker"}
	if stages, ok := raw["review_stages"].(map[string]any); ok {
		assertNoLegacyRoleKeys(t, "review_stages", stages, legacy)
	}
	if reviewers, ok := raw["reviewers"].(map[string]any); ok {
		assertNoLegacyRoleKeys(t, "reviewers", reviewers, legacy)
	}
	if models, ok := raw["models"].(map[string]any); ok {
		if roles, ok := models["review_roles"].(map[string]any); ok {
			for _, name := range legacy {
				testassert.NoKey(t, roles, name, "models.review_roles still has %s: %v", name, roles)
			}
		}
	}
}

func assertNoLegacyRoleKeys(t *testing.T, section string, obj map[string]any, legacy []string) {
	t.Helper()
	for key, value := range obj {
		if nested, ok := value.(map[string]any); ok {
			assertNoLegacyRoleKeys(t, section+"."+key, nested, legacy)
			continue
		}
		for _, name := range legacy {
			testassert.NotEq(t, key, name, "%s still has %s: %v", section, name, obj)
		}
	}
}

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
			testassert.NoErr(t, err, "Validate")
			testassert.Eq(t, len(cfg.Ignored), 0, "legacy keys must not be reported as ignored: %+v", cfg.Ignored)
			for _, tier := range ExecutionTiers {
				testassert.CheckEq(t, cfg.KanbanAgents[tier], tc.wantAgents[tier], "agent[%s]", tier)
				testassert.CheckEq(t, KanbanModelFor(cfg.Models.Kanban["claude"], tier), tc.wantModels[tier], "model[%s]", tier)
				testassert.CheckEq(t, KanbanEffortFor(cfg.Models.Kanban["claude"], tier), tc.wantEffort[tier], "effort[%s]", tier)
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
		testassert.NoErr(t, err)
		testassert.False(t, cfg.KanbanAgents["frontier"] != "agy" || cfg.KanbanAgents["hard"] != "claude" ||
			cfg.KanbanAgents["standard"] != "codex" || cfg.KanbanAgents["routine"] != "codex", "agents=%v", cfg.KanbanAgents)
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
		testassert.NoErr(t, err)
		testassert.False(t, cfg.KanbanAgents["hard"] != "grok" || cfg.KanbanAgents["frontier"] != "grok" ||
			cfg.KanbanAgents["standard"] != "codex" || cfg.KanbanAgents["routine"] != "cursor", "agents=%v", cfg.KanbanAgents)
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
	testassert.NoErr(t, os.WriteFile(path, original, 0o644))
	cfg, result, err := Repair(nil)
	testassert.NoErr(t, err)
	testassert.False(t, !result.Changed || result.BackupPath == "", "expected rewrite with backup, got %+v", result)
	backup, err := os.ReadFile(result.BackupPath)
	testassert.False(t, err != nil || !bytes.Equal(backup, original), "backup mismatch: err=%v", err)
	testassert.False(t, cfg.KanbanAgents["hard"] != "claude" || cfg.KanbanAgents["frontier"] != "claude" ||
		cfg.KanbanAgents["standard"] != "codex" || cfg.KanbanAgents["routine"] != "codex", "agents=%v", cfg.KanbanAgents)
	data, err := os.ReadFile(path)
	testassert.NoErr(t, err)
	var saved map[string]any
	testassert.NoErr(t, json.Unmarshal(data, &saved))
	agents := saved["kanban_agents"].(map[string]any)
	for _, legacy := range []string{"large", "small"} {
		testassert.NoKey(t, agents, legacy, "legacy kanban_agents.%s written back", legacy)
	}
	claude := saved["models"].(map[string]any)["kanban"].(map[string]any)["claude"].(map[string]any)
	for _, legacy := range []string{"large_model", "small_model", "large_effort", "small_effort"} {
		testassert.NoKey(t, claude, legacy, "legacy models.kanban.claude.%s written back", legacy)
	}
}

func TestFormatKanbanModelSummaryListsFourTiers(t *testing.T) {
	setupHome(t)
	cfg := DefaultConfig()
	summary := FormatKanbanModelSummary(cfg, "claude", cfg.Models.Kanban["claude"])
	for _, tier := range ExecutionTierDisplayOrder {
		testassert.Contains(t, summary, tier+" ", "summary missing tier %s: %q", tier, summary)
	}
	cursorSummary := FormatKanbanModelSummary(cfg, "cursor", cfg.Models.Kanban["cursor"])
	testassert.NotContains(t, cursorSummary, "(", "effortless agent summary must omit effort: %q", cursorSummary)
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
	testassert.NoErr(t, os.WriteFile(path, original, 0o644))
	overlay := map[string]any{
		"kanban_agents": map[string]any{"hard": "codex"},
		"models": map[string]any{
			"kanban": map[string]any{
				"codex": map[string]any{"hard_model": "codex-hard"},
			},
		},
	}
	beforeRaw, err := decodeJSON(original)
	testassert.NoErr(t, err)
	beforeMerged, err := MergeOverlayOnRaw(beforeRaw.(map[string]any), overlay)
	testassert.NoErr(t, err)
	if beforeMerged.KanbanAgents["frontier"] != "codex" {
		t.Fatalf("before repair: frontier=%q want codex", beforeMerged.KanbanAgents["frontier"])
	}
	if beforeMerged.Models.Kanban["codex"]["frontier_model"] != "codex-hard" {
		t.Fatalf("before repair: frontier_model=%q want codex-hard", beforeMerged.Models.Kanban["codex"]["frontier_model"])
	}

	_, res, err := Repair(nil)
	testassert.NoErr(t, err)
	testassert.False(t, !res.Changed || res.BackupPath == "", "expected repair with backup, got %+v", res)
	afterBytes, err := os.ReadFile(path)
	testassert.NoErr(t, err)
	afterRaw, err := decodeJSON(afterBytes)
	testassert.NoErr(t, err)
	afterDoc := afterRaw.(map[string]any)
	savedAgents := afterDoc["kanban_agents"].(map[string]any)
	testassert.NoKey(t, savedAgents, "frontier", "repair materialized unprovided kanban_agents.frontier: %v", savedAgents)
	testassert.NoKey(t, savedAgents, "hard", "repair materialized unprovided kanban_agents.hard: %v", savedAgents)
	testassert.False(t, savedAgents["routine"] != "codex" || savedAgents["standard"] != "codex", "expected folded routine/standard, got %v", savedAgents)

	afterMerged, err := MergeOverlayOnRaw(afterDoc, overlay)
	testassert.NoErr(t, err)
	if afterMerged.KanbanAgents["frontier"] != "codex" {
		t.Fatalf("after repair: frontier=%q want codex", afterMerged.KanbanAgents["frontier"])
	}
	if afterMerged.Models.Kanban["codex"]["frontier_model"] != "codex-hard" {
		t.Fatalf("after repair: frontier_model=%q want codex-hard", afterMerged.Models.Kanban["codex"]["frontier_model"])
	}

	_, second, err := Repair(nil)
	testassert.False(t, err != nil || second.Changed, "second repair must be a no-op: %+v, %v", second, err)
}
