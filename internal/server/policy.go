package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/statemachine/projectpolicy"
)

const (
	policyOperation  = "project-policy"
	policyVoidReason = "not_applied"
)

type policyAuditWrite struct {
	Attempt        string          `json:"attempt"`
	Epoch          string          `json:"epoch"`
	Revision       uint64          `json:"revision"`
	At             time.Time       `json:"at"`
	UpdatedBy      string          `json:"updated_by"`
	ClientID       string          `json:"client_id"`
	IdempotencyKey string          `json:"idempotency_key"`
	Receipt        string          `json:"receipt,omitempty"`
	Digest         string          `json:"digest,omitempty"`
	OldValues      json.RawMessage `json:"old_values"`
	NewValues      json.RawMessage `json:"new_values"`
}

type policyAuditVoid struct {
	At     time.Time  `json:"at"`
	Void   policyVoid `json:"void"`
	Reason string     `json:"reason"`
}

type policyVoid struct {
	Attempt        string `json:"attempt"`
	Epoch          string `json:"epoch"`
	Revision       uint64 `json:"revision"`
	IdempotencyKey string `json:"idempotency_key"`
}

type policyAuditRecord struct {
	policyAuditWrite
	Void   *policyVoid `json:"void,omitempty"`
	Reason string      `json:"reason,omitempty"`
}

func (r policyAuditWrite) policy() api.ProjectPolicy {
	return withoutRetiredValues(api.ProjectPolicy{Epoch: r.Epoch, Revision: r.Revision, Values: r.NewValues, UpdatedAt: r.At, UpdatedBy: r.UpdatedBy})
}

func withoutRetiredValues(policy api.ProjectPolicy) api.ProjectPolicy {
	policy.Values = config.WithoutRetiredPolicyKeys(policy.Values)
	return policy
}

func answerPolicyWrite(out outcome) outcome {
	if out.err != nil || out.status != http.StatusOK {
		return out
	}
	if body, ok := out.body.(json.RawMessage); ok {
		var policy api.ProjectPolicy
		if json.Unmarshal(body, &policy) == nil {
			out.body = withoutRetiredValues(policy)
		}
	}
	return out
}

func (r policyAuditWrite) void(at time.Time) policyAuditVoid {
	return policyAuditVoid{At: at, Void: policyVoid{Attempt: r.Attempt, Epoch: r.Epoch, Revision: r.Revision, IdempotencyKey: r.IdempotencyKey}, Reason: policyVoidReason}
}

func (r policyAuditWrite) appliedTo(current api.ProjectPolicy) bool {
	return current.Revision > 0 && r.Epoch == current.Epoch && r.Revision <= current.Revision
}

func (p *project) policyView() api.ProjectPolicy {
	if current := p.policy.Load(); current != nil {
		return *current
	}
	return api.ProjectPolicy{}
}

func (p *project) view() api.Project {
	info, policy := p.info, p.policyView()
	info.Policy = &policy
	return info
}

func projectPolicyFromStored(sp board.StoredPolicy) api.ProjectPolicy {
	var updatedAt time.Time
	if sp.UpdatedAt != "" {
		updatedAt, _ = time.Parse(time.RFC3339Nano, sp.UpdatedAt)
	}
	return api.ProjectPolicy{Epoch: sp.Epoch, Revision: sp.Revision, Values: json.RawMessage(sp.ValuesJSON), UpdatedAt: updatedAt, UpdatedBy: sp.UpdatedBy}
}

func (p *project) openPolicy() error {
	var sp board.StoredPolicy
	var found bool
	var auditRows []board.StoredPolicyAudit
	if err := p.readTx(context.Background(), func(r *board.ReadTx) error {
		var err error
		if sp, found, err = r.GetPolicy(); err != nil {
			return err
		}
		auditRows, err = r.ListPolicyAudit()
		return err
	}); err != nil {
		return err
	}
	return p.openPolicyFromSnapshot(sp, found, auditRows)
}

