package board

import (
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/testassert"
)

func owedCommit(n int) string { return strings.Repeat(string(rune('a'+n)), 40) }

func owedPlan(t *testing.T, root string, ids ...string) ReviewPlan {
	t.Helper()
	a, b, c := owedCommit(0), owedCommit(1), owedCommit(2)
	p := ReviewPlan{Schema: 1, Sealed: true, PlanID: "plan-" + ids[0], Author: "coordinator", Basis: "fixture", CWD: "/repo", ReportLanguage: "en", TaskIDs: ids, Batches: []ReviewPlanBatch{{BatchID: "batch", TaskIDs: ids, Base: a, TargetCommit: b, Requirements: archiveRequirements()}, {BatchID: "second", PreviousBatchID: "batch", TaskIDs: ids, Base: b, TargetCommit: c, Requirements: archiveRequirements()}}}
	testassert.NoErr(t, CreateReviewPlan(root, p))

	run := gateRun(t, root, archiveInput(ids, "first-"+ids[0], "PMQA"), emptyFindings())
	assignGate(t, root, run, map[string][]string{})
	testassert.NoErr(t, testassert.ErrOf(deadEndClose(t, root, "batch", map[string]ReviewRoleConclusion{"PMQA": passRole(run)}, nil)))

	return readOwedPlan(t, root, p.PlanID)
}

func readOwedPlan(t *testing.T, root, id string) ReviewPlan {
	t.Helper()
	p, err := ReadReviewPlan(root, id)
	testassert.NoErr(t, err)

	return p
}

func extendOwed(t *testing.T, root string, p ReviewPlan, x ReviewPlanExtension) ReviewPlan {
	t.Helper()
	testassert.NoErr(t, tryExtendOwed(root, p, x))

	return readOwedPlan(t, root, p.PlanID)
}

func tryExtendOwed(root string, p ReviewPlan, x ReviewPlanExtension) error {
	x.PlanID, x.ExpectedRevision, x.Author, x.Basis = p.PlanID, p.Revision, "coordinator", "fixture"
	return ExtendReviewPlan(root, x)
}

func droppedOwed(t *testing.T, root string, ids ...string) ReviewPlan {
	t.Helper()
	return extendOwed(t, root, owedPlan(t, root, ids...), ReviewPlanExtension{DropBatches: []string{"second"}})
}

func owedBatch(p ReviewPlan, id string, requirements map[string]string, ids ...string) ReviewPlanBatch {
	last := p.Batches[len(p.Batches)-1]
	return ReviewPlanBatch{BatchID: id, PreviousBatchID: last.BatchID, TaskIDs: ids, Base: last.TargetCommit, TargetCommit: owedCommit(5), Requirements: requirements}
}

func closeOwedBatch(t *testing.T, root string, b ReviewPlanBatch) {
	t.Helper()
	in := archiveInput(b.TaskIDs, b.BatchID+"-run", "PMQA")
	in.BatchID, in.Base, in.Commit = b.BatchID, b.Base, b.TargetCommit
	run := gateRun(t, root, in, emptyFindings())
	assignGate(t, root, run, map[string][]string{})
	testassert.NoErr(t, testassert.ErrOf(deadEndClose(t, root, b.BatchID, map[string]ReviewRoleConclusion{"PMQA": passRole(run)}, nil)))
}

func historyDecision(t *testing.T, root string, p ReviewPlan) string {
	t.Helper()
	var history struct {
		Previous   ReviewPlan          `json:"previous"`
		Request    ReviewPlanExtension `json:"request"`
		RecordedAt string              `json:"recorded_at"`
	}
	err := WithTransaction(root, reviewScope(nil, true), func(tx *Transaction) error {
		_, e := readReviewJSON(tx, "plan-history/"+p.PlanID+"/"+strconv.FormatUint(p.Revision, 10)+".json", &history)
		return e
	})
	testassert.NoErr(t, err)

	return history.Request.Decision
}

