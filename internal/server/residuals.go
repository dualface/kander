package server

import (
	"errors"
	"net/http"
	"net/url"
	"path/filepath"
	"strconv"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/statemachine/residualledger"
)

const residualsRoute = "/api/v1/projects/{project}/residuals"

// residualActivationFile keeps the activation time of the residual ledger
// beside the project policy, outside the board, so an empty project's board
// stays empty for an import.
var residualActivationFile = filepath.Join("control", "residual-activation.json")

// openResidualActivation reads the activation time of the project's residual
// ledger and writes it the first time the server opens the project with this
// version. A stored time is never changed.
func (p *project) openResidualActivation() error {
	var a board.ResidualActivation
	found, err := readJSON(p.root, residualActivationFile, &a)
	if err != nil {
		return err
	}
	switch decideResidualActivation(found, a) {
	case residualledger.ActivationActionWriteOnce:
		a = board.NewResidualActivation()
		if err := writeJSON(p.root, residualActivationFile, a); err != nil {
			return err
		}
	case residualledger.ActivationActionKeepExisting:
	default:
		return errors.New(config.Text("server.residual_activation_damaged", residualActivationFile, p.info.Name))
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
		filter, err := parseResidualFilter(r.URL.Query())
		if err != nil {
			return outcome{err: err}
		}
		items, err := board.ListResiduals(p.board, filter)
		return result(http.StatusOK, api.ResidualList{Items: items}, err)
	})
	s.projectRoute(mux, "GET "+residualsRoute+"/{item}", func(p *project, r *http.Request) outcome {
		detail, err := board.ReadResidual(p.board, r.PathValue("item"))
		return result(http.StatusOK, detail, err)
	})
	// One route per author kind lets the host authorize proposals, human
	// decisions and leader decisions separately, as for decision records.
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
			return p.writeResiduals(scopeOf(r), "residual-triage-"+kind, input, func(tx *board.Transaction) (any, error) {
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
			return p.writeResiduals(scopeOf(r), "residual-accept-"+kind, input, func(tx *board.Transaction) (any, error) {
				records, err := tx.AcceptResidualProposals(kind, filter, actor, input.Decision, s.now())
				return api.ResidualTriageResult{Records: records}, err
			})
		})
	}
}

// residualActor selects the author of a residual write the way decision
// records do: the host's caller when an attribution hook is configured, the
// client's value otherwise. A hooked caller with a blank name is refused.
func residualActor(r *http.Request, client string) (string, error) {
	return decideResidualActor(r, client)
}

func parseResidualFilter(q url.Values) (board.ResidualFilter, error) {
	f := board.ResidualFilter{State: q.Get("state"), Task: q.Get("task"), Group: q.Get("group"), Categories: q["category"], Source: q.Get("source")}
	if value := q.Get("include_deferred"); value != "" {
		include, err := strconv.ParseBool(value)
		if err != nil {
			return f, apiError(api.CodeInvalidRequest, config.Text("server.residual_include_deferred_invalid"))
		}
		f.IncludeDeferred = include
	}
	return f, nil
}

// recordResiduals writes a card's completion record. On a card in working or
// review only the holder of its claim writes, as for its documents.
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
		lock := board.LockScope{Tasks: []string{id}, Groups: []string{serviceGroup, board.ResidualControlGroup}}
		err := p.boardTransaction(lock, func(tx *board.Transaction) error {
			if err := p.mutationGuard(id, h, false)(tx); err != nil {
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
			return p.stageOperationReceiptStatus(tx, scope, operation, input, http.StatusOK, body)
		})
		if err != nil {
			return outcome{err: err}
		}
		return outcome{status: http.StatusOK, body: body}
	}
	// The receipt commits with the ledger write; a pending receipt has no
	// mutation to infer.
	return p.idempotent(scope, operation, input, run, func() (outcome, bool) { return outcome{}, false })
}

// writeResiduals runs one project-level ledger write with its receipt.
func (p *project) writeResiduals(scope receiptScope, operation string, input any, apply func(*board.Transaction) (any, error)) outcome {
	if err := p.lockBoard(); err != nil {
		return outcome{err: err}
	}
	defer p.unlockBoard()
	run := func() outcome {
		var body any
		lock := board.LockScope{Groups: []string{serviceGroup, board.ResidualControlGroup}}
		err := p.boardTransaction(lock, func(tx *board.Transaction) error {
			var err error
			if body, err = apply(tx); err != nil {
				return err
			}
			if err := p.stageResidualLedgerEvent(tx, scope, operation, body, input); err != nil {
				return err
			}
			return p.stageOperationReceiptStatus(tx, scope, operation, input, http.StatusOK, body)
		})
		if err != nil {
			return outcome{err: err}
		}
		return outcome{status: http.StatusOK, body: body}
	}
	return p.idempotent(scope, operation, input, run, func() (outcome, bool) { return outcome{}, false })
}
