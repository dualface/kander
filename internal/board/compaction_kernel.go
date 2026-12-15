package board

import (
	"github.com/dualface/kander/v2/internal/statemachine/compactionguards"
	"github.com/dualface/kander/v2/internal/statemachine/reviewcompaction"
)

var (
	reviewCompactionParams   reviewcompaction.Params
	compactionGuardsParams   compactionguards.Params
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

func compactionBaseAndSuccessorOK(st reviewcompaction.State) bool {
	return st.BaseEvaluated &&
		st.CondRunFinal && st.CondPublished && st.CondBatchClosed &&
		st.CondMembersFinal && st.CondGroupSettled && st.CondRetention &&
		st.CondSuccessor
}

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
