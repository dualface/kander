package board

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

func TestCoordinatorCrashChild(t *testing.T) {
	root := os.Getenv("KANDER_COORDINATOR_CRASH_ROOT")
	if root == "" {
		return
	}
	stage := os.Getenv("KANDER_COORDINATOR_CRASH_STAGE")
	scope := LockScope{Groups: []string{coordinatorGroup}}
	locks, e := acquire(root, scope)
	testassert.NoErr(t, e)
	defer locks.close()
	tx := &Transaction{root: root, scope: scope, record: OperationRecord{Schema: 1, ID: "coordinator-crash", Phase: "prepared", Groups: scope.Groups, Revisions: map[string]uint64{}}}
	c, _, e := readCheckpoint(tx, coordinatorGroup)
	testassert.NoErr(t, e)
	c.Revision++
	c.Authority.Epoch++
	c.Authority.Owner = "successor"
	c.Authority.Token = "successor-token"
	testassert.NoErr(t, putCheckpoint(tx, &c))
	testassert.NoErr(t, validateRecord(root, &tx.record))
	if stage == "before-intent" {
		crashBoundary()
	}
	path := control(root, "operations", tx.record.ID+".json")
	testassert.NoErr(t, writeOperation(root, path, tx.record, false))
	if stage == "prepared" {
		crashBoundary()
	}
	for _, dir := range tx.record.Directories {
		testassert.NoErr(t, fs.CreatePrivateDirectory(root, filepath.Join(root, dir)))
	}
	for i, f := range tx.record.Files {
		testassert.NoErr(t, fs.WriteTextAtomic(root, filepath.Join(root, f.Path), f.After, f.Before != nil))
		if i == 0 && stage == "history" {
			crashBoundary()
		}
	}
	if stage == "checkpoint" {
		crashBoundary()
	}
	testassert.NoErr(t, applyRecord(root, path, &tx.record))
	crashBoundary()
}

func TestCoordinatorKillRestartPreservesCommittedEpoch(t *testing.T) {
	for _, stage := range []string{"before-intent", "prepared", "history", "checkpoint", "committed"} {
		t.Run(stage, func(t *testing.T) {
			root := tempBoard(t)
			s := coordinatorCard(t, root, "kill")
			before := coordinatorClaim(t, root, s.Entry.TaskID)
			killAtBoundary(t, "TestCoordinatorCrashChild", "crash-boundary", "KANDER_COORDINATOR_CRASH_ROOT="+root, "KANDER_COORDINATOR_CRASH_STAGE="+stage)
			_, readErr := ReadCoordinatorCheckpoint(root, coordinatorGroup)
			if stage != "before-intent" && stage != "committed" {
				testassert.Eq(t, SnapshotReadStatus(readErr), "recoverable", "partial checkpoint exposed: %v", readErr)
			}
			_, _, _, _, e := InitBoardWithOptions("", InitOptions{Maintenance: true})
			testassert.NoErr(t, e)
			after := mustReadCheckpoint(t, root, coordinatorGroup)
			if stage == "before-intent" {
				testassert.DeepEq(t, before, after, "unprepared write visible")
				return
			}
			testassert.False(t, after.Revision != before.Revision+1 || after.Authority.Epoch != before.Authority.Epoch+1 || !reflect.DeepEqual(after.Members, before.Members), "lost committed epoch or member facts")
			testassert.Err(t, testassert.ErrOf(ReconcileCoordinator(t.Context(), root, coordinatorRequest(t, root, before), nil)), "old epoch wrote after recovery")
			records, e := operationRecords(root)
			testassert.NoErr(t, e)
			_, _, _, _, e = InitBoardWithOptions("", InitOptions{Maintenance: true})
			testassert.NoErr(t, e)
			testassert.DeepEq(t, after, mustReadCheckpoint(t, root, coordinatorGroup), "second recovery rewrote checkpoint")
			repeated, e := operationRecords(root)
			testassert.NoErr(t, e)
			testassert.Eq(t, len(records), len(repeated), "duplicate recovery transaction")
		})
	}
}

