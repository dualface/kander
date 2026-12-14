package board

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/testassert"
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
		s = transactionSnapshot(t, root, s.Entry.TaskID)
		testassert.NoErr(t, testassert.ErrOf(MoveEntry(s.Entry, root, state)))
	}
	return transactionSnapshot(t, root, s.Entry.TaskID)
}
func dispatchInput(s Snapshot, id string) DispatchInput {
	return DispatchInput{ID: id, TaskID: s.Entry.TaskID, Kind: "sync", Message: "修复本轮问题", Base: strings.Repeat("a", 40)}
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
		o.DeliveryCommit = strings.Repeat("b", 40)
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
		wg.Add(1)
		go func() { defer wg.Done(); d, err := PrepareDispatch(root, in); results <- d; failures <- err }()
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
		} else if !reflect.DeepEqual(first, d) {
			t.Fatal("duplicate changed intent/deadline")
		}
	}
	testassert.False(t, first.State != DispatchPrepared || first.Accepted != nil || first.Completed != nil, first)
	current := transactionSnapshot(t, root, s.Entry.TaskID)
	testassert.Eq(t, current.Revision, s.Revision+1, "duplicate advanced revision: %d -> %d", s.Revision, current.Revision)
	other := dispatchCard(t, root, "other")
	for _, change := range []func(*DispatchInput){func(i *DispatchInput) { i.Message += "wrong" }, func(i *DispatchInput) { i.Base = strings.Repeat("b", 40) }, func(i *DispatchInput) { i.TaskID = other.Entry.TaskID }, func(i *DispatchInput) { i.Kind = "fix" }, func(i *DispatchInput) { i.ConfirmBy = time.Now().Add(time.Hour) }} {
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
	current, err := ReadDispatch(root, s.Entry.TaskID, d.Input.ID)
	testassert.NoErr(t, err)
	testassert.False(t, current.Accepted == nil || current.Accepted.CardRevision != accepted.Revision || accepted.Entry.State != "working", current)
	replay := false
	if _, err = MoveWithOptions(accepted.Entry, root, "working", MoveOptions{Authorization: d.Authorization, Replayed: &replay}); err != nil || !replay {
		t.Fatalf("replay %v %v", replay, err)
	}
	if got := transactionSnapshot(t, root, s.Entry.TaskID); got.Revision != accepted.Revision {
		t.Fatal("replay rewrote revision")
	}
	for _, auth := range []ExecutionAuthorization{{}, {DispatchID: d.Input.ID, Epoch: d.Authorization.Epoch + 1}, {DispatchID: "wrong", Epoch: d.Authorization.Epoch}} {
		if err = UpdateDocument(root, s.Entry.TaskID, UpdateOptions{Document: "notes.md", Text: "stale", ExpectedRevision: accepted.Revision, Authorization: auth}); err == nil {
			t.Fatal("unauthorized body accepted")
		}
	}
	testassert.NoErr(t, UpdateDocument(root, s.Entry.TaskID, UpdateOptions{Document: "notes.md", Text: "new content", ExpectedRevision: accepted.Revision, Authorization: d.Authorization}))
	testassert.Err(t, fixtureWrite(root, accepted.Entry, accepted.Text+"stale window"), "stale rollback overwrote body")
	testassert.NoErr(t, testassert.ErrOf(dispatchMove(t, root, d, "review")))
	completed := transactionSnapshot(t, root, s.Entry.TaskID)
	current, err = ReadDispatch(root, s.Entry.TaskID, d.Input.ID)
	testassert.NoErr(t, err)
	testassert.False(t, current.State != DispatchCompleted || current.Completed.CardRevision != completed.Revision, current)
	replay = false
	if _, err = MoveWithOptions(completed.Entry, root, "review", MoveOptions{Authorization: d.Authorization, DeliveryCommit: strings.Repeat("b", 40), Replayed: &replay}); err != nil || !replay {
		t.Fatalf("completion replay %v %v", replay, err)
	}
	testassert.Err(t, testassert.ErrOf(MoveWithOptions(completed.Entry, root, "review", MoveOptions{Authorization: d.Authorization, DeliveryCommit: strings.Repeat("c", 40)})), "changed completion evidence accepted")
	next := prepareTestDispatch(t, root, dispatchInput(completed, "round-two"))
	testassert.Eq(t, next.Authorization.Epoch, d.Authorization.Epoch+1, "epoch not advanced")
	testassert.Err(t, testassert.ErrOf(dispatchMove(t, root, d, "working")), "old epoch accepted after new intent")
	testassert.NoErr(t, testassert.ErrOf(dispatchMove(t, root, next, "working")))
	testassert.NoErr(t, testassert.ErrOf(dispatchMove(t, root, next, "review")))
	latest := transactionSnapshot(t, root, s.Entry.TaskID)
	testassert.Err(t, UpdateDocument(root, s.Entry.TaskID, UpdateOptions{Document: "notes.md", Text: "late", ExpectedRevision: latest.Revision, Authorization: d.Authorization}), "old executor bypassed with fresh revision")
	testassert.Err(t, fixtureWrite(root, completed.Entry, completed.Text), "old window operation revived")
	data, err := os.ReadFile(filepath.Join(latest.Entry.Path, "notes.md"))
	testassert.False(t, err != nil || string(data) != "new content", "new content lost: %s %v", data, err)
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
	successor, err := ReauthorizeDispatch(root, s.Entry.TaskID, d.Input.ID, 2, stoppedDispatchFixture(s))
	testassert.NoErr(t, err)
	testassert.True(t, successor.Input.ConfirmBy.Equal(d.Input.ConfirmBy), "takeover reset deadline")
	testassert.Err(t, testassert.ErrOf(dispatchMove(t, root, d, "done")), "old epoch completed")
	testassert.NoErr(t, testassert.ErrOf(dispatchMove(t, root, successor, "working")))
	testassert.Err(t, testassert.ErrOf(dispatchMove(t, root, successor, "review")), "wrap-up completed into review")
	testassert.NoErr(t, testassert.ErrOf(dispatchMove(t, root, successor, "done")))
	now, err := ReadDispatch(root, s.Entry.TaskID, d.Input.ID)
	testassert.NoErr(t, err)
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
		entry := transactionSnapshot(t, root, s.Entry.TaskID).Entry
		testassert.NoErr(t, testassert.ErrOf(MoveWithOptions(entry, root, "working", MoveOptions{Authorization: ExecutionAuthorization{DispatchID: d.Input.ID, Epoch: 1}, Replayed: &replayed})))
		return replayed
	}
	testassert.False(t, move(), "first move reported a replay")
	fresh := transactionSnapshot(t, root, s.Entry.TaskID)
	testassert.Err(t, UpdateDocument(root, s.Entry.TaskID, UpdateOptions{Document: dispatchPath(d.Input.ID, "state"), Text: "forged", ExpectedRevision: fresh.Revision, Authorization: d.Authorization}), "managed dispatch overwritten")
	testassert.True(t, move(), "second move did not report a replay")
}

