package board

import (
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/testassert"
)

func owedCommit(n int) string { return strings.Repeat(string(rune('a'+n)), 40) }

// owedPlan is a sealed plan of two batches: the first closes with a real review and
// the second, which requires PMQA, never runs.
func owedPlan(t *testing.T, root string, ids ...string) ReviewPlan {
	t.Helper()
	a, b, c := owedCommit(0), owedCommit(1), owedCommit(2)
	p := ReviewPlan{Schema: 1, Sealed: true, PlanID: "plan-" + ids[0], Author: "coordinator", Basis: "fixture", CWD: "/repo", ReportLanguage: "en", TaskIDs: ids, Batches: []ReviewPlanBatch{
		{BatchID: "batch", TaskIDs: ids, Base: a, TargetCommit: b, Requirements: archiveRequirements()},
		{BatchID: "second", PreviousBatchID: "batch", TaskIDs: ids, Base: b, TargetCommit: c, Requirements: archiveRequirements()},
	}}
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
	root := tempBoard(t)
	id := gateCard(t, root, "seal-refused")
	p := droppedOwed(t, root, id)
	err := tryExtendOwed(root, p, ReviewPlanExtension{Seal: true})
	testassert.False(t, err == nil || !strings.Contains(err.Error(), id+"/PMQA") || !strings.Contains(err.Error(), "release_obligation"), "seal after a drop: %v", err)
}

func TestDoneRefusesADroppedRequiredBatch(t *testing.T) {
	root := tempBoard(t)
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
	root := tempBoard(t)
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
	root := tempBoard(t)
	id := gateCard(t, root, "seal-together")
	p := droppedOwed(t, root, id)
	b := owedBatch(p, "again", archiveRequirements(), id)
	extendOwed(t, root, p, ReviewPlanExtension{Batch: &b, Seal: true})
	closeOwedBatch(t, root, b)
	testassert.NoErr(t, deadEndDone(t, root, id))
}

func TestNABatchDoesNotDischargeADroppedBatch(t *testing.T) {
	root := tempBoard(t)
	id := gateCard(t, root, "drop-na")
	p := droppedOwed(t, root, id)
	b := owedBatch(p, "na", noReviewRequirements(), id)
	testassert.Err(t, tryExtendOwed(root, p, ReviewPlanExtension{Batch: &b, Seal: true}), "an N/A batch sealed over a dropped requirement")
	p = extendOwed(t, root, p, ReviewPlanExtension{Batch: &b})
	testassert.NoErr(t, testassert.ErrOf(deadEndClose(t, root, "na", map[string]ReviewRoleConclusion{}, nil)))
	testassert.Err(t, tryExtendOwed(root, p, ReviewPlanExtension{Seal: true}), "a closed N/A batch sealed over a dropped requirement")
}

func TestLaterBatchWithoutAMemberLeavesItOwed(t *testing.T) {
	root := tempBoard(t)
	ids := []string{gateCard(t, root, "owed-a"), gateCard(t, root, "owed-b")}
	p := droppedOwed(t, root, ids...)
	b := owedBatch(p, "only-a", archiveRequirements(), ids[0])
	p = extendOwed(t, root, p, ReviewPlanExtension{Batch: &b})
	closeOwedBatch(t, root, b)
	progress, err := ReviewTaskProgress(root, ids[0])
	testassert.NoErr(t, err)
	testassert.False(t, !slices.Contains(progress.Pending, "dropped-review:"+ids[1]+"/PMQA") || slices.Contains(progress.Pending, "dropped-review:"+ids[0]+"/PMQA"), "%+v", progress.Pending)
	err = tryExtendOwed(root, p, ReviewPlanExtension{Seal: true})
	testassert.False(t, err == nil || !strings.Contains(err.Error(), ids[1]+"/PMQA") || strings.Contains(err.Error(), ids[0]+"/PMQA"), "%v", err)
}

func TestExcludedMemberOwesNoDroppedReview(t *testing.T) {
	root := tempBoard(t)
	ids := []string{gateCard(t, root, "stay"), gateCard(t, root, "leave")}
	p := droppedOwed(t, root, ids...)
	deadEndExit(t, root, ids[1], "trash")
	b := owedBatch(p, "only-stay", archiveRequirements(), ids[0])
	extendOwed(t, root, readOwedPlan(t, root, p.PlanID), ReviewPlanExtension{Batch: &b, Seal: true})
	closeOwedBatch(t, root, b)
	testassert.NoErr(t, deadEndDone(t, root, ids[0]))
}

