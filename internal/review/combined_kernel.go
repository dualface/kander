package review

import (
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/statemachine/clientreviewpair"
)

type combinedRuntime struct{ state clientreviewpair.State }

func (r *combinedRuntime) step(event clientreviewpair.Event) error {
	next, ok := clientreviewpair.Step(r.state, event, clientreviewpair.Params{})
	if !ok {
		return archiveError("combined run state mismatch")
	}
	r.state = next
	return nil
}

// Both locks are held. All four observations are disjoint in the kernel.
func (r *combinedRuntime) inspect(exists [2]bool) error {
	first, second := exists[0], exists[1]
	for _, event := range []clientreviewpair.Event{
		clientreviewpair.Start{First: first, Second: second},
		clientreviewpair.Both{First: first, Second: second},
		clientreviewpair.LoneFirst{First: first, Second: second},
		clientreviewpair.LoneSecond{First: first, Second: second},
	} {
		if next, ok := clientreviewpair.Step(r.state, event, clientreviewpair.Params{}); ok {
			r.state = next
			return nil
		}
	}
	return archiveError("combined run state mismatch")
}

func (r *combinedRuntime) recoverOne(run board.ReviewRun, role, id string, independent bool) error {
	return r.step(clientreviewpair.Recover{
		Matching:    run.Role == role && run.RunID == id && run.Abandonment == nil,
		Unfinished:  openReviewPhase(run.Phase),
		Unpublished: run.Phase == "finalized" && !allReviewMembersPublished(run),
		Independent: independent,
	})
}

func (r *combinedRuntime) prepared(i int, fresh bool, run board.ReviewRun, id string) error {
	matching := run.RunID == id && run.Role == combinedRoles[i] && run.Phase == "prepared"
	if i == 0 {
		return r.step(clientreviewpair.PrepareFirst{Fresh: fresh, Matching: matching})
	}
	return r.step(clientreviewpair.PrepareSecond{Fresh: fresh, Matching: matching})
}
