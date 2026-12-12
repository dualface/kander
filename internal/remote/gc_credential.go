package remote

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/statemachine/clientgcadmission"
)

// stoppedExecution judges the credential file of a generation whose worktree
// lock gc holds. It returns the executor the credential records when the
// credential no longer means this host can act for the execution, and
// otherwise the reason to keep the worktree. It only reads: the credential is
// never locked, changed, or removed. Writers replace the file atomically, so
// the read sees one complete version, and a late launcher write of a new
// window, session, or process changes the stop target, which fails
// Credential.StoppedSafely; the launch receipt check below rules out a launch
// that still runs.
func (r *gcRun) stoppedExecution(w gcWorktree, path string, data []byte) (RetainedExecution, string) {
	var c Credential
	if err := json.Unmarshal(data, &c); err != nil {
		// The decoder error can quote file content; the path is enough to find it.
		return RetainedExecution{}, config.Text("gc.client_credential_damaged", path)
	}
	if !gcCheck(clientgcadmission.StoppedExecution{
		Safe: c.StoppedSafely(), Project: c.ProjectID == r.s.Info.ID, Server: c.ServerURL == r.s.ServerURL,
		Client: c.ClientID == r.s.Client.ClientID(), Generation: c.Generation == w.intent.Generation,
		Task: c.TaskID == w.task, Execution: c.ExecutionID == w.intent.ExecutionID,
	}) {
		return RetainedExecution{}, config.Text("gc.client_credential", path)
	}
	return RetainedExecution{ServerURL: c.ServerURL, ClientID: c.ClientID, ProjectID: c.ProjectID, TaskID: c.TaskID, ExecutionID: c.ExecutionID,
		Generation: c.Generation, Session: c.Session, Window: c.Window, Worktree: c.Worktree, Branch: c.Branch, BaseCommit: c.BaseCommit}, ""
}

// unfinishedLaunch reports whether any launch receipt of the execution is
// still unsettled. A receipt that cannot be decoded, or that names the execution but
// has another schema or no task, cannot be judged: err then says why and
// record names the receipt (the directory when it cannot be listed).
func (r *gcRun) unfinishedLaunch(ctx context.Context, task, execution string, held bool) (unfinished bool, record string, err error) {
	record = r.s.launchActionsDir()
	err = r.s.readLaunchActions(ctx, func(name string, data []byte) error {
		var action LocalAction
		decoded := json.Unmarshal(data, &action) == nil
		matches := action.ExecutionID == execution
		if !gcCheck(clientgcadmission.ValidReceipt{Decoded: decoded, Matches: matches, Schema: action.Schema == 1, HasTask: action.TaskID != ""}) {
			record = name
			return errors.New(config.Text("remote.launch_receipt_damaged"))
		}
		// The starter writes failed only after service settlement and
		// credential removal. A pending settlement still owns Result.
		// A successful launch instead uses Result for the launch output.
		claim := action.ClaimInput
		rolledBack := gcCheck(clientgcadmission.RollbackClear{
			Settled: action.failedAttempt(), TaskLaunch: action.Kind == "task-launch",
			SameTask: action.TaskID == task, ClaimKey: api.ValidIdentity(action.ClaimKey),
			SameExecution: claim != nil && claim.ExecutionID == execution,
			SameClient:    claim != nil && claim.ClientID == r.s.Client.ClientID(),
			Pending:       len(action.Result) != 0, Held: held,
		})
		unfinished = unfinished || !gcCheck(clientgcadmission.LaunchClear{
			Matches: matches, Complete: action.Phase == "complete", RolledBack: rolledBack,
		})
		return nil
	})
	return unfinished, record, err
}
