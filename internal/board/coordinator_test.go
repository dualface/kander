package board

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/testassert"
)

const coordinatorGroup = "20260908-coordinator-test-group"

func coordinatorCard(t *testing.T, root, slug string) Snapshot {
	t.Helper()
	s := dispatchCard(t, root, slug)
	testassert.NoErr(t, WithTransaction(root, LockScope{Tasks: []string{s.Entry.TaskID}}, func(tx *Transaction) error {
		text, e := setMetadata(s.Text, "TASK_GROUP", coordinatorGroup)
		if e != nil {
			return e
		}
		return tx.Put(s.Entry.TaskID, "spec.md", text)
	}))
	return transactionSnapshot(t, root, s.Entry.TaskID)
}

func coordinatorClaim(t *testing.T, root string, ids ...string) CoordinatorCheckpoint {
	t.Helper()
	c, e := ClaimCoordinator(context.Background(), root, CoordinatorClaim{GroupID: coordinatorGroup, Owner: "coordinator", Token: "session-one", Basis: "测试编排授权", Members: ids})
	testassert.Nil(t, e, e)
	return c
}

func coordinatorRequest(t *testing.T, root string, c CoordinatorCheckpoint) CoordinatorReconcile {
	t.Helper()
	r := CoordinatorReconcile{GroupID: c.GroupID, ExpectedRevision: c.Revision, Authority: c.Authority, Members: map[string]CoordinatorObservation{}}
	for id := range c.Members {
		s := transactionSnapshot(t, root, id)
		o := CoordinatorObservation{Revision: s.Revision}
		if a := authFrom(s.Text); a.DispatchID != "" {
			d, e := ReadDispatch(root, id, a.DispatchID)
			testassert.Nil(t, e, e)
			o.DispatchID, o.Epoch, o.Base = a.DispatchID, a.Epoch, d.Input.Base
			if d.Completed != nil {
				o.DeliveryCommit = d.Completed.DeliveryCommit
			}
		}
		r.Members[id] = o
	}
	return r
}

func coordinatorReconcile(t *testing.T, root string, c CoordinatorCheckpoint) CoordinatorCheckpoint {
	t.Helper()
	next, e := ReconcileCoordinator(context.Background(), root, coordinatorRequest(t, root, c), nil)
	testassert.Nil(t, e, e)
	return next
}

// coordinatorOnlyBlocked requires that a failed reconcile added blocks and moved
// no mirror.
func coordinatorOnlyBlocked(t *testing.T, before, after CoordinatorCheckpoint) {
	t.Helper()
	testassert.NotEq(t, len(after.BlockedMembers()), 0, "no member blocked")
	for id, m := range after.Members {
		m.Blocked = nil
		testassert.DeepEq(t, m, before.Members[id], "a failure moved the mirror of %s", id)
	}
}

func TestCoordinatorConcurrentClaimAndFencing(t *testing.T) {
	root := tempBoard(t)
	s := coordinatorCard(t, root, "race")
	requests := []CoordinatorClaim{
		{GroupID: coordinatorGroup, Owner: "one", Token: "one", Basis: "授权", Members: []string{s.Entry.TaskID}},
		{GroupID: coordinatorGroup, Owner: "two", Token: "two", Basis: "授权", Members: []string{s.Entry.TaskID}},
	}
	var wg sync.WaitGroup
	results := make(chan CoordinatorCheckpoint, 2)
	for _, r := range requests {
		wg.Add(1)
		go func(r CoordinatorClaim) {
			defer wg.Done()
			c, e := ClaimCoordinator(context.Background(), root, r)
			if e == nil {
				results <- c
			}
		}(r)
	}
	wg.Wait()
	close(results)
	var first CoordinatorCheckpoint
	count := 0
	for c := range results {
		first = c
		count++
	}
	testassert.Eq(t, count, 1, "writers=%d", count)
	oldRequest := coordinatorRequest(t, root, first)
	r := CoordinatorClaim{GroupID: coordinatorGroup, ExpectedRevision: first.Revision, ExpectedEpoch: first.Authority.Epoch, Owner: "successor", Token: "new-session", Basis: "明确恢复同组", Members: []string{s.Entry.TaskID}}
	next, e := ClaimCoordinator(context.Background(), root, r)
	testassert.Nil(t, e, e)
	testassert.False(t, next.Authority.Epoch != first.Authority.Epoch+1 || !reflect.DeepEqual(next.Members, first.Members), "takeover lost cursor")
	if _, e = ReconcileCoordinator(context.Background(), root, oldRequest, nil); e == nil {
		t.Fatal("old coordinator wrote")
	}
	replay, e := ClaimCoordinator(context.Background(), root, r)
	if e != nil || !reflect.DeepEqual(replay, next) {
		t.Fatal("claim replay advanced epoch", e)
	}
	if _, e = ClaimCoordinator(context.Background(), root, requests[0]); e == nil {
		t.Fatal("stale initial claim reclaimed authority")
	}
}

