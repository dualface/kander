package launch

import (
	"context"
	"strconv"
	"strings"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/statemachine/clientresume"
)

type remoteLaunchInput struct {
	Agent, Launcher, TaskID, Message, Decision, Base, PendingRequest string
	Takeover, Native                                                 bool
	// StartOrder is the start order a worker runs this start for: the claim
	// carries it, and the receipt key derives from it, so a retry of the same
	// order finds the same launch.
	StartOrder string `json:",omitempty"`
	// SessionChecked is set by a caller that opened the session of the host before it called
	// launchRemote: the check that precedes the session has no meaning then, and the receipt
	// decides. It is not part of the logical input, so it stays out of the receipt key and of the
	// intent a command receipt stores.
	SessionChecked bool `json:"-"`
	// Interrupt is the signal handling of the command that runs the launch; nil (the TUI) handles
	// no signal. Like SessionChecked it is not part of the logical input.
	Interrupt *launchInterrupt `json:"-"`
}

type remoteRestart struct {
	Continuation    *remote.Continuation
	Subject         *remote.Credential
	Request         api.ClaimRequest
	Proof           *client.Claim
	Session         AgentSession
	Dispatch        *board.Dispatch
	Base, SourceDir string
}

func ResumeRemote(agent, launcher, task, message, decision, base string, native bool) (StartResult, error) {
	return launchRemote(remoteLaunchInput{Agent: agent, Launcher: launcher, TaskID: task, Message: message, Decision: decision, Base: base, Takeover: true, Native: native})
}

