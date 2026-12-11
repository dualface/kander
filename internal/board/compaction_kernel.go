package board

import (
	"strings"

	"github.com/dualface/kander/v2/internal/statemachine/compactionguards"
	"github.com/dualface/kander/v2/internal/statemachine/reviewcompaction"
)

// Review-run compaction eligibility, predecessor/lock gating, receipt read
// fallback, receipt validation, and three-cut crash recovery are decided by
// the generated kernels in internal/statemachine/reviewcompaction and
// internal/statemachine/compactionguards
// (formal/KanderFormal/Machines/ReviewCompaction.lean and
// CompactionGuards.lean).

var (
	reviewCompactionParams reviewcompaction.Params
	compactionGuardsParams compactionguards.Params

	// Test hooks allow refinement and guard negative-control tests to observe
	// or wrap production kernel transitions without duplicating shell logic.
	reviewCompactionStepFunc = reviewcompaction.Step
	compactionGuardsStepFunc = compactionguards.Step
)

func stepReviewCompaction(s reviewcompaction.State, e reviewcompaction.Event) (reviewcompaction.State, bool) {
	return reviewCompactionStepFunc(s, e, reviewCompactionParams)
}

func stepCompactionGuards(e compactionguards.Event) (compactionguards.State, bool) {
	return compactionGuardsStepFunc(compactionguards.Initial(compactionGuardsParams), e, compactionGuardsParams)
}

func compactionPreflightAllowed(olderThanPositive, txPending bool) bool {
	_, ok := stepCompactionGuards(compactionguards.CompactionPreflight{
		OlderThanPositive: olderThanPositive,
		TxPending:         txPending,
	})
	return ok
}

func compactionReadFallbackDecision(primaryErr, primaryExists, backupExists bool) compactionguards.State {
	st, _ := stepCompactionGuards(compactionguards.ReadReceiptFallback{
		PrimaryErr:    primaryErr,
		PrimaryExists: primaryExists,
		BackupExists:  backupExists,
	})
	return st
}

func compactionValidateReceipt(schemaOk, runMatch, tasksSortedNonEmpty, tasksEqualRun, filesValid bool) bool {
	_, ok := stepCompactionGuards(compactionguards.ValidateReceipt{
		SchemaOk:            schemaOk,
		RunMatch:            runMatch,
		TasksSortedNonEmpty: tasksSortedNonEmpty,
		TasksEqualRun:       tasksEqualRun,
		FilesValid:          filesValid,
	})
	return ok
}

// compactionBaseAndSuccessorOK reports whether st holds all six base
// compaction conditions plus CondSuccessor. Predecessor closure propagation
// and candidate admission in planCompaction read this directly from the kernel
// state rather than a shadow Go map.
func compactionBaseAndSuccessorOK(st reviewcompaction.State) bool {
	return st.BaseEvaluated &&
		st.CondRunFinal && st.CondPublished && st.CondBatchClosed &&
		st.CondMembersFinal && st.CondGroupSettled && st.CondRetention &&
		st.CondSuccessor
}

// projectCompactionDiskProgress projects persisted on-disk compaction progress
// (receipt presence and remaining card-copy vs control targets) onto the
// restarted kernel state, matching Lean's ReviewCompaction.restartRound across
// all three crash cuts (receipts, copies, control).
func projectCompactionDiskProgress(st reviewcompaction.State, receiptPresent bool, targets []compactionTarget) reviewcompaction.State {
	if !receiptPresent {
		return st
	}
	hasCopies, hasControl := false, false
	for _, target := range targets {
		if strings.HasPrefix(target.location, compactedCardPre) {
			hasCopies = true
		} else {
			hasControl = true
		}
	}
	st.ReceiptWritten = true
	st.CopiesRemoved = !hasCopies
	st.ControlRemoved = !hasCopies && !hasControl
	return st
}

// CompactionSkippedProtectiveOnly reports whether conditions is a non-empty
// subset of the protective compaction conditions ({1, 2, 3, 7, 9}), using the
// generated reviewcompaction.IsProtectiveOnly query. Unknown conditions fail
// closed (return false).
func CompactionSkippedProtectiveOnly(conditions []CompactionCondition) bool {
	if len(conditions) == 0 {
		return false
	}
	runFinal, published, batchClosed := true, true, true
	membersFinal, groupSettled, retention := true, true, true
	runLock, successor, removal := true, true, true
	for _, c := range conditions {
		switch c {
		case CompactionRunFinal:
			runFinal = false
		case CompactionPublished:
			published = false
		case CompactionBatchClosed:
			batchClosed = false
		case CompactionMembersFinal:
			membersFinal = false
		case CompactionGroupSettled:
			groupSettled = false
		case CompactionRetention:
			retention = false
		case CompactionRunLock:
			runLock = false
		case CompactionSuccessor:
			successor = false
		case CompactionRemoval:
			removal = false
		default:
			return false
		}
	}
	st, ok := stepReviewCompaction(reviewcompaction.Initial(reviewCompactionParams), reviewcompaction.EvalBase{
		RunFinal:     runFinal,
		Published:    published,
		BatchClosed:  batchClosed,
		MembersFinal: membersFinal,
		GroupSettled: groupSettled,
		Retention:    retention,
	})
	if !ok {
		return false
	}
	if !successor {
		st, _ = stepReviewCompaction(st, reviewcompaction.MarkSuccessorUnsettled{})
	}
	if next, checked := stepReviewCompaction(st, reviewcompaction.CheckLockAndTargets{
		LockFree:     runLock,
		TargetsValid: removal,
	}); checked {
		st = next
	}
	return reviewcompaction.IsProtectiveOnly(st, reviewCompactionParams)
}
