package board

import (
	"strings"
	"testing"
)

func TestUnplannedExclusionRequiresProducerBinding(t *testing.T) {
	w := newMembersWorld(t, "unplanned-binding", false)
	sealExit(t, w.root, w.second, "trash")
	original, _ := deadEndExclusion(t, w.root, w.second)
	for _, tc := range []struct {
		name   string
		change func(*ReviewExclusion)
	}{
		{"cycle", func(e *ReviewExclusion) { e.Cycle = "other" }},
		{"group", func(e *ReviewExclusion) { e.TaskGroup = "20261208-other-group" }},
		{"plan", func(e *ReviewExclusion) { e.PlanID = w.plan.PlanID }},
		{"state", func(e *ReviewExclusion) { e.State = "archived" }},
		{"result", func(e *ReviewExclusion) { e.Result = "completed" }},
		{"producer move", func(e *ReviewExclusion) { e.FromState = "trash" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := original
			tc.change(&e)
			w.writeGroup(t, exclusionName(w.second), e)
			if _, err := ReviewRemainingMembers(w.root, []string{w.first, w.second}); err == nil || !strings.Contains(err.Error(), "exclusion does not match") {
				t.Fatalf("remaining members accepted mismatched exclusion: %v", err)
			}
			err := WithTransaction(w.root, reviewScope([]string{w.first, w.second}, true), func(tx *Transaction) error {
				_, err := ReviewRemainingMembersInTransaction(tx, []string{w.first, w.second})
				return err
			})
			if err == nil || !strings.Contains(err.Error(), "exclusion does not match") {
				t.Fatalf("transaction accepted mismatched exclusion: %v", err)
			}
			p, err := ReviewTaskProgress(w.root, w.second)
			if err == nil || !strings.Contains(err.Error(), "exclusion does not match") || p.Status == "excluded" {
				t.Fatalf("mismatched exclusion: %+v %v", p, err)
			}
		})
	}
	w.writeGroup(t, exclusionName(w.second), original)
	w.writeGroup(t, "tracked-cycles/"+w.second+".json", map[string]string{"cycle": original.Cycle})
	if p, err := IntegrationReviewProgress(w.root, w.second); err == nil || !strings.Contains(err.Error(), "tracked execution plan missing") || p.Status == "excluded" {
		t.Fatalf("tracked plan loss: %+v %v", p, err)
	}
}
