package board

import (
	"regexp"
	"slices"
	"strings"
	"time"
)

var residualLabelPattern = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// ValidResidualAuthorKind reports whether kind is a triage author kind.
func ValidResidualAuthorKind(kind string) bool {
	return admitResidualTriageAuthorKind(false, kind) == nil
}

// residualAuthor validates the author and the decision reference of a batch
// through the residualledger kernel: a leader record needs a decision
// reference, the other kinds take none, and acceptMode refuses agent records.
func residualAuthorFor(acceptMode bool, kind, author, decision string) (string, string, error) {
	if err := admitResidualTriageAuthorKind(acceptMode, kind); err != nil {
		return "", "", err
	}
	author, err := personField("author", author)
	if err != nil {
		return "", "", err
	}
	decisionNonblank := strings.TrimSpace(decision) != ""
	decisionValid := false
	cleanDecision := ""
	if kind == ResidualAuthorLeader {
		cleanDecision, err = residualText("decision", decision, maxResidualField, true)
		decisionValid = err == nil
	}
	if err := admitResidualTriageAuthor(acceptMode, kind, author != "", decisionValid, decisionNonblank); err != nil {
		return "", "", err
	}
	return author, cleanDecision, nil
}

// TriageResiduals appends one batch of triage records of one author kind. The
// whole batch is refused when one record breaks a rule; nothing is written then.
func (tx *Transaction) TriageResiduals(kind string, entries []ResidualTriageInput, author, decision string, now time.Time) ([]ResidualTriage, error) {
	author, decision, err := residualAuthorFor(false, kind, author, decision)
	if err != nil {
		return nil, err
	}
	if err := admitResidualTriageBatch(len(entries)); err != nil {
		return nil, err
	}
	l := newResidualLedger(tx)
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
			ItemID: b.in.ItemID, State: b.in.State, Ref: b.in.Ref, Reason: b.in.Reason, Evidence: b.in.Evidence,
			Author: author, AuthorKind: kind, Decision: decision, RecordedAt: stamp,
		})
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, l.flush()
}

// AcceptResidualProposals appends, for every item whose pending proposal is
// newer than its latest decision, a decision with the proposal's state,
// reference and reason. Categories and Task of the filter narrow the items;
// the other filter fields are ignored.
func (tx *Transaction) AcceptResidualProposals(kind string, filter ResidualFilter, author, decision string, now time.Time) ([]ResidualTriage, error) {
	author, decision, err := residualAuthorFor(true, kind, author, decision)
	if err != nil {
		return nil, err
	}
	if err := validateResidualCategories(filter.Categories); err != nil {
		return nil, err
	}
	l := newResidualLedger(tx)
	tasks, err := l.taskIDs(filter.Task)
	if err != nil {
		return nil, err
	}
	type plannedAccept struct {
		card     *residualCard
		itemID   string
		proposal *ResidualTriage
	}
	planned := []plannedAccept{}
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
			// A proposal was valid when it was written, but its reference may
			// have changed since, for example a duplicate's item replaced by a
			// later completion record. Check it again as a decision written
			// now would be; one stale proposal refuses the whole batch.
			if _, err := l.validateTriage(ResidualTriageInput{ItemID: item.ItemID, State: proposal.State, Ref: proposal.Ref, Reason: proposal.Reason, Evidence: proposal.Evidence}); err != nil {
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
			ItemID: p.itemID, State: p.proposal.State, Ref: p.proposal.Ref, Reason: p.proposal.Reason, Evidence: p.proposal.Evidence,
			Author: author, AuthorKind: kind, Decision: decision, AcceptedFrom: p.proposal.RecordID, RecordedAt: stamp,
		})
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, l.flush()
}

