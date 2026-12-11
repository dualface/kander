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
	if err := admitResidualRecordState(id, s.Entry.State); err != nil {
		return nil, err
	}
	if err := tx.requireExecution(s, in.Authorization, true); err != nil {
		return nil, err
	}
	grant, err := residualWrapUpGrant(tx, s)
	if err != nil {
		return nil, err
	}
	if err := admitResidualRecordShape(in.None, len(in.Items)); err != nil {
		return nil, err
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
	if err := checkResidualCounterRoom(c.Next, len(items), residualCardName(id)); err != nil {
		return nil, err
	}
	if err := l.checkSeqRoom(len(items)); err != nil {
		return nil, err
	}
	for i := range c.Items {
		if residualShouldSupersede(grant, c.Items[i].Source.Kind) {
			c.Items[i].Superseded = true
		}
	}
	group := TaskGroupFrom(s.Text)
	stamp := now.UTC().Format(time.RFC3339Nano)
	for _, item := range items {
		seq, err := l.nextSeq()
		if err != nil {
			return nil, err
		}
		itemID, err := nextCardItem(c)
		if err != nil {
			return nil, err
		}
		c.Items = append(c.Items, ResidualItem{
			ItemID: itemID, TaskID: id, GroupID: group, Source: ResidualSource{Kind: ResidualSourceRecord},
			Category: item.Category, Text: item.Text, Impact: item.Impact, Reason: item.Reason, Evidence: item.Evidence, Hint: item.Hint,
			RecordedBy: recordedBy, RecordedAt: stamp, Seq: seq,
		})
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
