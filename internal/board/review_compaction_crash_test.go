package board

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/statemachine/compactionguards"
	"github.com/dualface/kander/v2/internal/statemachine/reviewcompaction"
	"github.com/dualface/kander/v2/internal/testassert"
)

type reviewCompactionStepRecord struct {
	before reviewcompaction.State
	event  reviewcompaction.Event
	after  reviewcompaction.State
	ok     bool
}

func recordReviewCompactionSteps(t *testing.T) *[]reviewCompactionStepRecord {
	t.Helper()
	var log []reviewCompactionStepRecord
	prev := reviewCompactionStepFunc
	reviewCompactionStepFunc = func(s reviewcompaction.State, e reviewcompaction.Event, p reviewcompaction.Params) (reviewcompaction.State, bool) {
		next, ok := prev(s, e, p)
		log = append(log, reviewCompactionStepRecord{before: s, event: e, after: next, ok: ok})
		return next, ok
	}
	t.Cleanup(func() { reviewCompactionStepFunc = prev })
	return &log
}

func projectCompactionDisk(t *testing.T, root, taskID, runID string) (receiptExists, copiesRemaining, controlRemaining bool) {
	t.Helper()
	receiptExists = pathExists(compactionReceiptPath(root, runID))
	card := transactionSnapshot(t, root, taskID).Entry.Path
	for _, name := range compactedNames {
		if pathExists(filepath.Join(card, "reviews", runID, name)) {
			copiesRemaining = true
			break
		}
	}
	runDir := reviewPath(root, "runs", runID)
	if pathExists(filepath.Join(runDir, "inputs")) || pathExists(filepath.Join(runDir, "staging")) {
		controlRemaining = true
	}
	for _, name := range compactedNames {
		if pathExists(filepath.Join(runDir, "originals", name)) {
			controlRemaining = true
			break
		}
	}
	return receiptExists, copiesRemaining, controlRemaining
}

func TestReviewCompactionKernelPreflightAndPendingTx(t *testing.T) {
	root, id, run := compactionBoard(t, "rc-preflight")
	before := boardFiles(t, root)

	// OlderThan <= 0 must be refused by CompactionPreflight with zero writes.
	for _, bad := range []time.Duration{0, -time.Hour} {
		_, err := CompactReviewRuns(context.Background(), root, CompactionOptions{OlderThan: bad, Now: time.Now().Add(8 * 24 * time.Hour)})
		testassert.ErrContains(t, err, "positive", "OlderThan=%v: want positive error", bad)
	}
	// Prepared operation record blocks compaction (both blocking and NoWait).
	testassert.NoErr(t, os.MkdirAll(control(root, "operations"), 0o700))
	op := OperationRecord{Schema: 1, ID: "op-prepared-rc", Phase: "prepared"}
	testassert.NoErr(t, writeJSON(root, control(root, "operations", op.ID+".json"), op, true))
	for _, noWait := range []bool{false, true} {
		_, err := CompactReviewRuns(context.Background(), root, CompactionOptions{
			OlderThan: 7 * 24 * time.Hour,
			Now:       time.Now().Add(8 * 24 * time.Hour),
			NoWait:    noWait,
		})
		requireBoardCode(t, err, "board.transaction_pending")
	}
	// Board files except the staged operation file must remain untouched.
	after := boardFiles(t, root)
	delete(after, ".kander/operations/"+op.ID+".json")
	testassert.False(t, len(after) != len(before) || pathExists(compactionReceiptPath(root, run.RunID)), "preflight refusal mutated board for %s / %s", id, run.RunID)
}

