package server

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
)

var requestKinds = []string{api.RequestReview, api.RequestStop, api.RequestNote}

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

	}
	return nil
}

func (p *project) createRequest(scope receiptScope, id string, input api.NewCollabRequest) outcome {
	if err := checkRequestShape(input); err != nil {
		return outcome{err: err}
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
		claim, found, err := p.readClaimTx(&tx.ReadTx, normalized)
		if err != nil {
			return request, false, "", err
		}
		standing, err := p.standing(claim, found, input.TargetGeneration)
		if err != nil {
			return request, false, "", err
		}
		facts := claimFacts{held: claimedState(task.Entry.State), active: found && claim.Status == api.ClaimActive, standing: standing}
		frame := newRequestFrame(claim.Generation, task.Revision, nil)
		create := frame.createEvent(facts, input.TargetGeneration)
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
		now := p.server.now()
		return api.CollabRequest{CardRevision: input.CardRevision, Revision: 1, ID: newID, TaskID: normalized, Kind: input.Kind, Message: input.Message, FromClient: input.FromClient, TargetGeneration: input.TargetGeneration, Status: api.RequestOpen, CreatedAt: now, UpdatedAt: now}, true, input.FromClient, nil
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
		if request.Dispatch != nil || !slices.Contains(requestKinds, request.Kind) {
			return request, false, "", retiredOperation()
		}
		card := request.CardRevision
		frame := newRequestFrame(claim.Generation, card, &request)
		same, change := frame.answerEvents(answerFacts{answer: answer, request: request, window: true, claim: claim.Generation, cardRevision: card})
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
		if request.Dispatch != nil || !slices.Contains(requestKinds, request.Kind) {
			continue
		}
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
