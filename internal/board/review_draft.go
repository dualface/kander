package board

import "github.com/dualface/kander/v2/internal/statemachine/reviewdisposition"

func (f ReviewFindings) Items() []ReviewFinding { return f.all() }

func TaskCycle(taskID, text string) string {
	return planCycle(Snapshot{Entry: Entry{TaskID: taskID}, Text: text})
}

func ValidateDispositionDraft(d ReviewDisposition, run ReviewRun, item ReviewFinding, a ReviewAssignment, last string) error {
	if err := validateDisposition(d, run, item, a); err != nil {
		return err
	}
	event := recordEvent(d, mustFix(item.Tier), securityReviewRole(run.Role), reviewdisposition.DupNone, chainRef(d.PreviousRecordID, last))
	if _, ok := stepPair(pairState(a, d.FindingID, d.TaskID, last != ""), event); !ok {
		return dispositionRefusal(d, last)
	}
	return newWaiverShape(d.Waiver)
}

func newWaiverShape(w *ReviewWaiver) error {
	if w != nil && (w.Policy != "accepted-risk" || w.SentAt != "" || w.TimeoutAt != "") {
		return reviewError("new waivers require accepted-risk and omit legacy timestamps")
	}
	return nil
}
