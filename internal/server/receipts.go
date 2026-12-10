package server

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"path/filepath"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/statemachine/serverreceipt"
)

// receipt is the durable outcome of one idempotent write. A pending receipt
// is written before the domain operation runs; a crash leaves it pending, and
// the retry asks the operation whether its effect is already visible before
// running it again, so an applied write is never applied twice.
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
)

// outcome is what an operation answers: a status and a JSON body, or an error.
type outcome struct {
	status int
	body   any
	err    error
	// stream, when set, writes the whole response itself and returns the
	// status to log. Only the import route streams.
	stream func(http.ResponseWriter) int
}

// liveReceiptDir holds the receipt slots of the liveness operations, below
// the receipts directory.
const liveReceiptDir = "live"

// liveReceiptName is the one receipt slot of a liveness operation for the
// execution whose claim token the request presents, relative to the service
// group. The token is derived from the execution and its generation, so each
// execution keeps one slot however many observations it sends, and a request
// with another token never replaces the slot of the current holder. The slot
// holds the receipt of the latest key only: a retry of that key replays it,
// and an older key runs again, which the holder, generation, and lease checks
// of the operation keep from moving a claim back.
func liveReceiptName(operation, token string) string {
	sum := sha256.Sum256([]byte(operation + "\n" + tokenHash(token)))
	return filepath.Join("receipts", liveReceiptDir, hex.EncodeToString(sum[:])+".json")
}

// receiptAt is where idempotent keeps the receipt of one request.
type receiptAt struct {
	// name is the receipt file relative to the service group.
	name string
	// slot marks a liveness slot: a receipt of another key there belongs to
	// an earlier request, and the request runs as a new one.
	slot bool
}

func liveReceipt(operation, token string) receiptAt {
	return receiptAt{name: liveReceiptName(operation, token), slot: true}
}

// rel is the receipt file below the project directory.
func (at receiptAt) rel() string { return servicePath(at.name) }

func requestDigest(operation string, request any) string {
	data, _ := json.Marshal(request)
	sum := sha256.Sum256(append([]byte(operation+"\n"), data...))
	return hex.EncodeToString(sum[:])
}

// idempotent runs one write under the project lock. applied inspects the
// current state for the effect of an interrupted earlier attempt; it returns
// ok=false when the effect is not visible and the operation may run. The
// receipt is kept per operation and receipt scope, so the same key in another
// scope neither replays this receipt nor is refused by it.
func (p *project) idempotent(scope receiptScope, operation string, request any, run func() outcome, applied func() (outcome, bool)) outcome {
	return p.idempotentAt(scope.receipt(operation), scope, operation, request, nil, run, applied)
}

// idempotentChecked is idempotent with a check that runs only when the
// operation is about to run: after the receipt lookup, before a new pending
// receipt is written or a pending one is run again. A replayed done receipt
// and an applied pending one skip it. A refused check answers its error and
// writes no receipt, so the caller may send the same key again once it fixed
// what the check refused.
func (p *project) idempotentChecked(scope receiptScope, operation string, request any, check func() error, run func() outcome, applied func() (outcome, bool)) outcome {
	return p.idempotentAt(scope.receipt(operation), scope, operation, request, check, run, applied)
}

