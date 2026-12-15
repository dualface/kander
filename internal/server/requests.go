package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/statemachine/serverproposal"
)

var checkFixProposal = (*board.Tx).CheckDispatchFixProposal

var requestKinds = []string{api.RequestFix, api.RequestSync, api.RequestWrapUp, api.RequestReview, api.RequestStop, api.RequestNote}

func requestID(key string) string { return api.CollaborationRequestID(key) }

func requestName(task, id string) string { return "requests/" + task + "/" + id + ".json" }

func (p *project) readRequestsTx(r *board.ReadTx, task string) ([]api.CollabRequest, error) {
	prefix := "requests/" + task + "/"
	docs, err := r.ListGroupDocuments(serviceGroup, prefix)
	if err != nil {
		return nil, err
	}
	out := []api.CollabRequest{}
	for _, doc := range docs {
		name := strings.TrimPrefix(doc, prefix)
		if strings.Contains(name, "/") || !strings.HasSuffix(name, ".json") {
			continue
		}
		var request api.CollabRequest
		if _, err := p.readServiceJSON(r, doc, &request); err != nil {
			return nil, err
		}
		out = append(out, request)
	}
	slices.SortFunc(out, func(a, b api.CollabRequest) int { return a.CreatedAt.Compare(b.CreatedAt) })
	return out, nil
}

func (p *project) requests(id string) ([]api.CollabRequest, error) {
	id, err := board.NormalizeTaskID(id)
	if err != nil {
		return nil, err
	}
	var out []api.CollabRequest
	err = p.readTx(context.Background(), func(r *board.ReadTx) error {
		var e error
		out, e = p.readRequestsTx(r, id)
		return e
	})
	return out, err
}

func (p *project) requestWrite(scope receiptScope, operation, id string, payload any, produce func(*board.Tx) (api.CollabRequest, bool, string, error), status int) outcome {
	return p.idempotent(scope, operation, payload, func() outcome {
		var request api.CollabRequest
		err := p.writeTx(context.Background(), func(tx *board.Tx) error {
			var (
				changed       bool
				fallbackActor string
				err           error
			)
			request, changed, fallbackActor, err = produce(tx)
			if err != nil {
				return err
			}
			if err := p.putServiceJSON(tx, requestName(id, request.ID), request); err != nil {
				return err
			}
			if changed {
				var ev api.Event
				if status == http.StatusCreated {
					ev, err = newRequestCreatedEvent(p.info, request, scope.origin, scope.eventActor(fallbackActor), p.server.now())
				} else {
					ev, err = newRequestAnsweredEvent(p.info, request, scope.origin, scope.eventActor(fallbackActor), p.server.now())
				}
				if err != nil {
					return err
				}
				if err := p.stageOutboxBatch(tx, []api.Event{ev}); err != nil {
					return err
				}
			}
			return p.stageOperationReceiptStatusTx(tx, scope, operation, payload, status, request)
		})
		if err != nil {
			return outcome{err: err}
		}
		return outcome{status: status, body: request}
	}, func() (outcome, bool) { return outcome{}, false })
}

func checkRequestShape(input api.NewCollabRequest) error {
	switch {
	case !slices.Contains(requestKinds, input.Kind):
		return apiError(api.CodeInvalidRequest, fmt.Sprintf("unknown request kind %q", input.Kind))
	case !api.ValidIdentity(input.FromClient):
		return apiError(api.CodeInvalidRequest, "request needs a valid client identity")
	case strings.TrimSpace(input.Message) == "":
		return apiError(api.CodeInvalidRequest, "request needs a message")
	case len(input.Message) > api.MaxRequestMessage:
		return apiError(api.CodeInvalidRequest, "request message exceeds 64 KiB")
	case input.Kind == api.RequestNote && input.Dispatch != nil:
		return apiError(api.CodeInvalidRequest, "a note request carries no dispatch")
	case input.Kind == api.RequestWrapUp && (input.Dispatch == nil || input.Dispatch.Kind != "wrap-up"):
		return apiError(api.CodeInvalidRequest, "a wrap-up request needs a wrap-up dispatch")
	}
	return nil
}

