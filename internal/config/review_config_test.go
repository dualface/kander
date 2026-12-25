package config

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

func TestNormalizeReviewersFlatAndScaled(t *testing.T) {
	flat := map[string]any{"PM": "claude", "QA": "codex", "CSA": "codex", "Hacker": "codex"}
	normalized, err := NormalizeReviewers(flat)
	testassert.NoErr(t, err)
	for _, scale := range TaskScales {
		roles, ok := normalized[scale].(map[string]any)
		testassert.True(t, ok, "%s=%v", scale, normalized[scale])
		testassert.Eq(t, roles["PM"], any("claude"))
		testassert.Eq(t, roles["QA"], any("codex"))
	}

	scaled := map[string]any{
		"large": map[string]any{"PM": "claude", "QA": "codex", "CSA": "codex", "Hacker": "codex"},
		"small": map[string]any{"PM": "codex", "QA": "claude", "CSA": "codex", "Hacker": "codex"},
	}
	again, err := NormalizeReviewers(scaled)
	testassert.NoErr(t, err)
	testassert.DeepEq(t, again["large"], scaled["large"])
	testassert.DeepEq(t, again["small"], scaled["small"])
	testassert.Err(t, testassert.ErrOf(NormalizeReviewers(map[string]any{"large": map[string]any{}, "PM": "codex"})), "mixed keys must fail")
}

func TestValidateReviewersRewritesFlatOnLoad(t *testing.T) {
	setupHome(t)
	cfg := mustValidateJSON(t, testkit.MarshalJSON(t, minimalPayload(map[string]any{
		"reviewers": map[string]any{"PM": "claude", "QA": "codex", "CSA": "codex", "Hacker": "codex"},
	})))
	testassert.Eq(t, ReviewerFor(cfg, "large", "PMQA"), "claude")
	testassert.Eq(t, ReviewerFor(cfg, "small", "PMQA"), "claude")
}

func TestReviewModelForPrefersScaleKeys(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Models.ReviewRoles["PMQA"] = map[string]string{
		"model": "shared", "effort": "low", "large_model": "large-only", "large_effort": "high",
	}
	model, effort := ReviewModelFor(cfg, "codex", "PMQA", "large")
	testassert.Eq(t, model, "large-only")
	testassert.Eq(t, effort, "high")
	model, effort = ReviewModelFor(cfg, "codex", "PMQA", "small")
	testassert.Eq(t, model, "shared")
	testassert.Eq(t, effort, "low")
}

func TestReviewModeSchema(t *testing.T) {
	cfg := mustValidate(t, minimalPayload(nil))
	testassert.Eq(t, ReviewModeFor(cfg, "large"), ReviewModeSeparate)
	testassert.Eq(t, ReviewModeFor(cfg, "small"), ReviewModeSeparate)

	cfg = mustValidate(t, minimalPayload(map[string]any{"review_mode": map[string]any{"small": "combined"}}))
	testassert.Eq(t, ReviewModeFor(cfg, "large"), ReviewModeSeparate)
	testassert.Eq(t, ReviewModeFor(cfg, "small"), ReviewModeCombined)

	for _, value := range []any{"combined", map[string]any{"large": "merged"}, map[string]any{"small": true}} {
		testassert.ErrContains(t, testassert.ErrOf(Validate(minimalPayload(map[string]any{"review_mode": value}))), "review_mode", "accepted %v", value)
	}
	cfg = mustValidate(t, minimalPayload(map[string]any{"review_mode": map[string]any{"large": "combined", "huge": "combined"}}))
	testassert.Eq(t, ReviewModeFor(cfg, "large"), ReviewModeCombined)
	testassert.True(t, slices.ContainsFunc(cfg.Ignored, func(item Ignored) bool { return item.PathString() == "review_mode.huge" }), "ignored=%v", cfg.Ignored)
	testassert.Eq(t, ReviewModeFor(nil, "large"), ReviewModeSeparate, "nil config is not separate")
}

