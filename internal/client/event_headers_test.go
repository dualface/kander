package client

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/api"
)

func TestEventLoopEnvHeadersForwarding(t *testing.T) {
	ctx := t.Context()

	var (
		gotMethod string
		gotSource string
		gotHop    string
	)
	protocol := api.EventProtocolVersion
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		gotSource = r.Header.Get(api.HeaderEventSource)
		gotHop = r.Header.Get(api.HeaderEventHop)
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/version":
			_ = json.NewEncoder(w).Encode(api.VersionInfo{Protocol: protocol, MinProtocol: api.MinProtocolVersion, ServerVersion: "test"})
		default:
			_ = json.NewEncoder(w).Encode(api.Task{TaskID: "20261215-demo-task", State: "backlog"})
		}
	}))
	defer srv.Close()

	// 1. Protocol 11 (and unknown protocol before handshake) forwards valid env vars on POST/PUT, omits on GET.
	t.Setenv("KANDER_EVENT_SOURCE", "hook:auto-triage")
	t.Setenv("KANDER_EVENT_HOP", "3")

	c, err := New(srv.URL, "client-a")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Project("p-1").NewTask(ctx, "k-1", api.NewTask{Type: "feature", Slug: "demo", Title: "Demo", Language: "en"}); err != nil {
		t.Fatal(err)
	}
	if gotMethod != http.MethodPost || gotSource != "hook:auto-triage" || gotHop != "3" {
		t.Fatalf("POST before handshake headers = (%q, %q, %q), want (POST, hook:auto-triage, 3)", gotMethod, gotSource, gotHop)
	}

	// GET must NOT send loop headers.
	if _, err := c.Project("p-1").Show(ctx, "20261215-demo-task"); err != nil {
		t.Fatal(err)
	}
	if gotMethod != http.MethodGet || gotSource != "" || gotHop != "" {
		t.Fatalf("GET must omit event loop headers, got (%q, %q, %q)", gotMethod, gotSource, gotHop)
	}

	// Explicit caller headers on call must NOT be overwritten by env vars.
	var out api.Task
	explicit := http.Header{
		api.HeaderEventSource: {"explicit-caller"},
		api.HeaderEventHop:    {"1"},
	}
	if err := c.do(ctx, call{method: http.MethodPost, path: "/api/v1/projects/p-1/tasks", body: api.NewTask{Type: "feature", Slug: "demo", Title: "Demo", Language: "en"}, headers: explicit}, &out); err != nil {
		t.Fatal(err)
	}
	if gotSource != "explicit-caller" || gotHop != "1" {
		t.Fatalf("explicit headers overwritten: got (%q, %q), want (explicit-caller, 1)", gotSource, gotHop)
	}

	// Explicit empty caller headers (both {""} and empty slice {}) must also NOT be overwritten by env vars.
	for _, tc := range []struct {
		name string
		hdrs http.Header
	}{
		{"explicit_empty_string", http.Header{api.HeaderEventSource: {""}, api.HeaderEventHop: {""}}},
		{"explicit_empty_slice", http.Header{api.HeaderEventSource: {}, api.HeaderEventHop: {}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gotSource, gotHop = "sentinel", "sentinel"
			if err := c.do(ctx, call{method: http.MethodPost, path: "/api/v1/projects/p-1/tasks", body: api.NewTask{Type: "feature", Slug: "demo", Title: "Demo", Language: "en"}, headers: tc.hdrs}, &out); err != nil {
				t.Fatal(err)
			}
			if gotSource != "" || gotHop != "" {
				t.Fatalf("%s overwritten by env vars: got (%q, %q), want empty", tc.name, gotSource, gotHop)
			}
		})
	}

	// 2. Negotiated server protocol < 11 must omit event loop headers even on POST.
	protocol = 10
	cOld, err := New(srv.URL, "client-old")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cOld.CheckCompatible(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := cOld.Project("p-1").NewTask(ctx, "k-old", api.NewTask{Type: "feature", Slug: "demo", Title: "Demo", Language: "en"}); err != nil {
		t.Fatal(err)
	}
	if gotSource != "" || gotHop != "" {
		t.Fatalf("protocol 10 POST must omit event loop headers, got (%q, %q)", gotSource, gotHop)
	}
}

