package board

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"

	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/statemachine/archiveprune"
	"github.com/dualface/kander/v2/internal/statemachine/archivepruneguards"
	"github.com/dualface/kander/v2/internal/testassert"
)

type archivePruneStepRecord struct {
	before archiveprune.State
	event  archiveprune.Event
	after  archiveprune.State
	ok     bool
}

func recordArchivePruneSteps(t *testing.T) *[]archivePruneStepRecord {
	t.Helper()
	var log []archivePruneStepRecord
	prev := archivePruneStepFunc
	archivePruneStepFunc = func(s archiveprune.State, e archiveprune.Event, p archiveprune.Params) (archiveprune.State, bool) {
		next, ok := prev(s, e, p)
		log = append(log, archivePruneStepRecord{before: s, event: e, after: next, ok: ok})
		return next, ok
	}
	t.Cleanup(func() { archivePruneStepFunc = prev })
	return &log
}

func projectArchivePruneDisk(t *testing.T, root, taskID, runID string) archiveprune.State {
	t.Helper()
	intentExists := pathExists(control(root, "groups", pruneControlGroup, pruneIntentName(taskID)))
	pruneReceiptExists := pathExists(control(root, "groups", pruneControlGroup, pruneReceiptName(taskID)))
	primaryExists := pathExists(compactionReceiptPath(root, runID))
	backupExists := pathExists(compactionBackupPath(root, runID))
	var slot archiveprune.ReceiptSlot
	switch {
	case primaryExists && backupExists:
		slot = archiveprune.ReceiptSlotBoth
	case primaryExists:
		slot = archiveprune.ReceiptSlotPrimary
	case backupExists:
		slot = archiveprune.ReceiptSlotBackupOnly
	default:
		slot = archiveprune.ReceiptSlotAbsent
	}
	card := transactionSnapshot(t, root, taskID).Entry.Path
	copiesExists := pathExists(filepath.Join(card, "reviews", runID))
	runExists := pathExists(reviewPath(root, "runs", runID))
	return archiveprune.State{
		IntentPresent:       intentExists,
		PruneReceiptWritten: pruneReceiptExists,
		HadReceipt:          slot != archiveprune.ReceiptSlotAbsent,
		Receipt:             slot,
		CopiesPresent:       copiesExists,
		RunPresent:          runExists,
	}
}

func pathExists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

func stagePrunePendingIntent(t *testing.T, root, taskID string) {
	t.Helper()
	testassert.NoErr(t, ensurePruneDir(root, "pending"))
	testassert.NoErr(t, writeJSON(root, control(root, "groups", pruneControlGroup, pruneIntentName(taskID)), pruneIntent{Schema: 1, TaskID: taskID, At: nowStamp()}, true))
}

func TestArchivePruneKernelRefinementAndInterruptConvergence(t *testing.T) {
	f := &backupFixture{root: tempBoard(t)}
	run := f.compactedRun(t, "kernel-refine")
	f.archive(t)
	taskID := f.cards[0]
	stagePrunePendingIntent(t, f.root, taskID)

	before := projectArchivePruneDisk(t, f.root, taskID, run.RunID)
	testassert.False(t, !before.IntentPresent || before.PruneReceiptWritten || before.Receipt != archiveprune.ReceiptSlotPrimary || !before.CopiesPresent || !before.RunPresent, "unexpected initial projection: %+v", before)

	// Cut 1: interrupt right after compaction-receipts backup + primary removal.
	steps := recordArchivePruneSteps(t)
	pruneInterrupt = func(step string) error {
		if step == "compaction-receipts" {
			return errors.New("simulated crash at compaction-receipts")
		}
		return nil
	}
	t.Cleanup(func() { pruneInterrupt = nil })

	_, err := PruneArchived(f.root)
	testassert.ErrContains(t, err, "simulated crash", "expected simulated interrupt error")
	mid := projectArchivePruneDisk(t, f.root, taskID, run.RunID)
	testassert.False(t, !mid.IntentPresent || !mid.PruneReceiptWritten || mid.Receipt != archiveprune.ReceiptSlotBackupOnly || !mid.CopiesPresent || !mid.RunPresent, "unexpected mid-crash projection: %+v", mid)
	// Verify every recorded step matches pure archiveprune.Step semantics and that
	// WritePruneReceipt -> BackupReceipt -> RemovePrimaryReceipt all executed.
	var sawWrite, sawBackup, sawRemovePrimary bool
	for _, rec := range *steps {
		wantNext, wantOK := archiveprune.Step(rec.before, rec.event, archivePruneParams)
		testassert.False(t, rec.after != wantNext || rec.ok != wantOK, "step %T diverged from kernel: got (%+v,%v) want (%+v,%v)", rec.event, rec.after, rec.ok, wantNext, wantOK)
		switch rec.event.(type) {
		case archiveprune.WritePruneReceipt:
			sawWrite = sawWrite || rec.ok
		case archiveprune.BackupReceipt:
			sawBackup = sawBackup || rec.ok
		case archiveprune.RemovePrimaryReceipt:
			sawRemovePrimary = sawRemovePrimary || rec.ok
		}
	}
	testassert.False(t, !sawWrite || !sawBackup || !sawRemovePrimary, "missing expected pre-cut kernel events: write=%v backup=%v removePrimary=%v", sawWrite, sawBackup, sawRemovePrimary)
	testassert.True(t, // Receipt must remain readable via backup across the crash cut.
		archiveprune.ReceiptReadable(mid, archivePruneParams), "kernel ReceiptReadable must hold at backup-only cut: %+v", mid)
	if _, exists, rErr := readCompactionReceipt(f.root, run.RunID); rErr != nil || !exists {
		t.Fatalf("receipt lost at crash cut: exists=%v err=%v", exists, rErr)
	}

	// Restart without interruption: must converge to IsConverged == true.
	pruneInterrupt = nil
	*steps = nil
	report, err := PruneArchived(f.root)
	testassert.NoErr(t, err, "restart PruneArchived")
	testassert.True(t, slices.Equal(report.Runs, []string{run.RunID}), "pruned runs = %v, want [%s]", report.Runs, run.RunID)
	after := projectArchivePruneDisk(t, f.root, taskID, run.RunID)
	testassert.True(t, archiveprune.IsConverged(after, archivePruneParams), "post-restart disk projection did not converge: %+v", after)
	var sawRestore, sawRemoveCopies, sawRemoveRun, sawRemoveBkpAfterRun, sawClear bool
	for _, rec := range *steps {
		switch rec.event.(type) {
		case archiveprune.RestorePrimary:
			sawRestore = sawRestore || rec.ok
		case archiveprune.RemoveCopies:
			sawRemoveCopies = sawRemoveCopies || rec.ok
		case archiveprune.RemoveRun:
			sawRemoveRun = sawRemoveRun || rec.ok
		case archiveprune.RemoveBackupAfterRun:
			sawRemoveBkpAfterRun = sawRemoveBkpAfterRun || rec.ok
		case archiveprune.ClearIntent:
			sawClear = sawClear || rec.ok
		}
	}
	testassert.False(t, !sawRestore || !sawRemoveCopies || !sawRemoveRun || !sawRemoveBkpAfterRun || !sawClear, "missing recovery/completion kernel steps: restore=%v copies=%v run=%v bkpAfterRun=%v clear=%v", sawRestore, sawRemoveCopies, sawRemoveRun, sawRemoveBkpAfterRun, sawClear)
}

