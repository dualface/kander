package board

import (
	"math"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/statemachine/coordinator"
	"github.com/dualface/kander/v2/internal/statemachine/coordmember"
	"github.com/dualface/kander/v2/internal/statemachine/wrapupwitness"
	"github.com/dualface/kander/v2/internal/testassert"
)

func groupState(c CoordinatorCheckpoint) coordinator.State {
	return newGroupKernel(c, true, len(c.Members)).state
}

func mirrorState(m CoordinatorMember) coordmember.State { return newMirrorKernel(m).state }

func storedCheckpoint(t *testing.T, root string) CoordinatorCheckpoint {
	t.Helper()
	return mustReadCheckpoint(t, root, coordinatorGroup)
}

func requireCheckpointUnchanged(t *testing.T, root string, before CoordinatorCheckpoint) {
	t.Helper()
	testassert.DeepEq(t, before, storedCheckpoint(t, root), "a refused entrance changed the checkpoint")
}

func TestCoordinatorClaimRefinesKernel(t *testing.T) {
	t.Parallel()
	root := memBoard(t)
	id := coordinatorCard(t, root, "claim").Entry.TaskID
	r := CoordinatorClaim{GroupID: coordinatorGroup, Owner: "coordinator", Token: "session-one", Basis: "basis", Members: []string{id}}
	g := newGroupKernel(CoordinatorCheckpoint{}, false, 1)
	want, ok := g.step(g.claim(r, false, false, true, true))
	testassert.True(t, ok, "the kernel refused the first claim")

	c := mustClaim(t, root, r)
	testassert.False(t, groupState(c) != want || c.Revision != 1 || c.Authority.Epoch != 1, "%+v want %+v", c, want)

	g = newGroupKernel(c, true, 1)
	nextState, ok := g.step(g.claim(r, true, true, true, true))
	testassert.False(t, !ok || nextState != g.state, "replay: %+v %v", nextState, ok)
	testassert.DeepEq(t, mustClaim(t, root, r), c, "replay changed the checkpoint")

	take := CoordinatorClaim{GroupID: coordinatorGroup, ExpectedRevision: c.Revision, ExpectedEpoch: c.Authority.Epoch, Owner: "successor", Token: "session-two", Basis: "basis", Members: []string{id}}
	want, ok = g.step(g.claim(take, false, false, true, true))
	testassert.True(t, ok, "the kernel refused the takeover")

	next := mustClaim(t, root, take)
	testassert.False(t, groupState(next) != want || next.Revision != 2 || next.Authority.Epoch != 2 || next.LastRequestHash != "", "%+v want %+v", next, want)
}

func TestCoordinatorClaimRefusals(t *testing.T) {
	t.Parallel()
	root := memBoard(t)
	id := coordinatorCard(t, root, "claim-refused").Entry.TaskID
	first := CoordinatorClaim{GroupID: coordinatorGroup, ExpectedRevision: 1, Owner: "coordinator", Token: "session-one", Basis: "basis", Members: []string{id}}
	testassert.ErrContains(t, testassert.ErrOf(ClaimCoordinator(t.Context(), root, first)), "claim CAS")

	g := newGroupKernel(CoordinatorCheckpoint{}, false, 1)
	testassert.False(t, testassert.OkOf(g.step(g.claim(first, false, false, true, true))), "the kernel took a first claim at revision 1")

	first.ExpectedRevision = 0
	c := mustClaim(t, root, first)
	other := coordinatorCard(t, root, "claim-late").Entry.TaskID
	good := CoordinatorClaim{GroupID: coordinatorGroup, ExpectedRevision: c.Revision, ExpectedEpoch: c.Authority.Epoch, Owner: "successor", Token: "session-two", Basis: "basis", Members: []string{id}}
	g = newGroupKernel(c, true, 1)
	for name, tc := range map[string]struct {
		change func(*CoordinatorClaim)
		fact   func(*coordinator.Claim)
		msg    string
	}{
		"stale revision": {func(r *CoordinatorClaim) { r.ExpectedRevision-- }, nil, "claim CAS"},
		"stale epoch":    {func(r *CoordinatorClaim) { r.ExpectedEpoch++ }, nil, "claim CAS"},
		"same token":     {func(r *CoordinatorClaim) { r.Token = "session-one" }, nil, "claim CAS"},
		"new members":    {func(r *CoordinatorClaim) { r.Members = []string{id, other} }, func(e *coordinator.Claim) { e.MembersOk = false }, "cannot change membership"},
		"group changed":  {func(r *CoordinatorClaim) {}, func(e *coordinator.Claim) { e.Membership = false }, "membership changed"},
	} {
		t.Run(name, func(t *testing.T) {
			r := good
			tc.change(&r)
			testassert.ErrContains(t, testassert.ErrOf(ClaimCoordinator(t.Context(), root, r)), tc.msg)

			e := g.claim(r, false, r.Token == "session-one", true, true)
			if tc.fact != nil {
				tc.fact(&e)
			}
			next, ok := g.step(e)
			testassert.False(t, ok || next != g.state, "the kernel took the claim: %+v", next)

			requireCheckpointUnchanged(t, root, c)
		})
	}
}

