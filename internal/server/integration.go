package server

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/statemachine/memberdelivery"
	"github.com/dualface/kander/v2/internal/statemachine/serverintegration"
	"github.com/dualface/kander/v2/internal/workflow"
)

type integrationRecord struct {
	Value api.Integration `json:"value"`
	Hash  string          `json:"token_hash"`
}

func integrationName(id string) string { return "integrations/" + id + "/current.json" }

func (p *project) readIntegrationTx(r *board.ReadTx, id string) (record integrationRecord, found bool, err error) {
	if !api.ValidIdentity(id) || !strings.HasPrefix(id, "i-") || len(id) != 66 {
		return record, false, apiError(api.CodeInvalidRequest, "invalid integration identity")
	}
	found, err = p.readServiceJSON(r, integrationName(id), &record)
	return record, found, err
}

func (p *project) readIntegration(id string) (record integrationRecord, found bool, err error) {
	err = p.readTx(context.Background(), func(r *board.ReadTx) error {
		var e error
		record, found, e = p.readIntegrationTx(r, id)
		return e
	})
	return record, found, err
}

func (p *project) integrationView(id string) (api.Integration, error) {
	record, found, err := p.readIntegration(id)
	if err != nil {
		return record.Value, err
	}
	if !found {
		return api.Integration{}, apiError(api.CodeNotFound, "target has no integration record")
	}
	return p.integrationShown(record.Value)
}

func (p *project) integrationObservation(id string) (api.IntegrationObservation, error) {
	record, found, err := p.readIntegration(id)
	if err != nil {
		return api.IntegrationObservation{}, err
	}
	value := api.IntegrationObservation{}
	if found {
		snapshot, err := p.integrationShown(record.Value)
		if err != nil {
			return value, err
		}
		value.Integration = &snapshot
	}
	stamp := strconv.FormatInt(p.server.now().UnixNano(), 10)
	value.Ticket = stamp + "." + p.observationSignature("integration:"+id, record.Value.Revision, record.Value.Generation, stamp)
	return value, nil
}

func (p *project) validIntegrationObservation(id string, revision, generation uint64, ticket string) bool {
	return p.validObservationTicket("integration:"+id, revision, generation, ticket)
}

func (p *project) stageIntegration(tx *board.Tx, previous *integrationRecord, next integrationRecord) error {
	if previous != nil {
		name := "integrations/" + previous.Value.ID + "/history/" + strconv.FormatUint(previous.Value.Generation, 10) + "-" + strconv.FormatUint(previous.Value.Revision, 10) + ".json"
		if err := p.putServiceJSON(tx, name, previous); err != nil {
			return err
		}
	}
	if err := p.putServiceJSON(tx, "integrations/"+next.Value.ID+"/executions/"+next.Value.Request.ExecutionID+".json", next.Value); err != nil {
		return err
	}
	var memberReceipt any = next.Value
	if next.Value.Phase == "integrated" && next.Value.Request.Purpose == "deliver" && len(next.Value.Request.Members) > api.RosterPartLimit {
		hash, err := payloadDigest(next.Value)
		if err != nil {
			return err
		}
		ref := integrationReceiptRef{Digest: hash, TargetRef: next.Value.Request.TargetRef, ExecutionID: next.Value.Request.ExecutionID,
			Generation: next.Value.Generation, Revision: next.Value.Revision}
		if err := p.putServiceJSON(tx, ref.name(), next.Value); err != nil {
			return err
		}
		memberReceipt = memberReceiptLink{Receipt: &ref}
	}
	for _, member := range next.Value.Request.Members {
		if workflow.Allows(memberdelivery.ReceiptMember{Integrated: next.Value.Phase == "integrated", Deliver: next.Value.Request.Purpose == "deliver", Named: member.DeliveryCommit != ""}) {
			if err := p.putServiceJSON(tx, "task-integrations/"+member.TaskID+"/"+strconv.FormatUint(member.Generation, 10)+".json", memberReceipt); err != nil {
				return err
			}
		}
	}
	return p.putServiceJSON(tx, integrationName(next.Value.ID), next)
}

