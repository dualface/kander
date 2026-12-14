package board

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

const otherRemoveGroup = "20260909-other-removal-group"

// removeGroup is a group of unstarted members in todo, claimed and reconciled.
func removeGroup(t *testing.T, root string, slugs ...string) (ids []string, c CoordinatorCheckpoint) {
	t.Helper()
	for _, slug := range slugs {
		ids = append(ids, coordinatorTodo(t, root, slug).Entry.TaskID)
	}
	return ids, coordinatorReconcile(t, root, coordinatorClaim(t, root, ids...))
}

func removeRequest(c CoordinatorCheckpoint, id string) CoordinatorRemoveMember {
	return CoordinatorRemoveMember{GroupID: c.GroupID, Member: id, ExpectedRevision: c.Revision, ExpectedEpoch: c.Authority.Epoch, Decision: "user-decision-2", Reason: "the card depends on another group"}
}

func removeMemberOf(t *testing.T, root string, c CoordinatorCheckpoint, id string) CoordinatorCheckpoint {
	t.Helper()
	next, err := RemoveCoordinatorMember(context.Background(), root, removeRequest(c, id))
	testassert.NoErr(t, err)
	return next
}

// removeSnapshot is every byte a removal may write: the checkpoint file, the
// cards, and the removal records.
func removeSnapshot(t *testing.T, root, group string, ids ...string) map[string]string {
	t.Helper()
	out := map[string]string{}
	b, err := os.ReadFile(control(root, "groups", group, "checkpoint.json"))
	testassert.NoErr(t, err)
	out["checkpoint"] = string(b)
	for _, id := range ids {
		snapshot := transactionSnapshot(t, root, id)
		out[id] = snapshot.Text
		out["revision/"+id] = strconv.FormatUint(snapshot.Revision, 10)
	}
	if entries, err := os.ReadDir(control(root, "groups", group, "removals")); err == nil {
		for _, e := range entries {
			out["removals/"+e.Name()] = testkit.ReadFile(t, control(root, "groups", group, "removals", e.Name()))
		}
	} else if !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return out
}

// refusedWith matches a board error code, or else a text the message holds. The
// message is localized, so a refusal with a code of its own is matched by it.
func refusedWith(err error, want string) bool {
	var e *Error
	if errors.As(err, &e) && e.Code == want {
		return true
	}
	return err != nil && strings.Contains(err.Error(), want)
}

func requireRemovalRefused(t *testing.T, root string, c CoordinatorCheckpoint, ids []string, r CoordinatorRemoveMember, want string) {
	t.Helper()
	before := removeSnapshot(t, root, c.GroupID, ids...)
	_, err := RemoveCoordinatorMember(context.Background(), root, r)
	testassert.True(t, refusedWith(err, want), "want an error with %q, got %v", want, err)
	after := removeSnapshot(t, root, c.GroupID, ids...)
	testassert.Eq(t, len(before), len(after), "a refused removal wrote: %v -> %v", before, after)
	for k, v := range before {
		testassert.Eq(t, after[k], v, "a refused removal changed %s", k)
	}
	requireCheckpointUnchanged(t, root, c)
}

// putCardText replaces the text of a card the way no command would, to build a
// state a refusal needs.
func putCardText(t *testing.T, root, id string, edit func(string) string) {
	t.Helper()
	s := transactionSnapshot(t, root, id)
	testassert.NoErr(t, WithTransaction(root, LockScope{Tasks: []string{id}, ExclusiveBoard: true}, func(tx *Transaction) error {
		return tx.Put(id, "spec.md", edit(s.Text))
	}))
}

func moveWith(t *testing.T, root, id, state string, o MoveOptions) {
	t.Helper()
	testassert.NoErr(t, testassert.ErrOf(MoveWithOptions(transactionSnapshot(t, root, id).Entry, root, state, o)))
}

func prerequisiteBlock(text, ids string) string {
	return strings.Replace(text, "## DISCUSSION\n", "## DISCUSSION\n\n```text\nPREREQUISITES: "+ids+"\n```\n", 1)
}

func TestRemoveMemberTakesAnUnstartedMemberOut(t *testing.T) {
	root := tempBoard(t)
	ids, c := removeGroup(t, root, "remove-a", "remove-b", "remove-c")
	testassert.NotContains(t, reviewJSON(c), `"removals"`, "an empty removals list was written")
	next := removeMemberOf(t, root, c, ids[0])
	if _, still := next.Members[ids[0]]; still || len(next.Members) != 2 || next.MemberVersion != coordinatorHash(ids[1:]) {
		t.Fatalf("members: %v", checkpointIDs(next))
	}
	testassert.False(t, next.Revision != c.Revision+1 || next.Authority != c.Authority || next.Schema != checkpointSchema || checkpointSchema != 4 || next.LastRequestHash != "", "checkpoint: %+v", next)
	if stored := storedCheckpoint(t, root); stored.Revision != next.Revision || len(stored.Removals) != 1 {
		t.Fatalf("stored: %+v", stored)
	}
	r := next.Removals[0]
	testassert.False(t, r.TaskID != ids[0] || r.Decision != "user-decision-2" || r.Reason == "" || r.CheckpointRevision != c.Revision || r.CoordinatorEpoch != c.Authority.Epoch || r.FromTaskGroup != coordinatorGroup || r.Schema != removalSchema, "removal: %+v", r)
	testassert.Eq(t, testkit.ReadFile(t, control(root, "groups", c.GroupID, removalName(r.RemovalID))), reviewJSON(r))
	// The group on the board and the audit record of the card.
	text := transactionSnapshot(t, root, ids[0]).Text
	testassert.Eq(t, TaskGroupFrom(text), "", "TASK_GROUP")
	decisions, _ := SectionBody(text, "CONTRACT_DECISIONS")
	testassert.False(t, !strings.Contains(decisions, "user-decision-2") || !strings.Contains(decisions, coordinatorGroup), "decisions: %s", decisions)
	// A plain update cannot rewrite the record.
	s := transactionSnapshot(t, root, ids[0])
	stripped := strings.Replace(s.Text, decisions, "", 1)
	testassert.Err(t, UpdateDocument(root, ids[0], UpdateOptions{Document: "spec.md", Text: stripped, ExpectedRevision: s.Revision}), "update rewrote CONTRACT_DECISIONS")
}

