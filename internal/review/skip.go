package review

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/remote"
)

type skipResult struct {
	PlanID  string              `json:"plan_id"`
	BatchID string              `json:"batch_id"`
	Closure board.ReviewClosure `json:"closure"`

	CardRevision uint64 `json:"card_revision,omitzero"`
}

func newSkipCommand() *cobra.Command {
	var reason string
	var base string
	var decisionFlags []string
	var decisions map[string]string
	c := command.RequireProject(&cobra.Command{
		Use:  "skip <absolute-CWD> <task-id>",
		Args: command.Args(2, 2),
		PreRunE: func(c *cobra.Command, _ []string) error {
			reason = strings.TrimSpace(reason)
			if reason == "" {
				return command.Usage("review.skip_reason_required")
			}
			if c.Flags().Changed("base") && !isFullCommitSHA(base) {
				return command.Usage("review.skip_base_invalid", command.Escape(base))
			}
			var err error
			decisions, err = requirementDecisions(decisionFlags)
			return err
		},
		RunE: func(_ *cobra.Command, args []string) error {
			return runSkipCommand(args[0], args[1], reason, base, decisions)
		},
	})
	command.Once(c.Flags(), &reason, "reason", "")
	command.Once(c.Flags(), &base, "base", "")
	c.Flags().StringArrayVar(&decisionFlags, "requirement-decision", nil, "")
	return c
}

func skipPlanIDs(taskID string) (planID, batchID string) {
	sum := sha256.Sum256([]byte(taskID))
	planID = "skip-" + hex.EncodeToString(sum[:])[:32]
	batchID = planID + "-b1"
	return planID, batchID
}

