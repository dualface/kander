package client

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/api"
)

func TestImportKeepsTheTokenOnItsEndpoint(t *testing.T) {
	token := strings.Repeat("b", 64)
	var leaked bool
	elsewhere := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		leaked = r.Header.Get(api.HeaderAdminToken) != ""
	}))
	defer elsewhere.Close()
	redirect := httptest.NewServer(http.RedirectHandler(elsewhere.URL+"/api/v1/server/import", http.StatusTemporaryRedirect))
	defer redirect.Close()
	c, err := New(redirect.URL, "host-a")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Import(t.Context(), token, api.ImportRequest{Project: "demo", From: "/kanban"}); err == nil || leaked {
		t.Fatalf("redirect followed: err=%v leaked=%v", err, leaked)
	}
}

func TestImportReportsAServerWithoutTheRoute(t *testing.T) {
	old := httptest.NewServer(http.NotFoundHandler())
	defer old.Close()
	c, err := New(old.URL, "host-a")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Import(t.Context(), strings.Repeat("b", 64), api.ImportRequest{Project: "demo", From: "/kanban"}); !errors.Is(err, ErrImportUnsupported) {
		t.Fatalf("missing route: %v", err)
	}
}

func streamServer(t *testing.T, contentType string, status int, lines ...string) *Client {
	t.Helper()
	h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", contentType)
		w.WriteHeader(status)
		for _, line := range lines {
			w.Write([]byte(line + "\n"))
		}
	}))
	t.Cleanup(h.Close)
	c, err := New(h.URL, "host-a")
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestImportStreamDeliversProgressThenTheResult(t *testing.T) {
	c := streamServer(t, api.ImportStreamType, http.StatusOK,
		`{"progress":{"phase":"scan"}}`,
		`{"progress":{"phase":"copy","done":1,"total":2,"bytes":10,"total_bytes":20}}`,
		`{"result":{"project":{"id":"p-1"},"files":2,"tasks":1,"snapshot":"s","defaulted_size":["a-task"],"warnings":[{"task_ids":["b-task"],"message":"m"}]}}`)
	var got []api.ImportProgress
	result, err := c.ImportWithProgress(t.Context(), strings.Repeat("b", 64), api.ImportRequest{Project: "demo", From: "/kanban"}, func(p api.ImportProgress) { got = append(got, p) })
	if err != nil || result.Tasks != 1 || len(result.DefaultedSize) != 1 || result.Warnings[0].TaskIDs[0] != "b-task" {
		t.Fatalf("result: %+v %v", result, err)
	}
	if len(got) != 2 || got[0].Phase != "scan" || got[1].Done != 1 || got[1].TotalBytes != 20 {
		t.Fatalf("progress: %+v", got)
	}
}

func TestImportStreamErrorKeepsItsStatus(t *testing.T) {
	c := streamServer(t, api.ImportStreamType, http.StatusOK,
		`{"progress":{"phase":"lock"}}`,
		`{"status":409,"error":{"code":"project_not_empty","message":"full"}}`)
	_, err := c.ImportWithProgress(t.Context(), strings.Repeat("b", 64), api.ImportRequest{Project: "demo", From: "/kanban"}, func(api.ImportProgress) {})
	var apiErr *api.Error
	if !errors.As(err, &apiErr) || apiErr.Code != "project_not_empty" || apiErr.Status != http.StatusConflict {
		t.Fatalf("error: %#v", err)
	}
}

func TestImportStreamWithoutAnEndingLineIsATransportFailure(t *testing.T) {
	c := streamServer(t, api.ImportStreamType, http.StatusOK, `{"progress":{"phase":"copy","done":1,"total":9}}`)
	_, err := c.ImportWithProgress(t.Context(), strings.Repeat("b", 64), api.ImportRequest{Project: "demo", From: "/kanban"}, func(api.ImportProgress) {})
	var transport *TransportError
	if !errors.As(err, &transport) || !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("a cut stream must not read as success or as a server answer: %#v", err)
	}
}

