package launch

import "github.com/dualface/kander/v2/internal/statemachine/clientadoption"

// One invocation owns the projected state. A failed effect ends the
// invocation. Its successor reads the actual pane, service and journal
// again before deciding which effects are still necessary.
type adoptionProtocol struct{ clientadoption.State }

func newAdoptionProtocol() adoptionProtocol {
	return adoptionProtocol{clientadoption.Initial(clientadoption.Params{})}
}

// Tests can refuse one transition before the corresponding external effect.
var stepAdoption = clientadoption.Step

func (p *adoptionProtocol) advance(event clientadoption.Event) bool {
	next, ok := stepAdoption(p.State, event, clientadoption.Params{})
	if ok {
		p.State = next
	}
	return ok
}

func adoptionAllows(event clientadoption.Event) bool {
	_, ok := clientadoption.Step(clientadoption.Initial(clientadoption.Params{}), event, clientadoption.Params{})
	return ok
}
