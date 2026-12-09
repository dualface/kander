package board

import (
	"slices"
	"strings"

	"github.com/dualface/kander/v2/internal/statemachine/planevidence"
)

func terminalCardState(state string) bool {
	return allowsPlanEvidence(planevidence.Terminal{Done: state == "done", Archived: state == "archived", Trash: state == "trash"})
}

// reviewPlanGroup returns the common non-empty TASK_GROUP shared by every member
// of p. Excluded members read the group recorded in their exclusion record so
// sealing still identifies the group even if a trashed card was later removed.
func reviewPlanGroup(tx *Transaction, p ReviewPlan) (string, error) {
	group := ""
	for i, id := range p.TaskIDs {
		var g string
		if excl, excluded, err := readMemberExclusion(tx, id); err != nil {
			return "", err
		} else if excluded {
			g = excl.TaskGroup
		} else {
			s, err := tx.Snapshot(id)
			if err != nil {
				return "", err
			}
			g = TaskGroupFrom(s.Text)
		}
		if i == 0 {
			group = g
		} else if g != group {
			return "", nil
		}
	}
	return group, nil
}

// groupPlanFacts evaluates the two group-plan invariants for plan p:
//   - free: no other unsealed plan of p's task group still has a non-terminal,
//     non-excluded member (parallel lists any such plan IDs, sorted).
//   - covered: no non-terminal, non-excluded card of p's task group outside
//     p.TaskIDs lacks a task-plans/<id>.json pointer (unplanned lists any such
//     card IDs, sorted).
//
// Plans whose members do not share a non-empty TASK_GROUP always satisfy both.
func groupPlanFacts(tx *Transaction, p ReviewPlan) (group string, free, covered bool, parallel, unplanned []string, err error) {
	group, err = reviewPlanGroup(tx, p)
	if err != nil {
		return "", false, false, nil, nil, err
	}
	if group == "" {
		return "", true, true, nil, nil, nil
	}
	b, err := scan(tx.root)
	if err != nil {
		return "", false, false, nil, nil, err
	}
	if len(b.Problems) != 0 {
		return "", false, false, nil, nil, reviewError("board membership integrity")
	}
	groupIDs := []string{}
	for id, entry := range b.Entries {
		text, e := readCardText(entry)
		if e != nil {
			return "", false, false, nil, nil, e
		}
		if TaskGroupFrom(text) == group {
			groupIDs = append(groupIDs, id)
		}
	}
	slices.Sort(groupIDs)

	seenPlans := map[string]bool{}
	for _, id := range groupIDs {
		entry := b.Entries[id]
		terminal := terminalCardState(entry.State)
		excluded, e := memberExcluded(tx, id)
		if e != nil {
			return "", false, false, nil, nil, e
		}
		var pointer struct {
			PlanID string `json:"plan_id"`
		}
		pointed, e := readReviewJSON(tx, taskPlanName(id), &pointer)
		if e != nil {
			return "", false, false, nil, nil, e
		}
		if !pointed {
			if allowsPlanEvidence(planevidence.Uncovered{Listed: slices.Contains(p.TaskIDs, id), Terminal: terminal, Excluded: excluded}) {
				unplanned = append(unplanned, id)
			}
			continue
		}
		if !allowsPlanEvidence(planevidence.InspectForeignPlan{Own: pointer.PlanID == p.PlanID, Seen: seenPlans[pointer.PlanID]}) {
			continue
		}
		other, exists, e := readTaskPlan(tx, id)
		if e != nil {
			return "", false, false, nil, nil, e
		}
		if !exists {
			continue
		}
		seenPlans[other.PlanID] = true
		if other.Sealed {
			continue
		}
		active, e := planHasActiveMember(tx, b, other)
		if e != nil {
			return "", false, false, nil, nil, e
		}
		if active {
			parallel = append(parallel, other.PlanID)
		}
	}
	slices.Sort(parallel)
	return group, len(parallel) == 0, len(unplanned) == 0, parallel, unplanned, nil
}

// planHasActiveMember reports whether p names at least one card that is neither
// in a terminal state (done, archived, trash) nor excluded.
func planHasActiveMember(tx *Transaction, b Board, p ReviewPlan) (bool, error) {
	for _, id := range p.TaskIDs {
		entry, ok := b.Entries[id]
		if !allowsPlanEvidence(planevidence.ActiveCandidate{Found: ok, Terminal: terminalCardState(entry.State)}) {
			continue
		}
		excluded, err := memberExcluded(tx, id)
		if err != nil {
			return false, err
		}
		if !excluded {
			return true, nil
		}
	}
	return false, nil
}

func parallelGroupPlanRefusal(group string, parallel []string) error {
	return reviewError(t("board.review_plan_parallel_group", group, strings.Join(parallel, ", ")))
}

func unplannedGroupMembersRefusal(group string, unplanned []string) error {
	return reviewError(t("board.review_seal_unplanned_group", group, strings.Join(unplanned, ", ")))
}