func TestSealRefusesADroppedRequiredBatch(t *testing.T) {
	t.Parallel()
	root := memBoard(t)
	id := gateCard(t, root, "seal-refused")
	p := droppedOwed(t, root, id)
	err := tryExtendOwed(root, p, ReviewPlanExtension{Seal: true})
	testassert.False(t, err == nil || !strings.Contains(err.Error(), id+"/PMQA") || !strings.Contains(err.Error(), "release_obligation"), "seal after a drop: %v", err)
}

func TestDoneRefusesADroppedRequiredBatch(t *testing.T) {
	t.Parallel()
	root := memBoard(t)
	id := gateCard(t, root, "done-refused")
	droppedOwed(t, root, id)
	err := deadEndDone(t, root, id)
	testassert.False(t, err == nil || !strings.Contains(err.Error(), "dropped-review:"+id+"/PMQA") || !strings.Contains(err.Error(), "extend-plan"), "done after a drop: %v", err)

	progress, err := ReviewTaskProgress(root, id)
	testassert.False(t, err != nil || !slices.Contains(progress.Pending, "dropped-review:"+id+"/PMQA"), "%+v %v", progress, err)
	testassert.True(t, slices.ContainsFunc(progress.NextActions, func(a ReviewNextAction) bool {
		return a.Action == "append-required-batch" && a.TaskID == id && a.Role == "PMQA"
	}), "%+v", progress.NextActions)
}

func TestSealAcceptsAPlannedBatchThatRequiresTheRole(t *testing.T) {
	t.Parallel()
	root := memBoard(t)
	id := gateCard(t, root, "seal-planned")
	p := droppedOwed(t, root, id)
	b := owedBatch(p, "again", archiveRequirements(), id)
	p = extendOwed(t, root, p, ReviewPlanExtension{Batch: &b})
	if p = extendOwed(t, root, p, ReviewPlanExtension{Seal: true}); !p.Sealed {
		t.Fatal("not sealed")
	}
	testassert.ErrContains(t, deadEndDone(t, root, id), "dropped-review:"+id+"/PMQA", "a planned batch discharged the obligation")
}

func TestBatchAndSealInOneRequestDischargeTheObligation(t *testing.T) {
	t.Parallel()
	root := memBoard(t)
	id := gateCard(t, root, "seal-together")
	p := droppedOwed(t, root, id)
	b := owedBatch(p, "again", archiveRequirements(), id)
	extendOwed(t, root, p, ReviewPlanExtension{Batch: &b, Seal: true})
	closeOwedBatch(t, root, b)
	testassert.NoErr(t, deadEndDone(t, root, id))
}

func TestNABatchDoesNotDischargeADroppedBatch(t *testing.T) {
	t.Parallel()
	root := memBoard(t)
	id := gateCard(t, root, "drop-na")
	p := droppedOwed(t, root, id)
	b := owedBatch(p, "na", noReviewRequirements(), id)
	testassert.Err(t, tryExtendOwed(root, p, ReviewPlanExtension{Batch: &b, Seal: true}), "an N/A batch sealed over a dropped requirement")

	p = extendOwed(t, root, p, ReviewPlanExtension{Batch: &b})
	testassert.NoErr(t, testassert.ErrOf(deadEndClose(t, root, "na", map[string]ReviewRoleConclusion{}, nil)))
	testassert.Err(t, tryExtendOwed(root, p, ReviewPlanExtension{Seal: true}), "a closed N/A batch sealed over a dropped requirement")
}

func TestDropDecisionLeavesNoObligation(t *testing.T) {
	t.Parallel()
	root := memBoard(t)
	id := gateCard(t, root, "drop-decided")
	p := extendOwed(t, root, owedPlan(t, root, id), ReviewPlanExtension{DropBatches: []string{"second"}, Decision: "  user-decision-1 "})
	testassert.Eq(t, len(p.DropObligations), 0, "%+v", p.DropObligations)

	if got := historyDecision(t, root, p); got != "user-decision-1" {
		t.Fatalf("history %q", got)
	}
	extendOwed(t, root, p, ReviewPlanExtension{Seal: true})
	testassert.NoErr(t, deadEndDone(t, root, id))
}

