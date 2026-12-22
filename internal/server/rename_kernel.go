package server

import (
	"errors"
	"math"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/statemachine/projectrename"
)

func renameScanStatusOf(err error) projectrename.ScanStatus {
	if err == nil {
		return projectrename.ScanStatusClean
	}
	var incomplete *bindingScanError
	if errors.As(err, &incomplete) {
		return projectrename.ScanStatusIncompleteInventory
	}
	return projectrename.ScanStatusFatalError
}

func projectRenameState(rev uint64, broken bool, otherRev uint64) (projectrename.State, uint64, projectrename.Params) {
	projCur, projOther, maxRev := projectUint64Rev(rev, otherRev)
	st := projectrename.State{
		Registered: true,
		RenameRev:  projCur,
		Broken:     broken,
		Phase:      projectrename.OpPhaseIdle,
		Attempt:    projectrename.AttemptStatusNone,
	}
	return st, projOther, projectrename.Params{MaxRev: maxRev}
}

func (s *Server) stepRename(st projectrename.State, ev projectrename.Event, params projectrename.Params) (projectrename.State, bool) {
	next, ok := projectrename.Step(st, ev, params)
	if s != nil && s.renameObserver != nil {
		s.renameObserver(st, ev, next, ok)
	}
	return next, ok
}

func (p *project) stepRename(st projectrename.State, ev projectrename.Event, params projectrename.Params) (projectrename.State, bool) {
	if p != nil && p.server != nil {
		return p.server.stepRename(st, ev, params)
	}
	return projectrename.Step(st, ev, params)
}

func (p *project) renameIsBroken() bool {
	st, _, params := projectRenameState(p.server.renameRevisions[p.info.ID], p.renameBroken, 0)
	return projectrename.IsBroken(st, params)
}

func (p *project) decideRenameCheck(req api.ProjectRename, nameConflict bool, blockers BindingBlockers, scanErr error) error {
	revision := p.server.renameRevisions[p.info.ID]
	nameValid := api.ValidProjectName(req.NewName)
	expectedMatch := req.ExpectedName == p.info.Name
	sameName := req.NewName == p.info.Name
	room := revision != math.MaxUint64
	st, _, params := projectRenameState(revision, p.renameBroken, 0)
	_, ok := p.stepRename(st, projectrename.RenameCheck{
		ClientValid:     true,
		NameValid:       nameValid,
		ExpectedMatch:   expectedMatch,
		SameName:        sameName,
		NameConflict:    nameConflict,
		ScanStatus:      renameScanStatusOf(scanErr),
		HasCards:        len(blockers.Cards) > 0,
		HasIntegrations: len(blockers.Integrations) > 0,
		HasStartOrders:  len(blockers.StartOrders) > 0,
		HasSchedules:    len(blockers.Schedules) > 0,
		Room:            room,
	}, params)
	if !ok {
		switch {
		case p.renameBroken:
			return apiError(api.CodeNotReady, "restart the server to recover the project rename audit")
		case !nameValid:
			return apiError(api.CodeInvalidRequest, "invalid project name: "+api.ProjectNameRule)
		case !expectedMatch:
			return apiError(api.CodeRevisionConflict, "the current project name differs from expected_name")
		case nameConflict:
			return apiError(api.CodeProjectExists, "project "+req.NewName+" already exists")
		case scanErr != nil:
			return scanErr
		case !blockers.Empty():
			return apiError(api.CodeBindingBusy, blockers.Message())
		case !room:
			return apiError(api.CodeRevisionConflict, "the project rename revision has reached the maximum uint64 value and cannot be incremented")
		default:
			return apiError(api.CodeRevisionConflict, "project rename check refused")
		}
	}
	return nil
}

func (p *project) decideRenameNoop(req api.ProjectRename) error {
	st, _, params := projectRenameState(p.server.renameRevisions[p.info.ID], p.renameBroken, 0)
	if _, ok := p.stepRename(st, projectrename.RenameNoop{
		ClientValid:   true,
		NameValid:     api.ValidProjectName(req.NewName),
		ExpectedMatch: req.ExpectedName == p.info.Name,
	}, params); !ok {
		if p.renameBroken {
			return apiError(api.CodeNotReady, "restart the server to recover the project rename audit")
		}
		return apiError(api.CodeRevisionConflict, "project rename no-op refused")
	}
	return nil
}

func (p *project) decideRenameBegin(expectedName, newName, clientID string, nameConflict bool) (projectrename.State, projectrename.Params, error) {
	revision := p.server.renameRevisions[p.info.ID]
	room := revision != math.MaxUint64
	st, _, params := projectRenameState(revision, p.renameBroken, 0)
	next, ok := p.stepRename(st, projectrename.RenameBegin{
		ClientValid:   api.ValidIdentity(clientID),
		NameValid:     api.ValidProjectName(newName),
		ExpectedMatch: expectedName == p.info.Name,
		NameConflict:  nameConflict,
		ScanStatus:    projectrename.ScanStatusClean,
		Room:          room,
	}, params)
	if !ok {
		switch {
		case p.renameBroken:
			return st, params, apiError(api.CodeNotReady, "restart the server to recover the project rename audit")
		case nameConflict:
			return st, params, apiError(api.CodeProjectExists, "project "+newName+" already exists")
		case !room:
			return st, params, apiError(api.CodeRevisionConflict, "the project rename revision has reached the maximum uint64 value and cannot be incremented")
		default:
			return st, params, apiError(api.CodeRevisionConflict, "project rename write refused")
		}
	}
	return next, params, nil
}

func (p *project) decideRenameAuditVoid(r renameAudit) bool {
	st, projAttemptRev, params := projectRenameState(p.renameRevision, false, r.Revision)
	st.Attempt = projectrename.AttemptStatusUnapplied
	st.AttemptRev = projAttemptRev
	next, ok := p.stepRename(st, projectrename.RecoverOpen{}, params)
	return ok && next.Attempt == projectrename.AttemptStatusVoided
}

func (p *project) decideRenameApplied(r renameAudit, voided, receiptMatch bool) bool {
	currentRev := p.server.renameRevisions[p.info.ID]
	st, projAttemptRev, params := projectRenameState(currentRev, p.renameBroken, r.Revision)
	st.AttemptRev = projAttemptRev
	switch {
	case voided:
		st.Attempt = projectrename.AttemptStatusVoided
	case r.Revision > 0 && r.Revision <= currentRev:
		st.Attempt = projectrename.AttemptStatusApplied
	default:
		st.Attempt = projectrename.AttemptStatusUnapplied
	}
	_, ok := p.stepRename(st, projectrename.CheckApplied{ReceiptMatch: receiptMatch}, params)
	return ok
}
