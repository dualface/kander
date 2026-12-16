package board

import (
	"encoding/json"
	"maps"
	"os"
	"slices"
	"strings"
	"unicode/utf8"
)

type sqliteDocKey struct {
	taskID, path string
}

type sqliteGroupKey struct {
	groupID, path string
}

type groupDirEntry struct {
	Name  string
	IsDir bool
}

func (r *ReadTx) storedRecordID(task string) (string, error) {
	data, exists, err := r.ReadGroupDocument(taskStartGroup, task+"/current.json")
	if err != nil || !exists {
		return "", err
	}
	var pointer struct {
		ID string `json:"id"`
	}
	if err = json.Unmarshal(data, &pointer); err != nil {
		return "", coordinatorError("start attempt identity")
	}
	return pointer.ID, nil
}

func (tx *Tx) runBoardTx(fn func(*Transaction) error) error {
	opID, err := operationID()
	if err != nil {
		return err
	}
	btx := &Transaction{
		now:                tx.now,
		sqliteTx:           tx,
		sqliteRead:         &tx.ReadTx,
		record:             OperationRecord{Schema: 1, ID: opID, Phase: "prepared", Revisions: map[string]uint64{}},
		sqliteStagedDocs:   map[sqliteDocKey][]byte{},
		sqliteStagedGroups: map[sqliteGroupKey][]byte{},
		sqliteStagedMoves:  map[string]string{},
	}
	if err := fn(btx); err != nil {
		return err
	}
	return btx.flushSQLite()
}

func (r *ReadTx) runBoardReadTx(fn func(*Transaction) error) error {
	return fn(&Transaction{readOnly: true, sqliteRead: r, record: OperationRecord{Schema: 1, Revisions: map[string]uint64{}}})
}

func (r *ReadTx) runBoardReadTxMutable(fn func(*Transaction) error) error {
	return fn(&Transaction{readOnly: true, validateMutable: true, sqliteRead: r, record: OperationRecord{Schema: 1, Revisions: map[string]uint64{}}})
}

func (tx *Transaction) flushSQLite() error {
	if tx.sqliteTx == nil || (len(tx.sqliteStagedDocs) == 0 && len(tx.sqliteStagedGroups) == 0 && len(tx.sqliteStagedMoves) == 0 && len(tx.record.Revisions) == 0) {
		return nil
	}
	if tx.readOnly {
		return kanbanError("board.transaction_invalid", "read-only")
	}
	touchedTasks := map[string]bool{}
	for id := range tx.record.Revisions {
		touchedTasks[id] = true
	}
	for k := range tx.sqliteStagedDocs {
		touchedTasks[k.taskID] = true
	}
	for id := range tx.sqliteStagedMoves {
		touchedTasks[id] = true
	}
	for _, id := range sortedMapKeys(touchedTasks) {
		row, found, err := tx.sqliteTx.GetTaskRow(id)
		if err != nil {
			return err
		}
		if !found {
			return kanbanError("board.task_does_not_exist", id)
		}
		state, rev := row.Summary.State, row.Revision
		if nextState, moved := tx.sqliteStagedMoves[id]; moved {
			state = nextState
		}
		if nextRev, ok := tx.record.Revisions[id]; ok {
			rev = nextRev
		}
		frozen := row.ContractFrozen || state != "backlog"
		specBytes, hasSpecWrite := tx.sqliteStagedDocs[sqliteDocKey{taskID: id, path: "spec.md"}]
		if hasSpecWrite || state != row.Summary.State || rev != row.Revision {
			specText := string(specBytes)
			if !hasSpecWrite {
				raw, exists, err := tx.sqliteTx.ReadDocument(id, "spec.md")
				if err != nil {
					return err
				}
				if !exists {
					return kanbanError("board.task_does_not_exist", id)
				}
				specText = string(raw)
			}
			if err := tx.sqliteTx.PutTaskRaw(id, state, rev, tx.record.ID, frozen, specText, row.ClaimJSON); err != nil {
				return err
			}
		}
		for k, data := range tx.sqliteStagedDocs {
			if k.taskID == id && k.path != "spec.md" {
				if err := tx.sqliteTx.PutDocumentNoBump(id, k.path, data); err != nil {
					return err
				}
			}
		}
	}
	groupKeys := slices.Collect(maps.Keys(tx.sqliteStagedGroups))
	slices.SortFunc(groupKeys, func(a, b sqliteGroupKey) int {
		if a.groupID != b.groupID {
			return strings.Compare(a.groupID, b.groupID)
		}
		return strings.Compare(a.path, b.path)
	})
	for _, k := range groupKeys {
		if err := tx.sqliteTx.PutGroupDocument(k.groupID, k.path, tx.sqliteStagedGroups[k]); err != nil {
			return err
		}
	}
	return nil
}

func (tx *Transaction) sqliteReadSnapshot(id string) (Snapshot, error) {
	if tx.reviewReads != nil {
		if cached, ok := tx.reviewReads.snapshots[id]; ok {
			return cached, nil
		}
	}
	s, err := tx.sqliteRead.Snapshot(id)
	if err != nil {
		return Snapshot{}, err
	}
	if !tx.readOnly || tx.validateMutable {
		if err := ValidateMutable(s.Entry, s.Text); err != nil {
			return Snapshot{}, err
		}
	}
	if tx.reviewReads != nil {
		tx.reviewReads.snapshots[id] = s
	}
	return s, nil
}