func TestCoordinatorSnapshotCompletesLostRoundTripOnce(t *testing.T) {
	root := tempBoard(t)
	s := coordinatorCard(t, root, "roundtrip")
	c := coordinatorClaim(t, root, s.Entry.TaskID)
	d := prepareTestDispatch(t, root, dispatchInput(s, "one-round"))
	c = coordinatorReconcile(t, root, c)
	testassert.True(t, c.Members[s.Entry.TaskID].Dispatch.PendingConfirmation, "prepared confirmed")
	stale := coordinatorRequest(t, root, c)
	for _, state := range []string{"working", "review"} {
		if _, e := dispatchMove(t, root, d, state); e != nil {
			t.Fatal(e)
		}
	}
	// Recreate all consumer state from the checkpoint after executor/subscriber
	// restart; no working edge was observed and notify need not have returned.
	c, e := ReadCoordinatorCheckpoint(root, coordinatorGroup)
	testassert.Nil(t, e, e)
	r := coordinatorRequest(t, root, c)
	next, e := ReconcileCoordinator(context.Background(), root, r, nil)
	testassert.Nil(t, e, e)
	m := next.Members[s.Entry.TaskID]
	testassert.False(t, m.Dispatch.PendingConfirmation || m.Dispatch.PendingDelivery || m.DeliveryCommit != strings.Repeat("b", 40), m)
	before, e := operationRecords(root)
	testassert.Nil(t, e, e)
	for range 3 {
		replay, e := ReconcileCoordinator(context.Background(), root, r, nil)
		if e != nil || !reflect.DeepEqual(replay, next) {
			t.Fatal("duplicate changed checkpoint", e)
		}
		next = coordinatorReconcile(t, root, next)
	}
	after, e := operationRecords(root)
	if e != nil || len(before) != len(after) {
		t.Fatal("duplicate transaction", e)
	}
	if _, e = ReconcileCoordinator(context.Background(), root, stale, nil); e == nil {
		t.Fatal("reordered stale event overwrote completion")
	}
	if _, e = ReadSnapshot(root, s.Entry.TaskID); e != nil {
		t.Fatal(e)
	}
}

func TestCoordinatorRejectsUnprovenFactsWithoutWrites(t *testing.T) {
	for _, kind := range []string{"wrong-id", "old-epoch", "old-base", "old-delivery", "unknown-member", "old-revision"} {
		t.Run(kind, func(t *testing.T) {
			root := tempBoard(t)
			s := coordinatorCard(t, root, "invalid")
			c := coordinatorClaim(t, root, s.Entry.TaskID)
			d := prepareTestDispatch(t, root, dispatchInput(s, "round"))
			for _, state := range []string{"working", "review"} {
				if _, e := dispatchMove(t, root, d, state); e != nil {
					t.Fatal(e)
				}
			}
			r := coordinatorRequest(t, root, c)
			o := r.Members[s.Entry.TaskID]
			switch kind {
			case "wrong-id":
				o.DispatchID = "other"
			case "old-epoch":
				o.Epoch++
			case "old-base":
				o.Base = strings.Repeat("c", 40)
			case "old-delivery":
				o.DeliveryCommit = strings.Repeat("c", 40)
			case "unknown-member":
				r.Members["20260908-unknown-task"] = o
			case "old-revision":
				o.Revision--
			}
			r.Members[s.Entry.TaskID] = o
			if _, e := ReconcileCoordinator(context.Background(), root, r, nil); e == nil {
				t.Fatal("invalid evidence accepted")
			}
			after, e := ReadCoordinatorCheckpoint(root, c.GroupID)
			testassert.Nil(t, e, e)
			// A bad observation of one member is a verdict on it; a bad request
			// is not, so it leaves the checkpoint alone.
			if kind == "unknown-member" || kind == "old-revision" {
				testassert.DeepEq(t, c, after, "a refused request changed the cursor")
				return
			}
			coordinatorOnlyBlocked(t, c, after)
		})
	}
}

