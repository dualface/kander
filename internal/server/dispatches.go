package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
)

func (p *project) dispatchWrite(scope receiptScope, action, task string, input api.DispatchCommand, h holder) outcome {
	if err := p.lockBoard(); err != nil {
		return outcome{err: err}
	}
	defer p.unlockBoard()
	operation := "dispatch:" + task + ":" + action
	return p.idempotent(scope, operation, input, func() outcome {
		var value board.Dispatch
		err := p.writeTx(context.Background(), func(tx *board.Tx) error {
			claim, err := p.requireHolderTx(&tx.ReadTx, task, h)
			if err != nil {
				return err
			}
			existing := false
			if action == "prepare" && input.Input != nil {
				_, err := tx.ReadDispatchFull(task, input.Input.ID)
				existing = err == nil
				if err != nil && !errors.Is(err, os.ErrNotExist) {
					return err
				}
			}
			if input.CardRevision != 0 {
				if _, err := tx.Expect(task, "", input.CardRevision); err != nil {
					return err
				}
			}
			var proposal *dispatchProposal
			if action == "prepare" && !existing {
				proposal, err = p.inspectDispatchProposal(tx, task, input, h)
				if err != nil {
					return err
				}
			}
			switch action {
			case "prepare":
				if input.Input == nil || input.Input.TaskID != task || input.CardRevision == 0 {
					return apiError(api.CodeInvalidRequest, "dispatch preparation needs its task input and card revision")
				}
				value, err = tx.PrepareDispatchFull(*input.Input)
			case "attempt":
				if input.CardRevision == 0 {
					return apiError(api.CodeInvalidRequest, "delivery attempt requires its observed card revision")
				}
				value, err = tx.BeginDispatchAttemptFull(task, input.DispatchID, input.Revision, input.CardRevision)
			case "reauthorize":
				var exits []board.WrapUpExitEvidence
				if input.Exit != nil {
					exits = append(exits, *input.Exit)
				}
				value, err = tx.ReauthorizeDispatchFull(task, input.DispatchID, input.Revision, exits)
			case "end":
				err = tx.EndDispatchFull(task, input.DispatchID, input.Revision, input.State, input.Reason, input.Decision)
				if err == nil {
					value, err = tx.ReadDispatchFull(task, input.DispatchID)
				}
			case "settle":
				err = tx.SettleDispatchFull(task, input.DispatchID, input.Revision)
				if err == nil {
					value, err = tx.ReadDispatchFull(task, input.DispatchID)
				}
			case "authorize-wrap-up":
				if input.Exit == nil {
					return apiError(api.CodeEvidenceIncomplete, "wrap-up authorization requires fresh exit evidence")
				}
				value, err = tx.AuthorizeDispatchWrapUpFull(task, input.DispatchID, input.Revision, input.Author, input.Reason, *input.Exit)
			default:
				return apiError(api.CodeInvalidRequest, "unsupported dispatch producer")
			}
			if err != nil {
				return err
			}
			for _, id := range tx.ChangedTaskIDs() {
				if _, err := p.requireHolderTx(&tx.ReadTx, id, h); err != nil {
					return err
				}
			}
			if w := value.Input.Evidence.WrapUp; w != nil && action != "end" && action != "settle" {
				if err := p.wrapUpIntegration(tx, task, h.generation, w.Git); err != nil {
					return err
				}
			}
			if err := p.stagePreparedProposal(tx, proposal); err != nil {
				return err
			}
			ev, err := newDispatchChangedEvent(p.info, action, task, h.generation, value, scope.origin, scope.eventActor(claim.Owner), p.server.now())
			if err != nil {
				return err
			}
			if err := p.stageOutboxBatch(tx, []api.Event{ev}); err != nil {
				return err
			}
			return p.stageOperationReceiptTx(tx, scope, operation, input, value)
		})
		if err != nil {
			return outcome{err: err}
		}
		return outcome{status: http.StatusOK, body: value}
	}, func() (outcome, bool) { return outcome{}, false })
}

func (p *project) missingDispatchTx(r *board.ReadTx, task, dispatchID string) error {
	if id, err := board.NormalizeTaskID(task); err == nil {
		if requests, err := p.readRequestsTx(r, id); err == nil {
			if proposals := proposalsOf(requests, dispatchID); len(proposals) > 0 {
				return apiError(api.CodeNotFound, fmt.Sprintf("dispatch does not exist: request %s proposed it and the holder has not prepared it; inspect it with kander request show %s %s", proposals[0].ID, id, proposals[0].ID))
			}
		}
	}
	return apiError(api.CodeNotFound, "dispatch does not exist")
}

func (s *Server) dispatchRoutes(mux *routeTable) {
	const base = "/api/v1/projects/{project}/tasks/{task}/dispatches"
	s.projectRoute(mux, "GET "+base+"/{dispatch}", func(p *project, r *http.Request) outcome {
		var value board.Dispatch
		err := p.readTx(r.Context(), func(rd *board.ReadTx) error {
			var e error
			value, e = rd.ReadDispatchFull(r.PathValue("task"), r.PathValue("dispatch"))
			if errors.Is(e, os.ErrNotExist) {
				e = p.missingDispatchTx(rd, r.PathValue("task"), r.PathValue("dispatch"))
			}
			return e
		})
		return result(http.StatusOK, value, err)
	})
	s.projectRoute(mux, "POST "+base+"/actions/{action}", func(p *project, r *http.Request) outcome {
		task, err := board.NormalizeTaskID(r.PathValue("task"))
		if err != nil {
			return outcome{err: err}
		}
		var input api.DispatchCommand
		if err := decode(r, &input); err != nil {
			return outcome{err: err}
		}
		return p.dispatchWrite(scopeOf(r), r.PathValue("action"), task, input, holderOf(r))
	})
	s.projectRoute(mux, "GET "+base+"/review-range", func(p *project, r *http.Request) outcome {
		var value board.ReviewGitEdge
		err := p.readTx(r.Context(), func(rd *board.ReadTx) error {
			var e error
			value, e = rd.DispatchReviewRange(r.PathValue("task"))
			return e
		})
		return result(http.StatusOK, value, err)
	})
	s.projectRoute(mux, "GET "+base+"/{dispatch}/validate", func(p *project, r *http.Request) outcome {
		err := p.readTx(r.Context(), func(rd *board.ReadTx) error {
			return rd.ValidateDispatchEvidence(r.PathValue("task"), r.PathValue("dispatch"))
		})
		return result(http.StatusOK, map[string]bool{"valid": err == nil}, err)
	})
}