func TestArchivePruneKernelPredecessorInterruptRestoresPrimaryThenOrdersRemoval(t *testing.T) {
	f := &backupFixture{root: tempBoard(t)}
	pred := f.compactedRun(t, "a-int-pred")
	succ := f.compactedRun(t, "z-int-succ")
	testassert.True(t, (pred.RunID < succ.RunID), "expected pred %q < succ %q", pred.RunID, succ.RunID)
	editRun(t, f.root, succ.RunID, func(r *ReviewRun) {
		r.PreviousRunID = pred.RunID
	})
	f.archive(t)
	for _, cardID := range f.cards {
		stagePrunePendingIntent(t, f.root, cardID)
	}

	// Interrupt right after compaction-receipts so BOTH predecessor and successor
	// sit at ReceiptSlotBackupOnly with runPresent=true on disk.
	pruneInterrupt = func(step string) error {
		if step == "compaction-receipts" {
			return errors.New("simulated linked-run interrupt")
		}
		return nil
	}
	t.Cleanup(func() { pruneInterrupt = nil })
	testassert.ErrContains(t, testassert.ErrOf(PruneArchived(f.root)), "simulated linked-run interrupt", "expected simulated linked-run interrupt")
	for i, rid := range []string{pred.RunID, succ.RunID} {
		mid := projectArchivePruneDisk(t, f.root, f.cards[i], rid)
		testassert.False(t, mid.Receipt != archiveprune.ReceiptSlotBackupOnly || !mid.RunPresent || !mid.CopiesPresent, "run %s unexpected backupOnly crash cut: %+v", rid, mid)
	}

	// Restart cleanly: production MUST settle both backups back to primary
	// (RestorePrimary + RemoveBackupForKept) BEFORE re-backing up, MUST refuse
	// RemoveRun for referenced predecessor before deleting successor, and MUST
	// run ClearReferrer after successor removal before removing predecessor.
	pruneInterrupt = nil
	steps := recordArchivePruneSteps(t)
	report, err := PruneArchived(f.root)
	testassert.NoErr(t, err, "restart PruneArchived")
	testassert.False(t, !slices.Contains(report.Runs, pred.RunID) || !slices.Contains(report.Runs, succ.RunID), "restart did not prune both runs: %+v", report)
	firstRestore, lastRestore, firstBackup, refusedPred, succRemoved, clearRef, predRemoved := -1, -1, -1, -1, -1, -1, -1
	restoreCount := 0
	for idx, rec := range *steps {
		switch ev := rec.event.(type) {
		case archiveprune.RestorePrimary:
			if ev.Ok && rec.ok {
				restoreCount++
				if firstRestore == -1 {
					firstRestore = idx
				}
				lastRestore = idx
			}
		case archiveprune.BackupReceipt:
			if ev.Ok && rec.ok && firstBackup == -1 {
				firstBackup = idx
			}
		case archiveprune.RemoveRun:
			if ev.HasLiveReferrer && !rec.ok && archiveprune.BlockedByReferrer(rec.before, archivePruneParams) && refusedPred == -1 {
				refusedPred = idx
			}
			if !ev.HasLiveReferrer && ev.Ok && rec.ok {
				if succRemoved == -1 {
					succRemoved = idx
				} else {
					predRemoved = idx
				}
			}
		case archiveprune.ClearReferrer:
			if rec.ok && clearRef == -1 {
				clearRef = idx
			}
		}
	}
	testassert.False(t, restoreCount < 2 || firstRestore < 0 || firstBackup <= lastRestore, "expected both surviving backups restored before re-backup: count=%d firstRestore=%d lastRestore=%d firstBackup=%d", restoreCount, firstRestore, lastRestore, firstBackup)
	testassert.False(t, refusedPred < 0 || succRemoved <= refusedPred || clearRef <= succRemoved || predRemoved <= clearRef, "unexpected cross-run recovery ordering: refusedPred=%d succRemoved=%d clearRef=%d predRemoved=%d", refusedPred, succRemoved, clearRef, predRemoved)
	for i, rid := range []string{pred.RunID, succ.RunID} {
		after := projectArchivePruneDisk(t, f.root, f.cards[i], rid)
		testassert.True(t, archiveprune.IsConverged(after, archivePruneParams), "run %s did not converge after restart: %+v", rid, after)
	}
}

