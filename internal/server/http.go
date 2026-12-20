package server

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/i18n"
)

const maxBody = 32 << 20

const maxWait = 60 * time.Second

func (s *Server) Handler() http.Handler {
	return s.wrapHandler(s.routes().handler())
}

type envelopeWriter struct {
	w           http.ResponseWriter
	matched     bool
	wroteHeader bool
	muxStatus   int
	muxHeaders  http.Header
}

func newEnvelopeWriter(w http.ResponseWriter) *envelopeWriter {
	return &envelopeWriter{w: w, muxHeaders: make(http.Header)}
}

func (e *envelopeWriter) Header() http.Header {
	if !e.matched {
		return e.muxHeaders
	}
	return e.w.Header()
}

func (e *envelopeWriter) WriteHeader(code int) {
	if !e.matched {
		if e.muxStatus == 0 {
			e.muxStatus = code
		}
		return
	}
	if code >= 100 && code <= 199 && code != http.StatusSwitchingProtocols {
		e.w.WriteHeader(code)
		return
	}
	if !e.wroteHeader {
		e.wroteHeader = true
		e.w.WriteHeader(code)
	}
}

func (e *envelopeWriter) Write(b []byte) (int, error) {
	if !e.matched {
		if e.muxStatus == 0 {
			e.muxStatus = http.StatusOK
		}
		return len(b), nil
	}
	e.wroteHeader = true
	return e.w.Write(b)
}

func (e *envelopeWriter) Flush() {
	if !e.matched {
		return
	}
	e.wroteHeader = true
	if f, ok := e.w.(http.Flusher); ok {
		f.Flush()
	}
}

func (e *envelopeWriter) Unwrap() http.ResponseWriter {
	return e.w
}

func (s *Server) wrapHandler(mux http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.activateServing()
		started := time.Now()
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set(api.HeaderProtocol, strconv.Itoa(api.ProtocolVersion))
		ew := newEnvelopeWriter(w)
		defer func() {
			if rec := recover(); rec != nil {
				if rec == http.ErrAbortHandler {
					panic(rec)
				}
				if s.log != nil {
					s.log.Error("request panic", "method", r.Method, "path", r.URL.Path, "panic", rec)
				}
				if !ew.wroteHeader {
					w.Header().Set(api.HeaderProtocol, strconv.Itoa(api.ProtocolVersion))
					writeJSONResponse(w, http.StatusInternalServerError, api.Error{Code: api.CodeInternal, Message: "internal server error"})
					s.logRequest(r, slog.LevelInfo, http.StatusInternalServerError, time.Since(started))
				}
			}
		}()
		mux.ServeHTTP(ew, r)
		if !ew.matched && !ew.wroteHeader {
			status := ew.muxStatus
			var body api.Error
			switch status {
			case http.StatusMethodNotAllowed:
				for _, v := range ew.muxHeaders.Values("Allow") {
					w.Header().Add("Allow", v)
				}
				body = api.Error{Code: api.CodeMethodNotAllowed, Message: "method not allowed"}
			case http.StatusMovedPermanently, http.StatusTemporaryRedirect:
				for _, v := range ew.muxHeaders.Values("Location") {
					w.Header().Add("Location", v)
				}
				body = api.Error{Code: api.CodeInvalidRequest, Message: "redirect to canonical path"}
			case http.StatusBadRequest:
				body = api.Error{Code: api.CodeInvalidRequest, Message: "invalid request path"}
			default:
				status = http.StatusNotFound
				body = api.Error{Code: api.CodeRouteNotFound, Message: "route not found"}
			}
			writeJSONResponse(w, status, body)
			s.logRequest(r, slog.LevelInfo, status, time.Since(started))
		}
	})
}

func (s *Server) logRequest(r *http.Request, level slog.Level, status int, elapsed time.Duration) {
	if s.log == nil {
		return
	}
	s.log.Log(r.Context(), level, "request", "method", r.Method, "path", r.URL.Path, "status", status,
		"client", r.Header.Get(api.HeaderClientID), "group", r.PathValue("group"), "operation", r.Header.Get(api.HeaderOperationID),
		"generation", r.Header.Get(api.HeaderClaimGen), "duration_ms", elapsed.Milliseconds())
}

