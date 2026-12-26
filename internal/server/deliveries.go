package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/statemachine/completionevidence"
	"github.com/dualface/kander/v2/internal/statemachine/serverdelivery"
	"github.com/dualface/kander/v2/internal/workflow"
)

func deliveryPath(task, commit string) string { return "deliveries/" + task + "/" + commit + ".json" }
func deliveredPath(task string) string        { return "delivered/" + task + ".json" }
func validDeliveryPurpose(purpose string) bool {
	return purpose == "" || purpose == "delivery" || purpose == "baseline"
}

func (p *project) deliverySubject(task string, value api.DeliveryEvidence) completionevidence.PublicationSubject {
	return completionevidence.PublicationSubject{
		Task: value.TaskID == task, Commit: api.CommitSHA(value.Commit), Generation: value.Generation != 0,
		Repository: value.Remote != "", Ref: value.Ref == api.DeliveryRef(p.info.ID, task, value.Generation, value.Commit),
	}
}

func (p *project) validateDeliveryEvidence(task string, value api.DeliveryEvidence, requireDelivery bool) error {
	if !workflow.CompletionAllows(p.deliverySubject(task, value)) || !workflow.CompletionAllows(completionevidence.PublicationOriginal{
		ValidPurpose: validDeliveryPurpose(value.Purpose), DeliveryRequired: requireDelivery,
		Baseline: value.Purpose == "baseline", Repository: value.Remote == p.info.Remote,
	}) {
		return apiError(api.CodeEvidenceIncomplete, "delivery evidence does not match its project, task, and purpose")
	}
	return nil
}

func (p *project) readDeliveryTx(r *board.ReadTx, task, commit string) (api.DeliveryEvidence, error) {
	var value api.DeliveryEvidence
	if _, err := board.NormalizeTaskID(task); err != nil || !api.CommitSHA(commit) {
		return value, apiError(api.CodeInvalidRequest, "delivery requires a task and full commit SHA")
	}
	found, err := p.readServiceJSON(r, deliveryPath(task, commit), &value)
	if err == nil && !found {
		err = apiError(api.CodeEvidenceIncomplete, "commit has no published delivery")
	}
	return value, err
}

func (p *project) readDelivery(task, commit string) (value api.DeliveryEvidence, err error) {
	err = p.readTx(context.Background(), func(r *board.ReadTx) error {
		value, err = p.readDeliveryTx(r, task, commit)
		return err
	})
	return value, err
}

