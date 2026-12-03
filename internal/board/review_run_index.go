package board

import (
	"slices"
	"strings"

	"github.com/dualface/kander/v2/internal/fs"
)

type reviewRunEntry struct {
	name                  string
	valid, loaded, exists bool
	err                   error
	data                  []byte
	run                   ReviewRun
}

type reviewRunIndex struct {
	built   bool
	err     error
	entries []reviewRunEntry
}

// reviewRuns keeps the directory order and defers each read until a caller
// reaches it. Only transactions that hold the review control lock can reuse
// results. That lock and the board lock fence the writers listed in
// docs/review-evidence.md. A transaction's own staged writes are not visible
// to ReadGroup until the callback finishes.
func (tx *Transaction) reviewRuns() *reviewRunIndex {
	var index *reviewRunIndex
	if slices.Contains(tx.scope.Groups, reviewControlGroup) {
		index = tx.sharedReviewRuns()
	} else {
		index = &reviewRunIndex{}
	}
	if !index.built {
		index.built = true
		var entries []fs.DirEntry
		entries, index.err = fs.ListDirectory(tx.root, control(tx.root, "groups", reviewControlGroup, "runs"))
		if index.err == nil {
			index.entries = make([]reviewRunEntry, len(entries))
			for i, entry := range entries {
				index.entries[i].name = entry.Name
				index.entries[i].valid = ValidReviewID(entry.Name) && entry.Kind == fs.KindDirectory
			}
		}
	}
	return index
}

func (tx *Transaction) sharedReviewRuns() *reviewRunIndex {
	if tx.runs == nil {
		tx.runs = &reviewRunIndex{}
	}
	return tx.runs
}

func (entry *reviewRunEntry) load(tx *Transaction) {
	if entry.loaded {
		return
	}
	entry.loaded = true
	entry.data, entry.exists, entry.err = readListedReviewRun(tx, entry.name, &entry.run)
}

// reviewRunReadHook is set only by tests, which distinguish directory scans
// from reads of an individual run named by other evidence.
var reviewRunReadHook func(name string, scan bool)

func readListedReviewRun(tx *Transaction, id string, run *ReviewRun) ([]byte, bool, error) {
	return readReviewJSONBytes(tx, reviewRunName(id), run, true)
}

func readReviewJSONBytes(tx *Transaction, name string, value any, scan bool) ([]byte, bool, error) {
	if hook := reviewRunReadHook; hook != nil && strings.HasPrefix(name, "runs/") && strings.HasSuffix(name, "/run.json") && strings.Count(name, "/") == 2 {
		hook(name, scan)
	}
	data, exists, err := tx.ReadGroup(reviewControlGroup, name)
	if err != nil || !exists {
		return data, exists, err
	}
	return data, true, decodeReviewDocument(name, data, value)
}

func decodeReviewDocument(name string, data []byte, value any) error {
	if err := DecodeReviewJSON(data, value); err != nil {
		return reviewError(name + ": " + err.Error())
	}
	return nil
}
