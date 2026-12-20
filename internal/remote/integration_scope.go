package remote

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/statemachine/memberdelivery"
	"github.com/dualface/kander/v2/internal/workflow"
)

type IntegrationOptions struct {
	OperationID string `json:"operation_id"`
	Purpose     string `json:"purpose"`
	TargetRef   string `json:"target_ref"`
	Commit      string `json:"commit"`

	TaskID string `json:"task_id,omitempty"`

	ViaCommit string `json:"via_commit,omitempty"`
	Decision  string `json:"decision"`
}

func integrationFailure(id string, args ...any) error { return errors.New(config.Text(id, args...)) }

func validateIntegrationOptions(options IntegrationOptions) error {
	if !api.ValidIdentity(options.OperationID) || !api.IntegrationTarget(options.TargetRef) || !api.CommitSHA(options.Commit) || strings.TrimSpace(options.Decision) == "" {
		return integrationFailure("remote.integration_input_required")
	}
	purpose, known := workflow.Purpose(options.Purpose)
	if !known || options.Purpose != "deliver" || strings.HasPrefix(options.TargetRef, "refs/heads/group/") {
		return integrationFailure("remote.integration_input_required")
	}
	deliver := purpose == memberdelivery.PurposeDeliver
	id, err := board.NormalizeTaskID(options.TaskID)
	subject := memberdelivery.OptionSubject{
		HasTask: options.TaskID != "", CanonicalTask: err == nil && id == options.TaskID, Deliver: deliver}
	if !workflow.Allows(subject) ||
		!workflow.Allows(memberdelivery.OptionVia{Via: options.ViaCommit != "", ValidVia: api.CommitSHA(options.ViaCommit), Deliver: deliver}) {
		return integrationFailure("remote.integration_input_required")
	}
	return nil
}

func (s *Session) integrationRole(options IntegrationOptions) (Credential, error) {
	var value Credential
	var found bool
	var err error
	value, found, err = s.Credential(options.TaskID)
	if err != nil {
		return value, err
	}
	if !workflow.Allows(memberdelivery.Credential{Found: found, Lost: value.Lost, CardCredential: value.ResourceKind == ""}) {
		return value, integrationFailure("remote.execution_holder_required")
	}
	if value.SharedWorktreeID != "" && (s.tail == nil || s.tail.run.ExecutionID != value.ExecutionID) {
		return value, sharedConflict()
	}
	return value, nil
}

func (s *Session) integrationMembers(ctx context.Context, options IntegrationOptions) ([]api.IntegrationMember, error) {
	ids := []string{options.TaskID}
	remaining, err := s.Project.ReviewRemaining(ctx, ids)
	if err != nil {
		return nil, err
	}
	var members []api.IntegrationMember
	var delivered bool
	for _, id := range slices.Sorted(slices.Values(ids)) {
		task, err := s.Project.Show(ctx, id)
		if err != nil {
			return nil, err
		}
		if board.TaskGroupFrom(task.Text) != "" {
			return nil, integrationFailure("remote.integration_members_changed")
		}
		member := api.IntegrationMember{TaskID: task.TaskID, Revision: task.Revision}
		if task.Claim != nil {
			member.Generation = task.Claim.Generation
		}
		contributes := workflow.Allows(memberdelivery.Contributes{
			Deliver: options.Purpose == "deliver", Remaining: slices.Contains(remaining, id),
			Historical: board.HistoricalDelivery(task.State, task.Text),
		})
		if contributes {
			var standing bool
			if task.Claim != nil {
				standing = api.ClaimStands(task.Claim.Status)
			}
			if !workflow.Allows(memberdelivery.ContributorStanding{InReview: task.State == "review", Standing: standing}) {
				if task.State == "review" {
					return nil, integrationFailure("remote.integration_delivery_stale", task.TaskID, options.Commit)
				}
				return nil, integrationFailure("remote.integration_delivery_required", task.TaskID, task.State, options.Commit)
			}
			if task.Delivery == nil || !task.Delivery.MatchesContribution(task.Delivery.Commit, task.Claim.ExecutionID, member.Generation) {
				return nil, integrationFailure("remote.integration_delivery_stale", task.TaskID, options.Commit)
			}
			member.DeliveryCommit = task.Delivery.Commit
		}
		members = append(members, member)
		delivered = delivered || member.DeliveryCommit != ""
	}
	if !workflow.Allows(memberdelivery.ClientDeliveries{Deliver: options.Purpose == "deliver", HasContributor: delivered}) {
		return nil, integrationFailure("remote.integration_members_changed")
	}
	return members, nil
}
