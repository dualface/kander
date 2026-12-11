package board

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/statemachine/compactionguards"
	"github.com/dualface/kander/v2/internal/statemachine/reviewcompaction"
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
		if err == nil || !strings.Contains(err.Error(), "positive") {
			t.Fatalf("OlderThan=%v: want positive error, got %v", bad, err)
		}
	}

	// Prepared operation record blocks compaction (both blocking and NoWait).
	if err := os.MkdirAll(control(root, "operations"), 0o700); err != nil {
		t.Fatal(err)
	}
	op := OperationRecord{Schema: 1, ID: "op-prepared-rc", Phase: "prepared"}
	if err := writeJSON(root, control(root, "operations", op.ID+".json"), op, true); err != nil {
		t.Fatal(err)
	}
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
	if len(after) != len(before) || pathExists(compactionReceiptPath(root, run.RunID)) {
		t.Fatalf("preflight refusal mutated board for %s / %s", id, run.RunID)
	}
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
			if err == nil || !strings.Contains(err.Error(), "injected interrupt") {
				t.Fatalf("expected interrupt at %s, got %v", cut, err)
			}
			receipt, copiesRem, ctrlRem := projectCompactionDisk(t, root, id, run.RunID)
			switch cut {
			case "receipts":
				if !receipt || !copiesRem || !ctrlRem {
					t.Fatalf("cut receipts: receipt=%v copiesRem=%v ctrlRem=%v", receipt, copiesRem, ctrlRem)
				}
			case "copies":
				if !receipt || copiesRem || !ctrlRem {
					t.Fatalf("cut copies: receipt=%v copiesRem=%v ctrlRem=%v", receipt, copiesRem, ctrlRem)
				}
			case "control":
				if !receipt || copiesRem || ctrlRem {
					t.Fatalf("cut control: receipt=%v copiesRem=%v ctrlRem=%v", receipt, copiesRem, ctrlRem)
				}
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
				if lastWrite == nil || !lastWrite.after.ReceiptWritten || lastWrite.after.CopiesRemoved || lastWrite.after.ControlRemoved || lastCopies != nil || lastControl != nil {
					t.Fatalf("cut receipts kernel state mismatch: write=%+v copies=%+v ctrl=%+v", lastWrite, lastCopies, lastControl)
				}
			case "copies":
				if lastCopies == nil || !lastCopies.after.ReceiptWritten || !lastCopies.after.CopiesRemoved || lastCopies.after.ControlRemoved || lastControl != nil {
					t.Fatalf("cut copies kernel state mismatch: copies=%+v ctrl=%+v", lastCopies, lastControl)
				}
			case "control":
				if lastControl == nil || !reviewcompaction.IsCompactedDone(lastControl.after, reviewCompactionParams) {
					t.Fatalf("cut control kernel state mismatch: ctrl=%+v", lastControl)
				}
			}

			// Restart projects persisted disk progress (matching Lean restartRound) and converges cleanly.
			compactionInterrupt = nil
			*steps = nil
			rep := compact(t, root, false)
			if rep.Err != nil {
				t.Fatalf("restart compaction failed: %v", rep.Err)
			}
			receipt, copiesRem, ctrlRem = projectCompactionDisk(t, root, id, run.RunID)
			if !receipt || copiesRem || ctrlRem {
				t.Fatalf("post-restart did not converge: receipt=%v copiesRem=%v ctrlRem=%v", receipt, copiesRem, ctrlRem)
			}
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
				if restartCheck == nil || !restartCheck.before.ReceiptWritten || restartCheck.before.CopiesRemoved || restartCheck.before.ControlRemoved {
					t.Fatalf("restart after receipts must project (ReceiptWritten=true, CopiesRemoved=false, ControlRemoved=false), got %+v", restartCheck)
				}
				if !restartCopiesOK || !restartControlOK {
					t.Fatalf("restart after receipts must execute RemoveCopies and RemoveControl: copies=%v ctrl=%v", restartCopiesOK, restartControlOK)
				}
			case "copies":
				if restartCheck == nil || !restartCheck.before.ReceiptWritten || !restartCheck.before.CopiesRemoved || restartCheck.before.ControlRemoved {
					t.Fatalf("restart after copies must project (ReceiptWritten=true, CopiesRemoved=true, ControlRemoved=false), got %+v", restartCheck)
				}
				if restartCopiesOK || !restartCopiesRefused || !restartControlOK {
					t.Fatalf("restart after copies must skip RemoveCopies and execute RemoveControl: copiesOK=%v copiesRefused=%v ctrlOK=%v", restartCopiesOK, restartCopiesRefused, restartControlOK)
				}
			case "control":
				if restartCheck != nil || restartCopiesOK || restartControlOK {
					t.Fatalf("restart after control must recognize IsCompactedDone with zero further actions: check=%+v copies=%v ctrl=%v", restartCheck, restartCopiesOK, restartControlOK)
				}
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
	if len(rep.Runs) != 0 {
		t.Fatalf("expected 0 compacted runs while 2-hop successor is unsettled, got %+v", rep.Runs)
	}
	for _, runID := range []string{r1.RunID, r2.RunID} {
		idx := slices.IndexFunc(rep.Skipped, func(s SkippedRun) bool { return s.RunID == runID })
		if idx < 0 || !slices.Contains(rep.Skipped[idx].Conditions, CompactionSuccessor) {
			t.Fatalf("expected %s skipped for CompactionSuccessor, got %+v", runID, rep.Skipped)
		}
	}

	// Settle id3, but hold r3's execution lock: r1 and r2 must be kept with CompactionRunLock.
	relocateCards(t, root, "done", id3)
	release, err := tryLockReviewRun(root, r3.RunID)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = release() }()

	rep = compact(t, root, false)
	if len(rep.Runs) != 0 {
		t.Fatalf("expected 0 compacted runs while 2-hop successor lock held, got %+v", rep.Runs)
	}
	for _, runID := range []string{r1.RunID, r2.RunID, r3.RunID} {
		idx := slices.IndexFunc(rep.Skipped, func(s SkippedRun) bool { return s.RunID == runID })
		if idx < 0 || !slices.Contains(rep.Skipped[idx].Conditions, CompactionRunLock) {
			t.Fatalf("expected %s skipped for CompactionRunLock, got %+v", runID, rep.Skipped)
		}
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
		if got := CompactionSkippedProtectiveOnly(subset); got != want {
			t.Fatalf("subset %v: got %v, want %v", subset, got, want)
		}
	}
	// Unknown condition must fail closed.
	if CompactionSkippedProtectiveOnly([]CompactionCondition{CompactionRunFinal, CompactionCondition(99)}) {
		t.Fatal("unknown CompactionCondition must fail closed")
	}
}

