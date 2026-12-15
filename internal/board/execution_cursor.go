package board

func (r *ReadTx) RestoreLauncherCursor(entry Entry, recordID string, revision uint64, evidence bool) error {
	if _, err := r.BindExecutionCursor(entry); err != nil {
		return err
	}
	v := entry.Version
	v.mu.Lock()
	defer v.mu.Unlock()
	err := r.runBoardReadTx(func(tx *Transaction) error {
		snapshot, err := tx.Snapshot(entry.TaskID)
		if err != nil {
			return err
		}
		ledger, err := readExecutionLedger(tx, snapshot)
		if err != nil {
			return err
		}
		current := ledger.current
		if current == nil || current.ID != recordID || !current.StartUnfinished() || revision < current.Revision || revision > snapshot.Revision {
			return coordinatorError("start recovery cursor binding")
		}
		v.fence = ExecutionFence{RecordID: current.ID, Cycle: current.Cycle, launcher: true}
		v.revision, v.advanced = revision, evidence || revision != snapshot.Revision
		return nil
	})
	return err
}