func TestReviewCompactionKernelRefinementAndThreeCutConvergence(t *testing.T) {
	for _, cut := range []string{"receipts", "copies", "control"} {
		t.Run(cut, func(t *testing.T) {
			root, id, run := compactionBoard(t, "rc-cut-"+cut)
			steps := recordReviewCompactionSteps(t)
			compactionInterrupt = func(step string) error {
				if step == cut {
					return errors.New("injected interrupt at " + step)
				}
				return nil
			}
			t.Cleanup(func() { compactionInterrupt = nil })

			_, err := compactAt(t, root, time.Now().Add(8*24*time.Hour), false)
			testassert.ErrContains(t, err, "injected interrupt", "expected interrupt at %s", cut)
			receipt, copiesRem, ctrlRem := projectCompactionDisk(t, root, id, run.RunID)
			switch cut {
			case "receipts":
				testassert.False(t, !receipt || !copiesRem || !ctrlRem, "cut receipts: receipt=%v copiesRem=%v ctrlRem=%v", receipt, copiesRem, ctrlRem)
			case "copies":
				testassert.False(t, !receipt || copiesRem || !ctrlRem, "cut copies: receipt=%v copiesRem=%v ctrlRem=%v", receipt, copiesRem, ctrlRem)
			case "control":
				testassert.False(t, !receipt || copiesRem || ctrlRem, "cut control: receipt=%v copiesRem=%v ctrlRem=%v", receipt, copiesRem, ctrlRem)
			}
			// Verify recorded pre-cut kernel state matches the on-disk cut projection.
			var lastWrite, lastCopies, lastControl *reviewCompactionStepRecord
			for i := range *steps {
				rec := &(*steps)[i]
				switch rec.event.(type) {
				case reviewcompaction.WriteReceipt:
					if rec.ok {
						lastWrite = rec
					}
				case reviewcompaction.RemoveCopies:
					if rec.ok {
						lastCopies = rec
					}
				case reviewcompaction.RemoveControl:
					if rec.ok {
						lastControl = rec
					}
				}
			}
			switch cut {
			case "receipts":
				testassert.False(t, lastWrite == nil || !lastWrite.after.ReceiptWritten || lastWrite.after.CopiesRemoved || lastWrite.after.ControlRemoved || lastCopies != nil || lastControl != nil, "cut receipts kernel state mismatch: write=%+v copies=%+v ctrl=%+v", lastWrite, lastCopies, lastControl)
			case "copies":
				testassert.False(t, lastCopies == nil || !lastCopies.after.ReceiptWritten || !lastCopies.after.CopiesRemoved || lastCopies.after.ControlRemoved || lastControl != nil, "cut copies kernel state mismatch: copies=%+v ctrl=%+v", lastCopies, lastControl)
			case "control":
				testassert.False(t, lastControl == nil || !reviewcompaction.IsCompactedDone(lastControl.after, reviewCompactionParams), "cut control kernel state mismatch: ctrl=%+v", lastControl)
			}

			// Restart projects persisted disk progress (matching Lean restartRound) and converges cleanly.
			compactionInterrupt = nil
			*steps = nil
			rep := compact(t, root, false)
			testassert.NoErr(t, rep.Err, "restart compaction failed: %v", rep.Err)
			receipt, copiesRem, ctrlRem = projectCompactionDisk(t, root, id, run.RunID)
			testassert.False(t, !receipt || copiesRem || ctrlRem, "post-restart did not converge: receipt=%v copiesRem=%v ctrlRem=%v", receipt, copiesRem, ctrlRem)
			var restartCheck *reviewCompactionStepRecord
			var restartCopiesOK, restartCopiesRefused, restartControlOK bool
			for i := range *steps {
				rec := &(*steps)[i]
				switch rec.event.(type) {
				case reviewcompaction.CheckLockAndTargets:
					restartCheck = rec
				case reviewcompaction.RemoveCopies:
					if rec.ok {
						restartCopiesOK = true
					} else {
						restartCopiesRefused = true
					}
				case reviewcompaction.RemoveControl:
					if rec.ok {
						restartControlOK = true
					}
				}
			}
			switch cut {
			case "receipts":
				testassert.False(t, restartCheck == nil || !restartCheck.before.ReceiptWritten || restartCheck.before.CopiesRemoved || restartCheck.before.ControlRemoved, "restart after receipts must project (ReceiptWritten=true, CopiesRemoved=false, ControlRemoved=false), got %+v", restartCheck)
				testassert.False(t, !restartCopiesOK || !restartControlOK, "restart after receipts must execute RemoveCopies and RemoveControl: copies=%v ctrl=%v", restartCopiesOK, restartControlOK)
			case "copies":
				testassert.False(t, restartCheck == nil || !restartCheck.before.ReceiptWritten || !restartCheck.before.CopiesRemoved || restartCheck.before.ControlRemoved, "restart after copies must project (ReceiptWritten=true, CopiesRemoved=true, ControlRemoved=false), got %+v", restartCheck)
				testassert.False(t, restartCopiesOK || !restartCopiesRefused || !restartControlOK, "restart after copies must skip RemoveCopies and execute RemoveControl: copiesOK=%v copiesRefused=%v ctrlOK=%v", restartCopiesOK, restartCopiesRefused, restartControlOK)
			case "control":
				testassert.False(t, restartCheck != nil || restartCopiesOK || restartControlOK, "restart after control must recognize IsCompactedDone with zero further actions: check=%+v copies=%v ctrl=%v", restartCheck, restartCopiesOK, restartControlOK)
			}
			requireNoReviewProblems(t, root, id)
		})
	}
}

func TestReviewCompactionKernelMultiHopSuccessorClosureAndLockChain(t *testing.T) {
	root := tempBoard(t)
	id1 := pruneCard(t, root, "hop-1", "")
	id2 := pruneCard(t, root, "hop-2", "")
	id3 := pruneCard(t, root, "hop-3", "")
	r1 := settledCompactionRun(t, root, "hop-run-1", id1)
	r2 := settledCompactionRun(t, root, "hop-run-2", id2)
	r3 := settledCompactionRun(t, root, "hop-run-3", id3)
	editRun(t, root, r2.RunID, func(r *ReviewRun) { r.PreviousRunID = r1.RunID })
	editRun(t, root, r3.RunID, func(r *ReviewRun) { r.PreviousRunID = r2.RunID })
	// Keep id3 working while id1 and id2 are done: r3 is unsettled, so both r2
	// and r1 must be kept transitively via CompactionSuccessor.
	relocateCards(t, root, "done", id1, id2)

	rep := compact(t, root, false)
	testassert.Eq(t, len(rep.Runs), 0, "expected 0 compacted runs while 2-hop successor is unsettled, got %+v", rep.Runs)
	for _, runID := range []string{r1.RunID, r2.RunID} {
		idx := slices.IndexFunc(rep.Skipped, func(s SkippedRun) bool { return s.RunID == runID })
		testassert.False(t, idx < 0 || !slices.Contains(rep.Skipped[idx].Conditions, CompactionSuccessor), "expected %s skipped for CompactionSuccessor, got %+v", runID, rep.Skipped)
	}

	// Settle id3, but hold r3's execution lock: r1 and r2 must be kept with CompactionRunLock.
	relocateCards(t, root, "done", id3)
	release, err := tryLockReviewRun(root, r3.RunID)
	testassert.NoErr(t, err)
	defer func() { _ = release() }()

	rep = compact(t, root, false)
	testassert.Eq(t, len(rep.Runs), 0, "expected 0 compacted runs while 2-hop successor lock held, got %+v", rep.Runs)
	for _, runID := range []string{r1.RunID, r2.RunID, r3.RunID} {
		idx := slices.IndexFunc(rep.Skipped, func(s SkippedRun) bool { return s.RunID == runID })
		testassert.False(t, idx < 0 || !slices.Contains(rep.Skipped[idx].Conditions, CompactionRunLock), "expected %s skipped for CompactionRunLock, got %+v", runID, rep.Skipped)
	}
}

