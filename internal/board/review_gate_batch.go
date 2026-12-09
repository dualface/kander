package board

import (
	"maps"
	"slices"
)

// lockedReviewReads is private to a read-only validation pass. Its consumers
// never mutate the projected records or version cursors. The underlying board
// and task locks are held from the first read until the pass returns.
type lockedReviewReads struct {
	snapshots map[string]Snapshot
	plans     map[string]ReviewPlan
	closures  map[string]ReviewClosure
}

func (tx *Transaction) reviewReadView() *Transaction {
	if tx.reviewReads != nil {
		return tx
	}
	scope := tx.scope
	scope.validateMutable = scope.validateMutable || !scope.ReadOnly
	scope.ReadOnly = true
	view := &Transaction{root: tx.root, scope: scope, record: tx.record, result: tx.result}
	view.reviewReads = &lockedReviewReads{
		snapshots: make(map[string]Snapshot),
		plans:     make(map[string]ReviewPlan),
		closures:  make(map[string]ReviewClosure),
	}
	if slices.Contains(scope.Groups, reviewControlGroup) {
		view.runs = tx.sharedReviewRuns()
	}
	return view
}

// view does not acquire locks. It keeps the original per-card access checks
// under a transaction whose locks cover the whole selection.
func (tx *Transaction) view(scope LockScope) (*Transaction, error) {
	if !tx.scope.ReadOnly || !scope.ReadOnly || scope.ExclusiveBoard && !tx.scope.ExclusiveBoard {
		return nil, kanbanError("board.transaction_invalid", "read-only view scope")
	}
	for _, group := range scope.Groups {
		if !slices.Contains(tx.scope.Groups, group) {
			return nil, kanbanError("board.transaction_invalid", group)
		}
	}
	for _, id := range scope.Tasks {
		if !tx.owns(id) {
			return nil, kanbanError("board.transaction_invalid", id)
		}
	}
	view := &Transaction{root: tx.root, scope: scope}
	if slices.Contains(scope.Groups, reviewControlGroup) {
		view.runs = tx.sharedReviewRuns()
	}
	return view, nil
}

func reviewGateProblems(root string, ids []string, importHistory bool, single func(string) *Problem) []Problem {
	return reviewGateProblemsWithView(root, ids, importHistory, single, (*Transaction).view)
}

func reviewGateProblemsWithView(root string, ids []string, importHistory bool, single func(string) *Problem, view func(*Transaction, LockScope) (*Transaction, error)) []Problem {
	type cardView struct {
		index int
		scope LockScope
	}
	problems := make([]*Problem, len(ids))
	var selected []cardView
	groups, tasks := map[string]struct{}{}, map[string]struct{}{}
	for i, id := range ids {
		scope, err := reviewGateScope(root, id, false)
		if err != nil {
			problems[i] = &Problem{Path: id, Message: err.Error()}
			continue
		}
		scope.ReadOnly = true
		// A malformed range must not prevent valid cards from sharing locks.
		_, taskErr := orderedIDs(scope.Tasks, false)
		_, groupErr := orderedIDs(scope.Groups, true)
		if taskErr != nil || groupErr != nil {
			problems[i] = single(id)
			continue
		}
		selected = append(selected, cardView{i, scope})
		for _, group := range scope.Groups {
			groups[group] = struct{}{}
		}
		for _, task := range scope.Tasks {
			tasks[task] = struct{}{}
		}
	}

	if len(selected) > 0 {
		union := LockScope{Groups: slices.Collect(maps.Keys(groups)), Tasks: slices.Collect(maps.Keys(tasks)), ReadOnly: true}
		err := WithTransaction(root, union, func(tx *Transaction) error {
			for _, card := range selected {
				cardTx, err := view(tx, card.scope)
				if err != nil {
					return err
				}
				id := ids[card.index]
				if _, err = validateTaskReviewMode(cardTx, id, false, importHistory); err != nil {
					problem := Problem{Path: id, Message: err.Error()}
					if importHistory {
						problem = reviewProblem(cardTx, id, err.Error(), err)
					}
					problems[card.index] = &problem
				}
			}
			return nil
		})
		if err != nil {
			// A union failure may concern only one card. Discard all of its
			// partial results and let each original scope diagnose itself.
			for _, card := range selected {
				problems[card.index] = single(ids[card.index])
			}
		}
	}

	var result []Problem
	for _, problem := range problems {
		if problem != nil {
			result = append(result, *problem)
		}
	}
	return result
}
