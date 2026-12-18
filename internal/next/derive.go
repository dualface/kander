package next

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
)

var (
	readGroupMember            = ReadTarget{File: "snippets/execute-group-member.md", Section: "Git Branches and Worktrees"}
	readClaimMissing           = ReadTarget{File: "snippets/failure-recovery.md", Section: "Failure Recovery"}
	readTermination            = ReadTarget{File: "snippets/failure-recovery.md", Section: "Termination and Cleanup"}
	readCardContent            = ReadTarget{File: "snippets/card-content.md", Section: "Post-Creation Self-Review"}
	readIntake                 = ReadTarget{File: "KANDER-TASK-INTAKE-RULES.md", Section: "Creation and Confirmation"}
	readMovePreconditions      = ReadTarget{File: "snippets/commands/move.md", Section: "Preconditions"}
	readReviewStages           = ReadTarget{File: "KANDER-REVIEW-RULES.md", Section: "Review Stages"}
	readPrerequisites          = ReadTarget{File: "KANDER-TASK-GROUP-RULES.md", Section: "Dependencies Between Task Cards"}
	readReviewRun              = ReadTarget{File: "snippets/review-run.md", Section: "Before the First Run"}
	readFixRound               = ReadTarget{File: "snippets/fix-round.md", Section: "Main Agent Verification Duty"}
	readReviewRecoveryCycle    = ReadTarget{File: "snippets/review-recovery.md", Section: "Runs of an Old Execution Cycle"}
	readReviewRecoveryDropped  = ReadTarget{File: "snippets/review-recovery.md", Section: "Dropped and Owed Reviews"}
	readReviewRecoveryParallel = ReadTarget{File: "snippets/review-recovery.md", Section: "Parallel and Retired Runs"}
	readReviewRecoveryMembers  = ReadTarget{File: "snippets/review-recovery.md", Section: "Members That Leave"}
	readReviewGate             = ReadTarget{File: "snippets/review-evidence-gate.md", Section: "Review Evidence Completion Gate"}
	readReviewContract         = ReadTarget{File: "snippets/commands/review.md", Section: "Syntax"}
	readReviewBatches          = ReadTarget{File: "snippets/review-batches.md", Section: "Controlled Plans, Author Dispositions, and Batch Closure"}
	readGitIntegrate           = ReadTarget{File: "snippets/git-integrate.md", Section: "Integration and Cleanup"}
	readGitCleanup             = ReadTarget{File: "snippets/git-integrate.md", Section: "Cleanup Preconditions"}
	readDeliverRejections      = ReadTarget{File: "snippets/commands/deliver.md", Section: "Rejections"}
	readResidualSyntax         = ReadTarget{File: "snippets/commands/residual.md", Section: "Syntax"}
	readReporting              = ReadTarget{File: "KANDER-REPORTING-RULES.md", Section: "Completion Report"}
)

func AllReadTargets() []ReadTarget {
	return []ReadTarget{
		readGroupMember,
		readClaimMissing,
		readTermination,
		readCardContent,
		readIntake,
		readMovePreconditions,
		readReviewStages,
		readPrerequisites,
		readReviewRun,
		readFixRound,
		readReviewRecoveryCycle,
		readReviewRecoveryDropped,
		readReviewRecoveryParallel,
		readReviewRecoveryMembers,
		readReviewGate,
		readReviewContract,
		readReviewBatches,
		readGitIntegrate,
		readGitCleanup,
		readDeliverRejections,
		readResidualSyntax,
		readReporting,
	}
}

func readPtr(t ReadTarget) *ReadTarget {
	v := t
	return &v
}

func Derive(s Snapshot) Result {
	res := deriveRaw(s)
	if res.Commands == nil {
		res.Commands = []string{}
	}
	res.Step = boundStep(res.Step)
	return res
}

func deriveRaw(s Snapshot) Result {
	task := s.Task
	base := Result{TaskID: task.TaskID, State: task.State, Commands: []string{}}

	if group := board.TaskGroupFrom(task.Text); group != "" {
		return deriveGroupMember(base, task, group)
	}

	switch task.State {
	case "backlog":
		return deriveBacklog(base, task)
	case "todo":
		return deriveTodo(base, task)
	case "done":
		base.Phase = "report"
		base.Step = fmt.Sprintf(
			"Card %s is complete in done/. Report the completion to the user using the completion report template in KANDER-REPORTING-RULES.md in the card's LANGUAGE. Never move a done card back or reuse it.",
			task.TaskID,
		)
		base.Read = readPtr(readReporting)
		return base
	case "archived", "trash":
		base.Phase = "terminal"
		resVal := strings.TrimSpace(board.MetadataFrom(task.Text, board.FieldResult))
		if resVal != "" {
			base.Step = fmt.Sprintf(
				"Card %s is in terminal state %s/ (RESULT: %s). No execution or board mutation applies; report the final state to the user if needed.",
				task.TaskID, task.State, resVal,
			)
		} else {
			base.Step = fmt.Sprintf(
				"Card %s is in terminal state %s/. No execution or board mutation applies; report the final state to the user if needed.",
				task.TaskID, task.State,
			)
		}
		base.Read = readPtr(readTermination)
		return base
	case "working", "review":
		if task.Claim == nil || !api.ClaimStands(task.Claim.Status) {
			return deriveClaimMissing(base, task)
		}
		if s.ReviewGateError != "" {
			return deriveReviewGate(base, s, s.ReviewGateError)
		}
		if task.State == "working" {
			return deriveWorking(base, s)
		}
		return deriveReview(base, s)
	default:
		base.Phase = "inspect"
		base.Step = fmt.Sprintf("Card %s is in unrecognized state %q. Inspect the card before acting.", task.TaskID, task.State)
		base.Commands = []string{"kander show --json " + task.TaskID}
		return base
	}
}