func TestArchivePruneKernelUncompactedRunRefinementAndRestart(t *testing.T) {
	f := &backupFixture{root: tempBoard(t)}
	run := f.settledRun(t, "kernel-uncompacted")
	f.archive(t)
	taskID := f.cards[0]
	stagePrunePendingIntent(t, f.root, taskID)

	// Uncompacted run has no compaction receipt on disk.
	before := projectArchivePruneDisk(t, f.root, taskID, run.RunID)
	testassert.False(t, !before.IntentPresent || before.PruneReceiptWritten || before.HadReceipt || before.Receipt != archiveprune.ReceiptSlotAbsent || !before.CopiesPresent || !before.RunPresent, "unexpected initial uncompacted projection: %+v", before)

	// Cut right after writing prune receipts (before copies/run removal).
	steps := recordArchivePruneSteps(t)
	pruneInterrupt = func(step string) error {
		if step == "compaction-receipts" {
			return errors.New("simulated uncompacted interrupt")
		}
		return nil
	}
	t.Cleanup(func() { pruneInterrupt = nil })

	_, err := PruneArchived(f.root)
	testassert.ErrContains(t, err, "simulated uncompacted interrupt", "expected simulated uncompacted interrupt")
	mid := projectArchivePruneDisk(t, f.root, taskID, run.RunID)
	testassert.False(t, !mid.IntentPresent || !mid.PruneReceiptWritten || mid.HadReceipt || mid.Receipt != archiveprune.ReceiptSlotAbsent || !mid.CopiesPresent || !mid.RunPresent, "unexpected mid-crash uncompacted projection: %+v", mid)
	var sawUncompactedWrite bool
	for _, rec := range *steps {
		if ev, ok := rec.event.(archiveprune.WritePruneReceipt); ok && !ev.TxPending && !ev.HasReceipt && rec.ok {
			if !rec.after.HadReceipt && rec.after.Receipt == archiveprune.ReceiptSlotAbsent && rec.after.PruneReceiptWritten {
				sawUncompactedWrite = true
			}
		}
	}
	if !sawUncompactedWrite {
		t.Fatalf("expected reachable uncompacted WritePruneReceipt(false,false), steps=%+v", *steps)
	}

	// Restart converges cleanly with zero backup operations.
	pruneInterrupt = nil
	*steps = nil
	report, err := PruneArchived(f.root)
	testassert.NoErr(t, err, "restart uncompacted PruneArchived")
	testassert.True(t, slices.Equal(report.Runs, []string{run.RunID}), "pruned runs = %v, want [%s]", report.Runs, run.RunID)
	after := projectArchivePruneDisk(t, f.root, taskID, run.RunID)
	testassert.True(t, archiveprune.IsConverged(after, archivePruneParams), "uncompacted post-restart projection did not converge: %+v", after)
	for _, rec := range *steps {
		switch rec.event.(type) {
		case archiveprune.BackupReceipt, archiveprune.RemovePrimaryReceipt, archiveprune.RemoveBackupAfterRun:
			testassert.False(t, rec.ok, "uncompacted run unexpectedly accepted backup event %T", rec.event)
		}
	}
}

func TestArchivePruneKernelCopyFailurePreservesDependenciesAndRetries(t *testing.T) {
	f := &backupFixture{root: tempBoard(t)}
	run := f.compactedRun(t, "copy-fail-replan")
	f.archive(t)
	taskID := f.cards[0]
	stagePrunePendingIntent(t, f.root, taskID)

	// Inject a symlink inside the card's review copy directory so copy removal
	// fails via requireRegularTree while the run directory itself stays intact.
	cardPath := transactionSnapshot(t, f.root, taskID).Entry.Path
	copyDir := filepath.Join(cardPath, "reviews", run.RunID)
	target := filepath.Join(t.TempDir(), "outside.txt")
	testassert.NoErr(t, os.WriteFile(target, []byte("x\n"), 0o600))
	badLink := filepath.Join(copyDir, "bad-link")
	if err := os.Symlink(target, badLink); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}

	// Locate the run's parent plan ID before pruning.
	var batch ReviewBatch
	testassert.NoErr(t, readControlJSON(f.root, reviewPath(f.root, "batches", run.BatchID+".json"), &batch))

	report, err := PruneArchived(f.root)
	testassert.ErrContains(t, err, badLink, "expected copy-removal failure naming %s, got report=%+v", badLink, report)
	testassert.False(t, len(report.Runs) != 0 || len(report.Batches) != 0 || len(report.Plans) != 0, "failed copy removal must withdraw run, batch, and plan from deletions: %+v", report)
	// Surviving run MUST keep its control run, batch, closure, plan, primary
	// compaction receipt, and pending prune intent (and no leftover backup).
	mustKeep := []string{
		reviewPath(f.root, "runs", run.RunID, "run.json"),
		reviewPath(f.root, "batches", run.BatchID+".json"),
		reviewPath(f.root, "closures", run.BatchID+".json"),
		reviewPath(f.root, "plans", batch.PlanID+".json"),
		compactionReceiptPath(f.root, run.RunID),
		control(f.root, "groups", pruneControlGroup, pruneIntentName(taskID)),
	}
	for _, p := range mustKeep {
		testassert.True(t, pathExists(p), "copy-removal failure stranded surviving run by deleting %s", p)
	}
	testassert.False(t, pathExists(compactionBackupPath(f.root, run.RunID)), "primary compaction receipt rollback left stale backup on disk")
	testassert.NoErr(t, // Remove the bad symlink: retry must prune run, batch, plan, copy, and clear intent cleanly!
		os.Remove(badLink))
	retryRep, retryErr := PruneArchived(f.root)
	testassert.NoErr(t, retryErr, "retry PruneArchived after fixing copy failure")
	testassert.False(t, !slices.Equal(retryRep.Runs, []string{run.RunID}) || !slices.Equal(retryRep.Batches, []string{run.BatchID}) || !slices.Equal(retryRep.Plans, []string{batch.PlanID}), "retry did not prune withdrawn run/batch/plan: %+v", retryRep)
	after := projectArchivePruneDisk(t, f.root, taskID, run.RunID)
	testassert.True(t, archiveprune.IsConverged(after, archivePruneParams), "retry did not converge on disk: %+v", after)
}