func TestReleaseObligationNeedsADecisionAndWorksOnASealedPlan(t *testing.T) {
	t.Parallel()
	root := memBoard(t)
	id := gateCard(t, root, "release")
	p := droppedOwed(t, root, id)
	b := owedBatch(p, "again", archiveRequirements(), id)
	p = extendOwed(t, root, p, ReviewPlanExtension{Batch: &b, Seal: true})
	release := &ReviewObligationRelease{Kind: releaseDropped, TaskIDs: []string{id}}
	for _, decision := range []string{"", " \t\n"} {
		testassert.ErrContains(t, tryExtendOwed(root, p, ReviewPlanExtension{ReleaseObligation: release, Decision: decision}), "decision", "blank decision %q", decision)
	}
	p = extendOwed(t, root, p, ReviewPlanExtension{ReleaseObligation: release, Decision: "user-decision-2"})
	testassert.False(t, len(p.DropObligations) != 0 || !p.Sealed, "%+v", p)

	if got := historyDecision(t, root, p); got != "user-decision-2" {
		t.Fatalf("history %q", got)
	}
	testassert.Err(t, tryExtendOwed(root, p, ReviewPlanExtension{ReleaseObligation: release, Decision: "again"}), "a release with nothing to release passed")
}

func TestBlankDropDecisionKeepsTheObligation(t *testing.T) {
	t.Parallel()
	root := memBoard(t)
	id := gateCard(t, root, "drop-blank")
	p := extendOwed(t, root, owedPlan(t, root, id), ReviewPlanExtension{DropBatches: []string{"second"}, Decision: "   "})
	testassert.Eq(t, len(p.DropObligations), 1, "%+v", p.DropObligations)
}

func TestDecisionBelongsToADropOrARelease(t *testing.T) {
	t.Parallel()
	root := memBoard(t)
	id := gateCard(t, root, "decision-alone")
	p := droppedOwed(t, root, id)
	testassert.ErrContains(t, tryExtendOwed(root, p, ReviewPlanExtension{Seal: true, Decision: "user-decision"}), "decision")
}

func TestDropDecisionKeepsTheBatchANewCycleOwes(t *testing.T) {
	t.Parallel()
	root := memBoard(t)
	id := gateCard(t, root, "drop-cycle")
	a, b, c := owedCommit(0), owedCommit(1), owedCommit(2)
	p := ReviewPlan{Schema: 1, Sealed: true, PlanID: "plan-drop-cycle", Author: "coordinator", Basis: "fixture", CWD: "/repo", ReportLanguage: "en", TaskIDs: []string{id}, Batches: []ReviewPlanBatch{{BatchID: "old", TaskIDs: []string{id}, Base: a, TargetCommit: b, Requirements: noReviewRequirements()}, {BatchID: "open", PreviousBatchID: "old", TaskIDs: []string{id}, Base: b, TargetCommit: c, Requirements: archiveRequirements()}}}
	testassert.NoErr(t, CreateReviewPlan(root, p))
	testassert.NoErr(t, testassert.ErrOf(deadEndClose(t, root, "old", map[string]ReviewRoleConclusion{}, nil)))

	deadEndReclaim(t, root, id)
	rebound := deadEndRebind(t, root, id)
	extendOwed(t, root, extendOwed(t, root, rebound, ReviewPlanExtension{DropBatches: []string{"open"}, Decision: "user-decision"}), ReviewPlanExtension{Seal: true})
	testassert.ErrContains(t, deadEndDone(t, root, id), "cycle-batch:"+id, "the decision released the batch of the new cycle")
}

func TestDroppingAnNABatchLeavesNoObligation(t *testing.T) {
	t.Parallel()
	root := memBoard(t)
	id := gateCard(t, root, "drop-only-na")
	a, b, c := owedCommit(0), owedCommit(1), owedCommit(2)
	p := ReviewPlan{Schema: 1, Sealed: true, PlanID: "plan-drop-na", Author: "coordinator", Basis: "fixture", CWD: "/repo", ReportLanguage: "en", TaskIDs: []string{id}, Batches: []ReviewPlanBatch{{BatchID: "keep", TaskIDs: []string{id}, Base: a, TargetCommit: b, Requirements: noReviewRequirements()}, {BatchID: "tail", PreviousBatchID: "keep", TaskIDs: []string{id}, Base: b, TargetCommit: c, Requirements: noReviewRequirements()}}}
	testassert.NoErr(t, CreateReviewPlan(root, p))

	if stored := extendOwed(t, root, readOwedPlan(t, root, p.PlanID), ReviewPlanExtension{DropBatches: []string{"tail"}}); len(stored.DropObligations) != 0 {
		t.Fatalf("%+v", stored.DropObligations)
	}
}