func (p *project) openPolicyFromSnapshot(sp board.StoredPolicy, found bool, auditRows []board.StoredPolicyAudit) error {
	var current api.ProjectPolicy
	if found {
		current = projectPolicyFromStored(sp)
	}
	if err := p.decideOpenPolicy(found, current); err != nil {
		return err
	}
	current = withoutRetiredValues(current)
	p.policy.Store(&current)
	return p.voidUnappliedPolicyRecords(current, p.decodePolicyAuditRows(auditRows))
}

func appendPolicyVoidTx(tx *board.Tx, r policyAuditWrite, now time.Time) error {
	payload, err := json.Marshal(r.void(now))
	if err != nil {
		return err
	}
	_, err = tx.AppendPolicyAudit(board.StoredPolicyAudit{
		Attempt: r.Attempt, Epoch: r.Epoch, Revision: r.Revision, VoidAttempt: r.Attempt, Payload: payload, CreatedAt: now.UTC().Format(time.RFC3339Nano),
	})
	return err
}

func (p *project) voidUnappliedPolicyRecords(current api.ProjectPolicy, records []policyAuditRecord) error {
	voided := voidedPolicyAttempts(records)
	var toVoid []policyAuditWrite
	for _, r := range records {
		if r.Void == nil && !voided[r.Attempt] && p.decidePolicyAuditVoid(current, r.policyAuditWrite) {
			toVoid = append(toVoid, r.policyAuditWrite)
		}
	}
	if len(toVoid) == 0 {
		return nil
	}
	return p.writeTx(context.Background(), func(tx *board.Tx) error {
		now := p.server.now()
		for _, r := range toVoid {
			if err := appendPolicyVoidTx(tx, r, now); err != nil {
				return err
			}
			p.log().Warn("voided a project policy write that did not take effect", "epoch", r.Epoch, "revision", r.Revision, "attempt", r.Attempt)
		}
		return nil
	})
}

func voidedPolicyAttempts(records []policyAuditRecord) map[string]bool {
	voided := map[string]bool{}
	for _, r := range records {
		if r.Void != nil {
			voided[r.Void.Attempt] = true
		}
	}
	return voided
}

func (p *project) decodePolicyAuditRows(rows []board.StoredPolicyAudit) []policyAuditRecord {
	records := make([]policyAuditRecord, 0, len(rows))
	for _, row := range rows {
		var rec policyAuditRecord
		if err := json.Unmarshal(row.Payload, &rec); err != nil {
			p.log().Warn("skipped a damaged project policy audit line", "error", err)
			continue
		}
		records = append(records, rec)
	}
	return records
}

func (p *project) readPolicyAudit() ([]policyAuditRecord, error) {
	var records []policyAuditRecord
	err := p.readTx(context.Background(), func(r *board.ReadTx) error {
		rows, err := r.ListPolicyAudit()
		if err != nil {
			return err
		}
		records = p.decodePolicyAuditRows(rows)
		return nil
	})
	return records, err
}

func (p *project) putPolicy(scope receiptScope, req api.PolicyWrite, submitter, clientID string) outcome {
	clientValid := api.ValidIdentity(clientID)
	values, err := config.ValidatePolicyValues(req.Values)
	if !p.decideAdmitPut(false, clientValid, err == nil, false, true) {
		if !clientValid {
			return outcome{err: apiError(api.CodeInvalidRequest, api.HeaderClientID+" header is required and must be an identity")}
		}
		if err != nil {
			return outcome{err: apiError(api.CodeInvalidRequest, err.Error())}
		}
		return outcome{err: apiError(api.CodeInvalidRequest, "project policy write refused")}
	}
	canonical, err := json.Marshal(values)
	if err != nil {
		return outcome{err: err}
	}
	if err := p.lockBoard(); err != nil {
		return outcome{err: err}
	}
	defer p.unlockBoard()
	if api.ValidIdentity(scope.key) {
		found, err := p.policyReceiptExists(scope)
		if err != nil {
			return outcome{err: err}
		}
		var submitterErr error
		if !found {
			_, submitterErr = board.NormalizePersonField("submitter", submitter)
		}
		if !p.decideAdmitPut(false, true, true, found, submitterErr == nil) {
			if submitterErr != nil {
				return outcome{err: submitterErr}
			}
			return outcome{err: apiError(api.CodeInvalidRequest, "project policy write refused")}
		}
	}
	run := func() outcome {
		updatedBy, err := board.NormalizePersonField("submitter", submitter)
		if err != nil {
			return outcome{err: err}
		}
		return p.writePolicy(scope, req, canonical, updatedBy, clientID)
	}
	return answerPolicyWrite(p.idempotent(scope, policyOperation, req, run, func() (outcome, bool) {
		return p.policyAppliedWithDigest(scope, req.ExpectedRevision, requestDigest(policyOperation, req))
	}))
}

