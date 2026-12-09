package remote

import (
	"context"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/statemachine/memberdelivery"
	"github.com/dualface/kander/v2/internal/statemachine/rosterassembly"
	"github.com/dualface/kander/v2/internal/workflow"
)

// Refresh only after the service definitively refused the claim. A transport
// error must retry the journal's original key and bytes to recover a lost grant.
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

// Compare the entire group with bounded list responses. The final claim
// independently verifies all versions under the service transaction lock.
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
			// The host can authorize the group snapshot and individual cards
			// independently of project enumeration. Recheck the whole roster.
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
