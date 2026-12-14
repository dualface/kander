package board

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

func TestDispatchInProgress(t *testing.T) {
	tests := []struct {
		state DispatchState
		want  bool
	}{
		{DispatchPrepared, true},
		{DispatchUnknown, true},
		{DispatchAccepted, true},
		{DispatchCompleted, false},
		{DispatchFailed, false},
		{DispatchCancelled, false},
		// A state this version does not know is deliberately not in progress.
		{"", false},
		{"retired", false},
	}
	for _, tt := range tests {
		testassert.CheckEq(t, DispatchInProgress(tt.state), tt.want, "DispatchInProgress(%q)", tt.state)
	}
}

func dispatchCard(t *testing.T, root, slug string) Snapshot {
	t.Helper()
	s := transactionCard(t, root, slug, false)
	text := readyText(s)
	text = strings.Replace(text, "- TASK_BRANCH:", "- TASK_BRANCH: dispatch-test", 1)
	text = strings.ReplaceAll(text, "<FILL_IN>", "fixture")
	updateSnapshot(t, root, s, text)
	for _, state := range []string{"todo", "working", "review"} {
		mustMoveEntry(t, root, transactionSnapshot(t, root, s.Entry.TaskID).Entry, state)
	}
	return transactionSnapshot(t, root, s.Entry.TaskID)
}
func dispatchInput(s Snapshot, id string) DispatchInput {
	return DispatchInput{ID: id, TaskID: s.Entry.TaskID, Kind: "sync", Message: "修复本轮问题", Base: sha("a")}
}
func prepareTestDispatch(t *testing.T, root string, in DispatchInput) Dispatch {
	t.Helper()
	d, err := PrepareDispatch(root, in)
	testassert.NoErr(t, err)
	return d
}
func dispatchMove(t *testing.T, root string, d Dispatch, target string) (Entry, error) {
	t.Helper()
	s := transactionSnapshot(t, root, d.Input.TaskID)
	o := MoveOptions{Authorization: d.Authorization}
	if target != "working" {
		o.DeliveryCommit = sha("b")
	}
	if target == "done" {
		o.Result = "completed"
	}
	return MoveWithOptions(s.Entry, root, target, o)
}

func TestDispatchIntentIdempotencyAndGlobalConflict(t *testing.T) {
	root := tempBoard(t)
	s := dispatchCard(t, root, "intent")
	in := dispatchInput(s, "intent-one")
	var wg sync.WaitGroup
	results := make(chan Dispatch, 4)
	failures := make(chan error, 4)
	for range 4 {
		wg.Go(func() { d, err := PrepareDispatch(root, in); results <- d; failures <- err })
	}
	wg.Wait()
	close(results)
	close(failures)
	for err := range failures {
		testassert.NoErr(t, err)
	}
	var first Dispatch
	for d := range results {
		if first.Input.ID == "" {
			first = d
		} else {
			testassert.DeepEq(t, d, first, "duplicate changed intent/deadline")
		}
	}
	testassert.False(t, first.State != DispatchPrepared || first.Accepted != nil || first.Completed != nil, first)
	current := transactionSnapshot(t, root, s.Entry.TaskID)
	testassert.Eq(t, current.Revision, s.Revision+1, "duplicate advanced revision: %d -> %d", s.Revision, current.Revision)
	other := dispatchCard(t, root, "other")
	for _, change := range []func(*DispatchInput){func(i *DispatchInput) { i.Message += "wrong" }, func(i *DispatchInput) { i.Base = sha("b") }, func(i *DispatchInput) { i.TaskID = other.Entry.TaskID }, func(i *DispatchInput) { i.Kind = "fix" }, func(i *DispatchInput) { i.ConfirmBy = time.Now().Add(time.Hour) }} {
		bad := in
		change(&bad)
		testassert.Err(t, testassert.ErrOf(PrepareDispatch(root, bad)), "different input accepted")
	}
	testassert.Err(t, testassert.ErrOf(PrepareDispatch(root, dispatchInput(s, "second"))), "two active grants")
	testassert.NoErr(t, testassert.ErrOf(BeginDispatchAttempt(root, s.Entry.TaskID, in.ID, first.Revision)))
	retried := prepareTestDispatch(t, root, in)
	testassert.False(t, retried.State != DispatchUnknown || retried.Accepted != nil || !retried.Input.ConfirmBy.Equal(first.Input.ConfirmBy), retried)
	testassert.Err(t, testassert.ErrOf(BeginDispatchAttempt(root, s.Entry.TaskID, in.ID, first.Revision)), "stale attempt CAS accepted")
}

