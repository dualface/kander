package remote_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/remote"
)

func TestIntegrationReceiptGatesDoneAndPortableWrapUp(t *testing.T) {
	f := newIntegrationFixture(t)
	if _, err := f.a.Project.Move(t.Context(), "premature-done", f.task.TaskID, api.Move{State: "done"}, f.credential.Claim()); !api.IsCode(err, api.CodeNotFound) {
		t.Fatalf("done without final integration: %v", err)
	}
	result, err := f.a.Integrate(t.Context(), f.first, f.options("completion-gate"))
	if err != nil {
		t.Fatal(err)
	}
	g := board.DispatchIntegration{IntegrationID: result.ID, IntegrationExecution: result.Request.ExecutionID, IntegrationGeneration: result.Generation, DispatchID: "portable-wrap", TaskID: f.task.TaskID, CWD: "project:" + f.a.Info.ID, SourceCommit: f.commit, ReviewTarget: f.commit, ReviewBase: f.base, TargetCommit: result.ObservedTarget, TargetRef: result.Request.TargetRef, Author: "coordinator", Basis: "published integration receipt", VerifiedAt: time.Now().UTC()}
	if err := f.b.VerifyWrapUpIntegration(t.Context(), f.second, g); err != nil {
		t.Fatal(err)
	}
	forged := g
	forged.IntegrationGeneration++
	if err := f.b.VerifyWrapUpIntegration(t.Context(), f.second, forged); err == nil {
		t.Fatal("forged generation accepted")
	}
	input := board.DispatchInput{ID: g.DispatchID, TaskID: f.task.TaskID, Kind: "wrap-up", Message: "Record completion and clean the execution workspace", Base: f.commit, Evidence: board.DispatchEvidence{WrapUp: &board.DispatchWrapUpBinding{Artifact: board.ArtifactReference{TaskID: f.task.TaskID, Path: "dispatches/" + g.DispatchID + "/integration.json"}, Git: g}}}
	forgedInput := input
	copyBinding := *input.Evidence.WrapUp
	copyBinding.Git = forged
	forgedInput.Evidence.WrapUp = &copyBinding
	if _, err := f.a.Project.DispatchAction(t.Context(), "forged-wrap-receipt", f.task.TaskID, "prepare", api.DispatchCommand{Input: &forgedInput, CardRevision: f.task.Revision}, *f.credential.Claim()); err == nil {
		t.Fatal("service accepted forged published receipt")
	}
	prepared, err := f.a.Project.DispatchAction(t.Context(), "portable-wrap-receipt", f.task.TaskID, "prepare", api.DispatchCommand{Input: &input, CardRevision: f.task.Revision}, *f.credential.Claim())
	if err != nil || prepared.Input.Evidence.WrapUp.Git.TargetRef != "refs/heads/v2" {
		t.Fatalf("portable wrap-up: %+v %v", prepared, err)
	}
	accepted, err := f.a.Project.Move(t.Context(), "accept-portable-wrap", f.task.TaskID, api.Move{State: "working", Authorization: prepared.Authorization}, f.credential.Claim())
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.a.Project.PutDocument(t.Context(), "wrap-completion-report", f.task.TaskID, api.Document{Path: "report.md", Text: "Verified portable wrap-up through both independent clones.", ExpectedRevision: accepted.Revision, Authorization: prepared.Authorization}, f.credential.Claim())
	if err != nil {
		t.Fatal(err)
	}
	f.credential.Worktree = f.first
	if err := f.a.SaveCredential(f.credential); err != nil {
		t.Fatal(err)
	}
	completion := api.Move{State: "done", Result: "completed", Authorization: prepared.Authorization, DeliveryCommit: f.commit}
	done, err := f.a.MoveTask(t.Context(), f.task.TaskID, completion)
	if err != nil || done.MoveReceipt == nil || done.MoveReceipt.Replayed || done.MoveReceipt.Dispatch == nil || done.MoveReceipt.Dispatch.State != board.DispatchCompleted {
		t.Fatalf("wrap-up completion: %+v %v", done, err)
	}
	replay, err := f.a.MoveTask(t.Context(), f.task.TaskID, completion)
	if err != nil || replay.MoveReceipt == nil || !replay.MoveReceipt.Replayed || replay.Revision != done.Revision {
		t.Fatalf("released dispatch receipt: %+v %v", replay, err)
	}
	if err := remote.RemoveCredential(f.a.Home, f.credential); err != nil {
		t.Fatal(err)
	}
	t.Setenv(remote.EnvExecutionID, f.credential.ExecutionID)
	historical, err := f.a.MoveTask(t.Context(), f.task.TaskID, completion)
	if err != nil || historical.MoveReceipt == nil || !historical.MoveReceipt.Replayed || historical.Revision != done.Revision {
		t.Fatalf("released fixed execution could not read the exact completed receipt: %+v %v", historical.MoveReceipt, err)
	}
	forgedCompletion := completion
	forgedCompletion.DeliveryCommit = f.base
	if _, err := f.a.Project.Move(t.Context(), "forged-completed-replay", f.task.TaskID, forgedCompletion, f.credential.Claim()); err == nil {
		t.Fatal("released holder changed the completion payload")
	}
	if _, err := f.a.Project.PutDocument(t.Context(), "late-after-wrap", f.task.TaskID, api.Document{Path: "late.md", Text: "stale execution", ExpectedRevision: done.Revision, Authorization: prepared.Authorization}, f.credential.Claim()); err == nil {
		t.Fatal("receipt replay restored mutation authority")
	}
}
func TestIntegrationReceiptAllowsDoneButRewoundRemoteBlocksClient(t *testing.T) {
	f := newIntegrationFixture(t)
	if _, err := f.a.Integrate(t.Context(), f.first, f.options("done-after-integration")); err != nil {
		t.Fatal(err)
	}
	// A client must inspect the real remote even after central publication.
	deliveryGit(t, f.second, "push", "--force-with-lease=refs/heads/v2:"+f.commit, "origin", f.base+":refs/heads/v2")
	f.credential.Worktree = f.first
	if err := f.a.SaveCredential(f.credential); err != nil {
		t.Fatal(err)
	}
	if _, err := f.a.MoveTask(t.Context(), f.task.TaskID, api.Move{State: "done"}); err == nil || !strings.Contains(err.Error(), "git merge-base --is-ancestor "+f.commit+" "+f.base) {
		t.Fatalf("completion against the rewound remote: %v", err)
	}
	if _, err := f.b.FetchDelivery(t.Context(), f.second, f.task.TaskID, f.commit); err != nil {
		t.Fatal(err)
	}
	deliveryGit(t, f.second, "push", "origin", f.commit+":refs/heads/v2")
	if _, err := f.a.Project.PutDocument(t.Context(), "completion-report", f.task.TaskID, api.Document{Path: "report.md", Text: "Completed and verified through the common remote.", ExpectedRevision: f.task.Revision}, f.credential.Claim()); err != nil {
		t.Fatal(err)
	}
	value, err := f.a.MoveTask(t.Context(), f.task.TaskID, api.Move{State: "done", Result: "completed"})
	if err != nil || value.State != "done" || value.Claim.Status != api.ClaimReleased {
		t.Fatalf("final completion: %+v %v", value, err)
	}
	for _, dir := range []string{f.first, f.second} {
		if _, err := os.Stat(filepath.Join(dir, "kanban")); !os.IsNotExist(err) {
			t.Fatal("completion materialized a local board")
		}
	}
}

