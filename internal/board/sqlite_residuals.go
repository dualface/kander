package board

import (
	"encoding/json"
	"slices"
	"time"

	"github.com/dualface/kander/v2/internal/statemachine/completionevidence"
	"github.com/dualface/kander/v2/internal/workflow"
)

type sqliteResidualLedger struct {
	tx      *Tx
	r       *ReadTx
	cards   map[string]*residualCard
	changed map[string]bool
	seq     *residualSeq
	index   *residualIndex
}

func newSQLiteResidualLedger(tx *Tx) *sqliteResidualLedger {
	return &sqliteResidualLedger{tx: tx, r: &tx.ReadTx, cards: map[string]*residualCard{}, changed: map[string]bool{}}
}

func newSQLiteResidualReader(r *ReadTx) *sqliteResidualLedger {
	return &sqliteResidualLedger{r: r, cards: map[string]*residualCard{}}
}

func (l *sqliteResidualLedger) readJSON(name string, out any) (bool, error) {
	b, exists, err := l.r.ReadGroupDocument(ResidualControlGroup, name)
	if err != nil || !exists {
		return exists, err
	}
	if err := json.Unmarshal(b, out); err != nil {
		return true, kanbanError("board.residual_corrupt", name)
	}
	return true, nil
}

func (l *sqliteResidualLedger) putJSON(name string, value any) error {
	b, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	return l.tx.PutGroupDocument(ResidualControlGroup, name, append(b, '\n'))
}

func (l *sqliteResidualLedger) card(id string) (*residualCard, error) {
	if c, ok := l.cards[id]; ok {
		return c, nil
	}
	c := &residualCard{}
	found, err := l.readJSON(residualCardName(id), c)
	if err != nil {
		return nil, err
	}
	if !found {
		c = &residualCard{Schema: residualSchema, TaskID: id, Next: 1, Items: []ResidualItem{}, Triage: []ResidualTriage{}}
	} else if err := checkResidualCardHeader(c, id); err != nil {
		return nil, err
	}
	l.cards[id] = c
	return c, nil
}

func (l *sqliteResidualLedger) existing(id string) (*residualCard, bool, error) {
	if c, ok := l.cards[id]; ok {
		return c, true, nil
	}
	c := &residualCard{}
	found, err := l.readJSON(residualCardName(id), c)
	if err != nil || !found {
		return nil, false, err
	}
	if err := checkResidualCardHeader(c, id); err != nil {
		return nil, false, err
	}
	l.cards[id] = c
	return c, true, nil
}

func (l *sqliteResidualLedger) loadSeq() (*residualSeq, error) {
	if l.seq == nil {
		seq := &residualSeq{Schema: residualSchema}
		found, err := l.readJSON(residualSeqName, seq)
		if err != nil {
			return nil, err
		}
		if err := checkResidualLedgerSchema(found, seq.Schema, residualSeqName); err != nil {
			return nil, err
		}
		l.seq = seq
	}
	return l.seq, nil
}

func (l *sqliteResidualLedger) checkSeqRoom(count int) error {
	if count == 0 {
		return nil
	}
	seq, err := l.loadSeq()
	if err != nil {
		return err
	}
	return checkResidualCounterRoom(seq.Seq, count, residualSeqName)
}

func (l *sqliteResidualLedger) nextSeq() (uint64, error) {
	seq, err := l.loadSeq()
	if err != nil {
		return 0, err
	}
	if err := checkResidualCounter(seq.Seq, residualSeqName); err != nil {
		return 0, err
	}
	seq.Seq++
	return seq.Seq, nil
}

func (l *sqliteResidualLedger) indexed() (*residualIndex, error) {
	if l.index == nil {
		index := &residualIndex{Schema: residualSchema, Tasks: []string{}}
		found, err := l.readJSON(residualIndexName, index)
		if err != nil {
			return nil, err
		}
		if err := checkResidualLedgerSchema(found, index.Schema, residualIndexName); err != nil {
			return nil, err
		}
		l.index = index
	}
	return l.index, nil
}

func (l *sqliteResidualLedger) taskIDs(task string) ([]string, error) {
	if task != "" {
		id, err := NormalizeTaskID(task)
		if err != nil {
			return nil, err
		}
		return []string{id}, nil
	}
	idx, err := l.indexed()
	if err != nil {
		return nil, err
	}
	return slices.Clone(idx.Tasks), nil
}

