package server

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/testassert"
)

func decodeJSONErrorBody(t *testing.T, rec *httptest.ResponseRecorder) api.Error {
	t.Helper()
	testassert.Eq(t, rec.Header().Get("Content-Type"), "application/json; charset=utf-8", "Content-Type = %q", rec.Header().Get("Content-Type"))
	testassert.Eq(t, rec.Header().Get("X-Content-Type-Options"), "nosniff", "X-Content-Type-Options = %q", rec.Header().Get("X-Content-Type-Options"))
	testassert.Eq(t, rec.Header().Get(api.HeaderProtocol), strconv.Itoa(api.ProtocolVersion), "Kander-Protocol = %q", rec.Header().Get(api.HeaderProtocol))
	var apiErr api.Error
	testassert.NoErr(t, json.Unmarshal(rec.Body.Bytes(), &apiErr))
	return apiErr
}

func countRequestLogs(t *testing.T, buf *logBuffer, method, path string, status int) int {
	t.Helper()
	buf.mu.Lock()
	data := bytes.Clone(buf.buf.Bytes())
	buf.mu.Unlock()
	count := 0
	scanner := bufio.NewScanner(bytes.NewReader(data))
	for scanner.Scan() {
		var line struct {
			Msg    string `json:"msg"`
			Method string `json:"method"`
			Path   string `json:"path"`
			Status int    `json:"status"`
		}
		if err := json.Unmarshal(scanner.Bytes(), &line); err != nil {
			t.Fatalf("invalid JSON log line %q: %v", scanner.Text(), err)
		}
		if line.Msg == "request" && line.Method == method && line.Path == path && line.Status == status {
			count++
		}
	}
	return count
}

