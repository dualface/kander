package liveness

import (
	"context"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/remote"
)

func (s *subscription) readRemote(ctx context.Context) (subscriptionFacts, error) {
	facts := subscriptionFacts{observedAt: nowFn().UTC()}
	query := api.SnapshotQuery{Tasks: s.opts.Watch}
	ctx, cancel := context.WithTimeout(ctx, subscriptionReadTimeout)
	defer cancel()
	snapshot, err := s.service.Project.Snapshot(ctx, query)
	if err != nil {
		return facts, err
	}
	facts.scanned, err = board.RestoreView(snapshot.View)
	if err != nil {
		return facts, err
	}
	facts.observedAt = nowFn().UTC()
	facts.serverNow = snapshot.ObservedAt
	facts.claims = snapshot.Claims
	facts.flows = snapshot.Flows
	facts.cursor = snapshot.Cursor
	facts, err = s.expandFacts(facts)
	if err != nil {
		return facts, err
	}
	s.cursor = snapshot.Cursor
	return facts, nil
}

func remoteObservation(id string, facts subscriptionFacts) Report {
	text, _ := facts.scanned.Document(id)
	entry := facts.scanned.Entries[id]
	result := claimObservation(id, board.MetadataFrom(text, board.FieldOwner), facts.claims[id], facts.serverNow, facts.observedAt)
	result.Identity = identityFrom(entry, text)
	return result
}

func claimObservation(id, owner string, claim *api.ClaimView, serverNow, observedAt time.Time) Report {
	result := Report{TaskID: id, Agent: owner, Channel: "server"}
	agent := remote.ClaimAgent(claim, serverNow, observedAt)
	result.Status, result.RuntimeState, result.Detail, result.ObservationValid = agent.Status, agent.RuntimeState, agent.Reason, agent.Valid
	result.ObservedAt, _ = time.Parse(time.RFC3339Nano, agent.ObservedAt)
	return result
}

func changedClaims(previous, current subscriptionFacts) []string {
	var changed []string
	for _, id := range current.monitored {
		a, b := previous.claims[id], current.claims[id]
		if a == nil && b == nil {
			continue
		}
		if a == nil || b == nil || a.Generation != b.Generation || a.ExecutionID != b.ExecutionID || a.Status != b.Status {
			changed = append(changed, id)
			continue
		}
		old, new := "", ""
		if a.Observation != nil {
			old = a.Observation.Status
		}
		if b.Observation != nil {
			new = b.Observation.Status
		}
		if old != new {
			changed = append(changed, id)
		}
	}
	return changed
}
