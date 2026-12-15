package server

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/statemachine/reviewpublication"
	"github.com/dualface/kander/v2/internal/statemachine/serverclaim"
	"github.com/dualface/kander/v2/internal/statemachine/serverdelivery"
	"github.com/dualface/kander/v2/internal/statemachine/servergrouplease"
	"github.com/dualface/kander/v2/internal/statemachine/serverintegration"
	"github.com/dualface/kander/v2/internal/statemachine/serverproposal"
	"github.com/dualface/kander/v2/internal/statemachine/serverrequest"
)

func (s *Server) GroupLeaseState(id, group string, base *uint64) (servergrouplease.State, uint64, error) {
	p, err := s.project(id)
	if err != nil {
		return servergrouplease.State{}, 0, err
	}
	r, found, err := p.readGroupClaim(group)
	if err != nil {
		return servergrouplease.State{}, 0, err
	}
	k := p.projectGroup(r, found, base)
	return k.state, k.base, nil
}

func (s *Server) MemberClaimState(id, task string, base *uint64) (serverclaim.State, uint64, error) {
	p, err := s.project(id)
	if err != nil {
		return serverclaim.State{}, 0, err
	}
	var (
		r     claimRecord
		found bool
		entry board.Entry
	)
	err = p.readTx(context.Background(), func(rd *board.ReadTx) error {
		var e error
		r, found, e = p.readClaimTx(rd, task)
		if e != nil {
			return e
		}
		view, e := rd.BoardView()
		if e != nil {
			return e
		}
		entry, e = board.Locate(view, task)
		return e
	})
	if err != nil {
		return serverclaim.State{}, 0, err
	}
	k, err := p.projectClaimAt(r, found, claimedState(entry.State), base)
	if err != nil {
		return serverclaim.State{}, 0, err
	}
	return k.state, k.base, nil
}

func (s *Server) SeedGroupLease(id, group, client, execution string, generation uint64, expires time.Time) (string, error) {
	p, err := s.project(id)
	if err != nil {
		return "", err
	}
	token := s.token(p.info.ID, "group:"+group, execution, generation)
	r := claimRecord{TaskID: group, ClientID: client, ExecutionID: execution, Owner: "codex", Generation: generation, Status: api.ClaimActive, RenewedAt: expires.Add(-time.Minute), ExpiresAt: expires, TokenHash: tokenHash(token)}
	if err := p.lockBoard(); err != nil {
		return "", err
	}
	defer p.mu.Unlock()
	return token, p.writeTx(context.Background(), func(tx *board.Tx) error {
		return p.writeGroupClaimTx(tx, group, r)
	})
}

type RequestFrame = requestFrame

func NewRequestFrame(gen, card, rev uint64) RequestFrame {
	return newRequestFrame(gen, card, &api.CollabRequest{Revision: rev})
}

func (s *Server) RequestState(id, task, request string, frame RequestFrame) (serverrequest.State, serverrequest.Params, error) {
	p, err := s.project(id)
	if err != nil {
		return serverrequest.State{}, serverrequest.Params{}, err
	}
	var requests []api.CollabRequest
	err = p.readTx(context.Background(), func(rd *board.ReadTx) error {
		var e error
		requests, e = p.readRequestsTx(rd, task)
		return e
	})
	if err != nil {
		return serverrequest.State{}, serverrequest.Params{}, err
	}
	for _, r := range requests {
		if r.ID == request {
			k := newRequestKernel(frame, &r)
			return k.state, k.params, nil
		}
	}
	k := newRequestKernel(frame, nil)
	return k.state, k.params, nil
}

func (s *Server) SeedRequest(id string, request api.CollabRequest) error {
	p, err := s.project(id)
	if err != nil {
		return err
	}
	if err := p.lockBoard(); err != nil {
		return err
	}
	defer p.mu.Unlock()
	return p.writeTx(context.Background(), func(tx *board.Tx) error {
		return p.putServiceJSON(tx, requestName(request.TaskID, request.ID), request)
	})
}

func (s *Server) DeliveryState(id, task, commit string, gen, card uint64) (serverdelivery.State, error) {
	p, err := s.project(id)
	if err != nil {
		return serverdelivery.State{}, err
	}
	frame := deliveryFrame{gen: gen, card: card}
	var state serverdelivery.State
	err = p.readTx(context.Background(), func(rd *board.ReadTx) error {
		var record api.DeliveryEvidence
		found, e := p.readServiceJSON(rd, deliveryPath(task, commit), &record)
		if e != nil {
			return e
		}
		if found {
			state = frame.project(&record)
		}
		var latest api.DeliveryEvidence
		indexed, e := p.readServiceJSON(rd, deliveryPath(task, "latest"), &latest)
		switch {
		case e != nil:
			return e
		case indexed && latest.Commit == commit:
			state.Latest = serverdelivery.LatestHere
		case indexed:
			state.Latest = serverdelivery.LatestOther
		}
		everDelivered, e := p.hasPublishedDeliveryTx(rd, task)
		if e != nil {
			return e
		}
		state.EverDelivered = everDelivered
		return nil
	})
	return state, err
}

