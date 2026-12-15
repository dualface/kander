package board

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/statemachine/cardmanagement"
)

type Version struct {
	warnings      *WarningLog
	mu            sync.Mutex
	revision      uint64
	authorization ExecutionAuthorization

	fence ExecutionFence

	advanced bool

	pinned bool
	record string
}

type Snapshot struct {
	Entry       Entry  `json:"entry"`
	Revision    uint64 `json:"revision"`
	Text        string `json:"text"`
	OperationID string `json:"operation_id"`

	legacy bool
}

type FileChange struct {
	Path   string  `json:"path"`
	Before *string `json:"before,omitempty"`
	After  string  `json:"after"`
}

type EntryChange struct {
	From string `json:"from,omitempty"`
	To   string `json:"to"`
	Kind string `json:"kind"`
	Text string `json:"text,omitempty"`
}

type OperationRecord struct {
	LinkRelocation bool              `json:"link_relocation,omitempty"`
	Purpose        string            `json:"purpose,omitempty"`
	Schema         int               `json:"schema"`
	ID             string            `json:"operation_id"`
	Phase          string            `json:"phase"`
	Revisions      map[string]uint64 `json:"revisions"`
	Groups         []string          `json:"groups,omitempty"`
	Directories    []string          `json:"directories,omitempty"`
	Files          []FileChange      `json:"files,omitempty"`
	Entries        []EntryChange     `json:"entries,omitempty"`
	Migrations     []FormMigration   `json:"migrations,omitempty"`
}

type Transaction struct {
	result             any
	root               string
	scope              LockScope
	record             OperationRecord
	sqliteTx           *Tx
	sqliteRead         *ReadTx
	sqliteStagedDocs   map[sqliteDocKey][]byte
	sqliteStagedGroups map[sqliteGroupKey][]byte
	sqliteStagedMoves  map[string]string

	runs        *reviewRunIndex
	reviewReads *lockedReviewReads
}

func (tx *Transaction) OperationID() string { return tx.record.ID }

func WithTransaction(root string, scope LockScope, fn func(*Transaction) error, extensions ...TransactionExtension) (err error) {
	return withTransaction(nil, root, scope, fn, extensions...)
}

func WithTransactionContext(ctx context.Context, root string, scope LockScope, fn func(*Transaction) error, extensions ...TransactionExtension) error {
	return withTransaction(ctx, root, scope, fn, extensions...)
}

func withTransaction(ctx context.Context, root string, scope LockScope, fn func(*Transaction) error, extensions ...TransactionExtension) (err error) {
	return withTransactionCheckpoint(ctx, root, scope, nil, fn, extensions...)
}

func withTransactionCheckpoint(ctx context.Context, root string, scope LockScope, checkpoint func(string) error, fn func(*Transaction) error, extensions ...TransactionExtension) (err error) {
	scope, fn = extendTransaction(scope, fn, extensions)
	if err = ensureLayout(root); err != nil {
		return err
	}
	var locks lockSet
	if ctx == nil {
		locks, err = acquire(root, scope)
	} else {
		locks, err = acquireContext(ctx, root, scope)
	}
	if err != nil {
		return err
	}
	var publication *Transaction
	defer func() {
		err = errors.Join(err, locks.close())
		if publication != nil {
			publication.notifyPublication(extensions, err)
		}
	}()
	if err = pendingContext(ctx, root, append(append([]string(nil), scope.Tasks...), scope.Groups...), scope.warnings); err != nil {
		return err
	}
	id, err := operationID()
	if err != nil {
		return err
	}
	tx := &Transaction{root: root, scope: scope, record: OperationRecord{Schema: 1, ID: id, Phase: "prepared", Revisions: map[string]uint64{}, Groups: append([]string(nil), scope.Groups...)}}
	if err = fn(tx); err != nil {
		return err
	}
	if ctx != nil {
		if err = ctx.Err(); err != nil {
			return err
		}
	}
	if len(tx.record.Files) == 0 && len(tx.record.Entries) == 0 {
		return nil
	}
	if scope.ReadOnly {
		return kanbanError("board.transaction_invalid", "read-only")
	}

	for i := range tx.record.Entries {
		entry := &tx.record.Entries[i]
		if entry.From == "" {
			continue
		}
		document := entry.From
		if entry.Kind == "large" {
			document = filepath.Join(document, "spec.md")
		}
		for _, file := range tx.record.Files {
			if file.Path == document {
				entry.Text = file.After
			}
		}
	}
	if err = validateRecord(root, &tx.record); err != nil {
		return err
	}
	path := control(root, "operations", "pending", id+".json")
	publication = tx
	if err = writeOperation(root, path, tx.record, false); err != nil {
		return err
	}
	if checkpoint == nil {
		checkpoint = publicationCheckpoint(extensions)
	}
	if checkpoint != nil {
		return applyRecordWithCheckpoint(root, path, &tx.record, checkpoint, scope.warnings)
	}
	return applyRecord(root, path, &tx.record, scope.warnings)
}
func (tx *Transaction) owns(id string) bool {
	if tx.sqliteRead != nil {
		return true
	}
	for _, v := range tx.scope.Tasks {
		if v == id {
			return true
		}
	}
	return false
}
func (tx *Transaction) touch(id string) error {
	if !tx.owns(id) || tx.scope.ReadOnly {
		return kanbanError("board.transaction_invalid", id)
	}
	if _, ok := tx.record.Revisions[id]; !ok {
		var v uint64
		var err error
		if tx.sqliteRead != nil {
			var row TaskRow
			var found bool
			row, found, err = tx.sqliteRead.GetTaskRow(id)
			if err == nil && found {
				v = row.Revision
			}
		} else {
			v, err = revision(tx.root, id)
		}
		if err != nil {
			return err
		}
		if v == ^uint64(0) {
			return kanbanError("board.transaction_invalid", "revision overflow")
		}
		tx.record.Revisions[id] = v + 1
	}
	return nil
}