func TestDropDecisionLeavesNoObligation(t *testing.T) {
	root := tempBoard(t)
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
	root := tempBoard(t)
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
	root := tempBoard(t)
	id := gateCard(t, root, "drop-blank")
	p := extendOwed(t, root, owedPlan(t, root, id), ReviewPlanExtension{DropBatches: []string{"second"}, Decision: "   "})
	testassert.Eq(t, len(p.DropObligations), 1, "%+v", p.DropObligations)
}

func TestDecisionBelongsToADropOrARelease(t *testing.T) {
	root := tempBoard(t)
	id := gateCard(t, root, "decision-alone")
	p := droppedOwed(t, root, id)
	testassert.ErrContains(t, tryExtendOwed(root, p, ReviewPlanExtension{Seal: true, Decision: "user-decision"}), "decision")
}

func TestDropDecisionKeepsTheBatchANewCycleOwes(t *testing.T) {
	root := tempBoard(t)
	id := gateCard(t, root, "drop-cycle")
	a, b, c := owedCommit(0), owedCommit(1), owedCommit(2)
	p := ReviewPlan{Schema: 1, Sealed: true, PlanID: "plan-drop-cycle", Author: "coordinator", Basis: "fixture", CWD: "/repo", ReportLanguage: "en", TaskIDs: []string{id}, Batches: []ReviewPlanBatch{
		{BatchID: "old", TaskIDs: []string{id}, Base: a, TargetCommit: b, Requirements: noReviewRequirements()},
		{BatchID: "open", PreviousBatchID: "old", TaskIDs: []string{id}, Base: b, TargetCommit: c, Requirements: archiveRequirements()},
	}}
	testassert.NoErr(t, CreateReviewPlan(root, p))
	testassert.NoErr(t, testassert.ErrOf(deadEndClose(t, root, "old", map[string]ReviewRoleConclusion{}, nil)))
	deadEndReclaim(t, root, id)
	rebound := deadEndRebind(t, root, id)
	extendOwed(t, root, extendOwed(t, root, rebound, ReviewPlanExtension{DropBatches: []string{"open"}, Decision: "user-decision"}), ReviewPlanExtension{Seal: true})
	testassert.ErrContains(t, deadEndDone(t, root, id), "cycle-batch:"+id, "the decision released the batch of the new cycle")
}

func TestDropDecisionKeepsTheRecovery(t *testing.T) {
	root := tempBoard(t)
	id, p := droppedTailPlan(t, root)
	testassert.Eq(t, len(p.DropObligations), 0, "%+v", p.DropObligations)
	progress, err := ReviewTaskProgress(root, id)
	testassert.False(t, err != nil || !slices.Contains(progress.Pending, "recovery-review:"+id), "%+v %v", progress, err)
	release := ReviewPlanExtension{ReleaseObligation: &ReviewObligationRelease{Kind: releaseRecovery, TaskIDs: []string{id}}, Decision: "user-decision"}
	testassert.Err(t, tryExtendOwed(root, p, release), "a decision released a recovery of a planned member")
}

func TestDroppingAnNABatchLeavesNoObligation(t *testing.T) {
	root := tempBoard(t)
	id := gateCard(t, root, "drop-only-na")
	a, b, c := owedCommit(0), owedCommit(1), owedCommit(2)
	p := ReviewPlan{Schema: 1, Sealed: true, PlanID: "plan-drop-na", Author: "coordinator", Basis: "fixture", CWD: "/repo", ReportLanguage: "en", TaskIDs: []string{id}, Batches: []ReviewPlanBatch{
		{BatchID: "keep", TaskIDs: []string{id}, Base: a, TargetCommit: b, Requirements: noReviewRequirements()},
		{BatchID: "tail", PreviousBatchID: "keep", TaskIDs: []string{id}, Base: b, TargetCommit: c, Requirements: noReviewRequirements()},
	}}
	testassert.NoErr(t, CreateReviewPlan(root, p))
	if stored := extendOwed(t, root, readOwedPlan(t, root, p.PlanID), ReviewPlanExtension{DropBatches: []string{"tail"}}); len(stored.DropObligations) != 0 {
		t.Fatalf("%+v", stored.DropObligations)
	}
}

