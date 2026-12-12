package launch

import (
	"context"
	"errors"
	"os"
	"strings"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/statemachine/clientresume"
)

func runRemoteResume(cfg *config.Config, agent *string, launcher, task, message, messageFile string, messageSet bool, timeout float64, options DispatchOptions) int {
	if err := ValidateTimeout(timeout, "resume"); err != nil {
		return fail(err)
	}
	text, err := ReadMessage(message, messageSet, messageFile, "resume")
	if err != nil {
		return fail(err)
	}
	implicit := resumeAllows(clientresume.Implicit{Agent: agent != nil, Decision: options.Decision != ""})
	if !implicit {
		// An explicit takeover starts an agent unless it replays a completed launch. Refuse it
		// before the session creates the client identity or registers the project, when no
		// receipt of this project under the keys the takeover can have is one to replay.
		// launchRemote decides from the receipt otherwise. An implicit resume may only deliver
		// the message to a live executor, so it decides for itself.
		var keys []any
		for _, newRound := range takeoverRounds(options) {
			keys = append(keys, launchReceiptInput{task, takeoverInput(task, launcher, text, agent, options, newRound)})
		}
		if err := refuseBeforeSession(cfg, launcher, "task-launch", agent != nil, keys...); err != nil {
			return fail(err)
		}
	}
	cwd, err := os.Getwd()
	if err != nil {
		return fail(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	session, err := remote.Open(ctx, cfg, cwd)
	if err != nil {
		return fail(err)
	}
	operationCtx, finishOperation := session.OperationContext(ctx)
	defer finishOperation()
	ctx = operationCtx
	card, err := session.Project.Show(ctx, task)
	if err != nil {
		return fail(err)
	}
	if implicit {
		return runImplicitNativeResume(ctx, session, card, launcher, text, messageFile, timeout, options)
	}
	return runRemoteResumeLaunch(ctx, session, card, agent, launcher, text, messageFile, timeout, options, nil)
}

// takeoverInput is the launch input of a takeover. runRemoteResumeLaunch and the check before the
// session build it here, so both name the same receipt. options.ID must be set when newRound.
func takeoverInput(task, launcher, text string, agent *string, options DispatchOptions, newRound bool) remoteLaunchInput {
	input := remoteLaunchInput{Launcher: launcher, TaskID: task, Message: text, Decision: options.Decision, Base: options.Base, Takeover: true, Native: agent == nil}
	if agent != nil {
		input.Agent = *agent
	}
	if newRound {
		input.PendingRequest = api.CollaborationRequestID(dispatchProposalKey(task, options.ID))
	}
	return input
}

// takeoverRounds lists the ways a takeover can be keyed before the card is read: as a plain
// takeover, and, when the options name a dispatch, as the round of that dispatch. A takeover
// that starts a new round without a dispatch ID gets a fresh one, so it never repeats a receipt.
func takeoverRounds(options DispatchOptions) []bool {
	if options.ID != "" {
		return []bool{false, true}
	}
	return []bool{false}
}

func runRemoteResumeLaunch(ctx context.Context, session *remote.Session, card api.Task, agent *string, launcher, text, messageFile string, timeout float64, options DispatchOptions, journal *remote.ActionJournal) int {
	var err error
	if !resumeAllows(clientresume.Decision{Specified: strings.TrimSpace(options.Decision) != ""}) {
		return fail(launchError("remote.takeover_decision_required"))
	}
	newRound := options.ID != "" || options.Kind != "" || options.Base != "" || options.EvidenceFile != ""
	// A command that already handed over is decided from its own receipt first, before any
	// limit of the dispatch the card binds now: that dispatch may belong to a later generation.
	var retry takeoverRetry
	if options.ID != "" {
		if retry, err = reconcileTakeoverRetry(ctx, session, card, launcher, text, agent, options); err != nil {
			return fail(err)
		}
	}
	bound := board.MetadataFrom(card.Text, "DISPATCH_ID")
	if bound != "" && newRound {
		dispatch, err := session.Project.Dispatch(ctx, card.TaskID, bound)
		if err != nil {
			return fail(err)
		}
		if options.ID == bound {
			if !resumeAllows(clientresume.Proposal{SameMessage: text == dispatch.Input.Message, SameKind: options.Kind == "" || options.Kind == dispatch.Input.Kind, SameBase: options.Base == "" || options.Base == dispatch.Input.Base}) {
				return fail(launchError("remote.dispatch_proposal_changed"))
			}
			// The successor this very command launched prepared the dispatch: the command
			// replays its own launch. Otherwise the takeover keeps the bound dispatch.
			newRound = retry.replay
		} else if !resumeAllows(clientresume.DispatchAllowed{SameDispatch: options.ID == bound, Completed: dispatch.State == board.DispatchCompleted}) {
			return fail(launchError("remote.finish_dispatch_before_restart"))
		}
	}
	if resumeAllows(clientresume.ReviewRound{Review: card.State == "review", Grouped: board.TaskGroupFrom(card.Text) != "", NewRound: newRound, Bound: bound != ""}) {
		record, err := session.Project.ExecutionRecord(ctx, card.TaskID)
		if err != nil {
			return fail(err)
		}
		if !record.StartUnfinished() {
			return fail(launchError("launch.review_dispatch_required", card.TaskID))
		}
	}
	// The server derives the request key from the task and the dispatch ID alone, so a handoff
	// would supersede a proposal the ID already names, and the new generation could never
	// receive one under the same ID. Only a retry of this very command replays.
	if newRound && !resumeAllows(clientresume.RoundAllowed{Named: options.ID != "", SameDispatch: bound == options.ID, Replaying: retry.replay, ExistsRequest: retry.request != nil}) {
		return fail(launchError("remote.dispatch_proposal_superseded_by_handoff", options.ID, retry.request.TargetGeneration))
	}
	if newRound && retry.request == nil {
		if err := checkResumeRound(options, text, messageFile, timeout); err != nil {
			return fail(err)
		}
	}
	if newRound && options.ID == "" {
		options.ID, err = board.NewDispatchID()
		if err != nil {
			return fail(err)
		}
	}
	input := takeoverInput(card.TaskID, launcher, text, agent, options, newRound)
	if journal != nil {
		state := nativeResumeIntent{Input: input, Options: options, NewRound: newRound}
		if err := saveResumeStep(journal, clientresume.Freeze{
			SameTask: input.TaskID == card.TaskID, SameDecision: input.Decision == "native-resume:"+journal.Value.ExecutionID,
			Native: input.Native, Confirmed: input.Takeover && journal.Value.ExecutionID != "",
		}, &state); err != nil {
			return fail(err)
		}
	}
	return executeRemoteResume(session, input, options, newRound, messageFile, timeout, journal)
}

// executeRemoteResume runs after the session of the host was opened, so the launch skips the
// check that precedes the session.
func executeRemoteResume(reader receiptReader, input remoteLaunchInput, options DispatchOptions, newRound bool, messageFile string, timeout float64, journal *remote.ActionJournal) int {
	input.SessionChecked = true
	interrupt := installLaunchInterrupt()
	defer interrupt.close()
	input.Interrupt = interrupt
	result, err := launchRemote(input)
	for _, warning := range result.Warnings {
		command.Notify("launch_warning", warning)
	}
	if err != nil {
		interrupt.finish()
		return exitLaunch(err)
	}
	// The new execution may work on the task already: a signal from here on lets the command
	// queue the new round and complete its receipt, and the result comes after both.
	interrupt.passDelivery()
	if result.Superseded {
		interrupt.finish()
		return supersededExit("resume", result.TaskID, result.Plan, result.Outcome)
	}
	code, queued := queueResumeRound(reader, input, options, newRound, messageFile, timeout, journal, result)
	interrupt.finish()
	if code >= 0 {
		return code
	}
	return startedExit("resume", board.Entry{TaskID: result.TaskID, Kind: result.Size}, result.Tier, result.Agent, result.Plan, result.Outcome, queued)
}

// queueResumeRound queues the new round of a resume and completes its command receipt. It
// returns the exit status of a failure, or -1 with the queued request when both succeeded.
func queueResumeRound(reader receiptReader, input remoteLaunchInput, options DispatchOptions, newRound bool, messageFile string, timeout float64, journal *remote.ActionJournal, result StartResult) (int, *api.CollabRequest) {
	var state nativeResumeIntent
	if journal != nil {
		var err error
		state, err = completedResumeChild(reader, &journal.Value, input, options, newRound, result)
		if err != nil {
			return fail(err), nil
		}
	}
	var queued *api.CollabRequest
	if newRound {
		request, generation, err := queueResumeRequest(input.TaskID, input.Message, timeout, options, result.executionID)
		if err == nil {
			err = checkResumeRequest(request, generation)
		}
		if err != nil {
			var serviceError *api.Error
			moved := errors.As(err, &serviceError) && serviceError.Code == api.CodeLeaseInvalid
			return exitLaunch(&UnresolvedError{TaskID: input.TaskID, Window: locationOf(result.Plan, result.Outcome), Reason: err.Error(), Command: "kander",
				resumeRound: &resumeRoundFailure{RequestID: input.PendingRequest, Options: options, MessageFile: messageFile, Timeout: timeout, ClaimMoved: moved}}), nil
		}
		queued = &request
	}
	if journal != nil {
		state.CompletedExecution = result.executionID
		if err := saveResumeStep(journal, clientresume.Finish{
			SameInput: state.Options == options && state.NewRound == newRound, ChildMatches: result.TaskID == state.Input.TaskID,
			ExecutionKnown: result.executionID != "", RoundReady: !newRound || queued != nil,
		}, &state); err != nil {
			return fail(err), nil
		}
	}
	return -1, queued
}

// takeoverRetry is what reconcileTakeoverRetry found: the proposal of the dispatch ID, if any,
// and whether the command replays the launch that queued it.
type takeoverRetry struct {
	request *api.CollabRequest
	replay  bool
}

// reconcileTakeoverRetry decides a handoff that names a dispatch ID by the one local fact that
// proves this command already handed over: its new-round launch receipt, which names the
// execution it started, together with the proposal of the dispatch ID on the server. While that
// execution holds the claim and the proposal targets its generation, the command replays the
// receipt, also after the successor prepared the dispatch and the card bound it. When the claim
// moved on to another execution, the command is refused: it never hands over a second time, and
// a new handoff needs a new --decision. Without the receipt or the proposal the command is a
// first attempt and the caller decides.
func reconcileTakeoverRetry(ctx context.Context, session *remote.Session, card api.Task, launcher, text string, agent *string, options DispatchOptions) (takeoverRetry, error) {
	var retry takeoverRetry
	requests, err := session.Project.Requests(ctx, card.TaskID)
	if err != nil {
		return retry, err
	}
	for i := range requests {
		if requests[i].Dispatch != nil && requests[i].Dispatch.ID == options.ID {
			retry.request = &requests[i]
			break
		}
	}
	if retry.request == nil {
		return retry, nil
	}
	receipt, found, err := session.PeekAction("task-launch", launchReceiptInput{card.TaskID, takeoverInput(card.TaskID, launcher, text, agent, options, true)})
	if err != nil || !resumeAllows(clientresume.RetryClaim{Found: found, Failed: receipt.Phase == "failed", Identified: receipt.ExecutionID != ""}) {
		return retry, err
	}
	if card.Claim == nil || card.Claim.ExecutionID != receipt.ExecutionID {
		var current uint64
		if card.Claim != nil {
			current = card.Claim.Generation
		}
		return retry, launchError("remote.takeover_retry_claim_moved", options.ID, retry.request.TargetGeneration, current)
	}
	retry.replay = resumeAllows(clientresume.ReplayRound{SameExecution: card.Claim.ExecutionID == receipt.ExecutionID, SameGeneration: retry.request.TargetGeneration == card.Claim.Generation})
	return retry, nil
}

// queueResumeRequest queues the proposal of a resume's new round for the execution it started
// and returns the generation of that execution. Tests replace it.
var queueResumeRequest = func(task, message string, timeout float64, options DispatchOptions, execution string) (api.CollabRequest, uint64, error) {
	return notifyRemoteForExecution(task, message, "", "", true, timeout, options, execution)
}

// checkResumeRequest refuses a request that the new generation cannot accept: one of another
// generation, or one the server already superseded or rejected. Printing it as queued would
// leave the successor waiting for a proposal that never arrives.
func checkResumeRequest(request api.CollabRequest, generation uint64) error {
	if resumeAllows(clientresume.RequestCurrent{SameGeneration: request.TargetGeneration == generation, Superseded: request.Status == api.RequestSuperseded, Rejected: request.Status == api.RequestRejected}) {
		return nil
	}
	return launchError("remote.resume_request_not_current", request.ID, request.TargetGeneration, request.Status, generation)
}