func TestReviewCompactionKernelProtectiveSubsetExhaustive(t *testing.T) {
	all := []CompactionCondition{
		CompactionRunFinal, CompactionPublished, CompactionBatchClosed,
		CompactionMembersFinal, CompactionGroupSettled, CompactionRetention,
		CompactionRunLock, CompactionSuccessor, CompactionRemoval,
	}
	protective := map[CompactionCondition]bool{
		CompactionRunFinal:    true,
		CompactionPublished:   true,
		CompactionBatchClosed: true,
		CompactionRunLock:     true,
		CompactionRemoval:     true,
	}
	// Check all 2^9 = 512 subsets against the exact protective-subset specification.
	for mask := 0; mask < (1 << len(all)); mask++ {
		var subset []CompactionCondition
		want := mask != 0
		for i, c := range all {
			if mask&(1<<i) != 0 {
				subset = append(subset, c)
				if !protective[c] {
					want = false
				}
			}
		}
		testassert.Eq(t, CompactionSkippedProtectiveOnly(subset), want, "subset %v", subset)
	}
	// Unknown condition must fail closed.
	testassert.False(t, CompactionSkippedProtectiveOnly([]CompactionCondition{CompactionRunFinal, CompactionCondition(99)}), "unknown CompactionCondition must fail closed")
}

func TestReviewCompactionKernelReadFallbackAndValidation(t *testing.T) {
	root, id, run := compactionBoard(t, "rc-fallback")
	compact(t, root, false)
	primary := compactionReceiptPath(root, run.RunID)
	backup := compactionBackupPath(root, run.RunID)
	data, err := os.ReadFile(primary)
	testassert.NoErr(t, err)
	testassert.NoErr(t, ensurePruneDir(root, "compaction-backups"))
	testassert.NoErr(t, os.WriteFile(backup, data, 0o600))
	testassert.NoErr(t, // Primary absent -> falls back to backup.
		os.Remove(primary))
	if _, exists, err := runCompaction(root, run.RunID, run.TaskIDs); err != nil || !exists {
		t.Fatalf("missing primary should fall back to backup: exists=%v err=%v", exists, err)
	}
	// Primary read error (directory at primary path is cross-platform!) MUST NOT fall back to backup.
	testassert.NoErr(t, os.Mkdir(primary, 0o700))
	testassert.Err(t, testassert.ErrOf3(readCompactionReceipt(root, run.RunID)), "primary read error must fail closed without falling back to backup")
	testassert.NoErr(t, os.Remove(primary))
	testassert.NoErr(t, // Restore primary and verify member-set binding rejects mismatched TaskIDs.
		os.WriteFile(primary, data, 0o600))
	testassert.Err(t, testassert.ErrOf3(runCompaction(root, run.RunID, []string{id, "20261210-other-task"})), "receipt with mismatched member set must be rejected")
}