func (p *project) createRequest(scope receiptScope, id string, input api.NewCollabRequest) outcome {
	if err := checkRequestShape(input); err != nil {
		return outcome{err: err}
	}
	if input.AcceptWithin != 0 && (input.Dispatch == nil || input.AcceptWithin <= 0 || input.AcceptWithin > api.DurationOf(24*time.Hour) || !input.Dispatch.CreatedAt.IsZero() || !input.Dispatch.ConfirmBy.IsZero()) {
		return outcome{err: apiError(api.CodeInvalidRequest, "relative acceptance window requires an unstamped dispatch and a duration of at most 24 hours")}
	}
	normalized, err := board.NormalizeTaskID(id)
	if err != nil {
		return outcome{err: err}
	}
	if err := p.lockBoard(); err != nil {
		return outcome{err: err}
	}
	defer p.unlockBoard()
	return p.requestWrite(scope, "request:"+normalized, normalized, input, func(tx *board.Tx) (api.CollabRequest, bool, string, error) {
		var request api.CollabRequest
		task, err := tx.Snapshot(normalized)
		if err != nil {
			return request, false, "", err
		}
		frame := newRequestFrame(0, task.Revision, nil)
		if input.Dispatch != nil {
			if input.Dispatch.Message != input.Message {
				return request, false, "", apiError(api.CodeInvalidRequest, "dispatch proposal message differs from its visible request")
			}
			if !newRequestKernel(frame, nil).accepts(frame.bindEvent(input.Dispatch.TaskID == normalized, input.CardRevision)) {
				return request, false, "", apiError(api.CodeRevisionConflict, bindRefusal(input.Dispatch.TaskID, normalized, input.CardRevision, task.Revision))
			}
			raw, err := json.Marshal(input.Dispatch)
			if err != nil || len(raw) > 512<<10 {
				return request, false, "", apiError(api.CodeInvalidRequest, "dispatch request exceeds its evidence bound")
			}
		}
		claim, found, err := p.readClaimTx(&tx.ReadTx, normalized)
		if err != nil {
			return request, false, "", err
		}
		standing, err := p.standing(claim, found, input.TargetGeneration)
		if err != nil {
			return request, false, "", err
		}
		facts := claimFacts{held: claimedState(task.Entry.State), active: found && claim.Status == api.ClaimActive, standing: standing}
		frame = newRequestFrame(claim.Generation, task.Revision, nil)
		create := frame.createEvent(facts, input.TargetGeneration, input.Dispatch != nil, input.CardRevision)
		if !newRequestKernel(frame, nil).step(create) {
			if !facts.held || !facts.active {
				return request, false, "", apiError(api.CodeClaimRequired, "task has no holder to answer a request")
			}
			return request, false, "", apiError(api.CodeLeaseInvalid, "request target generation is not the claim's")
		}
		newID := requestID(scope.key)
		if taken, err := p.requestIDTakenTx(&tx.ReadTx, newID); err != nil || taken {
			if err == nil {
				err = apiError(api.CodeIdempotencyMismatch, "idempotency key already created another request")
			}
			return request, false, "", err
		}
		if input.Dispatch != nil {
			previous, err := p.readRequestsTx(&tx.ReadTx, normalized)
			if err != nil {
				return request, false, "", err
			}
			found := proposalsOf(previous, input.Dispatch.ID)
			if slot := newProposalSlot(len(found)); !slot.step(serverproposal.Admit{}) {
				if !slot.accepts(serverproposal.Repeat{}) {
					return request, false, "", apiError(api.CodeInternal, "dispatch proposal slot refused a creation")
				}
				old := found[0]
				same := old.FromClient == input.FromClient && old.AcceptWithin == input.AcceptWithin && sameRequestedDispatch(old, input)
				oldFrame := newRequestFrame(claim.Generation, task.Revision, &old)
				if !newRequestKernel(oldFrame, &old).accepts(oldFrame.recreateEvent(facts, input.TargetGeneration, same)) {
					return request, false, "", apiError(api.CodeIdempotencyMismatch, "dispatch ID already identifies another immutable proposal")
				}
				return old, false, "", nil
			}
			if input.Dispatch.Kind == "fix" {
				if err := checkFixProposal(tx, *input.Dispatch); err != nil {
					return request, false, "", err
				}
			}
		}
		now := p.server.now()
		dispatch := input.Dispatch
		if dispatch != nil && input.AcceptWithin != 0 {
			copy := *dispatch
			copy.CreatedAt, copy.ConfirmBy = now, now.Add(input.AcceptWithin.Std())
			dispatch = &copy
		}
		return api.CollabRequest{AcceptWithin: input.AcceptWithin, Dispatch: dispatch, CardRevision: input.CardRevision, Revision: 1, ID: newID, TaskID: normalized, Kind: input.Kind, Message: input.Message, FromClient: input.FromClient, TargetGeneration: input.TargetGeneration, Status: api.RequestOpen, CreatedAt: now, UpdatedAt: now}, true, input.FromClient, nil
	}, http.StatusCreated)
}

