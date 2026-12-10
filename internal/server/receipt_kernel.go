package server

import (
	"net/http"
	"slices"
	"strings"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/statemachine/serverreceipt"
)

// The idempotency receipt lifecycle, liveness slot overwrite boundary,
// confirmation publication replay gate, and observation input checks are
// decided by the generated kernel in internal/statemachine/serverreceipt
// (formal/KanderFormal/Machines/ServerReceipt.lean). This file projects
// persisted receipt slots and request inputs into kernel states and runs
// staged kernel events. See docs/formal-verification.md.

var receiptKernelParams = serverreceipt.Params{MaxOps: 4}

func receiptSlotMode(at receiptAt) serverreceipt.SlotMode {
	if at.slot {
		return serverreceipt.SlotModeLiveSlot
	}
	return serverreceipt.SlotModeScoped
}

func receiptSlotStatus(found bool, status string) serverreceipt.SlotStatus {
	if !found {
		return serverreceipt.SlotStatusNone
	}
	if status == receiptDone {
		return serverreceipt.SlotStatusDone
	}
	return serverreceipt.SlotStatusPending
}

func receiptLegacyStatus(found bool, status string) serverreceipt.LegacyStatus {
	if !found {
		return serverreceipt.LegacyStatusLegacyNone
	}
	if status == receiptDone {
		return serverreceipt.LegacyStatusLegacyDone
	}
	return serverreceipt.LegacyStatusLegacyPending
}

func isConfirm200Receipt(r receipt) bool {
	return strings.HasPrefix(r.Operation, confirmOperation) && r.HTTP == http.StatusOK
}

// projectReceiptSlot projects the persisted slot receipt into a serverreceipt
// kernel state at PhaseIdle before Lookup runs.
func projectReceiptSlot(mode serverreceipt.SlotMode, found bool, r receipt, key, operation, digest string) serverreceipt.State {
	s := serverreceipt.Initial(receiptKernelParams)
	if !found {
		return s
	}
	s.SlotMode = mode
	s.SlotStatus = receiptSlotStatus(true, r.Status)
	s.SlotKeyMatch = r.Key == key
	s.SlotOpDigestMatch = r.Operation == operation && r.Digest == digest
	s.SlotSchemaCurrent = r.Schema == receiptSchema
	s.SlotIsNew = r.Operation == "new"
	s.SlotIsConfirm200 = isConfirm200Receipt(r)
	if s.SlotStatus == serverreceipt.SlotStatusDone {
		s.ConfirmPublished = true
	}
	return s
}

func receiptOutKind(out outcome) serverreceipt.OutKind {
	if out.err == nil {
		return serverreceipt.OutKindOk
	}
	code := asAPIError(out.err).Code
	if code == api.CodeInternal || code == api.CodeNotReady {
		return serverreceipt.OutKindTransient
	}
	return serverreceipt.OutKindApiErr
}

func (p *project) checkConfirmPublication(r receipt) (isConfirm200, published bool, err error) {
	id, confirm := strings.CutPrefix(r.Operation, confirmOperation)
	if !confirm || r.HTTP != http.StatusOK {
		return false, true, nil
	}
	if err := p.requirePublishedConfirmation(id, r.Body); err != nil {
		return true, false, err
	}
	return true, true, nil
}

func checkObservationInput(in api.AgentObservation) bool {
	ev := serverreceipt.CheckObservation{
		StatusValid:  slices.Contains([]string{"alive", "stopped", "unknown"}, in.Status),
		ReasonOk:     len(in.Reason) <= 4096,
		RuntimeOk:    len(in.RuntimeState) <= 32,
		StateClaimed: true,
	}
	_, ok := serverreceipt.Step(serverreceipt.Initial(receiptKernelParams), ev, receiptKernelParams)
	return ok
}

func checkObservationClaimedState(claimed bool) bool {
	ev := serverreceipt.CheckObservation{
		StatusValid:  true,
		ReasonOk:     true,
		RuntimeOk:    true,
		StateClaimed: claimed,
	}
	_, ok := serverreceipt.Step(serverreceipt.Initial(receiptKernelParams), ev, receiptKernelParams)
	return ok
}
