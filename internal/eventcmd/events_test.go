package eventcmd

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/i18n/langtest"
	"github.com/dualface/kander/v2/internal/remote"
)

func runEvents(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	return commandtest.Capture(func() int {
		return commandtest.Run(NewCommand(), args...)
	})
}

func setupIsolatedEnv(t *testing.T) string {
	t.Helper()
	langtest.PreserveSelection(t, config.CLILanguage, config.ApplyLanguageArgument)
	t.Cleanup(func() { config.ApplyLanguageArgument(nil); config.BindConfigLanguage(nil) })
	t.Chdir(t.TempDir())
	home := t.TempDir()
	clientHome := filepath.Join(home, "client-home")
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv(config.EnvConfig, filepath.Join(home, "config.json"))
	t.Setenv(remote.EnvClientHome, clientHome)
	t.Setenv(config.EnvLang, "en")
	t.Setenv(config.EnvLangCLI, "en")
	return clientHome
}

func writeJSONResponse(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set(api.HeaderProtocol, strconv.Itoa(api.ProtocolVersion))
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func TestIsProjectID(t *testing.T) {
	cases := []struct {
		in   string
		want bool
	}{
		{api.ProjectID("demo"), true},
		{"p-0123456789abcdef", true},
		{"p-0123456789abcde", false},
		{"p-0123456789abcdef0", false},
		{"p-0123456789ABCDEF", false},
		{"p-0123456789abcdeg", false},
		{"demo", false},
		{"", false},
	}
	for _, tc := range cases {
		if got := isProjectID(tc.in); got != tc.want {
			t.Errorf("isProjectID(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}
}

func TestFlagValidationMatrix(t *testing.T) {
	setupIsolatedEnv(t)

	tooManyTypes := make([]string, api.MaxEventTypeFilters+1)
	for i := range tooManyTypes {
		if i%2 == 0 {
			tooManyTypes[i] = "task.moved"
		} else {
			tooManyTypes[i] = "task.created"
		}
	}
	tooManyProjects := make([]string, api.MaxEventProjectFilters+1)
	for i := range tooManyProjects {
		tooManyProjects[i] = "proj" + string(rune('a'+(i%26))) + string(rune('a'+((i/26)%26))) + string(rune('0'+(i%10)))
	}

	cases := []struct {
		name string
		args []string
	}{
		{"bare group", []string{}},
		{"list extra arg", []string{"list", "extra"}},
		{"tail extra arg", []string{"tail", "extra"}},
		{"list project+all", []string{"list", "--project", "demo", "--all-projects"}},
		{"tail project+all", []string{"tail", "--project", "demo", "--all-projects"}},
		{"list after+before", []string{"list", "--all-projects", "--order", "asc", "--after-seq", "1", "--before-seq", "5"}},
		{"list after+desc", []string{"list", "--all-projects", "--after-seq", "1"}},
		{"list before+asc", []string{"list", "--all-projects", "--order", "asc", "--before-seq", "5"}},
		{"list before 0", []string{"list", "--all-projects", "--before-seq", "0"}},
		{"list since>until", []string{"list", "--all-projects", "--since", "2026-12-17T12:00:00Z", "--until", "2026-12-17T11:00:00Z"}},
		{"list invalid order", []string{"list", "--all-projects", "--order", "sideways"}},
		{"list limit 0", []string{"list", "--all-projects", "--limit", "0"}},
		{"list limit 1001", []string{"list", "--all-projects", "--limit", "1001"}},
		{"list invalid type", []string{"list", "--all-projects", "--type", "not.a.real.type"}},
		{"list empty type", []string{"list", "--all-projects", "--type", ""}},
		{"list empty comma type", []string{"list", "--all-projects", "--type", "task.moved,,task.created"}},
		{"list invalid project", []string{"list", "--project", "123-bad"}},
		{"list too many types", []string{"list", "--all-projects", "--type", strings.Join(tooManyTypes, ",")}},
		{"list too many projects", []string{"list", "--project", strings.Join(tooManyProjects, ",")}},
		{"list invalid server", []string{"list", "--all-projects", "--server", "ftp://example.com"}},
		{"list server with query", []string{"list", "--all-projects", "--server", "http://127.0.0.1:7878?x=1"}},
		{"list invalid since", []string{"list", "--all-projects", "--since", "yesterday"}},
		{"list invalid until", []string{"list", "--all-projects", "--until", "tomorrow"}},
		{"list duplicate order", []string{"list", "--all-projects", "--order", "asc", "--order", "desc"}},
		{"list duplicate server", []string{"list", "--all-projects", "--server", "http://127.0.0.1:1", "--server", "http://127.0.0.1:2"}},
		{"tail cursor+since", []string{"tail", "--all-projects", "--cursor", "ep-1:1", "--since", "2026-12-17T00:00:00Z"}},
		{"tail invalid cursor", []string{"tail", "--all-projects", "--cursor", "opaque"}},
		{"tail invalid cursor seq", []string{"tail", "--all-projects", "--cursor", "ep-1:-1"}},
		{"tail limit 0", []string{"tail", "--all-projects", "--limit", "0"}},
		{"tail limit negative", []string{"tail", "--all-projects", "--limit", "-3"}},
		{"tail timeout 0", []string{"tail", "--all-projects", "--timeout", "0"}},
		{"tail timeout negative", []string{"tail", "--all-projects", "--timeout", "-1"}},
		{"tail invalid type", []string{"tail", "--all-projects", "--type", "bogus.*"}},
		{"tail invalid project", []string{"tail", "--project", "bad/name"}},
		{"tail duplicate timeout", []string{"tail", "--all-projects", "--timeout", "1", "--timeout", "2"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			code, stdout, stderr := runEvents(t, append(slices.Clone(tc.args), "--json")...)
			if code != 2 {
				t.Fatalf("code=%d, want 2; stdout=%q stderr=%q", code, stdout, stderr)
			}
			var payload struct {
				Error struct {
					Code string `json:"code"`
				} `json:"error"`
			}
			if err := json.Unmarshal([]byte(strings.TrimSpace(stderr)), &payload); err != nil {
				t.Fatalf("invalid json error %q: %v", stderr, err)
			}
			if payload.Error.Code != "usage" {
				t.Fatalf("error.code=%q, want usage", payload.Error.Code)
			}
		})
	}
}

func TestScopeRoutingAndReadOnlyInvariants(t *testing.T) {
	clientHome := setupIsolatedEnv(t)

	var (
		mu          sync.Mutex
		paths       []string
		queries     []string
		clientIDs   []string
		sawRegister bool
		sawLookup   bool
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		paths = append(paths, r.URL.Path)
		queries = append(queries, r.URL.RawQuery)
		clientIDs = append(clientIDs, r.Header.Get(api.HeaderClientID))
		if r.URL.Path == "/api/v1/projects" {
			if r.Method == http.MethodPost {
				sawRegister = true
			} else {
				sawLookup = true
			}
		}
		mu.Unlock()
		if r.URL.Path == "/api/v1/version" {
			writeJSONResponse(w, http.StatusOK, api.VersionInfo{Protocol: api.ProtocolVersion, MinProtocol: api.MinProtocolVersion, ServerVersion: "test"})
			return
		}
		writeJSONResponse(w, http.StatusOK, api.EventHistoryPage{
			Epoch:   "ep-route",
			HeadSeq: 1,
			Events:  []api.Event{},
		})
	}))
	defer srv.Close()

	cfg := config.DefaultConfig()
	cfg.Server.URL = srv.URL
	cfg.Project.Name = "bound-alpha"
	if _, err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}

	alphaID := api.ProjectID("bound-alpha")
	demoID := api.ProjectID("demo")
	explicitID := "p-0123456789abcdef"

	cases := []struct {
		name     string
		args     []string
		wantPath string
		wantProj string
	}{
		{
			name:     "default bound project",
			args:     []string{"list", "--json"},
			wantPath: "/api/v1/projects/" + alphaID + "/events/history",
		},
		{
			name:     "single project by name",
			args:     []string{"list", "--server", srv.URL, "--project", "demo", "--json"},
			wantPath: "/api/v1/projects/" + demoID + "/events/history",
		},
		{
			name:     "single project by explicit id",
			args:     []string{"list", "--server", srv.URL, "--project", explicitID, "--json"},
			wantPath: "/api/v1/projects/" + explicitID + "/events/history",
		},
		{
			name:     "multi project uses global route",
			args:     []string{"list", "--server", srv.URL, "--project", "demo", "--project", explicitID, "--json"},
			wantPath: "/api/v1/events/history",
			wantProj: "projects=demo%2C" + explicitID,
		},
		{
			name:     "all projects uses global route",
			args:     []string{"list", "--server", srv.URL, "--all-projects", "--json"},
			wantPath: "/api/v1/events/history",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mu.Lock()
			paths, queries, clientIDs = nil, nil, nil
			mu.Unlock()

			code, stdout, stderr := runEvents(t, tc.args...)
			if code != 0 {
				t.Fatalf("code=%d stdout=%q stderr=%q", code, stdout, stderr)
			}
			mu.Lock()
			gotPaths := slices.Clone(paths)
			gotQueries := slices.Clone(queries)
			gotIDs := slices.Clone(clientIDs)
			mu.Unlock()

			if !slices.Contains(gotPaths, tc.wantPath) {
				t.Fatalf("paths=%v, want %q", gotPaths, tc.wantPath)
			}
			if tc.wantProj != "" {
				found := false
				for _, q := range gotQueries {
					if strings.Contains(q, tc.wantProj) {
						found = true
						break
					}
				}
				if !found {
					t.Fatalf("queries=%v, want substring %q", gotQueries, tc.wantProj)
				}
			}
			for _, id := range gotIDs {
				if id != readOnlyClientID {
					t.Fatalf("client id=%q, want %q", id, readOnlyClientID)
				}
			}
		})
	}

	if sawRegister || sawLookup {
		t.Fatalf("unexpected project route hits: register=%v lookup=%v", sawRegister, sawLookup)
	}
	if _, err := os.Stat(clientHome); !os.IsNotExist(err) {
		t.Fatalf("client home %q should not be created, stat err=%v", clientHome, err)
	}
}

