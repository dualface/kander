package remote

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/statemachine/memberdelivery"
	"github.com/dualface/kander/v2/internal/statemachine/rosterassembly"
	"github.com/dualface/kander/v2/internal/workflow"
)

type IntegrationOptions struct {
	OperationID  string   `json:"operation_id"`
	Purpose      string   `json:"purpose"`
	TargetRef    string   `json:"target_ref"`
	Commit       string   `json:"commit"`
	GroupID      string   `json:"group_id,omitempty"`
	TaskID       string   `json:"task_id,omitempty"`
	Contributors []string `json:"contributors,omitempty"`

	ViaCommit string `json:"via_commit,omitempty"`
	Decision  string `json:"decision"`
}

func integrationFailure(id string, args ...any) error { return errors.New(config.Text(id, args...)) }

func validateIntegrationOptions(options IntegrationOptions) error {
	if !api.ValidIdentity(options.OperationID) || !api.IntegrationTarget(options.TargetRef) || !api.CommitSHA(options.Commit) || strings.TrimSpace(options.Decision) == "" {
		return integrationFailure("remote.integration_input_required")
	}
	purpose, known := workflow.Purpose(options.Purpose)
	if !known {
		return integrationFailure("remote.integration_input_required")
	}
	deliver := purpose == memberdelivery.PurposeDeliver
	id, err := board.NormalizeTaskID(options.TaskID)
	subject := memberdelivery.OptionSubject{Grouped: options.GroupID != "", ValidGroup: board.ValidTaskGroup(options.GroupID),
		HasTask: options.TaskID != "", CanonicalTask: err == nil && id == options.TaskID, Deliver: deliver}
	if !workflow.Allows(subject) ||
		!workflow.Allows(memberdelivery.OptionVia{Via: options.ViaCommit != "", ValidVia: api.CommitSHA(options.ViaCommit), Deliver: deliver}) ||
		!workflow.Allows(memberdelivery.OptionContributors{Assemble: purpose == memberdelivery.PurposeAssemble, HasContributors: len(options.Contributors) > 0}) {
		return integrationFailure("remote.integration_input_required")
	}
	return nil
}

func (s *Session) integrationRole(options IntegrationOptions) (Credential, error) {
	var value Credential
	var found bool
	var err error
	if options.GroupID != "" {
		value, found, err = s.CoordinatorCredential(options.GroupID)
	} else {
		value, found, err = s.Credential(options.TaskID)
	}
	if err != nil {
		return value, err
	}
	if !workflow.Allows(memberdelivery.Credential{Found: found, Lost: value.Lost, Grouped: options.GroupID != "", GroupCredential: value.ResourceKind == "group", CardCredential: value.ResourceKind == ""}) {
		return value, integrationFailure("remote.execution_holder_required")
	}
	if value.SharedWorktreeID != "" && (s.tail == nil || s.tail.run.ExecutionID != value.ExecutionID) {
		return value, sharedConflict()
	}
	return value, nil
}

func (s *Session) integrationGroupIDs(ctx context.Context, group string) ([]string, error) {
	snapshot, err := s.Project.Snapshot(ctx, api.SnapshotQuery{Groups: []string{group}})
	if err != nil {
		return nil, err
	}
	view, err := board.RestoreView(snapshot.View)
	if err != nil {
		return nil, err
	}
	membership := view.GroupMembership()
	if err := membership.ErrFor(group); err != nil {
		return nil, err
	}
	return membership.Groups[group], nil
}

