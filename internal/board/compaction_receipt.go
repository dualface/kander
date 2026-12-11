package board

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/statemachine/compactionguards"
)

// compactedNames are the per-file originals compaction removes from
// originals/ and from every member card's reviews/<run>/ copy. Every other
// file, report.md and the JSON records included, is kept.
var compactedNames = []string{"evidence.txt", "error.log", "prompt.txt", "output.raw", "stdout.log", "review-context.md", "task-context.md", "review-contract.md"}

// Compaction receipt locations. inputs/ and staging/ go as whole trees and
// are recorded with the name compactedTree.
const (
	compactedInputs    = "inputs"
	compactedStaging   = "staging"
	compactedOriginals = "originals"
	compactedCardPre   = "card:"
	compactedTree      = "*"
)

// compactionReceipt records which files compaction removed from one settled
// run. It never copies a hash: run.json and the card manifests stay the
// reference, and a listed file that still exists is verified against them.
type compactionReceipt struct {
	Schema        int             `json:"schema"`
	RunID         string          `json:"run_id"`
	TaskIDs       []string        `json:"task_ids"`
	Files         []compactedFile `json:"files"`
	CompactedAt   string          `json:"compacted_at"`
	KanderVersion string          `json:"kander_version"`
}

type compactedFile struct {
	Location string `json:"location"`
	Name     string `json:"name"`
	Bytes    int64  `json:"bytes"`
}

func compactionReceiptName(runID string) string { return "compactions/" + runID + ".json" }

func compactionReceiptPath(root, runID string) string {
	return control(root, "groups", pruneControlGroup, compactionReceiptName(runID))
}

// compactionBackupPath holds the copy archive pruning writes before it removes
// a receipt. Until the round knows which runs it deletes, the copy stands for
// the receipt, so an interrupted round never leaves a kept run without one.
func compactionBackupPath(root, runID string) string {
	return control(root, "groups", pruneControlGroup, "compaction-backups", runID+".json")
}

// readReceiptFile reads an optional receipt through a no-follow, non-blocking
// handle whose type is checked before any read, so a FIFO or another special
// file in its place fails instead of hanging the board.
func readReceiptFile(root, path string) ([]byte, bool, error) {
	f, err := fs.OpenRegularFileIfExists(root, path)
	if err != nil || f == nil {
		return nil, false, err
	}
	data, err := io.ReadAll(f)
	if err = errors.Join(err, f.Close()); err != nil {
		return nil, true, err
	}
	return data, true, nil
}

// covers reports whether the receipt lists name at location. A tree entry
// covers every file below its location.
func (r compactionReceipt) covers(location, name string) bool {
	return slices.ContainsFunc(r.Files, func(f compactedFile) bool {
		return f.Location == location && (f.Name == name || f.Name == compactedTree)
	})
}

func invalidCompactionReceipt(runID string) error {
	return reviewError(runID + ": invalid compaction receipt")
}

// validCompactedFile accepts only the locations and names compaction writes.
func validCompactedFile(f compactedFile) bool {
	if f.Bytes < 0 {
		return false
	}
	switch f.Location {
	case compactedInputs, compactedStaging:
		return f.Name == compactedTree
	case compactedOriginals:
		return slices.Contains(compactedNames, f.Name)
	}
	task, ok := strings.CutPrefix(f.Location, compactedCardPre)
	return ok && taskIDRe.MatchString(task) && slices.Contains(compactedNames, f.Name)
}

// readCompactionReceipt reads the receipt of runID. A missing receipt is not
// an error; a receipt that names another run, lists an unknown location or
// name, or does not parse is invalid.
func readCompactionReceipt(root, runID string) (r compactionReceipt, exists bool, err error) {
	if !ValidReviewID(runID) {
		return r, false, reviewError("run_id")
	}
	primaryData, primaryExists, primaryErr := readReceiptFile(root, compactionReceiptPath(root, runID))
	var data []byte
	if primaryErr != nil || primaryExists {
		dec := compactionReadFallbackDecision(primaryErr != nil, primaryExists, false)
		switch dec.Fallback {
		case compactionguards.FallbackActionErrorNoFallback:
			return r, false, primaryErr
		case compactionguards.FallbackActionUsePrimary:
			data = primaryData
		default:
			return r, false, primaryErr
		}
	} else {
		// An archive cleanup that removed the receipt and stopped before it
		// deleted the run leaves the copy it wrote first.
		backupData, backupExists, backupErr := readReceiptFile(root, compactionBackupPath(root, runID))
		if backupErr != nil {
			return r, false, backupErr
		}
		dec := compactionReadFallbackDecision(false, false, backupExists)
		if !compactionguards.UsedBackup(dec, compactionGuardsParams) {
			return r, false, nil
		}
		data = backupData
	}
	unmarshalOk := json.Unmarshal(data, &r) == nil
	filesValid := unmarshalOk
	if filesValid {
		for _, f := range r.Files {
			if !validCompactedFile(f) {
				filesValid = false
				break
			}
		}
	}
	if !compactionValidateReceipt(unmarshalOk && r.Schema == 1, r.RunID == runID, slices.IsSorted(r.TaskIDs) && len(r.TaskIDs) > 0, true, filesValid) {
		return r, true, invalidCompactionReceipt(runID)
	}
	return r, true, nil
}

