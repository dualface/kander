package boardtest

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/testassert"
)

type Reviewed struct {
	BatchID   string
	RunID     string
	FindingID string
	Commit    string
}

func OpenMemoryStore(tb testing.TB) *board.Store {
	tb.Helper()
	store, err := board.OpenMemory()
	testassert.NoErr(tb, err, "open memory store")
	tb.Cleanup(func() { _ = store.Close() })
	return store
}

func MustWrite(tb testing.TB, store *board.Store, fn func(*board.Tx) error) {
	tb.Helper()
	testassert.NoErr(tb, store.Write(tb.Context(), fn), "sqlite write")
}

func MustRead(tb testing.TB, store *board.Store, fn func(*board.ReadTx) error) {
	tb.Helper()
	testassert.NoErr(tb, store.Read(tb.Context(), fn), "sqlite read")
}

func seedReviewedRun(t testing.TB, storePath string, plan *board.ReviewPlan, input board.ReviewInput, findings board.ReviewFindings, assignment board.ReviewAssignment) {
	t.Helper()
	data, err := json.MarshalIndent(findings, "", "  ")
	testassert.NoErr(t, err)
	report := []byte("```kander-findings\n" + string(data) + "\n```\n")
	originals := map[string][]byte{"task-context.md": []byte("task\n"), "review-context.md": []byte("context\n")}
	store, err := board.OpenStore(storePath)
	testassert.NoErr(t, err, "open sqlite store")
	defer func() { _ = store.Close() }()
	testassert.NoErr(t, store.Write(context.Background(), func(tx *board.Tx) error {
		if plan != nil {
			if err := tx.CreateReviewPlanFull(*plan, nil); err != nil {
				return err
			}
		}
		run, _, err := tx.PrepareReviewRunFull(input, nil, nil, nil, originals, "test")
		if err != nil {
			return err
		}
		run.LaunchStatus, run.ExecutionStatus = "started", "ok"
		if run, err = tx.FinalizeUploadedReview(run, report, nil); err != nil {
			return err
		}
		if _, err := tx.PublishReviewRunFull(run.RunID); err != nil {
			return err
		}
		return tx.AssignReviewFindings(assignment)
	}), "seed sqlite review")
}

func ReviewedFinding(t testing.TB, storePath, task string) Reviewed {
	t.Helper()
	r := Reviewed{BatchID: "batch-" + task, RunID: "run-" + task, FindingID: "PM-01", Commit: strings.Repeat("b", 40)}
	base := strings.Repeat("a", 40)
	plan := board.ReviewPlan{
		Schema: 1, Sealed: true, PlanID: "plan-" + task, Author: "coordinator", Basis: "fixture of review evidence", CWD: "/repo", ReportLanguage: "en",
		TaskIDs: []string{task},
		Batches: []board.ReviewPlanBatch{{BatchID: r.BatchID, TaskIDs: []string{task}, Base: base, TargetCommit: r.Commit, Requirements: map[string]string{"PMQA": "required", "Security": "N/A: fixture"}}},
	}
	input := board.ReviewInput{RunID: r.RunID, BatchID: r.BatchID, TaskIDs: []string{task}, Role: "PMQA", Reviewer: "codex", Model: "model", Effort: "high", CWD: "/repo", Base: base, Commit: r.Commit, ReportLanguage: "en"}
	findings := board.ReviewFindings{Findings: []board.ReviewFinding{{ID: r.FindingID, Tier: "medium", Text: "needs a fix", Evidence: "file.go:1"}}, NonBlocking: []board.ReviewFinding{}}
	assignment := board.ReviewAssignment{RunID: r.RunID, BatchID: r.BatchID, Author: "coordinator", Basis: "assigned by scope", Items: map[string][]string{r.FindingID: {task}}}
	seedReviewedRun(t, storePath, &plan, input, findings, assignment)
	return r
}

func Successor(t testing.TB, storePath, task string, prev Reviewed) Reviewed {
	t.Helper()
	next := Reviewed{BatchID: prev.BatchID, RunID: "next-" + prev.RunID, FindingID: "PM-02", Commit: prev.Commit}
	input := board.ReviewInput{RunID: next.RunID, BatchID: next.BatchID, PreviousRunID: prev.RunID, ReviewedCommit: prev.Commit, TaskIDs: []string{task}, Role: "PMQA", Reviewer: "codex", Model: "model", Effort: "high", CWD: "/repo", Base: strings.Repeat("a", 40), Commit: next.Commit, ReportLanguage: "en"}
	findings := board.ReviewFindings{Findings: []board.ReviewFinding{{ID: next.FindingID, Tier: "medium", Text: "still open", Evidence: "file.go:2", Lineage: &board.FindingRef{RunID: prev.RunID, FindingID: prev.FindingID}}}, NonBlocking: []board.ReviewFinding{}}
	assignment := board.ReviewAssignment{RunID: next.RunID, BatchID: next.BatchID, Author: "coordinator", Basis: "assigned by scope", Items: map[string][]string{next.FindingID: {task}}}
	seedReviewedRun(t, storePath, nil, input, findings, assignment)
	return next
}
