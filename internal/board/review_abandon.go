package board

import (
	"reflect"
	"strings"
	"time"

	"github.com/dualface/kander/v2/internal/statemachine/reviewrun"
)

type ReviewAbandonRequest struct {
	RunID    string `json:"run_id"`
	Decision string `json:"decision"`
	Reason   string `json:"reason"`
}

type ReviewAbandonment struct {
	Decision    string `json:"decision"`
	Reason      string `json:"reason"`
	AbandonedAt string `json:"abandoned_at"`
}

type ReviewAbandonedRun struct {
	RunID    string `json:"run_id"`
	Decision string `json:"decision"`
	Reason   string `json:"reason"`
}

func reviewRunAbandoned(run ReviewRun) bool {
	return reviewrun.Abandoned(projectReviewRun(run, true, ""), reviewrun.Params{})
}

func RequireReviewRunNotAbandoned(run ReviewRun) error {
	if reviewRunAbandoned(run) {
		return abandonedRunError(run.RunID)
	}
	return nil
}

func withoutAbandonedRuns(runs []ReviewRun) []ReviewRun {
	kept := make([]ReviewRun, 0, len(runs))
	for _, run := range runs {
		if !reviewRunAbandoned(run) {
			kept = append(kept, run)
		}
	}
	return kept
}

func abandonedRunError(runID string) error {
	return reviewError(runID + ": " + t("board.review_run_abandoned"))
}

func incompletePublication(run ReviewRun) error {
	detail := run.RunID + ": incomplete publication"
	if run.Phase == "finalized" {
		detail += "; " + t("board.review_abandon_hint")
	}
	return reviewError(detail)
}

func liveReviewMember(tx *Transaction, id string) (bool, error) {
	s, err := tx.Snapshot(id)
	if err != nil {
		return false, err
	}
	if s.Entry.State != "working" && s.Entry.State != "review" {
		return false, nil
	}
	excluded, err := memberExcluded(tx, id)
	return !excluded, err
}

func abandonFacts(tx *Transaction, request ReviewAbandonRequest, before, current ReviewRun) (reviewrun.Abandon, error) {
	facts := reviewrun.Abandon{
		SameInput: current.RunID == request.RunID && reflect.DeepEqual(before.ReviewInput, current.ReviewInput),
		GroupOk:   true,
		Decision:  strings.TrimSpace(request.Decision) != "" && strings.TrimSpace(request.Reason) != "",
		NoCopies:  true,
	}
	for _, id := range current.TaskIDs {
		s, err := tx.Snapshot(id)
		if err != nil {
			return facts, err
		}
		if TaskGroupFrom(s.Text) != current.TaskGroup {
			facts.GroupOk = false
		}
		live, err := liveReviewMember(tx, id)
		if err != nil {
			return facts, err
		}
		facts.Live = facts.Live || live
		if current.Published[id] && !containsID(current.SkippedMembers, id) {
			facts.NoCopies = false
		}
	}
	closed, err := reviewBatchClosed(tx, current)
	if err != nil {
		return facts, err
	}
	facts.BatchOpen = !closed
	runs, err := batchRuns(tx, ReviewBatch{BatchID: current.BatchID})
	if err != nil {
		return facts, err
	}
	facts.NoSuccessor = true
	for _, run := range runs {
		if run.PreviousRunID == current.RunID {
			facts.NoSuccessor = false
		}
	}
	return facts, nil
}

