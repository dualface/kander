package board

import "github.com/dualface/kander/v2/internal/statemachine/reviewcompaction"

var (
	reviewCompactionParams   reviewcompaction.Params
	reviewCompactionStepFunc = reviewcompaction.Step
)

func stepReviewCompaction(s reviewcompaction.State, e reviewcompaction.Event) (reviewcompaction.State, bool) {
	return reviewCompactionStepFunc(s, e, reviewCompactionParams)
}

func compactionPreflightAllowed(olderThanPositive, txPending bool) bool {
	return olderThanPositive && !txPending
}

func compactionValidateReceipt(schemaOk, runMatch, tasksSortedNonEmpty, tasksEqualRun, filesValid bool) bool {
	return schemaOk && runMatch && tasksSortedNonEmpty && tasksEqualRun && filesValid
}

func compactionBaseAndSuccessorOK(st reviewcompaction.State) bool {
	return reviewcompaction.IsEligible(st, reviewCompactionParams)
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
	if reviewcompaction.IsProtectiveOnly(st, reviewCompactionParams) {
		return true
	}
	return reviewcompaction.IsEligible(st, reviewCompactionParams) && (!runLock || !removal)
}