// The advisory guard can still race a later move. The controlled write must
// reject the old revision, preserve the new author record and create no copy.
func TestAuditGuardCheckDoesNotCoverLaterMove(t *testing.T) {
	root := tempBoard(t)
	s := dispatchCard(t, root, "guard-race")
	mustMoveEntry(t, root, s.Entry, "working")
	current := transactionSnapshot(t, root, s.Entry.TaskID)
	text := current.Text + "\n新作者记录保留。\n"
	testassert.NoErr(t, UpdateDocument(root, s.Entry.TaskID, UpdateOptions{Document: "spec.md", Text: text, ExpectedRevision: current.Revision}))
	testassert.Err(t, UpdateDocument(root, s.Entry.TaskID, UpdateOptions{Document: "spec.md", Text: s.Text, ExpectedRevision: s.Revision}), "old guarded write accepted")
	b := mustScan(t, root)
	testassert.False(t, len(b.Problems) != 0 || len(b.Entries) != 1, "duplicate entry: %v", b.Problems)
	testassert.Eq(t, transactionSnapshot(t, root, s.Entry.TaskID).Text, text, "new author record lost")
	requireNotExist(t, s.Entry.Document, "old path resurrected")
}

func TestCoordinatorAllFailedRolesRemainPending(t *testing.T) {
	root := tempBoard(t)
	s := coordinatorCard(t, root, "failed-roles")
	c := coordinatorClaim(t, root, s.Entry.TaskID)
	gatePlan(t, root, []string{s.Entry.TaskID}, archiveRequirements())
	for _, role := range []string{"PMQA"} {
		in := archiveInput([]string{s.Entry.TaskID}, "failed-"+strings.ToLower(role), role)
		run, _, e := PrepareReviewRun(root, in, nil, nil, archiveOriginals(), "test")
		testassert.NoErr(t, e)
		run.ExecutionStatus, run.LaunchStatus, run.FailureReason, run.ExitCode = "failed", "failed", "测试退出", 1
		run, e = FinalizeReviewRun(root, run, nil)
		testassert.NoErr(t, e)
		publishRun(t, root, run.RunID)
	}
	c = coordinatorReconcile(t, root, c)
	m := c.Members[s.Entry.TaskID]
	testassert.False(t, m.Review.Status != "pending" || len(m.Review.Runs) != 1, m)
	for _, ref := range m.Review.Runs {
		testassert.True(t, strings.HasSuffix(ref.Path, "output.raw"), "failed run invented report: %+v", ref)
		testassert.NoErr(t, testassert.ErrOf(os.Stat(filepath.Join(s.Entry.Path, filepath.FromSlash(ref.Path)))))
	}
	testassert.Err(t, testassert.ErrOf(PrepareDispatch(root, coordinatorWrapInput(t, root, s.Entry.TaskID, "false-wrap"))), "failed roles authorized wrap-up")
	mustReconcile(t, root, coordinatorRequest(t, root, c), nil)
}

func coordinatorAdvancedFix(t *testing.T) (string, CoordinatorCheckpoint, DispatchInput, ReviewRun, ReviewDisposition) {
	t.Helper()
	root := tempBoard(t)
	s := coordinatorCard(t, root, "completed-fix")
	mustMove(t, root, s.Entry, "working", MoveOptions{Owner: "codex", Decision: "测试决定"})
	gatePlan(t, root, []string{s.Entry.TaskID}, archiveRequirements())
	finding := ReviewFinding{ID: "PM-01", Tier: "medium", Text: "需要修复", Evidence: "file.go:1"}
	run := gateRun(t, root, archiveInput([]string{s.Entry.TaskID}, "completed-fix-pm", "PMQA"), findingsWith([]ReviewFinding{finding}))
	assignGate(t, root, run, map[string][]string{finding.ID: {s.Entry.TaskID}})
	s = mustMoveID(t, root, s.Entry.TaskID, "review")
	in := dispatchInput(s, "completed-fix")
	in.Kind, in.Base = "fix", run.Commit
	in.Evidence.Fix = &DispatchFixBinding{BatchID: run.BatchID, Findings: []DispatchFindingReference{{FindingRef: FindingRef{run.RunID, finding.ID}}}}
	c := coordinatorClaim(t, root, in.TaskID)
	d := prepareTestDispatch(t, root, in)
	testassert.NoErr(t, testassert.ErrOf(dispatchMove(t, root, d, "working")))
	s = transactionSnapshot(t, root, in.TaskID)
	commit := sha("c")
	record := ReviewDisposition{RecordID: "coordinator-fixed", RunID: run.RunID, FindingID: finding.ID, BatchID: run.BatchID, TaskID: in.TaskID, Author: "codex", ReportHash: run.Hashes["report.md"], Original: finding.Text, Status: "fixed", Basis: "验证本卡修复", FixCommit: commit, Verification: "测试验证", Authorization: &d.Authorization}
	testassert.NoErr(t, SubmitReviewDisposition(root, record, s.Revision))
	s = transactionSnapshot(t, root, in.TaskID)
	mustMove(t, root, s.Entry, "review", MoveOptions{Authorization: d.Authorization, DeliveryCommit: commit})
	c = coordinatorReconcile(t, root, c)
	batch := mustReadBatch(t, root, run.BatchID)
	testassert.NoErr(t, AdvanceReviewBatch(root, ReviewBatchAdvance{BatchID: run.BatchID, ExpectedRevision: batch.Revision, Advance: ReviewAdvance{PreviousTarget: batch.TargetCommit, Target: commit, Reason: "接收同批修复", Deliveries: map[string]string{commit: in.TaskID}}}))
	return root, c, in, run, record
}