func TestCoordinatorKernelLargeCounters(t *testing.T) {
	t.Parallel()
	for _, rev := range []uint64{1<<31 - 1, 1 << 31, 1 << 40, math.MaxUint64 - 1, math.MaxUint64} {
		c := CoordinatorCheckpoint{Revision: rev, Authority: CoordinatorAuthority{Epoch: rev / 2, Token: "t"}, ClaimHash: "h", Members: map[string]CoordinatorMember{"a": {}}}
		g := newGroupKernel(c, true, 1)
		r := CoordinatorClaim{ExpectedRevision: rev, ExpectedEpoch: rev / 2, Token: "other"}
		next, ok := g.step(g.claim(r, false, false, true, true))
		room := rev != math.MaxUint64
		testassert.Eq(t, ok, room, "rev %d: accepted=%v want %v", rev, ok, room)
		testassert.False(t, ok && (g.revOut(next.Rev) != rev+1 || g.epochOut(next.Epoch) != rev/2+1), "rev %d: %d %d", rev, g.revOut(next.Rev), g.epochOut(next.Epoch))

		for _, wrong := range []uint64{0, rev - 1, rev + 1, math.MaxUint64 - 7, 1 << 63} {
			if wrong == rev {
				continue
			}
			bad := r
			bad.ExpectedRevision = wrong
			testassert.False(t, testassert.OkOf(g.step(g.claim(bad, false, false, true, true))), "rev %d: the kernel took revision %d", rev, wrong)
		}
	}

	for _, rev := range []uint64{5, 1 << 31, 1 << 40, math.MaxUint64 - 2} {
		k := newMirrorKernel(CoordinatorMember{Revision: rev, TransitionSeq: rev})
		testassert.False(t, k.refuseRevision(rev) || k.refuseRevision(rev+1) || !k.refuseRevision(rev-1), "revision order lost at %d", rev)
		testassert.False(t, k.refuseChain(rev+1, false) || !k.refuseChain(rev-1, false) || !k.refuseChain(rev, true), "chain order lost at %d", rev)
	}
}

