package server_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/server"
	"github.com/dualface/kander/v2/internal/testassert"
)

func readyStandaloneWithPrereq(t *testing.T, p *client.Project, slug, prereq string) api.Task {
	t.Helper()
	task, err := p.NewTask(t.Context(), "", api.NewTask{Type: "chore", Slug: slug, Title: "Task " + slug, Language: "en", Difficulty: "routine", Risk: "low", Scale: "S"})
	testassert.NoErr(t, err)
	text := strings.Replace(task.Text, "<FILL_IN>", "filled", -1)
	discussion := "## DISCUSSION\n\n"
	if prereq != "" {
		discussion += "```text\nPREREQUISITES: " + prereq + "\n```\n\n"
	}
	discussion += "SELF_REVIEW: pass\n"
	text = strings.Replace(text, "## DISCUSSION\n", discussion, 1)
	task, err = p.PutDocument(t.Context(), "", task.TaskID, api.Document{
		Path:             "spec.md",
		Text:             text,
		ExpectedRevision: task.Revision,
	}, nil)
	testassert.NoErr(t, err)
	task, err = p.Move(t.Context(), "", task.TaskID, api.Move{State: "todo"}, nil)
	testassert.NoErr(t, err)
	return task
}

func TestServerStandalonePrerequisiteGatesClaimAndStartOrder(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	hostB := f.host("c-000000000010-hostb", "hostb")
	hostB.beat()
	p := f.project("c-00000000000a-hosta")

	prereq := readyStandaloneWithPrereq(t, p, "srv-prereq", "")
	dependent := readyStandaloneWithPrereq(t, p, "srv-dependent", prereq.TaskID)

	_, err := p.Claim(t.Context(), "", dependent.TaskID, api.ClaimRequest{
		BranchMode: "main-develop", ClientID: "c-00000000000a-hosta", ExecutionID: "exec-manual-1", Owner: "claude",
	})
	expectCode(t, err, api.CodeBoardRejected)

	_, err = p.Claim(t.Context(), "", dependent.TaskID, api.ClaimRequest{
		BranchMode: "main-develop", ClientID: "c-00000000000a-hosta", ExecutionID: "exec-start-1", Owner: "claude",
		Start: &api.StartInput{Session: "claude pending"},
	})
	expectCode(t, err, api.CodeBoardRejected)

	_, err = p.CreateStartOrder(t.Context(), "", api.NewStartOrder{TaskID: dependent.TaskID, Host: "hostb"})
	expectCode(t, err, api.CodeBoardRejected)

	prereqGrant, err := p.Claim(t.Context(), "", prereq.TaskID, api.ClaimRequest{
		BranchMode: "main-develop", ClientID: "c-00000000000a-hosta", ExecutionID: "exec-prereq-1", Owner: "claude",
	})
	testassert.NoErr(t, err)
	prereqProof := &client.Claim{Generation: prereqGrant.Claim.Generation, Token: prereqGrant.Token}

	_, err = p.Claim(t.Context(), "", dependent.TaskID, api.ClaimRequest{
		BranchMode: "main-develop", ClientID: "c-00000000000a-hosta", ExecutionID: "exec-while-working", Owner: "claude",
	})
	expectCode(t, err, api.CodeBoardRejected)

	commit := strings.Repeat("a", 40)
	textWithBranch := strings.Replace(prereqGrant.Task.Text, "- TASK_BRANCH:", "- TASK_BRANCH: kander-task/"+p.ID()+"/"+prereq.TaskID+"/g1", 1)
	prereqUpdated, err := p.PutDocument(t.Context(), "", prereq.TaskID, api.Document{
		Path: "spec.md", Text: textWithBranch, ExpectedRevision: prereqGrant.Task.Revision,
	}, prereqProof)
	testassert.NoErr(t, err)
	_, err = p.PublishDelivery(t.Context(), "", api.DeliveryEvidence{
		TaskID: prereq.TaskID, ExecutionID: prereqGrant.Claim.ExecutionID, Generation: prereqGrant.Claim.Generation,
		Purpose: "delivery", Commit: commit, Ref: api.DeliveryRef(p.ID(), prereq.TaskID, prereqGrant.Claim.Generation, commit),
		Remote: "git@example.invalid:demo.git", CardRevision: prereqUpdated.Revision, ObservedAt: f.clock.now(),
	}, *prereqProof)
	testassert.NoErr(t, err)
	prereqInReview, err := p.Show(t.Context(), prereq.TaskID)
	testassert.NoErr(t, err)
	prereqInReview, err = p.Move(t.Context(), "", prereq.TaskID, api.Move{State: "review", DeliveryCommit: commit, ExpectedRevision: &prereqInReview.Revision}, prereqProof)
	testassert.NoErr(t, err)
	testassert.Eq(t, prereqInReview.State, "review")

	_, err = p.Claim(t.Context(), "", dependent.TaskID, api.ClaimRequest{
		BranchMode: "main-develop", ClientID: "c-00000000000a-hosta", ExecutionID: "exec-while-review", Owner: "claude",
	})
	expectCode(t, err, api.CodeBoardRejected)
	_, err = p.CreateStartOrder(t.Context(), "", api.NewStartOrder{TaskID: dependent.TaskID, Host: "hostb"})
	expectCode(t, err, api.CodeBoardRejected)

	cancelled := readyStandaloneWithPrereq(t, p, "srv-cancelled", "")
	_, err = p.Move(t.Context(), "", cancelled.TaskID, api.Move{State: "archived", Result: "cancelled", Reason: "no longer needed", Decision: "user decision"}, nil)
	testassert.NoErr(t, err)
	depCancelled := readyStandaloneWithPrereq(t, p, "srv-dep-cancelled", cancelled.TaskID)
	_, err = p.Claim(t.Context(), "", depCancelled.TaskID, api.ClaimRequest{
		BranchMode: "main-develop", ClientID: "c-00000000000a-hosta", ExecutionID: "exec-dep-cancelled", Owner: "claude",
	})
	expectCode(t, err, api.CodeBoardRejected)

	missingDep := readyStandaloneWithPrereq(t, p, "srv-dep-missing", "20261219-missing-card-task")
	_, err = p.Claim(t.Context(), "", missingDep.TaskID, api.ClaimRequest{
		BranchMode: "main-develop", ClientID: "c-00000000000a-hosta", ExecutionID: "exec-dep-missing", Owner: "claude",
	})
	expectCode(t, err, api.CodeBoardRejected)
	_, err = p.CreateStartOrder(t.Context(), "", api.NewStartOrder{TaskID: missingDep.TaskID, Host: "hostb"})
	expectCode(t, err, api.CodeBoardRejected)
}

