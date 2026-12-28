package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/statemachine/projectbinding"
)

const bindingOperation = "project-binding"

type bindingAudit struct {
	Attempt        string      `json:"attempt"`
	Revision       uint64      `json:"revision"`
	At             time.Time   `json:"at"`
	ClientID       string      `json:"client_id"`
	IdempotencyKey string      `json:"idempotency_key"`
	Receipt        string      `json:"receipt"`
	Digest         string      `json:"digest,omitempty"`
	OldRemote      string      `json:"old_remote"`
	NewRemote      string      `json:"new_remote"`
	Project        api.Project `json:"project"`
	Void           string      `json:"void,omitempty"`
}

func (s *Server) bindingRoutes(mux *routeTable) {
	s.projectRoute(mux, "POST /api/v1/projects/{project}/binding", func(p *project, r *http.Request) outcome {
		var req api.ProjectBindingUpdate
		if err := decode(r, &req); err != nil {
			return outcome{err: err}
		}
		return p.rebind(scopeOf(r), req, r.Header.Get(api.HeaderClientID))
	})
}

func (p *project) rebind(scope receiptScope, req api.ProjectBindingUpdate, clientID string) outcome {
	if !api.ValidIdentity(clientID) || (!api.IsLocalRemote(req.Remote) && !api.SafeGitRemote(req.Remote)) {
		return outcome{err: apiError(api.CodeInvalidRequest, "a client identity and valid target repository binding are required")}
	}
	if err := p.lockBoard(); err != nil {
		return outcome{err: err}
	}
	defer p.unlockBoard()
	p.server.mu.Lock()
	defer p.server.mu.Unlock()
	if p.bindingIsBroken() {
		return outcome{err: p.decideRebindCheck(req, BindingBlockers{}, nil)}
	}
	check := func() error {
		var blockers BindingBlockers
		var scanErr error
		if req.ExpectedRemote == p.info.Remote && p.bindingIsBound() && req.Remote != p.info.Remote {
			blockers, scanErr = p.bindingBlockers()
		}
		return p.decideRebindCheck(req, blockers, scanErr)
	}
	run := func() outcome {
		if req.Remote == p.info.Remote {
			if err := p.decideRebindNoop(req); err != nil {
				return outcome{err: err}
			}
			return outcome{status: http.StatusOK, body: p.view()}
		}
		return p.writeBinding(scope, req.ExpectedRemote, req.Remote, clientID)
	}
	applied := func() (outcome, bool) {
		records, err := p.readBindingAudit()
		if err != nil {
			return outcome{err: err}, true
		}
		if err := validateBindingRecords(p.bindingIsBound(), p.server.bindingRevisions[p.info.ID], records); err != nil {
			return outcome{err: apiError(api.CodeEvidenceIncomplete, err.Error())}, true
		}
		voided := bindingVoids(records)
		wantReceipt := scope.receipt(bindingOperation).name
		wantDigest := requestDigest(bindingOperation, req)
		for _, r := range records {
			if r.Void != "" {
				continue
			}
			if p.decideBindingApplied(r, voided[r.Attempt], r.Receipt == wantReceipt) {
				return p.bindingAuditAppliedOutcome(scope, r, wantDigest), true
			}
		}
		return outcome{}, false
	}
	return answerBindingWrite(p.idempotentChecked(scope, bindingOperation, req, check, run, applied))
}

func (p *project) bindingAuditAppliedOutcome(scope receiptScope, r bindingAudit, wantDigest string) outcome {
	if r.Digest == "" {
		if !p.hasMatchingPendingReceipt(scope, bindingOperation, wantDigest) {
			return outcome{err: apiError(api.CodeEvidenceIncomplete, "historical repository binding audit entry lacks request digest and cannot verify idempotency; inspect the current binding before retrying")}
		}
		return outcome{status: http.StatusOK, body: r.Project}
	}
	if r.Digest != wantDigest {
		return outcome{err: &api.Error{Code: api.CodeIdempotencyMismatch, Message: "idempotency key reused with a different request"}}
	}
	return outcome{status: http.StatusOK, body: r.Project}
}

