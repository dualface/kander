package server

import (
	"context"
	"crypto/subtle"
	"math"
	"strconv"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/statemachine/serverclaim"
)

var claimStatuses = map[string]serverclaim.Status{
	claimPending: serverclaim.StatusPending, api.ClaimActive: serverclaim.StatusActive,
	api.ClaimLost: serverclaim.StatusLost, api.ClaimReleased: serverclaim.StatusReleased,
}

var claimStatusNames = map[serverclaim.Status]string{
	serverclaim.StatusPending: claimPending, serverclaim.StatusActive: api.ClaimActive,
	serverclaim.StatusLost: api.ClaimLost, serverclaim.StatusReleased: api.ClaimReleased,
	serverclaim.StatusLapsed: api.ClaimLapsed,
}

type claimKernel struct {
	state  serverclaim.State
	params serverclaim.Params
	base   uint64
}

func (p *project) projectClaim(r claimRecord, found, held bool) (*claimKernel, error) {
	return p.projectClaimAt(r, found, held, nil)
}

func (p *project) projectClaimAt(r claimRecord, found, held bool, base *uint64) (*claimKernel, error) {
	k := &claimKernel{state: serverclaim.State{Held: held}}
	switch {
	case base != nil:
		k.base = *base
	case found && r.Generation >= 1<<31:
		k.base = r.Generation
	}
	if found {
		status, ok := claimStatuses[r.Status]
		if !ok {
			return nil, apiError(api.CodeLeaseInvalid, "claim record status "+strconv.Quote(r.Status)+" is unknown")
		}
		k.state.Status, k.state.Gen, k.state.Live = status, k.gen(r.Generation), p.server.now().Before(r.ExpiresAt)
	}
	if k.state.Gen >= math.MaxUint32 {
		return nil, apiError(api.CodeLeaseInvalid, "claim generation "+strconv.FormatUint(r.Generation, 10)+" is out of the operation's range")
	}
	k.params = serverclaim.Params{MaxGen: uint32(k.state.Gen + 1)}
	return k, nil
}

func (k *claimKernel) gen(g uint64) uint64 { return shiftGeneration(k.base, g) }

func shiftGeneration(base, g uint64) uint64 {
	switch {
	case base == 0:
		return g
	case g < base:
		return 0
	}
	return g - base + 1
}

func (k *claimKernel) step(e serverclaim.Event) bool {
	next, ok := serverclaim.Step(k.state, e, k.params)
	if ok {
		k.state = next
	}
	return ok
}

func (k *claimKernel) headers(r claimRecord, found bool, h holder) (g, tg uint64) {
	other := k.state.Gen + 1
	g, tg = other, other
	if found && h.generation == r.Generation {
		g = k.state.Gen
	}
	if found && h.token != "" && subtle.ConstantTimeCompare([]byte(tokenHash(h.token)), []byte(r.TokenHash)) == 1 {
		tg = k.state.Gen
	}
	return g, tg
}

func (p *project) holderError(task string, r claimRecord, found bool, h holder) error {
	if found && takenOver(h, r.TokenHash, r.Generation) {
		return apiError(api.CodeTakenOver, "task "+task+" was taken over by generation "+strconv.FormatUint(r.Generation, 10)+"; generation "+strconv.FormatUint(h.generation, 10)+" may no longer write")
	}
	if !found || r.Status != api.ClaimActive {
		return apiError(api.CodeLeaseInvalid, "task "+task+" has no active claim; an explicit takeover is required")
	}
	if h.token == "" || subtle.ConstantTimeCompare([]byte(tokenHash(h.token)), []byte(r.TokenHash)) != 1 {
		return apiError(api.CodeHeldByOther, "task "+task+" is claimed by another execution")
	}
	return apiError(api.CodeLeaseInvalid, "claim generation "+strconv.FormatUint(h.generation, 10)+" is not current")
}

func takenOver(h holder, hash string, generation uint64) bool {
	return h.token != "" && h.generation < generation && subtle.ConstantTimeCompare([]byte(tokenHash(h.token)), []byte(hash)) != 1
}

func (h holder) forTask(task string) (holder, error) {
	if h.invalid != nil {
		return h, h.invalid
	}
	if h.members != nil {
		proof, found := h.members[task]
		if !found {
			return h, apiError(api.CodeHeldByOther, "a separate claim proof is required for task "+task)
		}
		h.token, h.generation = proof.Token, proof.Generation
	}
	return h, nil
}

type holderEvent func(g, tg uint64) serverclaim.Event

func writeEvent(terminate bool) holderEvent {
	return func(g, tg uint64) serverclaim.Event { return serverclaim.Write{G: g, Tg: tg, Terminate: terminate} }
}

func leaveEvent(terminate bool) holderEvent {
	return func(g, tg uint64) serverclaim.Event { return serverclaim.Leave{G: g, Tg: tg, Terminate: terminate} }
}

func renewEvent(g, tg uint64) serverclaim.Event    { return serverclaim.Renew{G: g, Tg: tg} }
func releaseEvent(g, tg uint64) serverclaim.Event  { return serverclaim.Release{G: g, Tg: tg} }
func rollbackEvent(g, tg uint64) serverclaim.Event { return serverclaim.Rollback{G: g, Tg: tg} }

func (p *project) standing(r claimRecord, found bool, g uint64) (bool, error) {
	k, err := p.projectClaim(r, found, false)
	if err != nil {
		return false, err
	}
	kg := k.state.Gen + 1
	if found && g == r.Generation {
		kg = k.state.Gen
	}
	return k.step(serverclaim.Standing{G: kg}), nil
}

func (p *project) hasStanding(r claimRecord, found bool) (bool, error) {
	k, err := p.projectClaim(r, found, false)
	if err != nil {
		return false, err
	}
	return serverclaim.HasStanding(k.state, k.params), nil
}

func (p *project) holderDecisionTx(rd *board.ReadTx, task string, h holder, held bool, event holderEvent) (claimRecord, bool, error) {
	h, err := h.forTask(task)
	if err != nil {
		return claimRecord{}, false, err
	}
	r, found, err := p.readClaimTx(rd, task)
	if err != nil {
		return r, found, err
	}
	k, err := p.projectClaim(r, found, held)
	if err != nil {
		return r, found, err
	}
	if !k.step(event(k.headers(r, found, h))) {
		return r, found, p.holderError(task, r, found, h)
	}
	return r, found, nil
}

func (p *project) holderDecision(task string, h holder, held bool, event holderEvent) (claimRecord, bool, error) {
	var r claimRecord
	var found bool
	err := p.readTx(context.Background(), func(rd *board.ReadTx) error {
		var e error
		r, found, e = p.holderDecisionTx(rd, task, h, held, event)
		return e
	})
	return r, found, err
}
