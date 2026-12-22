package review

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
)

type openResult struct {
	PlanID       string            `json:"plan_id"`
	BatchID      string            `json:"batch_id"`
	Base         string            `json:"base"`
	TargetCommit string            `json:"target_commit"`
	Requirements map[string]string `json:"requirements"`
	Created      bool              `json:"created"`
	CardRevision uint64            `json:"card_revision,omitzero"`
}

func newOpenCommand() *cobra.Command {
	var roleFlags, decisionFlags []string
	var base string
	var requirements, decisions map[string]string
	c := command.RequireProject(&cobra.Command{
		Use:  "open <absolute-CWD> <task-id>",
		Args: command.Args(2, 2),
		PreRunE: func(c *cobra.Command, _ []string) error {
			if c.Flags().Changed("base") && !isFullCommitSHA(base) {
				return command.Usage("review.skip_base_invalid", command.Escape(base))
			}
			var err error
			if requirements, err = openRequirements(roleFlags); err != nil {
				return err
			}
			decisions, err = requirementDecisions(decisionFlags)
			return err
		},
		RunE: func(_ *cobra.Command, args []string) error {
			taskID, err := board.NormalizeTaskID(args[1])
			if err != nil {
				return command.Exit(dispositionFailure(err))
			}
			return runEvidenceSession(args[0], func(ctx context.Context, s evidenceSession) (any, error) {
				return executeReviewOpen(ctx, s, taskID, base, requirements, decisions)
			})
		},
	})
	c.Flags().StringArrayVar(&roleFlags, "role", nil, "")
	command.Once(c.Flags(), &base, "base", "")
	c.Flags().StringArrayVar(&decisionFlags, "requirement-decision", nil, "")
	return c
}

func openRequirements(values []string) (map[string]string, error) {
	requirements := map[string]string{}
	for _, value := range values {
		role, requirement, ok := strings.Cut(value, "=")
		requirement = strings.TrimSpace(requirement)
		reason, notApplicable := strings.CutPrefix(requirement, "N/A:")
		switch {
		case !ok || requirement != "required" && (!notApplicable || strings.TrimSpace(reason) == ""):
			return nil, command.Usage("review.open_role_format", command.Escape(value))
		case !slices.Contains(config.ReviewRoles, role):
			return nil, command.Usage("review.open_role_name", command.Escape(role))
		case requirements[role] != "":
			return nil, command.Usage("review.open_role_repeated", role)
		}
		if notApplicable {
			requirement = "N/A: " + strings.TrimSpace(reason)
		}
		requirements[role] = requirement
	}
	required := false
	for _, role := range config.ReviewRoles {
		if requirements[role] == "" {
			return nil, command.Usage("review.open_role_missing", role)
		}
		required = required || requirements[role] == "required"
	}
	if !required {
		return nil, command.Usage("review.open_no_required_role")
	}
	return requirements, nil
}

func openPlanIDs(taskID, text string) (planID, batchID string) {
	planID = "open-" + board.TaskCycle(taskID, text)[:32]
	return planID, planID + "-b1"
}

func executeReviewOpen(ctx context.Context, s evidenceSession, taskID, flagBase string, requirements, decisions map[string]string) (openResult, error) {
	task, err := s.Project.Show(ctx, taskID)
	if err != nil {
		return openResult{}, err
	}
	if task.State != "working" {
		return openResult{}, newGate(2, "review.open_not_working", taskID, task.State)
	}
	if task.HandoffBase != "" || task.Flow != nil && task.Flow.Next != "" {
		return openResult{}, newGate(2, "review.open_shared_chain", taskID)
	}
	if task.Claim == nil || strings.TrimSpace(task.Claim.Owner) == "" {
		return openResult{}, newGate(2, "review.open_missing_owner", taskID)
	}
	planID, batchID := openPlanIDs(taskID, task.Text)
	progressRaw, err := s.Project.ReviewProgress(ctx, taskID)
	progress, err := unmarshalJSON[board.ReviewProgress](progressRaw, err)
	if err != nil {
		return openResult{}, err
	}
	switch progress.PlanID {
	case "":
	case planID:
		return existingOpenPlan(ctx, s, task, planID, requirements)
	default:
		return openResult{}, newGate(2, "review.open_existing_plan", taskID, progress.PlanID)
	}
	base, target, err := resolveSkipTargets(s.cwd, s.Info.Remote != "", recordedSkipBaseline(s.Session, task), flagBase)
	if err != nil {
		return openResult{}, err
	}
	if base == target {
		return openResult{}, newGate(2, "review.open_no_commits", taskID)
	}
	var basis []string
	for _, role := range slices.Sorted(maps.Keys(requirements)) {
		basis = append(basis, role+": "+requirements[role])
	}
	plan := board.ReviewPlan{
		Schema:         1,
		PlanID:         planID,
		Author:         strings.TrimSpace(task.Claim.Owner),
		Basis:          strings.Join(basis, "; "),
		CWD:            s.cwd,
		ReportLanguage: planReportLanguage(task, s.cfg),
		TaskIDs:        []string{taskID},
		Batches: []board.ReviewPlanBatch{{
			BatchID:              batchID,
			TaskIDs:              []string{taskID},
			Base:                 base,
			TargetCommit:         target,
			Requirements:         requirements,
			RequirementDecisions: decisions,
		}},
	}
	if err := validatePlanGit(plan); err != nil {
		return openResult{}, err
	}
	attachPlanDeliveryStats(ctx, s.cwd, &plan, s.Client.Protocol() >= deliveryStatsProtocol)
	if _, err := sendReviewPlan(ctx, s.Session, plan); err != nil {
		return openResult{}, err
	}
	return openResult{PlanID: planID, BatchID: batchID, Base: base, TargetCommit: target, Requirements: requirements, Created: true, CardRevision: cardRevision(ctx, s.Session, plan.TaskIDs)}, nil
}

func existingOpenPlan(ctx context.Context, s evidenceSession, task api.Task, planID string, requirements map[string]string) (openResult, error) {
	var plan board.ReviewPlan
	if err := readRemoteResource(ctx, s.Session, "plans", planID, &plan); err != nil {
		return openResult{}, err
	}
	batch := plan.Batches[0]
	if !maps.Equal(batch.Requirements, requirements) {
		recorded, err := json.Marshal(batch.Requirements)
		if err != nil {
			return openResult{}, err
		}
		return openResult{}, newGate(2, "review.open_other_requirements", task.TaskID, planID, string(recorded))
	}
	return openResult{PlanID: planID, BatchID: batch.BatchID, Base: batch.Base, TargetCommit: batch.TargetCommit, Requirements: batch.Requirements, CardRevision: task.Revision}, nil
}
