package launch

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/testassert"
)

func resolveConflictInWorktree(t *testing.T, dir, targetRef, file, content, msg string) string {
	t.Helper()
	cmd := exec.Command("git", "merge", "--no-edit", targetRef)
	cmd.Dir = dir
	_ = cmd.Run()
	testassert.NoErr(t, os.WriteFile(filepath.Join(dir, file), []byte(content), 0o600))
	deliverTestGit(t, dir, "add", file)
	deliverTestGit(t, dir, "commit", "-m", msg)
	return deliverTestGit(t, dir, "rev-parse", "HEAD")
}

func TestDeliverViaCommitOriginConflictE2E(t *testing.T) {
	env := newDeliverTestEnv(t, deliverModeOrigin, "main")
	task, _, taskDir := env.createCard("origin-via-e2e", "", "", "working", true, true)
	commit := deliverTestCommitFile(t, taskDir, "shared.txt", "task version\n", "task change")
	env.createPlan(task.TaskID, env.base, commit, true, true)
	ownBranch := env.pushRemoteTaskBranch(taskDir, task.TaskID, "g1", commit)

	foreign := deliverTestCommitFile(t, env.mainDir, "shared.txt", "main version\n", "conflicting main change")
	deliverTestGit(t, env.mainDir, "push", "origin", "main")

	t.Chdir(taskDir)
	code, stdout, stderr := commandtest.Capture(func() int {
		return commandtest.Run(NewDeliverCommand(), task.TaskID, "--decision", "ref-origin-via")
	})
	testassert.Eq(t, code, 1, "conflict must fail; stdout=%q stderr=%q", stdout, stderr)
	expectedCmd := "kander deliver " + task.TaskID + " --decision ref-origin-via --via-commit <merge-commit>"
	testassert.Contains(t, stderr, expectedCmd)
	testassert.Contains(t, stderr, "git fetch origin main")
	testassert.Contains(t, stderr, "FETCH_HEAD")
	testassert.Eq(t, strings.Fields(deliverTestGit(t, env.mainDir, "ls-remote", "--heads", "origin", "refs/heads/main"))[0], foreign)

	deliverTestGit(t, taskDir, "fetch", "origin", "main")
	mergeCommit := resolveConflictInWorktree(t, taskDir, "FETCH_HEAD", "shared.txt", "resolved origin version\n", "resolve origin conflict")
	deliverTestGit(t, taskDir, "push", "origin", "HEAD:refs/heads/"+ownBranch)

	code, stdout, stderr = commandtest.Capture(func() int {
		return commandtest.Run(NewDeliverCommand(), "--json", task.TaskID, "--decision", "ref-origin-via", "--via-commit", mergeCommit[:12])
	})
	testassert.Eq(t, code, 0, "via-commit deliver must succeed; stdout=%q stderr=%q", stdout, stderr)

	var res deliverResult
	testassert.NoErr(t, json.Unmarshal([]byte(stdout), &res))
	testassert.Eq(t, res.Commit, commit)
	testassert.Eq(t, res.Steps.PublishDelivery, deliverStepPerformed)
	testassert.Eq(t, res.Steps.Integrate, deliverStepPerformed)
	testassert.Eq(t, res.Steps.VerifyAndSync, deliverStepPerformed)
	testassert.Eq(t, res.Steps.CleanupRemote, deliverStepPerformed)
	testassert.True(t, res.Integration != nil && res.Integration.Containment == api.IntegrationVia && res.Integration.ViaCommit == mergeCommit, "integration: %+v", res.Integration)
	testassert.Eq(t, deliverTestGit(t, env.mainDir, "rev-parse", "refs/heads/main"), mergeCommit)
	testassert.Eq(t, len(env.listRemoteTaskBranches(task.TaskID)), 0)

	shown, err := env.session.Project.Show(t.Context(), task.TaskID)
	testassert.NoErr(t, err)
	testassert.Eq(t, shown.State, "review")
	testassert.True(t, shown.Delivery != nil && shown.Delivery.Commit == commit, "published delivery must remain closed review target")
}