func TestCoordinatorCompletedFixSurvivesBatchAdvance(t *testing.T) {
	root, c, in, _, record := coordinatorAdvancedFix(t)
	commit := record.FixCommit
	// The immutable completed fix is historical evidence, even though its base
	// can no longer be used to send another fix against the advanced batch.
	testassert.Err(t, ValidateDispatchEvidence(root, in.TaskID, in.ID), "old fix still sendable after target advance")
	c = coordinatorReconcile(t, root, c)
	testassert.False(t, c.Members[in.TaskID].DeliveryCommit != commit || c.Members[in.TaskID].Dispatch.PendingDelivery, "completed fix lost at new target")
	s := transactionSnapshot(t, root, in.TaskID)
	testassert.NoErr(t, os.Remove(filepath.Join(s.Entry.Path, dispositionPath(record))))
	testassert.Err(t, testassert.ErrOf(ReconcileCoordinator(t.Context(), root, coordinatorRequest(t, root, c), nil)), "lost author original accepted")
}

// roundGroup claims a group of one member bound to dispatch "round-one" at epoch 1
// and one plain member, so archiving the first never ends the group. The claim
// token is a recognizable string the reasons must never repeat.
func roundGroup(t *testing.T, root string) (id string, c CoordinatorCheckpoint, d Dispatch) {
	t.Helper()
	id = coordinatorCard(t, root, "round-bound").Entry.TaskID
	rest := coordinatorCard(t, root, "round-rest").Entry.TaskID
	c = mustClaim(t, root, CoordinatorClaim{GroupID: coordinatorGroup, Owner: "coordinator", Token: firstToken, Basis: "测试编排授权", Members: []string{id, rest}})
	d = prepareTestDispatch(t, root, dispatchInput(transactionSnapshot(t, root, id), "round-one"))
	testassert.Eq(t, authFrom(transactionSnapshot(t, root, id).Text), ExecutionAuthorization{DispatchID: "round-one", Epoch: 1})
	return id, coordinatorReconcile(t, root, c), d
}

// reconcileBlocked reconciles with one member's observation replaced and returns
// the checkpoint and the reason that member was blocked with. The reason never
// holds the coordinator token.
func reconcileBlocked(t *testing.T, root string, c CoordinatorCheckpoint, id string, o CoordinatorObservation) (CoordinatorCheckpoint, string) {
	t.Helper()
	r := coordinatorRequest(t, root, c)
	o.Revision = r.Members[id].Revision
	r.Members[id] = o
	next, err := ReconcileCoordinator(t.Context(), root, r, nil)
	var blocked *CoordinatorBlockedError
	testassert.False(t, err != nil && !errors.As(err, &blocked), err)
	b := next.Members[id].Blocked
	testassert.NotNil(t, b, "%s was not blocked: %+v", id, next.Members[id])
	testassert.NotContains(t, b.Reason, firstToken, "the token is written in %q", b.Reason)
	return next, b.Reason
}

// requireReason requires that the reason starts with the label that names the
// refusal, as the checkpoint keeps it.
func requireReason(tb testing.TB, reason, label string, want ...string) {
	tb.Helper()
	testassert.True(tb, strings.HasPrefix(reason, label), "%q does not start with %q", reason, label)
	for _, part := range want {
		testassert.Contains(tb, reason, part, "%q missing from %q", part, reason)
	}
}