func TestDispatchReceiptsFenceUpdatesAndFastRounds(t *testing.T) {
	root := tempBoard(t)
	s := dispatchCard(t, root, "receipts")
	d := prepareTestDispatch(t, root, dispatchInput(s, "round-one"))
	before := transactionSnapshot(t, root, s.Entry.TaskID)
	testassert.Err(t, testassert.ErrOf(dispatchMove(t, root, d, "review")), "completion without acceptance")
	testassert.Err(t, testassert.ErrOf(MoveEntry(before.Entry, root, "working")), "unbound move bypassed grant")
	testassert.Err(t, UpdateDocument(root, s.Entry.TaskID, UpdateOptions{Document: "notes.md", Text: "premature", ExpectedRevision: before.Revision, Authorization: d.Authorization}), "prepared author wrote")
	testassert.NoErr(t, testassert.ErrOf(dispatchMove(t, root, d, "working")))
	accepted := transactionSnapshot(t, root, s.Entry.TaskID)
	current := mustReadDispatch(t, root, s.Entry.TaskID, d.Input.ID)
	testassert.False(t, current.Accepted == nil || current.Accepted.CardRevision != accepted.Revision || accepted.Entry.State != "working", current)
	replay := false
	mustMove(t, root, accepted.Entry, "working", MoveOptions{Authorization: d.Authorization, Replayed: &replay})
	testassert.True(t, replay, "acceptance move did not report replay")
	testassert.Eq(t, transactionSnapshot(t, root, s.Entry.TaskID).Revision, accepted.Revision, "replay rewrote revision")
	for _, auth := range []ExecutionAuthorization{{}, {DispatchID: d.Input.ID, Epoch: d.Authorization.Epoch + 1}, {DispatchID: "wrong", Epoch: d.Authorization.Epoch}} {
		testassert.Err(t, UpdateDocument(root, s.Entry.TaskID, UpdateOptions{Document: "notes.md", Text: "stale", ExpectedRevision: accepted.Revision, Authorization: auth}), "unauthorized body accepted")
	}
	testassert.NoErr(t, UpdateDocument(root, s.Entry.TaskID, UpdateOptions{Document: "notes.md", Text: "new content", ExpectedRevision: accepted.Revision, Authorization: d.Authorization}))
	testassert.Err(t, fixtureWrite(root, accepted.Entry, accepted.Text+"stale window"), "stale rollback overwrote body")
	testassert.NoErr(t, testassert.ErrOf(dispatchMove(t, root, d, "review")))
	completed := transactionSnapshot(t, root, s.Entry.TaskID)
	current = mustReadDispatch(t, root, s.Entry.TaskID, d.Input.ID)
	testassert.False(t, current.State != DispatchCompleted || current.Completed.CardRevision != completed.Revision, current)
	replay = false
	mustMove(t, root, completed.Entry, "review", MoveOptions{Authorization: d.Authorization, DeliveryCommit: sha("b"), Replayed: &replay})
	testassert.True(t, replay, "completion move did not report replay")
	testassert.Err(t, testassert.ErrOf(MoveWithOptions(completed.Entry, root, "review", MoveOptions{Authorization: d.Authorization, DeliveryCommit: sha("c")})), "changed completion evidence accepted")
	next := prepareTestDispatch(t, root, dispatchInput(completed, "round-two"))
	testassert.Eq(t, next.Authorization.Epoch, d.Authorization.Epoch+1, "epoch not advanced")
	testassert.Err(t, testassert.ErrOf(dispatchMove(t, root, d, "working")), "old epoch accepted after new intent")
	testassert.NoErr(t, testassert.ErrOf(dispatchMove(t, root, next, "working")))
	testassert.NoErr(t, testassert.ErrOf(dispatchMove(t, root, next, "review")))
	latest := transactionSnapshot(t, root, s.Entry.TaskID)
	testassert.Err(t, UpdateDocument(root, s.Entry.TaskID, UpdateOptions{Document: "notes.md", Text: "late", ExpectedRevision: latest.Revision, Authorization: d.Authorization}), "old executor bypassed with fresh revision")
	testassert.Err(t, fixtureWrite(root, completed.Entry, completed.Text), "old window operation revived")
	testassert.Eq(t, testkit.ReadFile(t, filepath.Join(latest.Entry.Path, "notes.md")), "new content", "new content lost")
}