func TestCoordinatorMembershipAndCorruptionStop(t *testing.T) {
	root := tempBoard(t)
	s := coordinatorCard(t, root, "member")
	c := coordinatorClaim(t, root, s.Entry.TaskID)
	coordinatorCard(t, root, "added")
	if _, e := ReconcileCoordinator(context.Background(), root, coordinatorRequest(t, root, c), nil); e == nil {
		t.Fatal("unknown group member silently omitted")
	}
	p := control(root, "groups", c.GroupID, "checkpoint.json")
	data, e := os.ReadFile(p)
	testassert.Nil(t, e, e)
	data = []byte(strings.Replace(string(data), `"state": "review"`, `"state": "done"`, 1))
	testassert.Nil(t, os.WriteFile(p, data, 0600))
	if _, e = ReadCoordinatorCheckpoint(root, c.GroupID); e == nil {
		t.Fatal("damaged checkpoint accepted")
	}
	testassert.Nil(t, os.Remove(p))
	if e = os.Symlink(filepath.Join(t.TempDir(), "outside"), p); e != nil {
		t.Skip(e)
	}
	if _, e = ReadCoordinatorCheckpoint(root, c.GroupID); e == nil {
		t.Fatal("reparse checkpoint accepted")
	}
}

func TestCoordinatorDeadlinePreservesCursor(t *testing.T) {
	root := tempBoard(t)
	s := coordinatorCard(t, root, "deadline")
	c := coordinatorClaim(t, root, s.Entry.TaskID)
	r := coordinatorRequest(t, root, c)
	locks, e := acquire(root, LockScope{ExclusiveBoard: true})
	testassert.Nil(t, e, e)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	_, e = ReconcileCoordinator(ctx, root, r, nil)
	testassert.NoErr(t, locks.close())
	testassert.ErrIs(t, e, context.DeadlineExceeded)
	after, e := ReadCoordinatorCheckpoint(root, c.GroupID)
	if e != nil || !reflect.DeepEqual(c, after) {
		t.Fatal("deadline changed checkpoint", e)
	}
}

func TestCoordinatorAdvancesOnlyFromPersistedRoundAndEpoch(t *testing.T) {
	root := tempBoard(t)
	s := coordinatorCard(t, root, "advance")
	c := coordinatorClaim(t, root, s.Entry.TaskID)
	d := prepareTestDispatch(t, root, dispatchInput(s, "first-round"))
	c = coordinatorReconcile(t, root, c)
	for _, state := range []string{"working", "review"} {
		if _, e := dispatchMove(t, root, d, state); e != nil {
			t.Fatal(e)
		}
	}
	// Another authorized coordinator may have prepared the successor before
	// this session saw the first completion. The old original must close it.
	d = prepareTestDispatch(t, root, dispatchInput(transactionSnapshot(t, root, s.Entry.TaskID), "next-round"))
	c = coordinatorReconcile(t, root, c)
	testassert.Eq(t, c.Members[s.Entry.TaskID].Dispatch.ID, "next-round", "missed completion blocked legitimate successor")
	next, e := ReauthorizeDispatch(root, s.Entry.TaskID, d.Input.ID, d.Revision)
	testassert.Nil(t, e, e)
	c = coordinatorReconcile(t, root, c)
	testassert.Eq(t, c.Members[s.Entry.TaskID].Dispatch.Epoch, next.Authorization.Epoch, "existing takeover original not consumed")
	if _, e = dispatchMove(t, root, d, "working"); e == nil {
		t.Fatal("old execution grant remained usable")
	}
	// A missing isolation original prevents adoption of another epoch.
	last, e := ReauthorizeDispatch(root, s.Entry.TaskID, next.Input.ID, next.Revision)
	testassert.Nil(t, e, e)
	path := filepath.Join(transactionSnapshot(t, root, s.Entry.TaskID).Entry.Path, dispatchPath(last.Input.ID, "execution-"+strconv.FormatUint(next.Authorization.Epoch, 10)))
	testassert.Nil(t, os.Remove(path))
	if _, e = ReconcileCoordinator(context.Background(), root, coordinatorRequest(t, root, c), nil); e == nil {
		t.Fatal("new epoch accepted without isolation original")
	}
}

