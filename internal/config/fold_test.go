package config

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

func TestReviewRolesArePMQAAndSecurityWithAutoDefaults(t *testing.T) {
	setupHome(t)
	testassert.DeepEq(t, ReviewRoles, []string{"PMQA", "Security"})
	cfg := mustValidate(t, minimalPayload(nil))
	for _, scale := range TaskScales {
		testassert.MapLen(t, cfg.ReviewStages[scale], 2, "%s stages", scale)
		for _, role := range ReviewRoles {
			got, err := ReviewStageFor(cfg, scale, role)
			testassert.NoErr(t, err, "%s.%s", scale, role)
			testassert.Eq(t, got, "auto", "%s.%s", scale, role)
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
	six := map[string]any{"PM": "auto", "QA": "auto", "CSA": "auto", "Hacker": "auto", "PMQA": "skip", "Security": "skip"}
	cfg := mustValidate(t, minimalPayload(map[string]any{
		"review_stages": map[string]any{"large": cloneRawObject(six), "small": cloneRawObject(six)},
	}))
	for _, scale := range TaskScales {
		testassert.Eq(t, cfg.ReviewStages[scale]["PMQA"], "auto", "%s folded to skip", scale)
		testassert.Eq(t, cfg.ReviewStages[scale]["Security"], "auto", "%s folded to skip", scale)
	}
}

func TestSelfStageFoldsBetweenSkipAndAuto(t *testing.T) {
	setupHome(t)
	for _, tc := range []struct{ first, second, want string }{
		{"skip", "self", "self"},
		{"self", "auto", "auto"},
		{"self", "required", "required"},
	} {
		cfg := mustValidate(t, minimalPayload(map[string]any{
			"review_stages": map[string]any{"PM": tc.first, "QA": tc.second, "CSA": tc.second, "Hacker": tc.first},
		}))
		for _, scale := range TaskScales {
			testassert.Eq(t, cfg.ReviewStages[scale]["PMQA"], tc.want, "%s %s+%s", scale, tc.first, tc.second)
			testassert.Eq(t, cfg.ReviewStages[scale]["Security"], tc.want, "%s %s+%s", scale, tc.second, tc.first)
		}
	}
}

func TestLegacyRoleKeysFoldByFixedRulesAndSaveWritesTwoRoles(t *testing.T) {
	root := setupHome(t)
	path := filepath.Join(root, "config.json")
	t.Setenv(EnvConfig, path)
	cfg := mustValidate(t, minimalPayload(map[string]any{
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
	testassert.Eq(t, cfg.ReviewStages["large"]["PMQA"], "required")
	testassert.Eq(t, cfg.ReviewStages["small"]["Security"], "auto")
	testassert.Eq(t, ReviewerFor(cfg, "large", "PMQA"), "claude")
	testassert.Eq(t, ReviewerFor(cfg, "small", "Security"), "cursor")
	want := map[string]string{
		"model": "csa-model", "effort": "high",
		"large_model": "csa-large", "small_model": "csa-small",
		"large_effort": "xhigh", "small_effort": "low",
		"large_agent": "cursor", "small_agent": "grok",
	}
	for field, value := range want {
		testassert.Eq(t, cfg.Models.ReviewRoles["Security"][field], value, "models.%s", field)
	}
	testassert.NoErr(t, testassert.ErrOf(Save(cfg)))
	assertSavedTwoRoles(t, testkit.ReadJSON[map[string]any](t, path))
}

func TestConflictingConstituentReviewersAndModelsUseSourceOrder(t *testing.T) {
	setupHome(t)
	cfg := mustValidate(t, minimalPayload(map[string]any{
		"reviewers": map[string]any{"PM": "codex", "QA": "claude", "CSA": "cursor", "Hacker": "grok"},
		"models": map[string]any{"review_roles": map[string]any{
			"PM":     map[string]any{"model": "pm-model", "large_agent": "codex"},
			"QA":     map[string]any{"model": "qa-model", "large_agent": "claude"},
			"CSA":    map[string]any{"effort": "high"},
			"Hacker": map[string]any{"effort": "low"},
		}},
	}))
	testassert.Eq(t, ReviewerFor(cfg, "large", "PMQA"), "claude")
	testassert.Eq(t, ReviewerFor(cfg, "large", "Security"), "cursor")
	testassert.Eq(t, cfg.Models.ReviewRoles["PMQA"]["model"], "pm-model")
	testassert.Eq(t, cfg.Models.ReviewRoles["PMQA"]["large_agent"], "codex")
	testassert.Eq(t, cfg.Models.ReviewRoles["Security"]["effort"], "high")
	cfg = mustValidate(t, minimalPayload(map[string]any{"reviewers": map[string]any{"PM": "grok", "QA": "cursor"}}))
	testassert.Eq(t, ReviewerFor(cfg, "small", "PMQA"), "grok", "first constituent should win")
}

func TestFlatLegacyReviewKeysFoldTheSameWay(t *testing.T) {
	setupHome(t)
	cfg := mustValidate(t, minimalPayload(map[string]any{
		"review_stages": map[string]any{"PM": "required", "QA": "skip", "CSA": "auto", "Hacker": "required"},
		"reviewers":     map[string]any{"PM": "claude", "QA": "codex", "CSA": "cursor", "Hacker": "codex"},
	}))
	for _, scale := range TaskScales {
		testassert.Eq(t, cfg.ReviewStages[scale]["PMQA"], "required", "%s stages", scale)
		testassert.Eq(t, cfg.ReviewStages[scale]["Security"], "required", "%s stages", scale)
		testassert.Eq(t, ReviewerFor(cfg, scale, "PMQA"), "claude", "%s reviewers", scale)
		testassert.Eq(t, ReviewerFor(cfg, scale, "Security"), "cursor", "%s reviewers", scale)
	}
}

func TestOverlayLegacyRolesFoldHasOverrideAndSaveTwoKeys(t *testing.T) {
	root := setupHome(t)
	t.Setenv(EnvConfig, filepath.Join(root, "config.json"))
	scope := mustValidate(t, minimalPayload(nil))
	testassert.NoErr(t, testassert.ErrOf(Save(scope)))
	overlay := map[string]any{
		"review_stages": map[string]any{"large": map[string]any{"PM": "required", "QA": "auto"}},
		"reviewers":     map[string]any{"large": map[string]any{"QA": "claude"}},
		"models":        map[string]any{"review_roles": map[string]any{"CSA": map[string]any{"model": "from-csa"}}},
	}
	testassert.True(t, OverlayHasReviewPath(overlay, "review_stages", "large", "PMQA"), "PM overlay must count as PMQA override")
	testassert.True(t, OverlayHasReviewPath(overlay, "reviewers", "large", "PMQA"), "QA overlay must count as PMQA reviewer override")
	testassert.True(t, OverlayHasReviewPath(overlay, "models", "review_roles", "Security", "model"), "CSA model overlay must count as Security override")
	merged := mustMergeOverlayOnRaw(t, mustDocument(t, scope), overlay)
	testassert.Eq(t, merged.ReviewStages["large"]["PMQA"], "required")
	testassert.Eq(t, ReviewerFor(merged, "large", "PMQA"), "claude")
	testassert.Eq(t, merged.Models.ReviewRoles["Security"]["model"], "from-csa")
	path := filepath.Join(root, OverlayFilename)
	testassert.NoErr(t, testassert.ErrOf(SaveOverlayIfUnchanged(path, overlay, map[string]any{})))
	assertSavedTwoRoles(t, testkit.ReadJSON[map[string]any](t, path))
}

func TestRepositoryStyleSixKeyOverlayLoads(t *testing.T) {
	setupHome(t)
	six := map[string]any{"CSA": "skip", "Hacker": "skip", "PM": "skip", "PMQA": "required", "QA": "skip", "Security": "skip"}
	cfg := mustMergeOverlayOnRaw(t, minimalPayload(nil), map[string]any{
		"review_stages": map[string]any{"large": cloneRawObject(six), "small": cloneRawObject(six)},
	})
	testassert.Eq(t, cfg.ReviewStages["large"]["PMQA"], "required")
	testassert.Eq(t, cfg.ReviewStages["large"]["Security"], "skip")
}

func TestFormatConfigLinesListOnlyTwoRoles(t *testing.T) {
	setupHome(t)
	cfg := completeDefaultConfig()
	joined := mustFormatLines(t, cfg)
	for _, legacy := range []string{"CSA=", "Hacker="} {
		testassert.NotContains(t, joined, legacy, "legacy role in summary")
	}
	testassert.Contains(t, joined, "PMQA=")
	testassert.Contains(t, joined, "Security=")
	var encoded map[string]any
	testassert.NoErr(t, json.Unmarshal(testkit.MarshalJSON(t, cfg), &encoded))
	assertSavedTwoRoles(t, encoded)
}

func assertSavedTwoRoles(t *testing.T, raw map[string]any) {
	t.Helper()
	legacy := []string{"PM", "QA", "CSA", "Hacker"}
	for _, key := range []string{"review_stages", "reviewers"} {
		if sec, ok := raw[key].(map[string]any); ok {
			assertNoLegacyRoleKeys(t, key, sec, legacy)
		}
	}
	if models, ok := raw["models"].(map[string]any); ok {
		if roles, ok := models["review_roles"].(map[string]any); ok {
			for _, name := range legacy {
				testassert.NoKey(t, roles, name, "models.review_roles still has %s", name)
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
	defClaude := DefaultModels().Kanban["claude"]
	cases := []struct {
		name       string
		agents     map[string]any
		claude     map[string]any
		wantAgents map[string]string
		wantModels map[string]string
		wantEffort map[string]string
	}{
		{
			name:       "legacy_only_folds_to_four_tiers",
			agents:     map[string]any{"large": "claude", "small": "codex"},
			claude:     map[string]any{"large_model": "opus", "large_effort": "high", "small_model": "sonnet", "small_effort": "low"},
			wantAgents: map[string]string{"routine": "codex", "standard": "codex", "hard": "claude", "frontier": "claude"},
			wantModels: map[string]string{"routine": "sonnet", "standard": "sonnet", "hard": "opus", "frontier": "opus"},
			wantEffort: map[string]string{"routine": "low", "standard": "low", "hard": "high", "frontier": "high"},
		},
		{
			name:   "new_key_wins_over_legacy_key_in_same_doc",
			agents: map[string]any{"large": "claude", "frontier": "agy", "small": "codex", "routine": "cursor"},
			claude: map[string]any{
				"large_model": "opus", "frontier_model": "opus-max", "large_effort": "high", "frontier_effort": "max",
				"small_model": "sonnet", "routine_model": "haiku", "small_effort": "medium", "routine_effort": "low",
			},
			wantAgents: map[string]string{"routine": "cursor", "standard": "codex", "hard": "claude", "frontier": "agy"},
			wantModels: map[string]string{"routine": "haiku", "standard": "sonnet", "hard": "opus", "frontier": "opus-max"},
			wantEffort: map[string]string{"routine": "low", "standard": "medium", "hard": "high", "frontier": "max"},
		},
		{
			name:       "adjacent_tier_fallback_routine_from_standard_and_frontier_from_hard",
			agents:     map[string]any{"standard": "codex", "hard": "claude"},
			claude:     map[string]any{"standard_model": "std-m", "standard_effort": "low", "hard_model": "hard-m", "hard_effort": "max"},
			wantAgents: map[string]string{"routine": "codex", "standard": "codex", "hard": "claude", "frontier": "claude"},
			wantModels: map[string]string{"routine": "std-m", "standard": "std-m", "hard": "hard-m", "frontier": "hard-m"},
			wantEffort: map[string]string{"routine": "low", "standard": "low", "hard": "max", "frontier": "max"},
		},
		{
			name:       "missing_hard_and_standard_fall_back_to_kanban_agent_and_defaults",
			agents:     map[string]any{"routine": "cursor"},
			claude:     map[string]any{"routine_model": "haiku"},
			wantAgents: map[string]string{"routine": "cursor", "standard": "cursor", "hard": "cursor", "frontier": "cursor"},
			wantModels: map[string]string{"routine": "haiku", "standard": defClaude["standard_model"], "hard": defClaude["hard_model"], "frontier": defClaude["frontier_model"]},
			wantEffort: map[string]string{"routine": defClaude["routine_effort"], "standard": defClaude["standard_effort"], "hard": defClaude["hard_effort"], "frontier": defClaude["frontier_effort"]},
		},
		{
			name:   "explicit_empty_effort_and_model_do_not_trigger_adjacent_fallback",
			agents: map[string]any{"standard": "claude", "hard": "claude"},
			claude: map[string]any{
				"model": "shared-m", "standard_model": "std-m", "standard_effort": "medium",
				"routine_model": "", "routine_effort": "", "hard_model": "hard-m", "hard_effort": "high",
				"frontier_model": "", "frontier_effort": "",
			},
			wantAgents: map[string]string{"routine": "claude", "standard": "claude", "hard": "claude", "frontier": "claude"},
			wantModels: map[string]string{"routine": "shared-m", "standard": "std-m", "hard": "hard-m", "frontier": "shared-m"},
			wantEffort: map[string]string{"routine": "", "standard": "medium", "hard": "high", "frontier": ""},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := mustValidate(t, minimalPayload(map[string]any{
				"kanban_agents": tc.agents,
				"models":        map[string]any{"kanban": map[string]any{"claude": tc.claude}},
			}))
			testassert.Len(t, cfg.Ignored, 0, "legacy keys must not be reported as ignored")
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
	cases := []struct {
		name       string
		scopeA     map[string]any
		scopeM     map[string]any
		overlayA   map[string]any
		overlayM   map[string]any
		wantAgents map[string]string
		wantModels map[string]string
	}{
		{
			name:       "scope_legacy_overlay_new",
			scopeA:     map[string]any{"large": "claude", "small": "codex"},
			scopeM:     map[string]any{"large_model": "opus", "small_model": "sonnet"},
			overlayA:   map[string]any{"frontier": "agy"},
			overlayM:   map[string]any{"frontier_model": "opus-frontier"},
			wantAgents: map[string]string{"frontier": "agy", "hard": "claude", "standard": "codex", "routine": "codex"},
			wantModels: map[string]string{"frontier_model": "opus-frontier", "hard_model": "opus", "standard_model": "sonnet", "routine_model": "sonnet"},
		},
		{
			name:       "scope_new_overlay_legacy",
			scopeA:     map[string]any{"routine": "cursor", "standard": "codex", "hard": "claude", "frontier": "agy"},
			scopeM:     map[string]any{"routine_model": "haiku", "standard_model": "sonnet", "hard_model": "opus", "frontier_model": "opus-max"},
			overlayA:   map[string]any{"large": "grok"},
			overlayM:   map[string]any{"small_model": "overlay-small"},
			wantAgents: map[string]string{"hard": "grok", "frontier": "grok", "standard": "codex", "routine": "cursor"},
			wantModels: map[string]string{"routine_model": "overlay-small", "standard_model": "overlay-small", "hard_model": "opus", "frontier_model": "opus-max"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			scope := minimalPayload(map[string]any{
				"kanban_agents": tc.scopeA,
				"models":        map[string]any{"kanban": map[string]any{"claude": tc.scopeM}},
			})
			overlay := map[string]any{
				"kanban_agents": tc.overlayA,
				"models":        map[string]any{"kanban": map[string]any{"claude": tc.overlayM}},
			}
			cfg, _, err := validateLayers(scope, overlay)
			testassert.NoErr(t, err)
			for k, want := range tc.wantAgents {
				testassert.Eq(t, cfg.KanbanAgents[k], want, "agent[%s]", k)
			}
			for k, want := range tc.wantModels {
				testassert.Eq(t, cfg.Models.Kanban["claude"][k], want, "claude[%s]", k)
			}
		})
	}
}

func TestRepairRewritesLegacyExecutionKeysAndBacksUp(t *testing.T) {
	setupHome(t)
	original := `{
  "schema_version": 1, "welcome_complete": true, "kanban_agent": "claude",
  "kanban_agents": {"large": "claude", "small": "codex"},
  "chat_agent": "claude", "launcher": "foreground",
  "reviewers": {"large": {"PMQA": "codex", "Security": "codex"}, "small": {"PMQA": "codex", "Security": "codex"}},
  "models": {"kanban": {"claude": {"model": "", "large_model": "opus", "small_model": "sonnet", "large_effort": "high", "small_effort": "medium"}}}
}
`
	path := writeRawScope(t, original)
	cfg, result := mustRepair(t)
	testassert.True(t, result.Changed && result.BackupPath != "", "expected rewrite with backup, got %+v", result)
	testassert.Eq(t, testkit.ReadFile(t, result.BackupPath), original, "backup mismatch")
	testassert.DeepEq(t, cfg.KanbanAgents, map[string]string{"hard": "claude", "frontier": "claude", "standard": "codex", "routine": "codex"})

	saved := testkit.ReadJSON[map[string]any](t, path)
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
		testassert.Contains(t, summary, tier+" ", "summary missing tier %s", tier)
	}
	cursorSummary := FormatKanbanModelSummary(cfg, "cursor", cfg.Models.Kanban["cursor"])
	testassert.NotContains(t, cursorSummary, "(", "effortless agent summary must omit effort")
}

func TestRepairPreservesSparseExecutionExplicitnessForProjectOverlay(t *testing.T) {
	setupHome(t)
	original := `{
  "schema_version": 1, "welcome_complete": true, "kanban_agent": "claude",
  "kanban_agents": {"small": "codex"},
  "launcher": "foreground",
  "reviewers": {"large": {"PMQA": "codex", "Security": "codex"}, "small": {"PMQA": "codex", "Security": "codex"}},
  "models": {"kanban": {"codex": {"small_model": "codex-small"}}}
}
`
	path := writeRawScope(t, original)
	overlay := map[string]any{
		"kanban_agents": map[string]any{"hard": "codex"},
		"models":        map[string]any{"kanban": map[string]any{"codex": map[string]any{"hard_model": "codex-hard"}}},
	}
	beforeRaw, err := decodeJSON([]byte(original))
	testassert.NoErr(t, err)
	beforeMerged := mustMergeOverlayOnRaw(t, beforeRaw.(map[string]any), overlay)
	testassert.Eq(t, beforeMerged.KanbanAgents["frontier"], "codex", "before repair frontier")
	testassert.Eq(t, beforeMerged.Models.Kanban["codex"]["frontier_model"], "codex-hard", "before repair frontier_model")

	_, res := mustRepair(t)
	testassert.True(t, res.Changed && res.BackupPath != "", "expected repair with backup, got %+v", res)
	afterDoc := readScope(t, path)
	savedAgents := afterDoc["kanban_agents"].(map[string]any)
	testassert.NoKey(t, savedAgents, "frontier", "repair materialized unprovided kanban_agents.frontier")
	testassert.NoKey(t, savedAgents, "hard", "repair materialized unprovided kanban_agents.hard")
	testassert.Eq(t, savedAgents["routine"], any("codex"))
	testassert.Eq(t, savedAgents["standard"], any("codex"))

	afterMerged := mustMergeOverlayOnRaw(t, afterDoc, overlay)
	testassert.Eq(t, afterMerged.KanbanAgents["frontier"], "codex", "after repair frontier")
	testassert.Eq(t, afterMerged.Models.Kanban["codex"]["frontier_model"], "codex-hard", "after repair frontier_model")

	_, second := mustRepair(t)
	testassert.False(t, second.Changed, "second repair must be a no-op: %+v", second)
}
