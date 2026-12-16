package server_test

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/server"
	"github.com/dualface/kander/v2/internal/testassert"
)

const cleanReviewReport = "PASS\n```kander-findings\n{\"FINDINGS\":[],\"NON_BLOCKING\":[]}\n```\n"

func (w *coordWorld) prepare(request api.ReviewPrepare) board.ReviewRun {
	w.t.Helper()
	runID := request.Input.RunID
	raw, err := w.coordinator.ReviewRuntime(w.t.Context(), "prepare-"+runID, runID, "prepare", request, w.writerProof())
	if err != nil {
		w.t.Fatalf("the coordinator prepare was refused: %v", err)
	}
	var prepared board.ReviewPreparation
	if err := json.Unmarshal(raw, &prepared); err != nil || !prepared.Fresh {
		w.t.Fatalf("prepare: %+v %v", prepared, err)
	}
	return prepared.Run
}

func publishAssigned(t *testing.T, w *coordWorld, run board.ReviewRun, items map[string][]string) {
	t.Helper()
	testassert.NoErr(t, w.publish(run))

	assignment := board.ReviewAssignment{RunID: run.RunID, BatchID: run.BatchID, Author: "coordinator", Basis: "reviewed findings", Items: items}
	testassert.NoErr(t, testassert.ErrOf(w.coordinator.ReviewAction(t.Context(), "", "assign", assignment, w.proof())))
}

func reviewFixAndResubmit(t *testing.T, w *coordWorld, batch string) api.ReviewPrepare {
	t.Helper()
	request := w.prepareRequest("first-pmqa", batch, 0, required())
	return fixFinding(t, w, request, 0, "PM-01", "fix-round", strings.Repeat("e", 40), "second-pmqa")
}

const findingReport = "REWORK\n```kander-findings\n{\"FINDINGS\":[{\"id\":\"PM-01\",\"tier\":\"high\",\"text\":\"needs a fix\",\"evidence\":\"test.go:1\"}],\"NON_BLOCKING\":[]}\n```\n"

func fixFinding(t *testing.T, w *coordWorld, request api.ReviewPrepare, member int, findingID, dispatchID, fix, nextRun string) api.ReviewPrepare {
	t.Helper()
	report := strings.Replace(findingReport, "PM-01", findingID, 1)
	run := w.finalize(w.prepare(request), report)
	publishAssigned(t, w, run, map[string][]string{findingID: {w.tasks[member]}})
	return fixAssignedFinding(t, w, run, report, member, findingID, dispatchID, fix, nextRun)
}

func fixAssignedFinding(t *testing.T, w *coordWorld, run board.ReviewRun, report string, member int, findingID, dispatchID, fix, nextRun string) api.ReviewPrepare {
	t.Helper()
	advance := submitAssignedFix(t, w, run, report, member, findingID, dispatchID, fix)
	next := w.prepareRequest(nextRun, run.BatchID, 0, required())
	next.Input.Base = run.Base
	next.Input.PreviousRunID, next.Input.ReviewedCommit, next.Input.Commit = run.RunID, run.Commit, fix
	next.Advance = &advance
	return next
}