func (l *sqliteResidualLedger) liveItem(itemID string) (*residualCard, error) {
	task, syntaxOK := residualTaskOf(itemID)
	var c *residualCard
	var cardFound, itemFound, superseded bool
	if syntaxOK {
		var err error
		c, cardFound, err = l.existing(task)
		if err != nil {
			return nil, err
		}
		if cardFound {
			for _, item := range c.Items {
				if item.ItemID == itemID {
					itemFound = true
					superseded = item.Superseded
					break
				}
			}
		}
	}
	if err := admitResidualLiveItem(itemID, syntaxOK, cardFound, itemFound, superseded); err != nil {
		return nil, err
	}
	return c, nil
}

func (l *sqliteResidualLedger) validateTriage(in ResidualTriageInput) (ResidualTriageInput, error) {
	if err := admitResidualTriageState(in.State); err != nil {
		return in, err
	}
	var err error
	if in.Reason, err = residualText("reason", in.Reason, maxResidualField, false); err != nil {
		return in, err
	}
	if in.Evidence, err = residualText("evidence", in.Evidence, maxResidualField, false); err != nil {
		return in, err
	}
	var refCardExists, refDupLive, refLabelValid bool
	switch in.State {
	case "covered", "carded":
		if id, err := NormalizeTaskID(in.Ref); err == nil && id == in.Ref {
			exists, _ := l.r.TaskExists(id)
			refCardExists = exists
		}
	case "duplicate":
		if in.Ref != in.ItemID {
			if _, err := l.liveItem(in.Ref); err == nil {
				refDupLive = true
			}
		}
	case "batched":
		refLabelValid = len(in.Ref) <= maxResidualLabel && residualLabelPattern.MatchString(in.Ref)
	}
	if err := admitResidualTriageRecord(in, refCardExists, refDupLive, refLabelValid); err != nil {
		return in, err
	}
	return in, nil
}

func (l *sqliteResidualLedger) appendTriage(c *residualCard, r ResidualTriage) (ResidualTriage, error) {
	seq, err := l.nextSeq()
	if err != nil {
		return ResidualTriage{}, err
	}
	id, err := operationID()
	if err != nil {
		return ResidualTriage{}, err
	}
	r.RecordID = id
	r.Seq = seq
	c.Triage = append(c.Triage, r)
	l.changed[c.TaskID] = true
	return r, nil
}

func (l *sqliteResidualLedger) flush() error {
	if len(l.changed) == 0 {
		return nil
	}
	index, err := l.indexed()
	if err != nil {
		return err
	}
	grew := false
	for _, id := range sortedMapKeys(l.changed) {
		if !slices.Contains(index.Tasks, id) {
			index.Tasks = append(index.Tasks, id)
			grew = true
		}
		if err := l.putJSON(residualCardName(id), l.cards[id]); err != nil {
			return err
		}
	}
	if grew {
		slices.Sort(index.Tasks)
		if err := l.putJSON(residualIndexName, index); err != nil {
			return err
		}
	}
	if l.seq != nil {
		return l.putJSON(residualSeqName, l.seq)
	}
	return nil
}

func (tx *Tx) RecordResiduals(taskID string, in ResidualRecordInput, now time.Time) ([]ResidualItem, error) {
	id, err := NormalizeTaskID(taskID)
	if err != nil {
		return nil, err
	}
	s, err := tx.Snapshot(id)
	if err != nil {
		return nil, err
	}
	if err := admitResidualRecordState(id, s.Entry.State); err != nil {
		return nil, err
	}
	if err := tx.requireExecutionTx(s, in.Authorization, true); err != nil {
		return nil, err
	}
	grant, err := tx.residualWrapUpGrantTx(s)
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
	l := newSQLiteResidualLedger(tx)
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
			ItemID:     itemID,
			TaskID:     id,
			GroupID:    group,
			Source:     ResidualSource{Kind: ResidualSourceRecord},
			Category:   item.Category,
			Text:       item.Text,
			Impact:     item.Impact,
			Reason:     item.Reason,
			Evidence:   item.Evidence,
			Hint:       item.Hint,
			RecordedBy: recordedBy,
			RecordedAt: stamp,
			Seq:        seq,
		})
	}
	c.Recorded = true
	l.changed[id] = true
	if err := l.flush(); err != nil {
		return nil, err
	}
	return currentResiduals(c), nil
}

func (tx *Tx) residualWrapUpGrantTx(s Snapshot) (bool, error) {
	v := projectDispatch(s, nil)
	if !v.state.Bound {
		return false, nil
	}
	d, err := tx.ReadDispatchFull(s.Entry.TaskID, v.binding.DispatchID)
	if err != nil {
		return false, err
	}
	return projectDispatch(s, &d).state.Grant, nil
}

