package menu

import (
	"os"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
)

func TestReviewModeIsHostConfigurationOnBothTabs(t *testing.T) {
	session, overlay := tempOverlaySession(t)
	session.AttachPolicy(serverPolicy(2))
	session.SetReviewMode("large", config.ReviewModeCombined)
	if session.PolicyDirty() || !session.ScopeDirty {
		t.Fatalf("a Global edit: policy dirty %v, scope dirty %v", session.PolicyDirty(), session.ScopeDirty)
	}
	if session.PolicyLabel("review_mode", "large") != "" {
		t.Fatal("review_mode carries a policy label")
	}
	if _, err := session.Save(); err != nil {
		t.Fatal(err)
	}
	saved, err := config.LoadScope(true)
	if err != nil || config.ReviewModeFor(saved, "large") != config.ReviewModeCombined || config.ReviewModeFor(saved, "small") != config.ReviewModeSeparate {
		t.Fatalf("config.json review_mode %v: %v", saved.ReviewMode, err)
	}

	if err := session.SetTarget(config.TargetOverlay); err != nil {
		t.Fatal(err)
	}
	session.SetReviewMode("small", config.ReviewModeCombined)
	if session.PolicyDirty() || !session.OverlayDirty || !session.FieldOverridden("review_mode", "small") {
		t.Fatalf("a Project edit: policy dirty %v, overlay dirty %v", session.PolicyDirty(), session.OverlayDirty)
	}
	if !session.SectionHasOverrides("review") {
		t.Fatal("the review page does not own the review_mode override")
	}
	if _, err := session.Save(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(overlay)
	if err != nil || !strings.Contains(string(data), `"review_mode"`) || !strings.Contains(string(data), `"combined"`) {
		t.Fatalf("overlay %s: %v", data, err)
	}
}
