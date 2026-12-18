package review

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

func TestSkipCommandFlagsAndDeterministicIDs(t *testing.T) {
	cmd := NewCommand()
	skipCmd, _, err := cmd.Find([]string{"skip"})
	testassert.NoErr(t, err)
	testassert.Eq(t, skipCmd.Annotations[command.NeedsProject], "true")
	testassert.True(t, skipCmd.LocalNonPersistentFlags().Lookup("schema") == nil, "skip must not declare --schema")
	testassert.True(t, skipCmd.LocalNonPersistentFlags().Lookup("json") == nil, "skip must not declare --json")
	testassert.True(t, skipCmd.LocalNonPersistentFlags().Lookup("reason") != nil, "skip must declare --reason")
	testassert.True(t, skipCmd.LocalNonPersistentFlags().Lookup("base") != nil, "skip must declare --base")
	testassert.True(t, skipCmd.LocalNonPersistentFlags().Lookup("requirement-decision") != nil, "skip must declare --requirement-decision")

	longTaskID := "20261215-formal-retire-wal-machines-and-align-unified-workflow-v2-task"
	testassert.True(t, len(longTaskID) > 64, "long task ID must exceed 64 chars")
	plan1, batch1 := skipPlanIDs(longTaskID)
	plan2, batch2 := skipPlanIDs(longTaskID)
	testassert.Eq(t, plan1, plan2)
	testassert.Eq(t, batch1, batch2)
	testassert.True(t, board.ValidReviewID(plan1), "plan ID invalid: %s", plan1)
	testassert.True(t, board.ValidReviewID(batch1), "batch ID invalid: %s", batch1)
	otherPlan, otherBatch := skipPlanIDs("20261218-other-task")
	testassert.NotEq(t, otherPlan, plan1)
	testassert.NotEq(t, otherBatch, batch1)

	requests := 0
	spy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		http.Error(w, "unexpected request", http.StatusInternalServerError)
	}))
	defer spy.Close()

	cfgPath := filepath.Join(t.TempDir(), "config.json")
	setupLang(t, cfgPath)
	var cfg map[string]any
	testassert.NoErr(t, json.Unmarshal([]byte(testkit.ReadFile(t, cfgPath)), &cfg))
	cfg["server"] = map[string]string{"url": spy.URL}
	cfg["project"] = map[string]string{"name": "spy"}
	testassert.NoErr(t, os.WriteFile(cfgPath, testkit.MarshalJSON(t, cfg), 0o600))

	validSHA := strings.Repeat("a", 40)
	for _, tc := range []struct {
		name string
		args []string
	}{
		{"missing reason", []string{"skip", "/abs/repo", "20261218-demo-task"}},
		{"empty reason", []string{"skip", "/abs/repo", "20261218-demo-task", "--reason", ""}},
		{"blank reason", []string{"skip", "/abs/repo", "20261218-demo-task", "--reason", "   "}},
		{"duplicate reason", []string{"skip", "/abs/repo", "20261218-demo-task", "--reason", "a", "--reason", "b"}},
		{"short base", []string{"skip", "/abs/repo", "20261218-demo-task", "--reason", "docs", "--base", "abc123"}},
		{"uppercase base", []string{"skip", "/abs/repo", "20261218-demo-task", "--reason", "docs", "--base", strings.Repeat("A", 40)}},
		{"non-hex base", []string{"skip", "/abs/repo", "20261218-demo-task", "--reason", "docs", "--base", strings.Repeat("g", 40)}},
		{"empty base", []string{"skip", "/abs/repo", "20261218-demo-task", "--reason", "docs", "--base="}},
		{"duplicate base", []string{"skip", "/abs/repo", "20261218-demo-task", "--reason", "docs", "--base", validSHA, "--base", validSHA}},
		{"invalid requirement-decision", []string{"skip", "/abs/repo", "20261218-demo-task", "--reason", "docs", "--requirement-decision", "bad"}},
		{"unknown requirement-decision role", []string{"skip", "/abs/repo", "20261218-demo-task", "--reason", "docs", "--requirement-decision", "QA=d1"}},
		{"duplicate requirement-decision", []string{"skip", "/abs/repo", "20261218-demo-task", "--reason", "docs", "--requirement-decision", "PMQA=d1", "--requirement-decision", "PMQA=d2"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, _, stderr := runReviewCmd(append([]string{"--json"}, tc.args...)...)
			testassert.Eq(t, code, 2, "stderr=%s", stderr)
			var errObj struct {
				Error command.Notice `json:"error"`
			}
			testassert.NoErr(t, json.Unmarshal([]byte(stderr), &errObj))
			testassert.Eq(t, errObj.Error.Code, command.CodeUsage)
		})
	}
	testassert.Eq(t, requests, 0, "usage errors must not send HTTP requests")
}

