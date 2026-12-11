package server

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"math"
	"net/http"
	"path/filepath"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/statemachine/projectpolicy"
)

// The project policy lives beside the board, in the control directory of the
// project, so a board import or replacement never touches it:
// control/policy.json holds the current policy and control/policy-audit.jsonl
// one line per write. A write appends its audit line first and then replaces
// policy.json, so a crash between the two leaves an audit line that never
// took effect; startup recovery appends a void line for it and never
// rewrites an earlier line. See docs/project-policy.md.
var (
	policyFile      = filepath.Join("control", "policy.json")
	policyAuditFile = filepath.Join("control", "policy-audit.jsonl")
)

const (
	policyOperation  = "project-policy"
	policyVoidReason = "not_applied"
)

// policyAuditWrite is the audit line of one physical write attempt. Every field
// is written, an empty submitter and the null old values of a first write
// included. Attempt is a random ID of the attempt: a retry with the same
// idempotency key is another attempt, so a void line cancels exactly one.
type policyAuditWrite struct {
	Attempt        string          `json:"attempt"`
	Epoch          string          `json:"epoch"`
	Revision       uint64          `json:"revision"`
	At             time.Time       `json:"at"`
	UpdatedBy      string          `json:"updated_by"`
	ClientID       string          `json:"client_id"`
	IdempotencyKey string          `json:"idempotency_key"`
	Receipt        string          `json:"receipt,omitempty"`
	OldValues      json.RawMessage `json:"old_values"`
	NewValues      json.RawMessage `json:"new_values"`
}

// policyAuditVoid is the audit line that cancels one attempt that never took
// effect.
type policyAuditVoid struct {
	At     time.Time  `json:"at"`
	Void   policyVoid `json:"void"`
	Reason string     `json:"reason"`
}

// policyVoid names the attempt a void line cancels.
type policyVoid struct {
	Attempt        string `json:"attempt"`
	Epoch          string `json:"epoch"`
	Revision       uint64 `json:"revision"`
	IdempotencyKey string `json:"idempotency_key"`
}

// policyAuditRecord reads either kind of audit line.
type policyAuditRecord struct {
	policyAuditWrite
	Void   *policyVoid `json:"void,omitempty"`
	Reason string      `json:"reason,omitempty"`
}

func (r policyAuditWrite) policy() api.ProjectPolicy {
	return withoutRetiredValues(api.ProjectPolicy{Epoch: r.Epoch, Revision: r.Revision, Values: r.NewValues, UpdatedAt: r.At, UpdatedBy: r.UpdatedBy})
}

// withoutRetiredValues is policy without the retired rules key in its values.
// A policy written before the rule module switches were retired still carries
// it: in the stored policy, in the audit log, and in a completed receipt.
func withoutRetiredValues(policy api.ProjectPolicy) api.ProjectPolicy {
	policy.Values = config.WithoutRetiredPolicyKeys(policy.Values)
	return policy
}

// answerPolicyWrite drops the retired rules key from the policy a write answers,
// including the stored body that the replay of a completed receipt returns.
func answerPolicyWrite(out outcome) outcome {
	if out.err != nil || out.status != http.StatusOK {
		return out
	}
	if body, ok := out.body.(json.RawMessage); ok {
		var policy api.ProjectPolicy
		if err := json.Unmarshal(body, &policy); err != nil {
			return out
		}
		out.body = withoutRetiredValues(policy)
	}
	return out
}

func (r policyAuditWrite) void(at time.Time) policyAuditVoid {
	return policyAuditVoid{At: at, Void: policyVoid{Attempt: r.Attempt, Epoch: r.Epoch, Revision: r.Revision, IdempotencyKey: r.IdempotencyKey}, Reason: policyVoidReason}
}

// appliedTo reports whether the write of r is part of current: the same epoch
// and a revision current has reached.
func (r policyAuditWrite) appliedTo(current api.ProjectPolicy) bool {
	return current.Revision > 0 && r.Epoch == current.Epoch && r.Revision <= current.Revision
}

// policyView is the current policy of the project; revision 0 when it has
// none. It needs no lock: writes publish a new value atomically.
func (p *project) policyView() api.ProjectPolicy {
	if current := p.policy.Load(); current != nil {
		return *current
	}
	return api.ProjectPolicy{}
}