func TestDeliverViaCommitLocalBoundConflictE2E(t *testing.T) {
	env := newDeliverTestEnv(t, deliverModeLocal, "main")
	task, _, taskDir := env.createCard("local-via-e2e", "", "", "working", true, true)
	commit := deliverTestCommitFile(t, taskDir, "shared.txt", "task version\n", "task change")
	env.createPlan(task.TaskID, env.base, commit, true, true)

	foreign := deliverTestCommitFile(t, env.mainDir, "shared.txt", "main version\n", "conflicting local main change")

	t.Chdir(taskDir)
	code, stdout, stderr := commandtest.Capture(func() int {
		return commandtest.Run(NewDeliverCommand(), task.TaskID, "--decision", "ref-local-via")
	})
	testassert.Eq(t, code, 1, "local conflict must fail; stdout=%q stderr=%q", stdout, stderr)
	expectedCmd := "kander deliver " + task.TaskID + " --decision ref-local-via --via-commit <merge-commit>"
	testassert.Contains(t, stderr, expectedCmd)
	testassert.NotContains(t, stderr, "origin/main")
	testassert.Eq(t, deliverTestGit(t, env.mainDir, "rev-parse", "refs/heads/main"), foreign)

	mergeCommit := resolveConflictInWorktree(t, taskDir, "main", "shared.txt", "resolved local version\n", "resolve local conflict")

	code, stdout, stderr = commandtest.Capture(func() int {
		return commandtest.Run(NewDeliverCommand(), "--json", task.TaskID, "--decision", "ref-local-via", "--via-commit", mergeCommit)
	})
	testassert.Eq(t, code, 0, "local via-commit deliver must succeed; stdout=%q stderr=%q", stdout, stderr)

	var res deliverResult
	testassert.NoErr(t, json.Unmarshal([]byte(stdout), &res))
	testassert.Eq(t, res.Commit, commit)
	testassert.Eq(t, res.Steps.Integrate, deliverStepPerformed)
	testassert.Eq(t, res.Steps.CleanupRemote, deliverStepNotApplicable)
	testassert.True(t, res.Integration != nil && res.Integration.Containment == api.IntegrationVia && res.Integration.ViaCommit == mergeCommit, "integration: %+v", res.Integration)
	testassert.Eq(t, deliverTestGit(t, env.mainDir, "rev-parse", "refs/heads/main"), mergeCommit)

	shown, err := env.session.Project.Show(t.Context(), task.TaskID)
	testassert.NoErr(t, err)
	testassert.Eq(t, shown.State, "review")
	testassert.True(t, shown.Delivery != nil && shown.Delivery.Commit == commit, "published delivery must remain closed review target")
}

func TestDeliverViaCommitInvalidStates(t *testing.T) {
	env := newDeliverTestEnv(t, deliverModeOrigin, "main")
	task, _, taskDir := env.createCard("via-invalid", "", "", "working", true, true)
	commit := deliverTestCommitFile(t, taskDir, "task.txt", "task\n", "task change")
	env.createPlan(task.TaskID, env.base, commit, true, true)
	ownBranch := env.pushRemoteTaskBranch(taskDir, task.TaskID, "g1", commit)

	foreign := deliverTestCommitFile(t, env.mainDir, "other.txt", "main\n", "non-conflicting main change")
	deliverTestGit(t, env.mainDir, "push", "origin", "main")

	unmerged := deliverTestCommitFile(t, taskDir, "extra.txt", "extra\n", "commit without target")
	deliverTestGit(t, taskDir, "push", "origin", "HEAD:refs/heads/"+ownBranch)

	deliverTestGit(t, taskDir, "checkout", "-q", "-b", "target-side", foreign)
	targetOnly := deliverTestCommitFile(t, taskDir, "target-only.txt", "only\n", "missing reviewed commit")
	deliverTestGit(t, taskDir, "push", "origin", targetOnly+":refs/heads/target-only")

	deliverTestGit(t, taskDir, "checkout", "-q", ownBranch)
	deliverTestGit(t, taskDir, "reset", "-q", "--hard", commit)
	deliverTestGit(t, taskDir, "fetch", "origin", "main")
	deliverTestGit(t, taskDir, "merge", "--no-edit", "origin/main")
	unpushedMerge := deliverTestGit(t, taskDir, "rev-parse", "HEAD")

	for _, tc := range []struct {
		name string
		via  string
	}{
		{"nonexistent", strings.Repeat("d", 40)},
		{"missing reviewed commit", targetOnly},
		{"missing current target", unmerged},
		{"not pushed to origin", unpushedMerge},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env.resetWrites()
			_, err := executeDeliverWithVia(t.Context(), env.session, env.cfg, taskDir, task.TaskID, "ref-invalid", tc.via)
			testassert.Err(t, err)
			testassert.Eq(t, strings.Fields(deliverTestGit(t, env.mainDir, "ls-remote", "--heads", "origin", "refs/heads/main"))[0], foreign)
			testassert.Eq(t, len(env.recordedWrites()), 0, "invalid via-commit must fail before server writes")
		})
	}
}

