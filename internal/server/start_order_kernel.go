package server

import (
	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/statemachine/startorder"
)

var startOrderParams = startorder.Params{MaxGen: 2}

var orderStates = map[string]startorder.St{
	"": startorder.StNone, api.StartOrderPending: startorder.StPending, api.StartOrderAccepted: startorder.StAccepted,
	api.StartOrderStarted: startorder.StStarted, api.StartOrderFailed: startorder.StFailed,
	api.StartOrderCancelled: startorder.StCancelled, api.StartOrderExpired: startorder.StExpired,
}

var orderStateNames = map[startorder.St]string{
	startorder.StNone: "", startorder.StPending: api.StartOrderPending, startorder.StAccepted: api.StartOrderAccepted,
	startorder.StStarted: api.StartOrderStarted, startorder.StFailed: api.StartOrderFailed,
	startorder.StCancelled: api.StartOrderCancelled, startorder.StExpired: api.StartOrderExpired,
}

func orderState(o api.StartOrder, gen uint64) startorder.State {
	st, ok := orderStates[o.State]
	if !ok || st == startorder.StPending && o.Generation != 0 {
		st = startorder.StFailed
	}
	return startorder.State{St: st, Bgen: bucket(o.Generation, gen)}
}

func stepOrder(o *api.StartOrder, e startorder.Event, gen uint64) bool {
	next, ok := startorder.Step(orderState(*o, gen), e, startOrderParams)
	if !ok {
		return false
	}
	o.State = orderStateNames[next.St]
	if next.Bgen == 1 && o.Generation == 0 {
		o.Generation = gen
	}
	return true
}

func orderOpen(o api.StartOrder) bool {
	return startorder.Open(orderState(o, 0), startOrderParams)
}

func orderCancellable(o api.StartOrder) bool {
	return startorder.Cancellable(orderState(o, 0), startOrderParams)
}

func cancelOrderEvent() startorder.Event {
	return startorder.Cancel{}
}
