package launch

import (
	"encoding/json"
	"os/exec"
	"runtime"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/testassert"
)

func useDeliverTestEnglish(t *testing.T) {
	t.Helper()
	t.Setenv(config.EnvLang, "en")
	config.ApplyLanguageArgument([]string{"--lang", "en"})
	t.Cleanup(func() { config.ApplyLanguageArgument(nil) })
}

func TestDeliverCommandDefinitionAndDecisionValidation(t *testing.T) {
	useDeliverTestEnglish(t)
	cmd := NewDeliverCommand()
	testassert.Eq(t, cmd.Annotations[command.NeedsProject], "true", "deliver must require project binding")
	testassert.True(t, cmd.Flags().Lookup("json") == nil, "deliver must not declare local --json")
	testassert.True(t, cmd.Flags().Lookup("decision") != nil, "deliver must declare --decision")
	testassert.True(t, cmd.Flags().Lookup("via-commit") != nil, "deliver must declare --via-commit")

	for _, tc := range []struct {
		name string
		args []string
	}{
		{"missing decision", []string{"20261218-sample-task"}},
		{"empty decision", []string{"20261218-sample-task", "--decision", ""}},
		{"whitespace decision", []string{"20261218-sample-task", "--decision", "   \t "}},
		{"empty via-commit", []string{"20261218-sample-task", "--decision", "ref-1", "--via-commit", ""}},
		{"whitespace via-commit", []string{"20261218-sample-task", "--decision", "ref-1", "--via-commit", "  \t "}},
		{"duplicate via-commit", []string{"20261218-sample-task", "--decision", "ref-1", "--via-commit", "abc", "--via-commit", "def"}},
		{"missing task", []string{"--decision", "ref-1"}},
		{"extra positional", []string{"20261218-sample-task", "extra", "--decision", "ref-1"}},
		{"duplicate decision", []string{"20261218-sample-task", "--decision", "ref-1", "--decision", "ref-2"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			code, stdout, stderr := commandtest.Capture(func() int {
				return commandtest.Run(NewDeliverCommand(), tc.args...)
			})
			testassert.Eq(t, code, 2, "expected usage exit 2; stdout=%q stderr=%q", stdout, stderr)
		})
	}
}

func TestResolveDeliverTargetPrecedence(t *testing.T) {
	cfgMainOnly := config.DefaultConfig()
	cfgMainOnly.Git.BranchMode = config.GitBranchModeMainOnly
	cfgMainDevelop := config.DefaultConfig()
	cfgMainDevelop.Git.BranchMode = config.GitBranchModeMainDevelop

	cardWithTarget := "# Sample\n\n- TYPE: Feature\n- TASK_BRANCH: b\n- INTEGRATION_TARGET: v2\n\n## GOAL\n\nx\n"
	cardWithoutTarget := "# Sample\n\n- TYPE: Feature\n- TASK_BRANCH: b\n\n## GOAL\n\nx\n"

	got, err := resolveDeliverTarget(cardWithTarget, &api.ClaimView{
		BranchSnapshot: &api.BranchSnapshot{BranchMode: config.GitBranchModeMainOnly},
	}, cfgMainDevelop)
	testassert.NoErr(t, err)
	testassert.Eq(t, got, "v2", "explicit INTEGRATION_TARGET must take precedence")

	got, err = resolveDeliverTarget(cardWithoutTarget, &api.ClaimView{
		BranchSnapshot: &api.BranchSnapshot{BranchMode: config.GitBranchModeMainOnly},
	}, cfgMainDevelop)
	testassert.NoErr(t, err)
	testassert.Eq(t, got, "main", "claim.branch_snapshot main-only must yield main")

	got, err = resolveDeliverTarget(cardWithoutTarget, &api.ClaimView{
		BranchSnapshot: &api.BranchSnapshot{BranchMode: config.GitBranchModeMainDevelop},
	}, cfgMainOnly)
	testassert.NoErr(t, err)
	testassert.Eq(t, got, "develop", "claim.branch_snapshot main-develop must yield develop")

	got, err = resolveDeliverTarget(cardWithoutTarget, &api.ClaimView{}, cfgMainOnly)
	testassert.NoErr(t, err)
	testassert.Eq(t, got, "main", "config git.branch_mode main-only fallback")

	got, err = resolveDeliverTarget(cardWithoutTarget, nil, cfgMainDevelop)
	testassert.NoErr(t, err)
	testassert.Eq(t, got, "develop", "config git.branch_mode main-develop fallback")
}