func TestDeliverViaCommitTargetAdvancedAfterMerge(t *testing.T) {
	t.Run("target diverges cleanly after merge commit", func(t *testing.T) {
		env := newDeliverTestEnv(t, deliverModeOrigin, "main")
		task, _, taskDir := env.createCard("via-target-moved", "", "", "working", true, true)
		commit := deliverTestCommitFile(t, taskDir, "shared.txt", "task\n", "task change")
		env.createPlan(task.TaskID, env.base, commit, true, true)
		ownBranch := env.pushRemoteTaskBranch(taskDir, task.TaskID, "g1", commit)

		deliverTestCommitFile(t, env.mainDir, "shared.txt", "main\n", "conflicting main change")
		deliverTestGit(t, env.mainDir, "push", "origin", "main")

		deliverTestGit(t, taskDir, "fetch", "origin", "main")
		mergeCommit := resolveConflictInWorktree(t, taskDir, "origin/main", "shared.txt", "resolved\n", "resolve conflict")
		deliverTestGit(t, taskDir, "push", "origin", "HEAD:refs/heads/"+ownBranch)

		laterMain := deliverTestCommitFile(t, env.mainDir, "later.txt", "later\n", "non-conflicting advance")
		deliverTestGit(t, env.mainDir, "push", "origin", "main")

		res, err := executeDeliverWithVia(t.Context(), env.session, env.cfg, taskDir, task.TaskID, "ref-moved", mergeCommit)
		testassert.NoErr(t, err)
		testassert.True(t, res.Integration != nil && res.Integration.Containment == api.IntegrationVia, "integration: %+v", res.Integration)
		testassert.NotEq(t, res.Integration.ViaCommit, mergeCommit)

		integ, err := env.session.Project.TaskIntegration(t.Context(), task.TaskID)
		testassert.NoErr(t, err)
		testassert.True(t, integ.Request.ViaAutoMerge, "expected auto-merge of moved target and via commit")
		testassert.Eq(t, integ.Request.ViaSource, mergeCommit)
		parents := strings.Fields(deliverTestGit(t, env.mainDir, "rev-list", "--parents", "-n", "1", integ.Request.ViaCommit))
		testassert.Eq(t, len(parents), 3)
		testassert.Eq(t, parents[1], laterMain)
		testassert.Eq(t, parents[2], mergeCommit)
	})

	t.Run("target already contains via commit", func(t *testing.T) {
		env := newDeliverTestEnv(t, deliverModeOrigin, "main")
		task, _, taskDir := env.createCard("via-already-in-target", "", "", "working", true, true)
		commit := deliverTestCommitFile(t, taskDir, "shared.txt", "task\n", "task change")
		env.createPlan(task.TaskID, env.base, commit, true, true)
		ownBranch := env.pushRemoteTaskBranch(taskDir, task.TaskID, "g1", commit)

		deliverTestCommitFile(t, env.mainDir, "shared.txt", "main\n", "conflicting main change")
		deliverTestGit(t, env.mainDir, "push", "origin", "main")

		deliverTestGit(t, taskDir, "fetch", "origin", "main")
		mergeCommit := resolveConflictInWorktree(t, taskDir, "origin/main", "shared.txt", "resolved\n", "resolve conflict")
		deliverTestGit(t, taskDir, "push", "origin", "HEAD:refs/heads/"+ownBranch)

		deliverTestGit(t, env.mainDir, "fetch", "origin", ownBranch)
		deliverTestGit(t, env.mainDir, "merge", "--ff-only", mergeCommit)
		ahead := deliverTestCommitFile(t, env.mainDir, "after.txt", "after\n", "commit after via")
		deliverTestGit(t, env.mainDir, "push", "origin", "main")

		res, err := executeDeliverWithVia(t.Context(), env.session, env.cfg, taskDir, task.TaskID, "ref-contained", mergeCommit)
		testassert.NoErr(t, err)
		testassert.True(t, res.Integration != nil && res.Integration.Containment == api.IntegrationVia && res.Integration.ViaCommit == ahead)

		integ, err := env.session.Project.TaskIntegration(t.Context(), task.TaskID)
		testassert.NoErr(t, err)
		testassert.True(t, integ.Request.AlreadyContained)
		testassert.Eq(t, integ.Request.ViaSource, mergeCommit)
	})
}