func TestHTTPEnvelopeFallbackRoutesHeadersAndPathValues(t *testing.T) {
	t.Parallel()
	logs := &logBuffer{}
	var authSeen []Request
	s, err := Open(Options{
		DataDir: FastTempDir(t),
		Version: "test",
		Logger:  slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelInfo})),
		Hooks: Hooks{
			Authorize: func(_ context.Context, r Request) error {
				authSeen = append(authSeen, r)
				return nil
			},
		},
	})
	testassert.NoErr(t, err)
	defer s.Close()

	h := s.Handler()
	ts := httptest.NewServer(h)
	defer ts.Close()

	c, err := client.New(ts.URL, "env-client")
	testassert.NoErr(t, err)
	info, err := c.Register(t.Context(), "alpha", "")
	testassert.NoErr(t, err)
	p := c.Project(info.ID)
	task, err := p.NewTask(t.Context(), "", api.NewTask{Type: "feature", Slug: "probe-one", Title: "Probe One", Language: "en"})
	testassert.NoErr(t, err)

	authSeen = nil
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/projects/"+info.ID+"/tasks/"+task.TaskID, nil)
	req.Header.Set(api.HeaderProtocol, strconv.Itoa(api.ProtocolVersion))
	req.Header.Set(api.HeaderClientID, "env-client")
	h.ServeHTTP(rec, req)
	testassert.Eq(t, rec.Code, http.StatusOK, "matched parameterized route body=%s", rec.Body.String())
	testassert.Eq(t, rec.Header().Get("X-Content-Type-Options"), "nosniff")
	testassert.Eq(t, rec.Header().Get(api.HeaderProtocol), strconv.Itoa(api.ProtocolVersion))
	testassert.Eq(t, len(authSeen), 1)
	testassert.Eq(t, authSeen[0].Pattern, "GET /api/v1/projects/{project}/tasks/{task}")
	testassert.Eq(t, authSeen[0].ProjectID, info.ID)
	testassert.Eq(t, authSeen[0].Task, task.TaskID)

	authSeen = nil
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/health", nil))
	testassert.Eq(t, rec.Code, http.StatusOK)
	testassert.Eq(t, rec.Header().Get("Content-Type"), "application/json; charset=utf-8")
	testassert.Eq(t, rec.Header().Get("X-Content-Type-Options"), "nosniff")
	testassert.Eq(t, rec.Header().Get(api.HeaderProtocol), strconv.Itoa(api.ProtocolVersion))
	var health api.Health
	testassert.NoErr(t, json.Unmarshal(rec.Body.Bytes(), &health))
	testassert.Eq(t, health, api.Health{Status: "alive", Ready: true})

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/ready", nil))
	testassert.Eq(t, rec.Code, http.StatusOK)
	testassert.Eq(t, rec.Header().Get("Content-Type"), "application/json; charset=utf-8")
	testassert.Eq(t, rec.Header().Get("X-Content-Type-Options"), "nosniff")
	testassert.Eq(t, rec.Header().Get(api.HeaderProtocol), strconv.Itoa(api.ProtocolVersion))
	var ready api.Health
	testassert.NoErr(t, json.Unmarshal(rec.Body.Bytes(), &ready))
	testassert.Eq(t, ready, api.Health{Status: "ready", Ready: true})

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/version", nil))
	testassert.Eq(t, rec.Code, http.StatusOK)
	testassert.Eq(t, rec.Header().Get("Content-Type"), "application/json; charset=utf-8")
	testassert.Eq(t, rec.Header().Get("X-Content-Type-Options"), "nosniff")
	testassert.Eq(t, rec.Header().Get(api.HeaderProtocol), strconv.Itoa(api.ProtocolVersion))
	var version api.VersionInfo
	testassert.NoErr(t, json.Unmarshal(rec.Body.Bytes(), &version))
	testassert.Eq(t, version, api.VersionInfo{Protocol: api.ProtocolVersion, MinProtocol: api.MinProtocolVersion, ServerVersion: "test"})

	s.ready.Store(false)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/ready", nil))
	testassert.Eq(t, rec.Code, http.StatusServiceUnavailable)
	testassert.Eq(t, rec.Header().Get("Content-Type"), "application/json; charset=utf-8")
	testassert.Eq(t, rec.Header().Get("X-Content-Type-Options"), "nosniff")
	testassert.Eq(t, rec.Header().Get(api.HeaderProtocol), strconv.Itoa(api.ProtocolVersion))
	var starting api.Health
	testassert.NoErr(t, json.Unmarshal(rec.Body.Bytes(), &starting))
	testassert.Eq(t, starting, api.Health{Status: "starting", Ready: false})

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/health", nil))
	testassert.Eq(t, rec.Code, http.StatusOK)
	testassert.Eq(t, rec.Header().Get("X-Content-Type-Options"), "nosniff")
	testassert.Eq(t, rec.Header().Get(api.HeaderProtocol), strconv.Itoa(api.ProtocolVersion))
	var aliveStarting api.Health
	testassert.NoErr(t, json.Unmarshal(rec.Body.Bytes(), &aliveStarting))
	testassert.Eq(t, aliveStarting, api.Health{Status: "alive", Ready: false})
	s.ready.Store(true)
	testassert.Eq(t, len(authSeen), 0)

	logs.reset()
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/no-such-route", nil))
	testassert.Eq(t, rec.Code, http.StatusNotFound)
	apiErr := decodeJSONErrorBody(t, rec)
	testassert.Eq(t, apiErr.Code, api.CodeRouteNotFound)
	testassert.Eq(t, countRequestLogs(t, logs, http.MethodGet, "/api/v1/no-such-route", http.StatusNotFound), 1)

	logs.reset()
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodDelete, "/api/v1/projects", nil))
	testassert.Eq(t, rec.Code, http.StatusMethodNotAllowed)
	apiErr = decodeJSONErrorBody(t, rec)
	testassert.Eq(t, apiErr.Code, api.CodeMethodNotAllowed)
	testassert.Contains(t, rec.Header().Get("Allow"), "GET")
	testassert.Contains(t, rec.Header().Get("Allow"), "POST")
	testassert.Eq(t, countRequestLogs(t, logs, http.MethodDelete, "/api/v1/projects", http.StatusMethodNotAllowed), 1)

	logs.reset()
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "//api/v1/health", nil))
	testassert.True(t, rec.Code == http.StatusMovedPermanently || rec.Code == http.StatusTemporaryRedirect, "unclean GET status = %d", rec.Code)
	apiErr = decodeJSONErrorBody(t, rec)
	testassert.Eq(t, apiErr.Code, api.CodeInvalidRequest)
	testassert.Eq(t, rec.Header().Get("Location"), "/api/v1/health")
	testassert.NotContains(t, rec.Body.String(), "<a href=")
	testassert.Eq(t, countRequestLogs(t, logs, http.MethodGet, "//api/v1/health", rec.Code), 1)

	logs.reset()
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "//api/v1/projects", nil))
	testassert.Eq(t, rec.Code, http.StatusTemporaryRedirect)
	apiErr = decodeJSONErrorBody(t, rec)
	testassert.Eq(t, apiErr.Code, api.CodeInvalidRequest)
	testassert.Eq(t, rec.Header().Get("Location"), "/api/v1/projects")
	testassert.Eq(t, countRequestLogs(t, logs, http.MethodPost, "//api/v1/projects", http.StatusTemporaryRedirect), 1)

	redirHandler := s.wrapHandler(http.RedirectHandler("/sub/", http.StatusMovedPermanently))
	logs.reset()
	rec = httptest.NewRecorder()
	redirHandler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/sub", nil))
	testassert.Eq(t, rec.Code, http.StatusMovedPermanently)
	apiErr = decodeJSONErrorBody(t, rec)
	testassert.Eq(t, apiErr.Code, api.CodeInvalidRequest)
	testassert.Eq(t, rec.Header().Get("Location"), "/sub/")
	testassert.NotContains(t, rec.Body.String(), "<a href=")
	testassert.Eq(t, countRequestLogs(t, logs, http.MethodGet, "/sub", http.StatusMovedPermanently), 1)
}