func TestListProtocolIncompatible(t *testing.T) {
	setupIsolatedEnv(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set(api.HeaderProtocol, "10")
		_ = json.NewEncoder(w).Encode(api.VersionInfo{Protocol: 10, MinProtocol: 5, ServerVersion: "old"})
	}))
	defer srv.Close()

	code, _, stderr := runEvents(t, "list", "--server", srv.URL, "--all-projects", "--json")
	if code != 1 {
		t.Fatalf("code=%d, want 1; stderr=%q", code, stderr)
	}
	if !strings.Contains(stderr, api.CodeProtocolIncompatible) {
		t.Fatalf("stderr=%q, want %s", stderr, api.CodeProtocolIncompatible)
	}
}

func TestListTextAndJSONOutput(t *testing.T) {
	setupIsolatedEnv(t)
	t0 := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	page := api.EventHistoryPage{
		Epoch:         "ep-list",
		PrunedThrough: 0,
		HeadSeq:       10,
		HasMore:       true,
		NextBeforeSeq: 8,
		Events: []api.Event{
			{
				Seq:         10,
				At:          t0,
				EventID:     "ep-list:10",
				ProjectID:   api.ProjectID("demo"),
				ProjectName: "demo",
				Kind:        api.EventTaskChanged,
				Type:        api.EventTypeTaskMoved,
				TaskID:      "20261217-sample-task",
				State:       "review",
				Actor:       "alice",
				Source:      "cli",
			},
			{
				Seq:         8,
				At:          t0.Add(-time.Minute),
				EventID:     "ep-list:8",
				ProjectID:   api.ProjectID("demo"),
				ProjectName: "demo",
				Kind:        "group_changed",
				Type:        "group.claimed",
				GroupID:     "20261217-sample-group",
			},
		},
	}

	var emptyMode atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/version" {
			writeJSONResponse(w, http.StatusOK, api.VersionInfo{Protocol: api.ProtocolVersion, MinProtocol: api.MinProtocolVersion, ServerVersion: "test"})
			return
		}
		if emptyMode.Load() {
			writeJSONResponse(w, http.StatusOK, api.EventHistoryPage{Epoch: "ep-list", HeadSeq: 0})
			return
		}
		writeJSONResponse(w, http.StatusOK, page)
	}))
	defer srv.Close()

	code, stdout, stderr := runEvents(t, "list", "--server", srv.URL, "--all-projects", "--json")
	if code != 0 || stderr != "" {
		t.Fatalf("json code=%d stderr=%q", code, stderr)
	}
	var got api.EventHistoryPage
	if err := json.Unmarshal([]byte(stdout), &got); err != nil {
		t.Fatalf("json unmarshal %q: %v", stdout, err)
	}
	if got.Epoch != "ep-list" || len(got.Events) != 2 || !got.HasMore || got.NextBeforeSeq != 8 {
		t.Fatalf("unexpected page: %+v", got)
	}

	code, stdout, stderr = runEvents(t, "list", "--server", srv.URL, "--all-projects")
	if code != 0 || stderr != "" {
		t.Fatalf("text code=%d stderr=%q", code, stderr)
	}
	for _, want := range []string{"SEQ", "task.moved", "20261217-sample-task", "group:20261217-sample-group", "--before-seq 8"} {
		if !strings.Contains(stdout, want) {
			t.Fatalf("text output missing %q:\n%s", want, stdout)
		}
	}

	emptyMode.Store(true)
	code, stdout, stderr = runEvents(t, "list", "--server", srv.URL, "--all-projects", "--json")
	if code != 0 || stderr != "" {
		t.Fatalf("empty json code=%d stderr=%q", code, stderr)
	}
	if !strings.Contains(stdout, `"events":[]`) {
		t.Fatalf("empty json should encode non-nil events array: %s", stdout)
	}
	code, stdout, _ = runEvents(t, "list", "--server", srv.URL, "--all-projects")
	if code != 0 || !strings.Contains(stdout, "No events found.") {
		t.Fatalf("empty text code=%d stdout=%q", code, stdout)
	}
}

