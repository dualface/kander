package board

import "slices"

// ReviewNextAction is a machine-readable recovery step for an unclosed batch.
type ReviewNextAction struct {
	Action  string   `json:"action"`
	BatchID string   `json:"batch_id"`
	Role    string   `json:"role"`
	RunIDs  []string `json:"run_ids"`
	TaskID  string   `json:"task_id,omitempty"`
}

// reviewChainHeads returns the successful runs of role that no other successful
// run names as previous_run_id. More than one head means at most one chain can
// conclude; the others close only when they qualify for superseded_runs. An
// abandoned run left its batch: it is no head, and its previous_run_id does not
// count as a reference.
func reviewChainHeads(runs []ReviewRun, role string) []string {
	runs = withoutAbandonedRuns(runs)
	referenced := map[string]bool{}
	for _, r := range runs {
		if r.Role == role && r.ExecutionStatus == "ok" && r.PreviousRunID != "" {
			referenced[r.PreviousRunID] = true
		}
	}
	var heads []string
	for _, r := range runs {
		if r.Role == role && r.ExecutionStatus == "ok" && !referenced[r.RunID] {
			heads = append(heads, r.RunID)
		}
	}
	slices.Sort(heads)
	return heads
}

func duplicateRunActions(b ReviewBatch, runs []ReviewRun) []ReviewNextAction {
	var actions []ReviewNextAction
	for _, role := range reviewRequirementRoles(b.Requirements) {
		if heads := reviewChainHeads(runs, role); len(heads) > 1 {
			actions = append(actions, ReviewNextAction{Action: "supersede-duplicate-runs", BatchID: b.BatchID, Role: role, RunIDs: heads})
		}
	}
	return actions
}
