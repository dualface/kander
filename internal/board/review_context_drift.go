package board

import (
	"slices"
	"time"
)

func frozenTaskContextError(tx *Transaction, batch ReviewBatch, previousRunID string) error {
	snapshot, err := frozenTaskContextSnapshot(tx, batch, previousRunID)
	if err != nil {
		return err
	}
	if snapshot == "" {
		return reviewError(t("board.review_task_context_frozen_no_snapshot", batch.BatchID))
	}
	return reviewError(t("board.review_task_context_frozen", batch.BatchID, snapshot))
}

func frozenTaskContextSnapshot(tx *Transaction, batch ReviewBatch, previousRunID string) (string, error) {
	runs, err := batchRuns(tx, batch)
	if err != nil {
		return "", err
	}
	runs = withoutAbandonedRuns(runs)
	var candidates []ReviewRun
	for _, run := range runs {
		if run.Phase == "finalized" && run.InputHashes["task-context.md"] == batch.TaskContextHash {
			candidates = append(candidates, run)
		}
	}
	slices.SortStableFunc(candidates, func(a, b ReviewRun) int {
		if a.RunID == previousRunID {
			return -1
		}
		if b.RunID == previousRunID {
			return 1
		}
		return reviewCreatedAt(a).Compare(reviewCreatedAt(b))
	})
	members := slices.Clone(batch.TaskIDs)
	slices.Sort(members)
	for _, run := range candidates {
		for _, id := range members {
			if !run.Published[id] {
				continue
			}
			rel := "reviews/" + run.RunID + "/task-context.md"
			if _, err := tx.Read(id, rel); err == nil {
				return id + "/" + rel, nil
			}
		}
	}
	for _, run := range runs {
		if run.InputHashes["task-context.md"] == batch.TaskContextHash {
			name := "runs/" + run.RunID + "/inputs/task-context.md"
			if _, ok, err := tx.ReadGroup(reviewControlGroup, name); err != nil {
				return "", err
			} else if ok {
				return name, nil
			}
		}
	}
	return "", nil
}

func reviewCreatedAt(run ReviewRun) time.Time {
	created, _ := time.Parse(time.RFC3339Nano, run.CreatedAt)
	return created
}