func deriveGroupMember(base Result, task api.Task, group string) Result {
	base.Phase = "group"
	dispatchID := strings.TrimSpace(board.MetadataFrom(task.Text, "DISPATCH_ID"))
	if dispatchID != "" {
		base.Commands = []string{"kander dispatch show " + task.TaskID + " " + dispatchID}
		base.Step = fmt.Sprintf(
			"Card %s belongs to task group %s and carries active dispatch %s. Inspect the dispatch first, then follow snippets/execute-group-member.md (and the dispatch kind snippet) instead of the standalone kander next flow.",
			task.TaskID, group, dispatchID,
		)
	} else {
		base.Step = fmt.Sprintf(
			"Card %s belongs to task group %s. Follow snippets/execute-group-member.md instead of the standalone kander next flow; task group members deliver to the group branch and never create their own review plan or integrate.",
			task.TaskID, group,
		)
	}
	base.Read = readPtr(readGroupMember)
	return base
}

func deriveClaimMissing(base Result, task api.Task) Result {
	base.Phase = "claim-missing"
	base.Commands = []string{"kander show --json " + task.TaskID}
	base.Read = readPtr(readClaimMissing)
	if task.Claim == nil {
		base.Step = fmt.Sprintf(
			"Standalone card %s is in %s/, but show returned no server claim. Do not write to the card or integrate; inspect the card and recover or reclaim under user authorization per snippets/failure-recovery.md.",
			task.TaskID, task.State,
		)
	} else {
		base.Step = fmt.Sprintf(
			"Standalone card %s is in %s/, but its server claim status is %s (not standing). Do not write to the card or integrate; inspect the card and recover or reclaim under user authorization per snippets/failure-recovery.md.",
			task.TaskID, task.State, task.Claim.Status,
		)
	}
	return base
}

func deriveBacklog(base Result, task api.Task) Result {
	size, sizeErr := board.CardTextSize(task.Text)
	if sizeErr != nil {
		size = "large"
	}
	contractErr := board.ValidateTodoContract(size, task.Text)
	if contractErr != nil {
		base.Phase = "contract"
		base.Commands = []string{
			"kander show --json " + task.TaskID,
			fmt.Sprintf("kander update %s --document spec.md --file <UTF8-input> --expect-revision %d", task.TaskID, task.Revision),
		}
		base.Read = readPtr(readCardContent)
		base.Step = fmt.Sprintf(
			"Card %s in backlog/ does not pass the todo contract gate (%s). Complete the contract fields and plan, complete post-creation self-review (and independent CARD_REVIEW when required), and publish spec.md with kander update (replace <UTF8-input> with your prepared UTF-8 file path).",
			task.TaskID, compactReason(contractErr.Error()),
		)
		return base
	}
	base.Phase = "pick"
	base.Read = readPtr(readIntake)
	if strings.TrimSpace(board.MetadataFrom(task.Text, board.FieldRequest)) != "" {
		base.Commands = []string{
			fmt.Sprintf("kander confirm %s --expect-revision %d", task.TaskID, task.Revision),
		}
		base.Step = fmt.Sprintf(
			"Request card %s in backlog/ satisfies the todo contract gate. Wait for the submitter to admit it to todo/ with kander confirm; agents never run kander confirm on the submitter's behalf.",
			task.TaskID,
		)
		return base
	}
	base.Commands = []string{"kander pick " + task.TaskID}
	base.Step = fmt.Sprintf(
		"Card %s in backlog/ satisfies the todo contract gate. Only after the user decides to commit/start this card, move it to todo/ with kander pick.",
		task.TaskID,
	)
	return base
}

func deriveTodo(base Result, task api.Task) Result {
	base.Phase = "start"
	base.Commands = []string{
		"kander start " + task.TaskID,
		"kander move " + task.TaskID + " working --owner <agent>",
	}
	base.Read = readPtr(readMovePreconditions)
	base.Step = fmt.Sprintf(
		"Card %s is ready in todo/. Delegate execution to a new agent with kander start, or claim it in this session (only when the user asked this session to execute it, intake option 1, or EXECUTION_MODE: self) with kander move --owner <agent> (replace <agent> with this agent's name). Never run both.",
		task.TaskID,
	)
	return base
}

