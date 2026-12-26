package launch

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestDeliverStep5DirtyWorktreeDefersStep6UntilCleaned(t *testing.T) {
	env := newDeliverTestEnv(t, deliverModeOrigin, "main")
	task, _, taskDir := env.createCard("dirty-target", "", "", "working", true, true)
	commit := deliverTestCommitFile(t, taskDir, "feat.txt", "ok\n", "feature commit")
	env.createPlan(task.TaskID, env.base, commit, true, true)
	ownBranch := env.pushRemoteTaskBranch(taskDir, task.TaskID, "g1", commit)

	dirtyFile := filepath.Join(env.mainDir, "untracked.txt")
	testassert.NoErr(t, os.WriteFile(dirtyFile, []byte("keep me\n"), 0o600))

	res, err := executeDeliver(t.Context(), env.session, env.cfg, taskDir, task.TaskID, "ref-dirty")
	testassert.NoErr(t, err)
	testassert.Eq(t, res.Steps.Integrate, deliverStepPerformed)
	testassert.Eq(t, res.Steps.VerifyAndSync, deliverStepPerformed)
	testassert.True(t, res.LocalSync != nil && res.LocalSync.Status == deliverSyncNotSynced)
	testassert.Eq(t, res.Steps.CleanupRemote, deliverStepSkipped)
	testassert.Eq(t, len(res.DeletedRemoteBranches), 0)
	testassert.Eq(t, len(res.Remaining), 5, "remaining must include Step 6 plus 4 agent steps: %v", res.Remaining)
	testassert.Contains(t, res.Remaining[0], "Step 6")

	text := formatDeliverText(res)
	testassert.Contains(t, text, "local not synced")

	raw, err := os.ReadFile(dirtyFile)
	testassert.NoErr(t, err)
	testassert.Eq(t, string(raw), "keep me\n", "dirty file must be untouched")
	testassert.Eq(t, deliverTestGit(t, env.mainDir, "stash", "list"), "", "must not stash")
	testassert.Eq(t, deliverTestGit(t, env.mainDir, "rev-parse", "refs/heads/main"), env.base, "local main must stay untouched")
	testassert.Eq(t, len(env.listRemoteTaskBranches(task.TaskID)), 1, "remote task branch must not be deleted while local not synced")

	testassert.NoErr(t, os.Remove(dirtyFile))

	rerun, err := executeDeliver(t.Context(), env.session, env.cfg, taskDir, task.TaskID, "ref-dirty")
	testassert.NoErr(t, err)
	testassert.Eq(t, rerun.Steps.CheckDelivery, deliverStepAlreadyDone)
	testassert.Eq(t, rerun.Steps.PublishDelivery, deliverStepAlreadyDone)
	testassert.Eq(t, rerun.Steps.Integrate, deliverStepAlreadyDone)
	testassert.Eq(t, rerun.Steps.VerifyAndSync, deliverStepPerformed)
	testassert.True(t, rerun.LocalSync != nil && rerun.LocalSync.Status == deliverSyncSynced)
	testassert.Eq(t, rerun.Steps.CleanupRemote, deliverStepPerformed)
	testassert.Eq(t, len(rerun.DeletedRemoteBranches), 1)
	testassert.Eq(t, rerun.DeletedRemoteBranches[0], ownBranch)
	testassert.Eq(t, len(rerun.Remaining), 4)
	testassert.Eq(t, deliverTestGit(t, env.mainDir, "rev-parse", "refs/heads/main"), commit)
	testassert.Eq(t, len(env.listRemoteTaskBranches(task.TaskID)), 0)
}

