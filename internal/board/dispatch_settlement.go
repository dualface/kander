package board

import (
	"reflect"
)

type DispatchSettlement struct {
	Authorization ExecutionAuthorization `json:"authorization"`
	Cycle         string                 `json:"cycle"`
	CardRevision  uint64                 `json:"card_revision"`
	Decision      string                 `json:"decision_reference,omitempty"`
	At            string                 `json:"at"`
}

func validateDispatchSettlement(tx *Transaction, d Dispatch) error {
	r := d.Settlement
	if r == nil {
		return nil
	}
	if d.State != DispatchCompleted || r.Authorization != d.Authorization || r.Cycle == "" || d.Cycle != "" && r.Cycle != d.Cycle || r.CardRevision == 0 || r.At == "" {
		return dispatchError(d.Input.ID)
	}
	raw, err := tx.Read(d.Input.TaskID, dispatchPath(d.Input.ID, "settlement"))
	if err != nil {
		return err
	}
	var stored DispatchSettlement
	if DecodeReviewJSON([]byte(raw), &stored) != nil || !reflect.DeepEqual(stored, *r) {
		return dispatchError(d.Input.ID)
	}
	return nil
}