func TestRemoveMemberLeavesTheRestOfTheGroupWorking(t *testing.T) {
	root := tempBoard(t)
	ids, c := removeGroup(t, root, "rest-a", "rest-b", "rest-c")
	oldClaim := CoordinatorClaim{GroupID: coordinatorGroup, Owner: "coordinator", Token: "session-one", Basis: "测试编排授权", Members: slices.Clone(ids)}
	next := removeMemberOf(t, root, c, ids[0])
	// A reconcile of the remaining members, at the new revision, is accepted.
	reconciled := coordinatorReconcile(t, root, next)
	if len(reconciled.Members) != 2 {
		t.Fatalf("members: %v", checkpointIDs(reconciled))
	}
	// The earlier claim replayed byte for byte is not a replay of the new set.
	testassert.Err(t, testassert.ErrOf(ClaimCoordinator(context.Background(), root, oldClaim)), "the claim before the removal was accepted")
	claim := func(token string, members ...string) (CoordinatorCheckpoint, error) {
		stored := storedCheckpoint(t, root)
		return ClaimCoordinator(context.Background(), root, CoordinatorClaim{GroupID: coordinatorGroup, ExpectedRevision: stored.Revision, ExpectedEpoch: stored.Authority.Epoch, Owner: "coordinator", Token: token, Basis: "测试编排授权", Members: members})
	}
	testassert.Err(t, testassert.ErrOf(claim("session-two", ids...)), "a claim that still names the removed member was accepted")
	taken, err := claim("session-two", ids[1:]...)
	testassert.False(t, err != nil || taken.Authority.Epoch != c.Authority.Epoch+1 || len(taken.Removals) != 1, "%+v %v", taken, err)
	// A second removal needs the checkpoint it was decided on.
	if _, err := RemoveCoordinatorMember(context.Background(), root, removeRequest(c, ids[1])); !refusedWith(err, "board.remove_member_stale_revision") {
		t.Fatalf("a request on the old revision: %v", err)
	}
}

func TestRemovedCardIsAnOrdinaryCard(t *testing.T) {
	root := tempBoard(t)
	ids, c := removeGroup(t, root, "ordinary-a", "ordinary-b")
	removeMemberOf(t, root, c, ids[0])
	s := transactionSnapshot(t, root, ids[0])
	// It can be regrouped into a group with no checkpoint, with a decision.
	text, err := setMetadata(s.Text, "TASK_GROUP", otherRemoveGroup)
	testassert.NoErr(t, err)
	testassert.NoErr(t, UpdateDocument(root, ids[0], UpdateOptions{Document: "spec.md", Text: text, ExpectedRevision: s.Revision, ContractDecision: "user-decision-3"}))
	testassert.Eq(t, TaskGroupFrom(transactionSnapshot(t, root, ids[0]).Text), otherRemoveGroup, "group")
	// And it can start: the claim into working takes an owner.
	s = transactionSnapshot(t, root, ids[0])
	testassert.NoErr(t, testassert.ErrOf(MoveWithOptions(s.Entry, root, "working", MoveOptions{Owner: "codex"})))
}

func TestRemovedBacklogCardCanBePicked(t *testing.T) {
	root := tempBoard(t)
	other := coordinatorTodo(t, root, "pick-other").Entry.TaskID
	s := transactionCard(t, root, "pick-removed", false)
	text, err := setMetadata(strings.ReplaceAll(readyText(s), "<FILL_IN>", "fixture"), "TASK_GROUP", coordinatorGroup)
	testassert.NoErr(t, err)
	updateSnapshot(t, root, s, text)
	id := s.Entry.TaskID
	c := coordinatorReconcile(t, root, coordinatorClaim(t, root, id, other))
	removeMemberOf(t, root, c, id)
	s = transactionSnapshot(t, root, id)
	if s.Entry.State != "backlog" || TaskGroupFrom(s.Text) != "" {
		t.Fatalf("%s %q", s.Entry.State, TaskGroupFrom(s.Text))
	}
	testassert.NoErr(t, testassert.ErrOf(MoveEntry(s.Entry, root, "todo")))
}

func TestRemoveMemberClearsAGroupWrittenInDiscussion(t *testing.T) {
	root := tempBoard(t)
	ids, c := removeGroup(t, root, "legacy-a", "legacy-b")
	putCardText(t, root, ids[0], func(text string) string {
		text, _ = setMetadata(text, "TASK_GROUP", "")
		return strings.Replace(text, "## DISCUSSION\n", "## DISCUSSION\n\nTASK_GROUP: "+coordinatorGroup+"\n", 1)
	})
	testassert.Eq(t, TaskGroupFrom(transactionSnapshot(t, root, ids[0]).Text), coordinatorGroup, "the fixture does not read as a member")
	c = coordinatorReconcile(t, root, c)
	removeMemberOf(t, root, c, ids[0])
	text := transactionSnapshot(t, root, ids[0]).Text
	testassert.Eq(t, TaskGroupFrom(text), "", "group")
	if discussion, _ := SectionBody(text, SectionDiscussion); strings.Contains(discussion, "TASK_GROUP:") {
		t.Fatalf("discussion: %s", discussion)
	}
}