func TestReconcileReadsEveryRoundItMissed(t *testing.T) {
	root := tempBoard(t)
	s := coordinatorCard(t, root, "missed-rounds")
	id := s.Entry.TaskID
	c := coordinatorClaim(t, root, id)
	x := completedRound(t, root, id, "round-x")
	c = coordinatorReconcile(t, root, c)
	if c.Members[id].Dispatch == nil || c.Members[id].Dispatch.ID != x.Input.ID {
		t.Fatalf("mirror %+v", c.Members[id])
	}
	y := prepareTestDispatch(t, root, dispatchInput(transactionSnapshot(t, root, id), "round-y"))
	testassert.NoErr(t, EndDispatch(root, id, y.Input.ID, y.Revision, DispatchCancelled, "drop"))
	next := coordinatorReconcile(t, root, c)
	m := next.Members[id]
	testassert.False(t, m.Dispatch != nil || m.DispatchSeq != 2 || len(m.ReleasedDispatches) != 1, "mirror %+v", m)
}

func TestReconcileAcceptsAChainOfUnobservedRecords(t *testing.T) {
	root := tempBoard(t)
	moved := startedCard(t, root, "unobserved-chain")
	id := moved.TaskID
	c := coordinatorClaim(t, root, id)
	// The launcher, a takeover and an adoption all finish between two reconciles.
	testassert.NoErr(t, testassert.ErrOf(RecordExecutionWindow(root, moved, "tmux:a:b:c", "")))
	testassert.NoErr(t, testassert.ErrOf(UnresolveExecution(root, moved, "", "late failure")))
	s := bound(t, root, id)
	testassert.NoErr(t, testassert.ErrOf(BeginTakeover(root, s.Entry, TakeoverInput{Owner: "claude", Session: "claude next", Decision: "user"})))
	testassert.NoErr(t, testassert.ErrOf(UnresolveExecution(root, s.Entry, "", "second failure")))
	testassert.NoErr(t, testassert.ErrOf(AdoptExecution(root, bound(t, root, id), "user")))
	next := coordinatorReconcile(t, root, c)
	m := next.Members[id]
	testassert.False(t, m.AwaitingStart || m.Cycle != planCycle(transactionSnapshot(t, root, id)) || m.TransitionSeq != ledgerOf(t, root, id).end(), "mirror %+v", m)
}

// A member with an unfinished start waits. The attempt refuses a dispatch, so
// no round can bind it, and reconcile stays clean.
func TestUnresolvedStartWaitsWithoutADispatch(t *testing.T) {
	for _, status := range []string{ExecutionPending, ExecutionUnresolved} {
		t.Run(status, func(t *testing.T) {
			root := tempBoard(t)
			moved := startedCard(t, root, "waiting-start")
			id := moved.TaskID
			if status == ExecutionUnresolved {
				testassert.NoErr(t, testassert.ErrOf(UnresolveExecution(root, moved, "", "late failure")))
			}
			c := coordinatorClaim(t, root, id)
			s := transactionSnapshot(t, root, id)
			testassert.NoErr(t, testassert.ErrOf(MoveEntry(s.Entry, root, "review")))
			var e *Error
			if _, err := PrepareDispatch(root, dispatchInput(transactionSnapshot(t, root, id), "waiting-round")); !errors.As(err, &e) || e.Code != "board.dispatch_start_unfinished" {
				t.Fatalf("err=%v", err)
			}
			next := coordinatorReconcile(t, root, c)
			m := next.Members[id]
			testassert.False(t, !m.AwaitingStart || m.Dispatch != nil, "mirror %+v", m)
		})
	}
}

func TestReconcileRejectsAChangeNoLinkRecords(t *testing.T) {
	for name, field := range map[string]string{"owner": FieldOwner, "session": FieldSession, "window": FieldWindow, "cycle": FieldStartedAt} {
		t.Run(name, func(t *testing.T) {
			root := tempBoard(t)
			moved := startedCard(t, root, "unrecorded-change")
			id := moved.TaskID
			testassert.NoErr(t, ConfirmTaskStart(root, moved))
			c := coordinatorClaim(t, root, id)
			c = coordinatorReconcile(t, root, c)
			s := transactionSnapshot(t, root, id)
			text, err := setMetadata(s.Text, field, "forged")
			testassert.NoErr(t, err)
			testassert.NoErr(t, fixtureWrite(root, s.Entry, text))
			var blocked *CoordinatorBlockedError
			if _, err = ReconcileCoordinator(t.Context(), root, coordinatorRequest(t, root, c), nil); !errors.As(err, &blocked) || !strings.Contains(err.Error(), "without lifecycle handoff") {
				t.Fatalf("err=%v", err)
			}
		})
	}
}

