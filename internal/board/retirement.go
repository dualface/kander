package board

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
)

type RetirementBlocker struct {
	Reason    string `json:"reason"`
	TaskID    string `json:"task_id,omitempty"`
	GroupID   string `json:"group_id,omitempty"`
	Reference string `json:"reference,omitempty"`
	State     string `json:"state,omitempty"`
}

type LegacyCard struct {
	TaskID        string        `json:"task_id"`
	State         string        `json:"state"`
	GroupID       string        `json:"group_id,omitempty"`
	Prerequisites []string      `json:"prerequisites,omitempty"`
	Reviews       []ReviewIndex `json:"reviews,omitempty"`
	Pruned        []string      `json:"pruned_runs,omitempty"`
	Compacted     []string      `json:"compacted_runs,omitempty"`
}

type RetirementView struct {
	Blockers []RetirementBlocker `json:"blockers"`
	History  []LegacyCard        `json:"history,omitempty"`
	Groups   map[string]string   `json:"-"`
}

func groupRelations(id, text string) (string, []string, error) {
	if len(FieldLineRe(FieldTaskGroup).FindAllStringIndex(CardHeader(text), 2)) > 1 {
		return "", nil, fmt.Errorf("%s: duplicate TASK_GROUP", id)
	}
	group := TaskGroupFrom(text)
	if group != "" && !ValidTaskGroup(group) {
		return "", nil, fmt.Errorf("%s: invalid TASK_GROUP", id)
	}
	refs, err := PrerequisiteIDsFrom(text, id)
	if err != nil {
		discussion, _ := SectionBody(text, SectionDiscussion)
		if strings.Contains(discussion, "-group") {
			return "", nil, fmt.Errorf("%s: invalid PREREQUISITES", id)
		}
		return group, nil, nil
	}
	return group, refs, nil
}

func (tx *Tx) CheckRetiredWrites() error {
	for _, id := range sortedMapKeys(tx.contentTasks) {
		if _, found, err := tx.GetTaskRow(id); err != nil {
			return err
		} else if !found {
			continue
		}
		s, err := tx.Snapshot(id)
		if err != nil {
			return err
		}
		if s.Entry.State == "archived" || s.Entry.State == "trash" {
			continue
		}
		if err := CheckLegacyGroupCard(id, s.Text); err != nil {
			return fmt.Errorf("%s: %w", id, err)
		}
	}
	return nil
}

func (r *ReadTx) RetirementView(cutover bool) (RetirementView, error) {
	view := RetirementView{Blockers: []RetirementBlocker{}, Groups: map[string]string{}}
	if cutover {
		pending, err := queryRows(r, scanString, `SELECT operation FROM receipts WHERE status != 'done' ORDER BY receipt_key`)
		if err != nil {
			return view, err
		}
		for _, op := range pending {
			view.add("operation", "", "", op, "pending")
		}
	}
	b, err := r.BoardView()
	if err != nil {
		return view, err
	}
	var outcomes map[string]ChainOutcome
	if cutover {
		outcomes, err = r.HandoffOutcomes()
		if err != nil {
			return view, err
		}
	}
	err = r.runBoardReadTx(func(tx *Transaction) error {
		for _, id := range slices.Sorted(maps.Keys(b.Entries)) {
			text, err := b.Document(id)
			if err != nil {
				return fmt.Errorf("%s: unreadable spec.md", id)
			}
			group, refs, err := groupRelations(id, text)
			if err != nil {
				return err
			}
			state := b.Entries[id].State
			terminal := state == "done" || state == "archived" || state == "trash"
			view.Groups[id] = group
			if !terminal {
				if binding := MetadataFrom(text, "DISPATCH_ID"); binding != "" {
					view.add("dispatch_binding", id, group, binding, state)
				}
				if group != "" {
					view.add("group_member", id, group, "TASK_GROUP", state)
				} else if cutover && (state == "working" || state == "review" || state == "handed_off" && outcomes[id].Completion == nil) {
					view.add("execution", id, "", "", state)
				}
				for _, ref := range refs {
					if ValidTaskGroup(ref) {
						view.add("group_dependency", id, ref, "PREREQUISITES", state)
					}
				}
			}
			legacy := group != "" || slices.ContainsFunc(refs, ValidTaskGroup)
			if terminal && legacy {
				card := LegacyCard{TaskID: id, State: state, GroupID: group, Prerequisites: refs}
				if err := card.readReviews(tx, text); err != nil {
					return fmt.Errorf("%s: %w", id, err)
				}
				view.History = append(view.History, card)
			}
			if err := view.checkWork(tx, id, group, terminal, cutover); err != nil {
				return fmt.Errorf("%s: %w", id, err)
			}
		}
		if err := view.checkRuns(tx, cutover); err != nil {
			return err
		}
		return view.checkCheckpoints(tx, b)
	})
	return view, err
}

func (v *RetirementView) add(reason, task, group, ref, state string) {
	v.Blockers = append(v.Blockers, RetirementBlocker{Reason: reason, TaskID: task, GroupID: group, Reference: ref, State: state})
}

