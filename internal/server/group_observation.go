package server

import (
	"cmp"
	"net/http"
	"strings"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
)

// updateGroupLease applies one holder write to a group lease. Its receipt is
// kept at at.
func (p *project) updateGroupLease(at receiptAt, scope receiptScope, group, operation string, input any, h holder, event groupEvent, update func(*claimRecord) (api.Event, bool, error)) outcome {
	if err := p.lockBoard(); err != nil {
		return outcome{err: err}
	}
	defer p.unlockBoard()
	return p.idempotentAt(at, scope, operation, input, nil, func() outcome {
		var view api.ClaimView
		err := p.boardTransaction(board.LockScope{Groups: []string{serviceGroup}}, func(tx *board.Transaction) error {
			c, err := p.groupLease(group, h)
			if err != nil {
				return err
			}
			if !c.step(event) {
				return c.holderError()
			}
			claim := c.record
			ev, emit, err := update(&claim)
			if err != nil {
				return err
			}
			if err := stageJSON(tx, groupClaimName(group), claim); err != nil {
				return err
			}
			if emit {
				if err := stageOutboxBatch(tx, []api.Event{ev}); err != nil {
					return err
				}
			}
			view = *p.groupClaimView(claim)
			return p.stageReceiptAt(tx, at, scope, operation, input, http.StatusOK, api.Renewal{Claim: view})
		})
		return result(http.StatusOK, api.Renewal{Claim: view}, err)
	}, func() (outcome, bool) { return outcome{}, false })
}
func (p *project) observeGroup(r *http.Request) outcome {
	var observation api.AgentObservation
	if err := decode(r, &observation); err != nil {
		return outcome{err: err}
	}
	if !checkObservationInput(observation) {
		return outcome{err: apiError(api.CodeInvalidRequest, "invalid coordinator observation")}
	}
	group, h := r.PathValue("group"), holderOf(r)
	// Like a task observation, one receipt slot per coordinator execution.
	scope, operation := scopeOf(r), "group-observation:"+group
	return p.updateGroupLease(liveReceipt(operation, h.token), scope, group, operation, observation, h, observeGroupEvent(observation.Status == "stopped"), func(claim *claimRecord) (api.Event, bool, error) {
		prev := claim.Observation
		now := p.server.now()
		observation.ObservedAt = now
		claim.Observation = &observation
		if observation.Status == "stopped" {
			claim.Status = api.ClaimLost
			claim.ExpiresAt = now
		}
		return newGroupObservationChangedEvent(p.info, group, claim.Generation, prev, observation, scope.origin, scope.eventActor(cmp.Or(claim.Owner, h.clientID)), now)
	})
}
func (p *project) releaseGroup(r *http.Request) outcome {
	var input api.GroupRelease
	if err := decode(r, &input); err != nil {
		return outcome{err: err}
	}
	group := r.PathValue("group")
	if input.GroupID != group || strings.TrimSpace(input.Decision) == "" || strings.TrimSpace(input.Reason) == "" {
		return outcome{err: apiError(api.CodeInvalidRequest, "group release needs its identity, reason and decision")}
	}
	h := holderOf(r)
	scope, operation := scopeOf(r), "group-release:"+group
	return p.updateGroupLease(scope.receipt(operation), scope, group, operation, input, h, releaseGroupEvent, func(claim *claimRecord) (api.Event, bool, error) {
		claim.Status = api.ClaimReleased
		ev, err := newGroupReleasedEvent(p.info, group, *claim, scope.origin, scope.eventActor(cmp.Or(claim.Owner, h.clientID)), p.server.now())
		return ev, err == nil, err
	})
}
