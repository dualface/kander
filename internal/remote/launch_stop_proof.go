package remote

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"

	"github.com/dualface/kander/v2/internal/fs"
	control "github.com/dualface/kander/v2/internal/statemachine/clientlaunchcontrol"
	receipt "github.com/dualface/kander/v2/internal/statemachine/clientlaunchreceipt"
)

// The message ids of LaunchStopProof.Reason. Each names the conclusion or the condition that
// was not met with a fixed sentence: the reason travels to the service with the observation, so
// it never carries a local path or a value of the receipt.
const (
	LaunchProofStopped             = "remote.launch_proof_stopped"
	LaunchProofNoReceipt           = "remote.launch_proof_no_receipt"
	LaunchProofOtherTask           = "remote.launch_proof_other_task"
	LaunchProofAmbiguous           = "remote.launch_proof_ambiguous"
	LaunchProofLockMissing         = "remote.launch_proof_lock_missing"
	LaunchProofStarterRunning      = "remote.launch_proof_starter_running"
	LaunchProofWindowRecorded      = "remote.launch_proof_window_recorded"
	LaunchProofCommandSent         = "remote.launch_proof_command_sent"
	LaunchProofCommandUnrecorded   = "remote.launch_proof_command_unrecorded"
	LaunchProofReceiptsUnavailable = "remote.launch_proof_receipts_unavailable"
)

// LaunchStopProof is what the launch receipt of an execution proves about its starter.
// Stopped is true only when the receipt shows that the starter ended before it sent the agent
// command. Reason is the message id of the conclusion.
type LaunchStopProof struct {
	Stopped bool
	Reason  string
}

// TaskLaunchStopProof reads the launch receipt of an execution that records no address (no
// window and no agent process) and decides whether its starter ended before it sent the agent
// command. It never waits, and it never creates a directory, a receipt or a lock file.
//
// The proof rests on three facts:
//   - The starter holds the exclusive lock of its receipt from BeginActionGated until the launch
//     returns, so a lock this call takes without waiting proves the starter ended. The lock
//     handle is never inherited by a child of the starter (O_CLOEXEC on POSIX, a handle without
//     OBJ_INHERIT on Windows), so a worker or terminal the starter started does not hold it.
//     On Windows the system may release the lock of a dead process a little later; the proof
//     then fails, and a later call succeeds.
//   - The receipt is read again under that lock, so no writer can change it in between: every
//     writer of a receipt holds the same lock. A receipt read before the lock could be stale.
//   - The launch writes AgentCommandSent, and saves it, before it sends the agent command, so a
//     receipt that still holds AgentCommandPending proves the command was never sent.
//
// The error reports a receipt directory or file that could not be read; the proof then holds
// nothing.
func (s *Session) TaskLaunchStopProof(ctx context.Context, credential Credential) (LaunchStopProof, error) {
	refuse := func(reason string) (LaunchStopProof, error) { return LaunchStopProof{Reason: reason}, nil }
	name, ambiguous, otherTask := "", false, false
	err := s.readLaunchActions(ctx, func(entry string, data []byte) error {
		var action LocalAction
		if err := json.Unmarshal(data, &action); err != nil {
			// A receipt that cannot be read might be the one of this execution.
			ambiguous = true
			return nil
		}
		if action.Kind != "task-launch" || action.ExecutionID != credential.ExecutionID {
			return nil
		}
		if action.Schema != 1 || action.TaskID == "" {
			ambiguous = true
			return nil
		}
		if action.TaskID != credential.TaskID {
			// A valid schema-1 receipt for another task that shared the same
			// execution ID is never locked or treated as this task's launch.
			otherTask = true
			return nil
		}
		if name != "" {
			ambiguous = true
		}
		name = entry
		return nil
	})
	if err != nil {
		return LaunchStopProof{Reason: LaunchProofReceiptsUnavailable}, err
	}
	params := control.Params{}
	selection, ok := control.Step(control.Initial(params), control.SelectReceipt{
		Ambiguous: ambiguous, Found: name != "", OtherTask: otherTask,
	}, params)
	if !ok {
		return refuse(LaunchProofAmbiguous)
	}
	switch selection.Result {
	case control.ResultInspect:
	case control.ResultMissing:
		return refuse(LaunchProofNoReceipt)
	case control.ResultOtherTask:
		return refuse(LaunchProofOtherTask)
	default:
		return refuse(LaunchProofAmbiguous)
	}
	path := filepath.Join(s.launchActionsDir(), name)
	file, err := fs.OpenExistingLockFile(s.Home, path+".lock")
	if err != nil {
		return LaunchStopProof{Reason: LaunchProofReceiptsUnavailable}, err
	}
	if file == nil {
		return refuse(LaunchProofLockMissing)
	}
	lock, held, err := fs.TryLockExclusive(file)
	if err != nil || !held {
		err = errors.Join(err, file.Close())
		if err != nil {
			return LaunchStopProof{Reason: LaunchProofReceiptsUnavailable}, err
		}
		return launchStopDecision(receipt.State{}, held), nil
	}
	proof, err := s.readHeldTaskLaunch(path, credential)
	if releaseErr := errors.Join(lock.Unlock(), file.Close()); releaseErr != nil && err == nil {
		return LaunchStopProof{Reason: LaunchProofReceiptsUnavailable}, releaseErr
	}
	return proof, err
}

// readHeldTaskLaunch decides the proof from the receipt at path, read while its lock is held.
func (s *Session) readHeldTaskLaunch(path string, credential Credential) (LaunchStopProof, error) {
	data, found, err := fs.ReadRegularFileIfExists(s.Home, path)
	if err != nil {
		return LaunchStopProof{Reason: LaunchProofReceiptsUnavailable}, err
	}
	if !found {
		return LaunchStopProof{Reason: LaunchProofNoReceipt}, nil
	}
	action, err := decodeAction(data, "task-launch")
	if err != nil || action.ExecutionID != credential.ExecutionID || action.TaskID != credential.TaskID {
		// A failed attempt the starter replaced gets a new execution, so the receipt read under
		// the lock may belong to another execution than the one found before.
		return LaunchStopProof{Reason: LaunchProofAmbiguous}, nil
	}
	return action.LaunchStopProof(), nil
}

// LaunchStopProof evaluates a validated receipt under its exclusive lock.
// Only the two phases before command delivery can prove a safe rollback.
func (action *LocalAction) LaunchStopProof() LaunchStopProof {
	return launchStopDecision(action.LaunchReceipt(), true)
}

func launchStopDecision(state receipt.State, held bool) LaunchStopProof {
	params := control.Params{}
	next, ok := control.Step(control.Initial(params), control.EvalStopProof{
		LockHeld: held, PreCommand: receipt.PreCommand(state, receipt.Params{}),
		WindowRecorded: state.WindowRecorded, Pending: state.Command == receipt.CommandPending, Sent: state.Command == receipt.CommandSent,
	}, params)
	if !ok {
		return LaunchStopProof{Reason: LaunchProofAmbiguous}
	}
	switch next.Result {
	case control.ResultRunning:
		return LaunchStopProof{Reason: LaunchProofStarterRunning}
	case control.ResultWindow:
		return LaunchStopProof{Reason: LaunchProofWindowRecorded}
	case control.ResultSent:
		return LaunchStopProof{Reason: LaunchProofCommandSent}
	case control.ResultUnrecorded:
		return LaunchStopProof{Reason: LaunchProofCommandUnrecorded}
	case control.ResultStopped:
		return LaunchStopProof{Stopped: true, Reason: LaunchProofStopped}
	default:
		return LaunchStopProof{Reason: LaunchProofAmbiguous}
	}
}