func TestDispatchFencesReviewAuthorDisposition(t *testing.T) {
	root := tempBoard(t)
	id := gateCard(t, root, "dispatch-author")
	gatePlan(t, root, []string{id}, archiveRequirements())
	f := ReviewFinding{ID: "PM-01", Tier: "medium", Text: "原文", Evidence: "x:1"}
	findings := emptyFindings()
	findings.Findings = []ReviewFinding{f}
	run := gateRun(t, root, archiveInput([]string{id}, "pm", "PMQA"), findings)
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
	current, err := ReadDispatch(root, id, grant.Input.ID)
	testassert.NoErr(t, err)
	next, err := ReauthorizeDispatch(root, id, grant.Input.ID, current.Revision, stoppedDispatchFixture(s))
	testassert.NoErr(t, err)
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
	testassert.NoErr(t, testassert.ErrOf(MoveWithOptions(s.Entry, root, "archived", MoveOptions{Result: "cancelled", Reason: "用户取消任务", Decision: "本次明确决定"})))
	current, err := ReadDispatch(root, s.Entry.TaskID, d.Input.ID)
	testassert.NoErr(t, err)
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
		if err = fixtureWrite(root, entry, text+"\nwindow writer record\n"); err != nil {
			t.Fatal("scan lost execution cursor", err)
		}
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
			o.DeliveryCommit = strings.Repeat("b", 40)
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
	if err = writeOperation(root, path, *rec, false); err != nil {
		t.Fatal(err)
	}
	if stage == "prepared" {
		crashBoundary()
	}
	for _, dir := range rec.Directories {
		if err = fs.CreatePrivateDirectory(root, filepath.Join(root, dir)); err != nil {
			t.Fatal(err)
		}
	}
	if stage == "directories" {
		crashBoundary()
	}
	for i, f := range rec.Files {
		if err = fs.WriteTextAtomic(root, filepath.Join(root, f.Path), f.After, f.Before != nil); err != nil {
			t.Fatal(err)
		}
		if stage == "first-file" && i == 0 {
			crashBoundary()
		}
	}
	if stage == "files" {
		crashBoundary()
	}
	for _, e := range rec.Entries {
		if err = fs.Rename(root, filepath.Join(root, e.From), filepath.Join(root, e.To)); err != nil {
			t.Fatal(err)
		}
	}
	if stage == "rename" {
		crashBoundary()
	}
	for task, v := range rec.Revisions {
		if err = writeJSON(root, control(root, "versions", task+".json"), versionRecord{Revision: v, OperationID: rec.ID, ContractFrozen: true}, true); err != nil {
			t.Fatal(err)
		}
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
				cmd := exec.Command(os.Args[0], "-test.run=^TestDispatchCrashChild$")
				cmd.Env = append(os.Environ(), "KANDER_DISPATCH_CRASH_ROOT="+root, "KANDER_DISPATCH_CRASH_TASK="+s.Entry.TaskID, "KANDER_DISPATCH_CRASH_MODE="+mode, "KANDER_DISPATCH_CRASH_STAGE="+stage)
				stdout, err := cmd.StdoutPipe()
				testassert.NoErr(t, err)
				cmd.Stderr = os.Stderr
				testassert.NoErr(t, cmd.Start())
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
				testassert.NoErr(t, cmd.Process.Kill())
				testassert.Err(t, cmd.Wait(), "child not killed")
				if stage != "committed" {
					testassert.Err(t, testassert.ErrOf(ReadSnapshot(root, s.Entry.TaskID)), "partial receipt exposed")
				}
				if _, _, _, _, err = InitBoardWithOptions("", InitOptions{Maintenance: true}); err != nil {
					t.Fatal(err)
				}
				after := transactionSnapshot(t, root, s.Entry.TaskID)
				d, err := ReadDispatch(root, s.Entry.TaskID, "crash-intent")
				testassert.NoErr(t, err)
				testassert.Eq(t, after.Revision, before.Revision+1, "revision %d -> %d", before.Revision, after.Revision)
				expected := DispatchPrepared
				state := "review"
				if mode == "accept" {
					expected = DispatchAccepted
					state = "working"
				}
				if mode == "complete" || mode == "done" {
					expected = DispatchCompleted
				}
				if mode == "done" {
					state = "done"
				}
				testassert.False(t, d.State != expected || after.Entry.State != state, "state/receipt differ: %s %s", after.Entry.State, d.State)
				in.CreatedAt = time.Time{}
				in.ConfirmBy = time.Time{}
				retried, err := PrepareDispatch(root, in)
				testassert.NoErr(t, err)
				testassert.True(t, retried.Input.ConfirmBy.Equal(d.Input.ConfirmBy), "deadline reset")
				all, err := Scan(root)
				testassert.False(t, err != nil || len(all.Entries) != 1, "duplicate after recovery: %v", err)
				raw, err := os.ReadFile(filepath.Join(after.Entry.Path, dispatchPath(d.Input.ID, "intent")))
				testassert.NoErr(t, err)
				var original Dispatch
				testassert.False(t, json.Unmarshal(raw, &original) != nil || original.Input.ID != d.Input.ID, "original lost")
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
	d, err := ReadDispatch(root, s.Entry.TaskID, d.Input.ID)
	testassert.NoErr(t, err)
	d.Input.CreatedAt = time.Now().UTC().Add(-12 * time.Minute)
	d.Input.ConfirmBy = d.Input.CreatedAt.Add(120 * time.Second)
	d.Accepted.At = d.Input.CreatedAt.Add(time.Second)
	err = WithTransaction(root, LockScope{Tasks: []string{s.Entry.TaskID}}, func(tx *Transaction) error {
		for name, value := range map[string]any{"intent": d, "state": d, "accepted-1": d.Accepted} {
			if err := tx.Put(s.Entry.TaskID, dispatchPath(d.Input.ID, name), reviewJSON(value)); err != nil {
				return err
			}
		}
		return nil
	})
	testassert.NoErr(t, err)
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
	got, err := ReadDispatch(root, d.Input.TaskID, d.Input.ID)
	testassert.False(t, err != nil || !reflect.DeepEqual(got, d), "rejection changed dispatch: %+v %v", got, err)
}

func TestAcceptedRecoveryPersistsDeadlineAndFencesWrites(t *testing.T) {
	root, d, stale := expiredAcceptedFixture(t)
	next, err := ReauthorizeDispatch(root, d.Input.TaskID, d.Input.ID, d.Revision, stoppedDispatchFixture(stale))
	testassert.NoErr(t, err)
	testassert.False(t, next.Execution.ConfirmBy.Sub(next.Execution.IssuedAt) != 120*time.Second || !reflect.DeepEqual(next.Input, d.Input) || next.Authorization.Epoch != 2, "deadline or intent: %+v", next)
	if _, err = ReauthorizeDispatch(root, d.Input.TaskID, d.Input.ID, d.Revision, stoppedDispatchFixture(stale)); err == nil {
		t.Fatal("stale dispatch CAS rotated twice")
	}
	current := transactionSnapshot(t, root, d.Input.TaskID)
	for _, state := range []string{"working", "review", "done"} {
		if _, err = dispatchMove(t, root, d, state); err == nil {
			t.Fatal("old epoch moved", state)
		}
	}
	for _, document := range []string{"spec.md", "notes.md"} {
		if err = UpdateDocument(root, d.Input.TaskID, UpdateOptions{Document: document, Text: current.Text + "\nstale body\n", ExpectedRevision: current.Revision, Authorization: d.Authorization}); err == nil {
			t.Fatal("old epoch updated", document)
		}
	}
	// Even knowledge of the latest revision cannot rescue an old epoch.
	stale.Entry.Version.revision = current.Revision
	windowText, _ := setMetadata(stale.Text, FieldWindow, "herdr:t2:p2")
	testassert.Err(t, fixtureWrite(root, stale.Entry, windowText), "old runtime writer updated WINDOW")
	next, err = BeginDispatchAttempt(root, d.Input.TaskID, d.Input.ID, next.Revision, current.Revision)
	testassert.NoErr(t, err, "new epoch could not send after old deadline")
	testassert.NoErr(t, testassert.ErrOf(dispatchMove(t, root, next, "working")), "new epoch could not accept")
	testassert.NoErr(t, testassert.ErrOf(dispatchMove(t, root, next, "review")), "new epoch could not complete")
	current = transactionSnapshot(t, root, d.Input.TaskID)
	raw, err := os.ReadFile(filepath.Join(current.Entry.Path, dispatchPath(d.Input.ID, "execution-1")))
	var archived Dispatch
	testassert.False(t, err != nil || json.Unmarshal(raw, &archived) != nil || !reflect.DeepEqual(archived, d), "lost retired execution: %s %v", raw, err)
	shown, err := ReadDispatch(root, d.Input.TaskID, d.Input.ID)
	testassert.False(t, err != nil || shown.State != DispatchCompleted || shown.Completed.DeliveryCommit != strings.Repeat("b", 40) || !shown.AcceptBefore().Equal(next.AcceptBefore()) || !shown.Input.ConfirmBy.Equal(d.Input.ConfirmBy), "show lost deadlines/receipt: %+v %v", shown, err)
	// The deadline is checked against the execution original on every read.
	shown.Execution.ConfirmBy = shown.Execution.ConfirmBy.Add(time.Hour)
	testassert.NoErr(t, WithTransaction(root, LockScope{Tasks: []string{d.Input.TaskID}}, func(tx *Transaction) error { return putDispatch(tx, shown) }))
	testassert.Err(t, testassert.ErrOf(ReadDispatch(root, d.Input.TaskID, d.Input.ID)), "modified execution deadline accepted")
}

func TestPendingTakeoverRetainsRecoveredDeadline(t *testing.T) {
	root, old, s := expiredAcceptedFixture(t)
	recovered, err := ReauthorizeDispatch(root, old.Input.TaskID, old.Input.ID, old.Revision, stoppedDispatchFixture(s))
	testassert.NoErr(t, err)
	next, err := ReauthorizeDispatch(root, old.Input.TaskID, old.Input.ID, recovered.Revision)
	testassert.NoErr(t, err)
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
		b, err := ScanDispatchesContext(context.Background(), root, []string{id})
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
	if previous, err := ReadDispatch(root, id, d.Input.ID); err != nil || previous.State != DispatchCompleted {
		t.Fatal("historical dispatch lost")
	}
}

func TestDispatchSnapshotReadFailuresAndCompatibility(t *testing.T) {
	root := tempBoard(t)
	s := dispatchCard(t, root, "dispatch-read")
	id := s.Entry.TaskID
	legacy, err := ScanDispatchesContext(context.Background(), root, nil)
	testassert.NoErr(t, err)
	if fact, err := legacy.CurrentDispatch(id); err != nil || fact != nil {
		t.Fatal("legacy card fabricated dispatch")
	}
	d := prepareTestDispatch(t, root, dispatchInput(s, "read-round"))
	testassert.NoErr(t, os.Remove(filepath.Join(s.Entry.Path, dispatchPath(d.Input.ID, "intent"))))
	plain, err := ScanContext(context.Background(), root)
	testassert.NoErr(t, err, "optional facts changed old scan")
	testassert.Err(t, testassert.ErrOf(plain.CurrentDispatch(id)), "uncaptured facts reported absent")
	broken, err := ScanDispatchesContext(context.Background(), root, nil)
	testassert.NoErr(t, err)
	testassert.Err(t, testassert.ErrOf(broken.CurrentDispatch(id)), "missing intent reported absent")
	locks, err := acquire(root, LockScope{Tasks: []string{id}})
	testassert.NoErr(t, err)
	defer locks.close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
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
	data, err := os.ReadFile("../../rules/snippets/commands/dispatch.md")
	testassert.NoErr(t, err)
	lines := strings.Split(string(data), "\n")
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
