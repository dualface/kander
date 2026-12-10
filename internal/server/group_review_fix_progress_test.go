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
	if err := w.publish(run); err != nil {
		t.Fatal(err)
	}
	assignment := board.ReviewAssignment{RunID: run.RunID, BatchID: run.BatchID, Author: "coordinator", Basis: "reviewed findings", Items: items}
	if _, err := w.coordinator.ReviewAction(t.Context(), "", "assign", assignment, w.proof()); err != nil {
		t.Fatal(err)
	}
}

// An assigned finding requires a holder decision. Bind the correction, delivery
// and new review to the original run before either member can finish.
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
	if err != nil {
		t.Fatal(err)
	}
	var current board.ReviewBatch
	if err := json.Unmarshal(raw, &current); err != nil {
		t.Fatal(err)
	}
	req := board.ReviewBatchAdvance{BatchID: batch, ExpectedRevision: current.Revision, Advance: advance}
	_, err = w.coordinator.ReviewAction(ctx, "", "advance", req, w.proof())
	requireMessageParts(t, err, api.CodeBoardRejected, []string{"missing author disposition", findingID}, nil)

	input := board.DispatchInput{ID: dispatchID, TaskID: id, Kind: "fix", Message: "Fix the assigned finding", Base: run.Commit,
		Evidence: board.DispatchEvidence{Fix: &board.DispatchFixBinding{BatchID: batch,
			Findings: []board.DispatchFindingReference{{FindingRef: board.FindingRef{RunID: run.RunID, FindingID: findingID}, PreviousRunID: run.PreviousRunID}}}}}
	round, err := host.DispatchAction(ctx, "", id, "prepare", api.DispatchCommand{Input: &input, CardRevision: w.show(id).Revision}, holder)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := host.Move(ctx, "", id, api.Move{State: "working", Authorization: round.Authorization}, &holder); err != nil {
		t.Fatal(err)
	}
	disposition := board.ReviewDisposition{RecordID: dispatchID + "-disposition", RunID: run.RunID, BatchID: batch, TaskID: id, FindingID: findingID,
		Author: w.grants[member].Claim.Owner, ReportHash: board.ReviewDigest([]byte(report)), Original: "needs a fix", Status: "fixed", Basis: "applied correction", FixCommit: fix, Verification: "regression passes", Authorization: &round.Authorization}
	if _, err := host.ReviewAction(ctx, "", "disposition", server.ReviewDispositionSubmission{Disposition: disposition, ExpectedRevision: w.show(id).Revision}, &holder); err != nil {
		t.Fatal(err)
	}
	stageDelivery(t, host, w.grants[member], fix)
	if _, err := host.Move(ctx, "", id, api.Move{State: "review", DeliveryCommit: fix, Authorization: round.Authorization}, &holder); err != nil {
		t.Fatal(err)
	}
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
	if !errors.As(err, &apiErr) || apiErr.Code != wantCode || apiErr.BoardCode != wantBoardCode {
		t.Fatalf("want %s (%s), got %v", wantCode, wantBoardCode, err)
	}
}

