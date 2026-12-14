package server

import (
	"errors"
	"math"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/statemachine/projectbinding"
)

// Project registration, repository binding matrix, 5-category in-flight work
// blockers, fail-closed vs automatic-deferral scan boundary, explicit rebind
// CAS and uint64 revision ceiling guard, write-ahead audit crash recovery,
// bindingBroken latch, and local-binding start-order single-host restriction
// are decided by the generated kernel in internal/statemachine/projectbinding
// (formal/KanderFormal/Machines/ProjectBinding.lean). This file projects
// persisted registry and audit state into the kernel while preserving lock
// ordering (project lock before Server.mu), HTTP status codes, and api.Code*
// priorities. See docs/formal-verification.md.

func bindingKindOf(remote string) projectbinding.BindingKind {
	switch {
	case remote == "":
		return projectbinding.BindingKindUnbound
	case api.IsLocalRemote(remote):
		return projectbinding.BindingKindLocal
	default:
		return projectbinding.BindingKindOrigin
	}
}

func reqMatchOf(req, current string) projectbinding.ReqMatch {
	switch {
	case req == "":
		return projectbinding.ReqMatchAbsent
	case req == current:
		return projectbinding.ReqMatchSame
	default:
		return projectbinding.ReqMatchDifferent
	}
}

func bindingScanStatusOf(err error) projectbinding.ScanStatus {
	if err == nil {
		return projectbinding.ScanStatusClean
	}
	var incomplete *bindingScanError
	if errors.As(err, &incomplete) {
		return projectbinding.ScanStatusIncompleteInventory
	}
	return projectbinding.ScanStatusFatalError
}

func projectBindingState(remote string, rev uint64, broken bool, otherRev uint64) (projectbinding.State, uint64, projectbinding.Params) {
	projCur, projOther, maxRev := projectUint64Rev(rev, otherRev)
	st := projectbinding.State{
		Registered:  true,
		Kind:        bindingKindOf(remote),
		BindingRev:  projCur,
		Broken:      broken,
		Phase:       projectbinding.OpPhaseIdle,
		PendingKind: projectbinding.BindingKindUnbound,
		Attempt:     projectbinding.AttemptStatusNone,
		LastAction:  projectbinding.RegActionNone,
	}
	return st, projOther, projectbinding.Params{MaxRev: maxRev}
}

func (s *Server) stepBinding(st projectbinding.State, ev projectbinding.Event, params projectbinding.Params) (projectbinding.State, bool) {
	next, ok := projectbinding.Step(st, ev, params)
	if s != nil && s.bindingObserver != nil {
		s.bindingObserver(st, ev, next, ok)
	}
	return next, ok
}

func (p *project) stepBinding(st projectbinding.State, ev projectbinding.Event, params projectbinding.Params) (projectbinding.State, bool) {
	if p != nil && p.server != nil {
		return p.server.stepBinding(st, ev, params)
	}
	return projectbinding.Step(st, ev, params)
}

func (p *project) bindingIsBroken() bool {
	st, _, params := projectBindingState(p.info.Remote, p.server.bindingRevisions[p.info.ID], p.bindingBroken, 0)
	return projectbinding.IsBroken(st, params)
}

func (p *project) bindingIsBound() bool {
	st, _, params := projectBindingState(p.info.Remote, 0, false, 0)
	return projectbinding.IsBound(st, params)
}

func (p *project) bindingIsLocal() bool {
	st, _, params := projectBindingState(p.info.Remote, 0, false, 0)
	return projectbinding.IsLocal(st, params)
}

func (s *Server) decideRegisterNew(ev projectbinding.RegisterNew, req api.RegisterProject, cause error) (string, error) {
	params := projectbinding.Params{MaxRev: 1}
	next, ok := s.stepBinding(projectbinding.Initial(params), ev, params)
	if !ok {
		if cause != nil {
			return "", cause
		}
		return "", apiError(api.CodeInvalidRequest, "project registration refused")
	}
	switch next.Kind {
	case projectbinding.BindingKindOrigin:
		return req.Remote, nil
	case projectbinding.BindingKindLocal:
		return req.Local, nil
	default:
		return "", nil
	}
}

