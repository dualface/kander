package board

import (
	"errors"
	"slices"
)

type batchError struct {
	error
	BatchID    string
	PlanTarget string
}

func (e *batchError) Unwrap() error { return e.error }

type targetMismatch struct {
	TaskID  string
	BatchID string
	Members []string
	Message string
}

func readTargetMismatch(tx *Transaction, id string, err error) *targetMismatch {
	var concerned *batchError
	if tx == nil || !errors.As(err, &concerned) {
		return nil
	}
	var batch ReviewBatch
	if ok, e := readReviewJSON(tx, reviewBatchName(concerned.BatchID), &batch); e != nil || !ok || len(batch.TaskIDs) == 0 {
		return nil
	}
	return &targetMismatch{TaskID: id, BatchID: concerned.BatchID, Members: slices.Sorted(slices.Values(batch.TaskIDs)), Message: concerned.Error()}
}

func (m *targetMismatch) terminal(board Board) bool {
	for _, id := range append([]string{m.TaskID}, m.Members...) {
		if entry, ok := board.Entries[id]; !ok || !terminalCardState(entry.State) {
			return false
		}
	}
	return true
}

func splitTargetMismatches(board Board, problems []Problem) (blocking []Problem, warnings []string) {
	type key struct{ task, batch string }
	seen := map[key]bool{}
	for _, problem := range problems {
		m := problem.mismatch
		if m == nil || !m.terminal(board) {
			blocking = append(blocking, problem)
			continue
		}
		if k := (key{m.TaskID, m.BatchID}); !seen[k] {
			seen[k] = true
			warnings = append(warnings, m.TaskID+": "+m.Message)
		}
	}
	slices.Sort(warnings)
	return blocking, warnings
}

func reviewProblem(tx *Transaction, id, message string, err error) Problem {
	m := readTargetMismatch(tx, id, err)
	if m == nil {
		return Problem{Path: id, Message: message}
	}
	return Problem{Path: m.Members[0], RelatedPaths: m.Members[1:], Message: m.Message, Key: m.Message, mismatch: m}
}