func TestDispatchWrapUpTakeoverAndExpiry(t *testing.T) {
	root := tempBoard(t)
	s := dispatchCard(t, root, "wrap")
	in := dispatchInput(s, "wrap-one")
	bindWrapUpFixture(t, root, &in)
	d := prepareTestDispatch(t, root, in)
	testassert.NoErr(t, testassert.ErrOf(dispatchMove(t, root, d, "working")))
	s = transactionSnapshot(t, root, s.Entry.TaskID)
	text, _ := setMetadata(s.Text, FieldSession, "original-session")
	testassert.NoErr(t, fixtureWrite(root, s.Entry, text))
	s = transactionSnapshot(t, root, s.Entry.TaskID)
	successor := mustReauthorize(t, root, s.Entry.TaskID, d.Input.ID, 2, stoppedDispatchFixture(s))
	testassert.True(t, successor.Input.ConfirmBy.Equal(d.Input.ConfirmBy), "takeover reset deadline")
	testassert.Err(t, testassert.ErrOf(dispatchMove(t, root, d, "done")), "old epoch completed")
	testassert.NoErr(t, testassert.ErrOf(dispatchMove(t, root, successor, "working")))
	testassert.Err(t, testassert.ErrOf(dispatchMove(t, root, successor, "review")), "wrap-up completed into review")
	testassert.NoErr(t, testassert.ErrOf(dispatchMove(t, root, successor, "done")))
	now := mustReadDispatch(t, root, s.Entry.TaskID, d.Input.ID)
	final := transactionSnapshot(t, root, s.Entry.TaskID)
	testassert.False(t, now.Completed.State != "done" || now.Completed.CardRevision != final.Revision || MetadataFrom(final.Text, FieldResult) != "completed", now)
	s = dispatchCard(t, root, "expiry")
	in = dispatchInput(s, "expired")
	in.CreatedAt = time.Now().Add(-time.Hour)
	in.ConfirmBy = time.Now().Add(-time.Minute)
	expired := prepareTestDispatch(t, root, in)
	testassert.Err(t, testassert.ErrOf(dispatchMove(t, root, expired, "working")), "expired grant accepted")
	testassert.Err(t, testassert.ErrOf(BeginDispatchAttempt(root, s.Entry.TaskID, expired.Input.ID, expired.Revision)), "expired grant sent")
	testassert.NoErr(t, EndDispatch(root, s.Entry.TaskID, expired.Input.ID, expired.Revision, DispatchCancelled, "explicit cancellation"))
	testassert.Err(t, testassert.ErrOf(dispatchMove(t, root, expired, "working")), "cancelled accepted")
}

func TestDispatchManagedArtifactsAndReplayedMove(t *testing.T) {
	root := tempBoard(t)
	s := dispatchCard(t, root, "cli")
	d := prepareTestDispatch(t, root, dispatchInput(s, ""))
	testassert.NotEq(t, d.Input.ID, "", "missing generated ID")
	move := func() bool {
		t.Helper()
		replayed := false
		mustMove(t, root, transactionSnapshot(t, root, s.Entry.TaskID).Entry, "working", MoveOptions{Authorization: ExecutionAuthorization{DispatchID: d.Input.ID, Epoch: 1}, Replayed: &replayed})
		return replayed
	}
	testassert.False(t, move(), "first move reported a replay")
	fresh := transactionSnapshot(t, root, s.Entry.TaskID)
	testassert.Err(t, UpdateDocument(root, s.Entry.TaskID, UpdateOptions{Document: dispatchPath(d.Input.ID, "state"), Text: "forged", ExpectedRevision: fresh.Revision, Authorization: d.Authorization}), "managed dispatch overwritten")
	testassert.True(t, move(), "second move did not report a replay")
}

func TestDispatchFencesReviewAuthorDisposition(t *testing.T) {
	root, id, _ := seedGateBoard(t, "dispatch-author", archiveRequirements())
	f := ReviewFinding{ID: "PM-01", Tier: "medium", Text: "原文", Evidence: "x:1"}
	run := gateRun(t, root, archiveInput([]string{id}, "pm", "PMQA"), findingsWith([]ReviewFinding{f}))
	assignGate(t, root, run, map[string][]string{f.ID: {id}})
	s := transactionSnapshot(t, root, id)
	text, _ := setMetadata(s.Text, FieldSession, "codex disposition-session")
	testassert.NoErr(t, fixtureWrite(root, s.Entry, text))
	grant := prepareTestDispatch(t, root, dispatchInput(s, "author-round"))
	testassert.NoErr(t, testassert.ErrOf(dispatchMove(t, root, grant, "working")))
	d := ReviewDisposition{RecordID: "one", RunID: run.RunID, FindingID: f.ID, BatchID: run.BatchID, TaskID: id, Author: "codex", ReportHash: run.Hashes["report.md"], Original: f.Text, Status: "rejected", Basis: "具体代码与契约证据"}
	s = transactionSnapshot(t, root, id)
	testassert.Err(t, SubmitReviewDisposition(root, d, s.Revision), "unbound author bypassed dispatch fence")
	wrong := grant.Authorization
	wrong.Epoch++
	d.Authorization = &wrong
	testassert.Err(t, SubmitReviewDisposition(root, d, s.Revision), "wrong epoch submitted review disposition")
	current := mustReadDispatch(t, root, id, grant.Input.ID)
	next := mustReauthorize(t, root, id, grant.Input.ID, current.Revision, stoppedDispatchFixture(s))
	testassert.NoErr(t, testassert.ErrOf(dispatchMove(t, root, next, "working")))
	s = transactionSnapshot(t, root, id)
	d.Authorization = &grant.Authorization
	testassert.Err(t, SubmitReviewDisposition(root, d, s.Revision), "retired epoch submitted disposition using current revision")
	d.Authorization = &next.Authorization
	testassert.NoErr(t, SubmitReviewDisposition(root, d, s.Revision))
}