// liveItem returns the card file of an item that exists and was not replaced.
func (l *residualLedger) liveItem(itemID string) (*residualCard, error) {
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

// validateTriage checks one record against the rules of its state through the
// residualledger kernel.
func (l *residualLedger) validateTriage(in ResidualTriageInput) (ResidualTriageInput, error) {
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
			b, _ := scanTargetsOnce(l.tx.root, []string{id})
			if _, err := Locate(b, id); err == nil {
				refCardExists = true
			}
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

func (l *residualLedger) appendTriage(c *residualCard, r ResidualTriage) (ResidualTriage, error) {
	seq, err := l.nextSeq()
	if err != nil {
		return r, err
	}
	id, err := operationID()
	if err != nil {
		return r, err
	}
	r.RecordID, r.Seq = id, seq
	c.Triage = append(c.Triage, r)
	l.touch(c.TaskID)
	return r, nil
}

// taskIDs returns the cards of the ledger, or only task when it is given.
func (l *residualLedger) taskIDs(task string) ([]string, error) {
	if task != "" {
		id, err := NormalizeTaskID(task)
		if err != nil {
			return nil, err
		}
		return []string{id}, nil
	}
	index, err := l.indexed()
	if err != nil {
		return nil, err
	}
	return slices.Clone(index.Tasks), nil
}

func validateResidualCategories(categories []string) error {
	for _, c := range categories {
		if err := admitResidualAnyCategory(c); err != nil {
			return err
		}
	}
	return nil
}

func validateResidualFilter(f ResidualFilter) error {
	taskValid := true
	if f.Task != "" {
		id, err := NormalizeTaskID(f.Task)
		taskValid = err == nil && id == f.Task
	}
	groupValid := f.Group == "" || taskGroupRe.MatchString(f.Group)
	categoriesValid := true
	badCategory := ""
	for _, c := range f.Categories {
		if admitResidualAnyCategory(c) != nil {
			categoriesValid = false
			badCategory = c
			break
		}
	}
	return admitResidualListFilter(f, taskValid, groupValid, categoriesValid, badCategory)
}

// residualSelected applies a listing filter to one item via the residualledger
// kernel.
func residualSelected(f ResidualFilter, item ResidualItem, state string) bool {
	return selectResidualListItem(f, item, state)
}

// ListResiduals returns the items a filter selects, ordered by card and write
// order, with the state of each card.
func ListResiduals(root string, f ResidualFilter) ([]ResidualView, error) {
	if err := validateResidualFilter(f); err != nil {
		return nil, err
	}
	out := []ResidualView{}
	err := WithTransaction(root, LockScope{Groups: []string{ResidualControlGroup}, ReadOnly: true}, func(tx *Transaction) error {
		l := newResidualLedger(tx)
		tasks, err := l.taskIDs(f.Task)
		if err != nil {
			return err
		}
		cards := residualTaskCards(root, tasks)
		for _, id := range tasks {
			c, found, err := l.existing(id)
			if err != nil {
				return err
			}
			if !found {
				continue
			}
			for _, item := range c.Items {
				state, decision, proposal := effectiveResidual(item, c.Triage)
				if !residualSelected(f, item, state) {
					continue
				}
				out = append(out, ResidualView{ResidualItem: item, TaskState: cards[id].state, TaskTitle: cards[id].title, EffectiveState: state, Decision: decision, Proposal: proposal})
			}
		}
		return nil
	})
	return out, err
}

// ReadResidual returns one item, including a replaced one, with every triage
// record of it in write order.
func ReadResidual(root, itemID string) (ResidualDetail, error) {
	var detail ResidualDetail
	task, ok := residualTaskOf(itemID)
	if !ok {
		return detail, kanbanError("board.residual_item_unknown", itemID)
	}
	err := WithTransaction(root, LockScope{Groups: []string{ResidualControlGroup}, ReadOnly: true}, func(tx *Transaction) error {
		c, found, err := newResidualLedger(tx).existing(task)
		if err != nil {
			return err
		}
		if !found {
			return kanbanError("board.residual_item_unknown", itemID)
		}
		for _, item := range c.Items {
			if item.ItemID != itemID {
				continue
			}
			state, decision, proposal := effectiveResidual(item, c.Triage)
			card := residualTaskCards(root, []string{task})[task]
			detail.Item = ResidualView{ResidualItem: item, TaskState: card.state, TaskTitle: card.title, EffectiveState: state, Decision: decision, Proposal: proposal}
			detail.Records = []ResidualTriage{}
			for _, r := range c.Triage {
				if r.ItemID == itemID {
					detail.Records = append(detail.Records, r)
				}
			}
			slices.SortFunc(detail.Records, func(a, b ResidualTriage) int { return compareSeq(a.Seq, b.Seq) })
			return nil
		}
		return kanbanError("board.residual_item_unknown", itemID)
	})
	return detail, err
}

type residualTaskCard struct{ state, title string }

// residualTaskCards reads the board state and title of each card. A card that
// is no longer on the board, such as one cleaned out of trash, has neither.
func residualTaskCards(root string, tasks []string) map[string]residualTaskCard {
	cards := map[string]residualTaskCard{}
	if len(tasks) == 0 {
		return cards
	}
	b, _ := scanTargetsOnce(root, tasks)
	for _, id := range tasks {
		e, err := Locate(b, id)
		if err != nil {
			continue
		}
		card := residualTaskCard{state: e.State}
		if text, _, err := readCardTextLegacy(e); err == nil {
			card.title = TitleFrom(text)
		}
		cards[id] = card
	}
	return cards
}

func compareSeq(a, b uint64) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}
