package server

import (
	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/statemachine/projectbinding"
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
func (s *Server) bindRepository(p *project, req api.RegisterProject, meta ...registerMeta) (api.Project, bool, error) {
	if err := p.lockBoard(); err != nil {
		return api.Project{}, false, err
	}
	defer p.unlockBoard()
	var blockers BindingBlockers
	var scanErr error
	if !p.bindingIsBound() && (req.Mode == "local" || req.Remote == "") && req.Local != "" {
		p.bindingFault("local-scan")
		blockers, scanErr = p.bindingBlockers()
		if scanErr != nil && isPendingBoardTransaction(scanErr) {
			// Registration has no projectRoute wrapper. The locked
			// scan already found a prepared record, so let unlockBoard
			// start recovery just as after a failed publication.
			p.invalidateIndex(scanErr)
		}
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
	pendingRel, err := p.stageFirstBindEvent(meta, p.bindingRevision, binding)
	if err != nil {
		return api.Project{}, false, err
	}
	_, err = s.publishBinding(p, next, params, binding)
	if err != nil {
		p.discardPendingControlEvent(pendingRel)
		return api.Project{}, false, err
	}
	p.committedBound.Store(true)
	p.drainPendingControlEvents(false)
	s.log.Info("project repository bound", "project", p.info.ID, "name", p.info.Name)
	return p.view(), false, nil
}

// publishBinding records the first binding of p in the registry. The caller
// holds the project lock. A shutdown that began during the scan refuses the
// write, as register refuses a registration that arrives after it.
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
