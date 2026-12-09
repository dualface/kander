package board

import (
	"math"

	"github.com/dualface/kander/v2/internal/statemachine/planevidence"
)

// allowsPlanEvidence projects observations collected under the review transaction.
func allowsPlanEvidence(event planevidence.Event) bool {
	_, accepted := planevidence.Step(planevidence.State{}, event, planevidence.Params{MaxWord: math.MaxUint32})
	return accepted
}

// advanceReviewRevision checks the complete stored uint64 before changing it.
func advanceReviewRevision(revision *uint64) error {
	if !allowsPlanEvidence(planevidence.RevisionWrite{High: *revision >> 32, Low: *revision & math.MaxUint32}) {
		return reviewError("review revision overflow")
	}
	*revision++
	return nil
}