func (tx *Tx) TriageResiduals(kind string, entries []ResidualTriageInput, author, decision string, now time.Time) ([]ResidualTriage, error) {
	author, decision, err := residualAuthorFor(false, kind, author, decision)
	if err != nil {
		return nil, err
	}
	if err := admitResidualTriageBatch(len(entries)); err != nil {
		return nil, err
	}
	l := newSQLiteResidualLedger(tx)
	type checked struct {
		in   ResidualTriageInput
		card *residualCard
	}
	batch := make([]checked, 0, len(entries))
	for _, in := range entries {
		c, err := l.liveItem(in.ItemID)
		if err != nil {
			return nil, err
		}
		if in, err = l.validateTriage(in); err != nil {
			return nil, err
		}
		batch = append(batch, checked{in: in, card: c})
	}
	if err := l.checkSeqRoom(len(batch)); err != nil {
		return nil, err
	}
	stamp := now.UTC().Format(time.RFC3339Nano)
	out := make([]ResidualTriage, 0, len(batch))
	for _, b := range batch {
		r, err := l.appendTriage(b.card, ResidualTriage{
			ItemID:     b.in.ItemID,
			State:      b.in.State,
			Ref:        b.in.Ref,
			Reason:     b.in.Reason,
			Evidence:   b.in.Evidence,
			Author:     author,
			AuthorKind: kind,
			Decision:   decision,
			RecordedAt: stamp,
		})
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, l.flush()
}

func (tx *Tx) AcceptResidualProposals(kind string, filter ResidualFilter, author, decision string, now time.Time) ([]ResidualTriage, error) {
	author, decision, err := residualAuthorFor(true, kind, author, decision)
	if err != nil {
		return nil, err
	}
	if err := validateResidualCategories(filter.Categories); err != nil {
		return nil, err
	}
	l := newSQLiteResidualLedger(tx)
	tasks, err := l.taskIDs(filter.Task)
	if err != nil {
		return nil, err
	}
	type plannedAccept struct {
		card     *residualCard
		itemID   string
		proposal *ResidualTriage
	}
	var planned []plannedAccept
	for _, id := range tasks {
		c, found, err := l.existing(id)
		if err != nil {
			return nil, err
		}
		if !found {
			continue
		}
		for _, item := range c.Items {
			_, _, proposal := effectiveResidual(item, c.Triage)
			if !selectResidualAcceptItem(filter.Categories, item, proposal != nil) {
				continue
			}
			if _, err := l.validateTriage(ResidualTriageInput{
				ItemID:   item.ItemID,
				State:    proposal.State,
				Ref:      proposal.Ref,
				Reason:   proposal.Reason,
				Evidence: proposal.Evidence,
			}); err != nil {
				return nil, err
			}
			planned = append(planned, plannedAccept{card: c, itemID: item.ItemID, proposal: proposal})
		}
	}
	if err := l.checkSeqRoom(len(planned)); err != nil {
		return nil, err
	}
	stamp := now.UTC().Format(time.RFC3339Nano)
	out := make([]ResidualTriage, 0, len(planned))
	for _, p := range planned {
		r, err := l.appendTriage(p.card, ResidualTriage{
			ItemID:       p.itemID,
			State:        p.proposal.State,
			Ref:          p.proposal.Ref,
			Reason:       p.proposal.Reason,
			Evidence:     p.proposal.Evidence,
			Author:       author,
			AuthorKind:   kind,
			Decision:     decision,
			AcceptedFrom: p.proposal.RecordID,
			RecordedAt:   stamp,
		})
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, l.flush()
}

func (r *ReadTx) ListResiduals(filter ResidualFilter) ([]ResidualView, error) {
	if err := validateResidualFilter(filter); err != nil {
		return nil, err
	}
	l := newSQLiteResidualReader(r)
	tasks, err := l.taskIDs(filter.Task)
	if err != nil {
		return nil, err
	}
	out := []ResidualView{}
	for _, id := range tasks {
		c, found, err := l.existing(id)
		if err != nil {
			return nil, err
		}
		if !found {
			continue
		}
		var taskState, taskTitle string
		if row, ok, err := r.GetTaskRow(id); err == nil && ok {
			taskState = row.Summary.State
			taskTitle = row.Summary.Title
		}
		for _, item := range c.Items {
			state, dec, prop := effectiveResidual(item, c.Triage)
			if !selectResidualListItem(filter, item, state) {
				continue
			}
			out = append(out, ResidualView{
				ResidualItem:   item,
				TaskState:      taskState,
				TaskTitle:      taskTitle,
				EffectiveState: state,
				Decision:       dec,
				Proposal:       prop,
			})
		}
	}
	return out, nil
}

func (r *ReadTx) ReadResidual(itemID string) (ResidualDetail, error) {
	task, ok := residualTaskOf(itemID)
	if !ok {
		return ResidualDetail{}, kanbanError("board.residual_item_not_found", itemID)
	}
	l := newSQLiteResidualReader(r)
	c, found, err := l.existing(task)
	if err != nil {
		return ResidualDetail{}, err
	}
	if !found {
		return ResidualDetail{}, kanbanError("board.residual_item_not_found", itemID)
	}
	var item ResidualItem
	matched := false
	for _, candidate := range c.Items {
		if candidate.ItemID == itemID {
			item = candidate
			matched = true
			break
		}
	}
	if !matched {
		return ResidualDetail{}, kanbanError("board.residual_item_not_found", itemID)
	}
	var taskState, taskTitle string
	if row, ok, err := r.GetTaskRow(task); err == nil && ok {
		taskState = row.Summary.State
		taskTitle = row.Summary.Title
	}
	state, dec, prop := effectiveResidual(item, c.Triage)
	records := []ResidualTriage{}
	for _, rec := range c.Triage {
		if rec.ItemID == itemID {
			records = append(records, rec)
		}
	}
	return ResidualDetail{
		Item: ResidualView{
			ResidualItem:   item,
			TaskState:      taskState,
			TaskTitle:      taskTitle,
			EffectiveState: state,
			Decision:       dec,
			Proposal:       prop,
		},
		Records: records,
	}, nil
}

func (tx *Tx) stageResidualCompletionTx(id, text, activation string) error {
	if activation == "" {
		return nil
	}
	if !validResidualStamp(activation) {
		return kanbanError("board.residual_corrupt", "activation")
	}
	l := newSQLiteResidualLedger(tx)
	if residualGateApplies(MetadataFrom(text, FieldStartedAt), activation) {
		c, found, err := l.existing(id)
		if err != nil {
			return err
		}
		if !workflow.CompletionAllows(completionevidence.ResidualRecord{Found: found, Recorded: c != nil && c.Recorded}) {
			return kanbanError("board.residual_record_required", id)
		}
	}
	if err := tx.snapshotReviewResidualsTx(l, id, TaskGroupFrom(text), tx.now); err != nil {
		return err
	}
	return l.flush()
}

func (tx *Tx) snapshotReviewResidualsTx(l *sqliteResidualLedger, id, group string, now time.Time) error {
	plan, exists, err := tx.readTaskPlanTx(id)
	if err != nil || !exists {
		return err
	}
	var c *residualCard
	stamp := now.UTC().Format(time.RFC3339Nano)
	for _, pb := range plan.Batches {
		b, found, err := tx.LookupReviewBatch(pb.BatchID)
		if err != nil {
			return err
		}
		if !found {
			continue
		}
		runs, err := tx.batchRunsTx(b)
		if err != nil {
			return err
		}
		for _, run := range withoutAbandonedRuns(runs) {
			var ledger dispositionLedger
			found, err := tx.readGroupJSON(reviewControlGroup, ledgerName(run.RunID), &ledger)
			if err != nil {
				return err
			}
			if !found {
				continue
			}
			for _, d := range latestDispositions(ledger) {
				category, keep := ResidualReviewCategory(d)
				if d.TaskID != id || !keep {
					continue
				}
				if c == nil {
					if c, err = l.card(id); err != nil {
						return err
					}
				}
				if residualHasReview(c, d.RunID, d.FindingID) {
					continue
				}
				if err := checkResidualCounter(c.Next, residualCardName(id)); err != nil {
					return err
				}
				seq, err := l.nextSeq()
				if err != nil {
					return err
				}
				itemID, err := nextCardItem(c)
				if err != nil {
					return err
				}
				c.Items = append(c.Items, ResidualItem{
					ItemID:     itemID,
					TaskID:     id,
					GroupID:    group,
					Source:     ResidualSource{Kind: ResidualSourceReview, RunID: d.RunID, FindingID: d.FindingID, RecordID: d.RecordID, DispositionStatus: d.Status},
					Category:   category,
					Text:       d.Original,
					Reason:     d.Basis,
					Evidence:   dispositionPath(d),
					RecordedBy: d.Author,
					RecordedAt: stamp,
					Seq:        seq,
				})
				l.changed[id] = true
			}
		}
	}
	return nil
}
