package web

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/hooks"
	"github.com/dualface/kander/v2/internal/menu"
	"github.com/dualface/kander/v2/internal/remote"
)

type fakeReadOnlyProject struct {
	info      ProjectInfo
	list      api.TaskList
	listErr   error
	tasks     map[string]api.Task
	documents map[string]api.Document
	decisions api.DecisionList
	pages     chan api.EventPage
	history   api.EventHistoryPage
}

func (p *fakeReadOnlyProject) Info() ProjectInfo { return p.info }
func (p *fakeReadOnlyProject) List(context.Context, string) (api.TaskList, error) {
	if p.listErr != nil {
		return api.TaskList{}, p.listErr
	}
	return p.list, nil
}
func (p *fakeReadOnlyProject) Task(_ context.Context, id string) (api.Task, error) {
	task, ok := p.tasks[id]
	if !ok {
		return api.Task{}, &api.Error{Code: api.CodeNotFound, Message: "missing " + id}
	}
	return task, nil
}
func (p *fakeReadOnlyProject) Decisions(context.Context, string) (api.DecisionList, error) {
	return p.decisions, nil
}
func (p *fakeReadOnlyProject) Document(_ context.Context, id, path string) (api.Document, error) {
	doc, ok := p.documents[id+"/"+path]
	if !ok {
		return api.Document{}, &api.Error{Code: api.CodeNotFound, Message: "missing " + path}
	}
	return doc, nil
}
func (p *fakeReadOnlyProject) EventStream(ctx context.Context, _ api.EventStreamOptions) (api.EventPage, error) {
	select {
	case page := <-p.pages:
		return page, nil
	case <-ctx.Done():
		return api.EventPage{}, ctx.Err()
	}
}
func (p *fakeReadOnlyProject) EventHistory(context.Context, api.EventHistoryOptions) (api.EventHistoryPage, error) {
	return p.history, nil
}

type fakeMultiProjectBackend struct {
	*fakeBackend
	projects      []ProjectOption
	readonly      map[string]*fakeReadOnlyProject
	openErr       map[string]error
	overviewPages chan api.EventPage
	overviewErr   chan error
	overviewCalls []api.EventStreamOptions
}

func (b *fakeMultiProjectBackend) ListProjects(context.Context) []ProjectOption {
	return b.projects
}

func (b *fakeMultiProjectBackend) OpenReadOnlyProject(_ context.Context, ref string) (ReadOnlyProject, bool, error) {
	if err := b.openErr[ref]; err != nil {
		return nil, false, err
	}
	for _, ro := range b.readonly {
		if ro.info.ID == ref || ro.info.Name == ref {
			return ro, true, nil
		}
	}
	return nil, false, nil
}

func (b *fakeMultiProjectBackend) OverviewEventStream(ctx context.Context, options api.EventStreamOptions) (api.EventPage, error) {
	b.mu.Lock()
	b.overviewCalls = append(b.overviewCalls, options)
	b.mu.Unlock()
	if b.overviewPages == nil && b.overviewErr == nil {
		return b.EventStream(ctx, options)
	}
	select {
	case page := <-b.overviewPages:
		return page, nil
	case err := <-b.overviewErr:
		return api.EventPage{}, err
	case <-ctx.Done():
		return api.EventPage{}, ctx.Err()
	}
}

func (b *fakeMultiProjectBackend) OpenOptionsSession() (*menu.Session, error) {
	return nil, newStatusError(http.StatusInternalServerError, "unexpected", "options session must not open for readonly project")
}
func (b *fakeMultiProjectBackend) OptionsPolicy(context.Context) (config.PolicySnapshot, error) {
	return config.PolicySnapshot{}, nil
}
func (b *fakeMultiProjectBackend) WriteOptionsPolicy(context.Context, uint64, json.RawMessage) (config.PolicySnapshot, error) {
	return config.PolicySnapshot{}, nil
}

