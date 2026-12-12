package remote

import "github.com/dualface/kander/v2/internal/statemachine/clientgcadmission"

// A judgement is local to the worktree, runtime or scan whose facts it
// describes. Refusal never advances the caller to the next stage.
func gcBegin(event clientgcadmission.Event) (clientgcadmission.State, bool) {
	return clientgcadmission.Step(clientgcadmission.Initial(clientgcadmission.Params{}), event, clientgcadmission.Params{})
}

func gcAllows(state clientgcadmission.State, event clientgcadmission.Event) bool {
	_, ok := clientgcadmission.Step(state, event, clientgcadmission.Params{})
	return ok
}

func gcCheck(event clientgcadmission.Event) bool {
	_, ok := gcBegin(event)
	return ok
}