func TestTwoDropsKeepBothObligations(t *testing.T) {
	t.Parallel()
	root := memBoard(t)
	id := gateCard(t, root, "drop-twice")
	a, b, c, d := owedCommit(0), owedCommit(1), owedCommit(2), owedCommit(3)
	p := ReviewPlan{Schema: 1, Sealed: true, PlanID: "plan-drop-twice", Author: "coordinator", Basis: "fixture", CWD: "/repo", ReportLanguage: "en", TaskIDs: []string{id}, Batches: []ReviewPlanBatch{
		{BatchID: "keep", TaskIDs: []string{id}, Base: a, TargetCommit: b, Requirements: noReviewRequirements()},
		{BatchID: "middle", PreviousBatchID: "keep", TaskIDs: []string{id}, Base: b, TargetCommit: c, Requirements: archiveRequirements()},
		{BatchID: "tail", PreviousBatchID: "middle", TaskIDs: []string{id}, Base: c, TargetCommit: d, Requirements: archiveRequirements()},
	}}
	testassert.NoErr(t, CreateReviewPlan(root, p))

	stored := extendOwed(t, root, readOwedPlan(t, root, p.PlanID), ReviewPlanExtension{DropBatches: []string{"tail"}})
	stored = extendOwed(t, root, stored, ReviewPlanExtension{DropBatches: []string{"middle"}})
	got := []string{}
	for _, o := range stored.DropObligations {
		got = append(got, o.BatchID)
		testassert.Eq(t, o.FromBatch, 1, "%+v", o)
	}
	testassert.True(t, slices.Equal(got, []string{"tail", "middle"}), "%v", got)
}

func TestPlanInputCannotForgeDropObligations(t *testing.T) {
	t.Parallel()
	root := memBoard(t)
	id := gateCard(t, root, "forged-obligation")
	p := ReviewPlan{Schema: 1, Sealed: true, PlanID: "plan-forged-drop", Author: "coordinator", Basis: "fixture", CWD: "/repo", ReportLanguage: "en", TaskIDs: []string{id}, DropObligations: []ReviewDropObligation{{BatchID: "x", TaskIDs: []string{id}, Roles: []string{"PMQA"}}}, Batches: []ReviewPlanBatch{{BatchID: "batch", TaskIDs: []string{id}, Base: owedCommit(0), TargetCommit: owedCommit(1), Requirements: noReviewRequirements()}}}
	testassert.NoErr(t, CreateReviewPlan(root, p))

	if stored := readOwedPlan(t, root, p.PlanID); stored.DropObligations != nil {
		t.Fatalf("%+v", stored.DropObligations)
	}
}

func TestDroppingAnNABatchRecordsNoRole(t *testing.T) {
	t.Parallel()
	root := memBoard(t)
	id := gateCard(t, root, "kept-none")
	a, b, c := owedCommit(0), owedCommit(1), owedCommit(2)
	stored := ReviewPlan{Schema: 1, Sealed: true, PlanID: "plan-kept-none", Author: "coordinator", Basis: "fixture", CWD: "/repo", ReportLanguage: "en", TaskIDs: []string{id}, Batches: []ReviewPlanBatch{{BatchID: "keep", TaskIDs: []string{id}, Base: a, TargetCommit: b, Requirements: noReviewRequirements()}, {BatchID: "tail", PreviousBatchID: "keep", TaskIDs: []string{id}, Base: b, TargetCommit: c, Requirements: noReviewRequirements()}}}
	testassert.NoErr(t, CreateReviewPlan(root, stored))

	if p := extendOwed(t, root, readOwedPlan(t, root, stored.PlanID), ReviewPlanExtension{DropBatches: []string{"tail"}}); p.DroppedRoles != nil {
		t.Fatalf("%+v", p.DroppedRoles)
	}
}
