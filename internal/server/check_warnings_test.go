package server

import (
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestCheckRouteReturnsTerminalTargetMismatchAsWarning(t *testing.T) {
	t.Parallel()
	s, h := openTest(t, FastTempDir(t), nil)
	defer h.Close()
	defer s.Close()
	p, id := prepareTodo(t, h.URL)
	proj, err := s.project(p.ID())
	testassert.NoErr(t, err)
	planned, drifted := strings.Repeat("b", 40), strings.Repeat("c", 40)
	place := func(tx *board.Tx, state string) error {
		row, _, err := tx.GetTaskRow(id)
		if err != nil {
			return err
		}
		spec, _, err := tx.ReadDocument(id, "spec.md")
		if err != nil {
			return err
		}
		return tx.PutTaskRaw(id, state, row.Revision, row.OperationID, true, string(spec), row.ClaimJSON)
	}
	testassert.NoErr(t, proj.writeTx(t.Context(), func(tx *board.Tx) error {
		if err := place(tx, "working"); err != nil {
			return err
		}
		roles := map[string]string{"PMQA": "N/A: fixture", "Security": "N/A: fixture"}
		plan := board.ReviewPlan{Schema: 1, Sealed: true, PlanID: "plan", Author: "owner", Basis: "fixture", CWD: "/repo", ReportLanguage: "en", TaskIDs: []string{id}, Batches: []board.ReviewPlanBatch{{BatchID: "batch", TaskIDs: []string{id}, Base: strings.Repeat("a", 40), TargetCommit: drifted, Requirements: roles}}}
		if err := tx.CreateReviewPlanFull(plan, nil); err != nil {
			return err
		}
		view, err := tx.ReadReviewBatchView("batch")
		if err != nil {
			return err
		}
		req := board.ReviewCloseRequest{BatchID: "batch", ExpectedRevision: view.Batch.Revision, ViewHash: board.ReviewViewDigest(view), Author: "owner", Roles: map[string]board.ReviewRoleConclusion{}}
		edges, _, err := board.ReviewClosureEdges(view, req)
		if err != nil {
			return err
		}
		if _, err := tx.CloseReviewBatchFull(req, board.ReviewGitEvidence{CWD: "/repo", Head: drifted, VerifiedAt: time.Now().UTC().Format(time.RFC3339Nano), Edges: edges}); err != nil {
			return err
		}
		const group = "00000000-review-archive-group"
		raw, _, err := tx.ReadGroupDocument(group, "plans/plan.json")
		if err != nil {
			return err
		}
		driftedPlan := []byte(strings.ReplaceAll(string(raw), drifted, planned))
		if err := tx.PutDocument(id, "reviews/plan.json", driftedPlan); err != nil {
			return err
		}
		return tx.PutGroupDocument(group, "plans/plan.json", driftedPlan)
	}))

	active, err := p.Check(t.Context(), api.CheckQuery{All: true})
	testassert.NoErr(t, err)
	testassert.False(t, active.Code != 1 || len(active.Diagnostics) != 1 || len(active.Warnings) != 0, "active card: %+v", active)

	testassert.NoErr(t, proj.writeTx(t.Context(), func(tx *board.Tx) error { return place(tx, "done") }))
	closed, err := p.Check(t.Context(), api.CheckQuery{All: true})
	testassert.NoErr(t, err)
	testassert.False(t, closed.Code != 0 || len(closed.Diagnostics) != 0 || len(closed.Warnings) != 1, "terminal card: %+v", closed)
	for _, part := range []string{id, "batch", planned, drifted} {
		testassert.Contains(t, closed.Warnings[0], part)
	}
	testassert.Contains(t, closed.Output, config.Text("check.warning_count", "1"))
}
