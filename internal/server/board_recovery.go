package server

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/statemachine/boardrecovery"
)

func (p *project) recoveryState(prepared, unpartitioned bool) boardrecovery.State {
	phase := boardrecovery.ProjectPhaseReady
	if p.importBroken {
		phase = boardrecovery.ProjectPhaseBroken
	} else if p.indexRebuilding.Load() {
		phase = boardrecovery.ProjectPhaseRebuilding
	}
	return boardrecovery.State{
		Phase:          phase,
		Prepared:       prepared,
		Unpartitioned:  unpartitioned,
		RecoverySettle: p.recoverySettle,
		LeasesSettled:  !p.recoverySettle && !p.recoveryLeasePending,
		IndexValid:     phase == boardrecovery.ProjectPhaseReady && p.index != nil,
		WorkerActive:   p.indexWake != nil,
	}
}

// requireRecoveryLeasesReady refuses lease-liveness-sensitive competing
// admissions while an in-process recovery still owes claim settlement or a
// healthy publication-boundary lease refresh (boardrecovery.LeasesReady).
// The caller holds p.mu.
func (p *project) requireRecoveryLeasesReady() error {
	if boardrecovery.LeasesReady(p.recoveryState(false, false), boardrecovery.Params{}) {
		return nil
	}
	return apiError(api.CodeNotReady, "project "+p.info.Name+" is recovering active leases; retry shortly")
}

// checkClaimAdmission enforces recovery lease readiness before branch-snapshot
// policy validation for a new claim. The caller holds p.mu.
func (p *project) checkClaimAdmission(id string, revision uint64, branchMode string) error {
	if err := p.requireRecoveryLeasesReady(); err != nil {
		return err
	}
	return p.checkSnapshotClaim(p.taskClaimCreatesSnapshot(id), revision, branchMode)
}

func isPendingBoardTransaction(err error) bool {
	var pending *board.Error
	return errors.As(err, &pending) && pending.Code == "board.transaction_pending"
}

// handOffPreparedRecords lets a rejected request start recovery. The caller
// holds p.mu and releases it with unlockBoard. This does not call lockBoard
// or wake a worker that is already retrying.
func (p *project) handOffPreparedRecords(err error) {
	if _, ok := boardrecovery.Step(p.recoveryState(true, false), boardrecovery.HandOff{}, boardrecovery.Params{}); !ok {
		return
	}
	ids, readErr := board.PreparedOperationIDs(p.board)
	if readErr != nil {
		p.log().Debug("could not check unfinished board transactions", "error", readErr)
	}
	if _, ok := boardrecovery.Step(p.recoveryState(len(ids) > 0, false), boardrecovery.HandOff{}, boardrecovery.Params{}); ok {
		p.invalidateIndex(err)
	}
}

type boardReplayConflict struct {
	err        error
	operations []string
}

func (e *boardReplayConflict) Error() string { return e.err.Error() }
func (e *boardReplayConflict) Unwrap() error { return e.err }

var (
	boardRecoveryStep          = boardrecovery.Step
	boardRecoveryCanReconcile  = boardrecovery.CanReconcileIndex
	recoverBoardTransactionsFn = board.RecoverTransactionsContext
)

// recoverBoardTransactions runs under p.mu. Replay uses exclusive board
// access. Settlement runs only when no prepared operation can still publish.
// It returns the post-recovery kernel state derived from the final pending scan.
// When claim settlement runs, p.recoveryLeasePending is latched true so
// tryIndexRebuild retains the publication-boundary lease refresh obligation
// across retries until it succeeds with > ttl/2 reserve right before
// FinishIndexRebuild.
func (p *project) recoverBoardTransactions() (boardrecovery.State, error) {
	before, err := board.PendingOperationIDs(p.board)
	if err != nil {
		return p.recoveryState(false, false), err
	}
	state := p.recoveryState(len(before.Prepared) > 0, len(before.Unpartitioned) > 0)
	var replayErr error
	if state.Prepared || state.Unpartitioned {
		replayErr = p.replayBoardTransactions()
		after, err := board.PendingOperationIDs(p.board)
		if err != nil {
			return state, errors.Join(replayErr, err)
		}
		// An attempt may make progress before hitting a conflict on another
		// record. Partitioning alone can leave stale caches after a failed
		// publication, but it does not require claim or lease settlement.
		replayed := departedOperations(before.Prepared, after.Prepared)
		partitioned := departedOperations(before.Unpartitioned, after.Unpartitioned)
		next, ok := boardRecoveryStep(state, boardrecovery.ReplayStep{
			PreparedDeparted:      len(replayed) > 0,
			PreparedRemain:        len(after.Prepared) > 0,
			UnpartitionedDeparted: len(partitioned) > 0,
			UnpartitionedRemain:   len(after.Unpartitioned) > 0,
		}, boardrecovery.Params{})
		if !ok {
			return state, errors.Join(replayErr, fmt.Errorf(
				"board recovery kernel refused ReplayStep (phase=%v prepared=%v unpartitioned=%v)",
				state.Phase, state.Prepared, state.Unpartitioned,
			))
		}
		state = next
		p.recoverySettle = state.RecoverySettle
		if len(replayed)+len(partitioned) > 0 {
			clear(p.starts)
			p.openOrders = nil
			p.notifyBoardRecovery()
			p.log().Warn("unfinished board transaction recovered in process", "operations", append(replayed, partitioned...))
		}
		if state.Prepared {
			var conflict *board.Error
			if errors.As(replayErr, &conflict) && conflict.Code == "board.transaction_conflict" {
				return state, &boardReplayConflict{err: replayErr, operations: after.Prepared}
			}
			if replayErr != nil {
				return state, replayErr
			}
			return state, fmt.Errorf("unfinished board transactions remain after recovery: %v", after.Prepared)
		}
	}
	if boardrecovery.CanSettleClaims(state, boardrecovery.Params{}) {
		if err := p.reconcileClaims(); err != nil {
			return state, errors.Join(replayErr, err)
		}
		p.notifyBoardRecovery()
		next, ok := boardRecoveryStep(state, boardrecovery.SettleClaims{}, boardrecovery.Params{})
		if !ok {
			return state, errors.Join(replayErr, fmt.Errorf(
				"board recovery kernel refused SettleClaims (phase=%v prepared=%v unpartitioned=%v settle=%v)",
				state.Phase, state.Prepared, state.Unpartitioned, state.RecoverySettle,
			))
		}
		state = next
		p.recoverySettle = state.RecoverySettle
		p.recoveryLeasePending = true
	}
	return state, replayErr
}

func departedOperations(before, after []string) []string {
	var departed []string
	for _, id := range before {
		if _, found := slices.BinarySearch(after, id); !found {
			departed = append(departed, id)
		}
	}
	return departed
}

func (p *project) replayBoardTransactions() error {
	if fault := p.server.indexFault; fault != nil {
		if err := fault(p, "recover"); err != nil {
			return err
		}
	}
	ctx, cancel := context.WithTimeout(p.server.shutdown, indexIOTimeout)
	defer cancel()
	return recoverBoardTransactionsFn(ctx, p.board)
}

func (p *project) notifyBoardRecovery() {
	if err := p.events.reset(); err != nil {
		p.log().Error("reset events after board recovery", "error", err)
	}
	p.server.hosts.notify()
}
