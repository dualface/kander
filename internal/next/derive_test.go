package next

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/testassert"
)

const (
	testTaskID = "20261218-demo-standalone-task"
	testBase   = "1111111111111111111111111111111111111111"
	testCommit = "2222222222222222222222222222222222222222"
	testFix    = "3333333333333333333333333333333333333333"
	testTitle  = "Secret Card Free Title Should Never Enter Commands"
	testCWD    = "/tmp/worktree/demo"
)

func standingClaim() *api.ClaimView {
	return &api.ClaimView{
		ClientID:    "c-test",
		ExecutionID: "x-test",
		Owner:       "codex",
		Generation:  1,
		Status:      api.ClaimActive,
	}
}

func baseCardText(extraHeader, discussion, summary string) string {
	var b strings.Builder
	b.WriteString("# " + testTitle + "\n\n")
	b.WriteString("- TYPE: Feature\n")
	b.WriteString("- SIZE: small\n")
	b.WriteString("- DIFFICULTY: standard\n")
	b.WriteString("- RISK: low\n")
	b.WriteString("- SCALE: S\n")
	b.WriteString("- TASK_GROUP:\n")
	b.WriteString("- LANGUAGE: en\n")
	if extraHeader != "" {
		b.WriteString(extraHeader)
	}
	b.WriteString("\n## GOAL\n\nImplement demo feature.\n\n")
	b.WriteString("## USER_DECISIONS\n\nN/A\n\n")
	b.WriteString("## EXPECTED_OUTCOME\n\nDemo feature works.\n\n")
	b.WriteString("## ACCEPTANCE_CRITERIA\n\n- [ ] Demo test passes.\n\n")
	b.WriteString("## THREAT_MODEL\n\nN/A\n\n")
	b.WriteString("## OUT_OF_SCOPE\n\n- None.\n\n")
	b.WriteString("## DISCUSSION\n\n" + discussion + "\n\n")
	b.WriteString("## IMPLEMENTATION\n\nNotes.\n\n")
	b.WriteString("## SUMMARY\n\n" + summary + "\n")
	return b.String()
}

func validBacklogCard() string {
	return baseCardText("", "- SELF_REVIEW: PASS\n", "")
}

func frontierCardMissingCardReview() string {
	text := validBacklogCard()
	text = strings.Replace(text, "- SIZE: small\n- DIFFICULTY: standard\n", "- SIZE: large\n- DIFFICULTY: frontier\n", 1)
	return text
}

func reviewRun(runID, batchID, role, commit, status string) board.ReviewRun {
	return board.ReviewRun{
		ReviewInput: board.ReviewInput{
			RunID:   runID,
			BatchID: batchID,
			Role:    role,
			Commit:  commit,
		},
		ExecutionStatus: status,
	}
}

func okCleanRunView(runID, role, commit string) board.ReviewRunView {
	return board.ReviewRunView{
		Run:        reviewRun(runID, "batch-1", role, commit, "ok"),
		Findings:   &board.ReviewFindings{},
		Assignment: &board.ReviewAssignment{},
		Records:    []board.ReviewDisposition{},
	}
}

func sealedDeliveryPlan() (*board.ReviewProgress, *board.ReviewPlan) {
	prog := &board.ReviewProgress{
		TaskID:     testTaskID,
		PlanID:     "plan-1",
		Status:     "closed",
		PlanTarget: testCommit,
	}
	plan := &board.ReviewPlan{
		PlanID:  "plan-1",
		CWD:     testCWD,
		TaskIDs: []string{testTaskID},
		Sealed:  true,
		Batches: []board.ReviewPlanBatch{{
			BatchID:      "batch-1",
			Base:         testBase,
			TargetCommit: testCommit,
			Requirements: map[string]string{"PMQA": "required", "Security": "N/A: repo exception"},
		}},
	}
	return prog, plan
}

func sealedNoDeliveryPlan() (*board.ReviewProgress, *board.ReviewPlan) {
	prog := &board.ReviewProgress{
		TaskID:     testTaskID,
		PlanID:     "plan-na",
		Status:     "closed",
		PlanTarget: "N/A",
	}
	plan := &board.ReviewPlan{
		PlanID:  "plan-na",
		CWD:     testCWD,
		TaskIDs: []string{testTaskID},
		Sealed:  true,
		Batches: []board.ReviewPlanBatch{{
			BatchID:      "batch-na",
			Base:         "N/A",
			TargetCommit: "N/A",
			Requirements: map[string]string{"PMQA": "N/A: docs only", "Security": "N/A: repo exception"},
		}},
	}
	return prog, plan
}

type deriveCase struct {
	name            string
	snap            Snapshot
	wantPhase       string
	wantRead        *ReadTarget
	wantCmdContains []string
	wantCmdExcludes []string
	wantStepSubstr  []string
	wantEmptyCmds   bool
}

