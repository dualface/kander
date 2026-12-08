package server_test

import (
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
)

// Two independent holders use one required review, a shared final integration,
// and a separate wrap-up authorization for each member.
func TestNormalGroupDeliveryReachesDone(t *testing.T) {
	ctx := t.Context()
	w := newCoordWorld(t, func(s *worldSpec) { s.working = [2]bool{true, true} })
	var members []groupDeliveryMember
	for i, id := range w.tasks {
		host, holder := w.hosts[i], w.holder(i)
		recordNoResiduals(t, host, id, holder)
		w.toReview(i)
		card := w.show(id)
		if card.Delivery == nil {
			t.Fatalf("%s has no published delivery", id)
		}
		members = append(members, groupDeliveryMember{taskID: id, delivery: card.Delivery.Commit})
	}

	plan := w.plan("normal-plan", required(), coordBase, coordTarget)
	plan.Sealed = false
	if err := w.writePlan(plan, "normal-plan", w.proof()); err != nil {
		t.Fatal(err)
	}
	request := func() api.IntegrationRequest {
		input := groupDeliverInput(t, w.coordinator, coordGroup, w.request.ExecutionID, "normal-delivery", coordBase, coordTarget, members)
		input.Containment = api.IntegrationFastForward
		input.Edges = []api.IntegrationEdge{edge(coordBase, coordTarget)}
		for _, m := range members {
			input.Edges = append(input.Edges, edge(m.delivery, coordTarget))
		}
		return input
	}
	_, err := w.coordinator.ClaimIntegration(ctx, "", request(), *w.proof())
	requireMessageParts(t, err, api.CodeBoardRejected, []string{plan.Batches[0].BatchID, "open batches"}, nil)
	for _, id := range w.tasks {
		if card := w.show(id); card.State != "review" {
			t.Fatalf("premature group delivery moved %s to %s", id, card.State)
		}
		_, err := w.coordinator.TaskIntegration(ctx, id)
		expectCode(t, err, api.CodeNotFound)
	}

	batch := plan.Batches[0].BatchID
	run := w.finalize(w.prepareRun("normal-pmqa", batch, 0, required()), "PASS\n```kander-findings\n{\"FINDINGS\":[],\"NON_BLOCKING\":[]}\n```\n")
	if err := w.publish(run); err != nil {
		t.Fatal(err)
	}
	assignment := board.ReviewAssignment{RunID: run.RunID, BatchID: batch, Author: "coordinator", Basis: "no findings", Items: map[string][]string{}}
	if _, err := w.coordinator.ReviewAction(ctx, "", "assign", assignment, w.proof()); err != nil {
		t.Fatal(err)
	}
	w.closeBatch(batch, map[string]board.ReviewRoleConclusion{"PMQA": {RunID: run.RunID, PassedAt: coordTarget, Basis: "reviewed group target"}})
	seal := board.ReviewPlanExtension{PlanID: plan.PlanID, ExpectedRevision: readPlan(t, w.coordinator, plan.PlanID).Revision, Seal: true, Author: "coordinator", Basis: "review complete"}
	if _, err := w.coordinator.ReviewAction(ctx, "", "extend-plan", seal, w.proof()); err != nil {
		t.Fatal(err)
	}
	input := request()
	final := integrate(t, w.coordinator, input, "normal", *w.proof())
	for i, member := range input.Members {
		host, holder := w.hosts[i], w.holder(i)
		id := member.TaskID
		receipt, err := host.TaskIntegration(ctx, id)
		if err != nil || receipt.Request.ExecutionID != final.Request.ExecutionID || receipt.ObservedTarget != coordTarget {
			t.Fatalf("receipt for %s: %+v, %v", id, receipt, err)
		}
		wrap := wrapUpRound(t, host, member, receipt, "wrap-"+id)
		prepared, err := host.DispatchAction(ctx, "", id, "prepare", api.DispatchCommand{Input: &wrap, CardRevision: w.show(id).Revision}, holder)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := host.Move(ctx, "", id, api.Move{State: "working", Authorization: prepared.Authorization}, &holder); err != nil {
			t.Fatal(err)
		}
		done, err := host.Move(ctx, "", id, api.Move{State: "done", Result: "completed", DeliveryCommit: receipt.Request.Commit, Authorization: prepared.Authorization}, &holder)
		if err != nil || done.MoveReceipt == nil || done.MoveReceipt.Dispatch == nil || done.MoveReceipt.Dispatch.State != board.DispatchCompleted {
			t.Fatalf("wrap-up for %s: %+v, %v", id, done.MoveReceipt, err)
		}
	}
	for _, id := range w.tasks {
		if card := w.show(id); card.State != "done" {
			t.Fatalf("final state of %s: %s", id, card.State)
		}
	}
}
