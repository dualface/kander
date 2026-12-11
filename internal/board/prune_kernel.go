package board

import (
	"errors"
	"path/filepath"
	"strings"

	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/statemachine/archiveprune"
	"github.com/dualface/kander/v2/internal/statemachine/archivepruneguards"
)

// Archive pruning crash-recovery transitions and pre-guards are decided by the
// generated kernels in internal/statemachine/archiveprune and
// internal/statemachine/archivepruneguards
// (formal/KanderFormal/Machines/ArchivePrune.lean and ArchivePruneGuards.lean).
// This file adapts filesystem observations into kernel events and queries.

var (
	archivePruneParams       archiveprune.Params
	archivePruneGuardsParams archivepruneguards.Params

	// Test hooks allow refinement and guard negative-control tests to observe
	// or wrap production kernel transitions without duplicating shell logic.
	archivePruneStepFunc       = archiveprune.Step
	archivePruneGuardsStepFunc = archivepruneguards.Step
)

func stepArchivePrune(s archiveprune.State, e archiveprune.Event) (archiveprune.State, bool) {
	return archivePruneStepFunc(s, e, archivePruneParams)
}

func stepArchivePruneGuards(e archivepruneguards.Event) (archivepruneguards.State, bool) {
	return archivePruneGuardsStepFunc(archivepruneguards.Initial(archivePruneGuardsParams), e, archivePruneGuardsParams)
}

func archivePruneSettleBackupDecision(validRunID bool, kind fs.Kind, runFileExists, runDirExists, receiptPresent bool) archivepruneguards.State {
	st, _ := stepArchivePruneGuards(archivepruneguards.SettleBackupEntry{
		ValidRunID:     validRunID,
		IsRegularFile:  kind == fs.KindFile,
		IsLink:         kind == fs.KindLink,
		RunFileExists:  runFileExists,
		RunDirExists:   runDirExists,
		ReceiptPresent: receiptPresent,
	})
	return st
}

func archivePruneStuckReadAllowed(isStuck, runRead bool) bool {
	_, ok := stepArchivePruneGuards(archivepruneguards.StuckReadGate{
		IsStuck: isStuck,
		RunRead: runRead,
	})
	return ok
}

func archivePruneGroupAllowed(name string, checkpointEligible bool) bool {
	_, ok := stepArchivePruneGuards(archivepruneguards.GroupControlGate{
		ValidGroupName:     ValidTaskGroup(name),
		ReservedPrefix:     strings.HasPrefix(name, residualReservedPrefix),
		CheckpointEligible: checkpointEligible,
	})
	return ok
}

func archivePruneRunInitialState(receiptExists, hadFailure bool) archiveprune.State {
	slot := archiveprune.ReceiptSlotAbsent
	if receiptExists {
		slot = archiveprune.ReceiptSlotPrimary
	}
	return archiveprune.State{
		IntentPresent:       true,
		PruneReceiptWritten: true,
		Receipt:             slot,
		CopiesPresent:       true,
		RunPresent:          true,
		Stuck:               false,
		HadFailure:          hadFailure,
	}
}

func archivePruneCanClearIntent(round archiveprune.State, runStates map[string]archiveprune.State, plannedRuns map[string]bool, hasFailures bool) bool {
	end := archiveprune.State{
		IntentPresent:       round.IntentPresent,
		PruneReceiptWritten: round.PruneReceiptWritten,
		Receipt:             archiveprune.ReceiptSlotAbsent,
		CopiesPresent:       false,
		RunPresent:          false,
		Stuck:               false,
		HadFailure:          hasFailures || round.HadFailure,
	}
	for id := range plannedRuns {
		st, ok := runStates[id]
		if !ok {
			continue
		}
		if st.CopiesPresent {
			end.CopiesPresent = true
		}
		if st.RunPresent {
			end.RunPresent = true
		}
		if st.Stuck {
			end.Stuck = true
		}
		if st.HadFailure {
			end.HadFailure = true
		}
		if st.Receipt != archiveprune.ReceiptSlotAbsent {
			end.Receipt = st.Receipt
		}
	}
	_, ok := stepArchivePrune(end, archiveprune.ClearIntent{})
	return ok
}