func TestDeliverStep5DirtyWorktreeRespectsUntrackedWithShowUntrackedNo(t *testing.T) {
	env := newDeliverTestEnv(t, deliverModeOrigin, "main")
	task, _, taskDir := env.createCard("dirty-show-untracked-no", "", "", "working", true, true)
	commit := deliverTestCommitFile(t, taskDir, "feat.txt", "ok\n", "feature commit")
	env.createPlan(task.TaskID, env.base, commit, true, true)
	ownBranch := env.pushRemoteTaskBranch(taskDir, task.TaskID, "g1", commit)

	deliverTestGit(t, env.mainDir, "config", "status.showUntrackedFiles", "no")
	untracked := filepath.Join(env.mainDir, "untracked-note.txt")
	testassert.NoErr(t, os.WriteFile(untracked, []byte("keep\n"), 0o600))

	res, err := executeDeliver(t.Context(), env.session, env.cfg, taskDir, task.TaskID, "ref-untracked-no")
	testassert.NoErr(t, err)
	testassert.True(t, res.LocalSync != nil && res.LocalSync.Status == deliverSyncNotSynced)
	testassert.Eq(t, res.Steps.CleanupRemote, deliverStepSkipped)
	testassert.Eq(t, deliverTestGit(t, env.mainDir, "rev-parse", "refs/heads/main"), env.base, "local main must stay untouched")
	testassert.Eq(t, len(env.listRemoteTaskBranches(task.TaskID)), 1, "remote task branch must stay until local sync succeeds")

	testassert.NoErr(t, os.Remove(untracked))
	rerun, err := executeDeliver(t.Context(), env.session, env.cfg, taskDir, task.TaskID, "ref-untracked-no")
	testassert.NoErr(t, err)
	testassert.True(t, rerun.LocalSync != nil && rerun.LocalSync.Status == deliverSyncSynced)
	testassert.Eq(t, rerun.Steps.CleanupRemote, deliverStepPerformed)
	testassert.Eq(t, len(rerun.DeletedRemoteBranches), 1)
	testassert.Eq(t, rerun.DeletedRemoteBranches[0], ownBranch)
	testassert.Eq(t, deliverTestGit(t, env.mainDir, "rev-parse", "refs/heads/main"), commit)
	testassert.Eq(t, len(env.listRemoteTaskBranches(task.TaskID)), 0)
}

func TestDeliverStep5DirtyWorktreeRespectsDirtySubmoduleWithIgnoreDirty(t *testing.T) {
	env := newDeliverTestEnv(t, deliverModeOrigin, "main")

	subRepo := filepath.Join(t.TempDir(), "sub-origin")
	testassert.NoErr(t, os.MkdirAll(subRepo, 0o700))
	deliverTestGit(t, subRepo, "init", "-b", "main")
	deliverTestGit(t, subRepo, "config", "user.name", "Deliver Tester")
	deliverTestGit(t, subRepo, "config", "user.email", "deliver@example.com")
	deliverTestCommitFile(t, subRepo, "sub.txt", "v1\n", "sub initial")

	deliverTestGit(t, env.mainDir, "-c", "protocol.file.allow=always", "submodule", "add", subRepo, "sub")
	deliverTestGit(t, env.mainDir, "config", "-f", ".gitmodules", "submodule.sub.ignore", "dirty")
	deliverTestGit(t, env.mainDir, "config", "submodule.sub.ignore", "dirty")
	deliverTestGit(t, env.mainDir, "add", ".gitmodules", "sub")
	deliverTestGit(t, env.mainDir, "commit", "-m", "add ignored-dirty submodule")
	deliverTestGit(t, env.mainDir, "push", "origin", "main")
	baseWithSub := deliverTestGit(t, env.mainDir, "rev-parse", "refs/heads/main")
	env.base = baseWithSub

	task, _, taskDir := env.createCard("dirty-submodule-ignore-dirty", "", "", "working", true, true)
	commit := deliverTestCommitFile(t, taskDir, "feat.txt", "ok\n", "feature commit")
	env.createPlan(task.TaskID, baseWithSub, commit, true, true)
	ownBranch := env.pushRemoteTaskBranch(taskDir, task.TaskID, "g1", commit)

	subFile := filepath.Join(env.mainDir, "sub", "sub.txt")
	original, err := os.ReadFile(subFile)
	testassert.NoErr(t, err)
	testassert.NoErr(t, os.WriteFile(subFile, []byte("dirty\n"), 0o600))
	testassert.Eq(t, deliverTestGit(t, env.mainDir, "status", "--porcelain=v1", "--untracked-files=all", "-z"), "", "precondition: default ignore=dirty hides dirty submodule")

	res, err := executeDeliver(t.Context(), env.session, env.cfg, taskDir, task.TaskID, "ref-dirty-sub")
	testassert.NoErr(t, err)
	testassert.Eq(t, res.Steps.Integrate, deliverStepPerformed)
	testassert.Eq(t, res.Steps.VerifyAndSync, deliverStepPerformed)
	testassert.True(t, res.LocalSync != nil && res.LocalSync.Status == deliverSyncNotSynced)
	testassert.Eq(t, res.Steps.CleanupRemote, deliverStepSkipped)
	testassert.Eq(t, len(res.DeletedRemoteBranches), 0)
	testassert.Eq(t, deliverTestGit(t, env.mainDir, "rev-parse", "refs/heads/main"), baseWithSub, "local main must stay untouched")
	testassert.Eq(t, len(env.listRemoteTaskBranches(task.TaskID)), 1, "remote task branch must stay until local sync succeeds")
	raw, err := os.ReadFile(subFile)
	testassert.NoErr(t, err)
	testassert.Eq(t, string(raw), "dirty\n", "dirty submodule file must remain untouched")

	testassert.NoErr(t, os.WriteFile(subFile, original, 0o600))
	rerun, err := executeDeliver(t.Context(), env.session, env.cfg, taskDir, task.TaskID, "ref-dirty-sub")
	testassert.NoErr(t, err)
	testassert.True(t, rerun.LocalSync != nil && rerun.LocalSync.Status == deliverSyncSynced)
	testassert.Eq(t, rerun.Steps.CleanupRemote, deliverStepPerformed)
	testassert.Eq(t, len(rerun.DeletedRemoteBranches), 1)
	testassert.Eq(t, rerun.DeletedRemoteBranches[0], ownBranch)
	testassert.Eq(t, deliverTestGit(t, env.mainDir, "rev-parse", "refs/heads/main"), commit)
	testassert.Eq(t, len(env.listRemoteTaskBranches(task.TaskID)), 0)
}