func TestReviewCompactionKernelGuardNegativeControls(t *testing.T) {
	t.Run("mutating CompactionPreflight allows zero OlderThan", func(t *testing.T) {
		root, _, _ := compactionBoard(t, "rc-neg-preflight")
		prev := compactionGuardsStepFunc
		compactionGuardsStepFunc = func(s compactionguards.State, e compactionguards.Event, p compactionguards.Params) (compactionguards.State, bool) {
			if _, ok := e.(compactionguards.CompactionPreflight); ok {
				return s, true
			}
			return prev(s, e, p)
		}
		defer func() { compactionGuardsStepFunc = prev }()

		_, err := CompactReviewRuns(context.Background(), root, CompactionOptions{OlderThan: 0, DryRun: true})
		testassert.NoErr(t, err, "negative control failed: mutating CompactionPreflight did not bypass OlderThan<=0 check")
	})

	t.Run("mutating CompactionPreflight TxPending guard bypasses pending transaction block", func(t *testing.T) {
		root, _, run := compactionBoard(t, "rc-neg-txpend")
		testassert.NoErr(t, os.MkdirAll(control(root, "operations"), 0o700))
		op := OperationRecord{Schema: 1, ID: "op-prepared-neg", Phase: "prepared"}
		testassert.NoErr(t, writeJSON(root, control(root, "operations", op.ID+".json"), op, true))
		// Baseline refuses with board.transaction_pending and writes no compaction receipt.
		_, errBase := CompactReviewRuns(context.Background(), root, CompactionOptions{
			OlderThan: 7 * 24 * time.Hour,
			Now:       time.Now().Add(8 * 24 * time.Hour),
		})
		requireBoardCode(t, errBase, "board.transaction_pending")
		testassert.False(t, pathExists(compactionReceiptPath(root, run.RunID)), "baseline must not write receipt while txPending")

		// Mutate CompactionPreflight to accept TxPending=true: compaction proceeds and writes receipt!
		prev := compactionGuardsStepFunc
		compactionGuardsStepFunc = func(s compactionguards.State, e compactionguards.Event, p compactionguards.Params) (compactionguards.State, bool) {
			if ev, ok := e.(compactionguards.CompactionPreflight); ok {
				ev.TxPending = false
				return prev(s, ev, p)
			}
			return prev(s, e, p)
		}
		defer func() { compactionGuardsStepFunc = prev }()

		repMut, errMut := CompactReviewRuns(context.Background(), root, CompactionOptions{
			OlderThan: 7 * 24 * time.Hour,
			Now:       time.Now().Add(8 * 24 * time.Hour),
		})
		testassert.False(t, errMut != nil || len(repMut.Runs) != 1 || !pathExists(compactionReceiptPath(root, run.RunID)), "negative control failed: mutating CompactionPreflight TxPending did not bypass pending tx guard: rep=%+v err=%v", repMut, errMut)
	})

	t.Run("refusing MarkSuccessorUnsettled bypasses 2-hop predecessor protection", func(t *testing.T) {
		root := tempBoard(t)
		id1 := pruneCard(t, root, "neg-hop-1", "")
		id2 := pruneCard(t, root, "neg-hop-2", "")
		id3 := pruneCard(t, root, "neg-hop-3", "")
		r1 := settledCompactionRun(t, root, "neg-hop-r1", id1)
		r2 := settledCompactionRun(t, root, "neg-hop-r2", id2)
		r3 := settledCompactionRun(t, root, "neg-hop-r3", id3)
		editRun(t, root, r2.RunID, func(r *ReviewRun) { r.PreviousRunID = r1.RunID })
		editRun(t, root, r3.RunID, func(r *ReviewRun) { r.PreviousRunID = r2.RunID })
		relocateCards(t, root, "done", id1, id2)

		// Baseline keeps both r1 and r2 because r3 is still working.
		repBase := compact(t, root, false)
		testassert.False(t, len(repBase.Runs) != 0 || pathExists(compactionReceiptPath(root, r1.RunID)) || pathExists(compactionReceiptPath(root, r2.RunID)), "baseline must keep 2-hop predecessors: %+v", repBase)

		// Disable MarkSuccessorUnsettled: production must now compact BOTH r1 and r2 on disk,
		// proving no shadow Go map duplicates kernel predecessor propagation!
		prev := reviewCompactionStepFunc
		reviewCompactionStepFunc = func(s reviewcompaction.State, e reviewcompaction.Event, p reviewcompaction.Params) (reviewcompaction.State, bool) {
			if _, ok := e.(reviewcompaction.MarkSuccessorUnsettled); ok {
				return s, false
			}
			return prev(s, e, p)
		}
		defer func() { reviewCompactionStepFunc = prev }()

		repMut := compact(t, root, false)
		testassert.False(t, len(repMut.Runs) != 2 || !pathExists(compactionReceiptPath(root, r1.RunID)) || !pathExists(compactionReceiptPath(root, r2.RunID)), "negative control failed: disabling MarkSuccessorUnsettled did not compact 2-hop predecessors: %+v", repMut)
	})

	t.Run("mutating ReadReceiptFallback causes primary read error to fall back to backup", func(t *testing.T) {
		root, _, run := compactionBoard(t, "rc-neg-fallback")
		compact(t, root, false)
		primary := compactionReceiptPath(root, run.RunID)
		backup := compactionBackupPath(root, run.RunID)
		data, err := os.ReadFile(primary)
		testassert.NoErr(t, err)
		testassert.NoErr(t, ensurePruneDir(root, "compaction-backups"))
		testassert.NoErr(t, os.WriteFile(backup, data, 0o600))
		testassert.NoErr(t, os.Remove(primary))
		testassert.NoErr(t, os.Mkdir(primary, 0o700))
		// Baseline fails closed on primary read error.
		testassert.Err(t, testassert.ErrOf3(readCompactionReceipt(root, run.RunID)), "baseline must fail closed on primary read error")
		// Mutate ReadReceiptFallback to ignore PrimaryErr -> production falls back to backup!
		prev := compactionGuardsStepFunc
		compactionGuardsStepFunc = func(s compactionguards.State, e compactionguards.Event, p compactionguards.Params) (compactionguards.State, bool) {
			if ev, ok := e.(compactionguards.ReadReceiptFallback); ok {
				ev.PrimaryErr = false
				return prev(s, ev, p)
			}
			return prev(s, e, p)
		}
		defer func() { compactionGuardsStepFunc = prev }()

		if _, exists, err := readCompactionReceipt(root, run.RunID); err != nil || !exists {
			t.Fatalf("negative control failed: mutating ReadReceiptFallback did not fall back to backup: exists=%v err=%v", exists, err)
		}
	})

	t.Run("mutating WriteReceipt guard allows writing receipt when execution lock is held", func(t *testing.T) {
		root, _, run := compactionBoard(t, "rc-neg-lock")
		release, err := tryLockReviewRun(root, run.RunID)
		testassert.NoErr(t, err)
		defer func() { _ = release() }()

		// Baseline skips run due to held execution lock and writes no receipt.
		repBase := compact(t, root, false)
		testassert.False(t, len(repBase.Runs) != 0 || pathExists(compactionReceiptPath(root, run.RunID)), "baseline must skip locked run: %+v", repBase)

		// Mutate CheckLockAndTargets to ignore LockFree=false -> production compacts the locked run!
		prev := reviewCompactionStepFunc
		reviewCompactionStepFunc = func(s reviewcompaction.State, e reviewcompaction.Event, p reviewcompaction.Params) (reviewcompaction.State, bool) {
			if ev, ok := e.(reviewcompaction.CheckLockAndTargets); ok {
				ev.LockFree = true
				return prev(s, ev, p)
			}
			return prev(s, e, p)
		}
		defer func() { reviewCompactionStepFunc = prev }()

		repMut := compact(t, root, false)
		testassert.False(t, len(repMut.Runs) != 1 || !pathExists(compactionReceiptPath(root, run.RunID)), "negative control failed: mutating CheckLockAndTargets did not bypass lock guard: %+v", repMut)
	})
}