// idempotentAt is idempotent with the receipt kept at at and an optional check
// (see idempotentChecked). Decisions are stepped lazily through serverreceipt
// so legacy lookup, RequireNoPendingFor, applied(), check(), and confirmation
// publication checks run only when the kernel reaches each stage.
func (p *project) idempotentAt(at receiptAt, scope receiptScope, operation string, request any, check func() error, run func() outcome, applied func() (outcome, bool)) outcome {
	mode := receiptSlotMode(at)
	key := scope.key
	if !api.ValidIdentity(key) {
		state, _ := serverreceipt.Step(serverreceipt.Initial(receiptKernelParams), serverreceipt.Lookup{
			Mode:     mode,
			KeyValid: false,
		}, receiptKernelParams)
		if state.LastAction == serverreceipt.ActionRefuseInvalidKey {
			return outcome{err: &api.Error{Code: api.CodeInvalidRequest, Message: "Idempotency-Key header is required and must be an identity"}}
		}
	}
	digest := requestDigest(operation, request)
	rel := at.rel()
	var slotReceipt receipt
	found, err := readJSON(p.root, rel, &slotReceipt)
	if err != nil {
		return outcome{err: err}
	}
	slotKeyMatch := found && slotReceipt.Key == key
	slotHit := found && (!at.slot || slotKeyMatch)

	var legacy receipt
	legacyStatus := serverreceipt.LegacyStatusLegacyNone
	legacyMatch := false
	if !slotHit {
		// A receipt a server before the receipt scopes wrote for this key still
		// answers the same operation and request: its done receipt replays, and
		// a pending one is inspected and finished at the scoped receipt, which
		// the operation stages too. It is only read: neither moved nor removed.
		// A legacy receipt of another operation or request may be another
		// caller's and is ignored rather than refusing this request.
		ok, err := readJSON(p.root, legacyReceipt(key).rel(), &legacy)
		if err != nil {
			return outcome{err: err}
		}
		if ok {
			legacyStatus = receiptLegacyStatus(true, legacy.Status)
			legacyMatch = legacy.Key == key && legacy.Operation == operation && legacy.Digest == digest
		}
	}

	opDigestMatch := true
	schemaCurrent := true
	isConfirm200 := false
	confirmPublished := true
	var confirmErr error
	var active receipt
	if slotHit {
		active = slotReceipt
		opDigestMatch = slotReceipt.Operation == operation && slotReceipt.Digest == digest
		schemaCurrent = slotReceipt.Schema == receiptSchema
		if opDigestMatch && slotReceipt.Status == receiptDone {
			isConfirm200, confirmPublished, confirmErr = p.checkConfirmPublication(slotReceipt)
		}
	} else if legacyStatus == serverreceipt.LegacyStatusLegacyDone && legacyMatch {
		active = legacy
		schemaCurrent = legacy.Schema == receiptSchema
		isConfirm200, confirmPublished, confirmErr = p.checkConfirmPublication(legacy)
	} else if !at.slot && legacyStatus == serverreceipt.LegacyStatusLegacyPending && legacyMatch {
		// A liveness slot never continues a legacy pending receipt: the holder,
		// generation, and lease checks make running it again safe.
		active = legacy
		schemaCurrent = legacy.Schema == receiptSchema
	}

	state := projectReceiptSlot(mode, found, slotReceipt, key, operation, digest)
	state, ok := serverreceipt.Step(state, serverreceipt.Lookup{
		Mode:             mode,
		KeyValid:         true,
		SlotKeyMatch:     slotKeyMatch,
		LegacyStatus:     legacyStatus,
		LegacyMatch:      legacyMatch,
		OpDigestMatch:    opDigestMatch,
		IsNew:            operation == "new",
		SchemaCurrent:    schemaCurrent,
		IsConfirm200:     isConfirm200,
		ConfirmPublished: confirmPublished,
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
		// A pending receipt may be the before image of a staged done receipt.
		// Only transactions holding the service group can stage its files.
		// Preserve those bytes until recovery, before inspecting domain state.
		pendingErr := board.RequireNoPendingFor(p.board, serviceGroup)
		state, ok = serverreceipt.Step(state, serverreceipt.PendingTxCheck{
			HasPreparedServiceTx: pendingErr != nil,
		}, receiptKernelParams)
		if !ok {
			return outcome{err: apiError(api.CodeInternal, "receipt kernel refused pending tx check")}
		}
		switch state.LastAction {
		case serverreceipt.ActionRefusePendingTx:
			return outcome{err: pendingErr}
		case serverreceipt.ActionRefuseLegacyNew:
			// Earlier creation intents did not bind a result to the card redo.
			// Their mutable board state cannot prove whether creation committed.
			// Preserve that uncertain intent for inspection instead of guessing.
			return outcome{err: apiError(api.CodeEvidenceIncomplete, "legacy pending creation has no atomic result; inspect the original operation before retrying")}
		case serverreceipt.ActionCheckApplied:
			out, wasApplied := applied()
			state, ok = serverreceipt.Step(state, serverreceipt.InspectApplied{
				AppliedOk: wasApplied,
			}, receiptKernelParams)
			if !ok {
				return outcome{err: apiError(api.CodeInternal, "receipt kernel refused applied inspection")}
			}
			if state.LastAction == serverreceipt.ActionFinishApplied {
				return p.finishWithState(state, rel, active, out)
			}
			var checkErr error
			if check != nil {
				checkErr = check()
			}
			state, ok = serverreceipt.Step(state, serverreceipt.GateCheckPending{
				CheckOk: checkErr == nil,
			}, receiptKernelParams)
			if !ok {
				return outcome{err: apiError(api.CodeInternal, "receipt kernel refused pending check gate")}
			}
			if state.LastAction == serverreceipt.ActionRefuseCheck {
				return outcome{err: checkErr}
			}
			return p.finishWithState(state, rel, active, run())
		default:
			return outcome{err: apiError(api.CodeInternal, "unexpected receipt kernel action after pending tx check")}
		}
	case serverreceipt.ActionCheckGateNew:
		var checkErr error
		if check != nil {
			checkErr = check()
		}
		state, ok = serverreceipt.Step(state, serverreceipt.GateCheckNew{
			CheckOk: checkErr == nil,
		}, receiptKernelParams)
		if !ok {
			return outcome{err: apiError(api.CodeInternal, "receipt kernel refused new check gate")}
		}
		if state.LastAction == serverreceipt.ActionRefuseCheck {
			return outcome{err: checkErr}
		}
		if state.LastAction == serverreceipt.ActionCheckSlotPendingTx {
			// The slot may hold the receipt an earlier request staged in a board
			// transaction that waits for recovery, which needs the slot as that
			// transaction left it. Such a transaction names the service group;
			// the board lock taken by the caller keeps a new one from starting.
			pendingErr := board.RequireNoPendingFor(p.board, serviceGroup)
			state, ok = serverreceipt.Step(state, serverreceipt.SlotPendingTxCheck{
				HasPreparedServiceTx: pendingErr != nil,
			}, receiptKernelParams)
			if !ok {
				return outcome{err: apiError(api.CodeInternal, "receipt kernel refused slot pending tx check")}
			}
			if state.LastAction == serverreceipt.ActionRefusePendingTx {
				return outcome{err: pendingErr}
			}
		}
		active = receipt{Schema: receiptSchema, Key: key, Operation: operation, Digest: digest, Status: receiptPending, CreatedAt: time.Now().UTC()}
		if err := writeJSON(p.root, rel, active); err != nil {
			return outcome{err: err}
		}
		return p.finishWithState(state, rel, active, run())
	default:
		return outcome{err: apiError(api.CodeInternal, "unexpected receipt kernel action after lookup")}
	}
}

// finish records a final outcome. Internal failures stay pending, so a retry
// re-inspects instead of replaying a stored internal error forever.
func (p *project) finish(rel string, r receipt, out outcome) outcome {
	state := serverreceipt.Initial(receiptKernelParams)
	state.SlotStatus = serverreceipt.SlotStatusPending
	state.SlotKeyMatch = true
	state.SlotOpDigestMatch = true
	state.SlotSchemaCurrent = r.Schema == receiptSchema
	state.SlotIsNew = r.Operation == "new"
	state.Phase = serverreceipt.PhaseRunning
	state.LastAction = serverreceipt.ActionRunDomain
	return p.finishWithState(state, rel, r, out)
}

func (p *project) finishWithState(state serverreceipt.State, rel string, r receipt, out outcome) outcome {
	// Domain producers may already have committed their exact response with
	// the mutation. Never replace it with a later observation after unlock.
	var committed receipt
	found, err := p.readReceiptAfterOperation(rel, &committed)
	if err != nil {
		return outcome{err: err}
	}
	committedDone := found && committed.Status == receiptDone
	committedMatch := committedDone && committed.Operation == r.Operation && committed.Digest == r.Digest
	isConfirm200 := false
	confirmPublished := true
	var confirmErr error
	if committedDone && committedMatch {
		isConfirm200, confirmPublished, confirmErr = p.checkConfirmPublication(committed)
	}
	next, ok := serverreceipt.Step(state, serverreceipt.Finish{
		CommittedDone:    committedDone,
		CommittedMatch:   committedMatch,
		OutKind:          receiptOutKind(out),
		IsConfirm200:     isConfirm200,
		ConfirmPublished: confirmPublished,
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
		if err := writeJSON(p.root, rel, r); err != nil {
			return outcome{err: err}
		}
		return outcome{status: status, body: json.RawMessage(data)}
	default:
		return outcome{err: apiError(api.CodeInternal, "unexpected receipt kernel action after finish")}
	}
}

func (p *project) readReceiptAfterOperation(rel string, target *receipt) (bool, error) {
	if p.receiptReadFault != nil {
		if err := p.receiptReadFault(rel); err != nil {
			return false, err
		}
	}
	return readJSON(p.root, rel, target)
}

func (p *project) replayReceipt(r receipt) outcome {
	isConfirm200, confirmPublished, confirmErr := p.checkConfirmPublication(r)
	state := projectReceiptSlot(serverreceipt.SlotModeScoped, true, r, r.Key, r.Operation, r.Digest)
	next, ok := serverreceipt.Step(state, serverreceipt.Replay{
		IsConfirm200:     isConfirm200,
		ConfirmPublished: confirmPublished,
	}, receiptKernelParams)
	if !ok || next.LastAction == serverreceipt.ActionRefuseConfirmUnpublished {
		return outcome{err: confirmErr}
	}
	return outcome{status: r.HTTP, body: r.Body}
}
