package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/statemachine/projectrename"
)

const renameOperation = "project-rename"

type renameAudit struct {
	Attempt        string      `json:"attempt"`
	Revision       uint64      `json:"revision"`
	At             time.Time   `json:"at"`
	ClientID       string      `json:"client_id"`
	IdempotencyKey string      `json:"idempotency_key"`
	Receipt        string      `json:"receipt"`
	Digest         string      `json:"digest,omitempty"`
	OldName        string      `json:"old_name"`
	NewName        string      `json:"new_name"`
	Project        api.Project `json:"project"`
	Void           string      `json:"void,omitempty"`
}

func (s *Server) renameRoutes(mux *routeTable) {
	s.projectRoute(mux, "POST /api/v1/projects/{project}/rename", func(p *project, r *http.Request) outcome {
		var req api.ProjectRename
		if err := decode(r, &req); err != nil {
			return outcome{err: err}
		}
		return p.rename(scopeOf(r), req, r.Header.Get(api.HeaderClientID))
	})
}

func (p *project) renameNameConflictLocked(newName string) bool {
	if otherID, ok := p.server.byName[newName]; ok && otherID != p.info.ID {
		return true
	}
	if otherID, ok := p.server.unopenedByName[newName]; ok && otherID != p.info.ID {
		return true
	}
	return false
}

func (p *project) rename(scope receiptScope, req api.ProjectRename, clientID string) outcome {
	if !api.ValidIdentity(clientID) || !api.ValidProjectName(req.NewName) || req.ExpectedName == "" {
		return outcome{err: apiError(api.CodeInvalidRequest, "a client identity, expected_name, and valid new_name are required")}
	}
	if err := p.lockBoard(); err != nil {
		return outcome{err: err}
	}
	defer p.unlockBoard()
	p.server.mu.Lock()
	defer p.server.mu.Unlock()
	if p.renameIsBroken() {
		return outcome{err: p.decideRenameCheck(req, false, BindingBlockers{}, nil)}
	}
	check := func() error {
		var nameConflict bool
		var blockers BindingBlockers
		var scanErr error
		if req.ExpectedName == p.info.Name && req.NewName != p.info.Name {
			nameConflict = p.renameNameConflictLocked(req.NewName)
			if !nameConflict {
				blockers, scanErr = p.bindingBlockers()
			}
		}
		return p.decideRenameCheck(req, nameConflict, blockers, scanErr)
	}
	ran := false
	run := func() outcome {
		ran = true
		if req.NewName == p.info.Name {
			if err := p.decideRenameNoop(req); err != nil {
				return outcome{err: err}
			}
			return outcome{status: http.StatusOK, body: p.view()}
		}
		return p.writeRename(scope, req.ExpectedName, req.NewName, clientID)
	}
	applied := func() (outcome, bool) {
		records, err := p.readRenameAudit()
		if err != nil {
			return outcome{err: err}, true
		}
		currentRev := p.server.renameRevisions[p.info.ID]
		if err := validateRenameRecords(currentRev, records); err != nil {
			return outcome{err: apiError(api.CodeEvidenceIncomplete, err.Error())}, true
		}
		voided := renameVoids(records)
		wantReceipt := scope.receipt(renameOperation).name
		wantDigest := requestDigest(renameOperation, req)
		for _, r := range records {
			if r.Void != "" {
				continue
			}
			if p.decideRenameApplied(r, voided[r.Attempt], r.Receipt == wantReceipt) {
				return p.renameAuditAppliedOutcome(scope, r, wantDigest), true
			}
		}
		return outcome{}, false
	}
	out := answerBindingWrite(p.idempotentChecked(scope, renameOperation, req, check, run, applied))
	if !ran && req.ExpectedName != req.NewName && out.err == nil && out.status == http.StatusOK {
		p.drainPendingControlEvents(false)
	}
	return out
}

func (p *project) renameAuditAppliedOutcome(scope receiptScope, r renameAudit, wantDigest string) outcome {
	if r.Digest == "" {
		if !p.hasMatchingPendingReceipt(scope, renameOperation, wantDigest) {
			return outcome{err: apiError(api.CodeEvidenceIncomplete, "historical project rename audit entry lacks request digest and cannot verify idempotency; inspect the current project name before retrying")}
		}
		return outcome{status: http.StatusOK, body: r.Project}
	}
	if r.Digest != wantDigest {
		return outcome{err: &api.Error{Code: api.CodeIdempotencyMismatch, Message: "idempotency key reused with a different request"}}
	}
	return outcome{status: http.StatusOK, body: r.Project}
}