func (p *project) requestIDTakenTx(r *board.ReadTx, id string) (bool, error) {
	docs, err := r.ListGroupDocuments(serviceGroup, "requests/")
	if err != nil {
		return false, err
	}
	suffix := "/" + id + ".json"
	for _, doc := range docs {
		if strings.HasSuffix(doc, suffix) {
			return true, nil
		}
	}
	return false, nil
}

func (p *project) answerRequest(scope receiptScope, id, requestID string, answer api.CollabAnswer, h holder) outcome {
	if !slices.Contains([]string{api.RequestAccepted, api.RequestDone, api.RequestRejected}, answer.Status) || !api.ValidIdentity(requestID) {
		return outcome{err: apiError(api.CodeInvalidRequest, "invalid request answer")}
	}
	normalized, err := board.NormalizeTaskID(id)
	if err != nil {
		return outcome{err: err}
	}
	if err := p.lockBoard(); err != nil {
		return outcome{err: err}
	}
	defer p.unlockBoard()
	return p.requestWrite(scope, "answer:"+normalized+":"+requestID, normalized, answer, func(tx *board.Tx) (api.CollabRequest, bool, string, error) {
		var request api.CollabRequest
		claim, err := p.requireHolderTx(&tx.ReadTx, normalized, h)
		if err != nil {
			return request, false, "", err
		}
		found, err := p.readServiceJSON(&tx.ReadTx, requestName(normalized, requestID), &request)
		if err != nil {
			return request, false, "", err
		}
		if !found {
			return request, false, "", apiError(api.CodeNotFound, "request does not exist")
		}
		now := p.server.now()
		leaseBad := request.TargetGeneration != claim.Generation || request.Status == api.RequestSuperseded
		expectedBad := answer.ExpectedRevision != 0 && answer.ExpectedRevision != request.Revision
		firstAcceptance := request.Dispatch != nil && request.Status == api.RequestOpen && answer.Status == api.RequestAccepted
		window := request.Dispatch == nil || request.Dispatch.ConfirmBy.IsZero() || now.Before(request.Dispatch.ConfirmBy)
		card := request.CardRevision
		if firstAcceptance && !leaseBad && !expectedBad && window {
			snapshot, err := tx.Snapshot(normalized)
			if err != nil {
				return request, false, "", err
			}
			card = snapshot.Revision
		}
		frame := newRequestFrame(claim.Generation, card, &request)
		same, change := frame.answerEvents(answerFacts{answer: answer, request: request, window: window, claim: claim.Generation, cardRevision: card})
		k := newRequestKernel(frame, &request)
		switch {
		case k.step(same):
			return request, false, "", nil
		case k.step(change):
			request.Status, request.Note, request.UpdatedAt = answer.Status, answer.Note, now
			request.Revision++
			return request, true, claim.Owner, nil
		case leaseBad:
			return request, false, "", apiError(api.CodeLeaseInvalid, "request targets another generation")
		case expectedBad:
			return request, false, "", apiError(api.CodeRevisionConflict, fmt.Sprintf("request revision changed: the answer has expected_revision %d, the request is at revision %d. Next step: read the request with kander request show %s %s --json, confirm that the answer still holds, and answer again", answer.ExpectedRevision, request.Revision, normalized, request.ID))
		case firstAcceptance && !window:
			return request, false, "", apiError(api.CodeEvidenceIncomplete, "dispatch proposal acceptance window has elapsed")
		case firstAcceptance && card != request.CardRevision:
			if _, err := tx.Expect(normalized, "", request.CardRevision); err != nil {
				return request, false, "", err
			}
		}
		return request, false, "", apiError(api.CodeRevisionConflict, "a settled request cannot change its answer")
	}, http.StatusOK)
}