func TestArchivePruneKernelRunDirFailurePreservesPredecessorLineage(t *testing.T) {
	// Test BOTH alphabetical orderings between predecessor and successor so the
	// dependency-ordered deletion cannot pass by alphabetical coincidence.
	for _, tc := range []struct {
		name     string
		predName string
		succName string
	}{
		{name: "pred_sorts_before_succ", predName: "a-pred", succName: "z-succ"},
		{name: "succ_sorts_before_pred", predName: "z-pred", succName: "a-succ"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &backupFixture{root: tempBoard(t)}
			pred := f.compactedRun(t, tc.predName)
			succ := f.compactedRun(t, tc.succName)
			testassert.False(t, tc.name == "pred_sorts_before_succ" && !(pred.RunID < succ.RunID), "expected pred %q < succ %q", pred.RunID, succ.RunID)
			testassert.False(t, tc.name == "succ_sorts_before_pred" && !(succ.RunID < pred.RunID), "expected succ %q < pred %q", succ.RunID, pred.RunID)
			editRun(t, f.root, succ.RunID, func(r *ReviewRun) {
				r.PreviousRunID = pred.RunID
			})
			f.archive(t)
			for _, cardID := range f.cards {
				stagePrunePendingIntent(t, f.root, cardID)
			}

			var predBatch, succBatch ReviewBatch
			testassert.NoErr(t, readControlJSON(f.root, reviewPath(f.root, "batches", pred.BatchID+".json"), &predBatch))
			testassert.NoErr(t, readControlJSON(f.root, reviewPath(f.root, "batches", succ.BatchID+".json"), &succBatch))

			// Inject a symlink inside the successor's control run directory so
			// remove(review("runs", succ.RunID), true) fails via requireRegularTree
			// while the predecessor's control run directory is completely healthy.
			target := filepath.Join(t.TempDir(), "outside.txt")
			testassert.NoErr(t, os.WriteFile(target, []byte("x\n"), 0o600))
			badLink := reviewPath(f.root, "runs", succ.RunID, "bad-link")
			if err := os.Symlink(target, badLink); err != nil {
				t.Skipf("symlink unavailable: %v", err)
			}

			steps := recordArchivePruneSteps(t)
			report, err := PruneArchived(f.root)
			testassert.ErrContains(t, err, badLink, "expected run-dir removal failure naming %s, got report=%+v", badLink, report)
			if tc.name == "pred_sorts_before_succ" {
				// Confirm the generated ArchivePrune kernel itself refused RemoveRun
				// for the referenced predecessor while its successor was still live.
				var sawRefusedPred bool
				for _, rec := range *steps {
					if ev, ok := rec.event.(archiveprune.RemoveRun); ok && ev.HasLiveReferrer && !rec.ok && archiveprune.BlockedByReferrer(rec.before, archivePruneParams) {
						sawRefusedPred = true
					}
				}
				if !sawRefusedPred {
					t.Fatalf("expected ArchivePrune kernel to refuse RemoveRun for referenced predecessor, steps=%+v", *steps)
				}
			}
			testassert.False(t, len(report.Runs) != 0 || len(report.Batches) != 0 || len(report.Plans) != 0, "failed successor run removal must keep predecessor and both lineages: %+v", report)
			// BOTH successor AND predecessor (plus their batches, closures, plans,
			// primary compaction receipts, and pending prune intents) MUST stay intact!
			mustKeep := []string{
				reviewPath(f.root, "runs", succ.RunID, "run.json"),
				reviewPath(f.root, "runs", pred.RunID, "run.json"),
				reviewPath(f.root, "batches", succ.BatchID+".json"),
				reviewPath(f.root, "batches", pred.BatchID+".json"),
				reviewPath(f.root, "closures", succ.BatchID+".json"),
				reviewPath(f.root, "closures", pred.BatchID+".json"),
				reviewPath(f.root, "plans", succBatch.PlanID+".json"),
				reviewPath(f.root, "plans", predBatch.PlanID+".json"),
				compactionReceiptPath(f.root, succ.RunID),
				compactionReceiptPath(f.root, pred.RunID),
			}
			for _, cardID := range f.cards {
				mustKeep = append(mustKeep, control(f.root, "groups", pruneControlGroup, pruneIntentName(cardID)))
			}
			for _, p := range mustKeep {
				testassert.True(t, pathExists(p), "run-dir failure truncated lineage by deleting %s", p)
			}
			for _, rid := range []string{succ.RunID, pred.RunID} {
				testassert.False(t, pathExists(compactionBackupPath(f.root, rid)), "compaction backup %s should have been cleaned after primary restore", rid)
			}
			// Remove the bad link: retry must prune both runs, batches, plans, and clear intents cleanly.
			testassert.NoErr(t, os.Remove(badLink))
			*steps = nil
			retryRep, retryErr := PruneArchived(f.root)
			testassert.NoErr(t, retryErr, "retry PruneArchived after fixing run-dir failure")
			testassert.False(t, !slices.Contains(retryRep.Runs, succ.RunID) || !slices.Contains(retryRep.Runs, pred.RunID), "retry did not prune both runs: %+v", retryRep)
			var sawClearRef bool
			for _, rec := range *steps {
				if _, ok := rec.event.(archiveprune.ClearReferrer); ok && rec.ok {
					sawClearRef = true
				}
			}
			if !sawClearRef {
				t.Fatalf("expected ClearReferrer kernel step on retry after successor removal, steps=%+v", *steps)
			}
			for i, rid := range []string{pred.RunID, succ.RunID} {
				after := projectArchivePruneDisk(t, f.root, f.cards[i], rid)
				testassert.True(t, archiveprune.IsConverged(after, archivePruneParams), "run %s did not converge after retry: %+v", rid, after)
			}
		})
	}
}