func TestTwoDropsKeepBothObligations(t *testing.T) {
	root := tempBoard(t)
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
	root := tempBoard(t)
	id := gateCard(t, root, "forged-obligation")
	p := ReviewPlan{Schema: 1, Sealed: true, PlanID: "plan-forged-drop", Author: "coordinator", Basis: "fixture", CWD: "/repo", ReportLanguage: "en", TaskIDs: []string{id}, DropObligations: []ReviewDropObligation{{BatchID: "x", TaskIDs: []string{id}, Roles: []string{"PMQA"}}}, Batches: []ReviewPlanBatch{{BatchID: "batch", TaskIDs: []string{id}, Base: owedCommit(0), TargetCommit: owedCommit(1), Requirements: noReviewRequirements()}}}
	testassert.NoErr(t, CreateReviewPlan(root, p))
	if stored := readOwedPlan(t, root, p.PlanID); stored.DropObligations != nil {
		t.Fatalf("%+v", stored.DropObligations)
	}
}

// droppedThenReset builds a group whose plan closed an N/A batch and dropped a
// required tail, runs between, and then resets the first member.
func droppedThenReset(t *testing.T, root, decision string, between func(ReviewPlan, []string) ReviewPlan) ([]string, ReviewPlan) {
	t.Helper()
	ids := []string{recoveryMember(t, root, "owed-reset-a"), recoveryMember(t, root, "owed-reset-b")}
	c := coordinatorReconcile(t, root, coordinatorClaim(t, root, ids...))
	a, b, d := owedCommit(0), owedCommit(1), owedCommit(2)
	plan := ReviewPlan{Schema: 1, Sealed: true, PlanID: "plan-owed-reset", Author: "coordinator", Basis: "fixture", CWD: "/repo", ReportLanguage: "en", TaskIDs: ids, Batches: []ReviewPlanBatch{
		{BatchID: "batch", TaskIDs: ids, Base: a, TargetCommit: b, Requirements: noReviewRequirements()},
		{BatchID: "tail", PreviousBatchID: "batch", TaskIDs: ids, Base: b, TargetCommit: d, Requirements: archiveRequirements()},
	}}
	testassert.NoErr(t, CreateReviewPlan(root, plan))
	testassert.NoErr(t, testassert.ErrOf(deadEndClose(t, root, "batch", map[string]ReviewRoleConclusion{}, nil)))
	p := extendOwed(t, root, readOwedPlan(t, root, plan.PlanID), ReviewPlanExtension{DropBatches: []string{"tail"}, Decision: decision})
	if between != nil {
		p = between(p, ids)
	}
	staleReclaim(t, root, ids[0])
	recoverMember(t, root, coordinatorRequestAfter(t, root, c), ids[0])
	return ids, deadEndRebind(t, root, ids[0])
}

func releaseDrop(t *testing.T, root string, p ReviewPlan, ids []string) ReviewPlan {
	t.Helper()
	return extendOwed(t, root, p, ReviewPlanExtension{ReleaseObligation: &ReviewObligationRelease{Kind: releaseDropped, TaskIDs: ids}, Decision: "user-decision"})
}