func TestEventsPreservesEmptyOverlay(t *testing.T) {
	setupIsolatedEnv(t)
	dir := t.TempDir()
	t.Chdir(dir)
	overlayPath := filepath.Join(dir, config.OverlayFilename)
	const wantContent = "{}\n"
	if err := os.WriteFile(overlayPath, []byte(wantContent), 0o600); err != nil {
		t.Fatal(err)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/version" {
			writeJSONResponse(w, http.StatusOK, api.VersionInfo{Protocol: api.ProtocolVersion, MinProtocol: api.MinProtocolVersion, ServerVersion: "test"})
			return
		}
		writeJSONResponse(w, http.StatusOK, api.EventHistoryPage{Epoch: "ep-ov", HeadSeq: 0, Events: []api.Event{}})
	}))
	defer srv.Close()

	cfg := config.DefaultConfig()
	cfg.Server.URL = srv.URL
	if _, err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}

	code, _, stderr := runEvents(t, "list", "--all-projects", "--json")
	if code != 0 || stderr != "" {
		t.Fatalf("code=%d stderr=%q", code, stderr)
	}
	got, err := os.ReadFile(overlayPath)
	if err != nil {
		t.Fatalf("empty overlay was removed or unreadable: %v", err)
	}
	if string(got) != wantContent {
		t.Fatalf("overlay content=%q, want %q", string(got), wantContent)
	}
}
