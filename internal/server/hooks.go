package server

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
)

type Hooks struct {
	Authorize           func(context.Context, Request) error
	AuthorizeAssignment func(context.Context, Assignment) error
	Attribution         func(context.Context) (string, bool)
}

type Request struct {
	Pattern   string
	Method    string
	Project   string
	ProjectID string
	Task      string
	Group     string
}

type Assignment struct {
	Request  Request
	Assignee string
}

var ErrAssigneeRejected = errors.New("assignee rejected by the embedding host")

const requestForbidden = "request forbidden by the embedding host"

type requestScopeKey struct{}

func (s *Server) authorize(r *http.Request) (Request, *api.Error) {
	if s.hooks.Authorize == nil {
		return Request{}, nil
	}
	req := s.requestScope(r)
	if err := s.hooks.Authorize(r.Context(), req); err != nil {
		return req, apiError(api.CodeForbidden, requestForbidden)
	}
	return req, nil
}

func (s *Server) requestScope(r *http.Request) Request {
	req := Request{
		Pattern: r.Pattern, Method: r.Method, ProjectID: matchedValue(r, "project"),
		Task: matchedValue(r, "task"), Group: matchedValue(r, "group"),
	}
	if r.Pattern == http.MethodPost+" "+api.ImportUploadRoute {
		if name := r.PathValue("name"); api.ValidProjectName(name) {
			req.Project = name
			s.mu.Lock()
			if id, ok := s.byName[name]; ok {
				req.ProjectID = id
			} else if id, ok := s.unopenedByName[name]; ok {
				req.ProjectID = id
			}
			s.mu.Unlock()
		}
		return req
	}
	if req.ProjectID != "" {
		s.mu.Lock()
		if p := s.projects[req.ProjectID]; p != nil {
			req.Project = p.info.Name
		} else if u := s.unopened[req.ProjectID]; u != nil {
			req.Project = u.info.Name
		}
		s.mu.Unlock()
	}
	return req
}

func (s *Server) authorizeAssignment(r *http.Request, assignee string) *api.Error {
	hook := s.hooks.AuthorizeAssignment
	if hook == nil {
		return nil
	}
	value, err := board.NormalizeAssignee(assignee)
	if err != nil {
		return nil
	}
	req, ok := r.Context().Value(requestScopeKey{}).(Request)
	if !ok {
		req = s.requestScope(r)
	}
	if err := hook(r.Context(), Assignment{Request: req, Assignee: value}); err != nil {
		if errors.Is(err, ErrAssigneeRejected) {
			return apiError(api.CodeInvalidRequest, ErrAssigneeRejected.Error())
		}
		return apiError(api.CodeForbidden, requestForbidden)
	}
	return nil
}

func matchedValue(r *http.Request, name string) string {
	if strings.Contains(r.Pattern, "/{"+name+"}") {
		return r.PathValue(name)
	}
	return ""
}

func authorizedUploadScope(meta []registerMeta) (Request, bool) {
	if len(meta) == 0 || meta[0].ctx == nil {
		return Request{}, false
	}
	scope, ok := meta[0].ctx.Value(requestScopeKey{}).(Request)
	if !ok || scope.Pattern != http.MethodPost+" "+api.ImportUploadRoute {
		return Request{}, false
	}
	return scope, true
}

func (s *Server) checkAuthorizedUploadTargetLocked(name string, meta []registerMeta) error {
	scope, ok := authorizedUploadScope(meta)
	if !ok {
		return nil
	}
	if scope.Project != name {
		return apiError(api.CodeForbidden, requestForbidden)
	}
	existingID, exists := s.byName[name]
	if !exists {
		existingID, exists = s.unopenedByName[name]
	}
	if scope.ProjectID == "" {
		if exists {
			return apiError(api.CodeForbidden, requestForbidden)
		}
		return nil
	}
	if !exists || existingID != scope.ProjectID {
		return apiError(api.CodeForbidden, requestForbidden)
	}
	return nil
}

type attributionKey struct{}

type callerAttribution struct {
	value string
	found bool
}

func (s *Server) withAttribution(r *http.Request) *http.Request {
	if s.hooks.Attribution == nil {
		return r
	}
	value, found := s.hooks.Attribution(r.Context())
	return r.WithContext(context.WithValue(r.Context(), attributionKey{}, callerAttribution{value: value, found: found}))
}

func attribution(r *http.Request, clientValue string) (string, error) {
	caller, hooked := r.Context().Value(attributionKey{}).(callerAttribution)
	switch {
	case !hooked:
		return clientValue, nil
	case caller.found:
		return caller.value, nil
	default:
		return "", apiError(api.CodeAttributionRequired, "caller attribution is required")
	}
}