type route struct {
	pattern    string
	handler    http.HandlerFunc
	authorized bool
}

type routeTable []route

func (t *routeTable) HandleFunc(pattern string, handler http.HandlerFunc) {
	*t = append(*t, route{pattern: pattern, handler: handler, authorized: true})
}

func (t *routeTable) probe(pattern string, handler http.HandlerFunc) {
	*t = append(*t, route{pattern: pattern, handler: handler})
}

func (t routeTable) handler() http.Handler {
	mux := http.NewServeMux()
	for _, route := range t {
		mux.HandleFunc(route.pattern, func(w http.ResponseWriter, r *http.Request) {
			if ew, ok := w.(*envelopeWriter); ok {
				ew.matched = true
			}
			route.handler(w, r)
		})
	}
	return mux
}

func (s *Server) routes() routeTable {
	var table routeTable
	s.registerRoutes(&table)
	return table
}

type Route struct {
	Pattern    string
	Authorized bool
}

func Routes() []Route {
	table := (&Server{}).routes()
	routes := make([]Route, 0, len(table))
	for _, r := range table {
		routes = append(routes, Route{Pattern: r.pattern, Authorized: r.authorized})
	}
	return routes
}

func (s *Server) registerRoutes(mux *routeTable) {
	s.adminRoutes(mux)
	mux.HandleFunc("POST "+api.ImportUploadRoute, s.domainWithBodyLimit(s.upload.wireBytes(), s.importUploadRoute))
	mux.probe("GET /api/v1/health", func(w http.ResponseWriter, r *http.Request) {
		writeJSONResponse(w, http.StatusOK, api.Health{Status: "alive", Ready: s.ready.Load()})
	})
	mux.probe("GET /api/v1/ready", func(w http.ResponseWriter, r *http.Request) {
		if !s.ready.Load() {
			writeJSONResponse(w, http.StatusServiceUnavailable, api.Health{Status: "starting"})
			return
		}
		writeJSONResponse(w, http.StatusOK, api.Health{Status: "ready", Ready: true})
	})
	mux.probe("GET /api/v1/version", func(w http.ResponseWriter, r *http.Request) {
		writeJSONResponse(w, http.StatusOK, api.VersionInfo{Protocol: api.ProtocolVersion, MinProtocol: s.minimumProtocol(), ServerVersion: s.version})
	})
	mux.HandleFunc("GET /api/v1/projects", s.domain(func(r *http.Request) outcome {
		q, queryErr := parseQueryValues(r.URL.RawQuery)
		if queryErr != nil {
			return outcome{err: queryErr}
		}
		if !q.Has("name") {
			return outcome{status: http.StatusOK, body: api.ProjectList{Projects: s.listProjects()}}
		}
		name, paramErr := singleQueryParam(q, "name")
		if paramErr != nil {
			return outcome{err: paramErr}
		}
		info, err := s.projectByName(name)
		if err != nil {
			return outcome{err: err}
		}
		return outcome{status: http.StatusOK, body: info}
	}))
	mux.HandleFunc("POST /api/v1/projects", s.domain(func(r *http.Request) outcome {
		var req api.RegisterProject
		if err := decode(r, &req); err != nil {
			return outcome{err: err}
		}
		info, created, err := s.register(req, registerMeta{ctx: r.Context(), clientID: validClientID(r.Header.Get(api.HeaderClientID))})
		if err != nil {
			return outcome{err: err}
		}
		if created {
			return outcome{status: http.StatusCreated, body: info}
		}
		return outcome{status: http.StatusOK, body: info}
	}))

	s.projectRoute(mux, "GET /api/v1/projects/{project}", func(p *project, _ *http.Request) outcome {
		s.mu.Lock()
		defer s.mu.Unlock()
		return outcome{status: http.StatusOK, body: p.view()}
	})
	s.policyRoutes(mux)
	s.bindingRoutes(mux)
	const task = "/api/v1/projects/{project}/tasks/{task}"
	s.projectRoute(mux, taskListRoute, func(p *project, r *http.Request) outcome {
		query, err := parseTaskList(r.URL.RawQuery)
		if err != nil {
			return outcome{err: err}
		}
		list, err := p.list(r.Context(), query)
		if err == nil && peerProtocolOf(r) < api.FinishProtocolVersion {
			for _, task := range list.Tasks {
				if err := requireFlowPeer(task.Flow); err != nil {
					return outcome{err: err}
				}
			}
		}
		return result(http.StatusOK, list, err)
	})
	s.projectRoute(mux, "POST /api/v1/projects/{project}/tasks", func(p *project, r *http.Request) outcome {
		req, err := decodeNewTask(r)
		if err != nil {
			return outcome{err: err}
		}
		submitter, err := attribution(r, req.Submitter)
		if err != nil {
			return outcome{err: err}
		}
		peer, _ := strconv.Atoi(r.Header.Get(api.HeaderProtocol))
		return p.newTask(scopeOf(r), req, submitter, peer)
	})
	s.projectRoute(mux, "GET "+task, func(p *project, r *http.Request) outcome {
		t, err := p.show(r.PathValue("task"))
		return result(http.StatusOK, t, err)
	})
	s.projectRoute(mux, "GET "+task+"/documents/{path...}", func(p *project, r *http.Request) outcome {
		d, err := p.document(r.PathValue("task"), r.PathValue("path"))
		return result(http.StatusOK, d, err)
	})
	s.projectRoute(mux, "PUT "+task+"/documents/{path...}", func(p *project, r *http.Request) outcome {
		var doc api.Document
		if err := decode(r, &doc); err != nil {
			return outcome{err: err}
		}
		if !checkPutDocumentHTTPGuard(doc.Path == r.PathValue("path"), true) {
			return outcome{err: apiError(api.CodeInvalidRequest, "document path does not match the URL")}
		}
		if err := p.requireHandoffPeerForSpec(r, doc); err != nil {
			return outcome{err: err}
		}
		return p.putDocument(scopeOf(r), r.PathValue("task"), doc, holderOf(r))
	})
	s.projectRoute(mux, "POST "+task+"/move", func(p *project, r *http.Request) outcome {
		var req api.Move
		if err := decode(r, &req); err != nil {
			return outcome{err: err}
		}
		return p.move(scopeOf(r), r.PathValue("task"), req, holderOf(r))
	})
	s.projectRoute(mux, "POST "+task+"/confirm", confirmRequest)
	s.projectRoute(mux, "POST "+task+"/assignee", func(p *project, r *http.Request) outcome {
		var req api.Assign
		if err := decode(r, &req); err != nil {
			return outcome{err: err}
		}
		if authErr := s.authorizeAssignment(r, req.Assignee); !checkAssignHTTPGuard(true, authErr == nil) {
			return outcome{err: authErr}
		}
		return p.assign(scopeOf(r), r.PathValue("task"), req)
	})
	s.registerDecisionRoutes(mux, task)
	s.registerResidualRoutes(mux, task)
	s.projectRoute(mux, "POST "+task+"/claim", func(p *project, r *http.Request) outcome {
		var req api.ClaimRequest
		if err := decode(r, &req); err != nil {
			return outcome{err: err}
		}
		return p.claim(scopeOf(r), r.PathValue("task"), req)
	})
	s.projectRoute(mux, "POST "+task+"/takeover", func(p *project, r *http.Request) outcome {
		var req api.ClaimRequest
		if err := decode(r, &req); err != nil {
			return outcome{err: err}
		}
		return p.takeover(scopeOf(r), r.PathValue("task"), req, holderOf(r))
	})
	s.projectRoute(mux, "POST "+task+"/reclaim", func(p *project, r *http.Request) outcome {
		var req api.ClaimRequest
		if err := decode(r, &req); err != nil {
			return outcome{err: err}
		}
		return p.reclaim(scopeOf(r), r.PathValue("task"), req)
	})
	s.projectRoute(mux, "GET "+task+"/execution/record", func(p *project, r *http.Request) outcome {
		var record board.ExecutionRecord
		err := p.readTx(r.Context(), func(rd *board.ReadTx) error {
			var e error
			record, _, e = rd.CurrentExecutionFull(r.PathValue("task"))
			return e
		})
		return result(http.StatusOK, record, err)
	})
	s.projectRoute(mux, "GET "+task+"/execution", func(p *project, r *http.Request) outcome {
		value, err := p.executionState(r.PathValue("task"), holderOf(r))
		return result(http.StatusOK, value, err)
	})
	s.projectRoute(mux, "POST "+task+"/execution", func(p *project, r *http.Request) outcome {
		var req api.ExecutionUpdate
		if err := decode(r, &req); err != nil {
			return outcome{err: err}
		}
		return p.execution(scopeOf(r), r.PathValue("task"), req, holderOf(r))
	})
	s.projectRoute(mux, "POST "+task+"/renew", func(p *project, r *http.Request) outcome {
		renewal, err := p.renew(r.PathValue("task"), holderOf(r))
		return result(http.StatusOK, renewal, err)
	})
	s.projectRoute(mux, "GET "+task+"/requests", func(p *project, r *http.Request) outcome {
		list, err := p.requests(r.PathValue("task"))
		return result(http.StatusOK, list, err)
	})
	s.projectRoute(mux, "POST "+task+"/requests", func(p *project, r *http.Request) outcome {
		var req api.NewCollabRequest
		if err := decode(r, &req); err != nil {
			return outcome{err: err}
		}
		if s.groupsRetired && (req.Dispatch != nil || req.Kind == api.RequestWrapUp) {
			return outcome{err: retiredOperation()}
		}
		return p.createRequest(scopeOf(r), r.PathValue("task"), req)
	})
	s.projectRoute(mux, "POST "+task+"/requests/{request}/answer", func(p *project, r *http.Request) outcome {
		var req api.CollabAnswer
		if err := decode(r, &req); err != nil {
			return outcome{err: err}
		}
		return p.answerRequest(scopeOf(r), r.PathValue("task"), r.PathValue("request"), req, holderOf(r))
	})
	s.projectRoute(mux, projectEvents, s.projectEventsRoute)
	s.projectRoute(mux, projectEventsHistory, s.projectEventsHistoryRoute)
	mux.HandleFunc(allEvents, s.domain(s.allEventsRoute))
	mux.HandleFunc(allEventsHistory, s.domain(s.allEventsHistoryRoute))
	s.reviewRoutes(mux)
	s.reviewActionRoutes(mux)
	s.reviewRuntimeRoutes(mux)
	s.observationRoutes(mux)
	s.snapshotRoutes(mux)
	s.groupRoutes(mux)
	s.dispatchRoutes(mux)
	s.deliveryRoutes(mux)
	s.integrationRoutes(mux)
	s.taskIntegrationRoutes(mux)
	s.evidenceCleanupRoutes(mux)
	s.issueRoutes(mux)
	s.issueResultRoutes(mux)
	s.publicationRoutes(mux)
	s.hostRoutes(mux)
	s.startOrderRoutes(mux)
	s.handoffRoutes(mux)
}

