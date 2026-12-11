package board

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/dualface/kander/v2/internal/statemachine/archiveprune"
)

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
	if err := ensurePruneDir(f.root, "receipts"); err != nil {
		t.Fatal(err)
	}
	receiptAPath := control(f.root, "groups", pruneControlGroup, pruneReceiptName(cardA))
	receiptBPath := control(f.root, "groups", pruneControlGroup, pruneReceiptName(cardB))
	if err := writeJSON(f.root, receiptAPath, pruneReceipt{
		Schema:   1,
		TaskID:   cardA,
		Runs:     []string{compacted.RunID},
		Batches:  []string{compacted.BatchID},
		PrunedAt: nowStamp(),
	}, true); err != nil {
		t.Fatal(err)
	}

	cutA := projectArchivePruneDisk(t, f.root, cardA, compacted.RunID)
	cutB := projectArchivePruneDisk(t, f.root, cardB, uncompacted.RunID)
	if !cutA.IntentPresent || !cutA.PruneReceiptWritten || !cutA.HadReceipt ||
		cutA.Receipt != archiveprune.ReceiptSlotPrimary || !cutA.CopiesPresent || !cutA.RunPresent {
		t.Fatalf("unexpected mixed cut for compacted run A: %+v", cutA)
	}
	if !cutB.IntentPresent || cutB.PruneReceiptWritten || cutB.HadReceipt ||
		cutB.Receipt != archiveprune.ReceiptSlotAbsent || !cutB.CopiesPresent || !cutB.RunPresent {
		t.Fatalf("unexpected mixed cut for uncompacted run B: %+v", cutB)
	}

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
				if !pathExists(reviewPath(f.root, "runs", compacted.RunID)) || !pathExists(reviewPath(f.root, "runs", uncompacted.RunID)) {
					t.Errorf("unexpected run directory deletion before BackupReceipt")
				}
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
	if err != nil {
		t.Fatalf("restart PruneArchived from mixed writePruneReceipts cut failed: %v", err)
	}
	if !sawBackup || !sawRemoveRun {
		t.Fatalf("expected BackupReceipt and RemoveRun barriers during restart: backup=%v removeRun=%v", sawBackup, sawRemoveRun)
	}
	if !slices.Contains(report.Runs, compacted.RunID) || !slices.Contains(report.Runs, uncompacted.RunID) {
		t.Fatalf("restart did not prune both runs: %+v", report)
	}
	for i, rid := range []string{compacted.RunID, uncompacted.RunID} {
		after := projectArchivePruneDisk(t, f.root, f.cards[i], rid)
		if !archiveprune.IsConverged(after, archivePruneParams) {
			t.Fatalf("run %s did not converge after mixed-cut restart: %+v", rid, after)
		}
	}
}