func TestTerminalMemberNeedsNoStartFacts(t *testing.T) {
	for _, target := range []string{"archived", "trash"} {
		t.Run(target, func(t *testing.T) {
			root := tempBoard(t)
			a := coordinatorTodo(t, root, "terminal-a")
			b := coordinatorTodo(t, root, "terminal-b")
			c := coordinatorClaim(t, root, a.Entry.TaskID, b.Entry.TaskID)
			moved, err := MoveWithOptions(a.Entry, root, "working", MoveOptions{Owner: "codex"})
			testassert.NoErr(t, err)
			result := map[string]string{"archived": "cancelled", "trash": "trashed"}[target]
			testassert.NoErr(t, testassert.ErrOf(MoveWithOptions(moved, root, target, MoveOptions{Result: result, Reason: "stop", Decision: "user"})))
			next := coordinatorReconcile(t, root, c)
			if m := next.Members[a.Entry.TaskID]; m.State != target || m.AwaitingStart {
				t.Fatalf("mirror %+v", m)
			}
		})
	}
}

func TestUpdateCannotMoveACardAcrossACheckpoint(t *testing.T) {
	root := tempBoard(t)
	member := coordinatorTodo(t, root, "frozen-member")
	outsider := transactionCard(t, root, "late-member", false)
	coordinatorClaim(t, root, member.Entry.TaskID)
	refuse := func(s Snapshot, group string) {
		t.Helper()
		text, err := setMetadata(s.Text, FieldTaskGroup, group)
		testassert.NoErr(t, err)
		var e *Error
		err = UpdateDocument(root, s.Entry.TaskID, UpdateOptions{Document: "spec.md", Text: text, ExpectedRevision: s.Revision, ContractDecision: "user"})
		testassert.False(t, !errors.As(err, &e) || e.Code != "board.update_group_checkpointed", "err=%v", err)
	}
	refuse(outsider, coordinatorGroup)
	refuse(member, "20261031-other-group")
}

func TestCoordinatorCompletedFixSurvivesClosedBatchRestart(t *testing.T) {
	for _, damage := range []string{"author", "report", "closure", "assignment"} {
		t.Run(damage, func(t *testing.T) {
			root, c, in, run, record := coordinatorAdvancedFix(t)
			roles := map[string]ReviewRoleConclusion{}
			for _, role := range []string{"PMQA"} {
				input := archiveInput([]string{in.TaskID}, "passing-"+strings.ToLower(role), role)
				input.Commit = record.FixCommit
				input.PreviousRunID, input.ReviewedCommit = run.RunID, run.Commit
				passing := gateRun(t, root, input, emptyFindings())
				assignGate(t, root, passing, map[string][]string{})
				roles[role] = passRole(passing)
			}
			testassert.NoErr(t, testassert.ErrOf(gateClose(t, root, roles)))
			// There is deliberately no wrap-up intent. Restart from the persisted
			// pre-closure checkpoint and the still-current completed fix receipt.
			c, err := ReadCoordinatorCheckpoint(root, c.GroupID)
			testassert.NoErr(t, err)
			r := coordinatorRequest(t, root, c)
			next, err := ReconcileCoordinator(context.Background(), root, r, nil)
			testassert.NoErr(t, err, "closed batch blocked historical completion")
			m := next.Members[in.TaskID]
			if m.Review.Status != "closed" || m.DeliveryCommit != record.FixCommit || m.Dispatch.PendingDelivery || m.Dispatch.ID != in.ID {
				t.Fatal("closed history lost completed round", m)
			}
			before, err := operationRecords(root)
			testassert.NoErr(t, err)
			for range 2 {
				replay, err := ReconcileCoordinator(context.Background(), root, r, nil)
				if err != nil || !reflect.DeepEqual(replay, next) {
					t.Fatal("duplicate changed closed cursor", err)
				}
			}
			after, err := operationRecords(root)
			if err != nil || len(before) != len(after) {
				t.Fatal("duplicate created transaction", err)
			}
			// Test the closed gate directly as well: old targets alone must not be
			// the reason creation and transport remain forbidden.
			testassert.Err(t, WithTransaction(root, reviewScope([]string{in.TaskID}, true), func(tx *Transaction) error {
				_, e := reviewRunForMutation(tx, run.RunID)
				return e
			}), "closed run still mutable")
			testassert.Err(t, ValidateDispatchEvidence(root, in.TaskID, in.ID), "closed fix still sendable")
			copy := in
			copy.ID = "another-fix"
			testassert.Err(t, testassert.ErrOf(PrepareDispatch(root, copy)), "closed fix recreated")
			s := transactionSnapshot(t, root, in.TaskID)
			path := map[string]string{
				"author":     filepath.Join(s.Entry.Path, dispositionPath(record)),
				"report":     filepath.Join(s.Entry.Path, "reviews", run.RunID, "report.md"),
				"closure":    filepath.Join(s.Entry.Path, "reviews", "batches", run.BatchID, "closed.json"),
				"assignment": filepath.Join(s.Entry.Path, "reviews", run.RunID, "assignment.json"),
			}[damage]
			testassert.NoErr(t, os.Remove(path))
			testassert.Err(t, testassert.ErrOf(ReconcileCoordinator(context.Background(), root, r, nil)), "damaged historical original accepted")
			actual, err := ReadCoordinatorCheckpoint(root, c.GroupID)
			testassert.NoErr(t, err)
			coordinatorOnlyBlocked(t, next, actual)
		})
	}
}

