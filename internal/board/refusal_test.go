package board

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/statemachine/reviewplan"
	"github.com/dualface/kander/v2/internal/testassert"
)

// english renders the refusal texts in English so the tests can name the values.
func english(t *testing.T) {
	t.Helper()
	previous := config.CLILanguage()
	t.Setenv(config.EnvLangCLI, "1")
	t.Setenv(config.EnvLang, "en")
	config.ApplyLanguageArgument([]string{"kander", "--lang", "en"})
	t.Cleanup(func() {
		if previous == "" {
			config.ApplyLanguageArgument([]string{"kander"})
			return
		}
		config.ApplyLanguageArgument([]string{"kander", "--lang", previous})
	})
}

// requireRefusal requires a board error of the given code whose text holds every
// part in want and none in absent.
func requireRefusal(t *testing.T, err error, code string, want []string, absent ...string) {
	t.Helper()
	var e *Error
	testassert.False(t, !errors.As(err, &e) || e.Code != code, "want board code %s, got %v", code, err)
	for _, part := range want {
		testassert.Contains(t, e.Message, part, "%q missing from %q", part, e.Message)
	}
	for _, part := range absent {
		testassert.NotContains(t, e.Message, part, "%q must not appear in %q", part, e.Message)
	}
}

// R1: a close request names what differs from the view it closes.
func TestCloseRequestRefusal(t *testing.T) {
	english(t)
	root := tempBoard(t)
	id := gateCard(t, root, "close-refusal")
	gatePlan(t, root, []string{id}, noReviewRequirements())
	v, err := ReadReviewBatchView(root, "batch")
	testassert.NoErr(t, err)
	good := ReviewCloseRequest{BatchID: "batch", ExpectedRevision: v.Batch.Revision, ViewHash: ReviewViewDigest(v), Author: "coordinator", Roles: map[string]ReviewRoleConclusion{}}
	testassert.NoErr(t, testassert.ErrOf3(ReviewClosureEdges(v, good)))

	stale := good
	stale.ExpectedRevision = 41
	_, _, err = ReviewClosureEdges(v, stale)
	requireRefusal(t, err, "board.review_evidence_invalid", []string{"close target/revision/view CAS", "batch batch", "expected_revision is 41", "revision 1", "kander review aggregate"}, "view_hash is")

	other := good
	other.ViewHash = strings.Repeat("0", 64)
	_, _, err = ReviewClosureEdges(v, other)
	requireRefusal(t, err, "board.review_evidence_invalid", []string{"close target/revision/view CAS", "view_hash is " + other.ViewHash, "hashes to " + ReviewViewDigest(v), "stdout bytes"}, "expected_revision is")

	pasted := good
	pasted.ViewHash = "tok-pasted-by-mistake"
	_, _, err = ReviewClosureEdges(v, pasted)
	requireRefusal(t, err, "board.review_evidence_invalid", []string{"view_hash is <invalid>", "hashes to " + ReviewViewDigest(v)}, "tok-pasted-by-mistake")

	anyone := good
	anyone.BatchID = "another"
	_, _, err = ReviewClosureEdges(v, anyone)
	requireRefusal(t, err, "board.review_evidence_invalid", []string{"close target/revision/view CAS", "batch_id is another", "belongs to batch batch"})

	unsigned := good
	unsigned.Author = " "
	_, _, err = ReviewClosureEdges(v, unsigned)
	requireRefusal(t, err, "board.review_evidence_invalid", []string{"close author required", "author must not be empty"}, "CAS")
}

// R2: a close the kernel refuses with no cause found names the false facts, or the
// state conditions that do not hold.
func TestCloseKernelRefusal(t *testing.T) {
	english(t)
	state := reviewplan.State{Planned: true, Count: 2, Closed: []bool{false, true}, Touched: make([]bool, 2)}
	allTrue := reviewplan.Close{Revision: true, ViewHash: true, Conclusions: true, Git: true, Current: true, PreviousClosed: true, Bound: true}

	facts := allTrue
	facts.Git, facts.Bound = false, false
	requireRefusal(t, closeRefusal("plan-1", "b0", 0, facts, state), "board.review_evidence_invalid", []string{"batch close refused", "close", "Git, Bound"}, "CAS", "plan state")

	requireRefusal(t, closeRefusal("plan-1", "b1", 1, allTrue, state), "board.review_evidence_invalid", []string{"batch close refused", "every fact true", "batch b1 is already closed"}, "CAS")
	requireRefusal(t, closeRefusal("plan-1", "b2", 2, allTrue, state), "board.review_evidence_invalid", []string{"batch position 2 is not below the batch count 2"}, "CAS")
	unplanned := state
	unplanned.Planned = false
	requireRefusal(t, closeRefusal("plan-1", "b0", 0, allTrue, unplanned), "board.review_evidence_invalid", []string{"plan plan-1 is not planned"}, "CAS")
}