func TestRepairWritesReviewMode(t *testing.T) {
	for _, tc := range []struct{ file, large, small string }{
		{`{"language":"en"}`, ReviewModeSeparate, ReviewModeSeparate},
		{`{"language":"en","review_mode":{"large":"merged"}}`, ReviewModeSeparate, ReviewModeSeparate},
		{`{"language":"en","review_mode":{"large":"combined","small":"separate"}}`, ReviewModeCombined, ReviewModeSeparate},
	} {
		path := writeRawScope(t, tc.file)
		mustRepair(t)
		testassert.Contains(t, testkit.ReadFile(t, path), `"review_mode"`, tc.file)
		saved := mustLoad(t, false)
		testassert.Eq(t, ReviewModeFor(saved, "large"), tc.large, tc.file)
		testassert.Eq(t, ReviewModeFor(saved, "small"), tc.small, tc.file)
	}
}

func TestReviewModeOverlayFormatAndPolicy(t *testing.T) {
	setupHome(t)
	scope := completeDefaultConfig()
	merged, err := MergeScopeAndOverlay(scope, map[string]any{"review_mode": map[string]any{"large": "combined"}})
	testassert.NoErr(t, err)
	testassert.Eq(t, ReviewModeFor(merged, "large"), ReviewModeCombined)
	testassert.Eq(t, ReviewModeFor(merged, "small"), ReviewModeSeparate)
	testassert.Eq(t, ReviewModeFor(scope, "large"), ReviewModeSeparate)

	joined := mustFormatLines(t, merged)
	for _, want := range []string{Text("config.review_mode") + " " + Text("config.large") + ": combined", Text("config.review_mode") + " " + Text("config.small") + ": separate"} {
		testassert.Contains(t, joined, want, "format missing %q", want)
	}
	testassert.False(t, slices.Contains(PolicyKeys, "review_mode"), "review_mode is a project policy key")
	_, problems := parsePolicyValues([]byte(`{"git":{"branch_mode":"main-develop"},"review_stages":{"large":{"PMQA":"auto","Security":"auto"},"small":{"PMQA":"auto","Security":"auto"}},"agent_language":"en","issue":{"result_on_done":"auto"},"review_mode":{"large":"combined"}}`))
	testassert.True(t, slices.Contains(problems.Unknown, "review_mode"), "policy accepted review_mode: %+v", problems)
}

func TestReviewLastMessageReportDeclarations(t *testing.T) {
	var declared []string
	for name, emb := range embeddedAgents {
		if emb.Review != nil && emb.Review.LastMessageReport {
			declared = append(declared, name)
		}
	}
	slices.Sort(declared)
	testassert.DeepEq(t, declared, []string{"agy", "claude", "cursor", "droid", "grok", "kimi"})
	for _, name := range declared {
		testassert.True(t, ReviewLastMessageReport(name), "%s: lookup disagrees with the definition", name)
	}
	testassert.False(t, ReviewLastMessageReport("codex") || ReviewLastMessageReport("no-such-agent"), "an agent without the declaration must report false")
}

func TestCodexDeclaresReviewWindowsReadGroups(t *testing.T) {
	testassert.DeepEq(t, ReviewWindowsReadGroups("codex"), []string{"CodexSandboxUsers"})
	for _, name := range EmbeddedAgentNames() {
		if name != "codex" {
			testassert.Len(t, ReviewWindowsReadGroups(name), 0, "%s unexpectedly declares review read groups", name)
		}
	}
	testassert.Nil(t, ReviewWindowsReadGroups("no-such-agent"), "unknown agent resolved groups")
	returned := ReviewWindowsReadGroups("codex")
	returned[0] = "Users"
	testassert.Eq(t, ReviewWindowsReadGroups("codex")[0], "CodexSandboxUsers", "caller mutation leaked into built-in table")
}

func TestReviewWindowsReadGroupsRejectedInAgentJSON(t *testing.T) {
	doc := minimalExternalAgentDoc("demo")
	doc["review_windows_read_groups"] = []string{"Users"}
	testassert.ErrContains(t, testassert.ErrOf(loadEmbeddedDoc(t, "demo", doc)), "review_windows_read_groups", "review_windows_read_groups must be rejected by strict decoder")
}

