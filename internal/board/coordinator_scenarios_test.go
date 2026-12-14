package board

import (
	"bufio"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestCoordinatorCrashChild(t *testing.T) {
	root := os.Getenv("KANDER_COORDINATOR_CRASH_ROOT")
	if root == "" {
		return
	}
	stage := os.Getenv("KANDER_COORDINATOR_CRASH_STAGE")
	scope := LockScope{Groups: []string{coordinatorGroup}}
	locks, e := acquire(root, scope)
	testassert.Nil(t, e, e)
	defer locks.close()
	tx := &Transaction{root: root, scope: scope, record: OperationRecord{Schema: 1, ID: "coordinator-crash", Phase: "prepared", Groups: scope.Groups, Revisions: map[string]uint64{}}}
	c, _, e := readCheckpoint(tx, coordinatorGroup)
	testassert.Nil(t, e, e)
	c.Revision++
	c.Authority.Epoch++
	c.Authority.Owner = "successor"
	c.Authority.Token = "successor-token"
	testassert.Nil(t, putCheckpoint(tx, &c))
	testassert.Nil(t, validateRecord(root, &tx.record))
	if stage == "before-intent" {
		crashBoundary()
	}
	path := control(root, "operations", tx.record.ID+".json")
	if e = writeOperation(root, path, tx.record, false); e != nil {
		t.Fatal(e)
	}
	if stage == "prepared" {
		crashBoundary()
	}
	for _, dir := range tx.record.Directories {
		if e = fs.CreatePrivateDirectory(root, filepath.Join(root, dir)); e != nil {
			t.Fatal(e)
		}
	}
	for i, f := range tx.record.Files {
		if e = fs.WriteTextAtomic(root, filepath.Join(root, f.Path), f.After, f.Before != nil); e != nil {
			t.Fatal(e)
		}
		if i == 0 && stage == "history" {
			crashBoundary()
		}
	}
	if stage == "checkpoint" {
		crashBoundary()
	}
	testassert.Nil(t, applyRecord(root, path, &tx.record))
	crashBoundary()
}

func TestCoordinatorKillRestartPreservesCommittedEpoch(t *testing.T) {
	for _, stage := range []string{"before-intent", "prepared", "history", "checkpoint", "committed"} {
		t.Run(stage, func(t *testing.T) {
			root := tempBoard(t)
			s := coordinatorCard(t, root, "kill")
			before := coordinatorClaim(t, root, s.Entry.TaskID)
			cmd := exec.Command(os.Args[0], "-test.run=^TestCoordinatorCrashChild$")
			cmd.Env = append(os.Environ(), "KANDER_COORDINATOR_CRASH_ROOT="+root, "KANDER_COORDINATOR_CRASH_STAGE="+stage)
			stdout, e := cmd.StdoutPipe()
			testassert.Nil(t, e, e)
			cmd.Stderr = os.Stderr
			testassert.Nil(t, cmd.Start())
			defer func() {
				if cmd.ProcessState == nil {
					_ = cmd.Process.Kill()
					_ = cmd.Wait()
				}
			}()
			ready := make(chan bool, 1)
			go func() {
				scanner := bufio.NewScanner(stdout)
				ready <- scanner.Scan() && scanner.Text() == "crash-boundary"
			}()
			select {
			case ok := <-ready:
				testassert.True(t, ok, "child failed")
			case <-time.After(15 * time.Second):
				t.Fatal("child timeout")
			}
			testassert.Nil(t, cmd.Process.Kill())
			testassert.NotNil(t, cmd.Wait(), "child not killed")
			_, readErr := ReadCoordinatorCheckpoint(root, coordinatorGroup)
			if stage != "before-intent" && stage != "committed" && SnapshotReadStatus(readErr) != "recoverable" {
				t.Fatal("partial checkpoint exposed", readErr)
			}
			if _, _, _, _, e = InitBoardWithOptions("", InitOptions{Maintenance: true}); e != nil {
				t.Fatal(e)
			}
			after, e := ReadCoordinatorCheckpoint(root, coordinatorGroup)
			testassert.Nil(t, e, e)
			if stage == "before-intent" {
				testassert.DeepEq(t, before, after, "unprepared write visible")
				return
			}
			testassert.False(t, after.Revision != before.Revision+1 || after.Authority.Epoch != before.Authority.Epoch+1 || !reflect.DeepEqual(after.Members, before.Members), "lost committed epoch or member facts")
			if _, e = ReconcileCoordinator(context.Background(), root, coordinatorRequest(t, root, before), nil); e == nil {
				t.Fatal("old epoch wrote after recovery")
			}
			records, e := operationRecords(root)
			testassert.Nil(t, e, e)
			if _, _, _, _, e = InitBoardWithOptions("", InitOptions{Maintenance: true}); e != nil {
				t.Fatal(e)
			}
			again, e := ReadCoordinatorCheckpoint(root, coordinatorGroup)
			if e != nil || !reflect.DeepEqual(after, again) {
				t.Fatal("second recovery rewrote checkpoint", e)
			}
			repeated, e := operationRecords(root)
			if e != nil || len(records) != len(repeated) {
				t.Fatal("duplicate recovery transaction", e)
			}
		})
	}
}

// The advisory guard can still race a later move. The controlled write must
// reject the old revision, preserve the new author record and create no copy.
func TestAuditGuardCheckDoesNotCoverLaterMove(t *testing.T) {
	root := tempBoard(t)
	s := dispatchCard(t, root, "guard-race")
	if _, e := MoveEntry(s.Entry, root, "working"); e != nil {
		t.Fatal(e)
	}
	current := transactionSnapshot(t, root, s.Entry.TaskID)
	text := current.Text + "\n新作者记录保留。\n"
	testassert.Nil(t, UpdateDocument(root, s.Entry.TaskID, UpdateOptions{Document: "spec.md", Text: text, ExpectedRevision: current.Revision}))
	testassert.NotNil(t, UpdateDocument(root, s.Entry.TaskID, UpdateOptions{Document: "spec.md", Text: s.Text, ExpectedRevision: s.Revision}), "old guarded write accepted")
	b, e := Scan(root)
	if e != nil || len(b.Problems) != 0 || len(b.Entries) != 1 {
		t.Fatal("duplicate entry", e, b.Problems)
	}
	after := transactionSnapshot(t, root, s.Entry.TaskID)
	testassert.Eq(t, after.Text, text, "new author record lost")
	if _, e = os.Stat(s.Entry.Document); !os.IsNotExist(e) {
		t.Fatal("old path resurrected", e)
	}
}

func TestCoordinatorAllFailedRolesRemainPending(t *testing.T) {
	root := tempBoard(t)
	s := coordinatorCard(t, root, "failed-roles")
	c := coordinatorClaim(t, root, s.Entry.TaskID)
	gatePlan(t, root, []string{s.Entry.TaskID}, archiveRequirements())
	for _, role := range []string{"PMQA"} {
		in := archiveInput([]string{s.Entry.TaskID}, "failed-"+strings.ToLower(role), role)
		run, _, e := PrepareReviewRun(root, in, nil, nil, archiveOriginals(), "test")
		testassert.Nil(t, e, e)
		run.ExecutionStatus = "failed"
		run.LaunchStatus = "failed"
		run.FailureReason = "测试退出"
		run.ExitCode = 1
		run, e = FinalizeReviewRun(root, run, nil)
		testassert.Nil(t, e, e)
		publishRun(t, root, run.RunID)
	}
	c = coordinatorReconcile(t, root, c)
	m := c.Members[s.Entry.TaskID]
	testassert.False(t, m.Review.Status != "pending" || len(m.Review.Runs) != 1, m)
	for _, ref := range m.Review.Runs {
		if !strings.HasSuffix(ref.Path, "output.raw") {
			t.Fatal("failed run invented report", ref)
		}
		if _, e := os.Stat(filepath.Join(s.Entry.Path, filepath.FromSlash(ref.Path))); e != nil {
			t.Fatal(e)
		}
	}
	if _, e := PrepareDispatch(root, coordinatorWrapInput(t, root, s.Entry.TaskID, "false-wrap")); e == nil {
		t.Fatal("failed roles authorized wrap-up")
	}
	if _, e := ReconcileCoordinator(context.Background(), root, coordinatorRequest(t, root, c), nil); e != nil {
		t.Fatal("legitimate pending evidence treated as damage", e)
	}
}

func coordinatorAdvancedFix(t *testing.T) (string, CoordinatorCheckpoint, DispatchInput, ReviewRun, ReviewDisposition) {
	t.Helper()
	root := tempBoard(t)
	s := coordinatorCard(t, root, "completed-fix")
	if _, e := MoveWithOptions(s.Entry, root, "working", MoveOptions{Owner: "codex", Decision: "测试决定"}); e != nil {
		t.Fatal(e)
	}
	gatePlan(t, root, []string{s.Entry.TaskID}, archiveRequirements())
	finding := ReviewFinding{ID: "PM-01", Tier: "medium", Text: "需要修复", Evidence: "file.go:1"}
	findings := emptyFindings()
	findings.Findings = []ReviewFinding{finding}
	run := gateRun(t, root, archiveInput([]string{s.Entry.TaskID}, "completed-fix-pm", "PMQA"), findings)
	assignGate(t, root, run, map[string][]string{finding.ID: {s.Entry.TaskID}})
	s = transactionSnapshot(t, root, s.Entry.TaskID)
	if _, e := MoveEntry(s.Entry, root, "review"); e != nil {
		t.Fatal(e)
	}
	in := dispatchInput(s, "completed-fix")
	in.Kind, in.Base = "fix", run.Commit
	in.Evidence.Fix = &DispatchFixBinding{BatchID: run.BatchID, Findings: []DispatchFindingReference{{FindingRef: FindingRef{run.RunID, finding.ID}}}}
	c := coordinatorClaim(t, root, in.TaskID)
	d := prepareTestDispatch(t, root, in)
	if _, e := dispatchMove(t, root, d, "working"); e != nil {
		t.Fatal(e)
	}
	s = transactionSnapshot(t, root, in.TaskID)
	commit := strings.Repeat("c", 40)
	record := ReviewDisposition{RecordID: "coordinator-fixed", RunID: run.RunID, FindingID: finding.ID, BatchID: run.BatchID, TaskID: in.TaskID, Author: "codex", ReportHash: run.Hashes["report.md"], Original: finding.Text, Status: "fixed", Basis: "验证本卡修复", FixCommit: commit, Verification: "测试验证", Authorization: &d.Authorization}
	testassert.Nil(t, SubmitReviewDisposition(root, record, s.Revision))
	s = transactionSnapshot(t, root, in.TaskID)
	if _, e := MoveWithOptions(s.Entry, root, "review", MoveOptions{Authorization: d.Authorization, DeliveryCommit: commit}); e != nil {
		t.Fatal(e)
	}
	c = coordinatorReconcile(t, root, c)
	batch, e := ReadReviewBatch(root, run.BatchID)
	testassert.Nil(t, e, e)
	testassert.Nil(t, AdvanceReviewBatch(root, ReviewBatchAdvance{BatchID: run.BatchID, ExpectedRevision: batch.Revision, Advance: ReviewAdvance{PreviousTarget: batch.TargetCommit, Target: commit, Reason: "接收同批修复", Deliveries: map[string]string{commit: in.TaskID}}}))
	return root, c, in, run, record
}

func TestCoordinatorCompletedFixSurvivesBatchAdvance(t *testing.T) {
	root, c, in, _, record := coordinatorAdvancedFix(t)
	commit := record.FixCommit
	// The immutable completed fix is historical evidence, even though its base
	// can no longer be used to send another fix against the advanced batch.
	testassert.NotNil(t, ValidateDispatchEvidence(root, in.TaskID, in.ID), "old fix still sendable after target advance")
	c = coordinatorReconcile(t, root, c)
	testassert.False(t, c.Members[in.TaskID].DeliveryCommit != commit || c.Members[in.TaskID].Dispatch.PendingDelivery, "completed fix lost at new target")
	s := transactionSnapshot(t, root, in.TaskID)
	testassert.Nil(t, os.Remove(filepath.Join(s.Entry.Path, dispositionPath(record))))
	if _, e := ReconcileCoordinator(context.Background(), root, coordinatorRequest(t, root, c), nil); e == nil {
		t.Fatal("lost author original accepted")
	}
}

// roundGroup claims a group of one member bound to dispatch "round-one" at epoch 1
// and one plain member, so archiving the first never ends the group. The claim
// token is a recognizable string the reasons must never repeat.
func roundGroup(t *testing.T, root string) (id string, c CoordinatorCheckpoint, d Dispatch) {
	t.Helper()
	id = coordinatorCard(t, root, "round-bound").Entry.TaskID
	rest := coordinatorCard(t, root, "round-rest").Entry.TaskID
	c, err := ClaimCoordinator(context.Background(), root, CoordinatorClaim{GroupID: coordinatorGroup, Owner: "coordinator", Token: firstToken, Basis: "测试编排授权", Members: []string{id, rest}})
	testassert.NoErr(t, err)
	d = prepareTestDispatch(t, root, dispatchInput(transactionSnapshot(t, root, id), "round-one"))
	if a := authFrom(transactionSnapshot(t, root, id).Text); a != (ExecutionAuthorization{DispatchID: "round-one", Epoch: 1}) {
		t.Fatalf("the card binds %+v", a)
	}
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
	next, err := ReconcileCoordinator(context.Background(), root, r, nil)
	var blocked *CoordinatorBlockedError
	testassert.False(t, err != nil && !errors.As(err, &blocked), err)
	b := next.Members[id].Blocked
	if b == nil {
		t.Fatalf("%s was not blocked: %+v", id, next.Members[id])
	}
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
	base := strings.Repeat("a", 40)
	other := strings.Repeat("c", 40)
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
			if m := blocked.Members[id]; m.Dispatch == nil || m.Dispatch.ID != "round-one" || m.State != "review" {
				t.Fatalf("a block moved the mirror: %+v", m)
			}
			// The same card and dispatch accept the observation the card names.
			next := coordinatorReconcile(t, root, blocked)
			if m := next.Members[id]; m.Blocked != nil || m.Dispatch == nil || m.Dispatch.ID != "round-one" || m.Dispatch.Epoch != 1 {
				t.Fatalf("a correct observation kept the block: %+v", m)
			}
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
		"base only": {CoordinatorObservation{Base: strings.Repeat("c", 40)},
			[]string{"the card binds no dispatch", "the observation gives no dispatch_id and no epoch", "the observation gives base " + strings.Repeat("c", 40)}},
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
			if next := coordinatorReconcile(t, root, blocked); next.Members[rest].Blocked != nil {
				t.Fatalf("a correct observation kept the block: %+v", next.Members[rest])
			}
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
				testassert.NoErr(t, testassert.ErrOf(MoveWithOptions(transactionSnapshot(t, root, id).Entry, root, target, MoveOptions{Result: result, Reason: "stop", Decision: "user"})))
				blocked, reason := reconcileBlocked(t, root, c, id, obs)
				requireReason(t, reason, "wrong dispatch round: "+id, "the card binds no dispatch", "the observation gives dispatch_id "+obs.DispatchID+" and epoch 1", "leave dispatch_id, epoch and base out")
				if next := coordinatorReconcile(t, root, blocked); next.Members[id].Blocked != nil || next.Members[id].State != target {
					t.Fatalf("a correct observation kept the block: %+v", next.Members[id])
				}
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
	if stored := storedCheckpoint(t, root); stored.Revision != first.Revision {
		t.Fatalf("a repeat wrote revision %d", stored.Revision)
	}
	third, other := reconcileBlocked(t, root, second, id, CoordinatorObservation{DispatchID: "round-two", Epoch: 1})
	testassert.False(t, other == reason || third.Revision != second.Revision+1, "another observation kept the text: %q at %d", other, third.Revision)
}

// The token of the coordinator is never written, also when an observation holds it
// by mistake in a field the reason echoes.
func TestRoundReasonNeverWritesTheToken(t *testing.T) {
	english(t)
	base := strings.Repeat("a", 40)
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
	c, err := ClaimCoordinator(context.Background(), root, CoordinatorClaim{GroupID: coordinatorGroup, Owner: "coordinator", Token: firstToken, Basis: "测试编排授权", Members: []string{id, rest}})
	testassert.NoErr(t, err)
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
		defer func() {
			testassert.CheckNil(t, locks.close())
		}()
		for _, name := range []string{"board", c.GroupID, reviewControlGroup, dispatchRegistry, taskStartGroup, id, "journal"} {
			testassert.Nil(t, locks.tryTake(root, control(root, "locks", name+".lock")), "%s lock held during Git verification", name)
		}
		testassert.Nil(t, locks.close())
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		b, e := ScanDispatchesContext(ctx, root, []string{id})
		if e != nil {
			t.Fatal("subscription read blocked during Git verification:", e)
		}
		if b.dispatches[id] == nil || b.dispatchErrors[id] != nil {
			t.Fatal("subscription read lacks dispatch facts", b.dispatchErrors[id])
		}
		return nil
	}
	next, e := ReconcileCoordinator(context.Background(), root, coordinatorRequest(t, root, c), verify)
	testassert.Nil(t, e, e)
	if calls != 1 || next.Revision != c.Revision+1 || next.Members[id].Dispatch == nil {
		t.Fatal("reconciliation did not commit verified facts", calls, next)
	}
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
			next, e := ReconcileCoordinator(context.Background(), root, coordinatorRequest(t, root, c), acceptGit)
			testassert.Nil(t, e, e)
			return next
		}},
		{name: "same request", replay: true, change: func(t *testing.T, root, _ string, _ CoordinatorCheckpoint, r CoordinatorReconcile) CoordinatorCheckpoint {
			next, e := ReconcileCoordinator(context.Background(), root, r, acceptGit)
			testassert.Nil(t, e, e)
			return next
		}},
		{name: "Git facts", code: "board.coordinator_conflict", change: func(t *testing.T, root, id string, c CoordinatorCheckpoint, _ CoordinatorReconcile) CoordinatorCheckpoint {
			// No producer rewrites a closure; the test edits both copies in place
			// so the closure differs while the card revision stays the same.
			s := transactionSnapshot(t, root, id)
			batch := "exempt-" + id
			testassert.Nil(t, WithTransaction(root, LockScope{Groups: []string{reviewControlGroup}}, func(tx *Transaction) error {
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
			verify := func(context.Context, CoordinatorGitFacts) error {
				want = tc.change(t, root, id, c, r)
				return nil
			}
			got, e := ReconcileCoordinator(context.Background(), root, r, verify)
			if tc.replay {
				if e != nil || !reflect.DeepEqual(got, want) {
					t.Fatal("same request did not replay its committed result", e)
				}
			} else {
				var ke *Error
				testassert.False(t, !errors.As(e, &ke) || ke.Code != tc.code, "want %s, got %v", tc.code, e)
			}
			after, e := ReadCoordinatorCheckpoint(root, c.GroupID)
			if e != nil || !reflect.DeepEqual(after, want) {
				t.Fatal("outer reconciliation changed the checkpoint", e)
			}
		})
	}
}

func TestCoordinatorGitFailureBlocksTheMember(t *testing.T) {
	root, _, c := unlockedGitFixture(t, "failed")
	absent := errors.New("Git ancestry absent")
	var blocked *CoordinatorBlockedError
	if _, e := ReconcileCoordinator(context.Background(), root, coordinatorRequest(t, root, c), func(context.Context, CoordinatorGitFacts) error { return absent }); !errors.As(e, &blocked) || !strings.Contains(e.Error(), absent.Error()) {
		t.Fatal("Git error not returned", e)
	}
	after, e := ReadCoordinatorCheckpoint(root, c.GroupID)
	testassert.Nil(t, e, e)
	coordinatorOnlyBlocked(t, c, after)
}

func bumpCoordinatorCard(t *testing.T, root, id string) {
	t.Helper()
	s := transactionSnapshot(t, root, id)
	testassert.Nil(t, fixtureWrite(root, s.Entry, s.Text+"\nbumped\n"))
}

func TestCoordinatorInvalidCardFailsBeforeGit(t *testing.T) {
	root, id, c := unlockedGitFixture(t, "invalid")
	r := coordinatorRequest(t, root, c)
	s := transactionSnapshot(t, root, id)
	text := strings.Replace(s.Text, "- SIZE: small", "- SIZE: huge", 1)
	testassert.NotEq(t, text, s.Text, "fixture has no SIZE line")
	testassert.Nil(t, os.WriteFile(filepath.Join(s.Entry.Path, "spec.md"), []byte(text), 0600))
	calls := 0
	_, e := ReconcileCoordinator(context.Background(), root, r, func(context.Context, CoordinatorGitFacts) error {
		calls++
		return errors.New("Git ancestry absent")
	})
	var blocked *CoordinatorBlockedError
	if !errors.As(e, &blocked) || !strings.Contains(e.Error(), "SIZE") || calls != 0 {
		t.Fatal("card error not reported before Git", e, calls)
	}
	after, e := ReadCoordinatorCheckpoint(root, c.GroupID)
	testassert.Nil(t, e, e)
	coordinatorOnlyBlocked(t, c, after)
}

func coordinatorWrapInput(t *testing.T, root, task, dispatch string) DispatchInput {
	t.Helper()
	in := DispatchInput{ID: dispatch, TaskID: task, Kind: "wrap-up", Message: "集成后收尾", Base: strings.Repeat("b", 40)}
	in.Evidence.WrapUp = &DispatchWrapUpBinding{Artifact: ArtifactReference{task, dispatchPath(dispatch, "integration")}, Git: DispatchIntegration{DispatchID: dispatch, TaskID: task, CWD: t.TempDir(), SourceCommit: in.Base, ReviewTarget: in.Base, ReviewBase: strings.Repeat("a", 40), TargetCommit: in.Base, TargetRef: "refs/heads/develop", Author: "coordinator", Basis: "结构测试；实际 Git 另由 launch 测试", VerifiedAt: time.Now().UTC()}}
	return in
}

func TestCoordinatorWrapUpRestartsAfterPartialArchive(t *testing.T) {
	root := tempBoard(t)
	a := coordinatorCard(t, root, "first")
	b := coordinatorCard(t, root, "second")
	ids := []string{a.Entry.TaskID, b.Entry.TaskID}
	c := coordinatorClaim(t, root, ids...)
	reqs := map[string]string{"PMQA": "required", "Security": "required"}
	gatePlan(t, root, ids, reqs)
	pmqa := gateRun(t, root, archiveInput(ids, "coordinator-pmqa", "PMQA"), emptyFindings())
	assignGate(t, root, pmqa, map[string][]string{})
	// A successful PMQA alone cannot manufacture Security or close the batch.
	if _, e := gateClose(t, root, map[string]ReviewRoleConclusion{"PMQA": passRole(pmqa)}); e == nil {
		t.Fatal("missing Security closed")
	}
	pending := coordinatorReconcile(t, root, c)
	testassert.Eq(t, pending.Members[ids[0]].Review.Status, "pending", "missing role reported closed")
	sec := gateRun(t, root, archiveInput(ids, "coordinator-security", "Security"), emptyFindings())
	assignGate(t, root, sec, map[string][]string{})
	closure, e := gateClose(t, root, map[string]ReviewRoleConclusion{"PMQA": passRole(pmqa), "Security": passRole(sec)})
	testassert.Nil(t, e, e)
	dispatches := []Dispatch{}
	for i, id := range ids {
		dispatches = append(dispatches, prepareTestDispatch(t, root, coordinatorWrapInput(t, root, id, []string{"wrap-first", "wrap-second"}[i])))
	}
	calls := 0
	verify := func(_ context.Context, f CoordinatorGitFacts) error {
		calls++
		testassert.False(t, len(f.Closures) != 1 || !reflect.DeepEqual(f.Closures[0], closure), "closure originals not consumed")
		return nil
	}
	c, e = ReconcileCoordinator(context.Background(), root, coordinatorRequest(t, root, pending), verify)
	testassert.Nil(t, e, e)
	for i, d := range dispatches {
		for _, state := range []string{"working", "done"} {
			if _, e = dispatchMove(t, root, d, state); e != nil {
				t.Fatal(e)
			}
		}
		if i == 0 {
			s := transactionSnapshot(t, root, d.Input.TaskID)
			if _, e = MoveWithOptions(s.Entry, root, "archived", MoveOptions{Result: "completed", Reason: "用户确认归档", Decision: "测试决定"}); e != nil {
				t.Fatal(e)
			}
		}
		// A new consumer sees an archived first card and a still-pending second
		// card; neither requires historical review-working-done edges.
		c, e = ReadCoordinatorCheckpoint(root, coordinatorGroup)
		testassert.Nil(t, e, e)
		c, e = ReconcileCoordinator(context.Background(), root, coordinatorRequest(t, root, c), verify)
		testassert.Nil(t, e, e)
		testassert.False(t, c.Members[d.Input.TaskID].Dispatch.PendingWrapUp, "completed round remains pending")
	}
	// The archived member left the Git checks; its round stays as a record.
	if calls < 4 {
		t.Fatal("same delivery not reverified", calls)
	}
	for _, id := range ids {
		m := c.Members[id]
		testassert.False(t, len(m.Review.Runs) != 2 || m.Dispatch.Integration.TaskID != id || m.Dispatch.PendingConfirmation || m.DeliveryCommit != strings.Repeat("b", 40), m)
		// No-finding members did not acquire artificial author records.
		for _, run := range []ReviewRun{pmqa, sec} {
			v, e := ReadReviewBatchView(root, run.BatchID)
			testassert.Nil(t, e, e)
			for _, r := range v.Runs {
				testassert.Eq(t, len(r.Records), 0, "fabricated author record")
			}
		}
	}
	before := c
	s := transactionSnapshot(t, root, ids[0])
	testassert.Nil(t, os.WriteFile(filepath.Join(s.Entry.Path, "reviews", pmqa.RunID, "report.md"), []byte("damaged"), 0600))
	after, e := ReconcileCoordinator(context.Background(), root, coordinatorRequest(t, root, c), verify)
	testassert.Nil(t, e, e)
	coordinatorOnlyBlocked(t, before, after)
}

func TestCoordinatorWrapUpRequiresGitAndDedicatedGrant(t *testing.T) {
	root := tempBoard(t)
	s := coordinatorCard(t, root, "grant")
	c := coordinatorClaim(t, root, s.Entry.TaskID)
	exemptReviewFixture(t, root, s.Entry.TaskID)
	d := prepareTestDispatch(t, root, coordinatorWrapInput(t, root, s.Entry.TaskID, "wrap-grant"))
	r := coordinatorRequest(t, root, c)
	if _, e := ReconcileCoordinator(context.Background(), root, r, nil); e == nil {
		t.Fatal("board inferred actual Git integration")
	}
	if _, e := ReconcileCoordinator(context.Background(), root, r, func(context.Context, CoordinatorGitFacts) error { return errors.New("Git ancestry absent") }); e == nil {
		t.Fatal("Git error ignored")
	}
	verify := func(context.Context, CoordinatorGitFacts) error { return nil }
	c, e := ReconcileCoordinator(context.Background(), root, r, verify)
	testassert.Nil(t, e, e)
	stored, e := ReadDispatch(root, s.Entry.TaskID, d.Input.ID)
	testassert.Nil(t, e, e)
	testassert.False(t, stored.WrapUpAuthority != nil || stored.Authorization != d.Authorization, "reconciliation granted on-behalf authority")
	// The dedicated producer still rejects absent, unknown or live identities.
	for _, outcome := range []string{"", "delivery-unknown", "alive"} {
		if _, e = AuthorizeDispatchWrapUp(root, s.Entry.TaskID, d.Input.ID, d.Revision, "coordinator", "测试", WrapUpExitEvidence{Outcome: outcome}); e == nil {
			t.Fatal("invalid exit granted")
		}
	}
	current := transactionSnapshot(t, root, s.Entry.TaskID)
	if _, e = BindExecutionCursor(root, current.Entry); e != nil {
		t.Fatal(e)
	}
	if _, e = BeginTakeover(root, current.Entry, TakeoverInput{Owner: "codex", Session: "original"}); e != nil {
		t.Fatal(e)
	}
	testassert.Nil(t, ConfirmTaskStart(root, current.Entry))
	current = transactionSnapshot(t, root, s.Entry.TaskID)
	exit := WrapUpExitEvidence{Outcome: "stopped", CardRevision: current.Revision, Session: "original", Window: MetadataFrom(current.Text, FieldWindow), Owner: MetadataFrom(current.Text, FieldOwner), StartedAt: MetadataFrom(current.Text, FieldStartedAt), ObservedAt: time.Now().UTC()}
	next, e := AuthorizeDispatchWrapUp(root, s.Entry.TaskID, d.Input.ID, d.Revision, "coordinator", "已确认退出，仅代收尾", exit)
	testassert.Nil(t, e, e)
	c, e = ReconcileCoordinator(context.Background(), root, coordinatorRequest(t, root, c), verify)
	testassert.Nil(t, e, e)
	testassert.False(t, c.Members[s.Entry.TaskID].Dispatch.WrapUpAuthority == nil || c.Members[s.Entry.TaskID].Dispatch.Epoch != next.Authorization.Epoch, "dedicated grant not consumed")
	if _, e = dispatchMove(t, root, d, "working"); e == nil {
		t.Fatal("old executor not fenced")
	}
}