func TestCoordinatorReconcileRefinesKernels(t *testing.T) {
	t.Parallel()
	root := memBoard(t)
	ids := []string{recoveryMember(t, root, "refine-a"), recoveryMember(t, root, "refine-b")}
	c0 := coordinatorReconcile(t, root, coordinatorClaim(t, root, ids...))
	staleReclaim(t, root, ids[0])
	moveMember(t, root, ids[1], "review")
	r := coordinatorRequest(t, root, c0)
	c1 := mustReconcile(t, root, r, nil)
	g := newGroupKernel(c0, true, 2)
	want, ok := g.step(g.reconcile(c0, r, reconcileFacts{membersOk: true, membership: true, recoveries: true, changed: true, blockedAfter: 1}))
	testassert.False(t, !ok || groupState(c1) != want || c1.Revision != c0.Revision+1 || c1.Authority.Epoch != c0.Authority.Epoch, "%+v %+v", groupState(c1), want)

	blocked := mirrorState(c0.Members[ids[0]])
	nextBlock, _ := coordmember.Step(blocked, coordmember.Block{}, newMirrorKernel(c0.Members[ids[0]]).params)
	testassert.Eq(t, nextBlock, mirrorState(c1.Members[ids[0]]))

	s := transactionSnapshot(t, root, ids[1])
	nextAccept, ok := newMirrorKernel(c0.Members[ids[1]]).accept(s, c0.Members[ids[1]], c1.Members[ids[1]])
	testassert.False(t, !ok || nextAccept != mirrorState(c1.Members[ids[1]]) || c1.Members[ids[1]].State != "review", "%+v %v", nextAccept, ok)

	for range 3 {
		testassert.DeepEq(t, mustReconcile(t, root, coordinatorRequest(t, root, c1), nil), c1, "a repeated block changed the checkpoint")
	}
	g = newGroupKernel(c1, true, 2)
	unchanged, ok := g.step(g.reconcile(c1, coordinatorRequest(t, root, c1), reconcileFacts{membersOk: true, membership: true, recoveries: true, blockedAfter: 1}))
	testassert.False(t, !ok || unchanged != g.state, "an unchanged reconcile wrote: %+v", unchanged)

	listed := map[string]string{}
	testassert.NoErr(t, ReadBlockedMembers(t.Context(), root, coordinatorGroup, listed))
	testassert.MapLen(t, listed, int(groupState(c1).Blocked))
}

func TestCoordinatorReconcileRetryAndRefusals(t *testing.T) {
	t.Parallel()
	root := memBoard(t)
	ids := []string{recoveryMember(t, root, "retry-a"), recoveryMember(t, root, "retry-b")}
	c0 := coordinatorReconcile(t, root, coordinatorClaim(t, root, ids...))
	moveMember(t, root, ids[0], "review")
	r := coordinatorRequest(t, root, c0)
	c1 := mustReconcile(t, root, r, nil)
	testassert.Eq(t, c1.Revision, c0.Revision+1)

	g := newGroupKernel(c1, true, 2)
	retryState, ok := g.step(g.reconcile(c1, r, reconcileFacts{membersOk: true, membership: true, recoveries: true}))
	testassert.False(t, !ok || retryState != g.state, "the retry of the last request: %+v %v", retryState, ok)
	testassert.DeepEq(t, mustReconcile(t, root, r, nil), c1)

	stale, forged, owner, epoch := r, r, r, r
	stale.Members = map[string]CoordinatorObservation{ids[0]: r.Members[ids[0]], ids[1]: r.Members[ids[1]]}
	o := stale.Members[ids[0]]
	o.Base = sha("c")
	stale.Members[ids[0]] = o
	forged.Authority.Token = "someone-else"
	owner.Authority.Owner = "someone-else"
	epoch.Authority.Epoch++
	for name, tc := range map[string]struct {
		request CoordinatorReconcile
		msg     string
	}{
		"another request at an old revision": {stale, "checkpoint CAS"},
		"token":                              {forged, "stale coordinator authority"},
		"owner":                              {owner, "stale coordinator authority"},
		"epoch":                              {epoch, "stale coordinator authority"},
	} {
		t.Run(name, func(t *testing.T) {
			testassert.ErrContains(t, testassert.ErrOf(ReconcileCoordinator(t.Context(), root, tc.request, nil)), tc.msg)

			requireCheckpointUnchanged(t, root, c1)
			if strings.Contains(tc.msg, "authority") {
				testassert.True(t, g.refuseAuthority(c1, tc.request), "the kernel took the authority")
			} else {
				testassert.True(t, g.refuseRevision(c1, tc.request), "the kernel took the revision")
			}
		})
	}

	moveMember(t, root, ids[1], "review")
	mustReconcile(t, root, coordinatorRequest(t, root, c1), nil)
	c2 := storedCheckpoint(t, root)
	late := coordinatorRequest(t, root, c2)
	late.Members[ids[1]] = CoordinatorObservation{Revision: late.Members[ids[1]].Revision - 1}
	testassert.Err(t, testassert.ErrOf(ReconcileCoordinator(t.Context(), root, late, nil)), "a stale observation was a verdict")
	testassert.True(t, newGroupKernel(c2, true, 2).refuseRequest(c2, late), "the kernel took a request with a request-level failure")

	requireCheckpointUnchanged(t, root, c2)
}