func (tx *Transaction) Snapshot(id string) (Snapshot, error) {
	if tx.sqliteRead != nil {
		return tx.sqliteReadSnapshot(id)
	}
	if !tx.owns(id) {
		return Snapshot{}, kanbanError("board.transaction_invalid", id)
	}
	if tx.reviewReads != nil {
		if cached, ok := tx.reviewReads.snapshots[id]; ok {
			return cached, nil
		}
	}
	b, _ := scanTargetsOnce(tx.root, []string{id})
	e, err := Locate(b, id)
	if err != nil {
		return Snapshot{}, err
	}
	v, err := revision(tx.root, id)
	if err != nil {
		return Snapshot{}, err
	}
	text, legacy, err := readCardTextLegacy(e)
	if err != nil {
		return Snapshot{}, err
	}
	e = attachSize(e, text)
	if !tx.scope.ReadOnly || tx.scope.validateMutable {
		if err := ValidateMutable(e, text); err != nil {
			return Snapshot{}, err
		}
	}
	e.Version = &Version{revision: v, authorization: authFrom(text), warnings: tx.scope.warnings}
	last, err := readVersion(tx.root, id)
	if err != nil {
		return Snapshot{}, err
	}
	snapshot := Snapshot{Entry: e, Revision: v, Text: text, OperationID: last.OperationID, legacy: legacy}
	if tx.reviewReads != nil {
		tx.reviewReads.snapshots[id] = snapshot
	}
	return snapshot, nil
}

func (tx *Transaction) Expect(id, state string, expected uint64) (Snapshot, error) {
	s, err := tx.Snapshot(id)
	if err != nil {
		return s, err
	}
	if s.Revision != expected || (state != "" && state != s.Entry.State) {
		return Snapshot{}, staleTaskError(id, expected, s.Revision, state, s.Entry.State)
	}
	return s, nil
}
func documentPath(e Entry, name string) (string, error) {
	if name == "" || strings.ContainsAny(name, "\\:\x00") || filepath.IsAbs(name) || filepath.ToSlash(filepath.Clean(name)) != name {
		return "", kanbanError("board.transaction_invalid", name)
	}
	for _, part := range strings.Split(name, "/") {
		if part == ".." || part == "." || part == "" || strings.HasPrefix(part, ".") || strings.TrimRight(part, " .") != part {
			return "", kanbanError("board.transaction_invalid", name)
		}
	}
	if strings.EqualFold(name, "spec.md") && name != "spec.md" {
		return "", kanbanError("board.transaction_invalid", name)
	}
	if !e.IsDirectory() {
		if name != "spec.md" {
			return "", kanbanError("board.transaction_directory_required")
		}
		return e.Document, nil
	}
	return filepath.Join(e.Path, filepath.FromSlash(name)), nil
}