func deriveReviewGate(base Result, s Snapshot, reason string) Result {
	base.Phase = "review-gate"
	base.Commands = []string{"kander review progress " + shellArg(s.CWD) + " " + s.Task.TaskID}
	base.Read = readPtr(readReviewGate)
	base.Step = fmt.Sprintf(
		"Review evidence for card %s reports a gate problem (%s). Inspect review progress and resolve the review evidence requirement per snippets/review-evidence-gate.md before continuing.",
		s.Task.TaskID, compactReason(reason),
	)
	return base
}

func deriveWorking(base Result, s Snapshot) Result {
	task := s.Task
	cwdArg := shellArg(s.CWD)

	if s.Progress == nil || s.Progress.PlanID == "" {
		return deriveImplement(base, s)
	}
	if s.Progress.Status == "plan-target-mismatch" || s.Progress.Status == "excluded" || slices.Contains(s.Progress.Pending, "unassigned-member") {
		return deriveReviewGate(base, s, s.Progress.Status)
	}
	if len(s.Progress.RebindCycles) > 0 || len(s.Progress.NextActions) > 0 || hasWithdrawalPending(s.Progress.Pending) {
		return deriveReviewRecovery(base, s)
	}
	if s.Plan == nil {
		return deriveReviewGate(base, s, "review plan missing for "+s.Progress.PlanID)
	}
	if s.BatchView != nil {
		return deriveUnclosedBatch(base, s, *s.BatchView)
	}
	if unclosed := firstUnclosedBatch(*s.Plan, *s.Progress); unclosed != "" {
		return deriveReviewGate(base, s, "unclosed batch "+unclosed+" could not be inspected")
	}
	if !s.Plan.Sealed || slices.Contains(s.Progress.Pending, "unsealed-plan") {
		base.Phase = "seal"
		base.Commands = []string{
			"kander review extend-plan " + cwdArg + " <absolute-extension.json>",
			"kander review extend-plan --schema",
		}
		base.Read = readPtr(readReviewBatches)
		base.Step = fmt.Sprintf(
			"All review batches in plan %s for card %s are closed, but the plan is unsealed. If no further commits or contract changes are expected, seal it with kander review extend-plan (JSON with plan_id %q and seal: true); otherwise append the next review batch. Replace <absolute-extension.json> with the JSON file path.",
			s.Plan.PlanID, task.TaskID, s.Plan.PlanID,
		)
		return base
	}
	if s.Progress.Status != "closed" {
		return deriveReviewGate(base, s, "review progress status "+s.Progress.Status)
	}
	if isNoDeliveryPlan(s.Plan.Batches) {
		return deriveWorkingNoDeliveryComplete(base, s)
	}
	commit := closedDeliveryCommit(s.Plan)
	if s.Remote != "" {
		base.Phase = "deliver"
		base.Commands = []string{"kander deliver " + task.TaskID + " --decision <reference>"}
		base.Step = fmt.Sprintf(
			"Review plan %s is closed and sealed at %s. Verify integration authorization and any pause, acceptance, or PR gate first; then run kander deliver (replace <reference> with the user or leader authorization reference). Never rebase or amend the task branch after sealing.",
			s.Plan.PlanID, commit,
		)
		return base
	}
	return deriveUnregisteredDelivery(base, s, commit, false)
}

func deriveImplement(base Result, s Snapshot) Result {
	task := s.Task
	cwdArg := shellArg(s.CWD)
	baseArg := "<base-commit>"
	if api.CommitSHA(s.GitMergeBase) {
		baseArg = s.GitMergeBase
	}
	base.Phase = "implement"
	base.Commands = []string{
		"kander check delivery --base " + baseArg + " --commit HEAD --json",
		"kander review --task " + task.TaskID + " " + cwdArg + " " + baseArg + " HEAD PMQA <task-goal|absolute-spec-path>",
		"kander review skip " + cwdArg + " " + task.TaskID + " --reason <reason>",
	}
	if prereqs := cardPrerequisites(task.Text); len(prereqs) > 0 {
		base.Read = readPtr(readPrerequisites)
		base.Step = fmt.Sprintf(
			"Card %s has no review plan yet and lists PREREQUISITES (%s). First verify every prerequisite is done and contained in %s per KANDER-TASK-GROUP-RULES.md; if unmet, stop and report. Otherwise implement, verify, run kander check delivery, decide review roles per KANDER-REVIEW-RULES.md \"Review Stages\", and run kander review (replace <task-goal|absolute-spec-path>) or kander review skip (replace <reason>) if no role applies.",
			task.TaskID, strings.Join(prereqs, ", "), s.TargetBranch,
		)
		return base
	}
	base.Read = readPtr(readReviewStages)
	base.Step = fmt.Sprintf(
		"Card %s has no review plan yet. Implement the contract in this worktree, verify your changes, and run kander check delivery (replace <base-commit> if shown with the merge-base with %s). Then check applicable roles in KANDER-REVIEW-RULES.md \"Review Stages\": run kander review (creating an unsealed plan first if needed, replace <task-goal|absolute-spec-path>) or run kander review skip (replace <reason>) when no review role applies (snippets/review-not-applicable.md \"Standalone Cards\").",
		task.TaskID, s.TargetBranch,
	)
	return base
}