// R9: seal and append refusals the shell found no cause for are no CAS refusals.
func TestSealAndAppendKernelRefusal(t *testing.T) {
	english(t)
	state := reviewplan.State{Planned: true, Sealed: true, Count: 3, Closed: make([]bool, 3), Touched: make([]bool, 3)}
	params := reviewplan.Params{MaxBatch: 3}

	requireRefusal(t, sealRefusal("plan-1", state, reviewplan.Seal{Cas: true, AllAssigned: true, NoDropOwed: true, GroupCovered: true}), "board.review_evidence_invalid",
		[]string{"plan extension refused", "seal", "plan plan-1 is sealed"}, "CAS")
	requireRefusal(t, sealRefusal("plan-1", state, reviewplan.Seal{Cas: true, NoDropOwed: true}), "board.review_evidence_invalid",
		[]string{"AllAssigned"}, "CAS", "NoDropOwed")

	open := state
	open.Sealed = false
	full := reviewplan.Append{Cas: true, Binding: true, MembersActive: true, PreviousClosed: true, Requirements: true}
	requireRefusal(t, appendRefusal("plan-1", open, params, full), "board.review_evidence_invalid",
		[]string{"plan extension refused", "append", "the plan holds 3 batches and the kernel allows at most 3"}, "CAS", "sealed")
	requireRefusal(t, appendRefusal("plan-1", state, reviewplan.Params{MaxBatch: 5}, full), "board.review_evidence_invalid",
		[]string{"plan plan-1 is sealed"}, "CAS")

	gap := full
	gap.Binding, gap.PreviousClosed = false, false
	requireRefusal(t, appendRefusal("plan-1", open, params, gap), "board.review_evidence_invalid", []string{"Binding, PreviousClosed"}, "CAS", "allows at most")
	sealing := full
	sealing.Seal = true
	requireRefusal(t, appendRefusal("plan-1", open, params, sealing), "board.review_evidence_invalid", []string{"AllAssigned, NoDropOwed"}, "CAS")
}

// R10: a rebind request names the members it omits, the ones it names without a
// change, and the ones with another cycle.
func TestRebindRefusal(t *testing.T) {
	english(t)
	d1, d2, d3, d4, d5 := strings.Repeat("1", 64), strings.Repeat("2", 64), strings.Repeat("3", 64), strings.Repeat("4", 64), strings.Repeat("5", 64)
	a, b, c, d := "20260101-a-task", "20260101-b-task", "20260101-c-task", "20260101-d-task"
	changed := map[string]string{a: d1, b: d2, c: d3}
	requested := map[string]string{a: d1, c: d4, d: d5}
	err := rebindRefusal(changed, requested)
	requireRefusal(t, err, "board.review_evidence_invalid", []string{
		"cycle rebind CAS requires exactly all changed members",
		"copy rebind_cycles",
		b + "=" + d2,
		"did not change: " + d,
		c + ": " + d4 + ", " + d3,
		"kander review progress",
	}, a+"=")

	// A requested cycle that is no digest is not written back.
	err = rebindRefusal(map[string]string{a: d1}, map[string]string{a: "tok-pasted-by-mistake"})
	requireRefusal(t, err, "board.review_evidence_invalid", []string{a + ": <invalid>, " + d1}, "tok-pasted-by-mistake")
}

// R22: a review over a member that is not in working or review names the member
// and its state, and offers remove-member only to a card of a group that has not
// started.
func TestMemberStateRefusal(t *testing.T) {
	english(t)
	for _, tc := range []struct {
		state, group string
		remove       bool
		wait         bool
	}{
		{"backlog", "group-1", true, false},
		{"todo", "group-1", true, false},
		{"todo", "", false, true},
		{"done", "group-1", false, false},
		{"archived", "group-1", false, false},
		{"trash", "", false, false},
	} {
		t.Run(tc.state+"/"+tc.group, func(t *testing.T) {
			err := memberStateRefusal("task-m", tc.state, tc.group)
			want := []string{"task-m: working/review", "member task-m is in " + tc.state}
			var absent []string
			if tc.remove {
				want = append(want, "wait until task-m starts", "kander coordinator remove-member", "rules/snippets/commands/coordinator.md")
			} else {
				absent = append(absent, "remove-member")
			}
			if tc.wait {
				want = append(want, "wait until task-m starts")
			}
			requireRefusal(t, err, "board.review_evidence_invalid", want, absent...)
		})
	}
}

// R22 through the entrance: a plan over a card that has not started names it.
func TestReviewCardsRefusesMemberOutsideWorkingAndReview(t *testing.T) {
	english(t)
	root := tempBoard(t)
	s := transactionCard(t, root, "not-started", false)
	err := WithTransaction(root, reviewScope([]string{s.Entry.TaskID}, true), func(tx *Transaction) error {
		_, e := reviewCards(tx, []string{s.Entry.TaskID}, "en", "")
		return e
	})
	requireRefusal(t, err, "board.review_evidence_invalid", []string{s.Entry.TaskID + ": working/review", "member " + s.Entry.TaskID + " is in backlog"}, "remove-member")
}

