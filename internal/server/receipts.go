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
	var legacy receipt
	legacyStatus, legacyMatch := serverreceipt.LegacyStatusLegacyNone, false
	if !slotHit {
		var ok bool
		if legacy, ok, err = p.readReceipt(legacyReceipt(key).key()); err != nil {
			return outcome{err: err}
		}
		if ok {
			legacyStatus = receiptLegacyStatus(true, legacy.Status)
			legacyMatch = legacy.Key == key && legacy.Operation == operation && legacy.Digest == digest
		}
	}
	opDigestMatch, schemaCurrent, isConfirm200, confirmPublished := true, true, false, true
	var confirmErr error
	var active receipt
	switch {
	case slotHit:
		active = slotReceipt
		opDigestMatch = slotReceipt.Operation == operation && slotReceipt.Digest == digest
		schemaCurrent = slotReceipt.Schema == receiptSchema
		if opDigestMatch && slotReceipt.Status == receiptDone {
			isConfirm200, confirmPublished, confirmErr = p.checkConfirmPublication(slotReceipt)
		}
	case legacyStatus == serverreceipt.LegacyStatusLegacyDone && legacyMatch:
		active, schemaCurrent = legacy, legacy.Schema == receiptSchema
		isConfirm200, confirmPublished, confirmErr = p.checkConfirmPublication(legacy)
	case !at.slot && legacyStatus == serverreceipt.LegacyStatusLegacyPending && legacyMatch:
		active, schemaCurrent = legacy, legacy.Schema == receiptSchema
	}
	state, ok := serverreceipt.Step(projectReceiptSlot(mode, found, slotReceipt, key, operation, digest), serverreceipt.Lookup{
		Mode: mode, KeyValid: true, SlotKeyMatch: slotKeyMatch, LegacyStatus: legacyStatus, LegacyMatch: legacyMatch,
		OpDigestMatch: opDigestMatch, IsNew: operation == "new", SchemaCurrent: schemaCurrent, IsConfirm200: isConfirm200, ConfirmPublished: confirmPublished,
	}, receiptKernelParams)
	if !ok {
		return outcome{err: apiError(api.CodeInternal, "receipt kernel refused lookup")}
	}
	switch state.LastAction {
	case serverreceipt.ActionRefuseInvalidKey:
		return outcome{err: &api.Error{Code: api.CodeInvalidRequest, Message: "Idempotency-Key header is required and must be an identity"}}
	case serverreceipt.ActionRefuseMismatch:
		return outcome{err: &api.Error{Code: api.CodeIdempotencyMismatch, Message: "idempotency key reused with a different request"}}
	case serverreceipt.ActionRefuseConfirmUnpublished:
		return outcome{err: confirmErr}
	case serverreceipt.ActionReplay:
		return outcome{status: active.HTTP, body: active.Body}
	case serverreceipt.ActionCheckPendingTx:
		if state, ok = serverreceipt.Step(state, serverreceipt.PendingTxCheck{HasPreparedServiceTx: false}, receiptKernelParams); !ok {
			return outcome{err: apiError(api.CodeInternal, "receipt kernel refused pending tx check")}
		}
		switch state.LastAction {
		case serverreceipt.ActionRefuseLegacyNew:
			return outcome{err: apiError(api.CodeEvidenceIncomplete, "legacy pending creation has no atomic result; inspect the original operation before retrying")}
		case serverreceipt.ActionCheckApplied:
			out, wasApplied := applied()
			if state, ok = serverreceipt.Step(state, serverreceipt.InspectApplied{AppliedOk: wasApplied}, receiptKernelParams); !ok {
				return outcome{err: apiError(api.CodeInternal, "receipt kernel refused applied inspection")}
			}
			if state.LastAction == serverreceipt.ActionFinishApplied {
				return p.finishWithState(state, at, active, out)
			}
			var checkErr error
			if check != nil {
				checkErr = check()
			}
			if state, ok = serverreceipt.Step(state, serverreceipt.GateCheckPending{CheckOk: checkErr == nil}, receiptKernelParams); !ok {
				return outcome{err: apiError(api.CodeInternal, "receipt kernel refused pending check gate")}
			}
			if state.LastAction == serverreceipt.ActionRefuseCheck {
				return outcome{err: checkErr}
			}
			return p.finishWithState(state, at, active, run())
		default:
			return outcome{err: apiError(api.CodeInternal, "unexpected receipt kernel action after pending tx check")}
		}
	case serverreceipt.ActionCheckGateNew:
		var checkErr error
		if check != nil {
			checkErr = check()
		}
		if state, ok = serverreceipt.Step(state, serverreceipt.GateCheckNew{CheckOk: checkErr == nil}, receiptKernelParams); !ok {
			return outcome{err: apiError(api.CodeInternal, "receipt kernel refused new check gate")}
		}
		if state.LastAction == serverreceipt.ActionRefuseCheck {
			return outcome{err: checkErr}
		}
		if state.LastAction == serverreceipt.ActionCheckSlotPendingTx {
			if state, ok = serverreceipt.Step(state, serverreceipt.SlotPendingTxCheck{HasPreparedServiceTx: false}, receiptKernelParams); !ok {
				return outcome{err: apiError(api.CodeInternal, "receipt kernel refused slot pending tx check")}
			}
		}
		active = receipt{Schema: receiptSchema, Key: key, Operation: operation, Digest: digest, Status: receiptPending, CreatedAt: p.server.now()}
		if err := p.writeReceipt(at, active); err != nil {
			return outcome{err: err}
		}
		return p.finishWithState(state, at, active, run())
	default:
		return outcome{err: apiError(api.CodeInternal, "unexpected receipt kernel action after lookup")}
	}
}