func TestFixRefusesFutureRunInPreparationAndReconcile(t *testing.T) {
	useEnglish(t)
	root, c, in, first, record := coordinatorAdvancedFix(t)
	next := first.ReviewInput
	next.RunID, next.PreviousRunID = "pm-after-delivery", first.RunID
	next.Commit, next.ReviewedCommit = record.FixCommit, first.Commit
	findings := emptyFindings()
	findings.Findings = []ReviewFinding{{ID: "later-finding", Tier: "medium", Text: "New finding", Evidence: "file.go:2"}}
	run := gateRun(t, root, next, findings)
	assignGate(t, root, run, map[string][]string{"later-finding": {in.TaskID}})
	ref := DispatchFindingReference{FindingRef: FindingRef{run.RunID, "later-finding"}, PreviousRunID: first.RunID}
	in.Evidence.Fix.Findings = []DispatchFindingReference{ref}

	newRound := in
	newRound.ID = "future-run-prepare"
	before := transactionSnapshot(t, root, in.TaskID)
	_, err := PrepareDispatch(root, newRound)
	wantLines(t, err, "not at or after run commit", run.Commit)
	after := transactionSnapshot(t, root, in.TaskID)
	testassert.False(t, before.Revision != after.Revision || before.Text != after.Text, "rejected preparation changed its card")
	if _, err := os.Stat(filepath.Join(after.Entry.Path, "dispatches", newRound.ID)); !os.IsNotExist(err) {
		t.Fatalf("rejected preparation wrote a round: %v", err)
	}

	// Simulate a stored round with matching copies that both cite a future run.
	for _, name := range []string{"intent", "state"} {
		path := filepath.Join(after.Entry.Path, dispatchPath(in.ID, name))
		raw, err := os.ReadFile(path)
		testassert.NoErr(t, err)
		var d Dispatch
		testassert.NoErr(t, json.Unmarshal(raw, &d))
		d.Input.Evidence.Fix.Findings = []DispatchFindingReference{ref}
		testassert.NoErr(t, os.WriteFile(path, []byte(reviewJSON(d)), 0600))
	}
	d, err := ReadDispatch(root, in.TaskID, in.ID)
	testassert.NoErr(t, err)
	blocked, err := ReconcileCoordinator(context.Background(), root, coordinatorRequest(t, root, c), nil)
	m := blocked.Members[in.TaskID]
	testassert.False(t, err == nil || m.Blocked == nil || !strings.Contains(m.Blocked.Reason, "not at or after run commit") || !strings.Contains(m.Blocked.Reason, run.Commit), "reconcile did not block on the future run: %v, %+v", err, m.Blocked)
	got, err := ReadDispatch(root, in.TaskID, in.ID)
	testassert.False(t, err != nil || !reflect.DeepEqual(got, d) || transactionSnapshot(t, root, in.TaskID).Revision != after.Revision, "blocked reconcile changed the round or the card: %v", err)
}