// A drop never hides a required role from a later reset, whichever way the drop
// obligation ended. The N/A batch stands in for the review that reset voided.
func TestResetAfterADropOwesTheDroppedRole(t *testing.T) {
	cases := []struct {
		name     string
		decision string
		between  func(*testing.T, string) func(ReviewPlan, []string) ReviewPlan
		after    func(*testing.T, string, ReviewPlan, []string) ReviewPlan
	}{
		{name: "released after the reset", after: releaseDrop},
		{name: "drop with a decision", decision: "user-decision"},
		{name: "released before the reset", between: func(t *testing.T, root string) func(ReviewPlan, []string) ReviewPlan {
			return func(p ReviewPlan, ids []string) ReviewPlan { return releaseDrop(t, root, p, ids) }
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := tempBoard(t)
			var between func(ReviewPlan, []string) ReviewPlan
			if tc.between != nil {
				between = tc.between(t, root)
			}
			ids, p := droppedThenReset(t, root, tc.decision, between)
			if o, ok := recoveryRecord(t, root, ids[0]); !ok || o.PlanID != p.PlanID || !slices.Equal(o.Roles, []string{"PMQA"}) {
				t.Fatalf("%+v %v", o, ok)
			}
			p = appendBatch(t, root, p, ids[0], "cycle-na", noReviewRequirements())
			testassert.NoErr(t, testassert.ErrOf(deadEndClose(t, root, "cycle-na", map[string]ReviewRoleConclusion{}, nil)))
			if tc.after != nil {
				p = tc.after(t, root, p, ids)
			}
			p = extendOwed(t, root, p, ReviewPlanExtension{Seal: true})
			err := deadEndDone(t, root, ids[0])
			testassert.False(t, err == nil || !strings.Contains(err.Error(), "recovery-review:"+ids[0]) || !strings.Contains(err.Error(), "recovery-role:"+ids[0]+"/PMQA"), "a reset after a drop passed the gate: %v", err)
			release := ReviewPlanExtension{ReleaseObligation: &ReviewObligationRelease{Kind: releaseRecovery, TaskIDs: []string{ids[0]}}, Decision: "user-decision"}
			testassert.Err(t, tryExtendOwed(root, p, release), "a decision released the recovery of a planned member")
			p = appendBatch(t, root, p, ids[0], "cycle-real", archiveRequirements())
			closeActualBatch(t, root, p, ids[0], "cycle-real")
			testassert.NoErr(t, deadEndDone(t, root, ids[0]), "the actual review did not discharge the recovery")
		})
	}
}

func TestPlanKeepsTheDroppedRolesOfEachMember(t *testing.T) {
	root := tempBoard(t)
	ids := []string{gateCard(t, root, "kept-a"), gateCard(t, root, "kept-b")}
	a, b, c, d := owedCommit(0), owedCommit(1), owedCommit(2), owedCommit(3)
	stored := ReviewPlan{Schema: 1, Sealed: true, PlanID: "plan-kept", Author: "coordinator", Basis: "fixture", CWD: "/repo", ReportLanguage: "en", TaskIDs: ids, DroppedRoles: map[string][]string{ids[1]: {"Security"}}, Batches: []ReviewPlanBatch{
		{BatchID: "keep", TaskIDs: ids, Base: a, TargetCommit: b, Requirements: noReviewRequirements()},
		{BatchID: "middle", PreviousBatchID: "keep", TaskIDs: ids, Base: b, TargetCommit: c, Requirements: map[string]string{"PMQA": "N/A: fixture", "Security": "required"}},
		{BatchID: "tail", PreviousBatchID: "middle", TaskIDs: ids[:1], Base: c, TargetCommit: d, Requirements: archiveRequirements()},
	}}
	testassert.NoErr(t, CreateReviewPlan(root, stored))
	p := readOwedPlan(t, root, stored.PlanID)
	testassert.Nil(t, p.DroppedRoles, "plan input forged the record: %+v", p.DroppedRoles)
	p = extendOwed(t, root, p, ReviewPlanExtension{DropBatches: []string{"tail"}})
	testassert.False(t, !slices.Equal(p.DroppedRoles[ids[0]], []string{"PMQA"}) || p.DroppedRoles[ids[1]] != nil, "%+v", p.DroppedRoles)
	p = extendOwed(t, root, p, ReviewPlanExtension{DropBatches: []string{"middle"}, Decision: "user-decision"})
	testassert.False(t, !slices.Equal(p.DroppedRoles[ids[0]], []string{"PMQA", "Security"}) || !slices.Equal(p.DroppedRoles[ids[1]], []string{"Security"}), "a decision left no record: %+v", p.DroppedRoles)
	p = releaseDrop(t, root, p, ids[:1])
	testassert.False(t, len(p.DropObligations) != 0 || !slices.Equal(p.DroppedRoles[ids[0]], []string{"PMQA", "Security"}), "a release removed the record: %+v", p)
}

