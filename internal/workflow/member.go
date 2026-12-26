// Package workflow projects task and publication facts shared by the board and its clients.
package workflow

import "github.com/dualface/kander/v2/internal/statemachine/memberdelivery"

// Allows evaluates a member delivery guard on the facts observed by the caller.
func Allows(event memberdelivery.Event) bool {
	_, ok := memberdelivery.Step(memberdelivery.State{}, event, memberdelivery.Params{})
	return ok
}

// Purpose maps the wire spelling to the integration purpose used by the kernel.
func Purpose(value string) (memberdelivery.Purpose, bool) {
	switch value {
	case "initialize":
		return memberdelivery.PurposeInit, true
	case "assemble":
		return memberdelivery.PurposeAssemble, true
	case "deliver":
		return memberdelivery.PurposeDeliver, true
	default:
		return 0, false
	}
}