func TestDeliverOperationIDDerivation(t *testing.T) {
	shaA := strings.Repeat("a", 40)
	shaB := strings.Repeat("b", 40)
	op1 := deliverOperationID("20261218-sample-task", 1, shaA)
	op2 := deliverOperationID("20261218-sample-task", 1, shaA)
	testassert.Eq(t, op1, op2, "operation_id must be deterministic")
	testassert.True(t, api.ValidIdentity(op1), "operation_id must satisfy api.ValidIdentity: %q", op1)
	testassert.True(t, strings.HasPrefix(op1, "deliver-"), "operation_id prefix: %q", op1)

	testassert.NotEq(t, op1, deliverOperationID("20261218-other-task", 1, shaA), "task change must change operation_id")
	testassert.NotEq(t, op1, deliverOperationID("20261218-sample-task", 2, shaA), "generation change must change operation_id")
	testassert.NotEq(t, op1, deliverOperationID("20261218-sample-task", 1, shaB), "commit change must change operation_id")
}

func TestResolveDeliverGitDir(t *testing.T) {
	testassert.Eq(t, resolveDeliverGitDir("/tmp/recorded-worktree", "/tmp/cwd"), "/tmp/recorded-worktree", "recorded worktree wins")
	testassert.Eq(t, resolveDeliverGitDir("   ", "/tmp/cwd"), "/tmp/cwd", "blank worktree falls back to cwd")
	testassert.Eq(t, resolveDeliverGitDir("", "/tmp/cwd"), "/tmp/cwd", "empty worktree falls back to cwd")
}

func TestCheckDeliverPlanReady(t *testing.T) {
	useDeliverTestEnglish(t)
	baseSHA := strings.Repeat("1", 40)
	headSHA := strings.Repeat("2", 40)
	taskID := "20261218-sample-task"

	t.Run("unclosed batch points to review finish", func(t *testing.T) {
		plan := board.ReviewPlan{
			PlanID: "plan-1",
			Sealed: false,
			Batches: []board.ReviewPlanBatch{{
				BatchID:      "batch-1",
				Base:         baseSHA,
				TargetCommit: headSHA,
				Requirements: map[string]string{"PMQA": "required", "Security": "N/A: not applicable"},
			}},
		}
		progress := board.ReviewProgress{
			PlanID:  "plan-1",
			Status:  "pending",
			Pending: []string{"unsealed-plan", "batch-1"},
		}
		_, err := checkDeliverPlanReady(taskID, progress, plan)
		testassert.Err(t, err)
		testassert.Contains(t, err.Error(), "kander review finish")
		testassert.Contains(t, err.Error(), "batch-1")
	})

	t.Run("all batches closed but unsealed points to extend-plan seal", func(t *testing.T) {
		plan := board.ReviewPlan{
			PlanID: "plan-1",
			Sealed: false,
			Batches: []board.ReviewPlanBatch{{
				BatchID:      "batch-1",
				Base:         baseSHA,
				TargetCommit: headSHA,
				Requirements: map[string]string{"PMQA": "required", "Security": "N/A: not applicable"},
			}},
		}
		progress := board.ReviewProgress{
			PlanID:  "plan-1",
			Status:  "pending",
			Pending: []string{"unsealed-plan"},
		}
		_, err := checkDeliverPlanReady(taskID, progress, plan)
		testassert.Err(t, err)
		testassert.Contains(t, err.Error(), "kander review extend-plan")
		testassert.Contains(t, err.Error(), "seal")
		testassert.Contains(t, err.Error(), "rules/snippets/review-batches.md")
	})

	t.Run("no-delivery plan NA target", func(t *testing.T) {
		plan := board.ReviewPlan{
			PlanID: "plan-na",
			Sealed: true,
			Batches: []board.ReviewPlanBatch{{
				BatchID:      "batch-na",
				Base:         "N/A",
				TargetCommit: "N/A",
				Requirements: map[string]string{"PMQA": "N/A: docs", "Security": "N/A: docs"},
			}},
		}
		progress := board.ReviewProgress{PlanID: "plan-na", Status: "closed"}
		_, err := checkDeliverPlanReady(taskID, progress, plan)
		testassert.Err(t, err)
		testassert.Contains(t, err.Error(), "working")
		testassert.Contains(t, err.Error(), "kander residual record "+taskID)
		testassert.Contains(t, err.Error(), "kander move "+taskID+" done --result completed")
	})

	t.Run("no-delivery plan same SHA without required role", func(t *testing.T) {
		plan := board.ReviewPlan{
			PlanID: "plan-same",
			Sealed: true,
			Batches: []board.ReviewPlanBatch{{
				BatchID:      "batch-same",
				Base:         baseSHA,
				TargetCommit: baseSHA,
				Requirements: map[string]string{"PMQA": "N/A: no diff", "Security": "N/A: no diff"},
			}},
		}
		progress := board.ReviewProgress{PlanID: "plan-same", Status: "closed"}
		_, err := checkDeliverPlanReady(taskID, progress, plan)
		testassert.Err(t, err)
		testassert.Contains(t, err.Error(), "kander residual record "+taskID)
		testassert.Contains(t, err.Error(), "kander move "+taskID+" done --result completed")
	})

	t.Run("closed and sealed delivery plan returns last batch target", func(t *testing.T) {
		head2 := strings.Repeat("3", 40)
		plan := board.ReviewPlan{
			PlanID: "plan-ok",
			Sealed: true,
			Batches: []board.ReviewPlanBatch{
				{
					BatchID:      "batch-1",
					Base:         baseSHA,
					TargetCommit: headSHA,
					Requirements: map[string]string{"PMQA": "required", "Security": "N/A: not applicable"},
				},
				{
					BatchID:      "batch-2",
					Base:         headSHA,
					TargetCommit: head2,
					Requirements: map[string]string{"PMQA": "required", "Security": "N/A: not applicable"},
				},
			},
		}
		progress := board.ReviewProgress{PlanID: "plan-ok", Status: "closed"}
		commit, err := checkDeliverPlanReady(taskID, progress, plan)
		testassert.NoErr(t, err)
		testassert.Eq(t, commit, head2)
	})
}

