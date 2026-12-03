package board

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func scanFixturePlan(t *testing.T, root, batch string, ids []string) ReviewPlan {
	t.Helper()
	p := ReviewPlan{Schema: 1, Sealed: true, PlanID: "plan-" + batch, Author: "fixture", Basis: "review scan test", CWD: "/repo", ReportLanguage: "en", TaskIDs: ids,
		Batches: []ReviewPlanBatch{{BatchID: batch, TaskIDs: ids, Base: strings.Repeat("a", 40), TargetCommit: strings.Repeat("b", 40), Requirements: archiveRequirements()}}}
	if err := CreateReviewPlan(root, p); err != nil {
		t.Fatal(err)
	}
	return p
}

func scanFixtureReviewed(t *testing.T, root, batch string, ids []string) ReviewRun {
	t.Helper()
	scanFixturePlan(t, root, batch, ids)
	input := archiveInput(ids, "run-"+batch, "PMQA")
	input.BatchID = batch
	run := gateRun(t, root, input, emptyFindings())
	assignGate(t, root, run, map[string][]string{})
	v, err := ReadReviewBatchView(root, batch)
	if err != nil {
		t.Fatal(err)
	}
	req := ReviewCloseRequest{BatchID: batch, ExpectedRevision: v.Batch.Revision, ViewHash: ReviewViewDigest(v), Author: "fixture", Roles: map[string]ReviewRoleConclusion{"PMQA": passRole(run)}}
	edges, _, err := ReviewClosureEdges(v, req)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = CloseReviewBatch(root, req, ReviewGitEvidence{CWD: "/repo", Head: v.Batch.TargetCommit, VerifiedAt: time.Now().UTC().Format(time.RFC3339Nano), Edges: edges}); err != nil {
		t.Fatal(err)
	}
	return run
}

func scanFixtureExempt(t *testing.T, root string, start, end int) (ids []string) {
	t.Helper()
	for i := start; i < end; i++ {
		id := gateCard(t, root, fmt.Sprintf("scan-exempt-%04d", i))
		exemptReviewFixture(t, root, id)
		ids = append(ids, id)
	}
	return ids
}

func scanFixtureWrite(t *testing.T, root, name, body string) {
	t.Helper()
	path := control(root, "groups", reviewControlGroup, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func scanFixtureFill(t *testing.T, root string, n int, template ReviewRun) {
	t.Helper()
	for i := range n {
		run := template
		run.Schema = 1
		run.RunID = fmt.Sprintf("fill-%04d", i)
		run.BatchID = "unrelated"
		run.TaskIDs = []string{"20260907-unrelated-task"}
		scanFixtureWrite(t, root, reviewRunName(run.RunID), reviewJSON(run))
	}
}