func TestSessionBackendProjectsDiscoveryViaHostRecord(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		names := map[string]string{"p-demo": "demo", "p-00000000000000aa": "alpha", "p-00000000000000bb": "beta"}
		if id := strings.TrimPrefix(r.URL.Path, "/api/v1/projects/"); r.Method == http.MethodGet && names[id] != "" {
			writeJSON(w, http.StatusOK, api.Project{ID: id, Name: names[id]})
			return
		}
		if r.Method == http.MethodGet && r.URL.Path == "/api/v1/projects/p-00000000000000aa/tasks" {
			writeJSON(w, http.StatusOK, api.TaskList{Cursor: "c-alpha", Tasks: []api.TaskSummary{{TaskID: "20261217-alpha-task", Title: "Alpha card", State: "todo"}}})
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()

	home := t.TempDir()
	now := time.Now().UTC()
	for _, entry := range []struct {
		url, id, name, root string
	}{
		{server.URL, "p-demo", "demo", "/repo/demo"},
		{strings.ToUpper(server.URL) + "/", "p-00000000000000aa", "old-alpha", "/repo/alpha"},
		{server.URL, "p-00000000000000bb", "beta", "/repo/beta"},
		{server.URL, api.ProjectID("deleted-proj"), "deleted-proj", "/repo/deleted"},
		{"http://127.0.0.1:9999", api.ProjectID("other-server"), "other-server", "/repo/other"},
	} {
		if _, err := remote.RegisterProject(home, entry.url, entry.id, entry.name, entry.root, now); err != nil {
			t.Fatal(err)
		}
	}

	cli, err := client.New(server.URL, testClientID)
	if err != nil {
		t.Fatal(err)
	}
	sess := &remote.Session{
		ServerURL: server.URL,
		Client:    cli,
		Project:   cli.Project("p-demo"),
		Info:      api.Project{ID: "p-demo", Name: "demo"},
		Home:      home,
	}
	sb := NewSessionBackend(sess, "/repo/demo").(*sessionBackend)

	projects := sb.ListProjects(t.Context())
	if len(projects) != 3 {
		t.Fatalf("projects = %+v", projects)
	}
	if projects[0] != (ProjectOption{ID: "p-demo", Name: "demo", IsLocalCWD: true}) {
		t.Fatalf("first project must be active cwd: %+v", projects[0])
	}
	if projects[1].Name != "alpha" || projects[1].ID != "p-00000000000000aa" || projects[1].IsLocalCWD {
		t.Fatalf("second project = %+v", projects[1])
	}
	if projects[2].Name != "beta" || projects[2].ID != "p-00000000000000bb" || projects[2].IsLocalCWD {
		t.Fatalf("third project = %+v", projects[2])
	}

	ro, found, err := sb.OpenReadOnlyProject(t.Context(), "p-00000000000000aa")
	if err != nil || !found || ro.Info().Name != "alpha" {
		t.Fatalf("open by id = %v %v %v", ro, found, err)
	}
	list, err := ro.List(t.Context(), "")
	if err != nil || len(list.Tasks) != 1 || list.Tasks[0].TaskID != "20261217-alpha-task" {
		t.Fatalf("readonly list = %+v %v", list, err)
	}
	if _, found, err := sb.OpenReadOnlyProject(t.Context(), "other-server"); err != nil || found {
		t.Fatalf("other-server must not open: found=%v err=%v", found, err)
	}
}

func TestReadOnlyProjectReadsAndNeverObservesLocalAgents(t *testing.T) {
	now := time.Now().UTC()
	ro := &fakeReadOnlyProject{
		info: ProjectInfo{ID: "p-00000000000000aa", Name: "alpha", ServerURL: "http://127.0.0.1:7979"},
		list: api.TaskList{
			ObservedAt: now,
			Cursor:     "ro-cur-1",
			Tasks: []api.TaskSummary{
				{
					TaskID: "20261217-ro-task", Title: "RO working", State: "working", Revision: 4,
					Owner: "codex", Window: "herdr-core:t8", Session: "codex s1",
					Claim: &api.ClaimView{
						ClientID: testClientID, Owner: "codex", Status: api.ClaimActive,
						Observation: &api.AgentObservation{Status: "alive", RuntimeState: "working", Reason: "remote obs", ObservedAt: now},
					},
				},
			},
		},
		tasks: map[string]api.Task{
			"20261217-ro-task": {
				TaskID: "20261217-ro-task", State: "backlog", Revision: 4, ObservedAt: now,
				Text:  "# RO Card\n\n- TYPE: Feature\n- SIZE: small\n- WINDOW: herdr-core:t8\n\n## GOAL\n\nRead only.",
				Claim: &api.ClaimView{ClientID: testClientID, Owner: "codex", Status: api.ClaimActive},
			},
		},
		documents: map[string]api.Document{
			"20261217-ro-task/plan.md": {Path: "plan.md", Text: "# RO Plan", SHA256: "deadbeef", ExpectedRevision: 4},
		},
		decisions: api.DecisionList{Decisions: []api.DecisionRecord{{ID: "d-ro", Kind: api.DecisionLeader}}},
		pages:     make(chan api.EventPage, 4),
		history:   api.EventHistoryPage{HeadSeq: 12, Events: []api.Event{{Seq: 12, Type: "task.moved", TaskID: "20261217-ro-task"}}},
	}

	h := newHarnessWrapped(t, func(fb *fakeBackend) Backend {
		fb.local["20261217-ro-task"] = true
		return &fakeMultiProjectBackend{
			fakeBackend: fb,
			projects: []ProjectOption{
				{ID: fb.project.ID, Name: fb.project.Name, IsLocalCWD: true},
				{ID: ro.info.ID, Name: ro.info.Name, IsLocalCWD: false},
			},
			readonly: map[string]*fakeReadOnlyProject{ro.info.ID: ro},
		}
	})
	h.login()

	var meta MetaResponse
	getJSON(t, h, "/api/meta", &meta)
	if len(meta.Projects) != 2 || !meta.Projects[0].IsLocalCWD || meta.Projects[1].ID != "p-00000000000000aa" || meta.Projects[1].IsLocalCWD {
		t.Fatalf("meta projects = %+v", meta.Projects)
	}

	for _, ref := range []string{"alpha", "p-00000000000000aa"} {
		var board BoardResponse
		resp := getJSON(t, h, "/api/projects/"+ref+"/board", &board)
		if resp.StatusCode != http.StatusOK || board.Project != "alpha" || len(board.Tasks) != 1 {
			t.Fatalf("ro board (%s) = %d %+v", ref, resp.StatusCode, board)
		}
		card := board.Tasks[0]
		if card.Local || card.AgentStatus == nil || card.AgentStatus.Class != "working" || card.AgentStatus.Reason != "remote obs" {
			t.Fatalf("ro card = %+v status=%+v", card, card.AgentStatus)
		}
	}
	if len(h.backend.observeSeen) != 0 {
		t.Fatalf("ObserveAgents must never be called for read-only project: %+v", h.backend.observeSeen)
	}

	resp := h.do(http.MethodGet, "/api/projects/p-00000000000000aa/tasks/20261217-ro-task", "", nil)
	raw, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("ro detail status = %d", resp.StatusCode)
	}
	var detail TaskDetail
	if err := json.Unmarshal(raw, &detail); err != nil {
		t.Fatal(err)
	}
	if detail.Local || len(detail.AvailableActions) != 0 || !strings.Contains(string(raw), `"available_actions":[]`) || detail.StartProblem != "" || detail.TalkPrompt != "" {
		t.Fatalf("ro detail = %+v raw=%s", detail, raw)
	}
	if len(detail.Decisions) != 1 || detail.Decisions[0].ID != "d-ro" || len(detail.Documents) != 2 {
		t.Fatalf("ro detail docs/decisions = %+v %+v", detail.Documents, detail.Decisions)
	}

	var doc DocumentResponse
	if r := getJSON(t, h, "/api/projects/p-00000000000000aa/tasks/20261217-ro-task/documents/plan.md", &doc); r.StatusCode != http.StatusOK || doc.Text != "# RO Plan" {
		t.Fatalf("ro doc = %d %+v", r.StatusCode, doc)
	}

	var history api.EventHistoryPage
	if r := getJSON(t, h, "/api/projects/alpha/events/history", &history); r.StatusCode != http.StatusOK || len(history.Events) != 1 || history.Events[0].Seq != 12 {
		t.Fatalf("ro history = %d %+v", r.StatusCode, history)
	}

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, h.server.URL+"/api/projects/p-00000000000000aa/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	sseResp, err := (&http.Client{Jar: h.client.Jar}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer sseResp.Body.Close()
	if sseResp.StatusCode != http.StatusOK {
		t.Fatalf("ro sse status = %d", sseResp.StatusCode)
	}
	ro.pages <- api.EventPage{Cursor: "ro-c2", Events: []api.Event{{Seq: 13, Type: "task.moved", TaskID: "20261217-ro-task"}}}
	reader := &sseReader{scanner: bufio.NewScanner(sseResp.Body)}
	ev, data := reader.next(t)
	if ev != "events" || !strings.Contains(data, "20261217-ro-task") {
		t.Fatalf("ro sse event = %s %s", ev, data)
	}

	var activeByID BoardResponse
	if r := getJSON(t, h, "/api/projects/p-demo/board", &activeByID); r.StatusCode != http.StatusOK || activeByID.Project != "demo" {
		t.Fatalf("active by id = %d %+v", r.StatusCode, activeByID)
	}

	for _, suffix := range []string{"/board", "/tasks/20261217-ro-task", "/tasks/20261217-ro-task/documents/plan.md", "/events/history", "/events"} {
		unknown := h.do(http.MethodGet, "/api/projects/ghost"+suffix, "", nil)
		if unknown.StatusCode != http.StatusNotFound || errorCode(t, unknown) != "not_found" {
			t.Errorf("unknown read %s status = %d", suffix, unknown.StatusCode)
		}
	}
}