func TestRemoveMemberKeepsItsOwnPrerequisites(t *testing.T) {
	root := tempBoard(t)
	ids, c := removeGroup(t, root, "own-a", "own-b")
	putCardText(t, root, ids[1], func(text string) string { return prerequisiteBlock(text, ids[0]) })
	c = coordinatorReconcile(t, root, c)
	// The removed card waits for a member that stays: allowed, and unchanged.
	next := removeMemberOf(t, root, c, ids[1])
	if len(next.Members) != 1 {
		t.Fatalf("members: %v", checkpointIDs(next))
	}
	if got, _ := SectionBody(transactionSnapshot(t, root, ids[1]).Text, SectionDiscussion); !strings.Contains(got, "PREREQUISITES: "+ids[0]) {
		t.Fatalf("discussion: %s", got)
	}
}

func TestRemoveMemberRefusals(t *testing.T) {
	root := tempBoard(t)
	ids, c := removeGroup(t, root, "refuse-a", "refuse-b", "refuse-c")
	good := removeRequest(c, ids[0])
	for name, edit := range map[string]func(*CoordinatorRemoveMember){
		"group":             func(r *CoordinatorRemoveMember) { r.GroupID = "" },
		"member":            func(r *CoordinatorRemoveMember) { r.Member = "" },
		"expected revision": func(r *CoordinatorRemoveMember) { r.ExpectedRevision = 0 },
		"expected epoch":    func(r *CoordinatorRemoveMember) { r.ExpectedEpoch = 0 },
		"decision":          func(r *CoordinatorRemoveMember) { r.Decision = "" },
		"blank decision":    func(r *CoordinatorRemoveMember) { r.Decision = " \t " },
		"reason":            func(r *CoordinatorRemoveMember) { r.Reason = "" },
		"blank reason":      func(r *CoordinatorRemoveMember) { r.Reason = "\n" },
	} {
		t.Run("missing "+name, func(t *testing.T) {
			r := good
			edit(&r)
			want := "board.remove_member_request_invalid"
			if name == "member" {
				want = ""
			}
			requireRemovalRefused(t, root, c, ids, r, want)
		})
	}
	t.Run("stale revision", func(t *testing.T) {
		r := good
		r.ExpectedRevision++
		requireRemovalRefused(t, root, c, ids, r, "board.remove_member_stale_revision")
	})
	t.Run("fenced epoch", func(t *testing.T) {
		r := good
		r.ExpectedEpoch++
		requireRemovalRefused(t, root, c, ids, r, "board.remove_member_stale_epoch")
	})
	t.Run("no checkpoint", func(t *testing.T) {
		r := good
		r.GroupID = otherRemoveGroup
		before := removeSnapshot(t, root, c.GroupID, ids...)
		if _, err := RemoveCoordinatorMember(context.Background(), root, r); !refusedWith(err, "board.coordinator_conflict") {
			t.Fatalf("%v", err)
		}
		if after := removeSnapshot(t, root, c.GroupID, ids...); len(after) != len(before) {
			t.Fatal("a refused removal wrote")
		}
		// The refusal is the kernel's: no checkpoint, no removal.
		testassert.False(t, testassert.OkOf(newGroupKernel(CoordinatorCheckpoint{}, false, 0).step(newGroupKernel(c, true, len(c.Members)).removeMember(r, removeFacts{known: true, unstarted: true, membership: true, remaining: true, noDependents: true}))), "the kernel took a removal with no checkpoint")
	})
	t.Run("not a member of the checkpoint", func(t *testing.T) {
		root := tempBoard(t)
		outsider := transactionCard(t, root, "refuse-outsider", false)
		updateSnapshot(t, root, outsider, strings.ReplaceAll(readyText(outsider), "<FILL_IN>", "fixture"))
		ids, c := removeGroup(t, root, "refuse-member")
		requireRemovalRefused(t, root, c, append(slices.Clone(ids), outsider.Entry.TaskID), removeRequest(c, outsider.Entry.TaskID), "board.remove_member_unknown")
	})
	t.Run("another group on the board", func(t *testing.T) {
		putCardText(t, root, ids[2], func(text string) string { text, _ = setMetadata(text, "TASK_GROUP", otherRemoveGroup); return text })
		defer putCardText(t, root, ids[2], func(text string) string { text, _ = setMetadata(text, "TASK_GROUP", coordinatorGroup); return text })
		requireRemovalRefused(t, root, c, ids, removeRequest(c, ids[2]), "board.remove_member_group_mismatch")
	})
	t.Run("a remaining member lists it", func(t *testing.T) {
		putCardText(t, root, ids[2], func(text string) string { return prerequisiteBlock(text, ids[0]+","+ids[1]) })
		defer putCardText(t, root, ids[2], func(text string) string {
			return strings.Replace(text, "```text\nPREREQUISITES: "+ids[0]+","+ids[1]+"\n```\n", "", 1)
		})
		requireRemovalRefused(t, root, c, ids, removeRequest(c, ids[0]), "board.remove_member_dependents")
	})
	t.Run("an archived member that lists it still refuses", func(t *testing.T) {
		root := tempBoard(t)
		ids, c := removeGroup(t, root, "archived-dependent-a", "archived-dependent-b", "archived-dependent-c")
		putCardText(t, root, ids[1], func(text string) string { return prerequisiteBlock(text, ids[0]) })
		moveWith(t, root, ids[1], "archived", MoveOptions{Result: "cancelled", Reason: "no longer needed", Decision: "user-decision-4"})
		requireRemovalRefused(t, root, c, ids, removeRequest(c, ids[0]), "board.remove_member_dependents")
	})
}