func num(v uint64) string { return strconv.FormatUint(v, 10) }

const (
	firstToken  = "tok-first-9f3a41c2-secret"
	secondToken = "tok-second-77c10d5e-secret"
)

// secretFree requires that no token of the group appears in a refusal.
func secretFree(t *testing.T, err error) {
	t.Helper()
	testassert.Err(t, err, "no refusal")
	for _, secret := range []string{firstToken, secondToken, "someone-else-secret"} {
		testassert.NotContains(t, err.Error(), secret, "a token is written in %q", err)
	}
}

func claimWith(token string, c CoordinatorCheckpoint, ids ...string) CoordinatorClaim {
	return CoordinatorClaim{GroupID: coordinatorGroup, ExpectedRevision: c.Revision, ExpectedEpoch: c.Authority.Epoch, Owner: "successor", Token: token, Basis: "basis", Members: ids}
}

// R15: a claim names the revision or the epoch it got wrong, and the reused token
// only as reused. The values of the CAS appear only when the CAS fact fails.
func TestClaimRefusalNamesValues(t *testing.T) {
	english(t)
	root := tempBoard(t)
	id := coordinatorCard(t, root, "claim-values").Entry.TaskID
	c, err := ClaimCoordinator(context.Background(), root, CoordinatorClaim{GroupID: coordinatorGroup, Owner: "coordinator", Token: firstToken, Basis: "basis", Members: []string{id}})
	testassert.NoErr(t, err)

	stale := claimWith(secondToken, c, id)
	stale.ExpectedRevision = 9
	_, err = ClaimCoordinator(context.Background(), root, stale)
	secretFree(t, err)
	requireRefusal(t, err, "board.coordinator_conflict", []string{"claim CAS or reused token", "expected_revision is 9", "group " + coordinatorGroup + " is at revision 1", "kander coordinator show " + coordinatorGroup}, "expected_epoch", "the token is the same")

	fenced := claimWith(secondToken, c, id)
	fenced.ExpectedEpoch = 4
	_, err = ClaimCoordinator(context.Background(), root, fenced)
	secretFree(t, err)
	requireRefusal(t, err, "board.coordinator_conflict", []string{"claim CAS or reused token", "expected_epoch is 4", "coordinator epoch 1"}, "expected_revision", "same as the token")

	reused := claimWith(firstToken, c, id)
	_, err = ClaimCoordinator(context.Background(), root, reused)
	secretFree(t, err)
	requireRefusal(t, err, "board.coordinator_conflict", []string{"claim CAS or reused token", "the token is the same as the token of the current authority"}, "expected_revision", "expected_epoch", "kander coordinator show")
}

// R16 and R17: a reconcile names the missing checkpoint, the field of the
// authority that differs, or the stale revision; no token is written, and the
// CAS values appear only when the CAS fact fails.
func TestReconcileRefusalNamesValues(t *testing.T) {
	english(t)
	root := tempBoard(t)
	ids := []string{recoveryMember(t, root, "reconcile-a"), recoveryMember(t, root, "reconcile-b")}

	missing := CoordinatorReconcile{GroupID: coordinatorGroup, ExpectedRevision: 1, Authority: CoordinatorAuthority{Owner: "coordinator", Epoch: 1, Token: firstToken},
		Members: map[string]CoordinatorObservation{ids[0]: {Revision: 1}, ids[1]: {Revision: 1}}}
	_, err := ReconcileCoordinator(context.Background(), root, missing, nil)
	secretFree(t, err)
	requireRefusal(t, err, "board.coordinator_conflict", []string{"checkpoint missing", "group " + coordinatorGroup + " has no checkpoint", "kander coordinator claim"}, "stale coordinator authority")

	c0, err := ClaimCoordinator(context.Background(), root, CoordinatorClaim{GroupID: coordinatorGroup, Owner: "coordinator", Token: firstToken, Basis: "basis", Members: ids})
	testassert.NoErr(t, err)
	c0 = coordinatorReconcile(t, root, c0)
	moveMember(t, root, ids[0], "review")
	r := coordinatorRequest(t, root, c0)
	c1, err := ReconcileCoordinator(context.Background(), root, r, nil)
	testassert.NoErr(t, err)

	token := r
	token.Authority.Token = "someone-else-secret"
	owner := r
	owner.Authority.Owner = "someone-else"
	pasted := r
	pasted.Authority.Owner = firstToken
	epoch := r
	epoch.Authority.Epoch += 2
	for name, tc := range map[string]struct {
		request CoordinatorReconcile
		want    []string
		absent  []string
	}{
		"token":                 {token, []string{"stale coordinator authority", "the token differs"}, []string{"owner is", "epoch is", "expected_revision"}},
		"owner":                 {owner, []string{"stale coordinator authority", "owner is someone-else", "belongs to coordinator"}, []string{"the token differs", "epoch is", "expected_revision"}},
		"owner holding a token": {pasted, []string{"stale coordinator authority", "owner is <invalid>"}, []string{"the token differs", "epoch is", "expected_revision"}},
		"epoch":                 {epoch, []string{"stale coordinator authority", "epoch is 3", "authority is at epoch 1"}, []string{"the token differs", "owner is", "expected_revision"}},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := ReconcileCoordinator(context.Background(), root, tc.request, nil)
			secretFree(t, err)
			requireRefusal(t, err, "board.coordinator_conflict", tc.want, tc.absent...)
			requireCheckpointUnchanged(t, root, c1)
		})
	}

	// The authority holds and only the revision is stale: the request is no retry of the last one.
	stale := r
	o := stale.Members[ids[0]]
	o.Base = strings.Repeat("c", 40)
	stale.Members = map[string]CoordinatorObservation{ids[0]: o, ids[1]: r.Members[ids[1]]}
	_, err = ReconcileCoordinator(context.Background(), root, stale, nil)
	secretFree(t, err)
	requireRefusal(t, err, "board.coordinator_conflict", []string{"checkpoint CAS", "expected_revision is " + num(c0.Revision), "group " + coordinatorGroup + " is at revision " + num(c1.Revision), "last_request_hash", "kander coordinator show"}, "owner is", "epoch is", "the token differs")
	requireCheckpointUnchanged(t, root, c1)
}

