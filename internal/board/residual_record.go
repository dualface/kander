package board

import (
	"time"
)

// RecordResiduals writes the completion record of a card in working or review.
// Outside a wrap-up grant the record replaces the previous one: its items stay
// readable but are marked superseded. Under a wrap-up grant, which allows only
// append-only records, the items are appended and a card without a record gets
// one. The caller checks that the session holds the card's claim.
func (tx *Transaction) RecordResiduals(id string, in ResidualRecordInput, now time.Time) ([]ResidualItem, error) {
	s, err := tx.Snapshot(id)
	if err != nil {
		return nil, err
	}
	if s.Entry.State != "working" && s.Entry.State != "review" {
		return nil, kanbanError("board.residual_card_state", id, s.Entry.State)
	}
	if err := tx.requireExecution(s, in.Authorization, true); err != nil {
		return nil, err
	}
	grant, err := residualWrapUpGrant(tx, s)
	if err != nil {
		return nil, err
	}
	switch {
	case in.None && len(in.Items) > 0:
		return nil, kanbanError("board.residual_none_with_items")
	case !in.None && len(in.Items) == 0:
		return nil, kanbanError("board.residual_items_required")
	case len(in.Items) > maxResidualItems:
		return nil, kanbanError("board.residual_too_many_items", maxResidualItems)
	}
	recordedBy, err := personField("recorded_by", in.RecordedBy)
	if err != nil {
		return nil, err
	}
	items := make([]ResidualInput, 0, len(in.Items))
	for _, item := range in.Items {
		valid, err := validateResidualInput(item)
		if err != nil {
			return nil, err
		}
		items = append(items, valid)
	}
	l := newResidualLedger(tx)
	c, err := l.card(id)
	if err != nil {
		return nil, err
	}
	if !grant {
		for i := range c.Items {
			if c.Items[i].Source.Kind == ResidualSourceRecord {
				c.Items[i].Superseded = true
			}
		}
	}
	group := TaskGroupFrom(s.Text)
	stamp := now.UTC().Format(time.RFC3339Nano)
	for _, item := range items {
		seq, err := l.nextSeq()
		if err != nil {
			return nil, err
		}
		c.Items = append(c.Items, ResidualItem{
			ItemID: residualItemID(id, c.Next), TaskID: id, GroupID: group, Source: ResidualSource{Kind: ResidualSourceRecord},
			Category: item.Category, Text: item.Text, Impact: item.Impact, Reason: item.Reason, Evidence: item.Evidence, Hint: item.Hint,
			RecordedBy: recordedBy, RecordedAt: stamp, Seq: seq,
		})
		c.Next++
	}
	c.Recorded = true
	l.touch(id)
	if err := l.flush(); err != nil {
		return nil, err
	}
	return currentResiduals(c), nil
}

// residualWrapUpGrant reports whether the card's current dispatch binding holds
// a wrap-up grant, the authority under which only append-only records are
// written (dispatch_wrapup.go).
func residualWrapUpGrant(tx *Transaction, s Snapshot) (bool, error) {
	v := projectDispatch(s, nil)
	if !v.state.Bound {
		return false, nil
	}
	d, err := readDispatch(tx, s.Entry.TaskID, v.binding.DispatchID)
	if err != nil {
		return false, err
	}
	return projectDispatch(s, &d).state.Grant, nil
}

// currentResiduals returns the items of a card that no later record replaced.
func currentResiduals(c *residualCard) []ResidualItem {
	out := []ResidualItem{}
	for _, item := range c.Items {
		if !item.Superseded {
			out = append(out, item)
		}
	}
	return out
}
