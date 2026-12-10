package server

import (
	"context"
	"errors"
	"fmt"
	"slices"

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
		LeasesSettled:  !p.recoverySettle,
		IndexValid:     phase == boardrecovery.ProjectPhaseReady && p.index != nil,
		WorkerActive:   p.indexWake != nil,
	}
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

// recoverBoardTransactions runs under p.mu. Replay uses exclusive board
// access. Settlement runs only when no prepared operation can still publish.
func (p *project) recoverBoardTransactions() error {
	before, err := board.PendingOperationIDs(p.board)
	if err != nil {
		return err
	}
	state := p.recoveryState(len(before.Prepared) > 0, len(before.Unpartitioned) > 0)
	var replayErr error
	if state.Prepared || state.Unpartitioned {
		replayErr = p.replayBoardTransactions()
		after, err := board.PendingOperationIDs(p.board)
		if err != nil {
			return errors.Join(replayErr, err)
		}
		// An attempt may make progress before hitting a conflict on another
		// record. Partitioning alone can leave stale caches after a failed
		// publication, but it does not require claim or lease settlement.
		replayed := departedOperations(before.Prepared, after.Prepared)
		partitioned := departedOperations(before.Unpartitioned, after.Unpartitioned)
		next, ok := boardrecovery.Step(state, boardrecovery.ReplayStep{
			PreparedDeparted:      len(replayed) > 0,
			PreparedRemain:        len(after.Prepared) > 0,
			UnpartitionedDeparted: len(partitioned) > 0,
			UnpartitionedRemain:   len(after.Unpartitioned) > 0,
		}, boardrecovery.Params{})
		if ok {
			state = next
			p.recoverySettle = state.RecoverySettle
		} else {
			if len(replayed) > 0 {
				p.recoverySettle = true
			}
			state = p.recoveryState(len(after.Prepared) > 0, len(after.Unpartitioned) > 0)
		}
		if len(replayed)+len(partitioned) > 0 {
			clear(p.starts)
			p.openOrders = nil
			p.notifyBoardRecovery()
			p.log().Warn("unfinished board transaction recovered in process", "operations", append(replayed, partitioned...))
		}
		if state.Prepared {
			var conflict *board.Error
			if errors.As(replayErr, &conflict) && conflict.Code == "board.transaction_conflict" {
				return &boardReplayConflict{err: replayErr, operations: after.Prepared}
			}
			if replayErr != nil {
				return replayErr
			}
			return fmt.Errorf("unfinished board transactions remain after recovery: %v", after.Prepared)
		}
		if state.Unpartitioned && replayErr == nil {
			replayErr = fmt.Errorf("committed board transactions still await partitioning: %v", after.Unpartitioned)
		}
	}
	if boardrecovery.CanSettleClaims(state, boardrecovery.Params{}) {
		if err := p.reconcileClaims(); err != nil {
			return errors.Join(replayErr, err)
		}
		p.notifyBoardRecovery()
		if next, ok := boardrecovery.Step(state, boardrecovery.SettleClaims{}, boardrecovery.Params{}); ok {
			state = next
			p.recoverySettle = state.RecoverySettle
		} else {
			p.recoverySettle = false
		}
	}
	return replayErr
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
	return board.RecoverTransactionsContext(ctx, p.board)
}

func (p *project) notifyBoardRecovery() {
	if err := p.events.reset(); err != nil {
		p.log().Error("reset events after board recovery", "error", err)
	}
	p.server.hosts.notify()
}