func TestCoordinatorAllBlockedIsCommitted(t *testing.T) {
	t.Parallel()
	root := memBoard(t)
	id := recoveryMember(t, root, "all-blocked")
	c := coordinatorReconcile(t, root, coordinatorClaim(t, root, id))
	staleReclaim(t, root, id)
	r := coordinatorRequest(t, root, c)
	next, err := ReconcileCoordinator(t.Context(), root, r, nil)
	requireBlockedErr(t, err)
	g := newGroupKernel(c, true, 1)
	want, ok := g.step(g.reconcile(c, r, reconcileFacts{membersOk: true, membership: true, recoveries: true, changed: true, blockedAfter: 1}))
	testassert.False(t, !ok || groupState(next) != want || !allBlocked(next) || allBlocked(c), "%+v %v", want, ok)
}

func TestCoordinatorMemberRefusesRegression(t *testing.T) {
	t.Parallel()
	root := memBoard(t)
	ids := []string{recoveryMember(t, root, "regress-a"), recoveryMember(t, root, "regress-b")}
	c := coordinatorReconcile(t, root, coordinatorClaim(t, root, ids...))
	old := c.Members[ids[0]]
	old.Revision += 5
	testassert.NoErr(t, WithTransaction(root, LockScope{Tasks: ids, Groups: []string{taskStartGroup, reviewControlGroup, dispatchRegistry}, ReadOnly: true}, func(tx *Transaction) error {
		s, e := tx.Snapshot(ids[0])
		if e != nil {
			return e
		}
		testassert.True(t, newMirrorKernel(old).refuseRevision(s.Revision), "the kernel took a card below its mirror")
		_, e = reconcileCoordinatorMember(t.Context(), tx, &coordinatorPass{}, ids[0], old, CoordinatorObservation{Revision: s.Revision})
		testassert.ErrContains(t, e, "member revision or execution cycle changed")
		return nil
	}))

	m := c.Members[ids[1]]
	m.TransitionSeq = ledgerOf(t, root, ids[1]).end() + 3
	testassert.ErrContains(t, testassert.ErrOf(coordinatorChainPosition(ledgerOf(t, root, ids[1]), m)), "execution chain regressed")
	testassert.True(t, newMirrorKernel(m).refuseChain(m.TransitionSeq-3, false), "the kernel took a chain below the mirror")

	m.TransitionSeq = ledgerOf(t, root, ids[1]).end()
	pos, err := coordinatorChainPosition(ledgerOf(t, root, ids[1]), m)
	testassert.NoErr(t, err)
	testassert.Eq(t, pos, m.TransitionSeq)
}

func TestCoordinatorRecoverRefinesKernels(t *testing.T) {
	t.Parallel()
	root := memBoard(t)
	ids, c := blockedGroup(t, root)
	s := transactionSnapshot(t, root, ids[0])
	r := recoverRequest(c, ids[0])
	g := newGroupKernel(c, true, 2)
	want, ok := g.step(g.recoverEvent(r, c, true, true, true, true))
	testassert.True(t, ok, "the kernel refused the recovery")

	next, err := RecoverCoordinator(t.Context(), root, r, s.Revision)
	testassert.False(t, err != nil || groupState(next) != want || next.Revision != c.Revision+1 || next.Authority.Epoch != c.Authority.Epoch || next.LastRequestHash != "", "%+v %v want %+v", groupState(next), err, want)

	got := mirrorState(next.Members[ids[0]])
	testassert.False(t, got.Blocked || got.Confirmed || got.Col != coordmember.ColWorking, "a reset leaves a blocked or confirmed member: %+v", got)

	step, ok := newMirrorKernel(c.Members[ids[0]]).recoverReset(s, next.Members[ids[0]], true)
	testassert.False(t, !ok || step != mirrorState(next.Members[ids[0]]), "%+v %v want %+v", step, ok, mirrorState(next.Members[ids[0]]))
	testassert.Err(t, testassert.ErrOf(ReconcileCoordinator(t.Context(), root, coordinatorRequest(t, root, c), nil)), "a request that read the revision before the recovery was accepted")
}

