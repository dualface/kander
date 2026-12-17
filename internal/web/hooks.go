package web

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/dualface/kander/v2/internal/hooks"
)

func init() { registerRoutes(registerHooks) }

func registerHooks(s *server, mux *http.ServeMux) {
	mux.HandleFunc("GET /api/hooks", s.guarded(s.handleHooksList))
	mux.HandleFunc("GET /api/hooks/deliveries", s.guarded(s.handleHookDeliveries))
	mux.HandleFunc("POST /api/hooks/retry", s.guarded(s.handleHookRetry))
	mux.HandleFunc("POST /api/hooks/reload", s.guarded(s.handleHookReload))
	mux.HandleFunc("GET /api/hooks/{scope}/{name}", s.guarded(s.handleHookGet))
	mux.HandleFunc("PUT /api/hooks/{scope}/{name}", s.guarded(s.handleHookPut))
	mux.HandleFunc("DELETE /api/hooks/{scope}/{name}", s.guarded(s.handleHookDelete))
	mux.HandleFunc("POST /api/hooks/{scope}/{name}/test", s.guarded(s.handleHookTest))
}

func writeHookError(w http.ResponseWriter, err error) {
	var validation *hookValidationError
	if errors.As(err, &validation) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": map[string]any{
			"code": "invalid_definition", "message": validation.Error(), "details": validation.problems,
		}})
		return
	}
	status, code, message := classify(err)
	writeJSONError(w, status, code, (&hookScrubber{}).text(message))
}

func (s *server) hookManagerFor(r *http.Request) (*hookManager, context.Context, context.CancelFunc, error) {
	backend, ok := s.backend.(hooksBackend)
	if !ok {
		return nil, nil, nil, newStatusError(http.StatusNotImplemented, "not_available", "hook management is not available")
	}
	manager := backend.Hooks()
	if manager == nil {
		return nil, nil, nil, newStatusError(http.StatusNotImplemented, "not_available", "hook management is not available")
	}
	ctx, cancel := context.WithTimeout(r.Context(), hookOpTimeout)
	return manager, ctx, cancel, nil
}

func hookScopeParam(value string, allowAll bool) (string, error) {
	switch value {
	case hookScopeWorker, hookScopeServer:
		return value, nil
	case hookScopeAll:
		if allowAll {
			return value, nil
		}
	}
	return "", newStatusError(http.StatusBadRequest, "invalid_scope", "scope must be worker or server")
}

func hookPathParams(r *http.Request) (scope, name string, err error) {
	scope, err = hookScopeParam(r.PathValue("scope"), false)
	if err != nil {
		return "", "", err
	}
	name = r.PathValue("name")
	if !hooks.ValidHookName(name) {
		return "", "", newStatusError(http.StatusBadRequest, "invalid_name", "hook names must match ^[a-z][a-z0-9_-]{0,63}$")
	}
	return scope, name, nil
}

