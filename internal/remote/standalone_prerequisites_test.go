package remote_test

import (
	"strings"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/testassert"
)

func createStandaloneTodoCard(t *testing.T, s *remote.Session, slug, target, prereq string) api.Task {
	t.Helper()
	task, err := s.Project.NewTask(t.Context(), "", api.NewTask{
		Type: "chore", Slug: slug, Title: "Standalone " + slug, Language: "en",
		Difficulty: "routine", Risk: "low", Scale: "S",
	})
	testassert.NoErr(t, err)
	text := strings.ReplaceAll(task.Text, "<FILL_IN>", "filled")
	if target != "" {
		text = strings.Replace(text, "- TASK_BRANCH:", "- INTEGRATION_TARGET: "+target+"\n- TASK_BRANCH:", 1)
	}
	discussion := "## DISCUSSION\n\n"
	if prereq != "" {
		discussion += "```text\nPREREQUISITES: " + prereq + "\n```\n\n"
	}
	discussion += "SELF_REVIEW: pass\n"
	text = strings.Replace(text, "## DISCUSSION\n", discussion, 1)
	task, err = s.Project.PutDocument(t.Context(), "", task.TaskID, api.Document{
		Path: "spec.md", Text: text, ExpectedRevision: task.Revision,
	}, nil)
	testassert.NoErr(t, err)
	task, err = s.Project.Move(t.Context(), "", task.TaskID, api.Move{State: "todo"}, nil)
	testassert.NoErr(t, err)
	return task
}

func TestStandalonePrerequisitesTargetContainmentAndStates(t *testing.T) {
	t.Setenv(config.EnvLang, "en")
	f := newIntegrationFixture(t)
	cfg := &config.Config{}
	cfg.Git.BranchMode = "main-develop"

	deliveryGit(t, f.first, "push", "origin", f.base+":refs/heads/develop")

	depV2 := createStandaloneTodoCard(t, f.a, "dep-v2", "v2", f.task.TaskID)
	depDevelop := createStandaloneTodoCard(t, f.a, "dep-dev", "", f.task.TaskID)

	deliveryGit(t, f.first, "push", "origin", f.commit+":refs/heads/v2")
	_, err := f.a.VerifyStandalonePrerequisites(t.Context(), f.first, cfg, depV2)
	testassert.ErrContains(t, err, "not done or archived with RESULT completed")

	deliveryGit(t, f.first, "push", "--force", "origin", f.base+":refs/heads/v2")

	devOpts := f.options("deliver-to-develop")
	devOpts.TargetRef = "refs/heads/develop"
	devResult, err := f.a.Integrate(t.Context(), f.first, devOpts)
	testassert.NoErr(t, err)
	f.complete(devResult)

	_, err = f.a.VerifyStandalonePrerequisites(t.Context(), f.first, cfg, depV2)
	testassert.ErrContains(t, err, "not contained in integration target v2")

	_, err = f.a.Project.Claim(t.Context(), client.NewKey(), depV2.TaskID, api.ClaimRequest{
		BranchMode: "main-develop", ClientID: f.a.Client.ClientID(), ExecutionID: remote.NewExecutionID(), Owner: "claude",
	})
	testassert.True(t, api.IsCode(err, api.CodeBoardRejected), "claim without prerequisite attestation must fail: %v", err)

	_, err = f.a.Project.Claim(t.Context(), client.NewKey(), depV2.TaskID, api.ClaimRequest{
		BranchMode: "main-develop", ClientID: f.a.Client.ClientID(), ExecutionID: remote.NewExecutionID(), Owner: "claude",
		PrerequisiteCheck: &api.PrerequisiteAttestation{
			TaskRevision: depV2.Revision,
			TargetBranch: "develop",
			VerifiedIDs:  []string{f.task.TaskID},
		},
	})
	testassert.True(t, api.IsCode(err, api.CodeBoardRejected), "claim with wrong target attestation must fail: %v", err)

	devAttest, err := f.a.VerifyStandalonePrerequisites(t.Context(), f.first, cfg, depDevelop)
	testassert.NoErr(t, err)
	testassert.True(t, devAttest != nil && devAttest.TargetBranch == "develop" && devAttest.TaskRevision == depDevelop.Revision)

	deliveryGit(t, f.first, "push", "origin", f.commit+":refs/heads/v2")
	v2Attest, err := f.a.VerifyStandalonePrerequisites(t.Context(), f.first, cfg, depV2)
	testassert.NoErr(t, err)
	testassert.True(t, v2Attest != nil && v2Attest.TargetBranch == "v2" && v2Attest.TaskRevision == depV2.Revision)

	_, err = f.a.Project.Move(t.Context(), "", f.task.TaskID, api.Move{
		State: "archived", Result: "completed", Reason: "completed prereq", Decision: "user decision",
	}, nil)
	testassert.NoErr(t, err)
	v2ArchivedAttest, err := f.a.VerifyStandalonePrerequisites(t.Context(), f.first, cfg, depV2)
	testassert.NoErr(t, err)
	testassert.True(t, v2ArchivedAttest != nil && v2ArchivedAttest.TargetBranch == "v2")

	claimGrant, err := f.a.Project.Claim(t.Context(), client.NewKey(), depV2.TaskID, api.ClaimRequest{
		BranchMode: "main-develop", ClientID: f.a.Client.ClientID(), ExecutionID: remote.NewExecutionID(), Owner: "claude",
		ExpectedRevision: depV2.Revision, PrerequisiteCheck: v2ArchivedAttest,
	})
	testassert.NoErr(t, err)
	testassert.Eq(t, claimGrant.Task.State, "working")

	notDone := createStandaloneTodoCard(t, f.a, "planned-first", "v2", "")
	plannedSecond := createStandaloneTodoCard(t, f.a, "planned-second", "v2", notDone.TaskID)
	testassert.ErrContains(t, testassert.ErrOf(f.a.VerifyStandalonePrerequisites(t.Context(), f.first, cfg, plannedSecond)), "not done or archived")
	_, err = f.a.VerifyStandalonePrerequisitesExcluding(t.Context(), f.first, cfg, plannedSecond, map[string]bool{notDone.TaskID: true, plannedSecond.TaskID: true})
	testassert.NoErr(t, err)
}

