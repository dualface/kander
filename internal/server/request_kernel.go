package server

import (
	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/statemachine/serverrequest"
)

var requestStatuses = map[string]serverrequest.Status{
	api.RequestOpen: serverrequest.StatusOpen, api.RequestAccepted: serverrequest.StatusAccepted,
	api.RequestDone: serverrequest.StatusDone, api.RequestRejected: serverrequest.StatusRejected,
	api.RequestSuperseded: serverrequest.StatusSuperseded,
}

type requestFrame struct {
	gen, card, base uint64
}

func newRequestFrame(gen, card uint64, request *api.CollabRequest) requestFrame {
	f := requestFrame{gen: gen, card: card}
	if request != nil && request.Revision >= 1<<31 {
		f.base = request.Revision
	}
	return f
}

func (f requestFrame) generation(g uint64) uint64 {
	switch {
	case g < f.gen:
		return 0
	case g == f.gen:
		return 1
	}
	return 2
}

func (f requestFrame) cardRevision(r uint64) uint64 {
	switch r {
	case 0:
		return 0
	case f.card:
		return 1
	}
	return 2
}

func (f requestFrame) revision(r uint64) uint64 { return shiftGeneration(f.base, r) }

func (f requestFrame) expected(named, record uint64) uint64 {
	switch named {
	case 0:
		return 0
	case record:
		return f.revision(record)
	}
	return f.revision(record) + 1
}

func (f requestFrame) project(r api.CollabRequest) serverrequest.State {
	status, known := requestStatuses[r.Status]
	if !known {
		status = serverrequest.StatusSuperseded
	}
	state := serverrequest.State{Status: status, Rev: f.revision(r.Revision), Tgen: f.generation(r.TargetGeneration), Prop: r.Dispatch != nil}
	if state.Prop {
		state.Prev = f.cardRevision(r.CardRevision)
	}
	return state
}

func (f requestFrame) params(rev uint64) serverrequest.Params {
	return serverrequest.Params{MaxGen: 2, MaxRev: uint32(max(f.revision(rev)+1, 2))}
}

type requestKernel struct {
	frame  requestFrame
	state  serverrequest.State
	params serverrequest.Params
}

func newRequestKernel(frame requestFrame, request *api.CollabRequest) *requestKernel {
	k := &requestKernel{frame: frame}
	var rev uint64
	if request != nil {
		k.state, rev = frame.project(*request), request.Revision
	}
	k.params = frame.params(rev)
	return k
}

func (k *requestKernel) step(e serverrequest.Event) bool {
	next, ok := serverrequest.Step(k.state, e, k.params)
	if ok {
		k.state = next
	}
	return ok
}

type claimFacts struct {
	held, active, standing bool
}

func (f requestFrame) createEvent(c claimFacts, target uint64) serverrequest.Create {
	return serverrequest.Create{Held: c.held, Standing: c.standing, Target: f.generation(target)}
}

type answerFacts struct {
	answer       api.CollabAnswer
	request      api.CollabRequest
	window       bool
	claim        uint64
	cardRevision uint64
}

func (f requestFrame) answerEvents(a answerFacts) (serverrequest.AnswerSame, serverrequest.Answer) {
	status, known := requestStatuses[a.answer.Status]
	if !known {
		status = serverrequest.StatusNone
	}
	same := serverrequest.AnswerSame{Holder: true, Cgen: f.generation(a.claim), Ans: status, Expected: f.expected(a.answer.ExpectedRevision, a.request.Revision),
		SameNote: a.request.Note == a.answer.Note, Window: a.window, Card: f.cardRevision(a.cardRevision)}
	return same, serverrequest.Answer(same)
}

func (f requestFrame) supersedeEvent() serverrequest.Supersede {
	return serverrequest.Supersede{Ngen: f.generation(f.gen)}
}
