package board

import (
	"maps"
	"path/filepath"
	"slices"
	"strings"
)

type TransactionExtension struct {
	Groups []string
	Tasks  []string
	Before func(*Transaction) error
	After  func(*Transaction) error

	Published func(TransactionChanges, error)

	Checkpoint func(stage string) error
}

type TransactionChanges struct {
	Tasks []string
	Files []string
}

func (tx *Transaction) notifyPublication(extensions []TransactionExtension, err error) {
	var changes TransactionChanges
	for _, extension := range extensions {
		if extension.Published == nil {
			continue
		}
		if changes.Files == nil {
			changes.Tasks = tx.ChangedTaskIDs()
			changes.Files = make([]string, 0, len(tx.record.Files))
			for _, file := range tx.record.Files {
				changes.Files = append(changes.Files, file.Path)
			}
		}
		extension.Published(changes, err)
	}
}

func (tx *Transaction) StagedSnapshot(id string) (Snapshot, error) {
	if tx.sqliteRead != nil {
		s, err := tx.Snapshot(id)
		if err != nil {
			return Snapshot{}, err
		}
		if data, ok := tx.sqliteStagedDocs[sqliteDocKey{taskID: s.Entry.TaskID, path: "spec.md"}]; ok {
			s.Text = string(data)
		}
		if nextState, ok := tx.sqliteStagedMoves[s.Entry.TaskID]; ok {
			s.Entry.State = nextState
			s.Entry.Path = nextState + "/" + s.Entry.TaskID
			s.Entry.Document = s.Entry.Path + "/spec.md"
		}
		if rev, ok := tx.record.Revisions[s.Entry.TaskID]; ok {
			s.Revision, s.OperationID = rev, tx.record.ID
		}
		return s, nil
	}
	s, err := tx.Snapshot(id)
	if err != nil {
		for _, entry := range tx.record.Entries {
			if entry.From != "" {
				continue
			}
			taskID := strings.TrimSuffix(filepath.Base(entry.To), ".md")
			if taskID != id {
				continue
			}
			target := filepath.Join(tx.root, entry.To)
			doc := target
			if entry.Kind == "large" {
				doc = filepath.Join(target, "spec.md")
			}
			s = Snapshot{
				Entry: Entry{
					TaskID:   taskID,
					State:    filepath.Dir(entry.To),
					Path:     target,
					Document: doc,
					Kind:     entry.Kind,
				},
				Text: entry.Text,
			}
			err = nil
			break
		}
		if err != nil {
			return Snapshot{}, err
		}
	}
	for _, file := range tx.record.Files {
		if filepath.Join(tx.root, file.Path) == s.Entry.Document {
			s.Text = file.After
		}
	}
	for _, entry := range tx.record.Entries {
		if filepath.Join(tx.root, entry.From) == s.Entry.Path {
			s.Entry.Path = filepath.Join(tx.root, entry.To)
			s.Entry.State = filepath.Dir(entry.To)
			s.Entry.Document = s.Entry.Path
			if s.Entry.IsDirectory() {
				s.Entry.Document = filepath.Join(s.Entry.Path, "spec.md")
			}
		}
	}
	if revision, ok := tx.record.Revisions[id]; ok {
		s.Revision, s.OperationID = revision, tx.record.ID
	}
	return s, nil
}

func (tx *Transaction) ChangedTaskIDs() []string {
	return slices.Sorted(maps.Keys(tx.record.Revisions))
}

func (tx *Transaction) SetOperationResult(value any) { tx.result = value }

func (tx *Transaction) OperationResult() any { return tx.result }

func combineExtensions(extensions []TransactionExtension) TransactionExtension {
	combined := TransactionExtension{Checkpoint: publicationCheckpoint(extensions)}
	for _, extension := range extensions {
		combined.Groups = append(combined.Groups, extension.Groups...)
		combined.Tasks = append(combined.Tasks, extension.Tasks...)
	}
	combined.Before = func(tx *Transaction) error {
		for _, extension := range extensions {
			if extension.Before != nil {
				if err := extension.Before(tx); err != nil {
					return err
				}
			}
		}
		return nil
	}
	combined.After = func(tx *Transaction) error {
		for _, extension := range extensions {
			if extension.After != nil {
				if err := extension.After(tx); err != nil {
					return err
				}
			}
		}
		return nil
	}
	combined.Published = func(changes TransactionChanges, err error) {
		for _, extension := range extensions {
			if extension.Published != nil {
				extension.Published(changes, err)
			}
		}
	}
	return combined
}

func publicationCheckpoint(extensions []TransactionExtension) func(string) error {
	if !slices.ContainsFunc(extensions, func(ext TransactionExtension) bool { return ext.Checkpoint != nil }) {
		return nil
	}
	return func(stage string) error {
		for _, ext := range extensions {
			if ext.Checkpoint != nil {
				if err := ext.Checkpoint(stage); err != nil {
					return err
				}
			}
		}
		return nil
	}
}

func extendTransaction(scope LockScope, fn func(*Transaction) error, extensions []TransactionExtension) (LockScope, func(*Transaction) error) {
	for _, extension := range extensions {
		scope.Groups = append(scope.Groups, extension.Groups...)
		scope.Tasks = append(scope.Tasks, extension.Tasks...)
	}
	return scope, func(tx *Transaction) error {
		for _, extension := range extensions {
			if extension.Before != nil {
				if err := extension.Before(tx); err != nil {
					return err
				}
			}
		}
		if err := fn(tx); err != nil {
			return err
		}
		for _, extension := range extensions {
			if extension.After != nil {
				if err := extension.After(tx); err != nil {
					return err
				}
			}
		}
		return nil
	}
}

func (tx *Transaction) StagedGroup(group, name string) ([]byte, bool, error) {
	if tx.sqliteRead != nil {
		for k, data := range tx.sqliteStagedGroups {
			if k.groupID == group && strings.EqualFold(k.path, name) {
				return append([]byte(nil), data...), true, nil
			}
		}
		return tx.ReadGroup(group, name)
	}
	path, err := tx.groupPath(group, name)
	if err != nil {
		return nil, false, err
	}
	rel, err := filepath.Rel(tx.root, path)
	if err != nil {
		return nil, false, err
	}
	for _, file := range tx.record.Files {
		if strings.EqualFold(file.Path, rel) {
			return []byte(file.After), true, nil
		}
	}
	return tx.ReadGroup(group, name)
}