func (e *compositeReviewEnv) publishBaseline(taskID, commit string, cred remote.Credential) {
	e.t.Helper()
	_, err := e.session.PublishBaseline(e.t.Context(), e.repo, taskID, commit, cred)
	testassert.NoErr(e.t, err)
}

func (e *compositeReviewEnv) lastPlanRequest() board.ReviewPlan {
	e.t.Helper()
	e.mu.Lock()
	defer e.mu.Unlock()
	for i := len(e.writes) - 1; i >= 0; i-- {
		if strings.HasSuffix(e.writes[i].path, "/reviews/plan") {
			var plan board.ReviewPlan
			testassert.NoErr(e.t, json.Unmarshal(e.writes[i].body, &plan))
			return plan
		}
	}
	e.t.Fatal("no /reviews/plan write recorded")
	return board.ReviewPlan{}
}

func assertSkipClosed(t *testing.T, env *compositeReviewEnv, cwd, taskID, reason, wantOwner, wantLang, wantBase, wantTarget string, stdout string) skipResult {
	t.Helper()
	var res skipResult
	testassert.NoErr(t, json.Unmarshal([]byte(stdout), &res))
	wantPlanID, wantBatchID := skipPlanIDs(taskID)
	testassert.Eq(t, res.PlanID, wantPlanID)
	testassert.Eq(t, res.BatchID, wantBatchID)
	testassert.Eq(t, res.Closure.PlanID, wantPlanID)
	testassert.Eq(t, res.Closure.BatchID, wantBatchID)
	testassert.Eq(t, res.Closure.TargetCommit, wantTarget)
	testassert.Eq(t, res.Closure.Request.Author, wantOwner)
	testassert.Eq(t, len(res.Closure.Request.Roles), 0)

	sentPlan := env.lastPlanRequest()
	testassert.Eq(t, sentPlan.CWD, canonicalEvidenceCWD(cwd))
	testassert.Eq(t, sentPlan.Schema, 1)
	testassert.True(t, sentPlan.Sealed, "sent plan must be sealed")

	var storedPlan board.ReviewPlan
	testassert.NoErr(t, readRemoteResource(t.Context(), env.session, "plans", wantPlanID, &storedPlan))
	testassert.Eq(t, storedPlan.Schema, 1)
	testassert.True(t, storedPlan.Sealed, "plan must be sealed")
	testassert.Eq(t, storedPlan.Author, wantOwner)
	testassert.Eq(t, storedPlan.Basis, "no review role applies: "+reason)
	testassert.Eq(t, storedPlan.ReportLanguage, wantLang)
	testassert.Eq(t, len(storedPlan.TaskIDs), 1)
	testassert.Eq(t, storedPlan.TaskIDs[0], taskID)
	testassert.Eq(t, len(storedPlan.Batches), 1)
	batch := storedPlan.Batches[0]
	testassert.Eq(t, batch.BatchID, wantBatchID)
	testassert.Eq(t, len(batch.TaskIDs), 1)
	testassert.Eq(t, batch.TaskIDs[0], taskID)
	testassert.Eq(t, batch.Base, wantBase)
	testassert.Eq(t, batch.TargetCommit, wantTarget)
	testassert.Eq(t, batch.Requirements["PMQA"], "N/A: "+reason)
	testassert.Eq(t, batch.Requirements["Security"], "N/A: "+reason)

	rawProg, err := env.session.Project.ReviewProgress(t.Context(), taskID)
	testassert.NoErr(t, err)
	var prog board.ReviewProgress
	testassert.NoErr(t, json.Unmarshal(rawProg, &prog))
	testassert.Eq(t, prog.Status, "closed")
	return res
}