func TestRemoveMemberRefusesAStartedMember(t *testing.T) {
	cases := map[string]func(t *testing.T, root, id string){
		"working": func(t *testing.T, root, id string) { moveMember(t, root, id, "working") },
		"review": func(t *testing.T, root, id string) {
			moveMember(t, root, id, "working")
			moveMember(t, root, id, "review")
		},
		"done": func(t *testing.T, root, id string) {
			// The review evidence of a real completion is not what this case is about.
			testassert.NoErr(t, WithTransaction(root, LockScope{Tasks: []string{id}, ExclusiveBoard: true}, func(tx *Transaction) error { return tx.Relocate(id, "done") }))
		},
		"archived": func(t *testing.T, root, id string) {
			moveWith(t, root, id, "archived", MoveOptions{Result: "cancelled", Reason: "no longer needed", Decision: "user-decision-4"})
		},
		"trash": func(t *testing.T, root, id string) {
			moveWith(t, root, id, "trash", MoveOptions{Result: "trashed", Reason: "no longer needed", Decision: "user-decision-4"})
		},
		"started at": func(t *testing.T, root, id string) {
			putCardText(t, root, id, func(text string) string { text, _ = setMetadata(text, FieldStartedAt, nowStamp()); return text })
		},
		"execution record": func(t *testing.T, root, id string) {
			s := transactionSnapshot(t, root, id)
			first, err := BeginTaskStart(s.Entry, root, TaskStartInput{Owner: "codex", Session: "codex"})
			testassert.NoErr(t, err)
			testassert.NoErr(t, RollbackDocument(root, first, s.Text, "todo"))
		},
		"dispatch binding": func(t *testing.T, root, id string) {
			putCardText(t, root, id, func(text string) string { text, _ = setMetadata(text, "DISPATCH_ID", "bound-round"); return text })
		},
		"review index": func(t *testing.T, root, id string) {
			// The line a publication appends to the REVIEWS section of the card.
			line, _ := json.Marshal(ReviewIndex{RunID: "run-removal-test", BatchID: "batch-removal-test", Role: "PMQA", ExecutionStatus: "ok"})
			putCardText(t, root, id, func(text string) string { text, _ = appendReviewIndex(text, string(line)); return text })
		},
		"persisted review run": func(t *testing.T, root, id string) {
			var run ReviewRun
			run.RunID, run.BatchID, run.TaskIDs = "run-removal-test", "batch-removal-test", []string{id}
			testassert.NoErr(t, WithTransaction(root, LockScope{Groups: []string{reviewControlGroup}, ExclusiveBoard: true}, func(tx *Transaction) error {
				return tx.PutGroup(reviewControlGroup, reviewRunName(run.RunID), reviewJSON(run))
			}))
		},
		"review plan": func(t *testing.T, root, id string) {
			plan := ReviewPlan{Schema: 1, PlanID: "plan-removal-test", TaskIDs: []string{id}}
			testassert.NoErr(t, WithTransaction(root, LockScope{Groups: []string{reviewControlGroup}, ExclusiveBoard: true}, func(tx *Transaction) error {
				if err := tx.PutGroup(reviewControlGroup, planName(plan.PlanID), reviewJSON(plan)); err != nil {
					return err
				}
				return tx.PutGroup(reviewControlGroup, taskPlanName(id), `{"plan_id":"plan-removal-test"}`)
			}))
		},
		"member exclusion": func(t *testing.T, root, id string) {
			e := ReviewExclusion{Schema: 1, ExclusionID: "exclusion-removal-test", TaskID: id}
			testassert.NoErr(t, WithTransaction(root, LockScope{Groups: []string{reviewControlGroup}, ExclusiveBoard: true}, func(tx *Transaction) error {
				return tx.PutGroup(reviewControlGroup, exclusionName(id), reviewJSON(e))
			}))
		},
	}
	for name, start := range cases {
		t.Run(name, func(t *testing.T) {
			root := tempBoard(t)
			ids, c := removeGroup(t, root, "started-a", "started-b")
			start(t, root, ids[0])
			requireRemovalRefused(t, root, c, ids, removeRequest(c, ids[0]), "board.remove_member_started")
		})
	}
}

func TestRemoveMemberRefusesTheLastMember(t *testing.T) {
	root := tempBoard(t)
	ids, c := removeGroup(t, root, "last-a")
	requireRemovalRefused(t, root, c, ids, removeRequest(c, ids[0]), "board.remove_member_last")
}

func TestRemoveMemberUpgradesASchema3Checkpoint(t *testing.T) {
	root := tempBoard(t)
	ids, c := removeGroup(t, root, "old-a", "old-b")
	old := c
	old.Schema = 3
	old.ContentHash = ""
	old.ContentHash = coordinatorHash(old)
	testassert.NoErr(t, WithTransaction(root, LockScope{Groups: []string{c.GroupID}, ExclusiveBoard: true}, func(tx *Transaction) error {
		if err := tx.PutGroup(c.GroupID, "checkpoints/"+strconv.FormatUint(old.Revision, 10)+".json", reviewJSON(old)); err != nil {
			return err
		}
		return tx.PutGroup(c.GroupID, "checkpoint.json", reviewJSON(old))
	}))
	read := storedCheckpoint(t, root)
	testassert.Eq(t, read.Schema, 3, "schema: %d", read.Schema)
	if next := removeMemberOf(t, root, read, ids[0]); next.Schema != 4 || len(next.Removals) != 1 {
		t.Fatalf("%+v", next)
	}
}

func TestRemovalRecordIsImmutable(t *testing.T) {
	root := tempBoard(t)
	ids, c := removeGroup(t, root, "immutable-a", "immutable-b")
	next := removeMemberOf(t, root, c, ids[0])
	path := control(root, "groups", c.GroupID, removalName(next.Removals[0].RemovalID))
	var record CoordinatorRemoval
	b, err := os.ReadFile(path)
	testassert.NoErr(t, err)
	testassert.NoErr(t, json.Unmarshal(b, &record))
	record.Reason = "rewritten"
	testassert.NoErr(t, WithTransaction(root, LockScope{Groups: []string{c.GroupID}, ExclusiveBoard: true}, func(tx *Transaction) error {
		return tx.PutGroup(c.GroupID, removalName(record.RemovalID), reviewJSON(record))
	}))
	testassert.ErrContains(t, testassert.ErrOf(ReconcileCoordinator(context.Background(), root, coordinatorRequest(t, root, next), nil)), "removal record changed", "a rewritten record was accepted")
}