func TestCombinedReviewOverlayModelOwnership(t *testing.T) {
	cfg := DefaultConfig()
	cfg.CombinedReview = map[string]map[string]string{
		"large": {"agent": "codex", "model": "global-combined", "effort": "medium"},
	}
	cfg.Models.ReviewRoles["PMQA"]["small_model"] = "legacy-small"
	merged := mustMergeOverlayOnRaw(t, mustDocument(t, cfg), map[string]any{
		"combined_review": map[string]any{"large": map[string]any{"agent": "claude", "effort": "low"}},
	})
	model, effort := ReviewModelFor(merged, "claude", CombinedReviewRole, "large")
	testassert.Eq(t, model, merged.Models.Review["claude"]["model"])
	testassert.Eq(t, effort, "low")
	smallReviewer := ReviewerFor(merged, "small", CombinedReviewRole)
	model, _ = ReviewModelFor(merged, smallReviewer, CombinedReviewRole, "small")
	testassert.Eq(t, model, "legacy-small")
}

func TestRepairKeepsValidCombinedReviewScale(t *testing.T) {
	setupHome(t)
	doc := scopeDocument(t)
	doc["combined_review"] = map[string]any{
		"large": map[string]any{"agent": "codex", "effort": 1},
		"small": map[string]any{"agent": "claude", "model": "small-combined"},
	}
	writeScope(t, doc)
	repaired, _ := mustRepair(t)
	testassert.Eq(t, repaired.CombinedReview["small"]["agent"], "claude")
	testassert.Eq(t, repaired.CombinedReview["small"]["model"], "small-combined")
	testassert.NoKey(t, repaired.CombinedReview, "large", "invalid scale was retained")
}

func TestReviewModelBindingResolution(t *testing.T) {
	for _, tc := range []struct {
		name, owner, selected, model, effort string
	}{
		{"legacy configured reviewer", "", "codex", "legacy-model", "legacy-effort"},
		{"legacy explicit different reviewer", "", "grok", "", "high"},
		{"bound empty model", "grok", "grok", "", "high"},
		{"bound different reviewer", "codex", "grok", "", "high"},
		{"bound without effort", "cursor", "cursor", "cursor-default", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := DefaultConfig()
			cfg.Models.Review["cursor"]["model"] = "cursor-default"
			cfg.Models.ReviewRoles["PMQA"] = map[string]string{
				"model": "legacy-model", "effort": "legacy-effort", "large_agent": tc.owner,
			}
			model, effort := ReviewModelFor(cfg, tc.selected, "PMQA", "large")
			testassert.Eq(t, model, tc.model)
			testassert.Eq(t, effort, tc.effort)
		})
	}
}

func TestReviewModelOverlayOwnership(t *testing.T) {
	for _, tc := range []struct {
		name                  string
		fields                map[string]any
		wantModel, wantEffort string
	}{
		{"reviewer only", nil, "", "high"},
		{"bound empty", map[string]any{"large_agent": "grok", "large_model": "", "large_effort": ""}, "", "high"},
		{"restored model", map[string]any{"large_agent": "grok", "large_effort": "low"}, "", "low"},
		{"legacy project model", map[string]any{"large_model": "project-model"}, "project-model", "high"},
		{"legacy shared project model", map[string]any{"model": "project-shared"}, "project-shared", "high"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := DefaultConfig()
			cfg.Models.ReviewRoles["PMQA"] = map[string]string{
				"model": "old-shared", "effort": "old-effort",
				"large_model": "old-large", "large_effort": "old-large-effort",
			}
			overlay := map[string]any{}
			OverlaySet(overlay, "grok", "reviewers", "large", "PMQA")
			if tc.fields != nil {
				OverlaySet(overlay, tc.fields, "models", "review_roles", "PMQA")
			}
			merged := mustMergeOverlayOnRaw(t, mustDocument(t, cfg), overlay)
			model, effort := ReviewModelFor(merged, "grok", "PMQA", "large")
			testassert.Eq(t, model, tc.wantModel)
			testassert.Eq(t, effort, tc.wantEffort)
			if tc.name != "legacy shared project model" {
				model, effort = ReviewModelFor(merged, "codex", "PMQA", "small")
				testassert.Eq(t, model, "old-shared", "other scale changed")
				testassert.Eq(t, effort, "old-effort", "other scale changed")
			}
		})
	}
}