func TestPortableWrapUpAcceptsAlreadyContainedReceipt(t *testing.T) {
	f := newIntegrationFixture(t)
	// Another path already published the reviewed commit on the target.
	deliveryGit(t, f.first, "push", "origin", f.commit+":refs/heads/v2")
	result, err := f.a.Integrate(t.Context(), f.first, f.options("already-contained"))
	if err != nil || !result.Request.AlreadyContained || result.ObservedTarget != f.commit {
		t.Fatalf("already contained integration: %+v %v", result, err)
	}
	g := board.DispatchIntegration{IntegrationID: result.ID, IntegrationExecution: result.Request.ExecutionID, IntegrationGeneration: result.Generation, DispatchID: "contained-wrap", TaskID: f.task.TaskID, CWD: "project:" + f.a.Info.ID, SourceCommit: f.commit, ReviewTarget: f.commit, ReviewBase: f.base, TargetCommit: result.ObservedTarget, TargetRef: result.Request.TargetRef, Author: "coordinator", Basis: "published integration receipt", VerifiedAt: time.Now().UTC()}
	if err := f.b.VerifyWrapUpIntegration(t.Context(), f.second, g); err != nil {
		t.Fatal(err)
	}
	g.IntegrationExecution = ""
	if err := f.b.VerifyWrapUpIntegration(t.Context(), f.second, g); !api.IsCode(err, api.CodeEvidenceIncomplete) || !strings.Contains(err.Error(), "integration_execution") {
		t.Fatalf("missing execution diagnostic: %v", err)
	}
}