func (p *project) policyReceiptExists(scope receiptScope) (bool, error) {
	if _, found, err := p.readReceipt(scope.receipt(policyOperation).key()); err != nil || found {
		return found, err
	}
	existing, found, err := p.readReceipt(legacyReceipt(scope.key).key())
	if err != nil || !found {
		return false, err
	}
	return existing.Key == scope.key && existing.Operation == policyOperation, nil
}

func (p *project) writePolicy(scope receiptScope, req api.PolicyWrite, values json.RawMessage, updatedBy, clientID string) outcome {
	current := p.policyView()
	st, params, err := p.decidePolicyWriteBegin(current, req.ExpectedRevision)
	if err != nil {
		return outcome{err: err}
	}
	epoch := current.Epoch
	if !projectpolicy.IsSet(st, params) {
		if epoch, err = newPolicyID(); err != nil {
			return outcome{err: err}
		}
	}
	attempt, err := newPolicyID()
	if err != nil {
		return outcome{err: err}
	}
	var receiptName string
	if api.ValidIdentity(scope.key) {
		receiptName = scope.receipt(policyOperation).name
	}
	now := p.server.now()
	record := policyAuditWrite{
		Attempt: attempt, Epoch: epoch, Revision: current.Revision + 1, At: now, UpdatedBy: updatedBy, ClientID: clientID,
		IdempotencyKey: scope.key, Receipt: receiptName, Digest: requestDigest(policyOperation, req), OldValues: current.Values, NewValues: values,
	}
	next := record.policy()
	auditPayload, err := json.Marshal(record)
	if err != nil {
		return outcome{err: err}
	}
	ev, err := newProjectPolicyUpdatedEvent(p.info, current.Values, next, scope.origin, scope.eventActor(updatedBy))
	if err != nil {
		return outcome{err: err}
	}
	if err := p.writeTx(context.Background(), func(tx *board.Tx) error {
		_, err := tx.AppendPolicyAudit(board.StoredPolicyAudit{
			Attempt: record.Attempt, Epoch: record.Epoch, Revision: record.Revision, Payload: auditPayload, CreatedAt: now.UTC().Format(time.RFC3339Nano),
		})
		return err
	}); err != nil {
		return outcome{err: err}
	}
	p.policyFault("audit-appended")
	if err := p.writeTx(context.Background(), func(tx *board.Tx) error {
		if err := tx.PutPolicy(board.StoredPolicy{
			Epoch: next.Epoch, Revision: next.Revision, ValuesJSON: string(next.Values), UpdatedAt: next.UpdatedAt.UTC().Format(time.RFC3339Nano), UpdatedBy: next.UpdatedBy,
		}); err != nil {
			return err
		}
		return p.stageOutboxBatch(tx, []api.Event{ev})
	}); err != nil {
		if voidErr := p.writeTx(context.Background(), func(tx *board.Tx) error { return appendPolicyVoidTx(tx, record, p.server.now()) }); voidErr != nil {
			p.stepPolicy(st, projectpolicy.WriteVoidFailed{}, params)
			return outcome{err: errors.Join(err, voidErr)}
		}
		p.stepPolicy(st, projectpolicy.WriteVoid{}, params)
		return outcome{err: err}
	}
	st, ok := p.stepPolicy(st, projectpolicy.WriteCommit{}, params)
	if !ok {
		return outcome{err: apiError(api.CodeInternal, "the project policy kernel refused write commit")}
	}
	p.policy.Store(&next)
	p.policyFault("policy-replaced")
	p.stepPolicy(st, projectpolicy.WriteFinish{}, params)
	return outcome{status: http.StatusOK, body: next}
}