type removedCompactionReceipt struct {
	data  []byte
	files int
	bytes int64
}

func backupAndRemoveCompactionReceipt(root, id string, hadFailure bool) (st archiveprune.State, removed *removedCompactionReceipt, err error) {
	path := compactionReceiptPath(root, id)
	data, exists, e := readReceiptFile(root, path)
	st = archivePruneRunInitialState(exists, hadFailure)
	if e != nil {
		st, _ = stepArchivePrune(st, archiveprune.MarkStuckReplan{})
		return st, nil, e
	}
	if !exists {
		return st, nil, nil
	}
	next, allowed := stepArchivePrune(st, archiveprune.BackupReceipt{Ok: true})
	if !allowed {
		return st, nil, reviewError(id + ": archive prune backup refused")
	}
	e = ensurePruneDir(root, "compaction-backups")
	if e == nil {
		e = fs.WriteTextAtomic(root, compactionBackupPath(root, id), string(data), true)
	}
	if e != nil {
		st, _ = stepArchivePrune(st, archiveprune.BackupReceipt{Ok: false})
		return st, nil, e
	}
	st = next
	nextRM, rmAllowed := stepArchivePrune(st, archiveprune.RemovePrimaryReceipt{Ok: true})
	if !rmAllowed {
		return st, nil, reviewError(id + ": archive prune receipt removal refused")
	}
	var r removedCompactionReceipt
	r.files, r.bytes, e = removePath(root, path, false)
	r.data = data
	if e != nil {
		st, _ = stepArchivePrune(st, archiveprune.RemovePrimaryReceipt{Ok: false})
		return st, &r, e
	}
	return nextRM, &r, nil
}

func restoreKeptCompactionReceipt(root, id string, st archiveprune.State, data []byte) (archiveprune.State, error) {
	if !st.Stuck {
		st, _ = stepArchivePrune(st, archiveprune.MarkStuckReplan{})
	}
	var e error
	switch st.Receipt {
	case archiveprune.ReceiptSlotBackupOnly:
		next, allowed := stepArchivePrune(st, archiveprune.RestorePrimary{Ok: true})
		if !allowed {
			return st, reviewError(id + ": archive prune receipt restore refused")
		}
		e = fs.WriteTextAtomic(root, compactionReceiptPath(root, id), string(data), false)
		if e != nil {
			st, _ = stepArchivePrune(st, archiveprune.RestorePrimary{Ok: false})
			return st, e
		}
		st = next
	case archiveprune.ReceiptSlotBoth:
		// Primary removal failed earlier; verify the primary file is still intact
		// before allowing the backup to be removed.
		_, primaryExists, checkErr := readReceiptFile(root, compactionReceiptPath(root, id))
		if checkErr != nil {
			return st, checkErr
		}
		if !primaryExists {
			st.Receipt = archiveprune.ReceiptSlotBackupOnly
			next, allowed := stepArchivePrune(st, archiveprune.RestorePrimary{Ok: true})
			if !allowed {
				return st, reviewError(id + ": archive prune receipt restore refused")
			}
			if e = fs.WriteTextAtomic(root, compactionReceiptPath(root, id), string(data), false); e != nil {
				st, _ = stepArchivePrune(st, archiveprune.RestorePrimary{Ok: false})
				return st, e
			}
			st = next
		}
	}
	if next, allowed := stepArchivePrune(st, archiveprune.RemoveBackupForKept{Ok: true}); allowed {
		_, e = fs.RemoveRegularFileIfExists(root, compactionBackupPath(root, id))
		if e != nil {
			st, _ = stepArchivePrune(st, archiveprune.RemoveBackupForKept{Ok: false})
		} else {
			st = next
		}
	}
	return st, e
}

