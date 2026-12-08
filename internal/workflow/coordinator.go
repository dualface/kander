package workflow

import "github.com/dualface/kander/v2/internal/statemachine/coordinatorevidence"

// CoordinatorAllows evaluates the evidence a coordinator operation observed.
func CoordinatorAllows(event coordinatorevidence.Event) bool {
	_, ok := coordinatorevidence.Step(coordinatorevidence.State{}, event, coordinatorevidence.Params{})
	return ok
}
