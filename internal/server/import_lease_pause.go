package server

import (
	"path/filepath"
	"time"

	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/statemachine/importleasepause"
)

func importPauseDecision(event importleasepause.Event) importleasepause.PauseDecision {
	next, _ := importleasepause.Step(importleasepause.State{}, event, importleasepause.Params{})
	return next.Decision
}

// beginImportPause marks that a board import holds the project lock from now
// on. The caller holds mu.
func (p *project) beginImportPause() {
	p.importLockedAt = p.server.now()
	p.importCrashed = false
}

// takeImportPause returns when the board import that holds mu took it, and
// clears the marks of that import. It returns the zero time when no import
// holds mu, when the import failed so that the project refuses every board
// request until a restart, or when a simulated crash ended it: a dead process
// writes no lease, and the restart settles the leases (startupLeases).
func (p *project) takeImportPause() time.Time {
	lockedAt, crashed := p.importLockedAt, p.importCrashed
	p.importLockedAt, p.importCrashed = time.Time{}, false
	if importPauseDecision(importleasepause.ProjectPauseGate{
		ImportBroken: p.importBroken,
		Crashed:      crashed,
		HeldPositive: !lockedAt.IsZero(),
	}) != importleasepause.PauseDecisionAllow {
		return time.Time{}
	}
	return lockedAt
}

// pauseImportLeases runs just before a board import releases mu. No request
// can read or renew a lease while the import holds mu, so the time the import
// held it does not count against the leases that were active when it took the
// lock: their expiry moves forward by that time, which outside the lock reads
// the same as if every holder had renewed throughout. A lease that had lapsed
// before the import took the lock stays lapsed. While the publication intent
// remains, the board must keep the digest the intent names for its recovery,
// so nothing is written and the restart settles the leases instead. Nothing is
// written either while a prepared board transaction names the service group,
// or when the unfinished transactions cannot be read: such a transaction may
// have staged one of these lease files, and its replay needs the bytes it
// recorded. The recovery that replays it, in process or at the next start,
// settles the claims and gives every active lease at least one TTL. A failed
// write is logged and never changes the import result, which may already be
// published.
func (p *project) pauseImportLeases(lockedAt time.Time) {
	held := p.server.now().Sub(lockedAt)
	if importPauseDecision(importleasepause.ProjectPauseGate{
		ImportBroken: p.importBroken,
		HeldPositive: held > 0,
	}) != importleasepause.PauseDecisionAllow {
		return
	}
	pending, pendingErr := fs.RegularFileExists(p.root, filepath.Join(p.root, "control", "import-pending.json"))
	if importPauseDecision(importleasepause.ProjectPauseGate{
		ImportBroken:  p.importBroken,
		HeldPositive:  held > 0,
		ImportPending: pending,
		PendingErr:    pendingErr != nil,
	}) != importleasepause.PauseDecisionAllow {
		if pendingErr != nil {
			p.log().Error("board import left leases unpaused: publication intent unreadable", "error", pendingErr)
		} else {
			p.log().Warn("board import left leases unpaused until its publication is recovered", "held", held)
		}
		return
	}
	// Every board transaction starts under mu, so none can become prepared
	// between this check and the writes below.
	sgErr := board.RequireNoPendingFor(p.board, serviceGroup)
	sgPending := sgErr != nil && isPendingBoardTransaction(sgErr)
	sgReadErr := sgErr != nil && !sgPending
	if importPauseDecision(importleasepause.ProjectPauseGate{
		ImportBroken:        p.importBroken,
		HeldPositive:        held > 0,
		ImportPending:       pending,
		PendingErr:          pendingErr != nil,
		ServiceGroupPending: sgPending,
		ServiceGroupErr:     sgReadErr,
	}) != importleasepause.PauseDecisionAllow {
		if sgPending {
			p.log().Warn("board import left leases unpaused until the unfinished board transaction is recovered", "held", held, "error", sgErr)
		} else {
			p.log().Error("board import left leases unpaused: unfinished board transactions unreadable", "held", held, "error", sgErr)
		}
		return
	}
	_ = p.extendActiveLeases(func(expires time.Time) (time.Time, bool) {
		allow := importPauseDecision(importleasepause.LeaseExtendGate{
			StartupActive:    true,
			ExpiresAfterLock: expires.After(lockedAt),
		}) == importleasepause.PauseDecisionAllow
		return expires.Add(held), allow
	}, func(err error) error {
		p.log().Error("board import could not pause a lease", "error", err)
		return nil
	})
}
