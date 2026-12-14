package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/dualface/kander/v2/internal/testassert"
)

func TestNormalizeReviewersFlatAndScaled(t *testing.T) {
	flat := map[string]any{"PM": "claude", "QA": "codex", "CSA": "codex", "Hacker": "codex"}
	normalized, err := NormalizeReviewers(flat)
	testassert.NoErr(t, err)
	for _, scale := range TaskScales {
		roles, ok := normalized[scale].(map[string]any)
		if !ok || roles["PM"] != "claude" || roles["QA"] != "codex" {
			t.Fatalf("%s=%v", scale, normalized[scale])
		}
	}

	scaled := map[string]any{
		"large": map[string]any{"PM": "claude", "QA": "codex", "CSA": "codex", "Hacker": "codex"},
		"small": map[string]any{"PM": "codex", "QA": "claude", "CSA": "codex", "Hacker": "codex"},
	}
	again, err := NormalizeReviewers(scaled)
	testassert.NoErr(t, err)
	testassert.False(t, !reflect.DeepEqual(again["large"], scaled["large"]) || !reflect.DeepEqual(again["small"], scaled["small"]), "scaled changed: %#v", again)
	testassert.Err(t, testassert.ErrOf(NormalizeReviewers(map[string]any{"large": map[string]any{}, "PM": "codex"})), "mixed keys must fail")
}

func TestValidateReviewersRewritesFlatOnLoad(t *testing.T) {
	setupHome(t)
	raw := minimalPayload(map[string]any{
		"reviewers": map[string]any{
			"PM": "claude", "QA": "codex", "CSA": "codex", "Hacker": "codex",
		},
	})
	data, err := json.Marshal(raw)
	testassert.NoErr(t, err)
	cfg, err := ValidateJSON(data)
	testassert.NoErr(t, err)
	testassert.False(t, ReviewerFor(cfg, "large", "PMQA") != "claude" || ReviewerFor(cfg, "small", "PMQA") != "claude", "flat reviewers not expanded: %#v", cfg.Reviewers)
}

func TestReviewModelForPrefersScaleKeys(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Models.ReviewRoles["PMQA"] = map[string]string{
		"model": "shared", "effort": "low",
		"large_model": "large-only", "large_effort": "high",
	}
	model, effort := ReviewModelFor(cfg, "codex", "PMQA", "large")
	testassert.False(t, model != "large-only" || effort != "high", "large=%s/%s", model, effort)
	model, effort = ReviewModelFor(cfg, "codex", "PMQA", "small")
	testassert.False(t, model != "shared" || effort != "low", "small fallback=%s/%s", model, effort)
}

func TestReviewModeSchema(t *testing.T) {
	cfg, err := Validate(minimalPayload(nil))
	testassert.False(t, err != nil || ReviewModeFor(cfg, "large") != ReviewModeSeparate || ReviewModeFor(cfg, "small") != ReviewModeSeparate, "missing key: %v %v", cfg.ReviewMode, err)
	cfg, err = Validate(minimalPayload(map[string]any{"review_mode": map[string]any{"small": "combined"}}))
	testassert.False(t, err != nil || ReviewModeFor(cfg, "large") != ReviewModeSeparate || ReviewModeFor(cfg, "small") != ReviewModeCombined, "small combined: %v %v", cfg.ReviewMode, err)
	for _, value := range []any{"combined", map[string]any{"large": "merged"}, map[string]any{"small": true}} {
		testassert.ErrContains(t, testassert.ErrOf(Validate(minimalPayload(map[string]any{"review_mode": value}))), "review_mode", "accepted %v", value)
	}
	// A scale this version does not know is ignored and reported, never refused.
	cfg, err = Validate(minimalPayload(map[string]any{"review_mode": map[string]any{"large": "combined", "huge": "combined"}}))
	testassert.False(t, err != nil || ReviewModeFor(cfg, "large") != ReviewModeCombined, "unknown scale: %v %v", cfg.ReviewMode, err)
	testassert.True(t, slices.ContainsFunc(cfg.Ignored, func(item Ignored) bool { return item.PathString() == "review_mode.huge" }), "ignored=%v", cfg.Ignored)
	testassert.Eq(t, ReviewModeFor(nil, "large"), ReviewModeSeparate, "nil config is not separate")
}

