package board

import "slices"

// IntegrationScope locks review originals, execution facts and complete group
// topology for a service-owned integration record. It grants no task write.
func IntegrationScope(ids []string, group string) LockScope {
	scope := reviewScope(ids, false)
	scope.Groups = append(scope.Groups, taskStartGroup)
	if group != "" {
		scope.Groups = append(scope.Groups, group)
	}
	scope.ExclusiveBoard = true
	return scope
}

func IntegrationGroupMembers(tx *Transaction, group string, ids []string) error {
	return coordinatorMembership(tx, group, ids)
}

// activePlanBatches returns the plan batches from the first batch through the
// last non-void batch (a batch with no member left never closes, so the plan
// ends before it). It reports ok=false when task has no plan, no batches, or
// no non-void batch.
func activePlanBatches(tx *Transaction, task string) ([]ReviewPlanBatch, bool, error) {
	plan, exists, err := readTaskPlan(tx, task)
	if err != nil || !exists || len(plan.Batches) == 0 {
		return nil, false, err
	}
	for i, b := range slices.Backward(plan.Batches) {
		void, err := voidReviewBatch(tx, b.TaskIDs)
		if err != nil {
			return nil, false, err
		}
		if !void {
			return plan.Batches[:i+1], true, nil
		}
	}
	return nil, false, nil
}

// batchesEmptyRange reports whether a non-empty active batch span is a same-SHA
// no-delivery plan: every batch satisfies ReviewNoDelivery on the same full SHA.
func batchesEmptyRange(batches []ReviewPlanBatch) bool {
	if len(batches) == 0 {
		return false
	}
	base := batches[0].Base
	for _, b := range batches {
		if !ReviewNoDelivery(b) || b.Base != base {
			return false
		}
	}
	return true
}

// IntegrationReview requires the same completion gate used by done. The caller
// binds its code target separately and does not infer success from card prose.
func IntegrationReview(tx *Transaction, id string) (ReviewProgress, error) {
	progress, err := validateTaskReview(tx, id, true)
	if err != nil || progress.Status == "excluded" {
		return progress, err
	}
	batches, ok, err := activePlanBatches(tx, id)
	if err != nil {
		return progress, err
	}
	if !ok {
		return progress, dispatchEvidenceError("sealed review plan required")
	}
	progress.PlanTarget = batches[len(batches)-1].TargetCommit
	progress.EmptyRange = batchesEmptyRange(batches)
	return progress, nil
}

// IntegrationReviewProgress exposes the closed plan target with the same
// complete review scope used by the ordinary progress and completion gates.
func IntegrationReviewProgress(root, id string) (progress ReviewProgress, err error) {
	scope, err := reviewGateScope(root, id, false)
	if err != nil {
		return progress, err
	}
	scope.ReadOnly = true
	err = WithTransaction(root, scope, func(tx *Transaction) error { var e error; progress, e = IntegrationReview(tx, id); return e })
	return progress, err
}
