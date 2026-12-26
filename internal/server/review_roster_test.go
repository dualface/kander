package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/testassert"
)

func readPlan(t *testing.T, p *client.Project, id string) board.ReviewPlan {
	t.Helper()
	raw, err := p.ReviewResource(t.Context(), "plans", id)
	testassert.NoErr(t, err)

	var plan board.ReviewPlan
	testassert.NoErr(t, json.Unmarshal(raw, &plan))

	return plan
}

func TestReviewPlanBatchIDConflictNamesItsHolder(t *testing.T) {
	english(t)
	project := newFixture(t).project("host-a")
	first := todoTask(t, project, "plan-conflict-first")
	second := todoTask(t, project, "plan-conflict-second")
	grant := func(id, execution string) client.Claim {
		g, err := project.Claim(t.Context(), "", id, api.ClaimRequest{BranchMode: "main-develop", ClientID: "host-a", ExecutionID: execution, Owner: "codex"})
		testassert.NoErr(t, err)

		return client.Claim{Token: g.Token, Generation: g.Claim.Generation}
	}
	firstProof, secondProof := grant(first.TaskID, "exec-first"), grant(second.TaskID, "exec-second")
	requirements := map[string]string{"PMQA": "N/A: conflict fixture", "Security": "N/A: repository policy"}
	plan := func(planID, task string) board.ReviewPlan {
		return board.ReviewPlan{Schema: 1, PlanID: planID, Author: "coordinator", Basis: "conflict fixture", CWD: "project:" + project.ID(), ReportLanguage: "en", TaskIDs: []string{task}, Batches: []board.ReviewPlanBatch{{BatchID: "shared-batch", TaskIDs: []string{task}, Base: "N/A", TargetCommit: "N/A", Requirements: requirements}}}
	}
	testassert.NoErr(t, testassert.ErrOf(project.ReviewPlan(t.Context(), "plan-first", plan("plan-first", first.TaskID), &firstProof)))

	_, err := project.ReviewPlan(t.Context(), "plan-second", plan("plan-second", second.TaskID), &secondProof)
	refusal(t, err, api.CodeBoardRejected, http.StatusUnprocessableEntity, "board.review_evidence_invalid", "existing batch/plan mismatch", "batch shared-batch", "plan plan-first (members: "+first.TaskID+")", "differs from it in: task_ids")
}
