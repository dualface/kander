package server

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"strings"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/statemachine/completionevidence"
	"github.com/dualface/kander/v2/internal/statemachine/serverdelivery"
	"github.com/dualface/kander/v2/internal/workflow"
)

func deliveryPath(task, commit string) string {
	return filepath.Join("deliveries", task, commit+".json")
}

func deliveredPath(task string) string {
	return filepath.Join("delivered", task+".json")
}

func validDeliveryPurpose(purpose string) bool {
	return purpose == "" || purpose == "delivery" || purpose == "baseline"
}

func (p *project) validateDeliveryEvidence(task string, value api.DeliveryEvidence, requireDelivery bool) error {
	if !workflow.CompletionAllows(completionevidence.PublicationSubject{
		Task:       value.TaskID == task,
		Commit:     api.CommitSHA(value.Commit),
		Generation: value.Generation != 0,
		Repository: value.Remote != "",
		Ref:        value.Ref == api.DeliveryRef(p.info.ID, task, value.Generation, value.Commit),
	}) || !workflow.CompletionAllows(completionevidence.PublicationOriginal{
		ValidPurpose:     validDeliveryPurpose(value.Purpose),
		DeliveryRequired: requireDelivery,
		Baseline:         value.Purpose == "baseline",
		Repository:       value.Remote == p.info.Remote,
	}) {
		return apiError(api.CodeEvidenceIncomplete, "delivery evidence does not match its project, task, and purpose")
	}
	return nil
}

func (p *project) readDelivery(task, commit string) (api.DeliveryEvidence, error) {
	var value api.DeliveryEvidence
	if _, err := board.NormalizeTaskID(task); err != nil || !api.CommitSHA(commit) {
		return value, apiError(api.CodeInvalidRequest, "delivery requires a task and full commit SHA")
	}
	found, err := readJSON(p.root, servicePath(deliveryPath(task, commit)), &value)
	if err == nil && !found {
		err = apiError(api.CodeEvidenceIncomplete, "commit has no published delivery")
	}
	return value, err
}

func (p *project) publishDelivery(scope receiptScope, task string, input api.DeliveryEvidence, h holder) outcome {
	if _, err := canonicalTaskID(task); err != nil {
		return outcome{err: err}
	}
	if !workflow.CompletionAllows(completionevidence.PublicationSubject{
		Task:       input.TaskID == task,
		Commit:     api.CommitSHA(input.Commit),
		Generation: input.Generation != 0,
		Repository: input.Remote != "",
		Ref:        input.Ref == api.DeliveryRef(p.info.ID, task, input.Generation, input.Commit),
	}) || !workflow.CompletionAllows(completionevidence.PublicationInput{
		Purpose:   validDeliveryPurpose(input.Purpose),
		Execution: api.ValidIdentity(input.ExecutionID),
		Revision:  input.CardRevision != 0,
		Dated:     !input.ObservedAt.IsZero(),
	}) {
		return outcome{err: apiError(api.CodeEvidenceIncomplete, "delivery must bind the registered remote, exact commit, card version and generation")}
	}
	if err := p.lockBoard(); err != nil {
		return outcome{err: err}
	}
	defer p.unlockBoard()
	// The registered remote can be bound late (bindRepository), so read it under the lock.
	if input.Remote != p.info.Remote {
		return outcome{err: apiError(api.CodeEvidenceIncomplete, "delivery must bind the registered remote, exact commit, card version and generation")}
	}
	operation := "delivery:" + task
	return p.idempotent(scope, operation, input, func() outcome {
		err := p.boardTransaction(board.LockScope{Groups: []string{serviceGroup}, Tasks: []string{task}}, func(tx *board.Transaction) error {
			claim, err := p.requireHolder(task, h)
			if err != nil {
				return err
			}
			// A later generation or content revision may attest the same SHA;
			// the previous immutable version remains available in history. A
			// previous record that cannot be read is an error only once the
			// publication itself is allowed.
			name := deliveryPath(task, input.Commit)
			previous, found, readErr := tx.ReadGroup(serviceGroup, filepath.ToSlash(name))
			var old *api.DeliveryEvidence
			if readErr == nil && found {
				var value api.DeliveryEvidence
				if readErr = json.Unmarshal(previous, &value); readErr == nil {
					old = &value
				}
			}
			exec := claim.ExecutionID == input.ExecutionID
			card := input.CardRevision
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
			if serverdelivery.Keeps(kernel, deliveryParams) {
				if err := tx.PutGroup(serviceGroup, filepath.ToSlash(filepath.Join("delivery-history", task, digest(string(previous))+".json")), string(previous)); err != nil {
					return err
				}
			}
			if err := stageJSON(tx, name, input); err != nil {
				return err
			}
			if err := stageJSON(tx, deliveryPath(task, "latest"), input); err != nil {
				return err
			}
			if input.Purpose != "baseline" {
				if err := stageJSON(tx, deliveredPath(task), input); err != nil {
					return err
				}
			}
			ev, err := newDeliveryRecordedEvent(p.info, input, scope.origin, scope.eventActor(cmp.Or(claim.Owner, h.clientID)), p.server.now())
			if err != nil {
				return err
			}
			if err := stageOutboxBatch(tx, []api.Event{ev}); err != nil {
				return err
			}
			return p.stageOperationReceipt(tx, scope, operation, input, input)
		})
		return result(http.StatusOK, input, err)
	}, func() (outcome, bool) { return outcome{}, false })
}

