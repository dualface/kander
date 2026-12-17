package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/statemachine/residualledger"
)

const residualsRoute = "/api/v1/projects/{project}/residuals"

func (p *project) openResidualActivation() error {
	var a board.ResidualActivation
	var found bool
	if err := p.readTx(context.Background(), func(r *board.ReadTx) error {
		raw, ok, err := r.GetMeta("residual_activation")
		if err != nil || !ok {
			return err
		}
		found = true
		if err := json.Unmarshal([]byte(raw), &a); err != nil {
			return errors.New(config.Text("server.residual_activation_damaged", "residual_activation", p.info.Name))
		}
		return nil
	}); err != nil {
		return err
	}
	switch decideResidualActivation(found, a) {
	case residualledger.ActivationActionWriteOnce:
		a = board.NewResidualActivation()
		raw, err := json.Marshal(a)
		if err != nil {
			return err
		}
		if err := p.writeTx(context.Background(), func(tx *board.Tx) error {
			return tx.SetMeta("residual_activation", string(raw))
		}); err != nil {
			return err
		}
	case residualledger.ActivationActionKeepExisting:
	default:
		return errors.New(config.Text("server.residual_activation_damaged", "residual_activation", p.info.Name))
	}
	p.residualActivation = a.ActivatedAt
	return nil
}

func (s *Server) registerResidualRoutes(mux *routeTable, task string) {
	s.projectRoute(mux, "PUT "+task+"/residuals", func(p *project, r *http.Request) outcome {
		var input api.ResidualRecord
		if err := decode(r, &input); err != nil {
			return outcome{err: err}
		}
		actor, err := residualActor(r, input.RecordedBy)
		if err != nil {
			return outcome{err: err}
		}
		input.RecordedBy = actor
		return p.recordResiduals(scopeOf(r), r.PathValue("task"), input, holderOf(r))
	})
	s.projectRoute(mux, "GET "+residualsRoute, func(p *project, r *http.Request) outcome {
		filter, err := parseResidualFilter(r.URL.RawQuery)
		if err != nil {
			return outcome{err: err}
		}
		var items []board.ResidualView
		err = p.readTx(r.Context(), func(rd *board.ReadTx) error {
			var e error
			items, e = rd.ListResiduals(filter)
			return e
		})
		return result(http.StatusOK, api.ResidualList{Items: items}, err)
	})
	s.projectRoute(mux, "GET "+residualsRoute+"/{item}", func(p *project, r *http.Request) outcome {
		var detail board.ResidualDetail
		err := p.readTx(r.Context(), func(rd *board.ReadTx) error {
			var e error
			detail, e = rd.ReadResidual(r.PathValue("item"))
			return e
		})
		return result(http.StatusOK, detail, err)
	})
	for _, kind := range []string{api.ResidualAuthorAgent, api.ResidualAuthorHuman, api.ResidualAuthorLeader} {
		s.projectRoute(mux, "POST "+residualsRoute+"/triage/"+kind, func(p *project, r *http.Request) outcome {
			var input api.ResidualTriageRequest
			if err := decode(r, &input); err != nil {
				return outcome{err: err}
			}
			actor, err := residualActor(r, input.RecordedBy)
			if err != nil {
				return outcome{err: err}
			}
			input.RecordedBy = actor
			return p.writeResiduals(scopeOf(r), "residual-triage-"+kind, input, func(tx *board.Tx) (any, error) {
				records, err := tx.TriageResiduals(kind, input.Records, actor, input.Decision, s.now())
				return api.ResidualTriageResult{Records: records}, err
			})
		})
	}
	for _, kind := range []string{api.ResidualAuthorHuman, api.ResidualAuthorLeader} {
		s.projectRoute(mux, "POST "+residualsRoute+"/accept/"+kind, func(p *project, r *http.Request) outcome {
			var input api.ResidualAcceptRequest
			if err := decode(r, &input); err != nil {
				return outcome{err: err}
			}
			actor, err := residualActor(r, input.RecordedBy)
			if err != nil {
				return outcome{err: err}
			}
			input.RecordedBy = actor
			filter := board.ResidualFilter{Categories: input.Categories, Task: input.Task}
			return p.writeResiduals(scopeOf(r), "residual-accept-"+kind, input, func(tx *board.Tx) (any, error) {
				records, err := tx.AcceptResidualProposals(kind, filter, actor, input.Decision, s.now())
				return api.ResidualTriageResult{Records: records}, err
			})
		})
	}
}

