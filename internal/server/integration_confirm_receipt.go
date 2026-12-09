package server

import (
	"net/http"
	"strconv"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/statemachine/rosterassembly"
)

const confirmIntegrationOperation = "integration-confirmation"

func integrationConfirmReceipt(scope receiptScope, id string, h holder, in api.IntegrationCommand) receiptScope {
	scope.key = id + "/" + h.clientID + "/" + strconv.FormatUint(h.generation, 10) + "/" + strconv.FormatUint(in.ExpectedRevision, 10)
	return scope
}

func confirmMaterial(in api.IntegrationCommand) api.IntegrationCommand {
	in.ObservedAt = time.Time{}
	in.ObservationTicket = ""
	in.Edges = normalizedIntegrationEdges(in.Edges)
	return in
}

func (p *project) replayIntegrationConfirm(scope receiptScope, in api.IntegrationCommand, id string, h holder) (outcome, bool) {
	if h.invalid != nil || h.token == "" {
		return outcome{}, false
	}
	var r receipt
	found, err := readJSON(p.root, scope.receipt(confirmIntegrationOperation).rel(), &r)
	if err != nil || !found {
		return outcome{err: err}, err != nil
	}
	if err := board.RequireNoPendingFor(p.board, serviceGroup); err != nil {
		return outcome{err: err}, true
	}
	_, ticket := p.authenticatedObservationTime("integration:"+id, in.ExpectedRevision, h.generation, in.ObservationTicket)
	if !rosterAllows(rosterassembly.ConfirmReplay{
		Published: r.Schema == receiptSchema && r.Status == receiptDone && r.HTTP == http.StatusOK && r.Key == scope.key && r.Operation == confirmIntegrationOperation,
		Observed:  !in.ObservedAt.IsZero(), Ticket: ticket, Material: r.Digest == requestDigest(confirmIntegrationOperation, confirmMaterial(in)),
	}) {
		return outcome{err: apiError(api.CodeEvidenceIncomplete, "confirmation differs from the authenticated integration receipt")}, true
	}
	return p.replayReceipt(r), true
}
