package board

import (
	"errors"
	"slices"
)

type batchError struct {
	error
	BatchID string
}

func (e *batchError) Unwrap() error { return e.error }

func reviewProblem(tx *Transaction, id, message string, err error) Problem {
	problem := Problem{Path: id, Message: message}
	var concerned *batchError
	if tx == nil || !errors.As(err, &concerned) {
		return problem
	}
	var batch ReviewBatch
	if ok, e := readReviewJSON(tx, reviewBatchName(concerned.BatchID), &batch); e != nil || !ok || len(batch.TaskIDs) == 0 {
		return problem
	}
	members := slices.Sorted(slices.Values(batch.TaskIDs))
	problem.Path, problem.RelatedPaths, problem.Message, problem.Key = members[0], members[1:], concerned.Error(), concerned.Error()
	return problem
}