func (p *project) decideRegisterExisting(req api.RegisterProject, blockers BindingBlockers, scanErr error) (projectbinding.State, projectbinding.Params, error) {
	st, _, params := projectBindingState(p.info.Remote, 0, false, 0)
	next, ok := p.stepBinding(st, projectbinding.RegisterExisting{
		ModeLocal:       req.Mode == "local",
		ReqRemote:       reqMatchOf(req.Remote, p.info.Remote),
		ReqLocal:        reqMatchOf(req.Local, p.info.Remote),
		ScanStatus:      bindingScanStatusOf(scanErr),
		HasCards:        len(blockers.Cards) > 0,
		HasIntegrations: len(blockers.Integrations) > 0,
		HasGroupLeases:  len(blockers.GroupLeases) > 0,
		HasStartOrders:  len(blockers.StartOrders) > 0,
		HasGroups:       len(blockers.Groups) > 0,
	}, params)
	if !ok {
		switch {
		case req.Mode == "local" && req.Local == "":
			return st, params, apiError(api.CodeInvalidRequest, "invalid local repository binding or mode")
		case p.info.Remote != "":
			return st, params, bindingMismatch(p.info)
		case scanErr != nil:
			return st, params, scanErr
		case !blockers.Empty():
			return st, params, apiError(api.CodeBindingBusy, blockers.Message())
		default:
			return st, params, apiError(api.CodeInvalidRequest, "repository binding refused")
		}
	}
	return next, params, nil
}

func (p *project) decideRebindCheck(req api.ProjectBindingUpdate, blockers BindingBlockers, scanErr error) error {
	revision := p.server.bindingRevisions[p.info.ID]
	expectedMatch := req.ExpectedRemote == p.info.Remote
	bound := p.info.Remote != ""
	sameTarget := req.Remote == p.info.Remote
	room := revision != math.MaxUint64
	st, _, params := projectBindingState(p.info.Remote, revision, p.bindingBroken, 0)
	_, ok := p.stepBinding(st, projectbinding.RebindCheck{
		ClientValid:     true,
		TargetValid:     true,
		ExpectedMatch:   expectedMatch,
		SameTarget:      sameTarget,
		ScanStatus:      bindingScanStatusOf(scanErr),
		HasCards:        len(blockers.Cards) > 0,
		HasIntegrations: len(blockers.Integrations) > 0,
		HasGroupLeases:  len(blockers.GroupLeases) > 0,
		HasStartOrders:  len(blockers.StartOrders) > 0,
		HasGroups:       len(blockers.Groups) > 0,
		Room:            room,
	}, params)
	if !ok {
		switch {
		case p.bindingBroken:
			return apiError(api.CodeNotReady, "restart the server to recover the repository binding audit")
		case !expectedMatch:
			return apiError(api.CodeRevisionConflict, "the current repository binding differs from expected_remote")
		case !bound:
			return apiError(api.CodeInvalidRequest, "initialize an unbound project with ordinary registration first")
		case scanErr != nil:
			return scanErr
		case !blockers.Empty():
			return apiError(api.CodeBindingBusy, blockers.Message())
		case !room:
			return apiError(api.CodeRevisionConflict, "the repository binding revision has reached the maximum uint64 value and cannot be incremented")
		default:
			return apiError(api.CodeRevisionConflict, "repository binding check refused")
		}
	}
	return nil
}

func (p *project) decideRebindNoop(req api.ProjectBindingUpdate) error {
	st, _, params := projectBindingState(p.info.Remote, p.server.bindingRevisions[p.info.ID], p.bindingBroken, 0)
	if _, ok := p.stepBinding(st, projectbinding.RebindNoop{
		ClientValid:   true,
		TargetValid:   true,
		ExpectedMatch: req.ExpectedRemote == p.info.Remote,
	}, params); !ok {
		if p.bindingBroken {
			return apiError(api.CodeNotReady, "restart the server to recover the repository binding audit")
		}
		return apiError(api.CodeRevisionConflict, "repository binding no-op refused")
	}
	return nil
}