func TestReadOnlyProjectRefusesAllLocalWriteRoutes(t *testing.T) {
	ro := &fakeReadOnlyProject{info: ProjectInfo{ID: "p-00000000000000aa", Name: "alpha", ServerURL: "http://127.0.0.1:7979"}}
	h := newHarnessWrapped(t, func(fb *fakeBackend) Backend {
		return &fakeMultiProjectBackend{
			fakeBackend: fb,
			projects: []ProjectOption{
				{ID: fb.project.ID, Name: fb.project.Name, IsLocalCWD: true},
				{ID: ro.info.ID, Name: ro.info.Name, IsLocalCWD: false},
			},
			readonly: map[string]*fakeReadOnlyProject{ro.info.ID: ro},
		}
	})
	h.login()

	type checkCase struct {
		method string
		path   func(project string) string
		body   string
	}
	cases := []checkCase{
		{http.MethodGet, func(p string) string { return "/api/projects/" + p + "/tasks/20261217-a-task/start-preview" }, ""},
		{http.MethodPost, func(p string) string { return "/api/projects/" + p + "/tasks/20261217-a-task/start" }, `{"expected_revision":1}`},
		{http.MethodPost, func(p string) string { return "/api/projects/" + p + "/tasks/20261217-a-task/move" }, `{"action":"pick","expected_revision":1}`},
		{http.MethodPost, func(p string) string { return "/api/projects/" + p + "/tasks/20261217-a-task/focus" }, `{}`},
		{http.MethodGet, func(p string) string { return "/api/projects/" + p + "/chat/preview" }, ""},
		{http.MethodPost, func(p string) string { return "/api/projects/" + p + "/chat/start" }, `{"message":"hi"}`},
		{http.MethodGet, func(p string) string { return "/api/projects/" + p + "/issues" }, ""},
		{http.MethodGet, func(p string) string { return "/api/projects/" + p + "/issues/42" }, ""},
		{http.MethodPost, func(p string) string { return "/api/projects/" + p + "/issues/42/import" }, `{}`},
		{http.MethodPost, func(p string) string { return "/api/projects/" + p + "/issues/42/takeover" }, `{}`},
		{http.MethodPost, func(p string) string { return "/api/projects/" + p + "/issues/42/refine" }, `{}`},
		{http.MethodPost, func(p string) string { return "/api/projects/" + p + "/issues/42/result" }, `{}`},
		{http.MethodGet, func(p string) string { return "/api/options?scope=project&project=" + p }, ""},
		{http.MethodPut, func(p string) string { return "/api/options" }, `{"scope":"project","project":"PROJECT","changes":[{"id":"general.language","value":"en"}]}`},
		{http.MethodPost, func(p string) string { return "/api/options/reset-project" }, `{"project":"PROJECT"}`},
	}

	send := func(method, path, body string) *http.Response {
		if method == http.MethodGet {
			return h.do(http.MethodGet, path, "", nil)
		}
		return h.do(method, path, body, map[string]string{
			"Content-Type": "application/json",
			csrfHeader:     h.guard.csrfToken,
			"Origin":       h.server.URL,
		})
	}

	for _, c := range cases {
		for _, roRef := range []string{"alpha", "p-00000000000000aa"} {
			body := strings.ReplaceAll(c.body, "PROJECT", roRef)
			resp := send(c.method, c.path(roRef), body)
			if resp.StatusCode != http.StatusForbidden || errorCode(t, resp) != "readonly_project" {
				t.Errorf("readonly %s %s (%s): status = %d", c.method, c.path(roRef), roRef, resp.StatusCode)
			}
		}
		body := strings.ReplaceAll(c.body, "PROJECT", "ghost")
		resp := send(c.method, c.path("ghost"), body)
		if resp.StatusCode != http.StatusNotFound || errorCode(t, resp) != "not_found" {
			t.Errorf("unknown %s %s: status = %d", c.method, c.path("ghost"), resp.StatusCode)
		}
	}
}

