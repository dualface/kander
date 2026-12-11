package launch

import (
	"encoding/json"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/terminal"
)

// taskLaunchReceipt contains display facts only. Replaying it neither restores
// an ended bearer credential nor claims that a historical agent is alive.
type taskLaunchReceipt struct {
	TaskID, Size, Tier, Agent, Launcher, Container, Pane string
	Target                                               terminal.Target
	SessionMarked                                        bool
}

func completedRemoteLaunch(journal *remote.ActionJournal) (StartResult, error) {
	var saved taskLaunchReceipt
	if err := json.Unmarshal(journal.Value.Result, &saved); err != nil {
		return StartResult{}, err
	}
	if saved.TaskID != journal.Value.TaskID || saved.Agent == "" || saved.Launcher == "" {
		return StartResult{}, launchError("remote.launch_reconciliation_required", journal.Path)
	}
	tier := saved.Tier
	if tier == "" && saved.Size != "" {
		tier = config.LegacyExecutionTierForSize(saved.Size)
	}
	return StartResult{executionID: journal.Value.ExecutionID, TaskID: saved.TaskID, Size: saved.Size, Tier: tier, Agent: saved.Agent, Plan: LaunchPlan{Launcher: saved.Launcher, Target: saved.Target}, Outcome: LaunchOutcome{Container: saved.Container, Pane: saved.Pane, SessionMarked: saved.SessionMarked, Replayed: true}}, nil
}
