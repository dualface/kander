package server

import (
	"cmp"
	"net/http"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
)

func (s *Server) observationRoutes(mux *routeTable) {
	s.projectRoute(mux, "POST /api/v1/projects/{project}/tasks/{task}/observation", func(p *project, r *http.Request) outcome {
		var input api.AgentObservation
		if err := decode(r, &input); err != nil {
			return outcome{err: err}
		}
		if !checkObservationInput(input) {
			return outcome{err: apiError(api.CodeInvalidRequest, "invalid agent observation")}
		}
		id, err := board.NormalizeTaskID(r.PathValue("task"))
		if err != nil {
			return outcome{err: err}
		}
		if err := p.lockBoard(); err != nil {
			return outcome{err: err}
		}
		defer p.unlockBoard()
		h := holderOf(r)
		scope, operation := scopeOf(r), "observation:"+id
		// An observation keeps one receipt slot per execution, not one
		// receipt per key: the agents of every execution send one each round.
		presented, _ := h.forTask(id)
		slot := liveReceipt(operation, presented.token)
		return p.idempotentAt(slot, scope, operation, input, nil, func() outcome {
			var view api.ClaimView
			err := p.boardTransaction(board.LockScope{Groups: []string{serviceGroup}, Tasks: []string{id}}, func(tx *board.Transaction) error {
				claim, err := p.requireHolder(id, h)
				if err != nil {
					return err
				}
				snapshot, err := tx.Snapshot(id)
				if err != nil {
					return err
				}
				if !checkObservationClaimedState(claimedState(snapshot.Entry.State)) {
					return apiError(api.CodeLeaseInvalid, "execution has already left its claimed state")
				}
				prev := claim.Observation
				now := p.server.now()
				observation := input
				observation.ObservedAt = now
				claim.Observation = &observation
				if err := stageJSON(tx, "claims/"+id+".json", claim); err != nil {
					return err
				}
				if ev, emit, err := newClaimObservationChangedEvent(p.info, id, board.TaskGroupFrom(snapshot.Text), claim.Generation, prev, observation, scope.origin, scope.eventActor(cmp.Or(claim.Owner, h.clientID)), now); err != nil {
					return err
				} else if emit {
					if err := stageOutboxBatch(tx, []api.Event{ev}); err != nil {
						return err
					}
				}
				view = *claim.view(now)
				return p.stageReceiptAt(tx, slot, scope, operation, input, http.StatusOK, view)
			})
			return result(http.StatusOK, view, err)
		}, func() (outcome, bool) { return outcome{}, false })
	})
}
