package web

import (
	"bufio"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/liveness"
	"github.com/dualface/kander/v2/internal/remote"
)

func TestOverviewCountsSortingAndReadOnlyNoObserve(t *testing.T) {
	now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	alpha := &fakeReadOnlyProject{
		info: ProjectInfo{ID: "p-alpha", Name: "alpha", ServerURL: "http://127.0.0.1:7979"},
		list: api.TaskList{
			ObservedAt: now,
			Cursor:     "epoch1:10",
			Tasks: []api.TaskSummary{
				{TaskID: "20261223-a-backlog-task", Title: "Alpha backlog", State: "backlog", Revision: 1},
				{
					TaskID: "20261223-a-review-task", Title: "Alpha review", State: "review", Revision: 2,
					Owner: "codex", Window: "herdr-core:t1", Session: "codex s1",
					Claim: &api.ClaimView{
						ClientID: testClientID, Owner: "codex", Status: api.ClaimActive,
						Observation: &api.AgentObservation{Status: "alive", RuntimeState: "working", Reason: "remote review", ObservedAt: now},
					},
				},
				{
					TaskID: "20261223-a-work-task", Title: "Alpha working", State: "working", Revision: 3,
					Owner: "claude", Window: "herdr-core:t2", Session: "claude s2",
					Claim: &api.ClaimView{
						ClientID: testClientID, Owner: "claude", Status: api.ClaimActive,
						Observation: &api.AgentObservation{Status: "alive", RuntimeState: "blocked", Reason: "waiting user", ObservedAt: now},
					},
				},
				{TaskID: "20261223-a-handoff-task", Title: "Alpha handed off", State: "handed_off", Revision: 4},
			},
		},
	}
	zeta := &fakeReadOnlyProject{
		info: ProjectInfo{ID: "p-zeta", Name: "zeta", ServerURL: "http://127.0.0.1:7979"},
		list: api.TaskList{
			ObservedAt: now,
			Cursor:     "epoch1:12",
			Tasks: []api.TaskSummary{
				{TaskID: "20261223-z-todo-task", Title: "Zeta todo", State: "todo", Revision: 1},
				{TaskID: "20261223-z-handoff-task", Title: "Zeta handed off", State: "handed_off", Revision: 2},
				{TaskID: "20261223-z-done-task", Title: "Zeta done", State: "done", Revision: 3},
			},
		},
	}

	h := newHarnessWrapped(t, func(fb *fakeBackend) Backend {
		fb.list = api.TaskList{
			ObservedAt: now,
			Cursor:     "epoch1:15",
			Tasks: []api.TaskSummary{
				{TaskID: "20261223-d-backlog-task", Title: "Demo backlog", State: "backlog", Revision: 1},
				{TaskID: "20261223-d-todo1-task", Title: "Demo todo 1", State: "todo", Revision: 1},
				{TaskID: "20261223-d-todo2-task", Title: "Demo todo 2", State: "todo", Revision: 1},
				{
					TaskID: "20261223-d-review-task", Title: "Demo review", State: "review", Revision: 2,
					Owner: "codex",
					Claim: &api.ClaimView{ClientID: "c-remote", Owner: "codex", Status: api.ClaimLapsed},
				},
				{
					TaskID: "20261223-d-work-task", Title: "Demo working", State: "working", Revision: 3,
					Owner: "agy", Window: "herdr-core:t9", Session: "agy s9",
					Claim: &api.ClaimView{ClientID: testClientID, Owner: "agy", Status: api.ClaimActive},
				},
				{TaskID: "20261223-d-handoff-task", Title: "Demo handed off", State: "handed_off", Revision: 4},
				{TaskID: "20261223-d-done-task", Title: "Demo done", State: "done", Revision: 5},
				{TaskID: "20261223-d-arch-task", Title: "Demo archived", State: "archived", Revision: 6},
				{TaskID: "20261223-d-trash-task", Title: "Demo trash", State: "trash", Revision: 7},
			},
		}
		fb.local["20261223-d-work-task"] = true
		fb.local["20261223-a-work-task"] = true
		fb.observed = []liveness.Report{
			{Status: liveness.Alive, RuntimeState: "working", Detail: "local ok", ObservedAt: now, ObservationValid: true},
		}
		return &fakeMultiProjectBackend{
			fakeBackend: fb,
			projects: []ProjectOption{
				{ID: zeta.info.ID, Name: zeta.info.Name, IsLocalCWD: false},
				{ID: fb.project.ID, Name: fb.project.Name, IsLocalCWD: true},
				{ID: alpha.info.ID, Name: alpha.info.Name, IsLocalCWD: false},
			},
			readonly: map[string]*fakeReadOnlyProject{
				alpha.info.ID: alpha,
				zeta.info.ID:  zeta,
			},
		}
	})
	h.web.now = func() time.Time { return now }
	h.login()

	resp := h.do(http.MethodGet, "/api/overview", "", nil)
	raw, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d body=%s", resp.StatusCode, raw)
	}
	var got OverviewResponse
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if got.Cursor != "epoch1:10" {
		t.Fatalf("cursor = %q, want epoch1:10", got.Cursor)
	}
	if len(got.Projects) != 3 {
		t.Fatalf("projects len = %d", len(got.Projects))
	}
	if got.Projects[0].Name != "demo" || !got.Projects[0].IsLocalCWD || got.Projects[1].Name != "alpha" || got.Projects[2].Name != "zeta" {
		t.Fatalf("order = %+v", got.Projects)
	}

	demoProj := got.Projects[0]
	if demoProj.Error != "" || demoProj.Counts == nil || *demoProj.Counts != (OverviewCounts{Backlog: 1, Todo: 2, Working: 1, Review: 1}) {
		t.Fatalf("demo counts = %+v err=%q", demoProj.Counts, demoProj.Error)
	}
	if len(demoProj.Inflight) != 2 || demoProj.Inflight[0].State != "working" || demoProj.Inflight[1].State != "review" {
		t.Fatalf("demo inflight = %+v", demoProj.Inflight)
	}
	if !demoProj.Inflight[0].Local || demoProj.Inflight[0].AgentStatus == nil || demoProj.Inflight[0].AgentStatus.Reason != "local ok" {
		t.Fatalf("demo local working card = %+v status=%+v", demoProj.Inflight[0], demoProj.Inflight[0].AgentStatus)
	}

	alphaProj := got.Projects[1]
	if alphaProj.Counts == nil || *alphaProj.Counts != (OverviewCounts{Backlog: 1, Todo: 0, Working: 1, Review: 1}) {
		t.Fatalf("alpha counts = %+v", alphaProj.Counts)
	}
	if len(alphaProj.Inflight) != 2 || alphaProj.Inflight[0].TaskID != "20261223-a-work-task" || alphaProj.Inflight[1].TaskID != "20261223-a-review-task" {
		t.Fatalf("alpha inflight = %+v", alphaProj.Inflight)
	}
	for _, card := range alphaProj.Inflight {
		if card.Local {
			t.Fatalf("readonly card must not be marked local: %+v", card)
		}
	}
	if alphaProj.Inflight[0].AgentStatus == nil || alphaProj.Inflight[0].AgentStatus.Class != "blocked" {
		t.Fatalf("alpha working remote status = %+v", alphaProj.Inflight[0].AgentStatus)
	}

	if len(h.backend.observeSeen) != 1 || h.backend.observeSeen[0].TaskID != "20261223-d-work-task" {
		t.Fatalf("ObserveAgents must only inspect local active cwd project: %+v", h.backend.observeSeen)
	}

	zetaProj := got.Projects[2]
	if zetaProj.Counts == nil || *zetaProj.Counts != (OverviewCounts{Backlog: 0, Todo: 1, Working: 0, Review: 0}) || len(zetaProj.Inflight) != 0 {
		t.Fatalf("zeta = %+v", zetaProj)
	}
	var rawObj struct {
		Projects []map[string]any `json:"projects"`
	}
	if err := json.Unmarshal(raw, &rawObj); err != nil {
		t.Fatal(err)
	}
	if _, ok := rawObj.Projects[2]["inflight"]; !ok {
		t.Fatalf("succeeded project with 0 inflight must include empty inflight array: %s", raw)
	}
}

