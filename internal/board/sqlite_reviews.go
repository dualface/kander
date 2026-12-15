package board

import (
	"slices"
	"strings"
)

func (r *ReadTx) ReadReviewPlan(planID string) (ReviewPlan, error) {
	if !ValidReviewID(planID) {
		return ReviewPlan{}, reviewError("plan_id")
	}
	var p ReviewPlan
	found, err := r.readGroupJSON(reviewControlGroup, planName(planID), &p)
	if err != nil {
		return ReviewPlan{}, err
	}
	if !found {
		return ReviewPlan{}, reviewError("missing plan: " + planID)
	}
	return p, nil
}

func (r *ReadTx) readTaskPlanTx(taskID string) (ReviewPlan, bool, error) {
	var ptr struct {
		PlanID string `json:"plan_id"`
	}
	found, err := r.readGroupJSON(reviewControlGroup, taskPlanName(taskID), &ptr)
	if err != nil || !found || ptr.PlanID == "" {
		return ReviewPlan{}, false, err
	}
	p, err := r.ReadReviewPlan(ptr.PlanID)
	if err != nil {
		return ReviewPlan{}, true, err
	}
	return p, true, nil
}

func (r *ReadTx) LookupReviewBatch(batchID string) (ReviewBatch, bool, error) {
	if !ValidReviewID(batchID) {
		return ReviewBatch{}, false, reviewError("batch_id")
	}
	var b ReviewBatch
	found, err := r.readGroupJSON(reviewControlGroup, reviewBatchName(batchID), &b)
	return b, found, err
}

func (r *ReadTx) ReadReviewBatch(batchID string) (ReviewBatch, error) {
	b, found, err := r.LookupReviewBatch(batchID)
	if err != nil {
		return ReviewBatch{}, err
	}
	if !found {
		return ReviewBatch{}, reviewError("missing batch: " + batchID)
	}
	return b, nil
}

func (r *ReadTx) LookupReviewRun(runID string) (ReviewRun, bool, error) {
	if !ValidReviewID(runID) {
		return ReviewRun{}, false, reviewError("run_id")
	}
	var run ReviewRun
	found, err := r.readGroupJSON(reviewControlGroup, reviewRunName(runID), &run)
	return run, found, err
}

func (r *ReadTx) ReadReviewRun(runID string) (ReviewRun, error) {
	run, found, err := r.LookupReviewRun(runID)
	if err != nil {
		return ReviewRun{}, err
	}
	if !found {
		return ReviewRun{}, reviewError("missing run: " + runID)
	}
	return run, nil
}

func (r *ReadTx) ReviewRunCompacted(runID string) (bool, error) {
	if !ValidReviewID(runID) {
		return false, reviewError("run_id")
	}
	run, found, err := r.LookupReviewRun(runID)
	if err != nil || !found {
		return false, err
	}
	_, ok, err := r.readCompactionReceiptTx(runID, run.TaskIDs)
	if err != nil {
		return false, err
	}
	return ok, nil
}

func (r *ReadTx) readCompactionReceiptTx(runID string, taskIDs []string) (compactionReceipt, bool, error) {
	var rec compactionReceipt
	found, err := r.readGroupJSON(pruneControlGroup, compactionReceiptName(runID), &rec)
	if err != nil || !found {
		return compactionReceipt{}, found, err
	}
	ids := slices.Clone(taskIDs)
	slices.Sort(ids)
	filesValid := true
	for _, f := range rec.Files {
		if !validCompactedFile(f) {
			filesValid = false
			break
		}
	}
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
	slices.SortFunc(out, func(a, b ReviewRun) int {
		return strings.Compare(a.RunID, b.RunID)
	})
	return out, nil
}

func (r *ReadTx) ReviewProgress(taskID string) (ReviewProgress, error) {
	return r.ReviewTaskProgress(taskID)
}