func TestCoordinatorConfirmRefinesKernels(t *testing.T) {
	t.Parallel()
	root := memBoard(t)
	ids := []string{recoveryMember(t, root, "confirm-k-a"), recoveryMember(t, root, "confirm-k-b")}
	c := coordinatorReconcile(t, root, coordinatorClaim(t, root, ids...))
	gatePlan(t, root, ids, noReviewRequirements())
	mustCloseNA(t, root, "batch")
	staleReclaim(t, root, ids[0])
	relocateCards(t, root, "done", ids[0])
	c = coordinatorRequestAfter(t, root, c)
	testassert.NotNil(t, c.Members[ids[0]].Blocked, "no block")

	s := transactionSnapshot(t, root, ids[0])
	r := recoverRequest(c, ids[0])
	next, err := RecoverCoordinator(t.Context(), root, r, s.Revision)
	testassert.NoErr(t, err)

	want, ok := newGroupKernel(c, true, 2).step(newGroupKernel(c, true, 2).recoverEvent(r, c, true, true, true, true))
	testassert.False(t, !ok || groupState(next) != want, "%+v %v", want, ok)

	m := next.Members[ids[0]]
	step, ok := newMirrorKernel(c.Members[ids[0]]).recoverConfirm(s, m, true, true)
	testassert.False(t, !ok || step != mirrorState(m) || !step.Confirmed || step.Blocked || step.Col != coordmember.ColDone, "%+v %v want %+v", step, ok, mirrorState(m))

	after := coordinatorReconcile(t, root, next)
	testassert.False(t, !testassert.OkOf(newMirrorKernel(next.Members[ids[0]]).acceptConfirmed(transactionSnapshot(t, root, ids[0]), next.Members[ids[0]])) || len(after.BlockedMembers()) != 0, "%+v", after.Members[ids[0]])
}

func TestCoordinatorRecoverKernelRefusals(t *testing.T) {
	t.Parallel()
	root := memBoard(t)
	ids, c := blockedGroup(t, root)
	g := newGroupKernel(c, true, 2)
	good := recoverRequest(c, ids[0])
	revision := transactionRevision(t, root, ids[0])
	stale, fenced := good, good
	stale.ExpectedRevision--
	fenced.ExpectedEpoch++
	for name, r := range map[string]CoordinatorRecover{"stale revision": stale, "fenced epoch": fenced} {
		t.Run(name, func(t *testing.T) {
			testassert.ErrContains(t, testassert.ErrOf(RecoverCoordinator(t.Context(), root, r, revision)), "recover CAS")
			testassert.False(t, testassert.OkOf(g.probe().step(g.recoverEvent(r, c, true, true, true, true))), "the kernel took the recovery")

			requireCheckpointUnchanged(t, root, c)
		})
	}
	testassert.ErrContains(t, testassert.ErrOf(RecoverCoordinator(t.Context(), root, recoverRequest(c, ids[1]), transactionRevision(t, root, ids[1]))), ids[1])
	testassert.False(t, !newMirrorKernel(c.Members[ids[1]]).refuseBlocked() || newMirrorKernel(c.Members[ids[0]]).refuseBlocked(), "the mirror kernel misjudged which member is blocked")
	testassert.False(t, testassert.OkOf(g.step(g.recoverEvent(good, c, true, false, true, true))), "the kernel recovered a member that is not blocked")

	k := newMirrorKernel(c.Members[ids[0]])
	testassert.False(t, testassert.OkOf(k.step(coordmember.RecoverReset{CardCol: coordmember.ColEarly, NewRev: k.state.Rev, Ok: true})), "reset of an early column")
	testassert.False(t, testassert.OkOf(k.step(coordmember.RecoverConfirm{CardCol: coordmember.ColEarly, NewRev: k.state.Rev})), "confirm of an early column")
	testassert.False(t, testassert.OkOf(k.step(coordmember.RecoverReset{CardCol: coordmember.ColDone, NewRev: k.state.Rev, Ok: true})), "reset of a finished card")
	testassert.False(t, testassert.OkOf(k.step(coordmember.RecoverConfirm{CardCol: coordmember.ColWorking, NewRev: k.state.Rev})), "confirm of a working card")

	requireCheckpointUnchanged(t, root, c)
}