func TestHTTPEnvelopePanicRecovery(t *testing.T) {
	t.Parallel()
	logs := &logBuffer{}
	s, err := Open(Options{
		DataDir: FastTempDir(t),
		Version: "test",
		Logger:  slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelInfo})),
		Hooks: Hooks{
			Authorize: func(_ context.Context, _ Request) error {
				panic("sensitive-internal-panic-detail")
			},
		},
	})
	testassert.NoErr(t, err)
	defer s.Close()

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/projects?name=demo", nil)
	req.Header.Set(api.HeaderProtocol, strconv.Itoa(api.ProtocolVersion))
	s.Handler().ServeHTTP(rec, req)
	testassert.Eq(t, rec.Code, http.StatusInternalServerError)
	apiErr := decodeJSONErrorBody(t, rec)
	testassert.Eq(t, apiErr.Code, api.CodeInternal)
	testassert.Eq(t, apiErr.Message, "internal server error")
	testassert.NotContains(t, rec.Body.String(), "sensitive-internal-panic-detail")
	testassert.Contains(t, logs.buf.String(), `"msg":"request panic"`)

	logs.reset()
	var table routeTable
	table.probe("GET /panic-after-header", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusAccepted)
		_, _ = w.Write([]byte("partial"))
		panic("late-panic")
	})
	table.probe("GET /abort-handler", func(http.ResponseWriter, *http.Request) {
		panic(http.ErrAbortHandler)
	})
	wrapped := s.wrapHandler(table.handler())

	rec = httptest.NewRecorder()
	wrapped.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/panic-after-header", nil))
	testassert.Eq(t, rec.Code, http.StatusAccepted)
	testassert.Eq(t, rec.Body.String(), "partial")
	testassert.Contains(t, logs.buf.String(), `"msg":"request panic"`)

	var abortPanicked any
	func() {
		defer func() { abortPanicked = recover() }()
		wrapped.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/abort-handler", nil))
	}()
	testassert.Eq(t, abortPanicked, any(http.ErrAbortHandler))
}