func submitAssignedFix(t *testing.T, w *coordWorld, run board.ReviewRun, report string, member int, findingID, dispatchID, fix string) board.ReviewAdvance {
	t.Helper()
	ctx := t.Context()
	batch := run.BatchID
	host, holder, id := w.hosts[member], w.holder(member), w.tasks[member]
	advance := board.ReviewAdvance{PreviousTarget: run.Commit, Target: fix, Reason: "member addressed " + findingID, Deliveries: map[string]string{fix: id}}
	raw, err := w.coordinator.ReviewResource(ctx, "batches", batch)
	testassert.NoErr(t, err)

	var current board.ReviewBatch
	testassert.NoErr(t, json.Unmarshal(raw, &current))

	req := board.ReviewBatchAdvance{BatchID: batch, ExpectedRevision: current.Revision, Advance: advance}
	_, err = w.coordinator.ReviewAction(ctx, "", "advance", req, w.proof())
	requireMessageParts(t, err, api.CodeBoardRejected, []string{"missing author disposition", findingID}, nil)

	input := board.DispatchInput{ID: dispatchID, TaskID: id, Kind: "fix", Message: "Fix the assigned finding", Base: run.Commit,
		Evidence: board.DispatchEvidence{Fix: &board.DispatchFixBinding{BatchID: batch, Findings: []board.DispatchFindingReference{{FindingRef: board.FindingRef{RunID: run.RunID, FindingID: findingID}, PreviousRunID: run.PreviousRunID}}}},
	}
	round, err := host.DispatchAction(ctx, "", id, "prepare", api.DispatchCommand{Input: &input, CardRevision: w.show(id).Revision}, holder)
	testassert.NoErr(t, err)
	testassert.NoErr(t, testassert.ErrOf(host.Move(ctx, "", id, api.Move{State: "working", Authorization: round.Authorization}, &holder)))

	disposition := board.ReviewDisposition{RecordID: dispatchID + "-disposition", RunID: run.RunID, BatchID: batch, TaskID: id, FindingID: findingID,
		Author: w.grants[member].Claim.Owner, ReportHash: board.ReviewDigest([]byte(report)), Original: "needs a fix", Status: "fixed", Basis: "applied correction", FixCommit: fix, Verification: "regression passes", Authorization: &round.Authorization}
	testassert.NoErr(t, testassert.ErrOf(host.ReviewAction(ctx, "", "disposition", server.ReviewDispositionSubmission{Disposition: disposition, ExpectedRevision: w.show(id).Revision}, &holder)))

	stageDelivery(t, host, w.grants[member], fix)
	testassert.NoErr(t, testassert.ErrOf(host.Move(ctx, "", id, api.Move{State: "review", DeliveryCommit: fix, Authorization: round.Authorization}, &holder)))

	return advance
}

type crossRoundPreparedFixture struct {
	w         *coordWorld
	plan      board.ReviewPlan
	batchID   string
	shared    board.ReviewRun
	targetB   string
	confirmed board.ReviewDisposition
	authorRef board.DispatchAuthorReference
}

func requireBoardError(t *testing.T, err error, wantCode, wantBoardCode string) {
	t.Helper()
	var apiErr *api.Error
	testassert.False(t, !errors.As(err, &apiErr) || apiErr.Code != wantCode || apiErr.BoardCode != wantBoardCode, "want %s (%s), got %v", wantCode, wantBoardCode, err)
}

