package board

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/statemachine/archiveprune"
	"github.com/dualface/kander/v2/internal/statemachine/archivepruneguards"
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
	if err := ensurePruneDir(root, "pending"); err != nil {
		t.Fatal(err)
	}
	if err := writeJSON(root, control(root, "groups", pruneControlGroup, pruneIntentName(taskID)), pruneIntent{Schema: 1, TaskID: taskID, At: nowStamp()}, true); err != nil {
		t.Fatal(err)
	}
}

func TestArchivePruneKernelRefinementAndInterruptConvergence(t *testing.T) {
	f := &backupFixture{root: tempBoard(t)}
	run := f.compactedRun(t, "kernel-refine")
	f.archive(t)
	taskID := f.cards[0]
	stagePrunePendingIntent(t, f.root, taskID)

	before := projectArchivePruneDisk(t, f.root, taskID, run.RunID)
	if !before.IntentPresent || before.PruneReceiptWritten || before.Receipt != archiveprune.ReceiptSlotPrimary || !before.CopiesPresent || !before.RunPresent {
		t.Fatalf("unexpected initial projection: %+v", before)
	}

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
	if err == nil || !strings.Contains(err.Error(), "simulated crash") {
		t.Fatalf("expected simulated interrupt error, got %v", err)
	}
	mid := projectArchivePruneDisk(t, f.root, taskID, run.RunID)
	if !mid.IntentPresent || !mid.PruneReceiptWritten || mid.Receipt != archiveprune.ReceiptSlotBackupOnly || !mid.CopiesPresent || !mid.RunPresent {
		t.Fatalf("unexpected mid-crash projection: %+v", mid)
	}
	// Verify every recorded step matches pure archiveprune.Step semantics and that
	// WritePruneReceipt -> BackupReceipt -> RemovePrimaryReceipt all executed.
	var sawWrite, sawBackup, sawRemovePrimary bool
	for _, rec := range *steps {
		wantNext, wantOK := archiveprune.Step(rec.before, rec.event, archivePruneParams)
		if rec.after != wantNext || rec.ok != wantOK {
			t.Fatalf("step %T diverged from kernel: got (%+v,%v) want (%+v,%v)", rec.event, rec.after, rec.ok, wantNext, wantOK)
		}
		switch rec.event.(type) {
		case archiveprune.WritePruneReceipt:
			sawWrite = sawWrite || rec.ok
		case archiveprune.BackupReceipt:
			sawBackup = sawBackup || rec.ok
		case archiveprune.RemovePrimaryReceipt:
			sawRemovePrimary = sawRemovePrimary || rec.ok
		}
	}
	if !sawWrite || !sawBackup || !sawRemovePrimary {
		t.Fatalf("missing expected pre-cut kernel events: write=%v backup=%v removePrimary=%v", sawWrite, sawBackup, sawRemovePrimary)
	}
	// Receipt must remain readable via backup across the crash cut.
	if !archiveprune.ReceiptReadable(mid, archivePruneParams) {
		t.Fatalf("kernel ReceiptReadable must hold at backup-only cut: %+v", mid)
	}
	if _, exists, rErr := readCompactionReceipt(f.root, run.RunID); rErr != nil || !exists {
		t.Fatalf("receipt lost at crash cut: exists=%v err=%v", exists, rErr)
	}

	// Restart without interruption: must converge to IsConverged == true.
	pruneInterrupt = nil
	*steps = nil
	report, err := PruneArchived(f.root)
	if err != nil {
		t.Fatalf("restart PruneArchived failed: %v", err)
	}
	if !slices.Equal(report.Runs, []string{run.RunID}) {
		t.Fatalf("pruned runs = %v, want [%s]", report.Runs, run.RunID)
	}
	after := projectArchivePruneDisk(t, f.root, taskID, run.RunID)
	if !archiveprune.IsConverged(after, archivePruneParams) {
		t.Fatalf("post-restart disk projection did not converge: %+v", after)
	}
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
	if !sawRestore || !sawRemoveCopies || !sawRemoveRun || !sawRemoveBkpAfterRun || !sawClear {
		t.Fatalf("missing recovery/completion kernel steps: restore=%v copies=%v run=%v bkpAfterRun=%v clear=%v",
			sawRestore, sawRemoveCopies, sawRemoveRun, sawRemoveBkpAfterRun, sawClear)
	}
}