// Theorem 1 and 2: a removal raises the revision by one, keeps the epoch,
// forgets the last request, and takes the blocked count of the remaining mirrors.
func TestCoordinatorRemoveMemberRefinesKernel(t *testing.T) {
	root := tempBoard(t)
	ids, c := removeGroup(t, root, "kernel-a", "kernel-b", "kernel-c")
	r := removeRequest(c, ids[0])
	g := newGroupKernel(c, true, len(c.Members))
	ok := removeFacts{known: true, unstarted: true, membership: true, remaining: true, noDependents: true}
	want, taken := g.step(g.removeMember(r, ok))
	testassert.True(t, taken, "the kernel refused the removal")
	next := removeMemberOf(t, root, c, ids[0])
	if got := groupState(next); got != want || next.Revision != c.Revision+1 || next.Authority != c.Authority {
		t.Fatalf("%+v want %+v", got, want)
	}
	// Theorem 1: each fact the shell reads is the kernel's refusal when it fails.
	g = newGroupKernel(next, true, len(next.Members))
	for name, facts := range map[string]removeFacts{
		"known":        {unstarted: true, membership: true, remaining: true, noDependents: true},
		"unstarted":    {known: true, membership: true, remaining: true, noDependents: true},
		"membership":   {known: true, unstarted: true, remaining: true, noDependents: true},
		"remaining":    {known: true, unstarted: true, membership: true, noDependents: true},
		"noDependents": {known: true, unstarted: true, membership: true, remaining: true},
		"blocked":      {known: true, unstarted: true, membership: true, remaining: true, noDependents: true, blockedAfter: 1},
	} {
		testassert.False(t, testassert.OkOf(g.step(g.removeMember(removeRequest(next, ids[1]), facts))), "the kernel took a removal with %s failing", name)
	}
	stale := removeRequest(next, ids[1])
	stale.ExpectedRevision--
	fenced := removeRequest(next, ids[1])
	fenced.ExpectedEpoch++
	for name, r := range map[string]CoordinatorRemoveMember{"stale revision": stale, "fenced epoch": fenced} {
		testassert.False(t, testassert.OkOf(g.step(g.removeMember(r, ok))), "the kernel took a removal with a %s", name)
	}
	// Theorem 1: no checkpoint, no removal.
	testassert.False(t, testassert.OkOf(newGroupKernel(CoordinatorCheckpoint{}, false, 1).step(g.removeMember(removeRequest(next, ids[1]), ok))), "the kernel removed a member of a group with no checkpoint")
}

func TestValidIntegrationTarget(t *testing.T) {
	for _, value := range []string{"v2", "release/1.4", "feature-x.y", "a_b", "9", strings.Repeat("a", 100)} {
		testassert.CheckTrue(t, ValidIntegrationTarget(value), "rejected %q", value)
	}
	for _, value := range []string{"", "HEAD", "refs/heads/v2", "group/x", "-x", ".x", "a..b", "a.lock", "a.lock/b", "a/", "a.", "a/b.", "a b", "a@{1}", "a~1", "a:b", "/a", "a//b", "a\nb", strings.Repeat("a", 101)} {
		testassert.CheckFalse(t, ValidIntegrationTarget(value), "accepted %q", value)
	}
}

func TestIntegrationTargetOfReadsOnlyTheHeader(t *testing.T) {
	header := "# Card\n\n- TYPE: Chore\n- SIZE: small\n- TASK_BRANCH: x\n"
	for _, tc := range []struct {
		name, text, want string
		fails            bool
	}{
		{"none", header + "\n## GOAL\n", "", false},
		{"empty", header + "- INTEGRATION_TARGET:\n\n## GOAL\n", "", false},
		{"set", header + "- INTEGRATION_TARGET: v2\n\n## GOAL\n", "v2", false},
		{"crlf", strings.ReplaceAll(header+"- INTEGRATION_TARGET: v2\n\n## GOAL\n", "\n", "\r\n"), "v2", false},
		{"body line only", header + "\n## GOAL\n\n- INTEGRATION_TARGET: v2\n- INTEGRATION_TARGET: !!\n", "", false},
		{"duplicate", header + "- INTEGRATION_TARGET: v2\n- INTEGRATION_TARGET: v2\n\n## GOAL\n", "", true},
		{"empty duplicate", header + "- INTEGRATION_TARGET:\n- INTEGRATION_TARGET: v2\n\n## GOAL\n", "", true},
		{"invalid", header + "- INTEGRATION_TARGET: group/x\n\n## GOAL\n", "", true},
	} {
		got, err := IntegrationTargetOf(tc.text)
		testassert.CheckFalse(t, (err != nil) != tc.fails || got != tc.want, "%s: got %q, %v", tc.name, got, err)
	}
}

func TestNewCardsCarryNoIntegrationTarget(t *testing.T) {
	root := tempBoard(t)
	for _, large := range []bool{false, true} {
		s := transactionCard(t, root, map[bool]string{false: "no-target-small", true: "no-target-large"}[large], large)
		testassert.NotContains(t, s.Text, FieldIntegrationTarget, "template writes the field:\n%s", s.Text)
	}
}

