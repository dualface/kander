package issue

import (
	"regexp"
	"sort"
	"strings"

	"github.com/dualface/kander/v2/internal/board"
	assessment "github.com/dualface/kander/v2/internal/statemachine/issueassessment"
)

var sourceIssueLine = regexp.MustCompile(`^SOURCE_ISSUE: (\S+) \(anchor: ([a-z0-9-]+)\)$`)

type WorkCard struct {
	TaskID         string `json:"task_id"`
	State          string `json:"state"`
	Result         string `json:"result,omitempty"`
	HandoffOutcome string `json:"handoff_outcome,omitempty"`
	completion     *board.HandoffCompletion
}

func (c WorkCard) Complete() bool {
	if c.HandoffOutcome != "" && c.HandoffOutcome != "delivered" && c.HandoffOutcome != "no_delivery" {
		return false
	}
	return assessmentAccepts(assessment.Complete{Done: c.State == "done" || c.State == "handed_off" && c.HandoffOutcome != "", Archived: c.State == "archived", Completed: c.Result == "completed"})
}

func (c WorkCard) Withdrawn() bool {
	return assessmentAccepts(assessment.Withdrawn{Trash: c.State == "trash", Archived: c.State == "archived", Completed: c.Result == "completed"})
}

type WorkSet struct {
	SourceKey string     `json:"source_key"`
	Anchor    WorkCard   `json:"anchor"`
	Siblings  []WorkCard `json:"siblings"`
	Excluded  []WorkCard `json:"excluded"`
}

func (w WorkSet) Members() []WorkCard {
	return append([]WorkCard{w.Anchor}, w.Siblings...)
}

func (w WorkSet) Pending() []string {
	var pending []string
	for _, card := range w.Members() {
		if !card.Complete() {
			pending = append(pending, card.TaskID)
		}
	}
	return pending
}

func (w WorkSet) Ready() bool { return len(w.Pending()) == 0 }

func (w WorkSet) Progress() (done, total int) {
	members := w.Members()
	return len(members) - len(w.Pending()), len(members)
}

func (w WorkSet) Contains(taskID string) bool {
	for _, card := range append(w.Members(), w.Excluded...) {
		if card.TaskID == taskID {
			return true
		}
	}
	return false
}

func sourceIssueRefs(text string) [][2]string {
	discussion, ok := board.SectionBody(text, "DISCUSSION")
	if !ok {
		return nil
	}
	var refs [][2]string
	for _, line := range strings.Split(discussion, "\n") {
		line = strings.TrimSpace(line)
		line = strings.TrimPrefix(line, "- ")
		if match := sourceIssueLine.FindStringSubmatch(line); match != nil {
			refs = append(refs, [2]string{match[1], match[2]})
		}
	}
	return refs
}

func workCardOf(entry board.Entry, text string) WorkCard {
	return WorkCard{TaskID: entry.TaskID, State: entry.State, Result: strings.TrimSpace(board.MetadataFrom(text, board.FieldResult))}
}

func workSetsFrom(r *board.ReadTx, view board.Board, index Index) (map[string]WorkSet, error) {
	outcomes, err := r.HandoffOutcomes()
	if err != nil {
		return nil, err
	}
	resolve := func(id, text string) WorkCard {
		card := workCardOf(view.Entries[id], text)
		card.HandoffOutcome = outcomes[id].Status
		card.completion = outcomes[id].Completion
		return card
	}
	sets := make(map[string]WorkSet, len(index))
	anchors := make(map[string]struct{}, len(index))
	for key, local := range index {
		anchors[local.TaskID] = struct{}{}
		anchor := WorkCard{TaskID: local.TaskID, State: local.State}
		if text, err := view.Document(local.TaskID); err == nil {
			anchor = resolve(local.TaskID, text)
		}
		sets[key] = WorkSet{SourceKey: key, Anchor: anchor}
	}
	for _, id := range sortedTaskIDs(view) {
		if _, isAnchor := anchors[id]; isAnchor {
			continue
		}
		text, err := view.Document(id)
		if err != nil {
			continue
		}
		card := resolve(id, text)
		for _, ref := range sourceIssueRefs(text) {
			set, ok := sets[ref[0]]
			if !assessmentAccepts(assessment.SiblingInclusion{
				KnownSource: ok, AnchorMatch: ok && set.Anchor.TaskID == ref[1], AlreadyIncluded: ok && set.Contains(id),
			}) {
				continue
			}
			if card.Withdrawn() {
				set.Excluded = append(set.Excluded, card)
			} else {
				set.Siblings = append(set.Siblings, card)
			}
			sets[ref[0]] = set
		}
	}
	for key, set := range sets {
		sort.Slice(set.Siblings, func(i, j int) bool { return set.Siblings[i].TaskID < set.Siblings[j].TaskID })
		sort.Slice(set.Excluded, func(i, j int) bool { return set.Excluded[i].TaskID < set.Excluded[j].TaskID })
		sets[key] = set
	}
	return sets, nil
}
