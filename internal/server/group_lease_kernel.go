package server

import (
	"crypto/subtle"
	"strconv"
	"strings"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/statemachine/serverclaim"
	"github.com/dualface/kander/v2/internal/statemachine/servergrouplease"
)

var groupStatuses = map[string]servergrouplease.Status{
	api.ClaimActive: servergrouplease.StatusActive, api.ClaimLost: servergrouplease.StatusLost,
	api.ClaimReleased: servergrouplease.StatusReleased,
}

var groupStatusNames = map[servergrouplease.Status]string{
	servergrouplease.StatusActive: api.ClaimActive, servergrouplease.StatusLost: api.ClaimLost,
	servergrouplease.StatusReleased: api.ClaimReleased, servergrouplease.StatusLapsed: api.ClaimLapsed,
}

type groupKernel struct {
	state  servergrouplease.State
	params servergrouplease.Params
	base   uint64
}

func (p *project) projectGroup(r claimRecord, found bool, base *uint64) *groupKernel {
	k := &groupKernel{}
	switch {
	case base != nil:
		k.base = *base
	case found && r.Generation >= 1<<31:
		k.base = r.Generation
	}
	if found {
		status, known := groupStatuses[r.Status]
		if !known {
			status = servergrouplease.StatusLost
		}
		k.state = servergrouplease.State{Status: status, Gen: shiftGeneration(k.base, r.Generation), Live: p.server.now().Before(r.ExpiresAt)}
	}
	k.params = servergrouplease.Params{MaxGen: uint32(k.state.Gen + 1)}
	return k
}

func (k *groupKernel) step(e servergrouplease.Event) bool {
	next, ok := servergrouplease.Step(k.state, e, k.params)
	if ok {
		k.state = next
	}
	return ok
}

func (k *groupKernel) accepts(e servergrouplease.Event) bool {
	_, ok := servergrouplease.Step(k.state, e, k.params)
	return ok
}

func (k *groupKernel) valid() bool { return servergrouplease.Valid(k.state, k.params) }

func (p *project) groupStanding(r claimRecord, found bool, g uint64) bool {
	k := p.projectGroup(r, found, nil)
	kg := k.state.Gen + 1
	if found && g == r.Generation {
		kg = k.state.Gen
	}
	return k.accepts(servergrouplease.Standing{G: kg})
}

func (k *groupKernel) observed(named, record uint64) uint64 {
	if named == record {
		return k.state.Gen
	}
	return k.state.Gen + 1
}

type groupEvent func(hdr bool, g, tg uint64) servergrouplease.Event

func requireGroupEvent(hdr bool, g, tg uint64) servergrouplease.Event {
	return servergrouplease.Require{Hdr: hdr, G: g, Tg: tg}
}

func renewGroupEvent(hdr bool, g, tg uint64) servergrouplease.Event {
	return servergrouplease.Renew{Hdr: hdr, G: g, Tg: tg}
}

func releaseGroupEvent(hdr bool, g, tg uint64) servergrouplease.Event {
	return servergrouplease.Release{Hdr: hdr, G: g, Tg: tg}
}

func observeGroupEvent(stopped bool) groupEvent {
	return func(hdr bool, g, tg uint64) servergrouplease.Event {
		return servergrouplease.Observe{Hdr: hdr, G: g, Tg: tg, Stopped: stopped}
	}
}

func writeAfterEvent(members bool) groupEvent {
	return func(hdr bool, g, tg uint64) servergrouplease.Event {
		return servergrouplease.WriteAfter{Hdr: hdr, G: g, Tg: tg, Members: members}
	}
}

type groupLease struct {
	record claimRecord
	found  bool
	kernel *groupKernel
	h      holder
}

func (p *project) leaseOf(r claimRecord, found bool, h holder) *groupLease {
	return &groupLease{record: r, found: found, kernel: p.projectGroup(r, found, nil), h: h}
}

func (p *project) groupLeaseTx(rd *board.ReadTx, group string, h holder) (*groupLease, error) {
	r, found, err := p.readGroupClaimTx(rd, group)
	if err != nil {
		return nil, err
	}
	return p.leaseOf(r, found, h), nil
}

func (p *project) groupLease(group string, h holder) (*groupLease, error) {
	r, found, err := p.readGroupClaim(group)
	if err != nil {
		return nil, err
	}
	return p.leaseOf(r, found, h), nil
}