func prepareRemoteRestart(ctx context.Context, session *remote.Session, task api.Task, cwd string, input remoteLaunchInput) (out remoteRestart, err error) {
	if !resumeAllows(clientresume.ResumableState{Working: task.State == "working", Review: task.State == "review"}) {
		return out, launchError("launch.only_tasks_in_review_or_working_can_be_resumed", task.TaskID, task.State)
	}
	if !resumeAllows(clientresume.Decision{Specified: strings.TrimSpace(input.Decision) != ""}) {
		return out, launchError("remote.takeover_decision_required")
	}
	out.Request.Decision, out.Request.ExpectedRevision = input.Decision, task.Revision
	if task.Claim != nil {
		out.Request.ExpectedGeneration = task.Claim.Generation
	}
	credential, local, err := session.Credential(task.TaskID)
	if err != nil {
		return out, err
	}
	if local {
		copy := credential
		out.Subject = &copy
	}
	local = local && task.Claim != nil && task.Claim.ClientID == session.Client.ClientID() && sameResumeExecution(task.Claim, credential)
	if !resumeAllows(clientresume.RestartLocal{Native: input.Native, LocalHolder: local}) {
		return out, launchError("remote.native_requires_local_execution")
	}
	if task.Claim != nil && task.Claim.Status == api.ClaimActive {
		if !resumeAllows(clientresume.ActiveHolder{LocalHolder: local, Lost: credential.Lost}) {
			return out, &api.Error{Code: api.CodeLeaseActive, Message: t("remote.execution_holder_required")}
		}
		state, err := session.Project.ExecutionState(ctx, task.TaskID, *credential.Claim())
		if err != nil {
			return out, err
		}
		if declaredSelfClaimStop(state.Task, state.Record, credential) {
			// Nothing can observe a self-claim, so neither a takeover nor a native continuation
			// replaces it on this host: the user releases it first, with the decision as the stop.
			return out, launchError("remote.self_claim_release_first", task.TaskID, state.Record.Kind)
		}
		if declaredTakeoverStop(ctx, session, state.Task, state.Record, credential) {
			// Nothing can observe a launcherless takeover, so neither a takeover nor a native
			// continuation replaces it on this host: the user releases it first, with the decision
			// as the stop.
			return out, launchError("remote.launcherless_takeover_release_first", task.TaskID)
		}
		observed := observeExecution(ctx, session, credential)
		if err := refuseUnprovenStop(task.TaskID, observed, input.Native); err != nil {
			return out, err
		}
		presence := observed.Presence
		out.Request.ObservationTicket, out.Request.PreviousPresence, out.Proof = state.ObservationTicket, &presence, credential.Claim()
	}
	if input.Native {
		out.Session, err = sessionFrom(task.Text)
		if err != nil {
			return out, err
		}
		if !resumeAllows(clientresume.Identity{SameSession: credential.Session == out.Session.Render(), SameWindow: credential.Window == board.MetadataFrom(task.Text, board.FieldWindow)}) {
			return out, launchError("launch.start_identity_changed")
		}
		if err := refuseUnprovenStop(task.TaskID, observeLocalExecutionEvidence(ctx, session, credential), input.Native); err != nil {
			return out, err
		}
	}
	if id := board.MetadataFrom(task.Text, "DISPATCH_ID"); id != "" {
		value, err := session.Project.Dispatch(ctx, task.TaskID, id)
		if err != nil {
			return out, err
		}
		epoch, err := strconv.ParseUint(board.MetadataFrom(task.Text, "EXECUTION_EPOCH"), 10, 64)
		if !resumeAllows(clientresume.Epoch{Parsed: err == nil, SameEpoch: epoch == value.Authorization.Epoch}) {
			return out, launchError("board.dispatch_conflict", id)
		}
		mode := "retain"
		if value.State == board.DispatchCompleted {
			mode = "settle-completed"
		}
		out.Dispatch = &value
		out.Request.Dispatch = &board.DispatchTakeover{Authorization: value.Authorization, Revision: value.Revision, Mode: mode}
	}
	out.Base, out.SourceDir = input.Base, cwd
	if input.Native && credential.Worktree != "" {
		out.SourceDir = credential.Worktree
		// A native continuation starts from the stopped worktree's HEAD. Refuse another base
		// here, before any fetch or continuation capture, so the error names the real cause;
		// CaptureContinuation still refuses a HEAD that moves after this read.
		if input.Base != "" {
			head, err := remote.LocalCommit(ctx, credential.Worktree)
			if err != nil {
				return out, err
			}
			if !resumeAllows(clientresume.Base{Specified: input.Base != "", SameHead: head == input.Base}) {
				return out, launchError("remote.native_base_not_worktree_head", head, input.Base)
			}
		}
	}
	if session.Info.Remote != "" && input.Base != "" {
		if !api.CommitSHA(input.Base) {
			return out, launchError("remote.git_evidence_sha")
		}
		if err := session.FetchCommit(ctx, out.SourceDir, input.Base); err != nil {
			return out, err
		}
	}
	if session.Info.Remote != "" && out.Base == "" {
		if input.Native && credential.Worktree != "" {
			out.SourceDir = credential.Worktree
			out.Base, err = remote.LocalCommit(ctx, credential.Worktree)
			if err != nil {
				return out, err
			}
		} else if task.Delivery != nil {
			if _, err := session.FetchDelivery(ctx, cwd, task.TaskID, task.Delivery.Commit); err != nil {
				return out, err
			}
			out.Base = task.Delivery.Commit
		} else {
			id := "remote.takeover_source_missing"
			if api.IsLocalRemote(session.Info.Remote) {
				id = "remote.local_takeover_source_missing"
			}
			return out, launchError(id)
		}
	}
	if input.Native && credential.Worktree != "" {
		value, captureErr := session.CaptureContinuation(ctx, credential, out.Base)
		if captureErr != nil {
			return out, captureErr
		}
		out.Continuation = &value
	}
	if out.Base != "" && !api.CommitSHA(out.Base) {
		return out, launchError("remote.git_evidence_sha")
	}
	return out, nil
}

// refuseUnprovenStop refuses a restart unless the local probe read the previous executor as
// stopped. A native continuation also refuses a stop only the launch receipt proves: the agent
// command was never sent, so the session it would continue never ran. A takeover or a release
// accepts that proof.
func refuseUnprovenStop(task string, observed localObservation, native bool) error {
	if resumeAllows(clientresume.StopProof{Stopped: observed.Presence.Status == "stopped", Native: native, ReceiptOnly: observed.ReceiptProof}) {
		return nil
	}
	if observed.Presence.Status == "stopped" && native && observed.ReceiptProof {
		return launchError("remote.native_unlaunched_requires_takeover", task)
	}
	return launchError("remote.restart_needs_stopped")
}