func TestCoordinatorWrapUpRefusalIsTheKernelQuery(t *testing.T) {
	t.Parallel()
	root := memBoard(t)
	ids, c := blockedGroup(t, root)
	testassert.False(t, !wrapUpBlocked(c) || wrapUpBlocked(newGroupCheckpointWithoutBlocks(c)), "the wrap-up query misjudged the blocked members")
	testassert.NoErr(t, WithTransaction(root, LockScope{Tasks: ids, Groups: []string{coordinatorGroup}, ReadOnly: true}, func(tx *Transaction) error {
		testassert.ErrContains(t, refuseBlockedWrapUp(tx, DispatchInput{TaskID: ids[1], Evidence: DispatchEvidence{WrapUp: &DispatchWrapUpBinding{}}}), ids[0])
		return nil
	}))

	next := recoverMember(t, root, c, ids[0])
	testassert.False(t, wrapUpBlocked(next) || groupState(next).Blocked != 0, "%+v", groupState(next))
}

func newGroupCheckpointWithoutBlocks(c CoordinatorCheckpoint) CoordinatorCheckpoint {
	cleared := c
	cleared.Members = map[string]CoordinatorMember{}
	for id, m := range c.Members {
		m.Blocked = nil
		cleared.Members[id] = m
	}
	return cleared
}

func TestWrapUpWitnessIsImmutable(t *testing.T) {
	t.Parallel()
	root := memBoard(t)
	id := coordinatorCard(t, root, "witness").Entry.TaskID
	coordinatorClaim(t, root, id)
	e := WrapUpGitEvidence{Schema: wrapUpEvidenceSchema, DispatchID: "wrap-immutable", TaskID: id, Epoch: 1, VerifiedBy: wrapUpVerifiedByCompletion, VerifiedAt: "2026-11-16T00:00:00Z"}
	testassert.NoErr(t, WithTransaction(root, LockScope{Groups: []string{coordinatorGroup}}, func(tx *Transaction) error {
		return putWrapUpEvidence(tx, coordinatorGroup, e)
	}))

	err := WithTransaction(root, LockScope{Groups: []string{coordinatorGroup}}, func(tx *Transaction) error {
		return putWrapUpEvidence(tx, coordinatorGroup, e)
	})
	testassert.ErrContains(t, err, "immutable wrap-up Git evidence")

	w := newWitnessKernel(false)
	next, ok := w.step(wrapupwitness.Complete{EpochSame: true, Verified: true})
	testassert.False(t, !ok || !next.Written, "%+v %v", next, ok)
	testassert.False(t, testassert.OkOf(newWitnessKernel(true).step(wrapupwitness.Complete{EpochSame: true, Verified: true})), "the kernel wrote a witness twice")
	testassert.False(t, testassert.OkOf(w.step(wrapupwitness.Complete{EpochSame: false, Verified: true})), "the kernel wrote a witness for a stale epoch")
	testassert.True(t, testassert.OkOf(newWitnessKernel(true).step(wrapupwitness.Reconcile{Completed: true, Valid: true})), "a recorded wrap-up asked for Git")
	testassert.False(t, testassert.OkOf(newWitnessKernel(true).step(wrapupwitness.Reconcile{Completed: true, Valid: false, Verified: true})), "an invalid record passed")
}