func TestDeliverStepCompletionPredicates(t *testing.T) {
	sha := strings.Repeat("a", 40)
	claim := &api.ClaimView{ExecutionID: "x-1", Generation: 2, Status: api.ClaimActive}

	taskReviewDelivered := api.Task{
		TaskID: "20261218-sample-task",
		State:  "review",
		Claim:  claim,
		Delivery: &api.DeliveryEvidence{
			Purpose:     "delivery",
			ExecutionID: "x-1",
			Generation:  2,
			Commit:      sha,
		},
	}
	testassert.True(t, step3AlreadyDone(taskReviewDelivered, sha), "matching delivery in review is already done")

	baseline := taskReviewDelivered
	baseline.Delivery = &api.DeliveryEvidence{Purpose: "baseline", ExecutionID: "x-1", Generation: 2, Commit: sha}
	testassert.False(t, step3AlreadyDone(baseline, sha), "baseline delivery must not satisfy step 3")

	wrongGen := taskReviewDelivered
	wrongGen.Delivery = &api.DeliveryEvidence{Purpose: "delivery", ExecutionID: "x-1", Generation: 1, Commit: sha}
	testassert.False(t, step3AlreadyDone(wrongGen, sha), "old generation must not satisfy step 3")

	working := taskReviewDelivered
	working.State = "working"
	testassert.False(t, step3AlreadyDone(working, sha), "working state must not satisfy step 3")

	integ := api.Integration{
		ID:     api.IntegrationID("refs/heads/v2"),
		Phase:  "integrated",
		Status: api.ClaimReleased,
		Request: api.IntegrationRequest{
			Purpose:   "deliver",
			TargetRef: "refs/heads/v2",
			Commit:    sha,
			Members: []api.IntegrationMember{{
				TaskID:         "20261218-sample-task",
				Generation:     2,
				DeliveryCommit: sha,
			}},
		},
	}
	testassert.True(t, integrationCompletedFor(integ, "20261218-sample-task", 2, "refs/heads/v2", sha))
	testassert.False(t, integrationCompletedFor(integ, "20261218-sample-task", 3, "refs/heads/v2", sha))
	testassert.False(t, integrationCompletedFor(integ, "20261218-sample-task", 2, "refs/heads/main", sha))
	testassert.False(t, integrationCompletedFor(integ, "20261218-sample-task", 2, "refs/heads/v2", strings.Repeat("b", 40)))
}