func (s *Server) DeliveryHistory(id, task string) (int, error) {
	p, err := s.project(id)
	if err != nil {
		return 0, err
	}
	var count int
	err = p.readTx(context.Background(), func(rd *board.ReadTx) error {
		docs, e := rd.ListGroupDocuments(serviceGroup, "delivery-history/"+task+"/")
		if e != nil {
			return e
		}
		for _, doc := range docs {
			if strings.HasSuffix(doc, ".json") {
				count++
			}
		}
		return nil
	})
	return count, err
}

func (s *Server) SeedDelivery(id string, value api.DeliveryEvidence) error {
	p, err := s.project(id)
	if err != nil {
		return err
	}
	if err := p.lockBoard(); err != nil {
		return err
	}
	defer p.mu.Unlock()
	return p.writeTx(context.Background(), func(tx *board.Tx) error {
		return p.putServiceJSON(tx, deliveryPath(value.TaskID, value.Commit), value)
	})
}

func (s *Server) GroupRecoverUnchecked(ctx context.Context, id, key string, input api.GroupRecover, token string, generation uint64, members map[string]api.ClaimProof) error {
	p, err := s.project(id)
	if err != nil {
		return err
	}
	h := holder{token: token, generation: generation, members: members}
	out := p.groupWrite(ctx, receiptScope{key: key, holder: holderDigest(h)}, "group-recover:"+input.Request.GroupID, input.Request.GroupID, input, h, func(tx *board.Tx) (board.CoordinatorCheckpoint, error) {
		return tx.RecoverCoordinatorFull(input.Request, input.ObservedRevision)
	})
	if out.err != nil {
		return out.err
	}
	if out.status >= http.StatusBadRequest {
		var refusal api.Error
		raw, _ := out.body.(json.RawMessage)
		if err := json.Unmarshal(raw, &refusal); err != nil {
			return err
		}
		return &refusal
	}
	return nil
}

func (s *Server) ProposalSlot(id, task, dispatchID string) (serverproposal.State, serverproposal.Params, error) {
	p, err := s.project(id)
	if err != nil {
		return serverproposal.State{}, serverproposal.Params{}, err
	}
	var requests []api.CollabRequest
	err = p.readTx(context.Background(), func(rd *board.ReadTx) error {
		var e error
		requests, e = p.readRequestsTx(rd, task)
		return e
	})
	if err != nil {
		return serverproposal.State{}, serverproposal.Params{}, err
	}
	return newProposalSlot(len(proposalsOf(requests, dispatchID))).state, proposalSlotParams, nil
}

func (s *Server) IntegrationState(id, integration string, bases *IntegrationBases) (serverintegration.State, IntegrationBases, error) {
	p, err := s.project(id)
	if err != nil {
		return serverintegration.State{}, IntegrationBases{}, err
	}
	record, found, err := p.readIntegration(integration)
	if err != nil {
		return serverintegration.State{}, IntegrationBases{}, err
	}
	k, err := p.projectIntegration(record.Value, found, bases)
	if err != nil {
		return serverintegration.State{}, IntegrationBases{}, err
	}
	return k.state, k.bases, nil
}

func (s *Server) ReceiptState(id, task string, generation uint64) (serverintegration.State, error) {
	p, err := s.project(id)
	if err != nil {
		return serverintegration.State{}, err
	}
	var value api.Integration
	var found bool
	err = p.readTx(context.Background(), func(rd *board.ReadTx) error {
		var e error
		found, e = p.readServiceJSON(rd, taskIntegrationName(task, generation), &value)
		return e
	})
	if err != nil {
		return serverintegration.State{}, err
	}
	k, err := p.projectIntegration(value, found, nil)
	if err != nil {
		return serverintegration.State{}, err
	}
	return k.state, nil
}

func (s *Server) ExecutionState(id, integration, execution string) (serverintegration.State, error) {
	p, err := s.project(id)
	if err != nil {
		return serverintegration.State{}, err
	}
	value, err := p.integrationExecution(integration, execution)
	if err != nil {
		return serverintegration.State{}, err
	}
	k, err := p.projectIntegration(value, true, nil)
	if err != nil {
		return serverintegration.State{}, err
	}
	return k.state, nil
}