// R18: a recovery names the revision, the epoch, or the room that fails, and is
// no CAS refusal when the CAS facts hold.
func TestRecoverRefusalNamesValues(t *testing.T) {
	english(t)
	root := tempBoard(t)
	ids, c := blockedGroup(t, root)
	revision := transactionRevision(t, root, ids[0])
	stale, fenced := recoverRequest(c, ids[0]), recoverRequest(c, ids[0])
	stale.ExpectedRevision = 1
	fenced.ExpectedEpoch = 6
	_, err := RecoverCoordinator(context.Background(), root, stale, revision)
	secretFree(t, err)
	requireRefusal(t, err, "board.coordinator_conflict", []string{"recover CAS", "names revision 1 of group " + coordinatorGroup, "checkpoint is at revision " + num(c.Revision), "kander coordinator show"}, "coordinator epoch")
	_, err = RecoverCoordinator(context.Background(), root, fenced, revision)
	secretFree(t, err)
	requireRefusal(t, err, "board.coordinator_conflict", []string{"recover CAS", "names coordinator epoch 6", "is at epoch " + num(c.Authority.Epoch)}, "names revision")

	// The CAS facts hold and the member is not blocked: the refusal is another one.
	_, err = RecoverCoordinator(context.Background(), root, recoverRequest(c, ids[1]), transactionRevision(t, root, ids[1]))
	requireRefusal(t, err, "board.recover_not_blocked", []string{ids[1]}, "recover CAS")
	requireCheckpointUnchanged(t, root, c)
}

// R19: the card below its mirror names both revisions, and the same block keeps its
// text, so a second reconcile of the same state writes no new checkpoint revision.
func TestMirrorRevisionRefusalIsStable(t *testing.T) {
	english(t)
	root := tempBoard(t)
	ids := []string{recoveryMember(t, root, "stable-a"), recoveryMember(t, root, "stable-b")}
	c := coordinatorReconcile(t, root, coordinatorClaim(t, root, ids...))
	err := WithTransaction(root, LockScope{Groups: []string{coordinatorGroup}, ExclusiveBoard: true}, func(tx *Transaction) error {
		current, _, e := readCheckpoint(tx, coordinatorGroup)
		if e != nil {
			return e
		}
		m := current.Members[ids[0]]
		m.Revision += 5
		current.Members[ids[0]] = m
		current.Revision++
		return putCheckpoint(tx, &current)
	})
	testassert.NoErr(t, err)
	mirror := storedCheckpoint(t, root).Members[ids[0]].Revision
	card := transactionRevision(t, root, ids[0])
	testassert.False(t, mirror <= card, "mirror %d card %d", mirror, card)
	err = WithTransaction(root, LockScope{Tasks: ids, Groups: []string{taskStartGroup, reviewControlGroup, dispatchRegistry}, ReadOnly: true}, func(tx *Transaction) error {
		s, e := tx.Snapshot(ids[0])
		if e != nil {
			return e
		}
		_, e = reconcileCoordinatorMember(context.Background(), tx, &coordinatorPass{}, ids[0], storedCheckpoint(t, root).Members[ids[0]], CoordinatorObservation{Revision: s.Revision})
		requireRefusal(t, e, "board.coordinator_conflict", []string{"member revision or execution cycle changed: " + ids[0], "below the revision " + num(mirror)})
		return nil
	})
	testassert.NoErr(t, err)
	first, err := ReconcileCoordinator(context.Background(), root, coordinatorRequest(t, root, storedCheckpoint(t, root)), nil)
	testassert.NoErr(t, err)
	block := first.Members[ids[0]].Blocked
	testassert.NotNil(t, block, "the member was not blocked")
	for _, part := range []string{"member revision or execution cycle changed: " + ids[0], "card is at revision " + num(card), "below the revision " + num(mirror)} {
		testassert.Contains(t, block.Reason, part, "%q missing from %q", part, block.Reason)
	}
	testassert.False(t, first.Revision <= c.Revision, "the block was not published: %d", first.Revision)
	second, err := ReconcileCoordinator(context.Background(), root, coordinatorRequest(t, root, first), nil)
	testassert.False(t, err != nil || second.Revision != first.Revision || second.Members[ids[0]].Blocked.Reason != block.Reason, "the same block changed the checkpoint: %v %+v", err, second)
	// The card is written again and stays below the mirror: the block keeps its
	// first text, so the checkpoint is not rewritten for a block that did not change.
	text := transactionSnapshot(t, root, ids[0])
	updateSnapshot(t, root, text, text.Text+"\nA note that advances the card revision.\n")
	if now := transactionRevision(t, root, ids[0]); now <= card || now >= mirror {
		t.Fatalf("card %d mirror %d", now, mirror)
	}
	third, err := ReconcileCoordinator(context.Background(), root, coordinatorRequest(t, root, second), nil)
	if err != nil || third.Revision != second.Revision || third.Members[ids[0]].Blocked.Reason != block.Reason {
		t.Fatalf("a block that stays the same rewrote the checkpoint: %v %+v", err, third.Members[ids[0]].Blocked)
	}
}

