package remote

import (
	"errors"
	"slices"

	"github.com/dualface/kander/v2/internal/config"
	receipt "github.com/dualface/kander/v2/internal/statemachine/clientlaunchreceipt"
)

// These codecs keep the existing schema-1 spelling independent of enum order.
// Unknown phases remain ambiguous during recovery and are never startable.
var launchPhases = [...]string{
	receipt.PhaseAbsent:            "",
	receipt.PhasePrepared:          "prepared",
	receipt.PhaseAllocatingSession: "allocating-session",
	receipt.PhaseSessionReady:      "session-ready",
	receipt.PhaseClaimPending:      "claim-pending",
	receipt.PhaseLaunching:         "launching",
	receipt.PhasePromptAttempted:   "prompt-attempted",
	receipt.PhaseComplete:          "complete",
	receipt.PhaseFailed:            "failed",
	receipt.PhaseUnresolved:        "unresolved",
}

var launchCommands = [...]string{
	receipt.CommandUnset: "", receipt.CommandPending: AgentCommandPending, receipt.CommandSent: AgentCommandSent,
}

var launchAllocations = [...]string{
	receipt.AllocationNone: "", receipt.AllocationAllocating: AllocationPending, receipt.AllocationReady: AllocationReady,
}

// LaunchReceipt projects the observations shared by the starter and the locked
// stop proof. Unrecognized command markers can never prove non-delivery.
func (a *LocalAction) LaunchReceipt() receipt.State {
	state := receipt.Initial(receipt.Params{})
	state.Phase = receipt.PhaseUnknown
	if i := slices.Index(launchPhases[:], a.Phase); i >= 0 {
		state.Phase = receipt.Phase(i)
	}
	if i := slices.Index(launchCommands[:], a.AgentCommand); i >= 0 {
		state.Command = receipt.Command(i)
	}
	if i := slices.Index(launchAllocations[:], a.AllocationState); i >= 0 {
		state.Allocation = receipt.Allocation(i)
	}
	state.WindowRecorded = a.Window != ""
	return state
}

// WithLaunchReceipt changes only the protocol fields of a copy. Callers set
// the physical address separately and persist only an accepted transition.
func (a LocalAction) WithLaunchReceipt(next receipt.State) LocalAction {
	a.Phase = launchPhases[next.Phase]
	a.AgentCommand = launchCommands[next.Command]
	a.AllocationState = launchAllocations[next.Allocation]
	return a
}

func (a LocalAction) failedAttempt() bool {
	if a.Kind == "task-launch" {
		return receipt.Settled(a.LaunchReceipt(), receipt.Params{})
	}
	return a.Phase == "failed"
}

func newPreparedAction(kind string) (LocalAction, error) {
	a := LocalAction{Schema: 1, Kind: kind, ExecutionID: NewExecutionID()}
	if kind != "task-launch" {
		a.Phase = "prepared"
		return a, nil
	}
	params := receipt.Params{}
	next, ok := receipt.Step(receipt.Initial(params), receipt.Prepare{}, params)
	if !ok {
		return LocalAction{}, errors.New(config.Text("remote.launch_receipt_damaged"))
	}
	return a.WithLaunchReceipt(next), nil
}