func TestDecodeBodyLimitAndActionableErrors(t *testing.T) {
	t.Parallel()
	s, err := Open(Options{
		DataDir: FastTempDir(t),
		Version: "test",
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	testassert.NoErr(t, err)
	defer s.Close()

	var limitTable routeTable
	limitTable.HandleFunc("POST /limited", s.domainWithBodyLimit(48, func(r *http.Request) outcome {
		var req api.RegisterProject
		if err := decode(r, &req); err != nil {
			return outcome{err: err}
		}
		return outcome{status: http.StatusOK, body: req}
	}))
	limited := s.wrapHandler(limitTable.handler())

	sendLimited := func(body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/limited", strings.NewReader(body))
		req.Header.Set(api.HeaderProtocol, strconv.Itoa(api.ProtocolVersion))
		limited.ServeHTTP(rec, req)
		return rec
	}

	rec := sendLimited(`{"name":"` + strings.Repeat("a", 64) + `"}`)
	testassert.Eq(t, rec.Code, http.StatusRequestEntityTooLarge)
	apiErr := decodeJSONErrorBody(t, rec)
	testassert.Eq(t, apiErr.Code, api.CodeInvalidRequest)
	testassert.Eq(t, apiErr.Message, "request body is too large")

	rec = sendLimited(`{"name":"a"}` + strings.Repeat(" ", 64))
	testassert.Eq(t, rec.Code, http.StatusRequestEntityTooLarge)
	apiErr = decodeJSONErrorBody(t, rec)
	testassert.Eq(t, apiErr.Code, api.CodeInvalidRequest)
	testassert.Eq(t, apiErr.Message, "request body is too large")

	rec = sendLimited(`{"name":"a"}{"name":"b"}`)
	testassert.Eq(t, rec.Code, http.StatusBadRequest)
	apiErr = decodeJSONErrorBody(t, rec)
	testassert.Eq(t, apiErr.Code, api.CodeInvalidRequest)
	testassert.Eq(t, apiErr.Message, "trailing data after the request body")

	rec = sendLimited(``)
	testassert.Eq(t, rec.Code, http.StatusBadRequest)
	apiErr = decodeJSONErrorBody(t, rec)
	testassert.Eq(t, apiErr.Code, api.CodeInvalidRequest)
	testassert.Contains(t, apiErr.Message, "unexpected end of JSON input")

	rec = sendLimited(`{"name":`)
	testassert.Eq(t, rec.Code, http.StatusBadRequest)
	apiErr = decodeJSONErrorBody(t, rec)
	testassert.Eq(t, apiErr.Code, api.CodeInvalidRequest)
	testassert.Contains(t, apiErr.Message, "unexpected end of JSON input")

	rec = sendLimited(`{bad}`)
	testassert.Eq(t, rec.Code, http.StatusBadRequest)
	apiErr = decodeJSONErrorBody(t, rec)
	testassert.Eq(t, apiErr.Code, api.CodeInvalidRequest)
	testassert.Contains(t, apiErr.Message, "syntax error at byte offset")

	rec = sendLimited(`{"bogus":"x"}`)
	testassert.Eq(t, rec.Code, http.StatusBadRequest)
	apiErr = decodeJSONErrorBody(t, rec)
	testassert.Eq(t, apiErr.Code, api.CodeInvalidRequest)
	testassert.Contains(t, apiErr.Message, `unknown field "bogus"`)

	rec = sendLimited(`{"name":123}`)
	testassert.Eq(t, rec.Code, http.StatusBadRequest)
	apiErr = decodeJSONErrorBody(t, rec)
	testassert.Eq(t, apiErr.Code, api.CodeInvalidRequest)
	testassert.Eq(t, apiErr.Message, "malformed request body: invalid type for field name")
	testassert.NotContains(t, apiErr.Message, "RegisterProject")

	h := s.Handler()
	ts := httptest.NewServer(h)
	defer ts.Close()
	c, err := client.New(ts.URL, "decode-client")
	testassert.NoErr(t, err)
	info, err := c.Register(t.Context(), "alpha", "")
	testassert.NoErr(t, err)

	req := httptest.NewRequest(http.MethodPost, "/api/v1/projects/"+info.ID+"/tasks", strings.NewReader(`{"type":"feature","slug":"bad-desc","title":"Bad Desc","language":"en","description":123}`))
	req.Header.Set(api.HeaderProtocol, strconv.Itoa(api.ProtocolVersion))
	req.Header.Set(api.HeaderClientID, "decode-client")
	req.Header.Set(api.HeaderIdempotencyKey, "k-bad-desc")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	testassert.Eq(t, rec.Code, http.StatusBadRequest)
	apiErr = decodeJSONErrorBody(t, rec)
	testassert.Eq(t, apiErr.Code, api.CodeInvalidRequest)
	testassert.Eq(t, apiErr.Message, "malformed request body: invalid type for field description")
}

func TestStrictQueryParsingAndAdminRouteParity(t *testing.T) {
	t.Parallel()
	logs := &logBuffer{}
	denyAdmin := false
	s, err := Open(Options{
		DataDir: FastTempDir(t),
		Version: "test",
		Logger:  slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelInfo})),
		Hooks: Hooks{
			Authorize: func(_ context.Context, r Request) error {
				if denyAdmin && strings.HasPrefix(r.Pattern, "GET /api/v1/server") {
					return errors.New("host denied")
				}
				return nil
			},
		},
	})
	testassert.NoErr(t, err)
	defer s.Close()

	h := s.Handler()
	ts := httptest.NewServer(h)
	defer ts.Close()
	c, err := client.New(ts.URL, "query-client")
	testassert.NoErr(t, err)
	info, err := c.Register(t.Context(), "alpha", "")
	testassert.NoErr(t, err)

	callDomain := func(method, target, body string) *httptest.ResponseRecorder {
		var r io.Reader
		if body != "" {
			r = strings.NewReader(body)
		}
		req := httptest.NewRequest(method, target, r)
		req.Header.Set(api.HeaderProtocol, strconv.Itoa(api.ProtocolVersion))
		req.Header.Set(api.HeaderClientID, "query-client")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	rec := callDomain(http.MethodGet, "/api/v1/projects", "")
	testassert.Eq(t, rec.Code, http.StatusOK)
	var listed api.ProjectList
	testassert.NoErr(t, json.Unmarshal(rec.Body.Bytes(), &listed))
	testassert.Eq(t, len(listed.Projects), 1)
	testassert.Eq(t, listed.Projects[0].ID, info.ID)

	rec = callDomain(http.MethodGet, "/api/v1/projects?name=", "")
	testassert.Eq(t, rec.Code, http.StatusNotFound)
	testassert.Eq(t, decodeJSONErrorBody(t, rec).Code, api.CodeNotFound)

	for _, tc := range []struct {
		method string
		target string
		body   string
	}{
		{http.MethodGet, "/api/v1/projects?name=%ZZ", ""},
		{http.MethodGet, "/api/v1/projects?name=alpha&name=beta", ""},
		{http.MethodGet, "/api/v1/projects/" + info.ID + "/residuals?state=%ZZ", ""},
		{http.MethodGet, "/api/v1/projects/" + info.ID + "/residuals?state=open&state=decided", ""},
		{http.MethodGet, "/api/v1/projects/" + info.ID + "/residuals?task=a&task=b", ""},
		{http.MethodGet, "/api/v1/projects/" + info.ID + "/residuals?group=g1&group=g2", ""},
		{http.MethodGet, "/api/v1/projects/" + info.ID + "/residuals?source=record&source=review", ""},
		{http.MethodGet, "/api/v1/projects/" + info.ID + "/residuals?include_deferred=true&include_deferred=false", ""},
		{http.MethodPost, api.HostHeartbeatRoute + "?wait=%ZZ", `{}`},
		{http.MethodPost, api.HostHeartbeatRoute + "?wait=0&wait=1", `{}`},
		{http.MethodGet, "/api/v1/projects/" + info.ID + "/events?projects=alpha", ""},
		{http.MethodGet, "/api/v1/projects/" + info.ID + "/events?projects=", ""},
	} {
		rec = callDomain(tc.method, tc.target, tc.body)
		testassert.Eq(t, rec.Code, http.StatusBadRequest, "%s %s body=%s", tc.method, tc.target, rec.Body.String())
		testassert.Eq(t, decodeJSONErrorBody(t, rec).Code, api.CodeInvalidRequest, "%s %s", tc.method, tc.target)
	}

	rec = callDomain(http.MethodGet, "/api/v1/projects/"+info.ID+"/residuals?category=scope&category=follow-up", "")
	testassert.Eq(t, rec.Code, http.StatusOK, "repeatable category on residuals failed: %s", rec.Body.String())

	logs.reset()
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/server", nil))
	testassert.Eq(t, rec.Code, http.StatusOK)
	testassert.Eq(t, rec.Header().Get(api.HeaderProtocol), strconv.Itoa(api.ProtocolVersion))
	testassert.Eq(t, rec.Header().Get("X-Content-Type-Options"), "nosniff")
	testassert.Eq(t, countRequestLogs(t, logs, http.MethodGet, "/api/v1/server", http.StatusOK), 1)

	logs.reset()
	denyAdmin = true
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/server", nil))
	testassert.Eq(t, rec.Code, http.StatusForbidden)
	testassert.Eq(t, decodeJSONErrorBody(t, rec).Code, api.CodeForbidden)
	testassert.Eq(t, countRequestLogs(t, logs, http.MethodGet, "/api/v1/server", http.StatusForbidden), 1)

	logs.reset()
	req := httptest.NewRequest(http.MethodGet, api.ServerHooksRoute, nil)
	req.RemoteAddr = "127.0.0.1:12345"
	req.Header.Set(api.HeaderAdminToken, s.adminToken)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	testassert.Eq(t, rec.Code, http.StatusForbidden)
	testassert.Eq(t, decodeJSONErrorBody(t, rec).Code, api.CodeForbidden)
	testassert.Eq(t, countRequestLogs(t, logs, http.MethodGet, api.ServerHooksRoute, http.StatusForbidden), 1)

	denyAdmin = false
	logs.reset()
	req = httptest.NewRequest(http.MethodGet, api.ServerHooksRoute, nil)
	req.RemoteAddr = "127.0.0.1:12345"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	testassert.Eq(t, rec.Code, http.StatusForbidden)
	testassert.Eq(t, decodeJSONErrorBody(t, rec).Code, api.CodeInvalidRequest)
	testassert.Eq(t, countRequestLogs(t, logs, http.MethodGet, api.ServerHooksRoute, http.StatusForbidden), 1)

	logs.reset()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/server/gc", nil)
	req.RemoteAddr = "127.0.0.1:12345"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	testassert.Eq(t, rec.Code, http.StatusForbidden)
	testassert.Eq(t, decodeJSONErrorBody(t, rec).Code, api.CodeInvalidRequest)
	testassert.Eq(t, countRequestLogs(t, logs, http.MethodPost, "/api/v1/server/gc", http.StatusForbidden), 1)

	logs.reset()
	req = httptest.NewRequest(http.MethodGet, api.ServerHooksRoute, nil)
	req.RemoteAddr = "127.0.0.1:12345"
	req.Header.Set(api.HeaderAdminToken, s.adminToken)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	testassert.Eq(t, rec.Code, http.StatusOK)
	testassert.Eq(t, rec.Header().Get(api.HeaderProtocol), strconv.Itoa(api.ProtocolVersion))
	testassert.Eq(t, rec.Header().Get("X-Content-Type-Options"), "nosniff")
	testassert.Eq(t, countRequestLogs(t, logs, http.MethodGet, api.ServerHooksRoute, http.StatusOK), 1)
	testassert.NotContains(t, logs.buf.String(), s.adminToken)
}
