package config

import "testing"

func TestCombinedReviewOverlayModelOwnership(t *testing.T) {
	cfg := DefaultConfig()
	cfg.CombinedReview = map[string]map[string]string{
		"large": {"agent": "codex", "model": "global-combined", "effort": "medium"},
	}
	cfg.Models.ReviewRoles["PMQA"]["small_model"] = "legacy-small"
	raw, err := DocumentFromConfig(cfg)
	if err != nil {
		t.Fatal(err)
	}
	overlay := map[string]any{
		"combined_review": map[string]any{"large": map[string]any{"agent": "claude", "effort": "low"}},
	}
	merged, err := MergeOverlayOnRaw(raw, overlay)
	if err != nil {
		t.Fatal(err)
	}
	model, effort := ReviewModelFor(merged, "claude", CombinedReviewRole, "large")
	if model != merged.Models.Review["claude"]["model"] || effort != "low" {
		t.Fatalf("combined settings = %q, %q", model, effort)
	}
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
	if err != nil {
		t.Fatal(err)
	}
	if got := repaired.CombinedReview["small"]; got["agent"] != "claude" || got["model"] != "small-combined" {
		t.Fatalf("lost valid scale: %v", repaired.CombinedReview)
	}
	if _, exists := repaired.CombinedReview["large"]; exists {
		t.Fatalf("invalid scale was retained: %v", repaired.CombinedReview)
	}
}