func (p *project) integrationToken(out outcome) outcome {
	if out.err != nil || out.status != http.StatusOK {
		return out
	}
	raw, err := json.Marshal(out.body)
	if err != nil {
		return outcome{err: err}
	}
	var grant api.IntegrationGrant
	if err := json.Unmarshal(raw, &grant); err != nil {
		return outcome{err: err}
	}
	grant.Token = p.server.token(p.info.ID, "integration:"+grant.Integration.ID, grant.Integration.Request.ExecutionID, grant.Integration.Generation)
	return outcome{status: out.status, body: grant}
}

func (p *project) claimIntegration(scope receiptScope, id string, input api.IntegrationRequest, h holder) outcome {
	if _, err := integrationIDs(input); err != nil {
		return outcome{err: err}
	}
	if id != api.IntegrationID(input.TargetRef) || !api.ValidIdentity(h.clientID) {
		return outcome{err: apiError(api.CodeInvalidRequest, "integration must bind a registered common remote and target")}
	}
	if err := p.lockBoard(); err != nil {
		return outcome{err: err}
	}
	defer p.unlockBoard()
	if p.info.Remote == "" {
		return outcome{err: apiError(api.CodeInvalidRequest, "integration must bind a registered common remote and target")}
	}
	operation := "integration-claim:" + id
	out := p.idempotentChecked(scope, operation, input, p.requireRecoveryLeasesReady, func() outcome {
		var grant api.IntegrationGrant
		var next integrationRecord
		err := p.writeTx(context.Background(), func(tx *board.Tx) error {
			previous, found, err := p.readIntegrationTx(&tx.ReadTx, id)
			if err != nil {
				return err
			}
			k, err := p.projectIntegration(previous.Value, found, nil)
			if err != nil {
				return err
			}
			actor, actorErr := p.integrationActorTx(&tx.ReadTx, input, h)
			decision := &integrationClaim{kernel: k, previous: previous, found: found, input: input, h: h, actor: actor, actorErr: actorErr}
			if !k.step(decision.event()) {
				return decision.err()
			}
			now := p.server.now()
			next = integrationRecord{Value: api.Integration{SourceRef: api.IntegrationSourceRef(p.info.ID, input.ExecutionID, input.Commit), ID: id, Revision: previous.Value.Revision + 1, Generation: previous.Value.Generation + 1, ClientID: h.clientID, Status: api.ClaimActive, Phase: "reserved", Request: input, AuthorityGeneration: actor.Generation, RenewedAt: now, ExpiresAt: now.Add(p.server.ttl)}}
			next.Hash = tokenHash(p.server.token(p.info.ID, "integration:"+id, input.ExecutionID, next.Value.Generation))
			ticket := p.validIntegrationObservation(id, input.ExpectedRevision, input.ExpectedGeneration, input.ObservationTicket)
			_, guardErr := p.integrationActorTx(&tx.ReadTx, input, h)
			var factsErr error
			if ticket && guardErr == nil {
				factsErr = p.integrationFacts(tx, input, true)
			}
			if !k.accepts(serverintegration.ClaimGuard{Ticket: ticket, Actor: guardErr == nil, Facts: ticket && guardErr == nil && factsErr == nil}) {
				switch {
				case !ticket:
					if len(input.Members) > api.RosterPartLimit && input.GroupID != "" {
						return apiError(api.CodeRosterObservationExpired, "integration roster requires a fresh target observation")
					}
					return apiError(api.CodeEvidenceIncomplete, "integration target observation expired or changed")
				case guardErr != nil:
					return guardErr
				}
				return integrationRefusal(factsErr)
			}
			grant = api.IntegrationGrant{Integration: next.Value, RenewInterval: api.DurationOf(p.server.renew), TTL: api.DurationOf(p.server.ttl)}
			var old *integrationRecord
			if found {
				old = &previous
			}
			if err := p.stageIntegration(tx, old, next); err != nil {
				return err
			}
			ev, err := newIntegrationChangedEvent(p.info, "claimed", integrationPrevPhase(old), next.Value, scope.origin, scope.eventActor(""), now)
			if err != nil {
				return err
			}
			if err := p.stageOutboxBatch(tx, []api.Event{ev}); err != nil {
				return err
			}
			return p.stageOperationReceiptTx(tx, scope, operation, input, grant)
		})
		if err == nil {
			p.integrationChanged(next.Value)
		}
		return result(http.StatusOK, grant, err)
	}, func() (outcome, bool) { return outcome{}, false })
	return p.integrationToken(out)
}

