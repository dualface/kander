package server

import (
	"context"
	"net/http"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/config"
)

func (p *project) assign(scope receiptScope, id string, req api.Assign) outcome {
	taskID, err := board.NormalizeTaskID(id)
	if err != nil {
		return outcome{err: err}
	}
	if !checkAssignHTTPGuard(taskID == id, true) {
		return outcome{err: apiError(api.CodeInvalidRequest, config.Text("board.invalid_task_id", id))}
	}
	if err := p.lockBoard(); err != nil {
		return outcome{err: err}
	}
	defer p.unlockBoard()
	operation := "assign:" + id
	run := func() outcome {
		var updated api.Task
		err := p.writeTx(context.Background(), func(tx *board.Tx) error {
			prevAssignee := ""
			if prevSnap, snapErr := tx.Snapshot(id); snapErr == nil {
				prevAssignee = board.MetadataFrom(prevSnap.Text, board.FieldAssignee)
			}
			if _, err := tx.Assign(id, req.Assignee, req.ExpectedRevision); err != nil {
				return err
			}
			var err error
			updated, err = p.commitTaskWrite(tx, scope, operation, req, id, nil, false, func(tx *board.Tx, task *api.Task) error {
				nextAssignee := board.MetadataFrom(task.Text, board.FieldAssignee)
				ev, err := newTaskAssignedEvent(p.info, *task, prevAssignee, nextAssignee, scope.origin, scope.eventActor(""), p.server.now())
				if err != nil {
					return err
				}
				return p.stageOutboxBatch(tx, []api.Event{ev})
			})
			return err
		})
		if err != nil {
			return outcome{err: err}
		}
		return outcome{status: http.StatusOK, body: updated}
	}
	return p.idempotent(scope, operation, req, run, func() (outcome, bool) { return outcome{}, false })
}