func TestFrozenContractGainsTheTargetKeyOnlyWhenSet(t *testing.T) {
	root := tempBoard(t)
	s := transactionCard(t, root, "frozen-keys", false)
	before := frozenContract(s.Text)
	testassert.NoKey(t, before, FieldIntegrationTarget, "a card with no target field gained the key")
	empty := strings.Replace(s.Text, "- RESULT:\n", "- RESULT:\n- INTEGRATION_TARGET:\n", 1)
	testassert.DeepEq(t, before, frozenContract(empty), "an empty field changed the frozen record")
	set := strings.Replace(s.Text, "- RESULT:\n", "- RESULT:\n- INTEGRATION_TARGET: v2\n", 1)
	after := frozenContract(set)
	testassert.Eq(t, after[FieldIntegrationTarget], "v2", "frozen record %v", after)
	delete(after, FieldIntegrationTarget)
	testassert.DeepEq(t, before, after, "setting the field changed another key")
}

func withTarget(text, target string) string {
	return strings.Replace(text, "- RESULT:\n", "- RESULT:\n- INTEGRATION_TARGET: "+target+"\n", 1)
}

func TestUpdateValidatesTheTargetField(t *testing.T) {
	root := tempBoard(t)
	s := transactionCard(t, root, "target-update", false)
	update := func(text string) error {
		return UpdateDocument(root, s.Entry.TaskID, UpdateOptions{Document: "spec.md", Text: text, ExpectedRevision: s.Revision})
	}
	for _, text := range []string{
		withTarget(s.Text, "group/x"),
		withTarget(s.Text, "HEAD"),
		withTarget(withTarget(s.Text, "v2"), "v2"),
	} {
		if err := update(text); err == nil {
			t.Fatalf("accepted a card header with %q", text[:strings.Index(text, "\n## ")])
		}
		if got := transactionSnapshot(t, root, s.Entry.TaskID); got.Text != s.Text || got.Revision != s.Revision {
			t.Fatal("a rejected update changed the card")
		}
	}
	// A card that never entered todo takes the field without a decision.
	testassert.NoErr(t, update(withTarget(s.Text, "v2")))
	if got := transactionSnapshot(t, root, s.Entry.TaskID); !strings.Contains(got.Text, "- INTEGRATION_TARGET: v2\n") || strings.Contains(got.Text, "CONTRACT_DECISIONS") {
		t.Fatalf("field not written plainly:\n%s", got.Text)
	}
}

func TestTargetFieldFreezesWithTheContract(t *testing.T) {
	root := tempBoard(t)
	s := transactionCard(t, root, "target-freeze", false)
	updateSnapshot(t, root, s, readyText(s))
	s = transactionSnapshot(t, root, s.Entry.TaskID)
	todo, err := MoveEntry(s.Entry, root, "todo")
	testassert.NoErr(t, err)
	id := todo.TaskID
	update := func(text, decision string) error {
		cur := transactionSnapshot(t, root, id)
		return UpdateDocument(root, id, UpdateOptions{Document: "spec.md", Text: text, ExpectedRevision: cur.Revision, ContractDecision: decision})
	}
	cur := func() string { return transactionSnapshot(t, root, id).Text }
	check := func(label string) {
		t.Helper()
		testassert.Err(t, update(withTarget(cur(), "v2"), ""), "%s: added without a decision", label)
		testassert.NoErr(t, update(withTarget(cur(), "v2"), "user decision: v2"), "%s", label)
		testassert.Err(t, update(strings.Replace(cur(), "- INTEGRATION_TARGET: v2", "- INTEGRATION_TARGET: v3", 1), ""), "%s: modified without a decision", label)
		testassert.Err(t, update(strings.Replace(cur(), "- INTEGRATION_TARGET: v2\n", "", 1), ""), "%s: deleted without a decision", label)
		testassert.NoErr(t, update(strings.Replace(cur(), "- INTEGRATION_TARGET: v2", "- INTEGRATION_TARGET: v3", 1), "user decision: v3"), "%s", label)
		testassert.NoErr(t, update(strings.Replace(cur(), "- INTEGRATION_TARGET: v3\n", "", 1), "user decision: none"), "%s", label)
		text := cur()
		for _, want := range []string{`"INTEGRATION_TARGET": "v2"`, `"INTEGRATION_TARGET": "v3"`} {
			testassert.Contains(t, text, want, "%s: decision record lacks %s", label, want)
		}
		testassert.NotContains(t, text, "- INTEGRATION_TARGET", "%s: field still in the header", label)
	}
	check("todo")
	// A card withdrawn to backlog stays frozen.
	s = transactionSnapshot(t, root, id)
	testassert.NoErr(t, testassert.ErrOf(MoveEntry(s.Entry, root, "backlog")))
	check("backlog after todo")
}

func TestTodoGateAndPickRejectABadTargetField(t *testing.T) {
	root := tempBoard(t)
	for slug, text := range map[string]func(string) string{
		"gate-invalid": func(s string) string { return withTarget(s, "refs/heads/v2") },
		"gate-duplicate": func(s string) string {
			return strings.Replace(s, "- RESULT:\n", "- RESULT:\n- INTEGRATION_TARGET: v2\n- INTEGRATION_TARGET: v3\n", 1)
		},
	} {
		s := transactionCard(t, root, slug, false)
		bad := text(readyText(s))
		// The update gate refuses these too, so the card is written like a hand edit.
		testassert.NoErr(t, fixtureWrite(root, s.Entry, bad))
		s = transactionSnapshot(t, root, s.Entry.TaskID)
		testassert.Err(t, testassert.ErrOf(MoveEntry(s.Entry, root, "todo")), "%s: moved to todo", slug)
		if got := transactionSnapshot(t, root, s.Entry.TaskID); got.Entry.State != "backlog" {
			t.Fatalf("%s: card is in %s", slug, got.Entry.State)
		}
	}
	ok := transactionCard(t, root, "gate-valid", false)
	testassert.NoErr(t, fixtureWrite(root, ok.Entry, withTarget(readyText(ok), "release/1.4")))
	ok = transactionSnapshot(t, root, ok.Entry.TaskID)
	testassert.NoErr(t, testassert.ErrOf(MoveEntry(ok.Entry, root, "todo")))
}