func (p *project) publishDelivery(scope receiptScope, task string, input api.DeliveryEvidence, h holder) outcome {
	if _, err := canonicalTaskID(task); err != nil {
		return outcome{err: err}
	}
	const badMsg = "delivery must bind the registered remote, exact commit, card version and generation"
	if !workflow.CompletionAllows(p.deliverySubject(task, input)) || !workflow.CompletionAllows(completionevidence.PublicationInput{
		Purpose: validDeliveryPurpose(input.Purpose), Execution: api.ValidIdentity(input.ExecutionID),
		Revision: input.CardRevision != 0, Dated: !input.ObservedAt.IsZero(),
	}) {
		return outcome{err: apiError(api.CodeEvidenceIncomplete, badMsg)}
	}
	if err := p.lockBoard(); err != nil {
		return outcome{err: err}
	}
	defer p.unlockBoard()
	if input.Remote != p.info.Remote {
		return outcome{err: apiError(api.CodeEvidenceIncomplete, badMsg)}
	}
	operation := "delivery:" + task
	return p.idempotent(scope, operation, input, func() outcome {
		err := p.writeTx(context.Background(), func(tx *board.Tx) error {
			claim, err := p.requireHolderTx(&tx.ReadTx, task, h)
			if err != nil {
				return err
			}
			name := deliveryPath(task, input.Commit)
			previous, found, readErr := tx.ReadGroupDocument(serviceGroup, name)
			var old *api.DeliveryEvidence
			if readErr == nil && found {
				var value api.DeliveryEvidence
				if readErr = json.Unmarshal(previous, &value); readErr == nil {
					old = &value
				}
			}
			exec, card := claim.ExecutionID == input.ExecutionID, input.CardRevision
			if exec && claim.Generation == input.Generation {
				snapshot, err := tx.Snapshot(task)
				if err != nil {
					return err
				}
				card = snapshot.Revision
			}
			frame := deliveryFrame{gen: claim.Generation, card: card}
			kernel := frame.project(old)
			if !kernelAccepts(kernel, frame.publishEvent(input, claim, exec, card)) {
				if !exec || claim.Generation != input.Generation {
					return apiError(api.CodeLeaseInvalid, "delivery producer is not the current execution")
				}
				if _, err := tx.Expect(task, "", input.CardRevision); err != nil {
					return err
				}
				return apiError(api.CodeEvidenceIncomplete, "delivery was refused by its kernel")
			}
			if readErr != nil {
				return readErr
			}
			if err := p.checkHandoffPublication(tx, claim, input); err != nil {
				return err
			}
			if input.Purpose == "baseline" {
				if err := p.checkAndBindHandoffBaselineTx(tx, task, input.Commit); err != nil {
					return err
				}
			}
			if serverdelivery.Keeps(kernel, deliveryParams) {
				if err := tx.PutGroupDocument(serviceGroup, "delivery-history/"+task+"/"+digest(string(previous))+".json", previous); err != nil {
					return err
				}
			}
			if err := p.putServiceJSON(tx, name, input); err != nil {
				return err
			}
			if err := p.putServiceJSON(tx, deliveryPath(task, "latest"), input); err != nil {
				return err
			}
			if input.Purpose != "baseline" {
				if err := p.putServiceJSON(tx, deliveredPath(task), input); err != nil {
					return err
				}
			}
			ev, err := newDeliveryRecordedEvent(p.info, input, scope.origin, scope.eventActor(claim.Owner), p.server.now())
			if err != nil {
				return err
			}
			if err := p.stageOutboxBatch(tx, []api.Event{ev}); err != nil {
				return err
			}
			return p.stageOperationReceiptTx(tx, scope, operation, input, input)
		})
		return result(http.StatusOK, input, err)
	}, func() (outcome, bool) { return outcome{}, false })
}

func (p *project) latestDeliveryTx(r *board.ReadTx, task string) (*api.DeliveryEvidence, error) {
	var value api.DeliveryEvidence
	found, err := p.readServiceJSON(r, deliveryPath(task, "latest"), &value)
	if err != nil || !found {
		return nil, err
	}
	if value.TaskID != task || !api.CommitSHA(value.Commit) || value.Remote != p.info.Remote || value.Ref != api.DeliveryRef(p.info.ID, task, value.Generation, value.Commit) {
		return nil, apiError(api.CodeEvidenceIncomplete, "latest delivery index does not match its project and commit")
	}
	return &value, nil
}

func (p *project) readDeliveryEvidenceTx(r *board.ReadTx, name string) (api.DeliveryEvidence, bool, error) {
	data, ok, err := r.ReadGroupDocument(serviceGroup, name)
	if err != nil || !ok {
		return api.DeliveryEvidence{}, false, err
	}
	value, err := decodeDeliveryEvidence(name, data)
	return value, true, err
}

type strictDeliveryPurpose struct {
	value string
	seen  bool
}

func (p *strictDeliveryPurpose) UnmarshalJSON(data []byte) error {
	if p.seen {
		return apiError(api.CodeEvidenceIncomplete, "delivery evidence contains duplicate purpose fields")
	}
	if bytes.Equal(bytes.TrimSpace(data), []byte("null")) {
		return apiError(api.CodeEvidenceIncomplete, "delivery evidence purpose must not be null")
	}
	var s string
	if err := json.Unmarshal(data, &s); err != nil {
		return err
	}
	if !validDeliveryPurpose(s) {
		return apiError(api.CodeEvidenceIncomplete, "delivery evidence purpose is invalid")
	}
	p.value, p.seen = s, true
	return nil
}

