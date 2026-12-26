package review

import (
	"net/http"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestReviewFinishPendingInterpretRaceSuggestsRerun(t *testing.T) {
	env := newCompositeReviewEnv(t, "finish-pending-race", false, false)
	task, _ := env.createWorkingCard("pending-race", "en", "codex", true)
	batchID := "pending-race-b1"
	env.createPlan(board.ReviewPlan{
		Schema:         1,
		Sealed:         true,
		PlanID:         "pending-race-plan",
		Author:         "codex",
		Basis:          "pending interpret race test",
		CWD:            env.repo,
		ReportLanguage: "en",
		TaskIDs:        []string{task.TaskID},
		Batches: []board.ReviewPlanBatch{{
			BatchID:      batchID,
			TaskIDs:      []string{task.TaskID},
			Base:         env.base,
			TargetCommit: env.c2,
			Requirements: map[string]string{"PMQA": "required", "Security": "N/A: repo exception"},
		}},
	})
	r1 := env.publishRun(board.ReviewInput{
		FindingsSchema: 1,
		RunID:          "pending-race-r1",
		BatchID:        batchID,
		TaskIDs:        []string{task.TaskID},
		Role:           "PMQA",
		Reviewer:       "codex",
		Model:          "gpt",
		CWD:            env.repo,
		Base:           env.base,
		Commit:         env.c2,
		ReportLanguage: "en",
	}, nil, structuredReport(nil, nil), "ok")
	env.assignRun(r1, "codex", map[string][]string{})

	mutated := false
	env.mu.Lock()
	env.beforeHandle = func(r *http.Request) bool {
		if !mutated && strings.HasSuffix(r.URL.Path, "/reviews/close") {
			mutated = true
			env.publishRun(board.ReviewInput{
				FindingsSchema: board.FindingsSchemaReceiver,
				RunID:          "pending-race-r2",
				BatchID:        batchID,
				TaskIDs:        []string{task.TaskID},
				Role:           "PMQA",
				Reviewer:       "codex",
				Model:          "gpt",
				CWD:            env.repo,
				Base:           env.base,
				Commit:         env.c2,
				ReportLanguage: "en",
			}, nil, []byte("freeform report awaiting interpret"), "ok")
		}
		return false
	}
	env.mu.Unlock()

	code, _, stderr := runReviewCmd("--json", "finish", env.repo, batchID, "--basis", "PMQA=passed")
	testassert.Eq(t, code, 2)
	testassert.Contains(t, stderr, "report needs review interpret")
	testassert.Contains(t, stderr, "kander review finish")
	_, docErr := env.session.Project.Document(t.Context(), task.TaskID, "reviews/batches/"+batchID+"/closed.json")
	testassert.True(t, api.IsCode(docErr, api.CodeNotFound), "pending interpret race must leave no closure: %v", docErr)
}