func TestFixRunChronologyWithRepeatedTargets(t *testing.T) {
	useEnglish(t)
	run := ReviewRun{ReviewInput: ReviewInput{RunID: "run", Commit: "r", TaskIDs: []string{"task"}}}
	ref := DispatchFindingReference{FindingRef: FindingRef{RunID: "run", FindingID: "finding"}}
	for _, tc := range []struct {
		name    string
		targets []string
		base    string
		want    string
	}{
		{"base on both sides", []string{"b", "r", "b"}, "b", ""},
		{"run on both sides", []string{"r", "b", "r"}, "b", ""},
		{"equal positions", []string{"b", "r", "r"}, "r", ""},
		{"all base occurrences precede run", []string{"b", "b", "r"}, "b", "not at or after"},
		{"base absent", []string{"r", "r"}, "b", "not at or after"},
		{"run absent", []string{"b", "b"}, "b", "not on the advance chain"},
		{"chain unavailable", nil, "b", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			check := fixRunCheck{in: DispatchInput{TaskID: "task", Base: tc.base}, targets: tc.targets}
			got := check.problems(run, ref)
			testassert.False(t, tc.want == "" && len(got) != 0 || tc.want != "" && (len(got) != 1 || !strings.Contains(got[0], tc.want)), "unexpected chronology diagnostics: %v (want %q)", got, tc.want)
		})
	}
}

func coordinatorTodo(t *testing.T, root, slug string) Snapshot {
	t.Helper()
	s := transactionCard(t, root, slug, false)
	text, err := setMetadata(strings.ReplaceAll(readyText(s), "<FILL_IN>", "fixture"), "TASK_GROUP", coordinatorGroup)
	testassert.NoErr(t, err)
	text = strings.Replace(text, "- TASK_BRANCH:", "- TASK_BRANCH: coordinator-cycle-test", 1)
	updateSnapshot(t, root, s, text)
	s = transactionSnapshot(t, root, s.Entry.TaskID)
	testassert.NoErr(t, testassert.ErrOf(MoveEntry(s.Entry, root, "todo")))
	return transactionSnapshot(t, root, s.Entry.TaskID)
}

func TestCoordinatorBindsFirstStartFromCompleteMemberSnapshot(t *testing.T) {
	for _, fast := range []bool{false, true} {
		t.Run(map[bool]string{false: "working", true: "missed-working"}[fast], func(t *testing.T) {
			root := tempBoard(t)
			a := coordinatorCard(t, root, "running")
			b := coordinatorTodo(t, root, "waiting")
			c := coordinatorClaim(t, root, a.Entry.TaskID, b.Entry.TaskID)
			testassert.True(t, c.Members[b.Entry.TaskID].AwaitingStart, "todo member has no explicit waiting state")
			history := control(root, "groups", c.GroupID, "checkpoints", "1.json")
			original, err := os.ReadFile(history)
			testassert.NoErr(t, err)
			testassert.NoErr(t, testassert.ErrOf(MoveWithOptions(b.Entry, root, "working", MoveOptions{Owner: "codex"})))
			if fast {
				s := transactionSnapshot(t, root, b.Entry.TaskID)
				testassert.NoErr(t, testassert.ErrOf(MoveEntry(s.Entry, root, "review")))
			}
			// Recovery reclaims only coordinator authority; it must preserve the
			// waiting cursor until the same snapshot path proves the first start.
			c, err = ClaimCoordinator(context.Background(), root, CoordinatorClaim{GroupID: c.GroupID, ExpectedRevision: c.Revision, ExpectedEpoch: c.Authority.Epoch, Owner: "restarted", Token: "restart", Basis: "恢复编排", Members: checkpointIDs(c)})
			testassert.NoErr(t, err)
			r := coordinatorRequest(t, root, c)
			next, err := ReconcileCoordinator(context.Background(), root, r, nil)
			testassert.NoErr(t, err, "first start blocked full group recovery")
			started := transactionSnapshot(t, root, b.Entry.TaskID)
			testassert.False(t, next.Members[b.Entry.TaskID].AwaitingStart || next.Members[b.Entry.TaskID].Cycle != planCycle(started) || next.Revision != c.Revision+1 || !reflect.DeepEqual(next.Members[a.Entry.TaskID], c.Members[a.Entry.TaskID]), "first start did not bind exactly once")
			replay, err := ReconcileCoordinator(context.Background(), root, r, nil)
			if err != nil || !reflect.DeepEqual(replay, next) {
				t.Fatal("replay changed binding", err)
			}
			after, err := os.ReadFile(history)
			if err != nil || string(after) != string(original) {
				t.Fatal("first start rewrote checkpoint history", err)
			}
			// Simulate an unauthorized replacement of a producer-managed field.
			testassert.NoErr(t, WithTransaction(root, LockScope{Tasks: []string{b.Entry.TaskID}}, func(tx *Transaction) error {
				text, e := setMetadata(started.Text, FieldStartedAt, "2000-01-01 00:00")
				if e != nil {
					return e
				}
				return tx.Put(b.Entry.TaskID, "spec.md", text)
			}))
			testassert.NoErr(t, testassert.ErrOf(ReconcileCoordinator(context.Background(), root, coordinatorRequest(t, root, next), nil)))
			afterCheckpoint, err := ReadCoordinatorCheckpoint(root, c.GroupID)
			testassert.NoErr(t, err)
			coordinatorOnlyBlocked(t, next, afterCheckpoint)
		})
	}
}