func result(status int, body any, err error) outcome {
	if err != nil {
		return outcome{err: err}
	}
	return outcome{status: status, body: body}
}

func holderOf(r *http.Request) holder {
	generation, _ := strconv.ParseUint(r.Header.Get(api.HeaderClaimGen), 10, 64)
	h := holder{publication: r.Header.Get(api.HeaderPublication), token: r.Header.Get(api.HeaderClaimToken), generation: generation, clientID: r.Header.Get(api.HeaderClientID), basis: coordinatorBasisOf(r)}
	if raw := r.Header.Get(api.HeaderClaims); raw != "" {
		if len(raw) > 64<<10 || json.Unmarshal([]byte(raw), &h.members) != nil || len(h.members) == 0 || len(h.members) > 256 {
			h.invalid = apiError(api.CodeInvalidRequest, "invalid multi-task claim proofs")
		}
		for id, proof := range h.members {
			if !api.ValidIdentity(id) || len(proof.Token) != 64 || proof.Generation == 0 {
				h.invalid = apiError(api.CodeInvalidRequest, "invalid multi-task claim proof")
			}
		}
	}
	return h
}

const (
	projectEvents        = "GET /api/v1/projects/{project}/events"
	projectEventsHistory = "GET /api/v1/projects/{project}/events/history"
	allEvents            = "GET /api/v1/events"
	allEventsHistory     = "GET /api/v1/events/history"
)