func runSkipCommand(cwd, rawTaskID, reason, flagBase string, decisions map[string]string) error {
	cfg, err := config.Load(true)
	if err != nil {
		return command.Exit(dispositionFailure(err))
	}
	if err := remote.RequireBinding(cfg); err != nil {
		return command.Exit(dispositionFailure(err))
	}
	if !filepath.IsAbs(cwd) {
		return command.Exit(dispositionFailure(archiveError("absolute CWD required")))
	}
	cwd = canonicalEvidenceCWD(cwd)
	taskID, err := board.NormalizeTaskID(rawTaskID)
	if err != nil {
		return command.Exit(dispositionFailure(err))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	session, err := remote.Open(ctx, cfg, cwd)
	if err != nil {
		return command.Exit(dispositionFailure(err))
	}
	operationCtx, finishOperation := session.OperationContext(ctx)
	defer finishOperation()
	ctx = operationCtx

	result, err := executeReviewSkip(ctx, session, cfg, cwd, taskID, reason, flagBase, decisions)
	if err != nil {
		var usage *command.UsageError
		if errors.As(err, &usage) {
			return err
		}
		return command.Exit(dispositionFailure(err))
	}
	return command.Exit(printDisposition(result))
}

func executeReviewSkip(ctx context.Context, session *remote.Session, cfg *config.Config, cwd, taskID, reason, flagBase string, decisions map[string]string) (skipResult, error) {
	task, err := session.Project.Show(ctx, taskID)
	if err != nil {
		return skipResult{}, err
	}
	if task.State != "working" {
		return skipResult{}, newGate(2, "review.skip_not_working", taskID, task.State)
	}
	author := ""
	if task.Claim != nil {
		author = strings.TrimSpace(task.Claim.Owner)
	}
	if author == "" {
		return skipResult{}, newGate(2, "review.skip_missing_owner", taskID)
	}

	planID, batchID := skipPlanIDs(taskID)
	progressRaw, err := session.Project.ReviewProgress(ctx, taskID)
	if err != nil {
		if client.IsUnreachable(err) {
			return skipResult{}, err
		}
		return skipResult{}, wrapSkipPlanConflict(taskID, err)
	}
	progress, err := unmarshalJSON[board.ReviewProgress](progressRaw, nil)
	if err != nil {
		return skipResult{}, err
	}
	if progress.PlanID != "" && (progress.PlanID != planID || len(progress.RebindCycles) > 0) {
		return skipResult{}, newGate(2, "review.skip_existing_plan", taskID, progress.PlanID)
	}

	recordedBase := recordedSkipBaseline(session, task)
	base, target, err := resolveSkipTargets(cwd, session.Info.Remote != "" && task.HandoffBase == "", recordedBase, flagBase)
	if err != nil {
		return skipResult{}, err
	}

	if task.HandoffBase != "" {
		if err := verifyClosureHead(cwd, target); err != nil {
			return skipResult{}, err
		}
	}
	naReason := "N/A: " + reason
	plan := board.ReviewPlan{
		Schema:         1,
		Sealed:         true,
		PlanID:         planID,
		Author:         author,
		Basis:          "no review role applies: " + reason,
		CWD:            cwd,
		ReportLanguage: planReportLanguage(task, cfg),
		TaskIDs:        []string{taskID},
		Batches: []board.ReviewPlanBatch{{
			BatchID:              batchID,
			TaskIDs:              []string{taskID},
			Base:                 base,
			TargetCommit:         target,
			Requirements:         map[string]string{"PMQA": naReason, "Security": naReason},
			RequirementDecisions: decisions,
		}},
	}

	if progress.PlanID == planID {
		var existing board.ReviewPlan
		if err := readRemoteResource(ctx, session, "plans", planID, &existing); err != nil {
			return skipResult{}, err
		}
		if !sameSkipPlan(existing, plan, session.Info.ID) {
			return skipResult{}, newGate(2, "review.skip_existing_plan", taskID, existing.PlanID)
		}
	}

	if err := validatePlanGit(plan); err != nil {
		return skipResult{}, err
	}
	attachPlanDeliveryStats(ctx, cwd, &plan, session.Client.Protocol() >= deliveryStatsProtocol)
	if _, err := sendReviewPlan(ctx, session, plan); err != nil {
		return skipResult{}, wrapSkipPlanError(taskID, err)
	}

	closure, err := executeReviewFinish(ctx, session, cwd, batchID, nil)
	if err != nil {
		return skipResult{}, err
	}
	return skipResult{PlanID: planID, BatchID: batchID, Closure: closure, CardRevision: cardRevision(ctx, session, []string{taskID})}, nil
}

func planReportLanguage(task api.Task, cfg *config.Config) string {
	return cmp.Or(strings.TrimSpace(board.MetadataFrom(task.Text, board.FieldLanguage)), strings.TrimSpace(cfg.AgentLanguage))
}

func recordedSkipBaseline(session *remote.Session, task api.Task) string {
	if api.CommitSHA(task.HandoffBase) {
		return task.HandoffBase
	}
	if task.Claim == nil {
		return ""
	}
	if task.Delivery != nil && task.Delivery.Purpose == "baseline" && task.Delivery.Generation == task.Claim.Generation && isFullCommitSHA(task.Delivery.Commit) {
		return task.Delivery.Commit
	}
	if session.Info.Remote != "" {
		cred, found, err := session.Credential(task.TaskID)
		if err == nil && found && !cred.Lost && cred.Generation == task.Claim.Generation && isFullCommitSHA(cred.BaseCommit) {
			return cred.BaseCommit
		}
	}
	return ""
}

func resolveSkipTargets(cwd string, boundRepo bool, recordedBase, flagBase string) (base, target string, err error) {
	info, statErr := os.Stat(cwd)
	if statErr != nil || !info.IsDir() {
		return "", "", newGate(2, "review.skip_cwd_not_dir", cwd)
	}
	isGit, err := isGitWorktree(cwd)
	if err != nil {
		return "", "", err
	}
	if !isGit {
		if flagBase != "" {
			return "", "", newGate(2, "review.skip_base_not_git", flagBase, cwd)
		}
		return "N/A", "N/A", nil
	}
	head, err := gitHeadCommit(cwd)
	if err != nil {
		return "", "", err
	}
	reviewBase := recordedBase
	if reviewBase != "" {
		if flagBase != "" && flagBase != reviewBase {
			return "", "", newGate(2, "review.skip_base_mismatch", flagBase, reviewBase)
		}
	} else {
		if flagBase == "" {
			return "", "", newGate(2, "review.skip_base_required")
		}
		reviewBase = flagBase
	}
	ancestor, err := gitIsCommitAncestor(cwd, reviewBase, head)
	if err != nil {
		return "", "", err
	}
	if !ancestor {
		return "", "", newGate(2, "review.skip_base_not_ancestor", reviewBase, head)
	}
	if head == reviewBase {
		if boundRepo {
			return "N/A", "N/A", nil
		}
		return head, head, nil
	}
	ok, status := gitStatus(cwd)
	if !ok {
		return "", "", newGate(2, "review.failed_to_inspect_worktree_status", cwd)
	}
	if status != "" {
		return "", "", newGate(2, "review.worktree_has_uncommitted_or_untracked_changes", cwd)
	}
	return reviewBase, head, nil
}

func isGitWorktree(cwd string) (bool, error) {
	out, stderr, code, err := gitProbeCommand([]string{"rev-parse", "--is-inside-work-tree"}, cwd)
	if err != nil {
		return false, err
	}
	if code == 0 {
		return strings.TrimSpace(out) == "true", nil
	}
	if code == 128 && strings.Contains(strings.ToLower(stderr), "not a git repository (or any ") {
		if _, statErr := os.Lstat(filepath.Join(cwd, ".git")); errors.Is(statErr, os.ErrNotExist) {
			return false, nil
		}
	}
	detail := strings.TrimSpace(stderr)
	if detail == "" {
		detail = fmt.Sprintf("exit status %d", code)
	}
	return false, newGate(2, "review.skip_git_probe_failed", cwd, detail)
}

func gitProbeCommand(arguments []string, cwd string) (stdout, stderr string, code int, err error) {
	cmd := process.Command("git", arguments...)
	cmd.WaitDelay = 100 * time.Millisecond
	if cwd != "" {
		cmd.Dir = cwd
	}
	cmd.Env = append(os.Environ(), "GIT_OPTIONAL_LOCKS=0", "LC_ALL=C", "LC_MESSAGES=C", "LANGUAGE=C")
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	runErr := cmd.Run()
	stdout = outBuf.String()
	stderr = errBuf.String()
	if runErr == nil {
		return stdout, stderr, 0, nil
	}
	if ee, ok := runErr.(*exec.ExitError); ok {
		return stdout, stderr, ee.ExitCode(), nil
	}
	return stdout, stderr, 0, newGate(2, "review.could_not_run_git", runErr.Error())
}

func gitHeadCommit(cwd string) (string, error) {
	out, _, code, err := gitCommand([]string{"rev-parse", "HEAD"}, cwd, "")
	if err != nil {
		return "", err
	}
	head := strings.TrimSpace(out)
	if code != 0 || !isFullCommitSHA(head) {
		return "", archiveError("Git HEAD required")
	}
	return head, nil
}

func gitIsCommitAncestor(cwd, ancestor, descendant string) (bool, error) {
	out, _, code, err := gitCommand([]string{"cat-file", "-t", ancestor}, cwd, "")
	if err != nil {
		return false, err
	}
	if code != 0 || strings.TrimSpace(out) != "commit" {
		return false, nil
	}
	_, _, code, err = gitCommand([]string{"merge-base", "--is-ancestor", ancestor, descendant}, cwd, "")
	if err != nil {
		return false, err
	}
	return code == 0, nil
}

func sameSkipPlan(existing, candidate board.ReviewPlan, projectID string) bool {
	candidate.CWD = "project:" + projectID
	candidate.PolicyRevision = 0
	candidate.RecordedAt = existing.RecordedAt
	candidate.Revision = existing.Revision
	candidate.Cycles = existing.Cycles
	candidate.CycleBatchFrom = existing.CycleBatchFrom
	candidate.DropObligations = existing.DropObligations
	candidate.DroppedRoles = existing.DroppedRoles
	candidate.ResolvedBatches = existing.ResolvedBatches
	candidate.Batches = slices.Clone(candidate.Batches)
	for i := range candidate.Batches {
		candidate.Batches[i].DeliveryStats = nil
	}
	return reflect.DeepEqual(existing, candidate)
}

func isSkipPlanConflictError(err error) bool {
	msg := err.Error()
	for _, needle := range []string{
		"immutable review plan conflict",
		"execution already has a review plan",
		"existing batch/plan mismatch",
		"batch already planned",
		"unplanned execution batch",
	} {
		if strings.Contains(msg, needle) {
			return true
		}
	}
	return false
}

func wrapSkipPlanError(taskID string, err error) error {
	if isSkipPlanConflictError(err) {
		return wrapSkipPlanConflict(taskID, err)
	}
	return err
}

func wrapSkipPlanConflict(taskID string, err error) error {
	code, reason := command.Describe(err)
	return &command.Failure{
		Code:    code,
		Status:  2,
		Message: config.Text("review.skip_plan_conflict", taskID, reason),
		Err:     err,
	}
}