func (p *project) finish(at receiptAt, r receipt, out outcome) outcome {
	state := serverreceipt.Initial(receiptKernelParams)
	state.SlotStatus, state.SlotKeyMatch, state.SlotOpDigestMatch = serverreceipt.SlotStatusPending, true, true
	state.SlotSchemaCurrent, state.SlotIsNew = r.Schema == receiptSchema, r.Operation == "new"
	state.Phase, state.LastAction = serverreceipt.PhaseRunning, serverreceipt.ActionRunDomain
	return p.finishWithState(state, at, r, out)
}

func (p *project) finishWithState(state serverreceipt.State, at receiptAt, r receipt, out outcome) outcome {
	var committed receipt
	found, err := p.readReceiptAfterOperation(at.key(), &committed)
	if err != nil {
		return outcome{err: err}
	}
	committedDone := found && committed.Status == receiptDone
	committedMatch := committedDone && committed.Operation == r.Operation && committed.Digest == r.Digest
	isConfirm200, confirmPublished := false, true
	var confirmErr error
	if committedDone && committedMatch {
		isConfirm200, confirmPublished, confirmErr = p.checkConfirmPublication(committed)
	}
	next, ok := serverreceipt.Step(state, serverreceipt.Finish{
		CommittedDone: committedDone, CommittedMatch: committedMatch, OutKind: receiptOutKind(out),
		IsConfirm200: isConfirm200, ConfirmPublished: confirmPublished,
	}, receiptKernelParams)
	if !ok {
		return outcome{err: apiError(api.CodeInternal, "receipt kernel refused finish")}
	}
	switch next.LastAction {
	case serverreceipt.ActionRefuseMismatch:
		return outcome{err: apiError(api.CodeIdempotencyMismatch, "receipt changed during its operation")}
	case serverreceipt.ActionRefuseConfirmUnpublished:
		return outcome{err: confirmErr}
	case serverreceipt.ActionReplay:
		return outcome{status: committed.HTTP, body: committed.Body}
	case serverreceipt.ActionKeepPending:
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
	isConfirm200, confirmPublished, confirmErr := p.checkConfirmPublication(r)
	next, ok := serverreceipt.Step(projectReceiptSlot(serverreceipt.SlotModeScoped, true, r, r.Key, r.Operation, r.Digest), serverreceipt.Replay{
		IsConfirm200: isConfirm200, ConfirmPublished: confirmPublished,
	}, receiptKernelParams)
	if !ok || next.LastAction == serverreceipt.ActionRefuseConfirmUnpublished {
		return outcome{err: confirmErr}
	}
	return outcome{status: r.HTTP, body: r.Body}
}