func TestImportStreamRefusesAnOversizedLine(t *testing.T) {
	c := streamServer(t, api.ImportStreamType, http.StatusOK, `{"progress":{"phase":"`+strings.Repeat("x", importLineLimit)+`"}}`)
	if _, err := c.ImportWithProgress(t.Context(), strings.Repeat("b", 64), api.ImportRequest{Project: "demo", From: "/kanban"}, func(api.ImportProgress) {}); err == nil {
		t.Fatal("an oversized line must fail the import call")
	}
}

func TestImportAgainstAServerWithoutTheStream(t *testing.T) {
	var accept string
	h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		accept = r.Header.Get("Accept")
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Write([]byte(`{"project":{"id":"p-1"},"files":3,"tasks":2,"snapshot":"s"}` + "\n"))
	}))
	defer h.Close()
	c, _ := New(h.URL, "host-a")
	called := false
	result, err := c.ImportWithProgress(t.Context(), strings.Repeat("b", 64), api.ImportRequest{Project: "demo", From: "/kanban"}, func(api.ImportProgress) { called = true })
	if err != nil || result.Tasks != 2 || called || !strings.Contains(accept, api.ImportStreamType) {
		t.Fatalf("an old server answers one JSON: %+v %v called=%v accept=%q", result, err, called, accept)
	}
	if _, err := c.Import(t.Context(), strings.Repeat("b", 64), api.ImportRequest{Project: "demo", From: "/kanban"}); err != nil || accept != "" {
		t.Fatalf("Import without a callback never asks for the stream: %v accept=%q", err, accept)
	}
}