func TestReviewModelBindingValidationAndRoundTrip(t *testing.T) {
	for _, owner := range []string{"grok", "custom-reviewer", "bad name", "bad\nname"} {
		t.Run(owner, func(t *testing.T) {
			cfg := DefaultConfig()
			cfg.Models.ReviewRoles["PMQA"]["large_agent"] = owner
			got, err := ValidateJSON(testkit.MarshalJSON(t, cfg))
			if !ValidAgentName(owner) {
				testassert.Err(t, err, "invalid binding accepted")
				return
			}
			testassert.NoErr(t, err)
			testassert.Eq(t, got.Models.ReviewRoles["PMQA"]["large_agent"], owner, "binding lost")
		})
	}
}

func TestBoundProjectFieldInheritsCompatibleLegacyGlobal(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Models.ReviewRoles["PMQA"]["model"] = "global-custom"
	overlay := map[string]any{}
	OverlaySet(overlay, "codex", "models", "review_roles", "PMQA", "large_agent")
	OverlaySet(overlay, "low", "models", "review_roles", "PMQA", "large_effort")
	model, effort := ReviewModelFor(mustApplyOverlay(t, cfg, overlay), "codex", "PMQA", "large")
	testassert.Eq(t, model, "global-custom")
	testassert.Eq(t, effort, "low")
}

func TestLegacyProjectSharedValuesSurviveGlobalBinding(t *testing.T) {
	for _, field := range []string{"model", "effort"} {
		for _, global := range []string{"", "global-specific"} {
			t.Run(field+"/"+global, func(t *testing.T) {
				cfg := DefaultConfig()
				cfg.Reviewers["large"]["PMQA"] = "grok"
				cfg.Models.ReviewRoles["PMQA"]["large_"+field] = global
				overlay := map[string]any{}
				OverlaySet(overlay, "project-shared", "models", "review_roles", "PMQA", field)
				wantModel, wantEffort := ReviewModelFor(mustApplyOverlay(t, cfg, overlay), "grok", "PMQA", "large")
				cfg.Models.ReviewRoles["PMQA"]["large_agent"] = "grok"
				model, effort := ReviewModelFor(mustApplyOverlay(t, cfg, overlay), "grok", "PMQA", "large")
				testassert.Eq(t, model, wantModel)
				testassert.Eq(t, effort, wantEffort)
			})
		}
	}
}

func TestValidateReviewStagesScaledAndFlat(t *testing.T) {
	setupHome(t)
	validated := mustValidate(t, minimalPayload(map[string]any{
		"review_stages": map[string]any{
			"large": map[string]any{"PM": "required", "QA": "auto"},
			"small": map[string]any{"PM": "skip", "CSA": "skip", "Hacker": "skip", "QA": "auto"},
		},
	}))
	testassert.Eq(t, validated.ReviewStages["large"]["PMQA"], "required")
	testassert.Eq(t, validated.ReviewStages["large"]["Security"], "auto")
	testassert.Eq(t, validated.ReviewStages["small"]["PMQA"], "auto")
	testassert.Eq(t, validated.ReviewStages["small"]["Security"], "skip")

	validated = mustValidate(t, minimalPayload(map[string]any{
		"review_stages": map[string]any{"PM": "required", "CSA": "skip"},
	}))
	for _, scale := range TaskScales {
		testassert.Eq(t, validated.ReviewStages[scale]["PMQA"], "required", scale)
		testassert.Eq(t, validated.ReviewStages[scale]["Security"], "skip", scale)
	}
}

