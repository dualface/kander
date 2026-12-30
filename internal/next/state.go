package next

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/remote"
)

type residualReader interface {
	Residuals(context.Context, client.ResidualFilter) (api.ResidualList, error)
}

type gitReader interface {
	IsWorktree(ctx context.Context, dir string) (bool, error)
	Head(ctx context.Context, dir string) (string, error)
	HasOrigin(ctx context.Context, dir string) (bool, error)
	IsAncestor(ctx context.Context, dir, commit, ref string) (bool, error)
	MergeBase(ctx context.Context, dir, refA, refB string) (string, error)
}

type execGitReader struct{}

func (execGitReader) run(ctx context.Context, dir string, args ...string) (string, int, error) {
	cmdArgs := append([]string{"-C", dir}, args...)
	cmd := exec.CommandContext(ctx, "git", cmdArgs...)
	cmd.Env = process.Environ()
	process.HideWindow(cmd)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	if err == nil {
		return strings.TrimSpace(stdout.String()), 0, nil
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return strings.TrimSpace(stderr.String()), exitErr.ExitCode(), err
	}
	return "", -1, err
}

func (g execGitReader) IsWorktree(ctx context.Context, dir string) (bool, error) {
	out, code, err := g.run(ctx, dir, "rev-parse", "--is-inside-work-tree")
	if err == nil {
		return strings.EqualFold(strings.TrimSpace(out), "true"), nil
	}
	if code == 128 {
		return false, nil
	}
	return false, err
}

func (g execGitReader) Head(ctx context.Context, dir string) (string, error) {
	out, code, err := g.run(ctx, dir, "rev-parse", "--verify", "--quiet", "HEAD^{commit}")
	if err == nil && api.CommitSHA(out) {
		return out, nil
	}
	if code != -1 {
		return "", nil
	}
	return "", err
}

func (g execGitReader) HasOrigin(ctx context.Context, dir string) (bool, error) {
	out, _, err := g.run(ctx, dir, "remote")
	if err != nil {
		return false, err
	}
	for line := range strings.SplitSeq(out, "\n") {
		if strings.TrimSpace(line) == "origin" {
			return true, nil
		}
	}
	return false, nil
}

func (g execGitReader) IsAncestor(ctx context.Context, dir, commit, ref string) (bool, error) {
	if _, _, err := g.run(ctx, dir, "rev-parse", "--verify", "--quiet", ref+"^{commit}"); err != nil {
		return false, nil
	}
	if _, _, err := g.run(ctx, dir, "rev-parse", "--verify", "--quiet", commit+"^{commit}"); err != nil {
		return false, nil
	}
	_, code, err := g.run(ctx, dir, "merge-base", "--is-ancestor", commit, ref)
	if err == nil {
		return true, nil
	}
	if code == 1 {
		return false, nil
	}
	return false, err
}

func (g execGitReader) MergeBase(ctx context.Context, dir, refA, refB string) (string, error) {
	out, _, err := g.run(ctx, dir, "merge-base", refA, refB)
	if err != nil {
		return "", err
	}
	if !api.CommitSHA(out) {
		return "", nil
	}
	return out, nil
}

type Snapshot struct {
	Task                api.Task
	ProjectName         string
	CWD                 string
	Remote              string
	TargetBranch        string
	TargetRef           string
	IsGitWorktree       bool
	HasRecordedBaseline bool
	GitHead             string
	GitHasOrigin        bool
	GitCheckRef         string
	GitMergeBase        string
	GitContained        bool
	GitProbeAvailable   bool
	LocalSyncIncomplete bool
	ReviewGateError     string
	Progress            *board.ReviewProgress
	Plan                *board.ReviewPlan
	BatchView           *board.ReviewBatchView
	Integration         *api.Integration
	IntegrationDone     bool
	ReportExists        bool
	ReportText          string
	RecordedResiduals   int
}