func TestDecodeAdminErrorAndDoJSONEnvelopeCodes(t *testing.T) {
	t.Run("decodeAdminError matrix", func(t *testing.T) {
		for _, tc := range []struct {
			name          string
			status        int
			body          string
			wantUnsupport bool
			wantCode      string
		}{
			{"json route_not_found", http.StatusNotFound, `{"code":"route_not_found","message":"route not found"}`, true, ""},
			{"json method_not_allowed", http.StatusMethodNotAllowed, `{"code":"method_not_allowed","message":"method not allowed"}`, true, ""},
			{"legacy plain 404", http.StatusNotFound, "404 page not found\n", true, ""},
			{"legacy plain 405", http.StatusMethodNotAllowed, "method not allowed\n", true, ""},
			{"domain 404 not_found", http.StatusNotFound, `{"code":"not_found","message":"project demo is not registered"}`, false, api.CodeNotFound},
			{"domain 405 invalid_request", http.StatusMethodNotAllowed, `{"code":"invalid_request","message":"custom"}`, false, api.CodeInvalidRequest},
		} {
			t.Run(tc.name, func(t *testing.T) {
				err := decodeAdminError(tc.status, []byte(tc.body), ErrGCUnsupported)
				if tc.wantUnsupport {
					if !errors.Is(err, ErrGCUnsupported) {
						t.Fatalf("decodeAdminError = %v, want ErrGCUnsupported", err)
					}
					return
				}
				if errors.Is(err, ErrGCUnsupported) {
					t.Fatalf("decodeAdminError unexpectedly mapped domain error to ErrGCUnsupported")
				}
				var apiErr *api.Error
				if !errors.As(err, &apiErr) || apiErr.Code != tc.wantCode || apiErr.Status != tc.status {
					t.Fatalf("decodeAdminError = %#v, want code=%q status=%d", err, tc.wantCode, tc.status)
				}
			})
		}
	})

	t.Run("admin calls and doJSON preserve codes", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			switch r.URL.Path {
			case "/api/v1/server/import":
				w.WriteHeader(http.StatusNotFound)
				_, _ = w.Write([]byte(`{"code":"route_not_found","message":"route not found"}`))
			case "/api/v1/server/gc":
				w.WriteHeader(http.StatusNotFound)
				_, _ = w.Write([]byte(`{"code":"not_found","message":"project missing is not registered"}`))
			case api.ServerHooksRoute:
				w.WriteHeader(http.StatusMethodNotAllowed)
				_, _ = w.Write([]byte(`{"code":"method_not_allowed","message":"method not allowed"}`))
			case "/api/v1/projects/demo/import":
				w.WriteHeader(http.StatusNotFound)
				_, _ = w.Write([]byte(`{"code":"route_not_found","message":"route not found"}`))
			case "/api/v1/projects":
				w.WriteHeader(http.StatusMethodNotAllowed)
				_, _ = w.Write([]byte(`{"code":"method_not_allowed","message":"method not allowed"}`))
			default:
				w.WriteHeader(http.StatusNotFound)
				_, _ = w.Write([]byte(`{"code":"route_not_found","message":"route not found"}`))
			}
		}))
		defer srv.Close()

		c, err := New(srv.URL, "host-a")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := c.Import(t.Context(), "tok", api.ImportRequest{Project: "demo", From: "/kanban"}); !errors.Is(err, ErrImportUnsupported) {
			t.Fatalf("Import route_not_found = %v, want ErrImportUnsupported", err)
		}
		if _, err := c.ServerGC(t.Context(), "tok", api.ServerGCRequest{Project: "missing"}); !api.IsCode(err, api.CodeNotFound) || errors.Is(err, ErrGCUnsupported) {
			t.Fatalf("ServerGC domain not_found = %v, want *api.Error(not_found)", err)
		}
		if _, err := c.ServerHooks(t.Context(), "tok"); !errors.Is(err, ErrHooksUnsupported) {
			t.Fatalf("ServerHooks method_not_allowed = %v, want ErrHooksUnsupported", err)
		}
		if _, err := c.UploadImport(t.Context(), "demo", io.NopCloser(strings.NewReader("")), nil, nil); !errors.Is(err, ErrImportUnsupported) {
			t.Fatalf("UploadImport route_not_found = %v, want ErrImportUnsupported", err)
		}
		if _, err := c.ProjectByName(t.Context(), "demo"); !api.IsCode(err, api.CodeMethodNotAllowed) {
			t.Fatalf("doJSON method_not_allowed = %v, want method_not_allowed", err)
		}
		if _, err := c.Health(t.Context()); !api.IsCode(err, api.CodeRouteNotFound) {
			t.Fatalf("doJSON route_not_found = %v, want route_not_found", err)
		}
	})

	t.Run("admin calls classify non-kander responses and preserve unsupported sentinels", func(t *testing.T) {
		const (
			body401 = `{"error":"unauthorized"}`
			body404 = `<html><body>Not Found</body></html>`
			body405 = "method not allowed"
		)
		var status int
		var body string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(status)
			_, _ = w.Write([]byte(body))
		}))
		defer srv.Close()
		c, err := New(srv.URL, "host-a")
		if err != nil {
			t.Fatal(err)
		}
		c.Retries = 0
		assertNonKander := func(t *testing.T, err error, wantStatus int, wantBody string, wantSentinel error) {
			t.Helper()
			if err == nil {
				t.Fatalf("expected error for status %d", wantStatus)
			}
			if !IsNonKanderHTTP(err) {
				t.Fatalf("IsNonKanderHTTP(%v) = false, want true", err)
			}
			if IsKanderAPIError(err) {
				t.Fatalf("IsKanderAPIError(%v) = true, want false", err)
			}
			var apiErr *api.Error
			if !errors.As(err, &apiErr) {
				t.Fatalf("errors.As(*api.Error) failed for %v", err)
			}
			if apiErr.Status != wantStatus || apiErr.Message != wantBody {
				t.Fatalf("api.Error = %+v, want status=%d message=%q", apiErr, wantStatus, wantBody)
			}
			if wantSentinel != nil && !errors.Is(err, wantSentinel) {
				t.Fatalf("errors.Is(%v, %v) = false, want true", err, wantSentinel)
			}
		}

		status, body = http.StatusUnauthorized, body401
		assertNonKander(t, c.Shutdown(t.Context(), "tok"), http.StatusUnauthorized, body401, nil)
		_, err = c.UploadImport(t.Context(), "demo", io.NopCloser(strings.NewReader("")), nil, nil)
		assertNonKander(t, err, http.StatusUnauthorized, body401, nil)

		for _, tc := range []struct {
			status int
			body   string
		}{
			{http.StatusNotFound, body404},
			{http.StatusMethodNotAllowed, body405},
		} {
			status, body = tc.status, tc.body
			_, err = c.Import(t.Context(), "tok", api.ImportRequest{Project: "demo", From: "/kanban"})
			assertNonKander(t, err, tc.status, tc.body, ErrImportUnsupported)
			_, err = c.UploadImport(t.Context(), "demo", io.NopCloser(strings.NewReader("")), nil, nil)
			assertNonKander(t, err, tc.status, tc.body, ErrImportUnsupported)
			_, err = c.ServerGC(t.Context(), "tok", api.ServerGCRequest{Project: "demo"})
			assertNonKander(t, err, tc.status, tc.body, ErrGCUnsupported)
		}
	})

	t.Run("truncated error bodies preserve status, unsupported sentinel, and read error", func(t *testing.T) {
		var status int
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hijacker, ok := w.(http.Hijacker)
			if !ok {
				t.Fatal("response writer does not support hijacking")
			}
			conn, rw, err := hijacker.Hijack()
			if err != nil {
				t.Fatalf("hijack: %v", err)
			}
			_, _ = rw.WriteString(fmt.Sprintf("HTTP/1.1 %d %s\r\nContent-Length: 20\r\nConnection: close\r\n\r\nx", status, http.StatusText(status)))
			_ = rw.Flush()
			_ = conn.Close()
		}))
		defer srv.Close()
		c, err := New(srv.URL, "host-a")
		if err != nil {
			t.Fatal(err)
		}
		c.Retries = 0
		assertTruncated := func(t *testing.T, err error, wantStatus int, wantSentinel error) {
			t.Helper()
			if err == nil {
				t.Fatalf("expected error for status %d", wantStatus)
			}
			var apiErr *api.Error
			if !errors.As(err, &apiErr) || apiErr.Status != wantStatus {
				t.Fatalf("errors.As(*api.Error) = %#v, want status=%d", apiErr, wantStatus)
			}
			if !IsNonKanderHTTP(err) || IsKanderAPIError(err) {
				t.Fatalf("classification = nonKander:%v kander:%v for %v", IsNonKanderHTTP(err), IsKanderAPIError(err), err)
			}
			if !errors.Is(err, io.ErrUnexpectedEOF) {
				t.Fatalf("expected io.ErrUnexpectedEOF cause in %v", err)
			}
			if wantSentinel != nil && !errors.Is(err, wantSentinel) {
				t.Fatalf("errors.Is(%v, %v) = false, want true", err, wantSentinel)
			}
		}

		status = http.StatusUnauthorized
		assertTruncated(t, c.Shutdown(t.Context(), "tok"), http.StatusUnauthorized, nil)
		_, err = c.UploadImport(t.Context(), "demo", io.NopCloser(strings.NewReader("")), nil, nil)
		assertTruncated(t, err, http.StatusUnauthorized, nil)

		for _, code := range []int{http.StatusNotFound, http.StatusMethodNotAllowed} {
			status = code
			_, err = c.UploadImport(t.Context(), "demo", io.NopCloser(strings.NewReader("")), nil, nil)
			assertTruncated(t, err, code, ErrImportUnsupported)
		}
	})
}

func TestProjectsListsAllServerProjects(t *testing.T) {
	t.Run("success", func(t *testing.T) {
		var gotQuery string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet || r.URL.Path != "/api/v1/projects" {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			gotQuery = r.URL.RawQuery
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"projects":[{"id":"p-alpha","name":"alpha"},{"id":"p-beta","name":"beta"}]}`))
		}))
		defer srv.Close()

		c, err := New(srv.URL, "host-a")
		if err != nil {
			t.Fatal(err)
		}
		list, err := c.Projects(t.Context())
		if err != nil {
			t.Fatalf("Projects error = %v", err)
		}
		if gotQuery != "" {
			t.Fatalf("query = %q, want empty", gotQuery)
		}
		if len(list.Projects) != 2 || list.Projects[0].ID != "p-alpha" || list.Projects[1].Name != "beta" {
			t.Fatalf("Projects = %+v", list)
		}
	})

	t.Run("older server returns not_found", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"code":"not_found","message":"project  is not registered"}`))
		}))
		defer srv.Close()

		c, err := New(srv.URL, "host-a")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := c.Projects(t.Context()); !api.IsCode(err, api.CodeNotFound) {
			t.Fatalf("Projects error = %v, want not_found", err)
		}
	})
}