func TestRepairWritesReviewMode(t *testing.T) {
	for _, tc := range []struct{ file, large, small string }{
		{`{"language":"en"}`, ReviewModeSeparate, ReviewModeSeparate},
		{`{"language":"en","review_mode":{"large":"merged"}}`, ReviewModeSeparate, ReviewModeSeparate},
		{`{"language":"en","review_mode":{"large":"combined","small":"separate"}}`, ReviewModeCombined, ReviewModeSeparate},
	} {
		path := filepath.Join(t.TempDir(), "config.json")
		t.Setenv(EnvConfig, path)
		testassert.NoErr(t, os.WriteFile(path, []byte(tc.file), 0o644))
		if _, _, err := Repair(nil); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(path)
		testassert.False(t, err != nil || !strings.Contains(string(data), `"review_mode"`), "%s: saved %s %v", tc.file, data, err)
		saved, err := Load(false)
		testassert.False(t, err != nil || ReviewModeFor(saved, "large") != tc.large || ReviewModeFor(saved, "small") != tc.small, "%s: saved %v %v", tc.file, saved.ReviewMode, err)
	}
}

func TestReviewModeOverlayFormatAndPolicy(t *testing.T) {
	setupHome(t)
	scope := DefaultConfig()
	scope.WelcomeComplete = true
	merged, err := MergeScopeAndOverlay(scope, map[string]any{"review_mode": map[string]any{"large": "combined"}})
	testassert.False(t, err != nil || ReviewModeFor(merged, "large") != ReviewModeCombined || ReviewModeFor(merged, "small") != ReviewModeSeparate || ReviewModeFor(scope, "large") != ReviewModeSeparate, "overlay: %v %v", merged.ReviewMode, err)
	lines, err := FormatConfigLines(merged, "")
	testassert.NoErr(t, err)
	joined := strings.Join(lines, "\n")
	for _, want := range []string{Text("config.review_mode") + " " + Text("config.large") + ": combined", Text("config.review_mode") + " " + Text("config.small") + ": separate"} {
		testassert.Contains(t, joined, want, "format missing %q:\n%s", want, joined)
	}
	testassert.False(t, slices.Contains(PolicyKeys, "review_mode"), "review_mode is a project policy key")
	if _, problems := parsePolicyValues([]byte(`{"git":{"branch_mode":"main-develop"},"review_stages":{"large":{"PMQA":"auto","Security":"auto"},"small":{"PMQA":"auto","Security":"auto"}},"agent_language":"en","issue":{"result_on_done":"auto"},"review_mode":{"large":"combined"}}`)); !slices.Contains(problems.Unknown, "review_mode") {
		t.Fatalf("policy accepted review_mode: %+v", problems)
	}
}

func TestReviewLastMessageReportDeclarations(t *testing.T) {
	var declared []string
	for name, emb := range embeddedAgents {
		if emb.Review != nil && emb.Review.LastMessageReport {
			declared = append(declared, name)
		}
	}
	slices.Sort(declared)
	if want := []string{"agy", "claude", "cursor", "droid", "grok", "kimi"}; !slices.Equal(declared, want) {
		t.Fatalf("built-in definitions declaring last_message_report: %v, want %v", declared, want)
	}
	for _, name := range declared {
		testassert.True(t, ReviewLastMessageReport(name), "%s: lookup disagrees with the definition", name)
	}
	testassert.False(t, ReviewLastMessageReport("codex") || ReviewLastMessageReport("no-such-agent"), "an agent without the declaration must report false")
}

func TestCodexDeclaresReviewWindowsReadGroups(t *testing.T) {
	if got := ReviewWindowsReadGroups("codex"); !slices.Equal(got, []string{"CodexSandboxUsers"}) {
		t.Fatalf("codex groups = %v", got)
	}
	for _, name := range EmbeddedAgentNames() {
		if name == "codex" {
			continue
		}
		if got := ReviewWindowsReadGroups(name); len(got) != 0 {
			t.Fatalf("%s unexpectedly declares review read groups: %v", name, got)
		}
	}
	testassert.Nil(t, ReviewWindowsReadGroups("no-such-agent"), "unknown agent resolved groups")
	returned := ReviewWindowsReadGroups("codex")
	returned[0] = "Users"
	if got := ReviewWindowsReadGroups("codex"); got[0] != "CodexSandboxUsers" {
		t.Fatalf("caller mutation leaked into built-in table: %v", got)
	}
}

