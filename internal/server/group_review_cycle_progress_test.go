package server_test

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
)

// Reclaim changes the execution cycle after the last required review closed.
// The sealed plan must admit a new batch while retaining the previous closure.
func TestSealedGroupCanFinishAfterMemberReclaim(t *testing.T) {
	ctx := t.Context()
	w := newCoordWorld(t, func(spec *worldSpec) { spec.working = [2]bool{true, true} })
	for i, id := range w.tasks {
		recordNoResiduals(t, w.hosts[i], id, w.holder(i))
		w.toReview(i)
	}
	p := w.plan("sealed-cycle", required(), coordBase, coordTarget)
	first := p.Batches[0]
	if err := w.writePlan(p, "", w.proof()); err != nil {
		t.Fatal(err)
	}
	pass := w.finalize(w.prepareRun("before-reclaim", first.BatchID, 0, required()), cleanReviewReport)
	publishAssigned(t, w, pass, map[string][]string{})
	w.closeBatch(first.BatchID, map[string]board.ReviewRoleConclusion{"PMQA": {RunID: pass.RunID, PassedAt: pass.Commit, Basis: "original cycle passed"}})

	readOriginalView := func() []byte {
		t.Helper()
		raw, err := w.coordinator.ReviewBatchView(ctx, first.BatchID)
		if err != nil || len(raw) == 0 {
			t.Fatalf("original view missing: %v", err)
		}
		return raw
	}
	originalView := readOriginalView()

	id, previous := w.tasks[0], w.holder(0)
	oldCycle := readPlan(t, w.coordinator, p.PlanID).Cycles[id]
	w.f.clock.advance(60 * time.Second)
	if _, err := w.hosts[1].Renew(ctx, w.tasks[1], w.holder(1)); err != nil {
		t.Fatal(err)
	}
	if _, err := w.coordinator.RenewGroup(ctx, coordGroup, *w.proof()); err != nil {
		t.Fatal(err)
	}
	w.f.clock.advance(35 * time.Second)
	successor := w.f.project("replacement-member")
	grant, err := successor.Reclaim(ctx, "", id, api.ClaimRequest{
		BranchMode: "main-develop", ClientID: "replacement-member", ExecutionID: "replacement-execution", Owner: "codex",
		Decision: "user authorized a new execution to complete delivery", ExpectedRevision: w.show(id).Revision, ExpectedGeneration: previous.Generation,
	})
	if err != nil {
		t.Fatal(err)
	}
	if grant.Task.State != "working" || grant.Claim.Generation != previous.Generation+1 {
		t.Fatalf("unexpected successor state %s generation %d", grant.Task.State, grant.Claim.Generation)
	}
	_, err = w.hosts[0].Renew(ctx, id, previous)
	expectCode(t, err, api.CodeTakenOver)
	w.hosts[0], w.grants[0] = successor, grant
	recordNoResiduals(t, successor, id, w.holder(0))
	w.toReview(0)

	raw, err := successor.ReviewProgress(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	var progress board.ReviewProgress
	if err := json.Unmarshal(raw, &progress); err != nil {
		t.Fatal(err)
	}
	if len(progress.RebindCycles) != 1 || progress.RebindCycles[id] == "" || progress.RebindCycles[id] == oldCycle {
		t.Fatalf("missing successor cycle: %+v", progress)
	}
	extend := func(change board.ReviewPlanExtension) error {
		change.PlanID, change.ExpectedRevision = p.PlanID, readPlan(t, w.coordinator, p.PlanID).Revision
		change.Author, change.Basis = "coordinator", "review the successor execution"
		_, err := w.coordinator.ReviewAction(ctx, "", "extend-plan", change, w.proof())
		return err
	}
	err = extend(board.ReviewPlanExtension{RebindCycles: map[string]string{id: oldCycle}})
	requireMessageParts(t, err, api.CodeBoardRejected, []string{id, progress.RebindCycles[id]}, nil)
	if err := extend(board.ReviewPlanExtension{RebindCycles: progress.RebindCycles}); err != nil {
		t.Fatal(err)
	}
	rebound := readPlan(t, w.coordinator, p.PlanID)
	if !rebound.Sealed || rebound.CycleBatchFrom[id] != 1 || rebound.Cycles[id] != progress.RebindCycles[id] {
		t.Fatalf("rebound plan lost its new review obligation: %+v", rebound)
	}
	_, err = w.coordinator.ClaimIntegration(ctx, "", reviewDelivery(t, w, pass.Commit), *w.proof())
	requireMessageParts(t, err, api.CodeBoardRejected, []string{"cycle-batch:" + id}, nil)
	for _, task := range w.tasks {
		_, err := w.coordinator.TaskIntegration(ctx, task)
		expectCode(t, err, api.CodeNotFound)
	}
	target := strings.Repeat("e", 40)
	next := board.ReviewPlanBatch{BatchID: "new-cycle-review", PreviousBatchID: first.BatchID, Base: first.TargetCommit, TargetCommit: target, TaskIDs: w.tasks, Requirements: required()}
	if err := extend(board.ReviewPlanExtension{Batch: &next}); err != nil {
		t.Fatal(err)
	}
	run := w.prepareRequest("review-successor", next.BatchID, 0, required())
	run.Input.Base, run.Input.Commit = next.Base, next.TargetCommit
	clean := w.finalize(w.prepare(run), cleanReviewReport)
	publishAssigned(t, w, clean, map[string][]string{})
	w.closeBatch(next.BatchID, map[string]board.ReviewRoleConclusion{"PMQA": {RunID: clean.RunID, PassedAt: clean.Commit, Basis: "successor cycle passed"}})
	final := integrate(t, w.coordinator, reviewDelivery(t, w, target), "after-member-reclaim", *w.proof())
	finishGroupMembers(t, w, final)
	if !bytes.Equal(originalView, readOriginalView()) {
		t.Fatal("reclaim or subsequent review changed the original published view")
	}
}
