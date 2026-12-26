package next

import (
	"strings"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestSharedTailGuidance(t *testing.T) {
	task := api.Task{TaskID: testTaskID, State: "working", Text: validBacklogCard(), Claim: standingClaim(), HandoffBase: testBase, HandoffReviewSize: "large", Delivery: &api.DeliveryEvidence{Commit: testCommit, Generation: 1, Purpose: "baseline"}}
	s := Snapshot{Task: task, CWD: testCWD, Remote: "origin", TargetBranch: "v2", Progress: &board.ReviewProgress{TaskID: testTaskID, Status: "requirements-needed"}}
	probeWorkingBase(t.Context(), nil, nil, &s)
	result := Derive(s)
	testassert.Contains(t, strings.Join(result.Commands, " "), "--base "+testBase)
	testassert.Contains(t, result.Step, "large")
	s.Progress, s.Plan = sealedDeliveryPlan()
	result = Derive(s)
	testassert.Eq(t, result.Phase, "deliver")
	testassert.Eq(t, len(result.Commands), 0)
	testassert.Contains(t, result.Step, "shared host")
	s.Plan.Batches[0].TargetCommit, s.Progress.PlanTarget = testBase, testBase
	result = Derive(s)
	testassert.Eq(t, result.Phase, "complete")
	testassert.NotContains(t, strings.Join(result.Commands, " "), "kander move")
	s.Progress, s.Plan = sealedNoDeliveryPlan()
	s.Plan.Batches[0].Base, s.Plan.Batches[0].TargetCommit = testBase, testBase
	s.Progress.PlanTarget = testBase
	result = Derive(s)
	testassert.Eq(t, result.Phase, "complete")
	testassert.NotContains(t, strings.Join(result.Commands, " "), "kander move")
}
