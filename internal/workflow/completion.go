package workflow

import "github.com/dualface/kander/v2/internal/statemachine/completionevidence"

// CompletionAllows evaluates a wrap-up or retention guard on its observed facts.
func CompletionAllows(event completionevidence.Event) bool {
	_, ok := completionevidence.Step(completionevidence.State{}, event, completionevidence.Params{})
	return ok
}