func TestReviewWindowsReadGroupsRejectedInAgentJSON(t *testing.T) {
	doc := minimalExternalAgentDoc("demo")
	doc["review_windows_read_groups"] = []string{"Users"}
	data, _ := json.Marshal(doc)
	_, _, err := loadEmbeddedAgentsFrom(fstest.MapFS{
		"index.json": &fstest.MapFile{Data: []byte(`["demo"]`)},
		"demo.json":  &fstest.MapFile{Data: data},
	})
	testassert.ErrContains(t, err, "review_windows_read_groups", "review_windows_read_groups must be rejected by strict decoder")
}

func TestCombinedReviewOverlayModelOwnership(t *testing.T) {
	cfg := DefaultConfig()
	cfg.CombinedReview = map[string]map[string]string{
		"large": {"agent": "codex", "model": "global-combined", "effort": "medium"},
	}
	cfg.Models.ReviewRoles["PMQA"]["small_model"] = "legacy-small"
	raw, err := DocumentFromConfig(cfg)
	testassert.NoErr(t, err)
	overlay := map[string]any{
		"combined_review": map[string]any{"large": map[string]any{"agent": "claude", "effort": "low"}},
	}
	merged, err := MergeOverlayOnRaw(raw, overlay)
	testassert.NoErr(t, err)
	model, effort := ReviewModelFor(merged, "claude", CombinedReviewRole, "large")
	testassert.False(t, model != merged.Models.Review["claude"]["model"] || effort != "low", "combined settings = %q, %q", model, effort)
	smallReviewer := ReviewerFor(merged, "small", CombinedReviewRole)
	if model, _ := ReviewModelFor(merged, smallReviewer, CombinedReviewRole, "small"); model != "legacy-small" {
		t.Fatalf("legacy fallback model = %q", model)
	}
}

func TestRepairKeepsValidCombinedReviewScale(t *testing.T) {
	setupHome(t)
	doc := scopeDocument(t)
	doc["combined_review"] = map[string]any{
		"large": map[string]any{"agent": "codex", "effort": 1},
		"small": map[string]any{"agent": "claude", "model": "small-combined"},
	}
	writeScope(t, doc)
	repaired, _, err := Repair(nil)
	testassert.NoErr(t, err)
	if got := repaired.CombinedReview["small"]; got["agent"] != "claude" || got["model"] != "small-combined" {
		t.Fatalf("lost valid scale: %v", repaired.CombinedReview)
	}
	testassert.NoKey(t, repaired.CombinedReview, "large", "invalid scale was retained: %v", repaired.CombinedReview)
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
			testassert.False(t, model != tc.model || effort != tc.effort, "got %q/%q, want %q/%q", model, effort, tc.model, tc.effort)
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
			scope, err := DocumentFromConfig(cfg)
			testassert.NoErr(t, err)
			overlay := map[string]any{}
			OverlaySet(overlay, "grok", "reviewers", "large", "PMQA")
			if tc.fields != nil {
				OverlaySet(overlay, tc.fields, "models", "review_roles", "PMQA")
			}
			merged, err := MergeOverlayOnRaw(scope, overlay)
			testassert.NoErr(t, err)
			model, effort := ReviewModelFor(merged, "grok", "PMQA", "large")
			testassert.False(t, model != tc.wantModel || effort != tc.wantEffort, "got %q/%q, want %q/%q", model, effort, tc.wantModel, tc.wantEffort)
			if tc.name != "legacy shared project model" {
				model, effort = ReviewModelFor(merged, "codex", "PMQA", "small")
				testassert.False(t, model != "old-shared" || effort != "old-effort", "other scale changed: %s/%s", model, effort)
			}
		})
	}
}

func TestReviewModelBindingValidationAndRoundTrip(t *testing.T) {
	for _, owner := range []string{"grok", "custom-reviewer", "bad name", "bad\nname"} {
		t.Run(owner, func(t *testing.T) {
			cfg := DefaultConfig()
			cfg.Models.ReviewRoles["PMQA"]["large_agent"] = owner
			data, err := json.Marshal(cfg)
			testassert.NoErr(t, err)
			got, err := ValidateJSON(data)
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
	merged, err := ApplyOverlay(cfg, overlay)
	testassert.NoErr(t, err)
	model, effort := ReviewModelFor(merged, "codex", "PMQA", "large")
	testassert.False(t, model != "global-custom" || effort != "low", "compatible inheritance lost: %s/%s", model, effort)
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
				before, err := ApplyOverlay(cfg, overlay)
				testassert.NoErr(t, err)
				wantModel, wantEffort := ReviewModelFor(before, "grok", "PMQA", "large")
				cfg.Models.ReviewRoles["PMQA"]["large_agent"] = "grok"
				after, err := ApplyOverlay(cfg, overlay)
				testassert.NoErr(t, err)
				model, effort := ReviewModelFor(after, "grok", "PMQA", "large")
				testassert.False(t, model != wantModel || effort != wantEffort, "binding changed %s/%s to %s/%s", wantModel, wantEffort, model, effort)
			})
		}
	}
}

