package board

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

func ReviewBatchResolutionFacts(root string, x ReviewPlanExtension) (value ReviewResolutionFacts, err error) {
	return reviewBatchResolutionFactsWithRunner(fileTxRunner(root), x)
}

func reviewBatchResolutionFactsWithRunner(runFn txRunner, x ReviewPlanExtension) (value ReviewResolutionFacts, err error) {
	ids, err := resolutionScopeWithRunner(runFn, x)
	if err != nil {
		return value, err
	}
	err = runFn(nil, reviewScope(ids, true), func(tx *Transaction) error {
		var err error
		value, err = ReviewBatchResolutionFactsInTransaction(tx, x)
		value.TaskIDs = ids
		return err
	})
	return value, err
}

func ReviewBatchResolutionFactsInTransaction(tx *Transaction, x ReviewPlanExtension) (value ReviewResolutionFacts, err error) {
	plan, facts, err := resolutionEntry(tx, x, previewGit)
	if err != nil {
		return value, err
	}
	return ReviewResolutionFacts{PlanID: plan.PlanID, PlanRevision: plan.Revision, BatchID: facts.batch.BatchID, BatchRevision: facts.batch.Revision, Runs: facts.bound, Edges: facts.edges, CWD: plan.CWD}, nil
}
