package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/statemachine/serverreceipt"
)

type receipt struct {
	Schema    int             `json:"schema,omitzero"`
	Key       string          `json:"key"`
	Operation string          `json:"operation"`
	Digest    string          `json:"digest"`
	Status    string          `json:"status"`
	HTTP      int             `json:"http,omitzero"`
	Body      json.RawMessage `json:"body,omitempty"`
	CreatedAt time.Time       `json:"created_at"`
}

const (
	receiptSchema  = 1
	receiptPending = "pending"
	receiptDone    = "done"
	liveReceiptDir = "live"
)

type outcome struct {
	status int
	body   any
	err    error
	stream func(http.ResponseWriter) int
}

type receiptAt struct {
	name string
	slot bool
}

func liveReceiptName(operation, token string) string {
	sum := sha256.Sum256([]byte(operation + "\n" + tokenHash(token)))
	return "receipts/" + liveReceiptDir + "/" + hex.EncodeToString(sum[:]) + ".json"
}

func liveReceipt(operation, token string) receiptAt {
	return receiptAt{name: liveReceiptName(operation, token), slot: true}
}

func (at receiptAt) key() string { return filepath.ToSlash(at.name) }

func requestDigest(operation string, request any) string {
	data, _ := json.Marshal(request)
	sum := sha256.Sum256(append([]byte(operation+"\n"), data...))
	return hex.EncodeToString(sum[:])
}

func storedReceiptFromRecord(at receiptAt, r receipt) (board.StoredReceipt, error) {
	payload, err := json.Marshal(r)
	if err != nil {
		return board.StoredReceipt{}, err
	}
	return board.StoredReceipt{
		ReceiptKey: at.key(), IdempotencyKey: r.Key, Operation: r.Operation, Digest: r.Digest, Status: r.Status,
		IsLive: at.slot, HTTPStatus: r.HTTP, Body: r.Body, Payload: payload, CreatedAt: formatOptionalTime(r.CreatedAt),
	}, nil
}

func receiptFromStored(sr board.StoredReceipt) (receipt, error) {
	var r receipt
	if len(sr.Payload) > 0 {
		if err := json.Unmarshal(sr.Payload, &r); err != nil {
			return receipt{}, errors.Join(errors.New("control record "+sr.ReceiptKey+" is damaged"), err)
		}
		return r, nil
	}
	var created time.Time
	if sr.CreatedAt != "" {
		created, _ = time.Parse(time.RFC3339Nano, sr.CreatedAt)
	}
	return receipt{
		Schema: receiptSchema, Key: sr.IdempotencyKey, Operation: sr.Operation, Digest: sr.Digest,
		Status: sr.Status, HTTP: sr.HTTPStatus, Body: sr.Body, CreatedAt: created,
	}, nil
}

func (p *project) readReceiptTx(r *board.ReadTx, key string) (receipt, bool, error) {
	sr, found, err := r.GetReceipt(filepath.ToSlash(key))
	if err != nil || !found {
		return receipt{}, false, err
	}
	rec, err := receiptFromStored(sr)
	return rec, true, err
}

func (p *project) readReceipt(key string) (rec receipt, found bool, err error) {
	err = p.readTx(context.Background(), func(r *board.ReadTx) error {
		rec, found, err = p.readReceiptTx(r, key)
		return err
	})
	return rec, found, err
}

func (p *project) writeReceiptTx(tx *board.Tx, at receiptAt, r receipt) error {
	sr, err := storedReceiptFromRecord(at, r)
	if err != nil {
		return err
	}
	return tx.PutReceipt(sr)
}

func (p *project) writeReceipt(at receiptAt, r receipt) error {
	return p.writeTx(context.Background(), func(tx *board.Tx) error { return p.writeReceiptTx(tx, at, r) })
}

func (p *project) idempotent(scope receiptScope, operation string, request any, run func() outcome, applied func() (outcome, bool)) outcome {
	return p.idempotentAt(scope.receipt(operation), scope, operation, request, nil, run, applied)
}

func (p *project) idempotentChecked(scope receiptScope, operation string, request any, check func() error, run func() outcome, applied func() (outcome, bool)) outcome {
	return p.idempotentAt(scope.receipt(operation), scope, operation, request, check, run, applied)
}

