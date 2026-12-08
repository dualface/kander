package board

import (
	"encoding/json"
	"reflect"
	"strconv"
	"time"

	"github.com/dualface/kander/v2/internal/statemachine/completionevidence"
	"github.com/dualface/kander/v2/internal/statemachine/coordinatorevidence"
	"github.com/dualface/kander/v2/internal/workflow"
)

// DispatchExecution records the current epoch's acceptance budget. Legacy
// records omit it and continue to use the immutable intent deadline.
type DispatchExecution struct {
	Epoch     uint64              `json:"epoch"`
	IssuedAt  time.Time           `json:"issued_at"`
	ConfirmBy time.Time           `json:"confirm_by"`
	Exit      *WrapUpExitEvidence `json:"exit,omitempty"`
}

// AcceptBefore is the effective acceptance deadline for all dispatch consumers.
// Acceptance ends this deadline's role; it is never a work-completion deadline.
func (d Dispatch) AcceptBefore() time.Time {
	if d.WrapUpAuthority != nil {
		return d.WrapUpAuthority.ConfirmBy
	}
	if d.Execution != nil {
		return d.Execution.ConfirmBy
	}
	return d.Input.ConfirmBy
}

func validDispatchExit(s Snapshot, exit WrapUpExitEvidence, now time.Time) bool {
	return workflow.CompletionAllows(completionevidence.ExitBinding{
		Revision:    exit.CardRevision == s.Revision,
		Session:     exit.Session != "",
		SameSession: exit.Session == MetadataFrom(s.Text, FieldSession),
		Window:      exit.Window == MetadataFrom(s.Text, FieldWindow),
		Owner:       exit.Owner == MetadataFrom(s.Text, FieldOwner),
		Started:     exit.StartedAt == MetadataFrom(s.Text, FieldStartedAt),
	}) && workflow.CompletionAllows(completionevidence.ExitTime{
		Dated:  !exit.ObservedAt.IsZero(),
		Future: exit.ObservedAt.After(now),
		Recent: now.Sub(exit.ObservedAt) <= 30*time.Second,
	})
}

func validateDispatchExecution(tx *Transaction, d Dispatch) error {
	e := d.Execution
	if e == nil {
		return nil
	}
	if !workflow.CoordinatorAllows(coordinatorevidence.ExecutionDeadline{
		WrapGrant: d.WrapUpAuthority != nil,
		SameEpoch: e.Epoch == d.Authorization.Epoch,
		Issued:    !e.IssuedAt.IsZero(),
		Deadline:  e.ConfirmBy.After(e.IssuedAt),
	}) {
		return dispatchEvidenceError("execution deadline binding")
	}
	raw, err := tx.Read(d.Input.TaskID, dispatchPath(d.Input.ID, "execution-"+strconv.FormatUint(e.Epoch, 10)))
	if err != nil {
		return err
	}
	var original Dispatch
	decoded := json.Unmarshal([]byte(raw), &original) == nil
	if !workflow.CoordinatorAllows(coordinatorevidence.ExecutionOriginal{
		Decoded:       decoded,
		Authorization: original.Authorization == d.Authorization,
		Input:         reflect.DeepEqual(original.Input, d.Input),
		Execution:     reflect.DeepEqual(original.Execution, e),
	}) {
		return dispatchEvidenceError("execution original mismatch")
	}
	return nil
}