func TestDispatchLifecycleCancellationPreservesReceipts(t *testing.T) {
	root := tempBoard(t)
	s := dispatchCard(t, root, "cancel-lifecycle")
	d := prepareTestDispatch(t, root, dispatchInput(s, "cancel-round"))
	testassert.NoErr(t, testassert.ErrOf(dispatchMove(t, root, d, "working")))
	s = transactionSnapshot(t, root, s.Entry.TaskID)
	testassert.Err(t, testassert.ErrOf(MoveWithOptions(s.Entry, root, "archived", MoveOptions{Result: "cancelled"})), "missing lifecycle decision accepted")
	mustMove(t, root, s.Entry, "archived", MoveOptions{Result: "cancelled", Reason: "用户取消任务", Decision: "本次明确决定"})
	current := mustReadDispatch(t, root, s.Entry.TaskID, d.Input.ID)
	testassert.False(t, current.State != DispatchCancelled || current.Accepted == nil, "cancellation erased original receipt")
}

func TestDispatchWindowWritesFromCommittedScans(t *testing.T) {
	root := tempBoard(t)
	s := dispatchCard(t, root, "scan-grant")
	d := prepareTestDispatch(t, root, dispatchInput(s, "scan-round"))
	testassert.NoErr(t, testassert.ErrOf(dispatchMove(t, root, d, "working")))
	for _, read := range []func() (Board, error){func() (Board, error) { return Scan(root) }, func() (Board, error) { return ScanTargets(root, []string{s.Entry.TaskID}) }} {
		view, err := read()
		testassert.NoErr(t, err)
		entry, err := Locate(view, s.Entry.TaskID)
		testassert.NoErr(t, err)
		text, err := view.Document(s.Entry.TaskID)
		testassert.NoErr(t, err)
		testassert.NoErr(t, fixtureWrite(root, entry, text+"\nwindow writer record\n"), "scan lost execution cursor")
	}
}

// The child stages through the same intent/receipt producers as the public
// API, then pauses publication at durable boundaries for an actual OS kill.
func TestDispatchCrashChild(t *testing.T) {
	root := os.Getenv("KANDER_DISPATCH_CRASH_ROOT")
	if root == "" {
		return
	}
	id := os.Getenv("KANDER_DISPATCH_CRASH_TASK")
	mode := os.Getenv("KANDER_DISPATCH_CRASH_MODE")
	stage := os.Getenv("KANDER_DISPATCH_CRASH_STAGE")
	scope := LockScope{Tasks: []string{id}, Groups: []string{dispatchRegistry, reviewControlGroup, taskStartGroup}, ExclusiveBoard: true}
	locks, err := acquire(root, scope)
	testassert.NoErr(t, err)
	defer locks.close()
	tx := &Transaction{root: root, scope: scope, record: OperationRecord{Schema: 1, ID: "dispatch-crash", Phase: "prepared", Revisions: map[string]uint64{}, Groups: scope.Groups}}
	s, err := tx.Snapshot(id)
	testassert.NoErr(t, err)
	if mode == "create" {
		in := dispatchInput(s, "crash-intent")
		in.CreatedAt = time.Date(2026, 9, 8, 0, 0, 0, 0, time.UTC)
		in.ConfirmBy = in.CreatedAt.AddDate(10, 0, 0)
		var d Dispatch
		testassert.NoErr(t, tx.prepareDispatch(in, &d))
	} else {
		d, err := readDispatch(tx, id, "crash-intent")
		testassert.NoErr(t, err)
		target := "working"
		o := MoveOptions{Authorization: d.Authorization}
		if mode == "complete" || mode == "done" {
			target = "review"
			o.DeliveryCommit = sha("b")
		}
		if mode == "done" {
			target = "done"
			o.Result = "completed"
		}
		testassert.NoErr(t, testassert.ErrOf3(stageDispatchMove(tx, s, target, o)))
		text, err := moveMetadata(s.Text, s.Entry.State, target, o)
		testassert.NoErr(t, err)
		if target == "done" {
			text, err = completionMetadata(text)
			testassert.NoErr(t, err)
		}
		if text != s.Text {
			testassert.NoErr(t, tx.Put(id, "spec.md", text))
		}
		testassert.NoErr(t, tx.Relocate(id, target))
	}
	rec := &tx.record
	testassert.NoErr(t, validateRecord(root, rec))
	path := control(root, "operations", rec.ID+".json")
	testassert.NoErr(t, writeOperation(root, path, *rec, false))
	if stage == "prepared" {
		crashBoundary()
	}
	for _, dir := range rec.Directories {
		testassert.NoErr(t, fs.CreatePrivateDirectory(root, filepath.Join(root, dir)))
	}
	if stage == "directories" {
		crashBoundary()
	}
	for i, f := range rec.Files {
		testassert.NoErr(t, fs.WriteTextAtomic(root, filepath.Join(root, f.Path), f.After, f.Before != nil))
		if stage == "first-file" && i == 0 {
			crashBoundary()
		}
	}
	if stage == "files" {
		crashBoundary()
	}
	for _, e := range rec.Entries {
		testassert.NoErr(t, fs.Rename(root, filepath.Join(root, e.From), filepath.Join(root, e.To)))
	}
	if stage == "rename" {
		crashBoundary()
	}
	for task, v := range rec.Revisions {
		testassert.NoErr(t, writeJSON(root, control(root, "versions", task+".json"), versionRecord{Revision: v, OperationID: rec.ID, ContractFrozen: true}, true))
	}
	if stage == "revision" {
		crashBoundary()
	}
	testassert.NoErr(t, applyRecord(root, path, rec))
	crashBoundary()
}

