package board

import (
	"context"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/dualface/kander/v2/internal/fs"
)

type txRunner func(ctx context.Context, scope LockScope, fn func(*Transaction) error, extensions ...TransactionExtension) error

func fileTxRunner(root string) txRunner {
	return func(ctx context.Context, scope LockScope, fn func(*Transaction) error, extensions ...TransactionExtension) error {
		return withTransaction(ctx, root, scope, fn, extensions...)
	}
}

func (tx *Tx) txRunner() txRunner {
	return func(ctx context.Context, scope LockScope, fn func(*Transaction) error, extensions ...TransactionExtension) error {
		scope, fn = extendTransaction(scope, fn, extensions)
		if scope.ReadOnly {
			return tx.ReadTx.runBoardReadTxWithScope(scope, fn)
		}
		return tx.runBoardTxWithScope(scope, fn)
	}
}

func (r *ReadTx) txRunner() txRunner {
	return func(ctx context.Context, scope LockScope, fn func(*Transaction) error, extensions ...TransactionExtension) error {
		if !scope.ReadOnly {
			return kanbanError("board.transaction_invalid", "read-only")
		}
		scope, fn = extendTransaction(scope, fn, extensions)
		return r.runBoardReadTxWithScope(scope, fn)
	}
}

type sqliteDocKey struct {
	taskID string
	path   string
}

type sqliteGroupKey struct {
	groupID string
	path    string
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
	return tx.runBoardTxWithScope(LockScope{ExclusiveBoard: true}, fn)
}

