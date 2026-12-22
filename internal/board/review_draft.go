package board

import "github.com/dualface/kander/v2/internal/statemachine/reviewdisposition"

func (f ReviewFindings) Items() []ReviewFinding { return f.all() }

func TaskCycle(taskID, text string) string {
	return planCycle(Snapshot{Entry: Entry{TaskID: taskID}, Text: text})
}

func DispositionDraftProblems(d ReviewDisposition, run ReviewRun, item ReviewFinding, a ReviewAssignment, last string) []error {
	known := item.ID != "" && item.ID == d.FindingID
	if !known {
		a.Items = map[string][]string{d.FindingID: {d.TaskID}}
	}
	pair := pairState(a, d.FindingID, d.TaskID, last != "")
	event := func(gate, security bool) reviewdisposition.Event {
		return recordEvent(d, gate, security, reviewdisposition.DupNone, chainRef(d.PreviousRecordID, last))
	}
	problems := judgmentProblems(d, mustFix(item.Tier), securityReviewRole(run.Role), func(status reviewdisposition.Status, gate, security bool) bool {
		return submitAllowed(pair, event(gate, security), status) || !known && submitAllowed(pair, event(!gate, security), status)
	})
	if err := newWaiverShape(d.Waiver); err != nil {
		problems = append(problems, err)
	}
	if len(problems) > 0 || !known {
		return problems
	}
	if err := validateDisposition(d, run, item, a); err != nil {
		return []error{err}
	}
	if _, ok := stepPair(pair, event(mustFix(item.Tier), securityReviewRole(run.Role))); !ok {
		return []error{dispositionRefusal(d, last)}
	}
	return nil
}

func newWaiverShape(w *ReviewWaiver) error {
	if w != nil && (w.Policy != "accepted-risk" || w.SentAt != "" || w.TimeoutAt != "") {
		return reviewError("new waivers require accepted-risk and omit legacy timestamps")
	}
	return nil
}