func (p *project) writeRename(scope receiptScope, expectedName, newName, clientID string) outcome {
	nameConflict := p.renameNameConflictLocked(newName)
	st, params, err := p.decideRenameBegin(expectedName, newName, clientID, nameConflict)
	if err != nil {
		return outcome{err: err}
	}
	records, err := p.readRenameAudit()
	if err != nil {
		return outcome{err: err}
	}
	revision := p.server.renameRevisions[p.info.ID]
	if err := validateRenameRecords(revision, records); err != nil {
		return outcome{err: apiError(api.CodeEvidenceIncomplete, err.Error())}
	}
	voided := renameVoids(records)
	wantReceipt := scope.receipt(renameOperation).name
	usedAttempts := map[string]bool{}
	for _, r := range records {
		if r.Void != "" {
			usedAttempts[r.Void] = true
			continue
		}
		usedAttempts[r.Attempt] = true
		if !voided[r.Attempt] && r.Receipt == wantReceipt {
			return outcome{err: apiError(api.CodeEvidenceIncomplete, "project rename audit already holds a write for this receipt")}
		}
	}
	attempt, err := freshRenameAttemptID(usedAttempts)
	if err != nil {
		return outcome{err: err}
	}
	next := p.view()
	next.Name = newName
	record := renameAudit{
		Attempt:        attempt,
		Revision:       revision + 1,
		At:             p.server.now(),
		ClientID:       clientID,
		IdempotencyKey: scope.key,
		Receipt:        wantReceipt,
		Digest:         requestDigest(renameOperation, api.ProjectRename{ExpectedName: expectedName, NewName: newName}),
		OldName:        p.info.Name,
		NewName:        newName,
		Project:        next,
	}
	if err := p.appendRenameAudit(record); err != nil {
		p.voidRename(st, params, record)
		return outcome{err: err}
	}
	p.renameFault("audit-appended")
	oldName := p.info.Name
	pendingKey, err := p.stageRenameEvent(record, oldName, newName, scope, clientID)
	if err != nil {
		p.voidRename(st, params, record)
		return outcome{err: err}
	}
	p.renameFault("event-staged")
	p.info.Name = newName
	p.setName(newName)
	delete(p.server.byName, oldName)
	p.server.byName[newName] = p.info.ID
	p.renameRevision = record.Revision
	p.server.renameRevisions[p.info.ID] = record.Revision
	if err := p.server.writeRegistry(); err != nil {
		if err := p.settleFailedRegistryWrite(err, func(reg registry) map[string]uint64 { return reg.RenameRevisions }, revision, record.Revision, func() {
			p.info.Name = oldName
			p.setName(oldName)
			delete(p.server.byName, newName)
			p.server.byName[oldName] = p.info.ID
			p.renameRevision = revision
			p.server.renameRevisions[p.info.ID] = revision
		}, func() {
			p.discardPendingControlEvent(pendingKey)
			p.voidRename(st, params, record)
		}); err != nil {
			return outcome{err: err}
		}
	}
	p.committedRenameRev.Store(record.Revision)
	st, ok := p.stepRename(st, projectrename.RenameCommit{}, params)
	if !ok {
		return outcome{err: apiError(api.CodeInternal, "the project rename kernel refused rename commit")}
	}
	p.renameFault("registry-replaced")
	p.stepRename(st, projectrename.RenameFinish{}, params)
	p.drainPendingControlEvents(false)
	p.log().Info("project renamed", "old_name", oldName, "new_name", newName)
	return outcome{status: http.StatusOK, body: next}
}

func freshRenameAttemptID(used map[string]bool) (string, error) {
	for range 16 {
		id, err := newPolicyID()
		if err != nil {
			return "", err
		}
		if !used[id] {
			return id, nil
		}
	}
	return "", errors.New("could not allocate a fresh project rename attempt ID")
}

func (p *project) renameFault(stage string) {
	if p.renameFaultHook != nil {
		p.renameFaultHook(stage)
	}
}