func TestDeliverStep5UncheckedOutBranchVariants(t *testing.T) {
	t.Run("unchecked-out ancestor fast-forwards via update-ref", func(t *testing.T) {
		env := newDeliverTestEnv(t, deliverModeOrigin, "main")
		task, _, taskDir := env.createCard("unchecked-ff", "", "", "working", true, true)
		commit := deliverTestCommitFile(t, taskDir, "ff.txt", "ok\n", "ff commit")
		env.createPlan(task.TaskID, env.base, commit, true, true)
		ownBranch := env.pushRemoteTaskBranch(taskDir, task.TaskID, "g1", commit)

		deliverTestGit(t, env.mainDir, "checkout", "--detach", env.base)

		res, err := executeDeliver(t.Context(), env.session, env.cfg, taskDir, task.TaskID, "ref-ff")
		testassert.NoErr(t, err)
		testassert.True(t, res.LocalSync != nil && res.LocalSync.Status == deliverSyncSynced)
		testassert.Eq(t, res.Steps.CleanupRemote, deliverStepPerformed)
		testassert.Eq(t, len(res.DeletedRemoteBranches), 1)
		testassert.Eq(t, res.DeletedRemoteBranches[0], ownBranch)
		testassert.Eq(t, deliverTestGit(t, env.mainDir, "rev-parse", "refs/heads/main"), commit)
	})

	t.Run("unchecked-out non-ancestor stays untouched and reports not synced", func(t *testing.T) {
		env := newDeliverTestEnv(t, deliverModeOrigin, "main")
		task, _, taskDir := env.createCard("unchecked-diverged", "", "", "working", true, true)
		commit := deliverTestCommitFile(t, taskDir, "div.txt", "ok\n", "task commit")
		env.createPlan(task.TaskID, env.base, commit, true, true)
		env.pushRemoteTaskBranch(taskDir, task.TaskID, "g1", commit)

		localOnly := deliverTestCommitFile(t, env.mainDir, "local-only.txt", "local\n", "unpushed local commit")
		deliverTestGit(t, env.mainDir, "checkout", "--detach", env.base)

		res, err := executeDeliver(t.Context(), env.session, env.cfg, taskDir, task.TaskID, "ref-div")
		testassert.NoErr(t, err)
		testassert.True(t, res.LocalSync != nil && res.LocalSync.Status == deliverSyncNotSynced)
		testassert.Eq(t, res.Steps.CleanupRemote, deliverStepSkipped)
		testassert.Eq(t, deliverTestGit(t, env.mainDir, "rev-parse", "refs/heads/main"), localOnly, "diverged local ref must not change")
		testassert.Eq(t, len(env.listRemoteTaskBranches(task.TaskID)), 1)
	})

	t.Run("unchecked-out concurrent ref change fails CAS and reports not synced", func(t *testing.T) {
		env := newDeliverTestEnv(t, deliverModeOrigin, "main")
		task, _, taskDir := env.createCard("unchecked-cas", "", "", "working", true, true)
		commit := deliverTestCommitFile(t, taskDir, "cas.txt", "ok\n", "task commit")
		env.createPlan(task.TaskID, env.base, commit, true, true)
		env.pushRemoteTaskBranch(taskDir, task.TaskID, "g1", commit)

		deliverTestGit(t, env.mainDir, "checkout", "-b", "other-local", env.base)
		concurrentCommit := deliverTestCommitFile(t, env.mainDir, "race.txt", "race\n", "concurrent local")
		deliverTestGit(t, env.mainDir, "checkout", "--detach", env.base)

		prevHook := beforeDeliverUpdateRef
		beforeDeliverUpdateRef = func() {
			deliverTestGit(t, env.mainDir, "update-ref", "refs/heads/main", concurrentCommit)
		}
		t.Cleanup(func() { beforeDeliverUpdateRef = prevHook })

		res, err := executeDeliver(t.Context(), env.session, env.cfg, taskDir, task.TaskID, "ref-cas")
		testassert.NoErr(t, err)
		testassert.True(t, res.LocalSync != nil && res.LocalSync.Status == deliverSyncNotSynced)
		testassert.Eq(t, res.Steps.CleanupRemote, deliverStepSkipped)
		testassert.Eq(t, deliverTestGit(t, env.mainDir, "rev-parse", "refs/heads/main"), concurrentCommit, "concurrent ref must stay untouched")
		testassert.Eq(t, len(env.listRemoteTaskBranches(task.TaskID)), 1)
	})

	t.Run("missing local target branch is created from origin target", func(t *testing.T) {
		env := newDeliverTestEnv(t, deliverModeOrigin, "main")
		task, _, taskDir := env.createCard("missing-local", "", "", "working", true, true)
		commit := deliverTestCommitFile(t, taskDir, "create.txt", "ok\n", "create commit")
		env.createPlan(task.TaskID, env.base, commit, true, true)
		ownBranch := env.pushRemoteTaskBranch(taskDir, task.TaskID, "g1", commit)

		deliverTestGit(t, env.mainDir, "checkout", "--detach", env.base)
		deliverTestGit(t, env.mainDir, "branch", "-D", "main")

		res, err := executeDeliver(t.Context(), env.session, env.cfg, taskDir, task.TaskID, "ref-create")
		testassert.NoErr(t, err)
		testassert.True(t, res.LocalSync != nil && res.LocalSync.Status == deliverSyncSynced)
		testassert.Eq(t, res.Steps.CleanupRemote, deliverStepPerformed)
		testassert.Eq(t, len(res.DeletedRemoteBranches), 1)
		testassert.Eq(t, res.DeletedRemoteBranches[0], ownBranch)
		testassert.Eq(t, deliverTestGit(t, env.mainDir, "rev-parse", "refs/heads/main"), commit)
	})
}