func TestValidateReviewStagesScaledAndFlat(t *testing.T) {
	setupHome(t)
	scaled := map[string]any{
		"large": map[string]any{"PM": "required", "QA": "auto"},
		"small": map[string]any{"PM": "skip", "CSA": "skip", "Hacker": "skip", "QA": "auto"},
	}
	validated, err := Validate(minimalPayload(map[string]any{"review_stages": scaled}))
	testassert.NoErr(t, err)
	if validated.ReviewStages["large"]["PMQA"] != "required" || validated.ReviewStages["large"]["Security"] != "auto" {
		t.Fatalf("large=%v", validated.ReviewStages["large"])
	}
	if validated.ReviewStages["small"]["PMQA"] != "auto" || validated.ReviewStages["small"]["Security"] != "skip" {
		t.Fatalf("small=%v", validated.ReviewStages["small"])
	}

	flat := map[string]any{"PM": "required", "CSA": "skip"}
	validated, err = Validate(minimalPayload(map[string]any{"review_stages": flat}))
	testassert.NoErr(t, err)
	for _, scale := range TaskScales {
		if validated.ReviewStages[scale]["PMQA"] != "required" || validated.ReviewStages[scale]["Security"] != "skip" {
			t.Fatalf("%s=%v", scale, validated.ReviewStages[scale])
		}
	}
}

func TestValidateReviewStagesRejectsInvalidAndMixed(t *testing.T) {
	setupHome(t)
	cases := []struct {
		name     string
		stages   any
		fragment string
	}{
		{"invalid mode", map[string]any{"PM": "always"}, "review_stages.large.PM"},
		{"mixed", map[string]any{"large": map[string]any{"PM": "auto"}, "PM": "auto"}, "PM, large"},
		{"not object", "auto", "必须是 JSON object"},
		{"scale not object", map[string]any{"large": "auto"}, "review_stages.large"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Validate(minimalPayload(map[string]any{"review_stages": tc.stages}))
			if err == nil || !strings.Contains(err.Error(), tc.fragment) {
				t.Fatalf("err=%v want %s", err, tc.fragment)
			}
		})
	}
}

func TestValidateReviewStagesFillsMissingWithRoleDefaults(t *testing.T) {
	setupHome(t)
	missingSection, err := Validate(minimalPayload(nil))
	testassert.NoErr(t, err)
	for _, scale := range TaskScales {
		for _, role := range ReviewRoles {
			if missingSection.ReviewStages[scale][role] != "auto" {
				t.Fatalf("missing section %s.%s=%s", scale, role, missingSection.ReviewStages[scale][role])
			}
		}
	}

	oneScale, err := Validate(minimalPayload(map[string]any{
		"review_stages": map[string]any{"large": map[string]any{"PM": "required"}},
	}))
	testassert.NoErr(t, err)
	testassert.Eq(t, oneScale.ReviewStages["large"]["PMQA"], "required", oneScale.ReviewStages)
	if oneScale.ReviewStages["small"]["PMQA"] != "auto" {
		t.Fatalf("missing scale must default to auto, got %v", oneScale.ReviewStages["small"])
	}

	oneRole, err := Validate(minimalPayload(map[string]any{
		"review_stages": map[string]any{
			"large": map[string]any{"PM": "skip"},
			"small": map[string]any{"QA": "required"},
		},
	}))
	testassert.NoErr(t, err)
	testassert.False(t, oneRole.ReviewStages["large"]["PMQA"] != "skip" || oneRole.ReviewStages["small"]["PMQA"] != "required", oneRole.ReviewStages)
}

