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

func archivePruneRunInitialState(receiptExists, hasLiveReferrer bool) archiveprune.State {
	st, _ := stepArchivePrune(archiveprune.Initial(archivePruneParams), archiveprune.WritePruneReceipt{
		TxPending:       false,
		HasReceipt:      receiptExists,
		HasLiveReferrer: hasLiveReferrer,
	})
	return st
}

func archivePruneCanClearIntent(round archiveprune.State, runStates map[string]archiveprune.State, hasFailures bool) bool {
	end := archiveprune.State{
		IntentPresent:       round.IntentPresent,
		PruneReceiptWritten: round.PruneReceiptWritten,
		HadReceipt:          round.HadReceipt,
		Receipt:             archiveprune.ReceiptSlotAbsent,
		CopiesPresent:       false,
		RunPresent:          false,
		HasLiveReferrer:     false,
		Stuck:               false,
		HadFailure:          hasFailures || round.HadFailure,
	}
	for _, st := range runStates {
		if st.CopiesPresent {
			end.CopiesPresent = true
		}
		if st.RunPresent {
			end.RunPresent = true
		}
		if st.HasLiveReferrer {
			end.HasLiveReferrer = true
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

type pruneInitialScope struct {
	runs    map[string]bool
	batches map[string]bool
	plans   map[string]bool
}

func backupAndRemoveCompactionReceipt(root, id string, hasLiveReferrer bool) (st archiveprune.State, removed *removedCompactionReceipt, err error) {
	path := compactionReceiptPath(root, id)
	data, exists, e := readReceiptFile(root, path)
	st = archivePruneRunInitialState(exists, hasLiveReferrer)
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

// replanPruneKeepingStuck recomputes the remaining prune plan after one or
// more runs or batches become stuck mid-round, strictly shrinking within the
// initial prepared scope (never admitting newly-unlocked runs that skipped
// pre-deletion phases), withdraws all dependent batches/plans/taskPlans/
// exclusions, marks withdrawn runs stuck in kernel state, and restores primary
// compaction receipts for any newly kept runs.
func replanPruneKeepingStuck(root string, plan **prunePlan, report *PruneReport, scope pruneInitialScope, stuckRuns, stuckBatches map[string]bool, removedReceipts map[string]removedCompactionReceipt, runStates map[string]archiveprune.State, removedRuns map[string]bool, failures *[]error) error {
	if err := (*plan).runLocks.close(); err != nil {
		return err
	}
	var replanned PruneReport
	next, err := planPrune(root, &replanned, stuckRuns, stuckBatches, &scope)
	if err != nil {
		return err
	}
	for _, id := range sortedKeys(stuckRuns) {
		if !archivePruneStuckReadAllowed(true, next.readRuns[id]) {
			_ = next.runLocks.close()
			return reviewError(id + ": unreadable run after mid-round replan")
		}
	}
	*plan = next
	report.Warnings = replanned.Warnings
	for _, id := range sortedKeys(runStates) {
		if next.runs[id] || removedRuns[id] {
			continue
		}
		if st := runStates[id]; !st.Stuck {
			if marked, ok := stepArchivePrune(st, archiveprune.MarkStuckReplan{}); ok {
				runStates[id] = marked
			}
		}
	}
	restoreUnplannedCompactionReceipts(root, next, removedReceipts, runStates, failures)
	return nil
}

func restoreUnplannedCompactionReceipts(root string, plan *prunePlan, removedReceipts map[string]removedCompactionReceipt, runStates map[string]archiveprune.State, failures *[]error) {
	for _, id := range sortedKeys(removedReceipts) {
		if plan.runs[id] {
			continue
		}
		r := removedReceipts[id]
		// The backup stays until the primary receipt is back, so a reader always finds one.
		st, e := restoreKeptCompactionReceipt(root, id, runStates[id], r.data)
		runStates[id] = st
		if e != nil {
			*failures = append(*failures, e)
		} else {
			delete(removedReceipts, id)
		}
	}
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
		st := archiveprune.State{IntentPresent: true, PruneReceiptWritten: true, HadReceipt: true, Receipt: archiveprune.ReceiptSlotBackupOnly, CopiesPresent: true, RunPresent: true}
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
		st := archiveprune.State{IntentPresent: true, PruneReceiptWritten: true, HadReceipt: true, Receipt: archiveprune.ReceiptSlotBoth, CopiesPresent: true, RunPresent: true}
		if _, rmAllowed := stepArchivePrune(st, archiveprune.RemoveBackupForKept{Ok: true}); !rmAllowed {
			return false, reviewError(id + ": archive prune redundant backup removal refused")
		}
		_, err = fs.RemoveRegularFileIfExists(root, backup)
		if err != nil {
			_, _ = stepArchivePrune(st, archiveprune.RemoveBackupForKept{Ok: false})
		}
		return false, err
	case archivepruneguards.BackupActionRemoveOrphanBackup:
		st := archiveprune.State{IntentPresent: true, PruneReceiptWritten: true, HadReceipt: true, Receipt: archiveprune.ReceiptSlotBackupOnly, CopiesPresent: false, RunPresent: false}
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

func pruneCopyBatchID(path string) (string, bool) {
	if filepath.Base(filepath.Dir(path)) != "batches" || filepath.Base(filepath.Dir(filepath.Dir(path))) != "reviews" {
		return "", false
	}
	base := filepath.Base(path)
	if !ValidReviewID(base) {
		return "", false
	}
	return base, true
}

// runHasLiveReferrer projects whether any unremoved on-disk run currently
// references targetID through PreviousRunID.
func runHasLiveReferrer(plan *prunePlan, removed map[string]bool, targetID string) bool {
	for id, prev := range plan.runPrev {
		if !removed[id] && prev == targetID {
			return true
		}
	}
	return false
}

func remainingUnremovedPruneRuns(plan *prunePlan, removed map[string]bool) []string {
	var rem []string
	for _, id := range sortedKeys(plan.runs) {
		if !removed[id] {
			rem = append(rem, id)
		}
	}
	return rem
}

// removePruneRunsWithKernel removes planned control-side run directories in
// kernel-authorized order: each candidate's live PreviousRunID referrer fact is
// projected into the generated ArchivePrune kernel, which refuses RemoveRun
// while any referencing successor remains on disk and authorizes removal only
// after ClearReferrer observes all referencing successors gone.
func removePruneRunsWithKernel(
	root string,
	plan **prunePlan,
	report *PruneReport,
	scope pruneInitialScope,
	stuck, stuckBatches map[string]bool,
	removedReceipts map[string]removedCompactionReceipt,
	runStates map[string]archiveprune.State,
	removedRuns map[string]bool,
	failures *[]error,
	remove func(path string, tree bool) error,
) error {
	for _, id := range sortedKeys((*plan).runs) {
		st, ok := runStates[id]
		if !ok {
			stuck[id] = true
			*failures = append(*failures, reviewError(id+": archive prune missing prepared run state"))
			if e := replanPruneKeepingStuck(root, plan, report, scope, stuck, stuckBatches, removedReceipts, runStates, removedRuns, failures); e != nil {
				return e
			}
			continue
		}
		if st.CopiesPresent {
			st, _ = stepArchivePrune(st, archiveprune.RemoveCopies{Ok: true})
			runStates[id] = st
		}
	}
	review := func(parts ...string) string {
		return control(root, append([]string{"groups", reviewControlGroup}, parts...)...)
	}
	for {
		progressed := false
		for _, id := range sortedKeys((*plan).runs) {
			if removedRuns[id] {
				continue
			}
			st, ok := runStates[id]
			if !ok {
				stuck[id] = true
				*failures = append(*failures, reviewError(id+": archive prune missing prepared run state"))
				if e := replanPruneKeepingStuck(root, plan, report, scope, stuck, stuckBatches, removedReceipts, runStates, removedRuns, failures); e != nil {
					return e
				}
				progressed = true
				break
			}
			liveRef := runHasLiveReferrer(*plan, removedRuns, id)
			if st.HasLiveReferrer && !liveRef {
				if cleared, ok := stepArchivePrune(st, archiveprune.ClearReferrer{}); ok {
					st = cleared
					runStates[id] = st
				}
			}
			nextRun, allowed := stepArchivePrune(st, archiveprune.RemoveRun{HasLiveReferrer: liveRef, Ok: true})
			if !allowed {
				if archiveprune.BlockedByReferrer(st, archivePruneParams) {
					continue
				}
				runStates[id] = st
				stuck[id] = true
				*failures = append(*failures, reviewError(id+": archive prune run removal refused"))
				if e := replanPruneKeepingStuck(root, plan, report, scope, stuck, stuckBatches, removedReceipts, runStates, removedRuns, failures); e != nil {
					return e
				}
				progressed = true
				break
			}
			if remove(review("runs", id), true) != nil {
				st, _ = stepArchivePrune(st, archiveprune.RemoveRun{HasLiveReferrer: liveRef, Ok: false})
				runStates[id] = st
				stuck[id] = true
				// Withdraw this run's predecessors, parent batch/plan, and restore
				// primary compaction receipts immediately before removing any other run.
				if e := replanPruneKeepingStuck(root, plan, report, scope, stuck, stuckBatches, removedReceipts, runStates, removedRuns, failures); e != nil {
					return e
				}
				progressed = true
				break
			}
			st = nextRun
			removedRuns[id] = true
			if nextBkp, bkpAllowed := stepArchivePrune(st, archiveprune.RemoveBackupAfterRun{Ok: true}); bkpAllowed {
				if _, e := fs.RemoveRegularFileIfExists(root, compactionBackupPath(root, id)); e != nil {
					st, _ = stepArchivePrune(st, archiveprune.RemoveBackupAfterRun{Ok: false})
					*failures = append(*failures, e)
				} else {
					st = nextBkp
				}
			}
			runStates[id] = st
			progressed = true
		}
		if !progressed {
			if unremoved := remainingUnremovedPruneRuns(*plan, removedRuns); len(unremoved) > 0 {
				for _, cid := range unremoved {
					stuck[cid] = true
					*failures = append(*failures, reviewError(cid+": cyclic or live predecessor dependency prevents safe run removal"))
				}
				if e := replanPruneKeepingStuck(root, plan, report, scope, stuck, stuckBatches, removedReceipts, runStates, removedRuns, failures); e != nil {
					return e
				}
			}
			break
		}
	}
	return nil
}