func TestSessionBackendListsAndOpensServerProjectsWithoutHostRecord(t *testing.T) {
	now := time.Now().UTC()
	taskID := "20261218-remote-task"
	var eventSent bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/version":
			writeJSON(w, http.StatusOK, api.VersionInfo{Protocol: api.ProtocolVersion, MinProtocol: api.MinProtocolVersion, ServerVersion: "test"})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/projects" && !r.URL.Query().Has("name"):
			writeJSON(w, http.StatusOK, api.ProjectList{
				Projects: []api.Project{
					{ID: "p-zebra", Name: "zebra"},
					{ID: "p-demo", Name: "demo"},
					{ID: "p-00000000000000aa", Name: "alpha"},
					{ID: "p-00000000000000aa", Name: "alpha"},
					{ID: "", Name: "broken"},
				},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/projects" && r.URL.Query().Has("name"):
			switch r.URL.Query().Get("name") {
			case "demo":
				writeJSON(w, http.StatusOK, api.Project{ID: "p-demo", Name: "demo"})
			case "alpha":
				writeJSON(w, http.StatusOK, api.Project{ID: "p-00000000000000aa", Name: "alpha"})
			case "zebra":
				writeJSON(w, http.StatusOK, api.Project{ID: "p-zebra", Name: "zebra"})
			default:
				writeJSON(w, http.StatusNotFound, api.Error{Code: api.CodeNotFound, Message: "missing"})
			}
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/projects/p-00000000000000aa/tasks":
			writeJSON(w, http.StatusOK, api.TaskList{
				ObservedAt: now,
				Cursor:     "1:1",
				Tasks:      []api.TaskSummary{{TaskID: taskID, Title: "Remote card", State: "todo", Revision: 3}},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/projects/p-00000000000000aa/tasks/"+taskID:
			writeJSON(w, http.StatusOK, api.Task{
				TaskID:     taskID,
				State:      "todo",
				Revision:   3,
				ObservedAt: now,
				Text:       "# Remote card\n\n- TYPE: Feature\n- SIZE: small\n- DIFFICULTY: standard\n- RISK: low\n- SCALE: M\n\n## GOAL\n\nBrowse remote project.",
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/projects/p-00000000000000aa/tasks/"+taskID+"/decisions":
			writeJSON(w, http.StatusOK, api.DecisionList{Decisions: []api.DecisionRecord{{ID: "d-1", Kind: api.DecisionLeader}}})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/projects/p-00000000000000aa/tasks/"+taskID+"/documents/plan.md":
			writeJSON(w, http.StatusOK, api.Document{Path: "plan.md", Text: "# Remote Plan", SHA256: "abc", ExpectedRevision: 3})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/projects/p-00000000000000aa/events/history":
			writeJSON(w, http.StatusOK, api.EventHistoryPage{HeadSeq: 5, Events: []api.Event{{Seq: 5, Type: "task.moved", TaskID: taskID}}})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/projects/p-00000000000000aa/events":
			if !eventSent {
				eventSent = true
				writeJSON(w, http.StatusOK, api.EventPage{Cursor: "1:6", Events: []api.Event{{Seq: 6, Type: "task.moved", TaskID: taskID}}})
				return
			}
			<-r.Context().Done()
		default:
			writeJSON(w, http.StatusNotFound, api.Error{Code: api.CodeNotFound, Message: "missing"})
		}
	}))
	defer srv.Close()

	cli, err := client.New(srv.URL, testClientID)
	if err != nil {
		t.Fatal(err)
	}
	sess := &remote.Session{
		ServerURL: srv.URL,
		Client:    cli,
		Project:   cli.Project("p-demo"),
		Info:      api.Project{ID: "p-demo", Name: "demo"},
		Home:      t.TempDir(),
	}

	h := newHarnessWrapped(t, func(*fakeBackend) Backend {
		return NewSessionBackend(sess, "/repo/demo")
	})
	h.login()

	var meta MetaResponse
	if resp := getJSON(t, h, "/api/meta", &meta); resp.StatusCode != http.StatusOK {
		t.Fatalf("meta status = %d", resp.StatusCode)
	}
	wantProjects := []ProjectOption{
		{ID: "p-demo", Name: "demo", IsLocalCWD: true},
		{ID: "p-00000000000000aa", Name: "alpha", IsLocalCWD: false},
		{ID: "p-zebra", Name: "zebra", IsLocalCWD: false},
	}
	if len(meta.Projects) != len(wantProjects) {
		t.Fatalf("meta.Projects = %+v, want %+v", meta.Projects, wantProjects)
	}
	for i, want := range wantProjects {
		if meta.Projects[i] != want {
			t.Fatalf("meta.Projects[%d] = %+v, want %+v", i, meta.Projects[i], want)
		}
	}

	for _, ref := range []string{"alpha", "p-00000000000000aa"} {
		var board BoardResponse
		if resp := getJSON(t, h, "/api/projects/"+ref+"/board", &board); resp.StatusCode != http.StatusOK || board.Project != "alpha" || len(board.Tasks) != 1 || board.Tasks[0].TaskID != taskID {
			t.Fatalf("board(%s) = %d %+v", ref, resp.StatusCode, board)
		}
		var detail TaskDetail
		if resp := getJSON(t, h, "/api/projects/"+ref+"/tasks/"+taskID, &detail); resp.StatusCode != http.StatusOK || detail.Local || len(detail.AvailableActions) != 0 || len(detail.Decisions) != 1 {
			t.Fatalf("detail(%s) = %d %+v", ref, resp.StatusCode, detail)
		}
		var doc DocumentResponse
		if resp := getJSON(t, h, "/api/projects/"+ref+"/tasks/"+taskID+"/documents/plan.md", &doc); resp.StatusCode != http.StatusOK || doc.Text != "# Remote Plan" {
			t.Fatalf("doc(%s) = %d %+v", ref, resp.StatusCode, doc)
		}
		var history api.EventHistoryPage
		if resp := getJSON(t, h, "/api/projects/"+ref+"/events/history", &history); resp.StatusCode != http.StatusOK || len(history.Events) != 1 || history.Events[0].Seq != 5 {
			t.Fatalf("history(%s) = %d %+v", ref, resp.StatusCode, history)
		}
		for _, write := range []struct {
			path string
			body string
		}{
			{"/api/projects/" + ref + "/tasks/" + taskID + "/move", `{"action":"pick","expected_revision":3}`},
			{"/api/projects/" + ref + "/tasks/" + taskID + "/start", `{"expected_revision":3}`},
			{"/api/projects/" + ref + "/chat/start", `{"message":"hi"}`},
		} {
			resp := h.post(write.path, write.body)
			if resp.StatusCode != http.StatusForbidden || errorCode(t, resp) != "readonly_project" {
				t.Fatalf("write %s: status = %d", write.path, resp.StatusCode)
			}
		}
	}

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, h.server.URL+"/api/projects/p-00000000000000aa/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	sseResp, err := (&http.Client{Jar: h.client.Jar}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer sseResp.Body.Close()
	if sseResp.StatusCode != http.StatusOK {
		t.Fatalf("sse status = %d", sseResp.StatusCode)
	}
	reader := &sseReader{scanner: bufio.NewScanner(sseResp.Body)}
	ev, data := reader.next(t)
	if ev != "events" || !strings.Contains(data, taskID) {
		t.Fatalf("sse event = %s %s", ev, data)
	}

	unknownRead := h.do(http.MethodGet, "/api/projects/ghost/board", "", nil)
	if unknownRead.StatusCode != http.StatusNotFound || errorCode(t, unknownRead) != "not_found" {
		t.Fatalf("unknown read status = %d", unknownRead.StatusCode)
	}
	unknownWrite := h.post("/api/projects/ghost/tasks/"+taskID+"/move", `{"action":"pick","expected_revision":3}`)
	if unknownWrite.StatusCode != http.StatusNotFound || errorCode(t, unknownWrite) != "not_found" {
		t.Fatalf("unknown write status = %d", unknownWrite.StatusCode)
	}
}

func TestSessionBackendListProjectsFallbackKeepsActiveWhenHostRecordMissing(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusNotFound, api.Error{Code: api.CodeNotFound, Message: "project  is not registered"})
	}))
	defer srv.Close()

	cli, err := client.New(srv.URL, testClientID)
	if err != nil {
		t.Fatal(err)
	}
	sess := &remote.Session{
		ServerURL: srv.URL,
		Client:    cli,
		Project:   cli.Project("p-demo"),
		Info:      api.Project{ID: "p-demo", Name: "demo"},
		Home:      t.TempDir(),
	}
	sb := NewSessionBackend(sess, "/repo/demo").(*sessionBackend)

	projects := sb.ListProjects(t.Context())
	if len(projects) != 1 || projects[0] != (ProjectOption{ID: "p-demo", Name: "demo", IsLocalCWD: true}) {
		t.Fatalf("fallback projects = %+v", projects)
	}
}