// view is the project as the project routes answer it: its registry entry
// with the current policy.
func (p *project) view() api.Project {
	info := p.info
	policy := p.policyView()
	info.Policy = &policy
	return info
}

// openPolicy loads the policy and voids the audit lines a crash left without
// effect. Offline maintenance never calls it (project.open), so a damaged
// policy file never blocks a board maintenance.
func (p *project) openPolicy() error {
	current := api.ProjectPolicy{}
	found, err := readJSON(p.root, policyFile, &current)
	if err != nil {
		return err
	}
	if err := p.decideOpenPolicy(found, current); err != nil {
		return err
	}
	// The policy is answered, and recorded as the old values of the next write,
	// without the retired rules key.
	current = withoutRetiredValues(current)
	p.policy.Store(&current)
	return p.voidUnappliedPolicy(current)
}

// voidUnappliedPolicy appends a void line for every write attempt of the
// audit log that current does not contain and no void line cancels yet.
func (p *project) voidUnappliedPolicy(current api.ProjectPolicy) error {
	records, err := p.readPolicyAudit()
	if err != nil {
		return err
	}
	voided := voidedPolicyAttempts(records)
	for _, r := range records {
		if r.Void != nil || voided[r.Attempt] || !p.decidePolicyAuditVoid(current, r.policyAuditWrite) {
			continue
		}
		if err := p.appendPolicyAudit(r.void(p.server.now())); err != nil {
			return err
		}
		p.log().Warn("voided a project policy write that did not take effect", "epoch", r.Epoch, "revision", r.Revision, "attempt", r.Attempt)
	}
	return nil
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

// readPolicyAudit reads the audit log. A last line without its newline is
// the torn tail of an append that a crash interrupted; it is ended, so the
// next line starts on its own, and read like the others when it decodes.
func (p *project) readPolicyAudit() ([]policyAuditRecord, error) {
	path := filepath.Join(p.root, policyAuditFile)
	data, found, err := fs.ReadRegularFileIfExists(p.root, path)
	if err != nil || !found {
		return nil, err
	}
	if len(data) > 0 && data[len(data)-1] != '\n' {
		if err := p.appendPolicyLine(nil); err != nil {
			return nil, err
		}
	}
	var records []policyAuditRecord
	scanner := bufio.NewScanner(bytes.NewReader(data))
	scanner.Buffer(make([]byte, 0, 64<<10), maxBody)
	for scanner.Scan() {
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		var r policyAuditRecord
		if err := json.Unmarshal(line, &r); err != nil {
			p.log().Warn("skipped a damaged project policy audit line", "error", err)
			continue
		}
		records = append(records, r)
	}
	return records, scanner.Err()
}

func (p *project) appendPolicyAudit(r any) error {
	line, err := json.Marshal(r)
	if err != nil {
		return err
	}
	return p.appendPolicyLine(line)
}

// appendPolicyLine appends line and a newline to the audit log and syncs it.
func (p *project) appendPolicyLine(line []byte) error {
	file, err := fs.OpenAppendFile(p.root, filepath.Join(p.root, policyAuditFile))
	if err != nil {
		return err
	}
	if _, err := file.Write(append(line, '\n')); err != nil {
		file.Close()
		return err
	}
	if p.policyAppendFault != nil {
		if err := p.policyAppendFault(); err != nil {
			file.Close()
			return err
		}
	}
	if err := file.Sync(); err != nil {
		file.Close()
		return err
	}
	return file.Close()
}

// putPolicy is PUT /api/v1/projects/{project}/policy: a compare-and-swap of
// the whole policy on its revision, with an audit line per write attempt. The
// request is checked before the idempotency receipt exists, so a refused
// request leaves no receipt and the client may send a corrected one with the
// same key. The submitter comes from the Attribution hook when there is one,
// and its value can differ between a request and its retry, so it is checked
// only for a write that runs: a retry whose receipt exists replays the first
// result whatever the hook answers now.
func (p *project) putPolicy(scope receiptScope, req api.PolicyWrite, submitter, clientID string) outcome {
	key := scope.key
	if !api.ValidIdentity(clientID) {
		p.decideAdmitPut(false, false, true, false, true)
		return outcome{err: apiError(api.CodeInvalidRequest, api.HeaderClientID+" header is required and must be an identity")}
	}
	values, err := config.ValidatePolicyValues(req.Values)
	if err != nil {
		p.decideAdmitPut(false, true, false, false, true)
		return outcome{err: apiError(api.CodeInvalidRequest, err.Error())}
	}
	canonical, err := json.Marshal(values)
	if err != nil {
		return outcome{err: err}
	}
	if err := p.lockBoard(); err != nil {
		return outcome{err: err}
	}
	defer p.unlockBoard()
	if p.policyIsBroken() {
		p.decideAdmitPut(true, true, true, false, true)
		return outcome{err: apiError(api.CodeNotReady, "project "+p.info.Name+" has a project policy write that could not be settled; restart the server to recover it")}
	}
	if api.ValidIdentity(key) {
		found, err := p.policyReceiptExists(scope)
		if err != nil {
			return outcome{err: err}
		}
		var submitterErr error
		if !found {
			// A new request: refuse a bad submitter before its receipt exists.
			_, submitterErr = board.NormalizePersonField("submitter", submitter)
		}
		if !p.decideAdmitPut(p.policyBroken, true, true, found, submitterErr == nil) {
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
		return p.writePolicy(scope, req.ExpectedRevision, canonical, updatedBy, clientID)
	}
	return answerPolicyWrite(p.idempotent(scope, policyOperation, req, run, func() (outcome, bool) { return p.policyApplied(scope, req, canonical, submitter) }))
}

// policyReceiptExists reports whether a policy write in scope already has a
// receipt that idempotent would answer from: the scoped receipt, or the
// receipt a server before the receipt scopes kept for the same key and
// operation.
func (p *project) policyReceiptExists(scope receiptScope) (bool, error) {
	var existing receipt
	found, err := readJSON(p.root, scope.receipt(policyOperation).rel(), &existing)
	if err != nil || found {
		return found, err
	}
	found, err = readJSON(p.root, legacyReceipt(scope.key).rel(), &existing)
	if err != nil || !found {
		return false, err
	}
	return existing.Key == scope.key && existing.Operation == policyOperation, nil
}

func (p *project) writePolicy(scope receiptScope, expected uint64, values json.RawMessage, updatedBy, clientID string) outcome {
	current := p.policyView()
	st, params, err := p.decidePolicyWriteBegin(current, expected)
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
	record := policyAuditWrite{
		Attempt: attempt, Epoch: epoch, Revision: current.Revision + 1, At: p.server.now(), UpdatedBy: updatedBy, ClientID: clientID,
		IdempotencyKey: scope.key, Receipt: receiptName, OldValues: current.Values, NewValues: values,
	}
	if err := p.appendPolicyAudit(record); err != nil {
		// The line may be in the log although the append failed (a failed sync or
		// close): void the attempt before anything may read it as a write.
		p.voidPolicyAttempt(st, params, record)
		return outcome{err: err}
	}
	p.policyFault("audit-appended")
	next := record.policy()
	if err := writeJSON(p.root, policyFile, next); err != nil {
		p.voidPolicyAttempt(st, params, record)
		return outcome{err: err}
	}
	st, ok := p.stepPolicy(st, projectpolicy.WriteCommit{}, params)
	if !ok {
		return outcome{err: apiError(api.CodeInternal, "the project policy kernel refused write commit")}
	}
	p.policy.Store(&next)
	p.policyFault("policy-replaced")
	p.stepPolicy(st, projectpolicy.WriteFinish{}, params)
	// Only a write that ran announces itself: a retry answered from its receipt
	// or from the audit log never reaches this point. A failed append rotates the
	// event log, so every subscriber gets a reset and reads the policy anyway.
	if err := p.events.append(api.Event{Kind: api.EventProjectPolicyChanged, Revision: next.Revision}); err != nil {
		p.log().Error("event append failed", "event", api.EventProjectPolicyChanged, "error", err)
	}
	return outcome{status: http.StatusOK, body: next}
}

// policyRenewal adds the current policy version to a lease renewal.
func (p *project) policyRenewal(renewal api.Renewal) api.Renewal {
	policy := p.policyView()
	renewal.PolicyEpoch, renewal.PolicyRevision = policy.Epoch, policy.Revision
	return renewal
}

// voidPolicyAttempt cancels an attempt that did not take effect. When even the
// void line cannot be written, policy writes of the project wait for the
// startup recovery of a restart, which voids it.
func (p *project) voidPolicyAttempt(st projectpolicy.State, params projectpolicy.Params, record policyAuditWrite) {
	if err := p.appendPolicyAudit(record.void(p.server.now())); err != nil {
		next, _ := p.stepPolicy(st, projectpolicy.WriteVoidFailed{}, params)
		p.policyBroken = projectpolicy.IsBroken(next, params)
		return
	}
	p.stepPolicy(st, projectpolicy.WriteVoid{}, params)
}

// policyApplied answers the retry of a write whose receipt stayed pending.
// Scoped audit lines match strictly by the pending request's receipt scope
// name (so two callers reusing the same bare idempotency key never collide).
// Pre-upgrade legacy audit lines without a receipt field are matched only when
// no scoped match exists, the pending request has no claim-holder scope, and a
// unique unvoided applied legacy row matches key, expected_revision + 1,
// normalized submitter/caller, and canonical policy values. Ambiguous matches
// refuse with CodeEvidenceIncomplete instead of guessing the first row.
func (p *project) policyApplied(scope receiptScope, req api.PolicyWrite, canonical json.RawMessage, submitter string) (outcome, bool) {
	if !api.ValidIdentity(scope.key) {
		return outcome{}, false
	}
	records, err := p.readPolicyAudit()
	if err != nil {
		return outcome{err: err}, true
	}
	current := p.policyView()
	voided := voidedPolicyAttempts(records)
	wantReceipt := scope.receipt(policyOperation).name
	var scopedMatches []policyAuditWrite
	for _, r := range records {
		if r.Void != nil || r.Receipt == "" {
			continue
		}
		if p.decidePolicyApplied(current, r.policyAuditWrite, voided[r.Attempt], r.Receipt == wantReceipt) {
			scopedMatches = append(scopedMatches, r.policyAuditWrite)
		}
	}
	if len(scopedMatches) == 1 {
		return outcome{status: http.StatusOK, body: scopedMatches[0].policy()}, true
	}
	if len(scopedMatches) > 1 {
		return outcome{err: apiError(api.CodeEvidenceIncomplete, "ambiguous project policy audit history for pending write")}, true
	}
	if req.ExpectedRevision == math.MaxUint64 {
		return outcome{}, false
	}
	targetRev := req.ExpectedRevision + 1
	wantUpdatedBy, err := board.NormalizePersonField("submitter", submitter)
	if err != nil {
		return outcome{}, false
	}
	var legacyMatches []policyAuditWrite
	for _, r := range records {
		if r.Void != nil || r.Receipt != "" {
			continue
		}
		if !p.decidePolicyApplied(current, r.policyAuditWrite, voided[r.Attempt], r.IdempotencyKey == scope.key) {
			continue
		}
		if r.Revision != targetRev || r.UpdatedBy != wantUpdatedBy {
			continue
		}
		rowCanonical, ok := canonicalPolicyValues(r.NewValues)
		if !ok || !bytes.Equal(rowCanonical, canonical) {
			continue
		}
		legacyMatches = append(legacyMatches, r.policyAuditWrite)
	}
	if len(legacyMatches) == 0 {
		return outcome{}, false
	}
	if scope.holder != "" || len(legacyMatches) > 1 {
		return outcome{err: apiError(api.CodeEvidenceIncomplete, "legacy project policy audit history cannot uniquely identify pending write scope")}, true
	}
	return outcome{status: http.StatusOK, body: legacyMatches[0].policy()}, true
}

func canonicalPolicyValues(raw json.RawMessage) ([]byte, bool) {
	values, err := config.ValidatePolicyValues(raw)
	if err != nil {
		return nil, false
	}
	data, err := json.Marshal(values)
	return data, err == nil
}

func (p *project) policyFault(stage string) {
	if p.policyFaultHook != nil {
		p.policyFaultHook(stage)
	}
}

// newPolicyID is a random hexadecimal ID: a policy epoch or a write attempt.
func newPolicyID() (string, error) {
	var entropy [16]byte
	if _, err := rand.Read(entropy[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(entropy[:]), nil
}

func (s *Server) policyRoutes(mux *routeTable) {
	const route = "/api/v1/projects/{project}/policy"
	s.projectRoute(mux, "GET "+route, func(p *project, _ *http.Request) outcome {
		return outcome{status: http.StatusOK, body: p.policyView()}
	})
	s.projectRoute(mux, "PUT "+route, func(p *project, r *http.Request) outcome {
		// expected_revision is required: a missing or null value must not
		// initialize the policy as an explicit 0 does.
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