func TestValidateReviewStagesRejectsInvalidAndMixed(t *testing.T) {
	setupHome(t)
	for _, tc := range []struct {
		name     string
		stages   any
		fragment string
	}{
		{"invalid mode", map[string]any{"PM": "always"}, "review_stages.large.PM"},
		{"mixed", map[string]any{"large": map[string]any{"PM": "auto"}, "PM": "auto"}, "PM, large"},
		{"not object", "auto", "必须是 JSON object"},
		{"scale not object", map[string]any{"large": "auto"}, "review_stages.large"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testassert.ErrContains(t, testassert.ErrOf(Validate(minimalPayload(map[string]any{"review_stages": tc.stages}))), tc.fragment)
		})
	}
}

func TestValidateReviewStagesFillsMissingWithRoleDefaults(t *testing.T) {
	setupHome(t)
	missingSection := mustValidate(t, minimalPayload(nil))
	for _, scale := range TaskScales {
		for _, role := range ReviewRoles {
			testassert.Eq(t, missingSection.ReviewStages[scale][role], "auto", "missing section %s.%s", scale, role)
		}
	}
	oneScale := mustValidate(t, minimalPayload(map[string]any{
		"review_stages": map[string]any{"large": map[string]any{"PM": "required"}},
	}))
	testassert.Eq(t, oneScale.ReviewStages["large"]["PMQA"], "required")
	testassert.Eq(t, oneScale.ReviewStages["small"]["PMQA"], "auto", "missing scale must default to auto")

	oneRole := mustValidate(t, minimalPayload(map[string]any{
		"review_stages": map[string]any{"large": map[string]any{"PM": "skip"}, "small": map[string]any{"QA": "required"}},
	}))
	testassert.Eq(t, oneRole.ReviewStages["large"]["PMQA"], "skip")
	testassert.Eq(t, oneRole.ReviewStages["small"]["PMQA"], "required")
}

func TestNormalizeReviewStages(t *testing.T) {
	setupHome(t)
	flat, err := NormalizeReviewStages(map[string]any{"PM": "required", "QA": "skip"})
	testassert.NoErr(t, err)
	for _, scale := range TaskScales {
		roles, ok := flat[scale].(map[string]any)
		testassert.True(t, ok, "%s=%v", scale, flat[scale])
		testassert.Eq(t, roles["PM"], any("required"))
		testassert.Eq(t, roles["QA"], any("skip"))
	}

	scaledIn := map[string]any{"large": map[string]any{"PM": "required"}, "small": map[string]any{"QA": "auto"}}
	scaled, err := NormalizeReviewStages(scaledIn)
	testassert.NoErr(t, err)
	testassert.DeepEq(t, scaled["large"], scaledIn["large"])
	testassert.DeepEq(t, scaled["small"], scaledIn["small"])
	scaledIn["large"].(map[string]any)["PM"] = "skip"
	testassert.Eq(t, scaled["large"].(map[string]any)["PM"], any("required"), "NormalizeReviewStages must copy the raw object")

	testassert.ErrContains(t, testassert.ErrOf(NormalizeReviewStages(map[string]any{"large": map[string]any{"PM": "auto"}, "PM": "skip"})), "PM, large", "mixed")
	testassert.ErrContains(t, testassert.ErrOf(NormalizeReviewStages("auto")), "必须是 JSON object", "not object")
}

func TestReviewStageFor(t *testing.T) {
	setupHome(t)
	cfg := DefaultConfig()
	cfg.ReviewStages["large"]["PMQA"] = "required"
	cfg.ReviewStages["small"]["PMQA"] = "skip"
	cfg.ReviewStages["large"]["Security"] = "self"
	for _, tc := range []struct {
		cfg         *Config
		scale, role string
		want        string
		wantErr     bool
	}{
		{cfg, "large", "PMQA", "required", false},
		{cfg, "small", "PMQA", "skip", false},
		{cfg, "large", "Security", "self", false},
		{cfg, "small", "Security", "auto", false},
		{cfg, "medium", "PMQA", "", true},
		{cfg, "large", "Owner", "", true},
		{nil, "large", "PMQA", "", true},
	} {
		got, err := ReviewStageFor(tc.cfg, tc.scale, tc.role)
		if tc.wantErr {
			testassert.True(t, IsError(err), "%s.%s: got %v", tc.scale, tc.role, err)
			continue
		}
		testassert.NoErr(t, err, "%s.%s", tc.scale, tc.role)
		testassert.Eq(t, got, tc.want, "%s.%s", tc.scale, tc.role)
	}
}

