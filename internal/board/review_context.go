package board

import (
	"fmt"
	"strings"
)

func ReadReviewInput(root, id, name string) (data []byte, err error) {
	return readReviewInputWithRunner(fileTxRunner(root), id, name)
}

func readReviewInputWithRunner(runFn txRunner, id, name string) (data []byte, err error) {
	frozen := name == "task-context.md" || name == "review-context.md"
	if !ValidReviewID(id) || !frozen && !safeInputName(name) {
		return nil, reviewError("review input name")
	}
	err = runFn(nil, reviewScope(nil, true), func(tx *Transaction) error {
		var run ReviewRun
		ok, e := readReviewJSON(tx, reviewRunName(id), &run)
		if e != nil {
			return e
		}
		if !ok {
			return reviewError("missing run")
		}
		if !frozen {
			compacted, e := tx.compactionLookupTx(run)
			if e != nil {
				return e
			}
			exists, e := tx.hasGroupFile(reviewControlGroup, "runs/"+id+"/inputs/"+name)
			if e != nil {
				return e
			}
			if exists {
				return reviewError("review input name")
			}
			if compacted(compactedInputs, name) {
				return compactedError(id, name)
			}
			return reviewError("review input name")
		}
		data, ok, e = tx.ReadGroup(reviewControlGroup, "runs/"+id+"/inputs/"+name)
		if e != nil {
			return e
		}
		if !ok {
			compacted, e := tx.compactionLookupTx(run)
			if e != nil {
				return e
			}
			if compacted(compactedInputs, name) {
				return compactedError(id, name)
			}
		}
		if !ok || ReviewDigest(data) != run.InputHashes[name] {
			return reviewError("frozen input mismatch")
		}
		return nil
	})
	return
}

func ReviewIncrementalContext(root, id string) (data []byte, err error) {
	return reviewIncrementalContextWithRunner(fileTxRunner(root), id)
}

func reviewIncrementalContextWithRunner(runFn txRunner, id string) (data []byte, err error) {
	run, err := runFn.ReadReviewRun(id)
	if err != nil {
		return nil, err
	}
	err = runFn(nil, reviewScope(run.TaskIDs, true), func(tx *Transaction) error { var e error; data, e = incrementalReviewContext(tx, run); return e })
	return
}
func incrementalReviewContext(tx *Transaction, run ReviewRun) (data []byte, err error) {
	err = func() error {
		if e := verifyPublishedReview(tx, run); e != nil {
			return e
		}
		var b ReviewBatch
		ok, e := readReviewJSON(tx, reviewBatchName(run.BatchID), &b)
		if e != nil {
			return e
		}
		if !ok {
			return reviewError("missing batch")
		}
		view, e := aggregateReviewBatch(tx, b)
		if e != nil {
			return e
		}
		if run.ExecutionStatus != "ok" {
			return reviewError("incremental predecessor needs an actual report")
		}
		report, ok, e := tx.ReadGroup(reviewControlGroup, "runs/"+run.RunID+"/originals/report.md")
		if e != nil {
			return e
		}
		if !ok {
			return reviewError("missing prior report")
		}
		ledger, e := readDispositionLedger(tx, run, true)
		if e != nil {
			return e
		}

		var published ReviewBatchView
		exists, e := readReviewJSON(tx, "dispositions/"+b.BatchID+".json", &published)
		if e != nil {
			return e
		}
		if exists {
			targets, e := reviewCopyTargets(tx, b.TaskIDs)
			if e != nil {
				return e
			}
			for _, task := range targets {
				text, e := tx.Read(task, "reviews/batches/"+b.BatchID+"/disposition.json")
				if e != nil {
					return e
				}
				if text != reviewJSON(published) {
					return reviewError("incremental disposition copy mismatch")
				}
			}
		}
		data = []byte(fmt.Sprintf("PREVIOUS_RUN_ID: %s\nPrior report (verbatim):\n%s\nAuthor records (verbatim JSON):\n%s\nCurrent batch disposition (tool generated):\n%s", run.RunID, report, reviewJSON(ledger), reviewJSON(view)))
		return nil
	}()
	return
}

func safeInputName(name string) bool {
	return name != "" && len(name) <= 255 && !strings.HasPrefix(name, ".") && !strings.ContainsAny(name, "/\\:\x00") && strings.TrimRight(name, " .") == name
}
