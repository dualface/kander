package server

import (
	"errors"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/statemachine/projectbinding"
)

var errRegisterTargetChanged = errors.New("project name changed before repository binding")

func (s *Server) bindRepository(p *project, req api.RegisterProject, meta ...registerMeta) (api.Project, bool, error) {
	p.bindingFault("before-lock")
	if err := p.lockBoard(); err != nil {
		return api.Project{}, false, err
	}
	defer p.unlockBoard()
	s.mu.Lock()
	stillOwned := s.byName[req.Name] == p.info.ID
	s.mu.Unlock()
	if !stillOwned {
		return api.Project{}, false, errRegisterTargetChanged
	}
	var blockers BindingBlockers
	var scanErr error
	if !p.bindingIsBound() && (req.Mode == "local" || req.Remote == "") && req.Local != "" {
		p.bindingFault("local-scan")
		blockers, scanErr = p.bindingBlockers()
	}
	next, params, err := p.decideRegisterExisting(req, blockers, scanErr)
	if err != nil {
		return api.Project{}, false, err
	}
	var binding string
	switch next.LastAction {
	case projectbinding.RegActionBindOrigin:
		binding = req.Remote
	case projectbinding.RegActionBindLocal:
		binding = req.Local
	default:
		return p.view(), false, nil
	}
	pendingKey, err := p.stageFirstBindEvent(meta, p.bindingRevision, binding)
	if err != nil {
		return api.Project{}, false, err
	}
	_, err = s.publishBinding(p, next, params, binding)
	if err != nil {
		p.discardPendingControlEvent(pendingKey)
		return api.Project{}, false, err
	}
	p.committedBound.Store(true)
	p.drainPendingControlEvents(false)
	s.log.Info("project repository bound", "project", p.info.ID, "name", p.info.Name)
	return p.view(), false, nil
}

func (s *Server) publishBinding(p *project, st projectbinding.State, params projectbinding.Params, binding string) (uint64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p.bindingFault("local-write")
	if _, ok := p.stepBinding(st, projectbinding.CommitFirstBind{Closing: s.closing.Load()}, params); !ok {
		p.stepBinding(st, projectbinding.RollbackFirstBind{}, params)
		return 0, closingError()
	}
	p.info.Remote = binding
	if err := s.writeRegistry(); err != nil {
		p.info.Remote = ""
		p.stepBinding(st, projectbinding.RollbackFirstBind{}, params)
		return 0, err
	}
	return s.bindingRevisions[p.info.ID], nil
}

func bindingMismatch(info api.Project) error {
	kind := "origin"
	if api.IsLocalRemote(info.Remote) {
		kind = "local"
	}
	return apiError(api.CodeProjectMismatch, "project "+info.Name+" has a different "+kind+" repository binding")
}