func TestArchivePruneKernelMidRoundReplanNeverAdmitsNewlyUnlockedRun(t *testing.T) {
	f := &backupFixture{root: tempBoard(t)}
	pred := f.compactedRun(t, "replan-scope-pred")
	succ := f.compactedRun(t, "replan-scope-succ")
	locked := f.compactedRun(t, "replan-scope-locked")
	editRun(t, f.root, succ.RunID, func(r *ReviewRun) {
		r.PreviousRunID = pred.RunID
	})
	f.archive(t)
	for _, cardID := range f.cards {
		stagePrunePendingIntent(t, f.root, cardID)
	}
	lockedCard := transactionSnapshot(t, f.root, f.cards[2]).Entry.Path

	// Hold the execution lock on `locked` when PruneArchived begins so it is
	// excluded from the initial plan (and therefore skips prune receipts,
	// compaction receipt backups, and card-copy removal).
	lockFile, err := fs.OpenLockFile(f.root, control(f.root, "locks", "review-run-"+locked.RunID+".lock"))
	testassert.NoErr(t, err)
	heldLock, err := fs.LockExclusive(lockFile)
	if err != nil {
		_ = lockFile.Close()
		t.Fatal(err)
	}
	unlocked := false
	releaseLocked := func() {
		if unlocked {
			return
		}
		unlocked = true
		_ = heldLock.Unlock()
		_ = lockFile.Close()
	}
	t.Cleanup(releaseLocked)

	// Inject a symlink inside succ's run dir so succ fails RemoveRun and triggers
	// mid-round replanPruneKeepingStuck; release `locked`'s lock right before
	// that replan runs!
	target := filepath.Join(t.TempDir(), "outside.txt")
	testassert.NoErr(t, os.WriteFile(target, []byte("x\n"), 0o600))
	badLink := reviewPath(f.root, "runs", succ.RunID, "bad-link")
	if err := os.Symlink(target, badLink); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}

	prev := archivePruneStepFunc
	archivePruneStepFunc = func(s archiveprune.State, e archiveprune.Event, p archiveprune.Params) (archiveprune.State, bool) {
		if ev, ok := e.(archiveprune.RemoveRun); ok && !ev.Ok {
			releaseLocked()
		}
		return prev(s, e, p)
	}
	t.Cleanup(func() { archivePruneStepFunc = prev })

	report, err := PruneArchived(f.root)
	testassert.ErrContains(t, err, badLink, "expected bad-link run failure, got report=%+v", report)
	testassert.True(t, unlocked, "expected lock release trigger on failed RemoveRun")
	testassert.False(t, slices.Contains(report.Runs, locked.RunID), "mid-round replan illegally admitted newly unlocked run %s: %+v", locked.RunID, report)
	// `locked` MUST remain completely intact (control run, primary compaction receipt, card copies).
	for _, p := range []string{
		reviewPath(f.root, "runs", locked.RunID, "run.json"),
		compactionReceiptPath(f.root, locked.RunID),
		filepath.Join(lockedCard, "reviews", locked.RunID),
	} {
		testassert.True(t, pathExists(p), "mid-round replan touched unprepared newly-unlocked run artifact %s", p)
	}
	// Next round after clearing the fault prunes all three runs cleanly.
	testassert.NoErr(t, os.Remove(badLink))
	retryRep, retryErr := PruneArchived(f.root)
	testassert.NoErr(t, retryErr, "retry PruneArchived")
	for _, rid := range []string{pred.RunID, succ.RunID, locked.RunID} {
		testassert.True(t, slices.Contains(retryRep.Runs, rid), "retry did not prune %s: %+v", rid, retryRep)
	}
}

func TestArchivePruneKernelRefusesPendingTransaction(t *testing.T) {
	f := &backupFixture{root: tempBoard(t)}
	run := f.compactedRun(t, "kernel-txpend")
	f.archive(t)
	taskID := f.cards[0]
	stagePrunePendingIntent(t, f.root, taskID)
	// Stage a prepared journal record on disk.
	testassert.NoErr(t, os.MkdirAll(control(f.root, "operations"), 0o700))
	rec := OperationRecord{Schema: 1, ID: "op-prepared-prune", Phase: "prepared"}
	testassert.NoErr(t, writeJSON(f.root, control(f.root, "operations", rec.ID+".json"), rec, true))

	steps := recordArchivePruneSteps(t)
	before := projectArchivePruneDisk(t, f.root, taskID, run.RunID)
	_, err := PruneArchived(f.root)
	requireBoardCode(t, err, "board.transaction_pending")
	after := projectArchivePruneDisk(t, f.root, taskID, run.RunID)
	testassert.Eq(t, after, before, "txPending mutated disk projection: before=%+v after=%+v", before, after)
	if len(*steps) == 0 || (*steps)[0].ok {
		t.Fatalf("expected refused WritePruneReceipt{TxPending:true}, got %+v", *steps)
	}
}