func TestDroppingAnNABatchRecordsNoRole(t *testing.T) {
	root := tempBoard(t)
	id := gateCard(t, root, "kept-none")
	a, b, c := owedCommit(0), owedCommit(1), owedCommit(2)
	stored := ReviewPlan{Schema: 1, Sealed: true, PlanID: "plan-kept-none", Author: "coordinator", Basis: "fixture", CWD: "/repo", ReportLanguage: "en", TaskIDs: []string{id}, Batches: []ReviewPlanBatch{
		{BatchID: "keep", TaskIDs: []string{id}, Base: a, TargetCommit: b, Requirements: noReviewRequirements()},
		{BatchID: "tail", PreviousBatchID: "keep", TaskIDs: []string{id}, Base: b, TargetCommit: c, Requirements: noReviewRequirements()},
	}}
	testassert.NoErr(t, CreateReviewPlan(root, stored))
	if p := extendOwed(t, root, readOwedPlan(t, root, stored.PlanID), ReviewPlanExtension{DropBatches: []string{"tail"}}); p.DroppedRoles != nil {
		t.Fatalf("%+v", p.DroppedRoles)
	}
}

// resetUnderNAPlan resets the first member of a group with no plan, then plans the
// group all N/A and closes that batch.
func resetUnderNAPlan(t *testing.T, root string) []string {
	t.Helper()
	ids, c := blockedGroup(t, root)
	recoverMember(t, root, c, ids[0])
	gatePlan(t, root, ids, noReviewRequirements())
	testassert.NoErr(t, testassert.ErrOf(deadEndClose(t, root, "batch", map[string]ReviewRoleConclusion{}, nil)))
	return ids
}

func TestCompletedMemberDoesNotBlockTheOthers(t *testing.T) {
	for _, final := range []string{"done", "archived"} {
		t.Run(final, func(t *testing.T) {
			root := tempBoard(t)
			ids := resetUnderNAPlan(t, root)
			p := readOwedPlan(t, root, "plan-"+ids[0])
			extendOwed(t, root, p, ReviewPlanExtension{ReleaseObligation: &ReviewObligationRelease{Kind: releaseRecovery, TaskIDs: ids[:1]}, Decision: "user-decision"})
			testassert.NoErr(t, deadEndDone(t, root, ids[0]))
			if final == "archived" {
				deadEndExit(t, root, ids[0], final)
			}
			deadEndReclaim(t, root, ids[1])
			p = appendBatch(t, root, deadEndRebind(t, root, ids[1]), ids[1], "b-only", archiveRequirements())
			progress, err := ReviewTaskProgress(root, ids[1])
			testassert.NoErr(t, err)
			testassert.False(t, slices.ContainsFunc(progress.Pending, func(item string) bool { return strings.Contains(item, ids[0]) }), "a completed member stayed on the list: %+v", progress.Pending)
			testassert.False(t, slices.ContainsFunc(progress.NextActions, func(a ReviewNextAction) bool { return a.Action == "append-cycle-batch" && a.TaskID == ids[0] }), "a batch for a completed member: %+v", progress.NextActions)
			closeActualBatch(t, root, p, ids[1], "b-only")
			if problems := CheckReviewGate(root, ids[:1]); len(problems) != 0 {
				t.Fatalf("a batch of another member failed the completed card: %+v", problems)
			}
			testassert.NoErr(t, deadEndDone(t, root, ids[1]), "a completed member blocked the other")
		})
	}
}

func TestOpenRecoveryStillBindsTheMember(t *testing.T) {
	root := tempBoard(t)
	ids := resetUnderNAPlan(t, root)
	testassert.ErrContains(t, deadEndDone(t, root, ids[0]), "recovery-review:"+ids[0], "the member passed with its recovery open")
	if progress, err := ReviewTaskProgress(root, ids[1]); err != nil || !slices.Contains(progress.Pending, "recovery-review:"+ids[0]) {
		t.Fatalf("%+v %v", progress, err)
	}
}

