package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/config"
)

const confirmOperation = "confirm:"

func confirmRequest(p *project, r *http.Request) outcome {
	var req api.Confirm
	if err := decode(r, &req); err != nil {
		return outcome{err: err}
	}
	if !checkConfirmHTTPGuard(true, req.ExpectedRevision != 0, true) {
		return outcome{err: apiError(api.CodeInvalidRequest, config.Text("remote.confirm_revision_required"))}
	}
	id, err := canonicalTaskID(r.PathValue("task"))
	if !checkConfirmHTTPGuard(err == nil, true, true) {
		return outcome{err: err}
	}
	actor, err := attribution(r, req.ConfirmedBy)
	if err != nil {
		return outcome{err: err}
	}
	if !checkConfirmHTTPGuard(true, true, strings.TrimSpace(actor) != "") {
		if _, hooked := r.Context().Value(attributionKey{}).(callerAttribution); hooked {
			return outcome{err: apiError(api.CodeAttributionRequired, config.Text("remote.error_attribution_required"))}
		}
		return outcome{err: apiError(api.CodeInvalidRequest, config.Text("board.confirmer_required"))}
	}
	return p.confirm(scopeOf(r), id, req, actor)
}

func (p *project) confirm(scope receiptScope, id string, req api.Confirm, actor string) outcome {
	if err := p.lockBoard(); err != nil {
		return outcome{err: err}
	}
	defer p.unlockBoard()
	operation := confirmOperation + id
	request := struct {
		Input api.Confirm
		Actor string
	}{req, actor}
	run := func() outcome {
		var task api.Task
		err := p.writeTx(context.Background(), func(tx *board.Tx) error {
			input := board.ConfirmInput{ExpectedRevision: req.ExpectedRevision, ConfirmedBy: actor, At: p.server.now()}
			if _, err := tx.ConfirmRequest(id, input); err != nil {
				return err
			}
			var err error
			task, err = p.commitTaskWrite(tx, scope, operation, request, id, nil, false, func(tx *board.Tx, staged *api.Task) error {
				ev, err := newTaskConfirmedEvent(p.info, *staged, scope.origin, scope.eventActor(actor), p.server.now())
				if err != nil {
					return err
				}
				return p.stageOutboxBatch(tx, []api.Event{ev})
			})
			return err
		})
		return result(http.StatusOK, task, err)
	}
	return p.idempotent(scope, operation, request, run, func() (outcome, bool) { return outcome{}, false })
}

func (p *project) requirePublishedConfirmation(id string, body json.RawMessage) error {
	var task api.Task
	if err := json.Unmarshal(body, &task); err != nil {
		return err
	}
	if task.TaskID != id || task.OperationID == "" {
		return errors.New("confirmation receipt does not identify its board operation")
	}
	return p.readTx(context.Background(), func(r *board.ReadTx) error {
		row, found, err := r.GetTaskRow(id)
		if err != nil {
			return err
		}
		if !found || row.Revision < task.Revision {
			return errors.New("confirmation operation is not published")
		}
		return nil
	})
}
