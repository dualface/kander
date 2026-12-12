package menu

import (
	"reflect"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
)

func TestCombinedReviewProjectOverridesAndRestore(t *testing.T) {
	session, path := tempOverlaySession(t)
	const role = config.CombinedReviewRole
	session.SetReviewer("large", role, "claude")
	session.NoteModelOverride(session.ReviewModelFieldsFor(role, "large")[0], "scope-combined")
	session.SetReviewMode("large", config.ReviewModeCombined)
	if _, err := session.Save(); err != nil {
		t.Fatal(err)
	}
	if err := session.SetTarget(config.TargetOverlay); err != nil {
		t.Fatal(err)
	}
	if got := session.Config.CombinedReview["large"]["model"]; got != "scope-combined" {
		t.Fatalf("inherited model = %q", got)
	}
	_ = session.ReviewModelFieldsFor(role, "small")
	if session.FieldOverridden("combined_review") {
		t.Fatal("preview created a project override")
	}
	session.SetReviewer("large", role, "codex")
	session.NoteModelOverride(session.ReviewModelFieldsFor(role, "large")[0], "project-combined")
	if _, err := session.Save(); err != nil {
		t.Fatal(err)
	}
	scope, err := config.LoadScope(false)
	if err != nil {
		t.Fatal(err)
	}
	if got := scope.CombinedReview["large"]["model"]; got != "scope-combined" {
		t.Fatalf("project edit changed scope: %q", got)
	}
	raw, err := config.ReadOverlayFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := config.OverlayGet(raw, "combined_review", "large", "model"); got != "project-combined" {
		t.Fatalf("saved project model = %v", got)
	}
	if err := session.RestoreSection("review"); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(session.Config.CombinedReview, scope.CombinedReview) || session.FieldOverridden("combined_review") {
		t.Fatalf("restore did not return to scope: %v", session.Config.CombinedReview)
	}
}