func TestReviewCompactionKernelReadFallbackAndValidation(t *testing.T) {
	root, id, run := compactionBoard(t, "rc-fallback")
	compact(t, root, false)
	primary := compactionReceiptPath(root, run.RunID)
	backup := compactionBackupPath(root, run.RunID)
	data, err := os.ReadFile(primary)
	if err != nil {
		t.Fatal(err)
	}
	if err := ensurePruneDir(root, "compaction-backups"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(backup, data, 0o600); err != nil {
		t.Fatal(err)
	}

	// Primary absent -> falls back to backup.
	if err := os.Remove(primary); err != nil {
		t.Fatal(err)
	}
	if _, exists, err := runCompaction(root, run.RunID, run.TaskIDs); err != nil || !exists {
		t.Fatalf("missing primary should fall back to backup: exists=%v err=%v", exists, err)
	}

	// Primary read error (directory at primary path is cross-platform!) MUST NOT fall back to backup.
	if err := os.Mkdir(primary, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, _, err := readCompactionReceipt(root, run.RunID); err == nil {
		t.Fatal("primary read error must fail closed without falling back to backup")
	}
	if err := os.Remove(primary); err != nil {
		t.Fatal(err)
	}

	// Restore primary and verify member-set binding rejects mismatched TaskIDs.
	if err := os.WriteFile(primary, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := runCompaction(root, run.RunID, []string{id, "20261210-other-task"}); err == nil {
		t.Fatal("receipt with mismatched member set must be rejected")
	}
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
		if err != nil {
			t.Fatalf("negative control failed: mutating CompactionPreflight did not bypass OlderThan<=0 check: %v", err)
		}
	})

	t.Run("mutating CompactionPreflight TxPending guard bypasses pending transaction block", func(t *testing.T) {
		root, _, run := compactionBoard(t, "rc-neg-txpend")
		if err := os.MkdirAll(control(root, "operations"), 0o700); err != nil {
			t.Fatal(err)
		}
		op := OperationRecord{Schema: 1, ID: "op-prepared-neg", Phase: "prepared"}
		if err := writeJSON(root, control(root, "operations", op.ID+".json"), op, true); err != nil {
			t.Fatal(err)
		}
		// Baseline refuses with board.transaction_pending and writes no compaction receipt.
		_, errBase := CompactReviewRuns(context.Background(), root, CompactionOptions{
			OlderThan: 7 * 24 * time.Hour,
			Now:       time.Now().Add(8 * 24 * time.Hour),
		})
		requireBoardCode(t, errBase, "board.transaction_pending")
		if pathExists(compactionReceiptPath(root, run.RunID)) {
			t.Fatal("baseline must not write receipt while txPending")
		}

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
		if errMut != nil || len(repMut.Runs) != 1 || !pathExists(compactionReceiptPath(root, run.RunID)) {
			t.Fatalf("negative control failed: mutating CompactionPreflight TxPending did not bypass pending tx guard: rep=%+v err=%v", repMut, errMut)
		}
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
		if len(repBase.Runs) != 0 || pathExists(compactionReceiptPath(root, r1.RunID)) || pathExists(compactionReceiptPath(root, r2.RunID)) {
			t.Fatalf("baseline must keep 2-hop predecessors: %+v", repBase)
		}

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
		if len(repMut.Runs) != 2 || !pathExists(compactionReceiptPath(root, r1.RunID)) || !pathExists(compactionReceiptPath(root, r2.RunID)) {
			t.Fatalf("negative control failed: disabling MarkSuccessorUnsettled did not compact 2-hop predecessors: %+v", repMut)
		}
	})

	t.Run("mutating ReadReceiptFallback causes primary read error to fall back to backup", func(t *testing.T) {
		root, _, run := compactionBoard(t, "rc-neg-fallback")
		compact(t, root, false)
		primary := compactionReceiptPath(root, run.RunID)
		backup := compactionBackupPath(root, run.RunID)
		data, err := os.ReadFile(primary)
		if err != nil {
			t.Fatal(err)
		}
		if err := ensurePruneDir(root, "compaction-backups"); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(backup, data, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(primary); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(primary, 0o700); err != nil {
			t.Fatal(err)
		}
		// Baseline fails closed on primary read error.
		if _, _, err := readCompactionReceipt(root, run.RunID); err == nil {
			t.Fatal("baseline must fail closed on primary read error")
		}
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
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = release() }()

		// Baseline skips run due to held execution lock and writes no receipt.
		repBase := compact(t, root, false)
		if len(repBase.Runs) != 0 || pathExists(compactionReceiptPath(root, run.RunID)) {
			t.Fatalf("baseline must skip locked run: %+v", repBase)
		}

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
		if len(repMut.Runs) != 1 || !pathExists(compactionReceiptPath(root, run.RunID)) {
			t.Fatalf("negative control failed: mutating CheckLockAndTargets did not bypass lock guard: %+v", repMut)
		}
	})
}
