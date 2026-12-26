package remote

import (
	"github.com/dualface/kander/v2/internal/statemachine/clientgcremoval"
)

// Client GC worktree removal and power-loss crash recovery are decided by the
// generated kernel in internal/statemachine/clientgcremoval
// (formal/KanderFormal/Machines/ClientGCRemoval.lean).

var (
	clientGCRemovalParams clientgcremoval.Params

	// Test hook allows refinement and guard negative-control tests to observe
	// or wrap production kernel transitions without duplicating shell logic.
	clientGCRemovalStepFunc = clientgcremoval.Step
)

func stepClientGCRemoval(s clientgcremoval.State, e clientgcremoval.Event) (clientgcremoval.State, bool) {
	return clientGCRemovalStepFunc(s, e, clientGCRemovalParams)
}

func clientGCRemovalRegStatus(registered, prunable bool) clientgcremoval.RegStatus {
	if !registered {
		return clientgcremoval.RegStatusUnregistered
	}
	if prunable {
		return clientgcremoval.RegStatusPrunable
	}
	return clientgcremoval.RegStatusPinned
}

// projectClientGCRemovalRestartState projects an observed on-disk + Git
// worktree registration restart cut onto a ClientGCRemoval state proven
// reachable from Initial by restart_projection_reachable.
func projectClientGCRemovalRestartState(dirExists bool, reg clientgcremoval.RegStatus) clientgcremoval.State {
	if dirExists {
		return clientgcremoval.State{
			Dir:           clientgcremoval.DirStatusPresent,
			Reg:           clientgcremoval.RegStatusRegistered,
			Branch:        clientgcremoval.BranchStatusMatchesTip,
			IntentPresent: true,
			RecordPresent: true,
		}
	}
	return clientgcremoval.State{
		Dir:           clientgcremoval.DirStatusGone,
		Reg:           reg,
		Branch:        clientgcremoval.BranchStatusMatchesTip,
		IntentPresent: true,
		RecordPresent: true,
	}
}
