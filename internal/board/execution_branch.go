package board

import (
	"strings"
)

func (tx *Tx) RecordExecutionBranchEntry(entry Entry, branch string) (ExecutionResult, error) {
	if strings.TrimSpace(branch) == "" || strings.ContainsAny(branch, "\r\n\x00") {
		return ExecutionResult{}, coordinatorError("execution branch binding")
	}
	return tx.executionWrite(entry, func(tx *Transaction, snapshot Snapshot, ledger *executionLedger) (string, error) {
		if !ledger.current.StartUnfinished() {
			return "", coordinatorError("execution branch needs unfinished start")
		}
		return setMetadata(snapshot.Text, FieldTaskBranch, branch)
	})
}
