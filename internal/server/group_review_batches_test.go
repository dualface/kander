package server_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
)

func TestGroupDeliveryAfterTwoBatchesAndTwoReworkRounds(t *testing.T) {
	ctx := t.Context()
	w := newCoordWorld(t, func(spec *worldSpec) { spec.working = [2]bool{true, true} })
	for i, id := range w.tasks {
		recordNoResiduals(t, w.hosts[i], id, w.holder(i))
		w.toReview(i)
	}
	plan := w.plan("two-batches", required(), coordBase, coordTarget)
	first := plan.Batches[0].BatchID
	batch := board.ReviewPlanBatch{BatchID: "remaining-review", PreviousBatchID: first, TaskIDs: w.tasks,
		Base: coordTarget, TargetCommit: strings.Repeat("4", 40), Requirements: required()}
	plan.Batches = append(plan.Batches, batch)
	plan.Sealed = false
	if err := w.writePlan(plan, "", w.proof()); err != nil {
		t.Fatal(err)
	}
	pass := w.finalize(w.prepareRun("first-batch-clean", first, 0, required()), cleanReviewReport)
	publishAssigned(t, w, pass, map[string][]string{})
	w.closeBatch(first, map[string]board.ReviewRoleConclusion{"PMQA": {RunID: pass.RunID, PassedAt: pass.Commit, Basis: "first batch reviewed"}})

	checkOpen := func(target string) {
		t.Helper()
		_, err := w.coordinator.ClaimIntegration(ctx, "", reviewDelivery(t, w, target), *w.proof())
		requireMessageParts(t, err, api.CodeBoardRejected, []string{batch.BatchID, "open batches"}, nil)
		for _, id := range w.tasks {
			_, err := w.coordinator.TaskIntegration(ctx, id)
			expectCode(t, err, api.CodeNotFound)
		}
	}
	checkOpen(batch.TargetCommit)
	start := w.prepareRequest("second-batch-finding", batch.BatchID, 0, required())
	start.Input.Base, start.Input.Commit = batch.Base, batch.TargetCommit
	shared := w.finalize(w.prepare(start), findingReport)
	publishAssigned(t, w, shared, map[string][]string{"PM-01": w.tasks})
	firstFix := strings.Repeat("d", 40)
	submitAssignedFix(t, w, shared, findingReport, 0, "PM-01", "fix-shared-first", firstFix)
	raw, err := w.coordinator.ReviewResource(ctx, "batches", batch.BatchID)
	if err != nil {
		t.Fatal(err)
	}
	var current board.ReviewBatch
	if err := json.Unmarshal(raw, &current); err != nil {
		t.Fatal(err)
	}
	advance := board.ReviewBatchAdvance{BatchID: batch.BatchID, ExpectedRevision: current.Revision,
		Advance: board.ReviewAdvance{PreviousTarget: shared.Commit, Target: firstFix,
			Reason: "first holder submitted", Deliveries: map[string]string{firstFix: w.tasks[0]}}}
	_, err = w.coordinator.ReviewAction(ctx, "", "advance", advance, w.proof())
	suffix := "/" + shared.RunID + "/PM-01"
	requireMessageParts(t, err, api.CodeBoardRejected, []string{w.tasks[1] + suffix}, []string{w.tasks[0] + suffix})
	next := fixAssignedFinding(t, w, shared, findingReport, 1, "PM-01", "fix-shared-second", strings.Repeat("e", 40), "still-needs-fix")
	next.Advance.Deliveries[firstFix] = w.tasks[0]
	checkOpen(next.Input.Commit)
	changeGroupHolderDuringReview(t, w)

	// Publish round-2 finding PM-02 on member 1 in member 0's original cycle,
	// then settle member 0's completed fix dispatch, reclaim member 0 into a new
	// execution cycle, rebind its cycle on the plan, and confirm member 1's
	// unresolved PM-02 obligation is preserved across member 0's handoff.
	nextReport := strings.Replace(findingReport, "PM-01", "PM-02", 1)
	nextRun := w.finalize(w.prepare(next), nextReport)
	publishAssigned(t, w, nextRun, map[string][]string{"PM-02": {w.tasks[1]}})

	round0, err := w.hosts[0].Dispatch(ctx, w.tasks[0], "fix-shared-first")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.hosts[0].DispatchAction(ctx, "", w.tasks[0], "settle", api.DispatchCommand{
		DispatchID: round0.Input.ID, Revision: round0.Revision,
	}, w.holder(0)); err != nil {
		t.Fatal(err)
	}
	oldCycle0 := readPlan(t, w.coordinator, plan.PlanID).Cycles[w.tasks[0]]
	prevHolder0 := w.holder(0)
	w.f.clock.advance(60 * time.Second)
	if _, err := w.hosts[1].Renew(ctx, w.tasks[1], w.holder(1)); err != nil {
		t.Fatal(err)
	}
	if _, err := w.coordinator.RenewGroup(ctx, coordGroup, *w.proof()); err != nil {
		t.Fatal(err)
	}
	w.f.clock.advance(35 * time.Second)
	reclaimedHost0 := w.f.project("reclaimed-member-0")
	reclaimedGrant0, err := reclaimedHost0.Reclaim(ctx, "", w.tasks[0], api.ClaimRequest{
		BranchMode: "main-develop", ClientID: "reclaimed-member-0", ExecutionID: "reclaimed-exec-0", Owner: "codex",
		Decision: "user authorized member 0 handoff during rework", ExpectedRevision: w.show(w.tasks[0]).Revision, ExpectedGeneration: prevHolder0.Generation,
	})
	if err != nil {
		t.Fatal(err)
	}
	if reclaimedGrant0.Task.State != "working" || reclaimedGrant0.Claim.Generation != prevHolder0.Generation+1 {
		t.Fatalf("unexpected reclaimed member 0 state=%s gen=%d", reclaimedGrant0.Task.State, reclaimedGrant0.Claim.Generation)
	}
	_, err = w.hosts[0].Renew(ctx, w.tasks[0], prevHolder0)
	expectCode(t, err, api.CodeTakenOver)
	w.hosts[0], w.grants[0] = reclaimedHost0, reclaimedGrant0
	recordNoResiduals(t, reclaimedHost0, w.tasks[0], w.holder(0))
	w.toReview(0)

	rawProg0, err := reclaimedHost0.ReviewProgress(ctx, w.tasks[0])
	if err != nil {
		t.Fatal(err)
	}
	var prog0 board.ReviewProgress
	if err := json.Unmarshal(rawProg0, &prog0); err != nil {
		t.Fatal(err)
	}
	if len(prog0.RebindCycles) != 1 || prog0.RebindCycles[w.tasks[0]] == "" || prog0.RebindCycles[w.tasks[0]] == oldCycle0 {
		t.Fatalf("expected member 0 rebind cycle after reclaim, got %+v", prog0)
	}
	_, err = w.coordinator.ReviewAction(ctx, "", "extend-plan", board.ReviewPlanExtension{
		PlanID: plan.PlanID, ExpectedRevision: readPlan(t, w.coordinator, plan.PlanID).Revision,
		RebindCycles: map[string]string{w.tasks[0]: oldCycle0}, Author: "coordinator", Basis: "stale cycle should fail",
	}, w.proof())
	requireMessageParts(t, err, api.CodeBoardRejected, []string{w.tasks[0], prog0.RebindCycles[w.tasks[0]]}, nil)
	if _, err := w.coordinator.ReviewAction(ctx, "", "extend-plan", board.ReviewPlanExtension{
		PlanID: plan.PlanID, ExpectedRevision: readPlan(t, w.coordinator, plan.PlanID).Revision,
		RebindCycles: prog0.RebindCycles, Author: "coordinator", Basis: "rebind member 0 after reclaim",
	}, w.proof()); err != nil {
		t.Fatal(err)
	}
	// Member 1 still owes PM-02 disposition in round 2; advancing without it must fail.
	rawBatchAfterRebind, err := w.coordinator.ReviewResource(ctx, "batches", batch.BatchID)
	if err != nil {
		t.Fatal(err)
	}
	var batchAfterRebind board.ReviewBatch
	if err := json.Unmarshal(rawBatchAfterRebind, &batchAfterRebind); err != nil {
		t.Fatal(err)
	}
	_, err = w.coordinator.ReviewAction(ctx, "", "advance", board.ReviewBatchAdvance{
		BatchID: batch.BatchID, ExpectedRevision: batchAfterRebind.Revision,
		Advance: board.ReviewAdvance{PreviousTarget: nextRun.Commit, Target: strings.Repeat("f", 40),
			Reason: "premature advance before member 1 fixes PM-02", Deliveries: map[string]string{strings.Repeat("f", 40): w.tasks[0]}},
	}, w.proof())
	requireMessageParts(t, err, api.CodeBoardRejected, []string{w.tasks[1] + "/" + nextRun.RunID + "/PM-02"}, nil)
	checkOpen(nextRun.Commit)

	last := fixAssignedFinding(t, w, nextRun, nextReport, 1, "PM-02", "fix-two", strings.Repeat("f", 40), "second-batch-clean")
	checkOpen(last.Input.Commit)
	clean := w.finalize(w.prepare(last), cleanReviewReport)
	publishAssigned(t, w, clean, map[string][]string{})
	roles := map[string]board.ReviewRoleConclusion{"PMQA": {RunID: clean.RunID, PassedAt: clean.Commit, Basis: "both members fixed the findings"}}
	if _, err := w.coordinator.ReviewAggregate(ctx, "", batch.BatchID, w.proof()); err != nil {
		t.Fatal(err)
	}
	view := w.batchView(batch.BatchID)
	request := board.ReviewCloseRequest{BatchID: batch.BatchID, ExpectedRevision: view.Batch.Revision,
		ViewHash: board.ReviewViewDigest(view), Author: "coordinator", Roles: roles}
	edges, _, err := board.ReviewClosureEdges(view, request)
	if err != nil {
		t.Fatal(err)
	}
	evidence := board.ReviewGitEvidence{CWD: "project:" + w.coordinator.ID(), Head: clean.Commit,
		VerifiedAt: time.Now().UTC().Format(time.RFC3339Nano), Edges: edges}
	for _, old := range []string{shared.RunID, next.Input.RunID} {
		request.Roles = map[string]board.ReviewRoleConclusion{"PMQA": {RunID: old, PassedAt: clean.Commit, Basis: "same current target"}}
		_, err := w.coordinator.ReviewClose(ctx, "", map[string]any{"request": request, "evidence": evidence}, w.proof())
		requireMessageParts(t, err, api.CodeBoardRejected, []string{"old role conclusion selected"}, nil)
	}
	checkOpen(clean.Commit)

	// Corrupting a key fact (the first batch's stored closure) must cause both
	// ReviewClose and server check to fail without mutating member revisions.
	boardRoot, err := w.f.srv.BoardRoot(w.coordinator.ID())
	if err != nil {
		t.Fatal(err)
	}
	closurePath := filepath.Join(boardRoot, ".kander", "groups", "00000000-review-archive-group", "closures", first+".json")
	intactClosure, err := os.ReadFile(closurePath)
	if err != nil {
		t.Fatalf("read first batch closure: %v", err)
	}
	corrupted := bytes.Replace(intactClosure, []byte(first), []byte("corrupted-batch"), 1)
	if bytes.Equal(corrupted, intactClosure) {
		t.Fatal("failed to perturb first batch closure")
	}
	if err := os.WriteFile(closurePath, corrupted, 0o600); err != nil {
		t.Fatal(err)
	}
	revsBeforeCorrupt := w.revisions()
	request.Roles = roles
	if _, err := w.coordinator.ReviewClose(ctx, "", map[string]any{"request": request, "evidence": evidence}, w.proof()); err == nil {
		t.Fatal("corrupted predecessor closure unexpectedly allowed batch 2 close")
	}
	if got := w.revisions(); !slices.Equal([]uint64{got[w.tasks[0]], got[w.tasks[1]]}, []uint64{revsBeforeCorrupt[w.tasks[0]], revsBeforeCorrupt[w.tasks[1]]}) {
		t.Fatalf("refused close on corrupted closure changed member revisions: before=%v after=%v", revsBeforeCorrupt, got)
	}
	checkRes, err := w.coordinator.Check(ctx, api.CheckQuery{Tasks: w.tasks})
	if err != nil {
		t.Fatal(err)
	}
	if checkRes.Code == 0 {
		t.Fatalf("server check passed with corrupted predecessor closure: %+v", checkRes)
	}
	if err := os.WriteFile(closurePath, intactClosure, 0o600); err != nil {
		t.Fatal(err)
	}

	w.closeBatch(batch.BatchID, roles)
	seal := board.ReviewPlanExtension{PlanID: plan.PlanID, ExpectedRevision: readPlan(t, w.coordinator, plan.PlanID).Revision, Seal: true, Author: "coordinator", Basis: "all batches passed"}
	if _, err := w.coordinator.ReviewAction(ctx, "", "extend-plan", seal, w.proof()); err != nil {
		t.Fatal(err)
	}
	// Attempting delivery against a superseded target commit must be refused
	// and must leave no integration receipt on either member.
	_, err = w.coordinator.ClaimIntegration(ctx, "", reviewDelivery(t, w, shared.Commit), *w.proof())
	requireMessageParts(t, err, api.CodeEvidenceIncomplete, []string{"closed review target", clean.Commit, shared.Commit}, nil)
	for _, id := range w.tasks {
		_, err := w.coordinator.TaskIntegration(ctx, id)
		expectCode(t, err, api.CodeNotFound)
	}

	final := integrate(t, w.coordinator, reviewDelivery(t, w, clean.Commit), "twice-reviewed", *w.proof())
	finishGroupMembers(t, w, final)

	// Confirm the whole group shares exactly one final receipt ID and no second
	// final delivery can be claimed after completion.
	r0, err := w.hosts[0].TaskIntegration(ctx, w.tasks[0])
	if err != nil {
		t.Fatal(err)
	}
	r1, err := w.hosts[1].TaskIntegration(ctx, w.tasks[1])
	if err != nil {
		t.Fatal(err)
	}
	if r0.ID != final.ID || r1.ID != final.ID || r0.ID != r1.ID {
		t.Fatalf("expected one shared final receipt ID %s, got m0=%s m1=%s", final.ID, r0.ID, r1.ID)
	}
	targetRec, err := w.coordinator.Integration(ctx, final.ID)
	if err != nil || targetRec.ID != final.ID || targetRec.Phase != "integrated" {
		t.Fatalf("target integration record: %+v, %v", targetRec, err)
	}
	_, err = w.coordinator.ClaimIntegration(ctx, "", reviewDelivery(t, w, clean.Commit), *w.proof())
	if err == nil {
		t.Fatal("a second group delivery succeeded after both members completed")
	}
	afterRetry, err := w.coordinator.Integration(ctx, final.ID)
	if err != nil || afterRetry.ID != final.ID {
		t.Fatalf("refused second delivery altered target receipt: %+v, %v", afterRetry, err)
	}
}

