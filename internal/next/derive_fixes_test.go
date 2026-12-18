package next

import (
	"strings"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestDerivePMQARegressions(t *testing.T) {
	sealedProg, sealedPlan := sealedDeliveryPlan()
	unclosedPlan := &board.ReviewPlan{
		PlanID:  "plan-1",
		CWD:     testCWD,
		TaskIDs: []string{testTaskID},
		Sealed:  false,
		Batches: []board.ReviewPlanBatch{{
			BatchID:      "batch-1",
			Base:         testBase,
			TargetCommit: testCommit,
			Requirements: map[string]string{"PMQA": "required", "Security": "required"},
		}},
	}
	unclosedProg := &board.ReviewProgress{
		TaskID:  testTaskID,
		PlanID:  "plan-1",
		Status:  "pending",
		Pending: []string{"unsealed-plan", "batch-1"},
	}
	batchTwoRoles := board.ReviewBatch{
		BatchID:      "batch-1",
		PlanID:       "plan-1",
		TaskIDs:      []string{testTaskID},
		Base:         testBase,
		TargetCommit: testCommit,
		Revision:     3,
		Requirements: map[string]string{"PMQA": "required", "Security": "required"},
	}
	advancedBatch := board.ReviewBatch{
		BatchID:      "batch-1",
		PlanID:       "plan-1",
		TaskIDs:      []string{testTaskID},
		Base:         testBase,
		TargetCommit: testFix,
		Revision:     4,
		Requirements: map[string]string{"PMQA": "required", "Security": "N/A: repo exception"},
	}

	cases := []deriveCase{
		{
			name: "4c_working_unrecorded_git_baseline_includes_measured_base",
			snap: Snapshot{
				Task:                api.Task{TaskID: testTaskID, State: "working", Revision: 6, Text: validBacklogCard(), Claim: standingClaim()},
				CWD:                 testCWD,
				TargetBranch:        "v2",
				IsGitWorktree:       true,
				HasRecordedBaseline: false,
				GitMergeBase:        testBase,
				Progress:            &board.ReviewProgress{TaskID: testTaskID, Status: "requirements-needed"},
			},
			wantPhase: "implement",
			wantRead:  &readReviewStages,
			wantCmdContains: []string{
				"kander review plan " + testCWD + " <absolute-plan.json>",
				"kander review skip " + testCWD + " " + testTaskID + " --reason <reason> --base " + testBase,
			},
			wantCmdExcludes: []string{"kander review --task"},
		},
		{
			name: "4d_working_unrecorded_git_unknown_base_prompts_merge_base",
			snap: Snapshot{
				Task:                api.Task{TaskID: testTaskID, State: "working", Revision: 6, Text: validBacklogCard(), Claim: standingClaim()},
				CWD:                 testCWD,
				TargetBranch:        "v2",
				IsGitWorktree:       true,
				HasRecordedBaseline: false,
				GitMergeBase:        "",
				Progress:            &board.ReviewProgress{TaskID: testTaskID, Status: "requirements-needed"},
			},
			wantPhase: "implement",
			wantRead:  &readReviewStages,
			wantCmdContains: []string{
				"kander review skip " + testCWD + " " + testTaskID + " --reason <reason> --base <full-base-SHA>",
			},
			wantStepSubstr: []string{"git merge-base v2 HEAD"},
		},
		{
			name: "4e_working_non_git_omits_base_on_skip",
			snap: Snapshot{
				Task:                api.Task{TaskID: testTaskID, State: "working", Revision: 6, Text: validBacklogCard(), Claim: standingClaim()},
				CWD:                 testCWD,
				TargetBranch:        "v2",
				IsGitWorktree:       false,
				HasRecordedBaseline: false,
				GitMergeBase:        "",
				Progress:            &board.ReviewProgress{TaskID: testTaskID, Status: "requirements-needed"},
			},
			wantPhase: "implement",
			wantRead:  &readReviewStages,
			wantCmdContains: []string{
				"kander review skip " + testCWD + " " + testTaskID + " --reason <reason>",
			},
			wantCmdExcludes: []string{"--base <full-base-SHA>", "review skip " + testCWD + " " + testTaskID + " --reason <reason> --base"},
		},
		{
			name: "5b_working_batch_second_role_uses_frozen_context_without_requirements_file",
			snap: Snapshot{
				Task:     api.Task{TaskID: testTaskID, State: "working", Revision: 7, Text: validBacklogCard(), Claim: standingClaim()},
				CWD:      testCWD,
				Progress: unclosedProg,
				Plan:     unclosedPlan,
				BatchView: &board.ReviewBatchView{
					Schema: 1,
					Batch:  batchTwoRoles,
					Runs:   []board.ReviewRunView{okCleanRunView("run-1", "PMQA", testCommit)},
				},
			},
			wantPhase: "review-run",
			wantRead:  &readReviewRun,
			wantCmdContains: []string{
				"kander review --task " + testTaskID + " --batch-id batch-1 " + testCWD + " " + testBase + " " + testCommit + " Security <frozen-task-context-path>",
			},
			wantCmdExcludes: []string{"--requirements-file", "kander review --schema"},
		},
		{
			name: "6e_working_fixed_batch_already_advanced_omits_advance_file",
			snap: Snapshot{
				Task:     api.Task{TaskID: testTaskID, State: "working", Revision: 7, Text: validBacklogCard(), Claim: standingClaim()},
				CWD:      testCWD,
				GitHead:  testFix,
				Progress: unclosedProg,
				Plan:     unclosedPlan,
				BatchView: &board.ReviewBatchView{
					Schema: 1,
					Batch:  advancedBatch,
					Runs: []board.ReviewRunView{{
						Run:        reviewRun("run-1", "batch-1", "PMQA", testCommit, "ok"),
						Findings:   &board.ReviewFindings{Findings: []board.ReviewFinding{{ID: "PM-01", Tier: "high", Text: "Bug"}}},
						Assignment: &board.ReviewAssignment{Items: map[string][]string{"PM-01": {testTaskID}}},
						Records:    []board.ReviewDisposition{{RecordID: "rec-1", RunID: "run-1", FindingID: "PM-01", TaskID: testTaskID, Status: "fixed", FixCommit: testFix}},
					}},
				},
			},
			wantPhase: "fix-round",
			wantRead:  &readFixRound,
			wantCmdContains: []string{
				"kander review --task " + testTaskID + " --batch-id batch-1 --previous-run-id run-1 " + testCWD + " " + testBase + " " + testFix + " PMQA <frozen-task-context-path> [review-context] " + testCommit,
			},
			wantCmdExcludes: []string{"--advance-file", " HEAD ", "kander review --schema"},
		},
		{
			name: "6f_working_fixed_unknown_head_prompts_rev_parse",
			snap: Snapshot{
				Task:     api.Task{TaskID: testTaskID, State: "working", Revision: 7, Text: validBacklogCard(), Claim: standingClaim()},
				CWD:      testCWD,
				GitHead:  "",
				Progress: unclosedProg,
				Plan:     unclosedPlan,
				BatchView: &board.ReviewBatchView{
					Schema: 1,
					Batch:  board.ReviewBatch{BatchID: "batch-1", PlanID: "plan-1", TaskIDs: []string{testTaskID}, Base: testBase, TargetCommit: testCommit, Revision: 3, Requirements: map[string]string{"PMQA": "required"}},
					Runs: []board.ReviewRunView{{
						Run:        reviewRun("run-1", "batch-1", "PMQA", testCommit, "ok"),
						Findings:   &board.ReviewFindings{Findings: []board.ReviewFinding{{ID: "PM-01", Tier: "high", Text: "Bug"}}},
						Assignment: &board.ReviewAssignment{Items: map[string][]string{"PM-01": {testTaskID}}},
						Records:    []board.ReviewDisposition{{RecordID: "rec-1", RunID: "run-1", FindingID: "PM-01", TaskID: testTaskID, Status: "fixed", FixCommit: testFix}},
					}},
				},
			},
			wantPhase: "fix-round",
			wantRead:  &readFixRound,
			wantCmdContains: []string{
				"kander review --task " + testTaskID + " --batch-id batch-1 --previous-run-id run-1 --advance-file <absolute-advance.json> " + testCWD + " " + testBase + " <full-HEAD-SHA> PMQA <frozen-task-context-path> [review-context] " + testCommit,
				"kander review --schema",
			},
			wantCmdExcludes: []string{" HEAD "},
			wantStepSubstr:  []string{"git rev-parse HEAD", "target: <full-HEAD-SHA>"},
		},
		{
			name: "12c_review_registered_repo_local_sync_incomplete_stays_deliver",
			snap: Snapshot{
				Task:                api.Task{TaskID: testTaskID, State: "review", Revision: 12, Text: baseCardText("", "- SELF_REVIEW: PASS\n", "All done."), Claim: standingClaim()},
				CWD:                 testCWD,
				Remote:              "https://github.com/dualface/kander.git",
				TargetBranch:        "v2",
				TargetRef:           "refs/heads/v2",
				Progress:            sealedProg,
				Plan:                sealedPlan,
				IntegrationDone:     true,
				LocalSyncIncomplete: true,
				RecordedResiduals:   1,
			},
			wantPhase:       "deliver",
			wantRead:        &readDeliverRejections,
			wantCmdContains: []string{"kander deliver " + testTaskID + " --decision <reference>"},
			wantCmdExcludes: []string{"kander move " + testTaskID + " done"},
			wantStepSubstr:  []string{"local branch v2", "local sync", "cleanup"},
		},
		{
			name: "14b_review_local_bound_done_omits_origin_cleanup_reminder",
			snap: Snapshot{
				Task:              api.Task{TaskID: testTaskID, State: "review", Revision: 12, Text: baseCardText("", "- SELF_REVIEW: PASS\n", "All done."), Claim: standingClaim()},
				CWD:               testCWD,
				Remote:            api.LocalRemote("c-test", strings.Repeat("a", 64)),
				TargetBranch:      "v2",
				TargetRef:         "refs/heads/v2",
				Progress:          sealedProg,
				Plan:              sealedPlan,
				IntegrationDone:   true,
				RecordedResiduals: 1,
			},
			wantPhase:       "done",
			wantRead:        nil,
			wantCmdContains: []string{"kander move " + testTaskID + " done --result completed"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := Derive(tc.snap)
			testassert.Eq(t, res.Phase, tc.wantPhase, "phase")
			testassert.True(t, len(res.Step) <= MaxStepBytes, "step %d bytes exceeds %d: %s", len(res.Step), MaxStepBytes, res.Step)
			if tc.wantRead == nil {
				testassert.True(t, res.Read == nil, "want nil read, got %+v", res.Read)
			} else {
				testassert.True(t, res.Read != nil && *res.Read == *tc.wantRead, "want read %+v, got %+v", *tc.wantRead, res.Read)
			}
			joined := strings.Join(res.Commands, "\n")
			for _, want := range tc.wantCmdContains {
				testassert.Contains(t, joined, want, "commands missing")
			}
			for _, bad := range tc.wantCmdExcludes {
				testassert.NotContains(t, joined, bad, "commands must not contain")
			}
			for _, sub := range tc.wantStepSubstr {
				testassert.Contains(t, res.Step, sub, "step missing")
			}
			if tc.name == "14b_review_local_bound_done_omits_origin_cleanup_reminder" {
				testassert.NotContains(t, res.Step, "cleanup_remote", "local-bound repo must not remind about remote cleanup")
			}
		})
	}
}