func TestDeliverStep6DeletesContainedAndKeepsUncontainedBranches(t *testing.T) {
	env := newDeliverTestEnv(t, deliverModeOrigin, "main")
	task, _, taskDir := env.createCard("branch-filter", "", "", "working", true, true)
	commit := deliverTestCommitFile(t, taskDir, "delivered.txt", "ok\n", "delivered commit")
	env.createPlan(task.TaskID, env.base, commit, true, true)

	containedBranch := env.pushRemoteTaskBranch(taskDir, task.TaskID, "g1", commit)

	extraDir := filepath.Join(env.root, "extra-branch")
	deliverTestGit(t, env.mainDir, "worktree", "add", "-b", "uncontained-tmp", extraDir, env.base)
	uncontainedCommit := deliverTestCommitFile(t, extraDir, "unmerged.txt", "keep\n", "unmerged work")
	uncontainedBranch := env.pushRemoteTaskBranch(extraDir, task.TaskID, "g0", uncontainedCommit)

	prefixSiblingBranch := env.pushRemoteTaskBranch(taskDir, task.TaskID+"-extra", "g1", commit)

	res, err := executeDeliver(t.Context(), env.session, env.cfg, taskDir, task.TaskID, "ref-filter")
	testassert.NoErr(t, err)
	testassert.Eq(t, res.Steps.CleanupRemote, deliverStepPerformed)
	testassert.Eq(t, len(res.DeletedRemoteBranches), 1)
	testassert.Eq(t, res.DeletedRemoteBranches[0], containedBranch)
	testassert.Eq(t, len(res.KeptRemoteBranches), 1)
	testassert.Eq(t, res.KeptRemoteBranches[0].Branch, uncontainedBranch)
	testassert.Eq(t, res.KeptRemoteBranches[0].Commit, uncontainedCommit)

	text := formatDeliverText(res)
	testassert.Contains(t, text, uncontainedBranch)

	remainingOwn := env.listRemoteTaskBranches(task.TaskID)
	testassert.Eq(t, len(remainingOwn), 1)
	testassert.Eq(t, remainingOwn[0], uncontainedBranch)

	siblingOut := deliverTestGit(t, env.mainDir, "ls-remote", "--heads", "origin", "refs/heads/"+prefixSiblingBranch)
	testassert.True(t, siblingOut != "", "branch with taskID-extra prefix must not be touched")
}

