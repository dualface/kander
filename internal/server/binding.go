package server

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/server/eventstore"
	"github.com/dualface/kander/v2/internal/statemachine/projectbinding"
)

const bindingOperation = "project-binding"

var bindingAuditFile = filepath.Join("control", "binding-audit.jsonl")

// The revision is committed in projects.json with the new binding. Audit lines
// precede that replacement; recovery voids attempts beyond the stored revision.
// The original answer and receipt scope make an interrupted retry independent
// of later bindings, policy changes, or the self-reported client ID.
type bindingAudit struct {
	Attempt        string      `json:"attempt"`
	Revision       uint64      `json:"revision"`
	At             time.Time   `json:"at"`
	ClientID       string      `json:"client_id"`
	IdempotencyKey string      `json:"idempotency_key"`
	Receipt        string      `json:"receipt"`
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
		voided := bindingVoids(records)
		wantReceipt := scope.receipt(bindingOperation).name
		for _, r := range records {
			if r.Void != "" {
				continue
			}
			if p.decideBindingApplied(r, voided[r.Attempt], r.Receipt == wantReceipt) {
				return outcome{status: http.StatusOK, body: r.Project}, true
			}
		}
		return outcome{}, false
	}
	return answerBindingWrite(p.idempotentChecked(scope, bindingOperation, req, check, run, applied))
}

// Stored receipts are indented JSON. Normalize the raw policy object so the
// response has the same representation on its first answer and every replay.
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
	attempt, err := newPolicyID()
	if err != nil {
		return outcome{err: err}
	}
	revision := p.server.bindingRevisions[p.info.ID]
	next := p.view()
	next.Remote = remote
	record := bindingAudit{Attempt: attempt, Revision: revision + 1, At: p.server.now(), ClientID: clientID, IdempotencyKey: scope.key, Receipt: scope.receipt(bindingOperation).name, OldRemote: p.info.Remote, NewRemote: remote, Project: next}
	if err := p.appendBindingAudit(record); err != nil {
		p.voidBinding(st, params, record)
		return outcome{err: err}
	}
	p.bindingFault("audit-appended")
	old := p.info.Remote
	p.info.Remote = remote
	p.server.bindingRevisions[p.info.ID] = record.Revision
	if err := p.server.writeRegistry(); err != nil {
		p.info.Remote = old
		p.server.bindingRevisions[p.info.ID] = revision
		p.voidBinding(st, params, record)
		return outcome{err: err}
	}
	st, ok := p.stepBinding(st, projectbinding.RebindCommit{}, params)
	if !ok {
		return outcome{err: apiError(api.CodeInternal, "the project binding kernel refused rebind commit")}
	}
	p.bindingFault("registry-replaced")
	p.stepBinding(st, projectbinding.RebindFinish{}, params)
	if ev, err := newProjectReboundEvent(p.info, record.Revision, old, remote, scope.origin, scope.eventActor(clientID), record.At); err != nil {
		p.log().Error("build project rebound event", "error", err)
	} else {
		p.emitPendingControlEvent(pendingBindingEventFile, eventstore.Record{
			OutboxID: fmt.Sprintf("%s:binding:%d", p.info.ID, record.Revision),
			Event:    ev,
		})
	}
	p.log().Info("project repository rebound", "old_binding", old, "new_binding", remote)
	return outcome{status: http.StatusOK, body: next}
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

func (p *project) openBindingAudit() error {
	records, err := p.readBindingAudit()
	if err != nil {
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
	data, found, err := fs.ReadRegularFileIfExists(p.root, filepath.Join(p.root, bindingAuditFile))
	if err != nil || !found {
		return nil, err
	}
	if len(data) > 0 && data[len(data)-1] != '\n' {
		if err := p.appendBindingLine(nil); err != nil {
			return nil, err
		}
	}
	scanner := bufio.NewScanner(bytes.NewReader(data))
	scanner.Buffer(make([]byte, 64<<10), maxBody)
	var records []bindingAudit
	for scanner.Scan() {
		if len(bytes.TrimSpace(scanner.Bytes())) == 0 {
			continue
		}
		var record bindingAudit
		if err := json.Unmarshal(scanner.Bytes(), &record); err != nil {
			// Like policy audit recovery, retain and report torn lines. No registry
			// write follows an append that did not finish successfully.
			p.log().Warn("skipped a damaged repository binding audit line", "error", err)
			continue
		}
		records = append(records, record)
	}
	return records, scanner.Err()
}

func (p *project) appendBindingAudit(record bindingAudit) error {
	line, err := json.Marshal(record)
	if err != nil {
		return err
	}
	return p.appendBindingLine(line)
}

func (p *project) appendBindingLine(line []byte) error {
	file, err := fs.OpenAppendFile(p.root, filepath.Join(p.root, bindingAuditFile))
	if err != nil {
		return err
	}
	_, writeErr := file.Write(append(line, '\n'))
	return errors.Join(writeErr, file.Sync(), file.Close())
}