// R20: a dispatch request names its revision when only the revision is stale, and
// names the dispatch state when the revision holds and the kernel refuses.
func TestDispatchRefusalNamesValues(t *testing.T) {
	english(t)
	root := tempBoard(t)
	s := dispatchCard(t, root, "dispatch-values")
	d := prepareTestDispatch(t, root, dispatchInput(s, "values-one"))
	task, id := d.Input.TaskID, d.Input.ID
	stale := d.Revision + 3

	staleRevision := func(err error) {
		t.Helper()
		requireRefusal(t, err, "board.dispatch_conflict", []string{id, "the request names dispatch revision " + num(stale), "the dispatch is at revision " + num(d.Revision), "kander dispatch show"}, "the dispatch is in state", "card revision")
	}
	// Only the revision is stale.
	_, err := BeginDispatchAttempt(root, task, id, stale)
	staleRevision(err)
	_, err = ReauthorizeDispatch(root, task, id, stale)
	staleRevision(err)
	staleRevision(EndDispatch(root, task, id, stale, DispatchFailed, "stopped"))
	staleRevision(SettleDispatch(root, task, id, stale))

	// The dispatch revision holds and the card revision is stale.
	card := transactionSnapshot(t, root, task).Revision
	_, err = BeginDispatchAttempt(root, task, id, d.Revision, card+9)
	requireRefusal(t, err, "board.dispatch_conflict", []string{id, "the request names card revision " + num(card+9), "the card is at revision " + num(card)}, "dispatch revision", "the dispatch is in state")

	// The revision holds and the kernel refuses the phase: no revision is named.
	err = SettleDispatch(root, task, id, d.Revision)
	requireRefusal(t, err, "board.dispatch_conflict", []string{id, "the dispatch is in state", "execution epoch", "the card binds dispatch " + id}, "the request names", "kander dispatch settle")
}

// R20: an ended dispatch no longer binds the card, so a later request at the
// current revision is refused for its state alone.
func TestDispatchRefusalAfterEnd(t *testing.T) {
	english(t)
	root := tempBoard(t)
	s := dispatchCard(t, root, "dispatch-ended")
	d := prepareTestDispatch(t, root, dispatchInput(s, "ended-one"))
	task, id := d.Input.TaskID, d.Input.ID
	testassert.NoErr(t, EndDispatch(root, task, id, d.Revision, DispatchFailed, "stopped"))
	ended, err := ReadDispatch(root, task, id)
	testassert.NoErr(t, err)
	for name, run := range map[string]func() error{
		"end":         func() error { return EndDispatch(root, task, id, ended.Revision, DispatchFailed, "again") },
		"settle":      func() error { return SettleDispatch(root, task, id, ended.Revision) },
		"reauthorize": func() error { _, e := ReauthorizeDispatch(root, task, id, ended.Revision); return e },
	} {
		t.Run(name, func(t *testing.T) {
			err := run()
			requireRefusal(t, err, "board.dispatch_conflict", []string{id, "the dispatch is in state", "the card binds dispatch \"\""}, "the request names")
		})
	}
}

