package board

import (
	"encoding/json"
	"reflect"
	"strconv"
	"time"
)

type DispatchExecution struct {
	Epoch     uint64              `json:"epoch"`
	IssuedAt  time.Time           `json:"issued_at"`
	ConfirmBy time.Time           `json:"confirm_by"`
	Exit      *WrapUpExitEvidence `json:"exit,omitempty"`
}

func (d Dispatch) AcceptBefore() time.Time {
	if d.WrapUpAuthority != nil {
		return d.WrapUpAuthority.ConfirmBy
	}
	if d.Execution != nil {
		return d.Execution.ConfirmBy
	}
	return d.Input.ConfirmBy
}

func validateDispatchExecution(tx *Transaction, d Dispatch) error {
	e := d.Execution
	if e == nil {
		return nil
	}
	if !(!(d.WrapUpAuthority != nil) && (e.Epoch == d.Authorization.Epoch) && (!e.IssuedAt.IsZero()) && (e.ConfirmBy.After(e.IssuedAt))) {
		return dispatchEvidenceError("execution deadline binding")
	}
	raw, err := tx.Read(d.Input.TaskID, dispatchPath(d.Input.ID, "execution-"+strconv.FormatUint(e.Epoch, 10)))
	if err != nil {
		return err
	}
	var original Dispatch
	decoded := json.Unmarshal([]byte(raw), &original) == nil
	if !((decoded) && (original.Authorization == d.Authorization) && (reflect.DeepEqual(original.Input, d.Input)) && (reflect.DeepEqual(original.Execution, e))) {
		return dispatchEvidenceError("execution original mismatch")
	}
	return nil
}