func (p *project) voidRename(st projectrename.State, params projectrename.Params, record renameAudit) {
	if err := p.appendRenameAudit(renameAudit{At: p.server.now(), Void: record.Attempt}); err != nil {
		next, _ := p.stepRename(st, projectrename.RenameVoidFailed{}, params)
		p.renameBroken = projectrename.IsBroken(next, params)
		return
	}
	p.stepRename(st, projectrename.RenameVoid{}, params)
}

func renameVoids(records []renameAudit) map[string]bool {
	voided := map[string]bool{}
	for _, r := range records {
		if r.Void != "" {
			voided[r.Void] = true
		}
	}
	return voided
}

func validateRenameRecords(diskRev uint64, records []renameAudit) error {
	voided := renameVoids(records)
	seenAttempts := map[string]bool{}
	seenReceipts := map[string]bool{}
	seenRevisions := map[uint64]bool{}
	for _, r := range records {
		if r.Void != "" {
			if r.Attempt != "" {
				return errors.New("corrupt project rename audit: row has both attempt and void")
			}
			continue
		}
		if r.Attempt == "" {
			return errors.New("corrupt project rename audit: write row missing attempt")
		}
		if seenAttempts[r.Attempt] {
			return errors.New("corrupt project rename audit: duplicate attempt " + r.Attempt)
		}
		seenAttempts[r.Attempt] = true
		if voided[r.Attempt] {
			continue
		}
		if seenReceipts[r.Receipt] {
			return errors.New("corrupt project rename audit: duplicate receipt " + r.Receipt)
		}
		seenReceipts[r.Receipt] = true
		if r.Revision == 0 || r.Revision > diskRev {
			continue
		}
		if r.Receipt == "" {
			return errors.New("corrupt project rename audit: applied write row missing receipt")
		}
		if seenRevisions[r.Revision] {
			return fmt.Errorf("corrupt project rename audit: duplicate applied revision %d", r.Revision)
		}
		seenRevisions[r.Revision] = true
	}
	if uint64(len(seenRevisions)) != diskRev {
		return fmt.Errorf("corrupt project rename audit: expected %d applied revisions, found %d", diskRev, len(seenRevisions))
	}
	return nil
}

func (p *project) openRenameAudit() error {
	records, err := p.readRenameAudit()
	if err != nil {
		return err
	}
	return p.applyRenameAudit(records)
}

func (p *project) openRenameAuditRows(rows []board.StoredRenameAudit) error {
	records, err := decodeRenameAuditRows(rows)
	if err != nil {
		return err
	}
	return p.applyRenameAudit(records)
}

func decodeRenameAuditRows(rows []board.StoredRenameAudit) ([]renameAudit, error) {
	records := make([]renameAudit, 0, len(rows))
	for _, row := range rows {
		var record renameAudit
		if err := json.Unmarshal(row.Payload, &record); err != nil {
			return nil, fmt.Errorf("corrupt project rename audit row %d: %w", row.Seq, err)
		}
		records = append(records, record)
	}
	return records, nil
}

func (p *project) applyRenameAudit(records []renameAudit) error {
	if err := validateRenameRecords(p.renameRevision, records); err != nil {
		return err
	}
	voided := renameVoids(records)
	for _, r := range records {
		if r.Void == "" && !voided[r.Attempt] && p.decideRenameAuditVoid(r) {
			if err := p.appendRenameAudit(renameAudit{At: p.server.now(), Void: r.Attempt}); err != nil {
				return err
			}
		}
	}
	return nil
}

func (p *project) readRenameAudit() ([]renameAudit, error) {
	var records []renameAudit
	err := p.readTx(context.Background(), func(r *board.ReadTx) error {
		rows, err := r.ListRenameAudit()
		if err != nil {
			return err
		}
		records, err = decodeRenameAuditRows(rows)
		return err
	})
	return records, err
}

func (p *project) appendRenameAudit(record renameAudit) error {
	payload, err := json.Marshal(record)
	if err != nil {
		return err
	}
	return p.writeTx(context.Background(), func(tx *board.Tx) error {
		_, err := tx.AppendRenameAudit(board.StoredRenameAudit{
			Attempt:     record.Attempt,
			Revision:    record.Revision,
			VoidAttempt: record.Void,
			Payload:     payload,
			CreatedAt:   formatOptionalTime(record.At),
		})
		return err
	})
}