func TestArchivePruneKernelRecoveryCuts(t *testing.T) {
	t.Run("redundant primary and backup settles cleanly", func(t *testing.T) {
		f := &backupFixture{root: tempBoard(t)}
		run := f.compactedRun(t, "cut-both")
		f.archive(t)
		taskID := f.cards[0]
		stagePrunePendingIntent(t, f.root, taskID)

		data, err := os.ReadFile(compactionReceiptPath(f.root, run.RunID))
		testassert.NoErr(t, err)
		testassert.NoErr(t, ensurePruneDir(f.root, "compaction-backups"))
		testassert.NoErr(t, os.WriteFile(compactionBackupPath(f.root, run.RunID), data, 0o600))
		if mid := projectArchivePruneDisk(t, f.root, taskID, run.RunID); mid.Receipt != archiveprune.ReceiptSlotBoth {
			t.Fatalf("want ReceiptSlotBoth, got %+v", mid)
		}
		testassert.NoErr(t, testassert.ErrOf(PruneArchived(f.root)), "PruneArchived")
		if after := projectArchivePruneDisk(t, f.root, taskID, run.RunID); !archiveprune.IsConverged(after, archivePruneParams) {
			t.Fatalf("did not converge: %+v", after)
		}
	})

	t.Run("copies absent with run and backup still present converges", func(t *testing.T) {
		f := &backupFixture{root: tempBoard(t)}
		run := f.compactedRun(t, "cut-nocopies")
		f.archive(t)
		taskID := f.cards[0]
		stagePrunePendingIntent(t, f.root, taskID)

		data, err := os.ReadFile(compactionReceiptPath(f.root, run.RunID))
		testassert.NoErr(t, err)
		testassert.NoErr(t, ensurePruneDir(f.root, "compaction-backups"))
		testassert.NoErr(t, os.WriteFile(compactionBackupPath(f.root, run.RunID), data, 0o600))
		testassert.NoErr(t, os.Remove(compactionReceiptPath(f.root, run.RunID)))
		card := transactionSnapshot(t, f.root, taskID).Entry.Path
		testassert.NoErr(t, os.RemoveAll(filepath.Join(card, "reviews", run.RunID)))
		mid := projectArchivePruneDisk(t, f.root, taskID, run.RunID)
		testassert.False(t, mid.CopiesPresent || !mid.RunPresent || mid.Receipt != archiveprune.ReceiptSlotBackupOnly, "unexpected cut state: %+v", mid)
		testassert.NoErr(t, testassert.ErrOf(PruneArchived(f.root)), "PruneArchived")
		if after := projectArchivePruneDisk(t, f.root, taskID, run.RunID); !archiveprune.IsConverged(after, archivePruneParams) {
			t.Fatalf("did not converge: %+v", after)
		}
	})

	t.Run("orphan backup without run settles and clears intent", func(t *testing.T) {
		root := tempBoard(t)
		id := pruneCard(t, root, "cut-orphan", "")
		relocateCards(t, root, "archived", id)
		stagePrunePendingIntent(t, root, id)
		orphan := orphanBackup(t, root, "cut-orphan-gone-run")

		st := archiveprune.State{IntentPresent: true, PruneReceiptWritten: true, Receipt: archiveprune.ReceiptSlotBackupOnly, CopiesPresent: false, RunPresent: false}
		testassert.True(t, archiveprune.IsOrphanBackup(st, archivePruneParams), "expected IsOrphanBackup == true")
		testassert.NoErr(t, testassert.ErrOf(PruneArchived(root)), "PruneArchived")
		requireBackupGone(t, orphan)
		testassert.False(t, pathExists(control(root, "groups", pruneControlGroup, pruneIntentName(id))), "pending intent was not cleared after orphan settlement")
	})

	t.Run("invalid-name symlink in compaction-backups blocks clearPruneIntents", func(t *testing.T) {
		root := tempBoard(t)
		id := pruneCard(t, root, "cut-badlink", "")
		relocateCards(t, root, "archived", id)
		stagePrunePendingIntent(t, root, id)
		testassert.NoErr(t, ensurePruneDir(root, "compaction-backups"))
		target := filepath.Join(t.TempDir(), "outside.json")
		testassert.NoErr(t, os.WriteFile(target, []byte("x\n"), 0o600))
		stray := filepath.Join(control(root, "groups", pruneControlGroup, "compaction-backups"), "not-a-valid-backup")
		if err := os.Symlink(target, stray); err != nil {
			t.Skipf("symlink unavailable: %v", err)
		}
		_, err := PruneArchived(root)
		testassert.ErrContains(t, err, stray, "want invalid-link failure for %s", stray)
		testassert.True(t, pathExists(control(root, "groups", pruneControlGroup, pruneIntentName(id))), "pending intent must stay when invalid-name symlink caused a failure")
	})
}

func TestArchivePruneKernelReservedControlGroupExempt(t *testing.T) {
	root := tempBoard(t)
	id := pruneCard(t, root, "reserved-exempt", "")
	relocateCards(t, root, "archived", id)

	// Place a valid-looking checkpoint inside 00000000-residual-group whose member
	// is archived so only the reserved-prefix exemption keeps it alive.
	resDir := control(root, "groups", ResidualControlGroup)
	testassert.NoErr(t, os.MkdirAll(resDir, 0o700))
	cp := map[string]any{"members": map[string]any{id: map[string]any{}}}
	testassert.NoErr(t, writeJSON(root, filepath.Join(resDir, "checkpoint.json"), cp, true))
	report, err := PruneArchived(root)
	testassert.NoErr(t, err, "PruneArchived")
	testassert.False(t, slices.Contains(report.Groups, ResidualControlGroup) || !pathExists(resDir), "00000000-residual-group must never be pruned: report=%+v", report)
}