func driftOriginals() map[string][]byte {
	originals := archiveOriginals()
	originals["task-context.md"] = []byte("原任务\r\n\n## REVIEWS\n\n- appended index\n")
	return originals
}

func frozenSnapshotPath(t *testing.T, root, id, runID string) string {
	t.Helper()
	return filepath.Join(transactionSnapshot(t, root, id).Entry.Path, "reviews", runID, "task-context.md")
}

// A later run of the batch that passes a drifted task context names the frozen snapshot, which hashes to
// the batch value, and passing that snapshot clears the binding check.
func TestReviewTaskContextDriftNamesFrozenSnapshot(t *testing.T) {
	root := tempBoard(t)
	id := archiveCard(t, root, "drift-snapshot")
	first := finalizedRun(t, root, archiveInput([]string{id}, "drift-first", "PMQA"))
	publishRun(t, root, first.RunID)

	_, _, err := PrepareReviewRun(root, archiveInput([]string{id}, "drift-next", "PMQA"), nil, nil, driftOriginals(), "test")
	want := frozenSnapshotPath(t, root, id, first.RunID)
	testassert.False(t, err == nil || !strings.Contains(err.Error(), want) || !strings.Contains(err.Error(), "batch") || strings.Contains(err.Error(), "batch binding conflict"), "drift error = %v, want the snapshot %s", err, want)
	if _, exists, err := LookupReviewRun(root, "drift-next"); err != nil || exists {
		t.Fatalf("drifted run persisted: %v %v", exists, err)
	}
	snapshot, err := os.ReadFile(want)
	testassert.NoErr(t, err)
	batch, err := ReadReviewBatch(root, "batch")
	testassert.NoErr(t, err)
	if ReviewDigest(snapshot) != batch.TaskContextHash {
		t.Fatalf("snapshot hash %s, batch %s", ReviewDigest(snapshot), batch.TaskContextHash)
	}

	originals := archiveOriginals()
	originals["task-context.md"] = snapshot
	if _, fresh, err := PrepareReviewRun(root, archiveInput([]string{id}, "drift-next", "PMQA"), nil, nil, originals, "test"); err != nil || !fresh {
		t.Fatalf("frozen snapshot rejected: %v %v", fresh, err)
	}
}

// The named previous run wins when it qualifies; otherwise the earliest finalized run is used.
func TestReviewTaskContextDriftPrefersPreviousRun(t *testing.T) {
	root := tempBoard(t)
	id := archiveCard(t, root, "drift-previous")
	early := finalizedRun(t, root, archiveInput([]string{id}, "drift-early", "PMQA"))
	publishRun(t, root, early.RunID)
	late := finalizedRun(t, root, archiveInput([]string{id}, "drift-late", "PMQA"))
	publishRun(t, root, late.RunID)

	_, _, err := PrepareReviewRun(root, archiveInput([]string{id}, "drift-plain", "PMQA"), nil, nil, driftOriginals(), "test")
	if want := frozenSnapshotPath(t, root, id, early.RunID); err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("without a previous run: %v, want %s", err, want)
	}

	input := archiveInput([]string{id}, "drift-incremental", "PMQA")
	input.PreviousRunID = late.RunID
	input.ReviewedCommit = late.Commit
	_, _, err = PrepareReviewRun(root, input, nil, nil, driftOriginals(), "test")
	if want := frozenSnapshotPath(t, root, id, late.RunID); err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("with a previous run: %v, want %s", err, want)
	}
}

