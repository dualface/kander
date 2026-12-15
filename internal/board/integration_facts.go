package board

import (
	"slices"

	"github.com/dualface/kander/v2/internal/statemachine/completionevidence"
	"github.com/dualface/kander/v2/internal/statemachine/planevidence"
	"github.com/dualface/kander/v2/internal/workflow"
)

func IntegrationGroupMembers(tx *Transaction, group string, ids []string) error {
	return coordinatorMembership(tx, group, ids)
}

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

func IntegrationReview(tx *Transaction, id string) (ReviewProgress, error) {
	return integrationReview(tx, id, nil)
}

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