// groupCard puts a ready card into todo with a task group and a target field.
func targetGroupCard(t *testing.T, root, slug, group, target string) string {
	t.Helper()
	s := transactionCard(t, root, slug, false)
	text := strings.Replace(readyText(s), "- TASK_GROUP:", "- TASK_GROUP: "+group, 1)
	if target != "" {
		text = withTarget(text, target)
	}
	testassert.NoErr(t, fixtureWrite(root, s.Entry, text))
	s = transactionSnapshot(t, root, s.Entry.TaskID)
	moved, err := MoveEntry(s.Entry, root, "todo")
	testassert.NoErr(t, err)
	return moved.TaskID
}

func checkProblems(t *testing.T, root string, ids ...string) (int, string) {
	t.Helper()
	code, _, stderr, err := CheckBoard(root, ids, false)
	testassert.NoErr(t, err)
	return code, strings.Join(stderr, "\n")
}

func TestCheckReportsGroupTargetMismatch(t *testing.T) {
	root := tempBoard(t)
	const group = "20260901-target-group"
	first := targetGroupCard(t, root, "group-first", group, "v2")
	second := targetGroupCard(t, root, "group-second", group, "v2")
	if code, out := checkProblems(t, root); code != 0 {
		t.Fatalf("a consistent group was reported: %s", out)
	}
	// Mixed values and a member with no field are each one problem for the group.
	for label, edit := range map[string]func(string) string{
		"other value": func(s string) string {
			return strings.Replace(s, "- INTEGRATION_TARGET: v2", "- INTEGRATION_TARGET: v3", 1)
		},
		"no field": func(s string) string { return strings.Replace(s, "- INTEGRATION_TARGET: v2\n", "", 1) },
	} {
		entry := transactionSnapshot(t, root, second)
		testassert.NoErr(t, fixtureWrite(root, entry.Entry, edit(entry.Text)))
		code, out := checkProblems(t, root)
		testassert.False(t, code == 0 || strings.Count(out, "INTEGRATION_TARGET") != 1 || !strings.Contains(out, group) || !strings.Contains(out, first), "%s: code=%d output=%q", label, code, out)
		// Naming one member still finds the mismatch with its sibling.
		if code, out = checkProblems(t, root, first); code == 0 || !strings.Contains(out, group) {
			t.Fatalf("%s: single-member check code=%d output=%q", label, code, out)
		}
		testassert.NoErr(t, fixtureWrite(root, entry.Entry, entry.Text))
	}
	if code, out := checkProblems(t, root, first); code != 0 {
		t.Fatalf("restored group reported: %s", out)
	}
}

func TestCheckReportsDuplicateAndInvalidTargets(t *testing.T) {
	root := tempBoard(t)
	id := targetGroupCard(t, root, "single-target", "", "v2")
	entry := transactionSnapshot(t, root, id)
	for label, text := range map[string]string{
		"duplicate": strings.Replace(entry.Text, "- INTEGRATION_TARGET: v2\n", "- INTEGRATION_TARGET: v2\n- INTEGRATION_TARGET: v2\n", 1),
		"invalid":   strings.Replace(entry.Text, "- INTEGRATION_TARGET: v2", "- INTEGRATION_TARGET: group/v2", 1),
	} {
		testassert.NoErr(t, fixtureWrite(root, entry.Entry, text))
		if code, out := checkProblems(t, root); code == 0 || strings.Count(out, "INTEGRATION_TARGET") != 1 {
			t.Fatalf("%s: code=%d output=%q", label, code, out)
		}
	}
	// A line with the same spelling in the body is ordinary text.
	body := strings.Replace(entry.Text, "- INTEGRATION_TARGET: v2\n", "", 1)
	body = strings.Replace(body, "## DISCUSSION\n", "## DISCUSSION\n\n- INTEGRATION_TARGET: group/v2\n- INTEGRATION_TARGET: x\n", 1)
	testassert.NoErr(t, fixtureWrite(root, entry.Entry, body))
	if code, out := checkProblems(t, root); code != 0 {
		t.Fatalf("body lines reported: %s", out)
	}
}

// bindTargetFixture returns a board whose review card has a sealed N/A plan and a
// wrap-up intent, as bindWrapUpFixture builds it, for a card with the given
// target field.
func bindTargetFixture(t *testing.T, slug, target string, bodyLine bool) (string, DispatchInput) {
	t.Helper()
	root := tempBoard(t)
	s := dispatchCard(t, root, slug)
	text := s.Text
	if target != "" {
		text = regexp.MustCompile(`(?m)^(- TASK_BRANCH:.*)$`).ReplaceAllString(text, "$1\n- INTEGRATION_TARGET: "+target)
	}
	if bodyLine {
		text = strings.Replace(text, "## DISCUSSION\n", "## DISCUSSION\n\n- INTEGRATION_TARGET: v2\n", 1)
	}
	testassert.NoErr(t, fixtureWrite(root, s.Entry, text))
	in := dispatchInput(transactionSnapshot(t, root, s.Entry.TaskID), slug)
	bindWrapUpFixture(t, root, &in)
	return root, in
}