func TestDispatchKillRecovery(t *testing.T) {
	for _, mode := range []string{"create", "accept", "complete", "done"} {
		for _, stage := range []string{"prepared", "directories", "first-file", "files", "rename", "revision", "committed"} {
			t.Run(mode+"/"+stage, func(t *testing.T) {
				root := tempBoard(t)
				s := dispatchCard(t, root, "crash")
				in := dispatchInput(s, "crash-intent")
				in.CreatedAt = time.Date(2026, 9, 8, 0, 0, 0, 0, time.UTC)
				in.ConfirmBy = in.CreatedAt.AddDate(10, 0, 0)
				if mode != "create" {
					if mode == "done" {
						bindWrapUpFixture(t, root, &in)
					}
					d := prepareTestDispatch(t, root, in)
					if mode == "complete" || mode == "done" {
						testassert.NoErr(t, testassert.ErrOf(dispatchMove(t, root, d, "working")))
					}
				}
				before := transactionSnapshot(t, root, s.Entry.TaskID)
				killAtBoundary(t, "TestDispatchCrashChild", "crash-boundary",
					"KANDER_DISPATCH_CRASH_ROOT="+root, "KANDER_DISPATCH_CRASH_TASK="+s.Entry.TaskID,
					"KANDER_DISPATCH_CRASH_MODE="+mode, "KANDER_DISPATCH_CRASH_STAGE="+stage)
				if stage != "committed" {
					testassert.Err(t, testassert.ErrOf(ReadSnapshot(root, s.Entry.TaskID)), "partial receipt exposed")
				}
				_, _, _, _, err := InitBoardWithOptions("", InitOptions{Maintenance: true})
				testassert.NoErr(t, err)
				after := transactionSnapshot(t, root, s.Entry.TaskID)
				d := mustReadDispatch(t, root, s.Entry.TaskID, "crash-intent")
				testassert.Eq(t, after.Revision, before.Revision+1, "revision %d -> %d", before.Revision, after.Revision)
				expected, state := DispatchPrepared, "review"
				if mode == "accept" {
					expected, state = DispatchAccepted, "working"
				}
				if mode == "complete" || mode == "done" {
					expected = DispatchCompleted
				}
				if mode == "done" {
					state = "done"
				}
				testassert.False(t, d.State != expected || after.Entry.State != state, "state/receipt differ: %s %s", after.Entry.State, d.State)
				in.CreatedAt, in.ConfirmBy = time.Time{}, time.Time{}
				retried := prepareTestDispatch(t, root, in)
				testassert.True(t, retried.Input.ConfirmBy.Equal(d.Input.ConfirmBy), "deadline reset")
				testassert.MapLen(t, mustScan(t, root).Entries, 1, "duplicate after recovery")
				original := testkit.ReadJSON[Dispatch](t, filepath.Join(after.Entry.Path, dispatchPath(d.Input.ID, "intent")))
				testassert.Eq(t, original.Input.ID, d.Input.ID, "original lost")
			})
		}
	}
}

func stoppedDispatchFixture(s Snapshot) WrapUpExitEvidence {
	return WrapUpExitEvidence{Outcome: "stopped", CardRevision: s.Revision,
		Session: MetadataFrom(s.Text, FieldSession), Window: MetadataFrom(s.Text, FieldWindow),
		Owner: MetadataFrom(s.Text, FieldOwner), StartedAt: MetadataFrom(s.Text, FieldStartedAt), ObservedAt: time.Now().UTC()}
}