func (tx *Transaction) Read(id, name string) (string, error) {
	if tx.sqliteRead != nil {
		s, err := tx.Snapshot(id)
		if err != nil {
			return "", err
		}
		if _, err := documentPath(s.Entry, name); err != nil {
			return "", err
		}
		b, found, err := tx.sqliteRead.ReadDocument(s.Entry.TaskID, name)
		if err != nil {
			return "", err
		}
		if !found {
			return "", os.ErrNotExist
		}
		return string(b), nil
	}
	s, err := tx.Snapshot(id)
	if err != nil {
		return "", err
	}
	p, err := documentPath(s.Entry, name)
	if err != nil {
		return "", err
	}
	b, err := fs.ReadRegularFile(tx.root, p)
	return string(b), err
}

func (tx *Transaction) Put(id, name, text string) error {
	if !utf8.ValidString(text) {
		return kanbanError("board.task_document_is_not_valid_utf_8", name)
	}
	return tx.putBytes(id, name, []byte(text))
}

func (tx *Transaction) PutBytes(id, name string, data []byte) error {
	if name == "spec.md" {
		return tx.Put(id, name, string(data))
	}
	return tx.putBytes(id, name, data)
}
func (tx *Transaction) putBytes(id, name string, data []byte) error {
	text := string(data)
	s, err := tx.Snapshot(id)
	if err != nil {
		return err
	}
	if err = requireNotArchived(s); err != nil {
		return err
	}
	if name == "spec.md" {
		if _, err := taskSize(s.Entry, text); err != nil {
			return err
		}
	}
	p, err := documentPath(s.Entry, name)
	if err != nil {
		return err
	}
	if tx.sqliteTx != nil {
		key := sqliteDocKey{taskID: s.Entry.TaskID, path: name}
		for existing := range tx.sqliteStagedDocs {
			if existing.taskID == key.taskID && strings.EqualFold(existing.path, key.path) {
				return kanbanError("board.transaction_invalid", "duplicate file")
			}
		}
		if err = tx.touch(s.Entry.TaskID); err != nil {
			return err
		}
		tx.sqliteStagedDocs[key] = append([]byte(nil), data...)
		return nil
	}
	if s.Entry.IsDirectory() {
		if err = tx.stageParents(s.Entry.Path, filepath.Dir(p)); err != nil {
			return err
		}
	}
	b, exists, err := fs.ReadRegularFileIfExists(tx.root, p)
	if err != nil {
		return err
	}
	if !exists && name == "spec.md" {
		return kanbanError("board.transaction_conflict", id)
	}
	rel, err := filepath.Rel(tx.root, p)
	if err != nil {
		return err
	}
	for _, f := range tx.record.Files {
		if strings.EqualFold(f.Path, rel) {
			return kanbanError("board.transaction_invalid", "duplicate file")
		}
	}
	var before *string
	if exists && name == "spec.md" && !utf8.Valid(b) {
		return kanbanError("board.task_document_is_not_valid_utf_8", p)
	}
	if exists {
		v := string(b)
		before = &v
	}
	if err = tx.touch(id); err != nil {
		return err
	}
	tx.record.Files = append(tx.record.Files, FileChange{rel, before, text})
	return nil
}

func requireNotArchived(s Snapshot) error {
	if ks, ok := projectCardManagement(s); ok {
		if cardmanagement.IsArchived(ks, cardManagementParams(ks)) {
			return kanbanError("board.archived_final", s.Entry.TaskID)
		}
		return nil
	}
	if s.Entry.State == "archived" {
		return kanbanError("board.archived_final", s.Entry.TaskID)
	}
	return nil
}

func (tx *Transaction) Relocate(id, state string) error {
	if !tx.scope.ExclusiveBoard {
		return kanbanError("board.transaction_invalid", "exclusive board lock required")
	}
	if _, ok := stateSet[state]; !ok {
		return kanbanError("board.unknown_state", state)
	}
	s, err := tx.Snapshot(id)
	if err != nil {
		return err
	}
	if err = requireNotArchived(s); err != nil {
		return err
	}
	if err = tx.touch(id); err != nil {
		return err
	}
	if tx.sqliteTx != nil {
		if s.Entry.State != state {
			if _, dup := tx.sqliteStagedMoves[s.Entry.TaskID]; dup {
				return kanbanError("board.transaction_invalid", "duplicate move")
			}
			tx.sqliteStagedMoves[s.Entry.TaskID] = state
		}
		return nil
	}
	from, _ := filepath.Rel(tx.root, s.Entry.Path)
	to := filepath.Join(state, filepath.Base(s.Entry.Path))
	if from != to {
		for _, entry := range tx.record.Entries {
			if entry.From == from {
				return kanbanError("board.transaction_invalid", "duplicate move")
			}
		}

		text, err := readDocument(s.Entry)
		if err != nil {
			return err
		}
		for _, file := range tx.record.Files {
			if filepath.Join(tx.root, file.Path) == s.Entry.Document {
				text = file.After
			}
		}
		tx.record.Entries = append(tx.record.Entries, EntryChange{From: from, To: to, Kind: s.Entry.storageKind(), Text: text})
	}
	return nil
}

