package board

import (
	"slices"

	"github.com/dualface/kander/v2/internal/statemachine/completionevidence"
	"github.com/dualface/kander/v2/internal/statemachine/planevidence"
	"github.com/dualface/kander/v2/internal/workflow"
)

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

// The Git range starts at the original plan base. Only batches with at least
// one remaining member contribute a target or a no-delivery requirement.
type integrationPlanSpan struct {
	base   string
	active []ReviewPlanBatch
}

func effectivePlanSpan(tx *Transaction, plan ReviewPlan) (integrationPlanSpan, bool, error) {
	var span integrationPlanSpan
	for i, batch := range plan.Batches {
		if i == 0 {
			span.base = batch.Base
		}
		void, err := voidReviewBatch(tx, batch.TaskIDs)
		if err != nil {
			return integrationPlanSpan{}, false, err
		}
		if allowsPlanEvidence(planevidence.ActiveBatch{Members: len(batch.TaskIDs) != 0, Voided: void}) {
			span.active = append(span.active, batch)
		}
	}
	return span, len(span.active) != 0, nil
}

func taskPlanSpan(tx *Transaction, task string) (integrationPlanSpan, bool, error) {
	plan, exists, err := readTaskPlan(tx, task)
	if err != nil || !exists {
		return integrationPlanSpan{}, false, err
	}
	return effectivePlanSpan(tx, plan)
}

func (s integrationPlanSpan) target() string {
	return s.active[len(s.active)-1].TargetCommit
}

// batchesEmptyRange reports whether a non-empty active batch span is a same-SHA
// no-delivery plan: every batch satisfies ReviewNoDelivery on the same full SHA.
func batchesEmptyRange(batches []ReviewPlanBatch) bool {
	if !workflow.CompletionAllows(completionevidence.NonemptySpan{Nonempty: len(batches) != 0}) {
		return false
	}
	base := batches[0].Base
	for _, b := range batches {
		if !workflow.CompletionAllows(completionevidence.NoDeliverySpan{NoDelivery: ReviewNoDelivery(b), SameBase: b.Base == base}) {
			return false
		}
	}
	return true
}

// IntegrationReview requires the same completion gate used by done. The caller
// binds its code target separately and does not infer success from card prose.
// Even when validation fails with a recoverable review error, plan facts
// (PlanID, PlanMembers, PlanSealed, PlanTarget) are populated when a readable
// plan exists so the server can explain concrete next steps without changing
// the error.
func IntegrationReview(tx *Transaction, id string) (ReviewProgress, error) {
	return integrationReview(tx, id, nil)
}

// GroupIntegrationReview returns the per-member gate for one read-only pass
// over a frozen roster under IntegrationScope. Discard it before any mutation.
func GroupIntegrationReview(tx *Transaction) func(string) (ReviewProgress, error) {
	tx = tx.reviewReadView()
	closedPlans := make(map[string]ReviewProgress)
	return func(id string) (ReviewProgress, error) { return integrationReview(tx, id, closedPlans) }
}

func integrationReview(tx *Transaction, id string, closedPlans map[string]ReviewProgress) (ReviewProgress, error) {
	progress, err := validateReviewMember(tx, id, true, false, closedPlans)
	if progress.Status == "excluded" {
		return progress, err
	}
	plan, exists, planErr := readTaskPlan(tx, id)
	if err != nil {
		if planErr == nil && exists {
			progress.PlanID = plan.PlanID
			progress.PlanMembers = slices.Clone(plan.TaskIDs)
			progress.PlanSealed = plan.Sealed
			if span, ok, batchErr := effectivePlanSpan(tx, plan); batchErr == nil && ok {
				progress.PlanTarget = span.target()
				progress.EmptyRange = batchesEmptyRange(span.active)
			}
		}
		return progress, err
	}
	if planErr != nil {
		return progress, planErr
	}
	if !exists {
		return progress, dispatchEvidenceError("sealed review plan required")
	}
	span, ok, err := effectivePlanSpan(tx, plan)
	if err != nil {
		return progress, err
	}
	if !ok {
		return progress, dispatchEvidenceError("sealed review plan required")
	}
	progress.PlanMembers = slices.Clone(plan.TaskIDs)
	progress.PlanSealed = plan.Sealed
	progress.PlanTarget = span.target()
	progress.EmptyRange = batchesEmptyRange(span.active)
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