func listChildrenOrNotExist(paths []string, err error, prefix string) ([]groupDirEntry, error) {
	if err != nil {
		return nil, err
	}
	if len(paths) == 0 {
		return nil, os.ErrNotExist
	}
	return immediateChildren(paths, prefix), nil
}

func (tx *Transaction) listTaskSubdir(s Snapshot, subdir string) ([]groupDirEntry, error) {
	prefix := strings.TrimSuffix(subdir, "/") + "/"
	paths, err := tx.sqliteRead.ListDocumentsWithPrefix(s.Entry.TaskID, prefix)
	return listChildrenOrNotExist(paths, err, prefix)
}

func (tx *Transaction) listGroupSubdir(group, subdir string) ([]groupDirEntry, error) {
	prefix := strings.Trim(subdir, "/")
	if prefix != "" {
		prefix += "/"
	}
	paths, err := tx.sqliteRead.ListGroupDocuments(group, prefix)
	return listChildrenOrNotExist(paths, err, prefix)
}

func immediateChildren(paths []string, prefix string) []groupDirEntry {
	byName := map[string]bool{}
	for _, p := range paths {
		rest := strings.TrimPrefix(p, prefix)
		name, _, hasSlash := strings.Cut(rest, "/")
		if name == "" {
			continue
		}
		if hasSlash {
			byName[name] = true
		} else if _, exists := byName[name]; !exists {
			byName[name] = false
		}
	}
	names := slices.Sorted(maps.Keys(byName))
	out := make([]groupDirEntry, len(names))
	for i, name := range names {
		out[i] = groupDirEntry{Name: name, IsDir: byName[name]}
	}
	return out
}

func (tx *Transaction) scanBoard() (Board, error) { return tx.sqliteRead.BoardView() }
func (tx *Transaction) readScannedCardText(b Board, id string, _ Entry) (string, error) {
	return b.Document(id)
}

func (tx *Transaction) readVersionRecord(id string) (versionRecord, error) {
	row, found, err := tx.sqliteRead.GetTaskRow(id)
	if err != nil || !found {
		return versionRecord{}, err
	}
	return versionRecord{Revision: row.Revision, OperationID: row.OperationID, ContractFrozen: row.ContractFrozen}, nil
}

func (tx *Transaction) readPruneReceiptTx(id string) (pruneReceipt, error) {
	var r pruneReceipt
	data, ok, err := tx.sqliteRead.ReadGroupDocument(pruneControlGroup, pruneReceiptName(id))
	if err != nil || !ok {
		return r, err
	}
	if err = json.Unmarshal(data, &r); err != nil || r.Schema != 1 || r.TaskID != id {
		return r, reviewError(id + ": invalid prune receipt")
	}
	return r, nil
}

func (tx *Transaction) compactionLookupTx(run ReviewRun) (func(location, name string) bool, error) {
	r, exists, err := tx.sqliteRead.readCompactionReceiptTx(run.RunID, run.TaskIDs)
	if err != nil {
		return nil, err
	}
	return func(location, name string) bool { return exists && r.covers(location, name) }, nil
}

func (tx *Transaction) requireNotCompactedTx(run ReviewRun) error {
	_, compacted, err := tx.sqliteRead.readCompactionReceiptTx(run.RunID, run.TaskIDs)
	if err != nil {
		return err
	}
	if compacted {
		return compactedRunError(run.RunID)
	}
	return nil
}

func (tx *Transaction) hasGroupFile(group, name string) (bool, error) {
	if validStoreGroupID(group) != nil {
		return false, nil
	}
	_, exists, err := tx.sqliteRead.ReadGroupDocument(group, name)
	return exists, err
}

func (tx *Transaction) readRawCardDocument(s Snapshot) (string, error) {
	data, exists, err := tx.sqliteRead.ReadDocument(s.Entry.TaskID, "spec.md")
	if err != nil {
		return "", err
	}
	if !exists {
		return "", kanbanError("board.task_does_not_exist", s.Entry.TaskID)
	}
	return string(data), nil
}

func (tx *Transaction) validateTargetTx(entry Entry, targetState, text string) error {
	if targetState != "done" || !UsesReport(entry.Kind, text) {
		return validateTarget(entry, targetState, text)
	}
	if !storedTerminalResult(targetState, text) {
		return kanbanError("board.before_moving_to_done_set_completed")
	}
	data, found, err := tx.sqliteRead.ReadDocument(entry.TaskID, "report.md")
	if err != nil {
		return kanbanError("board.cannot_read_large_task_report_md", err.Error())
	}
	if !found || strings.TrimSpace(string(data)) == "" {
		return kanbanError("board.complete_report_md_before_moving_a_large_task_to")
	}
	if !utf8.Valid(data) {
		return kanbanError("board.large_task_report_md_is_not_valid_utf_8", "report.md")
	}
	return nil
}
