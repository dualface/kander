package board

import (
	"github.com/dualface/kander/v2/internal/statemachine/completionevidence"
	"github.com/dualface/kander/v2/internal/workflow"
)

type GroupEvidenceSettlement struct {
	Settled    bool
	Done       []string
	Terminated []string
}

func wrapUpsWitnessed(tx *Transaction, group, id string) (bool, error) {
	s, err := tx.Snapshot(id)
	if err != nil {
		return false, err
	}
	rounds, err := dispatchRounds(tx, s)
	if err != nil {
		return false, err
	}
	for _, d := range rounds {
		if !workflow.CompletionAllows(completionevidence.NeedsWitness{Wrap: d.Input.Kind == "wrap-up", Completed: d.State == DispatchCompleted}) {
			continue
		}
		recorded, err := readWrapUpEvidence(tx, group, d)
		if err != nil || !recorded {
			return false, err
		}
	}
	return true, nil
}
