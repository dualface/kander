package board

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strings"

	"github.com/dualface/kander/v2/internal/statemachine/cardlifecycle"
	"github.com/dualface/kander/v2/internal/statemachine/coordinatorevidence"
	"github.com/dualface/kander/v2/internal/workflow"
)

const removalSchema = 1

type CoordinatorRemoveMember struct {
	GroupID          string `json:"group_id"`
	Member           string `json:"member"`
	ExpectedRevision uint64 `json:"expected_revision"`
	ExpectedEpoch    uint64 `json:"expected_epoch"`
	Decision         string `json:"decision"`
	Reason           string `json:"reason"`
}

type CoordinatorRemoval struct {
	Schema             int    `json:"schema"`
	RemovalID          string `json:"removal_id"`
	GroupID            string `json:"group_id"`
	TaskID             string `json:"task_id"`
	CheckpointRevision uint64 `json:"checkpoint_revision"`
	CoordinatorEpoch   uint64 `json:"coordinator_epoch"`
	Decision           string `json:"decision_reference"`
	Reason             string `json:"reason"`
	FromTaskGroup      string `json:"from_task_group"`
	RecordedAt         string `json:"recorded_at"`
}

func removalName(id string) string { return "removals/" + id + ".json" }

func verifyCoordinatorRemovals(tx *Transaction, c CoordinatorCheckpoint) error {
	for _, r := range c.Removals {
		var stored CoordinatorRemoval
		b, ok, err := tx.ReadGroup(c.GroupID, removalName(r.RemovalID))
		if err != nil {
			return err
		}
		if !ok {
			return coordinatorError("removal record missing: " + r.RemovalID)
		}
		if err = DecodeReviewJSON(b, &stored); err != nil {
			return err
		}
		if !workflow.CoordinatorAllows(coordinatorevidence.AuditOriginal{
			Same:   reflect.DeepEqual(stored, r),
			Schema: r.Schema == removalSchema,
			Group:  r.GroupID == c.GroupID,
		}) {
			return coordinatorError("removal record changed: " + r.RemovalID)
		}
		if _, member := c.Members[r.TaskID]; member {
			return coordinatorError("removed card is still a member: " + r.TaskID)
		}
	}
	return nil
}

type removeFacts struct {
	known, unstarted, membership, remaining, noDependents bool
	blockedAfter                                          int
}

func RemoveCoordinatorMemberWithTransaction(ctx context.Context, root string, r CoordinatorRemoveMember, extensions ...TransactionExtension) (c CoordinatorCheckpoint, err error) {
	return removeCoordinatorMemberWithRunner(ctx, fileTxRunner(root), r, extensions...)
}

func removeCoordinatorMemberWithRunner(ctx context.Context, runFn txRunner, r CoordinatorRemoveMember, extensions ...TransactionExtension) (c CoordinatorCheckpoint, err error) {
	if !workflow.CoordinatorAllows(coordinatorevidence.RemovalRequest{
		Group:    taskGroupRe.MatchString(r.GroupID),
		Revision: r.ExpectedRevision != 0,
		Epoch:    r.ExpectedEpoch != 0,
		Decision: strings.TrimSpace(r.Decision) != "",
		Reason:   strings.TrimSpace(r.Reason) != "",
	}) {
		return c, kanbanError("board.remove_member_request_invalid")
	}
	id, err := NormalizeTaskID(r.Member)
	if err != nil {
		return c, err
	}
	scope := LockScope{Groups: []string{r.GroupID, reviewControlGroup, dispatchRegistry, taskStartGroup}, Tasks: []string{id}, ExclusiveBoard: true}
	err = runFn(ctx, scope, func(tx *Transaction) error {
		defer func() { tx.SetOperationResult(c) }()
		if err := ctx.Err(); err != nil {
			return err
		}
		var exists bool
		var e error
		if c, exists, e = readCheckpoint(tx, r.GroupID); e != nil {
			return e
		}
		g := newGroupKernel(c, exists, len(c.Members))
		facts, refusal := removeFacts{known: true, unstarted: true, membership: true, remaining: true, noDependents: true, blockedAfter: int(g.state.Blocked)}, error(nil)
		if exists {
			if e = verifyCoordinatorRemovals(tx, c); e != nil {
				return e
			}
			if facts, refusal, e = collectRemoveFacts(tx, c, r, id); e != nil {
				return e
			}
		}
		next, ok := g.step(g.removeMember(r, facts))
		if !ok {
			if !exists {
				return coordinatorError("checkpoint missing")
			}

			if _, cas := g.step(g.removeMember(r, removeFacts{known: true, unstarted: true, membership: true, remaining: true, noDependents: true, blockedAfter: int(g.state.Blocked)})); !cas {
				return removeCASError(c, r)
			}
			return firstError(refusal, coordinatorError("remove refused"))
		}
		s, e := tx.Snapshot(id)
		if e != nil {
			return e
		}
		from := TaskGroupFrom(s.Text)
		if e = stageRemoveMemberCard(tx, s, r); e != nil {
			return e
		}
		record := CoordinatorRemoval{Schema: removalSchema, RemovalID: tx.record.ID, GroupID: r.GroupID, TaskID: id, CheckpointRevision: c.Revision,
			CoordinatorEpoch: c.Authority.Epoch, Decision: r.Decision, Reason: r.Reason, FromTaskGroup: from, RecordedAt: nowStamp()}
		delete(c.Members, id)
		c.Removals = append(c.Removals, record)
		c.Revision = g.revOut(next.Rev)
		c.Schema, c.LastRequestHash, c.MemberVersion = checkpointSchema, "", coordinatorHash(checkpointIDs(c))

		c.ClaimHash = coordinatorHash(record)
		if e = tx.PutGroup(r.GroupID, removalName(record.RemovalID), reviewJSON(record)); e != nil {
			return e
		}
		return putCheckpoint(tx, &c)
	}, extensions...)
	return c, err
}

