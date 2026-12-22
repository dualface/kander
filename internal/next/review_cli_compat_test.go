package next_test

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/next"
	"github.com/dualface/kander/v2/internal/review"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestEmittedReviewCommandsPassReviewCLIArgumentParsing(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	t.Setenv(config.EnvConfig, cfgPath)
	t.Setenv(config.EnvClientHome, filepath.Join(t.TempDir(), "client-home"))
	cfg := config.DefaultConfig()
	cfg.Server.URL = "http://127.0.0.1:1"
	cfg.Project.Name = "compat-demo"
	_, err := config.Save(cfg)
	testassert.NoErr(t, err)

	const (
		taskID    = "20261218-demo-standalone-task"
		baseSHA   = "1111111111111111111111111111111111111111"
		commitSHA = "2222222222222222222222222222222222222222"
		fixSHA    = "3333333333333333333333333333333333333333"
		worktree  = "/tmp/worktree/demo"
	)
	claim := &api.ClaimView{ClientID: "c-test", ExecutionID: "x-test", Owner: "codex", Generation: 1, Status: api.ClaimActive}
	cardText := "# Demo\n\n- TYPE: Feature\n- SIZE: small\n- DIFFICULTY: standard\n- RISK: low\n- SCALE: S\n- TASK_GROUP:\n- LANGUAGE: en\n\n## GOAL\n\nDemo.\n\n## DISCUSSION\n\n- SELF_REVIEW: PASS\n"

	negCode, _, negStderr := commandtest.Capture(func() int {
		return commandtest.Run(review.NewCommand(), "--json", "--task", taskID, worktree, baseSHA, "HEAD", "PMQA", "/tmp/spec.md")
	})
	testassert.Eq(t, negCode, 2, "sanity check: task-bound review without --batch-id must fail usage")
	var negEnv struct {
		Error *command.Notice `json:"error"`
	}
	testassert.NoErr(t, json.Unmarshal([]byte(negStderr), &negEnv), "stderr=%q", negStderr)
	testassert.True(t, negEnv.Error != nil && negEnv.Error.Code == command.CodeUsage, "want usage error, got %+v", negEnv.Error)
	testassert.Contains(t, negEnv.Error.Message, "--batch-id", "want --batch-id error")

	replacer := strings.NewReplacer(
		"<absolute-plan.json>", "/tmp/plan.json",
		"<PMQA-requirement>", "required",
		"<Security-requirement>", "required",
		"<absolute-dispositions.json>", "/tmp/dispositions.json",
		"<absolute-requirements.json>", "/tmp/req.json",
		"<absolute-advance.json>", "/tmp/advance.json",
		"<task-goal|absolute-spec-path>", "/tmp/spec.md",
		"<frozen-task-context-path>", "/tmp/task-context.md",
		"[review-context]", "/tmp/review-context.md",
		"<reason>", "docs-only",
		"<full-base-SHA>", baseSHA,
		"<full-HEAD-SHA>", fixSHA,
	)

	snaps := []next.Snapshot{
		{
			Task:                api.Task{TaskID: taskID, State: "working", Revision: 6, Text: cardText, Claim: claim},
			CWD:                 worktree,
			TargetBranch:        "v2",
			IsGitWorktree:       true,
			HasRecordedBaseline: false,
			GitMergeBase:        baseSHA,
			Progress:            &board.ReviewProgress{TaskID: taskID, Status: "requirements-needed"},
		},
		{
			Task:     api.Task{TaskID: taskID, State: "working", Revision: 7, Text: cardText, Claim: claim},
			CWD:      worktree,
			Progress: &board.ReviewProgress{TaskID: taskID, PlanID: "plan-1", Status: "pending", Pending: []string{"batch-1"}},
			Plan: &board.ReviewPlan{
				PlanID: "plan-1", CWD: worktree, TaskIDs: []string{taskID},
				Batches: []board.ReviewPlanBatch{{BatchID: "batch-1", Base: baseSHA, TargetCommit: commitSHA, Requirements: map[string]string{"PMQA": "required"}}},
			},
			BatchView: &board.ReviewBatchView{
				Schema: 1,
				Batch:  board.ReviewBatch{BatchID: "batch-1", PlanID: "plan-1", TaskIDs: []string{taskID}, Base: baseSHA, TargetCommit: commitSHA, Revision: 1, Requirements: map[string]string{"PMQA": "required"}},
			},
		},
		{
			Task:     api.Task{TaskID: taskID, State: "working", Revision: 7, Text: cardText, Claim: claim},
			CWD:      worktree,
			GitHead:  fixSHA,
			Progress: &board.ReviewProgress{TaskID: taskID, PlanID: "plan-1", Status: "pending", Pending: []string{"batch-1"}},
			Plan: &board.ReviewPlan{
				PlanID: "plan-1", CWD: worktree, TaskIDs: []string{taskID},
				Batches: []board.ReviewPlanBatch{{BatchID: "batch-1", Base: baseSHA, TargetCommit: commitSHA, Requirements: map[string]string{"PMQA": "required"}}},
			},
			BatchView: &board.ReviewBatchView{
				Schema: 1,
				Batch:  board.ReviewBatch{BatchID: "batch-1", PlanID: "plan-1", TaskIDs: []string{taskID}, Base: baseSHA, TargetCommit: commitSHA, Revision: 1, Requirements: map[string]string{"PMQA": "required"}},
				Runs: []board.ReviewRunView{{
					Run:        board.ReviewRun{ReviewInput: board.ReviewInput{RunID: "run-1", BatchID: "batch-1", Role: "PMQA", Commit: commitSHA}, ExecutionStatus: "ok"},
					Findings:   &board.ReviewFindings{Findings: []board.ReviewFinding{{ID: "PM-01", Tier: "high", Text: "Bug"}}},
					Assignment: &board.ReviewAssignment{Items: map[string][]string{"PM-01": {taskID}}},
					Records:    []board.ReviewDisposition{{RecordID: "rec-1", RunID: "run-1", FindingID: "PM-01", TaskID: taskID, Status: "fixed", FixCommit: fixSHA}},
				}},
			},
		},
	}
	undisposed := snaps[len(snaps)-1]
	view := *undisposed.BatchView
	view.Runs = slices.Clone(view.Runs)
	view.Runs[0].Records = nil
	undisposed.BatchView = &view
	snaps = append(snaps, undisposed)

	checked := 0
	for _, snap := range snaps {
		res := next.Derive(snap)
		for _, cmd := range res.Commands {
			if !strings.HasPrefix(cmd, "kander review ") {
				continue
			}
			fields := append([]string{"--json"}, strings.Fields(replacer.Replace(cmd))[2:]...)
			code, _, stderr := commandtest.Capture(func() int {
				return commandtest.Run(review.NewCommand(), fields...)
			})
			if code != 0 {
				var env struct {
					Error *command.Notice `json:"error"`
				}
				testassert.NoErr(t, json.Unmarshal([]byte(stderr), &env), "cmd=%q stderr=%q", cmd, stderr)
				testassert.True(t, env.Error != nil, "expected error object for non-zero exit on %q", cmd)
				testassert.True(t, env.Error.Code != command.CodeUsage, "review CLI rejected syntax/usage for %q: code=%s msg=%s", cmd, env.Error.Code, env.Error.Message)
				testassert.NotContains(t, env.Error.Message, "--batch-id", "missing --batch-id error for %q: %s", cmd, env.Error.Message)
			}
			checked++
		}
	}
	testassert.True(t, checked >= 6, "expected at least 6 review commands checked, got %d", checked)
}
