package board

import (
	"context"
	"strings"
)

func RecordExecutionBranchWithTransaction(root string, entry Entry, branch string, extensions ...TransactionExtension) (ExecutionResult, error) {
	return recordExecutionBranchWithRunner(fileTxRunner(root), entry, branch, extensions...)
}

func recordExecutionBranchWithRunner(run txRunner, entry Entry, branch string, extensions ...TransactionExtension) (ExecutionResult, error) {
	if strings.TrimSpace(branch) == "" || strings.ContainsAny(branch, "\r\n\x00") {
		return ExecutionResult{}, coordinatorError("execution branch binding")
	}
	return executionWriteWithRunner(context.Background(), run, entry, func(tx *Transaction, snapshot Snapshot, ledger *executionLedger) (string, error) {
		if !ledger.current.StartUnfinished() {
			return "", coordinatorError("execution branch needs unfinished start")
		}
		return setMetadata(snapshot.Text, FieldTaskBranch, branch)
	}, extensions...)
}
