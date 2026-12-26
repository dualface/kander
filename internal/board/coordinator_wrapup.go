package board

import (
	"reflect"
	"time"

	"github.com/dualface/kander/v2/internal/statemachine/completionevidence"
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
	wrapUpEvidenceSchema       = 1
	wrapUpVerifiedByCompletion = "completion"
	wrapUpVerifiedByReconcile  = "reconcile"
)

func wrapUpEvidenceName(id string) string { return "wrap-up-git/" + id + ".json" }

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
