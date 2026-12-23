package web

import (
	"context"
	"net/http"

	"github.com/dualface/kander/v2/api"
)

type ProjectOption struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	IsLocalCWD bool   `json:"is_local_cwd"`
}

type ReadOnlyProject interface {
	Info() ProjectInfo
	List(ctx context.Context, search string) (api.TaskList, error)
	Task(ctx context.Context, id string) (api.Task, error)
	Decisions(ctx context.Context, id string) (api.DecisionList, error)
	Document(ctx context.Context, id, path string) (api.Document, error)
	EventStream(ctx context.Context, options api.EventStreamOptions) (api.EventPage, error)
	EventHistory(ctx context.Context, options api.EventHistoryOptions) (api.EventHistoryPage, error)
}

type projectsBackend interface {
	ListProjects(ctx context.Context) []ProjectOption
	OpenReadOnlyProject(ctx context.Context, ref string) (ReadOnlyProject, bool, error)
}

type overviewEventsBackend interface {
	OverviewEventStream(ctx context.Context, options api.EventStreamOptions) (api.EventPage, error)
}

type activeProjectReader struct {
	backend Backend
}

func (a activeProjectReader) Info() ProjectInfo { return a.backend.Project() }

func (a activeProjectReader) List(ctx context.Context, search string) (api.TaskList, error) {
	return a.backend.List(ctx, search)
}

func (a activeProjectReader) Task(ctx context.Context, id string) (api.Task, error) {
	return a.backend.Task(ctx, id)
}

func (a activeProjectReader) Decisions(ctx context.Context, id string) (api.DecisionList, error) {
	return a.backend.Decisions(ctx, id)
}

func (a activeProjectReader) Document(ctx context.Context, id, path string) (api.Document, error) {
	return a.backend.Document(ctx, id, path)
}

func (a activeProjectReader) EventStream(ctx context.Context, options api.EventStreamOptions) (api.EventPage, error) {
	return a.backend.EventStream(ctx, options)
}

func (a activeProjectReader) EventHistory(ctx context.Context, options api.EventHistoryOptions) (api.EventHistoryPage, error) {
	return a.backend.EventHistory(ctx, options)
}

func matchesActiveProject(info ProjectInfo, ref string) bool {
	return ref != "" && (ref == info.Name || (info.ID != "" && ref == info.ID))
}

func (s *server) listProjects(ctx context.Context) []ProjectOption {
	info := s.backend.Project()
	fallback := []ProjectOption{{ID: info.ID, Name: info.Name, IsLocalCWD: true}}
	pb, ok := s.backend.(projectsBackend)
	if !ok {
		return fallback
	}
	listCtx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	projects := pb.ListProjects(listCtx)
	if len(projects) == 0 {
		return fallback
	}
	return projects
}

func (s *server) resolveReadProject(ctx context.Context, ref string) (ReadOnlyProject, bool, error) {
	if matchesActiveProject(s.backend.Project(), ref) {
		return activeProjectReader{backend: s.backend}, true, nil
	}
	if pb, ok := s.backend.(projectsBackend); ok {
		resolveCtx, cancel := context.WithTimeout(ctx, readTimeout)
		defer cancel()
		reader, found, err := pb.OpenReadOnlyProject(resolveCtx, ref)
		if err != nil {
			return nil, false, err
		}
		if found {
			return reader, false, nil
		}
		return nil, false, newStatusError(http.StatusNotFound, "not_found", "unknown project")
	}
	if err := s.requireActiveProject(ctx, ref); err != nil {
		return nil, false, err
	}
	return activeProjectReader{backend: s.backend}, true, nil
}

type readProjectHandler func(http.ResponseWriter, *http.Request, ReadOnlyProject, bool)

func (s *server) readProject(next readProjectHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		reader, isLocal, err := s.resolveReadProject(r.Context(), r.PathValue("project"))
		if err != nil {
			writeError(w, err)
			return
		}
		next(w, r, reader, isLocal)
	}
}