// closeSameSHANoDeliveryPlan seals a one-batch plan whose base and target are
// both f.base with every role N/A and closes it with no_delivery evidence.
func (f *integrationFixture) closeSameSHANoDeliveryPlan(task api.Task) {
	t, s := f.t, f.a
	t.Helper()
	own := f.credential.Claim()
	plan := board.ReviewPlan{
		Schema: 1, PlanID: "same-sha-plan", Sealed: true, Author: "coordinator",
		Basis: "no delivery commit", CWD: "project:" + s.Info.ID, ReportLanguage: "en",
		TaskIDs: []string{task.TaskID},
		Batches: []board.ReviewPlanBatch{{
			BatchID: "same-sha-batch", TaskIDs: []string{task.TaskID},
			Base: f.base, TargetCommit: f.base,
			Requirements: map[string]string{"PMQA": "N/A: no delivery commit", "Security": "N/A: repository policy"},
		}},
	}
	if _, err := s.Project.ReviewPlan(t.Context(), "", plan, own); err != nil {
		t.Fatal(err)
	}
	raw, err := s.Project.ReviewBatchView(t.Context(), "same-sha-batch")
	if err != nil {
		t.Fatal(err)
	}
	var view board.ReviewBatchView
	if err := json.Unmarshal(raw, &view); err != nil {
		t.Fatal(err)
	}
	request := board.ReviewCloseRequest{
		BatchID: view.Batch.BatchID, ExpectedRevision: view.Batch.Revision,
		ViewHash: board.ReviewViewDigest(view), Author: "coordinator",
		Roles: map[string]board.ReviewRoleConclusion{},
	}
	edges, _, err := board.ReviewClosureEdges(view, request)
	if err != nil {
		t.Fatal(err)
	}
	evidence := board.ReviewGitEvidence{
		CWD: plan.CWD, Head: f.base, NoDelivery: true, ObservedHead: f.commit,
		VerifiedAt: time.Now().UTC().Format(time.RFC3339Nano), Edges: edges,
	}
	if _, err := s.Project.ReviewClose(t.Context(), "", map[string]any{"request": request, "evidence": evidence}, own); err != nil {
		t.Fatal(err)
	}
}

func TestSameSHANoDeliveryPlanCompletesFromWorkingWithoutReceipt(t *testing.T) {
	f := newIntegrationGitFixture(t)
	task := f.claimedTask()
	if _, err := f.a.PublishBaseline(t.Context(), f.first, task.TaskID, f.base, f.credential); err != nil {
		t.Fatal(err)
	}
	f.closeSameSHANoDeliveryPlan(task)
	done, err := f.a.MoveTask(t.Context(), task.TaskID, api.Move{State: "done", Result: "completed"})
	if err != nil {
		t.Fatalf("same-SHA no-delivery plan completion: %v", err)
	}
	if done.State != "done" {
		t.Fatalf("expected card state done, got %q", done.State)
	}
}