func (p *project) decideRebindBegin(expectedRemote, remote, clientID string) (projectbinding.State, projectbinding.Params, error) {
	revision := p.server.bindingRevisions[p.info.ID]
	room := revision != math.MaxUint64
	st, _, params := projectBindingState(p.info.Remote, revision, p.bindingBroken, 0)
	next, ok := p.stepBinding(st, projectbinding.RebindBegin{
		TargetKind:    bindingKindOf(remote),
		ClientValid:   api.ValidIdentity(clientID),
		TargetValid:   api.IsLocalRemote(remote) || api.SafeGitRemote(remote),
		ExpectedMatch: expectedRemote == p.info.Remote,
		ScanStatus:    projectbinding.ScanStatusClean,
		Room:          room,
	}, params)
	if !ok {
		switch {
		case p.bindingBroken:
			return st, params, apiError(api.CodeNotReady, "restart the server to recover the repository binding audit")
		case !room:
			return st, params, apiError(api.CodeRevisionConflict, "the repository binding revision has reached the maximum uint64 value and cannot be incremented")
		default:
			return st, params, apiError(api.CodeRevisionConflict, "repository binding write refused")
		}
	}
	return next, params, nil
}

// decideBindingAuditVoid asks RecoverOpen whether an unvoided binding audit
// record exceeds the persisted bindingRevision and must be voided on startup.
func (p *project) decideBindingAuditVoid(r bindingAudit) bool {
	st, projAttemptRev, params := projectBindingState(p.info.Remote, p.bindingRevision, false, r.Revision)
	st.Attempt = projectbinding.AttemptStatusUnapplied
	st.AttemptRev = projAttemptRev
	next, ok := p.stepBinding(st, projectbinding.RecoverOpen{}, params)
	return ok && next.Attempt == projectbinding.AttemptStatusVoided
}

func (p *project) decideBindingApplied(r bindingAudit, voided, receiptMatch bool) bool {
	currentRev := p.server.bindingRevisions[p.info.ID]
	st, projAttemptRev, params := projectBindingState(p.info.Remote, currentRev, p.bindingBroken, r.Revision)
	st.AttemptRev = projAttemptRev
	switch {
	case voided:
		st.Attempt = projectbinding.AttemptStatusVoided
	case r.Revision > 0 && r.Revision <= currentRev:
		st.Attempt = projectbinding.AttemptStatusApplied
	default:
		st.Attempt = projectbinding.AttemptStatusUnapplied
	}
	_, ok := p.stepBinding(st, projectbinding.CheckApplied{ReceiptMatch: receiptMatch}, params)
	return ok
}

func (p *project) requireBoundForStartOrder() error {
	st, _, params := projectBindingState(p.info.Remote, 0, false, 0)
	// Local bindings need the concrete host, checked by decideAllowStartHost
	// after the task and heartbeat lookup. All others can be decided now.
	if projectbinding.IsLocal(st, params) {
		return nil
	}
	if _, ok := p.stepBinding(st, projectbinding.AllowStartHost{}, params); !ok {
		return apiError(api.CodeRemoteRequired, "project "+p.info.Name+" has no Git remote; a start on another host needs one")
	}
	return nil
}

func (p *project) decideAllowStartHost(host hostRecord) error {
	clientID, _, local := api.ParseLocalRemote(p.info.Remote)
	sameHost := local && host.ClientID == clientID
	st, _, params := projectBindingState(p.info.Remote, 0, false, 0)
	if _, ok := p.stepBinding(st, projectbinding.AllowStartHost{SameHost: sameHost}, params); !ok {
		if !projectbinding.IsBound(st, params) {
			return apiError(api.CodeRemoteRequired, "project "+p.info.Name+" has no Git remote; a start on another host needs one")
		}
		return apiError(api.CodeRemoteRequired, "local project "+p.info.Name+" can start only on its bound host")
	}
	return nil
}
