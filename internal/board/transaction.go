package board

import (
	"crypto/rand"
	"encoding/hex"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/dualface/kander/v2/internal/statemachine/cardmanagement"
)

type versionRecord struct {
	Revision       uint64 `json:"revision"`
	OperationID    string `json:"operation_id"`
	ContractFrozen bool   `json:"contract_frozen"`
}

type Version struct {
	mu            sync.Mutex
	revision      uint64
	authorization ExecutionAuthorization
	fence         ExecutionFence
	advanced      bool
	pinned        bool
	record        string
}

type Snapshot struct {
	Entry       Entry  `json:"entry"`
	Revision    uint64 `json:"revision"`
	Text        string `json:"text"`
	OperationID string `json:"operation_id"`
	legacy      bool
}

type OperationRecord struct {
	Schema    int               `json:"schema"`
	ID        string            `json:"operation_id"`
	Phase     string            `json:"phase"`
	Revisions map[string]uint64 `json:"revisions"`
	Groups    []string          `json:"groups,omitempty"`
}

type Transaction struct {
	readOnly           bool
	validateMutable    bool
	now                time.Time
	record             OperationRecord
	sqliteTx           *Tx
	sqliteRead         *ReadTx
	sqliteStagedDocs   map[sqliteDocKey][]byte
	sqliteStagedGroups map[sqliteGroupKey][]byte
	sqliteStagedMoves  map[string]string
	runs               *reviewRunIndex
	reviewReads        *lockedReviewReads
}

func (tx *Transaction) OperationID() string { return tx.record.ID }
func (tx *Transaction) ChangedTaskIDs() []string {
	return slices.Sorted(maps.Keys(tx.record.Revisions))
}
func (tx *Transaction) nowTime() time.Time {
	if tx != nil && !tx.now.IsZero() {
		return tx.now.UTC()
	}
	return time.Now().UTC()
}

func (tx *Transaction) StagedGroup(group, name string) ([]byte, bool, error) {
	for k, data := range tx.sqliteStagedGroups {
		if k.groupID == group && strings.EqualFold(k.path, name) {
			return append([]byte(nil), data...), true, nil
		}
	}
	return tx.ReadGroup(group, name)
}

func (tx *Transaction) touch(id string) error {
	if tx.readOnly || tx.sqliteTx == nil {
		return kanbanError("board.transaction_invalid", id)
	}
	if _, ok := tx.record.Revisions[id]; !ok {
		row, found, err := tx.sqliteRead.GetTaskRow(id)
		if err != nil {
			return err
		}
		var v uint64
		if found {
			v = row.Revision
		}
		if v == ^uint64(0) {
			return kanbanError("board.transaction_invalid", "revision overflow")
		}
		tx.record.Revisions[id] = v + 1
	}
	return nil
}

func (tx *Transaction) Snapshot(id string) (Snapshot, error) {
	return tx.sqliteReadSnapshot(id)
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
	if err := validStoreDocumentPath(name); err != nil {
		return "", err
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
	s, err := tx.Snapshot(id)
	if err != nil {
		return err
	}
	if err = requireNotArchived(s); err != nil {
		return err
	}
	if name == "spec.md" {
		if _, err := taskSize(s.Entry, string(data)); err != nil {
			return err
		}
	}
	if _, err := documentPath(s.Entry, name); err != nil {
		return err
	}
	if tx.sqliteTx == nil || tx.readOnly {
		return kanbanError("board.transaction_invalid", "read-only")
	}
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
	if s.Entry.State != state {
		if _, dup := tx.sqliteStagedMoves[s.Entry.TaskID]; dup {
			return kanbanError("board.transaction_invalid", "duplicate move")
		}
		tx.sqliteStagedMoves[s.Entry.TaskID] = state
	}
	return nil
}

func (tx *Transaction) ReadGroup(group, name string) ([]byte, bool, error) {
	if err := validStoreDocumentPath(name); err != nil {
		return nil, false, err
	}
	return tx.sqliteRead.ReadGroupDocument(group, name)
}

func (tx *Transaction) PutGroup(group, name, text string) error {
	if !utf8.ValidString(text) {
		return kanbanError("board.task_document_is_not_valid_utf_8", name)
	}
	return tx.putGroupBytes(group, name, []byte(text))
}

func (tx *Transaction) putGroupBytes(group, name string, data []byte) error {
	if tx.readOnly || tx.sqliteTx == nil {
		return kanbanError("board.transaction_invalid", "read-only")
	}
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
	tx.sqliteStagedGroups[key] = append([]byte(nil), data...)
	return nil
}

func control(root string, parts ...string) string {
	return filepath.Join(append([]string{root, ".kander"}, parts...)...)
}

func operationID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

func containsID(values []string, target string) bool { return slices.Contains(values, target) }