func TestUploadImportForwardsEventLoopEnvHeaders(t *testing.T) {
	ctx := t.Context()

	var (
		gotPath   string
		gotSource string
		gotHop    string
	)
	protocol := api.EventProtocolVersion
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/version":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(api.VersionInfo{Protocol: protocol, MinProtocol: api.MinProtocolVersion, ServerVersion: "test"})
		default:
			gotPath = r.URL.Path
			gotSource = r.Header.Get(api.HeaderEventSource)
			gotHop = r.Header.Get(api.HeaderEventHop)
			_, _ = io.Copy(io.Discard, r.Body)
			w.Header().Set("Content-Type", api.ImportStreamType)
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(api.ImportStreamLine{
				Result: &api.ImportResult{Project: api.Project{Name: "demo"}},
			})
		}
	}))
	defer srv.Close()

	t.Setenv("KANDER_EVENT_SOURCE", "hook:import-sync")
	t.Setenv("KANDER_EVENT_HOP", "4")

	// Protocol 11 UploadImport forwards event loop headers.
	c11, err := New(srv.URL, "client-11")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c11.CheckCompatible(ctx); err != nil {
		t.Fatal(err)
	}
	declared := make(chan int64, 1)
	declared <- 4
	res, err := c11.UploadImport(ctx, "demo", io.NopCloser(strings.NewReader("data")), declared, nil)
	if err != nil || res.Project.Name != "demo" {
		t.Fatalf("UploadImport protocol 11 = (%+v, %v)", res, err)
	}
	wantUploadPath := strings.Replace(api.ImportUploadRoute, "{name}", "demo", 1)
	if gotPath != wantUploadPath || gotSource != "hook:import-sync" || gotHop != "4" {
		t.Fatalf("UploadImport protocol 11 headers = (path=%q source=%q hop=%q), want (%q, hook:import-sync, 4)", gotPath, gotSource, gotHop, wantUploadPath)
	}

	// Negotiated protocol 10 UploadImport must omit event loop headers.
	protocol = 10
	gotSource, gotHop = "", ""
	c10, err := New(srv.URL, "client-10")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c10.CheckCompatible(ctx); err != nil {
		t.Fatal(err)
	}
	declared10 := make(chan int64, 1)
	declared10 <- 4
	if _, err := c10.UploadImport(ctx, "demo", io.NopCloser(strings.NewReader("data")), declared10, nil); err != nil {
		t.Fatalf("UploadImport protocol 10: %v", err)
	}
	if gotSource != "" || gotHop != "" {
		t.Fatalf("UploadImport protocol 10 must omit event loop headers, got (%q, %q)", gotSource, gotHop)
	}
}

func TestEventLoopEnvHeadersSilentIgnoreInvalidValues(t *testing.T) {
	ctx := t.Context()
	var (
		gotSource string
		gotHop    string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotSource = r.Header.Get(api.HeaderEventSource)
		gotHop = r.Header.Get(api.HeaderEventHop)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(api.Task{TaskID: "20261215-demo-task"})
	}))
	defer srv.Close()

	c, err := New(srv.URL, "client-a")
	if err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name       string
		envSource  string
		envHop     string
		wantSource string
		wantHop    string
	}{
		{"invalid_source_spaces", "bad source!", "2", "", "2"},
		{"negative_hop", "hook:valid", "-1", "hook:valid", ""},
		{"exceeds_max_hop", "hook:valid", "17", "hook:valid", ""},
		{"non_canonical_hop_leading_zero", "hook:valid", "01", "hook:valid", ""},
		{"non_canonical_hop_plus", "hook:valid", "+2", "hook:valid", ""},
		{"non_numeric_hop", "hook:valid", "not-a-number", "hook:valid", ""},
		{"boundary_zero_hop", "hook:valid", "0", "hook:valid", "0"},
		{"boundary_max_hop", "hook:valid", "16", "hook:valid", "16"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("KANDER_EVENT_SOURCE", tc.envSource)
			t.Setenv("KANDER_EVENT_HOP", tc.envHop)
			gotSource, gotHop = "", ""
			if _, err := c.Project("p-1").NewTask(ctx, NewKey(), api.NewTask{Type: "feature", Slug: "demo", Title: "Demo", Language: "en"}); err != nil {
				t.Fatalf("call failed on stray env vars: %v", err)
			}
			if gotSource != tc.wantSource || gotHop != tc.wantHop {
				t.Fatalf("headers = (%q, %q), want (%q, %q)", gotSource, gotHop, tc.wantSource, tc.wantHop)
			}
		})
	}
}
