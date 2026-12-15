package board

import (
	"time"

	dispatchkernel "github.com/dualface/kander/v2/internal/statemachine/dispatch"
)

var kernelDispatchPhases = map[DispatchState]dispatchkernel.Phase{
	DispatchPrepared: dispatchkernel.PhasePrepared, DispatchUnknown: dispatchkernel.PhaseUnknown,
	DispatchAccepted: dispatchkernel.PhaseAccepted, DispatchCompleted: dispatchkernel.PhaseCompleted,
	DispatchFailed: dispatchkernel.PhaseFailed, DispatchCancelled: dispatchkernel.PhaseCancelled,
}

var dispatchStates = [dispatchkernel.PhaseCount]DispatchState{
	dispatchkernel.PhasePrepared: DispatchPrepared, dispatchkernel.PhaseUnknown: DispatchUnknown,
	dispatchkernel.PhaseAccepted: DispatchAccepted, dispatchkernel.PhaseCompleted: DispatchCompleted,
	dispatchkernel.PhaseFailed: DispatchFailed, dispatchkernel.PhaseCancelled: DispatchCancelled,
}

var kernelDispatchKinds = map[string]dispatchkernel.Kind{
	"fix": dispatchkernel.KindFix, "sync": dispatchkernel.KindSync, "wrap-up": dispatchkernel.KindWrapUp,
}

const kernelMaxRound = 3

func kernelDispatchCol(state string) dispatchkernel.Col {
	switch state {
	case "working":
		return dispatchkernel.ColWorking
	case "review":
		return dispatchkernel.ColReview
	}
	return dispatchkernel.ColOther
}

type dispatchView struct {
	state   dispatchkernel.State
	params  dispatchkernel.Params
	binding ExecutionAuthorization
	epoch   uint64
	base    uint64
}

func projectDispatch(s Snapshot, d *Dispatch) *dispatchView { return projectDispatchBase(s, d, nil) }

func projectDispatchBase(s Snapshot, d *Dispatch, base *uint64) *dispatchView {
	v := &dispatchView{binding: authFrom(s.Text)}
	v.state.Bound = v.binding.DispatchID != ""
	switch {
	case v.state.Bound:
		v.epoch = v.binding.Epoch
	case d != nil:
		v.epoch = d.Authorization.Epoch
	}
	if v.state.Bound || d != nil {
		v.state.Round = 1
	}
	if d != nil {
		v.state.Phase, v.state.Kind = kernelDispatchPhases[d.State], kernelDispatchKinds[d.Input.Kind]
		v.state.Released = d.Release != nil
		v.state.AcceptedReceipt, v.state.CompletedReceipt = d.Accepted != nil, d.Completed != nil
		v.state.Grant = d.WrapUpAuthority != nil
		v.state.Settled = d.Settlement != nil
	}
	v.base = counterBase(v.epoch)
	if base != nil {
		v.base = *base
	}
	v.state.Epoch = shift(v.epoch, v.base)
	v.params = dispatchkernel.Params{MaxRound: kernelMaxRound, MaxEpoch: uint32(v.state.Epoch + 2)}
	return v
}

func emptyDispatchView() *dispatchView {
	return &dispatchView{params: dispatchkernel.Params{MaxRound: kernelMaxRound, MaxEpoch: 2}}
}

func (v *dispatchView) pair(a ExecutionAuthorization) (round, epoch uint64) {
	switch {
	case a.DispatchID == "":
	case a.DispatchID == v.binding.DispatchID:
		round = 1
	default:
		round = 2
	}
	switch {
	case a.Epoch == 0:
	case a.Epoch == v.epoch:
		epoch = v.state.Epoch
	default:
		epoch = v.state.Epoch + 1
	}
	return round, epoch
}

func (v *dispatchView) real(epoch uint64) uint64 {
	if v.base == 0 {
		return epoch
	}
	return epoch + v.base - 1
}

func (v *dispatchView) permissive(a ExecutionAuthorization, ph dispatchkernel.Phase, kind dispatchkernel.Kind) dispatchkernel.State {
	round, epoch := v.pair(a)
	return dispatchkernel.State{Round: round, Epoch: epoch, Bound: true, Phase: ph, Kind: kind}
}

func (v *dispatchView) next(e dispatchkernel.Event) (dispatchkernel.State, bool) {
	return dispatchkernel.Step(v.state, e, v.params)
}

func (v *dispatchView) allows(st dispatchkernel.State, e dispatchkernel.Event) bool {
	_, ok := dispatchkernel.Step(st, e, v.params)
	return ok
}

func dispatchRetryAllowed(same bool) bool {
	_, ok := dispatchkernel.Step(dispatchkernel.State{}, dispatchkernel.Retry{Same: same}, emptyDispatchView().params)
	return ok
}

func dispatchBefore(_ *Transaction, d Dispatch) bool { return time.Now().Before(d.AcceptBefore()) }
