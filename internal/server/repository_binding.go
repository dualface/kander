package server

import (
	"errors"

	"github.com/dualface/kander/v2/api"
)

// bindRepository serializes binding decisions with all project work. The project
// lock precedes Server.mu so registration cannot deadlock with board writes.
func (s *Server) bindRepository(p *project, req api.RegisterProject) (api.Project, bool, error) {
	if err := p.lockBoard(); err != nil {
		return api.Project{}, false, err
	}
	defer p.unlockBoard()
	s.mu.Lock()
	defer s.mu.Unlock()
	current := p.info.Remote
	switch {
	case api.IsLocalRemote(current):
		if req.Local != "" && req.Local != current {
			return api.Project{}, false, bindingMismatch(p.info)
		}
		return p.view(), false, nil
	case current != "":
		if req.Mode == "local" || req.Remote != "" && req.Remote != current {
			return api.Project{}, false, bindingMismatch(p.info)
		}
		return p.view(), false, nil
	}
	binding := req.Remote
	if req.Mode == "local" || binding == "" {
		binding = req.Local
		if binding != "" {
			blockers, err := p.bindingBlockers()
			if err != nil {
				var incomplete *bindingScanError
				if req.Mode == "" && errors.As(err, &incomplete) {
					return p.view(), false, nil
				}
				return api.Project{}, false, err
			}
			if !blockers.Empty() {
				if req.Mode == "local" {
					return api.Project{}, false, apiError(api.CodeBindingBusy, blockers.Message())
				}
				return p.view(), false, nil
			}
		}
	}
	if binding == "" {
		return p.view(), false, nil
	}
	p.info.Remote = binding
	if err := s.writeRegistry(); err != nil {
		p.info.Remote = ""
		return api.Project{}, false, err
	}
	s.log.Info("project repository bound", "project", p.info.ID, "name", p.info.Name)
	return p.view(), false, nil
}

func bindingMismatch(info api.Project) error {
	kind := "origin"
	if api.IsLocalRemote(info.Remote) {
		kind = "local"
	}
	return apiError(api.CodeProjectMismatch, "project "+info.Name+" has a different "+kind+" repository binding")
}
