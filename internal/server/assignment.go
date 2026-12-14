package server

import (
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
	// Authorization sees the matched path. Do not let a legacy filename alias
	// name a different policy resource than the card this request would write.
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
		extension := p.taskTransaction(scope, operation, req, id, nil, nil, false, func(tx *board.Transaction, task *api.Task) error {
			updated = *task
			prevAssignee := ""
			if prevSnap, snapErr := tx.Snapshot(id); snapErr == nil {
				prevAssignee = board.MetadataFrom(prevSnap.Text, board.FieldAssignee)
			}
			nextAssignee := board.MetadataFrom(task.Text, board.FieldAssignee)
			ev, err := newTaskAssignedEvent(p.info, *task, prevAssignee, nextAssignee, scope.origin, scope.eventActor(""), p.server.now())
			if err != nil {
				return err
			}
			return p.stageOutboxBatch(tx, []api.Event{ev})
		})
		if err := board.Assign(p.board, id, req.Assignee, req.ExpectedRevision, extension); err != nil {
			return outcome{err: err}
		}
		return outcome{status: http.StatusOK, body: updated}
	}
	// The receipt is staged with the card, so a pending intent has no write
	// to infer from a later revision or assignee.
	return p.idempotent(scope, operation, req, run, func() (outcome, bool) { return outcome{}, false })
}
