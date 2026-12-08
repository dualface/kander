package server_test

import (
	"encoding/json"
	"strings"
	"testing"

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
	ctx := t.Context()
	host, holder, id := w.hosts[0], w.holder(0), w.tasks[0]
	const report = "REWORK\n```kander-findings\n{\"FINDINGS\":[{\"id\":\"PM-01\",\"tier\":\"high\",\"text\":\"needs a fix\",\"evidence\":\"test.go:1\"}],\"NON_BLOCKING\":[]}\n```\n"
	run := w.finalize(w.prepareRun("first-pmqa", batch, 0, required()), report)
	publishAssigned(t, w, run, map[string][]string{"PM-01": {id}})
	fix := strings.Repeat("e", 40)
	advance := board.ReviewAdvance{PreviousTarget: run.Commit, Target: fix, Reason: "member addressed PM-01", Deliveries: map[string]string{fix: id}}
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
	requireMessageParts(t, err, api.CodeBoardRejected, []string{"missing author disposition", "PM-01"}, nil)

	input := board.DispatchInput{ID: "fix-round", TaskID: id, Kind: "fix", Message: "Fix the assigned finding", Base: run.Commit,
		Evidence: board.DispatchEvidence{Fix: &board.DispatchFixBinding{BatchID: batch,
			Findings: []board.DispatchFindingReference{{FindingRef: board.FindingRef{RunID: run.RunID, FindingID: "PM-01"}}}}}}
	round, err := host.DispatchAction(ctx, "", id, "prepare", api.DispatchCommand{Input: &input, CardRevision: w.show(id).Revision}, holder)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := host.Move(ctx, "", id, api.Move{State: "working", Authorization: round.Authorization}, &holder); err != nil {
		t.Fatal(err)
	}
	disposition := board.ReviewDisposition{RecordID: "fix-pm-01", RunID: run.RunID, BatchID: batch, TaskID: id, FindingID: "PM-01",
		Author: w.grants[0].Claim.Owner, ReportHash: board.ReviewDigest([]byte(report)), Original: "needs a fix", Status: "fixed", Basis: "applied correction", FixCommit: fix, Verification: "regression passes", Authorization: &round.Authorization}
	if _, err := host.ReviewAction(ctx, "", "disposition", server.ReviewDispositionSubmission{Disposition: disposition, ExpectedRevision: w.show(id).Revision}, &holder); err != nil {
		t.Fatal(err)
	}
	stageDelivery(t, host, w.grants[0], fix)
	if _, err := host.Move(ctx, "", id, api.Move{State: "review", DeliveryCommit: fix, Authorization: round.Authorization}, &holder); err != nil {
		t.Fatal(err)
	}
	next := w.prepareRequest("second-pmqa", batch, 0, required())
	next.Input.PreviousRunID, next.Input.ReviewedCommit, next.Input.Commit = run.RunID, run.Commit, fix
	next.Advance = &advance
	return next
}