func TestSameSHANoDeliveryPlanWithPublishedDeliveryStillNeedsReceipt(t *testing.T) {
	f := newIntegrationGitFixture(t)
	task := f.claimedTask()
	if _, err := f.a.PublishBaseline(t.Context(), f.first, task.TaskID, f.base, f.credential); err != nil {
		t.Fatal(err)
	}
	f.closeSameSHANoDeliveryPlan(task)
	delivery, err := f.a.PublishCommit(t.Context(), f.first, task.TaskID, f.commit, f.credential)
	if err != nil {
		t.Fatal(err)
	}
	if delivery.Purpose != "delivery" {
		t.Fatalf("expected delivery purpose, got %q", delivery.Purpose)
	}
	if _, err := f.a.MoveTask(t.Context(), task.TaskID, api.Move{State: "done", Result: "completed"}); !api.IsCode(err, api.CodeNotFound) {
		t.Fatalf("done with published delivery: %v", err)
	}
	if _, err := f.a.Project.Move(t.Context(), "direct-done-with-delivery", task.TaskID, api.Move{State: "done", Result: "completed"}, f.credential.Claim()); !api.IsCode(err, api.CodeNotFound) {
		t.Fatalf("server move done with published delivery: %v", err)
	}
	shown, err := f.a.Project.Show(t.Context(), task.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if shown.State != "working" {
		t.Fatalf("expected card to remain in working, got %q", shown.State)
	}
}

func TestDifferentSHAAllNAPlanStillNeedsReceipt(t *testing.T) {
	f := newIntegrationGitFixture(t)
	task := f.claimedTask()
	f.closeReviewPlan(task)
	if _, err := f.a.MoveTask(t.Context(), task.TaskID, api.Move{State: "done", Result: "completed"}); !api.IsCode(err, api.CodeNotFound) {
		t.Fatalf("done with different-SHA all-N/A plan: %v", err)
	}
	if _, err := f.a.Project.Move(t.Context(), "direct-done-different-sha", task.TaskID, api.Move{State: "done", Result: "completed"}, f.credential.Claim()); !api.IsCode(err, api.CodeNotFound) {
		t.Fatalf("server move done with different-SHA all-N/A plan: %v", err)
	}
	shown, err := f.a.Project.Show(t.Context(), task.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if shown.State != "working" {
		t.Fatalf("expected card to remain in working, got %q", shown.State)
	}
}

func TestBaselineAfterTakeoverDoesNotMaskPriorDelivery(t *testing.T) {
	for _, sameSHA := range []bool{false, true} {
		name := "different_sha_baseline"
		if sameSHA {
			name = "same_sha_baseline"
		}
		t.Run(name, func(t *testing.T) {
			f := newIntegrationGitFixture(t)
			task := f.claimedTask()
			ctx := t.Context()

			// Generation 1 publishes a real delivery on f.commit.
			delivery, err := f.a.PublishCommit(ctx, f.first, task.TaskID, f.commit, f.credential)
			if err != nil {
				t.Fatal(err)
			}
			if delivery.Purpose != "delivery" {
				t.Fatalf("expected delivery purpose, got %q", delivery.Purpose)
			}

			// Generation 1 releases so host-b takes over in generation 2.
			own := *f.credential.Claim()
			state, err := f.a.Project.ExecutionState(ctx, task.TaskID, own)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := f.a.Project.Execution(ctx, "release-for-takeover", task.TaskID, api.ExecutionUpdate{
				Action:            api.ExecutionRelease,
				ExpectedRevision:  state.Task.Revision,
				ObservationTicket: state.ObservationTicket,
				Decision:          "release for explicit takeover",
				Presence:          &api.AgentObservation{Status: "stopped"},
			}, own); err != nil {
				t.Fatal(err)
			}
			successor, err := f.b.Project.Takeover(ctx, "takeover-gen2", task.TaskID, api.ClaimRequest{
				BranchMode:         "main-develop",
				ClientID:           "host-b",
				ExecutionID:        "task-integration-successor",
				Owner:              "codex",
				Decision:           "explicit takeover after prior delivery",
				ExpectedGeneration: f.credential.Generation,
			})
			if err != nil {
				t.Fatal(err)
			}
			next := remote.Credential{
				ServerURL:   f.b.ServerURL,
				ClientID:    "host-b",
				ProjectID:   f.b.Info.ID,
				TaskID:      task.TaskID,
				ExecutionID: successor.Claim.ExecutionID,
				Generation:  successor.Claim.Generation,
				Token:       successor.Token,
				Worktree:    f.second,
			}
			if err := f.b.SaveCredential(next); err != nil {
				t.Fatal(err)
			}

			baselineCommit := f.base
			if sameSHA {
				if _, err := f.b.FetchDelivery(ctx, f.second, task.TaskID, f.commit); err != nil {
					t.Fatal(err)
				}
				baselineCommit = f.commit
			}
			baseline, err := f.b.PublishBaseline(ctx, f.second, task.TaskID, baselineCommit, next)
			if err != nil {
				t.Fatal(err)
			}
			if baseline.Purpose != "baseline" || baseline.Commit != baselineCommit {
				t.Fatalf("unexpected gen 2 baseline: %+v", baseline)
			}

			// Close a same-SHA no-delivery plan under generation 2.
			f.a, f.credential = f.b, next
			f.closeSameSHANoDeliveryPlan(successor.Task)

			if view, err := f.b.Project.TaskIntegration(ctx, task.TaskID); !api.IsCode(err, api.CodeNotFound) {
				t.Fatalf("taskIntegration should not return not-applicable: view=%+v err=%v", view, err)
			}
			if _, err := f.b.MoveTask(ctx, task.TaskID, api.Move{State: "done", Result: "completed"}); !api.IsCode(err, api.CodeNotFound) {
				t.Fatalf("client move done after baseline masking should fail with not_found: %v", err)
			}
			if _, err := f.b.Project.Move(ctx, "server-done-masked", task.TaskID, api.Move{State: "done", Result: "completed"}, next.Claim()); !api.IsCode(err, api.CodeNotFound) {
				t.Fatalf("server move done after baseline masking should fail with not_found: %v", err)
			}
			shown, err := f.b.Project.Show(ctx, task.TaskID)
			if err != nil {
				t.Fatal(err)
			}
			if shown.State != "working" {
				t.Fatalf("expected card to remain in working, got %q", shown.State)
			}
			if shown.Delivery == nil || shown.Delivery.Purpose != "baseline" || shown.Delivery.Commit != baselineCommit {
				t.Fatalf("task.Delivery should still point at gen 2 baseline: %+v", shown.Delivery)
			}
		})
	}
}