func (s *Server) projectRoute(mux *routeTable, pattern string, fn func(*project, *http.Request) outcome) {

	read := strings.HasPrefix(pattern, http.MethodGet+" ") && pattern != projectEvents && pattern != projectEventsHistory && pattern != taskListRoute
	mux.HandleFunc(pattern, s.domain(func(r *http.Request) outcome {
		if s.groupsRetired && r.Method != http.MethodGet && (r.PathValue("group") != "" || strings.Contains(pattern, "/dispatches/")) {
			return outcome{err: retiredOperation()}
		}
		p, err := s.project(r.PathValue("project"))
		if err != nil {
			return outcome{err: err}
		}
		if read {
			if err := p.lockBoard(); err != nil {
				return outcome{err: err}
			}
			defer p.unlockBoard()
		}
		if err := p.requireHandoffPeerForTask(r); err != nil {
			return outcome{err: err}
		}
		return fn(p, r)
	}))
}

func (s *Server) domain(fn func(*http.Request) outcome) http.HandlerFunc {
	return s.domainWithBodyLimit(maxBody, fn)
}

func (s *Server) domainWithBodyLimit(bodyLimit int64, fn func(*http.Request) outcome) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		started := time.Now()
		w.Header().Set(api.HeaderProtocol, strconv.Itoa(api.ProtocolVersion))
		var out outcome
		switch peer, err := strconv.Atoi(r.Header.Get(api.HeaderProtocol)); {
		case err != nil || peer < s.minimumProtocol() || peer > api.ProtocolVersion:
			out = outcome{err: apiError(api.CodeProtocolIncompatible, "client protocol "+r.Header.Get(api.HeaderProtocol)+" is not supported; server speaks "+strconv.Itoa(api.ProtocolVersion))}
		case s.groupsRetired && (r.Header.Get(api.HeaderOrchestration) != "" || r.Header.Get(api.HeaderCoordinatorBasis) != ""):
			out = outcome{err: retiredOperation()}
		case !s.ready.Load():
			out = outcome{err: apiError(api.CodeNotReady, "server is recovering")}
		default:
			if scope, err := s.authorize(r); err != nil {
				out = outcome{err: err}
			} else {
				r.Body = http.MaxBytesReader(w, r.Body, bodyLimit)
				request := s.withAttribution(r)
				if s.hooks.AuthorizeAssignment != nil && s.hooks.Authorize != nil {

					request = request.WithContext(context.WithValue(request.Context(), requestScopeKey{}, scope))
				}
				if requiresEventProvenance(request) {
					origin, originErr := parseEventOrigin(request)
					if originErr != nil {
						out = outcome{err: originErr}
					} else {
						out = fn(withEventOrigin(request, origin))
					}
				} else {
					out = fn(request)
				}
			}
		}
		status := out.status
		switch {
		case out.stream != nil:
			status = out.stream(w)
		case out.err != nil:
			e := s.failure(r, out.err)
			status = e.Status
			writeJSONResponse(w, status, e)
		default:
			writeJSONResponse(w, status, out.body)
		}
		elapsed := time.Since(started)
		s.logRequest(r, requestLevel(r, status, elapsed), status, elapsed)
	}
}

