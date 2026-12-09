package board

import (
	"encoding/json"

	"github.com/dualface/kander/v2/internal/statemachine/cardlifecycle"
	"github.com/dualface/kander/v2/internal/statemachine/memberdelivery"
	"github.com/dualface/kander/v2/internal/workflow"
)

// HistoricalDelivery reports whether a card keeps a completed member's place
// in the group topology when the remaining members deliver again.
func HistoricalDelivery(state, text string) bool {
	facts := memberdelivery.Historical{Done: state == "done", Archived: state == "archived"}
	if facts.Archived {
		facts.Completed = MetadataFrom(text, FieldResult) == "completed"
		facts.Finished = MetadataFrom(text, FieldFinishedAt) != ""
	}
	return workflow.Allows(facts)
}

func exclusionMatchesCard(s Snapshot, p ReviewPlan, e ReviewExclusion) bool {
	from, knownFrom := columnState(e.FromState)
	to, knownTo := kernelColumn(e.State)
	if !knownFrom || !knownTo {
		return false
	}
	moved, accepted := lifecycleStep(from, cardlifecycle.Move{To: to, Member: true})
	if !accepted {
		return false
	}
	group := TaskGroupFrom(s.Text)
	planBound := workflow.Allows(memberdelivery.WithdrawalPlan{
		Same: p.PlanID == e.PlanID, Absent: p.PlanID == "", Retired: e.retiredPlan,
	})
	return workflow.Allows(memberdelivery.ExclusionBinding{
		ProducerMove: moved.Excluded, SameState: e.State == s.Entry.State,
		SameResult: e.Result == MetadataFrom(s.Text, FieldResult), SameCycle: e.Cycle == planCycle(s),
		SameGroup: e.TaskGroup == group, SamePlan: planBound, Planned: p.PlanID != "", Grouped: group != "",
	})
}

// memberReviewGate gives a lost tracked plan precedence over an exclusion or
// legacy fallback, even when more than one original is damaged.
func memberReviewGate(tx *Transaction, s Snapshot, p ReviewPlan, planned, completion bool, e ReviewExclusion, excluded bool, readErr error) (memberdelivery.Gate, error) {
	var tracked bool
	if !planned {
		var err error
		var data []byte
		data, tracked, err = tx.ReadGroup(reviewControlGroup, "tracked-cycles/"+s.Entry.TaskID+".json")
		if err != nil {
			return 0, err
		}
		if excluded && e.retiredPlan {
			var current ReviewPlan
			found, err := readReviewJSON(tx, planName(e.PlanID), &current)
			if err != nil {
				return 0, err
			}
			retired := retiredPlanInstance(current, found, s.Entry.TaskID, e.PlanID)
			if !retired {
				return 0, reviewError("live withdrawal plan lacks its task pointer: " + s.Entry.TaskID)
			}
			var marker struct {
				Cycle string `json:"cycle"`
			}
			if tracked && workflow.Allows(memberdelivery.RetiredMarker{Retired: e.retiredPlan,
				MatchingCycle: json.Unmarshal(data, &marker) == nil && marker.Cycle == e.Cycle, Archived: s.Entry.State == "archived", PlanAbsent: retired}) {
				tracked = false
			}
		}
	}
	entry, _ := memberdelivery.Step(memberdelivery.State{}, memberdelivery.ReviewEntry{
		Plan: planned, Tracked: tracked, Excluded: excluded, Completion: completion,
		Done: s.Entry.State == "done", Archived: s.Entry.State == "archived",
	}, memberdelivery.Params{})
	if entry.Gate == memberdelivery.GateMissingTracked {
		return entry.Gate, reviewError("tracked execution plan missing")
	}
	if readErr != nil {
		return entry.Gate, readErr
	}
	if entry.Gate == memberdelivery.GateWithdrawn && (!exclusionMatchesCard(s, p, e) || e.compacted && !archiveDecisionMatches(s.Text, e)) {
		return entry.Gate, reviewError("member exclusion does not match the card: " + s.Entry.TaskID)
	}
	return entry.Gate, nil
}