// voidedFinding plans a batch of the leaving member alone and a closed N/A batch of
// the staying member on top of it, assigns one finding, and removes the member.
func voidedFinding(t *testing.T, root string, status string) (ids []string, run ReviewRun) {
	t.Helper()
	ids = []string{gateCard(t, root, "stays"), gateCard(t, root, "leaves")}
	a, b, c := owedCommit(0), owedCommit(1), owedCommit(2)
	plan := ReviewPlan{Schema: 1, Sealed: true, PlanID: "plan-voided", Author: "coordinator", Basis: "fixture", CWD: "/repo", ReportLanguage: "en", TaskIDs: ids, Batches: []ReviewPlanBatch{
		{BatchID: "voided", TaskIDs: ids[1:], Base: a, TargetCommit: b, Requirements: archiveRequirements()},
		{BatchID: "rest", PreviousBatchID: "voided", TaskIDs: ids[:1], Base: b, TargetCommit: c, Requirements: noReviewRequirements()},
	}}
	testassert.NoErr(t, CreateReviewPlan(root, plan))
	in := archiveInput(ids[1:], "voided-run", "PMQA")
	in.BatchID, in.Base, in.Commit = "voided", a, b
	run = gateRun(t, root, in, deadEndFindings())
	assignGate(t, root, run, map[string][]string{"PMQA-01": ids[1:]})
	if status != "" {
		gateRecord(t, root, run, ids[1], deadEndFinding(), status)
	}
	deadEndExit(t, root, ids[1], "trash")
	return ids, run
}

func owedItem(run ReviewRun, id string) string {
	return "withdrawal:" + run.RunID + "/PMQA-01/" + id
}

func TestVoidBatchOwesItsWithdrawnRecords(t *testing.T) {
	for _, status := range []string{"", "confirmed", "unverifiable"} {
		t.Run("status "+status, func(t *testing.T) {
			root := tempBoard(t)
			ids, run := voidedFinding(t, root, status)
			testassert.NoErr(t, testassert.ErrOf(deadEndClose(t, root, "rest", map[string]ReviewRoleConclusion{}, nil)))
			err := deadEndDone(t, root, ids[0])
			testassert.False(t, err == nil || !strings.Contains(err.Error(), owedItem(run, ids[1])) || !strings.Contains(err.Error(), "withdrawn"), "done over an owed withdrawal: %v", err)
			progress, err := ReviewTaskProgress(root, ids[0])
			testassert.False(t, err != nil || !slices.Contains(progress.Pending, owedItem(run, ids[1])), "%+v %v", progress, err)
			gone, err := ReviewTaskProgress(root, ids[1])
			testassert.False(t, err != nil || gone.Exclusion == nil || !slices.Contains(gone.Pending, owedItem(run, ids[1])), "%+v %v", gone, err)
			d := withdrawal(ids[1], run, gone.Exclusion.ExclusionID)
			if status != "" {
				d.PreviousRecordID = "record-" + ids[1]
			}
			testassert.NoErr(t, SubmitReviewDisposition(root, d, transactionSnapshot(t, root, ids[1]).Revision), "the void batch refused the record")
			testassert.NoErr(t, deadEndDone(t, root, ids[0]))
		})
	}
}

func TestOpenBatchListsAWithdrawalOverAnUnsettledRecord(t *testing.T) {
	for _, status := range []string{"confirmed", "unverifiable"} {
		t.Run(status, func(t *testing.T) {
			root := tempBoard(t)
			ids := []string{gateCard(t, root, "stays"), gateCard(t, root, "leaves")}
			gatePlan(t, root, ids, archiveRequirements())
			run := gateRun(t, root, archiveInput(ids, "open-run", "PMQA"), deadEndFindings())
			assignGate(t, root, run, map[string][]string{"PMQA-01": ids[1:]})
			gateRecord(t, root, run, ids[1], deadEndFinding(), status)
			deadEndExit(t, root, ids[1], "trash")
			progress, err := ReviewTaskProgress(root, ids[0])
			testassert.False(t, err != nil || !slices.Contains(progress.Pending, owedItem(run, ids[1])), "%+v %v", progress, err)
		})
	}
}