var pollingRoutes = map[string]bool{
	projectEvents: true,
	allEvents:     true,
	taskListRoute: true,
	"POST /api/v1/projects/{project}/snapshot":                         true,
	"POST /api/v1/projects/{project}/tasks/{task}/renew":               true,
	"POST /api/v1/projects/{project}/tasks/{task}/observation":         true,
	"GET /api/v1/projects/{project}/tasks/{task}/requests":             true,
	"POST /api/v1/projects/{project}/groups/{group}/renew":             true,
	"POST /api/v1/projects/{project}/groups/{group}/observation":       true,
	"POST /api/v1/projects/{project}/integrations/{integration}/renew": true,
	"POST " + api.HostHeartbeatRoute:                                   true,
}

var slowRequest = time.Second

func requestLevel(r *http.Request, status int, elapsed time.Duration) slog.Level {
	if !pollingRoutes[r.Pattern] || status >= http.StatusBadRequest {
		return slog.LevelInfo
	}
	if r.Pattern == projectEvents || r.Pattern == allEvents || r.Pattern == "POST "+api.HostHeartbeatRoute {

		wait, _ := eventWait(r)
		elapsed -= wait
	}
	if elapsed >= slowRequest {
		return slog.LevelInfo
	}
	return slog.LevelDebug
}