func TestArchivePruneKernelGuardNegativeControls(t *testing.T) {
	t.Run("dropping ReservedPrefix guard in ArchivePruneGuards deletes reserved group via PruneArchived", func(t *testing.T) {
		root := tempBoard(t)
		id := pruneCard(t, root, "negctrl-res-grp", ResidualControlGroup)
		relocateCards(t, root, "archived", id)
		resDir := control(root, "groups", ResidualControlGroup)
		testassert.NoErr(t, os.MkdirAll(resDir, 0o700))
		cp := map[string]any{"members": map[string]any{id: map[string]any{}}}
		testassert.NoErr(t, writeJSON(root, filepath.Join(resDir, "checkpoint.json"), cp, true))

		// Baseline PruneArchived keeps 00000000-residual-group on disk.
		repBase, err := PruneArchived(root)
		testassert.NoErr(t, err, "baseline PruneArchived")
		testassert.False(t, slices.Contains(repBase.Groups, ResidualControlGroup) || !pathExists(resDir), "baseline must keep %s on disk: report=%+v", ResidualControlGroup, repBase)

		// Mutate ArchivePruneGuards.GroupControlGate to drop ReservedPrefix:
		// because ArchivePruneGuards is the single production gate in planPrune,
		// real PruneArchived now actually removes 00000000-residual-group from disk!
		prev := archivePruneGuardsStepFunc
		archivePruneGuardsStepFunc = func(s archivepruneguards.State, e archivepruneguards.Event, p archivepruneguards.Params) (archivepruneguards.State, bool) {
			if ev, ok := e.(archivepruneguards.GroupControlGate); ok {
				ev.ReservedPrefix = false
				return prev(s, ev, p)
			}
			return prev(s, e, p)
		}
		defer func() { archivePruneGuardsStepFunc = prev }()

		repMut, err := PruneArchived(root)
		testassert.NoErr(t, err, "mutated PruneArchived")
		if !slices.Contains(repMut.Groups, ResidualControlGroup) || pathExists(resDir) {
			t.Fatalf("negative control failed: dropping ReservedPrefix guard did not delete %s via PruneArchived: report=%+v exists=%v",
				ResidualControlGroup, repMut, pathExists(resDir))
		}
	})

	t.Run("dropping StuckReadGate allows pruning unrelated run when stuck run is unreadable", func(t *testing.T) {
		if runtime.GOOS == "windows" || os.Geteuid() == 0 {
			t.Skip("requires non-root Unix permissions")
		}
		f := &backupFixture{root: tempBoard(t)}
		a := f.compactedRun(t, "negctrl-stuck-a")
		b := f.settledRun(t, "negctrl-stuck-b")
		f.archive(t)
		data, err := os.ReadFile(compactionReceiptPath(f.root, a.RunID))
		testassert.NoErr(t, err)
		testassert.NoErr(t, ensurePruneDir(f.root, "compaction-backups"))
		testassert.NoErr(t, os.WriteFile(compactionBackupPath(f.root, a.RunID), data, 0o600))
		testassert.NoErr(t, os.Remove(compactionReceiptPath(f.root, a.RunID)))
		runFile := reviewPath(f.root, "runs", a.RunID, "run.json")
		testassert.NoErr(t, os.Chmod(runFile, 0))
		t.Cleanup(func() { _ = os.Chmod(runFile, 0o600) })

		// Baseline refuses and removes nothing.
		repBase, errBase := PruneArchived(f.root)
		testassert.False(t, errBase == nil || len(repBase.Runs) != 0, "baseline must abort with zero removals, got %+v %v", repBase, errBase)

		// Mutate StuckReadGate to allow unreadable stuck run: production now removes unrelated run b!
		prev := archivePruneGuardsStepFunc
		archivePruneGuardsStepFunc = func(s archivepruneguards.State, e archivepruneguards.Event, p archivepruneguards.Params) (archivepruneguards.State, bool) {
			if _, ok := e.(archivepruneguards.StuckReadGate); ok {
				return s, true
			}
			return prev(s, e, p)
		}
		defer func() { archivePruneGuardsStepFunc = prev }()

		repMut, _ := PruneArchived(f.root)
		testassert.True(t, slices.Contains(repMut.Runs, b.RunID), "negative control failed: mutating StuckReadGate did not allow pruning %s: %+v", b.RunID, repMut)
	})

	t.Run("dropping ClearIntent HadFailure guard clears pending intent despite symlink failure", func(t *testing.T) {
		root := tempBoard(t)
		id := pruneCard(t, root, "negctrl-clear", "")
		relocateCards(t, root, "archived", id)
		stagePrunePendingIntent(t, root, id)
		testassert.NoErr(t, ensurePruneDir(root, "compaction-backups"))
		target := filepath.Join(t.TempDir(), "t.json")
		testassert.NoErr(t, os.WriteFile(target, []byte("x\n"), 0o600))
		stray := filepath.Join(control(root, "groups", pruneControlGroup, "compaction-backups"), "stray-link")
		if err := os.Symlink(target, stray); err != nil {
			t.Skipf("symlink unavailable: %v", err)
		}
		prev := archivePruneStepFunc
		archivePruneStepFunc = func(s archiveprune.State, e archiveprune.Event, p archiveprune.Params) (archiveprune.State, bool) {
			if _, ok := e.(archiveprune.ClearIntent); ok {
				s.IntentPresent = false
				return s, true
			}
			return prev(s, e, p)
		}
		defer func() { archivePruneStepFunc = prev }()

		_, _ = PruneArchived(root)
		testassert.False(t, pathExists(control(root, "groups", pruneControlGroup, pruneIntentName(id))), "negative control failed: mutating ClearIntent guard did not clear pending intent")
	})

	t.Run("dropping HasLiveReferrer guard in ArchivePrune deletes referenced predecessor before failing successor", func(t *testing.T) {
		f := &backupFixture{root: tempBoard(t)}
		pred := f.compactedRun(t, "negctrl-pred-a")
		succ := f.compactedRun(t, "negctrl-succ-z")
		editRun(t, f.root, succ.RunID, func(r *ReviewRun) {
			r.PreviousRunID = pred.RunID
		})
		f.archive(t)
		for _, cardID := range f.cards {
			stagePrunePendingIntent(t, f.root, cardID)
		}
		target := filepath.Join(t.TempDir(), "outside.txt")
		testassert.NoErr(t, os.WriteFile(target, []byte("x\n"), 0o600))
		badLink := reviewPath(f.root, "runs", succ.RunID, "bad-link")
		if err := os.Symlink(target, badLink); err != nil {
			t.Skipf("symlink unavailable: %v", err)
		}
		// Baseline PruneArchived keeps predecessor intact on disk because the
		// ArchivePrune kernel refuses RemoveRun while HasLiveReferrer is true.
		testassert.Err(t, testassert.ErrOf(PruneArchived(f.root)), "baseline PruneArchived unexpectedly succeeded with bad symlink")
		testassert.True(t, pathExists(reviewPath(f.root, "runs", pred.RunID, "run.json")), "baseline must preserve referenced predecessor %s", pred.RunID)

		// Mutate ArchivePrune.RemoveRun to drop the HasLiveReferrer guard:
		// because the generated kernel is the single production gate for
		// cross-run removal order, real PruneArchived now actually deletes the
		// predecessor from disk while the failing successor survives!
		prev := archivePruneStepFunc
		archivePruneStepFunc = func(s archiveprune.State, e archiveprune.Event, p archiveprune.Params) (archiveprune.State, bool) {
			if ev, ok := e.(archiveprune.RemoveRun); ok {
				s.HasLiveReferrer = false
				ev.HasLiveReferrer = false
				return prev(s, ev, p)
			}
			return prev(s, e, p)
		}
		defer func() { archivePruneStepFunc = prev }()

		repMut, _ := PruneArchived(f.root)
		if !slices.Contains(repMut.Runs, pred.RunID) || pathExists(reviewPath(f.root, "runs", pred.RunID)) {
			t.Fatalf("negative control failed: dropping RemoveRun HasLiveReferrer guard did not delete %s on disk: report=%+v exists=%v",
				pred.RunID, repMut, pathExists(reviewPath(f.root, "runs", pred.RunID)))
		}
		testassert.True(t, pathExists(reviewPath(f.root, "runs", succ.RunID, "run.json")), "failing successor %s should still exist on disk", succ.RunID)
	})
}