// setupTwoMemberCrossRoundConfirmed sets up a two-member group with shared
// finding PM-01 on batch target A: member 0 submits a fix at target B and
// returns to review, member 1 enters working, records a confirmed disposition,
// and returns to review (no bound dispatch) so the coordinator can advance the
// batch from A to B, and reusing stale base A for a new fix dispatch is
// confirmed refused.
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
	if err := w.writePlan(plan, "", w.proof()); err != nil {
		t.Fatal(err)
	}
	batchID := plan.Batches[0].BatchID
	start := w.prepareRequest("shared-round-1", batchID, 0, required())
	start.Input.Base, start.Input.Commit = coordBase, coordTarget
	shared := w.finalize(w.prepare(start), findingReport)
	publishAssigned(t, w, shared, map[string][]string{"PM-01": w.tasks})

	targetB := strings.Repeat("e", 40)
	submitAssignedFix(t, w, shared, findingReport, 0, "PM-01", "fix-m0-round-1", targetB)

	m1 := w.tasks[1]
	host1, holder1 := w.hosts[1], w.holder(1)
	if _, err := host1.Move(ctx, "", m1, api.Move{State: "working"}, &holder1); err != nil {
		t.Fatal(err)
	}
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
	if _, err := host1.ReviewAction(ctx, "", "disposition", server.ReviewDispositionSubmission{
		Disposition: confirmed, ExpectedRevision: w.show(m1).Revision,
	}, &holder1); err != nil {
		t.Fatal(err)
	}
	w.toReview(1)

	rawBatch, err := w.coordinator.ReviewResource(ctx, "batches", batchID)
	if err != nil {
		t.Fatal(err)
	}
	var current board.ReviewBatch
	if err := json.Unmarshal(rawBatch, &current); err != nil {
		t.Fatal(err)
	}
	advanceReq := board.ReviewBatchAdvance{
		BatchID:          batchID,
		ExpectedRevision: current.Revision,
		Advance: board.ReviewAdvance{
			PreviousTarget: shared.Commit,
			Target:         targetB,
			Reason:         "member 0 fixed PM-01 while member 1 confirmed it",
			Deliveries:     map[string]string{targetB: w.tasks[0]},
		},
	}
	if _, err := w.coordinator.ReviewAction(ctx, "", "advance", advanceReq, w.proof()); err != nil {
		t.Fatal(err)
	}

	authorRef := board.DispatchAuthorReference{
		Finding:  board.FindingRef{RunID: shared.RunID, FindingID: "PM-01"},
		RecordID: confirmed.RecordID,
		Author:   confirmed.Author,
		Artifact: board.ArtifactReference{
			TaskID: m1,
			Path:   "reviews/" + shared.RunID + "/dispositions/" + confirmed.RecordID + ".json",
		},
	}

	staleInput := board.DispatchInput{
		ID:      "m1-stale-base",
		TaskID:  m1,
		Kind:    "fix",
		Message: "Stale base must be rejected after advance",
		Base:    shared.Commit,
		Evidence: board.DispatchEvidence{Fix: &board.DispatchFixBinding{
			BatchID:  batchID,
			Findings: []board.DispatchFindingReference{{FindingRef: board.FindingRef{RunID: shared.RunID, FindingID: "PM-01"}, PreviousRunID: shared.PreviousRunID}},
			Authors:  []board.DispatchAuthorReference{authorRef},
		}},
	}
	_, err = host1.DispatchAction(ctx, "", m1, "prepare", api.DispatchCommand{Input: &staleInput, CardRevision: w.show(m1).Revision}, holder1)
	requireBoardError(t, err, api.CodeBoardRejected, "board.dispatch_evidence_invalid")

	return crossRoundPreparedFixture{
		w:         w,
		plan:      plan,
		batchID:   batchID,
		shared:    shared,
		targetB:   targetB,
		confirmed: confirmed,
		authorRef: authorRef,
	}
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
		in.CreatedAt = time.Now().UTC().Add(-10 * time.Minute)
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
	fixM1 := strings.Repeat("f", 40)

	t.Run("working_prepared", func(t *testing.T) {
		ctx := t.Context()
		fx := setupTwoMemberCrossRoundConfirmed(t)
		w, m1 := fx.w, fx.w.tasks[1]
		host1, holder1 := w.hosts[1], w.holder(1)
		if _, err := host1.Move(ctx, "", m1, api.Move{State: "working"}, &holder1); err != nil {
			t.Fatal(err)
		}

		inW := fx.fixInput("m1-fix-working", false)
		roundW, err := host1.DispatchAction(ctx, "", m1, "prepare", api.DispatchCommand{Input: &inW, CardRevision: w.show(m1).Revision}, holder1)
		if err != nil {
			t.Fatal(err)
		}
		if roundW.State != board.DispatchPrepared || roundW.Accepted != nil {
			t.Fatalf("expected prepared dispatch before accept, got %+v", roundW)
		}

		// In working + DispatchPrepared, direct disposition hits tx.requireExecution
		// and fails with board.dispatch_conflict while preserving state and revision.
		beforeCard := w.show(m1)
		if beforeCard.State != "working" {
			t.Fatalf("expected member 1 in working, got %s", beforeCard.State)
		}
		_, err = host1.ReviewAction(ctx, "", "disposition", server.ReviewDispositionSubmission{
			Disposition:      fx.fixedDisposition("m1-fixed-working", fixM1, roundW.Authorization),
			ExpectedRevision: beforeCard.Revision,
		}, &holder1)
		requireBoardError(t, err, api.CodeBoardRejected, "board.dispatch_conflict")
		afterRefusalCard := w.show(m1)
		if afterRefusalCard.State != "working" || afterRefusalCard.Revision != beforeCard.Revision {
			t.Fatalf("refused disposition mutated card: before=%+v after=%+v", beforeCard, afterRefusalCard)
		}
		afterRefusalDisp, err := host1.Dispatch(ctx, m1, roundW.Input.ID)
		if err != nil || afterRefusalDisp.State != board.DispatchPrepared || afterRefusalDisp.Accepted != nil || afterRefusalDisp.Revision != roundW.Revision {
			t.Fatalf("refused disposition mutated dispatch: %+v, %v", afterRefusalDisp, err)
		}

		// Within deadline, same-column Move(working) accepts the original prepared
		// round without re-preparing, allowing linked fixed disposition submission.
		if _, err := host1.Move(ctx, "", m1, api.Move{State: "working", Authorization: roundW.Authorization}, &holder1); err != nil {
			t.Fatal(err)
		}
		accW, err := host1.Dispatch(ctx, m1, roundW.Input.ID)
		if err != nil {
			t.Fatal(err)
		}
		if accW.State != board.DispatchAccepted || accW.Accepted == nil || accW.Authorization != roundW.Authorization {
			t.Fatalf("expected accepted original round %+v, got %+v", roundW.Authorization, accW)
		}
		accCard := w.show(m1)
		if accCard.State != "working" {
			t.Fatalf("expected member 1 to remain in working after in-column accept, got %s", accCard.State)
		}
		if _, err := host1.ReviewAction(ctx, "", "disposition", server.ReviewDispositionSubmission{
			Disposition:      fx.fixedDisposition("m1-fixed-working", fixM1, roundW.Authorization),
			ExpectedRevision: accCard.Revision,
		}, &holder1); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("working_prepared_expired", func(t *testing.T) {
		ctx := t.Context()
		fx := setupTwoMemberCrossRoundConfirmed(t)
		w, m1 := fx.w, fx.w.tasks[1]
		host1, holder1 := w.hosts[1], w.holder(1)
		if _, err := host1.Move(ctx, "", m1, api.Move{State: "working"}, &holder1); err != nil {
			t.Fatal(err)
		}

		inExp := fx.fixInput("m1-fix-working-expired", true)
		expiredW, err := host1.DispatchAction(ctx, "", m1, "prepare", api.DispatchCommand{Input: &inExp, CardRevision: w.show(m1).Revision}, holder1)
		if err != nil {
			t.Fatal(err)
		}
		if expiredW.State != board.DispatchPrepared || expiredW.Accepted != nil {
			t.Fatalf("expected prepared expired dispatch, got %+v", expiredW)
		}

		beforeCard := w.show(m1)
		if beforeCard.State != "working" {
			t.Fatalf("expected member 1 in working, got %s", beforeCard.State)
		}
		_, err = host1.Move(ctx, "", m1, api.Move{State: "working", Authorization: expiredW.Authorization}, &holder1)
		requireBoardError(t, err, api.CodeBoardRejected, "board.dispatch_conflict")
		afterCard := w.show(m1)
		if afterCard.State != "working" || afterCard.Revision != beforeCard.Revision {
			t.Fatalf("expired accept refusal mutated card: before=%+v after=%+v", beforeCard, afterCard)
		}
		afterDisp, err := host1.Dispatch(ctx, m1, expiredW.Input.ID)
		if err != nil || afterDisp.State != board.DispatchPrepared || afterDisp.Accepted != nil || afterDisp.Revision != expiredW.Revision {
			t.Fatalf("expired accept refusal mutated dispatch: %+v, %v", afterDisp, err)
		}
	})

	t.Run("review_prepared", func(t *testing.T) {
		ctx := t.Context()
		fx := setupTwoMemberCrossRoundConfirmed(t)
		w, m1 := fx.w, fx.w.tasks[1]
		host1, holder1 := w.hosts[1], w.holder(1)

		inR := fx.fixInput("m1-fix-review", false)
		roundR, err := host1.DispatchAction(ctx, "", m1, "prepare", api.DispatchCommand{Input: &inR, CardRevision: w.show(m1).Revision}, holder1)
		if err != nil {
			t.Fatal(err)
		}
		if roundR.State != board.DispatchPrepared || roundR.Accepted != nil {
			t.Fatalf("expected prepared dispatch before accept, got %+v", roundR)
		}

		// In review + DispatchPrepared, direct disposition hits tx.Expect(..., "working", ...)
		// and returns CodeRevisionConflict (board.transaction_conflict) without mutating card or dispatch.
		beforeCard := w.show(m1)
		if beforeCard.State != "review" {
			t.Fatalf("expected member 1 in review, got %s", beforeCard.State)
		}
		_, err = host1.ReviewAction(ctx, "", "disposition", server.ReviewDispositionSubmission{
			Disposition:      fx.fixedDisposition("m1-fixed-review", fixM1, roundR.Authorization),
			ExpectedRevision: beforeCard.Revision,
		}, &holder1)
		requireBoardError(t, err, api.CodeRevisionConflict, "board.transaction_conflict")
		afterRefusalCard := w.show(m1)
		if afterRefusalCard.State != "review" || afterRefusalCard.Revision != beforeCard.Revision {
			t.Fatalf("refused disposition mutated card: before=%+v after=%+v", beforeCard, afterRefusalCard)
		}
		afterRefusalDisp, err := host1.Dispatch(ctx, m1, roundR.Input.ID)
		if err != nil || afterRefusalDisp.State != board.DispatchPrepared || afterRefusalDisp.Accepted != nil || afterRefusalDisp.Revision != roundR.Revision {
			t.Fatalf("refused disposition mutated dispatch: %+v, %v", afterRefusalDisp, err)
		}

		// Within deadline, cross-column Move(working) accepts the original prepared
		// round without re-preparing, submits fixed with PreviousRecordID, and completes
		// group delivery with one shared final receipt.
		if _, err := host1.Move(ctx, "", m1, api.Move{State: "working", Authorization: roundR.Authorization}, &holder1); err != nil {
			t.Fatal(err)
		}
		accR, err := host1.Dispatch(ctx, m1, roundR.Input.ID)
		if err != nil {
			t.Fatal(err)
		}
		if accR.State != board.DispatchAccepted || accR.Accepted == nil || accR.Authorization != roundR.Authorization {
			t.Fatalf("expected accepted original round %+v, got %+v", roundR.Authorization, accR)
		}
		accCard := w.show(m1)
		if accCard.State != "working" {
			t.Fatalf("expected member 1 in working after cross-column accept, got %s", accCard.State)
		}
		if _, err := host1.ReviewAction(ctx, "", "disposition", server.ReviewDispositionSubmission{
			Disposition:      fx.fixedDisposition("m1-fixed-review", fixM1, roundR.Authorization),
			ExpectedRevision: accCard.Revision,
		}, &holder1); err != nil {
			t.Fatal(err)
		}
		stageDelivery(t, host1, w.grants[1], fixM1)
		if _, err := host1.Move(ctx, "", m1, api.Move{State: "review", DeliveryCommit: fixM1, Authorization: roundR.Authorization}, &holder1); err != nil {
			t.Fatal(err)
		}

		next := w.prepareRequest("clean-after-prepared", fx.batchID, 0, required())
		next.Input.Base = fx.shared.Base
		next.Input.PreviousRunID, next.Input.ReviewedCommit, next.Input.Commit = fx.shared.RunID, fx.shared.Commit, fixM1
		next.Advance = &board.ReviewAdvance{
			PreviousTarget: fx.targetB,
			Target:         fixM1,
			Reason:         "member 1 completed confirmed PM-01 after accepting prepared dispatch",
			Deliveries:     map[string]string{fixM1: m1},
		}
		clean := w.finalize(w.prepare(next), cleanReviewReport)
		publishAssigned(t, w, clean, map[string][]string{})
		w.closeBatch(fx.batchID, map[string]board.ReviewRoleConclusion{
			"PMQA": {RunID: clean.RunID, PassedAt: clean.Commit, Basis: "both members fixed PM-01"},
		})
		seal := board.ReviewPlanExtension{
			PlanID:           fx.plan.PlanID,
			ExpectedRevision: readPlan(t, w.coordinator, fx.plan.PlanID).Revision,
			Seal:             true,
			Author:           "coordinator",
			Basis:            "cross-round batch passed",
		}
		if _, err := w.coordinator.ReviewAction(ctx, "", "extend-plan", seal, w.proof()); err != nil {
			t.Fatal(err)
		}
		final := integrate(t, w.coordinator, reviewDelivery(t, w, clean.Commit), "cross-round-prepared", *w.proof())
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
			t.Fatalf("expected one shared final receipt ID %s, got m0=%s m1=%s", final.ID, r0.ID, r1.ID)
		}
		targetRec, err := w.coordinator.Integration(ctx, final.ID)
		if err != nil || targetRec.ID != final.ID || targetRec.Phase != "integrated" {
			t.Fatalf("target integration record: %+v, %v", targetRec, err)
		}
	})

	t.Run("review_prepared_expired", func(t *testing.T) {
		ctx := t.Context()
		fx := setupTwoMemberCrossRoundConfirmed(t)
		w, m1 := fx.w, fx.w.tasks[1]
		host1, holder1 := w.hosts[1], w.holder(1)

		inExp := fx.fixInput("m1-fix-review-expired", true)
		expiredR, err := host1.DispatchAction(ctx, "", m1, "prepare", api.DispatchCommand{Input: &inExp, CardRevision: w.show(m1).Revision}, holder1)
		if err != nil {
			t.Fatal(err)
		}
		if expiredR.State != board.DispatchPrepared || expiredR.Accepted != nil {
			t.Fatalf("expected prepared expired dispatch, got %+v", expiredR)
		}

		beforeCard := w.show(m1)
		if beforeCard.State != "review" {
			t.Fatalf("expected member 1 in review, got %s", beforeCard.State)
		}
		_, err = host1.Move(ctx, "", m1, api.Move{State: "working", Authorization: expiredR.Authorization}, &holder1)
		requireBoardError(t, err, api.CodeBoardRejected, "board.dispatch_conflict")
		afterCard := w.show(m1)
		if afterCard.State != "review" || afterCard.Revision != beforeCard.Revision {
			t.Fatalf("expired accept refusal mutated card: before=%+v after=%+v", beforeCard, afterCard)
		}
		afterDisp, err := host1.Dispatch(ctx, m1, expiredR.Input.ID)
		if err != nil || afterDisp.State != board.DispatchPrepared || afterDisp.Accepted != nil || afterDisp.Revision != expiredR.Revision {
			t.Fatalf("expired accept refusal mutated dispatch: %+v, %v", afterDisp, err)
		}
	})
}