// A block says which round the card is bound to and which one the observation
// gave, so the caller can tell a round it left out from a stale or wrong one. The
// label stays the prefix, a correct observation clears the block, and what is
// accepted or blocked does not change.
func TestRoundReasonNamesBothSides(t *testing.T) {
	english(t)
	base, other := sha("a"), sha("c")
	bound := "the card binds dispatch round-one at epoch 1"
	same := "the observation gives dispatch_id round-one and epoch 1"
	for name, tc := range map[string]struct {
		obs    CoordinatorObservation
		prefix string
		want   []string
	}{
		"nothing given": {CoordinatorObservation{}, "wrong dispatch round: ",
			[]string{bound, "the observation gives no dispatch_id and no epoch"}},
		"stale dispatch": {CoordinatorObservation{DispatchID: "round-zero", Epoch: 1, Base: base}, "wrong dispatch round: ",
			[]string{bound, "the observation gives dispatch_id round-zero and epoch 1"}},
		"stale epoch": {CoordinatorObservation{DispatchID: "round-one", Epoch: 2, Base: base}, "wrong dispatch round: ",
			[]string{bound, "the observation gives dispatch_id round-one and epoch 2"}},
		"dispatch only": {CoordinatorObservation{DispatchID: "round-one", Base: base}, "wrong dispatch round: ",
			[]string{bound, "the observation gives dispatch_id round-one and epoch (not given)"}},
		"epoch only": {CoordinatorObservation{Epoch: 1, Base: base}, "wrong dispatch round: ",
			[]string{bound, "the observation gives dispatch_id (not given) and epoch 1"}},
		"base not given": {CoordinatorObservation{DispatchID: "round-one", Epoch: 1}, "dispatch base or epoch: ",
			[]string{bound, same, "the dispatch record holds epoch 1 and base " + base + ", but the observation gives base (not given)"}},
		"base differs": {CoordinatorObservation{DispatchID: "round-one", Epoch: 1, Base: other}, "dispatch base or epoch: ",
			[]string{bound, same, "the dispatch record holds epoch 1 and base " + base + ", but the observation gives base " + other}},
	} {
		t.Run(name, func(t *testing.T) {
			root := tempBoard(t)
			id, c, _ := roundGroup(t, root)
			blocked, reason := reconcileBlocked(t, root, c, id, tc.obs)
			requireReason(t, reason, tc.prefix+id, append(tc.want, "kander show "+id, "kander dispatch show "+id, "kander coordinator show "+coordinatorGroup)...)
			m := blocked.Members[id]
			testassert.False(t, m.Dispatch == nil || m.Dispatch.ID != "round-one" || m.State != "review", "a block moved the mirror: %+v", m)
			// The same card and dispatch accept the observation the card names.
			m = coordinatorReconcile(t, root, blocked).Members[id]
			testassert.False(t, m.Blocked != nil || m.Dispatch == nil || m.Dispatch.ID != "round-one" || m.Dispatch.Epoch != 1, "a correct observation kept the block: %+v", m)
		})
	}
}

// A member the card does not bind to a dispatch is blocked by an observation that
// names one, and the reason shows what the observation gave.
func TestRoundReasonOfAnUnboundMember(t *testing.T) {
	english(t)
	for name, tc := range map[string]struct {
		obs  CoordinatorObservation
		want []string
	}{
		"round": {CoordinatorObservation{DispatchID: "stale-round", Epoch: 1},
			[]string{"the card binds no dispatch", "the observation gives dispatch_id stale-round and epoch 1", "leave dispatch_id, epoch and base out"}},
		"base only": {CoordinatorObservation{Base: sha("c")},
			[]string{"the card binds no dispatch", "the observation gives no dispatch_id and no epoch", "the observation gives base " + sha("c")}},
	} {
		t.Run(name, func(t *testing.T) {
			root := tempBoard(t)
			id, c, _ := roundGroup(t, root)
			rest := checkpointIDs(c)[0]
			if rest == id {
				rest = checkpointIDs(c)[1]
			}
			blocked, reason := reconcileBlocked(t, root, c, rest, tc.obs)
			requireReason(t, reason, "unbound member cannot acknowledge a dispatch: "+rest, tc.want...)
			testassert.Nil(t, coordinatorReconcile(t, root, blocked).Members[rest].Blocked, "a correct observation kept the block")
		})
	}
}

// A member that ended in archived or trash has released its binding, and the
// reason shows the round an observation still names there as well.
func TestRoundReasonOfATerminalMember(t *testing.T) {
	english(t)
	for name, obs := range map[string]CoordinatorObservation{
		"the released round": {DispatchID: "round-one", Epoch: 1},
		"another round":      {DispatchID: "round-zero", Epoch: 1},
	} {
		for _, target := range []string{"archived", "trash"} {
			t.Run(name+" "+target, func(t *testing.T) {
				root := tempBoard(t)
				id, c, d := roundGroup(t, root)
				for _, state := range []string{"working", "review"} {
					testassert.NoErr(t, testassert.ErrOf(dispatchMove(t, root, d, state)))
				}
				result := map[string]string{"archived": "cancelled", "trash": "trashed"}[target]
				mustMove(t, root, transactionSnapshot(t, root, id).Entry, target, MoveOptions{Result: result, Reason: "stop", Decision: "user"})
				blocked, reason := reconcileBlocked(t, root, c, id, obs)
				requireReason(t, reason, "wrong dispatch round: "+id, "the card binds no dispatch", "the observation gives dispatch_id "+obs.DispatchID+" and epoch 1", "leave dispatch_id, epoch and base out")
				m := coordinatorReconcile(t, root, blocked).Members[id]
				testassert.False(t, m.Blocked != nil || m.State != target, "a correct observation kept the block: %+v", m)
			})
		}
	}
}