// Before any run finalized the frozen bytes sit in the control directory. A new batch is no way out.
func TestReviewTaskContextDriftWithoutPublishedRun(t *testing.T) {
	root := tempBoard(t)
	id := archiveCard(t, root, "drift-none")
	testassert.NoErr(t, testassert.ErrOf3(PrepareReviewRun(root, archiveInput([]string{id}, "drift-prepared", "PMQA"), archiveRequirements(), nil, archiveOriginals(), "test")))
	_, _, err := PrepareReviewRun(root, archiveInput([]string{id}, "drift-after", "PMQA"), nil, nil, driftOriginals(), "test")
	want := control(root, "groups", reviewControlGroup, "runs", "drift-prepared", "inputs", "task-context.md")
	testassert.False(t, err == nil || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), "batch binding conflict"), "no-snapshot error = %v, want %s", err, want)
	if _, exists, err := LookupReviewRun(root, "drift-after"); err != nil || exists {
		t.Fatalf("drifted run persisted: %v %v", exists, err)
	}
}

// Any other binding mismatch still reports the generic conflict, even when the task context also drifted.
func TestReviewOtherBindingConflictsUnchanged(t *testing.T) {
	root := tempBoard(t)
	id := archiveCard(t, root, "drift-other")
	other := archiveCard(t, root, "drift-member")
	first := finalizedRun(t, root, archiveInput([]string{id}, "other-first", "PMQA"))
	publishRun(t, root, first.RunID)
	changed := map[string]string{"PMQA": "required", "Security": "required"}
	for name, mutate := range map[string]func(*ReviewInput, *map[string]string){
		"base":         func(in *ReviewInput, _ *map[string]string) { in.Base = strings.Repeat("c", 40) },
		"members":      func(in *ReviewInput, _ *map[string]string) { in.TaskIDs = []string{id, other} },
		"requirements": func(_ *ReviewInput, req *map[string]string) { *req = changed },
	} {
		for _, originals := range []map[string][]byte{archiveOriginals(), driftOriginals()} {
			input := archiveInput([]string{id}, "other-"+name, "PMQA")
			var requirements map[string]string
			mutate(&input, &requirements)
			_, _, err := PrepareReviewRun(root, input, requirements, nil, originals, "test")
			testassert.ErrContains(t, err, "batch binding conflict", "%s mismatch", name)
		}
	}
}

// A member whose language no longer matches the frozen report language is rejected by the card check
// before the binding check, so a drifted task context never turns it into the snapshot error.
func TestReviewLanguageMismatchPrecedesTaskContextDrift(t *testing.T) {
	root := tempBoard(t)
	id := archiveCard(t, root, "drift-language")
	first := finalizedRun(t, root, archiveInput([]string{id}, "language-first", "PMQA"))
	publishRun(t, root, first.RunID)
	s := transactionSnapshot(t, root, id)
	err := WithTransaction(root, LockScope{Tasks: []string{id}}, func(tx *Transaction) error {
		return tx.Put(id, "spec.md", strings.Replace(s.Text, "- LANGUAGE: zh-CN", "- LANGUAGE: ja", 1))
	})
	testassert.NoErr(t, err)
	_, _, err = PrepareReviewRun(root, archiveInput([]string{id}, "language-next", "PMQA"), nil, nil, driftOriginals(), "test")
	testassert.ErrContains(t, err, id+": report_language", "language mismatch")
}

// An accepted sync round authorizes the current owner to append a correction record for a fix
// commit that a rebase rewrote. The round carries only the correction: nothing else about the
// authorization changes, so the old record stays and the retired epoch stays refused.
func TestAcceptedSyncRoundAuthorizesACorrectionRecord(t *testing.T) {
	root := tempBoard(t)
	id := gateCard(t, root, "correction-record")
	gatePlan(t, root, []string{id}, archiveRequirements())
	f := ReviewFinding{ID: "PM-01", Tier: "medium", Text: "Needs a fix", Evidence: "x:1"}
	findings := emptyFindings()
	findings.Findings = []ReviewFinding{f}
	run := gateRun(t, root, archiveInput([]string{id}, "pm", "PMQA"), findings)
	assignGate(t, root, run, map[string][]string{f.ID: {id}})
	s := transactionSnapshot(t, root, id)
	text, _ := setMetadata(s.Text, FieldSession, "codex correction-session")
	testassert.NoErr(t, fixtureWrite(root, s.Entry, text))
	record := func(recordID, previous, fix string, a *ExecutionAuthorization) ReviewDisposition {
		return ReviewDisposition{RecordID: recordID, PreviousRecordID: previous, RunID: run.RunID, BatchID: run.BatchID, FindingID: f.ID, TaskID: id, Author: "codex", ReportHash: run.Hashes["report.md"], Original: f.Text, Status: "fixed", Basis: "fixture fix", FixCommit: fix, Verification: "fixture verification", Authorization: a}
	}
	s = transactionSnapshot(t, root, id)
	before, after := strings.Repeat("c", 40), strings.Repeat("d", 40)
	testassert.NoErr(t, SubmitReviewDisposition(root, record("fix", "", before, nil), s.Revision))

	grant := prepareTestDispatch(t, root, dispatchInput(transactionSnapshot(t, root, id), "correction-round"))
	testassert.NoErr(t, testassert.ErrOf(dispatchMove(t, root, grant, "working")))
	s = transactionSnapshot(t, root, id)
	testassert.Err(t, SubmitReviewDisposition(root, record("fix-rebased", "fix", after, nil), s.Revision), "a bound card took a correction record without the round authorization")
	testassert.NoErr(t, SubmitReviewDisposition(root, record("fix-rebased", "fix", after, &grant.Authorization), s.Revision), "the accepted sync round refused its correction record")

	v, err := ReadReviewBatchView(root, run.BatchID)
	testassert.NoErr(t, err)
	latest := latestViewRecords(v.Runs[0])
	if len(latest) != 1 || latest[0].RecordID != "fix-rebased" || latest[0].FixCommit != after || len(v.Runs[0].Records) != 2 {
		t.Fatalf("the correction did not become the latest record next to the original: %+v", v.Runs[0].Records)
	}
}