func collectState(ctx context.Context, session *remote.Session, cfg *config.Config, git gitReader, cwd, taskID string) (Snapshot, error) {
	task, err := session.Project.Show(ctx, taskID)
	if err != nil {
		return Snapshot{}, err
	}
	absCWD := resolveCWD(session, task.TaskID, cwd)
	snap := Snapshot{
		Task:        task,
		ProjectName: session.Info.Name,
		CWD:         absCWD,
		Remote:      strings.TrimSpace(session.Info.Remote),
	}
	if board.IsLegacyGroupCard(task.Text) {
		return snap, nil
	}
	switch task.State {
	case "backlog", "todo", "handed_off", "done", "archived", "trash":
		return snap, nil
	case "working", "review":
	default:
		return snap, nil
	}
	if task.Flow != nil && task.Flow.Next != "" {
		return snap, nil
	}
	if task.Claim == nil || !api.ClaimStands(task.Claim.Status) {
		return snap, nil
	}

	target, err := resolveTargetBranch(task.Text, task.Claim, cfg)
	if err != nil {
		return Snapshot{}, nextError("next.invalid_target_ref", err.Error(), task.TaskID)
	}
	snap.TargetBranch = target
	snap.TargetRef = "refs/heads/" + target

	rawProgress, err := session.Project.ReviewProgress(ctx, task.TaskID)
	if err != nil {
		if api.IsCode(err, api.CodeBoardRejected) {
			snap.ReviewGateError = err.Error()
			return snap, nil
		}
		return Snapshot{}, err
	}
	var progress board.ReviewProgress
	if err := json.Unmarshal(rawProgress, &progress); err != nil {
		return Snapshot{}, nextError("next.invalid_review_response", task.TaskID, err.Error())
	}
	snap.Progress = &progress

	if progress.PlanID != "" {
		rawPlan, err := session.Project.ReviewResource(ctx, "plans", progress.PlanID)
		if err != nil {
			return Snapshot{}, err
		}
		var plan board.ReviewPlan
		if err := json.Unmarshal(rawPlan, &plan); err != nil {
			return Snapshot{}, nextError("next.invalid_review_response", task.TaskID, err.Error())
		}
		snap.Plan = &plan
	}

	if task.State == "working" {
		if err := collectWorkingDetails(ctx, session, git, &snap); err != nil {
			return Snapshot{}, err
		}
		return snap, nil
	}

	if err := collectReviewDetails(ctx, session, git, &snap); err != nil {
		return Snapshot{}, err
	}
	return snap, nil
}

func collectWorkingDetails(ctx context.Context, session *remote.Session, git gitReader, snap *Snapshot) error {
	if snap.Progress == nil || snap.Progress.PlanID == "" {
		probeWorkingBase(ctx, session, git, snap)
		return nil
	}
	if snap.Plan == nil {
		return nil
	}
	if snap.Progress.Status == "plan-target-mismatch" || snap.Progress.Status == "excluded" || slices.Contains(snap.Progress.Pending, "unassigned-member") {
		return nil
	}
	if len(snap.Progress.NextActions) > 0 || len(snap.Progress.RebindCycles) > 0 || hasWithdrawalPending(snap.Progress.Pending) {
		return nil
	}
	if batchID := firstUnclosedBatch(*snap.Plan, *snap.Progress); batchID != "" {
		rawView, err := session.Project.ReviewBatchView(ctx, batchID)
		if err != nil {
			if !api.IsCode(err, api.CodeBoardRejected) {
				return err
			}
			view, undisposed, cardErr := remote.CardBatchView(ctx, session.Project, snap.Task, batchID)
			if cardErr != nil || !undisposed {
				snap.ReviewGateError = err.Error()
				return nil
			}
			snap.BatchView = &view
			probeHead(ctx, git, snap)
			return nil
		}
		var view board.ReviewBatchView
		if err := json.Unmarshal(rawView, &view); err != nil {
			return nextError("next.invalid_review_response", snap.Task.TaskID, err.Error())
		}
		snap.BatchView = &view
		probeHead(ctx, git, snap)
		return nil
	}
	if snap.Progress.Status == "closed" && snap.Plan.Sealed && !isNoDeliveryPlan(snap.Plan.Batches) && snap.Remote == "" {
		if err := collectUnregisteredIntegration(ctx, session, git, snap); err != nil {
			return err
		}
	}
	return nil
}

func probeHead(ctx context.Context, git gitReader, snap *Snapshot) {
	if git == nil {
		return
	}
	if head, err := git.Head(ctx, snap.CWD); err == nil && api.CommitSHA(head) {
		snap.GitHead = head
		snap.IsGitWorktree = true
	}
}