func (c *LegacyCard) readReviews(tx *Transaction, text string) error {
	receipt, err := tx.readPruneReceiptTx(c.TaskID)
	if err != nil {
		return err
	}
	c.Pruned = receipt.Runs
	c.Reviews, err = ParseReviewIndexes(text)
	if err != nil {
		return err
	}
	for _, idx := range c.Reviews {
		if slices.Contains(c.Pruned, idx.RunID) {
			continue
		}
		compacted, err := tx.sqliteRead.ReviewRunCompacted(idx.RunID)
		if err != nil {
			return err
		}
		if compacted {
			c.Compacted = append(c.Compacted, idx.RunID)
		}
		if err := tx.sqliteRead.ReviewPublicationComplete(idx.RunID); err != nil {
			return fmt.Errorf("review %s: %w", idx.RunID, err)
		}
	}
	return nil
}

func (v *RetirementView) checkWork(tx *Transaction, id, group string, terminal, cutover bool) error {
	r := tx.sqliteRead
	docs, err := r.ListDocumentsWithPrefix(id, "dispatches/")
	if err != nil {
		return err
	}
	if len(docs) > 0 {
		s, err := r.Snapshot(id)
		if err != nil {
			return err
		}
		rounds, err := dispatchRounds(tx, s)
		if err != nil {
			return err
		}
		for _, d := range rounds {
			if DispatchInProgress(d.State) {
				v.add("dispatch", id, group, d.Input.ID, string(d.State))
			}
		}
	}
	if group == "" && !cutover {
		return nil
	}
	if !terminal {
		record, found, err := r.CurrentExecutionFull(id)
		if err != nil {
			return err
		}
		if found && record.StartUnfinished() {
			v.add("start_unconfirmed", id, group, record.ID, record.Status)
		}
	}
	plan, found, err := readTaskPlan(tx, id)
	if err != nil || !found {
		return err
	}
	if terminal && group == "" {
		return nil
	}
	progress, err := validateTaskReviewMode(tx, id, false, true)
	if err != nil {
		return fmt.Errorf("review %s: %w", plan.PlanID, err)
	}
	if progress.Status != "excluded" && (!plan.Sealed || progress.Status != "closed") {
		v.add("review", id, group, plan.PlanID, progress.Status)
	}
	return nil
}

func (v *RetirementView) checkCheckpoints(tx *Transaction, b Board) error {
	groups, err := tx.sqliteRead.ListGroupIDs()
	if err != nil {
		return err
	}
	for _, group := range groups {
		if !ValidTaskGroup(group) {
			continue
		}
		c, found, err := readCheckpoint(tx, group)
		if err != nil {
			return fmt.Errorf("%s: %w", group, err)
		}
		if !found {
			if !strings.HasPrefix(group, "00000000-") {
				paths, err := tx.sqliteRead.ListGroupDocuments(group, "checkpoints/")
				if err != nil {
					return err
				}
				if len(paths) > 0 {
					v.add("checkpoint_missing", "", group, "checkpoint.json", "")
				}
			}
			continue
		}
		for _, id := range checkpointIDs(c) {
			member := c.Members[id]
			state := b.Entries[id].State
			if v.Groups[id] != group {
				v.add("checkpoint_member", id, group, "checkpoint.json", state)
			}
			if member.Revision > b.revisions[id] {
				v.add("checkpoint_revision", id, group, "checkpoint.json", state)
			}
			if member.Revision < b.revisions[id] && (state == "done" || state == "archived" || state == "trash") {
				continue
			}
			if member.AwaitingStart {
				v.add("start_unconfirmed", id, group, member.StartAttempt, state)
			}
			if d := member.Dispatch; d != nil && (DispatchInProgress(d.State) || d.PendingConfirmation || d.PendingDelivery || d.PendingWrapUp) {
				v.add("checkpoint_dispatch", id, group, d.ID, string(d.State))
			}
			if rev := member.Review; rev != nil && rev.Status != "closed" && rev.Status != "excluded" {
				v.add("checkpoint_review", id, group, rev.PlanID, rev.Status)
			}
		}
	}
	return nil
}

type LegacyGroupSummary struct {
	GroupID           string
	UnfinishedMembers []string
	ReferencingTasks  []string
}

func IsLegacyGroupCard(text string) bool {
	normalized, _ := normalizeLegacyCard(text)
	if len(fieldLines(normalized, FieldTaskGroup)) > 1 {
		return true
	}
	if TaskGroupFrom(normalized) != "" {
		return true
	}
	if MetadataFrom(normalized, "DISPATCH_ID") != "" || len(fieldLines(normalized, "DISPATCH_ID")) > 1 {
		return true
	}
	if MetadataFrom(normalized, "EXECUTION_EPOCH") != "" || len(fieldLines(normalized, "EXECUTION_EPOCH")) > 1 {
		return true
	}
	return false
}

