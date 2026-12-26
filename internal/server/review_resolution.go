package server

import (
	"context"
	"net/http"
	"reflect"
	"slices"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
)

func (p *project) resolutionTasksTx(r *board.ReadTx, input board.ReviewPlanExtension) ([]string, error) {
	plan, err := r.ReadReviewPlan(input.PlanID)
	if err != nil {
		return nil, err
	}
	if input.ResolveBatch == nil {
		return nil, apiError(api.CodeInvalidRequest, "resolution request required")
	}
	batch, err := r.ReadReviewBatch(input.ResolveBatch.BatchID)
	if err != nil {
		return nil, err
	}
	return slices.Compact(slices.Sorted(slices.Values(slices.Concat(plan.TaskIDs, batch.TaskIDs)))), nil
}

func (p *project) resolutionFacts(input board.ReviewPlanExtension) outcome {
	var facts board.ReviewResolutionFacts
	err := p.readTx(context.Background(), func(r *board.ReadTx) error {
		var e error
		facts, e = r.ReviewBatchResolutionFacts(input)
		return e
	})
	return result(http.StatusOK, facts, err)
}

func (p *project) resolveReview(scope receiptScope, input api.ReviewResolution, h holder) outcome {
	return p.reviewWrite(scope, "review-resolve-batch", input, func(r *board.ReadTx) ([]string, error) {
		return p.resolutionTasksTx(r, input.Extension)
	}, h, func(tx *board.Tx) (any, error) {
		ids, err := p.resolutionTasksTx(&tx.ReadTx, input.Extension)
		if err != nil {
			return nil, err
		}
		facts, err := tx.ReviewBatchResolutionFacts(input.Extension)
		if err != nil {
			return nil, err
		}
		facts.TaskIDs = ids
		if !reflect.DeepEqual(facts, input.Facts) {
			return nil, apiError(api.CodeEvidenceIncomplete, "historical resolution originals changed since inspection")
		}
		return map[string]string{"plan_id": input.Extension.PlanID}, tx.ResolveReviewBatch(input.Extension, input.Git)
	})
}