func collectReviewDetails(ctx context.Context, session *remote.Session, git gitReader, snap *Snapshot) error {
	if snap.Remote == "" {
		if snap.Plan != nil && snap.Progress != nil && snap.Progress.Status == "closed" && snap.Plan.Sealed && isNoDeliveryPlan(snap.Plan.Batches) {
			return nil
		}
		return collectUnregisteredIntegration(ctx, session, git, snap)
	}
	val, err := session.Project.TaskIntegration(ctx, snap.Task.TaskID)
	if err != nil {
		if !api.IsCode(err, api.CodeNotFound) {
			return err
		}
		snap.IntegrationDone = false
		return nil
	}
	snap.Integration = &val
	commit := closedDeliveryCommit(snap.Plan)
	if val.Phase == "not-applicable" || integrationCompletedFor(val, snap.Task.TaskID, snap.Task.Claim.Generation, snap.TargetRef, commit) {
		snap.IntegrationDone = true
	}
	if !snap.IntegrationDone {
		return nil
	}
	if val.Phase != "not-applicable" && git != nil && snap.TargetBranch != "" {
		if isWT, err := git.IsWorktree(ctx, snap.CWD); err == nil && isWT {
			snap.IsGitWorktree = true
			localTargetRef := "refs/heads/" + snap.TargetBranch
			synced := true
			checkCommit := val.Request.FinalCommit()
			if !api.CommitSHA(checkCommit) {
				checkCommit = commit
			}
			if api.CommitSHA(checkCommit) {
				if ok, err := git.IsAncestor(ctx, snap.CWD, checkCommit, localTargetRef); err == nil && !ok {
					synced = false
				}
			}
			if synced && api.CommitSHA(val.ObservedTarget) {
				if ok, err := git.IsAncestor(ctx, snap.CWD, val.ObservedTarget, localTargetRef); err == nil && !ok {
					synced = false
				}
			}
			if !synced {
				snap.LocalSyncIncomplete = true
				return nil
			}
		}
	}
	return collectCompletionReadiness(ctx, session, snap)
}

func collectUnregisteredIntegration(ctx context.Context, session *remote.Session, git gitReader, snap *Snapshot) error {
	val, err := session.Project.TaskIntegration(ctx, snap.Task.TaskID)
	if err != nil {
		if !api.IsCode(err, api.CodeNotFound) {
			return err
		}
	} else {
		snap.Integration = &val
	}
	commit := closedDeliveryCommit(snap.Plan)
	if !api.CommitSHA(commit) {
		return nil
	}
	if git == nil {
		return nil
	}
	hasOrigin, err := git.HasOrigin(ctx, snap.CWD)
	if err != nil {
		return nextError("next.git_probe_failed", snap.Task.TaskID, err.Error())
	}
	snap.GitHasOrigin = hasOrigin
	snap.GitProbeAvailable = true
	if hasOrigin {
		snap.GitCheckRef = "origin/" + snap.TargetBranch
	} else {
		snap.GitCheckRef = snap.TargetBranch
	}
	contained, err := git.IsAncestor(ctx, snap.CWD, commit, snap.GitCheckRef)
	if err != nil {
		return nextError("next.git_probe_failed", snap.Task.TaskID, err.Error())
	}
	snap.GitContained = contained
	if !contained {
		if mb, mbErr := git.MergeBase(ctx, snap.CWD, snap.GitCheckRef, commit); mbErr == nil {
			snap.GitMergeBase = mb
		}
	}
	return nil
}

func collectCompletionReadiness(ctx context.Context, session *remote.Session, snap *Snapshot) error {
	size, err := board.CardTextSize(snap.Task.Text)
	if err != nil {
		size = "large"
	}
	if board.UsesReport(size, snap.Task.Text) {
		doc, err := session.Project.Document(ctx, snap.Task.TaskID, "report.md")
		if err != nil {
			if !api.IsCode(err, api.CodeNotFound) {
				return err
			}
		} else {
			snap.ReportExists = true
			snap.ReportText = doc.Text
		}
	}
	rr, ok := session.Project.(residualReader)
	if !ok {
		return nextError("next.residual_unsupported")
	}
	list, err := rr.Residuals(ctx, client.ResidualFilter{
		Task:   snap.Task.TaskID,
		State:  "all",
		Source: board.ResidualSourceRecord,
	})
	if err != nil {
		return err
	}
	snap.RecordedResiduals = len(list.Items)
	return nil
}