func answerBindingWrite(out outcome) outcome {
	if out.err != nil || out.status != http.StatusOK {
		return out
	}
	raw, ok := out.body.(json.RawMessage)
	if !ok {
		return out
	}
	var info api.Project
	if err := json.Unmarshal(raw, &info); err != nil {
		return outcome{err: err}
	}
	if info.Policy != nil && len(info.Policy.Values) > 0 {
		var compact bytes.Buffer
		if err := json.Compact(&compact, info.Policy.Values); err != nil {
			return outcome{err: err}
		}
		info.Policy.Values = compact.Bytes()
	}
	out.body = info
	return out
}

func (p *project) writeBinding(scope receiptScope, expectedRemote, remote, clientID string) outcome {
	st, params, err := p.decideRebindBegin(expectedRemote, remote, clientID)
	if err != nil {
		return outcome{err: err}
	}
	records, err := p.readBindingAudit()
	if err != nil {
		return outcome{err: err}
	}
	revision := p.server.bindingRevisions[p.info.ID]
	if err := validateBindingRecords(p.bindingIsBound(), revision, records); err != nil {
		return outcome{err: apiError(api.CodeEvidenceIncomplete, err.Error())}
	}
	voided := bindingVoids(records)
	wantReceipt := scope.receipt(bindingOperation).name
	usedAttempts := map[string]bool{}
	for _, r := range records {
		if r.Void != "" {
			usedAttempts[r.Void] = true
			continue
		}
		usedAttempts[r.Attempt] = true
		if !voided[r.Attempt] && r.Receipt == wantReceipt {
			return outcome{err: apiError(api.CodeEvidenceIncomplete, "repository binding audit already holds a write for this receipt")}
		}
	}
	attempt, err := freshBindingAttemptID(usedAttempts)
	if err != nil {
		return outcome{err: err}
	}
	next := p.view()
	next.Remote = remote
	record := bindingAudit{Attempt: attempt, Revision: revision + 1, At: p.server.now(), ClientID: clientID, IdempotencyKey: scope.key, Receipt: wantReceipt, Digest: requestDigest(bindingOperation, api.ProjectBindingUpdate{ExpectedRemote: expectedRemote, Remote: remote}), OldRemote: p.info.Remote, NewRemote: remote, Project: next}
	if err := p.appendBindingAudit(record); err != nil {
		p.voidBinding(st, params, record)
		return outcome{err: err}
	}
	p.bindingFault("audit-appended")
	old := p.info.Remote
	pendingKey, err := p.stageBindingEvent(record, old, remote, scope, clientID)
	if err != nil {
		p.voidBinding(st, params, record)
		return outcome{err: err}
	}
	p.info.Remote = remote
	p.bindingRevision = record.Revision
	p.server.bindingRevisions[p.info.ID] = record.Revision
	if err := p.server.writeRegistry(); err != nil {
		if err := p.settleFailedRegistryWrite(err, func(reg registry) map[string]uint64 { return reg.BindingRevisions }, revision, record.Revision, func() {
			p.info.Remote = old
			p.bindingRevision = revision
			p.server.bindingRevisions[p.info.ID] = revision
		}, func() {
			p.discardPendingControlEvent(pendingKey)
			p.voidBinding(st, params, record)
		}); err != nil {
			return outcome{err: err}
		}
	}
	p.committedBindingRev.Store(record.Revision)
	p.committedBound.Store(remote != "")
	st, ok := p.stepBinding(st, projectbinding.RebindCommit{}, params)
	if !ok {
		return outcome{err: apiError(api.CodeInternal, "the project binding kernel refused rebind commit")}
	}
	p.bindingFault("registry-replaced")
	p.stepBinding(st, projectbinding.RebindFinish{}, params)
	p.drainPendingControlEvents(false)
	p.log().Info("project repository rebound", "old_binding", old, "new_binding", remote)
	return outcome{status: http.StatusOK, body: next}
}

func freshBindingAttemptID(used map[string]bool) (string, error) {
	for range 16 {
		id, err := newPolicyID()
		if err != nil {
			return "", err
		}
		if !used[id] {
			return id, nil
		}
	}
	return "", errors.New("could not allocate a fresh repository binding attempt ID")
}

func (p *project) bindingFault(stage string) {
	if p.bindingFaultHook != nil {
		p.bindingFaultHook(stage)
	}
}