// Backdate a fully accepted fixture to exercise recovery ten minutes later
// without a ten-minute wall-clock delay. Production never rewrites intent.
func expiredAcceptedFixture(t *testing.T) (string, Dispatch, Snapshot) {
	t.Helper()
	root := tempBoard(t)
	s := dispatchCard(t, root, "accepted-recovery")
	text, _ := setMetadata(s.Text, FieldSession, "codex original-session")
	text, _ = setMetadata(text, FieldWindow, "herdr:t1:p1")
	text, _ = setMetadata(text, FieldOwner, "codex")
	testassert.NoErr(t, fixtureWrite(root, s.Entry, text))
	d := prepareTestDispatch(t, root, dispatchInput(s, "accepted-recovery"))
	testassert.NoErr(t, testassert.ErrOf(dispatchMove(t, root, d, "working")))
	d = mustReadDispatch(t, root, s.Entry.TaskID, d.Input.ID)
	d.Input.CreatedAt = time.Now().UTC().Add(-12 * time.Minute)
	d.Input.ConfirmBy = d.Input.CreatedAt.Add(120 * time.Second)
	d.Accepted.At = d.Input.CreatedAt.Add(time.Second)
	testassert.NoErr(t, WithTransaction(root, LockScope{Tasks: []string{s.Entry.TaskID}}, func(tx *Transaction) error {
		for name, value := range map[string]any{"intent": d, "state": d, "accepted-1": d.Accepted} {
			if err := tx.Put(s.Entry.TaskID, dispatchPath(d.Input.ID, name), reviewJSON(value)); err != nil {
				return err
			}
		}
		return nil
	}))
	return root, d, transactionSnapshot(t, root, s.Entry.TaskID)
}

func TestAcceptedRecoveryRejectsUnprovenExit(t *testing.T) {
	root, d, s := expiredAcceptedFixture(t)
	for _, tc := range []struct {
		name   string
		change func(*WrapUpExitEvidence)
	}{
		{"alive", func(e *WrapUpExitEvidence) { e.Outcome = "alive" }},
		{"unknown", func(e *WrapUpExitEvidence) { e.Outcome = "unknown" }},
		{"expired", func(e *WrapUpExitEvidence) { e.ObservedAt = time.Now().Add(-31 * time.Second) }},
		{"future", func(e *WrapUpExitEvidence) { e.ObservedAt = time.Now().Add(time.Minute) }},
		{"missing-session", func(e *WrapUpExitEvidence) { e.Session = "" }},
		{"session", func(e *WrapUpExitEvidence) { e.Session += "other" }},
		{"window", func(e *WrapUpExitEvidence) { e.Window += "other" }},
		{"owner", func(e *WrapUpExitEvidence) { e.Owner += "other" }},
		{"started-at", func(e *WrapUpExitEvidence) { e.StartedAt += "other" }},
		{"revision", func(e *WrapUpExitEvidence) { e.CardRevision-- }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			exit := stoppedDispatchFixture(s)
			tc.change(&exit)
			testassert.Err(t, testassert.ErrOf(ReauthorizeDispatch(root, d.Input.TaskID, d.Input.ID, d.Revision, exit)), "unproven observation rotated epoch")
		})
	}
	testassert.Err(t, testassert.ErrOf(ReauthorizeDispatch(root, d.Input.TaskID, d.Input.ID, d.Revision)), "accepted takeover without stopped evidence")
	testassert.DeepEq(t, mustReadDispatch(t, root, d.Input.TaskID, d.Input.ID), d, "rejection changed dispatch")
}

