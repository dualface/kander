package board

import (
	"maps"
	"testing"
)

func TestPruneRetainsTransitiveReadersAndOnlyTheirDependencies(t *testing.T) {
	runs := map[string]ReviewRun{
		"held":        {ReviewInput: ReviewInput{BatchID: "batch", PreviousRunID: "prior"}},
		"prior":       {ReviewInput: ReviewInput{BatchID: "absent"}},
		"sibling":     {ReviewInput: ReviewInput{BatchID: "same-plan"}},
		"independent": {ReviewInput: ReviewInput{PreviousRunID: "prior"}},
	}
	batches := map[string]ReviewBatch{
		"batch": {PlanID: "plan"}, "same-plan": {PlanID: "plan"},
		"resolved": {PreviousBatchID: "old"}, "old": {},
		"unrelated": {PreviousBatchID: "old"},
	}
	plans := map[string]ReviewPlan{
		"plan": {ResolvedBatches: []ReviewBatchResolution{{Request: ReviewBatchResolutionRequest{BatchID: "resolved"}}}},
	}
	for _, held := range []bool{true, false} {
		p := prunePlan{
			runs:    map[string]bool{"held": !held, "prior": true, "sibling": true, "independent": true},
			batches: map[string]bool{"batch": true, "same-plan": true, "resolved": true, "old": true, "unrelated": true},
			plans:   map[string]bool{"plan": true},
		}
		wantRuns := map[string]bool{"held": !held, "prior": !held, "sibling": !held, "independent": true}
		wantBatches := map[string]bool{"batch": !held, "same-plan": !held, "resolved": !held, "old": !held, "unrelated": true}
		for range 2 {
			retainReviewDependencies(&p, runs, batches, plans)
			if !maps.Equal(p.runs, wantRuns) || !maps.Equal(p.batches, wantBatches) || !maps.Equal(p.plans, map[string]bool{"plan": !held}) {
				t.Fatalf("held=%v: runs %v, batches %v, plans %v", held, p.runs, p.batches, p.plans)
			}
		}
	}
}