// The ledger is written directly: fixed, deferred and waived each need their own
// evidence, and the rule reads only the latest status.
func TestWithdrawalsOwedReadsTheLatestStatus(t *testing.T) {
	cases := map[string]bool{"": true, "confirmed": true, "unverifiable": true, "fixed": false, "rejected": false, "deferred": false, "waived": false, "withdrawn": false}
	for status, want := range cases {
		t.Run("status "+status, func(t *testing.T) {
			root := tempBoard(t)
			ids, run := voidedFinding(t, root, "")
			err := WithTransaction(root, reviewScope(ids, false), func(tx *Transaction) error {
				var ledger dispositionLedger
				if _, e := readReviewJSON(tx, ledgerName(run.RunID), &ledger); e != nil {
					return e
				}
				if status != "" {
					ledger.Records = []ReviewDisposition{{FindingID: "PMQA-01", TaskID: ids[1], Status: "confirmed"}, {FindingID: "PMQA-01", TaskID: ids[1], Status: status}}
				}
				return tx.PutGroup(reviewControlGroup, ledgerName(run.RunID), reviewJSON(ledger))
			})
			testassert.NoErr(t, err)
			err = WithTransaction(root, reviewScope(nil, true), func(tx *Transaction) error {
				var b ReviewBatch
				if _, e := readReviewJSON(tx, reviewBatchName("voided"), &b); e != nil {
					return e
				}
				owed, e := withdrawalsOwed(tx, b)
				if got := slices.Contains(owed, owedItem(run, ids[1])); got != want || e != nil {
					t.Fatalf("owed %v, want %v: %v", owed, want, e)
				}
				return nil
			})
			testassert.NoErr(t, err)
		})
	}
}

func TestLaterExclusionLeavesADeliveredCardValid(t *testing.T) {
	root := tempBoard(t)
	ids := []string{gateCard(t, root, "delivered"), gateCard(t, root, "later")}
	gatePlan(t, root, ids, noReviewRequirements())
	testassert.NoErr(t, testassert.ErrOf(deadEndClose(t, root, "batch", map[string]ReviewRoleConclusion{}, nil)))
	testassert.NoErr(t, deadEndDone(t, root, ids[0]))
	deadEndReclaim(t, root, ids[1])
	p := appendBatch(t, root, deadEndRebind(t, root, ids[1]), ids[1], "later", archiveRequirements())
	b := p.Batches[len(p.Batches)-1]
	in := archiveInput(ids[1:], "later-run", "PMQA")
	in.BatchID, in.Base, in.Commit = b.BatchID, b.Base, b.TargetCommit
	run := gateRun(t, root, in, deadEndFindings())
	assignGate(t, root, run, map[string][]string{"PMQA-01": ids[1:]})
	deadEndExit(t, root, ids[1], "trash")
	if problems := CheckReviewGate(root, ids[:1]); len(problems) != 0 {
		t.Fatalf("a later exit failed the delivered card: %+v", problems)
	}
	if progress, err := ReviewTaskProgress(root, ids[1]); err != nil || !slices.Contains(progress.Pending, owedItem(run, ids[1])) {
		t.Fatalf("%+v %v", progress, err)
	}
}

func TestVoidPredecessorMustMatchTheStoredPlan(t *testing.T) {
	root := tempBoard(t)
	ids, run := voidedFinding(t, root, "")
	original, err := ReadReviewBatch(root, run.BatchID)
	testassert.NoErr(t, err)
	replace := func(batch ReviewBatch) {
		t.Helper()
		err := WithTransaction(root, reviewScope(nil, false), func(tx *Transaction) error {
			return tx.PutGroup(reviewControlGroup, reviewBatchName(original.BatchID), reviewJSON(batch))
		})
		testassert.NoErr(t, err)
	}
	before := transactionSnapshot(t, root, ids[0]).Revision
	for _, change := range []func(*ReviewBatch){
		func(b *ReviewBatch) { b.BatchID = "different" },
		func(b *ReviewBatch) { b.Base = owedCommit(7) },
		func(b *ReviewBatch) { b.Requirements = noReviewRequirements() },
	} {
		damaged := original
		change(&damaged)
		replace(damaged)
		testassert.Err(t, testassert.ErrOf(deadEndClose(t, root, "rest", map[string]ReviewRoleConclusion{}, nil)), "a misbound void predecessor allowed closure: %+v", damaged)
		if got := transactionSnapshot(t, root, ids[0]).Revision; got != before {
			t.Fatalf("refused close changed member revision from %d to %d", before, got)
		}
	}
	replace(original)
	testassert.NoErr(t, testassert.ErrOf(deadEndClose(t, root, "rest", map[string]ReviewRoleConclusion{}, nil)))
}
