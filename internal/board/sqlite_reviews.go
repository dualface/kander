package board

import (
	"slices"
	"strings"
)

func lookupReviewDoc[T any](r *ReadTx, id, kind, doc string) (T, bool, error) {
	var out T
	if !ValidReviewID(id) {
		return out, false, reviewError(kind + "_id")
	}
	found, err := r.readGroupJSON(reviewControlGroup, doc, &out)
	return out, found, err
}

func readReviewDoc[T any](r *ReadTx, id, kind, doc string) (T, error) {
	out, found, err := lookupReviewDoc[T](r, id, kind, doc)
	if err != nil {
		return out, err
	}
	if !found {
		return out, reviewError("missing " + kind + ": " + id)
	}
	return out, nil
}

func (r *ReadTx) ReadReviewPlan(planID string) (ReviewPlan, error) {
	return readReviewDoc[ReviewPlan](r, planID, "plan", planName(planID))
}

func (r *ReadTx) readTaskPlanTx(taskID string) (ReviewPlan, bool, error) {
	var ptr struct {
		PlanID string `json:"plan_id"`
	}
	if found, err := r.readGroupJSON(reviewControlGroup, taskPlanName(taskID), &ptr); err != nil || !found || ptr.PlanID == "" {
		return ReviewPlan{}, false, err
	}
	p, err := r.ReadReviewPlan(ptr.PlanID)
	return p, true, err
}

func (r *ReadTx) LookupReviewBatch(batchID string) (ReviewBatch, bool, error) {
	return lookupReviewDoc[ReviewBatch](r, batchID, "batch", reviewBatchName(batchID))
}

func (r *ReadTx) ReadReviewBatch(batchID string) (ReviewBatch, error) {
	return readReviewDoc[ReviewBatch](r, batchID, "batch", reviewBatchName(batchID))
}

func (r *ReadTx) LookupReviewRun(runID string) (ReviewRun, bool, error) {
	return lookupReviewDoc[ReviewRun](r, runID, "run", reviewRunName(runID))
}

func (r *ReadTx) ReadReviewRun(runID string) (ReviewRun, error) {
	return readReviewDoc[ReviewRun](r, runID, "run", reviewRunName(runID))
}

func (r *ReadTx) ReviewRunCompacted(runID string) (bool, error) {
	run, found, err := r.LookupReviewRun(runID)
	if err != nil || !found {
		return false, err
	}
	_, ok, err := r.readCompactionReceiptTx(runID, run.TaskIDs)
	return ok && err == nil, err
}

func (r *ReadTx) readCompactionReceiptTx(runID string, taskIDs []string) (compactionReceipt, bool, error) {
	var rec compactionReceipt
	found, err := r.readGroupJSON(pruneControlGroup, compactionReceiptName(runID), &rec)
	if err != nil || !found {
		return compactionReceipt{}, found, err
	}
	ids := slices.Clone(taskIDs)
	slices.Sort(ids)
	filesValid := !slices.ContainsFunc(rec.Files, func(f compactedFile) bool { return !validCompactedFile(f) })
	if !compactionValidateReceipt(rec.Schema == 1, rec.RunID == runID, slices.IsSorted(rec.TaskIDs) && len(rec.TaskIDs) > 0, slices.Equal(ids, rec.TaskIDs), filesValid) {
		return rec, true, invalidCompactionReceipt(runID)
	}
	return rec, true, nil
}

func (r *ReadTx) batchRunsTx(b ReviewBatch) ([]ReviewRun, error) {
	paths, err := r.ListGroupDocuments(reviewControlGroup, "runs/")
	if err != nil {
		return nil, err
	}
	var out []ReviewRun
	for _, p := range paths {
		if !strings.HasSuffix(p, "/run.json") {
			continue
		}
		var run ReviewRun
		found, err := r.readGroupJSON(reviewControlGroup, p, &run)
		if err != nil {
			return nil, err
		}
		if found && run.BatchID == b.BatchID {
			out = append(out, run)
		}
	}
	slices.SortFunc(out, func(a, b ReviewRun) int { return strings.Compare(a.RunID, b.RunID) })
	return out, nil
}

func (r *ReadTx) ReviewProgress(taskID string) (ReviewProgress, error) {
	return r.ReviewTaskProgress(taskID)
}
