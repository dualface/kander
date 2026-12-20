package board

import (
	"github.com/dualface/kander/v2/internal/statemachine/completionevidence"

	"encoding/json"
	"reflect"
	"strconv"
	"time"

	"github.com/dualface/kander/v2/internal/workflow"
)

type DispatchIntegration struct {
	IntegrationID         string    `json:"integration_id,omitempty"`
	IntegrationExecution  string    `json:"integration_execution,omitempty"`
	IntegrationGeneration uint64    `json:"integration_generation,omitzero"`
	DispatchID            string    `json:"dispatch_id"`
	TaskID                string    `json:"task_id"`
	CWD                   string    `json:"cwd"`
	SourceCommit          string    `json:"source_commit"`
	ReviewTarget          string    `json:"review_target"`
	ReviewBase            string    `json:"review_base"`
	RebasedBase           string    `json:"rebased_base,omitempty"`
	TargetCommit          string    `json:"target_commit"`
	TargetRef             string    `json:"target_ref"`
	Author                string    `json:"author"`
	Basis                 string    `json:"basis"`
	VerifiedAt            time.Time `json:"verified_at"`
}
type DispatchWrapUpBinding struct {
	Artifact ArtifactReference   `json:"artifact"`
	Git      DispatchIntegration `json:"git"`
}

type WrapUpExitEvidence struct {
	Outcome      string    `json:"outcome"`
	Decision     string    `json:"decision,omitempty"`
	CardRevision uint64    `json:"card_revision"`
	Session      string    `json:"session"`
	Window       string    `json:"window"`
	Owner        string    `json:"owner"`
	StartedAt    string    `json:"started_at"`
	ObservedAt   time.Time `json:"observed_at"`
}
type WrapUpAuthority struct {
	Epoch     uint64                 `json:"epoch"`
	Previous  ExecutionAuthorization `json:"previous"`
	Author    string                 `json:"author"`
	Reason    string                 `json:"reason"`
	Exit      WrapUpExitEvidence     `json:"exit"`
	IssuedAt  time.Time              `json:"issued_at"`
	ConfirmBy time.Time              `json:"confirm_by"`
}

func validateWrapUpAuthority(tx *Transaction, d Dispatch) error {
	a := d.WrapUpAuthority
	if a == nil {
		return nil
	}
	if !workflow.CompletionAllows(completionevidence.AuthorityRound{
		Wrap:  d.Input.Kind == "wrap-up",
		Epoch: a.Epoch == d.Authorization.Epoch,
		Round: a.Previous.DispatchID == d.Input.ID,
		Room:  a.Previous.Epoch != ^uint64(0),
		Next:  a.Previous.Epoch+1 == a.Epoch,
	}) || !workflow.CompletionAllows(completionevidence.AuthorityStamp{
		Author:    a.Author != "",
		Reason:    a.Reason != "",
		Issued:    !a.IssuedAt.IsZero(),
		ConfirmBy: a.ConfirmBy.After(a.IssuedAt),
	}) {
		return dispatchEvidenceError("wrap-up authority binding")
	}
	raw, err := tx.Read(d.Input.TaskID, dispatchPath(d.Input.ID, "wrap-up-authority-"+strconv.FormatUint(a.Epoch, 10)))
	if err != nil {
		return err
	}
	if raw != reviewJSON(a) {
		return dispatchEvidenceError("wrap-up authority original mismatch")
	}
	var previous Dispatch
	raw, err = tx.Read(d.Input.TaskID, dispatchPath(d.Input.ID, "execution-"+strconv.FormatUint(a.Previous.Epoch, 10)))
	if err != nil {
		return err
	}
	decoded := json.Unmarshal([]byte(raw), &previous) == nil
	if !workflow.CompletionAllows(completionevidence.EpochRecord{
		Decoded:       decoded,
		Authorization: previous.Authorization == a.Previous,
		Input:         reflect.DeepEqual(previous.Input, d.Input),
	}) {
		return dispatchEvidenceError("isolated epoch original mismatch")
	}
	return nil
}

func dispatchReviewRange(tx *Transaction, task string) (ReviewGitEdge, error) {
	if _, err := validateTaskReview(tx, task, true); err != nil {
		return ReviewGitEdge{}, err
	}
	span, ok, err := taskPlanSpan(tx, task)
	if err != nil {
		return ReviewGitEdge{}, err
	}
	if !ok {
		return ReviewGitEdge{}, dispatchEvidenceError("sealed review plan required")
	}
	return ReviewGitEdge{Ancestor: span.base, Descendant: span.target()}, nil
}

func (r *ReadTx) ReviewRange(task string) (reviewRange ReviewGitEdge, err error) {
	err = r.runBoardReadTx(func(tx *Transaction) error { var e error; reviewRange, e = dispatchReviewRange(tx, task); return e })
	return
}