func TestServerStandalonePrerequisiteAllowsNoDeliveryDoneAndArchivedCompleted(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	hostB := f.host("c-000000000011-hostb", "hostb")
	hostB.beat()
	p := f.project("c-00000000000a-hosta")

	noDelivery := readyStandaloneWithPrereq(t, p, "srv-no-delivery", "")
	grant, err := p.Claim(t.Context(), "", noDelivery.TaskID, api.ClaimRequest{
		BranchMode: "main-develop", ClientID: "c-00000000000a-hosta", ExecutionID: "exec-nodeliv-1", Owner: "claude",
	})
	testassert.NoErr(t, err)
	proof := &client.Claim{Generation: grant.Claim.Generation, Token: grant.Token}
	completeNoDeliveryTask(t, p, grant.Task, proof)

	depDone := readyStandaloneWithPrereq(t, p, "srv-dep-done", noDelivery.TaskID)
	order := newOrder(t, p, depDone.TaskID, "hostb")
	testassert.Eq(t, order.State, api.StartOrderPending)

	_, err = p.Move(t.Context(), "", noDelivery.TaskID, api.Move{State: "archived", Result: "completed", Reason: "archive completed", Decision: "user decision"}, nil)
	testassert.NoErr(t, err)

	depArchived := readyStandaloneWithPrereq(t, p, "srv-dep-archived", noDelivery.TaskID)
	depGrant, err := p.Claim(t.Context(), "", depArchived.TaskID, api.ClaimRequest{
		BranchMode: "main-develop", ClientID: "c-00000000000a-hosta", ExecutionID: "exec-dep-archived", Owner: "claude",
	})
	testassert.NoErr(t, err)
	testassert.Eq(t, depGrant.Task.State, "working")
}

