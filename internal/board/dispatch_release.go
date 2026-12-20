package board

import (
	"encoding/json"
	"reflect"
	"strings"
)

type DispatchTermination struct {
	Authorization ExecutionAuthorization `json:"authorization"`
	State         DispatchState          `json:"state"`
	Revision      uint64                 `json:"revision"`
	Reason        string                 `json:"reason"`
	Decision      string                 `json:"decision_reference,omitempty"`
}

type DispatchRelease struct {
	Termination  DispatchTermination `json:"termination"`
	Cycle        string              `json:"cycle"`
	CardRevision uint64              `json:"card_revision"`
	Decision     string              `json:"decision_reference,omitempty"`
	At           string              `json:"at"`
	Legacy       bool                `json:"legacy,omitempty"`
}

func validateDispatchRelease(tx *Transaction, d Dispatch) error {
	r := d.Release
	if r == nil {
		return nil
	}
	t := r.Termination
	if d.Cycle != "" && r.Cycle != d.Cycle || (d.State != DispatchFailed && d.State != DispatchCancelled) || t.State != d.State || t.Authorization != d.Authorization || t.Reason != d.Reason || r.Cycle == "" || r.CardRevision == 0 || r.At == "" || (!r.Legacy && (t.Revision != d.Revision || t.Decision != r.Decision)) || (r.Legacy && (strings.TrimSpace(r.Decision) == "" || t.Revision+1 != d.Revision)) {
		return dispatchError(d.Input.ID)
	}
	raw, err := tx.Read(d.Input.TaskID, dispatchPath(d.Input.ID, "release"))
	if err != nil {
		return err
	}
	var stored DispatchRelease
	if DecodeReviewJSON([]byte(raw), &stored) != nil || !reflect.DeepEqual(stored, *r) {
		return dispatchError(d.Input.ID)
	}
	if !r.Legacy {
		raw, err = tx.Read(d.Input.TaskID, dispatchPath(d.Input.ID, "termination"))
		if err != nil {
			return err
		}
		var original DispatchTermination
		if DecodeReviewJSON([]byte(raw), &original) != nil || original != t {
			return dispatchError(d.Input.ID)
		}
	}
	return nil
}

func cardReleases(s Snapshot) ([]DispatchRelease, error) {
	body, _ := SectionBody(s.Text, "DISPATCHES")
	var releases []DispatchRelease
	for _, line := range strings.Split(body, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var r DispatchRelease
		if json.Unmarshal([]byte(line), &r) != nil || r.Termination.Authorization.DispatchID == "" {
			return nil, dispatchError(s.Entry.TaskID)
		}
		releases = append(releases, r)
	}
	return releases, nil
}

func verifyCardRelease(tx *Transaction, s Snapshot, r DispatchRelease) error {
	d, err := readDispatch(tx, s.Entry.TaskID, r.Termination.Authorization.DispatchID)
	if err != nil {
		return err
	}
	if d.Release == nil || !reflect.DeepEqual(*d.Release, r) || r.CardRevision > s.Revision {
		return dispatchError(d.Input.ID)
	}
	return nil
}