func (s *server) handleHooksList(w http.ResponseWriter, r *http.Request) {
	value := r.URL.Query().Get("scope")
	if value == "" {
		value = hookScopeAll
	}
	scope, err := hookScopeParam(value, true)
	if err != nil {
		writeHookError(w, err)
		return
	}
	manager, ctx, cancel, err := s.hookManagerFor(r)
	if err != nil {
		writeHookError(w, err)
		return
	}
	defer cancel()
	out, err := manager.list(ctx, scope)
	if err != nil {
		writeHookError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *server) handleHookGet(w http.ResponseWriter, r *http.Request) {
	scope, name, err := hookPathParams(r)
	if err != nil {
		writeHookError(w, err)
		return
	}
	manager, ctx, cancel, err := s.hookManagerFor(r)
	if err != nil {
		writeHookError(w, err)
		return
	}
	defer cancel()
	target, err := manager.target(ctx, scope)
	if err != nil {
		writeHookError(w, err)
		return
	}
	detail, err := manager.detailOf(ctx, target, name)
	if err != nil {
		writeHookError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, detail)
}

type hookPutBody struct {
	Definition json.RawMessage `json:"definition"`
}

func (s *server) handleHookPut(w http.ResponseWriter, r *http.Request) {
	scope, name, err := hookPathParams(r)
	if err != nil {
		writeHookError(w, err)
		return
	}
	var body hookPutBody
	if err := decodeBody(r, &body); err != nil {
		writeHookError(w, err)
		return
	}
	manager, ctx, cancel, err := s.hookManagerFor(r)
	if err != nil {
		writeHookError(w, err)
		return
	}
	defer cancel()
	result, err := manager.put(ctx, scope, name, body.Definition)
	if err != nil {
		writeHookError(w, err)
		return
	}
	status := http.StatusOK
	if result.Created {
		status = http.StatusCreated
	}
	writeJSON(w, status, result)
}

func (s *server) handleHookDelete(w http.ResponseWriter, r *http.Request) {
	scope, name, err := hookPathParams(r)
	if err != nil {
		writeHookError(w, err)
		return
	}
	manager, ctx, cancel, err := s.hookManagerFor(r)
	if err != nil {
		writeHookError(w, err)
		return
	}
	defer cancel()
	result, err := manager.remove(ctx, scope, name)
	if err != nil {
		writeHookError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (s *server) handleHookTest(w http.ResponseWriter, r *http.Request) {
	scope, name, err := hookPathParams(r)
	if err != nil {
		writeHookError(w, err)
		return
	}
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		writeHookError(w, newStatusError(http.StatusBadRequest, "invalid_request", "the request body could not be read"))
		return
	}
	manager, ctx, cancel, err := s.hookManagerFor(r)
	if err != nil {
		writeHookError(w, err)
		return
	}
	defer cancel()
	result, err := manager.dryRun(ctx, scope, name, raw)
	if err != nil {
		writeHookError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (s *server) handleHookDeliveries(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	value := query.Get("scope")
	if value == "" {
		value = hookScopeAll
	}
	scope, err := hookScopeParam(value, true)
	if err != nil {
		writeHookError(w, err)
		return
	}
	q := hookDeliveryQuery{Scope: scope, HookName: query.Get("hook"), Status: query.Get("status"), Limit: hooks.DefaultDeliveryListLimit}
	if q.HookName != "" && !hooks.ValidHookName(q.HookName) {
		writeHookError(w, newStatusError(http.StatusBadRequest, "invalid_name", "hook is not a valid hook name"))
		return
	}
	switch q.Status {
	case "", hooks.DeliveryStatusPending, hooks.DeliveryStatusRunning, hooks.DeliveryStatusRetryWait, hooks.DeliveryStatusSucceeded, hooks.DeliveryStatusDead:
	default:
		writeHookError(w, newStatusError(http.StatusBadRequest, "invalid_request", "status must be pending, running, retry_wait, succeeded or dead"))
		return
	}
	if raw := strings.TrimSpace(query.Get("limit")); raw != "" {
		limit, err := strconv.Atoi(raw)
		if err != nil || limit < 1 || limit > hooks.MaxDeliveryListLimit {
			writeHookError(w, newStatusError(http.StatusBadRequest, "invalid_request", "limit must be between 1 and "+strconv.Itoa(hooks.MaxDeliveryListLimit)))
			return
		}
		q.Limit = limit
	}
	manager, ctx, cancel, err := s.hookManagerFor(r)
	if err != nil {
		writeHookError(w, err)
		return
	}
	defer cancel()
	out, err := manager.deliveries(ctx, q)
	if err != nil {
		writeHookError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *server) handleHookRetry(w http.ResponseWriter, r *http.Request) {
	var in hookRetryInput
	if err := decodeBody(r, &in); err != nil {
		writeHookError(w, err)
		return
	}
	if err := in.validate(); err != nil {
		writeHookError(w, err)
		return
	}
	manager, ctx, cancel, err := s.hookManagerFor(r)
	if err != nil {
		writeHookError(w, err)
		return
	}
	defer cancel()
	out, err := manager.retry(ctx, in)
	if err != nil {
		writeHookError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

type hookReloadInput struct {
	Scope string `json:"scope"`
}

func (s *server) handleHookReload(w http.ResponseWriter, r *http.Request) {
	var in hookReloadInput
	if err := decodeBody(r, &in); err != nil {
		writeHookError(w, err)
		return
	}
	scope, err := hookScopeParam(in.Scope, false)
	if err != nil {
		writeHookError(w, err)
		return
	}
	manager, ctx, cancel, err := s.hookManagerFor(r)
	if err != nil {
		writeHookError(w, err)
		return
	}
	defer cancel()
	out, err := manager.reload(ctx, scope)
	if err != nil {
		writeHookError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}
