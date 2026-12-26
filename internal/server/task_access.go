package server

import (
	"context"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/i18n"
)

func (s *Server) TaskAccess(ctx context.Context, projectID, task string) (api.TaskAccess, error) {
	if !s.ready.Load() {
		return api.TaskAccess{}, apiError(api.CodeNotReady, "server is recovering")
	}
	p, err := s.project(projectID)
	if err != nil {
		return api.TaskAccess{}, err
	}
	id, err := board.NormalizeTaskID(task)
	if err != nil {
		return api.TaskAccess{}, asAPIError(err)
	}
	var access board.TaskAccess
	var found bool
	err = p.readTx(ctx, func(r *board.ReadTx) error {
		var e error
		access, found, e = r.TaskAccess(id)
		return e
	})
	if err != nil {
		return api.TaskAccess{}, err
	}
	if !found {
		return api.TaskAccess{}, apiError(api.CodeNotFound, i18n.Text("en", "server.index_task_not_found"))
	}
	return api.TaskAccess{
		Submitter:    access.Submitter,
		Request:      access.Request,
		Assignee:     access.Assignee,
		DecisionMode: access.DecisionMode,
		State:        access.State,
		Revision:     access.Revision,
	}, nil
}