// The reason carries nothing that changes between two identical requests, so the
// second reconcile of the same wrong observation writes no checkpoint revision,
// and a different wrong observation does.
func TestRoundReasonIsStableForTheSameObservation(t *testing.T) {
	english(t)
	root := tempBoard(t)
	id, c, _ := roundGroup(t, root)
	wrong := CoordinatorObservation{DispatchID: "round-zero", Epoch: 1}
	first, reason := reconcileBlocked(t, root, c, id, wrong)
	testassert.Eq(t, first.Revision, c.Revision+1, "the block was not published: %d after %d", first.Revision, c.Revision)
	second, again := reconcileBlocked(t, root, first, id, wrong)
	testassert.False(t, again != reason || second.Revision != first.Revision, "the same observation changed the checkpoint: %q at %d, then %q at %d", reason, first.Revision, again, second.Revision)
	testassert.Eq(t, storedCheckpoint(t, root).Revision, first.Revision, "a repeat wrote revision")
	third, other := reconcileBlocked(t, root, second, id, CoordinatorObservation{DispatchID: "round-two", Epoch: 1})
	testassert.False(t, other == reason || third.Revision != second.Revision+1, "another observation kept the text: %q at %d", other, third.Revision)
}

// The token of the coordinator is never written, also when an observation holds it
// by mistake in a field the reason echoes.
func TestRoundReasonNeverWritesTheToken(t *testing.T) {
	english(t)
	base := sha("a")
	for name, o := range map[string]CoordinatorObservation{
		"dispatch": {DispatchID: firstToken, Epoch: 1, Base: base},
		"base":     {DispatchID: "round-one", Epoch: 1, Base: firstToken},
		"labelled": {DispatchID: "token=" + firstToken, Epoch: 1, Base: base},
	} {
		t.Run(name, func(t *testing.T) {
			root := tempBoard(t)
			id, c, _ := roundGroup(t, root)
			_, reason := reconcileBlocked(t, root, c, id, o)
			testassert.Contains(t, reason, "<invalid>", "the token was not marked in %q", reason)
		})
	}
	// An unbound member echoes the base of the observation as well.
	root := tempBoard(t)
	id, c, _ := roundGroup(t, root)
	rest := checkpointIDs(c)[0]
	if rest == id {
		rest = checkpointIDs(c)[1]
	}
	_, reason := reconcileBlocked(t, root, c, rest, CoordinatorObservation{Base: firstToken})
	testassert.Contains(t, reason, "<invalid>", "the token was not marked in %q", reason)
}

// Two valid dispatch IDs that share a long prefix are written in full, so the
// reason shows the difference that blocked the member.
func TestRoundReasonKeepsLongDispatchIDsApart(t *testing.T) {
	english(t)
	root := tempBoard(t)
	prefix := strings.Repeat("long-round-", 10)
	bound, stale := prefix+"one", prefix+"two"
	id := coordinatorCard(t, root, "round-long").Entry.TaskID
	rest := coordinatorCard(t, root, "round-long-rest").Entry.TaskID
	c := mustClaim(t, root, CoordinatorClaim{GroupID: coordinatorGroup, Owner: "coordinator", Token: firstToken, Basis: "测试编排授权", Members: []string{id, rest}})
	prepareTestDispatch(t, root, dispatchInput(transactionSnapshot(t, root, id), bound))
	c = coordinatorReconcile(t, root, c)
	_, reason := reconcileBlocked(t, root, c, id, CoordinatorObservation{DispatchID: stale, Epoch: 1})
	requireReason(t, reason, "wrong dispatch round: "+id, "the card binds dispatch "+bound+" at epoch 1", "the observation gives dispatch_id "+stale+" and epoch 1")
}

// unlockedGitFixture is one wrap-up member whose reconciliation needs Git.
func unlockedGitFixture(t *testing.T, slug string) (root, id string, c CoordinatorCheckpoint) {
	t.Helper()
	root = tempBoard(t)
	s := coordinatorCard(t, root, slug)
	id = s.Entry.TaskID
	c = coordinatorClaim(t, root, id)
	exemptReviewFixture(t, root, id)
	prepareTestDispatch(t, root, coordinatorWrapInput(t, root, id, "wrap-"+slug))
	return root, id, c
}

func acceptGit(context.Context, CoordinatorGitFacts) error { return nil }