func removeCASError(c CoordinatorCheckpoint, r CoordinatorRemoveMember) error {
	key, args := groupCASKey(r.GroupID, r.ExpectedRevision, r.ExpectedEpoch, c)
	return kanbanError(key, args...)
}

func collectRemoveFacts(tx *Transaction, c CoordinatorCheckpoint, r CoordinatorRemoveMember, id string) (f removeFacts, refusal error, err error) {
	f = removeFacts{known: true, unstarted: true, membership: true, remaining: true, noDependents: true, blockedAfter: len(c.BlockedMembers())}
	fail := func(fact *bool, e error) {
		if refusal == nil {
			refusal = e
		}
		*fact = false
	}
	old, listed := c.Members[id]
	if !listed {
		fail(&f.known, kanbanError("board.remove_member_unknown", id, r.GroupID))
		return f, refusal, nil
	}
	if old.Blocked != nil {
		f.blockedAfter--
	}
	s, err := tx.Snapshot(id)
	if err != nil {
		return f, refusal, err
	}
	if group := TaskGroupFrom(s.Text); group != r.GroupID {
		fail(&f.membership, kanbanError("board.remove_member_group_mismatch", id, r.GroupID, group))
	}
	reason, err := startedReason(tx, s, old)
	if err != nil {
		return f, refusal, err
	}
	if reason != "" {
		fail(&f.unstarted, kanbanError("board.remove_member_started", id, reason))
	}
	if len(c.Members) < 2 {
		fail(&f.remaining, kanbanError("board.remove_member_last", id, r.GroupID))
	}
	dependents, err := removalDependents(tx, c, id)
	if err != nil {
		return f, refusal, err
	}
	if len(dependents) > 0 {
		fail(&f.noDependents, kanbanError("board.remove_member_dependents", id, strings.Join(dependents, ", ")))
	}
	return f, refusal, nil
}

func startedReason(tx *Transaction, s Snapshot, m CoordinatorMember) (string, error) {
	header, _ := coordinatorevidence.Step(coordinatorevidence.State{}, coordinatorevidence.RemovalHeader{
		Early:       workflow.CoordinatorAllows(coordinatorevidence.EarlyColumn{Backlog: s.Entry.State == "backlog", Todo: s.Entry.State == "todo"}),
		Started:     MetadataFrom(s.Text, FieldStartedAt) != "",
		MirrorClear: workflow.CoordinatorAllows(coordinatorevidence.UnusedMirror{Awaiting: m.AwaitingStart, Dispatch: m.Dispatch != nil, Review: m.Review != nil}),
		Authorized:  authFrom(s.Text) != (ExecutionAuthorization{}),
	}, coordinatorevidence.Params{})
	switch header.Removal {
	case coordinatorevidence.RemovalState:
		return t("board.remove_member_reason_state", s.Entry.State), nil
	case coordinatorevidence.RemovalStarted:
		return t("board.remove_member_reason_started_at"), nil
	case coordinatorevidence.RemovalMirror:
		return t("board.remove_member_reason_mirror"), nil
	case coordinatorevidence.RemovalDispatch:
		return t("board.remove_member_reason_dispatch"), nil
	}
	l, err := readExecutionLedger(tx, s)
	if err != nil {
		return "", err
	}
	facts := coordinatorevidence.RemovalHistory{Current: l.current != nil, Transition: len(l.chain) != 0}
	result := func() coordinatorevidence.Removal {
		next, _ := coordinatorevidence.Step(header, facts, coordinatorevidence.Params{})
		return next.Removal
	}

	if result() == coordinatorevidence.RemovalAllow {
		rounds, err := dispatchRounds(tx, s)
		if err != nil {
			return "", err
		}
		facts.Rounds = len(rounds) != 0
	}
	if result() == coordinatorevidence.RemovalAllow {
		if facts.Reviews, err = memberReviewed(tx, s); err != nil {
			return "", err
		}
	}
	if result() == coordinatorevidence.RemovalAllow {
		if _, facts.Plan, err = readTaskPlan(tx, s.Entry.TaskID); err != nil {
			return "", err
		}
	}
	if result() == coordinatorevidence.RemovalAllow {
		if facts.Excluded, err = memberExcluded(tx, s.Entry.TaskID); err != nil {
			return "", err
		}
	}
	switch result() {
	case coordinatorevidence.RemovalExecution:
		return t("board.remove_member_reason_execution"), nil
	case coordinatorevidence.RemovalRounds:
		return t("board.remove_member_reason_rounds"), nil
	case coordinatorevidence.RemovalReviews:
		return t("board.remove_member_reason_reviews"), nil
	case coordinatorevidence.RemovalPlan:
		return t("board.remove_member_reason_plan"), nil
	case coordinatorevidence.RemovalExcluded:
		return t("board.remove_member_reason_excluded"), nil
	}
	return "", nil
}

