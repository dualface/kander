package server

import (
	"errors"

	"github.com/dualface/kander/v2/api"
)

// bindRepository serializes binding decisions with all project work. It holds
// the project lock throughout and takes Server.mu only to publish a binding, so
// the in-flight work scan never stalls the routes of other projects. Reading
// p.info under the project lock alone is safe and stays current until the
// write: every writer of p.info.Remote (this function and writeBinding) holds
// the project lock. The write, writeRegistry, and the rollback still run under
// Server.mu, which readers holding only Server.mu (projectInfos, projectByName,
// writeRegistry of other projects) rely on. The project lock precedes
// Server.mu, as in rebind, so registration cannot deadlock with board writes.
func (s *Server) bindRepository(p *project, req api.RegisterProject) (api.Project, bool, error) {
	if err := p.lockBoard(); err != nil {
		return api.Project{}, false, err
	}
	defer p.unlockBoard()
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
			p.bindingFault("local-scan")
			blockers, err := p.bindingBlockers()
			if err != nil {
				// Registration has no projectRoute wrapper. The locked
				// scan already found a prepared record, so let unlockBoard
				// start recovery just as after a failed publication.
				if isPendingBoardTransaction(err) {
					p.invalidateIndex(err)
				}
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
	if err := s.publishBinding(p, binding); err != nil {
		return api.Project{}, false, err
	}
	s.log.Info("project repository bound", "project", p.info.ID, "name", p.info.Name)
	return p.view(), false, nil
}

// publishBinding records the first binding of p in the registry. The caller
// holds the project lock. A shutdown that began during the scan refuses the
// write, as register refuses a registration that arrives after it.
func (s *Server) publishBinding(p *project, binding string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	p.bindingFault("local-write")
	if s.closing.Load() {
		return closingError()
	}
	p.info.Remote = binding
	if err := s.writeRegistry(); err != nil {
		p.info.Remote = ""
		return err
	}
	return nil
}

func bindingMismatch(info api.Project) error {
	kind := "origin"
	if api.IsLocalRemote(info.Remote) {
		kind = "local"
	}
	return apiError(api.CodeProjectMismatch, "project "+info.Name+" has a different "+kind+" repository binding")
}