func TestReviewSkipBaseTargetCasesAndDirtyRejections(t *testing.T) {
	t.Run("case a: origin bound with baseline, equal --base, and dirty rejection", func(t *testing.T) {
		env := newCompositeReviewEnv(t, "skip-case-a", true, false)
		task, cred := env.createWorkingCard("case-a", "zh-CN", "", "codex", true)
		env.publishBaseline(task.TaskID, env.base, cred)

		writeRepoFile(t, env.repo, "dirty.txt", []byte("untracked\n"))
		env.resetWrites()
		code, _, stderr := runReviewCmd("--json", "skip", env.repo, task.TaskID, "--reason", "docs only")
		testassert.NotEq(t, code, 0)
		testassert.Contains(t, stderr, "uncommitted or untracked")
		testassert.Eq(t, len(env.nonProjectWrites()), 0)
		testassert.NoErr(t, os.Remove(filepath.Join(env.repo, "dirty.txt")))

		code, stdout, stderr := runReviewCmd("--json", "skip", env.repo, task.TaskID, "--reason", "docs only")
		testassert.Eq(t, code, 0, "stderr=%s", stderr)
		first := assertSkipClosed(t, env, env.repo, task.TaskID, "docs only", "codex", "zh-CN", env.base, env.c2, stdout)

		code, stdout2, stderr2 := runReviewCmd("--json", "skip", env.repo, task.TaskID, "--reason", "docs only", "--base", env.base)
		testassert.Eq(t, code, 0, "equal --base stderr=%s", stderr2)
		second := assertSkipClosed(t, env, env.repo, task.TaskID, "docs only", "codex", "zh-CN", env.base, env.c2, stdout2)
		testassert.Eq(t, second.Closure.ClosedAt, first.Closure.ClosedAt)
	})

	t.Run("case b: local bound with baseline and dirty rejection", func(t *testing.T) {
		env := newCompositeReviewEnv(t, "skip-case-b", false, true)
		testassert.True(t, api.IsLocalRemote(env.session.Info.Remote), "expected local binding, got %q", env.session.Info.Remote)
		task, cred := env.createWorkingCard("case-b", "en", "", "agy-1", true)
		env.publishBaseline(task.TaskID, env.base, cred)

		writeRepoFile(t, env.repo, "dirty.txt", []byte("dirty\n"))
		env.resetWrites()
		code, _, stderr := runReviewCmd("--json", "skip", env.repo, task.TaskID, "--reason", "markdown only")
		testassert.NotEq(t, code, 0)
		testassert.Contains(t, stderr, "uncommitted or untracked")
		testassert.Eq(t, len(env.nonProjectWrites()), 0)
		testassert.NoErr(t, os.Remove(filepath.Join(env.repo, "dirty.txt")))

		code, stdout, stderr := runReviewCmd("--json", "skip", env.repo, task.TaskID, "--reason", "markdown only")
		testassert.Eq(t, code, 0, "stderr=%s", stderr)
		assertSkipClosed(t, env, env.repo, task.TaskID, "markdown only", "agy-1", "en", env.base, env.c2, stdout)
	})

	t.Run("case c: bound repo with HEAD equal to baseline yields N/A", func(t *testing.T) {
		env := newCompositeReviewEnv(t, "skip-case-c", true, false)
		task, cred := env.createWorkingCard("case-c", "en", "", "codex", true)
		env.publishBaseline(task.TaskID, env.c2, cred)

		code, stdout, stderr := runReviewCmd("--json", "skip", env.repo, task.TaskID, "--reason", "research only")
		testassert.Eq(t, code, 0, "stderr=%s", stderr)
		res := assertSkipClosed(t, env, env.repo, task.TaskID, "research only", "codex", "en", "N/A", "N/A", stdout)
		testassert.NotEq(t, res.Closure.Git.NotApplicable, "")
	})

	t.Run("case d: non-Git CWD yields N/A", func(t *testing.T) {
		env := newCompositeReviewEnv(t, "skip-case-d", false, false)
		nonGitDir := t.TempDir()
		t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(nonGitDir))
		task, _ := env.createWorkingCard("case-d", "en", "", "codex", true)

		code, stdout, stderr := runReviewCmd("--json", "skip", nonGitDir, task.TaskID, "--reason", "non-git workflow")
		testassert.Eq(t, code, 0, "stderr=%s", stderr)
		res := assertSkipClosed(t, env, nonGitDir, task.TaskID, "non-git workflow", "codex", "en", "N/A", "N/A", stdout)
		testassert.NotEq(t, res.Closure.Git.NotApplicable, "")
	})

	t.Run("case e: bound repo claimed with --owner (no baseline) uses --base and rejects dirty worktree", func(t *testing.T) {
		env := newCompositeReviewEnv(t, "skip-case-e", true, false)
		task, _ := env.createWorkingCard("case-e", "en", "", "codex", true)

		writeRepoFile(t, env.repo, "dirty.txt", []byte("dirty\n"))
		env.resetWrites()
		code, _, stderr := runReviewCmd("--json", "skip", env.repo, task.TaskID, "--reason", "docs only", "--base", env.base)
		testassert.NotEq(t, code, 0)
		testassert.Contains(t, stderr, "uncommitted or untracked")
		testassert.Eq(t, len(env.nonProjectWrites()), 0)
		testassert.NoErr(t, os.Remove(filepath.Join(env.repo, "dirty.txt")))

		code, stdout, stderr := runReviewCmd("--json", "skip", env.repo, task.TaskID, "--reason", "docs only", "--base", env.base)
		testassert.Eq(t, code, 0, "stderr=%s", stderr)
		assertSkipClosed(t, env, env.repo, task.TaskID, "docs only", "codex", "en", env.base, env.c2, stdout)
	})

	t.Run("case f: unregistered repo project with delivery uses --base and rejects dirty worktree", func(t *testing.T) {
		env := newCompositeReviewEnv(t, "skip-case-f", false, false)
		testassert.Eq(t, env.session.Info.Remote, "")
		task, _ := env.createWorkingCard("case-f", "en", "", "codex", true)

		writeRepoFile(t, env.repo, "dirty.txt", []byte("dirty\n"))
		env.resetWrites()
		code, _, stderr := runReviewCmd("--json", "skip", env.repo, task.TaskID, "--reason", "docs only", "--base", env.base)
		testassert.NotEq(t, code, 0)
		testassert.Contains(t, stderr, "uncommitted or untracked")
		testassert.Eq(t, len(env.nonProjectWrites()), 0)
		testassert.NoErr(t, os.Remove(filepath.Join(env.repo, "dirty.txt")))

		code, stdout, stderr := runReviewCmd("--json", "skip", env.repo, task.TaskID, "--reason", "docs only", "--base", env.base)
		testassert.Eq(t, code, 0, "stderr=%s", stderr)
		assertSkipClosed(t, env, env.repo, task.TaskID, "docs only", "codex", "en", env.base, env.c2, stdout)
	})

	t.Run("case g: unregistered repo project with --base equal to HEAD creates same-SHA no-delivery plan", func(t *testing.T) {
		env := newCompositeReviewEnv(t, "skip-case-g", false, false)
		testassert.Eq(t, env.session.Info.Remote, "")
		task, _ := env.createWorkingCard("case-g", "en", "", "codex", true)
		writeRepoFile(t, env.repo, "dirty.txt", []byte("dirty allowed for no-delivery\n"))

		code, stdout, stderr := runReviewCmd("--json", "skip", env.repo, task.TaskID, "--reason", "research only", "--base", env.c2)
		testassert.Eq(t, code, 0, "stderr=%s", stderr)
		res := assertSkipClosed(t, env, env.repo, task.TaskID, "research only", "codex", "en", env.c2, env.c2, stdout)
		testassert.True(t, res.Closure.Git.NoDelivery, "expected no_delivery git evidence")
		testassert.Eq(t, res.Closure.Git.ObservedHead, env.c2)
	})
}