func (p *project) idempotentAt(at receiptAt, scope receiptScope, operation string, request any, check func() error, run func() outcome, applied func() (outcome, bool)) outcome {
	mode, key := receiptSlotMode(at), scope.key
	if !api.ValidIdentity(key) {
		if state, _ := serverreceipt.Step(serverreceipt.Initial(receiptKernelParams), serverreceipt.Lookup{Mode: mode, KeyValid: false}, receiptKernelParams); state.LastAction == serverreceipt.ActionRefuseInvalidKey {
			return outcome{err: &api.Error{Code: api.CodeInvalidRequest, Message: "Idempotency-Key header is required and must be an identity"}}
		}
	}
	digest := requestDigest(operation, request)
	slotReceipt, found, err := p.readReceipt(at.key())
	if err != nil {
		return outcome{err: err}
	}
	slotKeyMatch := found && slotReceipt.Key == key
	slotHit := found && (!at.slot || slotKeyMatch)
	if slotHit && slotReceipt.Status == receiptPending {
		if slotReceipt.Operation != operation || slotReceipt.Digest != digest {
			return outcome{err: &api.Error{Code: api.CodeIdempotencyMismatch, Message: "idempotency key reused with a different request"}}
		}
		return p.runPendingReceipt(mode, at, slotReceipt, check, run, applied)
	}
	if !slotHit {
		legacy, ok, err := p.readReceipt(legacyReceipt(key).key())
		if err != nil {
			return outcome{err: err}
		}
		if ok && legacy.Key == key && legacy.Operation == operation && legacy.Digest == digest {
			if legacy.Status == receiptDone {
				return p.replayReceipt(legacy)
			}
			if !at.slot && legacy.Status == receiptPending {
				return p.runPendingReceipt(mode, at, legacy, check, run, applied)
			}
		}
	}
	opDigestMatch := true
	if slotHit {
		opDigestMatch = slotReceipt.Operation == operation && slotReceipt.Digest == digest
	}
	state, ok := serverreceipt.Step(projectReceiptSlot(mode, found, slotReceipt, key, operation, digest), serverreceipt.Lookup{
		Mode: mode, KeyValid: true, SlotKeyMatch: slotKeyMatch, OpDigestMatch: opDigestMatch,
	}, receiptKernelParams)
	if !ok {
		return outcome{err: apiError(api.CodeInternal, "receipt kernel refused lookup")}
	}
	switch state.LastAction {
	case serverreceipt.ActionRefuseInvalidKey:
		return outcome{err: &api.Error{Code: api.CodeInvalidRequest, Message: "Idempotency-Key header is required and must be an identity"}}
	case serverreceipt.ActionRefuseMismatch:
		return outcome{err: &api.Error{Code: api.CodeIdempotencyMismatch, Message: "idempotency key reused with a different request"}}
	case serverreceipt.ActionReplay:
		return p.replayReceipt(slotReceipt)
	case serverreceipt.ActionCheckGate:
		active := receipt{Schema: receiptSchema, Key: key, Operation: operation, Digest: digest, Status: receiptDone, CreatedAt: p.server.now()}
		if (operation == policyOperation || operation == bindingOperation || operation == renameOperation) && applied != nil {
			if out, wasApplied := applied(); wasApplied {
				return p.applyRecoveredOutcome(state, at, active, out)
			}
		}
		var checkErr error
		if check != nil {
			checkErr = check()
		}
		if state, ok = serverreceipt.Step(state, serverreceipt.GateCheck{CheckOk: checkErr == nil}, receiptKernelParams); !ok {
			return outcome{err: apiError(api.CodeInternal, "receipt kernel refused gate check")}
		}
		if state.LastAction == serverreceipt.ActionRefuseCheck {
			return outcome{err: checkErr}
		}
		return p.finishWithState(state, at, active, run())
	default:
		return outcome{err: apiError(api.CodeInternal, "unexpected receipt kernel action after lookup")}
	}
}

func (p *project) hasMatchingPendingReceipt(scope receiptScope, operation, digest string) bool {
	if r, found, err := p.readReceipt(scope.receipt(operation).key()); err == nil && found &&
		r.Status == receiptPending && r.Key == scope.key && r.Operation == operation && r.Digest == digest {
		return true
	}
	if r, found, err := p.readReceipt(legacyReceipt(scope.key).key()); err == nil && found &&
		r.Status == receiptPending && r.Key == scope.key && r.Operation == operation && r.Digest == digest {
		return true
	}
	return false
}