func TestOverviewPartialFailureReturns200WithoutCounts(t *testing.T) {
	now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	brokenList := &fakeReadOnlyProject{
		info:    ProjectInfo{ID: "p-broken-list", Name: "broken-list", ServerURL: "http://127.0.0.1:7979"},
		listErr: &api.Error{Status: http.StatusServiceUnavailable, Code: api.CodeNotReady, Message: "project opening"},
	}

	h := newHarnessWrapped(t, func(fb *fakeBackend) Backend {
		fb.list = api.TaskList{
			ObservedAt: now,
			Cursor:     "epoch1:20",
			Tasks: []api.TaskSummary{
				{TaskID: "20261223-ok-task", Title: "Healthy task", State: "working", Revision: 2},
			},
		}
		return &fakeMultiProjectBackend{
			fakeBackend: fb,
			projects: []ProjectOption{
				{ID: fb.project.ID, Name: fb.project.Name, IsLocalCWD: true},
				{ID: brokenList.info.ID, Name: brokenList.info.Name, IsLocalCWD: false},
				{ID: "p-broken-open", Name: "broken-open", IsLocalCWD: false},
			},
			readonly: map[string]*fakeReadOnlyProject{brokenList.info.ID: brokenList},
			openErr:  map[string]error{"p-broken-open": &api.Error{Status: http.StatusBadGateway, Code: "unreachable", Message: "dial refused"}},
		}
	})
	h.login()

	resp := h.do(http.MethodGet, "/api/overview", "", nil)
	raw, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d body=%s", resp.StatusCode, raw)
	}
	var parsed struct {
		Projects []map[string]any `json:"projects"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		t.Fatal(err)
	}
	if len(parsed.Projects) != 3 {
		t.Fatalf("projects = %+v", parsed.Projects)
	}
	if parsed.Projects[0]["name"] != "demo" || parsed.Projects[0]["counts"] == nil || parsed.Projects[0]["error"] != nil {
		t.Fatalf("healthy project = %+v", parsed.Projects[0])
	}
	for _, idx := range []int{1, 2} {
		proj := parsed.Projects[idx]
		if proj["error"] == nil || proj["error"] == "" {
			t.Fatalf("failed project %d missing error: %+v", idx, proj)
		}
		if _, hasCounts := proj["counts"]; hasCounts {
			t.Fatalf("failed project %d must omit counts: %+v", idx, proj)
		}
		if _, hasInflight := proj["inflight"]; hasInflight {
			t.Fatalf("failed project %d must omit inflight: %+v", idx, proj)
		}
	}
}

func TestOverviewSecurityChecks(t *testing.T) {
	h := newHarness(t)
	for _, path := range []string{"/api/overview", "/api/overview/events"} {
		resp := h.do(http.MethodGet, path, "", nil)
		if resp.StatusCode != http.StatusUnauthorized || errorCode(t, resp) != "unauthorized" {
			t.Fatalf("unauthenticated %s status=%d", path, resp.StatusCode)
		}
	}

	h.login()
	for _, path := range []string{"/api/overview", "/api/overview/events"} {
		req, err := http.NewRequest(http.MethodGet, h.server.URL+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Host = "evil.example:9999"
		resp, err := h.client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("bad host %s status=%d, want 403", path, resp.StatusCode)
		}
	}
}

func TestOverviewEventsStreamAndSessionBackend(t *testing.T) {
	overviewPages := make(chan api.EventPage, 4)
	var multi *fakeMultiProjectBackend
	h := newHarnessWrapped(t, func(fb *fakeBackend) Backend {
		multi = &fakeMultiProjectBackend{
			fakeBackend:   fb,
			projects:      []ProjectOption{{ID: fb.project.ID, Name: fb.project.Name, IsLocalCWD: true}},
			overviewPages: overviewPages,
		}
		return multi
	})
	h.login()

	overviewPages <- api.EventPage{
		Cursor: "e1:8",
		Events: []api.Event{{Seq: 8, ProjectID: "p-alpha", Type: api.EventTypeTaskMoved, TaskID: "20261223-a-task", State: "working"}},
	}
	overviewPages <- api.EventPage{Cursor: "e2:1", Reset: true, Events: []api.Event{}}

	resp := h.do(http.MethodGet, "/api/overview/events?cursor=e1:5", "", nil)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
		t.Fatalf("overview events status=%d content-type=%q", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	reader := bufio.NewReader(resp.Body)
	var gotEvents, gotReset bool
	for range 20 {
		line, err := reader.ReadString('\n')
		if err != nil {
			break
		}
		if strings.HasPrefix(line, "event: events") {
			gotEvents = true
		}
		if strings.HasPrefix(line, "event: reset") {
			gotReset = true
			break
		}
	}
	if !gotEvents || !gotReset {
		t.Fatalf("gotEvents=%v gotReset=%v", gotEvents, gotReset)
	}
	multi.mu.Lock()
	calls := append([]api.EventStreamOptions(nil), multi.overviewCalls...)
	multi.mu.Unlock()
	if len(calls) < 2 || calls[0].Cursor != "e1:5" || calls[1].Cursor != "e1:8" {
		t.Fatalf("overview event calls = %+v", calls)
	}

	var seenPath, seenCursor string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/version" {
			writeJSON(w, http.StatusOK, api.VersionInfo{Protocol: api.ProtocolVersion, MinProtocol: api.MinProtocolVersion})
			return
		}
		seenPath = r.URL.Path
		seenCursor = r.URL.Query().Get("cursor")
		writeJSON(w, http.StatusOK, api.EventPage{
			Cursor: "e9:4",
			Events: []api.Event{{Seq: 4, ProjectID: "p-other", Type: api.EventTypeTaskMoved}},
		})
	}))
	defer srv.Close()

	cli, err := client.New(srv.URL, testClientID)
	if err != nil {
		t.Fatal(err)
	}
	sb := NewSessionBackend(&remote.Session{
		ServerURL: srv.URL,
		Client:    cli,
		Project:   cli.Project("p-demo"),
		Info:      api.Project{ID: "p-demo", Name: "demo"},
	}, "/repo/demo").(*sessionBackend)

	page, err := sb.OverviewEventStream(t.Context(), api.EventStreamOptions{Cursor: "e9:2", Wait: 0})
	if err != nil {
		t.Fatal(err)
	}
	if seenPath != "/api/v1/events" || seenCursor != "e9:2" || page.Cursor != "e9:4" || len(page.Events) != 1 {
		t.Fatalf("session OverviewEventStream path=%q cursor=%q page=%+v", seenPath, seenCursor, page)
	}
}

func TestEarliestOverviewCursor(t *testing.T) {
	cases := []struct {
		name    string
		cursors []string
		want    string
	}{
		{name: "empty", cursors: nil, want: ""},
		{name: "min seq same epoch", cursors: []string{"ep1:25", "", "ep1:12", "ep1:19"}, want: "ep1:12"},
		{name: "different epochs forces reset", cursors: []string{"ep1:5", "ep2:3"}, want: ""},
		{name: "unstructured fallback", cursors: []string{"", "cur-a", "cur-b"}, want: "cur-a"},
	}
	for _, tc := range cases {
		if got := earliestOverviewCursor(tc.cursors); got != tc.want {
			t.Errorf("%s: earliestOverviewCursor(%v) = %q, want %q", tc.name, tc.cursors, got, tc.want)
		}
	}
}
