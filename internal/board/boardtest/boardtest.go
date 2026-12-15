package boardtest

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/board"
)

type Reviewed struct {
	BatchID   string
	RunID     string
	FindingID string
	Commit    string
}

func isSQLitePath(root string) bool {
	if strings.HasSuffix(root, ".sqlite") {
		return true
	}
	info, err := os.Stat(root)
	return err == nil && !info.IsDir()
}

func ReviewedFinding(t testing.TB, root, task string) Reviewed {
	t.Helper()
	r := Reviewed{BatchID: "batch-" + task, RunID: "run-" + task, FindingID: "PM-01", Commit: strings.Repeat("b", 40)}
	base := strings.Repeat("a", 40)
	plan := board.ReviewPlan{
		Schema: 1, Sealed: true, PlanID: "plan-" + task, Author: "coordinator", Basis: "fixture of review evidence", CWD: "/repo", ReportLanguage: "en",
		TaskIDs: []string{task},
		Batches: []board.ReviewPlanBatch{{BatchID: r.BatchID, TaskIDs: []string{task}, Base: base, TargetCommit: r.Commit, Requirements: map[string]string{"PMQA": "required", "Security": "N/A: fixture"}}},
	}
	input := board.ReviewInput{RunID: r.RunID, BatchID: r.BatchID, TaskIDs: []string{task}, Role: "PMQA", Reviewer: "codex", Model: "model", Effort: "high", CWD: "/repo", Base: base, Commit: r.Commit, ReportLanguage: "en"}
	originals := map[string][]byte{"task-context.md": []byte("task\n"), "review-context.md": []byte("context\n")}
	findings := board.ReviewFindings{Findings: []board.ReviewFinding{{ID: r.FindingID, Tier: "medium", Text: "needs a fix", Evidence: "file.go:1"}}, NonBlocking: []board.ReviewFinding{}}
	data, err := json.MarshalIndent(findings, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	report := []byte("```kander-findings\n" + string(data) + "\n```\n")
	assignment := board.ReviewAssignment{RunID: r.RunID, BatchID: r.BatchID, Author: "coordinator", Basis: "assigned by scope", Items: map[string][]string{r.FindingID: {task}}}

	if isSQLitePath(root) {
		store, err := board.OpenStore(root)
		if err != nil {
			t.Fatalf("open sqlite store: %v", err)
		}
		defer func() { _ = store.Close() }()
		if err := store.Write(context.Background(), func(tx *board.Tx) error {
			if err := tx.CreateReviewPlanFull(plan, nil); err != nil {
				return err
			}
			run, _, err := tx.PrepareReviewRunFull(input, nil, nil, nil, originals, "test")
			if err != nil {
				return err
			}
			run.LaunchStatus, run.ExecutionStatus = "started", "ok"
			run, err = tx.FinalizeUploadedReview(run, report, nil)
			if err != nil {
				return err
			}
			if _, err := tx.PublishReviewRunFull(run.RunID); err != nil {
				t.Fatalf("publish run: %v", err)
			}
			return tx.AssignReviewFindings(assignment)
		}); err != nil {
			t.Fatalf("seed sqlite reviewed finding: %v", err)
		}
		return r
	}

	if err := board.CreateReviewPlan(root, plan); err != nil {
		t.Fatalf("review plan: %v", err)
	}
	run, _, err := board.PrepareReviewRun(root, input, nil, nil, originals, "test")
	if err != nil {
		t.Fatalf("prepare run: %v", err)
	}
	run.LaunchStatus, run.ExecutionStatus = "started", "ok"
	if run, err = board.FinalizeReviewRun(root, run, report); err != nil {
		t.Fatalf("finalize run: %v", err)
	}
	if _, failures, err := board.PublishReviewRun(root, run.RunID); err != nil || len(failures) > 0 {
		t.Fatalf("publish run: %v %v", err, failures)
	}
	if err = board.AssignReviewFindings(root, assignment); err != nil {
		t.Fatalf("assign findings: %v", err)
	}
	return r
}

func Successor(t testing.TB, root, task string, prev Reviewed) Reviewed {
	t.Helper()
	next := Reviewed{BatchID: prev.BatchID, RunID: "next-" + prev.RunID, FindingID: "PM-02", Commit: prev.Commit}
	input := board.ReviewInput{RunID: next.RunID, BatchID: next.BatchID, PreviousRunID: prev.RunID, ReviewedCommit: prev.Commit, TaskIDs: []string{task}, Role: "PMQA", Reviewer: "codex", Model: "model", Effort: "high", CWD: "/repo", Base: strings.Repeat("a", 40), Commit: next.Commit, ReportLanguage: "en"}
	originals := map[string][]byte{"task-context.md": []byte("task\n"), "review-context.md": []byte("context\n")}
	findings := board.ReviewFindings{Findings: []board.ReviewFinding{{ID: next.FindingID, Tier: "medium", Text: "still open", Evidence: "file.go:2", Lineage: &board.FindingRef{RunID: prev.RunID, FindingID: prev.FindingID}}}, NonBlocking: []board.ReviewFinding{}}
	data, err := json.MarshalIndent(findings, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	report := []byte("```kander-findings\n" + string(data) + "\n```\n")
	assignment := board.ReviewAssignment{RunID: next.RunID, BatchID: next.BatchID, Author: "coordinator", Basis: "assigned by scope", Items: map[string][]string{next.FindingID: {task}}}

	if isSQLitePath(root) {
		store, err := board.OpenStore(root)
		if err != nil {
			t.Fatalf("open sqlite store: %v", err)
		}
		defer func() { _ = store.Close() }()
		if err := store.Write(context.Background(), func(tx *board.Tx) error {
			run, _, err := tx.PrepareReviewRunFull(input, nil, nil, nil, originals, "test")
			if err != nil {
				return err
			}
			run.LaunchStatus, run.ExecutionStatus = "started", "ok"
			run, err = tx.FinalizeUploadedReview(run, report, nil)
			if err != nil {
				return err
			}
			if _, err := tx.PublishReviewRunFull(run.RunID); err != nil {
				t.Fatalf("publish successor: %v", err)
			}
			return tx.AssignReviewFindings(assignment)
		}); err != nil {
			t.Fatalf("seed sqlite successor: %v", err)
		}
		return next
	}

	run, _, err := board.PrepareReviewRun(root, input, nil, nil, originals, "test")
	if err != nil {
		t.Fatalf("prepare successor: %v", err)
	}
	run.LaunchStatus, run.ExecutionStatus = "started", "ok"
	if run, err = board.FinalizeReviewRun(root, run, report); err != nil {
		t.Fatalf("finalize successor: %v", err)
	}
	if _, failures, err := board.PublishReviewRun(root, run.RunID); err != nil || len(failures) > 0 {
		t.Fatalf("publish successor: %v %v", err, failures)
	}
	if err = board.AssignReviewFindings(root, assignment); err != nil {
		t.Fatalf("assign successor: %v", err)
	}
	return next
}