func TestSelfStageLoadsFromScopeAndOverlay(t *testing.T) {
	setupHome(t)
	raw := minimalPayload(map[string]any{
		"review_stages": map[string]any{"large": map[string]any{"PMQA": "self"}, "small": map[string]any{"Security": "self"}},
	})
	cfg := mustValidate(t, raw)
	testassert.Eq(t, cfg.ReviewStages["large"]["PMQA"], "self")
	testassert.Eq(t, cfg.ReviewStages["large"]["Security"], "auto")
	testassert.Eq(t, cfg.ReviewStages["small"]["Security"], "self")
	merged := mustMergeOverlayOnRaw(t, raw, map[string]any{
		"review_stages": map[string]any{"large": map[string]any{"PMQA": "required", "Security": "self"}},
	})
	testassert.Eq(t, merged.ReviewStages["large"]["PMQA"], "required")
	testassert.Eq(t, merged.ReviewStages["large"]["Security"], "self")
	_, err := Validate(minimalPayload(map[string]any{"review_stages": map[string]any{"large": map[string]any{"PMQA": "selfish"}}}))
	testassert.True(t, IsError(err), "unknown mode: %v", err)
}

func TestSaveRewritesFlatReviewStages(t *testing.T) {
	root := setupHome(t)
	path := filepath.Join(root, "config.json")
	t.Setenv(EnvConfig, path)
	validated := mustValidate(t, minimalPayload(map[string]any{
		"review_stages": map[string]any{"PM": "required", "CSA": "skip", "Hacker": "skip", "QA": "auto"},
	}))
	testassert.NoErr(t, testassert.ErrOf(Save(validated)))
	raw := testkit.ReadJSON[map[string]any](t, path)
	stages, ok := raw["review_stages"].(map[string]any)
	testassert.True(t, ok, "review_stages=%T", raw["review_stages"])
	testassert.NoKey(t, stages, "PM", "saved flat review_stages")
	large, _ := stages["large"].(map[string]any)
	small, _ := stages["small"].(map[string]any)
	testassert.DeepEq(t, large, small)
	testassert.Eq(t, large["PMQA"], any("required"))
	testassert.Eq(t, large["Security"], any("skip"))
}

func TestFormatReviewStagesSummaryFoldsIdenticalScales(t *testing.T) {
	setupHome(t)
	same := DefaultReviewStages()
	same["large"]["PMQA"] = "required"
	same["small"]["PMQA"] = "required"
	folded := FormatReviewStagesSummary(same)
	testassert.Len(t, folded, 1)
	testassert.Contains(t, folded[0], "PMQA=required")
	cfg := completeDefaultConfig()
	cfg.ReviewStages = same
	testassert.Eq(t, strings.Count(mustFormatLines(t, cfg), Text("config.review_stages")), 1, "identical scales must fold to one line")

	different := DefaultReviewStages()
	different["large"]["PMQA"] = "required"
	different["small"]["PMQA"] = "skip"
	testassert.Len(t, FormatReviewStagesSummary(different), 2)
	cfg.ReviewStages = different
	testassert.Eq(t, strings.Count(mustFormatLines(t, cfg), Text("config.review_stages")), 2, "different scales must use two lines")
}

