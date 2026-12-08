package board

import "github.com/dualface/kander/v2/internal/statemachine/planevidence"

// allowsPlanEvidence projects observations collected under the review transaction.
func allowsPlanEvidence(event planevidence.Event) bool {
	_, accepted := planevidence.Step(planevidence.State{}, event, planevidence.Params{})
	return accepted
}