func memberReviewed(tx *Transaction, s Snapshot) (bool, error) {
	indexes, err := ParseReviewIndexes(s.Text)
	if err != nil || len(indexes) > 0 {
		return len(indexes) > 0, err
	}
	entries, err := tx.listGroupSubdir(reviewControlGroup, "runs")
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	for _, entry := range entries {
		var run ReviewRun
		if ok, err := readReviewJSON(tx, reviewRunName(entry.Name), &run); err != nil {
			return false, err
		} else if workflow.CoordinatorAllows(coordinatorevidence.MemberReviewed{Found: ok, Member: containsID(run.TaskIDs, s.Entry.TaskID)}) {
			return true, nil
		}
	}
	return false, nil
}

func removalDependents(tx *Transaction, c CoordinatorCheckpoint, id string) ([]string, error) {
	b, err := tx.scanBoard()
	if err != nil {
		return nil, err
	}
	dependents := []string{}
	for _, other := range checkpointIDs(c) {
		if other == id {
			continue
		}
		entry, ok := b.Entries[other]
		if !ok {
			return nil, coordinatorError("unknown or missing member")
		}
		text, err := tx.readScannedCardText(b, other, entry)
		if err != nil {
			return nil, err
		}
		prerequisites, err := prerequisiteIDsFrom(text, other)
		if err != nil {
			return nil, err
		}
		if slices.Contains(prerequisites, id) {
			dependents = append(dependents, other)
		}
	}
	return dependents, nil
}

var legacyGroupLineRe = regexp.MustCompile(`(?m)^` + FieldTaskGroup + `:[^\n]*\n?`)

func clearTaskGroup(text string) (string, error) {
	text, err := setMetadata(text, FieldTaskGroup, "")
	if err != nil {
		return "", err
	}
	at := regexp.MustCompile(`(?m)^## ` + SectionDiscussion + `[ \t\r]*$`).FindStringIndex(text)
	if at == nil {
		return text, nil
	}
	end := len(text)
	if next := headingRe.FindStringIndex(text[at[1]:]); next != nil {
		end = at[1] + next[0]
	}
	return text[:at[1]] + legacyGroupLineRe.ReplaceAllString(text[at[1]:end], "") + text[end:], nil
}

func stageRemoveMemberCard(tx *Transaction, s Snapshot, r CoordinatorRemoveMember) error {
	id := s.Entry.TaskID
	crlf := strings.Contains(s.Text, "\r\n")
	old := lfLineEndings(s.Text)
	text, err := clearTaskGroup(old)
	if err != nil {
		return err
	}
	if TaskGroupFrom(text) != "" {
		return kanbanError("board.transaction_invalid", FieldTaskGroup)
	}
	k, err := projectCard(tx, s)
	if err != nil {
		return err
	}
	before, after := frozenContract(old), frozenContract(text)
	if _, ok := lifecycleStep(k, cardlifecycle.Update{Change: contractChange(before, after), Decision: true}); !ok {
		return kanbanError("board.archived_final", id)
	}
	text = appendRecordSection(text, "CONTRACT_DECISIONS", contractDecisionRecord(r.Decision, before, after))
	if crlf {
		text = strings.ReplaceAll(text, "\n", "\r\n")
	}
	return tx.Put(id, "spec.md", text)
}

func contractDecisionRecord(decision string, before, after map[string]string) string {
	record := struct {
		At            string `json:"at"`
		Decision      string `json:"decision"`
		Before, After map[string]string
	}{nowStamp(), decision, before, after}
	b, _ := json.MarshalIndent(record, "", "  ")
	return "```json\n" + string(b) + "\n```"
}
