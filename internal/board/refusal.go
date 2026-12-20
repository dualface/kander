package board

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/dualface/kander/v2/internal/statemachine/reviewconclusion"
	"github.com/dualface/kander/v2/internal/statemachine/reviewplan"
)

func refusalText(label, next string, parts ...string) string {
	text := label + ": " + strings.Join(parts, "; ")
	if next != "" {
		text += "\n" + next
	}
	return text
}

func reviewRefusal(label, next string, parts ...string) error {
	return reviewError(refusalText(label, next, parts...))
}

func quoted(s string) string {
	if s == "" {
		return `""`
	}
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
	if runes := []rune(s); len(runes) > refusalValueLimit {
		s = string(runes[:refusalValueLimit]) + "…"
	}
	return s
}

const refusalValueLimit = 96

var digestPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

func isDigest(s string) bool { return digestPattern.MatchString(s) }

func isTaskID(s string) bool {
	_, err := NormalizeTaskID(s)
	return err == nil
}

func shown(s string, valid func(string) bool) string {
	switch {
	case s == "":
		return `""`
	case valid(s):
		return s
	}
	return "<invalid>"
}

type refusalFact struct {
	name string
	ok   bool
}

func falseFacts(facts []refusalFact) []string {
	var names []string
	for _, f := range facts {
		if !f.ok {
			names = append(names, f.name)
		}
	}
	return names
}

func kernelRefusal(label, op string, facts []refusalFact, conditions []string) error {
	if names := falseFacts(facts); len(names) > 0 {
		return reviewRefusal(label, "", t("board.refusal_kernel_facts", op, strings.Join(names, ", ")))
	}
	if len(conditions) == 0 {
		conditions = []string{t("board.refusal_state_unknown")}
	}
	return reviewRefusal(label, "", t("board.refusal_kernel_state", op, strings.Join(conditions, ", ")))
}

func closeRefusal(planID, batchID string, at uint64, f reviewplan.Close, st reviewplan.State) error {
	var conditions []string
	if !st.Planned {
		conditions = append(conditions, t("board.refusal_state_unplanned", planID))
	}
	if at >= st.Count || at >= uint64(len(st.Closed)) {
		conditions = append(conditions, t("board.refusal_state_position", at, st.Count))
	} else if st.Closed[at] {
		conditions = append(conditions, t("board.refusal_state_closed", batchID))
	}
	return kernelRefusal("batch close refused", "close", []refusalFact{
		{"Revision", f.Revision}, {"ViewHash", f.ViewHash}, {"Conclusions", f.Conclusions}, {"Git", f.Git},
		{"Current", f.Current}, {"PreviousClosed", f.PreviousClosed}, {"Bound", f.Bound},
	}, conditions)
}

func createRefusal(planID string, ev reviewplan.Create) error {
	facts := []refusalFact{
		{"Chain", ev.Chain}, {"NoUnplannedRuns", ev.NoUnplannedRuns},
		{"MembersFree", ev.MembersFree}, {"GroupFree", ev.GroupFree},
	}
	if ev.Seal {
		facts = append(facts, refusalFact{"CoversAll", ev.CoversAll}, refusalFact{"GroupCovered", ev.GroupCovered})
	}
	var conditions []string
	if ev.Batches == 0 {
		conditions = append(conditions, t("board.refusal_state_unplanned", planID))
	}
	return kernelRefusal("review plan creation refused", "create", facts, conditions)
}

func sealRefusal(planID string, st reviewplan.State, ev reviewplan.Seal) error {
	var conditions []string
	if !st.Planned {
		conditions = append(conditions, t("board.refusal_state_unplanned", planID))
	}
	if st.Sealed {
		conditions = append(conditions, t("board.refusal_state_sealed", planID))
	}
	return kernelRefusal("plan extension refused", "seal", []refusalFact{
		{"AllAssigned", ev.AllAssigned}, {"NoDropOwed", ev.NoDropOwed}, {"GroupCovered", ev.GroupCovered},
	}, conditions)
}