func TestCoordinatorGitRunsWithoutBoardLocks(t *testing.T) {
	root, id, c := unlockedGitFixture(t, "unlocked")
	calls := 0
	verify := func(context.Context, CoordinatorGitFacts) error {
		calls++
		var locks lockSet
		defer func() { testassert.CheckNoErr(t, locks.close()) }()
		for _, name := range []string{"board", c.GroupID, reviewControlGroup, dispatchRegistry, taskStartGroup, id, "journal"} {
			testassert.NoErr(t, locks.tryTake(root, control(root, "locks", name+".lock")), "%s lock held during Git verification", name)
		}
		testassert.NoErr(t, locks.close())
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
		defer cancel()
		b, e := ScanDispatchesContext(ctx, root, []string{id})
		testassert.NoErr(t, e, "subscription read blocked during Git verification")
		testassert.False(t, b.dispatches[id] == nil || b.dispatchErrors[id] != nil, "subscription read lacks dispatch facts: %v", b.dispatchErrors[id])
		return nil
	}
	next := mustReconcile(t, root, coordinatorRequest(t, root, c), verify)
	testassert.False(t, calls != 1 || next.Revision != c.Revision+1 || next.Members[id].Dispatch == nil, "reconciliation did not commit verified facts: calls=%d %+v", calls, next)
}

func TestCoordinatorBoardChangeDuringGitVerification(t *testing.T) {
	cases := []struct {
		name string
		code string
		// change runs while the outer verifier holds no lock; it returns the
		// checkpoint the board must hold after the outer call.
		change func(t *testing.T, root, id string, c CoordinatorCheckpoint, r CoordinatorReconcile) CoordinatorCheckpoint
		// replay reports that the outer call returns the committed checkpoint.
		replay bool
	}{
		{name: "card revision", code: "board.transaction_conflict", change: func(t *testing.T, root, id string, c CoordinatorCheckpoint, _ CoordinatorReconcile) CoordinatorCheckpoint {
			bumpCoordinatorCard(t, root, id)
			return c
		}},
		{name: "other request", code: "board.coordinator_conflict", change: func(t *testing.T, root, id string, c CoordinatorCheckpoint, _ CoordinatorReconcile) CoordinatorCheckpoint {
			bumpCoordinatorCard(t, root, id)
			return mustReconcile(t, root, coordinatorRequest(t, root, c), acceptGit)
		}},
		{name: "same request", replay: true, change: func(t *testing.T, root, _ string, _ CoordinatorCheckpoint, r CoordinatorReconcile) CoordinatorCheckpoint {
			return mustReconcile(t, root, r, acceptGit)
		}},
		{name: "Git facts", code: "board.coordinator_conflict", change: func(t *testing.T, root, id string, c CoordinatorCheckpoint, _ CoordinatorReconcile) CoordinatorCheckpoint {
			// No producer rewrites a closure; the test edits both copies in place
			// so the closure differs while the card revision stays the same.
			s := transactionSnapshot(t, root, id)
			batch := "exempt-" + id
			testassert.NoErr(t, WithTransaction(root, LockScope{Groups: []string{reviewControlGroup}}, func(tx *Transaction) error {
				var closure ReviewClosure
				if _, e := readReviewJSON(tx, closureName(batch), &closure); e != nil {
					return e
				}
				closure.ClosedAt = time.Now().UTC().Add(time.Hour).Format(time.RFC3339Nano)
				text := reviewJSON(closure)
				if e := os.WriteFile(filepath.Join(s.Entry.Path, "reviews", "batches", batch, "closed.json"), []byte(text), 0600); e != nil {
					return e
				}
				return tx.PutGroup(reviewControlGroup, closureName(batch), text)
			}))
			testassert.Eq(t, transactionSnapshot(t, root, id).Revision, s.Revision, "closure change moved the card revision")
			return c
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root, id, c := unlockedGitFixture(t, "changed")
			r := coordinatorRequest(t, root, c)
			var want CoordinatorCheckpoint
			verify := func(context.Context, CoordinatorGitFacts) error { want = tc.change(t, root, id, c, r); return nil }
			got, e := ReconcileCoordinator(t.Context(), root, r, verify)
			if tc.replay {
				testassert.NoErr(t, e)
				testassert.DeepEq(t, got, want, "same request did not replay its committed result")
			} else {
				requireBoardCode(t, e, tc.code)
			}
			testassert.DeepEq(t, mustReadCheckpoint(t, root, c.GroupID), want, "outer reconciliation changed the checkpoint")
		})
	}
}

