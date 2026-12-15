package board

func (tx *Transaction) StagedExecutionRecord(task string) (record ExecutionRecord, err error) {
	data, found, err := tx.StagedGroup(taskStartGroup, task+"/current.json")
	if err != nil {
		return record, err
	}
	if !found {
		return record, coordinatorError("start attempt missing")
	}
	if err := DecodeReviewJSON(data, &record); err != nil {
		return record, err
	}
	return record, normalizeRecord(&record)
}

func RestoreLauncherCursor(root string, entry Entry, recordID string, revision uint64, evidence bool) error {
	return restoreLauncherCursorWithRunner(fileTxRunner(root), entry, recordID, revision, evidence)
}

func restoreLauncherCursorWithRunner(run txRunner, entry Entry, recordID string, revision uint64, evidence bool) error {
	if _, err := bindExecutionCursorWithRunner(run, entry); err != nil {
		return err
	}
	v := entry.Version
	v.mu.Lock()
	defer v.mu.Unlock()
	scope := executionScope(entry)
	scope.ReadOnly = true
	err := run(nil, scope, func(tx *Transaction) error {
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