func deriveReviewRecovery(base Result, s Snapshot) Result {
	task := s.Task
	cwdArg := shellArg(s.CWD)
	base.Phase = "review-recovery"
	if len(s.Progress.RebindCycles) > 0 {
		base.Commands = []string{
			"kander review extend-plan " + cwdArg + " <absolute-extension.json>",
			"kander review extend-plan --schema",
		}
		base.Read = readPtr(readReviewRecoveryCycle)
		base.Step = fmt.Sprintf(
			"Execution cycle changed for card %s (plan %s). Rebind the plan with kander review extend-plan using rebind_cycles (replace <absolute-extension.json> with the JSON file path) per snippets/review-recovery.md.",
			task.TaskID, s.Progress.PlanID,
		)
		return base
	}
	if len(s.Progress.NextActions) > 0 {
		act := s.Progress.NextActions[0]
		switch act.Action {
		case "append-cycle-batch":
			base.Commands = []string{
				"kander review extend-plan " + cwdArg + " <absolute-extension.json>",
				"kander review extend-plan --schema",
			}
			base.Read = readPtr(readReviewRecoveryCycle)
			base.Step = fmt.Sprintf(
				"Review progress lists next action append-cycle-batch for card %s (plan %s). Append a new cycle batch with kander review extend-plan (omit seal or set seal: false; replace <absolute-extension.json>) per snippets/review-recovery.md.",
				task.TaskID, s.Progress.PlanID,
			)
		case "append-required-batch":
			base.Commands = []string{
				"kander review extend-plan " + cwdArg + " <absolute-extension.json>",
				"kander review extend-plan --schema",
			}
			base.Read = readPtr(readReviewRecoveryDropped)
			base.Step = fmt.Sprintf(
				"Review progress lists next action append-required-batch for role %s on card %s (plan %s). Append a batch covering the owed role with kander review extend-plan (replace <absolute-extension.json>) per snippets/review-recovery.md.",
				act.Role, task.TaskID, s.Progress.PlanID,
			)
		case "supersede-duplicate-runs":
			base.Commands = []string{
				"kander review abandon " + cwdArg + " <absolute-abandon.json>",
				"kander review close " + cwdArg + " <absolute-close-request.json>",
			}
			base.Read = readPtr(readReviewRecoveryParallel)
			base.Step = fmt.Sprintf(
				"Batch %s has parallel successful heads for role %s (%s). Retire the duplicate run with kander review abandon or declare superseded_runs in kander review close (replace the JSON file paths) per snippets/review-recovery.md.",
				act.BatchID, act.Role, strings.Join(act.RunIDs, ", "),
			)
		case "rerun-current-cycle":
			batchBase, batchCommit := batchRange(s.Plan, act.BatchID)
			base.Commands = []string{
				fmt.Sprintf("kander review --task %s --batch-id %s %s %s %s %s <task-goal|absolute-spec-path>", task.TaskID, act.BatchID, cwdArg, batchBase, batchCommit, act.Role),
			}
			base.Read = readPtr(readReviewRecoveryCycle)
			base.Step = fmt.Sprintf(
				"Batch %s requires rerunning role %s on the current execution cycle for card %s (stale runs: %s). Run kander review with --batch-id %s (replace <task-goal|absolute-spec-path> with the frozen task-context path) per snippets/review-recovery.md.",
				act.BatchID, act.Role, task.TaskID, strings.Join(act.RunIDs, ", "), act.BatchID,
			)
		default:
			base.Commands = []string{"kander review progress " + cwdArg + " " + task.TaskID}
			base.Read = readPtr(readReviewRecoveryCycle)
			base.Step = fmt.Sprintf(
				"Review progress for card %s lists next action %s (batch %s). Inspect review progress and follow snippets/review-recovery.md.",
				task.TaskID, act.Action, act.BatchID,
			)
		}
		return base
	}
	base.Commands = []string{
		fmt.Sprintf("kander review disposition %s <absolute-author-record.json> %d", cwdArg, task.Revision),
	}
	base.Read = readPtr(readReviewRecoveryMembers)
	base.Step = fmt.Sprintf(
		"Review progress for card %s lists pending finding withdrawals. Record the required dispositions (replace <absolute-author-record.json>) per snippets/review-recovery.md.",
		task.TaskID,
	)
	return base
}

