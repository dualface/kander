package board

import (
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/testassert"
)

func TestSQLiteLegacyReviewRunRefusedAfterCycleChange(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store := openMemStore(t)

	now := time.Date(2026, 12, 15, 16, 0, 0, 0, time.UTC)
	store.WithClock(func() time.Time { return now })

	taskID := "20261215-cycle-legacy-task"
	baseSHA := strings.Repeat("1", 40)
	targetSHA := strings.Repeat("2", 40)
	cleanReport := []byte("```kander-findings\n{\"FINDINGS\":[],\"NON_BLOCKING\":[]}\n```\n")

	testassert.NoErr(t, store.Write(ctx, func(tx *Tx) error {
		spec := testCardSpec("Cycle Legacy", "")
		testassert.NoErr(t, tx.PutTaskRaw(taskID, "todo", 1, "op-1", true, spec, "null"))
		_, rec1, err := tx.BeginTaskStart(taskID, TaskStartInput{Owner: "agent-1", Session: "s1", Window: "w1"})
		testassert.NoErr(t, err)
		testassert.NoErr(t, testassert.ErrOf(tx.ConfirmTaskStart(taskID, rec1.ID, "w1", nil)))
		plan := ReviewPlan{
			Schema:  1,
			PlanID:  "cy-plan-1",
			Author:  "coord",
			Basis:   "legacy test",
			CWD:     "/repo",
			TaskIDs: []string{taskID},
			Batches: []ReviewPlanBatch{{BatchID: "cy-b1", TaskIDs: []string{taskID}, Base: baseSHA, TargetCommit: targetSHA, Requirements: map[string]string{"PMQA": "required", "Security": "N/A: repo exception"}}},
		}
		testassert.NoErr(t, testassert.ErrOf(tx.CreateReviewPlan(plan, nil)))

		run, _, err := tx.PrepareReviewRun(ReviewInput{RunID: "cy-run-legacy", BatchID: "cy-b1", TaskIDs: []string{taskID}, Role: "PMQA", ReportLanguage: "en", Base: baseSHA, Commit: targetSHA}, map[string][]byte{"prompt.txt": []byte("p")}, "2.0.0")

		testassert.NoErr(t, err)
		run.ExecutionStatus = "ok"
		run.MemberCycles = nil
		testassert.NoErr(t, testassert.ErrOf(tx.FinalizeReviewRun(run, cleanReport, nil)))
		testassert.NoErr(t, testassert.ErrOf(tx.PublishReviewRun("cy-run-legacy")))

		sOld, err := tx.Snapshot(taskID)
		testassert.NoErr(t, err)
		oldCycle := planCycle(sOld)
		newText, err := NewClaimMetadata(sOld.Text)
		testassert.NoErr(t, err)
		newText, err = setMetadata(newText, FieldStartedAt, "2026-12-15 16:05")
		testassert.NoErr(t, err)
		testassert.NoErr(t, tx.PutDocument(taskID, "spec.md", []byte(newText)))
		sNew, err := tx.Snapshot(taskID)
		testassert.NoErr(t, err)
		newCycle := planCycle(sNew)
		testassert.NotEq(t, newCycle, oldCycle, "expected distinct cycle after reclaim")

		if err := tx.appendExecutionTransitionTx(ExecutionTransition{
			TaskID:     taskID,
			Kind:       TransitionRecover,
			FromRecord: rec1.ID,
			ToRecord:   rec1.ID,
			FromStatus: ExecutionRunning,
			FromCycle:  oldCycle,
			ToCycle:    newCycle,
			OldOwner:   rec1.Owner,
			NewOwner:   rec1.Owner,
			OldSession: rec1.Session,
			NewSession: rec1.Session,
			OldWindow:  rec1.Window,
			NewWindow:  rec1.Window,
		}); err != nil {
			return err
		}
		testassert.NoErr(t, testassert.ErrOf(tx.ExtendReviewPlan(ReviewPlanExtension{PlanID: "cy-plan-1", ExpectedRevision: 1, Author: "coord", Basis: "rebind cycle", RebindCycles: map[string]string{taskID: newCycle}}, nil)))

		v, err := tx.AggregateReviewBatch("cy-b1")
		testassert.NoErr(t, err)
		closeReq := ReviewCloseRequest{BatchID: "cy-b1", ExpectedRevision: 1, ViewHash: ReviewViewDigest(v), Author: "coord", Roles: map[string]ReviewRoleConclusion{"PMQA": {RunID: "cy-run-legacy", PassedAt: targetSHA, Basis: "legacy run"}}}

		edges, _, err := ReviewClosureEdges(v, closeReq)
		testassert.NoErr(t, err)
		testassert.Err(t, testassert.ErrOf(tx.CloseReviewBatch(closeReq, ReviewGitEvidence{CWD: "/repo", Head: targetSHA, VerifiedAt: now.Format(time.RFC3339Nano), Edges: edges})), "expected legacy run without MemberCycles to be rejected after cycle change")

		runNew, _, err := tx.PrepareReviewRun(ReviewInput{RunID: "cy-run-current", BatchID: "cy-b1", PreviousRunID: "cy-run-legacy", TaskIDs: []string{taskID}, Role: "PMQA", ReportLanguage: "en", Base: baseSHA, Commit: targetSHA}, map[string][]byte{"prompt.txt": []byte("p2")}, "2.0.0")
		testassert.NoErr(t, err)
		runNew.ExecutionStatus = "ok"
		testassert.NoErr(t, testassert.ErrOf(tx.FinalizeReviewRun(runNew, cleanReport, nil)))
		testassert.NoErr(t, testassert.ErrOf(tx.PublishReviewRun("cy-run-current")))
		v2, err := tx.AggregateReviewBatch("cy-b1")
		testassert.NoErr(t, err)
		closeReq2 := ReviewCloseRequest{BatchID: "cy-b1", ExpectedRevision: 1, ViewHash: ReviewViewDigest(v2), Author: "coord", Roles: map[string]ReviewRoleConclusion{"PMQA": {RunID: "cy-run-current", PassedAt: targetSHA, Basis: "current cycle"}}}

		edges2, _, err := ReviewClosureEdges(v2, closeReq2)
		testassert.NoErr(t, err)
		testassert.NoErr(t, testassert.ErrOf(tx.CloseReviewBatch(closeReq2, ReviewGitEvidence{CWD: "/repo", Head: targetSHA, VerifiedAt: now.Format(time.RFC3339Nano), Edges: edges2})))
		return nil
	}))
}