func TestArchivePruneKernelMixedWritePruneReceiptsBarrierRestart(t *testing.T) {
	f := &backupFixture{root: tempBoard(t)}
	compacted := f.compactedRun(t, "a-mixed-compacted")
	uncompacted := f.settledRun(t, "b-mixed-uncompacted")
	f.archive(t)
	cardA, cardB := f.cards[0], f.cards[1]
	stagePrunePendingIntent(t, f.root, cardA)
	stagePrunePendingIntent(t, f.root, cardB)
	// Materialize the exact mid-writePruneReceipts crash cut: cardA's prune
	// receipt is already durably written while cardA's primary compaction
	// receipt is still intact and cardB's prune receipt has NOT been written yet.
	testassert.NoErr(t, ensurePruneDir(f.root, "receipts"))
	receiptAPath := control(f.root, "groups", pruneControlGroup, pruneReceiptName(cardA))
	receiptBPath := control(f.root, "groups", pruneControlGroup, pruneReceiptName(cardB))
	testassert.NoErr(t, writeJSON(f.root, receiptAPath, pruneReceipt{
		Schema:   1,
		TaskID:   cardA,
		Runs:     []string{compacted.RunID},
		Batches:  []string{compacted.BatchID},
		PrunedAt: nowStamp(),
	}, true))

	cutA := projectArchivePruneDisk(t, f.root, cardA, compacted.RunID)
	cutB := projectArchivePruneDisk(t, f.root, cardB, uncompacted.RunID)
	testassert.False(t, !cutA.IntentPresent || !cutA.PruneReceiptWritten || !cutA.HadReceipt ||
		cutA.Receipt != archiveprune.ReceiptSlotPrimary || !cutA.CopiesPresent || !cutA.RunPresent, "unexpected mixed cut for compacted run A: %+v", cutA)
	testassert.False(t, !cutB.IntentPresent || cutB.PruneReceiptWritten || cutB.HadReceipt ||
		cutB.Receipt != archiveprune.ReceiptSlotAbsent || !cutB.CopiesPresent || !cutB.RunPresent, "unexpected mixed cut for uncompacted run B: %+v", cutB)

	// Restart from the mixed mid-writePruneReceipts cut and verify on real disk
	// that:
	// 1. Barrier 2a completes BEFORE Barrier 2b: cardB's prune receipt is already
	//    on disk before the first BackupReceipt fires for compacted run A;
	// 2. Barriers 2b and 3 complete BEFORE Barrier 4: when the first RemoveRun
	//    fires, run A's primary compaction receipt is gone (backupOnly) and BOTH
	//    runs' card-side copies are already removed.
	cardADir := transactionSnapshot(t, f.root, cardA).Entry.Path
	cardBDir := transactionSnapshot(t, f.root, cardB).Entry.Path
	sawBackup, sawRemoveRun := false, false
	prevStep := archivePruneStepFunc
	archivePruneStepFunc = func(s archiveprune.State, e archiveprune.Event, p archiveprune.Params) (archiveprune.State, bool) {
		switch ev := e.(type) {
		case archiveprune.BackupReceipt:
			if ev.Ok && !sawBackup {
				sawBackup = true
				if !pathExists(receiptAPath) || !pathExists(receiptBPath) {
					t.Errorf("Barrier 2a violated: BackupReceipt fired before all card prune receipts were written (cardA=%v cardB=%v)",
						pathExists(receiptAPath), pathExists(receiptBPath))
				}
				testassert.CheckFalse(t, !pathExists(reviewPath(f.root, "runs", compacted.RunID)) || !pathExists(reviewPath(f.root, "runs", uncompacted.RunID)), "unexpected run directory deletion before BackupReceipt")
			}
		case archiveprune.RemoveRun:
			if ev.Ok && !sawRemoveRun {
				sawRemoveRun = true
				if pathExists(compactionReceiptPath(f.root, compacted.RunID)) || !pathExists(compactionBackupPath(f.root, compacted.RunID)) {
					t.Errorf("Barrier 2b violated before RemoveRun: primary=%v backup=%v",
						pathExists(compactionReceiptPath(f.root, compacted.RunID)),
						pathExists(compactionBackupPath(f.root, compacted.RunID)))
				}
				if pathExists(filepath.Join(cardADir, "reviews", compacted.RunID)) || pathExists(filepath.Join(cardBDir, "reviews", uncompacted.RunID)) {
					t.Errorf("Barrier 3 violated before RemoveRun: copyA=%v copyB=%v",
						pathExists(filepath.Join(cardADir, "reviews", compacted.RunID)),
						pathExists(filepath.Join(cardBDir, "reviews", uncompacted.RunID)))
				}
			}
		}
		return prevStep(s, e, p)
	}
	t.Cleanup(func() { archivePruneStepFunc = prevStep })

	report, err := PruneArchived(f.root)
	testassert.NoErr(t, err, "restart PruneArchived from mixed writePruneReceipts cut")
	testassert.False(t, !sawBackup || !sawRemoveRun, "expected BackupReceipt and RemoveRun barriers during restart: backup=%v removeRun=%v", sawBackup, sawRemoveRun)
	testassert.False(t, !slices.Contains(report.Runs, compacted.RunID) || !slices.Contains(report.Runs, uncompacted.RunID), "restart did not prune both runs: %+v", report)
	for i, rid := range []string{compacted.RunID, uncompacted.RunID} {
		after := projectArchivePruneDisk(t, f.root, f.cards[i], rid)
		testassert.True(t, archiveprune.IsConverged(after, archivePruneParams), "run %s did not converge after mixed-cut restart: %+v", rid, after)
	}
}
