package board

import (
	"strings"
	"time"

	"github.com/dualface/kander/v2/internal/statemachine/completionevidence"
	"github.com/dualface/kander/v2/internal/workflow"
)

func stageResidualCompletion(tx *Transaction, id, text, activation string) error {
	return tx.sqliteTx.stageResidualCompletionTx(id, text, activation)
}

func residualGateApplies(started, activated string) bool {
	const layout = "2006-01-02 15:04"
	start, startErr := time.ParseInLocation(layout, strings.TrimSpace(started), time.Local)
	at, activationErr := time.ParseInLocation(layout, activated, time.Local)
	return workflow.CompletionAllows(completionevidence.ResidualApplies{
		StartValid:      startErr == nil,
		ActivationValid: activationErr == nil,
		Before:          start.Before(at),
	})
}

func ResidualReviewCategory(d ReviewDisposition) (string, bool) {
	next, _ := completionevidence.Step(completionevidence.State{}, completionevidence.ResidualDisposition{
		Unverifiable: d.Status == "unverifiable", Waived: d.Status == "waived", Deferred: d.Status == "deferred",
		Rejected: d.Status == "rejected", Scope: d.Ground == DispositionGroundScope,
	}, completionevidence.Params{})
	switch next.Category {
	case completionevidence.CategoryUnverifiable:
		return ResidualCategoryReviewUnverifiable, true
	case completionevidence.CategoryWaived:
		return ResidualCategoryAcceptedRisk, true
	case completionevidence.CategoryDeferred:
		return ResidualCategoryReviewDeferred, true
	case completionevidence.CategoryOutOfScope:
		return ResidualCategoryOutOfScopeFinding, true
	}
	return "", false
}

func residualHasReview(c *residualCard, run, finding string) bool {
	for _, item := range c.Items {
		if workflow.CompletionAllows(completionevidence.SameResidual{
			Review:  item.Source.Kind == ResidualSourceReview,
			Run:     item.Source.RunID == run,
			Finding: item.Source.FindingID == finding,
		}) {
			return true
		}
	}
	return false
}