func TestCoordinatorGitFailureBlocksTheMember(t *testing.T) {
	root, _, c := unlockedGitFixture(t, "failed")
	absent := errors.New("Git ancestry absent")
	_, e := ReconcileCoordinator(t.Context(), root, coordinatorRequest(t, root, c), func(context.Context, CoordinatorGitFacts) error { return absent })
	requireBlockedErr(t, e, absent.Error())
	coordinatorOnlyBlocked(t, c, mustReadCheckpoint(t, root, c.GroupID))
}

func bumpCoordinatorCard(t *testing.T, root, id string) {
	t.Helper()
	s := transactionSnapshot(t, root, id)
	testassert.NoErr(t, fixtureWrite(root, s.Entry, s.Text+"\nbumped\n"))
}

func TestCoordinatorInvalidCardFailsBeforeGit(t *testing.T) {
	root, id, c := unlockedGitFixture(t, "invalid")
	r := coordinatorRequest(t, root, c)
	s := transactionSnapshot(t, root, id)
	text := strings.Replace(s.Text, "- SIZE: small", "- SIZE: huge", 1)
	testassert.NotEq(t, text, s.Text, "fixture has no SIZE line")
	testkit.WriteFile(t, filepath.Join(s.Entry.Path, "spec.md"), text)
	calls := 0
	_, e := ReconcileCoordinator(t.Context(), root, r, func(context.Context, CoordinatorGitFacts) error {
		calls++
		return errors.New("Git ancestry absent")
	})
	requireBlockedErr(t, e, "SIZE")
	testassert.Eq(t, calls, 0, "Git called despite card error")
	coordinatorOnlyBlocked(t, c, mustReadCheckpoint(t, root, c.GroupID))
}

func coordinatorWrapInput(t *testing.T, root, task, dispatch string) DispatchInput {
	t.Helper()
	in := DispatchInput{ID: dispatch, TaskID: task, Kind: "wrap-up", Message: "集成后收尾", Base: sha("b")}
	in.Evidence.WrapUp = &DispatchWrapUpBinding{Artifact: ArtifactReference{task, dispatchPath(dispatch, "integration")}, Git: DispatchIntegration{DispatchID: dispatch, TaskID: task, CWD: t.TempDir(), SourceCommit: in.Base, ReviewTarget: in.Base, ReviewBase: sha("a"), TargetCommit: in.Base, TargetRef: "refs/heads/develop", Author: "coordinator", Basis: "结构测试；实际 Git 另由 launch 测试", VerifiedAt: time.Now().UTC()}}
	return in
}

func TestCoordinatorWrapUpRestartsAfterPartialArchive(t *testing.T) {
	root := tempBoard(t)
	a := coordinatorCard(t, root, "first")
	b := coordinatorCard(t, root, "second")
	ids := []string{a.Entry.TaskID, b.Entry.TaskID}
	c := coordinatorClaim(t, root, ids...)
	gatePlan(t, root, ids, map[string]string{"PMQA": "required", "Security": "required"})
	pmqa := gateRun(t, root, archiveInput(ids, "coordinator-pmqa", "PMQA"), emptyFindings())
	assignGate(t, root, pmqa, map[string][]string{})
	// A successful PMQA alone cannot manufacture Security or close the batch.
	testassert.Err(t, testassert.ErrOf(gateClose(t, root, map[string]ReviewRoleConclusion{"PMQA": passRole(pmqa)})), "missing Security closed")
	pending := coordinatorReconcile(t, root, c)
	testassert.Eq(t, pending.Members[ids[0]].Review.Status, "pending", "missing role reported closed")
	sec := gateRun(t, root, archiveInput(ids, "coordinator-security", "Security"), emptyFindings())
	assignGate(t, root, sec, map[string][]string{})
	closure, e := gateClose(t, root, map[string]ReviewRoleConclusion{"PMQA": passRole(pmqa), "Security": passRole(sec)})
	testassert.NoErr(t, e)
	dispatches := []Dispatch{
		prepareTestDispatch(t, root, coordinatorWrapInput(t, root, ids[0], "wrap-first")),
		prepareTestDispatch(t, root, coordinatorWrapInput(t, root, ids[1], "wrap-second")),
	}
	calls := 0
	verify := func(_ context.Context, f CoordinatorGitFacts) error {
		calls++
		testassert.False(t, len(f.Closures) != 1 || !reflect.DeepEqual(f.Closures[0], closure), "closure originals not consumed")
		return nil
	}
	c = mustReconcile(t, root, coordinatorRequest(t, root, pending), verify)
	for i, d := range dispatches {
		for _, state := range []string{"working", "done"} {
			testassert.NoErr(t, testassert.ErrOf(dispatchMove(t, root, d, state)))
		}
		if i == 0 {
			mustMove(t, root, transactionSnapshot(t, root, d.Input.TaskID).Entry, "archived", MoveOptions{Result: "completed", Reason: "用户确认归档", Decision: "测试决定"})
		}
		// A new consumer sees an archived first card and a still-pending second
		// card; neither requires historical review-working-done edges.
		c = mustReconcile(t, root, coordinatorRequest(t, root, mustReadCheckpoint(t, root, coordinatorGroup)), verify)
		testassert.False(t, c.Members[d.Input.TaskID].Dispatch.PendingWrapUp, "completed round remains pending")
	}
	// The archived member left the Git checks; its round stays as a record.
	testassert.True(t, calls >= 4, "same delivery not reverified: %d", calls)
	for _, id := range ids {
		m := c.Members[id]
		testassert.False(t, len(m.Review.Runs) != 2 || m.Dispatch.Integration.TaskID != id || m.Dispatch.PendingConfirmation || m.DeliveryCommit != sha("b"), m)
		// No-finding members did not acquire artificial author records.
		for _, run := range []ReviewRun{pmqa, sec} {
			for _, r := range mustReadBatchView(t, root, run.BatchID).Runs {
				testassert.Len(t, r.Records, 0, "fabricated author record")
			}
		}
	}
	before := c
	testkit.WriteFile(t, filepath.Join(transactionSnapshot(t, root, ids[0]).Entry.Path, "reviews", pmqa.RunID, "report.md"), "damaged")
	coordinatorOnlyBlocked(t, before, mustReconcile(t, root, coordinatorRequest(t, root, c), verify))
}

