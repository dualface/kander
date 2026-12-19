package board

import (
	"reflect"
	"slices"
	"strings"

	"github.com/dualface/kander/v2/internal/statemachine/cardlifecycle"
)

var kernelColumns = [cardlifecycle.ColumnCount]string{
	cardlifecycle.ColumnBacklog: "backlog", cardlifecycle.ColumnTodo: "todo", cardlifecycle.ColumnWorking: "working",
	cardlifecycle.ColumnReview: "review", cardlifecycle.ColumnDone: "done", cardlifecycle.ColumnArchived: "archived",
	cardlifecycle.ColumnTrash: "trash", cardlifecycle.ColumnHandedOff: "handed_off",
}

func kernelColumn(state string) (cardlifecycle.Column, bool) {
	at := slices.Index(kernelColumns[:], state)
	return cardlifecycle.Column(at), at >= 0
}

func lifecycleParams(s cardlifecycle.State) cardlifecycle.Params {
	return cardlifecycle.Params{MaxDecision: uint32(s.Decisions + 1)}
}

func lifecycleStep(s cardlifecycle.State, e cardlifecycle.Event) (cardlifecycle.State, bool) {
	return cardlifecycle.Step(s, e, lifecycleParams(s))
}

func columnState(state string) (cardlifecycle.State, bool) {
	c, ok := kernelColumn(state)
	return cardlifecycle.State{Column: c, Frozen: c != cardlifecycle.ColumnBacklog}, ok
}

func allowedMove(from, to string) bool {
	s, ok := columnState(from)
	target, known := kernelColumn(to)
	if !ok || !known {
		return false
	}
	_, accepted := lifecycleStep(s, cardlifecycle.Move{To: target})
	return accepted
}

func allowedDispatchMove(from string, authorized bool) bool {
	s, ok := columnState(from)
	if !ok {
		return false
	}
	_, accepted := lifecycleStep(s, cardlifecycle.DispatchMove{Authorized: authorized})
	return accepted
}

func contractDecisionCount(text string) uint64 {
	body, _ := SectionBody(text, "CONTRACT_DECISIONS")
	return uint64(strings.Count(body, "```json"))
}

func projectCard(tx *Transaction, s Snapshot) (cardlifecycle.State, error) {
	c, ok := kernelColumn(s.Entry.State)
	if !ok {
		return cardlifecycle.State{}, kanbanError("board.transaction_invalid", s.Entry.State)
	}
	version, err := tx.readVersionRecord(s.Entry.TaskID)
	if err != nil {
		return cardlifecycle.State{}, err
	}
	excluded, err := memberExcluded(tx, s.Entry.TaskID)
	if err != nil {
		return cardlifecycle.State{}, err
	}
	return cardlifecycle.State{
		Column: c, Frozen: c != cardlifecycle.ColumnBacklog || version.ContractFrozen,
		Decisions: contractDecisionCount(s.Text), Excluded: excluded,
	}, nil
}

func contractChange(before, after map[string]string) cardlifecycle.Change {
	if reflect.DeepEqual(before, after) {
		return cardlifecycle.ChangeNone
	}
	untick := func(fields map[string]string) map[string]string {
		out := make(map[string]string, len(fields))
		for name, value := range fields {
			if name == SectionAcceptanceCriteria {
				value = acceptanceTickRe.ReplaceAllString(value, "- [ ] ")
			}
			out[name] = value
		}
		return out
	}
	if reflect.DeepEqual(untick(before), untick(after)) {
		return cardlifecycle.ChangeTicks
	}
	return cardlifecycle.ChangeOther
}

func updateState(state, text string) (cardlifecycle.State, bool) {
	if state == "frozen" {
		return cardlifecycle.State{Column: cardlifecycle.ColumnBacklog, Frozen: true, Decisions: contractDecisionCount(text)}, true
	}
	s, ok := columnState(state)
	s.Decisions = contractDecisionCount(text)
	return s, ok
}