func probeWorkingBase(ctx context.Context, session *remote.Session, git gitReader, snap *Snapshot) {
	if git != nil {
		if isWT, err := git.IsWorktree(ctx, snap.CWD); err == nil && isWT {
			snap.IsGitWorktree = true
		}
	}
	if api.CommitSHA(snap.Task.HandoffBase) {
		snap.GitMergeBase = snap.Task.HandoffBase
		snap.HasRecordedBaseline = true
		return
	}
	if snap.Task.Claim != nil {
		if snap.Task.Delivery != nil &&
			snap.Task.Delivery.Purpose == "baseline" &&
			snap.Task.Delivery.Generation == snap.Task.Claim.Generation &&
			api.CommitSHA(snap.Task.Delivery.Commit) {
			snap.GitMergeBase = snap.Task.Delivery.Commit
			snap.HasRecordedBaseline = true
			return
		}
		if snap.Remote != "" && session != nil && session.Home != "" {
			if cred, found, err := session.Credential(snap.Task.TaskID); err == nil && found && !cred.Lost && cred.Generation == snap.Task.Claim.Generation && api.CommitSHA(cred.BaseCommit) {
				snap.GitMergeBase = cred.BaseCommit
				snap.HasRecordedBaseline = true
				return
			}
		}
	}
	if git == nil || snap.TargetBranch == "" {
		return
	}
	hasOrigin, err := git.HasOrigin(ctx, snap.CWD)
	if err != nil {
		return
	}
	snap.IsGitWorktree = true
	ref := snap.TargetBranch
	if hasOrigin && !api.IsLocalRemote(snap.Remote) {
		ref = "origin/" + snap.TargetBranch
	}
	if mb, err := git.MergeBase(ctx, snap.CWD, ref, "HEAD"); err == nil && api.CommitSHA(mb) {
		snap.GitMergeBase = mb
	}
}

func resolveCWD(session *remote.Session, taskID, cwd string) string {
	dir := cwd
	if session != nil && session.Home != "" {
		if cred, found, err := session.MutationCredential(taskID); err == nil && found && strings.TrimSpace(cred.Worktree) != "" {
			dir = strings.TrimSpace(cred.Worktree)
		}
	}
	if abs, err := filepath.Abs(dir); err == nil {
		return process.AgentPath(abs)
	}
	return process.AgentPath(dir)
}

func resolveTargetBranch(taskText string, claim *api.ClaimView, cfg *config.Config) (string, error) {
	explicit, err := board.IntegrationTargetOf(taskText)
	if err != nil {
		return "", err
	}
	if explicit != "" {
		return explicit, nil
	}
	if claim != nil && claim.BranchSnapshot != nil && strings.TrimSpace(claim.BranchSnapshot.BranchMode) != "" {
		return config.MainlineBranchFor(claim.BranchSnapshot.BranchMode), nil
	}
	return config.MainlineBranch(cfg), nil
}

func firstUnclosedBatch(plan board.ReviewPlan, progress board.ReviewProgress) string {
	for _, b := range plan.Batches {
		if slices.Contains(progress.Pending, b.BatchID) {
			return b.BatchID
		}
	}
	return ""
}

func isNoDeliveryPlan(batches []board.ReviewPlanBatch) bool {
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

func closedDeliveryCommit(plan *board.ReviewPlan) string {
	if plan == nil || len(plan.Batches) == 0 || isNoDeliveryPlan(plan.Batches) {
		return ""
	}
	return plan.Batches[len(plan.Batches)-1].TargetCommit
}

func integrationCompletedFor(value api.Integration, taskID string, generation uint64, targetRef, commit string) bool {
	if value.Phase != "integrated" || value.Status != api.ClaimReleased || value.Request.Purpose != "deliver" {
		return false
	}
	if targetRef != "" && value.Request.TargetRef != targetRef {
		return false
	}
	if commit != "" && value.Request.Commit != commit {
		return false
	}
	for _, m := range value.Request.Members {
		if m.TaskID == taskID && m.Generation == generation && m.DeliveryCommit != "" {
			return true
		}
	}
	return false
}

func hasWithdrawalPending(pending []string) bool {
	for _, item := range pending {
		if strings.HasPrefix(item, "withdrawal:") {
			return true
		}
	}
	return false
}