func TestDeliverViaCommitInterruptedBeforeLocalSyncRerun(t *testing.T) {
	t.Run("same via-commit resumes from step 5 without pushing", func(t *testing.T) {
		env := newDeliverTestEnv(t, deliverModeOrigin, "main")
		task, _, taskDir := env.createCard("via-resume-same", "", "", "working", true, true)
		commit := deliverTestCommitFile(t, taskDir, "shared.txt", "task\n", "task change")
		env.createPlan(task.TaskID, env.base, commit, true, true)
		ownBranch := env.pushRemoteTaskBranch(taskDir, task.TaskID, "g1", commit)

		deliverTestCommitFile(t, env.mainDir, "shared.txt", "main\n", "conflicting main change")
		deliverTestGit(t, env.mainDir, "push", "origin", "main")

		deliverTestGit(t, taskDir, "fetch", "origin", "main")
		mergeCommit := resolveConflictInWorktree(t, taskDir, "origin/main", "shared.txt", "resolved\n", "resolve conflict")
		deliverTestGit(t, taskDir, "push", "origin", "HEAD:refs/heads/"+ownBranch)

		dirtyPath := filepath.Join(env.mainDir, "dirty.txt")
		testassert.NoErr(t, os.WriteFile(dirtyPath, []byte("uncommitted\n"), 0o600))

		first, err := executeDeliverWithVia(t.Context(), env.session, env.cfg, taskDir, task.TaskID, "ref-resume", mergeCommit)
		testassert.NoErr(t, err)
		testassert.Eq(t, first.Steps.Integrate, deliverStepPerformed)
		testassert.Eq(t, first.LocalSync.Status, deliverSyncNotSynced)
		testassert.Eq(t, first.Steps.CleanupRemote, deliverStepSkipped)

		testassert.NoErr(t, os.Remove(dirtyPath))
		gitLog := installFakeGit(t)
		second, err := executeDeliverWithVia(t.Context(), env.session, env.cfg, taskDir, task.TaskID, "ref-resume", mergeCommit)
		testassert.NoErr(t, err)
		testassert.Eq(t, second.OperationID, first.OperationID)
		testassert.Eq(t, second.Steps.Integrate, deliverStepAlreadyDone)
		testassert.Eq(t, second.LocalSync.Status, deliverSyncSynced)
		testassert.Eq(t, second.Steps.CleanupRemote, deliverStepPerformed)
		testassert.Eq(t, deliverTestGit(t, env.mainDir, "rev-parse", "refs/heads/main"), mergeCommit)
		for _, call := range fakeGitCalls(t, gitLog, "push") {
			joined := strings.Join(call, " ")
			testassert.False(t, strings.Contains(joined, "refs/heads/main"), "rerun must not push target branch again: %s", joined)
		}
	})

	t.Run("different via-commit after integration does not duplicate push", func(t *testing.T) {
		env := newDeliverTestEnv(t, deliverModeOrigin, "main")
		task, _, taskDir := env.createCard("via-resume-diff", "", "", "working", true, true)
		commit := deliverTestCommitFile(t, taskDir, "shared.txt", "task\n", "task change")
		env.createPlan(task.TaskID, env.base, commit, true, true)
		ownBranch := env.pushRemoteTaskBranch(taskDir, task.TaskID, "g1", commit)

		deliverTestCommitFile(t, env.mainDir, "shared.txt", "main\n", "conflicting main change")
		deliverTestGit(t, env.mainDir, "push", "origin", "main")

		deliverTestGit(t, taskDir, "fetch", "origin", "main")
		mergeCommit1 := resolveConflictInWorktree(t, taskDir, "origin/main", "shared.txt", "resolved 1\n", "resolve conflict 1")
		deliverTestGit(t, taskDir, "push", "origin", "HEAD:refs/heads/"+ownBranch)

		deliverTestGit(t, taskDir, "checkout", "-q", "-b", "alt-merge", commit)
		mergeCommit2 := resolveConflictInWorktree(t, taskDir, "origin/main", "shared.txt", "resolved 2\n", "resolve conflict 2")
		deliverTestGit(t, taskDir, "push", "origin", mergeCommit2+":refs/heads/alt-merge")
		deliverTestGit(t, taskDir, "checkout", "-q", ownBranch)

		dirtyPath := filepath.Join(env.mainDir, "dirty.txt")
		testassert.NoErr(t, os.WriteFile(dirtyPath, []byte("uncommitted\n"), 0o600))

		first, err := executeDeliverWithVia(t.Context(), env.session, env.cfg, taskDir, task.TaskID, "ref-diff", mergeCommit1)
		testassert.NoErr(t, err)
		testassert.Eq(t, first.Steps.Integrate, deliverStepPerformed)
		testassert.Eq(t, first.LocalSync.Status, deliverSyncNotSynced)

		testassert.NoErr(t, os.Remove(dirtyPath))
		gitLog := installFakeGit(t)
		second, err := executeDeliverWithVia(t.Context(), env.session, env.cfg, taskDir, task.TaskID, "ref-diff", mergeCommit2)
		testassert.NoErr(t, err)
		testassert.NotEq(t, second.OperationID, first.OperationID)
		testassert.Eq(t, second.Steps.Integrate, deliverStepAlreadyDone)
		testassert.True(t, second.Integration != nil && second.Integration.ViaCommit == mergeCommit1, "must keep already-integrated via commit")
		testassert.Eq(t, second.LocalSync.Status, deliverSyncSynced)
		testassert.Eq(t, deliverTestGit(t, env.mainDir, "rev-parse", "refs/heads/main"), mergeCommit1)
		for _, call := range fakeGitCalls(t, gitLog, "push") {
			joined := strings.Join(call, " ")
			testassert.False(t, strings.Contains(joined, "refs/heads/main"), "rerun with different via-commit must not push target branch: %s", joined)
		}
	})
}

