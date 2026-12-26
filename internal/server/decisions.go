package server

import (
	"context"
	"net/http"
	"strings"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/config"
)

func (s *Server) registerDecisionRoutes(mux *routeTable, task string) {
	s.projectRoute(mux, "GET "+task+"/decisions", func(p *project, r *http.Request) outcome {
		id, err := canonicalTaskID(r.PathValue("task"))
		if err != nil {
			return outcome{err: err}
		}
		var records []board.DecisionRecord
		err = p.readTx(r.Context(), func(rd *board.ReadTx) error {
			var e error
			records, e = rd.Decisions(id)
			return e
		})
		return result(http.StatusOK, api.DecisionList{Decisions: records}, err)
	})
	for _, kind := range []api.DecisionKind{api.DecisionHuman, api.DecisionLeader} {
		s.projectRoute(mux, "POST "+task+"/decisions/"+string(kind), func(p *project, r *http.Request) outcome {
			var input api.DecisionInput
			if err := decode(r, &input); err != nil {
				return outcome{err: err}
			}
			actor, err := attribution(r, input.RecordedBy)
			if err != nil {
				return outcome{err: err}
			}
			if _, hooked := r.Context().Value(attributionKey{}).(callerAttribution); hooked && !checkDecisionHTTPGuard(true, strings.TrimSpace(actor) != "") {
				return outcome{err: apiError(api.CodeAttributionRequired, config.Text("remote.error_attribution_required"))}
			}
			input.RecordedBy = actor
			id, scope := r.PathValue("task"), scopeOf(r)
			return p.writeDecision(id, scope, "decision-"+string(kind), input, http.StatusCreated, func(tx *board.Tx) (any, error) {
				return tx.RecordDecision(id, kind, input, s.now())
			})
		})
	}
	s.projectRoute(mux, "POST "+task+"/decision-mode", func(p *project, r *http.Request) outcome {
		var input api.SetDecisionMode
		if err := decode(r, &input); err != nil {
			return outcome{err: err}
		}
		id, scope := r.PathValue("task"), scopeOf(r)
		return p.writeDecision(id, scope, "decision-mode", input, http.StatusOK, func(tx *board.Tx) (any, error) {
			staged, err := tx.SetDecisionMode(id, input.Mode)
			if err != nil {
				return nil, err
			}
			return api.DecisionModeResult{TaskID: id, Mode: input.Mode, Revision: staged.Revision}, nil
		})
	})
}

func canonicalTaskID(id string) (string, error) {
	canonical, err := board.NormalizeTaskID(id)
	if err != nil {
		return "", err
	}
	if canonical != id {
		return "", apiError(api.CodeInvalidRequest, config.Text("board.invalid_task_id", id))
	}
	return canonical, nil
}

func (p *project) writeDecision(id string, scope receiptScope, action string, input any, status int, apply func(*board.Tx) (any, error)) outcome {
	_, err := canonicalTaskID(id)
	if action == "decision-mode" {
		if !checkDecisionModeHTTPGuard(err == nil) {
			return outcome{err: err}
		}
	} else if !checkDecisionHTTPGuard(err == nil, true) {
		return outcome{err: err}
	}
	if err := p.lockBoard(); err != nil {
		return outcome{err: err}
	}
	defer p.unlockBoard()
	operation := action + ":" + id
	run := func() outcome {
		var body any
		err := p.writeTx(context.Background(), func(tx *board.Tx) error {
			claim, _, err := p.readClaimTx(&tx.ReadTx, id)
			if err != nil {
				return err
			}
			var prevMode api.DecisionMode
			if action == "decision-mode" {
				if snap, snapErr := tx.Snapshot(id); snapErr == nil {
					prevMode = board.DecisionModeOf(snap.Text)
				}
			}
			body, err = apply(tx)
			if err != nil {
				return err
			}
			if staged, snapErr := tx.Snapshot(id); snapErr == nil {
				now := p.server.now()
				var ev api.Event
				switch res := body.(type) {
				case api.DecisionRecord:
					ev, err = newTaskDecisionRecordedEvent(p.info, staged, claim.Generation, res, scope.origin, scope.eventActor(res.RecordedBy), now)
				case api.DecisionModeResult:
					ev, err = newTaskDecisionModeChangedEvent(p.info, staged, claim.Generation, prevMode, res.Mode, scope.origin, scope.eventActor(""), now)
				}
				if err != nil {
					return err
				}
				if ev.Type != "" {
					if err := p.stageOutboxBatch(tx, []api.Event{ev}); err != nil {
						return err
					}
				}
			}
			return p.stageOperationReceiptStatusTx(tx, scope, operation, input, status, body)
		})
		if err != nil {
			return outcome{err: err}
		}
		return outcome{status: status, body: body}
	}
	return p.idempotent(scope, operation, input, run, func() (outcome, bool) { return outcome{}, false })
}
