package board

import "slices"

type ReviewResolutionFacts struct {
	TaskIDs       []string            `json:"task_ids"`
	PlanID        string              `json:"plan_id"`
	PlanRevision  uint64              `json:"plan_revision"`
	BatchID       string              `json:"batch_id"`
	BatchRevision uint64              `json:"batch_revision"`
	Runs          []ReviewResolvedRun `json:"runs"`
	Edges         []ReviewGitEdge     `json:"edges"`
	CWD           string              `json:"cwd"`
}

func (r *ReadTx) ReviewBatchResolutionFacts(x ReviewPlanExtension) (value ReviewResolutionFacts, err error) {
	if err := validateResolutionProvenance(x); err != nil {
		return value, err
	}
	err = r.runBoardReadTx(func(tx *Transaction) error {
		var err error
		value, err = ReviewBatchResolutionFactsInTransaction(tx, x)
		return err
	})
	return value, err
}

func ReviewBatchResolutionFactsInTransaction(tx *Transaction, x ReviewPlanExtension) (value ReviewResolutionFacts, err error) {
	plan, facts, err := resolutionEntry(tx, x, previewGit)
	if err != nil {
		return value, err
	}
	ids := slices.Compact(slices.Sorted(slices.Values(slices.Concat(plan.TaskIDs, facts.batch.TaskIDs))))
	return ReviewResolutionFacts{PlanID: plan.PlanID, PlanRevision: plan.Revision, BatchID: facts.batch.BatchID, BatchRevision: facts.batch.Revision, TaskIDs: ids, Runs: facts.bound, Edges: facts.edges, CWD: plan.CWD}, nil
}