func (c *groupLease) event(build groupEvent) servergrouplease.Event {
	other := c.kernel.state.Gen + 1
	g, tg := other, other
	if c.found && c.h.generation == c.record.Generation {
		g = c.kernel.state.Gen
	}
	if c.found && c.h.token != "" && subtle.ConstantTimeCompare([]byte(tokenHash(c.h.token)), []byte(c.record.TokenHash)) == 1 {
		tg = c.kernel.state.Gen
	}
	return build(c.h.invalid == nil, g, tg)
}

func (c *groupLease) step(build groupEvent) bool    { return c.kernel.step(c.event(build)) }
func (c *groupLease) accepts(build groupEvent) bool { return c.kernel.accepts(c.event(build)) }

func (c *groupLease) holderError() error {
	if c.h.invalid != nil {
		return c.h.invalid
	}
	if c.found && takenOver(c.h, c.record.TokenHash, c.record.Generation) {
		return apiError(api.CodeTakenOver, "group was taken over by coordinator generation "+strconv.FormatUint(c.record.Generation, 10))
	}
	if !c.found || c.record.Status != api.ClaimActive || c.record.Generation != c.h.generation {
		return apiError(api.CodeLeaseInvalid, "coordinator lease is not current")
	}
	return apiError(api.CodeHeldByOther, "group is held by another coordinator")
}

func (c *groupLease) claimError(sameExec, sameClient bool, input api.GroupClaim, activeMessage string) error {
	valid := c.kernel.valid()
	switch {
	case sameExec && !sameClient:
		return apiError(api.CodeLeaseInvalid, "coordinator execution "+input.ExecutionID+" belongs to another client")
	case sameExec && c.record.Status == api.ClaimReleased:
		return apiError(api.CodeLeaseInvalid, "coordinator execution "+input.ExecutionID+" released its lease at generation "+strconv.FormatUint(c.record.Generation, 10)+"; a released execution cannot claim the group again")
	case sameExec && c.record.Status != api.ClaimActive:
		return apiError(api.CodeLeaseInvalid, "coordinator execution "+input.ExecutionID+" lost its lease at generation "+strconv.FormatUint(c.record.Generation, 10)+"; a lost execution cannot claim the group again")
	case sameExec:
		return c.holderError()
	case valid:
		return apiError(api.CodeLeaseActive, activeMessage)
	case c.record.Generation != input.ExpectedGeneration || c.record.Generation == ^uint64(0):
		return apiError(api.CodeLeaseInvalid, "the observed coordinator generation is not current")
	}
	return apiError(api.CodeInvalidRequest, "coordinator takeover needs an explicit decision reference")
}

func (p *project) groupClaim(previous claimRecord, found bool, client string, input api.GroupClaim, h holder, activeMessage string) (bool, error) {
	c := p.leaseOf(previous, found, h)
	sameExec, sameClient := found && previous.ExecutionID == input.ExecutionID, found && previous.ClientID == client
	claim := func(hdr bool, g, tg uint64) servergrouplease.Event {
		return servergrouplease.Claim{
			Hdr: hdr, G: g, Tg: tg, SameExec: sameExec, SameClient: sameClient,
			Expected: c.kernel.observed(input.ExpectedGeneration, previous.Generation),
			Room:     previous.Generation != ^uint64(0), Decision: strings.TrimSpace(input.Decision) != "",
		}
	}
	if !c.step(claim) {
		return false, c.claimError(sameExec, sameClient, input, activeMessage)
	}
	return sameExec, nil
}

func (p *project) groupClaimView(r claimRecord) *api.ClaimView {
	view := r.view(p.server.now())
	if _, known := groupStatuses[r.Status]; known {
		k := p.projectGroup(r, true, nil)
		view.Status = groupStatusNames[servergrouplease.Shown(k.state, k.params)]
	}
	return view
}

func (k *claimKernel) auditEvent(r claimRecord, input api.RecoveryLease) serverclaim.Event {
	return serverclaim.Audit{
		Expected: k.observed(input.ExpectedGeneration, r.Generation),
		Fresh:    r.Generation != ^uint64(0) && r.ExecutionID != input.ExecutionID,
	}
}

func (k *claimKernel) observed(named, record uint64) uint64 {
	if named == record {
		return k.state.Gen
	}
	return k.state.Gen + 1
}