func TestArchivePruneKernelRefusesPendingTransaction(t *testing.T) {
	f := &backupFixture{root: tempBoard(t)}
	run := f.compactedRun(t, "kernel-txpend")
	f.archive(t)
	taskID := f.cards[0]
	stagePrunePendingIntent(t, f.root, taskID)

	// Stage a prepared journal record on disk.
	if err := os.MkdirAll(control(f.root, "operations"), 0o700); err != nil {
		t.Fatal(err)
	}
	rec := OperationRecord{Schema: 1, ID: "op-prepared-prune", Phase: "prepared"}
	if err := writeJSON(f.root, control(f.root, "operations", rec.ID+".json"), rec, true); err != nil {
		t.Fatal(err)
	}

	steps := recordArchivePruneSteps(t)
	before := projectArchivePruneDisk(t, f.root, taskID, run.RunID)
	_, err := PruneArchived(f.root)
	requireBoardCode(t, err, "board.transaction_pending")
	after := projectArchivePruneDisk(t, f.root, taskID, run.RunID)
	if after != before {
		t.Fatalf("txPending mutated disk projection: before=%+v after=%+v", before, after)
	}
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
		if err != nil {
			t.Fatal(err)
		}
		if err := ensurePruneDir(f.root, "compaction-backups"); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(compactionBackupPath(f.root, run.RunID), data, 0o600); err != nil {
			t.Fatal(err)
		}
		if mid := projectArchivePruneDisk(t, f.root, taskID, run.RunID); mid.Receipt != archiveprune.ReceiptSlotBoth {
			t.Fatalf("want ReceiptSlotBoth, got %+v", mid)
		}
		if _, err := PruneArchived(f.root); err != nil {
			t.Fatalf("PruneArchived failed: %v", err)
		}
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
		if err != nil {
			t.Fatal(err)
		}
		if err := ensurePruneDir(f.root, "compaction-backups"); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(compactionBackupPath(f.root, run.RunID), data, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(compactionReceiptPath(f.root, run.RunID)); err != nil {
			t.Fatal(err)
		}
		card := transactionSnapshot(t, f.root, taskID).Entry.Path
		if err := os.RemoveAll(filepath.Join(card, "reviews", run.RunID)); err != nil {
			t.Fatal(err)
		}
		mid := projectArchivePruneDisk(t, f.root, taskID, run.RunID)
		if mid.CopiesPresent || !mid.RunPresent || mid.Receipt != archiveprune.ReceiptSlotBackupOnly {
			t.Fatalf("unexpected cut state: %+v", mid)
		}
		if _, err := PruneArchived(f.root); err != nil {
			t.Fatalf("PruneArchived failed: %v", err)
		}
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
		if !archiveprune.IsOrphanBackup(st, archivePruneParams) {
			t.Fatal("expected IsOrphanBackup == true")
		}
		if _, err := PruneArchived(root); err != nil {
			t.Fatalf("PruneArchived failed: %v", err)
		}
		requireBackupGone(t, orphan)
		if pathExists(control(root, "groups", pruneControlGroup, pruneIntentName(id))) {
			t.Fatal("pending intent was not cleared after orphan settlement")
		}
	})

	t.Run("invalid-name symlink in compaction-backups blocks clearPruneIntents", func(t *testing.T) {
		root := tempBoard(t)
		id := pruneCard(t, root, "cut-badlink", "")
		relocateCards(t, root, "archived", id)
		stagePrunePendingIntent(t, root, id)
		if err := ensurePruneDir(root, "compaction-backups"); err != nil {
			t.Fatal(err)
		}
		target := filepath.Join(t.TempDir(), "outside.json")
		if err := os.WriteFile(target, []byte("x\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		stray := filepath.Join(control(root, "groups", pruneControlGroup, "compaction-backups"), "not-a-valid-backup")
		if err := os.Symlink(target, stray); err != nil {
			t.Skipf("symlink unavailable: %v", err)
		}
		_, err := PruneArchived(root)
		if err == nil || !strings.Contains(err.Error(), stray) {
			t.Fatalf("want invalid-link failure for %s, got %v", stray, err)
		}
		if !pathExists(control(root, "groups", pruneControlGroup, pruneIntentName(id))) {
			t.Fatal("pending intent must stay when invalid-name symlink caused a failure")
		}
	})
}

func TestArchivePruneKernelReservedControlGroupExempt(t *testing.T) {
	root := tempBoard(t)
	id := pruneCard(t, root, "reserved-exempt", "")
	relocateCards(t, root, "archived", id)

	// Place a valid-looking checkpoint inside 00000000-residual-group whose member
	// is archived so only the reserved-prefix exemption keeps it alive.
	resDir := control(root, "groups", ResidualControlGroup)
	if err := os.MkdirAll(resDir, 0o700); err != nil {
		t.Fatal(err)
	}
	cp := map[string]any{"members": map[string]any{id: map[string]any{}}}
	if err := writeJSON(root, filepath.Join(resDir, "checkpoint.json"), cp, true); err != nil {
		t.Fatal(err)
	}
	report, err := PruneArchived(root)
	if err != nil {
		t.Fatalf("PruneArchived: %v", err)
	}
	if slices.Contains(report.Groups, ResidualControlGroup) || !pathExists(resDir) {
		t.Fatalf("00000000-residual-group must never be pruned: report=%+v", report)
	}
}

func TestArchivePruneKernelGuardNegativeControls(t *testing.T) {
	t.Run("dropping ReservedPrefix guard in ArchivePruneGuards deletes reserved group", func(t *testing.T) {
		// Verify directly against archivePruneGroupAllowed that bypassing the
		// ReservedPrefix check inside ArchivePruneGuards flips eligibility.
		if archivePruneGroupAllowed(ResidualControlGroup, true) {
			t.Fatal("baseline kernel must refuse 00000000-residual-group")
		}
		prev := archivePruneGuardsStepFunc
		archivePruneGuardsStepFunc = func(s archivepruneguards.State, e archivepruneguards.Event, p archivepruneguards.Params) (archivepruneguards.State, bool) {
			if ev, ok := e.(archivepruneguards.GroupControlGate); ok {
				ev.ReservedPrefix = false
				return prev(s, ev, p)
			}
			return prev(s, e, p)
		}
		defer func() { archivePruneGuardsStepFunc = prev }()
		if !archivePruneGroupAllowed(ResidualControlGroup, true) {
			t.Fatal("negative control failed: dropping ReservedPrefix guard did not change production helper")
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
		if err != nil {
			t.Fatal(err)
		}
		if err := ensurePruneDir(f.root, "compaction-backups"); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(compactionBackupPath(f.root, a.RunID), data, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(compactionReceiptPath(f.root, a.RunID)); err != nil {
			t.Fatal(err)
		}
		runFile := reviewPath(f.root, "runs", a.RunID, "run.json")
		if err := os.Chmod(runFile, 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(runFile, 0o600) })

		// Baseline refuses and removes nothing.
		repBase, errBase := PruneArchived(f.root)
		if errBase == nil || len(repBase.Runs) != 0 {
			t.Fatalf("baseline must abort with zero removals, got %+v %v", repBase, errBase)
		}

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
		if !slices.Contains(repMut.Runs, b.RunID) {
			t.Fatalf("negative control failed: mutating StuckReadGate did not allow pruning %s: %+v", b.RunID, repMut)
		}
	})

	t.Run("dropping ClearIntent HadFailure guard clears pending intent despite symlink failure", func(t *testing.T) {
		root := tempBoard(t)
		id := pruneCard(t, root, "negctrl-clear", "")
		relocateCards(t, root, "archived", id)
		stagePrunePendingIntent(t, root, id)
		if err := ensurePruneDir(root, "compaction-backups"); err != nil {
			t.Fatal(err)
		}
		target := filepath.Join(t.TempDir(), "t.json")
		if err := os.WriteFile(target, []byte("x\n"), 0o600); err != nil {
			t.Fatal(err)
		}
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
		if pathExists(control(root, "groups", pruneControlGroup, pruneIntentName(id))) {
			t.Fatal("negative control failed: mutating ClearIntent guard did not clear pending intent")
		}
	})
}
