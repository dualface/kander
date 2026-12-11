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

func clientGCRemovalResumeState(dirExists bool) clientgcremoval.State {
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
		Reg:           clientgcremoval.RegStatusPrunable,
		Branch:        clientgcremoval.BranchStatusMatchesTip,
		IntentPresent: true,
		RecordPresent: true,
	}
}
