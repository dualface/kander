package launch

import (
	"encoding/json"

	"github.com/dualface/kander/v2/api"

	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/statemachine/clientresume"
)

// Stateless predicates use the initial state. Journal events always use
// the observed command phase, including during the second, locked check.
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

// A pending decision must reach durable storage before handing control
// to the child launch. A refused transition cannot mutate the journal.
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

// Native decisions are keyed by the parent execution ID. Check the
// frozen identity before reading the child, even on an unlocked peek.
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
	// A pre-handoff legacy record may omit the duplicate option. The
	// decision in its logical launch input always names the command.
	if saved.Options.Decision != "" && saved.Options.Decision != saved.Input.Decision {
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

// Validate both journals before queueing a proposal. SessionChecked and
// Interrupt are local execution details excluded from the receipt key.
func completedResumeChild(reader receiptReader, command *remote.LocalAction, input remoteLaunchInput, options DispatchOptions, newRound bool, result StartResult) (nativeResumeIntent, error) {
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
	if command.Phase != "pending" || saved.Input != input || saved.Options != options || saved.NewRound != newRound || !found || child.Phase != "complete" || !resumeAllows(clientresume.ValidReceipt{
		MatchingTask:      child.TaskID == input.TaskID && result.TaskID == input.TaskID,
		MatchingExecution: child.ExecutionID != "" && child.ExecutionID == result.executionID,
	}) {
		return saved, launchError("remote.launch_receipt_damaged")
	}
	return saved, nil
}
