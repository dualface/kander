package server

import (
	"net/http"
	"slices"
	"strings"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/statemachine/serverreceipt"
)

var receiptKernelParams = serverreceipt.Params{MaxOps: 4}

func receiptSlotMode(at receiptAt) serverreceipt.SlotMode {
	if at.slot {
		return serverreceipt.SlotModeLiveSlot
	}
	return serverreceipt.SlotModeScoped
}

func receiptSlotStatus(found bool, status string) serverreceipt.SlotStatus {
	if found && status == receiptDone {
		return serverreceipt.SlotStatusDone
	}
	return serverreceipt.SlotStatusNone
}

func isConfirm200Receipt(r receipt) bool {
	return strings.HasPrefix(r.Operation, confirmOperation) && r.HTTP == http.StatusOK
}

func projectReceiptSlot(mode serverreceipt.SlotMode, found bool, r receipt, key, operation, digest string) serverreceipt.State {
	s := serverreceipt.Initial(receiptKernelParams)
	if !found || r.Status != receiptDone {
		return s
	}
	s.SlotMode = mode
	s.SlotStatus = receiptSlotStatus(true, r.Status)
	s.SlotKeyMatch = r.Key == key
	s.SlotOpDigestMatch = r.Operation == operation && r.Digest == digest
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
