package board

import "errors"

type checkedPublication struct {
	originals     bool
	runID, taskID string
}

type lockedReviewReads struct {
	verified  map[checkedPublication]bool
	snapshots map[string]Snapshot
	plans     map[string]ReviewPlan
	closures  map[string]ReviewClosure

	mismatches map[string]*batchError
}

func (tx *Transaction) deferTargetMismatch(err error) bool {
	var concerned *batchError
	if tx.reviewReads == nil || tx.reviewReads.mismatches == nil || !errors.As(err, &concerned) {
		return false
	}
	tx.reviewReads.mismatches[concerned.BatchID] = concerned
	return true
}

func (tx *Transaction) deferredTargetMismatch(batchID string) *batchError {
	if tx.reviewReads == nil {
		return nil
	}
	return tx.reviewReads.mismatches[batchID]
}

func (tx *Transaction) reviewReadView() *Transaction {
	if tx.reviewReads != nil {
		return tx
	}
	view := &Transaction{
		readOnly:           true,
		validateMutable:    tx.validateMutable || !tx.readOnly,
		record:             tx.record,
		sqliteTx:           tx.sqliteTx,
		sqliteRead:         tx.sqliteRead,
		sqliteStagedDocs:   tx.sqliteStagedDocs,
		sqliteStagedGroups: tx.sqliteStagedGroups,
		sqliteStagedMoves:  tx.sqliteStagedMoves,
		reviewReads: &lockedReviewReads{
			snapshots: make(map[string]Snapshot),
			plans:     make(map[string]ReviewPlan),
			closures:  make(map[string]ReviewClosure),
		},
		runs: tx.sharedReviewRuns(),
	}
	return view
}