func setupTwoMemberCrossRoundConfirmed(t *testing.T) crossRoundPreparedFixture {
	t.Helper()
	ctx := t.Context()
	w := newCoordWorld(t, func(spec *worldSpec) { spec.working = [2]bool{true, true} })
	for i, id := range w.tasks {
		recordNoResiduals(t, w.hosts[i], id, w.holder(i))
		w.toReview(i)
	}
	plan := w.plan("cross-round-prepared", required(), coordBase, coordTarget)
	plan.Sealed = false
	testassert.NoErr(t, w.writePlan(plan, "", w.proof()))

	batchID := plan.Batches[0].BatchID
	start := w.prepareRequest("shared-round-1", batchID, 0, required())
	start.Input.Base, start.Input.Commit = coordBase, coordTarget
	shared := w.finalize(w.prepare(start), findingReport)
	publishAssigned(t, w, shared, map[string][]string{"PM-01": w.tasks})

	targetB := strings.Repeat("e", 40)
	submitAssignedFix(t, w, shared, findingReport, 0, "PM-01", "fix-m0-round-1", targetB)

	m1 := w.tasks[1]
	host1, holder1 := w.hosts[1], w.holder(1)
	testassert.NoErr(t, testassert.ErrOf(host1.Move(ctx, "", m1, api.Move{State: "working"}, &holder1)))

	confirmed := board.ReviewDisposition{
		RecordID:   "m1-confirmed-pm01",
		RunID:      shared.RunID,
		BatchID:    batchID,
		TaskID:     m1,
		FindingID:  "PM-01",
		Author:     w.grants[1].Claim.Owner,
		ReportHash: board.ReviewDigest([]byte(findingReport)),
		Original:   "needs a fix",
		Status:     "confirmed",
		Basis:      "confirmed finding, fix pending next round",
	}
	testassert.NoErr(t, testassert.ErrOf(host1.ReviewAction(ctx, "", "disposition", server.ReviewDispositionSubmission{Disposition: confirmed, ExpectedRevision: w.show(m1).Revision}, &holder1)))

	w.toReview(1)

	rawBatch, err := w.coordinator.ReviewResource(ctx, "batches", batchID)
	testassert.NoErr(t, err)

	var current board.ReviewBatch
	testassert.NoErr(t, json.Unmarshal(rawBatch, &current))

	advanceReq := board.ReviewBatchAdvance{
		BatchID:          batchID,
		ExpectedRevision: current.Revision,
		Advance:          board.ReviewAdvance{PreviousTarget: shared.Commit, Target: targetB, Reason: "member 0 fixed PM-01 while member 1 confirmed it", Deliveries: map[string]string{targetB: w.tasks[0]}},
	}
	testassert.NoErr(t, testassert.ErrOf(w.coordinator.ReviewAction(ctx, "", "advance", advanceReq, w.proof())))

	authorRef := board.DispatchAuthorReference{
		Finding:  board.FindingRef{RunID: shared.RunID, FindingID: "PM-01"},
		RecordID: confirmed.RecordID,
		Author:   confirmed.Author,
		Artifact: board.ArtifactReference{TaskID: m1, Path: "reviews/" + shared.RunID + "/dispositions/" + confirmed.RecordID + ".json"},
	}

	staleInput := board.DispatchInput{
		ID:       "m1-stale-base",
		TaskID:   m1,
		Kind:     "fix",
		Message:  "Stale base must be rejected after advance",
		Base:     shared.Commit,
		Evidence: board.DispatchEvidence{Fix: &board.DispatchFixBinding{BatchID: batchID, Findings: []board.DispatchFindingReference{{FindingRef: board.FindingRef{RunID: shared.RunID, FindingID: "PM-01"}, PreviousRunID: shared.PreviousRunID}}, Authors: []board.DispatchAuthorReference{authorRef}}},
	}
	_, err = host1.DispatchAction(ctx, "", m1, "prepare", api.DispatchCommand{Input: &staleInput, CardRevision: w.show(m1).Revision}, holder1)
	requireBoardError(t, err, api.CodeBoardRejected, "board.dispatch_evidence_invalid")

	return crossRoundPreparedFixture{w: w, plan: plan, batchID: batchID, shared: shared, targetB: targetB, confirmed: confirmed, authorRef: authorRef}
}

func (fx crossRoundPreparedFixture) fixInput(dispatchID string, expired bool) board.DispatchInput {
	in := board.DispatchInput{
		ID:      dispatchID,
		TaskID:  fx.w.tasks[1],
		Kind:    "fix",
		Message: "Fix confirmed finding PM-01 on current target B",
		Base:    fx.targetB,
		Evidence: board.DispatchEvidence{Fix: &board.DispatchFixBinding{
			BatchID:  fx.batchID,
			Findings: []board.DispatchFindingReference{{FindingRef: board.FindingRef{RunID: fx.shared.RunID, FindingID: "PM-01"}, PreviousRunID: fx.shared.PreviousRunID}},
			Authors:  []board.DispatchAuthorReference{fx.authorRef},
		}},
	}
	if expired {
		in.CreatedAt = fx.w.f.clock.now().Add(-10 * time.Minute)
		in.ConfirmBy = in.CreatedAt.Add(5 * time.Minute)
	}
	return in
}

func (fx crossRoundPreparedFixture) fixedDisposition(recordID, fixCommit string, auth board.ExecutionAuthorization) board.ReviewDisposition {
	return board.ReviewDisposition{
		RecordID:         recordID,
		PreviousRecordID: fx.confirmed.RecordID,
		RunID:            fx.shared.RunID,
		BatchID:          fx.batchID,
		TaskID:           fx.w.tasks[1],
		FindingID:        "PM-01",
		Author:           fx.w.grants[1].Claim.Owner,
		ReportHash:       board.ReviewDigest([]byte(findingReport)),
		Original:         "needs a fix",
		Status:           "fixed",
		Basis:            "resolved confirmed finding after accepting prepared fix dispatch",
		FixCommit:        fixCommit,
		Verification:     "cross-round regression passes",
		Authorization:    &auth,
	}
}

