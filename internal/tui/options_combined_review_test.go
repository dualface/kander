package tui

import (
	"maps"
	"slices"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
)

func TestReviewModeSwitchKeepsFocusAndDrafts(t *testing.T) {
	initial := config.DefaultConfig()
	initial.WelcomeComplete = true
	initial.ReviewMode["small"] = config.ReviewModeCombined
	_, panel := openPanel(t, initial)
	pumpPanel(panel, panel.dispatch(sectionReview))

	modeKey := reviewModeFocusKey("large")
	assertMode := func(want string, roles ...string) {
		t.Helper()
		if got := config.ReviewModeFor(panel.session.Config, "large"); got != want {
			t.Fatalf("large mode = %q, want %q", got, want)
		}
		key, _ := panel.currentFocus()
		if key != modeKey || panel.bind.fieldIndex[modeKey] != 0 {
			t.Fatalf("focus = %q, want first field %s", key, modeKey)
		}
		for _, role := range []string{"PMQA", "Security", config.CombinedReviewRole} {
			_, shown := panel.bind.fieldIndex[reviewerFocusKey(role, "large")]
			if shown != slices.Contains(roles, role) {
				t.Fatalf("large mode %s, %s shown = %t", want, role, shown)
			}
		}
		smallMode := panel.bind.fieldIndex[reviewModeFocusKey("small")]
		if combined, ok := panel.bind.fieldIndex[reviewerFocusKey(config.CombinedReviewRole, "small")]; !ok || combined != smallMode+1 {
			t.Fatal("small combined reviewer must follow its mode selector")
		}
	}
	editModel := func(scale, role, value string) {
		t.Helper()
		for i, field := range panel.bind.modelFields {
			if field.Agent == role && field.FieldName() == scale+"_model" {
				*panel.bind.modelValues[i] = value
				panel.bind.apply(panel)
				if panel.rebuildFocus != "" {
					pumpPanel(panel, panel.rebuildSection())
				}
				return
			}
		}
		t.Fatalf("missing %s %s model field", scale, role)
	}
	assertMode(config.ReviewModeSeparate, "PMQA", "Security")
	editModel("large", "PMQA", "large-pm")
	editModel("large", "Security", "large-security")
	editModel("small", config.CombinedReviewRole, "small-combined")
	panel.rebuildAt(modeKey)
	pumpPanel(panel, panel.rebuildSection())
	drivePanel(panel, keyMsg("right"))
	assertMode(config.ReviewModeCombined, config.CombinedReviewRole)
	editModel("large", config.CombinedReviewRole, "large-combined")
	panel.rebuildAt(modeKey)
	pumpPanel(panel, panel.rebuildSection())
	drivePanel(panel, keyMsg("left"))
	assertMode(config.ReviewModeSeparate, "PMQA", "Security")
	if got := panel.session.Config.CombinedReview["large"]["model"]; got != "large-combined" {
		t.Fatalf("hidden combined draft = %q", got)
	}

	// Edit the other two small settings, keeping its combined setting in the draft.
	panel.session.SetReviewMode("small", config.ReviewModeSeparate)
	panel.rebuildAt(modeKey)
	pumpPanel(panel, panel.rebuildSection())
	editModel("small", "PMQA", "small-pm")
	editModel("small", "Security", "small-security")
	panel.session.SetReviewMode("small", config.ReviewModeCombined)
	if _, err := panel.session.Save(); err != nil {
		t.Fatal(err)
	}
	saved, err := config.LoadScope(false)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"large/PMQA": "large-pm", "large/Security": "large-security", "large/PMQA+Security": "large-combined",
		"small/PMQA": "small-pm", "small/Security": "small-security", "small/PMQA+Security": "small-combined",
	}
	got := map[string]string{}
	for _, scale := range config.TaskScales {
		for _, role := range []string{"PMQA", "Security", config.CombinedReviewRole} {
			agent := config.ReviewerFor(saved, scale, role)
			got[scale+"/"+role], _ = config.ReviewModelFor(saved, agent, role, scale)
		}
	}
	if !maps.Equal(got, want) {
		t.Fatalf("saved models = %v, want %v", got, want)
	}
}

func TestFirstCombinedModeSaveKeepsDisplayedSelection(t *testing.T) {
	initial := config.DefaultConfig()
	initial.WelcomeComplete = true
	initial.Reviewers["large"]["PMQA"], initial.Reviewers["large"]["Security"] = "codex", "claude"
	initial.Models.ReviewRoles["PMQA"]["large_model"] = "shown-model"
	initial.Models.ReviewRoles["PMQA"]["large_effort"] = "medium"
	_, panel := openPanel(t, initial)
	pumpPanel(panel, panel.dispatch(sectionReview))
	drivePanel(panel, keyMsg("right"))
	drivePanel(panel, keyMsg("enter"))
	saved, err := config.LoadScope(false)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"agent": "codex", "model": "shown-model", "effort": "medium"}
	if got := saved.CombinedReview["large"]; !maps.Equal(got, want) {
		t.Fatalf("saved combined settings = %v, want %v", got, want)
	}
	if config.ReviewModeFor(saved, "large") != config.ReviewModeCombined ||
		saved.Reviewers["large"]["Security"] != "claude" || len(saved.CombinedReview["small"]) != 0 {
		t.Fatalf("mode change affected another reviewer or scale: %v", saved.CombinedReview)
	}
}
