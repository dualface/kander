package server

import (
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
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestEveryRegisteredRoutePassesAuthorizationExceptProbes(t *testing.T) {
	t.Parallel()
	var calls []Request
	s, err := Open(Options{
		DataDir: FastTempDir(t), Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Hooks: Hooks{Authorize: func(_ context.Context, r Request) error {
			calls = append(calls, r)
			return errors.New("private policy reason")
		}},
	})
	testassert.NoErr(t, err)

	t.Cleanup(func() {
		testassert.CheckNoErr(t, s.Close())
	})
	project, _, err := s.register(api.RegisterProject{Name: "route-test"})
	testassert.NoErr(t, err)

	handler := s.Handler()
	const task, group = "20261125-route-test-task", "20261125-route-test-group"
	for _, route := range Routes() {
		t.Run(route.Pattern, func(t *testing.T) {
			calls = nil
			method, path, _ := strings.Cut(route.Pattern, " ")
			want := Request{Pattern: route.Pattern, Method: method}
			var parts []string
			for part := range strings.SplitSeq(path, "/") {
				switch part {
				case "{project}":
					want.Project, want.ProjectID, part = project.Name, project.ID, project.ID
				case "{name}":
					part = "test-name"
					if route.Pattern == http.MethodPost+" "+api.ImportUploadRoute {
						want.Project, want.ProjectID = part, api.ProjectID(part)
					}
				case "{task}":
					want.Task, part = task, task
				case "{group}":
					want.Group, part = group, group
				default:
					if strings.HasPrefix(part, "{") {

						part = "test-" + strings.Trim(part, "{}")
					}
				}
				parts = append(parts, part)
			}
			r := httptest.NewRequestWithContext(t.Context(), method, strings.Join(parts, "/"), nil)
			r.RemoteAddr = "127.0.0.1:3210"
			for _, key := range []string{"project", "task", "group"} {
				r.SetPathValue(key, "outer-router")
			}
			r.Header.Set(api.HeaderAdminToken, s.adminToken)
			r.Header.Set(api.HeaderProtocol, strconv.Itoa(api.ProtocolVersion))
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, r)
			testassert.Eq(t, r.Pattern, route.Pattern, "request matched %q instead of %q", r.Pattern, route.Pattern)

			if !route.Authorized {
				testassert.False(t, w.Code != http.StatusOK || len(calls) != 0, "probe response = %d, authorization calls = %v", w.Code, calls)

				return
			}
			var denied api.Error
			err := json.NewDecoder(w.Body).Decode(&denied)
			testassert.False(t, w.Code != http.StatusForbidden || err != nil || denied.Code != api.CodeForbidden || strings.Contains(denied.Message, "private policy reason"), "status = %d, denial = %+v, decode = %v", w.Code, denied, err)
			testassert.False(t, len(calls) != 1 || calls[0] != want, "authorization calls = %+v, want one %+v", calls, want)
		})
	}
	testassert.Nil(t, s.shutdown.Err(), "denied shutdown = %v", s.shutdown.Err())
}

func TestRouteInventoryMatchesHandlerRegistrations(t *testing.T) {
	t.Parallel()
	registered := make(map[string]bool)
	for _, r := range (&Server{}).routes() {
		testassert.False(t, registered[r.pattern], "duplicate registration %q", r.pattern)

		registered[r.pattern] = true
	}
	for _, route := range Routes() {
		testassert.True(t, registered[route.Pattern], "unregistered or duplicate inventory pattern %q", route.Pattern)

		delete(registered, route.Pattern)
	}
	testassert.CheckEq(t, len(registered), 0, "registrations missing from the inventory: %v", registered)
}

func TestAttributionSelectsHostOrClientWithoutFallback(t *testing.T) {
	t.Parallel()
	type callerKey struct{}
	for _, tc := range []struct {
		name string
		hook func(context.Context) (string, bool)
		want string
		code string
	}{
		{name: "unconfigured", want: "reported"},
		{name: "host caller", hook: func(ctx context.Context) (string, bool) {
			caller, ok := ctx.Value(callerKey{}).(string)
			return caller, ok
		}, want: "authenticated"},
		{name: "missing host caller", hook: func(context.Context) (string, bool) {
			return "ignored", false
		}, code: api.CodeAttributionRequired},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := Server{hooks: Hooks{Attribution: tc.hook}}
			ctx := context.WithValue(t.Context(), callerKey{}, "authenticated")
			r := httptest.NewRequestWithContext(ctx, http.MethodPost, "/api/v1/projects", nil)
			got, err := attribution(s.withAttribution(r), "reported")
			testassert.False(t, got != tc.want || (tc.code == "" && err != nil) || (tc.code != "" && !api.IsCode(err, tc.code)), "attribution = %q, %v, want %q, %q", got, err, tc.want, tc.code)
			testassert.False(t, tc.code != "" && asAPIError(err).Status != http.StatusForbidden, "missing caller has status %d", asAPIError(err).Status)
		})
	}
}
