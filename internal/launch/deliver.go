package launch

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/check"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
)

const (
	deliverStepPerformed     = "performed"
	deliverStepAlreadyDone   = "already-done"
	deliverStepNotApplicable = "not-applicable"
	deliverStepSkipped       = "skipped"

	deliverSyncSynced        = "synced"
	deliverSyncAlreadySynced = "already-synced"
	deliverSyncNotSynced     = "not-synced"
	deliverSyncNotApplicable = "not-applicable"
)

type deliverResult struct {
	TaskID                string                  `json:"task_id"`
	AlreadyDone           bool                    `json:"already_done,omitzero"`
	Commit                string                  `json:"commit,omitempty"`
	Target                string                  `json:"target,omitempty"`
	TargetRef             string                  `json:"target_ref,omitempty"`
	OperationID           string                  `json:"operation_id,omitempty"`
	Steps                 deliverSteps            `json:"steps"`
	DeliveryCheck         *deliverCheckSummary    `json:"delivery_check,omitempty"`
	Integration           *deliverIntegrationInfo `json:"integration,omitempty"`
	LocalSync             *deliverLocalSync       `json:"local_sync,omitempty"`
	DeletedRemoteBranches []string                `json:"deleted_remote_branches"`
	KeptRemoteBranches    []deliverKeptBranch     `json:"kept_remote_branches"`
	Remaining             []string                `json:"remaining"`
}

type deliverSteps struct {
	ResolveTarget   string `json:"resolve_target"`
	CheckDelivery   string `json:"check_delivery"`
	PublishDelivery string `json:"publish_delivery"`
	Integrate       string `json:"integrate"`
	VerifyAndSync   string `json:"verify_and_sync"`
	CleanupRemote   string `json:"cleanup_remote"`
}

type deliverCheckSummary struct {
	Status     string `json:"status"`
	BaseCommit string `json:"base_commit,omitempty"`
}

type deliverIntegrationInfo struct {
	ID             string `json:"id"`
	Containment    string `json:"containment"`
	ObservedTarget string `json:"observed_target,omitempty"`
	ViaCommit      string `json:"via_commit,omitempty"`
}

type deliverLocalSync struct {
	Status   string `json:"status"`
	Worktree string `json:"worktree,omitempty"`
	Reason   string `json:"reason,omitempty"`
}

type deliverKeptBranch struct {
	Branch string `json:"branch"`
	Commit string `json:"commit"`
	Reason string `json:"reason"`
}

type savedIntegrationAttempt struct {
	Request api.IntegrationRequest `json:"request"`
}

type savedIntegrationOperation struct {
	Schema   int                       `json:"schema"`
	Options  remote.IntegrationOptions `json:"options"`
	Attempts []savedIntegrationAttempt `json:"attempts"`
	Result   *api.Integration          `json:"result,omitempty"`
}

func NewDeliverCommand() *cobra.Command {
	var decision string
	var viaCommit string
	var c *cobra.Command
	c = command.RequireProject(&cobra.Command{
		Use:  "deliver <task-id>",
		Args: command.Args(1, 1),
		PreRunE: func(_ *cobra.Command, _ []string) error {
			decision = strings.TrimSpace(decision)
			if decision == "" {
				return command.Usage("deliver.decision_required")
			}
			if c.Flags().Changed("via-commit") {
				viaCommit = strings.TrimSpace(viaCommit)
				if viaCommit == "" {
					return command.Usage("deliver.via_commit_required")
				}
			}
			return nil
		},
		RunE: func(_ *cobra.Command, args []string) error {
			return command.Exit(runDeliverCommand(args[0], decision, viaCommit))
		},
	})
	command.Once(c.Flags(), &decision, "decision", "")
	command.Once(c.Flags(), &viaCommit, "via-commit", "")
	return c
}

