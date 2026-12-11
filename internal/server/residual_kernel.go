package server

import (
	"math"
	"net/http"
	"strings"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/statemachine/residualledger"
)

var serverResidualLedgerParams = residualledger.Params{MaxWord: math.MaxUint32}

func stepServerResidualLedger(ev residualledger.Event) residualledger.State {
	st, _ := residualledger.Step(residualledger.Initial(serverResidualLedgerParams), ev, serverResidualLedgerParams)
	return st
}

// decideResidualActivation resolves the project activation action through the
// generated residualledger kernel.
func decideResidualActivation(found bool, a board.ResidualActivation) residualledger.ActivationAction {
	st := stepServerResidualLedger(residualledger.OpenActivation{
		Found:      found,
		SchemaOK:   a.HasCurrentSchema(),
		StampValid: a.HasValidStamp(),
	})
	return st.ActivationAction
}

// decideResidualActor resolves the attributed actor of a residual write
// through the generated residualledger kernel.
func decideResidualActor(r *http.Request, client string) (string, error) {
	caller, hooked := r.Context().Value(attributionKey{}).(callerAttribution)
	st := stepServerResidualLedger(residualledger.ResolveActor{
		Hooked:         hooked,
		CallerFound:    caller.found,
		CallerNonblank: strings.TrimSpace(caller.value) != "",
	})
	switch st.ActorOutcome {
	case residualledger.ActorOutcomeUseClient:
		return client, nil
	case residualledger.ActorOutcomeUseHost:
		return caller.value, nil
	case residualledger.ActorOutcomeRejectMissing:
		return "", apiError(api.CodeAttributionRequired, "caller attribution is required")
	default:
		return "", apiError(api.CodeAttributionRequired, config.Text("remote.error_attribution_required"))
	}
}