func (p *project) integrationChanged(value api.Integration) {
	p.log().Info("integration changed", "integration", value.ID, "generation", value.Generation, "phase", value.Phase, "client", value.ClientID, "execution", value.Request.ExecutionID)
}

func (p *project) renewIntegration(id string, h holder) (api.Renewal, error) {
	if err := p.lockBoard(); err != nil {
		return api.Renewal{}, err
	}
	defer p.unlockBoard()
	var record integrationRecord
	err := p.writeTx(context.Background(), func(tx *board.Tx) error {
		lease, err := p.integrationHolderTx(&tx.ReadTx, id, h)
		if err != nil {
			return err
		}
		record = lease.record
		if _, err := integrationIDs(record.Value.Request); err != nil {
			return err
		}
		factsErr := p.integrationFacts(tx, record.Value.Request, false)
		if !lease.kernel.step(lease.renew(factsErr == nil)) {
			return integrationRefusal(factsErr)
		}
		record.Value.RenewedAt = p.server.now()
		record.Value.ExpiresAt = record.Value.RenewedAt.Add(p.server.ttl)
		return p.putServiceJSON(tx, integrationName(id), record)
	})
	renewal := api.Renewal{Claim: api.ClaimView{ClientID: record.Value.ClientID, ExecutionID: record.Value.Request.ExecutionID, Owner: "integration", Generation: record.Value.Generation, Status: record.Value.Status, RenewedAt: record.Value.RenewedAt, ExpiresAt: record.Value.ExpiresAt}}
	if err != nil {
		return renewal, err
	}
	return p.policyRenewal(renewal), nil
}

func (p *project) integrationAction(scope receiptScope, id string, input api.IntegrationCommand, h holder) outcome {
	if err := p.lockBoard(); err != nil {
		return outcome{err: err}
	}
	defer p.unlockBoard()
	operation := "integration-action:" + id
	return p.idempotent(scope, operation, input, func() outcome {
		confirm := integrationConfirmReceipt(scope, id, h, input)
		if input.Action == "confirm" {
			if out, found := p.replayIntegrationConfirm(confirm, input, id, h); found {
				return out
			}
		}
		var next integrationRecord
		err := p.writeTx(context.Background(), func(tx *board.Tx) error {
			release := input.Action == "release"
			lease := p.integrationHolderTx
			if release {
				lease = p.integrationOwnerTx
			}
			held, err := lease(&tx.ReadTx, id, h)
			if err != nil {
				return err
			}
			record := held.record
			action := &integrationActionDecision{lease: held, input: input, now: p.server.now()}
			if !held.kernel.accepts(action.check()) {
				return action.revisionError()
			}
			if _, err := integrationIDs(record.Value.Request); err != nil {
				return err
			}
			next = record
			next.Value.Revision++
			next.Value.ObservedTarget, next.Value.ObservedAt = input.ObservedTarget, action.now
			event, ok := action.event()
			if !ok {
				return apiError(api.CodeInvalidRequest, "unknown integration action")
			}
			if !held.kernel.step(event) {
				return action.refusal()
			}
			switch input.Action {
			case "pushing":
				next.Value.Phase = "pushing"
			case "confirm":
				next.Value.Phase, next.Value.Status, next.Value.ExpiresAt = "integrated", api.ClaimReleased, action.now
			case "release":
				next.Value.Phase = "released"
				if record.Value.Phase == "pushing" {
					next.Value.Phase = "uncertain"
				}
				next.Value.Status, next.Value.ExpiresAt = api.ClaimReleased, action.now
			}
			again, err := lease(&tx.ReadTx, id, h)
			if err != nil {
				return err
			}
			ticket := p.validIntegrationObservation(id, input.ExpectedRevision, record.Value.Generation, input.ObservationTicket)
			stale := apiError(api.CodeEvidenceIncomplete, "integration target observation is stale")
			if release {
				if !again.kernel.step(again.guardRelease(ticket)) {
					return stale
				}
			} else {
				var factsErr error
				if ticket {
					factsErr = p.integrationFacts(tx, record.Value.Request, false)
				}
				if !again.kernel.step(again.guard(ticket, ticket && factsErr == nil)) {
					if !ticket {
						return stale
					}
					return integrationRefusal(factsErr)
				}
			}
			if err := p.stageIntegration(tx, &record, next); err != nil {
				return err
			}
			if input.Action == "confirm" {
				if err := p.stageOperationReceiptTx(tx, confirm, confirmIntegrationOperation, confirmMaterial(input), next.Value); err != nil {
					return err
				}
			}
			if err := p.stageIntegrationActionEvent(tx, scope, input.Action, record.Value.Phase, next.Value, h.clientID); err != nil {
				return err
			}
			return p.stageOperationReceiptTx(tx, scope, operation, input, next.Value)
		})
		if err == nil {
			p.integrationChanged(next.Value)
		}
		return result(http.StatusOK, next.Value, err)
	}, func() (outcome, bool) { return outcome{}, false })
}

