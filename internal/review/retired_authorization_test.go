package review

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

func TestDispositionRefusesRetiredAuthorization(t *testing.T) {
	env := newCompositeReviewEnv(t, "retired-authorization", false, false)
	task, _ := env.createWorkingCard("retired", "en", "codex", true)
	env.createPlan(board.ReviewPlan{Schema: 1, PlanID: "retired-plan", Author: "codex", Basis: "fixture", CWD: env.repo, ReportLanguage: "en", TaskIDs: []string{task.TaskID}, Batches: []board.ReviewPlanBatch{{
		BatchID: "retired-b1", TaskIDs: []string{task.TaskID}, Base: env.base, TargetCommit: env.c2, Requirements: map[string]string{"PMQA": "required", "Security": "N/A: repo exception"},
	}}})
	finding := board.ReviewFinding{ID: "PMQA-01", Tier: "medium", Text: "fix issue", Evidence: "main.go:1"}
	report := structuredReport([]board.ReviewFinding{finding}, nil)
	run := env.publishRun(board.ReviewInput{FindingsSchema: 1, RunID: "retired-r1", BatchID: "retired-b1", TaskIDs: []string{task.TaskID}, Role: "PMQA", Reviewer: "codex", Model: "gpt", CWD: env.repo, Base: env.base, Commit: env.c2, ReportLanguage: "en"}, nil, report, "ok")
	env.assignRun(run, "codex", map[string][]string{finding.ID: {task.TaskID}})

	record := board.ReviewDisposition{RecordID: "rec-1", RunID: run.RunID, FindingID: finding.ID, BatchID: run.BatchID, TaskID: task.TaskID, Author: "codex", ReportHash: board.ReviewDigest(report), Original: finding.Text, Status: "rejected", Basis: "verified"}
	retired := record
	retired.Authorization = &board.ExecutionAuthorization{DispatchID: "dispatch-1", Epoch: 3}
	before, err := env.session.Project.Show(t.Context(), task.TaskID)
	testassert.NoErr(t, err)
	unchanged := func() {
		t.Helper()
		after, err := env.session.Project.Show(t.Context(), task.TaskID)
		testassert.NoErr(t, err)
		testassert.Eq(t, after.Revision, before.Revision)
		_, err = env.session.Project.Document(t.Context(), task.TaskID, "reviews/"+run.RunID+"/dispositions/rec-1.json")
		testassert.True(t, api.IsCode(err, api.CodeNotFound), "a refused record was stored: %v", err)
	}

	payload := map[string]any{"disposition": retired, "expected_revision": before.Revision}
	proof, err := env.session.ReviewAuthority(t.Context(), "review-disposition", payload, []string{task.TaskID})
	testassert.NoErr(t, err)
	_, err = env.session.Project.ReviewAction(t.Context(), client.NewKey(), "disposition", payload, proof)
	testassert.True(t, api.IsCode(err, api.CodeInvalidRequest), "the service answered %v", err)
	testassert.Contains(t, err.Error(), "authorization")
	unchanged()

	input := func(name string, value any) string {
		path := filepath.Join(t.TempDir(), name)
		testkit.WriteFile(t, path, string(testkit.MarshalJSON(t, value)))
		return path
	}
	revision := itoa(int(before.Revision))
	env.resetWrites()
	code, _, stderr := runReviewCmd("disposition", env.repo, input("retired.json", retired), revision)
	testassert.False(t, code == 0 || !strings.Contains(stderr, "authorization"), "%d %s", code, stderr)
	for _, w := range env.nonProjectWrites() {
		testassert.False(t, w.method == http.MethodPost && strings.Contains(w.path, "/reviews/"), "the command sent %s", w.path)
	}
	unchanged()

	code, _, stderr = runReviewCmd("disposition", env.repo, input("record.json", record), revision)
	testassert.Eq(t, code, 0, "the same record without the field: %s", stderr)

	encoded, err := json.Marshal(board.ReviewCloseRequest{BatchID: run.BatchID, ExpectedRevision: 1, Author: "codex"})
	testassert.NoErr(t, err)
	var request map[string]any
	testassert.NoErr(t, json.Unmarshal(encoded, &request))
	request["authorization"] = retired.Authorization
	code, _, stderr = runReviewCmd("close", env.repo, input("close.json", request))
	testassert.False(t, code == 0 || !strings.Contains(stderr, `unknown field "authorization"`), "%d %s", code, stderr)
}