func TestCoordinatorFirstStartRequiresPersistentFactsAndCAS(t *testing.T) {
	for _, kind := range []string{"missing-owner", "still-todo", "stale-revision", "stale-checkpoint"} {
		t.Run(kind, func(t *testing.T) {
			root := tempBoard(t)
			s := coordinatorTodo(t, root, "invalid-start")
			c := coordinatorClaim(t, root, s.Entry.TaskID)
			testassert.NoErr(t, testassert.ErrOf(MoveWithOptions(s.Entry, root, "working", MoveOptions{Owner: "codex"})))
			if kind == "missing-owner" || kind == "still-todo" {
				testassert.NoErr(t, WithTransaction(root, LockScope{Tasks: []string{s.Entry.TaskID}, ExclusiveBoard: true}, func(tx *Transaction) error {
					if kind == "still-todo" {
						return tx.Relocate(s.Entry.TaskID, "todo")
					}
					current, err := tx.Snapshot(s.Entry.TaskID)
					if err != nil {
						return err
					}
					text, err := setMetadata(current.Text, FieldOwner, "")
					if err != nil {
						return err
					}
					return tx.Put(s.Entry.TaskID, "spec.md", text)
				}))
			}
			r := coordinatorRequest(t, root, c)
			if kind == "stale-revision" {
				r.Members[s.Entry.TaskID] = CoordinatorObservation{Revision: s.Revision}
			}
			if kind == "stale-checkpoint" {
				r.ExpectedRevision--
			}
			testassert.Err(t, testassert.ErrOf(ReconcileCoordinator(context.Background(), root, r, nil)), "unproven first start accepted")
			after, err := ReadCoordinatorCheckpoint(root, c.GroupID)
			testassert.NoErr(t, err)
			if kind != "stale-checkpoint" && kind != "stale-revision" {
				coordinatorOnlyBlocked(t, c, after)
			} else if !reflect.DeepEqual(after, c) {
				t.Fatal("a refused request changed the cursor")
			}
		})
	}
}

func TestCoordinatorLegacyWaitingCursorAndIncompleteLaunch(t *testing.T) {
	root := tempBoard(t)
	s := coordinatorTodo(t, root, "legacy-waiting")
	c := coordinatorClaim(t, root, s.Entry.TaskID)
	// Reproduce the old schema-1 cursor without the optional waiting flag.
	testassert.NoErr(t, WithTransaction(root, LockScope{Groups: []string{c.GroupID}}, func(tx *Transaction) error {
		m := c.Members[s.Entry.TaskID]
		m.AwaitingStart = false
		c.Members[s.Entry.TaskID] = m
		c.Revision++
		return putCheckpoint(tx, &c)
	}))
	c = coordinatorReconcile(t, root, c)
	testassert.True(t, c.Members[s.Entry.TaskID].AwaitingStart, "legacy waiting cursor not upgraded")
	moved, err := BeginTaskStart(s.Entry, root, TaskStartInput{Owner: "codex"})
	testassert.NoErr(t, err)
	c = coordinatorReconcile(t, root, c)
	testassert.True(t, c.Members[s.Entry.TaskID].AwaitingStart, "metadata alone confirmed the launcher")
	testassert.NoErr(t, ConfirmTaskStart(root, moved))
	c = coordinatorReconcile(t, root, c)
	testassert.False(t, c.Members[s.Entry.TaskID].AwaitingStart, "first start remains pending")
}
