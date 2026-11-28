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
	return kind == ResidualAuthorAgent || kind == ResidualAuthorHuman || kind == ResidualAuthorLeader
}

// residualAuthor validates the author and the decision reference of a batch:
// a leader record needs a decision reference, the other kinds take none.
func residualAuthor(kind, author, decision string) (string, string, error) {
	if !ValidResidualAuthorKind(kind) {
		return "", "", kanbanError("board.residual_author_kind_invalid", kind)
	}
	author, err := personField("author", author)
	if err != nil {
		return "", "", err
	}
	if author == "" {
		return "", "", kanbanError("board.residual_author_required")
	}
	if kind == ResidualAuthorLeader {
		if decision, err = residualText("decision", decision, maxResidualField, true); err != nil {
			return "", "", kanbanError("board.residual_decision_required")
		}
		return author, decision, nil
	}
	if strings.TrimSpace(decision) != "" {
		return "", "", kanbanError("board.residual_decision_unexpected", kind)
	}
	return author, "", nil
}

// TriageResiduals appends one batch of triage records of one author kind. The
// whole batch is refused when one record breaks a rule; nothing is written then.
func (tx *Transaction) TriageResiduals(kind string, entries []ResidualTriageInput, author, decision string, now time.Time) ([]ResidualTriage, error) {
	author, decision, err := residualAuthor(kind, author, decision)
	if err != nil {
		return nil, err
	}
	if len(entries) == 0 {
		return nil, kanbanError("board.residual_triage_empty")
	}
	if len(entries) > maxResidualTriage {
		return nil, kanbanError("board.residual_triage_too_many", maxResidualTriage)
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
	if kind == ResidualAuthorAgent {
		return nil, kanbanError("board.residual_author_kind_invalid", kind)
	}
	author, decision, err := residualAuthor(kind, author, decision)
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
	stamp := now.UTC().Format(time.RFC3339Nano)
	out := []ResidualTriage{}
	for _, id := range tasks {
		c, found, err := l.existing(id)
		if err != nil {
			return nil, err
		}
		if !found {
			continue
		}
		for _, item := range c.Items {
			if item.Superseded || len(filter.Categories) > 0 && !slices.Contains(filter.Categories, item.Category) {
				continue
			}
			_, _, proposal := effectiveResidual(item, c.Triage)
			if proposal == nil {
				continue
			}
			// A proposal was valid when it was written, but its reference may
			// have changed since, for example a duplicate's item replaced by a
			// later completion record. Check it again as a decision written
			// now would be; one stale proposal refuses the whole batch.
			if _, err := l.validateTriage(ResidualTriageInput{ItemID: item.ItemID, State: proposal.State, Ref: proposal.Ref, Reason: proposal.Reason, Evidence: proposal.Evidence}); err != nil {
				return nil, err
			}
			r, err := l.appendTriage(c, ResidualTriage{
				ItemID: item.ItemID, State: proposal.State, Ref: proposal.Ref, Reason: proposal.Reason, Evidence: proposal.Evidence,
				Author: author, AuthorKind: kind, Decision: decision, AcceptedFrom: proposal.RecordID, RecordedAt: stamp,
			})
			if err != nil {
				return nil, err
			}
			out = append(out, r)
		}
	}
	return out, l.flush()
}

// liveItem returns the card file of an item that exists and was not replaced.
func (l *residualLedger) liveItem(itemID string) (*residualCard, error) {
	task, ok := residualTaskOf(itemID)
	if !ok {
		return nil, kanbanError("board.residual_item_unknown", itemID)
	}
	c, found, err := l.existing(task)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, kanbanError("board.residual_item_unknown", itemID)
	}
	for _, item := range c.Items {
		if item.ItemID == itemID {
			if item.Superseded {
				return nil, kanbanError("board.residual_item_superseded", itemID)
			}
			return c, nil
		}
	}
	return nil, kanbanError("board.residual_item_unknown", itemID)
}

// validateTriage checks one record against the rules of its state.
func (l *residualLedger) validateTriage(in ResidualTriageInput) (ResidualTriageInput, error) {
	if !slices.Contains(residualStates, in.State) {
		return in, kanbanError("board.residual_state_invalid", in.State, strings.Join(residualStates, ", "))
	}
	var err error
	if in.Reason, err = residualText("reason", in.Reason, maxResidualField, false); err != nil {
		return in, err
	}
	if in.Evidence, err = residualText("evidence", in.Evidence, maxResidualField, false); err != nil {
		return in, err
	}
	refInvalid := func() (ResidualTriageInput, error) {
		return in, kanbanError("board.residual_ref_invalid", in.ItemID, in.State, in.Ref)
	}
	switch in.State {
	case "covered", "carded":
		id, err := NormalizeTaskID(in.Ref)
		if err != nil || id != in.Ref {
			return refInvalid()
		}
		b, _ := scanTargetsOnce(l.tx.root, []string{id})
		if _, err := Locate(b, id); err != nil {
			return refInvalid()
		}
	case "duplicate":
		if in.Ref == in.ItemID {
			return refInvalid()
		}
		if _, err := l.liveItem(in.Ref); err != nil {
			return refInvalid()
		}
	case "batched":
		if len(in.Ref) > maxResidualLabel || !residualLabelPattern.MatchString(in.Ref) {
			return refInvalid()
		}
	default:
		if in.Ref != "" {
			return refInvalid()
		}
		if in.State == "no-action" && strings.TrimSpace(in.Reason) == "" {
			return in, kanbanError("board.residual_reason_required", in.ItemID)
		}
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
	known := ResidualCategories()
	for _, c := range categories {
		if !slices.Contains(known, c) {
			return kanbanError("board.residual_category_invalid", c, strings.Join(known, ", "))
		}
	}
	return nil
}

func validateResidualFilter(f ResidualFilter) error {
	switch f.State {
	case "", ResidualStateOpen, "decided", "all":
	default:
		return kanbanError("board.residual_filter_invalid", "state", f.State)
	}
	switch f.Source {
	case "", ResidualSourceRecord, ResidualSourceReview:
	default:
		return kanbanError("board.residual_filter_invalid", "source", f.Source)
	}
	if f.Task != "" {
		if id, err := NormalizeTaskID(f.Task); err != nil || id != f.Task {
			return kanbanError("board.residual_filter_invalid", "task", f.Task)
		}
	}
	if f.Group != "" && !taskGroupRe.MatchString(f.Group) {
		return kanbanError("board.residual_filter_invalid", "group", f.Group)
	}
	return validateResidualCategories(f.Categories)
}

// residualSelected applies a listing filter to one item.
func residualSelected(f ResidualFilter, item ResidualItem, state string) bool {
	switch {
	case item.Superseded:
		return false
	case f.Task != "" && item.TaskID != f.Task, f.Group != "" && item.GroupID != f.Group:
		return false
	case f.Source != "" && item.Source.Kind != f.Source:
		return false
	case len(f.Categories) > 0 && !slices.Contains(f.Categories, item.Category):
		return false
	case item.Category == ResidualCategoryReviewDeferred && !f.IncludeDeferred && !slices.Contains(f.Categories, ResidualCategoryReviewDeferred):
		return false
	}
	switch f.State {
	case "", ResidualStateOpen:
		return state == ResidualStateOpen
	case "decided":
		return state != ResidualStateOpen
	}
	return true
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