// R20: the wrap-up grant names the stale dispatch revision, and no revision when
// the revision holds and another fact fails.
func TestWrapUpGrantRefusalNamesValues(t *testing.T) {
	english(t)
	root, d, exit := wrapUpGrantFixture(t, true)
	task, id := d.Input.TaskID, d.Input.ID
	_, err := AuthorizeDispatchWrapUp(root, task, id, d.Revision+4, "coordinator", "the owner left", exit)
	requireRefusal(t, err, "board.dispatch_evidence_invalid", []string{"wrap-up authority conflict", "the request names dispatch revision " + num(d.Revision+4), "the dispatch is at revision " + num(d.Revision), "kander dispatch show " + task + " " + id}, "the dispatch is in state")

	_, err = AuthorizeDispatchWrapUp(root, task, id, d.Revision, " ", "the owner left", exit)
	requireRefusal(t, err, "board.dispatch_evidence_invalid", []string{"wrap-up authority conflict", "author and reason must both be given"}, "the request names", "the dispatch is in state")
}

// R20 as a unit: the text of a refused request is built from the request and the
// stored dispatch alone.
func TestDispatchRefusalParts(t *testing.T) {
	english(t)
	d := Dispatch{State: DispatchPrepared, Revision: 4}
	s := Snapshot{Revision: 12, Text: "- DISPATCH_ID: round-1\n- EXECUTION_EPOCH: 2\n"}
	both := strings.Join(dispatchRefusalParts(d, s, 2, []uint64{9}), "|")
	for _, part := range []string{"dispatch revision 2", "is at revision 4", "card revision 9", "is at revision 12"} {
		testassert.Contains(t, both, part, "%q missing from %q", part, both)
	}
	state := strings.Join(dispatchRefusalParts(d, s, 4, []uint64{12}), "|")
	testassert.False(t, strings.Contains(state, "the request names") || !strings.Contains(state, "the dispatch is in state"), state)
}

// R14: a stale revision or state of a card keeps the board code and names both values.
func TestStaleTaskRefusal(t *testing.T) {
	english(t)
	root := tempBoard(t)
	id := gateCard(t, root, "stale-task")
	s := transactionSnapshot(t, root, id)
	err := WithTransaction(root, LockScope{Tasks: []string{id}}, func(tx *Transaction) error {
		_, e := tx.Expect(id, "", s.Revision+7)
		return e
	})
	requireRefusal(t, err, "board.transaction_conflict", []string{id, "expected revision " + num(s.Revision+7), "current revision " + num(s.Revision), "kander show --json " + id, "re-read"}, "expected state")

	err = WithTransaction(root, LockScope{Tasks: []string{id}}, func(tx *Transaction) error {
		_, e := tx.Expect(id, "review", s.Revision+7)
		return e
	})
	requireRefusal(t, err, "board.transaction_conflict", []string{"expected revision " + num(s.Revision+7), "expected state review, current state working"})

	err = WithTransaction(root, LockScope{Tasks: []string{id}}, func(tx *Transaction) error {
		_, e := tx.Expect(id, "review", s.Revision)
		return e
	})
	requireRefusal(t, err, "board.transaction_conflict", []string{"expected state review, current state working"}, "expected revision")

	err = WithTransaction(root, LockScope{Tasks: []string{id}}, func(tx *Transaction) error {
		_, e := tx.Expect(id, "working", s.Revision+7)
		return e
	})
	requireRefusal(t, err, "board.transaction_conflict", []string{"expected revision " + num(s.Revision+7), "expected state working, current state working"})
}

// R14: kander move --expect-revision names the revision it expected.
func TestMoveExpectRevisionRefusal(t *testing.T) {
	english(t)
	root := tempBoard(t)
	id := gateCard(t, root, "move-expect")
	s := transactionSnapshot(t, root, id)
	expected := s.Revision + 3
	_, err := MoveWithOptions(s.Entry, root, "review", MoveOptions{ExpectedRevision: &expected})
	requireRefusal(t, err, "board.transaction_conflict", []string{id, "expected revision " + num(expected), "current revision " + num(s.Revision)})
}

// openPlan is a plan with one batch that is not sealed yet.
func openPlan(t *testing.T, root string, ids []string) ReviewPlan {
	t.Helper()
	p := ReviewPlan{Schema: 1, PlanID: "plan-" + ids[0], Author: "coordinator", Basis: "测试契约明确指定适用角色", CWD: "/repo", ReportLanguage: "en", TaskIDs: ids,
		Batches: []ReviewPlanBatch{{BatchID: "batch", TaskIDs: ids, Base: strings.Repeat("a", 40), TargetCommit: strings.Repeat("b", 40), Requirements: noReviewRequirements()}}}
	testassert.NoErr(t, CreateReviewPlan(root, p))
	return p
}

