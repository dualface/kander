package board

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"

	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/statemachine/journalpartition"
)

// versionRecord persists the last commit identity and never unfreezes a contract.
type versionRecord struct {
	Revision       uint64 `json:"revision"`
	OperationID    string `json:"operation_id"`
	ContractFrozen bool   `json:"contract_frozen"`
}

func readVersion(root, id string) (v versionRecord, err error) {
	data, exists, err := fs.ReadRegularFileIfExists(root, control(root, "versions", id+".json"))
	if err != nil || !exists {
		return v, err
	}
	err = json.Unmarshal(data, &v)
	if err == nil && (v.Revision == 0 || v.OperationID == "") {
		err = kanbanError("board.transaction_invalid", id)
	}
	return v, err
}
func revision(root, id string) (uint64, error) {
	v, err := readVersion(root, id)
	return v.Revision, err
}
func operationID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

func pending(root string, ids []string) error {
	return pendingContext(nil, root, ids)
}

// PreparedOperationIDs returns sorted IDs of unfinished operations. It takes
// only the shared journal lock and does not validate or repair staged files.
func PreparedOperationIDs(root string) ([]string, error) {
	pending, err := PendingOperationIDs(root)
	return pending.Prepared, err
}

// PendingOperations separates operations that still need replay from those
// that committed but still need to be moved out of the pending partition.
type PendingOperations struct {
	Prepared, Unpartitioned []string
}

// PendingOperationIDs reports both sets in sorted order under the shared
// journal lock. A legacy committed record is a migration matter, not an
// interrupted publication in the pending partition.
func PendingOperationIDs(root string) (PendingOperations, error) {
	var pending PendingOperations
	err := withJournalLock(root, true, func() error {
		records, err := readPendingRecords(root)
		if err != nil {
			return err
		}
		for _, record := range records {
			partition := ""
			if record.Phase == "prepared" {
				partition = "pending"
			} else {
				path := control(root, "operations", "pending", record.ID+".json")
				exists, err := fs.RegularFileExists(root, path)
				if err != nil {
					return err
				}
				if exists {
					partition = "pending"
				}
			}
			state, ok := journalSlotState(partition, record.Phase, false)
			if !ok {
				return kanbanError("board.transaction_invalid", record.ID)
			}
			switch journalpartition.ClassifyPending(state, journalpartition.Params{}) {
			case journalpartition.PendingKindPrepared:
				pending.Prepared = append(pending.Prepared, record.ID)
			case journalpartition.PendingKindUnpartitioned:
				pending.Unpartitioned = append(pending.Unpartitioned, record.ID)
			}
		}
		return nil
	})
	if err != nil {
		return PendingOperations{}, err
	}
	slices.Sort(pending.Prepared)
	slices.Sort(pending.Unpartitioned)
	return pending, nil
}

// RequireNoPendingFor fails with board.transaction_pending while an operation
// record of the board at root that names one of ids, as a card or a group, is
// prepared but not applied: the check a transaction of that scope makes first.
// It reads only the records that are not committed and never lists the
// committed partition, which a transaction's own check still validates.
func RequireNoPendingFor(root string, ids ...string) error {
	var records []OperationRecord
	err := withJournalLock(root, true, func() (err error) {
		records, err = readUncommittedRecords(root)
		return err
	})
	if err != nil {
		return err
	}
	return preparedFor(records, ids)
}

func pendingContext(ctx context.Context, root string, ids []string, warnings ...*WarningLog) error {
	var records []OperationRecord
	var err error
	if ctx == nil {
		err = withJournalLock(root, true, func() error {
			records, err = readPendingRecords(root, warnings...)
			return err
		})
	} else {
		var locks lockSet
		if err = locks.takeSharedContext(ctx, root, control(root, "locks", "journal.lock")); err != nil {
			return err
		}
		records, err = readPendingRecords(root, warnings...)
		err = errors.Join(err, locks.close())
	}
	if err != nil {
		return err
	}
	return preparedFor(records, ids)
}

// preparedFor fails with board.transaction_pending when a prepared record
// names one of ids.
func preparedFor(records []OperationRecord, ids []string) error {
	for _, r := range records {
		if r.Phase == "prepared" {
			for _, id := range ids {
				if _, ok := r.Revisions[id]; ok || containsID(r.Groups, id) {
					return kanbanError("board.transaction_pending", r.ID)
				}
			}
		}
	}
	return nil
}

// operationRecords holds the journal read lock through enumeration and the
// closing of all read handles. Windows readers must not overlap replacement.
func operationRecords(root string) (records []OperationRecord, err error) {
	err = withJournalLock(root, true, func() error {
		var readErr error
		records, readErr = readOperationRecords(root)
		return readErr
	})
	return records, err
}
func readOperationRecords(root string) ([]OperationRecord, error) {
	files, err := journalFiles(root)
	if err != nil {
		return nil, err
	}
	var records []OperationRecord
	for _, file := range files {
		r, err := readJournalRecord(root, file)
		if err != nil {
			return nil, err
		}
		records = append(records, r)
	}
	return records, nil
}

func writeJSON(root, path string, value any, replace bool) error {
	b, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	return fs.WriteTextAtomic(root, path, string(b)+"\n", replace)
}

// Journal locks are terminal locks: acquire after board/group/task locks and
// release before attempting any further board/group/task lock. No callback may
// reenter a board API. Writers hold the lock until atomic-write handles close.
func withJournalLock(root string, shared bool, fn func() error) (err error) {
	var locks lockSet
	if err = locks.take(root, control(root, "locks", "journal.lock"), shared); err != nil {
		return err
	}
	defer func() { err = errors.Join(err, locks.close()) }()
	return fn()
}
func writeOperation(root, path string, record any, replace bool) error {
	return withJournalLock(root, false, func() error { return writeJSON(root, path, record, replace) })
}