func TestWrapUpStructuralCheckFollowsTheCardTarget(t *testing.T) {
	const v2Local, v2Origin = "refs/heads/v2", "refs/remotes/origin/v2"
	for _, tc := range []struct {
		name, target string
		bodyLine     bool
		accepted     []string
		rejected     []string
	}{
		{"target v2", "v2", false, []string{v2Local, v2Origin}, []string{"refs/heads/develop", "refs/remotes/origin/main", "refs/heads/v3", "refs/heads/group/v2"}},
		{"no field", "", false, []string{"refs/heads/develop", "refs/remotes/origin/main"}, []string{v2Local, v2Origin}},
		{"body line is text", "", true, []string{"refs/heads/develop"}, []string{v2Local}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for i, ref := range tc.rejected {
				root, in := bindTargetFixture(t, "reject-"+tc.name[:2]+string(rune('a'+i)), tc.target, tc.bodyLine)
				in.Evidence.WrapUp.Git.TargetRef = ref
				testassert.CheckErr(t, testassert.ErrOf(PrepareDispatch(root, in)), "accepted %s", ref)
			}
			for i, ref := range tc.accepted {
				root, in := bindTargetFixture(t, "accept-"+tc.name[:2]+string(rune('a'+i)), tc.target, tc.bodyLine)
				in.Evidence.WrapUp.Git.TargetRef = ref
				testassert.CheckNoErr(t, testassert.ErrOf(PrepareDispatch(root, in)), "rejected %s", ref)
				testassert.CheckNoErr(t, // A completed round (historical) is held to the same rule.
					WithTransaction(root, LockScope{Tasks: []string{in.TaskID}, Groups: []string{reviewControlGroup}, ReadOnly: true}, func(tx *Transaction) error {
						return validateDispatchWrapUp(tx, in, false, true)
					}), "historical check rejected %s", ref)
			}
			for i, ref := range tc.rejected {
				root, in := bindTargetFixture(t, "history-"+tc.name[:2]+string(rune('a'+i)), tc.target, tc.bodyLine)
				in.Evidence.WrapUp.Git.TargetRef = ref
				err := WithTransaction(root, LockScope{Tasks: []string{in.TaskID}, Groups: []string{reviewControlGroup}, ReadOnly: true}, func(tx *Transaction) error {
					return validateDispatchWrapUp(tx, in, false, true)
				})
				testassert.CheckErrContains(t, err, "integration binding", "historical check accepted %s", ref)
			}
		})
	}
}

func TestIntegrationTargetRefTable(t *testing.T) {
	for ref, want := range map[string]bool{"refs/remotes/upstream/v2": false, "v2": false, "refs/heads/v2/x": false} {
		testassert.CheckEq(t, integrationTargetRef(ref, "v2"), want, "v2 target, %s", ref)
	}
	testassert.CheckTrue(t, integrationTargetRef("refs/heads/main", ""), "an empty target must keep the mainline rule")
}

// The orchestrator checks a group while its cards are still in backlog, and a
// named card is checked whatever its state; both must see the new problems.
func TestCheckSeesTargetsOfBacklogAndNamedCards(t *testing.T) {
	root := tempBoard(t)
	const group = "20260901-backlog-group"
	var ids []string
	for i, target := range []string{"v2", ""} {
		s := transactionCard(t, root, "backlog-member-"+string(rune('a'+i)), false)
		text := strings.Replace(s.Text, "- TASK_GROUP:", "- TASK_GROUP: "+group, 1)
		if target != "" {
			text = withTarget(text, target)
		}
		testassert.NoErr(t, fixtureWrite(root, s.Entry, text))
		ids = append(ids, s.Entry.TaskID)
	}
	if code, out := checkProblems(t, root, ids[0]); code == 0 || !strings.Contains(out, group) {
		t.Fatalf("backlog mismatch: code=%d output=%q", code, out)
	}
	// A named card is checked for its own field too.
	s := transactionSnapshot(t, root, ids[1])
	text := strings.Replace(s.Text, "- RESULT:\n", "- RESULT:\n- INTEGRATION_TARGET: group/x\n", 1)
	testassert.NoErr(t, fixtureWrite(root, s.Entry, text))
	if code, out := checkProblems(t, root, ids[1]); code == 0 || !strings.Contains(out, "INTEGRATION_TARGET") {
		t.Fatalf("named card: code=%d output=%q", code, out)
	}
}

// An archived sibling still counts as a member of its group.
func TestCheckComparesArchivedMembers(t *testing.T) {
	root := tempBoard(t)
	const group = "20260901-archived-group"
	archived := targetGroupCard(t, root, "archived-sibling", group, "v2")
	live := targetGroupCard(t, root, "live-member", group, "v3")
	s := transactionSnapshot(t, root, archived)
	testassert.NoErr(t, testassert.ErrOf(MoveWithOptions(s.Entry, root, "archived", MoveOptions{Result: "cancelled", Reason: "fixture", Decision: "fixture"})))
	if code, out := checkProblems(t, root, live); code == 0 || !strings.Contains(out, group) {
		t.Fatalf("archived sibling ignored: code=%d output=%q", code, out)
	}
}

func TestCheckReportsInvalidTargetsInSelectedStates(t *testing.T) {
	for _, state := range []string{"backlog", "todo", "working", "review", "done", "archived", "trash"} {
		t.Run(state, func(t *testing.T) {
			root := tempBoard(t)
			card := transactionCard(t, root, "bad-target", false)
			id := card.Entry.TaskID
			text := withTarget(readyText(card), "group/invalid")
			testassert.NoErr(t, WithTransaction(root, LockScope{Tasks: []string{id}, ExclusiveBoard: true}, func(tx *Transaction) error {
				if err := tx.Put(id, "spec.md", text); err != nil {
					return err
				}
				if state == "backlog" {
					return nil
				}
				return tx.Relocate(id, state)
			}))
			if _, out := checkProblems(t, root, id); !strings.Contains(out, FieldIntegrationTarget) {
				t.Fatalf("named %s card: %s", state, out)
			}
			_, out := checkProblems(t, root)
			_, deferred := deferredCheckStates[state]
			testassert.NotEq(t, strings.Contains(out, FieldIntegrationTarget), deferred, "default check of %s card: %s", state, out)
		})
	}
}