func TestStandaloneIntegrationRetryAndHolderEnforcementWithoutGroups(t *testing.T) {
	t.Setenv(config.EnvLang, "en")
	f := newIntegrationFixture(t)

	_, err := f.b.Integrate(t.Context(), f.second, f.options("wrong-holder-attempt"))
	testassert.Err(t, err, "foreign host must not integrate standalone card")

	staleCred := f.credential
	staleCred.Generation = f.credential.Generation + 1
	staleReq := api.IntegrationRequest{
		Purpose: "deliver", TargetRef: "refs/heads/v2", Commit: f.commit, BaseCommit: f.base, ExpectedTarget: f.base,
		ExecutionID: remote.NewExecutionID(), ActorExecutionID: staleCred.ExecutionID, Decision: "stale test",
		Members: []api.IntegrationMember{{TaskID: f.task.TaskID, Revision: f.task.Revision, Generation: f.credential.Generation, DeliveryCommit: f.commit}},
		Edges:   []api.IntegrationEdge{{Ancestor: f.base, Descendant: f.commit}},
	}
	_, err = f.a.Project.ClaimIntegration(t.Context(), client.NewKey(), staleReq, *staleCred.Claim())
	testassert.Err(t, err, "stale generation must be rejected")

	opts := f.options("solo-idempotent-deliver")
	firstResult, err := f.a.Integrate(t.Context(), f.first, opts)
	testassert.NoErr(t, err)
	headAfterFirst := f.targetHead()
	testassert.Eq(t, headAfterFirst, f.commit)

	retryResult, err := f.a.Integrate(t.Context(), f.first, opts)
	testassert.NoErr(t, err)
	testassert.Eq(t, retryResult.ID, firstResult.ID)
	testassert.Eq(t, retryResult.Request.ExecutionID, firstResult.Request.ExecutionID)
	testassert.Eq(t, f.targetHead(), headAfterFirst)

	f.credential.Worktree = f.first
	testassert.NoErr(t, f.a.SaveCredential(f.credential))
	current, err := f.a.Project.Show(t.Context(), f.task.TaskID)
	testassert.NoErr(t, err)
	_, err = f.a.Project.PutDocument(t.Context(), "", f.task.TaskID, api.Document{
		Path: "report.md", Text: "Standalone completion report.", ExpectedRevision: current.Revision,
	}, f.credential.Claim())
	testassert.NoErr(t, err)
	done, cleanup, err := f.a.MoveTaskCleaningEvidence(t.Context(), f.task.TaskID, api.Move{State: "done", Result: "completed"})
	testassert.NoErr(t, err)
	testassert.Eq(t, done.State, "done")
	testassert.Eq(t, cleanup.Warning(), "")
}