func LegacyGroupIDsOf(text string) []string {
	normalized, _ := normalizeLegacyCard(text)
	raw := declaredGroups(normalized)
	out := make([]string, 0, len(raw))
	for _, g := range raw {
		if trimmed := strings.TrimSpace(g); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func CheckLegacyGroupCard(id, text string) error {
	if IsLegacyGroupCard(text) {
		return kanbanError("board.groups_retired")
	}
	return nil
}

func CheckAddedGroupPrerequisites(id, old, next string) error {
	oldNorm, _ := normalizeLegacyCard(old)
	nextNorm, _ := normalizeLegacyCard(next)
	nextRefs, err := PrerequisiteIDsFrom(nextNorm, id)
	if err != nil {
		return nil
	}
	var oldGroupRefs map[string]struct{}
	if oldNorm != "" {
		if oldRefs, err := PrerequisiteIDsFrom(oldNorm, id); err == nil {
			oldGroupRefs = make(map[string]struct{}, len(oldRefs))
			for _, ref := range oldRefs {
				if ValidTaskGroup(ref) {
					oldGroupRefs[ref] = struct{}{}
				}
			}
		}
	}
	for _, ref := range nextRefs {
		if !ValidTaskGroup(ref) {
			continue
		}
		if _, existed := oldGroupRefs[ref]; !existed {
			return kanbanError("legacy_group.new_group_ref_forbidden", ref)
		}
	}
	return nil
}

func ConvertsRetiredSpec(id, old, next string) bool {
	return IsLegacyGroupCard(old) && !IsLegacyGroupCard(next)
}

func CheckRetiredSpec(id, text string) error {
	return CheckLegacyGroupCard(id, text)
}

type legacyGroupCardItem struct {
	id    string
	state string
	text  string
}

func summarizeUnfinishedLegacyTaskGroups(items []legacyGroupCardItem) []LegacyGroupSummary {
	unfinished := map[string][]string{}
	referencing := map[string][]string{}
	for _, item := range items {
		if _, closed := closedImportStates[item.state]; closed {
			continue
		}
		if IsLegacyGroupCard(item.text) {
			groups := LegacyGroupIDsOf(item.text)
			if len(groups) == 0 {
				unfinished[""] = append(unfinished[""], item.id)
			} else {
				for _, g := range groups {
					unfinished[g] = append(unfinished[g], item.id)
				}
			}
			continue
		}
		refs, err := PrerequisiteIDsFrom(item.text, item.id)
		if err != nil {
			continue
		}
		for _, ref := range refs {
			if ValidTaskGroup(ref) {
				referencing[ref] = append(referencing[ref], item.id)
			}
		}
	}
	if len(unfinished) == 0 {
		return nil
	}
	out := make([]LegacyGroupSummary, 0, len(unfinished))
	for _, g := range slices.Sorted(maps.Keys(unfinished)) {
		members := slices.Compact(slices.Clone(unfinished[g]))
		refs := referencing[g]
		if len(refs) == 0 {
			refs = []string{}
		} else {
			refs = slices.Compact(slices.Clone(refs))
		}
		out = append(out, LegacyGroupSummary{
			GroupID:           g,
			UnfinishedMembers: members,
			ReferencingTasks:  refs,
		})
	}
	return out
}

func (b Board) UnfinishedLegacyTaskGroups() []LegacyGroupSummary {
	items := make([]legacyGroupCardItem, 0, len(b.Entries))
	for _, id := range slices.Sorted(maps.Keys(b.Entries)) {
		text, err := b.Document(id)
		if err != nil {
			continue
		}
		items = append(items, legacyGroupCardItem{id: id, state: b.Entries[id].State, text: text})
	}
	return summarizeUnfinishedLegacyTaskGroups(items)
}

func UnfinishedLegacyTaskGroupsFromSnapshot(snap V1DirectorySnapshot) []LegacyGroupSummary {
	items := make([]legacyGroupCardItem, 0, len(snap.Cards))
	for _, id := range slices.Sorted(maps.Keys(snap.Cards)) {
		card := snap.Cards[id]
		items = append(items, legacyGroupCardItem{id: id, state: card.State, text: card.Spec})
	}
	return summarizeUnfinishedLegacyTaskGroups(items)
}

func (v *RetirementView) checkRuns(tx *Transaction, cutover bool) error {
	index := tx.reviewRuns()
	if errors.Is(index.err, os.ErrNotExist) {
		return nil
	}
	if index.err != nil {
		return index.err
	}
	for i := range index.entries {
		entry := &index.entries[i]
		entry.load(tx)
		if entry.err != nil || !entry.valid || !entry.exists || entry.run.RunID != entry.name || entry.run.Schema != 1 || len(entry.run.TaskIDs) == 0 {
			return fmt.Errorf("unreadable review run %s", entry.name)
		}
		run := entry.run
		if reviewRunAbandoned(run) || reviewRunComplete(run) {
			continue
		}
		for _, id := range run.TaskIDs {
			group := v.Groups[id]
			if group == "" {
				group = run.TaskGroup
			}
			if cutover || group != "" {
				v.add("review_run", id, group, entry.name, run.Phase)
			}
		}
	}
	return nil
}