func (s *Server) MutateIntegration(id, integration string, mutate func(*api.Integration)) error {
	p, err := s.project(id)
	if err != nil {
		return err
	}
	if err := p.lockBoard(); err != nil {
		return err
	}
	defer p.mu.Unlock()
	return p.writeTx(context.Background(), func(tx *board.Tx) error {
		record, found, err := p.readIntegrationTx(&tx.ReadTx, integration)
		if err != nil || !found {
			return err
		}
		mutate(&record.Value)
		return p.putServiceJSON(tx, integrationName(integration), record)
	})
}

func (s *Server) CompletionEvidence(id, task string, generation uint64) (api.Integration, error) {
	p, err := s.project(id)
	if err != nil {
		return api.Integration{}, err
	}
	var value api.Integration
	err = p.evidence(task, func(tx *board.Tx) error {
		var err error
		value, err = p.completionIntegration(tx, task, generation)
		return err
	})
	return value, err
}

func (s *Server) WrapUpEvidence(id, task string, generation uint64, g board.DispatchIntegration) error {
	p, err := s.project(id)
	if err != nil {
		return err
	}
	return p.evidence(task, func(tx *board.Tx) error { return p.wrapUpIntegration(tx, task, generation, g) })
}

func (s *Server) IntegrationFacts(id string, input api.IntegrationRequest) error {
	p, err := s.project(id)
	if err != nil {
		return err
	}
	if err := p.lockBoard(); err != nil {
		return err
	}
	defer p.mu.Unlock()
	return p.writeTx(context.Background(), func(tx *board.Tx) error { return p.integrationFacts(tx, input, true) })
}

func (p *project) evidence(_ string, fn func(*board.Tx) error) error {
	if err := p.lockBoard(); err != nil {
		return err
	}
	defer p.mu.Unlock()
	return p.writeTx(context.Background(), fn)
}

func SetFixProposalCheck(check func(*board.Tx, board.DispatchInput) error) (restore func()) {
	previous := checkFixProposal
	checkFixProposal = check
	return func() { checkFixProposal = previous }
}

func (s *Server) BoardRoot(id string) (string, error) {
	p, err := s.project(id)
	if err != nil {
		return "", err
	}
	return p.dbPath, nil
}

func OpenDispatchRefusal(task, text string, read func(task, id string) (board.Dispatch, error)) error {
	return openDispatch(task, text, read)
}

func (s *Server) SweepStartOrders() { s.sweepStartOrders() }

type PublicationStepRecord struct {
	Before reviewpublication.State
	Event  reviewpublication.Event
	After  reviewpublication.State
	OK     bool
}

func (s *Server) ObservePublicationSteps(fn func(PublicationStepRecord)) {
	if s == nil {
		return
	}
	if fn == nil {
		s.publicationObserver = nil
		return
	}
	s.publicationObserver = func(before reviewpublication.State, ev reviewpublication.Event, after reviewpublication.State, ok bool) {
		fn(PublicationStepRecord{Before: before, Event: ev, After: after, OK: ok})
	}
}

func (s *Server) PublicationState(id, pubID, memberTaskID string) (reviewpublication.State, error) {
	p, err := s.project(id)
	if err != nil {
		return reviewpublication.State{}, err
	}
	value, err := p.readPublication(pubID)
	if api.IsCode(err, api.CodeNotFound) {
		return projectPublication(nil, memberTaskID), nil
	}
	if err != nil {
		return reviewpublication.State{}, err
	}
	return projectPublication(&value, memberTaskID), nil
}

func (s *Server) MutatePublication(id, pubID string, mutate func(*api.Publication)) error {
	p, err := s.project(id)
	if err != nil {
		return err
	}
	if err := p.lockBoard(); err != nil {
		return err
	}
	defer p.mu.Unlock()
	return p.writeTx(context.Background(), func(tx *board.Tx) error {
		value, err := p.readPublicationTx(&tx.ReadTx, pubID)
		if err != nil {
			return err
		}
		mutate(&value)
		return p.putServiceJSON(tx, publicationName(pubID), value)
	})
}

func (s *Server) ReviewWriteOutOfScope(id, key, pubID, operation string, request any, tasks []string, extraTaskID string) error {
	p, err := s.project(id)
	if err != nil {
		return err
	}
	h := holder{publication: pubID}
	out := p.reviewWrite(receiptScope{key: key, holder: holderDigest(h)}, operation, request, func(*board.ReadTx) ([]string, error) {
		return tasks, nil
	}, h, func(tx *board.Tx) (any, error) {
		if err := tx.PutDocument(extraTaskID, "extra.md", []byte("outside confirmed members\n")); err != nil {
			return nil, err
		}
		return map[string]string{"status": "forged"}, nil
	})
	if out.err != nil {
		return out.err
	}
	if out.status >= http.StatusBadRequest {
		var refusal api.Error
		raw, _ := out.body.(json.RawMessage)
		if err := json.Unmarshal(raw, &refusal); err != nil {
			return err
		}
		return &refusal
	}
	return nil
}
