package server

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/dualface/kander/v2/internal/board"
)

func isPendingBoardTransaction(err error) bool {
	var pending *board.Error
	return errors.As(err, &pending) && pending.Code == "board.transaction_pending"
}

// handOffPreparedRecords lets a rejected request start recovery. The caller
// holds p.mu and releases it with unlockBoard. This does not call lockBoard
// or wake a worker that is already retrying.
func (p *project) handOffPreparedRecords(err error) {
	if p.indexWake != nil {
		return
	}
	ids, readErr := board.PreparedOperationIDs(p.board)
	if readErr != nil {
		p.log().Debug("could not check unfinished board transactions", "error", readErr)
	}
	if len(ids) > 0 {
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
	var replayErr error
	if len(before.Prepared)+len(before.Unpartitioned) > 0 {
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
		if len(replayed) > 0 {
			p.recoverySettle = true
		}
		if len(replayed)+len(partitioned) > 0 {
			clear(p.starts)
			p.openOrders = nil
			p.notifyBoardRecovery()
			p.log().Warn("unfinished board transaction recovered in process", "operations", append(replayed, partitioned...))
		}
		if len(after.Prepared) > 0 {
			var conflict *board.Error
			if errors.As(replayErr, &conflict) && conflict.Code == "board.transaction_conflict" {
				return &boardReplayConflict{err: replayErr, operations: after.Prepared}
			}
			if replayErr != nil {
				return replayErr
			}
			return fmt.Errorf("unfinished board transactions remain after recovery: %v", after.Prepared)
		}
		if len(after.Unpartitioned) > 0 && replayErr == nil {
			replayErr = fmt.Errorf("committed board transactions still await partitioning: %v", after.Unpartitioned)
		}
	}
	if p.recoverySettle {
		if err := p.reconcileClaims(); err != nil {
			return errors.Join(replayErr, err)
		}
		p.notifyBoardRecovery()
		p.recoverySettle = false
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