func TestDeliverResultJSONEncoding(t *testing.T) {
	res := deliverResult{
		TaskID:                "20261218-sample-task",
		AlreadyDone:           true,
		DeletedRemoteBranches: []string{},
		KeptRemoteBranches:    []deliverKeptBranch{},
		Remaining:             []string{},
		Steps: deliverSteps{
			ResolveTarget:   deliverStepAlreadyDone,
			CheckDelivery:   deliverStepAlreadyDone,
			PublishDelivery: deliverStepAlreadyDone,
			Integrate:       deliverStepAlreadyDone,
			VerifyAndSync:   deliverStepAlreadyDone,
			CleanupRemote:   deliverStepAlreadyDone,
		},
	}
	raw, err := json.Marshal(res)
	testassert.NoErr(t, err)
	text := string(raw)
	testassert.Contains(t, text, `"already_done":true`)
	testassert.Contains(t, text, `"deleted_remote_branches":[]`)
	testassert.Contains(t, text, `"kept_remote_branches":[]`)
	testassert.Contains(t, text, `"remaining":[]`)
}

func TestWrapDeliverConflictErrorLocales(t *testing.T) {
	taskID := "20261222-sample-task"
	wantCmd := "kander deliver " + taskID + " --decision ref-1 --via-commit <merge-commit>"
	for _, lang := range []string{"en", "cn", "ja"} {
		t.Run(lang, func(t *testing.T) {
			t.Setenv(config.EnvLang, lang)
			config.ApplyLanguageArgument([]string{"--lang", lang})
			t.Cleanup(func() { config.ApplyLanguageArgument(nil) })

			originErr := wrapDeliverIntegrationError(
				deliverError("remote.integration_auto_merge_conflict", "1", "shared.txt"),
				taskID, "v2", "ref-1", "", "deliver-op", false,
			)
			testassert.Contains(t, originErr.Error(), wantCmd)
			testassert.Contains(t, originErr.Error(), "git fetch origin v2")
			testassert.Contains(t, originErr.Error(), "FETCH_HEAD")
			testassert.Contains(t, originErr.Error(), "rules/snippets/git-integrate.md")

			localErr := wrapDeliverIntegrationError(
				deliverError("remote.local_integration_auto_merge_conflict", "1", "shared.txt"),
				taskID, "v2", "ref-1", "", "deliver-op", true,
			)
			testassert.Contains(t, localErr.Error(), wantCmd)
			testassert.NotContains(t, localErr.Error(), "FETCH_HEAD")
			testassert.Contains(t, localErr.Error(), "rules/snippets/git-integrate.md")
		})
	}
}

func TestWrapDeliverConflictErrorPOSIXShellEscaping(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell escaping test")
	}
	taskID := "20261222-sample-task"
	decision := "release $HOME"
	sha := strings.Repeat("a", 40)
	for _, lang := range []string{"en", "cn", "ja"} {
		t.Run(lang, func(t *testing.T) {
			t.Setenv(config.EnvLang, lang)
			config.ApplyLanguageArgument([]string{"--lang", lang})
			t.Cleanup(func() { config.ApplyLanguageArgument(nil) })

			err := wrapDeliverIntegrationError(
				deliverError("remote.integration_auto_merge_conflict", "1", "shared.txt"),
				taskID, "v2", decision, "", "deliver-op", false,
			)
			msg := err.Error()
			prefix := "kander deliver " + taskID + " --decision "
			start := strings.Index(msg, prefix)
			testassert.True(t, start >= 0, "missing command prefix in %q", msg)
			suffix := " --via-commit <merge-commit>"
			end := strings.Index(msg[start:], suffix)
			testassert.True(t, end > 0, "missing command suffix in %q", msg)
			cmdStr := strings.Replace(msg[start:start+end+len(suffix)], "<merge-commit>", sha, 1)

			script := "kander() { for a in \"$@\"; do printf '%s\\n' \"$a\"; done; }; " + cmdStr
			out, runErr := exec.CommandContext(t.Context(), "sh", "-c", script).CombinedOutput()
			testassert.NoErr(t, runErr)
			args := strings.Split(strings.TrimSuffix(string(out), "\n"), "\n")
			testassert.Eq(t, len(args), 6, "args=%q", args)
			testassert.Eq(t, args[0], "deliver")
			testassert.Eq(t, args[1], taskID)
			testassert.Eq(t, args[2], "--decision")
			testassert.Eq(t, args[3], decision)
			testassert.Eq(t, args[4], "--via-commit")
			testassert.Eq(t, args[5], sha)
		})
	}
}

func TestFormatDeliverDecisionArgForWindowsPowerShell(t *testing.T) {
	testassert.Eq(t, formatDeliverDecisionArgForOS("ref-1", "windows"), "ref-1")
	testassert.Eq(t, formatDeliverDecisionArgForOS("release $env:USERNAME", "windows"), "'release $env:USERNAME'")
	testassert.Eq(t, formatDeliverDecisionArgForOS("it's $env:USERNAME", "windows"), "'it''s $env:USERNAME'")
}