func (tx *Tx) runBoardTxWithScope(scope LockScope, fn func(*Transaction) error) error {
	scope.ExclusiveBoard = true
	btx := &Transaction{
		sqliteTx:   tx,
		sqliteRead: &tx.ReadTx,
		scope:      scope,
		record: OperationRecord{
			Schema:    1,
			ID:        tx.opID,
			Phase:     "prepared",
			Revisions: map[string]uint64{},
		},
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
	return r.runBoardReadTxWithScope(LockScope{ExclusiveBoard: true, ReadOnly: true}, fn)
}

func (r *ReadTx) runBoardReadTxWithScope(scope LockScope, fn func(*Transaction) error) error {
	scope.ExclusiveBoard = true
	scope.ReadOnly = true
	btx := &Transaction{
		sqliteRead: r,
		scope:      scope,
		record: OperationRecord{
			Schema:    1,
			Revisions: map[string]uint64{},
		},
	}
	return fn(btx)
}

func (tx *Transaction) flushSQLite() error {
	if tx.sqliteTx == nil {
		return nil
	}
	if len(tx.sqliteStagedDocs) == 0 && len(tx.sqliteStagedGroups) == 0 && len(tx.sqliteStagedMoves) == 0 && len(tx.record.Revisions) == 0 {
		return nil
	}
	if tx.scope.ReadOnly {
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
		state := row.Summary.State
		if nextState, moved := tx.sqliteStagedMoves[id]; moved {
			state = nextState
		}
		rev := row.Revision
		if nextRev, ok := tx.record.Revisions[id]; ok {
			rev = nextRev
		}
		frozen := row.ContractFrozen || state != "backlog"
		specBytes, hasSpecWrite := tx.sqliteStagedDocs[sqliteDocKey{taskID: id, path: "spec.md"}]
		if hasSpecWrite || state != row.Summary.State || rev != row.Revision {
			var specText string
			if hasSpecWrite {
				specText = string(specBytes)
			} else {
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
			if k.taskID != id || k.path == "spec.md" {
				continue
			}
			if err := tx.sqliteTx.PutDocumentNoBump(id, k.path, data); err != nil {
				return err
			}
		}
	}

	groupKeys := make([]sqliteGroupKey, 0, len(tx.sqliteStagedGroups))
	for k := range tx.sqliteStagedGroups {
		groupKeys = append(groupKeys, k)
	}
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
	if !tx.scope.ReadOnly || tx.scope.validateMutable {
		if err := ValidateMutable(s.Entry, s.Text); err != nil {
			return Snapshot{}, err
		}
	}
	if s.Entry.Version != nil {
		s.Entry.Version.warnings = tx.scope.warnings
	}
	if tx.reviewReads != nil {
		tx.reviewReads.snapshots[id] = s
	}
	return s, nil
}

func (tx *Transaction) listTaskSubdir(s Snapshot, subdir string) ([]groupDirEntry, error) {
	if tx.sqliteRead != nil {
		prefix := strings.TrimSuffix(subdir, "/") + "/"
		paths, err := tx.sqliteRead.ListDocumentsWithPrefix(s.Entry.TaskID, prefix)
		if err != nil {
			return nil, err
		}
		if len(paths) == 0 {
			return nil, os.ErrNotExist
		}
		return immediateChildren(paths, prefix), nil
	}
	entries, err := fs.ListDirectory(tx.root, filepath.Join(s.Entry.Path, subdir))
	if err != nil {
		return nil, err
	}
	out := make([]groupDirEntry, len(entries))
	for i, e := range entries {
		out[i] = groupDirEntry{Name: e.Name, IsDir: e.Kind == fs.KindDirectory}
	}
	return out, nil
}

func (tx *Transaction) listGroupSubdir(group, subdir string) ([]groupDirEntry, error) {
	if tx.sqliteRead != nil {
		prefix := strings.Trim(subdir, "/")
		if prefix != "" {
			prefix += "/"
		}
		paths, err := tx.sqliteRead.ListGroupDocuments(group, prefix)
		if err != nil {
			return nil, err
		}
		if len(paths) == 0 {
			return nil, os.ErrNotExist
		}
		return immediateChildren(paths, prefix), nil
	}
	dir := control(tx.root, "groups", group)
	if subdir != "" {
		dir = filepath.Join(dir, filepath.FromSlash(subdir))
	}
	entries, err := fs.ListDirectory(tx.root, dir)
	if err != nil {
		return nil, err
	}
	out := make([]groupDirEntry, len(entries))
	for i, e := range entries {
		out[i] = groupDirEntry{Name: e.Name, IsDir: e.Kind == fs.KindDirectory}
	}
	return out, nil
}

func immediateChildren(paths []string, prefix string) []groupDirEntry {
	byName := map[string]bool{}
	for _, p := range paths {
		rest := strings.TrimPrefix(p, prefix)
		if rest == "" {
			continue
		}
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

func (tx *Transaction) scanBoard() (Board, error) {
	if tx.sqliteRead != nil {
		return tx.sqliteRead.BoardView()
	}
	return scan(tx.root)
}

func (tx *Transaction) readScannedCardText(b Board, id string, entry Entry) (string, error) {
	if tx.sqliteRead != nil {
		return b.Document(id)
	}
	return readCardText(entry)
}

func (tx *Transaction) readVersionRecord(id string) (versionRecord, error) {
	if tx.sqliteRead != nil {
		row, found, err := tx.sqliteRead.GetTaskRow(id)
		if err != nil || !found {
			return versionRecord{}, err
		}
		return versionRecord{
			Revision:       row.Revision,
			OperationID:    row.OperationID,
			ContractFrozen: row.ContractFrozen,
		}, nil
	}
	return readVersion(tx.root, id)
}

func (tx *Transaction) readPruneReceiptTx(id string) (pruneReceipt, error) {
	if tx.sqliteRead != nil {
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
	return readPruneReceipt(tx.root, id)
}

func (tx *Transaction) compactionLookupTx(run ReviewRun) (func(location, name string) bool, error) {
	if tx.sqliteRead != nil {
		r, exists, err := tx.sqliteRead.readCompactionReceiptTx(run.RunID, run.TaskIDs)
		if err != nil {
			return nil, err
		}
		return func(location, name string) bool { return exists && r.covers(location, name) }, nil
	}
	return compactionLookup(tx.root, run)
}

func (tx *Transaction) requireNotCompactedTx(run ReviewRun) error {
	if tx.sqliteRead != nil {
		_, compacted, err := tx.sqliteRead.readCompactionReceiptTx(run.RunID, run.TaskIDs)
		if err != nil {
			return err
		}
		if compacted {
			return compactedRunError(run.RunID)
		}
		return nil
	}
	return requireNotCompacted(tx.root, run)
}

func (tx *Transaction) hasGroupFile(group, name string) (bool, error) {
	if tx.sqliteRead != nil {
		if validStoreGroupID(group) != nil {
			return false, nil
		}
		_, exists, err := tx.sqliteRead.ReadGroupDocument(group, name)
		return exists, err
	}
	return fs.RegularFileExists(tx.root, control(tx.root, "groups", group, filepath.FromSlash(name)))
}

func (tx *Transaction) taskExistsTx(id string) (bool, error) {
	if tx.sqliteRead != nil {
		return tx.sqliteRead.TaskExists(id)
	}
	b, _ := scanTargetsOnce(tx.root, []string{id})
	_, ok := b.Entries[id]
	return ok, nil
}

func (tx *Transaction) readRawCardDocument(s Snapshot) (string, error) {
	if tx.sqliteRead != nil {
		data, exists, err := tx.sqliteRead.ReadDocument(s.Entry.TaskID, "spec.md")
		if err != nil {
			return "", err
		}
		if !exists {
			return "", kanbanError("board.task_does_not_exist", s.Entry.TaskID)
		}
		return string(data), nil
	}
	return readDocument(s.Entry)
}

func (tx *Transaction) validateTargetTx(entry Entry, targetState, text string) error {
	if tx.sqliteRead == nil || targetState != "done" || !UsesReport(entry.Kind, text) {
		return validateTarget(entry, targetState, text)
	}
	if !storedTerminalResult(targetState, text) {
		return kanbanError("board.before_moving_to_done_set_completed")
	}
	data, found, err := tx.sqliteRead.ReadDocument(entry.TaskID, "report.md")
	if err != nil {
		return kanbanError("board.cannot_read_large_task_report_md", err.Error())
	}
	if !found {
		return kanbanError("board.complete_report_md_before_moving_a_large_task_to")
	}
	if !utf8.Valid(data) {
		return kanbanError("board.large_task_report_md_is_not_valid_utf_8", "report.md")
	}
	if strings.TrimSpace(string(data)) == "" {
		return kanbanError("board.complete_report_md_before_moving_a_large_task_to")
	}
	return nil
}