func TestReviewSkipRefusalsWithoutWrites(t *testing.T) {
	t.Run("task group card refused", func(t *testing.T) {
		env := newCompositeReviewEnv(t, "skip-refuse-group", true, false)
		task, cred := env.createWorkingCard("grp-member", "en", "20261218-demo-group", "codex", true)
		env.publishBaseline(task.TaskID, env.base, cred)

		env.resetWrites()
		code, _, stderr := runReviewCmd("--json", "skip", env.repo, task.TaskID, "--reason", "docs only")
		testassert.NotEq(t, code, 0)
		testassert.Contains(t, stderr, "snippets/review-not-applicable.md")
		testassert.Contains(t, stderr, "orchestrator")
		testassert.Eq(t, len(env.nonProjectWrites()), 0)
	})

	t.Run("card not in working refused", func(t *testing.T) {
		env := newCompositeReviewEnv(t, "skip-refuse-state", false, false)
		task, err := env.session.Project.NewTask(t.Context(), "", api.NewTask{Type: "chore", Slug: "todo-card", Title: "Todo card", Language: "en"})
		testassert.NoErr(t, err)

		env.resetWrites()
		code, _, stderr := runReviewCmd("--json", "skip", env.repo, task.TaskID, "--reason", "docs only", "--base", env.base)
		testassert.NotEq(t, code, 0)
		testassert.Contains(t, stderr, "working")
		testassert.Eq(t, len(env.nonProjectWrites()), 0)
	})

	t.Run("card with existing different plan refused", func(t *testing.T) {
		env := newCompositeReviewEnv(t, "skip-refuse-plan", true, false)
		task, cred := env.createWorkingCard("has-plan", "en", "", "codex", true)
		env.publishBaseline(task.TaskID, env.base, cred)
		env.createPlan(board.ReviewPlan{
			Schema: 1, Sealed: false, PlanID: "other-plan-1", Author: "codex", Basis: "existing", CWD: env.repo, ReportLanguage: "en",
			TaskIDs: []string{task.TaskID},
			Batches: []board.ReviewPlanBatch{{BatchID: "other-b1", TaskIDs: []string{task.TaskID}, Base: env.base, TargetCommit: env.c2, Requirements: map[string]string{"PMQA": "required", "Security": "N/A: repo"}}},
		})

		env.resetWrites()
		code, _, stderr := runReviewCmd("--json", "skip", env.repo, task.TaskID, "--reason", "docs only")
		testassert.NotEq(t, code, 0)
		testassert.Contains(t, stderr, "kander review progress")
		testassert.Eq(t, len(env.nonProjectWrites()), 0)
	})

	t.Run("card with same skip plan ID but different reason refused", func(t *testing.T) {
		env := newCompositeReviewEnv(t, "skip-refuse-same-id", true, false)
		task, cred := env.createWorkingCard("same-plan-id", "en", "", "codex", true)
		env.publishBaseline(task.TaskID, env.base, cred)
		code, _, stderr := runReviewCmd("--json", "skip", env.repo, task.TaskID, "--reason", "first reason")
		testassert.Eq(t, code, 0, "stderr=%s", stderr)

		env.resetWrites()
		code, _, stderr = runReviewCmd("--json", "skip", env.repo, task.TaskID, "--reason", "different reason")
		testassert.NotEq(t, code, 0)
		testassert.Contains(t, stderr, "kander review progress")
		testassert.Eq(t, len(env.nonProjectWrites()), 0)
	})

	t.Run("missing baseline without --base refused", func(t *testing.T) {
		env := newCompositeReviewEnv(t, "skip-refuse-nobase", true, false)
		task, _ := env.createWorkingCard("no-baseline", "en", "", "codex", true)

		env.resetWrites()
		code, _, stderr := runReviewCmd("--json", "skip", env.repo, task.TaskID, "--reason", "docs only")
		testassert.NotEq(t, code, 0)
		testassert.Contains(t, stderr, "--base")
		testassert.Contains(t, stderr, "Review Base")
		testassert.Eq(t, len(env.nonProjectWrites()), 0)
	})

	t.Run("--base differs from recorded baseline refused", func(t *testing.T) {
		env := newCompositeReviewEnv(t, "skip-refuse-mismatch", true, false)
		task, cred := env.createWorkingCard("base-mismatch", "en", "", "codex", true)
		env.publishBaseline(task.TaskID, env.base, cred)

		env.resetWrites()
		code, _, stderr := runReviewCmd("--json", "skip", env.repo, task.TaskID, "--reason", "docs only", "--base", env.c1)
		testassert.NotEq(t, code, 0)
		testassert.Contains(t, stderr, env.c1)
		testassert.Contains(t, stderr, env.base)
		testassert.Eq(t, len(env.nonProjectWrites()), 0)
	})

	t.Run("--base not ancestor of HEAD and --base in non-Git CWD refused", func(t *testing.T) {
		env := newCompositeReviewEnv(t, "skip-refuse-ancestry", false, false)
		task, _ := env.createWorkingCard("non-ancestor", "en", "", "codex", true)

		gitRepo(t, env.repo, "checkout", "-q", "-b", "side", env.base)
		writeRepoFile(t, env.repo, "side.txt", []byte("side branch\n"))
		sideCommit := commitAll(t, env.repo, "side")
		gitRepo(t, env.repo, "checkout", "-q", "-")

		env.resetWrites()
		code, _, stderr := runReviewCmd("--json", "skip", env.repo, task.TaskID, "--reason", "docs only", "--base", sideCommit)
		testassert.NotEq(t, code, 0)
		testassert.Contains(t, stderr, "ancestor")
		testassert.Eq(t, len(env.nonProjectWrites()), 0)

		nonGitDir := t.TempDir()
		t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(nonGitDir))
		env.resetWrites()
		code, _, stderr = runReviewCmd("--json", "skip", nonGitDir, task.TaskID, "--reason", "docs only", "--base", env.base)
		testassert.NotEq(t, code, 0)
		testassert.Contains(t, stderr, "not a Git worktree")
		testassert.Eq(t, len(env.nonProjectWrites()), 0)
	})
}