func TestTwoMemberCrossRoundPreparedFixDispatchWindowAndExpiry(t *testing.T) {
	t.Parallel()
	fixM1 := strings.Repeat("f", 40)

	t.Run("working_prepared", func(t *testing.T) {
		ctx := t.Context()
		fx := setupTwoMemberCrossRoundConfirmed(t)
		w, m1 := fx.w, fx.w.tasks[1]
		host1, holder1 := w.hosts[1], w.holder(1)
		testassert.NoErr(t, testassert.ErrOf(host1.Move(ctx, "", m1, api.Move{State: "working"}, &holder1)))

		inW := fx.fixInput("m1-fix-working", false)
		roundW, err := host1.DispatchAction(ctx, "", m1, "prepare", api.DispatchCommand{Input: &inW, CardRevision: w.show(m1).Revision}, holder1)
		testassert.NoErr(t, err)
		testassert.False(t, roundW.State != board.DispatchPrepared || roundW.Accepted != nil, "expected prepared dispatch before accept, got %+v", roundW)

		beforeCard := w.show(m1)
		testassert.Eq(t, beforeCard.State, "working", "expected member 1 in working, got %s", beforeCard.State)

		_, err = host1.ReviewAction(ctx, "", "disposition", server.ReviewDispositionSubmission{Disposition: fx.fixedDisposition("m1-fixed-working", fixM1, roundW.Authorization), ExpectedRevision: beforeCard.Revision}, &holder1)

		requireBoardError(t, err, api.CodeBoardRejected, "board.dispatch_conflict")
		afterRefusalCard := w.show(m1)
		testassert.False(t, afterRefusalCard.State != "working" || afterRefusalCard.Revision != beforeCard.Revision, "refused disposition mutated card: before=%+v after=%+v", beforeCard, afterRefusalCard)

		afterRefusalDisp, err := host1.Dispatch(ctx, m1, roundW.Input.ID)
		testassert.False(t, err != nil || afterRefusalDisp.State != board.DispatchPrepared || afterRefusalDisp.Accepted != nil || afterRefusalDisp.Revision != roundW.Revision, "refused disposition mutated dispatch: %+v, %v", afterRefusalDisp, err)
		testassert.NoErr(t, testassert.ErrOf(host1.Move(ctx, "", m1, api.Move{State: "working", Authorization: roundW.Authorization}, &holder1)))

		accW, err := host1.Dispatch(ctx, m1, roundW.Input.ID)
		testassert.NoErr(t, err)
		testassert.False(t, accW.State != board.DispatchAccepted || accW.Accepted == nil || accW.Authorization != roundW.Authorization, "expected accepted original round %+v, got %+v", roundW.Authorization, accW)

		accCard := w.show(m1)
		testassert.Eq(t, accCard.State, "working", "expected member 1 to remain in working after in-column accept, got %s", accCard.State)
		testassert.NoErr(t, testassert.ErrOf(host1.ReviewAction(ctx, "", "disposition", server.ReviewDispositionSubmission{Disposition: fx.fixedDisposition("m1-fixed-working", fixM1, roundW.Authorization), ExpectedRevision: accCard.Revision}, &holder1)))
	})

	t.Run("working_prepared_expired", func(t *testing.T) {
		ctx := t.Context()
		fx := setupTwoMemberCrossRoundConfirmed(t)
		w, m1 := fx.w, fx.w.tasks[1]
		host1, holder1 := w.hosts[1], w.holder(1)
		testassert.NoErr(t, testassert.ErrOf(host1.Move(ctx, "", m1, api.Move{State: "working"}, &holder1)))

		inExp := fx.fixInput("m1-fix-working-expired", true)
		expiredW, err := host1.DispatchAction(ctx, "", m1, "prepare", api.DispatchCommand{Input: &inExp, CardRevision: w.show(m1).Revision}, holder1)
		testassert.NoErr(t, err)
		testassert.False(t, expiredW.State != board.DispatchPrepared || expiredW.Accepted != nil, "expected prepared expired dispatch, got %+v", expiredW)

		beforeCard := w.show(m1)
		testassert.Eq(t, beforeCard.State, "working", "expected member 1 in working, got %s", beforeCard.State)

		_, err = host1.Move(ctx, "", m1, api.Move{State: "working", Authorization: expiredW.Authorization}, &holder1)
		requireBoardError(t, err, api.CodeBoardRejected, "board.dispatch_conflict")
		afterCard := w.show(m1)
		testassert.False(t, afterCard.State != "working" || afterCard.Revision != beforeCard.Revision, "expired accept refusal mutated card: before=%+v after=%+v", beforeCard, afterCard)

		afterDisp, err := host1.Dispatch(ctx, m1, expiredW.Input.ID)
		testassert.False(t, err != nil || afterDisp.State != board.DispatchPrepared || afterDisp.Accepted != nil || afterDisp.Revision != expiredW.Revision, "expired accept refusal mutated dispatch: %+v, %v", afterDisp, err)
	})

	t.Run("review_prepared", func(t *testing.T) {
		ctx := t.Context()
		fx := setupTwoMemberCrossRoundConfirmed(t)
		w, m1 := fx.w, fx.w.tasks[1]
		host1, holder1 := w.hosts[1], w.holder(1)

		inR := fx.fixInput("m1-fix-review", false)
		roundR, err := host1.DispatchAction(ctx, "", m1, "prepare", api.DispatchCommand{Input: &inR, CardRevision: w.show(m1).Revision}, holder1)
		testassert.NoErr(t, err)
		testassert.False(t, roundR.State != board.DispatchPrepared || roundR.Accepted != nil, "expected prepared dispatch before accept, got %+v", roundR)

		beforeCard := w.show(m1)
		testassert.Eq(t, beforeCard.State, "review", "expected member 1 in review, got %s", beforeCard.State)

		_, err = host1.ReviewAction(ctx, "", "disposition", server.ReviewDispositionSubmission{Disposition: fx.fixedDisposition("m1-fixed-review", fixM1, roundR.Authorization), ExpectedRevision: beforeCard.Revision}, &holder1)

		requireBoardError(t, err, api.CodeRevisionConflict, "board.transaction_conflict")
		afterRefusalCard := w.show(m1)
		testassert.False(t, afterRefusalCard.State != "review" || afterRefusalCard.Revision != beforeCard.Revision, "refused disposition mutated card: before=%+v after=%+v", beforeCard, afterRefusalCard)

		afterRefusalDisp, err := host1.Dispatch(ctx, m1, roundR.Input.ID)
		testassert.False(t, err != nil || afterRefusalDisp.State != board.DispatchPrepared || afterRefusalDisp.Accepted != nil || afterRefusalDisp.Revision != roundR.Revision, "refused disposition mutated dispatch: %+v, %v", afterRefusalDisp, err)
		testassert.NoErr(t, testassert.ErrOf(host1.Move(ctx, "", m1, api.Move{State: "working", Authorization: roundR.Authorization}, &holder1)))

		accR, err := host1.Dispatch(ctx, m1, roundR.Input.ID)
		testassert.NoErr(t, err)
		testassert.False(t, accR.State != board.DispatchAccepted || accR.Accepted == nil || accR.Authorization != roundR.Authorization, "expected accepted original round %+v, got %+v", roundR.Authorization, accR)

		accCard := w.show(m1)
		testassert.Eq(t, accCard.State, "working", "expected member 1 in working after cross-column accept, got %s", accCard.State)
		testassert.NoErr(t, testassert.ErrOf(host1.ReviewAction(ctx, "", "disposition", server.ReviewDispositionSubmission{Disposition: fx.fixedDisposition("m1-fixed-review", fixM1, roundR.Authorization), ExpectedRevision: accCard.Revision}, &holder1)))

		stageDelivery(t, host1, w.grants[1], fixM1)
		testassert.NoErr(t, testassert.ErrOf(host1.Move(ctx, "", m1, api.Move{State: "review", DeliveryCommit: fixM1, Authorization: roundR.Authorization}, &holder1)))

		next := w.prepareRequest("clean-after-prepared", fx.batchID, 0, required())
		next.Input.Base = fx.shared.Base
		next.Input.PreviousRunID, next.Input.ReviewedCommit, next.Input.Commit = fx.shared.RunID, fx.shared.Commit, fixM1
		next.Advance = &board.ReviewAdvance{PreviousTarget: fx.targetB, Target: fixM1, Reason: "member 1 completed confirmed PM-01 after accepting prepared dispatch", Deliveries: map[string]string{fixM1: m1}}

		clean := w.finalize(w.prepare(next), cleanReviewReport)
		publishAssigned(t, w, clean, map[string][]string{})
		w.closeBatch(fx.batchID, map[string]board.ReviewRoleConclusion{"PMQA": {RunID: clean.RunID, PassedAt: clean.Commit, Basis: "both members fixed PM-01"}})

		seal := board.ReviewPlanExtension{PlanID: fx.plan.PlanID, ExpectedRevision: readPlan(t, w.coordinator, fx.plan.PlanID).Revision, Seal: true, Author: "coordinator", Basis: "cross-round batch passed"}
		testassert.NoErr(t, testassert.ErrOf(w.coordinator.ReviewAction(ctx, "", "extend-plan", seal, w.proof())))

		final := integrate(t, w.coordinator, reviewDelivery(t, w, clean.Commit), "cross-round-prepared", *w.proof())
		finishGroupMembers(t, w, final)

		r0, err := w.hosts[0].TaskIntegration(ctx, w.tasks[0])
		testassert.NoErr(t, err)

		r1, err := w.hosts[1].TaskIntegration(ctx, w.tasks[1])
		testassert.NoErr(t, err)
		testassert.False(t, r0.ID != final.ID || r1.ID != final.ID || r0.ID != r1.ID, "expected one shared final receipt ID %s, got m0=%s m1=%s", final.ID, r0.ID, r1.ID)

		targetRec, err := w.coordinator.Integration(ctx, final.ID)
		testassert.False(t, err != nil || targetRec.ID != final.ID || targetRec.Phase != "integrated", "target integration record: %+v, %v", targetRec, err)
	})

	t.Run("review_prepared_expired", func(t *testing.T) {
		ctx := t.Context()
		fx := setupTwoMemberCrossRoundConfirmed(t)
		w, m1 := fx.w, fx.w.tasks[1]
		host1, holder1 := w.hosts[1], w.holder(1)

		inExp := fx.fixInput("m1-fix-review-expired", true)
		expiredR, err := host1.DispatchAction(ctx, "", m1, "prepare", api.DispatchCommand{Input: &inExp, CardRevision: w.show(m1).Revision}, holder1)
		testassert.NoErr(t, err)
		testassert.False(t, expiredR.State != board.DispatchPrepared || expiredR.Accepted != nil, "expected prepared expired dispatch, got %+v", expiredR)

		beforeCard := w.show(m1)
		testassert.Eq(t, beforeCard.State, "review", "expected member 1 in review, got %s", beforeCard.State)

		_, err = host1.Move(ctx, "", m1, api.Move{State: "working", Authorization: expiredR.Authorization}, &holder1)
		requireBoardError(t, err, api.CodeBoardRejected, "board.dispatch_conflict")
		afterCard := w.show(m1)
		testassert.False(t, afterCard.State != "review" || afterCard.Revision != beforeCard.Revision, "expired accept refusal mutated card: before=%+v after=%+v", beforeCard, afterCard)

		afterDisp, err := host1.Dispatch(ctx, m1, expiredR.Input.ID)
		testassert.False(t, err != nil || afterDisp.State != board.DispatchPrepared || afterDisp.Accepted != nil || afterDisp.Revision != expiredR.Revision, "expired accept refusal mutated dispatch: %+v, %v", afterDisp, err)
	})
}