func reviewCrashBoundary() {
	fmt.Println("review-boundary")
	for {
		time.Sleep(time.Hour)
	}
}
func TestReviewCrashChild(t *testing.T) {
	root := os.Getenv("KANDER_REVIEW_CRASH_ROOT")
	if root == "" {
		return
	}
	stage := os.Getenv("KANDER_REVIEW_CRASH_STAGE")
	ids := strings.Split(os.Getenv("KANDER_REVIEW_CRASH_TASKS"), ",")
	unlock, err := LockReviewRun(root, "crash")
	testassert.NoErr(t, err)
	defer unlock()
	run, _, err := PrepareReviewRun(root, archiveInput(ids, "crash", "PMQA"), archiveRequirements(), nil, archiveOriginals(), "test")
	testassert.NoErr(t, err)
	if stage == "intent" {
		reviewCrashBoundary()
	}
	testassert.NoErr(t, StoreReviewArtifact(root, run.RunID, "prompt.txt", []byte("original prompt")))
	if stage == "prompt" {
		reviewCrashBoundary()
	}
	run.Phase = "launching"
	run.LaunchStatus = "unknown"
	testassert.NoErr(t, UpdateReviewRun(root, run))
	if stage == "launching" {
		reviewCrashBoundary()
	}
	run.Phase = "running"
	run.LaunchStatus = "started"
	testassert.NoErr(t, UpdateReviewRun(root, run))
	staging, err := ReviewStaging(root, run.RunID)
	testassert.NoErr(t, err)
	testassert.NoErr(t, fs.WriteTextAtomic(staging, filepath.Join(staging, "output.raw"), "partial raw output", true))
	if stage == "output" {
		reviewCrashBoundary()
	}
	run.ExecutionStatus = "ok"
	run, err = FinalizeReviewRun(root, run, []byte("final report"))
	testassert.NoErr(t, err)
	if stage == "finalized" {
		reviewCrashBoundary()
	}
	_, failures, err := publishReviewRun(root, run.RunID, func(id string) {
		if stage == "first-card" && id == ids[0] {
			reviewCrashBoundary()
		}
	})
	testassert.False(t, err != nil || len(failures) > 0, "%v %v", err, failures)
	reviewCrashBoundary()
}

func TestReviewKillRestartBoundaries(t *testing.T) {
	for _, stage := range []string{"intent", "prompt", "launching", "output", "finalized", "first-card", "published"} {
		t.Run(stage, func(t *testing.T) {
			root := tempBoard(t)
			ids := []string{archiveCard(t, root, "crash-a"), archiveCard(t, root, "crash-b")}
			cmd := exec.Command(os.Args[0], "-test.run=^TestReviewCrashChild$")
			cmd.Env = append(os.Environ(), "KANDER_REVIEW_CRASH_ROOT="+root, "KANDER_REVIEW_CRASH_STAGE="+stage, "KANDER_REVIEW_CRASH_TASKS="+strings.Join(ids, ","))
			out, err := cmd.StdoutPipe()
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
				scanner := bufio.NewScanner(out)
				ready <- scanner.Scan() && scanner.Text() == "review-boundary"
			}()
			select {
			case ok := <-ready:
				testassert.True(t, ok, "child exited early")
			case <-time.After(15 * time.Second):
				t.Fatal("checkpoint timeout")
			}
			testassert.NoErr(t, cmd.Process.Kill())
			testassert.NotNil(t, cmd.Wait(), "child not killed")
			// Recovery can reacquire the OS-owned run lease after the abrupt exit.
			unlock, err := LockReviewRun(root, "crash")
			testassert.NoErr(t, err)
			defer unlock()
			run, err := ReadReviewRun(root, "crash")
			testassert.NoErr(t, err)
			finalized := run.Phase == "finalized"
			if !finalized {
				run.ExecutionStatus = "interrupted"
				run.ExitCode = 2
				run.FailureReason = "gate interrupted; completion unconfirmed"
				run, err = FinalizeReviewRun(root, run, nil)
				testassert.NoErr(t, err)
			}
			publishRun(t, root, run.RunID)
			publishRun(t, root, run.RunID)
			if err = ReviewPublicationComplete(root, run.RunID); err != nil {
				t.Fatal(err)
			}
			for _, id := range ids {
				s := transactionSnapshot(t, root, id)
				indexes, err := ParseReviewIndexes(s.Text)
				testassert.False(t, err != nil || len(indexes) != 1, "%v %v", indexes, err)
				_, err = os.Stat(filepath.Join(s.Entry.Path, "reviews", "crash", "report.md"))
				testassert.False(t, !finalized && !os.IsNotExist(err), "interrupted run acquired a final report")
			}
			problems, err := CheckReviewEvidence(root, ids)
			testassert.False(t, err != nil || len(problems) > 0, "%v %v", problems, err)
		})
	}
}