func TestCoordinatorAcceptedReconcileClearsTheBlock(t *testing.T) {
	t.Parallel()
	root := memBoard(t)
	id := recoveryMember(t, root, "clears")
	other := recoveryMember(t, root, "clears-other")
	c := coordinatorReconcile(t, root, coordinatorClaim(t, root, id, other))
	blocked := blockStaleRound(t, root, c, id, nil)
	testassert.False(t, !mirrorState(blocked.Members[id]).Blocked || groupState(blocked).Blocked != 1, "%+v", blocked.Members[id])

	next := coordinatorReconcile(t, root, blocked)
	step, ok := newMirrorKernel(blocked.Members[id]).accept(transactionSnapshot(t, root, id), blocked.Members[id], next.Members[id])
	testassert.False(t, !ok || step.Blocked || step != mirrorState(next.Members[id]) || groupState(next).Blocked != 0, "%+v %v", step, ok)

	want := mirrorState(c.Members[id])
	want.Blocked = true
	kept := blocked.Members[id]
	testassert.False(t, kept.Blocked == nil || mirrorState(kept) != want, "a block moved the mirror: %+v", kept)
}

func TestCoordinatorTerminalMemberRefinesKernel(t *testing.T) {
	t.Parallel()
	root := memBoard(t)
	a := coordinatorCard(t, root, "terminal-rounds").Entry.TaskID
	b := coordinatorCard(t, root, "terminal-plain").Entry.TaskID

	rest := coordinatorCard(t, root, "terminal-rest").Entry.TaskID
	c := coordinatorClaim(t, root, a, b, rest)
	d := prepareTestDispatch(t, root, dispatchInput(transactionSnapshot(t, root, a), "terminal-round"))
	c = coordinatorReconcile(t, root, c)
	for _, state := range []string{"working", "review"} {
		testassert.NoErr(t, testassert.ErrOf(dispatchMove(t, root, d, state)))
	}
	for _, id := range []string{a, b} {
		mustMove(t, root, transactionSnapshot(t, root, id).Entry, "archived", MoveOptions{Result: "cancelled", Reason: "stop", Decision: "user"})
	}
	next := coordinatorReconcile(t, root, c)
	for id, hasRounds := range map[string]bool{a: true, b: false} {
		old, m := c.Members[id], next.Members[id]
		s := transactionSnapshot(t, root, id)
		step, ok := newMirrorKernel(old).acceptTerminal(s, old, m, hasRounds)
		testassert.False(t, !ok || step != mirrorState(m) || step.Col != coordmember.ColArchived || step.Blocked, "%s: %+v %v want %+v", id, step, ok, mirrorState(m))
		testassert.False(t, hasRounds && (m.DispatchSeq != 1 || step.Dseq != 1), "%s: rounds not counted: %+v", id, m)
		testassert.False(t, !hasRounds && m.DispatchSeq != old.DispatchSeq, "%s: the round position moved with no rounds: %+v", id, m)
	}

	old, regressed := next.Members[a], next.Members[b]
	old.Revision += 5
	regressed.TransitionSeq = ledgerOf(t, root, b).end() + 3
	testassert.NoErr(t, WithTransaction(root, LockScope{Tasks: []string{a, b}, Groups: []string{taskStartGroup, reviewControlGroup, dispatchRegistry}, ReadOnly: true}, func(tx *Transaction) error {
		for id, tc := range map[string]struct {
			mirror CoordinatorMember
			msg    string
		}{a: {old, "member revision or execution cycle changed"}, b: {regressed, "execution chain regressed"}} {
			s, e := tx.Snapshot(id)
			if e != nil {
				return e
			}
			_, e = reconcileTerminalMember(t.Context(), tx, s, tc.mirror, CoordinatorObservation{Revision: s.Revision})
			if id == b {
				testassert.ErrContains(t, e, tc.msg, id)
				testassert.True(t, newMirrorKernel(tc.mirror).refuseChain(ledgerOf(t, root, b).end(), false), "the kernel took a chain below the mirror")
			} else {
				testassert.True(t, newMirrorKernel(tc.mirror).refuseRevision(s.Revision), "the kernel took a card below its mirror")
				testassert.ErrContains(t, testassert.ErrOf(reconcileCoordinatorMember(t.Context(), tx, &coordinatorPass{}, id, tc.mirror, CoordinatorObservation{Revision: s.Revision})), tc.msg, id)
			}
		}
		return nil
	}))
}