func TestAcceptedRecoveryPersistsDeadlineAndFencesWrites(t *testing.T) {
	root, d, stale := expiredAcceptedFixture(t)
	next := mustReauthorize(t, root, d.Input.TaskID, d.Input.ID, d.Revision, stoppedDispatchFixture(stale))
	testassert.Eq(t, next.Execution.ConfirmBy.Sub(next.Execution.IssuedAt), 120*time.Second, "deadline: %+v", next)
	testassert.DeepEq(t, next.Input, d.Input, "intent changed")
	testassert.Eq(t, next.Authorization.Epoch, 2, "epoch: %+v", next)
	testassert.Err(t, testassert.ErrOf(ReauthorizeDispatch(root, d.Input.TaskID, d.Input.ID, d.Revision, stoppedDispatchFixture(stale))), "stale dispatch CAS rotated twice")
	current := transactionSnapshot(t, root, d.Input.TaskID)
	for _, state := range []string{"working", "review", "done"} {
		testassert.Err(t, testassert.ErrOf(dispatchMove(t, root, d, state)), "old epoch moved %s", state)
	}
	for _, document := range []string{"spec.md", "notes.md"} {
		testassert.Err(t, UpdateDocument(root, d.Input.TaskID, UpdateOptions{Document: document, Text: current.Text + "\nstale body\n", ExpectedRevision: current.Revision, Authorization: d.Authorization}), "old epoch updated %s", document)
	}
	// Even knowledge of the latest revision cannot rescue an old epoch.
	stale.Entry.Version.revision = current.Revision
	windowText, _ := setMetadata(stale.Text, FieldWindow, "herdr:t2:p2")
	testassert.Err(t, fixtureWrite(root, stale.Entry, windowText), "old runtime writer updated WINDOW")
	next, err := BeginDispatchAttempt(root, d.Input.TaskID, d.Input.ID, next.Revision, current.Revision)
	testassert.NoErr(t, err, "new epoch could not send after old deadline")
	testassert.NoErr(t, testassert.ErrOf(dispatchMove(t, root, next, "working")), "new epoch could not accept")
	testassert.NoErr(t, testassert.ErrOf(dispatchMove(t, root, next, "review")), "new epoch could not complete")
	current = transactionSnapshot(t, root, d.Input.TaskID)
	archived := testkit.ReadJSON[Dispatch](t, filepath.Join(current.Entry.Path, dispatchPath(d.Input.ID, "execution-1")))
	testassert.DeepEq(t, archived, d, "lost retired execution")
	shown := mustReadDispatch(t, root, d.Input.TaskID, d.Input.ID)
	testassert.False(t, shown.State != DispatchCompleted || shown.Completed.DeliveryCommit != sha("b") || !shown.AcceptBefore().Equal(next.AcceptBefore()) || !shown.Input.ConfirmBy.Equal(d.Input.ConfirmBy), "show lost deadlines/receipt: %+v", shown)
	// The deadline is checked against the execution original on every read.
	shown.Execution.ConfirmBy = shown.Execution.ConfirmBy.Add(time.Hour)
	testassert.NoErr(t, WithTransaction(root, LockScope{Tasks: []string{d.Input.TaskID}}, func(tx *Transaction) error { return putDispatch(tx, shown) }))
	testassert.Err(t, testassert.ErrOf(ReadDispatch(root, d.Input.TaskID, d.Input.ID)), "modified execution deadline accepted")
}

func TestPendingTakeoverRetainsRecoveredDeadline(t *testing.T) {
	root, old, s := expiredAcceptedFixture(t)
	recovered := mustReauthorize(t, root, old.Input.TaskID, old.Input.ID, old.Revision, stoppedDispatchFixture(s))
	next := mustReauthorize(t, root, old.Input.TaskID, old.Input.ID, recovered.Revision)
	testassert.False(t, next.Authorization.Epoch != recovered.Authorization.Epoch+1 || !next.AcceptBefore().Equal(recovered.AcceptBefore()) || !next.Input.ConfirmBy.Equal(old.Input.ConfirmBy), "pending takeover renewed or lost deadline: %+v", next)
	testassert.Err(t, testassert.ErrOf(dispatchMove(t, root, recovered, "working")), "retired recovery accepted")
	testassert.NoErr(t, testassert.ErrOf(dispatchMove(t, root, next, "working")))
}

func TestDispatchSnapshotRetainsAtomicReceipts(t *testing.T) {
	root := tempBoard(t)
	s := dispatchCard(t, root, "dispatch-snapshot")
	id := s.Entry.TaskID
	d := prepareTestDispatch(t, root, dispatchInput(s, "snapshot-round"))
	read := func() Board {
		t.Helper()
		b, err := ScanDispatchesContext(t.Context(), root, []string{id})
		testassert.NoErr(t, err)
		return b
	}
	before := read()
	for _, state := range []string{"working", "review"} {
		testassert.NoErr(t, testassert.ErrOf(dispatchMove(t, root, d, state)))
	}
	after := read()
	old, err := before.CurrentDispatch(id)
	testassert.False(t, err != nil || old.State != DispatchPrepared || old.Accepted != nil, "old snapshot changed: %+v %v", old, err)
	fact, err := after.CurrentDispatch(id)
	revision, revisionErr := after.Revision(id)
	testassert.False(t, err != nil || revisionErr != nil || fact.State != DispatchCompleted || fact.Completed.CardRevision != revision || fact.Accepted.CardRevision != revision-1 || after.Entries[id].State != "review", "mixed snapshot: %+v rev=%d errors=%v %v", fact, revision, err, revisionErr)
	fact.Completed.State = "forged"
	unchanged, err := after.CurrentDispatch(id)
	testassert.False(t, err != nil || unchanged.Completed.State != "review", "caller changed retained snapshot")
	next := prepareTestDispatch(t, root, dispatchInput(transactionSnapshot(t, root, id), "next-round"))
	latest, err := read().CurrentDispatch(id)
	testassert.False(t, err != nil || latest.ID != next.Input.ID || latest.Accepted != nil || latest.Epoch != old.Epoch+1, "new grant reused old business receipt")
	testassert.Eq(t, mustReadDispatch(t, root, id, d.Input.ID).State, DispatchCompleted, "historical dispatch lost")
}

