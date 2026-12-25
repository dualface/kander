package next

import (
	"fmt"
	"slices"
	"strings"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/config"
)

var (
	readClaimMissing           = ReadTarget{File: "snippets/failure-recovery.md", Section: "Failure Recovery"}
	readTermination            = ReadTarget{File: "snippets/failure-recovery.md", Section: "Termination and Cleanup"}
	readCardContent            = ReadTarget{File: "snippets/card-content.md", Section: "Post-Creation Self-Review"}
	readIntake                 = ReadTarget{File: "KANDER-TASK-INTAKE-RULES.md", Section: "Creation and Confirmation"}
	readMovePreconditions      = ReadTarget{File: "snippets/commands/move.md", Section: "Preconditions"}
	readReviewStages           = ReadTarget{File: "KANDER-REVIEW-RULES.md", Section: "Review Stages"}
	readPrerequisites          = ReadTarget{File: "snippets/execute-single.md", Section: "Dependencies Between Task Cards"}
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
	readScheduledCreate        = ReadTarget{File: "snippets/scheduled-execution.md", Section: "Create and Start Authorization"}
	readScheduledCheckout      = ReadTarget{File: "snippets/scheduled-execution.md", Section: "Supervised Checkout"}
	readScheduledRecovery      = ReadTarget{File: "snippets/scheduled-execution.md", Section: "Chain Report, Takeover, and Recovery"}
	readLegacyGroupConversion  = ReadTarget{File: config.LegacyGroupConversionGuideRelPath, Section: "Converting Unfinished Legacy Task Groups"}
)

func AllReadTargets() []ReadTarget {
	return []ReadTarget{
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
		readScheduledCreate,
		readScheduledCheckout,
		readScheduledRecovery,
		readLegacyGroupConversion,
	}
}

func readPtr(t ReadTarget) *ReadTarget {
	v := t
	return &v
}

