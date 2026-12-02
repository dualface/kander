package board

import (
	"slices"
	"testing"
)

// TestCreateReviewPlanKeepsTheCallerPlan creates a plan whose members are out of order. The board
// records them sorted, and the plan the caller sent stays as it was: the service digests that
// request again when it stages the receipt of the operation.
func TestCreateReviewPlanKeepsTheCallerPlan(t *testing.T) {
	root := tempBoard(t)
	zeta, alpha := gateCard(t, root, "zeta"), gateCard(t, root, "alpha")
	ids := []string{zeta, alpha}
	members := []string{zeta, alpha}
	p := ReviewPlan{Schema: 1, PlanID: "caller-plan", Author: "coordinator", Basis: "fixture", CWD: "/repo", TaskIDs: ids, Batches: []ReviewPlanBatch{
		{BatchID: "caller-batch", TaskIDs: members, Base: sha("a"), TargetCommit: sha("b"), Requirements: noReviewRequirements()},
	}}
	if err := CreateReviewPlanWithTransaction(root, p, nil); err != nil {
		t.Fatal(err)
	}
	want := []string{zeta, alpha}
	if !slices.Equal(p.TaskIDs, want) || !slices.Equal(p.Batches[0].TaskIDs, want) {
		t.Fatalf("caller plan changed: task_ids %v, batch task_ids %v", p.TaskIDs, p.Batches[0].TaskIDs)
	}
	if recorded := readOwedPlan(t, root, p.PlanID); !slices.IsSorted(recorded.Batches[0].TaskIDs) || !slices.IsSorted(recorded.TaskIDs) {
		t.Fatalf("recorded plan not normalized: %+v", recorded)
	}
}