func residualActor(r *http.Request, client string) (string, error) {
	return decideResidualActor(r, client)
}

func parseResidualFilter(rawQuery string) (board.ResidualFilter, error) {
	q, queryErr := parseQueryValues(rawQuery)
	if queryErr != nil {
		return board.ResidualFilter{}, queryErr
	}
	state, err := singleQueryParam(q, "state")
	if err != nil {
		return board.ResidualFilter{}, err
	}
	task, err := singleQueryParam(q, "task")
	if err != nil {
		return board.ResidualFilter{}, err
	}
	group, err := singleQueryParam(q, "group")
	if err != nil {
		return board.ResidualFilter{}, err
	}
	source, err := singleQueryParam(q, "source")
	if err != nil {
		return board.ResidualFilter{}, err
	}
	includeDeferred, err := singleQueryParam(q, "include_deferred")
	if err != nil {
		return board.ResidualFilter{}, err
	}
	f := board.ResidualFilter{State: state, Task: task, Group: group, Categories: q["category"], Source: source}
	if includeDeferred != "" {
		include, parseErr := strconv.ParseBool(includeDeferred)
		if parseErr != nil {
			return f, apiError(api.CodeInvalidRequest, config.Text("server.residual_include_deferred_invalid"))
		}
		f.IncludeDeferred = include
	}
	return f, nil
}

func (p *project) recordResiduals(scope receiptScope, id string, input api.ResidualRecord, h holder) outcome {
	if _, err := canonicalTaskID(id); err != nil {
		return outcome{err: err}
	}
	if err := p.lockBoard(); err != nil {
		return outcome{err: err}
	}
	defer p.unlockBoard()
	operation := "residual-record:" + id
	run := func() outcome {
		var body api.ResidualRecordResult
		err := p.writeTx(context.Background(), func(tx *board.Tx) error {
			if err := p.mutationGuardTx(tx, id, h, false); err != nil {
				return err
			}
			items, err := tx.RecordResiduals(id, board.ResidualRecordInput{None: input.None, Items: input.Items, RecordedBy: input.RecordedBy, Authorization: input.Authorization}, p.server.now())
			if err != nil {
				return err
			}
			body = api.ResidualRecordResult{TaskID: id, Items: items}
			ev, err := newResidualRecordedEvent(p.info, id, input, len(items), scope.origin, scope.eventActor(input.RecordedBy), p.server.now())
			if err != nil {
				return err
			}
			if err := p.stageOutboxBatch(tx, []api.Event{ev}); err != nil {
				return err
			}
			return p.stageOperationReceiptStatusTx(tx, scope, operation, input, http.StatusOK, body)
		})
		if err != nil {
			return outcome{err: err}
		}
		return outcome{status: http.StatusOK, body: body}
	}
	return p.idempotent(scope, operation, input, run, func() (outcome, bool) { return outcome{}, false })
}

func (p *project) writeResiduals(scope receiptScope, operation string, input any, apply func(*board.Tx) (any, error)) outcome {
	if err := p.lockBoard(); err != nil {
		return outcome{err: err}
	}
	defer p.unlockBoard()
	run := func() outcome {
		var body any
		err := p.writeTx(context.Background(), func(tx *board.Tx) error {
			var err error
			if body, err = apply(tx); err != nil {
				return err
			}
			if err := p.stageResidualLedgerEvent(tx, scope, operation, body, input); err != nil {
				return err
			}
			return p.stageOperationReceiptStatusTx(tx, scope, operation, input, http.StatusOK, body)
		})
		if err != nil {
			return outcome{err: err}
		}
		return outcome{status: http.StatusOK, body: body}
	}
	return p.idempotent(scope, operation, input, run, func() (outcome, bool) { return outcome{}, false })
}
