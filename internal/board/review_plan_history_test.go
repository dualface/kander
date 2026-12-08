package board

import (
	"slices"
	"strings"
	"testing"
)

func TestHistoricalPlanMemberKeepsCompletionAcrossPeerBatch(t *testing.T) {
	root := tempBoard(t)
	peer, delivered := gateCard(t, root, "peer"), gateCard(t, root, "delivered")
	ids := []string{peer, delivered}
	gatePlan(t, root, ids, noReviewRequirements())
	if _, err := gateClose(t, root, map[string]ReviewRoleConclusion{}); err != nil {
		t.Fatal(err)
	}
	if err := deadEndDone(t, root, delivered); err != nil {
		t.Fatal(err)
	}
	deadEndReclaim(t, root, peer)
	plan := deadEndRebind(t, root, peer)
	b := ReviewPlanBatch{BatchID: "peer-cycle", PreviousBatchID: "batch", TaskIDs: ids[:1], Base: plan.Batches[0].TargetCommit, TargetCommit: strings.Repeat("f", 40), Requirements: noReviewRequirements()}
	if err := ExtendReviewPlan(root, ReviewPlanExtension{PlanID: plan.PlanID, ExpectedRevision: plan.Revision, Batch: &b, Author: "coordinator", Basis: "rebound peer"}); err != nil {
		t.Fatal(err)
	}
	check := func(state string) {
		t.Helper()
		progress, err := ReviewTaskProgress(root, delivered)
		if err != nil || progress.Status != "closed" || len(progress.Pending) != 0 {
			t.Errorf("review progress in %s: %+v, %v", state, progress, err)
		}
		integration, err := IntegrationReviewProgress(root, delivered)
		if err != nil || integration.Status != "closed" || integration.PlanTarget != b.TargetCommit || len(integration.Pending) != 0 {
			t.Errorf("integration in %s: %+v, %v", state, integration, err)
		}
		other, err := IntegrationReviewProgress(root, peer)
		if err == nil || other.Status != "pending" || !slices.Contains(other.Pending, b.BatchID) {
			t.Errorf("member with the open batch: %+v, %v", other, err)
		}
	}
	check("done")
	deadEndExit(t, root, delivered, "archived")
	check("archived")
}

func TestIntegrationTargetFollowsLastBatchWithMembers(t *testing.T) {
	root := tempBoard(t)
	first, last := gateCard(t, root, "first"), gateCard(t, root, "last")
	ids := []string{first, last}
	a, b, c := strings.Repeat("a", 40), strings.Repeat("b", 40), strings.Repeat("c", 40)
	plan := ReviewPlan{Schema: 1, Sealed: true, PlanID: "chain", Author: "coordinator", Basis: "batch coverage", CWD: "/repo", ReportLanguage: "en", TaskIDs: ids,
		Batches: []ReviewPlanBatch{
			{BatchID: "batch", TaskIDs: ids[:1], Base: a, TargetCommit: b, Requirements: noReviewRequirements()},
			{BatchID: "tail", PreviousBatchID: "batch", TaskIDs: ids[1:], Base: b, TargetCommit: c, Requirements: noReviewRequirements()},
		}}
	if err := CreateReviewPlan(root, plan); err != nil {
		t.Fatal(err)
	}
	if _, err := gateClose(t, root, map[string]ReviewRoleConclusion{}); err != nil {
		t.Fatal(err)
	}
	deadEndExit(t, root, last, "trash")
	progress, err := IntegrationReviewProgress(root, first)
	if err != nil || progress.Status != "closed" || progress.PlanTarget != b {
		t.Fatalf("withdrawn tail supplied target: %+v, %v", progress, err)
	}
	deadEndExit(t, root, first, "archived")
	err = WithTransaction(root, reviewScope(ids, true), func(tx *Transaction) error {
		batches, found, err := activePlanBatches(tx, first)
		if found || len(batches) != 0 {
			t.Errorf("all members withdrew but span survives: %+v", batches)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}