func TestCoordinatorWrapUpRequiresGitAndDedicatedGrant(t *testing.T) {
	root := tempBoard(t)
	s := coordinatorCard(t, root, "grant")
	c := coordinatorClaim(t, root, s.Entry.TaskID)
	exemptReviewFixture(t, root, s.Entry.TaskID)
	d := prepareTestDispatch(t, root, coordinatorWrapInput(t, root, s.Entry.TaskID, "wrap-grant"))
	r := coordinatorRequest(t, root, c)
	testassert.Err(t, testassert.ErrOf(ReconcileCoordinator(t.Context(), root, r, nil)), "board inferred actual Git integration")
	testassert.Err(t, testassert.ErrOf(ReconcileCoordinator(t.Context(), root, r, func(context.Context, CoordinatorGitFacts) error { return errors.New("Git ancestry absent") })), "Git error ignored")
	c = mustReconcile(t, root, r, acceptGit)
	stored := mustReadDispatch(t, root, s.Entry.TaskID, d.Input.ID)
	testassert.False(t, stored.WrapUpAuthority != nil || stored.Authorization != d.Authorization, "reconciliation granted on-behalf authority")
	// The dedicated producer still rejects absent, unknown or live identities.
	for _, outcome := range []string{"", "delivery-unknown", "alive"} {
		testassert.Err(t, testassert.ErrOf(AuthorizeDispatchWrapUp(root, s.Entry.TaskID, d.Input.ID, d.Revision, "coordinator", "测试", WrapUpExitEvidence{Outcome: outcome})), "invalid exit granted")
	}
	current := transactionSnapshot(t, root, s.Entry.TaskID)
	testassert.NoErr(t, testassert.ErrOf(BindExecutionCursor(root, current.Entry)))
	testassert.NoErr(t, testassert.ErrOf(BeginTakeover(root, current.Entry, TakeoverInput{Owner: "codex", Session: "original"})))
	testassert.NoErr(t, ConfirmTaskStart(root, current.Entry))
	current = transactionSnapshot(t, root, s.Entry.TaskID)
	exit := WrapUpExitEvidence{Outcome: "stopped", CardRevision: current.Revision, Session: "original", Window: MetadataFrom(current.Text, FieldWindow), Owner: MetadataFrom(current.Text, FieldOwner), StartedAt: MetadataFrom(current.Text, FieldStartedAt), ObservedAt: time.Now().UTC()}
	next, e := AuthorizeDispatchWrapUp(root, s.Entry.TaskID, d.Input.ID, d.Revision, "coordinator", "已确认退出，仅代收尾", exit)
	testassert.NoErr(t, e)
	c = mustReconcile(t, root, coordinatorRequest(t, root, c), acceptGit)
	testassert.False(t, c.Members[s.Entry.TaskID].Dispatch.WrapUpAuthority == nil || c.Members[s.Entry.TaskID].Dispatch.Epoch != next.Authorization.Epoch, "dedicated grant not consumed")
	testassert.Err(t, testassert.ErrOf(dispatchMove(t, root, d, "working")), "old executor not fenced")
}
