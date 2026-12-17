package web

import (
	"context"
	"net/http"
)

type routeRegistrar func(s *server, mux *http.ServeMux)

var routeRegistrars []routeRegistrar

func registerRoutes(register routeRegistrar) { routeRegistrars = append(routeRegistrars, register) }

func (s *server) requireActiveProject(ctx context.Context, name string) error {
	if matchesActiveProject(s.backend.Project(), name) {
		return nil
	}
	if pb, ok := s.backend.(projectsBackend); ok {
		resolveCtx, cancel := context.WithTimeout(ctx, readTimeout)
		_, found, err := pb.OpenReadOnlyProject(resolveCtx, name)
		cancel()
		if err == nil && found {
			return newStatusError(http.StatusForbidden, "readonly_project", "only the active project of this directory is available")
		}
	}
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	known, err := s.backend.KnownProject(ctx, name)
	switch {
	case err != nil:
		return err
	case !known:
		return newStatusError(http.StatusNotFound, "not_found", "unknown project")
	}
	return newStatusError(http.StatusForbidden, "readonly_project", "only the active project of this directory is available")
}

func (s *server) guarded(next func(http.ResponseWriter, *http.Request)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-s.ctx.Done():
			writeJSONError(w, http.StatusServiceUnavailable, "shutting_down", "kander web is stopping")
			return
		default:
		}
		next(w, r)
	}
}