func TestLegacyFourRoleConfigFoldsWithoutUnknownRoleErrors(t *testing.T) {
	setupHome(t)
	raw := minimalPayload(map[string]any{
		"reviewers":     map[string]any{"PM": "claude", "QA": "codex", "CSA": "cursor", "Hacker": "codex"},
		"review_stages": map[string]any{"PM": "required", "QA": "skip", "CSA": "auto", "Hacker": "required"},
		"models":        map[string]any{"review_roles": map[string]any{"PM": map[string]any{"model": "original-pm"}, "CSA": map[string]any{"model": "original-csa"}}},
	})
	cfg := mustValidate(t, raw)
	for _, scale := range TaskScales {
		for _, role := range ReviewRoles {
			got, err := ReviewStageFor(cfg, scale, role)
			testassert.NoErr(t, err)
			testassert.Eq(t, got, "required", "%s.%s", scale, role)
		}
		testassert.Eq(t, ReviewerFor(cfg, scale, "PMQA"), "claude")
		testassert.Eq(t, ReviewerFor(cfg, scale, "Security"), "cursor")
	}
	testassert.Eq(t, cfg.Models.ReviewRoles["PMQA"]["model"], "original-pm")
	testassert.Eq(t, cfg.Models.ReviewRoles["Security"]["model"], "original-csa")

	before := cloneRawObject(raw)
	overlay := map[string]any{
		"reviewers":     map[string]any{"large": map[string]any{"PMQA": "grok", "Security": "pi"}},
		"review_stages": map[string]any{"large": map[string]any{"PMQA": "auto", "Security": "skip"}},
		"models":        map[string]any{"review_roles": map[string]any{"PMQA": map[string]any{"large_model": "integrated-model", "large_effort": "high"}}},
	}
	merged := mustMergeOverlayOnRaw(t, raw, overlay)
	testassert.DeepEq(t, raw, before, "overlay merge mutated the scope document")
	testassert.Eq(t, ReviewerFor(merged, "large", "PMQA"), "grok")
	testassert.Eq(t, ReviewerFor(merged, "large", "Security"), "pi")
	testassert.Eq(t, merged.ReviewStages["large"]["PMQA"], "auto")
	testassert.Eq(t, merged.ReviewStages["large"]["Security"], "skip")
	testassert.Eq(t, merged.ReviewStages["small"]["PMQA"], "required", "small scale lost folded scope")
	model, effort := ReviewModelFor(merged, "grok", "PMQA", "large")
	testassert.Eq(t, model, "integrated-model")
	testassert.Eq(t, effort, "high")
}

func TestSavedSharedModelWinsOverSizeDefaults(t *testing.T) {
	payload := func() map[string]any {
		return minimalPayload(map[string]any{
			"kanban_agent": "agy",
			"chat_agent":   "agy",
			"models": map[string]any{"kanban": map[string]any{
				"agy":    map[string]any{"model": "gemini-4-carbon"},
				"codex":  map[string]any{"model": "shared", "large_model": "explicit"},
				"cursor": map[string]any{"model": "ignored"},
			}},
		})
	}
	for name, load := range map[string]func() (*Config, error){
		"validate": func() (*Config, error) { return Validate(payload()) },
		"repair":   func() (*Config, error) { return repairValues(payload()) },
	} {
		t.Run(name, func(t *testing.T) {
			cfg, err := load()
			testassert.NoErr(t, err)
			for _, tier := range ExecutionTiers {
				testassert.Eq(t, KanbanModelFor(cfg.Models.Kanban["agy"], tier), "gemini-4-carbon", "agy %s", tier)
			}
			_, chatModel, _ := ResolveChat(cfg)
			testassert.Eq(t, chatModel, "gemini-4-carbon", "chat")
			codex := cfg.Models.Kanban["codex"]
			testassert.Eq(t, KanbanModelFor(codex, "hard"), "explicit")
			testassert.Eq(t, KanbanModelFor(codex, "frontier"), "explicit")
			testassert.Eq(t, KanbanModelFor(codex, "standard"), "shared")
			testassert.Eq(t, KanbanModelFor(codex, "routine"), "shared")
			testassert.Eq(t, cfg.Models.Kanban["cursor"]["hard_model"], DefaultModels().Kanban["cursor"]["hard_model"], "cursor hard")
		})
	}
}
