package server_test

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
)

// Two independent holders use one required review, a shared final integration,
// and a separate wrap-up authorization for each member.
func TestNormalGroupDeliveryReachesDone(t *testing.T) {
	testGroupProgress(t, false, false, nil)
}

func TestGroupProgressAfterWithdrawal(t *testing.T) {
	testGroupProgress(t, true, false, nil)
}

func TestGroupProgressAfterReviewFix(t *testing.T) {
	testGroupProgress(t, false, true, nil)
}

func testGroupProgress(t *testing.T, withdraw, rework bool, beforeWrapUp func(*coordWorld)) *coordWorld {
	t.Helper()
	ctx := t.Context()
	var extra api.Task
	w := newCoordWorld(t, func(s *worldSpec) {
		s.working = [2]bool{true, true}
		if withdraw {
			s.additionalMember = func(p *client.Project) string {
				extra = withTaskBranch(t, p, todoTask(t, p, "unplanned", coordGroup))
				return extra.TaskID
			}
		}
	})
	var extraProof client.Claim
	if withdraw {
		grant, err := claim(t, w.f.project("host-c"), extra.TaskID, "host-c")
		if err != nil {
			t.Fatal(err)
		}
		extraProof = client.Claim{Token: grant.Token, Generation: grant.Claim.Generation}
	}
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
	if withdraw {
		withdrawWorkingMember(t, w, extra.TaskID, extraProof)
		members = append(members, groupDeliveryMember{taskID: extra.TaskID, done: true})
	}
	target := coordTarget
	request := func(target string) api.IntegrationRequest {
		input := groupDeliverInput(t, w.coordinator, coordGroup, w.request.ExecutionID, "normal-delivery", coordBase, target, members)
		input.Containment = api.IntegrationFastForward
		input.Edges = []api.IntegrationEdge{edge(coordBase, target)}
		for _, m := range members {
			if !m.done {
				input.Edges = append(input.Edges, edge(m.delivery, target))
			}
		}
		return input
	}
	_, err := w.coordinator.ClaimIntegration(ctx, "", request(target), *w.proof())
	requireMessageParts(t, err, api.CodeBoardRejected, []string{plan.Batches[0].BatchID, "open batches"}, nil)
	for _, id := range w.tasks {
		if card := w.show(id); card.State != "review" {
			t.Fatalf("premature group delivery moved %s to %s", id, card.State)
		}
		_, err := w.coordinator.TaskIntegration(ctx, id)
		expectCode(t, err, api.CodeNotFound)
	}

	batch := plan.Batches[0].BatchID
	clean := w.prepareRequest("normal-pmqa", batch, 0, required())
	if rework {
		clean = reviewFixAndResubmit(t, w, batch)
		target = clean.Input.Commit
		card := w.show(w.tasks[0])
		if card.Delivery == nil || card.Delivery.Commit != target {
			t.Fatalf("fix delivery: %+v", card.Delivery)
		}
		members[0].delivery = card.Delivery.Commit
	}
	run := w.finalize(w.prepare(clean), cleanReviewReport)
	publishAssigned(t, w, run, map[string][]string{})
	w.closeBatch(batch, map[string]board.ReviewRoleConclusion{"PMQA": {RunID: run.RunID, PassedAt: target, Basis: "reviewed group target"}})
	seal := board.ReviewPlanExtension{PlanID: plan.PlanID, ExpectedRevision: readPlan(t, w.coordinator, plan.PlanID).Revision, Seal: true, Author: "coordinator", Basis: "review complete"}
	if _, err := w.coordinator.ReviewAction(ctx, "", "extend-plan", seal, w.proof()); err != nil {
		t.Fatal(err)
	}
	if rework {
		_, err := w.coordinator.ClaimIntegration(ctx, "", request(coordTarget), *w.proof())
		requireMessageParts(t, err, api.CodeEvidenceIncomplete, []string{"closed review target", target, coordTarget}, nil)
	}
	input := request(target)
	if withdraw {
		forged := request(target)
		forged.Members[len(members)-1].DeliveryCommit = target
		_, err := w.coordinator.ClaimIntegration(ctx, "", forged, *w.proof())
		requireMessageParts(t, err, api.CodeEvidenceIncomplete, []string{"excluded member cannot contribute"}, nil)
	}
	final := integrate(t, w.coordinator, input, "normal", *w.proof())
	var confirmed []string
	for _, m := range final.Request.Members {
		confirmed = append(confirmed, m.TaskID)
	}
	if !slices.Equal(slices.Sorted(slices.Values(confirmed)), slices.Sorted(slices.Values(w.request.Request.Members))) {
		t.Fatalf("confirmed roster: %v", confirmed)
	}
	if beforeWrapUp != nil {
		beforeWrapUp(w)
	}
	finishGroupMembers(t, w, final)
	if withdraw {
		card := w.show(extra.TaskID)
		if card.State != "archived" || !strings.Contains(card.Text, "- RESULT: cancelled") {
			t.Fatalf("withdrawn card: %s", card.Text)
		}
		_, err := w.coordinator.TaskIntegration(ctx, extra.TaskID)
		expectCode(t, err, api.CodeNotFound)
	}
	return w
}

func withdrawWorkingMember(t *testing.T, w *coordWorld, id string, holder client.Claim) {
	t.Helper()
	ctx := t.Context()
	if w.show(id).State != "working" {
		t.Fatal("unplanned member never started")
	}
	_, err := w.f.project("host-c").Move(ctx, "", id, api.Move{State: "archived", Result: "cancelled", Reason: "scope withdrawn", Decision: "fixture"}, &holder)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := w.coordinator.ReviewProgress(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	var progress board.ReviewProgress
	if err := json.Unmarshal(raw, &progress); err != nil {
		t.Fatal(err)
	}
	if progress.Status != "excluded" || progress.PlanID != "" || progress.Exclusion == nil || progress.Exclusion.FromState != "working" || progress.Exclusion.State != "archived" {
		t.Fatalf("withdrawal evidence: %+v", progress)
	}
	remaining, err := w.coordinator.ReviewRemaining(ctx, w.request.Request.Members)
	if err != nil || !slices.Equal(slices.Sorted(slices.Values(remaining)), slices.Sorted(slices.Values(w.tasks[:]))) {
		t.Fatalf("remaining %v: %v", remaining, err)
	}
}

func finishGroupMembers(t *testing.T, w *coordWorld, final api.Integration) {
	t.Helper()
	ctx := t.Context()
	byID := make(map[string]api.IntegrationMember, len(final.Request.Members))
	for _, member := range final.Request.Members {
		byID[member.TaskID] = member
	}
	var firstDone api.Task
	for i, id := range w.tasks {
		member := byID[id]
		host, holder := w.hosts[i], w.holder(i)
		receipt, err := host.TaskIntegration(ctx, id)
		if err != nil || receipt.Request.ExecutionID != final.Request.ExecutionID || receipt.ObservedTarget != final.Request.Commit {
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
		if i == 0 {
			firstDone = w.show(id)
			if firstDone.State != "done" || w.show(w.tasks[1]).State != "review" {
				t.Fatal("expected one completed and one pending wrap-up")
			}
		}
	}
	if first := w.show(w.tasks[0]); first.Revision != firstDone.Revision || first.Text != firstDone.Text || first.State != "done" {
		t.Fatalf("second wrap-up changed the first card: %v", first)
	}
	for _, id := range w.tasks {
		if card := w.show(id); card.State != "done" {
			t.Fatalf("final state of %s: %s", id, card.State)
		}
	}
}
