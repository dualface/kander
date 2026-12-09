package remote

import (
	"context"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/statemachine/rosterassembly"
)

// Refresh only after the service definitively refused the claim. A transport
// error must retry the journal's original key and bytes to recover a lost grant.
func (s *Session) refreshRosterObservation(ctx context.Context, dir string, attempt *integrationAttempt) (bool, error) {
	req := &attempt.Request
	members, err := s.integrationScopeCurrent(ctx, *req)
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