func TestDispatchSnapshotReadFailuresAndCompatibility(t *testing.T) {
	root := tempBoard(t)
	s := dispatchCard(t, root, "dispatch-read")
	id := s.Entry.TaskID
	legacy, err := ScanDispatchesContext(t.Context(), root, nil)
	testassert.NoErr(t, err)
	fact, err := legacy.CurrentDispatch(id)
	testassert.False(t, err != nil || fact != nil, "legacy card fabricated dispatch")
	d := prepareTestDispatch(t, root, dispatchInput(s, "read-round"))
	testassert.NoErr(t, os.Remove(filepath.Join(s.Entry.Path, dispatchPath(d.Input.ID, "intent"))))
	plain, err := ScanContext(t.Context(), root)
	testassert.NoErr(t, err, "optional facts changed old scan")
	testassert.Err(t, testassert.ErrOf(plain.CurrentDispatch(id)), "uncaptured facts reported absent")
	broken, err := ScanDispatchesContext(t.Context(), root, nil)
	testassert.NoErr(t, err)
	testassert.Err(t, testassert.ErrOf(broken.CurrentDispatch(id)), "missing intent reported absent")
	locks, err := acquire(root, LockScope{Tasks: []string{id}})
	testassert.NoErr(t, err)
	defer locks.close()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Millisecond)
	defer cancel()
	started := time.Now()
	_, err = ScanDispatchesContext(ctx, root, []string{id})
	testassert.False(t, err == nil || SnapshotReadStatus(err) != "maintenance" || time.Since(started) > time.Second, "dispatch snapshot ignored lock deadline: %v", err)
}

// ruleExample returns the JSON of the first fenced block that follows the line
// containing lead in the rules text of kander dispatch. The lines keep the
// indent of the list item that holds them, which JSON decoding ignores.
func ruleExample(t *testing.T, lead string) []byte {
	t.Helper()
	lines := strings.Split(testkit.ReadFile(t, "../../rules/snippets/commands/dispatch.md"), "\n")
	for i, line := range lines {
		if !strings.Contains(line, lead) {
			continue
		}
		var block []string
		open := false
		for _, next := range lines[i+1:] {
			switch trimmed := strings.TrimSpace(next); {
			case !open && trimmed == "```json":
				open = true
			case open && trimmed == "```":
				return []byte(strings.Join(block, "\n"))
			case open:
				block = append(block, next)
			}
		}
		t.Fatalf("no closed json block after %q", lead)
	}
	t.Fatalf("lead %q not found in dispatch.md", lead)
	return nil
}

// The examples of the dispatch rules decode with the strict entrance that
// notify, resume and prepare use, so they cannot drift from the structs.
func TestDispatchRuleExamplesDecode(t *testing.T) {
	var evidence DispatchEvidence
	testassert.NoErr(t, DecodeReviewJSON(ruleExample(t, "- Fix evidence file."), &evidence), "evidence example")
	fix := evidence.Fix
	testassert.False(t, fix == nil || len(fix.Findings) != 1 || fix.Findings[0].PreviousRunID == "" || len(fix.Authors) != 1, "evidence example lost its shape: %+v", evidence)
	var intent DispatchInput
	testassert.NoErr(t, DecodeReviewJSON(ruleExample(t, "- Fix intent for `dispatch prepare`."), &intent), "intent example")
	testassert.False(t, intent.TaskID == "" || intent.Kind != "fix" || intent.Evidence.Fix == nil || intent.CreatedAt.IsZero() || intent.ConfirmBy.IsZero(), "intent example lost its shape: %+v", intent)
}

// The rules say that a task_id at the top of an authors entry is refused.
func TestDispatchRuleExampleRefusesATaskIDBesideTheFinding(t *testing.T) {
	text := string(ruleExample(t, "- Fix evidence file."))
	mutated := strings.Replace(text, `"record_id": "author-1",`, `"record_id": "author-1", "task_id": "20261118-example-task",`, 1)
	testassert.NotEq(t, mutated, text, "the example has no record_id line to extend")
	var evidence DispatchEvidence
	testassert.Err(t, DecodeReviewJSON([]byte(mutated), &evidence), "a task_id at the top of an authors entry was accepted")
}