// R4 and R5: an advance names the revision and the targets that differ.
func TestAdvanceRefusals(t *testing.T) {
	english(t)
	root := tempBoard(t)
	id := gateCard(t, root, "advance-refusal")
	gatePlan(t, root, []string{id}, noReviewRequirements())
	registered, final := strings.Repeat("b", 40), strings.Repeat("c", 40)
	advance := func(revision uint64, a ReviewAdvance) error {
		a.Deliveries = map[string]string{final: id}
		return AdvanceReviewBatch(root, ReviewBatchAdvance{BatchID: "batch", ExpectedRevision: revision, Advance: a})
	}

	err := advance(9, ReviewAdvance{PreviousTarget: registered, Target: final, Reason: "member fix"})
	requireRefusal(t, err, "board.review_evidence_invalid", []string{"batch revision CAS conflict", "expected_revision is 9", "batch batch is at revision 1", "kander review aggregate"}, "target_commit")

	stale := strings.Repeat("e", 40)
	err = advance(1, ReviewAdvance{PreviousTarget: stale, Target: final, Reason: "member fix"})
	requireRefusal(t, err, "board.review_evidence_invalid", []string{"batch target CAS conflict", "previous_target is " + stale, "batch batch has target_commit " + registered}, "expected_revision")

	err = advance(1, ReviewAdvance{PreviousTarget: registered, Target: registered, Reason: " "})
	requireRefusal(t, err, "board.review_evidence_invalid", []string{"batch target invalid", "target " + registered + " equals previous_target", "reason must not be empty"}, "but batch batch has target_commit", "CAS")

	err = advance(1, ReviewAdvance{PreviousTarget: registered, Target: "abc", Reason: "member fix"})
	requireRefusal(t, err, "board.review_evidence_invalid", []string{"batch target invalid", "target <invalid> is not a full commit SHA"}, "CAS")

	err = AdvanceReviewBatch(root, ReviewBatchAdvance{BatchID: "missing-batch", ExpectedRevision: 1, Advance: ReviewAdvance{PreviousTarget: registered, Target: final, Reason: "member fix", Deliveries: map[string]string{final: id}}})
	requireRefusal(t, err, "board.review_evidence_invalid", []string{"missing batch: missing-batch"}, "CAS")
}

// R6: a run for another commit than the batch target names what the advance file lacks.
func TestRunAdvanceRefusal(t *testing.T) {
	english(t)
	root := tempBoard(t)
	id := gateCard(t, root, "run-advance-refusal")
	gatePlan(t, root, []string{id}, archiveRequirements())
	first := gateRun(t, root, archiveInput([]string{id}, "first", "PMQA"), emptyFindings())
	next := archiveInput([]string{id}, "second", "PMQA")
	next.Commit = strings.Repeat("c", 40)
	next.ReviewedCommit = first.Commit
	next.PreviousRunID = first.RunID

	_, _, err := PrepareReviewRun(root, next, nil, nil, archiveOriginals(), "test")
	requireRefusal(t, err, "board.review_evidence_invalid", []string{"batch target CAS conflict", "batch batch has target_commit " + first.Commit, "this run reviews " + next.Commit, "no --advance-file"})

	stale := strings.Repeat("e", 40)
	other := strings.Repeat("d", 40)
	_, _, err = PrepareReviewRun(root, next, nil, &ReviewAdvance{PreviousTarget: stale, Target: other, Reason: " ", Deliveries: map[string]string{other: id}}, archiveOriginals(), "test")
	requireRefusal(t, err, "board.review_evidence_invalid", []string{"previous_target is " + stale, "advance target " + other + " differs from the run commit " + next.Commit, "reason must not be empty"})
}

// R8: a plan extension names the revision when only the revision is wrong, and the
// sealed plan when only the plan is sealed.
func TestPlanExtensionRefusals(t *testing.T) {
	english(t)
	t.Run("only the revision", func(t *testing.T) {
		root := tempBoard(t)
		id := gateCard(t, root, "extend-cas")
		p := openPlan(t, root, []string{id})
		err := ExtendReviewPlan(root, ReviewPlanExtension{PlanID: p.PlanID, ExpectedRevision: 8, Seal: true, Author: "coordinator", Basis: "seal"})
		requireRefusal(t, err, "board.review_evidence_invalid", []string{"plan extension CAS/sealed conflict", "expected_revision is 8", "plan " + p.PlanID + " is at revision 1", "kander show --document reviews/plan.json"}, "is sealed", "Carrying Conclusions Forward")
	})
	t.Run("only the seal", func(t *testing.T) {
		root := tempBoard(t)
		id := gateCard(t, root, "extend-sealed")
		p := gatePlan(t, root, []string{id}, noReviewRequirements())
		batch := ReviewPlanBatch{BatchID: "second", PreviousBatchID: "batch", TaskIDs: []string{id}, Base: strings.Repeat("b", 40), TargetCommit: strings.Repeat("c", 40), Requirements: noReviewRequirements()}
		err := ExtendReviewPlan(root, ReviewPlanExtension{PlanID: p.PlanID, ExpectedRevision: 1, Batch: &batch, Author: "coordinator", Basis: "more"})
		requireRefusal(t, err, "board.review_evidence_invalid", []string{"plan extension CAS/sealed conflict", "plan " + p.PlanID + " is sealed", "rebind_cycles", "release_obligation", "append-cycle-batch", "Next step: plan " + p.PlanID + " stays sealed", "send that batch again without seal", "new card", "Carrying Conclusions Forward"}, "expected_revision", "at revision", "kander show --document reviews/plan.json")
	})
	t.Run("a plan that is not there", func(t *testing.T) {
		root := tempBoard(t)
		err := ExtendReviewPlan(root, ReviewPlanExtension{PlanID: "missing-plan", ExpectedRevision: 1, Seal: true, Author: "coordinator", Basis: "seal"})
		requireRefusal(t, err, "board.review_evidence_invalid", []string{"missing plan: missing-plan"}, "CAS")
	})
}

