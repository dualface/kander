package review

import (
	"context"

	"github.com/dualface/kander/v2/internal/board"
)

type sealResult struct {
	PlanID       string `json:"plan_id"`
	CardRevision uint64 `json:"card_revision,omitzero"`
}

func runSealCommand(cwd, planID string) error {
	return runEvidenceSession(cwd, func(ctx context.Context, s evidenceSession) (any, error) {
		var plan board.ReviewPlan
		if err := readRemoteResource(ctx, s.Session, "plans", planID, &plan); err != nil {
			return nil, err
		}
		if len(plan.TaskIDs) != 1 {
			return nil, newGate(2, "review.single_task_required")
		}
		task, err := s.Project.Show(ctx, plan.TaskIDs[0])
		if err != nil {
			return nil, err
		}
		extension := board.ReviewPlanExtension{
			PlanID: planID, ExpectedRevision: plan.Revision, Seal: true,
			Author: board.MetadataFrom(task.Text, board.FieldOwner), Basis: "every batch of the plan is closed",
		}
		if _, err := sendEvidenceAction(ctx, s.Session, "extend-plan", extension, plan.TaskIDs); err != nil {
			return nil, err
		}
		return sealResult{PlanID: planID, CardRevision: cardRevision(ctx, s.Session, plan.TaskIDs)}, nil
	})
}
