package board

import (
	"context"
	"reflect"
	"sync/atomic"
	"time"

	"github.com/dualface/kander/v2/internal/statemachine/completionevidence"
	"github.com/dualface/kander/v2/internal/statemachine/wrapupwitness"
	"github.com/dualface/kander/v2/internal/workflow"
)

type WrapUpGitEvidence struct {
	Schema      int                 `json:"schema"`
	DispatchID  string              `json:"dispatch_id"`
	TaskID      string              `json:"task_id"`
	Epoch       uint64              `json:"epoch"`
	Integration DispatchIntegration `json:"integration"`
	VerifiedBy  string              `json:"verified_by"`
	VerifiedAt  string              `json:"verified_at"`
}

const (
	wrapUpEvidenceSchema        = 1
	wrapUpVerifiedByCompletion  = "completion"
	wrapUpVerifiedByReconcile   = "reconcile"
	wrapUpCompletionGitDeadline = 30 * time.Second
)

type WrapUpGitVerifier func(ctx context.Context, root string, facts CoordinatorGitFacts) error

var wrapUpGitVerifier atomic.Pointer[WrapUpGitVerifier]

func SetWrapUpGitVerifier(fn WrapUpGitVerifier) { wrapUpGitVerifier.Store(&fn) }

func wrapUpEvidenceName(id string) string { return "wrap-up-git/" + id + ".json" }

func newWrapUpEvidence(d Dispatch, by string) WrapUpGitEvidence {
	return WrapUpGitEvidence{Schema: wrapUpEvidenceSchema, DispatchID: d.Input.ID, TaskID: d.Input.TaskID, Epoch: d.Authorization.Epoch, Integration: d.Input.Evidence.WrapUp.Git, VerifiedBy: by, VerifiedAt: time.Now().UTC().Format(time.RFC3339Nano)}
}

func readWrapUpEvidence(tx *Transaction, group string, d Dispatch) (bool, error) {
	if !workflow.CompletionAllows(completionevidence.WitnessInput{Grouped: group != "", Bound: d.Input.Evidence.WrapUp != nil}) {
		return false, nil
	}
	b, ok, err := tx.ReadGroup(group, wrapUpEvidenceName(d.Input.ID))
	if err != nil || !ok {
		return false, err
	}
	var e WrapUpGitEvidence
	if err = DecodeReviewJSON(b, &e); err != nil {
		return true, err
	}
	_, err = time.Parse(time.RFC3339Nano, e.VerifiedAt)
	if !workflow.CompletionAllows(completionevidence.WitnessSubject{
		Dated:    err == nil,
		Schema:   e.Schema == wrapUpEvidenceSchema,
		Dispatch: e.DispatchID == d.Input.ID,
		Task:     e.TaskID == d.Input.TaskID,
		Epoch:    e.Epoch == d.Authorization.Epoch,
	}) || !workflow.CompletionAllows(completionevidence.WitnessSource{
		Same:       reflect.DeepEqual(e.Integration, d.Input.Evidence.WrapUp.Git),
		Completed:  e.VerifiedBy == wrapUpVerifiedByCompletion,
		Reconciled: e.VerifiedBy == wrapUpVerifiedByReconcile,
	}) {
		return true, dispatchEvidenceError("wrap-up Git evidence does not match its dispatch")
	}
	return true, nil
}

func putWrapUpEvidence(tx *Transaction, group string, e WrapUpGitEvidence) error {
	name := wrapUpEvidenceName(e.DispatchID)
	_, written, err := tx.ReadGroup(group, name)
	if err != nil {
		return err
	}
	if _, ok := newWitnessKernel(written).step(wrapupwitness.Complete{EpochSame: true, Verified: true}); !ok {
		return dispatchEvidenceError("immutable wrap-up Git evidence")
	}
	return tx.PutGroup(group, name, reviewJSON(e))
}

func wrapUpGitFacts(tx *Transaction, id string, d Dispatch) (CoordinatorGitFacts, error) {
	facts := CoordinatorGitFacts{Integration: d.Input.Evidence.WrapUp.Git}
	card, err := tx.Snapshot(id)
	if err != nil {
		return facts, err
	}
	if facts.IntegrationTarget, err = IntegrationTargetOf(card.Text); err != nil {
		return facts, err
	}
	plan, _, err := readTaskPlan(tx, id)
	if err != nil {
		return facts, err
	}
	for _, b := range plan.Batches {
		if !workflow.CompletionAllows(completionevidence.WitnessBatch{Historical: d.State == DispatchCompleted, Member: containsID(b.TaskIDs, id)}) {
			continue
		}
		var closure ReviewClosure
		ok, err := readReviewJSON(tx, closureName(b.BatchID), &closure)
		if err != nil {
			return facts, err
		}
		if !ok {
			void, err := voidReviewBatch(tx, b.TaskIDs)
			if err != nil {
				return facts, err
			}
			if void {
				continue
			}
			return facts, coordinatorError("closed batch missing")
		}
		facts.Closures = append(facts.Closures, closure)
	}
	return facts, nil
}