func TestSameReviewCWDWindowsSpellings(t *testing.T) {
	same := [][2]string{
		{`C:\x\wt`, `C:/x/wt`},
		{`C:\x\wt`, `c:/x/wt/`},
		{`C:\x\wt\`, `c:\X\WT`},
		{`C:\x\.\wt`, `C:/x/sub/../wt`},
		{`C:\x\\wt`, `C:/x/wt`},
		{`\\server\share\wt`, `//server/share/wt/`},
		{`C:\`, `c:/`},
	}
	for _, c := range same {
		if !sameReviewCWD(c[0], c[1], true) {
			t.Errorf("%q and %q must name the same directory", c[0], c[1])
		}
	}
	different := [][2]string{
		{`C:\x\wt`, `C:\x\wt2`},
		{`C:\x\wt`, `D:\x\wt`},
		{`C:\x\wt`, `C:\x`},
		{`\\server\share\wt`, `\server\share\wt`},
		{`C:\x\wt`, ``},
	}
	for _, c := range different {
		if sameReviewCWD(c[0], c[1], true) {
			t.Errorf("%q and %q must stay different", c[0], c[1])
		}
	}
	testassert.CheckTrue(t, sameReviewCWD("", "", true), "two empty CWDs are equal")
}

func TestSameReviewCWDPOSIXStaysCaseSensitive(t *testing.T) {
	testassert.False(t, !sameReviewCWD("/repo/wt", "/repo/wt/", false) || !sameReviewCWD("/repo/./wt", "/repo//wt", false), "cleaned POSIX spellings must match")
	for _, c := range [][2]string{{"/repo/wt", "/Repo/wt"}, {"/repo/wt", "/repo/wt2"}, {`/repo/wt`, `\repo\wt`}} {
		if sameReviewCWD(c[0], c[1], false) {
			t.Errorf("%q and %q must stay different on POSIX", c[0], c[1])
		}
	}
}

// A plan stored before this change may hold any spelling of the worktree root. Runs and closure
// evidence now carry the canonical `C:\...` form, and the batch must still close without rewriting the
// stored plan.
func TestHistoricalNonCanonicalPlanCWDStillCloses(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows path spellings")
	}
	root := tempBoard(t)
	id := gateCard(t, root, "plan-cwd")
	p := ReviewPlan{Schema: 1, Sealed: true, PlanID: "plan-" + id, Author: "coordinator", Basis: "historical slash spelling", CWD: "c:/x/wt/", ReportLanguage: "en", TaskIDs: []string{id}, Batches: []ReviewPlanBatch{{BatchID: "batch", TaskIDs: []string{id}, Base: strings.Repeat("a", 40), TargetCommit: strings.Repeat("b", 40), Requirements: archiveRequirements()}}}
	testassert.NoErr(t, createReviewPlan(root, p, false, nil))
	input := archiveInput([]string{id}, "pmqa", "PMQA")
	input.CWD = `C:\x\wt`
	run := gateRun(t, root, input, emptyFindings())
	assignGate(t, root, run, map[string][]string{})
	testassert.NoErr(t, testassert.ErrOf(PublishReviewDisposition(root, "batch")))
	v, err := ReadReviewBatchView(root, "batch")
	testassert.NoErr(t, err)
	r := ReviewCloseRequest{BatchID: "batch", ExpectedRevision: v.Batch.Revision, ViewHash: ReviewViewDigest(v), Author: "coordinator", Roles: map[string]ReviewRoleConclusion{"PMQA": passRole(run)}}
	edges, _, err := ReviewClosureEdges(v, r)
	testassert.NoErr(t, err)
	closure, err := CloseReviewBatch(root, r, ReviewGitEvidence{CWD: `C:\X\wt`, Head: v.Batch.TargetCommit, VerifiedAt: time.Now().UTC().Format(time.RFC3339Nano), Edges: edges})
	testassert.False(t, err != nil || closure.RoleStatuses["PMQA"] != "PASS", "%+v %v", closure, err)
	stored, err := ReadReviewPlan(root, p.PlanID)
	testassert.False(t, err != nil || stored.CWD != "c:/x/wt/", "stored plan CWD rewritten: %q %v", stored.CWD, err)
	if problems := CheckReviewGate(root, []string{id}); len(problems) > 0 {
		t.Fatalf("gate: %+v", problems)
	}
}

func TestPlanCWDStillRejectsDifferentDirectory(t *testing.T) {
	root := tempBoard(t)
	id := gateCard(t, root, "plan-cwd-other")
	gatePlan(t, root, []string{id}, archiveRequirements())
	input := archiveInput([]string{id}, "pmqa", "PMQA")
	input.CWD = "/repo-other"
	testassert.ErrContains(t, testassert.ErrOf3(PrepareReviewRun(root, input, nil, nil, archiveOriginals(), "test")), "worktree mismatch", "different directory accepted")
}