func nonEmptyCommands(actions ...string) []string {
	var out []string
	for _, a := range actions {
		if trimmed := strings.TrimSpace(a); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	if out == nil {
		return []string{}
	}
	return out
}

func Derive(s Snapshot) Result {
	res := deriveRaw(s)
	task := s.Task
	if f := task.Flow; f != nil && !board.IsLegacyGroupCard(task.Text) {
		switch {
		case task.State == "done" && f.Finish == "complete":
			res.Commands = nonEmptyCommands(f.Action)
		case task.State == "handed_off" || f.Finish != "":
			res.Phase = "handed-off"
			res.Read = readPtr(readScheduledRecovery)
			if f.Finish != "" {
				res.Phase = "handoff-finish"
			}
			res.Commands = nonEmptyCommands(f.Action)
			parts := []string{}
			if f.Outcome != "" {
				parts = append(parts, "Chain outcome "+f.Outcome+".")
			}
			if f.Finish != "" {
				parts = append(parts, "Cleanup "+f.Finish+".")
			}
			if f.Reason != "" {
				parts = append(parts, f.Reason)
			}
			if f.Finish == "complete" {
				parts = append(parts, "Cleanup is complete; read the durable chain report if needed.")
			} else {
				parts = append(parts, "Preserve the checkout until the original host confirms cleanup.")
			}
			res.Step = strings.Join(parts, " ")
		case (task.State == "todo" || task.State == "backlog") && (f.Status == board.AuthorizationStatusActive || f.Role != board.HandoffRoleStandalone):
			res.Phase = "schedule"
			res.Read = readPtr(readScheduledCreate)
			res.Commands = nonEmptyCommands(f.Action)
			parts := []string{}
			if f.Status != "" && f.Host != "" {
				parts = append(parts, fmt.Sprintf("Check authorization %s on %s.", f.Status, f.Host))
			} else if f.Status != "" {
				parts = append(parts, fmt.Sprintf("Check authorization %s.", f.Status))
			}
			if f.Reason != "" {
				parts = append(parts, fmt.Sprintf("Current gate: %s.", f.Reason))
			}
			parts = append(parts, "Preview all unstarted chain members together and obtain explicit user or authorized leader confirmation before granting any start.")
			res.Step = strings.Join(parts, " ")
		case (task.State == "working" || task.State == "review") && (strings.HasPrefix(f.Action, "kander start recover ") || f.Role != board.HandoffRoleStandalone && strings.HasPrefix(f.Action, "kander start status ") && f.Reason != ""):
			res = Result{TaskID: task.TaskID, State: task.State, Phase: "handoff-recovery", Commands: nonEmptyCommands(f.Action), Read: readPtr(readScheduledRecovery), Step: "Recover on the original host after verifying writer shutdown. " + f.Reason}
		case task.State == "working" && f.Next != "" && task.Claim != nil && api.ClaimStands(task.Claim.Status):
			res = Result{TaskID: task.TaskID, State: task.State, Phase: "handoff-stage", Read: readPtr(readScheduledCheckout), Step: "Implement, verify and commit this stage for " + f.Next + ". Leave the shared checkout clean. Write JSON with acceptance, known_issues and interfaces to KANDER_HANDOFF_STAGE and exit successfully. The host submits after every writer exits. Skip delivery, review and move done."}
		}
	}
	if s.Task.HandoffBase != "" && res.Phase == "implement" {
		res.Read = readPtr(readScheduledCheckout)
		res.Step = fmt.Sprintf("Use the %s review policy for the whole chain from %s. Verify every contract and publish handoff/<HEAD>.json with per-criterion evidence. Fix all stages here and request independent incremental review on this tail only. %s", s.Task.HandoffReviewSize, s.Task.HandoffBase, res.Step)
	}
	if s.Task.HandoffBase != "" && (s.Task.State == "working" || s.Task.State == "review") {
		switch res.Phase {
		case "deliver":
			res.Commands = nil
			res.Read = readPtr(readScheduledCheckout)
			res.Step = "Record acceptance, the final summary and residuals. Exit successfully for the shared host to verify and deliver the reviewed HEAD. If the target moved, verify the candidate before recovery. Keep the checkout and evidence refs."
		case "complete", "done":
			res.Commands = completionCommands(s.Task, s.RecordedResiduals == 0, false)
			res.Read = readPtr(readScheduledCheckout)
			res.Step = "Record acceptance, summary or report and residuals on the tail. Have the shared host confirm the closed review and clean HEAD against every handoff and the integration receipt, or confirm an unchanged chain. Exit successfully for supervised completion. Keep all execution records and worktrees for dismissal."
		}
	}
	if res.Commands == nil {
		res.Commands = []string{}
	}
	res.Step = boundStep(res.Step)
	return res
}

func deriveRaw(s Snapshot) Result {
	task := s.Task
	base := Result{TaskID: task.TaskID, State: task.State, Commands: []string{}}

	if board.IsLegacyGroupCard(task.Text) {
		if task.State == "done" || task.State == "archived" || task.State == "trash" {
			base.Phase = "history"
			base.Step = "This legacy group card is read-only."
			return base
		}
		base.Phase = "convert"
		groupIDs := board.LegacyGroupIDsOf(task.Text)
		if len(groupIDs) == 0 {
			groupIDs = []string{task.TaskID}
		}
		base.Step = config.LegacyGroupConversionPrompt("", s.ProjectName, groupIDs)
		base.Read = readPtr(readLegacyGroupConversion)
		return base
	}

	switch task.State {
	case "backlog":
		return deriveBacklog(base, task)
	case "todo":
		return deriveTodo(base, task)
	case "handed_off":
		base.Phase = "handed-off"
		if outcome := task.HandoffOutcome; outcome != "" && outcome != "pending" {
			base.Step = fmt.Sprintf("The chain outcome is %s. Preserve this handoff and its workspace for host wrap-up.", outcome)
			return base
		}
		nextID := board.HandoffToFrom(task.Text)
		if nextID != "" {
			base.Step = fmt.Sprintf(
				"Card %s has handed off its worktree to successor %s. handed_off is not final delivery; wait for the chain tail to verify, review, and integrate the chain.",
				task.TaskID, nextID,
			)
		} else {
			base.Step = fmt.Sprintf(
				"Card %s is in handed_off/. handed_off is not final delivery; wait for the chain tail to complete.",
				task.TaskID,
			)
		}
		return base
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
		if task.HandoffBase == "" && len(s.Plan.TaskIDs) == 1 {
			base.Commands = []string{"kander review extend-plan --seal " + cwdArg + " " + s.Plan.PlanID}
			base.Step = fmt.Sprintf(
				"All review batches in plan %s for card %s are closed, but the plan is unsealed. If no further commits or contract changes are expected, seal it with kander review extend-plan --seal; otherwise append the next review batch per snippets/review-batches.md.",
				s.Plan.PlanID, task.TaskID,
			)
			return base
		}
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
	commit := closedDeliveryCommit(s.Plan)
	if isNoDeliveryPlan(s.Plan.Batches) || task.HandoffBase != "" && commit == task.HandoffBase {
		return deriveWorkingNoDeliveryComplete(base, s)
	}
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
	skipCmd := "kander review skip " + cwdArg + " " + task.TaskID + " --reason <reason>"
	skipBaseHint := ""
	if !s.HasRecordedBaseline && s.IsGitWorktree {
		if api.CommitSHA(s.GitMergeBase) {
			skipCmd += " --base " + s.GitMergeBase
		} else {
			skipCmd += " --base <full-base-SHA>"
			skipBaseHint = fmt.Sprintf(" (no start baseline is recorded; determine --base with git merge-base %s HEAD)", s.TargetBranch)
		}
	}
	openCmds := []string{openCommand(cwdArg, s)}
	openHow := "record them with kander review open: replace each requirement with required or \"N/A: <reason>\""
	if task.HandoffBase != "" {
		openCmds = []string{"kander review plan " + cwdArg + " <absolute-plan.json>", "kander review plan --schema"}
		openHow = "create an unsealed review plan with kander review plan (snippets/review-batches.md \"plan\")"
	}
	base.Phase = "implement"
	base.Commands = slices.Concat([]string{"kander check delivery --base " + baseArg + " --commit HEAD --json"}, openCmds, []string{skipCmd})
	if prereqs := cardPrerequisites(task.Text); len(prereqs) > 0 {
		base.Read = readPtr(readPrerequisites)
		base.Step = fmt.Sprintf(
			"Card %s has no review plan yet and lists PREREQUISITES (%s). First verify every prerequisite is done and contained in %s per snippets/execute-single.md; if unmet, stop and report. Otherwise implement, verify, run kander check delivery, and check KANDER-REVIEW-RULES.md \"Review Stages\": when a role needs a reviewer, %s, then rerun kander next %s for the first kander review command; when no role needs a reviewer, run kander review skip (replace <reason>)%s.",
			task.TaskID, strings.Join(prereqs, ", "), s.TargetBranch, openHow, task.TaskID, skipBaseHint,
		)
		return base
	}
	base.Read = readPtr(readReviewStages)
	base.Step = fmt.Sprintf(
		"Card %s has no review plan yet. Implement the contract in this worktree, verify your changes, and run kander check delivery (replace <base-commit> if shown with git merge-base %s HEAD). Then check applicable roles in KANDER-REVIEW-RULES.md \"Review Stages\": when any role needs a reviewer, %s, and rerun kander next %s to get the first kander review command; when no role needs a reviewer, run kander review skip (replace <reason>; snippets/review-not-applicable.md \"Standalone Cards\")%s.",
		task.TaskID, s.TargetBranch, openHow, task.TaskID, skipBaseHint,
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
				fmt.Sprintf("kander review --task %s --batch-id %s %s", task.TaskID, act.BatchID, reviewArguments(task, "--card-context", "<task-goal|absolute-spec-path>", cwdArg, batchBase, batchCommit, act.Role)),
			}
			base.Read = readPtr(readReviewRecoveryCycle)
			base.Step = fmt.Sprintf(
				"Batch %s requires rerunning role %s on the current execution cycle for card %s (stale runs: %s). Run kander review with --batch-id %s and the frozen task context (--card-context, or the frozen task-context path in place of <task-goal|absolute-spec-path>) per snippets/review-recovery.md.",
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
		if shortForms(task, batch) {
			for _, role := range missingRoles {
				base.Commands = append(base.Commands, fmt.Sprintf("kander review --task %s --batch-id %s --card-context %s %s %s %s", task.TaskID, batch.BatchID, cwdArg, batch.Base, batch.TargetCommit, role))
			}
			base.Read = readPtr(readReviewRun)
			base.Step = fmt.Sprintf(
				"Batch %s needs a successful review run for required role(s): %s over %s..%s. Run each command; Kander supplies the plan's requirements and the task context. Then rerun kander next %s.",
				batch.BatchID, strings.Join(missingRoles, ", "), batch.Base, batch.TargetCommit, task.TaskID,
			)
			return base
		}
		firstRun := len(view.Runs) == 0
		cmds := make([]string, 0, len(missingRoles)+1)
		for _, role := range missingRoles {
			if firstRun {
				cmds = append(cmds, fmt.Sprintf(
					"kander review --task %s --batch-id %s --requirements-file <absolute-requirements.json> %s %s %s %s <task-goal|absolute-spec-path>",
					task.TaskID, batch.BatchID, cwdArg, batch.Base, batch.TargetCommit, role,
				))
			} else {
				cmds = append(cmds, fmt.Sprintf(
					"kander review --task %s --batch-id %s %s %s %s %s <frozen-task-context-path>",
					task.TaskID, batch.BatchID, cwdArg, batch.Base, batch.TargetCommit, role,
				))
			}
		}
		if firstRun {
			cmds = append(cmds, "kander review --schema")
		}
		base.Commands = cmds
		base.Read = readPtr(readReviewRun)
		if firstRun {
			base.Step = fmt.Sprintf(
				"Batch %s needs its first review run for required role(s): %s over %s..%s. Pass --batch-id %s and --requirements-file matching the plan's batch requirements (see kander review --schema; replace <task-goal|absolute-spec-path>).",
				batch.BatchID, strings.Join(missingRoles, ", "), batch.Base, batch.TargetCommit, batch.BatchID,
			)
		} else {
			base.Step = fmt.Sprintf(
				"Batch %s needs a successful review run for required role(s): %s over %s..%s. Run kander review with --batch-id %s and pass the frozen reviews/<first-run-id>/task-context.md from the earlier published run in this batch.",
				batch.BatchID, strings.Join(missingRoles, ", "), batch.Base, batch.TargetCommit, batch.BatchID,
			)
		}
		return base
	}

	findingsState := inspectBatchFindings(view, requiredRoles)
	if shortForms(task, batch) && (len(findingsState.disposals) > 0 || findingsState.needsRereview) {
		return deriveShortFixRound(base, s, batch, findingsState)
	}
	if findingsState.needsAssign || findingsState.needsDisposition || findingsState.needsRereview {
		base.Phase = "fix-round"
		var cmds []string
		if findingsState.needsAssign {
			cmds = append(cmds, "kander review assign "+cwdArg+" <absolute-assignment.json>")
		}
		if findingsState.needsDisposition {
			cmds = append(cmds, fmt.Sprintf("kander review disposition %s <absolute-author-record.json> %d", cwdArg, task.Revision))
		}
		anyNeedsAdvance := false
		commitArg := "<full-HEAD-SHA>"
		if api.CommitSHA(s.GitHead) {
			commitArg = s.GitHead
		}
		if findingsState.needsRereview {
			for _, rr := range findingsState.rereviews {
				rrNeedsAdvance := s.GitHead == "" || s.GitHead != batch.TargetCommit || batch.TargetCommit == rr.reviewedCommit
				if rrNeedsAdvance {
					anyNeedsAdvance = true
					cmds = append(cmds, fmt.Sprintf(
						"kander review --task %s --batch-id %s --previous-run-id %s --advance-file <absolute-advance.json> %s %s %s %s <frozen-task-context-path> [review-context] %s",
						task.TaskID, batch.BatchID, rr.runID, cwdArg, batch.Base, commitArg, rr.role, rr.reviewedCommit,
					))
				} else {
					cmds = append(cmds, fmt.Sprintf(
						"kander review --task %s --batch-id %s --previous-run-id %s %s %s %s %s <frozen-task-context-path> [review-context] %s",
						task.TaskID, batch.BatchID, rr.runID, cwdArg, batch.Base, commitArg, rr.role, rr.reviewedCommit,
					))
				}
			}
			if anyNeedsAdvance {
				cmds = append(cmds, "kander review --schema")
			}
		}
		base.Commands = cmds
		base.Read = readPtr(readFixRound)
		advanceNote := ""
		if findingsState.needsRereview && anyNeedsAdvance {
			if api.CommitSHA(s.GitHead) {
				advanceNote = fmt.Sprintf(
					" Because HEAD (%s) differs from batch target %s, advance the batch target with --advance-file (previous_target: %s, target: %s, reason, deliveries; omit --advance-file if already advanced via kander review advance).",
					s.GitHead, batch.TargetCommit, batch.TargetCommit, s.GitHead,
				)
			} else {
				advanceNote = fmt.Sprintf(
					" Resolve the full commit SHA with git rev-parse HEAD and pass that full SHA both as <full-HEAD-SHA> and as target in --advance-file (previous_target: %s, target: <full-HEAD-SHA>, reason, deliveries; omit --advance-file if already advanced via kander review advance).",
					batch.TargetCommit,
				)
			}
		}
		base.Step = fmt.Sprintf(
			"Batch %s has findings requiring action (%s). Verify each finding, assign and dispose all findings, fix must-fix items on the task branch, and rerun any role needing incremental re-review (replace JSON/context placeholders) per snippets/fix-round.md.%s",
			batch.BatchID, strings.Join(findingsState.reasons, "; "), advanceNote,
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
			"No registered Git repo (kander deliver does not apply). Read-only check without fetch: %s is not in %s. %s, run kander check delivery, then integrate per snippets/git-integrate.md (re-checking with kander check delivery --base <observed target tip> --commit <candidate>). For guided direct integration, fast-forward or merge so %s stays in %s's ancestry. If history rewrite (patch-equal rebase, squash/rebase PR) or local-only integration (local %s) applies, verify the final SHA per snippets/git-integrate.md \"Cleanup Preconditions\", record delivery evidence in IMPLEMENTATION, and finish with update, residual record, and move done.",
			commit, ref, where, commit, ref, s.TargetBranch,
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
	if s.LocalSyncIncomplete {
		base.Phase = "deliver"
		base.Commands = []string{"kander deliver " + task.TaskID + " --decision <reference>"}
		base.Read = readPtr(readDeliverRejections)
		base.Step = fmt.Sprintf(
			"Card %s has a server integration receipt, but local branch %s does not yet contain the integrated commit (so local sync and applicable remote task-branch cleanup are unfinished). Resolve any dirty or blocked %s worktree obstruction and rerun kander deliver with the same --decision <reference> before moving the card to done/.",
			task.TaskID, s.TargetBranch, s.TargetBranch,
		)
		return base
	}

	docReady := completionDocReady(s)
	hasResiduals := s.RecordedResiduals > 0
	cleanupNote := deliverCleanupReminder(s)

	if docReady && hasResiduals {
		base.Phase = "done"
		base.Commands = []string{
			"kander move " + task.TaskID + " done --result completed",
			"kander check " + task.TaskID,
		}
		base.Step = fmt.Sprintf(
			"Integration, %s, and residual completion record are all in place for card %s. Confirm met acceptance criteria are ticked, then move the card to done/ and run kander check.%s",
			completionDocName(task.Text), task.TaskID, cleanupNote,
		)
		return base
	}

	base.Phase = "complete"
	base.Read = readPtr(readResidualSyntax)
	if !docReady {
		base.Commands = completionCommands(task, !hasResiduals, false)
		if hasResiduals {
			base.Step = fmt.Sprintf(
				"Integration and residual record are in place for card %s, but %s is missing or still contains placeholders. Tick met acceptance criteria and write %s via kander update (replace <UTF8-input>), then run kander next %s.%s",
				task.TaskID, completionDocName(task.Text), completionDocName(task.Text), task.TaskID, cleanupNote,
			)
		} else {
			base.Step = fmt.Sprintf(
				"Integration is complete for card %s, but %s and the residual completion record are still pending. Tick met acceptance criteria, write %s via kander update (replace <UTF8-input>), and run kander residual record (--none or --file <JSON>), then run kander next %s.%s",
				task.TaskID, completionDocName(task.Text), completionDocName(task.Text), task.TaskID, cleanupNote,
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
		"Integration and %s are in place for card %s, and no residual items are listed (the read-only residual list cannot distinguish an unrecorded completion record from --none). If you have not recorded residuals yet, run kander residual record (--none or --file <JSON>) first; otherwise move to done/ and run kander check.%s",
		completionDocName(task.Text), task.TaskID, cleanupNote,
	)
	return base
}