func deriveUnclosedBatch(base Result, s Snapshot, view board.ReviewBatchView) Result {
	task := s.Task
	cwdArg := shellArg(s.CWD)
	batch := view.Batch
	requiredRoles := requiredBatchRoles(batch.Requirements)

	var pendingInterpret []string
	for _, rv := range view.Runs {
		if rv.FindingsStatus == "pending" {
			pendingInterpret = append(pendingInterpret, rv.Run.RunID)
		}
	}
	if len(pendingInterpret) > 0 {
		slices.Sort(pendingInterpret)
		base.Phase = "fix-round"
		base.Commands = []string{
			"kander review interpret " + cwdArg + " <absolute-interpretation.json>",
			"kander review interpret --schema",
		}
		base.Read = readPtr(readFixRound)
		base.Step = fmt.Sprintf(
			"Batch %s has review run(s) awaiting interpretation (%s). Record receiver findings with kander review interpret (replace <absolute-interpretation.json>; see snippets/review-recovery.md \"Interpreting a Readable Report\" for schema rules), then run kander next %s.",
			batch.BatchID, strings.Join(pendingInterpret, ", "), task.TaskID,
		)
		return base
	}

	var missingRoles []string
	for _, role := range requiredRoles {
		hasOK := false
		for _, rv := range view.Runs {
			if rv.Run.Role == role && rv.Run.ExecutionStatus == "ok" {
				hasOK = true
				break
			}
		}
		if !hasOK {
			missingRoles = append(missingRoles, role)
		}
	}
	if len(missingRoles) > 0 {
		base.Phase = "review-run"
		cmds := make([]string, 0, len(missingRoles))
		for _, role := range missingRoles {
			cmds = append(cmds, fmt.Sprintf(
				"kander review --task %s --batch-id %s %s %s %s %s <task-goal|absolute-spec-path>",
				task.TaskID, batch.BatchID, cwdArg, batch.Base, batch.TargetCommit, role,
			))
		}
		base.Commands = cmds
		base.Read = readPtr(readReviewRun)
		base.Step = fmt.Sprintf(
			"Batch %s needs a successful review run for required role(s): %s over %s..%s. Run kander review with --batch-id %s (replace <task-goal|absolute-spec-path>; reuse the frozen reviews/<first-run-id>/task-context.md when another run already published in this batch).",
			batch.BatchID, strings.Join(missingRoles, ", "), batch.Base, batch.TargetCommit, batch.BatchID,
		)
		return base
	}

	findingsState := inspectBatchFindings(view, requiredRoles)
	if findingsState.needsAssign || findingsState.needsDisposition || findingsState.needsRereview {
		base.Phase = "fix-round"
		var cmds []string
		if findingsState.needsAssign {
			cmds = append(cmds, "kander review assign "+cwdArg+" <absolute-assignment.json>")
		}
		if findingsState.needsDisposition {
			cmds = append(cmds, fmt.Sprintf("kander review disposition %s <absolute-author-record.json> %d", cwdArg, task.Revision))
		}
		if findingsState.needsRereview {
			for _, rr := range findingsState.rereviews {
				cmds = append(cmds, fmt.Sprintf(
					"kander review --task %s --batch-id %s --previous-run-id %s %s %s HEAD %s <frozen-task-context-path> [review-context] %s",
					task.TaskID, batch.BatchID, rr.runID, cwdArg, batch.Base, rr.role, rr.reviewedCommit,
				))
			}
		}
		base.Commands = cmds
		base.Read = readPtr(readFixRound)
		base.Step = fmt.Sprintf(
			"Batch %s has findings requiring action (%s). Verify each finding, assign and dispose all findings, fix must-fix items on the task branch, and rerun any role needing incremental re-review (replace JSON/context placeholders) per snippets/fix-round.md.",
			batch.BatchID, strings.Join(findingsState.reasons, "; "),
		)
		return base
	}

	if canReviewFinish(view, requiredRoles) {
		base.Phase = "review-finish"
		cmd := "kander review finish " + cwdArg + " " + batch.BatchID
		for _, role := range requiredRoles {
			cmd += " --basis " + role + "=<judgment>"
		}
		base.Commands = []string{cmd}
		if len(requiredRoles) > 0 {
			base.Step = fmt.Sprintf(
				"All required review roles (%s) for batch %s have satisfied conclusions. Close the batch with kander review finish (replace each <judgment> with a concise basis). If kander review finish refuses, close with kander review close per snippets/review-batches.md.",
				strings.Join(requiredRoles, ", "), batch.BatchID,
			)
		} else {
			base.Step = fmt.Sprintf(
				"All review requirements for batch %s are satisfied. Close the batch with kander review finish. If kander review finish refuses, close with kander review close per snippets/review-batches.md.",
				batch.BatchID,
			)
		}
		return base
	}

	base.Phase = "review-close"
	cmds := []string{}
	if findingsState.hasMechanicalFix {
		cmds = append(cmds, "kander review advance "+cwdArg+" <absolute-advance-request.json>")
	}
	cmds = append(cmds,
		"kander review close "+cwdArg+" <absolute-close-request.json>",
		"kander review close --schema",
	)
	base.Commands = cmds
	base.Read = readPtr(readReviewContract)
	base.Step = fmt.Sprintf(
		"Batch %s has conclusions for all required roles, but requires explicit closure fields (failed runs, mechanical fixes, or superseded runs) that kander review finish does not synthesize. Close with kander review close (and kander review advance first if advancing a mechanical fix target; replace JSON paths) per snippets/review-batches.md \"Controlled Plans, Author Dispositions, and Batch Closure\".",
		batch.BatchID,
	)
	return base
}

func deriveWorkingNoDeliveryComplete(base Result, s Snapshot) Result {
	task := s.Task
	base.Phase = "complete"
	base.Commands = completionCommands(task, true, true)
	base.Read = readPtr(readReporting)
	base.Step = fmt.Sprintf(
		"Review plan %s for card %s is closed and sealed with no Git delivery commit. Do not move into review/: tick met acceptance criteria, write %s via kander update (replace <UTF8-input>), record residuals (--none or --file <JSON>), move to done, and run kander check.",
		s.Plan.PlanID, task.TaskID, completionDocName(task.Text),
	)
	return base
}