func settleCompactionBackupWithKernel(root, id string, kind fs.Kind) (gone bool, err error) {
	backup := compactionBackupPath(root, id)
	exists, err := fs.RegularFileExists(root, control(root, "groups", reviewControlGroup, "runs", id, "run.json"))
	if err != nil {
		return false, err
	}
	if kind != fs.KindFile {
		notFile := reviewError(backup + ": not a regular file")
		present := false
		if !exists {
			present, err = fs.DirectoryExists(root, control(root, "groups", reviewControlGroup, "runs", id))
			if err != nil {
				return false, errors.Join(notFile, err)
			}
		}
		dec := archivePruneSettleBackupDecision(true, kind, exists, present, false)
		return !archivepruneguards.KeepsRunStuck(dec, archivePruneGuardsParams), notFile
	}
	var data []byte
	var receiptPresent bool
	if exists {
		var ok bool
		data, ok, err = readReceiptFile(root, backup)
		if err != nil || !ok {
			return false, err
		}
		_, receiptPresent, err = readReceiptFile(root, compactionReceiptPath(root, id))
		if err != nil {
			return false, err
		}
	}
	dec := archivePruneSettleBackupDecision(true, kind, exists, exists, receiptPresent)
	switch dec.BackupDecision {
	case archivepruneguards.BackupActionRestoreAndRemoveBackup:
		st := archiveprune.State{IntentPresent: true, PruneReceiptWritten: true, Receipt: archiveprune.ReceiptSlotBackupOnly, CopiesPresent: true, RunPresent: true}
		next, allowed := stepArchivePrune(st, archiveprune.RestorePrimary{Ok: true})
		if !allowed {
			return false, reviewError(id + ": archive prune backup restore refused")
		}
		if err = fs.WriteTextAtomic(root, compactionReceiptPath(root, id), string(data), false); err != nil {
			_, _ = stepArchivePrune(st, archiveprune.RestorePrimary{Ok: false})
			return false, err
		}
		st = next
		if _, rmAllowed := stepArchivePrune(st, archiveprune.RemoveBackupForKept{Ok: true}); !rmAllowed {
			return false, reviewError(id + ": archive prune backup removal refused")
		}
		_, err = fs.RemoveRegularFileIfExists(root, backup)
		if err != nil {
			_, _ = stepArchivePrune(st, archiveprune.RemoveBackupForKept{Ok: false})
		}
		return false, err
	case archivepruneguards.BackupActionRemoveRedundantBackup:
		st := archiveprune.State{IntentPresent: true, PruneReceiptWritten: true, Receipt: archiveprune.ReceiptSlotBoth, CopiesPresent: true, RunPresent: true}
		if _, rmAllowed := stepArchivePrune(st, archiveprune.RemoveBackupForKept{Ok: true}); !rmAllowed {
			return false, reviewError(id + ": archive prune redundant backup removal refused")
		}
		_, err = fs.RemoveRegularFileIfExists(root, backup)
		if err != nil {
			_, _ = stepArchivePrune(st, archiveprune.RemoveBackupForKept{Ok: false})
		}
		return false, err
	case archivepruneguards.BackupActionRemoveOrphanBackup:
		st := archiveprune.State{IntentPresent: true, PruneReceiptWritten: true, Receipt: archiveprune.ReceiptSlotBackupOnly, CopiesPresent: false, RunPresent: false}
		if _, rmAllowed := stepArchivePrune(st, archiveprune.RemoveBackupAfterRun{Ok: true}); !rmAllowed {
			return true, reviewError(id + ": archive prune orphan backup removal refused")
		}
		_, err = fs.RemoveRegularFileIfExists(root, backup)
		if err != nil {
			_, _ = stepArchivePrune(st, archiveprune.RemoveBackupAfterRun{Ok: false})
		}
		return true, err
	default:
		return !archivepruneguards.KeepsRunStuck(dec, archivePruneGuardsParams), reviewError(backup + ": unexpected backup decision")
	}
}

func pruneCopyRunID(path string) (string, bool) {
	if filepath.Base(filepath.Dir(path)) != "reviews" {
		return "", false
	}
	base := filepath.Base(path)
	if !ValidReviewID(base) || base == "batches" {
		return "", false
	}
	return base, true
}
