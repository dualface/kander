package board

import (
	"errors"
	"os"
	"slices"
	"strings"
)

func terminalCardState(state string) bool {
	return state == "done" || state == "archived" || state == "trash"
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
			if !slices.Contains(p.TaskIDs, id) && !terminal && !excluded {
				unplanned = append(unplanned, id)
			}
			continue
		}
		if pointer.PlanID == p.PlanID || seenPlans[pointer.PlanID] {
			continue
		}
		seenPlans[pointer.PlanID] = true
		other, _, e := readTaskPlan(tx, id)
		if e != nil {
			return "", false, false, nil, nil, e
		}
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
		if !ok || terminalCardState(entry.State) {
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

// adoptsPreExistingStrayBatches reports whether p is an unsealed plan that
// exclusively adopts pre-existing unplanned batches (PlanID == "") whose
// recorded bindings match p.Batches and that cover every member of p.
// New off-plan runs while an unsealed active group plan exists are blocked up
// front by requireNoStrayBatch; this narrow admission prevents a deadlock when
// a pre-existing off-plan run already blocks add_members while preserving every
// original record and keeping all review obligations in force.
func adoptsPreExistingStrayBatches(tx *Transaction, p ReviewPlan) (bool, error) {
	if p.Sealed || len(p.Batches) == 0 || len(p.TaskIDs) == 0 {
		return false, nil
	}
	adopted := map[string]bool{}
	for _, b := range p.Batches {
		var existing ReviewBatch
		exists, err := readReviewJSON(tx, reviewBatchName(b.BatchID), &existing)
		if err != nil {
			return false, err
		}
		if !exists || existing.PlanID != "" {
			return false, nil
		}
		if len(differingBatchFields(existing, b, p.ReportLanguage)) > 0 {
			return false, nil
		}
		adopted[b.BatchID] = true
	}
	index := tx.reviewRuns()
	if errors.Is(index.err, os.ErrNotExist) {
		return false, nil
	}
	if index.err != nil {
		return false, index.err
	}
	hasStrayRun := map[string]bool{}
	for i := range index.entries {
		entry := &index.entries[i]
		if !entry.valid {
			return false, reviewError("invalid run entry")
		}
		entry.load(tx)
		if entry.err != nil {
			return false, entry.err
		}
		if !entry.exists {
			return false, reviewError("missing run")
		}
		if !adopted[entry.run.BatchID] {
			continue
		}
		for _, id := range p.TaskIDs {
			if containsID(entry.run.TaskIDs, id) {
				hasStrayRun[id] = true
			}
		}
	}
	return len(hasStrayRun) == len(p.TaskIDs), nil
}

func parallelGroupPlanRefusal(group string, parallel []string) error {
	return reviewError(t("board.review_plan_parallel_group", group, strings.Join(parallel, ", ")))
}

func unplannedGroupMembersRefusal(group string, unplanned []string) error {
	return reviewError(t("board.review_seal_unplanned_group", group, strings.Join(unplanned, ", ")))
}