func deriveUnregisteredDelivery(base Result, s Snapshot, commit string, inReview bool) Result {
	task := s.Task
	ref := s.GitCheckRef
	if ref == "" {
		ref = s.TargetBranch
	}
	if !s.GitContained {
		base.Phase = "integrate-manual"
		mbArg := "<merge-base>"
		if api.CommitSHA(s.GitMergeBase) {
			mbArg = s.GitMergeBase
		}
		base.Commands = []string{
			fmt.Sprintf("kander check delivery --base %s --commit %s --json", mbArg, commit),
		}
		base.Read = readPtr(readGitIntegrate)
		where := "Keep the card in working/ (do not move into review/)"
		if inReview {
			where = "Keep the card in review/"
		}
		base.Step = fmt.Sprintf(
			"Project has no registered Git repository, so kander deliver does not apply. Based on local ref %s (checked read-only without fetch), %s is not yet contained in %s. %s, run the pre-integration kander check delivery command, then integrate via snippets/git-integrate.md (which re-checks the candidate with kander check delivery --base <observed target tip> --commit <candidate>). If the user requested local-only integration (KANDER-GIT-RULES.md \"Branches and Worktrees\"), judge containment against local %s yourself because kander next cannot observe that instruction.",
			ref, commit, ref, where, s.TargetBranch,
		)
		return base
	}
	base.Phase = "complete"
	base.Commands = completionCommands(task, true, true)
	base.Read = readPtr(readGitCleanup)
	fromCol := "working/"
	if inReview {
		fromCol = "review/"
	}
	base.Step = fmt.Sprintf(
		"Based on local ref %s (checked read-only without fetch), %s is contained in %s. Complete applicable cleanup per snippets/git-integrate.md \"Cleanup Preconditions\", write delivery evidence (kander check delivery result, final commit %s, containment confirmation) into IMPLEMENTATION, tick met acceptance criteria, write %s via kander update, run kander residual record (--none or --file <JSON>), and finish from %s with kander move done and kander check.",
		ref, commit, ref, commit, completionDocName(task.Text), fromCol,
	)
	return base
}

func deriveReview(base Result, s Snapshot) Result {
	task := s.Task
	if s.Remote == "" {
		if s.Plan != nil && s.Progress != nil && s.Progress.Status == "closed" && s.Plan.Sealed && isNoDeliveryPlan(s.Plan.Batches) {
			return deriveWorkingNoDeliveryComplete(base, s)
		}
		commit := closedDeliveryCommit(s.Plan)
		if !api.CommitSHA(commit) {
			return deriveReviewGate(base, s, "sealed review plan with delivery commit not found")
		}
		return deriveUnregisteredDelivery(base, s, commit, true)
	}
	if !s.IntegrationDone {
		base.Phase = "deliver"
		base.Commands = []string{"kander deliver " + task.TaskID + " --decision <reference>"}
		base.Read = readPtr(readDeliverRejections)
		base.Step = fmt.Sprintf(
			"Card %s is in review/, but final integration for claim generation %d is not complete on the server. Rerun kander deliver with the same --decision <reference> to resume from the first unfinished step; if kander deliver refuses, follow snippets/commands/deliver.md \"Rejections\".",
			task.TaskID, task.Claim.Generation,
		)
		return base
	}

	docReady := completionDocReady(s)
	hasResiduals := s.RecordedResiduals > 0

	if docReady && hasResiduals {
		base.Phase = "done"
		base.Commands = []string{
			"kander move " + task.TaskID + " done --result completed",
			"kander check " + task.TaskID,
		}
		base.Step = fmt.Sprintf(
			"Integration, %s, and residual completion record are all in place for card %s. Confirm met acceptance criteria are ticked, then move the card to done/ and run kander check.",
			completionDocName(task.Text), task.TaskID,
		)
		return base
	}

	base.Phase = "complete"
	base.Read = readPtr(readResidualSyntax)
	if !docReady {
		base.Commands = completionCommands(task, !hasResiduals, false)
		if hasResiduals {
			base.Step = fmt.Sprintf(
				"Integration and residual record are in place for card %s, but %s is missing or still contains placeholders. Tick met acceptance criteria and write %s via kander update (replace <UTF8-input>), then run kander next %s.",
				task.TaskID, completionDocName(task.Text), completionDocName(task.Text), task.TaskID,
			)
		} else {
			base.Step = fmt.Sprintf(
				"Integration is complete for card %s, but %s and the residual completion record are still pending. Tick met acceptance criteria, write %s via kander update (replace <UTF8-input>), and run kander residual record (--none or --file <JSON>), then run kander next %s.",
				task.TaskID, completionDocName(task.Text), completionDocName(task.Text), task.TaskID,
			)
		}
		return base
	}

	base.Commands = []string{
		"kander residual record " + task.TaskID + " --none",
		"kander move " + task.TaskID + " done --result completed",
		"kander check " + task.TaskID,
	}
	base.Step = fmt.Sprintf(
		"Integration and %s are in place for card %s, and no residual items are listed (the read-only residual list cannot distinguish an unrecorded completion record from --none). If you have not recorded residuals yet, run kander residual record (--none or --file <JSON>) first; otherwise move to done/ and run kander check.",
		completionDocName(task.Text), task.TaskID,
	)
	return base
}

