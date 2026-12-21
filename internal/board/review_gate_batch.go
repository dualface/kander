package board

type checkedPublication struct {
	originals     bool
	runID, taskID string
}

type lockedReviewReads struct {
	verified  map[checkedPublication]bool
	snapshots map[string]Snapshot
	plans     map[string]ReviewPlan
	closures  map[string]ReviewClosure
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