func TestDeliverInterruptionResumeAfterSteps3456(t *testing.T) {
	t.Run("after step 3", func(t *testing.T) {
		env := newDeliverTestEnv(t, deliverModeOrigin, "main")
		task, _, taskDir := env.createCard("resume-s3", "", "", "working", true, true)
		commit := deliverTestCommitFile(t, taskDir, "s3.txt", "ok\n", "step 3")
		env.createPlan(task.TaskID, env.base, commit, true, true)
		env.pushRemoteTaskBranch(taskDir, task.TaskID, "g1", commit)

		_, err := env.session.MoveTask(t.Context(), task.TaskID, api.Move{State: "review", DeliveryCommit: commit})
		testassert.NoErr(t, err)

		res, err := executeDeliver(t.Context(), env.session, env.cfg, taskDir, task.TaskID, "ref-s3")
		testassert.NoErr(t, err)
		testassert.Eq(t, res.Steps.CheckDelivery, deliverStepAlreadyDone)
		testassert.Eq(t, res.Steps.PublishDelivery, deliverStepAlreadyDone)
		testassert.Eq(t, res.Steps.Integrate, deliverStepPerformed)
		testassert.Eq(t, res.Steps.VerifyAndSync, deliverStepPerformed)
		testassert.Eq(t, res.Steps.CleanupRemote, deliverStepPerformed)
	})

	t.Run("after step 4", func(t *testing.T) {
		env := newDeliverTestEnv(t, deliverModeOrigin, "main")
		task, _, taskDir := env.createCard("resume-s4", "", "", "working", true, true)
		commit := deliverTestCommitFile(t, taskDir, "s4.txt", "ok\n", "step 4")
		env.createPlan(task.TaskID, env.base, commit, true, true)
		env.pushRemoteTaskBranch(taskDir, task.TaskID, "g1", commit)

		_, err := env.session.MoveTask(t.Context(), task.TaskID, api.Move{State: "review", DeliveryCommit: commit})
		testassert.NoErr(t, err)
		opID := deliverOperationID(task.TaskID, task.Claim.Generation, commit)
		firstInt, err := env.session.Integrate(t.Context(), taskDir, remote.IntegrationOptions{
			OperationID: opID,
			Purpose:     "deliver",
			TargetRef:   "refs/heads/main",
			Commit:      commit,
			TaskID:      task.TaskID,
			Decision:    "ref-s4",
		})
		testassert.NoErr(t, err)

		env.resetWrites()
		res, err := executeDeliver(t.Context(), env.session, env.cfg, taskDir, task.TaskID, "ref-s4")
		testassert.NoErr(t, err)
		testassert.Eq(t, res.OperationID, opID)
		testassert.Eq(t, res.Steps.CheckDelivery, deliverStepAlreadyDone)
		testassert.Eq(t, res.Steps.PublishDelivery, deliverStepAlreadyDone)
		testassert.Eq(t, res.Steps.Integrate, deliverStepAlreadyDone)
		testassert.Eq(t, res.Steps.VerifyAndSync, deliverStepPerformed)
		testassert.Eq(t, res.Steps.CleanupRemote, deliverStepPerformed)
		testassert.Eq(t, len(env.recordedWrites()), 0, "rerun after step 4 must not write to server")

		afterInt, err := env.session.Project.TaskIntegration(t.Context(), task.TaskID)
		testassert.NoErr(t, err)
		testassert.Eq(t, afterInt.Request.ExecutionID, firstInt.Request.ExecutionID, "server must keep the single integration record")
	})

	t.Run("after step 5 and after step 6", func(t *testing.T) {
		env := newDeliverTestEnv(t, deliverModeOrigin, "main")
		task, _, taskDir := env.createCard("resume-s56", "", "", "working", true, true)
		commit := deliverTestCommitFile(t, taskDir, "s56.txt", "ok\n", "step 56")
		env.createPlan(task.TaskID, env.base, commit, true, true)
		ownBranch := env.pushRemoteTaskBranch(taskDir, task.TaskID, "g1", commit)

		_, err := env.session.MoveTask(t.Context(), task.TaskID, api.Move{State: "review", DeliveryCommit: commit})
		testassert.NoErr(t, err)
		opID := deliverOperationID(task.TaskID, task.Claim.Generation, commit)
		firstInt, err := env.session.Integrate(t.Context(), taskDir, remote.IntegrationOptions{
			OperationID: opID,
			Purpose:     "deliver",
			TargetRef:   "refs/heads/main",
			Commit:      commit,
			TaskID:      task.TaskID,
			Decision:    "ref-s56",
		})
		testassert.NoErr(t, err)
		deliverTestGit(t, env.mainDir, "fetch", "origin", "main")
		deliverTestGit(t, env.mainDir, "merge", "--ff-only", "origin/main")

		env.resetWrites()
		res5, err := executeDeliver(t.Context(), env.session, env.cfg, taskDir, task.TaskID, "ref-s56")
		testassert.NoErr(t, err)
		testassert.Eq(t, res5.Steps.Integrate, deliverStepAlreadyDone)
		testassert.True(t, res5.LocalSync != nil && res5.LocalSync.Status == deliverSyncAlreadySynced)
		testassert.Eq(t, res5.Steps.CleanupRemote, deliverStepPerformed)
		testassert.Eq(t, len(res5.DeletedRemoteBranches), 1)
		testassert.Eq(t, res5.DeletedRemoteBranches[0], ownBranch)
		testassert.Eq(t, len(env.recordedWrites()), 0)

		res6, err := executeDeliver(t.Context(), env.session, env.cfg, taskDir, task.TaskID, "ref-s56")
		testassert.NoErr(t, err)
		testassert.Eq(t, res6.Steps.CheckDelivery, deliverStepAlreadyDone)
		testassert.Eq(t, res6.Steps.PublishDelivery, deliverStepAlreadyDone)
		testassert.Eq(t, res6.Steps.Integrate, deliverStepAlreadyDone)
		testassert.True(t, res6.LocalSync != nil && res6.LocalSync.Status == deliverSyncAlreadySynced)
		testassert.Eq(t, res6.Steps.CleanupRemote, deliverStepAlreadyDone)
		testassert.Eq(t, len(res6.DeletedRemoteBranches), 0)
		testassert.Eq(t, len(env.recordedWrites()), 0)

		afterInt, err := env.session.Project.TaskIntegration(t.Context(), task.TaskID)
		testassert.NoErr(t, err)
		testassert.Eq(t, afterInt.Request.ExecutionID, firstInt.Request.ExecutionID)
		testassert.True(t, strings.HasPrefix(res6.OperationID, "deliver-"))
	})
}