func TestSessionBackendFallsBackToHostRecordWhenProjectListTimesOut(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/projects" && !r.URL.Query().Has("name"):
			<-r.Context().Done()
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/projects/p-00000000000000aa":
			writeJSON(w, http.StatusOK, api.Project{ID: "p-00000000000000aa", Name: "alpha"})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/projects/p-00000000000000aa/tasks":
			writeJSON(w, http.StatusOK, api.TaskList{Cursor: "1:1", Tasks: []api.TaskSummary{{TaskID: "20261218-alpha-task", Title: "Alpha card", State: "todo"}}})
		default:
			writeJSON(w, http.StatusNotFound, api.Error{Code: api.CodeNotFound, Message: "missing"})
		}
	}))
	defer srv.Close()

	home := t.TempDir()
	now := time.Now().UTC()
	if _, err := remote.RegisterProject(home, srv.URL, "p-00000000000000aa", "alpha", "/repo/alpha", now); err != nil {
		t.Fatal(err)
	}

	cli, err := client.New(srv.URL, testClientID)
	if err != nil {
		t.Fatal(err)
	}
	sess := &remote.Session{
		ServerURL: srv.URL,
		Client:    cli,
		Project:   cli.Project("p-demo"),
		Info:      api.Project{ID: "p-demo", Name: "demo"},
		Home:      home,
	}
	sb := NewSessionBackend(sess, "/repo/demo").(*sessionBackend)

	ctx, cancel := context.WithTimeout(t.Context(), 400*time.Millisecond)
	defer cancel()
	projects := sb.ListProjects(ctx)
	if len(projects) != 2 || projects[0] != (ProjectOption{ID: "p-demo", Name: "demo", IsLocalCWD: true}) || projects[1] != (ProjectOption{ID: "p-00000000000000aa", Name: "alpha", IsLocalCWD: false}) {
		t.Fatalf("projects after list timeout = %+v", projects)
	}

	openCtx, openCancel := context.WithTimeout(t.Context(), 400*time.Millisecond)
	defer openCancel()
	ro, found, err := sb.OpenReadOnlyProject(openCtx, "alpha")
	if err != nil || !found || ro.Info().ID != "p-00000000000000aa" {
		t.Fatalf("OpenReadOnlyProject after list timeout = %v %v %v", ro, found, err)
	}
	list, err := ro.List(t.Context(), "")
	if err != nil || len(list.Tasks) != 1 || list.Tasks[0].TaskID != "20261218-alpha-task" {
		t.Fatalf("readonly list after fallback = %+v %v", list, err)
	}
}