func (p *project) stageSupersedeRequests(tx *board.Tx, task string, generation uint64) ([]api.CollabRequest, error) {
	requests, err := p.readRequestsTx(&tx.ReadTx, task)
	if err != nil {
		return nil, err
	}
	var superseded []api.CollabRequest
	for _, request := range requests {
		frame := newRequestFrame(generation, 0, &request)
		if !newRequestKernel(frame, &request).step(frame.supersedeEvent()) {
			continue
		}
		request.Status, request.UpdatedAt = api.RequestSuperseded, p.server.now()
		request.Revision++
		if err := p.putServiceJSON(tx, requestName(task, request.ID), request); err != nil {
			return nil, err
		}
		superseded = append(superseded, request)
	}
	return superseded, nil
}

func (p *project) recordSupersededRequests(generation uint64, origin eventOrigin, actor string, outbox *outboxCollector) func([]api.CollabRequest, error) error {
	return func(superseded []api.CollabRequest, err error) error {
		if err != nil {
			return err
		}
		for _, req := range superseded {
			ev, err := newRequestSupersededEvent(p.info, req, generation, origin, actor, req.UpdatedAt)
			if err != nil {
				return err
			}
			outbox.add(ev)
		}
		return nil
	}
}

func (p *project) stageSupersedeRequestsWithOutbox(tx *board.Tx, task string, generation uint64, origin eventOrigin, actor string, outbox *outboxCollector) error {
	return p.recordSupersededRequests(generation, origin, actor, outbox)(p.stageSupersedeRequests(tx, task, generation))
}

func sameRequestedDispatch(old api.CollabRequest, input api.NewCollabRequest) bool {
	stored := *old.Dispatch
	if input.AcceptWithin != 0 {
		stored.CreatedAt, stored.ConfirmBy = time.Time{}, time.Time{}
	}
	left, _ := json.Marshal(stored)
	right, _ := json.Marshal(input.Dispatch)
	return string(left) == string(right)
}

func bindRefusal(proposalTask, task string, named, current uint64) string {
	var parts []string
	if proposalTask != task {
		parts = append(parts, fmt.Sprintf("the proposal names task %s, the request path names task %s", board.RefusalTaskID(proposalTask), task))
	}
	if named != current {
		parts = append(parts, fmt.Sprintf("the request has card_revision %d, the card is at revision %d", named, current))
	}
	text := "dispatch request must bind the inspected card version"
	if len(parts) > 0 {
		text += ": " + strings.Join(parts, "; ")
	}
	return text + ". Next step: read the card with kander show --json " + task + " and propose again against its current revision"
}
