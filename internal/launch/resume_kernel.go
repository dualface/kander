package launch

import (
	"encoding/json"

	"github.com/dualface/kander/v2/api"

	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/statemachine/clientresume"
)

func resumeAllows(event clientresume.Event) bool {
	_, ok := clientresume.Step(clientresume.Initial(clientresume.Params{}), event, clientresume.Params{})
	return ok
}

func sameResumeExecution(claim *api.ClaimView, credential remote.Credential) bool {
	return claim != nil && resumeAllows(clientresume.ReplayRound{SameExecution: claim.ExecutionID == credential.ExecutionID, SameGeneration: claim.Generation == credential.Generation})
}

func resumeStep(action *remote.LocalAction, event clientresume.Event) (clientresume.State, bool) {
	var s clientresume.State
	if action != nil {
		switch action.Phase {
		case "prepared":
			s.Phase = clientresume.CommandPhasePrepared
		case "pending":
			s.Phase = clientresume.CommandPhasePending
		case "complete":
			s.Phase = clientresume.CommandPhaseComplete
		default:
			return s, false
		}
	}
	return clientresume.Step(s, event, clientresume.Params{})
}

func saveResumeStep(journal *remote.ActionJournal, event clientresume.Event, intent *nativeResumeIntent) error {
	next, ok := resumeStep(&journal.Value, event)
	if !ok || (next.Phase == clientresume.CommandPhasePrepared) != (intent == nil) {
		return launchError("remote.launch_receipt_damaged")
	}
	value := journal.Value
	if intent != nil {
		data, err := json.Marshal(intent)
		if err != nil {
			return err
		}
		value.Result = data
	} else {
		value.Result = nil
	}
	switch next.Phase {
	case clientresume.CommandPhasePrepared:
		if journal.Value.Phase == "complete" {
			value.ExecutionID = remote.NewExecutionID()
		}
		value.Phase = "prepared"
	case clientresume.CommandPhasePending:
		value.Phase = "pending"
	case clientresume.CommandPhaseComplete:
		value.Phase = "complete"
	default:
		return launchError("remote.launch_receipt_damaged")
	}
	journal.Value = value
	return journal.SaveDurable()
}

func resumeIntent(task string, action *remote.LocalAction) (nativeResumeIntent, error) {
	var saved nativeResumeIntent
	if action == nil || action.Phase == "prepared" {
		return saved, nil
	}
	if action.Phase != "pending" && action.Phase != "complete" {
		return saved, launchError("remote.launch_receipt_damaged")
	}
	if err := json.Unmarshal(action.Result, &saved); err != nil {
		return saved, err
	}

	if saved.NewRound || saved.Input.PendingRequest != "" {
		return saved, launchError("remote.launch_receipt_damaged")
	}
	if !resumeAllows(clientresume.NativeChild{
		MatchingTask:     saved.Input.TaskID == task,
		MatchingDecision: action.ExecutionID != "" && saved.Input.Decision == "native-resume:"+action.ExecutionID,
		Native:           saved.Input.Native, Takeover: saved.Input.Takeover,
	}) {
		return saved, launchError("remote.launch_receipt_damaged")
	}
	return saved, nil
}

func completedResumeChild(reader receiptReader, command *remote.LocalAction, input remoteLaunchInput, result StartResult) (nativeResumeIntent, error) {
	saved, err := resumeIntent(input.TaskID, command)
	if err != nil {
		return saved, err
	}
	input.SessionChecked = false
	input.Interrupt = nil
	child, found, err := reader.PeekAction("task-launch", launchReceiptInput{input.TaskID, input})
	if err != nil {
		return saved, err
	}
	if command.Phase != "pending" || saved.Input != input || !found || child.Phase != "complete" || !resumeAllows(clientresume.ValidReceipt{
		MatchingTask:      child.TaskID == input.TaskID && result.TaskID == input.TaskID,
		MatchingExecution: child.ExecutionID != "" && child.ExecutionID == result.executionID,
	}) {
		return saved, launchError("remote.launch_receipt_damaged")
	}
	return saved, nil
}