func TestHookTestEventUsesTheRealProjectID(t *testing.T) {
	home := t.TempDir()
	const url, active, other = "http://127.0.0.1:7979", "p-00000000000000aa", "p-00000000000000bb"
	if _, err := remote.RegisterProject(home, url, other, "chess", "/repo/chess", time.Now()); err != nil {
		t.Fatal(err)
	}
	m := newHookManager(ProjectInfo{ID: active, Name: "golf", ServerURL: url})
	m.clientHome = func() (string, error) { return home, nil }
	for project, want := range map[string]string{"golf": active, "chess": other, other: other, "demo": api.ProjectID("demo")} {
		if ev, err := m.buildTestEvent(hooks.Definition{}, &hookTestEvent{Project: project}); err != nil || ev.ProjectID != want {
			t.Fatalf("%s: project ID %s, want %s: %v", project, ev.ProjectID, want, err)
		}
	}
	if _, err := remote.RegisterProject(home, url, "p-00000000000000cc", "chess", "/repo/new-chess", time.Now()); err != nil {
		t.Fatal(err)
	}
	if ev, err := m.buildTestEvent(hooks.Definition{}, &hookTestEvent{Project: "chess"}); err == nil {
		t.Fatalf("two registrations named chess resolved to %s", ev.ProjectID)
	}
	if ev, err := m.buildTestEvent(hooks.Definition{}, &hookTestEvent{Project: other}); err != nil || ev.ProjectID != other {
		t.Fatalf("the project ID was not used: %s %v", ev.ProjectID, err)
	}
	m.project.Name = "p-00000000000000dd"
	if ev, err := m.buildTestEvent(hooks.Definition{}, &hookTestEvent{Project: m.project.Name}); err != nil || ev.ProjectID != active {
		t.Fatalf("the active project name was read as an ID: %s %v", ev.ProjectID, err)
	}
}