// R11: a sync request names the target it holds and the target the batch has.
func TestSyncTargetRefusal(t *testing.T) {
	english(t)
	root := tempBoard(t)
	id := gateCard(t, root, "sync-refusal")
	p := gatePlan(t, root, []string{id}, noReviewRequirements())
	drifted, wrong := strings.Repeat("c", 40), strings.Repeat("d", 40)
	driftBatchTarget(t, root, "batch", drifted)
	err := ExtendReviewPlan(root, ReviewPlanExtension{PlanID: p.PlanID, ExpectedRevision: 1, SyncTargets: map[string]string{"batch": wrong}, Author: "coordinator", Basis: "sync"})
	requireRefusal(t, err, "board.review_evidence_invalid", []string{"sync target CAS requires the current batch target", "sync_targets names " + wrong + " for batch batch", "target_commit is " + drifted, "plan_target and batch_target with kander review progress"})
}

// R12: a resolution of an unplanned batch names a missing plan, and the revision
// of the plan when it is stale.
func TestResolutionEntryRefusals(t *testing.T) {
	english(t)
	root := tempBoard(t)
	id := gateCard(t, root, "resolve-refusal")
	p := gatePlan(t, root, []string{id}, noReviewRequirements())
	resolve := func(plan string, revision uint64) error {
		x := ReviewPlanExtension{PlanID: plan, ExpectedRevision: revision, ResolveBatch: &ReviewBatchResolutionRequest{BatchID: "stray", CoveringBatchID: "batch"}}
		return WithTransaction(root, reviewScope([]string{id}, false), func(tx *Transaction) error {
			_, _, e := resolutionEntry(tx, x, func(ReviewPlan, batchResolutionFacts) error { return nil })
			return e
		})
	}
	requireRefusal(t, resolve("missing-plan", 1), "board.review_evidence_invalid", []string{"missing plan: missing-plan"}, "CAS")
	requireRefusal(t, resolve(p.PlanID, 6), "board.review_evidence_invalid", []string{"plan extension CAS/sealed conflict", "expected_revision is 6", "plan " + p.PlanID + " is at revision 1"})
}

// R13: a disposition whose previous record is not the last of its chain names the
// run, the finding, the task, and both records.
func TestDispositionPredecessorRefusal(t *testing.T) {
	english(t)
	f := newRecordFixture(t, "PMQA")
	f.assign(t)
	testassert.NoErr(t, f.submit(t, f.recordOf("one", f.a, f.gate, "rejected")))
	two := f.recordOf("two", f.a, f.gate, "rejected")
	two.PreviousRecordID = "one"
	testassert.NoErr(t, f.submit(t, two))
	stale := f.recordOf("three", f.a, f.gate, "rejected")
	stale.PreviousRecordID = "one"
	requireRefusal(t, f.submit(t, stale), "board.review_evidence_invalid", []string{
		"disposition predecessor CAS conflict", "run " + f.run.RunID, "finding " + f.gate.ID, "task " + f.a, "ends at record two", "previous_record_id is one", "kander review aggregate",
	})
	fresh := f.recordOf("four", f.b, f.gate, "rejected")
	fresh.PreviousRecordID = "one"
	requireRefusal(t, f.submit(t, fresh), "board.review_evidence_invalid", []string{"ends at record \"\"", "previous_record_id is one"})
	empty := f.recordOf("five", f.a, f.gate, "rejected")
	requireRefusal(t, f.submit(t, empty), "board.review_evidence_invalid", []string{"ends at record two", "previous_record_id is \"\""})

}

// R10 through the entrance: a rebind request naming a member whose cycle did not
// change is refused with the member and the matching next step.
func TestRebindRequestRefusal(t *testing.T) {
	english(t)
	root := tempBoard(t)
	id := gateCard(t, root, "rebind-refusal")
	p := gatePlan(t, root, []string{id}, noReviewRequirements())
	err := ExtendReviewPlan(root, ReviewPlanExtension{PlanID: p.PlanID, ExpectedRevision: 1, RebindCycles: map[string]string{id: "stale-cycle"}, Author: "coordinator", Basis: "rebind"})
	requireRefusal(t, err, "board.review_evidence_invalid", []string{"cycle rebind CAS requires exactly all changed members", "did not change: " + id, "no member's cycle changed"}, "kander review progress <CWD> <task-id> and write")
}