func eventWait(r *http.Request) (time.Duration, error) {
	q, queryErr := parseQueryValues(r.URL.RawQuery)
	if queryErr != nil {
		return 0, queryErr
	}
	wait, waitErr := parseEventWait(q)
	if waitErr != nil {
		return 0, waitErr
	}
	return wait, nil
}

func (s *Server) failure(r *http.Request, err error) *api.Error {
	e := asAPIError(err)
	if e.Code == api.CodeInternal {
		s.log.Error("request failed", "method", r.Method, "path", r.URL.Path, "operation", r.Header.Get(api.HeaderOperationID), "error", err)
	}
	return e
}

func decodeNewTask(r *http.Request) (api.NewTask, error) {
	var wire struct {
		api.NewTask
		Description json.RawMessage `json:"description"`
	}
	if err := decode(r, &wire); err != nil {
		return api.NewTask{}, err
	}
	if len(wire.Description) != 0 {
		if !utf8.Valid(wire.Description) {
			reason := i18n.Text("en", "board.request_description_utf8")
			return api.NewTask{}, apiError(api.CodeInvalidRequest, i18n.Text("en", "board.request_description_invalid", reason))
		}
		if err := json.Unmarshal(wire.Description, &wire.NewTask.Description); err != nil {
			return api.NewTask{}, apiError(api.CodeInvalidRequest, formatJSONDecodeError(err, "description"))
		}
	}
	return wire.NewTask, nil
}

func decode(r *http.Request, value any) error {
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(value); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			return &api.Error{Code: api.CodeInvalidRequest, Message: "request body is too large", Status: http.StatusRequestEntityTooLarge}
		}
		return apiError(api.CodeInvalidRequest, formatJSONDecodeError(err, ""))
	}
	if _, err := dec.Token(); err != io.EOF {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			return &api.Error{Code: api.CodeInvalidRequest, Message: "request body is too large", Status: http.StatusRequestEntityTooLarge}
		}
		return apiError(api.CodeInvalidRequest, "trailing data after the request body")
	}
	return nil
}

func formatJSONDecodeError(err error, fallbackField string) string {
	var syntaxErr *json.SyntaxError
	if errors.As(err, &syntaxErr) {
		return fmt.Sprintf("malformed request body: syntax error at byte offset %d", syntaxErr.Offset)
	}
	var typeErr *json.UnmarshalTypeError
	if errors.As(err, &typeErr) {
		field := cmp.Or(typeErr.Field, fallbackField)
		if field != "" {
			return "malformed request body: invalid type for field " + field
		}
		return "malformed request body: invalid value type"
	}
	if field, ok := strings.CutPrefix(err.Error(), "json: unknown field "); ok {
		return "malformed request body: unknown field " + field
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return "malformed request body: unexpected end of JSON input"
	}
	return "malformed request body"
}

func writeJSONResponse(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if raw, ok := body.(json.RawMessage); ok {
		w.Write(raw)
		w.Write([]byte("\n"))
		return
	}
	_ = json.NewEncoder(w).Encode(body)
}
