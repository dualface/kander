package board

import (
	"errors"
	"os"
	"slices"
	"strings"

	"github.com/dualface/kander/v2/internal/fs"
)

// These reference paths are copied from v2 at 32c18b75. The gate loops still
// call the current validator. The separate scan equivalence tests cover it.

func legacyBatchRuns(tx *Transaction, b ReviewBatch) ([]ReviewRun, error) {
	entries, err := fs.ListDirectory(tx.root, control(tx.root, "groups", reviewControlGroup, "runs"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var result []ReviewRun
	for _, entry := range entries {
		if !ValidReviewID(entry.Name) || entry.Kind != fs.KindDirectory {
			return nil, reviewError("invalid run entry")
		}
		var run ReviewRun
		exists, err := readReviewJSON(tx, reviewRunName(entry.Name), &run)
		if err != nil {
			return nil, err
		}
		if !exists || run.RunID != entry.Name {
			return nil, reviewError("invalid run identity")
		}
		if run.BatchID == b.BatchID {
			result = append(result, run)
		}
	}
	slices.SortFunc(result, func(a, b ReviewRun) int { return strings.Compare(a.RunID, b.RunID) })
	return result, nil
}

func legacyUnplannedReviewRun(tx *Transaction, p ReviewPlan, ids []string, enforce, skipAbandoned bool) (batch string, listed bool, err error) {
	planned := map[string]bool{}
	for _, b := range p.Batches {
		planned[b.BatchID] = true
	}
	entries, err := fs.ListDirectory(tx.root, control(tx.root, "groups", reviewControlGroup, "runs"))
	if errors.Is(err, os.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	for _, entry := range entries {
		if !ValidReviewID(entry.Name) || entry.Kind != fs.KindDirectory {
			return "", true, reviewError("invalid run entry")
		}
		var run ReviewRun
		ok, e := readReviewJSON(tx, reviewRunName(entry.Name), &run)
		if e != nil {
			return "", true, e
		}
		if !ok {
			return "", true, reviewError("missing run")
		}
		if skipAbandoned && reviewRunAbandoned(run) {
			continue
		}
		for _, id := range ids {
			if enforce && containsID(run.TaskIDs, id) && !planned[run.BatchID] && resolvedBatch(p, run.BatchID) == nil {
				return run.BatchID, true, nil
			}
		}
	}
	return "", true, nil
}

func legacyCheckImportReviewGate(root string, ids []string) (problems []Problem) {
	for _, id := range ids {
		var problem *Problem
		scope, err := reviewGateScope(root, id, false)
		if err == nil {
			scope.ReadOnly = true
			err = WithTransaction(root, scope, func(tx *Transaction) error {
				_, err := validateTaskReviewMode(tx, id, false, true)
				if err != nil {
					found := reviewProblem(tx, id, err.Error(), err)
					problem = &found
				}
				return err
			})
		}
		if err != nil {
			if problem == nil {
				problem = &Problem{Path: id, Message: err.Error()}
			}
			problems = append(problems, *problem)
		}
	}
	return problems
}

func legacyCheckReviewGate(root string, ids []string) []Problem {
	var problems []Problem
	for _, id := range ids {
		if _, err := ReviewTaskProgress(root, id); err != nil {
			problems = append(problems, Problem{Path: id, Message: err.Error()})
		}
	}
	return problems
}

func legacyCollectBoardProblems(root string, taskIDs []string, includeAll, importHistory bool) (Board, []Problem, error) {
	var err error
	skipStates := map[string]struct{}{}
	if !includeAll {
		skipStates = deferredCheckStates
	}
	var board Board
	if len(taskIDs) > 0 {
		board, err = ScanTargets(root, taskIDs)
	} else {
		board, err = Scan(root)
	}
	if err != nil {
		return Board{}, nil, err
	}
	var allProblems []Problem
	if len(taskIDs) > 0 {
		allProblems = append(allProblems, board.Problems...)
	} else {
		for _, problem := range board.Problems {
			if problemInCheckScope(root, problem, includeAll) {
				allProblems = append(allProblems, problem)
			}
		}
	}
	for _, entry := range board.Entries {
		if len(taskIDs) == 0 && !includeAll {
			if _, skip := deferredCheckStates[entry.State]; skip {
				continue
			}
		}
		text, e := board.Document(entry.TaskID)
		if e != nil {
			// The dependency pass below aggregates this document error once.
			continue
		}
		if _, e = taskSize(entry, text); e != nil {
			allProblems = append(allProblems, Problem{Path: entry.Path, Message: e.Error()})
		} else if entry.IsDirectory() && len(fieldLines(text, FieldSize)) == 0 {
			allProblems = append(allProblems, Problem{Path: entry.Path, Message: t("board.size_missing", entry.TaskID)})
		}
	}
	reviewTasks := []string{}
	for id, entry := range board.Entries {
		if len(taskIDs) == 0 && !includeAll {
			if _, skip := deferredCheckStates[entry.State]; skip {
				continue
			}
		}
		if _, e := board.Document(id); e == nil {
			reviewTasks = append(reviewTasks, id)
		}
	}
	reviewProblems, reviewErr := CheckReviewEvidence(root, reviewTasks)
	if reviewErr != nil {
		allProblems = append(allProblems, Problem{Path: root, Message: reviewErr.Error()})
	}
	allProblems = append(allProblems, reviewProblems...)
	if importHistory {
		allProblems = append(allProblems, legacyCheckImportReviewGate(root, reviewTasks)...)
	} else {
		allProblems = append(allProblems, legacyCheckReviewGate(root, reviewTasks)...)
	}
	dependencyBoard := board
	if len(taskIDs) > 0 {
		dependencyBoard, err = Scan(root)
		if err != nil {
			return Board{}, nil, err
		}
	}
	var selected map[string]struct{}
	if len(taskIDs) > 0 {
		selected = map[string]struct{}{}
		for id := range board.Entries {
			selected[id] = struct{}{}
		}
	}
	allProblems = append(allProblems, dependencyProblems(dependencyBoard, selected, skipStates)...)
	allProblems = append(allProblems, contractProblems(board)...)
	allProblems = append(allProblems, integrationTargetProblems(board, dependencyBoard, includeAll || len(taskIDs) > 0)...)
	return board, allProblems, nil
}

func legacyCheckBoard(root string, taskIDs []string, includeAll, importHistory bool) (code int, stdout string, stderr []string, err error) {
	board, allProblems, err := legacyCollectBoardProblems(root, taskIDs, includeAll, importHistory)
	if err != nil {
		return 1, "", nil, err
	}
	checked := 0
	if len(taskIDs) > 0 || includeAll {
		checked = len(board.Entries)
	} else {
		for _, entry := range board.Entries {
			if _, skip := deferredCheckStates[entry.State]; !skip {
				checked++
			}
		}
	}
	// A compaction line is information: a lookup that failed is one more
	// problem, never the loss of the summary and the other diagnostics.
	notes, err := compactionNotes(root, board, taskIDs, includeAll)
	if err != nil && !slices.ContainsFunc(allProblems, func(p Problem) bool { return p.Message == err.Error() }) {
		allProblems = append(allProblems, Problem{Path: root, Message: err.Error()})
	}
	for _, problem := range allProblems {
		stderr = append(stderr, t("board.invalid", problem.Message))
	}
	if len(allProblems) > 0 {
		return 1, t(
			"board.checked_valid_invalid", itoa(checked), itoa(len(allProblems)),
		) + "\n" + notes, stderr, nil
	}
	return 0, t("board.ok_tasks", itoa(checked)) + "\n" + notes, nil, nil
}
