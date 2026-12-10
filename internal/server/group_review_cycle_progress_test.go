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

// When both members of a sealed plan reclaim new execution cycles, appending
// and closing a cycle batch for one member leaves the peer's cycle obligation
// intact and blocks premature group delivery with no receipt until both satisfy
// their new-cycle reviews, after which the group shares one final receipt.
func TestSealedGroupReclaimPreservesPeerCycleObligationAndSingleReceipt(t *testing.T) {
	ctx := t.Context()
	w := newCoordWorld(t, func(spec *worldSpec) { spec.working = [2]bool{true, true} })
	for i, id := range w.tasks {
		recordNoResiduals(t, w.hosts[i], id, w.holder(i))
		w.toReview(i)
	}
	p := w.plan("sealed-both-reclaim", required(), coordBase, coordTarget)
	first := p.Batches[0]
	if err := w.writePlan(p, "", w.proof()); err != nil {
		t.Fatal(err)
	}
	pass := w.finalize(w.prepareRun("both-before-reclaim", first.BatchID, 0, required()), cleanReviewReport)
	publishAssigned(t, w, pass, map[string][]string{})
	w.closeBatch(first.BatchID, map[string]board.ReviewRoleConclusion{"PMQA": {RunID: pass.RunID, PassedAt: pass.Commit, Basis: "initial cycle passed"}})

	// Expire both member leases while renewing the coordinator, then reclaim both members.
	w.f.clock.advance(60 * time.Second)
	if _, err := w.coordinator.RenewGroup(ctx, coordGroup, *w.proof()); err != nil {
		t.Fatal(err)
	}
	w.f.clock.advance(35 * time.Second)
	for i, id := range w.tasks {
		prev := w.holder(i)
		hostName := "replacement-member-" + string(rune('a'+i))
		successor := w.f.project(hostName)
		grant, err := successor.Reclaim(ctx, "", id, api.ClaimRequest{
			BranchMode: "main-develop", ClientID: hostName, ExecutionID: "replacement-exec-" + string(rune('a'+i)), Owner: "codex",
			Decision: "user authorized new cycle for " + id, ExpectedRevision: w.show(id).Revision, ExpectedGeneration: prev.Generation,
		})
		if err != nil {
			t.Fatal(err)
		}
		w.hosts[i], w.grants[i] = successor, grant
		recordNoResiduals(t, successor, id, w.holder(i))
		w.toReview(i)
	}

	raw, err := w.hosts[0].ReviewProgress(ctx, w.tasks[0])
	if err != nil {
		t.Fatal(err)
	}
	var progress board.ReviewProgress
	if err := json.Unmarshal(raw, &progress); err != nil {
		t.Fatal(err)
	}
	if len(progress.RebindCycles) != 2 {
		t.Fatalf("expected 2 rebound cycles, got %+v", progress.RebindCycles)
	}
	extend := func(change board.ReviewPlanExtension) error {
		change.PlanID, change.ExpectedRevision = p.PlanID, readPlan(t, w.coordinator, p.PlanID).Revision
		change.Author, change.Basis = "coordinator", "rebind and satisfy each member cycle"
		_, err := w.coordinator.ReviewAction(ctx, "", "extend-plan", change, w.proof())
		return err
	}
	if err := extend(board.ReviewPlanExtension{RebindCycles: progress.RebindCycles}); err != nil {
		t.Fatal(err)
	}

	runSingleMemberBatch := func(runID string, batch board.ReviewPlanBatch, memberID, basis string) {
		t.Helper()
		req := w.prepareRequest(runID, batch.BatchID, 0, required())
		req.Input.TaskIDs = []string{memberID}
		req.Input.Base, req.Input.Commit = batch.Base, batch.TargetCommit
		run := w.finalize(w.prepare(req), cleanReviewReport)
		// Publish and assign for the single-member run; aggregate and close use the plan members.
		writerProof := w.proof(memberID)
		writerProof.ReviewWriter = coordWriter[:64]
		if _, err := w.coordinator.ReviewRuntime(ctx, "publish-"+run.RunID, run.RunID, "publish", map[string]string{}, writerProof); err != nil {
			t.Fatalf("publish %s: %v", runID, err)
		}
		assignment := board.ReviewAssignment{RunID: run.RunID, BatchID: run.BatchID, Author: "coordinator", Basis: "reviewed findings", Items: map[string][]string{}}
		if _, err := w.coordinator.ReviewAction(ctx, "", "assign", assignment, w.proof(memberID)); err != nil {
			t.Fatalf("assign %s: %v", runID, err)
		}
		if _, err := w.coordinator.ReviewAggregate(ctx, "aggregate-"+batch.BatchID, batch.BatchID, w.proof(memberID)); err != nil {
			t.Fatalf("aggregate %s: %v", batch.BatchID, err)
		}
		view := w.batchView(batch.BatchID)
		roles := map[string]board.ReviewRoleConclusion{"PMQA": {RunID: run.RunID, PassedAt: run.Commit, Basis: basis}}
		closeReq := board.ReviewCloseRequest{BatchID: batch.BatchID, ExpectedRevision: view.Batch.Revision, ViewHash: board.ReviewViewDigest(view), Author: "coordinator",
			Roles: roles, ResolvedFailures: map[string]string{}, Opinions: []board.ReviewOpinion{}}
		edges, _, err := board.ReviewClosureEdges(view, closeReq)
		if err != nil {
			t.Fatal(err)
		}
		evidence := board.ReviewGitEvidence{CWD: "project:" + w.coordinator.ID(), Head: view.Batch.TargetCommit, VerifiedAt: time.Now().UTC().Format(time.RFC3339Nano), Edges: edges}
		if _, err := w.coordinator.ReviewClose(ctx, "close-"+batch.BatchID, map[string]any{"request": closeReq, "evidence": evidence}, w.proof(memberID)); err != nil {
			t.Fatalf("close %s: %v", batch.BatchID, err)
		}
	}

	// Append and close a cycle batch naming ONLY member 0.
	target0 := strings.Repeat("d", 40)
	batch0 := board.ReviewPlanBatch{
		BatchID: "cycle-only-m0", PreviousBatchID: first.BatchID,
		Base: first.TargetCommit, TargetCommit: target0,
		TaskIDs: []string{w.tasks[0]}, Requirements: required(),
	}
	if err := extend(board.ReviewPlanExtension{Batch: &batch0}); err != nil {
		t.Fatal(err)
	}
	runSingleMemberBatch("review-m0-cycle", batch0, w.tasks[0], "member 0 new cycle passed")

	// Member 1's cycle-batch obligation MUST still be preserved and block delivery with no receipt.
	_, err = w.coordinator.ClaimIntegration(ctx, "", reviewDelivery(t, w, target0), *w.proof())
	requireMessageParts(t, err, api.CodeBoardRejected, []string{"cycle-batch:" + w.tasks[1]}, []string{"cycle-batch:" + w.tasks[0]})
	for _, id := range w.tasks {
		_, err := w.coordinator.TaskIntegration(ctx, id)
		expectCode(t, err, api.CodeNotFound)
	}

	// Now append and close a cycle batch naming member 1, then deliver once for the whole group.
	target1 := strings.Repeat("e", 40)
	batch1 := board.ReviewPlanBatch{
		BatchID: "cycle-only-m1", PreviousBatchID: batch0.BatchID,
		Base: batch0.TargetCommit, TargetCommit: target1,
		TaskIDs: []string{w.tasks[1]}, Requirements: required(),
	}
	if err := extend(board.ReviewPlanExtension{Batch: &batch1}); err != nil {
		t.Fatal(err)
	}
	runSingleMemberBatch("review-m1-cycle", batch1, w.tasks[1], "member 1 new cycle passed")

	final := integrate(t, w.coordinator, reviewDelivery(t, w, target1), "both-reclaimed", *w.proof())
	finishGroupMembers(t, w, final)
	r0, err := w.hosts[0].TaskIntegration(ctx, w.tasks[0])
	if err != nil {
		t.Fatal(err)
	}
	r1, err := w.hosts[1].TaskIntegration(ctx, w.tasks[1])
	if err != nil {
		t.Fatal(err)
	}
	if r0.ID != final.ID || r1.ID != final.ID || r0.ID != r1.ID {
		t.Fatalf("expected one final receipt ID %s, got m0=%s m1=%s", final.ID, r0.ID, r1.ID)
	}
}