type roleRereview struct {
	role           string
	runID          string
	reviewedCommit string
}

type batchFindingsSummary struct {
	needsAssign      bool
	needsDisposition bool
	needsRereview    bool
	hasMechanicalFix bool
	reasons          []string
	rereviews        []roleRereview
}

func inspectBatchFindings(view board.ReviewBatchView, requiredRoles []string) batchFindingsSummary {
	var out batchFindingsSummary
	headsByRole := roleChainHeads(view)

	for _, rv := range view.Runs {
		if rv.Run.ExecutionStatus != "ok" || rv.Findings == nil {
			continue
		}
		allFindings := append(slices.Clone(rv.Findings.Findings), rv.Findings.NonBlocking...)
		if len(allFindings) == 0 {
			continue
		}
		assigned := map[string]bool{}
		if rv.Assignment != nil {
			for findingID, tasks := range rv.Assignment.Items {
				if len(tasks) > 0 {
					assigned[findingID] = true
				}
			}
		}
		latest := latestDispositionsByFinding(rv.Records)
		isHead := slices.Contains(headsByRole[rv.Run.Role], rv.Run.RunID)
		roleNeededRereview := false

		for _, f := range allFindings {
			if !assigned[f.ID] {
				out.needsAssign = true
				out.reasons = append(out.reasons, rv.Run.RunID+"/"+f.ID+" unassigned")
				continue
			}
			d, hasDisp := latest[f.ID]
			if !hasDisp {
				out.needsDisposition = true
				out.reasons = append(out.reasons, rv.Run.RunID+"/"+f.ID+" undisposed")
				continue
			}
			if !isMustFixTier(f.Tier) {
				continue
			}
			switch d.Status {
			case "confirmed", "unverifiable":
				out.needsDisposition = true
				out.reasons = append(out.reasons, rv.Run.RunID+"/"+f.ID+" unresolved ("+d.Status+")")
			case "fixed":
				if d.FixCommit == rv.Run.Commit {
					out.needsDisposition = true
					out.reasons = append(out.reasons, rv.Run.RunID+"/"+f.ID+" fix_commit equals reviewed commit")
				} else if isHead && d.Mechanical == "" && slices.Contains(requiredRoles, rv.Run.Role) {
					out.needsRereview = true
					roleNeededRereview = true
					out.reasons = append(out.reasons, rv.Run.RunID+"/"+f.ID+" fixed on conclusion run needs re-review")
				} else if isHead && d.Mechanical != "" {
					out.hasMechanicalFix = true
				}
			}
		}
		if roleNeededRereview {
			out.rereviews = append(out.rereviews, roleRereview{
				role:           rv.Run.Role,
				runID:          rv.Run.RunID,
				reviewedCommit: rv.Run.Commit,
			})
		}
	}
	if len(out.reasons) > 4 {
		rest := len(out.reasons) - 4
		out.reasons = append(out.reasons[:4], fmt.Sprintf("+%d more", rest))
	}
	return out
}

func canReviewFinish(view board.ReviewBatchView, requiredRoles []string) bool {
	if len(view.Batch.TaskIDs) != 1 {
		return false
	}
	runsByID := make(map[string]board.ReviewRunView, len(view.Runs))
	referenced := make(map[string]bool, len(view.Runs))
	for _, rv := range view.Runs {
		if rv.Run.ExecutionStatus != "ok" || rv.FindingsStatus == "pending" {
			return false
		}
		runsByID[rv.Run.RunID] = rv
		if rv.Run.PreviousRunID != "" {
			referenced[rv.Run.PreviousRunID] = true
		}
	}
	roles := make(map[string]board.ReviewRoleConclusion, len(requiredRoles))
	for _, role := range requiredRoles {
		if role != "PMQA" && role != "Security" {
			return false
		}
		var okRuns []board.ReviewRunView
		var heads []board.ReviewRunView
		for _, rv := range view.Runs {
			if rv.Run.Role != role {
				continue
			}
			okRuns = append(okRuns, rv)
			if !referenced[rv.Run.RunID] {
				heads = append(heads, rv)
			}
		}
		if len(heads) != 1 {
			return false
		}
		head := heads[0]
		chain := map[string]bool{}
		cur := head.Run
		for {
			if chain[cur.RunID] {
				return false
			}
			chain[cur.RunID] = true
			if cur.PreviousRunID == "" {
				break
			}
			prev, ok := runsByID[cur.PreviousRunID]
			if !ok {
				return false
			}
			cur = prev.Run
		}
		for _, rv := range okRuns {
			if !chain[rv.Run.RunID] {
				return false
			}
		}
		roles[role] = board.ReviewRoleConclusion{
			RunID:    head.Run.RunID,
			PassedAt: head.Run.Commit,
			Basis:    "verified",
		}
	}
	req := board.ReviewCloseRequest{
		BatchID:          view.Batch.BatchID,
		ExpectedRevision: view.Batch.Revision,
		ViewHash:         board.ReviewViewDigest(view),
		Author:           "executor",
		Roles:            roles,
		ResolvedFailures: map[string]string{},
		Opinions:         []board.ReviewOpinion{},
	}
	_, _, err := board.ReviewClosureEdges(view, req)
	return err == nil
}