func ReadSnapshot(root, id string) (Snapshot, error) {
	return ReadSnapshotWithWarnings(root, id, nil)
}

func ReadSnapshotWithWarnings(root, id string, warnings *WarningLog) (s Snapshot, err error) {
	id, err = NormalizeTaskID(id)
	if err != nil {
		return s, err
	}
	err = WithTransaction(root, LockScope{Tasks: []string{id}, ReadOnly: true, warnings: warnings}, func(tx *Transaction) error {
		var e error
		if s, e = tx.Snapshot(id); e != nil {
			return e
		}
		return tx.pinExecution(s)
	})
	return s, err
}

func containsID(ids []string, id string) bool {
	for _, v := range ids {
		if v == id {
			return true
		}
	}
	return false
}
func (tx *Transaction) stageParents(boundary, parent string) error {
	relative, err := filepath.Rel(boundary, parent)
	if err != nil {
		return err
	}
	if relative == "." {
		return nil
	}
	current := boundary
	for _, part := range strings.Split(relative, string(os.PathSeparator)) {
		if part == ".." {
			return kanbanError("board.transaction_invalid", parent)
		}
		current = filepath.Join(current, part)
		exists, err := fs.DirectoryExists(tx.root, current)
		if err != nil {
			return err
		}
		if !exists {
			rel, _ := filepath.Rel(tx.root, current)
			if !containsID(tx.record.Directories, rel) {
				tx.record.Directories = append(tx.record.Directories, rel)
			}
		}
	}
	return nil
}

func (tx *Transaction) ReadGroup(group, name string) ([]byte, bool, error) {
	if tx.sqliteRead != nil {
		if err := validStoreDocumentPath(name); err != nil {
			return nil, false, err
		}
		return tx.sqliteRead.ReadGroupDocument(group, name)
	}
	p, err := tx.groupPath(group, name)
	if err != nil {
		return nil, false, err
	}
	return fs.ReadRegularFileIfExists(tx.root, p)
}
func (tx *Transaction) groupPath(group, name string) (string, error) {
	if tx.sqliteRead == nil && !containsID(tx.scope.Groups, group) {
		return "", kanbanError("board.transaction_invalid", group)
	}
	entry := Entry{Path: control(tx.root, "groups", group), Kind: "large"}
	return documentPath(entry, name)
}

func (tx *Transaction) PutGroup(group, name, text string) error {
	if !utf8.ValidString(text) {
		return kanbanError("board.task_document_is_not_valid_utf_8", name)
	}
	return tx.putGroupBytes(group, name, []byte(text))
}
func (tx *Transaction) putGroupBytes(group, name string, data []byte) error {
	text := string(data)
	if tx.scope.ReadOnly {
		return kanbanError("board.transaction_invalid", "read-only")
	}
	if tx.sqliteTx != nil {
		if err := validStoreGroupID(group); err != nil {
			return err
		}
		if err := validStoreDocumentPath(name); err != nil {
			return err
		}
		key := sqliteGroupKey{groupID: group, path: name}
		for existing := range tx.sqliteStagedGroups {
			if existing.groupID == key.groupID && strings.EqualFold(existing.path, key.path) {
				return kanbanError("board.transaction_invalid", "duplicate file")
			}
		}
		copied := make([]byte, len(data))
		copy(copied, data)
		tx.sqliteStagedGroups[key] = copied
		return nil
	}
	p, err := tx.groupPath(group, name)
	if err != nil {
		return err
	}
	if err = tx.stageParents(control(tx.root, "groups"), filepath.Dir(p)); err != nil {
		return err
	}
	b, exists, err := fs.ReadRegularFileIfExists(tx.root, p)
	if err != nil {
		return err
	}
	rel, _ := filepath.Rel(tx.root, p)
	for _, file := range tx.record.Files {
		if strings.EqualFold(file.Path, rel) {
			return kanbanError("board.transaction_invalid", "duplicate file")
		}
	}
	var before *string
	if exists {
		v := string(b)
		before = &v
	}
	tx.record.Files = append(tx.record.Files, FileChange{Path: rel, Before: before, After: text})
	return nil
}