func TestNormalizeReviewStages(t *testing.T) {
	setupHome(t)
	flat, err := NormalizeReviewStages(map[string]any{"PM": "required", "QA": "skip"})
	testassert.NoErr(t, err)
	for _, scale := range TaskScales {
		roles, ok := flat[scale].(map[string]any)
		if !ok || roles["PM"] != "required" || roles["QA"] != "skip" {
			t.Fatalf("%s=%v", scale, flat[scale])
		}
	}

	scaledIn := map[string]any{"large": map[string]any{"PM": "required"}, "small": map[string]any{"QA": "auto"}}
	scaled, err := NormalizeReviewStages(scaledIn)
	testassert.NoErr(t, err)
	testassert.False(t, !reflect.DeepEqual(scaled["large"], scaledIn["large"]) || !reflect.DeepEqual(scaled["small"], scaledIn["small"]), "%v", scaled)
	scaledIn["large"].(map[string]any)["PM"] = "skip"
	testassert.Eq(t, scaled["large"].(map[string]any)["PM"], "required", "NormalizeReviewStages must copy the raw object")

	_, err = NormalizeReviewStages(map[string]any{"large": map[string]any{"PM": "auto"}, "PM": "skip"})
	testassert.ErrContains(t, err, "PM, large", "mixed")
	_, err = NormalizeReviewStages("auto")
	testassert.ErrContains(t, err, "必须是 JSON object", "not object")
}

func TestReviewStageFor(t *testing.T) {
	setupHome(t)
	cfg := DefaultConfig()
	cfg.ReviewStages["large"]["PMQA"] = "required"
	cfg.ReviewStages["small"]["PMQA"] = "skip"
	got, err := ReviewStageFor(cfg, "large", "PMQA")
	if err != nil || got != "required" {
		t.Fatal(got, err)
	}
	got, err = ReviewStageFor(cfg, "small", "PMQA")
	if err != nil || got != "skip" {
		t.Fatal(got, err)
	}
	got, err = ReviewStageFor(cfg, "small", "Security")
	if err != nil || got != "auto" {
		t.Fatal(got, err)
	}
	if _, err := ReviewStageFor(cfg, "medium", "PMQA"); !IsError(err) {
		t.Fatalf("unknown scale: %v", err)
	}
	if _, err := ReviewStageFor(cfg, "large", "Owner"); !IsError(err) {
		t.Fatalf("unknown role: %v", err)
	}
	if _, err := ReviewStageFor(nil, "large", "PMQA"); !IsError(err) {
		t.Fatalf("nil config: %v", err)
	}
}

func TestSaveRewritesFlatReviewStages(t *testing.T) {
	root := setupHome(t)
	path := filepath.Join(root, "config.json")
	t.Setenv(EnvConfig, path)
	validated, err := Validate(minimalPayload(map[string]any{
		"review_stages": map[string]any{"PM": "required", "CSA": "skip", "Hacker": "skip", "QA": "auto"},
	}))
	testassert.NoErr(t, err)
	testassert.NoErr(t, testassert.ErrOf(Save(validated)))
	data, err := os.ReadFile(path)
	testassert.NoErr(t, err)
	var raw map[string]any
	testassert.NoErr(t, json.Unmarshal(data, &raw))
	stages, ok := raw["review_stages"].(map[string]any)
	if !ok {
		t.Fatalf("review_stages=%T", raw["review_stages"])
	}
	testassert.NoKey(t, stages, "PM", "saved flat review_stages: %v", stages)
	large, _ := stages["large"].(map[string]any)
	small, _ := stages["small"].(map[string]any)
	testassert.DeepEq(t, large, small, "large=%v small=%v", large, small)
	testassert.False(t, large["PMQA"] != "required" || large["Security"] != "skip", "saved roles=%v", large)
}

func TestFormatReviewStagesSummaryFoldsIdenticalScales(t *testing.T) {
	setupHome(t)
	same := DefaultReviewStages()
	same["large"]["PMQA"] = "required"
	same["small"]["PMQA"] = "required"
	folded := FormatReviewStagesSummary(same)
	testassert.False(t, len(folded) != 1 || !strings.Contains(folded[0], "PMQA=required"), "%v", folded)
	cfg := DefaultConfig()
	cfg.WelcomeComplete = true
	cfg.ReviewStages = same
	lines, err := FormatConfigLines(cfg, "")
	testassert.NoErr(t, err)
	joined := strings.Join(lines, "\n")
	testassert.Eq(t, strings.Count(joined, Text("config.review_stages")), 1, "identical scales must fold to one line:\n%s", joined)

	different := DefaultReviewStages()
	different["large"]["PMQA"] = "required"
	different["small"]["PMQA"] = "skip"
	split := FormatReviewStagesSummary(different)
	testassert.Eq(t, len(split), 2, "%v", split)
	cfg.ReviewStages = different
	lines, err = FormatConfigLines(cfg, "")
	testassert.NoErr(t, err)
	joined = strings.Join(lines, "\n")
	testassert.Eq(t, strings.Count(joined, Text("config.review_stages")), 2, "different scales must use two lines:\n%s", joined)
}