func (s *Server) integrationRoutes(mux *routeTable) {
	const base = "/api/v1/projects/{project}/integrations/{integration}"
	s.integrationRosterRoutes(mux, base)
	s.projectRoute(mux, "GET "+base, func(p *project, r *http.Request) outcome {
		value, err := p.integrationView(r.PathValue("integration"))
		return result(http.StatusOK, value, err)
	})
	s.projectRoute(mux, "GET "+base+"/executions/{execution}", func(p *project, r *http.Request) outcome {
		value, err := p.integrationExecution(r.PathValue("integration"), r.PathValue("execution"))
		return result(http.StatusOK, value, err)
	})
	s.projectRoute(mux, "GET "+base+"/observation", func(p *project, r *http.Request) outcome {
		value, err := p.integrationObservation(r.PathValue("integration"))
		return result(http.StatusOK, value, err)
	})
	s.projectRoute(mux, "POST "+base+"/claim", func(p *project, r *http.Request) outcome {
		var input api.IntegrationRequest
		if err := decode(r, &input); err != nil {
			return outcome{err: err}
		}
		if len(input.Members) > api.RosterPartLimit {
			return outcome{err: apiError(api.CodeInvalidRequest, "integration requires a target, exact commits, fixed execution, decision and complete member set")}
		}
		return p.claimIntegration(scopeOf(r), r.PathValue("integration"), input, holderOf(r))
	})
	s.projectRoute(mux, "POST "+base+"/renew", func(p *project, r *http.Request) outcome {
		value, err := p.renewIntegration(r.PathValue("integration"), holderOf(r))
		return result(http.StatusOK, value, err)
	})
	s.projectRoute(mux, "POST "+base, func(p *project, r *http.Request) outcome {
		var input api.IntegrationCommand
		if err := decode(r, &input); err != nil {
			return outcome{err: err}
		}
		return p.integrationAction(scopeOf(r), r.PathValue("integration"), input, holderOf(r))
	})
}

func (p *project) integrationExecutionTx(r *board.ReadTx, id, execution string) (api.Integration, error) {
	if !api.ValidIdentity(execution) {
		return api.Integration{}, apiError(api.CodeInvalidRequest, "invalid integration execution")
	}
	current, found, err := p.readIntegrationTx(r, id)
	if err != nil {
		return api.Integration{}, err
	}
	if found && current.Value.Request.ExecutionID == execution {
		return p.integrationShown(current.Value)
	}
	var value api.Integration
	found, err = p.readServiceJSON(r, "integrations/"+id+"/executions/"+execution+".json", &value)
	if err != nil {
		return value, err
	}
	if !found {
		return value, apiError(api.CodeNotFound, "integration execution has no published record")
	}
	return p.integrationShown(value)
}

func (p *project) integrationExecution(id, execution string) (api.Integration, error) {
	var value api.Integration
	err := p.readTx(context.Background(), func(r *board.ReadTx) error {
		var e error
		value, e = p.integrationExecutionTx(r, id, execution)
		return e
	})
	return value, err
}
