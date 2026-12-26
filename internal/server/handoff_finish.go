package server

import (
	"context"
	"net/http"
	"slices"
	"strings"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
)

func (p *project) finishHandoff(scope receiptScope, id string, req api.HandoffFinishRequest) outcome {
	if scope.peerProtocol < api.FinishProtocolVersion {
		return outcome{err: apiError(api.CodeProtocolIncompatible, "handoff finish requires protocol 15")}
	}
	if canonical, err := board.NormalizeTaskID(id); err != nil || canonical != id || scope.clientID == "" {
		return outcome{err: tailRefusal()}
	}
	if err := p.lockBoard(); err != nil {
		return outcome{err: err}
	}
	defer p.unlockBoard()
	name := "handoff-finish:" + id
	return p.idempotent(scope, name, req, func() outcome {
		var out api.HandoffFinish
		err := p.writeTx(context.Background(), func(tx *board.Tx) error {
			f, ok, err := tx.GetHandoffFreeze(id)
			if err != nil {
				return err
			}
			if !ok || f.Binding != p.handoffBindingFact() || f.WorktreeClientID != scope.clientID {
				return tailRefusal()
			}
			if req.State == "blocked" {
				if err := p.writerBlocked(tx, scope, id, req); err != nil {
					return err
				}
				out.State, out.Reason = req.State, req.Reason
				return p.stageOperationReceiptTx(tx, scope, name, req, out)
			}
			if f.Role != board.HandoffRoleTail {
				return tailRefusal()
			}
			_, c, err := tx.HandoffOutcome(f)
			if err != nil {
				return err
			}
			if c == nil || c.ExecutionID != req.ExecutionID || c.Generation != req.Generation || c.Confirmation.Proof != req.Completion {
				return tailRefusal()
			}
			claim, held, err := p.readClaimTx(&tx.ReadTx, id)
			if err != nil {
				return err
			}
			payload := req
			payload.Proof = ""
			if !held || claim.Status != api.ClaimReleased || claim.ClientID != scope.clientID || claim.ExecutionID != c.ExecutionID || claim.Generation != c.Generation || !p.tailSignature(claim, "finish", scope.key, payload, req.Proof) {
				return tailRefusal()
			}
			prev, err := tx.HandoffFinish(id)
			if err != nil {
				return err
			}
			if !validFinish(c, prev, req) {
				return tailRefusal()
			}
			out = api.HandoffFinish{Revision: req.ExpectedRevision + 1, UpdatedAt: p.server.now(), State: req.State, Reason: req.Reason, Dismissals: req.Dismissals, Worktree: req.Worktree, Branch: req.Branch, Evidence: req.Evidence}
			err = handoffReport(&tx.ReadTx, *c, &out)
			if err != nil {
				return err
			}
			if err := tx.PutHandoffFinish(id, out); err != nil {
				return err
			}
			if err := p.finishEvents(tx, f, out, scope); err != nil {
				return err
			}
			return p.stageOperationReceiptTx(tx, scope, name, req, out)
		})
		return result(http.StatusOK, out, err)
	}, func() (outcome, bool) { return outcome{}, false })
}

func validFinish(c *board.HandoffCompletion, prev *api.HandoffFinish, req api.HandoffFinishRequest) bool {
	if prev == nil {
		prev = &api.HandoffFinish{}
	}
	if prev.Revision != req.ExpectedRevision || prev.State == "complete" || len(req.Dismissals) != len(c.Review.Cards)-1 {
		return false
	}
	safe := true
	for i, d := range req.Dismissals {
		rec := c.Review.Cards[i].Record
		if rec == nil || d.TaskID != rec.FromTaskID || d.ExecutionID != rec.FromExecutionID || d.Generation != rec.FromGeneration || d.ExecutionID == c.ExecutionID {
			return false
		}
		if !d.Safe() {
			if d.Result != "unconfirmed" && d.Result != "failed" {
				return false
			}
			safe = false
		}
	}
	for _, pair := range [][2]string{{prev.Worktree, req.Worktree}, {prev.Branch, req.Branch}, {prev.Evidence, req.Evidence}} {
		if pair[1] != "retained" && pair[1] != "removed" || pair[0] == "removed" && pair[1] != "removed" {
			return false
		}
	}
	if req.Worktree == "removed" && (prev.State != "cleaning" || !safe) || req.Branch == "removed" && req.Worktree != "removed" || req.Evidence == "removed" && req.Branch != "removed" {
		return false
	}
	if prev.State == "cleaning" && !slices.Equal(prev.Dismissals, req.Dismissals) {
		return false
	}
	switch req.State {
	case "complete":
		return safe && req.Reason == "" && req.Evidence == "removed"
	case "cleaning":
		return safe && req.Evidence == "retained" && (req.Reason == "" || req.Reason == "cleanup_unconfirmed")
	case "retained":
		return prev.State != "cleaning" && !safe && req.Reason == "dismissal_unconfirmed"
	}
	return false
}

func (p *project) finishEvents(tx *board.Tx, f board.HandoffChainFreeze, out api.HandoffFinish, scope receiptScope) error {
	events := make([]api.Event, 0, len(f.ChainMembers))
	for _, id := range f.ChainMembers {
		ev := baseEvent(p.info, api.EventHandoffChanged, api.EventTypeHandoffFinished, "handoff", f.TailTaskID, scope.origin, scope.eventActor(scope.clientID), out.UpdatedAt)
		ev.TaskID, ev.State = id, out.State
		event, err := buildEvent(ev, map[string]any{"tail": f.TailTaskID, "revision": out.Revision, "state": out.State, "reason": out.Reason, "summary": out.Summary, "report_command": "kander start report " + f.TailTaskID})
		if err != nil {
			return err
		}
		events = append(events, event)
	}
	return p.stageOutboxBatchWithOptions(tx, tx.OperationID()+":handoff-finish", events, false)
}

func (p *project) writerBlocked(tx *board.Tx, scope receiptScope, id string, req api.HandoffFinishRequest) error {
	switch req.Reason {
	case "", "writer_failed", api.CodeStopWriteRequired, "handoff_pending", "delivery_pending":
	default:
		sha, ok := strings.CutPrefix(req.Reason, "candidate_verification_required:")
		if !ok || !api.CommitSHA(sha) {
			return tailRefusal()
		}
	}
	c, held, err := p.readClaimTx(&tx.ReadTx, id)
	if err != nil {
		return err
	}
	proof := req.Proof
	req.Proof = ""
	if !held || !api.ClaimStands(c.Status) || c.StartOrderID == "" || c.ClientID != scope.clientID || c.Generation != req.Generation || c.ExecutionID != req.ExecutionID || !p.tailSignature(c, "finish", scope.key, req, proof) {
		return tailRefusal()
	}
	order, found, err := p.readOrderTx(&tx.ReadTx, c.StartOrderID)
	if err != nil {
		return err
	}
	if !found || !order.Shared || order.TaskID != id || order.AuthorizationID == "" {
		return tailRefusal()
	}
	a, found, err := tx.GetStartAuthorization(order.AuthorizationID)
	if err != nil {
		return err
	}
	st := a.Schedule[id]
	if !found || st.State != board.ScheduleConfirmed || st.OrderID != order.ID || st.ExecutionID != c.ExecutionID || st.Generation != c.Generation {
		return tailRefusal()
	}
	if st.Reason == req.Reason {
		return nil
	}
	st.Reason = req.Reason
	if err := p.scheduleEvent(tx, &a, id, st); err != nil {
		return err
	}
	return tx.PutStartAuthorization(a)
}