// runCompaction returns the receipt of a run whose members are taskIDs. A
// receipt bound to other members is invalid, so it can never relax the check
// of a run it was not written for.
func runCompaction(root, runID string, taskIDs []string) (compactionReceipt, bool, error) {
	r, exists, err := readCompactionReceipt(root, runID)
	if err != nil || !exists {
		return r, exists, err
	}
	ids := slices.Clone(taskIDs)
	slices.Sort(ids)
	if !compactionValidateReceipt(r.Schema == 1, r.RunID == runID, slices.IsSorted(r.TaskIDs) && len(r.TaskIDs) > 0, slices.Equal(ids, r.TaskIDs), true) {
		return r, true, invalidCompactionReceipt(runID)
	}
	return r, true, nil
}

// compactedError names a file a compaction removed, so a reader never reports
// it as damaged evidence.
func compactedError(runID, name string) error {
	return kanbanError("board.review_compacted", runID, name)
}

// compactedRunError refuses to prepare or replay a compacted run again.
func compactedRunError(runID string) error {
	return kanbanError("board.review_run_compacted", runID)
}

// requireNotCompacted refuses a run that has a compaction receipt.
func requireNotCompacted(root string, run ReviewRun) error {
	_, compacted, err := runCompaction(root, run.RunID, run.TaskIDs)
	if err != nil {
		return err
	}
	if compacted {
		return compactedRunError(run.RunID)
	}
	return nil
}

// ReviewRunCompacted reports whether the run has a valid compaction receipt.
// An unknown run is not compacted.
func ReviewRunCompacted(root, id string) (compacted bool, err error) {
	if !ValidReviewID(id) {
		return false, reviewError("run_id")
	}
	err = WithTransaction(root, reviewScope(nil, true), func(tx *Transaction) error {
		var run ReviewRun
		exists, e := readReviewJSON(tx, reviewRunName(id), &run)
		if e != nil || !exists {
			return e
		}
		_, receipt, e := runCompaction(root, id, run.TaskIDs)
		compacted = receipt && e == nil
		return e
	})
	return
}

// CompactedReviewRuns maps each of ids to the sorted runs with a valid
// compaction receipt that bind it. Check prints them as information; an
// invalid receipt is reported by CheckReviewEvidence instead. Each run that
// binds one of ids reads its receipt by path, like every other reader, so a
// run whose receipt an interrupted archive pruning left only as its backup
// is found too, and neither receipt directory needs to be listable. When
// runs/ cannot be listed, the runs named in the receipt directories are still
// checked: the result holds what could be read, and the error says what
// could not.
func CompactedReviewRuns(root string, ids []string) (map[string][]string, error) {
	result := map[string][]string{}
	if len(ids) == 0 {
		return result, nil
	}
	var failures []error
	err := WithTransaction(root, reviewScope(nil, true), func(tx *Transaction) error {
		candidates, e := compactionCandidates(root)
		failures = e
		for _, runID := range candidates {
			var run ReviewRun
			_, exists, e := readListedReviewRun(tx, runID, &run)
			if e != nil || !exists || !slices.ContainsFunc(run.TaskIDs, func(id string) bool { return slices.Contains(ids, id) }) {
				continue
			}
			if _, valid, e := runCompaction(root, runID, run.TaskIDs); e != nil || !valid {
				continue
			}
			for _, id := range run.TaskIDs {
				if slices.Contains(ids, id) {
					result[id] = append(result[id], runID)
				}
			}
		}
		return nil
	})
	for id := range result {
		slices.Sort(result[id])
	}
	return result, errors.Join(append(failures, err)...)
}

// compactionCandidates names the runs that may have a compaction receipt: every
// run in runs/, or, when runs/ cannot be listed, every run that has a receipt
// or a backup. It returns the sorted names it found and the listing errors.
func compactionCandidates(root string) ([]string, []error) {
	names := map[string]bool{}
	entries, err := fs.ListDirectory(root, control(root, "groups", reviewControlGroup, "runs"))
	if err == nil || errors.Is(err, os.ErrNotExist) {
		for _, entry := range entries {
			if entry.Kind == fs.KindDirectory && ValidReviewID(entry.Name) {
				names[entry.Name] = true
			}
		}
		return sortedKeys(names), nil
	}
	failures := []error{err}
	for _, dir := range []string{"compactions", "compaction-backups"} {
		entries, e := fs.ListDirectory(root, control(root, "groups", pruneControlGroup, dir))
		if e != nil && !errors.Is(e, os.ErrNotExist) {
			failures = append(failures, e)
		}
		for _, entry := range entries {
			if runID, ok := strings.CutSuffix(entry.Name, ".json"); ok && entry.Kind == fs.KindFile && ValidReviewID(runID) {
				names[runID] = true
			}
		}
	}
	return sortedKeys(names), failures
}

// compactionLookup returns, for one run, whether a file it lists is compacted.
// It is the only relaxation the integrity checks accept: a listed file that is
// missing passes, a listed file that exists is still hashed, and a file the
// receipt does not list must exist.
func compactionLookup(root string, run ReviewRun) (func(location, name string) bool, error) {
	r, exists, err := runCompaction(root, run.RunID, run.TaskIDs)
	if err != nil {
		return nil, err
	}
	return func(location, name string) bool { return exists && r.covers(location, name) }, nil
}
