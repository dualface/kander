package remote

import (
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/statemachine/clientlocalguards"
)

// RetainedExecution keeps routing and workspace facts after the secret is
// removed. It grants no authority to renew or edit a task.
type RetainedExecution struct {
	ServerURL   string `json:"server_url"`
	ClientID    string `json:"client_id"`
	ProjectID   string `json:"project_id"`
	TaskID      string `json:"task_id"`
	ExecutionID string `json:"execution_id"`
	Generation  uint64 `json:"generation"`
	Session     string `json:"session,omitempty"`
	Window      string `json:"window,omitempty"`
	Worktree    string `json:"worktree,omitempty"`
	Branch      string `json:"branch,omitempty"`
	BaseCommit  string `json:"base_commit,omitempty"`
}

func retainExecution(home string, c Credential, replace bool) error {
	if c.ResourceKind != "" {
		return nil
	}
	path := filepath.Join(home, "retained-executions", projectNamespace(c.ServerURL, c.ProjectID), c.TaskID, c.ExecutionID+".json")
	if err := fs.EnsurePrivateDirectory(home, filepath.Dir(path), true); err != nil {
		return err
	}
	if !replace {
		_, found, err := fs.ReadRegularFileIfExists(home, path)
		if err != nil || found {
			return err
		}
	}
	value := RetainedExecution{ServerURL: c.ServerURL, ClientID: c.ClientID, ProjectID: c.ProjectID, TaskID: c.TaskID, ExecutionID: c.ExecutionID, Generation: c.Generation, Session: c.Session, Window: c.Window, Worktree: c.Worktree, Branch: c.Branch, BaseCommit: c.BaseCommit}
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return fs.WriteTextAtomic(home, path, string(data), true)
}

// Retained resolves only this host's exact public execution. A process bound
// to a predecessor cannot use it to clean up a successor's terminal.
func (s *Session) Retained(task api.Task) (RetainedExecution, error) {
	return s.retained(task, false)
}

// RetainedForDismiss is Retained for kander dismiss alone. It also accepts a
// coordinator process (KANDER_EXECUTION_ID equal to
// KANDER_COORDINATOR_EXECUTION_ID) that either holds the valid group
// credential of the group the member card belongs to, or (for a standalone
// card with empty TASK_GROUP) has a valid host-local ExecutionContext listing
// the card in Tasks. Every other check is unchanged, and SceneIsLocal keeps
// calling Retained.
func (s *Session) RetainedForDismiss(task api.Task) (RetainedExecution, error) {
	return s.retained(task, true)
}

func (s *Session) retained(task api.Task, dismiss bool) (RetainedExecution, error) {
	var value RetainedExecution
	switch evalRetainedClaimCheck(task, s.Client.ClientID()) {
	case clientlocalguards.ClaimCheckVerdictNoClaim:
		return value, LocalExecutionRefused(RefusalNoClaim, task.TaskID)
	case clientlocalguards.ClaimCheckVerdictInvalidTaskId:
		return value, LocalExecutionRefused(RefusalInvalidIdentity, RefusalText("label_task_id"), quoted(task.TaskID))
	case clientlocalguards.ClaimCheckVerdictInvalidClaimExecId:
		return value, LocalExecutionRefused(RefusalInvalidIdentity, RefusalText("label_claim_execution_id"), quoted(task.Claim.ExecutionID))
	case clientlocalguards.ClaimCheckVerdictForeignClient:
		return value, LocalExecutionRefused(RefusalForeignClient, task.Claim.ClientID, s.Client.ClientID())
	}
	bound := os.Getenv(EnvExecutionID)
	coordinator := os.Getenv(EnvCoordinatorExecutionID)
	var credential Credential
	var found bool
	var err error
	switch evalRetainedBindingCheck(dismiss, bound, task.Claim.ExecutionID, coordinator) {
	case clientlocalguards.BindingCheckVerdictRefuseBoundConflict:
		return value, LocalExecutionRefused(RefusalBoundExecution, bound, task.Claim.ExecutionID, coordinator)
	case clientlocalguards.BindingCheckVerdictRefuseBoundNonDismiss, clientlocalguards.BindingCheckVerdictRefuseBoundCoordMismatch:
		return value, LocalExecutionRefused(RefusalBoundExecution, bound, task.Claim.ExecutionID, RefusalValue(coordinator))
	case clientlocalguards.BindingCheckVerdictCheckCoordinator:
		if err := s.allowCoordinator(task.TaskID, task.Text, task.Claim.ExecutionID, bound); err != nil {
			return value, err
		}
		// The member's credential lives under the claim's execution ID, not
		// under the coordinator's: the process-bound lookup cannot find it.
		credential, found, err = s.credentialFor(task.TaskID, task.Claim.ExecutionID)
	case clientlocalguards.BindingCheckVerdictLookupOwn:
		credential, found, err = s.Credential(task.TaskID)
	}
	if err != nil {
		return value, err
	}
	credMatches := found && credential.ExecutionID == task.Claim.ExecutionID && credential.Generation == task.Claim.Generation
	if credMatches && evalRetainedSourceCheck(true, false, false) == clientlocalguards.RetainedSourceVerdictUseCredential {
		return RetainedExecution{ServerURL: credential.ServerURL, ClientID: credential.ClientID, ProjectID: credential.ProjectID, TaskID: credential.TaskID, ExecutionID: credential.ExecutionID, Generation: credential.Generation, Session: credential.Session, Window: credential.Window, Worktree: credential.Worktree, Branch: credential.Branch, BaseCommit: credential.BaseCommit}, nil
	}
	path := filepath.Join(s.Home, "retained-executions", projectNamespace(s.ServerURL, s.Info.ID), task.TaskID, task.Claim.ExecutionID+".json")
	data, err := fs.ReadRegularFile(s.Home, path)
	if err != nil {
		return value, err
	}
	decoded := json.Unmarshal(data, &value) == nil
	fieldsMatch := decoded && value.ServerURL == s.ServerURL && value.ClientID == s.Client.ClientID() && value.ProjectID == s.Info.ID && value.TaskID == task.TaskID && value.ExecutionID == task.Claim.ExecutionID && value.Generation == task.Claim.Generation
	if evalRetainedSourceCheck(false, decoded, fieldsMatch) != clientlocalguards.RetainedSourceVerdictUseRetainedFile {
		return RetainedExecution{}, LocalExecutionRefused(RefusalRetainedMismatch, path, task.Claim.ExecutionID, task.Claim.Generation)
	}
	return value, nil
}

// SceneIsLocal requires this host's exact saved execution routing. A public
// client ID alone is insufficient: a released recovery generation may retain
// the predecessor's WINDOW as evidence without owning that terminal.
func (s *Session) SceneIsLocal(task string, claim *api.ClaimView, window, session string) bool {
	if window == "" || session == "" {
		return false
	}
	local, err := s.Retained(api.Task{TaskID: task, Claim: claim})
	return err == nil && local.Window == window && local.Session == session
}