func decodeDeliveryEvidence(rel string, data []byte) (api.DeliveryEvidence, error) {
	var raw struct {
		api.DeliveryEvidence
		Purpose strictDeliveryPurpose `json:"purpose"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		var apiErr *api.Error
		if errors.As(err, &apiErr) {
			return api.DeliveryEvidence{}, err
		}
		return api.DeliveryEvidence{}, errors.Join(errors.New("control record "+rel+" is damaged"), err)
	}
	value := raw.DeliveryEvidence
	value.Purpose = raw.Purpose.value
	return value, nil
}

func (p *project) hasPublishedDeliveryTx(r *board.ReadTx, task string) (bool, error) {
	if value, found, err := p.readDeliveryEvidenceTx(r, deliveredPath(task)); err != nil || found {
		if err != nil {
			return false, err
		}
		return true, p.validateDeliveryEvidence(task, value, true)
	}
	if latest, found, err := p.readDeliveryEvidenceTx(r, deliveryPath(task, "latest")); err != nil {
		return false, err
	} else if found {
		if err := p.validateDeliveryEvidence(task, latest, false); err != nil {
			return false, err
		}
		if workflow.CompletionAllows(completionevidence.RealDelivery{Found: true, Baseline: latest.Purpose == "baseline"}) {
			return true, nil
		}
	}
	for _, scan := range [][2]string{{"deliveries/" + task + "/", "latest.json"}, {"delivery-history/" + task + "/", ""}} {
		if delivered, err := p.scanDeliveryPrefixTx(r, task, scan[0], scan[1]); err != nil || delivered {
			return delivered, err
		}
	}
	return false, nil
}

func (p *project) scanDeliveryPrefixTx(r *board.ReadTx, task, prefix, skipName string) (bool, error) {
	docs, err := r.ListGroupDocuments(serviceGroup, prefix)
	if err != nil {
		return false, err
	}
	for _, doc := range docs {
		name := strings.TrimPrefix(doc, prefix)
		if strings.Contains(name, "/") || name == skipName || !strings.HasSuffix(name, ".json") {
			continue
		}
		value, found, err := p.readDeliveryEvidenceTx(r, doc)
		if err != nil {
			return false, err
		}
		if !found {
			return false, apiError(api.CodeEvidenceIncomplete, "delivery evidence entry is missing during scan")
		}
		if err := p.validateDeliveryEvidence(task, value, false); err != nil {
			return false, err
		}
		if workflow.CompletionAllows(completionevidence.RealDelivery{Found: true, Baseline: value.Purpose == "baseline"}) {
			return true, nil
		}
	}
	return false, nil
}

func (p *project) deliveryGuard(tx *board.Tx, task, commit string, h holder) error {
	claim, err := p.requireHolderTx(&tx.ReadTx, task, h)
	if err != nil {
		return err
	}
	snapshot, err := tx.Snapshot(task)
	if err != nil {
		return err
	}
	value, err := p.readDeliveryTx(&tx.ReadTx, task, commit)
	if err != nil {
		return err
	}
	frame := deliveryFrame{gen: claim.Generation, card: snapshot.Revision}
	if !kernelAccepts(frame.project(&value), frame.guardEvent(value, claim, snapshot.Revision)) {
		return apiError(api.CodeEvidenceIncomplete, "delivery belongs to another content version or execution")
	}
	return nil
}

func (s *Server) deliveryRoutes(mux *routeTable) {
	const base = "/api/v1/projects/{project}/tasks/{task}/deliveries"
	s.projectRoute(mux, "POST "+base, func(p *project, r *http.Request) outcome {
		var input api.DeliveryEvidence
		if err := decode(r, &input); err != nil {
			return outcome{err: err}
		}
		return p.publishDelivery(scopeOf(r), r.PathValue("task"), input, holderOf(r))
	})
	s.projectRoute(mux, "GET "+base+"/{commit}", func(p *project, r *http.Request) outcome {
		value, err := p.readDelivery(r.PathValue("task"), r.PathValue("commit"))
		return result(http.StatusOK, value, err)
	})
}