func (p *project) voidBinding(st projectbinding.State, params projectbinding.Params, record bindingAudit) {
	if err := p.appendBindingAudit(bindingAudit{At: p.server.now(), Void: record.Attempt}); err != nil {
		next, _ := p.stepBinding(st, projectbinding.RebindVoidFailed{}, params)
		p.bindingBroken = projectbinding.IsBroken(next, params)
		return
	}
	p.stepBinding(st, projectbinding.RebindVoid{}, params)
}

func bindingVoids(records []bindingAudit) map[string]bool {
	voided := map[string]bool{}
	for _, r := range records {
		if r.Void != "" {
			voided[r.Void] = true
		}
	}
	return voided
}

func validateBindingRecords(bound bool, diskRev uint64, records []bindingAudit) error {
	if !bound && diskRev > 0 {
		return fmt.Errorf("corrupt repository binding audit: unbound project at revision %d", diskRev)
	}
	voided := bindingVoids(records)
	seenAttempts := map[string]bool{}
	seenReceipts := map[string]bool{}
	seenRevisions := map[uint64]bool{}
	for _, r := range records {
		if r.Void != "" {
			if r.Attempt != "" {
				return errors.New("corrupt repository binding audit: row has both attempt and void")
			}
			continue
		}
		if r.Attempt == "" {
			return errors.New("corrupt repository binding audit: write row missing attempt")
		}
		if seenAttempts[r.Attempt] {
			return errors.New("corrupt repository binding audit: duplicate attempt " + r.Attempt)
		}
		seenAttempts[r.Attempt] = true
		if voided[r.Attempt] {
			continue
		}
		if seenReceipts[r.Receipt] {
			return errors.New("corrupt repository binding audit: duplicate receipt " + r.Receipt)
		}
		seenReceipts[r.Receipt] = true
		if r.Revision == 0 || r.Revision > diskRev {
			continue
		}
		if seenRevisions[r.Revision] {
			return fmt.Errorf("corrupt repository binding audit: duplicate applied revision %d", r.Revision)
		}
		seenRevisions[r.Revision] = true
	}
	if uint64(len(seenRevisions)) != diskRev {
		return fmt.Errorf("corrupt repository binding audit: expected %d applied revisions, found %d", diskRev, len(seenRevisions))
	}
	return nil
}

func (p *project) openBindingAudit() error {
	records, err := p.readBindingAudit()
	if err != nil {
		return err
	}
	return p.applyBindingAudit(records)
}

func (p *project) openBindingAuditRows(rows []board.StoredBindingAudit) error {
	records, err := decodeBindingAuditRows(rows)
	if err != nil {
		return err
	}
	return p.applyBindingAudit(records)
}

func decodeBindingAuditRows(rows []board.StoredBindingAudit) ([]bindingAudit, error) {
	records := make([]bindingAudit, 0, len(rows))
	for _, row := range rows {
		var record bindingAudit
		if err := json.Unmarshal(row.Payload, &record); err != nil {
			return nil, fmt.Errorf("corrupt repository binding audit row %d: %w", row.Seq, err)
		}
		records = append(records, record)
	}
	return records, nil
}

func (p *project) applyBindingAudit(records []bindingAudit) error {
	if err := validateBindingRecords(p.bindingIsBound(), p.bindingRevision, records); err != nil {
		return err
	}
	voided := bindingVoids(records)
	for _, r := range records {
		if r.Void == "" && !voided[r.Attempt] && p.decideBindingAuditVoid(r) {
			if err := p.appendBindingAudit(bindingAudit{At: p.server.now(), Void: r.Attempt}); err != nil {
				return err
			}
		}
	}
	return nil
}

func (p *project) readBindingAudit() ([]bindingAudit, error) {
	var records []bindingAudit
	err := p.readTx(context.Background(), func(r *board.ReadTx) error {
		rows, err := r.ListBindingAudit()
		if err != nil {
			return err
		}
		records, err = decodeBindingAuditRows(rows)
		return err
	})
	return records, err
}

func (p *project) appendBindingAudit(record bindingAudit) error {
	payload, err := json.Marshal(record)
	if err != nil {
		return err
	}
	return p.writeTx(context.Background(), func(tx *board.Tx) error {
		_, err := tx.AppendBindingAudit(board.StoredBindingAudit{
			Attempt:     record.Attempt,
			Revision:    record.Revision,
			VoidAttempt: record.Void,
			Payload:     payload,
			CreatedAt:   formatOptionalTime(record.At),
		})
		return err
	})
}
