package board

import (
	"encoding/json"
	"path/filepath"
	"strings"
)

func (tx *Transaction) StagedDispatch(task, id string) (Dispatch, error) {
	value, err := readDispatch(tx, task, id)
	if err != nil {
		return value, err
	}
	if tx.sqliteRead != nil {
		path := dispatchPath(id, "state")
		for k, data := range tx.sqliteStagedDocs {
			if k.taskID == task && strings.EqualFold(k.path, path) {
				err = json.Unmarshal(data, &value)
				break
			}
		}
		return value, err
	}
	snapshot, err := tx.Snapshot(task)
	if err != nil {
		return value, err
	}
	path, err := documentPath(snapshot.Entry, dispatchPath(id, "state"))
	if err != nil {
		return value, err
	}
	relative, err := filepath.Rel(tx.root, path)
	if err != nil {
		return value, err
	}
	for _, file := range tx.record.Files {
		if strings.EqualFold(file.Path, relative) {
			err = json.Unmarshal([]byte(file.After), &value)
			break
		}
	}
	return value, err
}