func (p *project) policyRenewal(renewal api.Renewal) api.Renewal {
	policy := p.policyView()
	renewal.PolicyEpoch, renewal.PolicyRevision = policy.Epoch, policy.Revision
	return renewal
}

func (p *project) policyApplied(scope receiptScope, expected uint64) (outcome, bool) {
	return p.policyAppliedWithDigest(scope, expected, "")
}

func (p *project) policyAppliedWithDigest(scope receiptScope, expected uint64, wantDigest string) (outcome, bool) {
	if !api.ValidIdentity(scope.key) {
		return outcome{}, false
	}
	records, err := p.readPolicyAudit()
	if err != nil {
		return outcome{err: err}, true
	}
	current, voided, wantReceipt := p.policyView(), voidedPolicyAttempts(records), scope.receipt(policyOperation).name
	var scopedMatches []policyAuditWrite
	for _, r := range records {
		if r.Void == nil && r.Receipt != "" && p.decidePolicyApplied(current, r.policyAuditWrite, voided[r.Attempt], r.Receipt == wantReceipt) {
			scopedMatches = append(scopedMatches, r.policyAuditWrite)
		}
	}
	if len(scopedMatches) == 1 {
		if wantDigest != "" {
			if scopedMatches[0].Digest == "" {
				if !p.hasMatchingPendingReceipt(scope, policyOperation, wantDigest) {
					return outcome{err: apiError(api.CodeEvidenceIncomplete, "historical project policy audit entry lacks request digest and cannot verify idempotency; inspect the current policy before retrying")}, true
				}
			} else if scopedMatches[0].Digest != wantDigest {
				return outcome{err: &api.Error{Code: api.CodeIdempotencyMismatch, Message: "idempotency key reused with a different request"}}, true
			}
		}
		return outcome{status: http.StatusOK, body: scopedMatches[0].policy()}, true
	}
	if len(scopedMatches) > 1 {
		return outcome{err: apiError(api.CodeEvidenceIncomplete, "ambiguous project policy audit history for pending write")}, true
	}
	if expected == math.MaxUint64 {
		return outcome{}, false
	}
	targetRev := expected + 1
	for _, r := range records {
		if r.Void == nil && r.Receipt == "" && p.decidePolicyApplied(current, r.policyAuditWrite, voided[r.Attempt], r.IdempotencyKey == scope.key) && r.Revision == targetRev {
			return outcome{err: apiError(api.CodeEvidenceIncomplete, "legacy project policy audit entry lacks receipt scope and cannot prove whether this pending write took effect; inspect the current policy before retrying")}, true
		}
	}
	return outcome{}, false
}

func (p *project) policyFault(stage string) {
	if p.policyFaultHook != nil {
		p.policyFaultHook(stage)
	}
}

func newPolicyID() (string, error) {
	var entropy [16]byte
	if _, err := rand.Read(entropy[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(entropy[:]), nil
}

func (s *Server) policyRoutes(mux *routeTable) {
	const route = "/api/v1/projects/{project}/policy"
	s.projectRoute(mux, "GET "+route, func(p *project, _ *http.Request) outcome { return outcome{status: http.StatusOK, body: p.policyView()} })
	s.projectRoute(mux, "PUT "+route, func(p *project, r *http.Request) outcome {
		var wire struct {
			ExpectedRevision *uint64         `json:"expected_revision"`
			Values           json.RawMessage `json:"values"`
			Submitter        string          `json:"submitter,omitempty"`
		}
		if err := decode(r, &wire); err != nil {
			return outcome{err: err}
		}
		if wire.ExpectedRevision == nil {
			return outcome{err: apiError(api.CodeInvalidRequest, "expected_revision is required")}
		}
		req := api.PolicyWrite{ExpectedRevision: *wire.ExpectedRevision, Values: wire.Values, Submitter: wire.Submitter}
		submitter, err := attribution(r, req.Submitter)
		if err != nil {
			return outcome{err: err}
		}
		return p.putPolicy(scopeOf(r), req, submitter, r.Header.Get(api.HeaderClientID))
	})
}