func abandonRefusal(state reviewrun.State, facts reviewrun.Abandon, runID string, successors []string) error {
	holds := reviewrun.Abandon{SameInput: true, GroupOk: true, Decision: true, Live: true, NoCopies: true, BatchOpen: true, NoSuccessor: true}
	allows := func(e reviewrun.Abandon) bool { _, ok := stepReviewRun(state, e); return ok }
	switch {
	case allows(holds):

	case state.Phase != reviewrun.PhaseFinalized:
		return reviewError(runID + ": " + t("board.review_abandon_unfinished"))
	case state.Abandoned:
		return abandonedRunError(runID)
	default:
		return reviewError(runID + ": " + t("board.review_abandon_has_copies"))
	}
	probe := func(set func(*reviewrun.Abandon, bool), value bool, refusal error) error {
		e := holds
		set(&e, value)
		if !allows(e) {
			return refusal
		}
		return nil
	}
	for _, check := range []struct {
		set     func(*reviewrun.Abandon, bool)
		value   bool
		refusal error
	}{
		{func(e *reviewrun.Abandon, v bool) { e.SameInput = v }, facts.SameInput, reviewError(runID + ": " + t("board.review_abandon_input_changed"))},
		{func(e *reviewrun.Abandon, v bool) { e.GroupOk = v }, facts.GroupOk, reviewError(runID + ": " + t("board.review_abandon_group_mismatch"))},
		{func(e *reviewrun.Abandon, v bool) { e.Decision = v }, facts.Decision, reviewError(runID + ": " + t("board.review_abandon_decision_required"))},
		{func(e *reviewrun.Abandon, v bool) { e.NoCopies = v }, facts.NoCopies, reviewError(runID + ": " + t("board.review_abandon_has_copies"))},
		{func(e *reviewrun.Abandon, v bool) { e.BatchOpen = v }, facts.BatchOpen, reviewError(runID + ": " + t("board.review_abandon_batch_closed"))},
		{func(e *reviewrun.Abandon, v bool) { e.NoSuccessor = v }, facts.NoSuccessor, reviewError(runID + ": " + t("board.review_abandon_successor", strings.Join(successors, ", ")))},
		{func(e *reviewrun.Abandon, v bool) { e.Live = v }, facts.Live, reviewError(runID + ": " + t("board.review_abandon_no_live"))},
	} {
		if err := probe(check.set, check.value, check.refusal); err != nil {
			return err
		}
	}
	return reviewError(runID + ": " + t("board.review_abandon_input_changed"))
}

func AbandonReviewRunWithTransaction(root string, request ReviewAbandonRequest, extensions ...TransactionExtension) error {
	return abandonReviewRunWithRunner(fileTxRunner(root), request, extensions...)
}

func abandonReviewRunWithRunner(runFn txRunner, request ReviewAbandonRequest, extensions ...TransactionExtension) error {
	before, exists, err := lookupReviewRunWithRunner(runFn, request.RunID)
	if err != nil {
		return err
	}
	if !exists {
		return reviewError(request.RunID + ": " + t("board.review_abandon_missing_run"))
	}
	return runFn(nil, reviewScope(before.TaskIDs, false), func(tx *Transaction) error {
		var current ReviewRun
		ok, err := readReviewJSON(tx, reviewRunName(request.RunID), &current)
		if err != nil {
			return err
		}
		if !ok {
			return reviewError(request.RunID + ": " + t("board.review_abandon_missing_run"))
		}
		decision, reason := strings.TrimSpace(request.Decision), strings.TrimSpace(request.Reason)

		if recorded := current.Abandonment; recorded != nil {
			if recorded.Decision != decision || recorded.Reason != reason {
				return reviewError(request.RunID + ": " + t("board.review_abandon_conflict"))
			}
			tx.SetOperationResult(map[string]string{"run_id": request.RunID})
			return nil
		}
		facts, err := abandonFacts(tx, request, before, current)
		if err != nil {
			return err
		}
		var successors []string
		if !facts.NoSuccessor {
			runs, err := batchRuns(tx, ReviewBatch{BatchID: current.BatchID})
			if err != nil {
				return err
			}
			for _, run := range runs {
				if run.PreviousRunID == current.RunID {
					successors = append(successors, run.RunID)
				}
			}
		}
		for _, id := range current.TaskIDs {
			state := projectReviewRun(current, true, id)
			if _, ok := stepReviewRun(state, facts); !ok {
				return abandonRefusal(state, facts, request.RunID, successors)
			}
		}
		if current.Published == nil {
			current.Published = map[string]bool{}
		}
		for _, id := range current.TaskIDs {
			current.Published[id] = true
			if !containsID(current.SkippedMembers, id) {
				current.SkippedMembers = append(current.SkippedMembers, id)
			}
		}
		current.Abandonment = &ReviewAbandonment{Decision: decision, Reason: reason, AbandonedAt: time.Now().UTC().Format(time.RFC3339Nano)}
		tx.SetOperationResult(map[string]string{"run_id": request.RunID})
		return tx.PutGroup(reviewControlGroup, reviewRunName(request.RunID), reviewJSON(current))
	}, extensions...)
}
