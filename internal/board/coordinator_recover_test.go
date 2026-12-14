package board

import (
	"context"
	"errors"
	"maps"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

// staleReclaim writes what a reclaim of an old binary left: a new claim on the
// card with no handoff and no ledger link.
func staleReclaim(t *testing.T, root, id string) {
	t.Helper()
	s := transactionSnapshot(t, root, id)
	text, err := NewClaimMetadata(s.Text)
	testassert.NoErr(t, err)
	testassert.NoErr(t, WithTransaction(root, LockScope{Tasks: []string{id}, ExclusiveBoard: true}, func(tx *Transaction) error {
		if e := tx.Put(id, "spec.md", text); e != nil {
			return e
		}
		if s.Entry.State == "working" {
			return nil
		}
		return tx.Relocate(id, "working")
	}))
}

func recoverRequest(c CoordinatorCheckpoint, id string) CoordinatorRecover {
	return CoordinatorRecover{GroupID: c.GroupID, Member: id, ExpectedRevision: c.Revision, ExpectedEpoch: c.Authority.Epoch, Decision: "user-decision-1", Reason: "the mirror cannot follow this member"}
}

func recoverMember(t *testing.T, root string, c CoordinatorCheckpoint, id string) CoordinatorCheckpoint {
	t.Helper()
	next, err := RecoverCoordinator(t.Context(), root, recoverRequest(c, id), transactionRevision(t, root, id))
	testassert.NoErr(t, err)
	return next
}

func blockStaleRound(t *testing.T, root string, c CoordinatorCheckpoint, id string, verify func(context.Context, CoordinatorGitFacts) error) CoordinatorCheckpoint {
	t.Helper()
	r := coordinatorRequest(t, root, c)
	o := r.Members[id]
	o.DispatchID, o.Epoch = "stale-round", 1
	r.Members[id] = o
	next := mustReconcile(t, root, r, verify)
	testassert.NotNil(t, next.Members[id].Blocked, "no block: %+v", next.Members[id])
	return next
}

// blockedGroup is a two-member group whose first member the coordinator cannot
// follow any more.
func blockedGroup(t *testing.T, root string) (ids []string, c CoordinatorCheckpoint) {
	t.Helper()
	ids = []string{recoveryMember(t, root, "blocked-a"), recoveryMember(t, root, "blocked-b")}
	c = coordinatorReconcile(t, root, coordinatorClaim(t, root, ids...))
	staleReclaim(t, root, ids[0])
	return ids, coordinatorReconcile(t, root, c)
}

func TestReconcileJudgesEachMemberAlone(t *testing.T) {
	root := tempBoard(t)
	ids := []string{recoveryMember(t, root, "alone-a"), recoveryMember(t, root, "alone-b")}
	before := coordinatorReconcile(t, root, coordinatorClaim(t, root, ids...))
	staleReclaim(t, root, ids[0])
	moveMember(t, root, ids[1], "review")
	c := mustReconcile(t, root, coordinatorRequest(t, root, before), nil)
	a, b := c.Members[ids[0]], c.Members[ids[1]]
	testassert.False(t, a.Blocked == nil || !strings.Contains(a.Blocked.Reason, "execution cycle changed without lifecycle handoff"), "no reason: %+v", a)
	testassert.False(t, a.Revision != before.Members[ids[0]].Revision || a.Cycle != before.Members[ids[0]].Cycle, "a blocked mirror moved: %+v", a)
	testassert.False(t, b.Blocked != nil || b.State != "review", "the failure stopped the other member: %+v", b)
	testassert.True(t, slices.Equal(c.BlockedMembers(), ids[:1]), "blocked: %v", c.BlockedMembers())
	testassert.NotNil(t, mustReadCheckpoint(t, root, c.GroupID).Members[ids[0]].Blocked, "the reason is not in the checkpoint")
}

func TestReconcileClearsABlockThatEnded(t *testing.T) {
	root := tempBoard(t)
	id := recoveryMember(t, root, "transient")
	other := recoveryMember(t, root, "transient-other")
	c := coordinatorReconcile(t, root, coordinatorClaim(t, root, id, other))
	blocked := blockStaleRound(t, root, c, id, nil)
	testassert.Nil(t, coordinatorReconcile(t, root, blocked).Members[id].Blocked, "a correct observation kept the block")
}

func TestReconcileReportsEveryMemberBlocked(t *testing.T) {
	root := tempBoard(t)
	id := recoveryMember(t, root, "only")
	c := coordinatorReconcile(t, root, coordinatorClaim(t, root, id))
	staleReclaim(t, root, id)
	next, err := ReconcileCoordinator(t.Context(), root, coordinatorRequest(t, root, c), nil)
	requireBlockedErr(t, err)
	testassert.NotNil(t, next.Members[id].Blocked, "%+v", next.Members[id])
	testassert.Eq(t, mustReadCheckpoint(t, root, c.GroupID).Revision, c.Revision+1, "the reason was not published")
}

func TestReconcileStaleRevisionFailsTheWholeRequest(t *testing.T) {
	root := tempBoard(t)
	ids := []string{recoveryMember(t, root, "stale-a"), recoveryMember(t, root, "stale-b")}
	c := coordinatorReconcile(t, root, coordinatorClaim(t, root, ids...))
	r := coordinatorRequest(t, root, c)
	moveMember(t, root, ids[0], "review")
	testassert.ErrContains(t, testassert.ErrOf(ReconcileCoordinator(t.Context(), root, r, nil)), ids[0], "a stale observation read as a verdict")
	testassert.Eq(t, mustReadCheckpoint(t, root, c.GroupID).Revision, c.Revision)
}

func TestBlockedMemberRefusesWrapUp(t *testing.T) {
	root := tempBoard(t)
	a := coordinatorCard(t, root, "wrap-a").Entry.TaskID
	b := coordinatorCard(t, root, "wrap-b").Entry.TaskID
	ids := []string{a, b}
	c := coordinatorClaim(t, root, ids...)
	gatePlan(t, root, ids, noReviewRequirements())
	mustCloseNA(t, root, "batch")
	prepared := prepareTestDispatch(t, root, coordinatorWrapInput(t, root, b, "wrap-prepared"))
	blockStaleRound(t, root, c, a, acceptGit)
	s := transactionSnapshot(t, root, b)
	for _, err := range []error{
		testassert.ErrOf(PrepareDispatch(root, coordinatorWrapInput(t, root, a, "wrap-new"))),
		testassert.ErrOf(PrepareDispatch(root, prepared.Input)),
		testassert.ErrOf(BeginDispatchAttempt(root, b, prepared.Input.ID, prepared.Revision)),
		testassert.ErrOf(AuthorizeDispatchWrapUp(root, b, prepared.Input.ID, prepared.Revision, "coordinator", "reason", modelStopped(s))),
	} {
		testassert.ErrContains(t, err, a, "wrap-up passed a blocked member")
	}
	// A sync round is no part of ending the group.
	testassert.NoErr(t, testassert.ErrOf(PrepareDispatch(root, dispatchInput(transactionSnapshot(t, root, a), "sync-still-works"))))
}

func TestRecoverRefusals(t *testing.T) {
	root := tempBoard(t)
	ids, c := blockedGroup(t, root)
	revision := transactionRevision(t, root, ids[0])
	for name, change := range map[string]func(*CoordinatorRecover){
		"group":    func(r *CoordinatorRecover) { r.GroupID = "" },
		"member":   func(r *CoordinatorRecover) { r.Member = "" },
		"revision": func(r *CoordinatorRecover) { r.ExpectedRevision = 0 },
		"epoch":    func(r *CoordinatorRecover) { r.ExpectedEpoch = 0 },
		"decision": func(r *CoordinatorRecover) { r.Decision = "  " },
		"reason":   func(r *CoordinatorRecover) { r.Reason = "" },
		"stale":    func(r *CoordinatorRecover) { r.ExpectedRevision-- },
		"fenced":   func(r *CoordinatorRecover) { r.ExpectedEpoch++ },
		"unknown":  func(r *CoordinatorRecover) { r.Member = "20200101-unknown-task" },
	} {
		t.Run(name, func(t *testing.T) {
			r := recoverRequest(c, ids[0])
			change(&r)
			testassert.Err(t, testassert.ErrOf(RecoverCoordinator(t.Context(), root, r, revision)), "refusal missing")
		})
	}
	testassert.ErrContains(t, testassert.ErrOf(RecoverCoordinator(t.Context(), root, recoverRequest(c, ids[1]), transactionRevision(t, root, ids[1]))), ids[1], "recovered a member that is not blocked")
	testassert.Err(t, testassert.ErrOf(RecoverCoordinator(t.Context(), root, recoverRequest(c, ids[0]), revision-1)), "recovered a card the probe did not see")
	stored := mustReadCheckpoint(t, root, c.GroupID)
	testassert.False(t, stored.Revision != c.Revision || len(stored.Recoveries) != 0, "%+v", stored)
}

func TestRecoverRefusesBacklogAndTodo(t *testing.T) {
	for _, state := range []string{"backlog", "todo"} {
		t.Run(state, func(t *testing.T) {
			root := tempBoard(t)
			id := coordinatorTodo(t, root, "not-started").Entry.TaskID
			other := recoveryMember(t, root, "other-started")
			c := coordinatorReconcile(t, root, coordinatorClaim(t, root, id, other))
			if state == "backlog" {
				moveMember(t, root, id, "backlog")
			}
			c = blockStaleRound(t, root, c, id, nil)
			testassert.ErrContains(t, testassert.ErrOf(RecoverCoordinator(t.Context(), root, recoverRequest(c, id), transactionRevision(t, root, id))), state, "recovered a member with no execution")
		})
	}
}

func TestRecoverResetRefusesABoundMember(t *testing.T) {
	root := tempBoard(t)
	ids, c := blockedGroup(t, root)
	moveMember(t, root, ids[0], "review")
	d := prepareTestDispatch(t, root, dispatchInput(transactionSnapshot(t, root, ids[0]), "bound-round"))
	testassert.ErrContains(t, testassert.ErrOf(RecoverCoordinator(t.Context(), root, recoverRequest(c, ids[0]), transactionRevision(t, root, ids[0]))), d.Input.ID, "reset passed a binding")
}

// launch refuses a pending record first, for its error. This is the check that holds
// when a start begins after that read.
func TestRecoverResetRefusesAPendingStart(t *testing.T) {
	root := tempBoard(t)
	id := recoveryMember(t, root, "pending-reset")
	other := recoveryMember(t, root, "pending-reset-other")
	blocked := blockStaleRound(t, root, coordinatorReconcile(t, root, coordinatorClaim(t, root, id, other)), id, nil)
	s := transactionSnapshot(t, root, id)
	testassert.NoErr(t, testassert.ErrOf(BindExecutionCursor(root, s.Entry)))
	testassert.NoErr(t, testassert.ErrOf(BeginTakeover(root, s.Entry, TakeoverInput{Owner: "codex", Session: "codex next", Decision: "user-decision"})))
	_, err := RecoverCoordinator(t.Context(), root, recoverRequest(blocked, id), transactionRevision(t, root, id))
	testassert.False(t, err == nil || !strings.Contains(err.Error(), "--adopt") || !strings.Contains(err.Error(), "--agent"), err)
	record, _, err := CurrentExecution(root, id)
	testassert.NoErr(t, err)
	testassert.Eq(t, record.Status, ExecutionPending)
}

func TestRecoverConcurrentRequestsOneWins(t *testing.T) {
	root := tempBoard(t)
	ids, c := blockedGroup(t, root)
	revision := transactionRevision(t, root, ids[0])
	errs := make([]error, 4)
	var wg sync.WaitGroup
	for i := range errs {
		wg.Go(func() { _, errs[i] = RecoverCoordinator(t.Context(), root, recoverRequest(c, ids[0]), revision) })
	}
	wg.Wait()
	won := 0
	for _, err := range errs {
		if err == nil {
			won++
		}
	}
	testassert.Eq(t, won, 1, "%d recoveries won: %v", won, errs)
	testassert.Len(t, mustReadCheckpoint(t, root, c.GroupID).Recoveries, 1)
}

func TestRecoverResetStartsANewCycle(t *testing.T) {
	root := tempBoard(t)
	ids, c := blockedGroup(t, root)
	id := ids[0]
	moveMember(t, root, id, "review")
	before := transactionSnapshot(t, root, id)
	c = coordinatorRequestAfter(t, root, c)
	testassert.NotNil(t, c.Members[id].Blocked, "the fixture stopped blocking")
	next := recoverMember(t, root, c, id)
	s := transactionSnapshot(t, root, id)
	testassert.False(t, s.Entry.State != "working" || planCycle(s) == planCycle(before), "no new cycle: %s", s.Entry.State)
	view, err := readExecutionView(t.Context(), root, id)
	testassert.False(t, err != nil || view.Record.Kind != ExecutionRecover || !view.Record.SelfClaimed() || view.Record.Status != ExecutionRunning, "%+v %v", view, err)
	m := next.Members[id]
	record := next.Recoveries[0]
	testassert.False(t, m.Blocked != nil || m.Cycle != planCycle(s) || m.Revision != s.Revision || m.DeliveryCommit != "" || m.Dispatch != nil || m.Review != nil, "mirror not rebound: %+v", m)
	testassert.False(t, record.Mode != RecoverReset || record.Decision != "user-decision-1" || record.CheckpointRevision != c.Revision || record.CoordinatorEpoch != c.Authority.Epoch || record.ToCycle != m.Cycle || record.TransitionSeq != m.TransitionSeq || record.BlockedReason == "", "%+v", record)
	var link ExecutionTransition
	testassert.NoErr(t, WithTransaction(root, LockScope{Groups: []string{taskStartGroup}, Tasks: []string{id}, ReadOnly: true}, func(tx *Transaction) error {
		l, e := readExecutionLedger(tx, s)
		if e == nil {
			link, _ = l.tail()
			e = l.assertCard(s)
		}
		return e
	}))
	testassert.False(t, link.Kind != TransitionRecover || link.Decision != "user-decision-1", "%+v", link)
	testassert.Len(t, coordinatorReconcile(t, root, next).BlockedMembers(), 0, "the reset did not end the block")
}

// coordinatorRequestAfter reconciles the current board from the stored checkpoint.
func coordinatorRequestAfter(t *testing.T, root string, c CoordinatorCheckpoint) CoordinatorCheckpoint {
	t.Helper()
	return coordinatorReconcile(t, root, mustReadCheckpoint(t, root, c.GroupID))
}

func TestRecoverRecordStaysOutOfUpdateAndCheckpointsMatchIt(t *testing.T) {
	root := tempBoard(t)
	ids, c := blockedGroup(t, root)
	next := recoverMember(t, root, c, ids[0])
	s := transactionSnapshot(t, root, ids[0])
	for _, path := range []string{"../../.kander/groups/" + c.GroupID + "/recoveries/x.json", ".kander/groups/" + c.GroupID + "/recoveries/x.json"} {
		testassert.Err(t, UpdateDocument(root, ids[0], UpdateOptions{Document: path, Text: "{}", ExpectedRevision: s.Revision}), "update reached %s", path)
	}
	path := control(root, "groups", c.GroupID, recoveryName(next.Recoveries[0].RecoveryID))
	testkit.WriteFile(t, path, strings.Replace(testkit.ReadFile(t, path), "user-decision-1", "forged-decision", 1))
	testassert.ErrContains(t, testassert.ErrOf(ReconcileCoordinator(t.Context(), root, coordinatorRequest(t, root, next), nil)), "recovery record changed", "a changed record was accepted")
}

func TestOldPlainReclaimCheckpointRecovers(t *testing.T) {
	root := tempBoard(t)
	ids, c := blockedGroup(t, root)
	testassert.Contains(t, c.Members[ids[0]].Blocked.Reason, "without lifecycle handoff")
	// The old cursor had no chain position.
	testassert.NoErr(t, WithTransaction(root, LockScope{Groups: []string{c.GroupID}}, func(tx *Transaction) error {
		stored, _, e := readCheckpoint(tx, c.GroupID)
		if e != nil {
			return e
		}
		m := stored.Members[ids[0]]
		m.TransitionSeq, m.DispatchSeq = 0, 0
		stored.Members[ids[0]], stored.Schema = m, 1
		stored.Revision++
		return putCheckpoint(tx, &stored)
	}))
	next := recoverMember(t, root, mustReadCheckpoint(t, root, c.GroupID), ids[0])
	testassert.Eq(t, next.Schema, checkpointSchema)
	testassert.Len(t, coordinatorReconcile(t, root, next).BlockedMembers(), 0)
}

// recoveredPlan builds a group with a closed required batch and resets its first
// member.
func recoveredPlan(t *testing.T, root string) (ids []string, p ReviewPlan) {
	t.Helper()
	ids = []string{recoveryMember(t, root, "plan-a"), recoveryMember(t, root, "plan-b")}
	c := coordinatorReconcile(t, root, coordinatorClaim(t, root, ids...))
	gatePlan(t, root, ids, archiveRequirements())
	run := gateRun(t, root, archiveInput(ids, "plan-pmqa", "PMQA"), emptyFindings())
	assignGate(t, root, run, map[string][]string{})
	testassert.NoErr(t, testassert.ErrOf(gateClose(t, root, map[string]ReviewRoleConclusion{"PMQA": passRole(run)})))
	c = coordinatorReconcile(t, root, c)
	staleReclaim(t, root, ids[0])
	recoverMember(t, root, coordinatorRequestAfter(t, root, c), ids[0])
	return ids, deadEndRebind(t, root, ids[0])
}

func appendBatch(t *testing.T, root string, p ReviewPlan, id, batch string, requirements map[string]string) ReviewPlan {
	t.Helper()
	last := p.Batches[len(p.Batches)-1]
	b := ReviewPlanBatch{BatchID: batch, PreviousBatchID: last.BatchID, TaskIDs: []string{id}, Base: last.TargetCommit, TargetCommit: sha(string(rune('c' + len(p.Batches)))), Requirements: requirements}
	testassert.NoErr(t, ExtendReviewPlan(root, ReviewPlanExtension{PlanID: p.PlanID, ExpectedRevision: p.Revision, Batch: &b, Author: "coordinator", Basis: "new cycle"}))
	return mustReadPlan(t, root, p.PlanID)
}

func closeActualBatch(t *testing.T, root string, p ReviewPlan, id, batch string) {
	t.Helper()
	b := p.Batches[len(p.Batches)-1]
	in := archiveInput([]string{id}, batch+"-run", "PMQA")
	in.BatchID, in.Base, in.Commit = batch, b.Base, b.TargetCommit
	run := gateRun(t, root, in, emptyFindings())
	assignGate(t, root, run, map[string][]string{})
	testassert.NoErr(t, testassert.ErrOf(deadEndClose(t, root, batch, map[string]ReviewRoleConclusion{"PMQA": passRole(run)}, nil)))
}

func TestRecoveredMemberNeedsAnActualReview(t *testing.T) {
	root := tempBoard(t)
	ids, p := recoveredPlan(t, root)
	testassert.Err(t, deadEndDone(t, root, ids[0]), "the old cycle's evidence passed the gate")
	p = appendBatch(t, root, p, ids[0], "cycle-na", noReviewRequirements())
	mustCloseNA(t, root, "cycle-na")
	testassert.ErrContains(t, deadEndDone(t, root, ids[0]), "recovery-review:"+ids[0], "an N/A batch laundered the recovery")
	progress := mustTaskProgress(t, root, ids[0])
	testassert.True(t, slices.ContainsFunc(progress.NextActions, func(a ReviewNextAction) bool { return a.Action == "append-cycle-batch" && a.TaskID == ids[0] }), "%+v", progress)
	// The sealed plan takes the batch the recovery owes: this is no dead end.
	p = appendBatch(t, root, p, ids[0], "cycle-real", archiveRequirements())
	closeActualBatch(t, root, p, ids[0], "cycle-real")
	testassert.NoErr(t, deadEndDone(t, root, ids[0]))
}

// droppedTailPlan resets a member whose plan has a closed batch and an unrun tail,
// then drops the tail. The recovery position was past the end of the plan.
func droppedTailPlan(t *testing.T, root string) (string, ReviewPlan) {
	t.Helper()
	ids := []string{recoveryMember(t, root, "drop-a"), recoveryMember(t, root, "drop-b")}
	c := coordinatorReconcile(t, root, coordinatorClaim(t, root, ids...))
	b := sha("b")
	plan := ReviewPlan{Schema: 1, Sealed: true, PlanID: "plan-drop", Author: "coordinator", Basis: "fixture", CWD: "/repo", ReportLanguage: "en", TaskIDs: ids, Batches: []ReviewPlanBatch{
		{BatchID: "batch", TaskIDs: ids, Base: sha("a"), TargetCommit: b, Requirements: archiveRequirements()},
		{BatchID: "tail", PreviousBatchID: "batch", TaskIDs: ids, Base: b, TargetCommit: sha("c"), Requirements: archiveRequirements()},
	}}
	testassert.NoErr(t, CreateReviewPlan(root, plan))
	run := gateRun(t, root, archiveInput(ids, "drop-pmqa", "PMQA"), emptyFindings())
	assignGate(t, root, run, map[string][]string{})
	testassert.NoErr(t, testassert.ErrOf(gateClose(t, root, map[string]ReviewRoleConclusion{"PMQA": passRole(run)})))
	staleReclaim(t, root, ids[0])
	recoverMember(t, root, coordinatorRequestAfter(t, root, c), ids[0])
	p := deadEndRebind(t, root, ids[0])
	testassert.NoErr(t, ExtendReviewPlan(root, ReviewPlanExtension{PlanID: p.PlanID, ExpectedRevision: p.Revision, DropBatches: []string{"tail"}, Decision: "user-replaces-the-tail", Author: "coordinator", Basis: "replace the tail"}))
	return ids[0], mustReadPlan(t, root, p.PlanID)
}

func TestDroppedTailReplacementDischargesOnlyWithActualReview(t *testing.T) {
	t.Run("actual review", func(t *testing.T) {
		root := tempBoard(t)
		id, p := droppedTailPlan(t, root)
		p = appendBatch(t, root, p, id, "cycle-real", archiveRequirements())
		closeActualBatch(t, root, p, id, "cycle-real")
		// A drop reopens a sealed plan.
		p = mustReadPlan(t, root, p.PlanID)
		testassert.NoErr(t, ExtendReviewPlan(root, ReviewPlanExtension{PlanID: p.PlanID, ExpectedRevision: p.Revision, Seal: true, Author: "coordinator", Basis: "seal"}))
		testassert.NoErr(t, deadEndDone(t, root, id), "the review that replaced the tail did not count")
	})
	t.Run("NA batch stays owed", func(t *testing.T) {
		root := tempBoard(t)
		id, p := droppedTailPlan(t, root)
		appendBatch(t, root, p, id, "cycle-na", noReviewRequirements())
		mustCloseNA(t, root, "cycle-na")
		testassert.ErrContains(t, deadEndDone(t, root, id), "recovery-review:"+id, "an N/A batch at the moved position passed")
	})
}

func TestReclaimAfterRecoveryReviewOwed(t *testing.T) {
	for _, actualFirst := range []bool{false, true} {
		t.Run(map[bool]string{false: "before actual review", true: "after actual review"}[actualFirst], func(t *testing.T) {
			root := tempBoard(t)
			ids, p := recoveredPlan(t, root)
			if actualFirst {
				p = appendBatch(t, root, p, ids[0], "cycle-real", archiveRequirements())
				closeActualBatch(t, root, p, ids[0], "cycle-real")
			}
			deadEndReclaim(t, root, ids[0])
			p = deadEndRebind(t, root, ids[0])
			appendBatch(t, root, p, ids[0], "cycle-na", noReviewRequirements())
			mustCloseNA(t, root, "cycle-na")
			if actualFirst {
				testassert.NoErr(t, deadEndDone(t, root, ids[0]), "a reclaim after the actual review owes only the Q8 batch")
			} else {
				testassert.ErrContains(t, deadEndDone(t, root, ids[0]), "recovery-review:"+ids[0], "recover, reclaim, N/A passed the gate")
			}
		})
	}
}

func TestRoleOutsideThePlanUnionMayStayNA(t *testing.T) {
	got := planRequiredRoles(ReviewPlan{Batches: []ReviewPlanBatch{{Requirements: noReviewRequirements()}, {Requirements: archiveRequirements()}, {Requirements: map[string]string{"PM": "required", "QA": "N/A: x", "CSA": "N/A: x", "Hacker": "N/A: x"}}}})
	testassert.True(t, slices.Equal(got, []string{"PMQA"}), "union %v", got)
}

func TestRecoverConfirmLeavesTheCardAlone(t *testing.T) {
	for _, state := range []string{"done", "archived", "trash"} {
		t.Run(state, func(t *testing.T) {
			root := tempBoard(t)
			ids := []string{recoveryMember(t, root, "confirm-a"), recoveryMember(t, root, "confirm-b")}
			c := coordinatorReconcile(t, root, coordinatorClaim(t, root, ids...))
			gatePlan(t, root, ids, noReviewRequirements())
			mustCloseNA(t, root, "batch")
			// A change no record carries makes the finished member unreadable for
			// the mirror; the terminal states reach this after the same failure.
			staleReclaim(t, root, ids[0])
			relocateCards(t, root, "done", ids[0])
			if state != "done" {
				deadEndExit(t, root, ids[0], state)
			}
			c = coordinatorRequestAfter(t, root, c)
			testassert.NotNil(t, c.Members[ids[0]].Blocked, "%s reads without a block", state)
			before := transactionSnapshot(t, root, ids[0])
			view, err := readExecutionView(t.Context(), root, ids[0])
			testassert.NoErr(t, err)
			next := recoverMember(t, root, c, ids[0])
			after := transactionSnapshot(t, root, ids[0])
			testassert.False(t, after.Text != before.Text || after.Revision != before.Revision || planCycle(after) != planCycle(before), "confirmation wrote the card")
			view2, e := readExecutionView(t.Context(), root, ids[0])
			testassert.NoErr(t, e)
			testassert.Eq(t, view2, view, "confirmation wrote the ledger")
			r := next.Recoveries[0]
			testassert.False(t, r.Mode != RecoverConfirm || r.FromCycle != r.ToCycle || r.FromState != state || next.Members[ids[0]].Confirmed == nil, "%+v", r)
			testassert.Len(t, coordinatorReconcile(t, root, next).BlockedMembers(), 0)
		})
	}
}

func TestConfirmationSurvivesAnUnreadableLedger(t *testing.T) {
	root := tempBoard(t)
	ids := []string{recoveryMember(t, root, "damage-a"), recoveryMember(t, root, "damage-b")}
	c := coordinatorReconcile(t, root, coordinatorClaim(t, root, ids...))
	gatePlan(t, root, ids, noReviewRequirements())
	mustCloseNA(t, root, "batch")
	testassert.NoErr(t, deadEndDone(t, root, ids[0]))
	testassert.NoErr(t, os.Remove(control(root, "groups", taskStartGroup, ids[0], "current.json")))
	c = coordinatorRequestAfter(t, root, c)
	testassert.NotNil(t, c.Members[ids[0]].Blocked, "%+v", c.Members[ids[0]])
	testassert.Len(t, coordinatorReconcile(t, root, recoverMember(t, root, c, ids[0])).BlockedMembers(), 0)
}

func TestWrapUpEvidenceRecordsOnceAndStopsGit(t *testing.T) {
	root := tempBoard(t)
	a := coordinatorCard(t, root, "evidence-a").Entry.TaskID
	b := coordinatorCard(t, root, "evidence-b").Entry.TaskID
	ids := []string{a, b}
	c := coordinatorClaim(t, root, ids...)
	gatePlan(t, root, ids, noReviewRequirements())
	mustCloseNA(t, root, "batch")
	d := prepareTestDispatch(t, root, coordinatorWrapInput(t, root, a, "wrap-once"))
	calls := 0
	verify := func(context.Context, CoordinatorGitFacts) error { calls++; return nil }
	reconcile := func() {
		t.Helper()
		c = mustReconcile(t, root, coordinatorRequest(t, root, c), verify)
		testassert.Len(t, c.BlockedMembers(), 0, "%+v", c.Members)
	}
	reconcile()
	for _, state := range []string{"working", "done"} {
		testassert.NoErr(t, testassert.ErrOf(dispatchMove(t, root, d, state)))
	}
	calls = 0
	reconcile()
	testassert.Eq(t, calls, 1, "an old wrap-up verifies once, got %d", calls)
	path := control(root, "groups", coordinatorGroup, wrapUpEvidenceName(d.Input.ID))
	e := testkit.ReadJSON[WrapUpGitEvidence](t, path)
	testassert.False(t, e.VerifiedBy != wrapUpVerifiedByReconcile || e.DispatchID != d.Input.ID, "%+v", e)
	verify = func(context.Context, CoordinatorGitFacts) error { t.Fatal("Git ran again"); return nil }
	reconcile()
	testkit.WriteFile(t, path, strings.Replace(testkit.ReadFile(t, path), d.Input.ID, "wrap-other", 1))
	broken := mustReconcile(t, root, coordinatorRequest(t, root, c), verify)
	testassert.NotNil(t, broken.Members[a].Blocked, "evidence of another dispatch passed: %+v", broken.Members[a])
}

func TestRejectedWrapUpGitBlocksOnlyThatMemberUntilConfirmed(t *testing.T) {
	root := tempBoard(t)
	a := coordinatorCard(t, root, "rejected-a").Entry.TaskID
	b := coordinatorCard(t, root, "rejected-b").Entry.TaskID
	ids := []string{a, b}
	c := coordinatorClaim(t, root, ids...)
	gatePlan(t, root, ids, noReviewRequirements())
	mustCloseNA(t, root, "batch")
	d := prepareTestDispatch(t, root, coordinatorWrapInput(t, root, a, "wrap-rejected"))
	for _, state := range []string{"working", "done"} {
		testassert.NoErr(t, testassert.ErrOf(dispatchMove(t, root, d, state)))
	}
	rejected := errors.New("integration left develop")
	rejectGit := func(context.Context, CoordinatorGitFacts) error { return rejected }
	c = mustReconcile(t, root, coordinatorRequest(t, root, c), rejectGit)
	testassert.False(t, c.Members[a].Blocked == nil || !strings.Contains(c.Members[a].Blocked.Reason, rejected.Error()) || c.Members[b].Blocked != nil, "%+v", maps.Collect(maps.All(c.Members)))
	testassert.Len(t, mustReconcile(t, root, coordinatorRequest(t, root, recoverMember(t, root, c, a)), rejectGit).BlockedMembers(), 0)
}

func TestConfirmationCoversOneCycle(t *testing.T) {
	s := Snapshot{Entry: Entry{TaskID: "x", State: "done"}, Text: "- STARTED_AT: now\n"}
	m := CoordinatorMember{Confirmed: &CoordinatorConfirmation{RecoveryID: "r", Cycle: planCycle(s)}}
	testassert.True(t, memberConfirmed(s, m), "confirmed cycle not accepted")
	m.Confirmed.Cycle = "other"
	testassert.False(t, memberConfirmed(s, m), "another cycle was accepted")
	s.Entry.State = "working"
	m.Confirmed.Cycle = planCycle(s)
	testassert.False(t, memberConfirmed(s, m), "a live member was accepted")
}

func TestRecoveredMemberReachesDone(t *testing.T) {
	for _, state := range []string{"working", "review"} {
		t.Run(state, func(t *testing.T) {
			root := tempBoard(t)
			ids := []string{recoveryMember(t, root, "finish-a"), recoveryMember(t, root, "finish-b")}
			id := ids[0]
			c := coordinatorReconcile(t, root, coordinatorClaim(t, root, ids...))
			gatePlan(t, root, ids, archiveRequirements())
			run := gateRun(t, root, archiveInput(ids, "finish-pmqa", "PMQA"), emptyFindings())
			assignGate(t, root, run, map[string][]string{})
			testassert.NoErr(t, testassert.ErrOf(gateClose(t, root, map[string]ReviewRoleConclusion{"PMQA": passRole(run)})))
			staleReclaim(t, root, id)
			if state == "review" {
				moveMember(t, root, id, "review")
			}
			c = coordinatorRequestAfter(t, root, c)
			testassert.Eq(t, transactionSnapshot(t, root, id).Entry.State, state)
			testassert.NotNil(t, c.Members[id].Blocked, "%+v", c.Members[id])
			c = recoverMember(t, root, c, id)
			s := transactionSnapshot(t, root, id)
			testassert.NoErr(t, testassert.ErrOf(BindExecutionCursor(root, s.Entry)))
			testassert.NoErr(t, testassert.ErrOf(BeginTakeover(root, s.Entry, TakeoverInput{Owner: "claude", Session: "claude new-session"})))
			testassert.NoErr(t, ConfirmTaskStart(root, s.Entry))
			p := appendBatch(t, root, deadEndRebind(t, root, id), id, "cycle-real", archiveRequirements())
			closeActualBatch(t, root, p, id, "cycle-real")
			testassert.NoErr(t, deadEndDone(t, root, id))
			testassert.NoErr(t, deadEndDone(t, root, ids[1]))
			testassert.Len(t, coordinatorRequestAfter(t, root, c).BlockedMembers(), 0)
		})
	}
}