func appendRefusal(planID string, st reviewplan.State, params reviewplan.Params, ev reviewplan.Append) error {
	var conditions []string
	if !st.Planned {
		conditions = append(conditions, t("board.refusal_state_unplanned", planID))
	}
	if st.Count >= uint64(params.MaxBatch) {
		conditions = append(conditions, t("board.refusal_state_limit", st.Count, params.MaxBatch))
	}
	if st.Sealed && (ev.Seal || !ev.Owed) {
		conditions = append(conditions, t("board.refusal_state_sealed", planID))
	}
	facts := []refusalFact{
		{"Binding", ev.Binding}, {"MembersActive", ev.MembersActive}, {"PreviousClosed", ev.PreviousClosed},
		{"Requirements", ev.Requirements},
	}
	if ev.Seal {
		facts = append(facts,
			refusalFact{"AllAssigned", ev.AllAssigned},
			refusalFact{"NoDropOwed", ev.NoDropOwed},
			refusalFact{"GroupCovered", ev.GroupCovered},
		)
	}
	return kernelRefusal("plan extension refused", "append", facts, conditions)
}

func admitRefusal(p ReviewPlan, st reviewplan.State, x ReviewPlanExtension, ev reviewplan.Admit) error {
	var parts []string
	if !ev.Cas {
		parts = append(parts, t("board.refusal_revision_plan", p.PlanID, x.ExpectedRevision, p.Revision))
	}
	sealed := st.Sealed && !(ev.OtherOp || ev.BatchOnly && ev.Owed)
	if sealed {
		parts = append(parts, t("board.refusal_plan_sealed", p.PlanID))
	}
	if !st.Planned {
		parts = append(parts, t("board.refusal_state_unplanned", p.PlanID))
	}
	if len(parts) == 0 {
		return kernelRefusal("plan extension refused", "admit", nil, nil)
	}
	next := ""
	if !ev.Cas {
		next = t("board.refusal_next_plan", p.PlanID)
	} else if sealed {
		next = t("board.refusal_next_sealed", p.PlanID)
	}
	return reviewRefusal("plan extension CAS/sealed conflict", next, parts...)
}

func planRevisionRefusal(label string, p ReviewPlan, expected uint64) error {
	return reviewRefusal(label, t("board.refusal_next_plan", p.PlanID), t("board.refusal_revision_plan", p.PlanID, expected, p.Revision))
}

func batchRevisionRefusal(label string, b ReviewBatch, expected uint64) error {
	return reviewRefusal(label, t("board.refusal_next_batch", b.BatchID), t("board.refusal_revision_batch", b.BatchID, expected, b.Revision))
}

func closeRequestRefusal(v ReviewBatchView, r ReviewCloseRequest) error {
	b := v.Batch
	hash := ReviewViewDigest(v)
	facts := reviewconclusion.CloseRequest{Batch: r.BatchID == b.BatchID, Revision: r.ExpectedRevision == b.Revision,
		View: r.ViewHash == hash, Author: strings.TrimSpace(r.Author) != ""}
	if allowsReviewConclusion(facts) {
		return nil
	}
	var parts []string
	if !facts.Batch {
		parts = append(parts, t("board.refusal_close_batch_id", shown(r.BatchID, ValidReviewID), b.BatchID))
	}
	if !facts.Revision {
		parts = append(parts, t("board.refusal_revision_batch", b.BatchID, r.ExpectedRevision, b.Revision))
	}
	if !facts.View {
		parts = append(parts, t("board.refusal_view_hash", shown(r.ViewHash, isDigest), hash))
	}
	if len(parts) > 0 {
		return reviewRefusal("close target/revision/view CAS", t("board.refusal_next_close", b.BatchID), parts...)
	}
	return reviewRefusal("close author required", "", t("board.refusal_author_required"))
}

func advanceRefusal(a ReviewAdvance, b ReviewBatch) error {
	var parts []string
	if a.PreviousTarget != b.TargetCommit {
		parts = append(parts, t("board.refusal_previous_target", shown(a.PreviousTarget, validCommit), b.BatchID, b.TargetCommit))
	}
	if a.Target == a.PreviousTarget {
		parts = append(parts, t("board.refusal_target_same", shown(a.Target, validCommit)))
	}
	if !validCommit(a.Target) {
		parts = append(parts, t("board.refusal_target_not_commit", shown(a.Target, validCommit)))
	}
	if strings.TrimSpace(a.Reason) == "" {
		parts = append(parts, t("board.refusal_reason_required"))
	}
	return reviewRefusal(advanceLabel(a.PreviousTarget != b.TargetCommit), t("board.refusal_next_advance", b.BatchID), parts...)
}

func advanceLabel(cas bool) string {
	if cas {
		return "batch target CAS conflict"
	}
	return "batch target invalid"
}