func TestLegacyFourRoleConfigFoldsWithoutUnknownRoleErrors(t *testing.T) {
	setupHome(t)
	raw := minimalPayload(map[string]any{
		"reviewers":     map[string]any{"PM": "claude", "QA": "codex", "CSA": "cursor", "Hacker": "codex"},
		"review_stages": map[string]any{"PM": "required", "QA": "skip", "CSA": "auto", "Hacker": "required"},
		"models": map[string]any{"review_roles": map[string]any{
			"PM": map[string]any{"model": "original-pm"}, "CSA": map[string]any{"model": "original-csa"},
		}},
	})
	cfg, err := Validate(raw)
	testassert.NoErr(t, err)
	for _, scale := range TaskScales {
		if got, err := ReviewStageFor(cfg, scale, "PMQA"); err != nil || got != "required" {
			t.Fatalf("%s.PMQA=%s %v", scale, got, err)
		}
		if got, err := ReviewStageFor(cfg, scale, "Security"); err != nil || got != "required" {
			t.Fatalf("%s.Security=%s %v", scale, got, err)
		}
		if ReviewerFor(cfg, scale, "PMQA") != "claude" || ReviewerFor(cfg, scale, "Security") != "cursor" {
			t.Fatal("folded reviewers", cfg.Reviewers)
		}
	}
	if cfg.Models.ReviewRoles["PMQA"]["model"] != "original-pm" || cfg.Models.ReviewRoles["Security"]["model"] != "original-csa" {
		t.Fatal("folded models", cfg.Models.ReviewRoles)
	}
	before := cloneRawObject(raw)
	overlay := map[string]any{
		"reviewers":     map[string]any{"large": map[string]any{"PMQA": "grok", "Security": "pi"}},
		"review_stages": map[string]any{"large": map[string]any{"PMQA": "auto", "Security": "skip"}},
		"models":        map[string]any{"review_roles": map[string]any{"PMQA": map[string]any{"large_model": "integrated-model", "large_effort": "high"}}},
	}
	merged, err := MergeOverlayOnRaw(raw, overlay)
	testassert.NoErr(t, err)
	testassert.DeepEq(t, raw, before, "overlay merge mutated the scope document")
	if ReviewerFor(merged, "large", "PMQA") != "grok" || ReviewerFor(merged, "large", "Security") != "pi" {
		t.Fatal("overlay reviewers", merged.Reviewers)
	}
	if merged.ReviewStages["large"]["PMQA"] != "auto" || merged.ReviewStages["large"]["Security"] != "skip" {
		t.Fatal("overlay stages", merged.ReviewStages["large"])
	}
	if merged.ReviewStages["small"]["PMQA"] != "required" {
		t.Fatal("small scale lost folded scope", merged.ReviewStages["small"])
	}
	model, effort := ReviewModelFor(merged, "grok", "PMQA", "large")
	testassert.False(t, model != "integrated-model" || effort != "high", "integrated model=%s/%s", model, effort)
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
			if _, model, _ := ResolveChat(cfg); model != "gemini-4-carbon" {
				t.Fatalf("chat=%q", model)
			}
			codex := cfg.Models.Kanban["codex"]
			if hard, frontier, standard, routine := KanbanModelFor(codex, "hard"), KanbanModelFor(codex, "frontier"), KanbanModelFor(codex, "standard"), KanbanModelFor(codex, "routine"); hard != "explicit" || frontier != "explicit" || standard != "shared" || routine != "shared" {
				t.Fatalf("codex hard=%q frontier=%q standard=%q routine=%q", hard, frontier, standard, routine)
			}
			want := DefaultModels().Kanban["cursor"]["hard_model"]
			testassert.Eq(t, cfg.Models.Kanban["cursor"]["hard_model"], want, "cursor hard")
		})
	}
}
