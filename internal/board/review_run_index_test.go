package board

import (
	"errors"
	"os"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func installReviewReadHook(t *testing.T, hook func(string, bool)) {
	t.Helper()
	reviewRunReadHook = hook
	t.Cleanup(func() { reviewRunReadHook = nil })
}

func TestReviewScanStopsAtFirstDamagedEntry(t *testing.T) {
	root := tempBoard(t)
	scanFixtureFill(t, root, 5, ReviewRun{})
	names := listedScanFixtureNames(t, root)
	scanFixtureWrite(t, root, names[1], "{")
	var reads []string
	installReviewReadHook(t, func(name string, scan bool) {
		if !scan {
			t.Fatalf("unexpected named read %s", name)
		}
		reads = append(reads, name)
	})
	if err := WithTransaction(root, reviewScope(nil, true), func(tx *Transaction) error {
		runs, err := batchRuns(tx, ReviewBatch{BatchID: "unrelated"})
		if runs != nil || err == nil || !strings.Contains(err.Error(), names[1]) {
			t.Fatalf("first scan: %v, %v", runs, err)
		}
		if !slices.Equal(reads, names[:2]) {
			t.Fatalf("read %v, want %v in directory order", reads, names[:2])
		}
		_, _, other := unplannedReviewRun(tx, ReviewPlan{}, nil, false, false)
		if scanError(other) != err.Error() || !slices.Equal(reads, names[:2]) {
			t.Fatalf("second scan read more or returned another error: %v, %v", reads, other)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestReviewScanReturnsOwnedRuns(t *testing.T) {
	root := tempBoard(t)
	prototype := ReviewRun{Hashes: map[string]string{"report.md": "digest"}, Abandonment: &ReviewAbandonment{Decision: "decision"}}
	scanFixtureFill(t, root, 1, prototype)
	reads := 0
	installReviewReadHook(t, func(string, bool) { reads++ })
	if err := WithTransaction(root, reviewScope(nil, false), func(tx *Transaction) error {
		b := ReviewBatch{BatchID: "unrelated"}
		first, err := batchRuns(tx, b)
		if err != nil || len(first) != 1 {
			t.Fatalf("first: %v, %v", first, err)
		}
		first[0].TaskIDs[0] = "changed"
		first[0].Hashes["report.md"] = "changed"
		first[0].Abandonment.Decision = "changed"
		if _, _, err = unplannedReviewRun(tx, ReviewPlan{}, nil, false, true); err != nil {
			t.Fatal(err)
		}
		second, err := batchRuns(tx, b)
		if err != nil || len(second) != 1 || second[0].TaskIDs[0] != "20260907-unrelated-task" ||
			second[0].Hashes["report.md"] != "digest" || second[0].Abandonment.Decision != "decision" {
			t.Fatalf("returned values aliased: %v, %v", second, err)
		}
		if reads != 1 {
			t.Fatalf("read %d times in one transaction", reads)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := WithTransaction(root, reviewScope(nil, true), func(tx *Transaction) error {
		_, err := batchRuns(tx, ReviewBatch{BatchID: "unrelated"})
		return err
	}); err != nil || reads != 2 {
		t.Fatalf("independent transaction did not read: %d, %v", reads, err)
	}
}

func TestReviewScanWithoutReviewLockDoesNotCache(t *testing.T) {
	root := tempBoard(t)
	scanFixtureFill(t, root, 1, ReviewRun{})
	tx := &Transaction{root: root, scope: LockScope{ReadOnly: true}}
	_, err := batchRuns(tx, ReviewBatch{})
	requireInvalidView(t, err)
	if tx.runs != nil {
		t.Fatal("unlocked transaction retained the run index")
	}
	if err = os.RemoveAll(control(root, "groups", reviewControlGroup, "runs")); err != nil {
		t.Fatal(err)
	}
	batch, listed, err := unplannedReviewRun(tx, ReviewPlan{}, nil, false, false)
	if batch != "" || listed || err != nil || tx.runs != nil {
		t.Fatalf("unlocked rescan: %q, %v, %v, cached=%v", batch, listed, err, tx.runs != nil)
	}
}

func requireInvalidView(t *testing.T, err error) {
	t.Helper()
	var failure *Error
	if !errors.As(err, &failure) || failure.Code != "board.transaction_invalid" {
		t.Fatalf("want board.transaction_invalid, got %v", err)
	}
}

func TestReviewGateViewPreservesCardScope(t *testing.T) {
	root := tempBoard(t)
	a := gateCard(t, root, "scan-view-a")
	b := gateCard(t, root, "scan-view-b")
	outside := "20260907-outside-task"
	scope := reviewScope([]string{a, b}, true)
	if err := WithTransaction(root, scope, func(tx *Transaction) error {
		if _, err := tx.Snapshot(b); err != nil {
			t.Fatal(err)
		}
		view, err := tx.view(reviewScope([]string{a}, true))
		if err != nil || view.runs != tx.runs {
			t.Fatalf("view failed to share the index: %v", err)
		}
		if _, err = view.Snapshot(a); err != nil {
			t.Fatal(err)
		}
		_, err = view.Snapshot(b)
		requireInvalidView(t, err)
		for _, invalid := range []LockScope{reviewScope([]string{outside}, true), reviewScope([]string{a}, false), reviewLedgerScope([]string{a}, true)} {
			_, err = tx.view(invalid)
			requireInvalidView(t, err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestReviewGateViewFailureDiscardsPartialResults(t *testing.T) {
	root := tempBoard(t)
	ids := scanFixtureExempt(t, root, 0, 3)
	scanFixtureWrite(t, root, "runs/stray", "stray")
	var visited []string
	views := 0
	got := reviewGateProblemsWithView(root, ids, true, func(id string) *Problem {
		visited = append(visited, id)
		return nil
	}, func(tx *Transaction, scope LockScope) (*Transaction, error) {
		views++
		if views == 2 {
			scope.ReadOnly = false
		}
		return tx.view(scope)
	})
	if got != nil || views != 2 || !slices.Equal(visited, ids) {
		t.Fatalf("partial result escaped fallback: %+v; views=%d; fallback visited %v", got, views, visited)
	}
}

type scanReadCounts struct {
	scans int
	named map[string]int
}

func reviewReadOrigin() string {
	var pcs [32]uintptr
	n := runtime.Callers(2, pcs[:])
	frames := runtime.CallersFrames(pcs[:n])
	for {
		frame, more := frames.Next()
		for _, name := range []string{"validateFindingLineage", "reviewAncestors", "ReadReviewRun"} {
			if strings.HasSuffix(frame.Function, "."+name) {
				return name
			}
		}
		if !more {
			return "other"
		}
	}
}

func countCheckRunReads(t *testing.T, check func() (int, string, []string, error)) scanReadCounts {
	t.Helper()
	counts := scanReadCounts{named: map[string]int{}}
	reviewRunReadHook = func(_ string, scan bool) {
		if scan {
			counts.scans++
		} else {
			counts.named[reviewReadOrigin()]++
		}
	}
	defer func() { reviewRunReadHook = nil }()
	code, out, problems, err := check()
	if code != 0 || len(problems) > 0 || err != nil {
		t.Fatalf("check failed: %d, %q, %q, %v", code, out, problems, err)
	}
	return counts
}

func TestReviewGateReadsIndependentOfCardCount(t *testing.T) {
	root := tempBoard(t)
	scanFixtureExempt(t, root, 0, 10)
	scanFixtureFill(t, root, 30, ReviewRun{})
	run := func() [2]scanReadCounts {
		return [2]scanReadCounts{
			countCheckRunReads(t, func() (int, string, []string, error) { return CheckBoardForImport(root) }),
			countCheckRunReads(t, func() (int, string, []string, error) { return CheckBoard(root, nil, true) }),
		}
	}
	a := run()
	scanFixtureExempt(t, root, 10, 40)
	b := run()
	for mode, before := range a {
		if before.scans != 90 || len(before.named) != 0 || !reflect.DeepEqual(before, b[mode]) {
			t.Errorf("mode %d: 10 cards %+v, 40 cards %+v; want 90 scan reads, no named reads", mode, before, b[mode])
		}
	}
}

func TestReviewGateNamedReadsIndependentOfUnrelatedCards(t *testing.T) {
	root := tempBoard(t)
	scanFixtureExempt(t, root, 0, 10)
	scanFixtureFill(t, root, 30, ReviewRun{})

	fix := gateCard(t, root, "scan-fix")
	scanFixturePlan(t, root, "fix", []string{fix})
	item := ReviewFinding{ID: "PMQA-1", Tier: "low", Text: "original finding", Evidence: "fixture:1"}
	firstInput := archiveInput([]string{fix}, "first", "PMQA")
	firstInput.BatchID = "fix"
	first := gateRun(t, root, firstInput, ReviewFindings{Findings: []ReviewFinding{}, NonBlocking: []ReviewFinding{item}})
	next := archiveInput([]string{fix}, "second", "PMQA")
	next.BatchID, next.PreviousRunID, next.ReviewedCommit, next.Commit = "fix", first.RunID, first.Commit, strings.Repeat("c", 40)
	advance := ReviewAdvance{PreviousTarget: first.Commit, Target: next.Commit, Reason: "fixture fix", Deliveries: map[string]string{next.Commit: fix}}
	if err := AdvanceReviewBatch(root, ReviewBatchAdvance{BatchID: "fix", ExpectedRevision: 1, Advance: advance}); err != nil {
		t.Fatal(err)
	}
	item.Lineage = &FindingRef{RunID: first.RunID, FindingID: item.ID}
	gateRun(t, root, next, ReviewFindings{Findings: []ReviewFinding{}, NonBlocking: []ReviewFinding{item}})

	receiver := gateCard(t, root, "scan-receiver")
	scanFixturePlan(t, root, "receiver", []string{receiver})
	input := archiveInput([]string{receiver}, "receiver", "PMQA")
	input.BatchID = "receiver"
	run := receiverRun(t, root, input, "Readable report waiting for interpretation.\n")
	if run.FindingsSchema != FindingsSchemaReceiver || run.ExecutionStatus != "ok" || !run.Published[receiver] || !slices.Contains(run.TaskIDs, receiver) {
		t.Fatalf("receiver fixture not published for %s: %+v", receiver, run)
	}

	check := func() (int, string, []string, error) { return CheckBoardForImport(root) }
	c1 := countCheckRunReads(t, check)
	scanFixtureExempt(t, root, 10, 40)
	c2 := countCheckRunReads(t, check)
	t.Logf("C1 %+v; C2 %+v", c1, c2)
	if c1.scans != 3*33 || !reflect.DeepEqual(c1, c2) {
		t.Fatalf("expected 99 scan reads and unchanged named counts: C1 %+v, C2 %+v", c1, c2)
	}
	for _, source := range []string{"validateFindingLineage", "reviewAncestors", "ReadReviewRun"} {
		if c1.named[source] == 0 {
			t.Errorf("no named read from %s", source)
		}
	}
	if c1.named["other"] != 0 {
		t.Fatalf("unexpected named read sources: %v", c1.named)
	}
}