func runAdvanceRefusal(b ReviewBatch, commit string, a *ReviewAdvance) error {
	var parts []string
	switch {
	case a == nil:
		parts = append(parts, t("board.refusal_advance_missing", b.BatchID, b.TargetCommit, commit))
	default:
		if a.PreviousTarget != b.TargetCommit {
			parts = append(parts, t("board.refusal_previous_target", shown(a.PreviousTarget, validCommit), b.BatchID, b.TargetCommit))
		}
		if a.Target != commit {
			parts = append(parts, t("board.refusal_advance_target", shown(a.Target, validCommit), commit))
		}
		if strings.TrimSpace(a.Reason) == "" {
			parts = append(parts, t("board.refusal_reason_required"))
		}
	}
	return reviewRefusal(advanceLabel(a == nil || a.PreviousTarget != b.TargetCommit), t("board.refusal_next_advance", b.BatchID), parts...)
}

func cycleList(cycles map[string]string, ids []string) string {
	pairs := make([]string, 0, len(ids))
	for _, id := range ids {
		pairs = append(pairs, id+"="+quoted(cycles[id]))
	}
	return strings.Join(pairs, ", ")
}

func rebindRefusal(changed, requested map[string]string) error {
	var missing, extra, differs []string
	for _, id := range slices.Sorted(maps.Keys(changed)) {
		if got, ok := requested[id]; !ok {
			missing = append(missing, id)
		} else if got != changed[id] {
			differs = append(differs, fmt.Sprintf("%s: %s, %s", id, shown(got, isDigest), quoted(changed[id])))
		}
	}
	for _, id := range slices.Sorted(maps.Keys(requested)) {
		if _, ok := changed[id]; !ok {
			extra = append(extra, shown(id, isTaskID))
		}
	}
	var parts []string
	if len(missing) > 0 {
		parts = append(parts, t("board.refusal_rebind_missing", cycleList(changed, missing)))
	}
	if len(extra) > 0 {
		parts = append(parts, t("board.refusal_rebind_extra", strings.Join(extra, ", ")))
	}
	if len(differs) > 0 {
		parts = append(parts, t("board.refusal_rebind_differs", strings.Join(differs, "; ")))
	}
	if len(parts) == 0 {
		return kernelRefusal("cycle rebind CAS requires exactly all changed members", "rebind", nil, nil)
	}
	next := t("board.refusal_next_rebind")
	if len(changed) == 0 {
		next = t("board.refusal_next_rebind_none")
	}
	return reviewRefusal("cycle rebind CAS requires exactly all changed members", next, parts...)
}

func dispositionRefusal(d ReviewDisposition, last string) error {
	return reviewRefusal("disposition predecessor CAS conflict", t("board.refusal_next_disposition"),
		t("board.refusal_disposition_ref", d.RunID, d.FindingID, d.TaskID, shown(d.PreviousRecordID, ValidReviewID), quoted(last)))
}

func memberStateRefusal(id, state string) error {
	next := ""
	if state == "backlog" || state == "todo" {
		next = t("board.refusal_member_wait", id)
	}
	return reviewRefusal(id+": working/review", next, t("board.refusal_member_state", id, state))
}

func staleTaskError(id string, expectedRevision, revision uint64, expectedState, state string) error {
	var parts []string
	if expectedRevision != revision {
		parts = append(parts, t("board.refusal_task_revision", expectedRevision, revision, id))
	}
	if expectedState != "" {
		parts = append(parts, t("board.refusal_task_state", expectedState, state))
	}
	if len(parts) == 0 {
		return kanbanError("board.transaction_conflict", id)
	}
	return kanbanError("board.transaction_conflict", id+": "+strings.Join(parts, "; "))
}

func moveConflictError(entry Entry, s Snapshot, options MoveOptions) error {
	var parts []string
	if options.ExpectedRevision != nil && s.Revision != *options.ExpectedRevision {
		parts = append(parts, t("board.refusal_task_revision", *options.ExpectedRevision, s.Revision, entry.TaskID))
	}
	if entry.Version != nil && s.Revision != entry.Version.revision && (options.ExpectedRevision == nil || entry.Version.revision != *options.ExpectedRevision) {
		parts = append(parts, t("board.refusal_task_revision", entry.Version.revision, s.Revision, entry.TaskID))
	}
	if s.Entry.State != entry.State {
		parts = append(parts, t("board.refusal_task_state", entry.State, s.Entry.State))
	}
	if len(parts) == 0 {
		return kanbanError("board.transaction_conflict", entry.TaskID)
	}
	return kanbanError("board.transaction_conflict", entry.TaskID+": "+strings.Join(parts, "; "))
}