func (p *project) applyRecoveredOutcome(state serverreceipt.State, at receiptAt, active receipt, out outcome) outcome {
	if out.err != nil {
		if code := asAPIError(out.err).Code; code == api.CodeIdempotencyMismatch || code == api.CodeEvidenceIncomplete {
			return out
		}
	}
	next, ok := serverreceipt.Step(state, serverreceipt.GateCheck{CheckOk: true}, receiptKernelParams)
	if !ok {
		return outcome{err: apiError(api.CodeInternal, "receipt kernel refused gate check")}
	}
	return p.finishWithState(next, at, active, out)
}

func (p *project) runPendingReceipt(mode serverreceipt.SlotMode, at receiptAt, active receipt, check func() error, run func() outcome, applied func() (outcome, bool)) outcome {
	if active.Operation == "new" && active.Schema != receiptSchema {
		return outcome{err: apiError(api.CodeEvidenceIncomplete, "legacy pending creation has no atomic result; inspect the original operation before retrying")}
	}
	state, ok := serverreceipt.Step(serverreceipt.Initial(receiptKernelParams), serverreceipt.Lookup{
		Mode: mode, KeyValid: true,
	}, receiptKernelParams)
	if !ok {
		return outcome{err: apiError(api.CodeInternal, "receipt kernel refused lookup")}
	}
	if applied != nil {
		if out, wasApplied := applied(); wasApplied {
			return p.applyRecoveredOutcome(state, at, active, out)
		}
	}
	var checkErr error
	if check != nil {
		checkErr = check()
	}
	if state, ok = serverreceipt.Step(state, serverreceipt.GateCheck{CheckOk: checkErr == nil}, receiptKernelParams); !ok {
		return outcome{err: apiError(api.CodeInternal, "receipt kernel refused gate check")}
	}
	if state.LastAction == serverreceipt.ActionRefuseCheck {
		return outcome{err: checkErr}
	}
	return p.finishWithState(state, at, active, run())
}

func (p *project) finish(at receiptAt, r receipt, out outcome) outcome {
	state := serverreceipt.Initial(receiptKernelParams)
	state.SlotMode = receiptSlotMode(at)
	state.SlotKeyMatch, state.SlotOpDigestMatch = true, true
	state.Phase, state.LastAction = serverreceipt.PhaseRunning, serverreceipt.ActionRunDomain
	return p.finishWithState(state, at, r, out)
}

func (p *project) finishWithState(state serverreceipt.State, at receiptAt, r receipt, out outcome) outcome {
	var committed receipt
	found, err := p.readReceiptAfterOperation(at.key(), &committed)
	if err != nil {
		return outcome{err: err}
	}
	committedDone := found && committed.Status == receiptDone && (!at.slot || committed.Key == r.Key)
	committedMatch := committedDone && committed.Operation == r.Operation && committed.Digest == r.Digest
	next, ok := serverreceipt.Step(state, serverreceipt.Finish{
		CommittedDone: committedDone, CommittedMatch: committedMatch, OutKind: receiptOutKind(out),
	}, receiptKernelParams)
	if !ok {
		return outcome{err: apiError(api.CodeInternal, "receipt kernel refused finish")}
	}
	switch next.LastAction {
	case serverreceipt.ActionRefuseMismatch:
		return outcome{err: apiError(api.CodeIdempotencyMismatch, "receipt changed during its operation")}
	case serverreceipt.ActionReplay:
		return p.replayReceipt(committed)
	case serverreceipt.ActionDropTransient:
		return out
	case serverreceipt.ActionCommitDone:
		status, body := out.status, out.body
		if out.err != nil {
			e := asAPIError(out.err)
			status, body = e.Status, e
		}
		data, err := json.Marshal(body)
		if err != nil {
			return outcome{err: err}
		}
		r.Status, r.HTTP, r.Body = receiptDone, status, data
		if err := p.writeReceipt(at, r); err != nil {
			return outcome{err: err}
		}
		return outcome{status: status, body: json.RawMessage(data)}
	default:
		return outcome{err: apiError(api.CodeInternal, "unexpected receipt kernel action after finish")}
	}
}

func (p *project) readReceiptAfterOperation(key string, target *receipt) (bool, error) {
	if p.receiptReadFault != nil {
		if err := p.receiptReadFault(key); err != nil {
			return false, err
		}
	}
	rec, found, err := p.readReceipt(key)
	if err != nil || !found {
		return false, err
	}
	*target = rec
	return true, nil
}

func (p *project) replayReceipt(r receipt) outcome {
	if _, published, confirmErr := p.checkConfirmPublication(r); !published {
		return outcome{err: confirmErr}
	}
	return outcome{status: r.HTTP, body: r.Body}
}
