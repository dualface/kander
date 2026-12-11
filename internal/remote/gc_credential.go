package remote

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/dualface/kander/v2/internal/config"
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
func (r *gcRun) stoppedExecution(ctx context.Context, w gcWorktree, path string, data []byte) (RetainedExecution, string) {
	var c Credential
	if err := json.Unmarshal(data, &c); err != nil {
		// The decoder error can quote file content; the path is enough to find it.
		return RetainedExecution{}, config.Text("gc.client_credential_damaged", path)
	}
	held := config.Text("gc.client_credential", path)
	if !c.StoppedSafely() || c.ProjectID != r.s.Info.ID || c.ServerURL != r.s.ServerURL || c.ClientID != r.s.Client.ClientID() ||
		c.Generation != w.intent.Generation || c.TaskID != w.task || c.ExecutionID != w.intent.ExecutionID {
		return RetainedExecution{}, held
	}
	// A bad receipt of this project blocks every lost credential of the
	// project, on purpose: it might be the receipt of this execution.
	unfinished, record, err := r.unfinishedLaunch(ctx, c.ExecutionID)
	switch {
	case err != nil:
		return RetainedExecution{}, config.Text("gc.client_credential_receipt", path, record, err.Error())
	case unfinished:
		return RetainedExecution{}, held
	}
	return RetainedExecution{ServerURL: c.ServerURL, ClientID: c.ClientID, ProjectID: c.ProjectID, TaskID: c.TaskID, ExecutionID: c.ExecutionID,
		Generation: c.Generation, Session: c.Session, Window: c.Window, Worktree: c.Worktree, Branch: c.Branch, BaseCommit: c.BaseCommit}, ""
}

// unfinishedLaunch reports whether a launch receipt of the execution is not
// complete. A receipt that cannot be decoded, or that names the execution but
// has another schema or no task, cannot be judged: err then says why and
// record names the receipt (the directory when it cannot be listed).
func (r *gcRun) unfinishedLaunch(ctx context.Context, execution string) (unfinished bool, record string, err error) {
	record = r.s.launchActionsDir()
	err = r.s.readLaunchActions(ctx, func(name string, data []byte) error {
		var action LocalAction
		if err := json.Unmarshal(data, &action); err != nil {
			record = name
			return errors.New(config.Text("remote.launch_receipt_damaged"))
		}
		if action.ExecutionID != execution {
			return nil
		}
		if action.Schema != 1 || action.TaskID == "" {
			record = name
			return errors.New(config.Text("remote.launch_receipt_damaged"))
		}
		unfinished = unfinished || action.Phase != "complete"
		return nil
	})
	return unfinished, record, err
}