func deriveCases() []deriveCase {
	sealedProg, sealedPlan := sealedDeliveryPlan()
	noDelProg, noDelPlan := sealedNoDeliveryPlan()

	unsealedPlan := *sealedPlan
	unsealedPlan.Sealed = false
	unsealedProg := &board.ReviewProgress{
		TaskID:  testTaskID,
		PlanID:  "plan-1",
		Status:  "pending",
		Pending: []string{"unsealed-plan"},
	}

	unclosedPlan := &board.ReviewPlan{
		PlanID:  "plan-1",
		CWD:     testCWD,
		TaskIDs: []string{testTaskID},
		Sealed:  false,
		Batches: []board.ReviewPlanBatch{{
			BatchID:      "batch-1",
			Base:         testBase,
			TargetCommit: testCommit,
			Requirements: map[string]string{"PMQA": "required", "Security": "N/A: repo exception"},
		}},
	}
	unclosedProg := &board.ReviewProgress{
		TaskID:  testTaskID,
		PlanID:  "plan-1",
		Status:  "pending",
		Pending: []string{"unsealed-plan", "batch-1"},
	}

	batchHeader := board.ReviewBatch{
		BatchID:      "batch-1",
		PlanID:       "plan-1",
		TaskIDs:      []string{testTaskID},
		Base:         testBase,
		TargetCommit: testCommit,
		Revision:     3,
		Requirements: map[string]string{"PMQA": "required", "Security": "N/A: repo exception"},
	}

	return []deriveCase{
		{
			name: "1a_backlog_incomplete_placeholder",
			snap: Snapshot{
				Task: api.Task{TaskID: testTaskID, State: "backlog", Revision: 2, Text: strings.Replace(validBacklogCard(), "Implement demo feature.", "<FILL_IN>", 1)},
				CWD:  testCWD,
			},
			wantPhase:       "contract",
			wantRead:        &readCardContent,
			wantCmdContains: []string{"kander show --json " + testTaskID, "kander update " + testTaskID + " --document spec.md --file <UTF8-input> --expect-revision 2"},
		},
		{
			name: "1b_backlog_missing_self_review",
			snap: Snapshot{
				Task: api.Task{TaskID: testTaskID, State: "backlog", Revision: 2, Text: baseCardText("", "", "")},
				CWD:  testCWD,
			},
			wantPhase:       "contract",
			wantRead:        &readCardContent,
			wantCmdContains: []string{"kander show --json " + testTaskID, "kander update " + testTaskID},
		},
		{
			name: "1c_backlog_missing_required_card_review",
			snap: Snapshot{
				Task: api.Task{TaskID: testTaskID, State: "backlog", Revision: 3, Text: frontierCardMissingCardReview()},
				CWD:  testCWD,
			},
			wantPhase:       "contract",
			wantRead:        &readCardContent,
			wantCmdContains: []string{"kander update " + testTaskID + " --document spec.md --file <UTF8-input> --expect-revision 3"},
		},
		{
			name: "2a_backlog_complete",
			snap: Snapshot{
				Task: api.Task{TaskID: testTaskID, State: "backlog", Revision: 4, Text: validBacklogCard()},
				CWD:  testCWD,
			},
			wantPhase:       "pick",
			wantRead:        &readIntake,
			wantCmdContains: []string{"kander pick " + testTaskID},
		},
		{
			name: "2b_backlog_request_card_complete",
			snap: Snapshot{
				Task: api.Task{TaskID: testTaskID, State: "backlog", Revision: 4, Text: baseCardText("- REQUEST: request.md\n", "- SELF_REVIEW: PASS\n- CARD_REVIEW: PASS\n", "")},
				CWD:  testCWD,
			},
			wantPhase:       "pick",
			wantRead:        &readIntake,
			wantCmdContains: []string{"kander confirm " + testTaskID + " --expect-revision 4"},
		},
		{
			name: "3_todo",
			snap: Snapshot{
				Task: api.Task{TaskID: testTaskID, State: "todo", Revision: 5, Text: validBacklogCard()},
				CWD:  testCWD,
			},
			wantPhase:       "start",
			wantRead:        &readMovePreconditions,
			wantCmdContains: []string{"kander start " + testTaskID, "kander move " + testTaskID + " working --owner <agent>"},
		},
		{
			name: "4a_working_no_review_plan",
			snap: Snapshot{
				Task:                api.Task{TaskID: testTaskID, State: "working", Revision: 6, Text: validBacklogCard(), Claim: standingClaim()},
				CWD:                 testCWD,
				TargetBranch:        "v2",
				IsGitWorktree:       true,
				HasRecordedBaseline: true,
				GitMergeBase:        testBase,
				Progress:            &board.ReviewProgress{TaskID: testTaskID, Status: "requirements-needed"},
			},
			wantPhase: "implement",
			wantRead:  &readReviewStages,
			wantCmdContains: []string{
				"kander check delivery --base " + testBase + " --commit HEAD --json",
				"kander review open " + testCWD + " " + testTaskID + " --role PMQA=<PMQA-requirement> --role Security=<Security-requirement>",
				"kander review skip " + testCWD + " " + testTaskID + " --reason <reason>",
			},
			wantCmdExcludes: []string{
				"kander review --task",
				"--base " + testBase + "\n",
			},
			wantStepSubstr: []string{"kander review open", "kander next " + testTaskID},
		},
		{
			name: "4b_working_no_review_plan_with_prerequisites",
			snap: Snapshot{
				Task: api.Task{
					TaskID:   testTaskID,
					State:    "working",
					Revision: 6,
					Text:     baseCardText("", "```text\nPREREQUISITES: 20261217-prereq-task\n```\n- SELF_REVIEW: PASS\n", ""),
					Claim:    standingClaim(),
				},
				CWD:                 testCWD,
				TargetBranch:        "v2",
				IsGitWorktree:       true,
				HasRecordedBaseline: true,
				GitMergeBase:        testBase,
				Progress:            &board.ReviewProgress{TaskID: testTaskID, Status: "requirements-needed"},
			},
			wantPhase: "implement",
			wantRead:  &readPrerequisites,
			wantCmdContains: []string{
				"kander review open " + testCWD + " " + testTaskID + " --role PMQA=",
				"kander review skip " + testCWD + " " + testTaskID + " --reason <reason>",
			},
			wantCmdExcludes: []string{"kander review --task"},
		},
		{
			name: "5_working_batch_missing_required_role",
			snap: Snapshot{
				Task:      api.Task{TaskID: testTaskID, State: "working", Revision: 7, Text: validBacklogCard(), Claim: standingClaim()},
				CWD:       testCWD,
				Progress:  unclosedProg,
				Plan:      unclosedPlan,
				BatchView: &board.ReviewBatchView{Schema: 1, Batch: batchHeader, Runs: []board.ReviewRunView{}},
			},
			wantPhase: "review-run",
			wantRead:  &readReviewRun,
			wantCmdContains: []string{
				"kander review --task " + testTaskID + " --batch-id batch-1 --card-context " + testCWD + " " + testBase + " " + testCommit + " PMQA",
			},
		},
		{
			name: "6a_working_pending_interpretation",
			snap: Snapshot{
				Task:     api.Task{TaskID: testTaskID, State: "working", Revision: 7, Text: validBacklogCard(), Claim: standingClaim()},
				CWD:      testCWD,
				Progress: unclosedProg,
				Plan:     unclosedPlan,
				BatchView: &board.ReviewBatchView{
					Schema: 1,
					Batch:  batchHeader,
					Runs: []board.ReviewRunView{{
						FindingsStatus: "pending",
						Run:            reviewRun("run-1", "batch-1", "PMQA", testCommit, "ok"),
					}},
				},
			},
			wantPhase:       "fix-round",
			wantRead:        &readFixRound,
			wantCmdContains: []string{"kander review interpret " + testCWD + " <absolute-interpretation.json>"},
		},
		{
			name: "6b_working_unassigned_finding",
			snap: Snapshot{
				Task:     api.Task{TaskID: testTaskID, State: "working", Revision: 7, Text: validBacklogCard(), Claim: standingClaim()},
				CWD:      testCWD,
				Progress: unclosedProg,
				Plan:     unclosedPlan,
				BatchView: &board.ReviewBatchView{
					Schema: 1,
					Batch:  batchHeader,
					Runs: []board.ReviewRunView{{
						Run:        reviewRun("run-1", "batch-1", "PMQA", testCommit, "ok"),
						Findings:   &board.ReviewFindings{Findings: []board.ReviewFinding{{ID: "PM-01", Tier: "high", Text: "Bug"}}},
						Assignment: &board.ReviewAssignment{},
					}},
				},
			},
			wantPhase:       "fix-round",
			wantRead:        &readFixRound,
			wantCmdContains: []string{"kander review dispose " + testCWD + " run-1 --file <absolute-dispositions.json>", "kander review dispose --schema"},
		},
		{
			name: "6c_working_undisposed_finding",
			snap: Snapshot{
				Task:     api.Task{TaskID: testTaskID, State: "working", Revision: 7, Text: validBacklogCard(), Claim: standingClaim()},
				CWD:      testCWD,
				Progress: unclosedProg,
				Plan:     unclosedPlan,
				BatchView: &board.ReviewBatchView{
					Schema: 1,
					Batch:  batchHeader,
					Runs: []board.ReviewRunView{{
						Run:        reviewRun("run-1", "batch-1", "PMQA", testCommit, "ok"),
						Findings:   &board.ReviewFindings{Findings: []board.ReviewFinding{{ID: "PM-01", Tier: "high", Text: "Bug"}}},
						Assignment: &board.ReviewAssignment{Items: map[string][]string{"PM-01": {testTaskID}}},
					}},
				},
			},
			wantPhase:       "fix-round",
			wantRead:        &readFixRound,
			wantCmdContains: []string{"kander review dispose " + testCWD + " run-1 --file <absolute-dispositions.json>"},
		},
		{
			name: "6d_working_fixed_on_head_needs_rereview",
			snap: Snapshot{
				Task:     api.Task{TaskID: testTaskID, State: "working", Revision: 7, Text: validBacklogCard(), Claim: standingClaim()},
				CWD:      testCWD,
				GitHead:  testFix,
				Progress: unclosedProg,
				Plan:     unclosedPlan,
				BatchView: &board.ReviewBatchView{
					Schema: 1,
					Batch:  batchHeader,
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
				"kander review --task " + testTaskID + " --batch-id batch-1 --previous-run-id run-1 --advance-reason <reason> --card-context " + testCWD + " " + testBase + " " + testFix + " PMQA",
			},
			wantCmdExcludes: []string{" HEAD "},
			wantStepSubstr:  []string{"moves from " + testCommit, "--advance-file"},
		},
		{
			name: "7a_working_next_actions_append_cycle_batch",
			snap: Snapshot{
				Task: api.Task{TaskID: testTaskID, State: "working", Revision: 7, Text: validBacklogCard(), Claim: standingClaim()},
				CWD:  testCWD,
				Progress: &board.ReviewProgress{
					TaskID:      testTaskID,
					PlanID:      "plan-1",
					Status:      "pending",
					NextActions: []board.ReviewNextAction{{Action: "append-cycle-batch", TaskID: testTaskID}},
				},
				Plan: unclosedPlan,
			},
			wantPhase:       "review-recovery",
			wantRead:        &readReviewRecoveryCycle,
			wantCmdContains: []string{"kander review extend-plan " + testCWD + " <absolute-extension.json>"},
		},
		{
			name: "7b_working_next_actions_append_required_batch",
			snap: Snapshot{
				Task: api.Task{TaskID: testTaskID, State: "working", Revision: 7, Text: validBacklogCard(), Claim: standingClaim()},
				CWD:  testCWD,
				Progress: &board.ReviewProgress{
					TaskID:      testTaskID,
					PlanID:      "plan-1",
					Status:      "pending",
					NextActions: []board.ReviewNextAction{{Action: "append-required-batch", Role: "PMQA", TaskID: testTaskID}},
				},
				Plan: unclosedPlan,
			},
			wantPhase:       "review-recovery",
			wantRead:        &readReviewRecoveryDropped,
			wantCmdContains: []string{"kander review extend-plan " + testCWD + " <absolute-extension.json>"},
		},
		{
			name: "7c_working_next_actions_supersede_duplicate_runs",
			snap: Snapshot{
				Task: api.Task{TaskID: testTaskID, State: "working", Revision: 7, Text: validBacklogCard(), Claim: standingClaim()},
				CWD:  testCWD,
				Progress: &board.ReviewProgress{
					TaskID:      testTaskID,
					PlanID:      "plan-1",
					Status:      "pending",
					NextActions: []board.ReviewNextAction{{Action: "supersede-duplicate-runs", BatchID: "batch-1", Role: "PMQA", RunIDs: []string{"run-1", "run-2"}}},
				},
				Plan: unclosedPlan,
			},
			wantPhase:       "review-recovery",
			wantRead:        &readReviewRecoveryParallel,
			wantCmdContains: []string{"kander review abandon " + testCWD + " <absolute-abandon.json>", "kander review close " + testCWD + " <absolute-close-request.json>"},
		},
		{
			name: "7d_working_next_actions_rerun_current_cycle",
			snap: Snapshot{
				Task: api.Task{TaskID: testTaskID, State: "working", Revision: 7, Text: validBacklogCard(), Claim: standingClaim()},
				CWD:  testCWD,
				Progress: &board.ReviewProgress{
					TaskID:      testTaskID,
					PlanID:      "plan-1",
					Status:      "pending",
					NextActions: []board.ReviewNextAction{{Action: "rerun-current-cycle", BatchID: "batch-1", Role: "PMQA", RunIDs: []string{"run-1"}, TaskID: testTaskID}},
				},
				Plan: unclosedPlan,
			},
			wantPhase:       "review-recovery",
			wantRead:        &readReviewRecoveryCycle,
			wantCmdContains: []string{"kander review --task " + testTaskID + " --batch-id batch-1 --card-context " + testCWD + " " + testBase + " " + testCommit + " PMQA"},
		},
		{
			name: "7e_working_rebind_cycles",
			snap: Snapshot{
				Task: api.Task{TaskID: testTaskID, State: "working", Revision: 7, Text: validBacklogCard(), Claim: standingClaim()},
				CWD:  testCWD,
				Progress: &board.ReviewProgress{
					TaskID:       testTaskID,
					PlanID:       "plan-1",
					Status:       "requirements-needed",
					RebindCycles: map[string]string{testTaskID: "cycle-2"},
				},
				Plan: unclosedPlan,
			},
			wantPhase:       "review-recovery",
			wantRead:        &readReviewRecoveryCycle,
			wantCmdContains: []string{"kander review extend-plan " + testCWD + " <absolute-extension.json>"},
		},
		{
			name: "7f_working_withdrawal_pending",
			snap: Snapshot{
				Task: api.Task{TaskID: testTaskID, State: "working", Revision: 7, Text: validBacklogCard(), Claim: standingClaim()},
				CWD:  testCWD,
				Progress: &board.ReviewProgress{
					TaskID:  testTaskID,
					PlanID:  "plan-1",
					Status:  "pending",
					Pending: []string{"withdrawal:run-1/PM-01/" + testTaskID},
				},
				Plan: unclosedPlan,
			},
			wantPhase:       "review-recovery",
			wantRead:        &readReviewRecoveryMembers,
			wantCmdContains: []string{"kander review disposition " + testCWD + " <absolute-author-record.json> 7"},
		},
		{
			name: "8a_working_conclusions_ready_review_finish",
			snap: Snapshot{
				Task:     api.Task{TaskID: testTaskID, State: "working", Revision: 8, Text: validBacklogCard(), Claim: standingClaim()},
				CWD:      testCWD,
				Progress: unclosedProg,
				Plan:     unclosedPlan,
				BatchView: &board.ReviewBatchView{
					Schema: 1,
					Batch:  batchHeader,
					Runs:   []board.ReviewRunView{okCleanRunView("run-1", "PMQA", testCommit)},
				},
			},
			wantPhase:       "review-finish",
			wantRead:        nil,
			wantCmdContains: []string{"kander review finish " + testCWD + " batch-1 --basis PMQA=<judgment>"},
		},
		{
			name: "8b_working_failed_run_needs_review_close",
			snap: Snapshot{
				Task:     api.Task{TaskID: testTaskID, State: "working", Revision: 8, Text: validBacklogCard(), Claim: standingClaim()},
				CWD:      testCWD,
				Progress: unclosedProg,
				Plan:     unclosedPlan,
				BatchView: &board.ReviewBatchView{
					Schema: 1,
					Batch:  batchHeader,
					Runs: []board.ReviewRunView{
						{Run: reviewRun("run-0", "batch-1", "PMQA", testCommit, "failed")},
						okCleanRunView("run-1", "PMQA", testCommit),
					},
				},
			},
			wantPhase:       "review-close",
			wantRead:        &readReviewContract,
			wantCmdContains: []string{"kander review close " + testCWD + " <absolute-close-request.json>"},
			wantCmdExcludes: []string{"kander review finish"},
		},
		{
			name: "8c_working_mechanical_fix_needs_review_advance_and_close",
			snap: Snapshot{
				Task:     api.Task{TaskID: testTaskID, State: "working", Revision: 8, Text: validBacklogCard(), Claim: standingClaim()},
				CWD:      testCWD,
				Progress: unclosedProg,
				Plan:     unclosedPlan,
				BatchView: &board.ReviewBatchView{
					Schema: 1,
					Batch:  batchHeader,
					Runs: []board.ReviewRunView{{
						Run:        reviewRun("run-1", "batch-1", "PMQA", testCommit, "ok"),
						Findings:   &board.ReviewFindings{Findings: []board.ReviewFinding{{ID: "PM-01", Tier: "medium", Text: "Typo"}}},
						Assignment: &board.ReviewAssignment{Items: map[string][]string{"PM-01": {testTaskID}}},
						Records:    []board.ReviewDisposition{{RecordID: "rec-1", RunID: "run-1", FindingID: "PM-01", TaskID: testTaskID, Status: "fixed", FixCommit: testFix, Mechanical: "typo fix"}},
					}},
				},
			},
			wantPhase:       "review-close",
			wantRead:        &readReviewContract,
			wantCmdContains: []string{"kander review advance " + testCWD + " <absolute-advance-request.json>", "kander review close " + testCWD + " <absolute-close-request.json>"},
			wantCmdExcludes: []string{"kander review finish"},
		},
		{
			name: "9_working_batches_closed_plan_unsealed",
			snap: Snapshot{
				Task:     api.Task{TaskID: testTaskID, State: "working", Revision: 9, Text: validBacklogCard(), Claim: standingClaim()},
				CWD:      testCWD,
				Progress: unsealedProg,
				Plan:     &unsealedPlan,
			},
			wantPhase:       "seal",
			wantCmdContains: []string{"kander review extend-plan --seal " + testCWD + " plan-1"},
		},
		{
			name: "10_working_registered_repo_sealed_delivery",
			snap: Snapshot{
				Task:         api.Task{TaskID: testTaskID, State: "working", Revision: 10, Text: validBacklogCard(), Claim: standingClaim()},
				CWD:          testCWD,
				Remote:       "https://github.com/dualface/kander.git",
				TargetBranch: "v2",
				TargetRef:    "refs/heads/v2",
				Progress:     sealedProg,
				Plan:         sealedPlan,
			},
			wantPhase:       "deliver",
			wantRead:        nil,
			wantCmdContains: []string{"kander deliver " + testTaskID + " --decision <reference>"},
		},
		{
			name: "10a_working_unregistered_repo_not_contained",
			snap: Snapshot{
				Task:              api.Task{TaskID: testTaskID, State: "working", Revision: 10, Text: validBacklogCard(), Claim: standingClaim()},
				CWD:               testCWD,
				Remote:            "",
				TargetBranch:      "v2",
				TargetRef:         "refs/heads/v2",
				GitHasOrigin:      true,
				GitCheckRef:       "origin/v2",
				GitMergeBase:      testBase,
				GitContained:      false,
				GitProbeAvailable: true,
				Progress:          sealedProg,
				Plan:              sealedPlan,
			},
			wantPhase:       "integrate-manual",
			wantRead:        &readGitIntegrate,
			wantCmdContains: []string{"kander check delivery --base " + testBase + " --commit " + testCommit + " --json"},
			wantCmdExcludes: []string{"kander deliver", "kander move " + testTaskID + " review"},
			wantStepSubstr:  []string{"--base <observed target tip> --commit <candidate>", "local-only", "local v2", "origin/v2", "fast-forward or merge", "patch-equal rebase", "Cleanup Preconditions"},
		},
		{
			name: "10b_working_unregistered_repo_contained",
			snap: Snapshot{
				Task:              api.Task{TaskID: testTaskID, State: "working", Revision: 10, Text: validBacklogCard(), Claim: standingClaim()},
				CWD:               testCWD,
				Remote:            "",
				TargetBranch:      "v2",
				TargetRef:         "refs/heads/v2",
				GitHasOrigin:      false,
				GitCheckRef:       "v2",
				GitContained:      true,
				GitProbeAvailable: true,
				Progress:          sealedProg,
				Plan:              sealedPlan,
			},
			wantPhase: "complete",
			wantRead:  &readGitCleanup,
			wantCmdContains: []string{
				"kander update " + testTaskID + " --document spec.md --file <UTF8-input> --expect-revision 10",
				"kander residual record " + testTaskID,
				"kander move " + testTaskID + " done --result completed",
			},
			wantCmdExcludes: []string{"kander deliver", "kander move " + testTaskID + " review"},
			wantStepSubstr:  []string{"IMPLEMENTATION", "working/"},
		},
		{
			name: "11_working_sealed_no_delivery",
			snap: Snapshot{
				Task:     api.Task{TaskID: testTaskID, State: "working", Revision: 10, Text: validBacklogCard(), Claim: standingClaim()},
				CWD:      testCWD,
				Remote:   "https://github.com/dualface/kander.git",
				Progress: noDelProg,
				Plan:     noDelPlan,
			},
			wantPhase: "complete",
			wantRead:  &readReporting,
			wantCmdContains: []string{
				"kander update " + testTaskID,
				"kander residual record " + testTaskID,
				"kander move " + testTaskID + " done --result completed",
			},
			wantCmdExcludes: []string{"kander deliver"},
		},
		{
			name: "12_review_registered_repo_integration_incomplete",
			snap: Snapshot{
				Task:            api.Task{TaskID: testTaskID, State: "review", Revision: 11, Text: validBacklogCard(), Claim: standingClaim()},
				CWD:             testCWD,
				Remote:          "https://github.com/dualface/kander.git",
				TargetBranch:    "v2",
				TargetRef:       "refs/heads/v2",
				Progress:        sealedProg,
				Plan:            sealedPlan,
				IntegrationDone: false,
			},
			wantPhase:       "deliver",
			wantRead:        &readDeliverRejections,
			wantCmdContains: []string{"kander deliver " + testTaskID + " --decision <reference>"},
		},
		{
			name: "12a_review_unregistered_repo_not_contained",
			snap: Snapshot{
				Task:              api.Task{TaskID: testTaskID, State: "review", Revision: 11, Text: validBacklogCard(), Claim: standingClaim()},
				CWD:               testCWD,
				Remote:            "",
				TargetBranch:      "v2",
				TargetRef:         "refs/heads/v2",
				GitHasOrigin:      true,
				GitCheckRef:       "origin/v2",
				GitMergeBase:      testBase,
				GitContained:      false,
				GitProbeAvailable: true,
				Progress:          sealedProg,
				Plan:              sealedPlan,
			},
			wantPhase:       "integrate-manual",
			wantRead:        &readGitIntegrate,
			wantCmdContains: []string{"kander check delivery --base " + testBase + " --commit " + testCommit + " --json"},
			wantCmdExcludes: []string{"kander deliver"},
			wantStepSubstr:  []string{"--base <observed target tip> --commit <candidate>", "local-only", "fast-forward or merge", "patch-equal rebase", "Cleanup Preconditions"},
		},
		{
			name: "12b_review_unregistered_repo_contained",
			snap: Snapshot{
				Task:              api.Task{TaskID: testTaskID, State: "review", Revision: 11, Text: validBacklogCard(), Claim: standingClaim()},
				CWD:               testCWD,
				Remote:            "",
				TargetBranch:      "v2",
				TargetRef:         "refs/heads/v2",
				GitHasOrigin:      false,
				GitCheckRef:       "v2",
				GitContained:      true,
				GitProbeAvailable: true,
				Progress:          sealedProg,
				Plan:              sealedPlan,
			},
			wantPhase: "complete",
			wantRead:  &readGitCleanup,
			wantCmdContains: []string{
				"kander update " + testTaskID,
				"kander residual record " + testTaskID,
				"kander move " + testTaskID + " done --result completed",
			},
			wantCmdExcludes: []string{"kander deliver"},
			wantStepSubstr:  []string{"IMPLEMENTATION", "review/"},
		},
		{
			name: "13a_review_integrated_missing_doc_and_residual",
			snap: Snapshot{
				Task:              api.Task{TaskID: testTaskID, State: "review", Revision: 12, Text: validBacklogCard(), Claim: standingClaim()},
				CWD:               testCWD,
				Remote:            "https://github.com/dualface/kander.git",
				Progress:          sealedProg,
				Plan:              sealedPlan,
				IntegrationDone:   true,
				RecordedResiduals: 0,
			},
			wantPhase:       "complete",
			wantRead:        &readResidualSyntax,
			wantCmdContains: []string{"kander update " + testTaskID, "kander residual record " + testTaskID},
			wantStepSubstr:  []string{"local_sync.status synced or already-synced", "steps.cleanup_remote performed or already-done"},
		},
		{
			name: "13b_review_integrated_doc_ready_residuals_empty_or_none",
			snap: Snapshot{
				Task:              api.Task{TaskID: testTaskID, State: "review", Revision: 12, Text: baseCardText("", "- SELF_REVIEW: PASS\n", "All done."), Claim: standingClaim()},
				CWD:               testCWD,
				Remote:            "https://github.com/dualface/kander.git",
				Progress:          sealedProg,
				Plan:              sealedPlan,
				IntegrationDone:   true,
				RecordedResiduals: 0,
			},
			wantPhase: "complete",
			wantRead:  &readResidualSyntax,
			wantCmdContains: []string{
				"kander residual record " + testTaskID + " --none",
				"kander move " + testTaskID + " done --result completed",
				"kander check " + testTaskID,
			},
			wantStepSubstr: []string{"--none", "local_sync.status synced or already-synced", "steps.cleanup_remote performed or already-done"},
		},
		{
			name: "14_review_integrated_residuals_recorded",
			snap: Snapshot{
				Task:              api.Task{TaskID: testTaskID, State: "review", Revision: 12, Text: baseCardText("", "- SELF_REVIEW: PASS\n", "All done."), Claim: standingClaim()},
				CWD:               testCWD,
				Remote:            "https://github.com/dualface/kander.git",
				Progress:          sealedProg,
				Plan:              sealedPlan,
				IntegrationDone:   true,
				RecordedResiduals: 1,
			},
			wantPhase:       "done",
			wantRead:        nil,
			wantCmdContains: []string{"kander move " + testTaskID + " done --result completed", "kander check " + testTaskID},
			wantStepSubstr:  []string{"local_sync.status synced or already-synced", "steps.cleanup_remote performed or already-done"},
		},
		{
			name: "15_done",
			snap: Snapshot{
				Task: api.Task{TaskID: testTaskID, State: "done", Revision: 13, Text: validBacklogCard()},
				CWD:  testCWD,
			},
			wantPhase:     "report",
			wantRead:      &readReporting,
			wantEmptyCmds: true,
		},
		{
			name: "16a_group_member_no_dispatch",
			snap: Snapshot{
				Task:        api.Task{TaskID: testTaskID, State: "working", Revision: 6, Text: strings.Replace(validBacklogCard(), "- TASK_GROUP:\n", "- TASK_GROUP: 20261218-demo-group\n", 1)},
				ProjectName: "demo",
				CWD:         testCWD,
			},
			wantPhase:      "convert",
			wantRead:       &readLegacyGroupConversion,
			wantEmptyCmds:  true,
			wantStepSubstr: []string{"demo", "20261218-demo-group", filepath.FromSlash(config.LegacyGroupConversionGuideRelPath)},
		},
		{
			name: "16b_group_member_with_dispatch_id",
			snap: Snapshot{
				Task: api.Task{
					TaskID:   testTaskID,
					State:    "working",
					Revision: 6,
					Text: strings.Replace(
						validBacklogCard(),
						"- TASK_GROUP:\n",
						"- TASK_GROUP: 20261218-demo-group\n- DISPATCH_ID: dispatch-42\n",
						1,
					),
				},
				ProjectName: "demo",
				CWD:         testCWD,
			},
			wantPhase:      "convert",
			wantRead:       &readLegacyGroupConversion,
			wantEmptyCmds:  true,
			wantStepSubstr: []string{"demo", "20261218-demo-group", filepath.FromSlash(config.LegacyGroupConversionGuideRelPath)},
		},
		{
			name: "16c_group_member_without_claim_stays_group",
			snap: Snapshot{
				Task:        api.Task{TaskID: testTaskID, State: "review", Revision: 6, Text: strings.Replace(validBacklogCard(), "- TASK_GROUP:\n", "- TASK_GROUP: 20261218-demo-group\n", 1), Claim: nil},
				ProjectName: "demo",
				CWD:         testCWD,
			},
			wantPhase:      "convert",
			wantRead:       &readLegacyGroupConversion,
			wantEmptyCmds:  true,
			wantStepSubstr: []string{"demo", "20261218-demo-group", filepath.FromSlash(config.LegacyGroupConversionGuideRelPath)},
		},
		{
			name: "16d_group_member_done_stays_history",
			snap: Snapshot{
				Task:        api.Task{TaskID: testTaskID, State: "done", Revision: 6, Text: strings.Replace(validBacklogCard(), "- TASK_GROUP:\n", "- TASK_GROUP: 20261218-demo-group\n", 1)},
				ProjectName: "demo",
				CWD:         testCWD,
			},
			wantPhase:     "history",
			wantRead:      nil,
			wantEmptyCmds: true,
		},
		{
			name: "17a_working_standalone_missing_claim",
			snap: Snapshot{
				Task: api.Task{TaskID: testTaskID, State: "working", Revision: 6, Text: validBacklogCard(), Claim: nil},
				CWD:  testCWD,
			},
			wantPhase:       "claim-missing",
			wantRead:        &readClaimMissing,
			wantCmdContains: []string{"kander show --json " + testTaskID},
			wantCmdExcludes: []string{"kander move", "kander update", "kander deliver", "kander review", "kander residual"},
		},
		{
			name: "17b_review_standalone_missing_claim",
			snap: Snapshot{
				Task: api.Task{TaskID: testTaskID, State: "review", Revision: 6, Text: validBacklogCard(), Claim: nil},
				CWD:  testCWD,
			},
			wantPhase:       "claim-missing",
			wantRead:        &readClaimMissing,
			wantCmdContains: []string{"kander show --json " + testTaskID},
			wantCmdExcludes: []string{"kander move", "kander update", "kander deliver", "kander review", "kander residual"},
		},
		{
			name: "extra_review_gate_mismatch",
			snap: Snapshot{
				Task:            api.Task{TaskID: testTaskID, State: "working", Revision: 8, Text: validBacklogCard(), Claim: standingClaim()},
				CWD:             testCWD,
				ReviewGateError: "plan target mismatch",
			},
			wantPhase:       "review-gate",
			wantRead:        &readReviewGate,
			wantCmdContains: []string{"kander review progress " + testCWD + " " + testTaskID},
		},
		{
			name: "extra_archived_terminal",
			snap: Snapshot{
				Task: api.Task{TaskID: testTaskID, State: "archived", Revision: 14, Text: baseCardText("- RESULT: cancelled\n", "- SELF_REVIEW: PASS\n", "")},
				CWD:  testCWD,
			},
			wantPhase:     "terminal",
			wantRead:      &readTermination,
			wantEmptyCmds: true,
		},
	}
}

func TestDeriveStepTable(t *testing.T) {
	for _, tc := range allDeriveCases() {
		t.Run(tc.name, func(t *testing.T) {
			res := Derive(tc.snap)
			testassert.Eq(t, res.TaskID, tc.snap.Task.TaskID, "task_id")
			testassert.Eq(t, res.State, tc.snap.Task.State, "state")
			testassert.Eq(t, res.Phase, tc.wantPhase, "phase")
			testassert.True(t, len(res.Step) > 0, "step must not be empty")
			testassert.True(t, len(res.Step) <= MaxStepBytes, "step %d bytes exceeds %d: %s", len(res.Step), MaxStepBytes, res.Step)
			testassert.True(t, res.Commands != nil, "commands slice must not be nil")

			if tc.wantRead == nil {
				testassert.True(t, res.Read == nil, "want nil read, got %+v", res.Read)
			} else {
				testassert.True(t, res.Read != nil, "want read %+v, got nil", *tc.wantRead)
				testassert.Eq(t, res.Read.File, tc.wantRead.File, "read.file")
				testassert.Eq(t, res.Read.Section, tc.wantRead.Section, "read.section")
			}

			if tc.wantEmptyCmds {
				testassert.Eq(t, len(res.Commands), 0, "want empty commands, got %v", res.Commands)
			}
			joinedCmds := strings.Join(res.Commands, "\n")
			for _, want := range tc.wantCmdContains {
				testassert.Contains(t, joinedCmds, want, "commands missing")
			}
			for _, bad := range tc.wantCmdExcludes {
				testassert.NotContains(t, joinedCmds, bad, "commands must not contain")
			}
			testassert.NotContains(t, joinedCmds, testTitle, "card title free text leaked into commands")
			for _, sub := range tc.wantStepSubstr {
				testassert.Contains(t, res.Step, sub, "step missing")
			}

			raw, err := json.Marshal(res)
			testassert.NoErr(t, err)
			var decoded map[string]any
			testassert.NoErr(t, json.Unmarshal(raw, &decoded))
			for _, key := range []string{"task_id", "state", "phase", "step", "commands"} {
				_, ok := decoded[key]
				testassert.True(t, ok, "json missing key %s", key)
			}
			_, hasRead := decoded["read"]
			testassert.Eq(t, hasRead, tc.wantRead != nil, "json read presence")

			text := formatText(res)
			testassert.Contains(t, text, res.TaskID, "text missing task_id")
			testassert.Contains(t, text, res.State, "text missing state")
			testassert.Contains(t, text, res.Phase, "text missing phase")
			testassert.Contains(t, text, res.Step, "text missing step")
			for _, cmd := range res.Commands {
				testassert.Contains(t, text, cmd, "text missing command")
			}
			if res.Read != nil {
				testassert.Contains(t, text, res.Read.File, "text missing read.file")
				testassert.Contains(t, text, res.Read.Section, "text missing read.section")
			}
		})
	}
}

func TestBoundStepCapsLongStrings(t *testing.T) {
	long := strings.Repeat("a", MaxStepBytes+400)
	got := boundStep(long)
	testassert.True(t, len(got) <= MaxStepBytes, "len=%d", len(got))
	testassert.True(t, strings.HasSuffix(got, "..."), "must end with ellipsis")
}

func TestEveryDeriveReadTargetIsRegistered(t *testing.T) {
	registered := AllReadTargets()
	for _, target := range registered {
		testassert.True(t, strings.TrimSpace(target.File) != "" && strings.TrimSpace(target.Section) != "", "invalid target %+v", target)
	}
	testassert.True(t, slices.Contains(registered, readClaimMissing), "missing claim-missing target")
}