func TestDeliverViaCommitSideBranchMergeRejected(t *testing.T) {
	env := newDeliverTestEnv(t, deliverModeOrigin, "main")
	task, _, taskDir := env.createCard("via-side-branch", "", "", "working", true, true)
	commit := deliverTestCommitFile(t, taskDir, "task.txt", "task\n", "task change")
	env.createPlan(task.TaskID, env.base, commit, true, true)
	ownBranch := env.pushRemoteTaskBranch(taskDir, task.TaskID, "g1", commit)

	deliverTestGit(t, env.mainDir, "checkout", "-q", "-b", "side-s", env.base)
	sideS := deliverTestCommitFile(t, env.mainDir, "side.txt", "side\n", "side branch S")
	deliverTestGit(t, env.mainDir, "checkout", "-q", "main")
	deliverTestCommitFile(t, env.mainDir, "main-a.txt", "main-a\n", "main commit A")
	deliverTestGit(t, env.mainDir, "merge", "--no-edit", "side-s")
	targetT := deliverTestGit(t, env.mainDir, "rev-parse", "HEAD")
	deliverTestGit(t, env.mainDir, "push", "origin", "main")

	deliverTestGit(t, taskDir, "fetch", "origin", "main")
	deliverTestGit(t, taskDir, "merge", "--no-edit", sideS)
	viaV := deliverTestGit(t, taskDir, "rev-parse", "HEAD")
	deliverTestGit(t, taskDir, "push", "origin", "HEAD:refs/heads/"+ownBranch)

	env.resetWrites()
	_, err := executeDeliverWithVia(t.Context(), env.session, env.cfg, taskDir, task.TaskID, "ref-side", viaV)
	testassert.Err(t, err)
	testassert.Contains(t, err.Error(), "main")
	testassert.Eq(t, strings.Fields(deliverTestGit(t, env.mainDir, "ls-remote", "--heads", "origin", "refs/heads/main"))[0], targetT)
	testassert.Eq(t, len(env.recordedWrites()), 0)
}