func TestReviewSkipRetryAfterInterruptedPlanAndPolicyEnforcement(t *testing.T) {
	t.Run("retry after plan written and close interrupted", func(t *testing.T) {
		env := newCompositeReviewEnv(t, "skip-retry", true, false)
		task, cred := env.createWorkingCard("retry-skip", "en", "", "codex", true)
		env.publishBaseline(task.TaskID, env.base, cred)

		failedOnce := false
		env.mu.Lock()
		env.beforeHandle = func(r *http.Request) bool {
			if !failedOnce && strings.HasSuffix(r.URL.Path, "/aggregate") {
				failedOnce = true
				return true
			}
			return false
		}
		env.mu.Unlock()

		code, _, _ := runReviewCmd("--json", "skip", env.repo, task.TaskID, "--reason", "docs only")
		testassert.NotEq(t, code, 0)

		wantPlanID, wantBatchID := skipPlanIDs(task.TaskID)
		var stored board.ReviewPlan
		testassert.NoErr(t, readRemoteResource(t.Context(), env.session, "plans", wantPlanID, &stored))
		_, docErr := env.session.Project.Document(t.Context(), task.TaskID, "reviews/batches/"+wantBatchID+"/closed.json")
		testassert.True(t, api.IsCode(docErr, api.CodeNotFound), "closure must not exist yet: %v", docErr)

		code, stdout, stderr := runReviewCmd("--json", "skip", env.repo, task.TaskID, "--reason", "docs only")
		testassert.Eq(t, code, 0, "retry stderr=%s", stderr)
		assertSkipClosed(t, env, env.repo, task.TaskID, "docs only", "codex", "en", env.base, env.c2, stdout)
	})

	t.Run("policy required role refuses without decision and succeeds with --requirement-decision", func(t *testing.T) {
		env := newCompositeReviewEnv(t, "skip-policy", true, false)
		current, err := env.session.Project.Policy(t.Context())
		testassert.NoErr(t, err)
		values := json.RawMessage(`{"git":{"branch_mode":"main-only"},"review_stages":{"large":{"PMQA":"required","Security":"auto"},"small":{"PMQA":"required","Security":"auto"}},"agent_language":"en","issue":{"result_on_done":"auto"}}`)
		_, err = env.session.Project.PutPolicy(t.Context(), client.NewKey(), api.PolicyWrite{
			ExpectedRevision: current.Revision,
			Values:           values,
			Submitter:        "Dev",
		})
		testassert.NoErr(t, err)
		testassert.NoErr(t, env.session.RefreshPolicy(t.Context()))

		task, cred := env.createWorkingCard("policy-skip", "en", "", "codex", true)
		env.publishBaseline(task.TaskID, env.base, cred)

		code, _, stderr := runReviewCmd("--json", "skip", env.repo, task.TaskID, "--reason", "docs only")
		testassert.NotEq(t, code, 0)
		var errObj struct {
			Error command.Notice `json:"error"`
		}
		testassert.NoErr(t, json.Unmarshal([]byte(stderr), &errObj))
		testassert.Eq(t, errObj.Error.Code, api.CodePolicyRequirementUnmet)

		rawProg, err := env.session.Project.ReviewProgress(t.Context(), task.TaskID)
		testassert.NoErr(t, err)
		var prog board.ReviewProgress
		testassert.NoErr(t, json.Unmarshal(rawProg, &prog))
		testassert.Eq(t, prog.PlanID, "", "failed policy check must leave no plan")

		rec, err := env.session.Project.RecordDecision(t.Context(), client.NewKey(), task.TaskID, api.DecisionHuman, api.DecisionInput{
			Question:   "Skip PMQA for docs-only task?",
			Options:    []api.DecisionOption{},
			Answer:     "Yes, docs only per AGENTS.md",
			RecordedBy: "dualface",
			Channel:    "cli",
		})
		testassert.NoErr(t, err)

		code, stdout, stderr := runReviewCmd("--json", "skip", env.repo, task.TaskID, "--reason", "docs only", "--requirement-decision", "PMQA="+rec.ID)
		testassert.Eq(t, code, 0, "stderr=%s", stderr)
		assertSkipClosed(t, env, env.repo, task.TaskID, "docs only", "codex", "en", env.base, env.c2, stdout)
	})

	t.Run("git probe failure with recorded baseline refuses before writing", func(t *testing.T) {
		env := newCompositeReviewEnv(t, "skip-git-probe-fail", true, false)
		task, cred := env.createWorkingCard("probe-fail", "en", "", "codex", true)
		env.publishBaseline(task.TaskID, env.base, cred)

		gitConfig := filepath.Join(env.repo, ".git", "config")
		origConfig, err := os.ReadFile(gitConfig)
		testassert.NoErr(t, err)
		t.Cleanup(func() { _ = os.WriteFile(gitConfig, origConfig, 0o600) })
		testassert.NoErr(t, os.WriteFile(gitConfig, []byte("[core\n"), 0o600))

		env.resetWrites()
		code, _, stderr := runReviewCmd("--json", "skip", env.repo, task.TaskID, "--reason", "docs only")
		testassert.Eq(t, code, 2)
		testassert.Contains(t, stderr, "bad config line")
		testassert.Eq(t, len(env.nonProjectWrites()), 0, "writes=%v", env.nonProjectWrites())

		rawProg, err := env.session.Project.ReviewProgress(t.Context(), task.TaskID)
		testassert.NoErr(t, err)
		var prog board.ReviewProgress
		testassert.NoErr(t, json.Unmarshal(rawProg, &prog))
		testassert.Eq(t, prog.PlanID, "", "git probe failure must leave no plan")
	})
}