func runDeliverCommand(rawTaskID, decision, viaCommit string) int {
	cfg, err := config.Load(false)
	if err != nil {
		return fail(err)
	}
	if err := remote.RequireBinding(cfg); err != nil {
		return fail(err)
	}
	taskID, err := board.NormalizeTaskID(rawTaskID)
	if err != nil {
		return fail(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, session, cwd, finishOperation, err := openRemoteOperation(ctx, cfg)
	if err != nil {
		return fail(err)
	}
	defer finishOperation()
	session.WorkerStarter = startRemoteWorker

	result, err := executeDeliverWithVia(ctx, session, cfg, cwd, taskID, decision, viaCommit)
	if err != nil {
		return fail(err)
	}
	return writeDeliverOutput(result)
}

func executeDeliver(ctx context.Context, session *remote.Session, cfg *config.Config, cwd, taskID, decision string) (deliverResult, error) {
	return executeDelivery(ctx, session, cfg, cwd, taskID, decision, "", "")
}

func executeDeliverWithVia(ctx context.Context, session *remote.Session, cfg *config.Config, cwd, taskID, decision, via string) (deliverResult, error) {
	return executeDelivery(ctx, session, cfg, cwd, taskID, decision, "", via)
}

func DeliverShared(ctx context.Context, host *remote.SharedHost, cfg *config.Config, execution remote.SharedExecution, decision, via string, verify remote.VerifyCandidate) (api.Integration, error) {
	var out api.Integration
	decision = strings.TrimSpace(decision)
	if decision == "" {
		return out, deliverError("deliver.decision_required")
	}
	err := host.WithTailDelivery(ctx, execution, verify, func(session *remote.Session, head string) error {
		_, err := executeDelivery(ctx, session, cfg, execution.Path, execution.TaskID, decision, head, via)
		if err != nil {
			return err
		}
		out, err = session.Project.TaskIntegration(ctx, execution.TaskID)
		return err
	})
	return out, err
}

func executeDelivery(ctx context.Context, session *remote.Session, cfg *config.Config, cwd, taskID, decision, head, via string) (deliverResult, error) {
	result := deliverResult{
		TaskID:                taskID,
		DeletedRemoteBranches: []string{},
		KeptRemoteBranches:    []deliverKeptBranch{},
		Remaining:             []string{},
	}

	task, err := session.Project.Show(ctx, taskID)
	if err != nil {
		return result, err
	}
	result.TaskID = task.TaskID
	if (task.SharedWorktreeID != "") != (head != "") {
		return result, deliverError("board.handoff_evidence", taskID)
	}
	if task.State == "done" {
		result.AlreadyDone = true
		result.Steps = deliverSteps{
			ResolveTarget:   deliverStepAlreadyDone,
			CheckDelivery:   deliverStepAlreadyDone,
			PublishDelivery: deliverStepAlreadyDone,
			Integrate:       deliverStepAlreadyDone,
			VerifyAndSync:   deliverStepAlreadyDone,
			CleanupRemote:   deliverStepAlreadyDone,
		}
		return result, nil
	}
	if task.State != "working" && task.State != "review" {
		return result, deliverError("deliver.invalid_state", task.TaskID, task.State)
	}
	if group := board.TaskGroupFrom(task.Text); group != "" {
		return result, deliverError("board.groups_retired")
	}
	cred, err := verifyDeliverHolder(session, task)
	if err != nil {
		return result, err
	}
	if strings.TrimSpace(session.Info.Remote) == "" {
		return result, deliverError("deliver.no_registered_remote", task.TaskID)
	}

	gitDir := resolveDeliverGitDir(cred.Worktree, cwd)
	localBound := api.IsLocalRemote(session.Info.Remote)

	commit, err := resolveDeliverReviewTarget(ctx, session, task.TaskID)
	if err != nil {
		return result, err
	}
	if head != "" && (head != commit || head == task.HandoffBase) {
		return result, deliverError("board.handoff_evidence", taskID)
	}
	result.Commit = commit
	result.Steps.ResolveTarget = deliverStepPerformed

	target, err := resolveDeliverTarget(task.Text, task.Claim, cfg)
	if err != nil {
		return result, err
	}
	targetRef := "refs/heads/" + target
	if !api.IntegrationTarget(targetRef) {
		return result, deliverError("deliver.invalid_target_ref", task.TaskID, target)
	}
	result.Target = target
	result.TargetRef = targetRef

	operationID := deliverOperationID(task.TaskID, task.Claim.Generation, commit)
	if via != "" {
		if head != "" {
			if !api.CommitSHA(via) {
				return result, deliverError("board.handoff_evidence", taskID)
			}
		} else {
			resolvedVia, err := resolveDeliverViaCommit(ctx, gitDir, task.TaskID, via)
			if err != nil {
				return result, err
			}
			via = resolvedVia
		}
		operationID = deliverOperationID(task.TaskID, task.Claim.Generation, commit+"-"+via)
	}
	result.OperationID = operationID

	existingIntegration, intDone, err := checkDeliverIntegrationDone(ctx, session, task.TaskID, task.Claim.Generation, targetRef, commit)
	if err != nil {
		return result, err
	}
	if !intDone {
		if err := checkDeliverRecordedDecision(session, task.TaskID, operationID, decision); err != nil {
			return result, err
		}
	}

	step3Done := step3AlreadyDone(task, commit) || intDone
	if !step3Done && task.State == "review" {
		return result, deliverError("deliver.review_state_delivery_mismatch", task.TaskID, commit)
	}

	if step3Done {
		result.Steps.CheckDelivery = deliverStepAlreadyDone
		result.Steps.PublishDelivery = deliverStepAlreadyDone
		result.DeliveryCheck = &deliverCheckSummary{Status: deliverStepAlreadyDone}
	} else {
		baseCommit, err := runDeliverCheck(ctx, gitDir, session.Info.Remote, localBound, target, task.TaskID, commit, decision, task.HandoffBase)
		if err != nil {
			return result, err
		}
		result.Steps.CheckDelivery = deliverStepPerformed
		result.DeliveryCheck = &deliverCheckSummary{Status: check.StatusPass, BaseCommit: baseCommit}

		if !intDone {
			if via == "" {
				if err := session.PreflightDeliverIntegration(ctx, gitDir, task.TaskID, targetRef, commit); err != nil {
					return result, wrapDeliverIntegrationError(err, task.TaskID, target, decision, via, operationID, localBound)
				}
			} else if head == "" {
				if err := session.PreflightDeliverVia(ctx, gitDir, task.TaskID, targetRef, commit, via); err != nil {
					return result, wrapDeliverIntegrationError(err, task.TaskID, target, decision, via, operationID, localBound)
				}
			}
		}

		if _, err := session.MoveTask(ctx, task.TaskID, api.Move{State: "review", DeliveryCommit: commit}); err != nil {
			return result, err
		}
		result.Steps.PublishDelivery = deliverStepPerformed
	}

	var integration api.Integration
	if intDone {
		if head == "" && via != "" && via != existingIntegration.Request.ViaCommit && via != existingIntegration.Request.ViaSource {
			if err := session.ValidateDeliverViaCompleted(ctx, gitDir, task.TaskID, targetRef, commit, existingIntegration.Request.ExpectedTarget, via); err != nil {
				return result, err
			}
		}
		if err := finishDeliverCompletedIntegration(ctx, session, gitDir, operationID, existingIntegration); err != nil {
			return result, err
		}
		integration = existingIntegration
		result.Steps.Integrate = deliverStepAlreadyDone
	} else {
		if step3Done && head == "" && via != "" {
			if err := session.PreflightDeliverVia(ctx, gitDir, task.TaskID, targetRef, commit, via); err != nil {
				return result, wrapDeliverIntegrationError(err, task.TaskID, target, decision, via, operationID, localBound)
			}
		}
		if session.WorkerStarter == nil {
			session.WorkerStarter = startRemoteWorker
		}
		integrated, err := session.Integrate(ctx, gitDir, remote.IntegrationOptions{
			OperationID: operationID,
			Purpose:     "deliver",
			TargetRef:   targetRef,
			Commit:      commit,
			TaskID:      task.TaskID,
			Decision:    decision,
			ViaCommit:   via,
		})
		if err != nil {
			return result, wrapDeliverIntegrationError(err, task.TaskID, target, decision, via, operationID, localBound)
		}
		integration = integrated
		result.Steps.Integrate = deliverStepPerformed
	}

	result.Integration = &deliverIntegrationInfo{
		ID:             integration.ID,
		Containment:    integration.Request.EffectiveContainment(),
		ObservedTarget: integration.ObservedTarget,
		ViaCommit:      integration.Request.ViaCommit,
	}

	remoteTip, localSync, syncOK, err := verifyAndSyncDeliverTarget(ctx, gitDir, session.Info.Remote, localBound, target, commit)
	if err != nil {
		return result, err
	}
	result.Steps.VerifyAndSync = deliverStepPerformed
	result.LocalSync = &localSync

	switch {
	case localBound || head != "":
		result.Steps.CleanupRemote = deliverStepNotApplicable
	case !syncOK:
		result.Steps.CleanupRemote = deliverStepSkipped
	default:
		deleted, kept, err := cleanupDeliverRemoteBranches(ctx, gitDir, session.Info.Remote, session.Info.ID, task.TaskID, target, remoteTip)
		if err != nil {
			return result, err
		}
		result.DeletedRemoteBranches = deleted
		result.KeptRemoteBranches = kept
		if len(deleted) > 0 {
			result.Steps.CleanupRemote = deliverStepPerformed
		} else {
			result.Steps.CleanupRemote = deliverStepAlreadyDone
		}
	}

	result.Remaining = buildDeliverRemaining(task.TaskID, target, decision, !localBound && !syncOK)
	return result, nil
}

func verifyDeliverHolder(session *remote.Session, task api.Task) (remote.Credential, error) {
	if task.Claim == nil || !api.ClaimStands(task.Claim.Status) {
		return remote.Credential{}, deliverError("deliver.holder_required", task.TaskID)
	}
	cred, found, err := session.MutationCredential(task.TaskID)
	if err != nil {
		var apiErr *api.Error
		if errors.As(err, &apiErr) && apiErr.Code == api.CodeLeaseInvalid {
			return remote.Credential{}, deliverError("deliver.holder_required", task.TaskID)
		}
		return remote.Credential{}, err
	}
	if !found || cred.Lost || cred.ResourceKind != "" ||
		cred.TaskID != task.TaskID || cred.ProjectID != session.Info.ID ||
		cred.ClientID != session.Client.ClientID() ||
		cred.Generation != task.Claim.Generation || cred.ExecutionID != task.Claim.ExecutionID {
		return remote.Credential{}, deliverError("deliver.holder_required", task.TaskID)
	}
	return cred, nil
}

func resolveDeliverGitDir(recordedWorktree, cwd string) string {
	if trimmed := strings.TrimSpace(recordedWorktree); trimmed != "" {
		return trimmed
	}
	return cwd
}

func resolveDeliverTarget(taskText string, claim *api.ClaimView, cfg *config.Config) (string, error) {
	return remote.ResolveTaskIntegrationTarget(taskText, claim, cfg)
}

func deliverOperationID(taskID string, generation uint64, commit string) string {
	var b strings.Builder
	b.WriteString(taskID)
	b.WriteByte(0)
	b.WriteString(strconv.FormatUint(generation, 10))
	b.WriteByte(0)
	b.WriteString(commit)
	sum := sha256.Sum256([]byte(b.String()))
	return "deliver-" + hex.EncodeToString(sum[:])[:32]
}

func resolveDeliverReviewTarget(ctx context.Context, session *remote.Session, taskID string) (string, error) {
	rawProgress, err := session.Project.ReviewProgress(ctx, taskID)
	if err != nil {
		return "", err
	}
	var progress board.ReviewProgress
	if err := json.Unmarshal(rawProgress, &progress); err != nil {
		return "", err
	}
	if progress.PlanID == "" {
		return "", deliverError("deliver.no_review_plan", taskID)
	}
	rawPlan, err := session.Project.ReviewResource(ctx, "plans", progress.PlanID)
	if err != nil {
		return "", err
	}
	var plan board.ReviewPlan
	if err := json.Unmarshal(rawPlan, &plan); err != nil {
		return "", err
	}
	return checkDeliverPlanReady(taskID, progress, plan)
}

func checkDeliverPlanReady(taskID string, progress board.ReviewProgress, plan board.ReviewPlan) (string, error) {
	var unclosed []string
	for _, b := range plan.Batches {
		if slices.Contains(progress.Pending, b.BatchID) {
			unclosed = append(unclosed, b.BatchID)
		}
	}
	if len(unclosed) > 0 {
		return "", deliverError("deliver.unclosed_batches", taskID, plan.PlanID, strings.Join(unclosed, ", "))
	}

	var otherPending []string
	for _, item := range progress.Pending {
		if item != "unsealed-plan" {
			otherPending = append(otherPending, item)
		}
	}
	for member := range progress.RebindCycles {
		otherPending = append(otherPending, "rebind:"+member)
	}
	slices.Sort(otherPending)
	if len(otherPending) > 0 {
		return "", deliverError("deliver.plan_pending", taskID, plan.PlanID, strings.Join(otherPending, ", "))
	}

	if !plan.Sealed || slices.Contains(progress.Pending, "unsealed-plan") {
		return "", deliverError("deliver.plan_unsealed", taskID, plan.PlanID)
	}
	if progress.Status != "closed" {
		return "", deliverError("deliver.plan_pending", taskID, plan.PlanID, progress.Status)
	}
	if len(plan.Batches) == 0 {
		return "", deliverError("deliver.no_review_plan", taskID)
	}
	if isDeliverNoDeliveryPlan(plan.Batches) {
		return "", deliverError("deliver.no_delivery_plan", taskID, plan.PlanID)
	}
	commit := plan.Batches[len(plan.Batches)-1].TargetCommit
	if !api.CommitSHA(commit) {
		return "", deliverError("deliver.invalid_review_target", taskID, commit)
	}
	return commit, nil
}

func isDeliverNoDeliveryPlan(batches []board.ReviewPlanBatch) bool {
	if len(batches) == 0 {
		return false
	}
	if batches[len(batches)-1].TargetCommit == "N/A" {
		return true
	}
	base := batches[0].Base
	for _, b := range batches {
		if !board.ReviewNoDelivery(b) || b.Base != base {
			return false
		}
	}
	return true
}

func step3AlreadyDone(task api.Task, commit string) bool {
	return task.State == "review" &&
		task.Claim != nil &&
		task.Delivery != nil &&
		task.Delivery.Purpose != "baseline" &&
		task.Delivery.Commit == commit &&
		task.Delivery.Generation == task.Claim.Generation &&
		task.Delivery.ExecutionID == task.Claim.ExecutionID
}

func checkDeliverIntegrationDone(ctx context.Context, session *remote.Session, taskID string, generation uint64, targetRef, commit string) (api.Integration, bool, error) {
	value, err := session.Project.TaskIntegration(ctx, taskID)
	if api.IsCode(err, api.CodeNotFound) {
		return api.Integration{}, false, nil
	}
	if err != nil {
		return api.Integration{}, false, err
	}
	return value, integrationCompletedFor(value, taskID, generation, targetRef, commit), nil
}

func integrationCompletedFor(value api.Integration, taskID string, generation uint64, targetRef, commit string) bool {
	if value.Phase != "integrated" || value.Status != api.ClaimReleased || value.Request.Purpose != "deliver" {
		return false
	}
	if value.Request.Commit != commit || value.Request.TargetRef != targetRef {
		return false
	}
	for _, m := range value.Request.Members {
		if m.TaskID == taskID && m.Generation == generation && m.DeliveryCommit != "" {
			return true
		}
	}
	return false
}

func finishDeliverCompletedIntegration(ctx context.Context, session *remote.Session, gitDir, operationID string, completed api.Integration) error {
	action, found, err := session.PeekAction("integration", operationID)
	if err != nil || !found {
		return err
	}
	savedOptions, ok := matchesDeliverCompletedIntegration(action.Result, completed)
	if !ok {
		return nil
	}
	if session.WorkerStarter == nil {
		session.WorkerStarter = startRemoteWorker
	}
	_, err = session.Integrate(ctx, gitDir, savedOptions)
	return err
}

func matchesDeliverCompletedIntegration(raw []byte, completed api.Integration) (remote.IntegrationOptions, bool) {
	if len(raw) == 0 || completed.Request.ExecutionID == "" {
		return remote.IntegrationOptions{}, false
	}
	var saved savedIntegrationOperation
	if err := json.Unmarshal(raw, &saved); err != nil || saved.Schema != 1 {
		return remote.IntegrationOptions{}, false
	}
	if saved.Result != nil && saved.Result.Request.ExecutionID == completed.Request.ExecutionID {
		return saved.Options, true
	}
	for _, attempt := range saved.Attempts {
		if attempt.Request.ExecutionID == completed.Request.ExecutionID {
			return saved.Options, true
		}
	}
	return remote.IntegrationOptions{}, false
}

func checkDeliverRecordedDecision(session *remote.Session, taskID, operationID, decision string) error {
	action, found, err := session.PeekAction("integration", operationID)
	if err != nil {
		return err
	}
	if !found || len(action.Result) == 0 {
		return nil
	}
	var saved savedIntegrationOperation
	if err := json.Unmarshal(action.Result, &saved); err != nil || saved.Schema != 1 {
		return nil
	}
	if saved.Options.Decision != "" && saved.Options.Decision != decision {
		return deliverError("deliver.decision_mismatch", taskID, decision, saved.Options.Decision, operationID)
	}
	return nil
}

func runDeliverCheck(ctx context.Context, gitDir, expectedRemote string, localBound bool, target, taskID, commit, decision, base string) (string, error) {
	var targetGitRef string
	if localBound {
		targetGitRef = "refs/heads/" + target
	} else {
		if err := verifyDeliverOrigin(ctx, gitDir, expectedRemote, false); err != nil {
			return "", err
		}
		if _, err := fetchDeliverOriginTarget(ctx, gitDir, target); err != nil {
			return "", err
		}
		targetGitRef = "refs/remotes/origin/" + target
	}
	mergeBase, err := deliverGit(ctx, gitDir, "merge-base", targetGitRef, commit)
	if err != nil {
		return "", err
	}
	if base != "" {
		mergeBase = base
	}
	deliveryRes, _ := check.AnalyzeDelivery(ctx, gitDir, mergeBase, commit)
	switch deliveryRes.Status {
	case check.StatusPass:
		return mergeBase, nil
	case check.StatusReviewRequired:
		return "", deliverError("deliver.check_review_required", taskID, commit, strings.TrimSpace(check.FormatDelivery(deliveryRes)), formatDeliverDecisionArg(decision))
	case check.StatusFail:
		return "", deliverError("deliver.check_failed", taskID, commit, deliveryRes.Status, strings.TrimSpace(check.FormatDelivery(deliveryRes)))
	default:
		if deliveryRes.Error != nil {
			code := "check_" + strings.ReplaceAll(deliveryRes.Error.Code, "-", "_")
			return "", &command.Failure{
				Code:    code,
				Status:  1,
				Message: t("deliver.check_error", taskID, commit, deliveryRes.Error.Message),
			}
		}
		return "", deliverError("deliver.check_error", taskID, commit, deliveryRes.Status)
	}
}

func wrapDeliverIntegrationError(err error, taskID, target, decision, via, operationID string, localBound bool) error {
	code, msg := command.Describe(err)
	decisionArg := formatDeliverDecisionArg(decision)
	if code == "integration_target_checkout_blocked" {
		rerunArg := decisionArg
		if via != "" {
			rerunArg += " --via-commit " + via
		}
		return &command.Failure{
			Code:    "integration_target_checkout_blocked",
			Status:  1,
			Message: t("deliver.checkout_blocked", msg, taskID, rerunArg, operationID),
			Err:     err,
		}
	}
	if strings.Contains(msg, "via_commit") {
		key := "deliver.integration_manual_via"
		if localBound {
			key = "deliver.integration_manual_via_local"
		}
		return &command.Failure{
			Code:    code,
			Status:  1,
			Message: t(key, msg, taskID, decisionArg, target),
			Err:     err,
		}
	}
	return err
}

func buildDeliverRemaining(taskID, target, decision string, needsCleanup bool) []string {
	var remaining []string
	if needsCleanup {
		remaining = append(remaining, t("deliver.remaining_sync_and_cleanup", target, taskID, formatDeliverDecisionArg(decision)))
	}
	remaining = append(remaining,
		t("deliver.remaining_acceptance"),
		t("deliver.remaining_summary"),
		t("deliver.remaining_residual", taskID),
		t("deliver.remaining_move_done", taskID),
	)
	return remaining
}

func formatDeliverDecisionArg(decision string) string {
	return formatDeliverDecisionArgForOS(decision, runtime.GOOS)
}

func formatDeliverDecisionArgForOS(decision, goos string) string {
	if isShellSafeDeliverArg(decision) {
		return decision
	}
	if goos == "windows" {
		return "'" + strings.ReplaceAll(decision, "'", "''") + "'"
	}
	return "'" + strings.ReplaceAll(decision, "'", `'\''`) + "'"
}

func isShellSafeDeliverArg(s string) bool {
	if s == "" {
		return false
	}
	for i := range len(s) {
		b := s[i]
		if (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') ||
			b == '.' || b == '_' || b == ':' || b == '/' || b == '@' || b == '-' {
			continue
		}
		return false
	}
	return true
}

func deliverError(id string, args ...any) error {
	return &command.Failure{
		Code:    command.CodeFailed,
		Status:  1,
		Message: config.Text(id, args...),
	}
}

func writeDeliverOutput(result deliverResult) int {
	if command.JSON() {
		return command.Result(result)
	}
	fmt.Fprint(os.Stdout, formatDeliverText(result))
	return 0
}

func formatDeliverText(result deliverResult) string {
	if result.AlreadyDone {
		return t("deliver.already_done", result.TaskID) + "\n"
	}
	var b strings.Builder
	fmt.Fprintln(&b, t("deliver.out_header", result.TaskID, result.Commit, result.Target, result.OperationID))
	fmt.Fprintln(&b, t("deliver.out_steps",
		result.Steps.ResolveTarget,
		result.Steps.CheckDelivery,
		result.Steps.PublishDelivery,
		result.Steps.Integrate,
		result.Steps.VerifyAndSync,
		result.Steps.CleanupRemote,
	))
	if result.DeliveryCheck != nil {
		fmt.Fprintln(&b, t("deliver.out_check", result.DeliveryCheck.Status))
	}
	if result.Integration != nil {
		if result.Integration.ViaCommit != "" {
			fmt.Fprintln(&b, t("deliver.out_integration_via", result.Integration.ID, result.Integration.Containment, result.Integration.ViaCommit))
		} else {
			fmt.Fprintln(&b, t("deliver.out_integration", result.Integration.ID, result.Integration.Containment))
		}
	}
	if result.LocalSync != nil {
		if result.LocalSync.Status == deliverSyncNotSynced {
			fmt.Fprintln(&b, t("deliver.out_local_sync_not_synced", result.LocalSync.Reason))
		} else {
			fmt.Fprintln(&b, t("deliver.out_local_sync", result.LocalSync.Status))
		}
	}
	if result.Steps.CleanupRemote != deliverStepNotApplicable && result.Steps.CleanupRemote != deliverStepSkipped {
		if len(result.DeletedRemoteBranches) > 0 {
			fmt.Fprintln(&b, t("deliver.out_deleted_branches", strings.Join(result.DeletedRemoteBranches, ", ")))
		} else {
			fmt.Fprintln(&b, t("deliver.out_deleted_none"))
		}
		if len(result.KeptRemoteBranches) > 0 {
			fmt.Fprintln(&b, t("deliver.out_kept_branches"))
			for _, item := range result.KeptRemoteBranches {
				fmt.Fprintln(&b, t("deliver.out_kept_branch_item", item.Branch, item.Commit, item.Reason))
			}
		}
	}
	if len(result.Remaining) > 0 {
		fmt.Fprintln(&b, t("deliver.out_remaining"))
		for _, item := range result.Remaining {
			fmt.Fprintf(&b, "  - %s\n", item)
		}
	}
	return b.String()
}