func TestDeliverViaCommitCompletedRerunRejectsInvalidVia(t *testing.T) {
	env := newDeliverTestEnv(t, deliverModeOrigin, "main")
	task, _, taskDir := env.createCard("via-done-invalid", "", "", "working", true, true)
	commit := deliverTestCommitFile(t, taskDir, "shared.txt", "task\n", "task change")
	env.createPlan(task.TaskID, env.base, commit, true, true)
	ownBranch := env.pushRemoteTaskBranch(taskDir, task.TaskID, "g1", commit)

	foreign := deliverTestCommitFile(t, env.mainDir, "shared.txt", "main\n", "conflicting main change")
	deliverTestGit(t, env.mainDir, "push", "origin", "main")

	deliverTestGit(t, taskDir, "fetch", "origin", "main")
	mergeV1 := resolveConflictInWorktree(t, taskDir, "origin/main", "shared.txt", "resolved 1\n", "resolve 1")
	deliverTestGit(t, taskDir, "push", "origin", "HEAD:refs/heads/"+ownBranch)

	res, err := executeDeliverWithVia(t.Context(), env.session, env.cfg, taskDir, task.TaskID, "ref-1", mergeV1)
	testassert.NoErr(t, err)
	testassert.Eq(t, res.Integration.ViaCommit, mergeV1)

	deliverTestGit(t, taskDir, "checkout", "-q", "-b", "no-c", foreign)
	badV2 := deliverTestCommitFile(t, taskDir, "other.txt", "no-c\n", "missing C")
	deliverTestGit(t, taskDir, "push", "origin", badV2+":refs/heads/no-c")
	deliverTestGit(t, taskDir, "checkout", "-q", ownBranch)

	_, err = executeDeliverWithVia(t.Context(), env.session, env.cfg, taskDir, task.TaskID, "ref-1", badV2)
	testassert.Err(t, err)
	testassert.Eq(t, strings.Fields(deliverTestGit(t, env.mainDir, "ls-remote", "--heads", "origin", "refs/heads/main"))[0], mergeV1)

	deliverTestGit(t, taskDir, "checkout", "-q", "-b", "side-only", env.base)
	sideCommit := deliverTestCommitFile(t, taskDir, "side.txt", "side\n", "unrelated side")
	deliverTestGit(t, taskDir, "checkout", "-q", "-b", "no-target", commit)
	deliverTestGit(t, taskDir, "merge", "--no-edit", sideCommit)
	missingTargetV2 := deliverTestGit(t, taskDir, "rev-parse", "HEAD")
	deliverTestGit(t, taskDir, "push", "origin", missingTargetV2+":refs/heads/no-target")
	deliverTestGit(t, taskDir, "checkout", "-q", ownBranch)

	_, err = executeDeliverWithVia(t.Context(), env.session, env.cfg, taskDir, task.TaskID, "ref-1", missingTargetV2)
	testassert.Err(t, err)
	testassert.Contains(t, err.Error(), "main")
	testassert.Eq(t, strings.Fields(deliverTestGit(t, env.mainDir, "ls-remote", "--heads", "origin", "refs/heads/main"))[0], mergeV1)
}

func TestDeliverViaCommitFromReviewWithStaleOriginTracking(t *testing.T) {
	env := newDeliverTestEnv(t, deliverModeOrigin, "main")
	task, _, taskDir := env.createCard("via-review-stale", "", "", "working", true, true)
	commit := deliverTestCommitFile(t, taskDir, "shared.txt", "task\n", "task change")
	env.createPlan(task.TaskID, env.base, commit, true, true)
	ownBranch := env.pushRemoteTaskBranch(taskDir, task.TaskID, "g1", commit)

	_, err := env.session.MoveTask(t.Context(), task.TaskID, api.Move{State: "review", DeliveryCommit: commit})
	testassert.NoErr(t, err)

	otherClone := filepath.Join(t.TempDir(), "other-clone")
	deliverTestGit(t, t.TempDir(), "clone", "-q", env.bareDir, otherClone)
	deliverTestGit(t, otherClone, "config", "user.name", "Other")
	deliverTestGit(t, otherClone, "config", "user.email", "other@example.com")
	deliverTestCommitFile(t, otherClone, "shared.txt", "remote conflict\n", "advance remote main")
	deliverTestGit(t, otherClone, "push", "-q", "origin", "main")
	testassert.Eq(t, deliverTestGit(t, taskDir, "rev-parse", "origin/main"), env.base, "origin/main in task worktree must stay stale at B")

	_, err = executeDeliver(t.Context(), env.session, env.cfg, taskDir, task.TaskID, "ref-stale")
	testassert.Err(t, err)
	testassert.Contains(t, err.Error(), "git fetch origin main")
	testassert.Contains(t, err.Error(), "FETCH_HEAD")
	testassert.Contains(t, err.Error(), "kander deliver "+task.TaskID+" --decision ref-stale --via-commit <merge-commit>")

	deliverTestGit(t, taskDir, "fetch", "origin", "main")
	mergeCommit := resolveConflictInWorktree(t, taskDir, "FETCH_HEAD", "shared.txt", "resolved stale\n", "resolve stale")
	deliverTestGit(t, taskDir, "push", "origin", "HEAD:refs/heads/"+ownBranch)

	res, err := executeDeliverWithVia(t.Context(), env.session, env.cfg, taskDir, task.TaskID, "ref-stale", mergeCommit)
	testassert.NoErr(t, err)
	testassert.True(t, res.Integration != nil && res.Integration.Containment == api.IntegrationVia && res.Integration.ViaCommit == mergeCommit)
}