func TestServerIndependentStandaloneCardsClaimConcurrently(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	p := f.project("c-00000000000a-hosta")

	cardA := readyStandaloneWithPrereq(t, p, "srv-indep-a", "")
	cardB := readyStandaloneWithPrereq(t, p, "srv-indep-b", "")

	grantA, err := p.Claim(t.Context(), "", cardA.TaskID, api.ClaimRequest{
		BranchMode: "main-develop", ClientID: "c-00000000000a-hosta", ExecutionID: "exec-indep-a", Owner: "claude",
	})
	testassert.NoErr(t, err)
	grantB, err := p.Claim(t.Context(), "", cardB.TaskID, api.ClaimRequest{
		BranchMode: "main-develop", ClientID: "c-00000000000a-hosta", ExecutionID: "exec-indep-b", Owner: "claude",
	})
	testassert.NoErr(t, err)
	testassert.Eq(t, grantA.Task.State, "working")
	testassert.Eq(t, grantB.Task.State, "working")

	proofA := &client.Claim{Generation: grantA.Claim.Generation, Token: grantA.Token}
	completeNoDeliveryTask(t, p, grantA.Task, proofA)

	shownA, err := p.Show(t.Context(), cardA.TaskID)
	testassert.NoErr(t, err)
	shownB, err := p.Show(t.Context(), cardB.TaskID)
	testassert.NoErr(t, err)
	testassert.Eq(t, shownA.State, "done")
	testassert.Eq(t, shownB.State, "working")
}

func completeNoDeliveryTask(t *testing.T, p *client.Project, task api.Task, proof *client.Claim) {
	t.Helper()
	text := strings.Replace(task.Text, "- [ ] filled", "- [x] filled", 1)
	text = strings.Replace(text, "## SUMMARY\n", "## SUMMARY\n\nCompleted without code delivery.\n", 1)
	_, err := p.PutDocument(t.Context(), "", task.TaskID, api.Document{
		Path: "spec.md", Text: text, ExpectedRevision: task.Revision,
	}, proof)
	testassert.NoErr(t, err)
	_, err = p.RecordResiduals(t.Context(), "", task.TaskID, api.ResidualRecord{None: true}, proof)
	testassert.NoErr(t, err)
	planID := "plan-" + task.TaskID
	batchID := "batch-" + task.TaskID
	cwd := server.FastTempDir(t)
	_, err = p.ReviewPlan(t.Context(), "", map[string]any{
		"schema": 1, "sealed": true, "plan_id": planID, "author": "claude", "basis": "test", "cwd": cwd, "report_language": "en",
		"task_ids": []string{task.TaskID},
		"batches": []map[string]any{{
			"batch_id":      batchID,
			"task_ids":      []string{task.TaskID},
			"base":          "N/A",
			"target_commit": "N/A",
			"requirements":  map[string]string{"PMQA": "N/A: no code delivery", "Security": "N/A: no code delivery"},
		}},
	}, proof)
	testassert.NoErr(t, err)
	rawView, err := p.ReviewAggregate(t.Context(), "", batchID, proof)
	testassert.NoErr(t, err)
	var view board.ReviewBatchView
	testassert.NoErr(t, json.Unmarshal(rawView, &view))
	closeReq := board.ReviewCloseRequest{
		BatchID:          batchID,
		ExpectedRevision: view.Batch.Revision,
		ViewHash:         board.ReviewViewDigest(view),
		Author:           "claude",
		Roles:            map[string]board.ReviewRoleConclusion{},
		ResolvedFailures: map[string]string{},
		Opinions:         []board.ReviewOpinion{},
	}
	edges, _, err := board.ReviewClosureEdges(view, closeReq)
	testassert.NoErr(t, err)
	evidence := board.ReviewGitEvidence{CWD: cwd, Head: "N/A", NotApplicable: "no code delivery", VerifiedAt: time.Now().UTC().Format(time.RFC3339Nano), Edges: edges}
	_, err = p.ReviewClose(t.Context(), "", map[string]any{"request": closeReq, "evidence": evidence}, proof)
	testassert.NoErr(t, err)
	done, err := p.Move(t.Context(), "", task.TaskID, api.Move{State: "done", Result: "completed"}, proof)
	testassert.NoErr(t, err)
	testassert.Eq(t, done.State, "done")
}