func roleChainHeads(view board.ReviewBatchView) map[string][]string {
	referenced := map[string]bool{}
	for _, rv := range view.Runs {
		if rv.Run.ExecutionStatus == "ok" && rv.Run.PreviousRunID != "" {
			referenced[rv.Run.PreviousRunID] = true
		}
	}
	heads := map[string][]string{}
	for _, rv := range view.Runs {
		if rv.Run.ExecutionStatus == "ok" && !referenced[rv.Run.RunID] {
			heads[rv.Run.Role] = append(heads[rv.Run.Role], rv.Run.RunID)
		}
	}
	return heads
}

func latestDispositionsByFinding(records []board.ReviewDisposition) map[string]board.ReviewDisposition {
	superseded := map[string]bool{}
	for _, r := range records {
		if r.PreviousRecordID != "" {
			superseded[r.PreviousRecordID] = true
		}
	}
	out := map[string]board.ReviewDisposition{}
	for _, r := range records {
		if !superseded[r.RecordID] {
			out[r.FindingID] = r
		}
	}
	return out
}

func isMustFixTier(tier string) bool {
	return tier == "blocking" || tier == "high" || tier == "medium"
}

func requiredBatchRoles(reqs map[string]string) []string {
	var roles []string
	for _, role := range slices.Sorted(maps.Keys(reqs)) {
		if reqs[role] == "required" {
			roles = append(roles, role)
		}
	}
	return roles
}

func batchRange(plan *board.ReviewPlan, batchID string) (string, string) {
	if plan != nil {
		for _, b := range plan.Batches {
			if b.BatchID == batchID {
				return b.Base, b.TargetCommit
			}
		}
	}
	return "<base-commit>", "<commit>"
}

func completionDocName(cardText string) string {
	size, err := board.CardTextSize(cardText)
	if err != nil {
		size = "large"
	}
	if board.UsesReport(size, cardText) {
		return "report.md"
	}
	return "SUMMARY"
}

func completionDocReady(s Snapshot) bool {
	size, err := board.CardTextSize(s.Task.Text)
	if err != nil {
		size = "large"
	}
	if board.UsesReport(size, s.Task.Text) {
		return s.ReportExists && strings.TrimSpace(s.ReportText) != "" && !board.ContainsPlaceholder(s.ReportText)
	}
	summary, ok := board.SectionBody(s.Task.Text, board.SectionSummary)
	return ok && strings.TrimSpace(summary) != "" && !board.ContainsPlaceholder(summary)
}

func completionCommands(task api.Task, includeResidual, includeMoveDone bool) []string {
	size, err := board.CardTextSize(task.Text)
	if err != nil {
		size = "large"
	}
	cmds := []string{
		fmt.Sprintf("kander update %s --document spec.md --file <UTF8-input> --expect-revision %d", task.TaskID, task.Revision),
	}
	if board.UsesReport(size, task.Text) {
		cmds = append(cmds, fmt.Sprintf("kander update %s --document report.md --file <UTF8-input> --expect-revision <next-revision>", task.TaskID))
	}
	if includeResidual {
		cmds = append(cmds, "kander residual record "+task.TaskID+" --none")
	}
	if includeMoveDone {
		cmds = append(cmds,
			"kander move "+task.TaskID+" done --result completed",
			"kander check "+task.TaskID,
		)
	}
	return cmds
}

func cardPrerequisites(text string) []string {
	discussion, ok := board.SectionBody(text, board.SectionDiscussion)
	if !ok {
		return nil
	}
	lines := strings.Split(discussion, "\n")
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if !board.HasMarkerPrefix(trimmed, board.MarkerPrerequisites) {
			continue
		}
		_, rest, found := strings.Cut(trimmed, ":")
		if !found {
			continue
		}
		val := strings.TrimSpace(rest)
		if val == "" || strings.EqualFold(val, "N/A") {
			return nil
		}
		var out []string
		for part := range strings.SplitSeq(val, ",") {
			if item := strings.TrimSpace(part); item != "" {
				out = append(out, item)
			}
		}
		return out
	}
	return nil
}

func shellArg(value string) string {
	if value == "" {
		return "<absolute-CWD>"
	}
	if strings.ContainsAny(value, " \t\n\r\"'") {
		return strconv.Quote(value)
	}
	return value
}

func compactReason(reason string) string {
	reason = strings.Join(strings.Fields(strings.TrimSpace(reason)), " ")
	if len(reason) > 240 {
		return reason[:237] + "..."
	}
	return reason
}

func boundStep(step string) string {
	if len(step) <= MaxStepBytes {
		return step
	}
	cut := MaxStepBytes - 3
	for cut > 0 && (step[cut]&0xC0) == 0x80 {
		cut--
	}
	return step[:cut] + "..."
}