func changeGroupHolderDuringReview(t *testing.T, w *coordWorld) {
	t.Helper()
	ctx := t.Context()
	w.f.clock.advance(60 * time.Second)
	for i, id := range w.tasks {
		if _, err := w.hosts[i].Renew(ctx, id, w.holder(i)); err != nil {
			t.Fatal(err)
		}
	}
	w.f.clock.advance(31 * time.Second)
	old, proof := w.coordinator, w.proof()
	previous, err := old.Group(ctx, coordGroup)
	if err != nil {
		t.Fatal(err)
	}
	next := w.request
	next.ExecutionID = "successor-review-coordinator"
	next.ExpectedGeneration = w.lease.Claim.Generation
	next.Decision = "authorized group handoff after expiry"
	next.Request.ExpectedRevision = previous.Checkpoint.Revision
	next.Request.ExpectedEpoch = previous.Checkpoint.Authority.Epoch
	successor := w.f.project("successor-coordinator")
	grant, err := successor.ClaimGroup(ctx, "", coordGroup, next, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, err = old.RenewGroup(ctx, coordGroup, *proof)
	expectCode(t, err, api.CodeTakenOver)
	w.coordinator, w.lease, w.request = successor, grant, next
}

// A target-only advance on the last batch is a service write, even while the
// first batch is open. Its advance record survives replanning and the replacement
// batch must discharge the original obligations before the members can finish.
func TestReviewAdvanceBeforePredecessorClosure(t *testing.T) {
	w := newCoordWorld(t, func(spec *worldSpec) { spec.working = [2]bool{true, true} })
	for i, id := range w.tasks {
		recordNoResiduals(t, w.hosts[i], id, w.holder(i))
		w.toReview(i)
	}
	ctx := t.Context()
	p := w.plan("early-advance", required(), coordBase, coordTarget)
	last := board.ReviewPlanBatch{BatchID: "later-batch", PreviousBatchID: p.Batches[0].BatchID, TaskIDs: w.tasks,
		Base: coordTarget, TargetCommit: strings.Repeat("3", 40), Requirements: required()}
	p.Batches = append(p.Batches, last)
	if err := w.writePlan(p, "", w.proof()); err != nil {
		t.Fatal(err)
	}
	advance := func(id, old, next string) error {
		req := board.ReviewBatchAdvance{BatchID: id, ExpectedRevision: 1, Advance: board.ReviewAdvance{PreviousTarget: old, Target: next, Reason: "updated delivery", Deliveries: map[string]string{next: w.tasks[0]}}}
		_, err := w.coordinator.ReviewAction(ctx, "", "advance", req, w.proof())
		return err
	}
	if err := advance(last.BatchID, last.TargetCommit, strings.Repeat("4", 40)); err != nil {
		t.Fatal(err)
	}
	first := w.finalize(w.prepareRun("first-finding", p.Batches[0].BatchID, 0, required()), findingReport)
	publishAssigned(t, w, first, map[string][]string{"PM-01": {w.tasks[0]}})
	requireMessageParts(t, advance(p.Batches[0].BatchID, coordTarget, strings.Repeat("e", 40)), api.CodeBoardRejected, []string{last.BatchID}, nil)
	rawBatch := func() []byte {
		t.Helper()
		raw, err := w.coordinator.ReviewResource(ctx, "batches", last.BatchID)
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	original := rawBatch()
	extend := func(change board.ReviewPlanExtension) error {
		change.PlanID = p.PlanID
		change.ExpectedRevision = readPlan(t, w.coordinator, p.PlanID).Revision
		change.Author, change.Basis = "coordinator", "retain all review obligations"
		_, err := w.coordinator.ReviewAction(ctx, "", "extend-plan", change, w.proof())
		return err
	}
	if err := extend(board.ReviewPlanExtension{DropBatches: []string{last.BatchID}}); err != nil {
		t.Fatal(err)
	}
	replanned := readPlan(t, w.coordinator, p.PlanID)
	if replanned.Sealed || len(replanned.DropObligations) != 1 {
		t.Fatalf("replanned: %+v", replanned)
	}
	owed := replanned.DropObligations[0]
	if owed.BatchID != last.BatchID || !slices.Equal(owed.Roles, []string{"PMQA"}) || !slices.Equal(owed.TaskIDs, w.tasks) || !bytes.Equal(original, rawBatch()) {
		t.Fatalf("lost batch evidence/obligations: %+v", owed)
	}
	afterFix := fixAssignedFinding(t, w, first, findingReport, 0, "PM-01", "earlier-fix", strings.Repeat("e", 40), "fixed-first")
	clean := w.finalize(w.prepare(afterFix), cleanReviewReport)
	publishAssigned(t, w, clean, map[string][]string{})
	w.closeBatch(clean.BatchID, map[string]board.ReviewRoleConclusion{"PMQA": {RunID: clean.RunID, PassedAt: clean.Commit, Basis: "earlier findings fixed"}})
	err := extend(board.ReviewPlanExtension{Seal: true})
	requireMessageParts(t, err, api.CodeBoardRejected, []string{w.tasks[0] + "/PMQA", w.tasks[1] + "/PMQA"}, nil)
	for _, id := range w.tasks {
		_, err := w.coordinator.TaskIntegration(ctx, id)
		expectCode(t, err, api.CodeNotFound)
	}
	replacement := last
	replacement.BatchID, replacement.Base, replacement.TargetCommit = "replanned-successor", clean.Commit, strings.Repeat("4", 40)
	if err := extend(board.ReviewPlanExtension{Batch: &replacement}); err != nil {
		t.Fatal(err)
	}
	run := w.prepareRequest("replacement-pass", replacement.BatchID, 0, required())
	run.Input.Base, run.Input.Commit = replacement.Base, replacement.TargetCommit
	passed := w.finalize(w.prepare(run), cleanReviewReport)
	publishAssigned(t, w, passed, map[string][]string{})
	w.closeBatch(replacement.BatchID, map[string]board.ReviewRoleConclusion{"PMQA": {RunID: passed.RunID, PassedAt: passed.Commit, Basis: "all retained reviews passed"}})
	if err := extend(board.ReviewPlanExtension{Seal: true}); err != nil {
		t.Fatal(err)
	}
	final := integrate(t, w.coordinator, reviewDelivery(t, w, passed.Commit), "replanned", *w.proof())
	finishGroupMembers(t, w, final)
	if !bytes.Equal(original, rawBatch()) {
		t.Fatal("delivery changed the retired batch")
	}

}

func reviewDelivery(t *testing.T, w *coordWorld, target string) api.IntegrationRequest {
	t.Helper()
	var members []groupDeliveryMember
	for _, id := range w.tasks {
		card := w.show(id)
		if card.Delivery == nil {
			t.Fatalf("missing delivery for %s", id)
		}
		members = append(members, groupDeliveryMember{taskID: id, delivery: card.Delivery.Commit})
	}
	input := groupDeliverInput(t, w.coordinator, coordGroup, w.request.ExecutionID, "joint-delivery", coordBase, target, members)
	input.Containment = api.IntegrationFastForward
	input.Edges = []api.IntegrationEdge{edge(coordBase, target)}
	for _, m := range members {
		input.Edges = append(input.Edges, edge(m.delivery, target))
	}
	return input
}
