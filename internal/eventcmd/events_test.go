package eventcmd

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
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
	"github.com/dualface/kander/v2/internal/server/eventstore"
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
	w.Header().Set(api.HeaderProtocol, "11")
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
			writeJSONResponse(w, http.StatusOK, api.VersionInfo{Protocol: 11, MinProtocol: 5, ServerVersion: "test"})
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
				Kind:        api.EventGroupChanged,
				Type:        api.EventTypeGroupClaimed,
				GroupID:     "20261217-sample-group",
			},
		},
	}

	var emptyMode atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/version" {
			writeJSONResponse(w, http.StatusOK, api.VersionInfo{Protocol: 11, MinProtocol: 5, ServerVersion: "test"})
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

func TestTailLiveHeadAnchorNoFalseResetAndLiveResetNotice(t *testing.T) {
	setupIsolatedEnv(t)

	var calls atomic.Int32
	t0 := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/version" {
			writeJSONResponse(w, http.StatusOK, api.VersionInfo{Protocol: 11, MinProtocol: 5, ServerVersion: "test"})
			return
		}
		n := calls.Add(1)
		switch n {
		case 1:
			if r.URL.Query().Get("cursor") != "" {
				t.Errorf("call 1 cursor=%q, want empty", r.URL.Query().Get("cursor"))
			}
			writeJSONResponse(w, http.StatusOK, api.EventPage{
				Cursor: "ep-1:5",
				Reset:  true,
				Events: []api.Event{},
			})
		case 2:
			if r.URL.Query().Get("cursor") != "ep-1:5" {
				t.Errorf("call 2 cursor=%q, want ep-1:5", r.URL.Query().Get("cursor"))
			}
			writeJSONResponse(w, http.StatusOK, api.EventPage{
				Cursor: "ep-1:6",
				Events: []api.Event{{
					Seq:         6,
					At:          t0,
					EventID:     "ep-1:6",
					ProjectName: "demo",
					Kind:        api.EventTaskChanged,
					Type:        api.EventTypeTaskMoved,
					TaskID:      "20261217-a-task",
				}},
			})
		case 3:
			writeJSONResponse(w, http.StatusOK, api.EventPage{
				Cursor: "ep-2:1",
				Reset:  true,
				Events: []api.Event{},
			})
		default:
			if r.URL.Query().Get("cursor") != "ep-2:1" {
				t.Errorf("call %d cursor=%q, want ep-2:1", n, r.URL.Query().Get("cursor"))
			}
			writeJSONResponse(w, http.StatusOK, api.EventPage{
				Cursor: "ep-2:2",
				Events: []api.Event{{
					Seq:         2,
					At:          t0.Add(time.Second),
					EventID:     "ep-2:2",
					ProjectName: "demo",
					Kind:        api.EventTaskChanged,
					Type:        api.EventTypeTaskCreated,
					TaskID:      "20261217-b-task",
				}},
			})
		}
	}))
	defer srv.Close()

	code, stdout, stderr := runEvents(t, "tail", "--server", srv.URL, "--all-projects", "--limit", "2", "--json")
	if code != 0 {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	lines := strings.Split(strings.TrimSpace(stdout), "\n")
	if len(lines) != 2 {
		t.Fatalf("want 2 ndjson lines, got %d: %q", len(lines), stdout)
	}
	var ev1, ev2 api.Event
	if err := json.Unmarshal([]byte(lines[0]), &ev1); err != nil || ev1.EventID != "ep-1:6" {
		t.Fatalf("ev1=%+v err=%v", ev1, err)
	}
	if err := json.Unmarshal([]byte(lines[1]), &ev2); err != nil || ev2.EventID != "ep-2:2" {
		t.Fatalf("ev2=%+v err=%v", ev2, err)
	}
	errLines := strings.Split(strings.TrimSpace(stderr), "\n")
	if len(errLines) != 1 {
		t.Fatalf("want exactly 1 reset notice line (not on bootstrap anchor), got %d: %q", len(errLines), stderr)
	}
	var notice struct {
		Notice struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"notice"`
	}
	if err := json.Unmarshal([]byte(errLines[0]), &notice); err != nil {
		t.Fatalf("notice unmarshal %q: %v", errLines[0], err)
	}
	if notice.Notice.Code != "event_stream_reset" || !strings.Contains(notice.Notice.Message, "ep-2:1") {
		t.Fatalf("unexpected notice: %+v", notice)
	}
}

func TestTailSinceHandoffDedupAndEmptyHeadAndMidReplayEpochChange(t *testing.T) {
	setupIsolatedEnv(t)
	t0 := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)

	t.Run("history deduped into live", func(t *testing.T) {
		var streamCalls atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/api/v1/version" {
				writeJSONResponse(w, http.StatusOK, api.VersionInfo{Protocol: 11, MinProtocol: 5, ServerVersion: "test"})
				return
			}
			if r.URL.Path == "/api/v1/events/history" {
				writeJSONResponse(w, http.StatusOK, api.EventHistoryPage{
					Epoch:   "ep-s",
					HeadSeq: 3,
					Events: []api.Event{{
						Seq:     3,
						At:      t0,
						EventID: "ep-s:3",
						Kind:    api.EventTaskChanged,
						Type:    api.EventTypeTaskCreated,
						TaskID:  "20261217-t1",
					}},
				})
				return
			}
			streamCalls.Add(1)
			if r.URL.Query().Get("cursor") != "ep-s:3" {
				t.Errorf("live cursor=%q, want ep-s:3", r.URL.Query().Get("cursor"))
			}
			writeJSONResponse(w, http.StatusOK, api.EventPage{
				Cursor: "ep-s:4",
				Events: []api.Event{
					{Seq: 3, At: t0, EventID: "ep-s:3", Kind: api.EventTaskChanged, Type: api.EventTypeTaskCreated, TaskID: "20261217-t1"},
					{Seq: 4, At: t0.Add(time.Second), EventID: "ep-s:4", Kind: api.EventTaskChanged, Type: api.EventTypeTaskMoved, TaskID: "20261217-t1"},
				},
			})
		}))
		defer srv.Close()

		code, stdout, stderr := runEvents(t, "tail", "--server", srv.URL, "--all-projects", "--since", "2026-12-17T09:00:00Z", "--limit", "2", "--json")
		if code != 0 || stderr != "" {
			t.Fatalf("code=%d stderr=%q", code, stderr)
		}
		lines := strings.Split(strings.TrimSpace(stdout), "\n")
		if len(lines) != 2 {
			t.Fatalf("lines=%d want 2: %q", len(lines), stdout)
		}
		var ev1, ev2 api.Event
		_ = json.Unmarshal([]byte(lines[0]), &ev1)
		_ = json.Unmarshal([]byte(lines[1]), &ev2)
		if ev1.Seq != 3 || ev2.Seq != 4 {
			t.Fatalf("seqs=%d,%d want 3,4", ev1.Seq, ev2.Seq)
		}
	})

	t.Run("empty history head zero hands off cleanly", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/api/v1/version" {
				writeJSONResponse(w, http.StatusOK, api.VersionInfo{Protocol: 11, MinProtocol: 5, ServerVersion: "test"})
				return
			}
			if r.URL.Path == "/api/v1/events/history" {
				writeJSONResponse(w, http.StatusOK, api.EventHistoryPage{
					Epoch:   "ep-zero",
					HeadSeq: 0,
					Events:  []api.Event{},
				})
				return
			}
			if got := r.URL.Query().Get("cursor"); got != eventstore.FormatCursor("ep-zero", 0) {
				t.Errorf("cursor=%q, want ep-zero:0", got)
			}
			writeJSONResponse(w, http.StatusOK, api.EventPage{
				Cursor: "ep-zero:1",
				Events: []api.Event{{Seq: 1, At: t0, EventID: "ep-zero:1", Kind: api.EventTaskChanged, Type: api.EventTypeTaskCreated}},
			})
		}))
		defer srv.Close()

		code, stdout, stderr := runEvents(t, "tail", "--server", srv.URL, "--all-projects", "--since", "2026-12-17T09:00:00Z", "--limit", "1", "--json")
		if code != 0 || stderr != "" {
			t.Fatalf("code=%d stderr=%q stdout=%q", code, stderr, stdout)
		}
		if !strings.Contains(stdout, `"event_id":"ep-zero:1"`) {
			t.Fatalf("stdout=%q", stdout)
		}
	})

	t.Run("mid-replay epoch change emits reset notice", func(t *testing.T) {
		var histCalls atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/api/v1/version" {
				writeJSONResponse(w, http.StatusOK, api.VersionInfo{Protocol: 11, MinProtocol: 5, ServerVersion: "test"})
				return
			}
			if r.URL.Path == "/api/v1/events/history" {
				if histCalls.Add(1) == 1 {
					writeJSONResponse(w, http.StatusOK, api.EventHistoryPage{
						Epoch:        "ep-old",
						HeadSeq:      10,
						HasMore:      true,
						NextAfterSeq: 5,
						Events:       []api.Event{{Seq: 5, At: t0, EventID: "ep-old:5", Kind: api.EventTaskChanged, Type: api.EventTypeTaskCreated}},
					})
					return
				}
				writeJSONResponse(w, http.StatusOK, api.EventHistoryPage{
					Epoch:   "ep-new",
					HeadSeq: 1,
					Events:  []api.Event{{Seq: 1, At: t0.Add(time.Second), EventID: "ep-new:1", Kind: api.EventTaskChanged, Type: api.EventTypeTaskMoved}},
				})
				return
			}
			writeJSONResponse(w, http.StatusOK, api.EventPage{Cursor: "ep-new:1", Events: []api.Event{}})
		}))
		defer srv.Close()

		code, stdout, stderr := runEvents(t, "tail", "--server", srv.URL, "--all-projects", "--since", "2026-12-17T09:00:00Z", "--limit", "2", "--json")
		if code != 0 {
			t.Fatalf("code=%d stdout=%q stderr=%q", code, stdout, stderr)
		}
		if !strings.Contains(stderr, `"event_stream_reset"`) {
			t.Fatalf("expected event_stream_reset notice in stderr=%q", stderr)
		}
		if !strings.Contains(stdout, `"ep-old:5"`) || !strings.Contains(stdout, `"ep-new:1"`) {
			t.Fatalf("stdout=%q", stdout)
		}
	})
}

func TestTailDefensiveClientSideFiltering(t *testing.T) {
	setupIsolatedEnv(t)
	t0 := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/version" {
			writeJSONResponse(w, http.StatusOK, api.VersionInfo{Protocol: 11, MinProtocol: 5, ServerVersion: "test"})
			return
		}
		writeJSONResponse(w, http.StatusOK, api.EventPage{
			Cursor: "ep-f:4",
			Events: []api.Event{
				{Seq: 2, At: t0, EventID: "ep-f:2", Kind: api.EventTaskChanged, Type: api.EventTypeTaskMoved, TaskID: "other-task", GroupID: "grp-1"},
				{Seq: 3, At: t0, EventID: "ep-f:3", Kind: api.EventTaskChanged, Type: api.EventTypeTaskCreated, TaskID: "target-task", GroupID: "other-grp"},
				{Seq: 4, At: t0, EventID: "ep-f:4", Kind: api.EventTaskChanged, Type: api.EventTypeTaskMoved, TaskID: "target-task", GroupID: "grp-1"},
			},
		})
	}))
	defer srv.Close()

	code, stdout, stderr := runEvents(t,
		"tail", "--server", srv.URL, "--all-projects",
		"--cursor", "ep-f:1",
		"--task", "target-task",
		"--group", "grp-1",
		"--type", "task.moved",
		"--limit", "1",
		"--json",
	)
	if code != 0 || stderr != "" {
		t.Fatalf("code=%d stderr=%q stdout=%q", code, stderr, stdout)
	}
	lines := strings.Split(strings.TrimSpace(stdout), "\n")
	if len(lines) != 1 || !strings.Contains(lines[0], `"ep-f:4"`) {
		t.Fatalf("expected only ep-f:4 after client-side defensive filtering, got %q", stdout)
	}
}

func TestTailSilentReconnectBackoffAndHardError(t *testing.T) {
	setupIsolatedEnv(t)
	oldInit, oldMax := initialReconnectBackoff, maxReconnectBackoff
	initialReconnectBackoff = 10 * time.Millisecond
	maxReconnectBackoff = 40 * time.Millisecond
	t.Cleanup(func() {
		initialReconnectBackoff = oldInit
		maxReconnectBackoff = oldMax
	})

	t0 := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)

	t.Run("transient transport errors recover silently", func(t *testing.T) {
		var streamCalls atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/api/v1/version" {
				writeJSONResponse(w, http.StatusOK, api.VersionInfo{Protocol: 11, MinProtocol: 5, ServerVersion: "test"})
				return
			}
			n := streamCalls.Add(1)
			if n <= 2 {
				if hj, ok := w.(http.Hijacker); ok {
					conn, _, err := hj.Hijack()
					if err == nil {
						_ = conn.Close()
						return
					}
				}
				w.WriteHeader(http.StatusBadGateway)
				return
			}
			writeJSONResponse(w, http.StatusOK, api.EventPage{
				Cursor: "ep-r:2",
				Events: []api.Event{{Seq: 2, At: t0, EventID: "ep-r:2", Kind: api.EventTaskChanged, Type: api.EventTypeTaskMoved}},
			})
		}))
		defer srv.Close()

		code, stdout, stderr := runEvents(t, "tail", "--server", srv.URL, "--all-projects", "--cursor", "ep-r:1", "--limit", "1", "--json")
		if code != 0 {
			t.Fatalf("code=%d stdout=%q stderr=%q", code, stdout, stderr)
		}
		if stderr != "" {
			t.Fatalf("transient reconnect should stay silent, got stderr=%q", stderr)
		}
		if !strings.Contains(stdout, `"ep-r:2"`) {
			t.Fatalf("stdout=%q", stdout)
		}
	})

	t.Run("non-transient 403 fails immediately", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/api/v1/version" {
				writeJSONResponse(w, http.StatusOK, api.VersionInfo{Protocol: 11, MinProtocol: 5, ServerVersion: "test"})
				return
			}
			writeJSONResponse(w, http.StatusForbidden, api.Error{Code: api.CodeForbidden, Message: "denied"})
		}))
		defer srv.Close()

		code, _, stderr := runEvents(t, "tail", "--server", srv.URL, "--all-projects", "--cursor", "ep-r:1", "--json")
		if code != 1 {
			t.Fatalf("code=%d, want 1; stderr=%q", code, stderr)
		}
		if !strings.Contains(stderr, `"code":"forbidden"`) {
			t.Fatalf("stderr=%q", stderr)
		}
	})
}

func TestTailTimeoutAndSignalCancellation(t *testing.T) {
	setupIsolatedEnv(t)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/version" {
			writeJSONResponse(w, http.StatusOK, api.VersionInfo{Protocol: 11, MinProtocol: 5, ServerVersion: "test"})
			return
		}
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
		}
	}))
	defer srv.Close()

	t.Run("timeout with limit exits 3 with timeout code", func(t *testing.T) {
		code, stdout, stderr := runEvents(t, "tail", "--server", srv.URL, "--all-projects", "--cursor", "ep-t:1", "--limit", "2", "--timeout", "1", "--json")
		if code != 3 {
			t.Fatalf("code=%d, want 3; stdout=%q stderr=%q", code, stdout, stderr)
		}
		var payload struct {
			Error struct {
				Code string `json:"code"`
			} `json:"error"`
		}
		if err := json.Unmarshal([]byte(strings.TrimSpace(stderr)), &payload); err != nil {
			t.Fatalf("stderr=%q err=%v", stderr, err)
		}
		if payload.Error.Code != "timeout" {
			t.Fatalf("error.code=%q, want timeout", payload.Error.Code)
		}
	})

	t.Run("timeout without limit exits 0", func(t *testing.T) {
		code, stdout, stderr := runEvents(t, "tail", "--server", srv.URL, "--all-projects", "--cursor", "ep-t:1", "--timeout", "1", "--json")
		if code != 0 || stdout != "" || stderr != "" {
			t.Fatalf("code=%d stdout=%q stderr=%q", code, stdout, stderr)
		}
	})

	t.Run("signal cancellation exits 0", func(t *testing.T) {
		prev := tailSignalContext
		t.Cleanup(func() { tailSignalContext = prev })
		tailSignalContext = func() (context.Context, context.CancelFunc) {
			ctx, cancel := context.WithCancel(t.Context())
			time.AfterFunc(120*time.Millisecond, cancel)
			return ctx, cancel
		}

		code, stdout, stderr := runEvents(t, "tail", "--server", srv.URL, "--all-projects", "--cursor", "ep-t:1", "--limit", "5", "--json")
		if code != 0 || stdout != "" || stderr != "" {
			t.Fatalf("code=%d stdout=%q stderr=%q", code, stdout, stderr)
		}
	})
}