func (s *Session) integrationMembers(ctx context.Context, options IntegrationOptions) ([]api.IntegrationMember, error) {
	ids := []string{options.TaskID}
	if options.GroupID != "" {
		var err error
		ids, err = s.integrationGroupIDs(ctx, options.GroupID)
		if err != nil {
			return nil, err
		}
	}
	if len(ids) == 0 {
		return nil, integrationFailure("remote.integration_members_changed")
	}
	remaining, err := s.Project.ReviewRemaining(ctx, ids)
	if err != nil {
		return nil, err
	}
	selected := map[string]bool{}
	for _, id := range options.Contributors {
		if !workflow.Allows(memberdelivery.Selection{Member: slices.Contains(ids, id), Duplicate: selected[id]}) {
			return nil, integrationFailure("remote.integration_members_changed")
		}
		selected[id] = true
	}
	var members []api.IntegrationMember
	var delivered bool
	for _, id := range slices.Sorted(slices.Values(ids)) {
		task, err := s.Project.Show(ctx, id)
		if err != nil {
			return nil, err
		}
		if board.TaskGroupFrom(task.Text) != options.GroupID {
			return nil, integrationFailure("remote.integration_members_changed")
		}
		member := api.IntegrationMember{TaskID: task.TaskID, Revision: task.Revision}
		if task.Claim != nil {
			member.Generation = task.Claim.Generation
		}
		contributes := workflow.Allows(memberdelivery.Contributes{
			Selected: selected[id], Deliver: options.Purpose == "deliver", Remaining: slices.Contains(remaining, id),
			Grouped: options.GroupID != "", Historical: board.HistoricalDelivery(task.State, task.Text),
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
	if !workflow.Allows(memberdelivery.ClientDeliveries{Deliver: options.Purpose == "deliver", Grouped: options.GroupID != "", HasContributor: delivered}) {
		return nil, integrationFailure("remote.integration_no_contributor", options.GroupID)
	}
	return members, nil
}

func (s *Session) refreshRosterObservation(ctx context.Context, dir string, attempt *integrationAttempt) (bool, error) {
	req := &attempt.Request
	members, err := s.rosterVersionsCurrent(ctx, *req, true)
	if err != nil {
		return false, err
	}
	obs, err := s.Project.IntegrationObservation(ctx, api.IntegrationID(req.TargetRef))
	if err != nil {
		return false, err
	}
	target, err := s.integrationTarget(ctx, dir, req.TargetRef)
	if err != nil {
		return false, err
	}
	var generation, revision uint64
	if known := obs.Integration; known != nil {
		generation, revision = known.Generation, known.Revision
	}
	_, ok := rosterassembly.Step(rosterassembly.State{}, rosterassembly.Refresh{
		Unclaimed: !attempt.Claimed, Target: target == req.ExpectedTarget, Members: members,
		Generation: generation == req.ExpectedGeneration, Revision: revision == req.ExpectedRevision,
	}, rosterassembly.Params{})
	if ok {
		req.ObservationTicket = obs.Ticket
		attempt.Key = client.NewKey()
	}
	return ok, nil
}

func (s *Session) rosterVersionsCurrent(ctx context.Context, req api.IntegrationRequest, exact bool) (bool, error) {
	expected := make(map[string]api.IntegrationMember, len(req.Members))
	for _, m := range req.Members {
		expected[m.TaskID] = m
	}
	if len(expected) != len(req.Members) {
		return false, nil
	}
	matches := func(observed api.TaskSummary) bool {
		m, found := expected[observed.TaskID]
		if !found || observed.TaskGroup != req.GroupID {
			return false
		}
		var gen uint64
		if observed.Claim != nil {
			gen = observed.Claim.Generation
		}
		bound := workflow.Allows(memberdelivery.VersionBound{Exact: exact, Deliver: req.Purpose == "deliver", Named: m.DeliveryCommit != ""})
		if !workflow.Allows(memberdelivery.SameVersion{Bound: bound, Revision: observed.Revision == m.Revision, Generation: gen == m.Generation}) {
			return false
		}
		delete(expected, m.TaskID)
		return true
	}
	query := api.TaskListOptions{Group: req.GroupID, Limit: api.RosterPartLimit}
	for {
		page, err := s.Project.ListWithOptions(ctx, query)
		if api.IsCode(err, api.CodeForbidden) {

			ids, err := s.integrationGroupIDs(ctx, req.GroupID)
			if err != nil {
				return false, err
			}
			if len(ids) != len(req.Members) {
				return false, nil
			}
			for _, m := range req.Members {
				expected[m.TaskID] = m
			}
			for _, id := range ids {
				if _, ok := expected[id]; !ok {
					return false, nil
				}
				task, err := s.Project.Show(ctx, id)
				if err != nil {
					return false, err
				}
				if task.TaskID != id || !matches(api.TaskSummary{TaskID: id, TaskGroup: board.TaskGroupFrom(task.Text), Revision: task.Revision, Claim: task.Claim}) {
					return false, nil
				}
			}
			return len(expected) == 0, nil
		}
		if err != nil {
			return false, err
		}
		for _, observed := range page.Tasks {
			if !matches(observed) {
				return false, nil
			}
		}
		if page.NextCursor == "" {
			return len(expected) == 0, nil
		}
		query.Cursor = page.NextCursor
	}
}