func (p *project) latestDelivery(task string) (*api.DeliveryEvidence, error) {
	var value api.DeliveryEvidence
	found, err := readJSON(p.root, servicePath(deliveryPath(task, "latest")), &value)
	if err != nil || !found {
		return nil, err
	}
	if value.TaskID != task || !api.CommitSHA(value.Commit) || value.Remote != p.info.Remote || value.Ref != api.DeliveryRef(p.info.ID, task, value.Generation, value.Commit) {
		return nil, apiError(api.CodeEvidenceIncomplete, "latest delivery index does not match its project and commit")
	}
	return &value, nil
}

func (p *project) readDeliveryEvidence(rel string) (api.DeliveryEvidence, bool, error) {
	data, ok, err := fs.ReadRegularFileIfExists(p.root, filepath.Join(p.root, rel))
	if err != nil || !ok {
		return api.DeliveryEvidence{}, false, err
	}
	value, err := decodeDeliveryEvidence(rel, data)
	if err != nil {
		return api.DeliveryEvidence{}, true, err
	}
	return value, true, nil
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
	p.value = s
	p.seen = true
	return nil
}

// decodeDeliveryEvidence validates every occurrence of purpose during JSON
// decoding so an explicit null, duplicate purpose field, or invalid value
// cannot be masked by a later valid value, while keeping omitted purpose and
// empty string compatible for historical records.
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

// hasPublishedDelivery reports whether task has ever published a non-baseline
// delivery. It checks the monotonic index first, then falls back to latest,
// per-commit deliveries, and delivery-history for pre-upgrade disks. Any
// damaged, unreadable, invalid, or non-regular JSON entry fails closed.
func (p *project) hasPublishedDelivery(task string) (bool, error) {
	value, found, err := p.readDeliveryEvidence(servicePath(deliveredPath(task)))
	if err != nil {
		return false, err
	}
	if found {
		if err := p.validateDeliveryEvidence(task, value, true); err != nil {
			return false, err
		}
		return true, nil
	}
	latest, found, err := p.readDeliveryEvidence(servicePath(deliveryPath(task, "latest")))
	if err != nil {
		return false, err
	}
	if found {
		if err := p.validateDeliveryEvidence(task, latest, false); err != nil {
			return false, err
		}
		if workflow.CompletionAllows(completionevidence.RealDelivery{Found: found, Baseline: latest.Purpose == "baseline"}) {
			return true, nil
		}
	}
	for _, scan := range []struct {
		dir      string
		skipName string
	}{
		{dir: servicePath("deliveries", task), skipName: "latest.json"},
		{dir: servicePath("delivery-history", task)},
	} {
		delivered, err := p.scanDeliveryDir(task, scan.dir, scan.skipName)
		if err != nil || delivered {
			return delivered, err
		}
	}
	return false, nil
}

func (p *project) scanDeliveryDir(task, relDir, skipName string) (bool, error) {
	dir := filepath.Join(p.root, relDir)
	exists, err := fs.DirectoryExists(p.root, dir)
	if err != nil || !exists {
		return false, err
	}
	entries, err := fs.ListDirectory(p.root, dir)
	if err != nil {
		return false, err
	}
	for _, entry := range entries {
		if entry.Name == skipName || !strings.HasSuffix(entry.Name, ".json") {
			continue
		}
		if entry.Kind != fs.KindFile {
			return false, apiError(api.CodeEvidenceIncomplete, "delivery directory contains a non-file json entry")
		}
		value, found, err := p.readDeliveryEvidence(filepath.Join(relDir, entry.Name))
		if err != nil {
			return false, err
		}
		if !found {
			return false, apiError(api.CodeEvidenceIncomplete, "delivery evidence entry is missing during scan")
		}
		if err := p.validateDeliveryEvidence(task, value, false); err != nil {
			return false, err
		}
		if workflow.CompletionAllows(completionevidence.RealDelivery{Found: found, Baseline: value.Purpose == "baseline"}) {
			return true, nil
		}
	}
	return false, nil
}

// deliveryGuard runs in the state-changing transaction, including its final
// validation pass. A prior version's upload cannot authorize later content.
func (p *project) deliveryGuard(task, commit string, h holder) func(*board.Transaction) error {
	return func(tx *board.Transaction) error {
		claim, err := p.requireHolder(task, h)
		if err != nil {
			return err
		}
		snapshot, err := tx.Snapshot(task)
		if err != nil {
			return err
		}
		value, err := p.readDelivery(task, commit)
		if err != nil {
			return err
		}
		frame := deliveryFrame{gen: claim.Generation, card: snapshot.Revision}
		if !kernelAccepts(frame.project(&value), frame.guardEvent(value, claim, snapshot.Revision)) {
			return apiError(api.CodeEvidenceIncomplete, "delivery belongs to another content version or execution")
		}
		return nil
	}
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
