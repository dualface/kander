package tui

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/liveness"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/server"
	"github.com/dualface/kander/v2/internal/testassert"
)

type stubOverviewSource struct {
	mu       sync.Mutex
	projects []api.Project
	projErr  error
	pages    map[string][]api.TaskList
	errs     map[string]error
	calls    map[string]int
	onList   func(ctx context.Context, projectID, state string)
}

func (s *stubOverviewSource) Projects(ctx context.Context) (api.ProjectList, error) {
	if s.projErr != nil {
		return api.ProjectList{}, s.projErr
	}
	return api.ProjectList{Projects: slices.Clone(s.projects)}, nil
}

func (s *stubOverviewSource) ListTasks(ctx context.Context, projectID string, options api.TaskListOptions) (api.TaskList, error) {
	if s.onList != nil {
		s.onList(ctx, projectID, options.State)
	}
	if ctx.Err() != nil {
		return api.TaskList{}, ctx.Err()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.calls == nil {
		s.calls = map[string]int{}
	}
	pageIdx := s.calls[projectID]
	s.calls[projectID] = pageIdx + 1
	if err := s.errs[projectID]; err != nil {
		return api.TaskList{}, err
	}
	if listPages := s.pages[projectID]; pageIdx < len(listPages) {
		return listPages[pageIdx], nil
	}
	return api.TaskList{}, nil
}

func newOverviewTestApp(t *testing.T, tasks []Task) *App {
	t.Helper()
	preserveLanguageSelection(t)
	config.BindConfigLanguage(&config.Config{Language: "en"})
	app := newApp(false, 30, tuiPageContext(), nil, nil, "dark", 3, nil, nil)
	app.Width, app.Height = 100, 24
	app.Model.SetBoard(BoardPayload{Tasks: tasks, GeneratedAt: "2026-12-19 14:00:00"})
	return app
}

func runSingleCmd(t *testing.T, cmd tea.Cmd) tea.Msg {
	t.Helper()
	testassert.NotNil(t, cmd, "expected scheduled tea.Cmd")
	msg := cmd()
	if batch, ok := msg.(tea.BatchMsg); ok {
		for _, sub := range batch {
			if sub == nil {
				continue
			}
			inner := sub()
			if wm, ok := inner.(workMsg); ok {
				if _, isOverview := wm.payload.(overviewReadResult); isOverview {
					return wm
				}
			}
		}
	}
	return msg
}

func TestLoadServerOverviewCrossProjectSameIDAndStateFilter(t *testing.T) {
	now := time.Date(2026, 12, 19, 14, 30, 0, 0, time.UTC)
	var queriedStates []string
	var stateMu sync.Mutex
	src := &stubOverviewSource{
		projects: []api.Project{
			{ID: "p-gamma", Name: "gamma"},
			{ID: "p-delta", Name: "delta"},
			{ID: "p-beta", Name: "beta"},
			{ID: "p-alpha", Name: "alpha"},
			{ID: "p-alpha", Name: "alpha"},
		},
		onList: func(_ context.Context, _, state string) {
			stateMu.Lock()
			queriedStates = append(queriedStates, state)
			stateMu.Unlock()
		},
		pages: map[string][]api.TaskList{
			"p-alpha": {
				{
					ObservedAt: now,
					Tasks: []api.TaskSummary{
						{
							TaskID:   "20261219-shared-task",
							Title:    "Alpha shared work",
							State:    "working",
							Owner:    "agy-1",
							Revision: 2,
							Claim: &api.ClaimView{
								ClientID:  "c-0123456789ab-lab5900",
								Owner:     "agy-1",
								Status:    api.ClaimActive,
								RenewedAt: now.Add(-5 * time.Second),
								ExpiresAt: now.Add(55 * time.Second),
								Observation: &api.AgentObservation{
									Status:       "alive",
									RuntimeState: "working",
									ObservedAt:   now.Add(-2 * time.Second),
								},
							},
						},
						{
							TaskID: "20261219-ignored-todo",
							Title:  "Should not count",
							State:  "todo",
						},
						{
							TaskID:   "20261219-alpha-review",
							Title:    "Alpha review work",
							State:    "review",
							Owner:    "codex",
							Revision: 5,
							Claim: &api.ClaimView{
								ClientID:  "c-abcdef012345-center5900",
								Owner:     "codex",
								Status:    api.ClaimActive,
								RenewedAt: now.Add(-5 * time.Second),
								ExpiresAt: now.Add(55 * time.Second),
								Observation: &api.AgentObservation{
									Status:       "alive",
									RuntimeState: "blocked",
									ObservedAt:   now.Add(-1 * time.Second),
								},
							},
						},
						{
							TaskID: "20261219-ignored-done",
							Title:  "Done card",
							State:  "done",
						},
					},
				},
			},
			"p-beta": {
				{
					ObservedAt: now,
					NextCursor: "page-2",
					Tasks: []api.TaskSummary{
						{
							TaskID:   "20261219-shared-task",
							Title:    "Beta shared work",
							State:    "working",
							Owner:    "claude",
							Revision: 1,
						},
						{
							TaskID:   "20261219-transitioned-task",
							Title:    "Moved mid-read",
							State:    "review",
							Owner:    "agy-2",
							Revision: 3,
						},
					},
				},
				{
					ObservedAt: now.Add(time.Second),
					Tasks: []api.TaskSummary{
						{
							TaskID:   "20261219-transitioned-task",
							Title:    "Moved mid-read",
							State:    "working",
							Owner:    "agy-2",
							Revision: 4,
						},
					},
				},
			},
		},
		errs: map[string]error{
			"p-delta": errors.New("not_ready: opening board"),
		},
	}

	snap, err := loadServerOverview(t.Context(), src, "p-alpha", "http://127.0.0.1:7979", func() time.Time { return now })
	testassert.NoErr(t, err)
	for _, state := range queriedStates {
		testassert.Eq(t, state, "", "each project must use a single unfiltered summary query")
	}
	testassert.Eq(t, src.calls["p-alpha"], 1, "unpaginated project must issue exactly one list call")
	testassert.Eq(t, len(snap.Projects), 4, "duplicate project IDs must be deduplicated")
	testassert.Eq(t, snap.WorkingCount, 3, "expected 3 working tasks across alpha and beta (including review->working transition)")
	testassert.Eq(t, snap.ReviewCount, 1, "expected 1 review task")
	testassert.Eq(t, snap.FailedCount, 1, "expected 1 failed project")

	testassert.Eq(t, snap.Projects[0].Name, "alpha")
	testassert.Eq(t, snap.Projects[1].Name, "beta")
	testassert.Eq(t, snap.Projects[2].Name, "delta")
	testassert.Eq(t, snap.Projects[3].Name, "gamma")

	testassert.Eq(t, snap.Projects[0].WorkingCount, 1)
	testassert.Eq(t, snap.Projects[0].ReviewCount, 1)
	testassert.Eq(t, len(snap.Projects[0].Tasks), 2)
	testassert.Eq(t, snap.Projects[0].Tasks[0].ProjectID, "p-alpha")
	testassert.NotNil(t, snap.Projects[0].Tasks[0].AgentObservation)
	class0, ok0 := overviewAgentClass(snap.Projects[0].Tasks[0])
	testassert.True(t, ok0)
	testassert.Eq(t, class0, agentWorking)
	class1, ok1 := overviewAgentClass(snap.Projects[0].Tasks[1])
	testassert.True(t, ok1)
	testassert.Eq(t, class1, agentBlocked)

	testassert.Eq(t, snap.Projects[1].WorkingCount, 2)
	testassert.Eq(t, snap.Projects[1].ReviewCount, 0)
	testassert.Eq(t, len(snap.Projects[1].Tasks), 2, "intra-project moved task must not be double-counted or dropped")
	testassert.Eq(t, snap.Projects[1].Tasks[0].TaskID, "20261219-shared-task")
	testassert.Eq(t, snap.Projects[1].Tasks[0].State, "working")
	testassert.Eq(t, snap.Projects[1].Tasks[1].TaskID, "20261219-transitioned-task")
	testassert.Eq(t, snap.Projects[1].Tasks[1].State, "working")

	testassert.Contains(t, snap.Projects[2].Err, "not_ready")
	testassert.Eq(t, len(snap.Projects[2].Tasks), 0)
	testassert.Eq(t, snap.Projects[3].Err, "")
	testassert.Eq(t, len(snap.Projects[3].Tasks), 0)
}

func TestLoadServerOverviewBoundsConcurrency(t *testing.T) {
	projects := make([]api.Project, 12)
	for i := range projects {
		projects[i] = api.Project{ID: "p-" + itoa(i), Name: "proj-" + itoa(i)}
	}
	var current, peak atomic.Int32
	src := &stubOverviewSource{
		projects: projects,
		onList: func(_ context.Context, _, _ string) {
			n := current.Add(1)
			for {
				prev := peak.Load()
				if n <= prev || peak.CompareAndSwap(prev, n) {
					break
				}
			}
			time.Sleep(5 * time.Millisecond)
			current.Add(-1)
		},
	}
	snap, err := loadServerOverview(t.Context(), src, "", "http://127.0.0.1:7979", time.Now)
	testassert.NoErr(t, err)
	testassert.Eq(t, len(snap.Projects), 12)
	testassert.True(t, peak.Load() <= overviewMaxConcurrency, "concurrency %d exceeded limit %d", peak.Load(), overviewMaxConcurrency)
}

func executeNonTickWork(cmd tea.Cmd) []workMsg {
	if cmd == nil {
		return nil
	}
	msg := cmd()
	var out []workMsg
	if batch, ok := msg.(tea.BatchMsg); ok {
		for index, sub := range batch {
			if index == 0 || sub == nil {
				continue
			}
			out = append(out, executeWorkCmd(sub)...)
		}
		return out
	}
	if wm, ok := msg.(workMsg); ok {
		out = append(out, wm)
	}
	return out
}

func executeWorkCmd(cmd tea.Cmd) []workMsg {
	if cmd == nil {
		return nil
	}
	msg := cmd()
	switch m := msg.(type) {
	case workMsg:
		return []workMsg{m}
	case tea.BatchMsg:
		var out []workMsg
		for _, sub := range m {
			out = append(out, executeWorkCmd(sub)...)
		}
		return out
	}
	return nil
}

func TestLoadServerOverviewDoesNotBorrowBoardAgentStatusOrProbeTerminals(t *testing.T) {
	now := time.Date(2026, 12, 19, 14, 0, 0, 0, time.UTC)
	app := newOverviewTestApp(t, []Task{
		{TaskID: "20261219-same-id", Title: "Local task", State: "working", Window: "herdr-core:t1"},
	})
	app.Now = func() time.Time { return now }
	app.LastRefresh = now
	app.RefreshSecs = 3600
	app.agents.statuses = map[string]agentStatus{
		"20261219-same-id": {class: agentBlocked, window: "herdr-core:t1", detail: "local blocked"},
	}
	var observeCalls atomic.Int32
	app.ObserveAgents = func(_ context.Context, inputs []liveness.AgentStatusInput) []liveness.Report {
		observeCalls.Add(1)
		reports := make([]liveness.Report, len(inputs))
		for i := range inputs {
			reports[i] = liveness.Report{Status: liveness.Alive, RuntimeState: "blocked"}
		}
		return reports
	}
	app.GetOverviewCtx = func(context.Context) (OverviewSnapshot, error) {
		return OverviewSnapshot{
			GeneratedAt:  time.Date(2026, 12, 19, 14, 30, 0, 0, time.UTC),
			WorkingCount: 2,
			Projects: []OverviewProject{
				{
					ID:           "p-other",
					Name:         "other-project",
					WorkingCount: 2,
					Tasks: []OverviewTask{
						{
							ProjectID: "p-other",
							TaskID:    "20261219-same-id",
							Title:     "Remote task without server observation",
							State:     "working",
							Owner:     "codex",
						},
						{
							ProjectID:     "p-other",
							TaskID:        "20261219-lost-claim",
							Title:         "Remote lost lease task",
							State:         "working",
							Owner:         "agy-1",
							ClaimStatus:   api.ClaimLost,
							ClaimClientID: "c-0123456789ab-lab470",
						},
					},
				},
			},
		}, nil
	}

	p := program{app: app}
	now = now.Add(agentStatusInterval + time.Second)
	_, closedCmd := p.Update(tickMsg(now))
	testassert.True(t, app.agents.inFlight != 0, "positive control: closed overview must schedule board terminal probe")
	for _, wm := range executeNonTickWork(closedCmd) {
		app.applyWork(wm.payload)
	}
	testassert.Eq(t, observeCalls.Load(), int32(1), "positive control: board tick must execute ObserveAgents")

	observeCalls.Store(0)
	app.HandleKey("p")
	msg := runSingleCmd(t, app.takePending())
	app.applyWork(msg.(workMsg).payload)

	now = now.Add(agentStatusInterval + time.Second)
	_, openCmd := p.Update(tickMsg(now))
	testassert.False(t, app.agents.queued, "overview open must not queue agent observation")
	testassert.Eq(t, app.agents.inFlight, uint64(0), "overview open must not start agent observation")
	for _, wm := range executeNonTickWork(openCmd) {
		app.applyWork(wm.payload)
	}
	app.HandleKey("r")
	for _, wm := range executeWorkCmd(app.takePending()) {
		app.applyWork(wm.payload)
	}
	testassert.Eq(t, observeCalls.Load(), int32(0), "overview must not probe local terminals on tick or manual refresh")

	plain := ansi.Strip(app.View())
	testassert.Contains(t, plain, "Remote task without server observation")
	testassert.NotContains(t, plain, "! Remote task without server observation", "must not borrow local blocked status by TaskID")
	testassert.Contains(t, plain, "× Remote lost lease task")
	testassert.Contains(t, plain, "agy-1@lab470")
}

func TestLoadServerOverviewAgainstRealMultiProjectServer(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	srv, err := server.Open(server.Options{DataDir: t.TempDir(), TTL: 2 * time.Second, RenewInterval: 100 * time.Millisecond, Logger: logger})
	testassert.NoErr(t, err)

	var reqMu sync.Mutex
	var recordedPaths []string
	httpServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqMu.Lock()
		recordedPaths = append(recordedPaths, r.Method+" "+r.URL.RequestURI())
		reqMu.Unlock()
		srv.Handler().ServeHTTP(w, r)
	}))
	t.Cleanup(func() { httpServer.Close(); _ = srv.Close() })

	conn, err := client.New(httpServer.URL, "c-test-host1")
	testassert.NoErr(t, err)
	conn.Retries = 0

	currentProj, err := conn.Register(t.Context(), "current-empty", "")
	testassert.NoErr(t, err)
	remoteProj, err := conn.Register(t.Context(), "remote-only", "")
	testassert.NoErr(t, err)
	_, err = conn.Register(t.Context(), "idle-proj", "")
	testassert.NoErr(t, err)

	rp := conn.Project(remoteProj.ID)
	createInState := func(slug, title, targetState string) {
		created, err := rp.NewTask(t.Context(), client.NewKey(), api.NewTask{
			Type: "feature", Slug: slug, Title: title, Language: "en", Difficulty: "standard", Risk: "low", Scale: "S",
		})
		testassert.NoErr(t, err)
		body := strings.ReplaceAll(created.Text, "<FILL_IN>", "Complete contract item")
		body = strings.Replace(body, "## DISCUSSION\n", "## DISCUSSION\n\nSELF_REVIEW: pass\n", 1)
		if targetState == "review" {
			body = strings.Replace(body, "- TASK_BRANCH:", "- TASK_BRANCH: kander-task/"+remoteProj.ID+"/"+created.TaskID+"/g1", 1)
		}
		updated, err := rp.PutDocument(t.Context(), client.NewKey(), created.TaskID, api.Document{
			Path: "spec.md", Text: body, ExpectedRevision: created.Revision,
		}, nil)
		testassert.NoErr(t, err)
		if targetState == "backlog" {
			return
		}
		rev := updated.Revision
		todoCard, err := rp.Move(t.Context(), client.NewKey(), created.TaskID, api.Move{State: "todo", ExpectedRevision: &rev}, nil)
		testassert.NoErr(t, err)
		if targetState == "todo" {
			return
		}
		grant, err := rp.Claim(t.Context(), client.NewKey(), created.TaskID, api.ClaimRequest{ClientID: conn.ClientID(), Owner: "agy-1", ExecutionID: "exec-" + slug, ExpectedRevision: todoCard.Revision, BranchMode: "main-only"})
		testassert.NoErr(t, err)
		if targetState == "working" {
			return
		}
		workRev := grant.Task.Revision
		_, err = rp.Move(t.Context(), client.NewKey(), created.TaskID, api.Move{State: "review", ExpectedRevision: &workRev}, &client.Claim{Token: grant.Token, Generation: grant.Claim.Generation})
		testassert.NoErr(t, err)
	}
	createInState("work-item", "Active remote task", "working")
	createInState("rev-item", "Review remote task", "review")
	createInState("todo-item", "Todo remote task", "todo")

	session := &remote.Session{
		Client:    conn,
		Project:   conn.Project(currentProj.ID),
		Info:      currentProj,
		Home:      t.TempDir(),
		ServerURL: httpServer.URL,
	}
	app := newOverviewTestApp(t, nil)
	attachRemoteBoard(app, session)

	reqMu.Lock()
	recordedPaths = nil
	reqMu.Unlock()

	snap, err := app.GetOverviewCtx(t.Context())
	testassert.NoErr(t, err)
	testassert.Eq(t, len(snap.Projects), 3, "must list current, remote-only, and idle projects")
	testassert.Eq(t, snap.WorkingCount, 1)
	testassert.Eq(t, snap.ReviewCount, 1)
	testassert.Eq(t, snap.FailedCount, 0)
	testassert.Eq(t, snap.Projects[0].Name, "remote-only")
	testassert.Eq(t, snap.Projects[0].Tasks[0].Title, "Active remote task")
	testassert.Eq(t, snap.Projects[0].Tasks[0].ClaimClientID, "c-test-host1")
	testassert.Eq(t, snap.Projects[0].Tasks[1].Title, "Review remote task")
	testassert.Eq(t, session.Info.ID, currentProj.ID, "overview must not rebind project")
	testassert.Eq(t, len(app.Model.Tasks), 0, "overview must not alter board model")

	reqMu.Lock()
	defer reqMu.Unlock()
	for _, entry := range recordedPaths {
		testassert.True(t, strings.HasPrefix(entry, "GET "), "overview must be read-only, saw %s", entry)
		testassert.NotContains(t, entry, "/documents/", "overview must not load card documents")
	}
}

func TestOverviewTogglePreservesBoardStateInputPriorityAndEmptyWelcome(t *testing.T) {
	tasks := []Task{
		{TaskID: "t1", Title: "Alpha one", State: "working", TaskGroup: "20261219-grp"},
		{TaskID: "t2", Title: "Alpha two", State: "working", TaskGroup: "20261219-grp"},
		{TaskID: "t3", Title: "Other review", State: "review"},
	}
	app := newOverviewTestApp(t, tasks)
	app.GetOverviewCtx = func(context.Context) (OverviewSnapshot, error) {
		return OverviewSnapshot{GeneratedAt: time.Now()}, nil
	}
	app.Model.Query = "alpha"
	app.Model.ToggleCollapsed("20261219-grp")
	app.Model.ShowArchived = true
	app.Model.FocusState("working")
	app.Model.SelectedIDs["working"] = "t2"
	app.Model.Scrolls["working"] = 1

	app.HandleKey("p")
	testassert.NotNil(t, app.Overview, "p should open overview")

	for _, blocked := range []string{"m", "c", "g", "o", "a", "/", "z", "y", "enter", " ", "left", "right", "-", "=", "t", "tab"} {
		app.HandleKey(blocked)
	}
	app.HandleMouse(5, 5, mouseBtn1Clicked)
	app.HandleMouse(5, app.Height-1, mouseBtn1Clicked)
	testassert.Nil(t, app.TaskActions)
	testassert.Nil(t, app.Chat)
	testassert.Nil(t, app.Issues)
	testassert.Nil(t, app.Options)
	testassert.Nil(t, app.Detail)
	testassert.False(t, app.Searching)
	testassert.NotNil(t, app.Overview)

	app.HandleKey("?")
	testassert.True(t, app.Help, "? should open help over overview")
	helpText := ansi.Strip(app.View())
	testassert.Contains(t, helpText, config.Text("tui.overview_help"))
	testassert.True(t, slices.ContainsFunc(app.boardHelpGroups(), func(g helpGroup) bool {
		return g.Title == config.Text("tui.overview_help_title")
	}), "help groups must include overview shortcuts")
	app.HandleKey("esc")
	testassert.False(t, app.Help, "closing help should return to overview")
	testassert.NotNil(t, app.Overview)

	app.HandleKey("esc")
	testassert.Nil(t, app.Overview, "Esc should close overview")
	testassert.Eq(t, app.Model.Query, "alpha")
	testassert.True(t, app.Model.Collapsed["20261219-grp"])
	testassert.True(t, app.Model.ShowArchived)
	testassert.Eq(t, app.Model.CurrentState(), "working")
	testassert.Eq(t, app.Model.SelectedIDs["working"], "t2")
	testassert.Eq(t, app.Model.Scrolls["working"], 1)

	app.HandleKey("p")
	testassert.NotNil(t, app.Overview)
	app.HandleKey("p")
	testassert.Nil(t, app.Overview, "p should also close overview")

	app.Searching = true
	app.HandleKey("p")
	testassert.Nil(t, app.Overview, "search box must capture p")
	testassert.Eq(t, app.Model.Query, "alphap")
	app.Searching = false

	app.Detail = &tasks[0]
	app.HandleKey("p")
	testassert.Nil(t, app.Overview, "detail view must capture keys before board")
	app.Detail = nil

	emptyApp := newOverviewTestApp(t, nil)
	emptyApp.GetOverviewCtx = func(context.Context) (OverviewSnapshot, error) {
		return OverviewSnapshot{GeneratedAt: time.Now()}, nil
	}
	testassert.True(t, emptyApp.shouldShowWelcome(), "empty board should show welcome")
	emptyApp.HandleKey("p")
	testassert.NotNil(t, emptyApp.Overview, "p should open overview from empty board welcome")
	testassert.False(t, emptyApp.shouldShowWelcome(), "welcome must stay hidden while overview is open")
	emptyApp.HandleKey("esc")
	testassert.Nil(t, emptyApp.Overview)
	testassert.True(t, emptyApp.shouldShowWelcome())
}

func TestOverviewAsyncRefreshCoalescingCancelAndReopenStaleDrop(t *testing.T) {
	now := time.Date(2026, 12, 19, 14, 0, 0, 0, time.UTC)
	app := newOverviewTestApp(t, nil)
	app.RefreshSecs = 10
	app.Now = func() time.Time { return now }

	var calls atomic.Int32
	var canceled atomic.Bool
	firstStarted := make(chan struct{})
	releaseFirst := make(chan struct{})
	secondStarted := make(chan struct{})
	releaseSecond := make(chan struct{})

	app.GetOverviewCtx = func(ctx context.Context) (OverviewSnapshot, error) {
		n := calls.Add(1)
		switch n {
		case 1:
			close(firstStarted)
			select {
			case <-ctx.Done():
				canceled.Store(true)
			case <-releaseFirst:
			}
			return OverviewSnapshot{
				GeneratedAt:  now,
				WorkingCount: 99,
				Projects:     []OverviewProject{{ID: "p-stale", Name: "stale-project", WorkingCount: 99, Tasks: []OverviewTask{{ProjectID: "p-stale", TaskID: "stale", Title: "Stale item", State: "working"}}}},
			}, nil
		case 2:
			close(secondStarted)
			<-releaseSecond
			return OverviewSnapshot{
				GeneratedAt:  now.Add(time.Second),
				WorkingCount: 1,
				Projects:     []OverviewProject{{ID: "p-mid", Name: "superseded-project", WorkingCount: 1, Tasks: []OverviewTask{{ProjectID: "p-mid", TaskID: "mid", Title: "Superseded item", State: "working"}}}},
			}, nil
		default:
			return OverviewSnapshot{
				GeneratedAt:  now.Add(2 * time.Second),
				WorkingCount: 1,
				Projects:     []OverviewProject{{ID: "p-fresh", Name: "fresh-project", WorkingCount: 1, Tasks: []OverviewTask{{ProjectID: "p-fresh", TaskID: "fresh", Title: "Fresh item", State: "working"}}}},
			}, nil
		}
	}

	app.HandleKey("p")
	cmd1 := app.takePending()
	testassert.NotNil(t, cmd1)
	testassert.True(t, app.Overview.loading)
	testassert.Contains(t, ansi.Strip(app.View()), config.Text("tui.overview_loading"))

	res1Ch := make(chan tea.Msg, 1)
	go func() { res1Ch <- cmd1() }()
	<-firstStarted

	app.HandleKey("esc")
	testassert.Nil(t, app.Overview, "Esc must close overview even while loading")
	res1 := <-res1Ch
	testassert.True(t, canceled.Load(), "closing overview must cancel in-flight read context")

	app.HandleKey("p")
	cmd2 := app.takePending()
	testassert.NotNil(t, cmd2)
	res2Ch := make(chan tea.Msg, 1)
	go func() { res2Ch <- cmd2() }()
	<-secondStarted

	app.applyWork(res1.(workMsg).payload)
	testassert.False(t, app.Overview.hasSnapshot, "stale response from prior instance must be dropped")

	app.HandleKey("r")
	app.HandleKey("r")
	testassert.Nil(t, app.takePending(), "manual refresh must coalesce while read is in flight")
	testassert.Eq(t, calls.Load(), int32(2), "coalesced refreshes must not start concurrent read")

	close(releaseSecond)
	res2 := <-res2Ch
	app.applyWork(res2.(workMsg).payload)
	testassert.False(t, app.Overview.hasSnapshot, "superseded read must wait for queued fresh refresh")
	testassert.True(t, app.Overview.loading)

	cmd3 := app.takePending()
	testassert.NotNil(t, cmd3, "queued fresh refresh must start immediately")
	res3 := runSingleCmd(t, cmd3)
	app.applyWork(res3.(workMsg).payload)
	testassert.True(t, app.Overview.hasSnapshot)
	testassert.False(t, app.Overview.loading)
	testassert.Eq(t, app.Overview.snapshot.Projects[0].Name, "fresh-project")

	now = now.Add(5 * time.Second)
	app.overviewTick()
	testassert.Nil(t, app.takePending(), "must not refresh before interval")

	now = now.Add(6 * time.Second)
	app.overviewTick()
	cmdAuto := app.takePending()
	testassert.NotNil(t, cmdAuto, "must refresh once interval elapsed")
	app.requestQuit()
	testassert.Nil(t, app.overviewReadCancel, "quit must cancel in-flight overview read")

	app.closeOverview()
	now = now.Add(60 * time.Second)
	app.overviewTick()
	testassert.Nil(t, app.takePending(), "closed overview must never schedule reads")
}

func TestOverviewListFailureRetryAndEmptyServerStates(t *testing.T) {
	app := newOverviewTestApp(t, nil)
	step := 0
	app.GetOverviewCtx = func(context.Context) (OverviewSnapshot, error) {
		step++
		switch step {
		case 1:
			return OverviewSnapshot{}, errors.New("server unreachable")
		case 2:
			return OverviewSnapshot{GeneratedAt: time.Date(2026, 12, 19, 14, 10, 0, 0, time.UTC)}, nil
		case 3:
			return OverviewSnapshot{
				GeneratedAt:  time.Date(2026, 12, 19, 14, 11, 0, 0, time.UTC),
				WorkingCount: 1,
				Projects: []OverviewProject{
					{ID: "p1", Name: "alpha", WorkingCount: 1, Tasks: []OverviewTask{{ProjectID: "p1", TaskID: "t1", Title: "Ship feature", State: "working", Owner: "agy-1"}}},
				},
			}, nil
		default:
			return OverviewSnapshot{}, errors.New("temporary 503")
		}
	}

	app.HandleKey("p")
	app.applyWork(runSingleCmd(t, app.takePending()).(workMsg).payload)
	plain := ansi.Strip(app.View())
	testassert.Contains(t, plain, "server unreachable")
	testassert.Contains(t, plain, config.Text("tui.overview_retry_hint"))

	app.HandleKey("r")
	app.applyWork(runSingleCmd(t, app.takePending()).(workMsg).payload)
	plain = ansi.Strip(app.View())
	testassert.Contains(t, plain, config.Text("tui.overview_no_projects"))

	app.HandleKey("r")
	app.applyWork(runSingleCmd(t, app.takePending()).(workMsg).payload)
	plain = ansi.Strip(app.View())
	testassert.Contains(t, plain, "Ship feature")

	app.HandleKey("r")
	app.applyWork(runSingleCmd(t, app.takePending()).(workMsg).payload)
	plain = ansi.Strip(app.View())
	testassert.Contains(t, plain, "Ship feature", "refresh failure must preserve previous snapshot")
	testassert.Contains(t, plain, "temporary 503")
}

func TestOverviewScrollResizeStickyAttributionNarrowAndLocales(t *testing.T) {
	tasks := make([]OverviewTask, 0, 14)
	for i := range 14 {
		tasks = append(tasks, OverviewTask{
			ProjectID:     "p-alpha",
			TaskID:        "t-" + itoa(i),
			Title:         "\x1b[31m任务标题\x1b[0m\r\n\t" + itoa(i) + " 实现紧凑跨项目在途总览",
			State:         "working",
			Owner:         "agy-1",
			ClaimStatus:   api.ClaimActive,
			ClaimClientID: "c-aaaa-center5900",
			AgentObservation: &board.ListAgent{
				Status:       "alive",
				RuntimeState: "working",
				Valid:        true,
			},
		})
	}
	snapshot := OverviewSnapshot{
		GeneratedAt:  time.Date(2026, 12, 19, 14, 40, 0, 0, time.UTC),
		WorkingCount: 14,
		ReviewCount:  0,
		FailedCount:  1,
		Projects: []OverviewProject{
			{ID: "p-alpha", Name: "alpha-project", WorkingCount: 14, Tasks: tasks},
			{ID: "p-bad", Name: "broken-project", Err: "\x1b[33mbad\r\nerror\x1b[0m"},
			{ID: "p-idle-1", Name: "idle-one"},
			{ID: "p-idle-2", Name: "idle-two"},
		},
	}

	rows := buildOverviewRows(snapshot)
	idleRows := 0
	for _, row := range rows {
		if row.kind == overviewRowProjectIdle {
			idleRows++
		}
	}
	testassert.Eq(t, idleRows, 2, "each idle project must occupy exactly one row")

	app := newOverviewTestApp(t, nil)
	app.Width, app.Height = 90, 14
	app.GetOverviewCtx = func(context.Context) (OverviewSnapshot, error) { return snapshot, nil }
	app.HandleKey("p")
	app.applyWork(runSingleCmd(t, app.takePending()).(workMsg).payload)

	app.HandleKey("down")
	testassert.Eq(t, app.Overview.scroll, 1)
	app.HandleKey("j")
	testassert.Eq(t, app.Overview.scroll, 2)
	scrolledView := ansi.Strip(app.View())
	testassert.Contains(t, scrolledView, "── alpha-project", "scrolled view must retain project attribution on rule row")
	testassert.Contains(t, scrolledView, "Failed 1 (incomplete)")
	testassert.NotContains(t, scrolledView, "\x1b", "sanitized output must not leak raw escapes")

	app.HandleKey("pgdn")
	testassert.True(t, app.Overview.scroll > 2, "PgDn should advance scroll")
	app.HandleKey("end")
	maxBefore := app.Overview.scroll
	testassert.True(t, maxBefore > 0)
	bottomView := ansi.Strip(app.View())
	testassert.Contains(t, bottomView, "broken-project")
	testassert.Contains(t, bottomView, "idle-one")
	testassert.Contains(t, bottomView, "idle-two")

	app.HandleKey("pgup")
	testassert.True(t, app.Overview.scroll < maxBefore, "PgUp should scroll back up")
	app.HandleKey("k")
	app.HandleKey("up")

	p := program{app: app}
	app.HandleKey("end")
	_, _ = p.Update(tea.WindowSizeMsg{Width: 100, Height: 40})
	testassert.Eq(t, app.Overview.scroll, 0, "growing terminal taller than content must clamp scroll to 0")

	for _, lang := range []string{"en", "cn", "ja"} {
		config.BindConfigLanguage(&config.Config{Language: lang})
		app.Context = tuiPageContext()
		for _, theme := range []string{"light", "dark"} {
			app.Theme = theme
			for _, width := range []int{30, 42, 80} {
				app.Width, app.Height = width, 14
				app.Overview.scroll = 0
				rendered := app.View()
				for _, line := range strings.Split(rendered, "\n") {
					testassert.True(t, ansi.StringWidth(line) <= width, "lang=%s theme=%s width=%d line overflowed (%d): %q", lang, theme, width, ansi.StringWidth(line), ansi.Strip(line))
				}
				plain := ansi.Strip(rendered)
				testassert.Contains(t, plain, app.Context.stateLabel("working"), "narrow view must preserve state label")
				testassert.Contains(t, plain, "任务标题", "narrow view must preserve task title")
				if width == 30 {
					testassert.NotContains(t, plain, "broken-project", "failed project must be below fold at height 14")
					summaryLine := strings.Split(plain, "\n")[3]
					testassert.True(t, strings.Contains(summaryLine, "!1") || strings.Contains(summaryLine, config.Text("tui.overview_summary_incomplete", "1")), "30-col summary must show incomplete marker when failed project is off-screen: %q", summaryLine)
					groupLine := strings.Split(plain, "\n")[5]
					testassert.Contains(t, groupLine, "14", "30-col active project header must retain group working count: %q", groupLine)
					testassert.Contains(t, groupLine, "0", "30-col active project header must retain group review count: %q", groupLine)

					app.Overview.scroll = 1
					scrolledNarrow := ansi.Strip(app.View())
					for _, line := range strings.Split(scrolledNarrow, "\n") {
						testassert.True(t, ansi.StringWidth(line) <= width, "scrolled 30-col line overflowed (%d): %q", ansi.StringWidth(line), line)
					}
					stickyRule := strings.Split(scrolledNarrow, "\n")[4]
					testassert.Contains(t, stickyRule, "14", "30-col sticky project rule must retain group working count: %q", stickyRule)
					testassert.Contains(t, stickyRule, "0", "30-col sticky project rule must retain group review count: %q", stickyRule)
					testassert.Contains(t, stickyRule, "alpha", "30-col sticky project rule must retain project attribution: %q", stickyRule)
					app.Overview.scroll = 0
				}
			}
		}
	}

	config.BindConfigLanguage(&config.Config{Language: "en"})
	app.Context = tuiPageContext()
	for _, narrowW := range []int{18, 19} {
		app.Width, app.Height = narrowW, 12
		app.Overview.scroll = 0
		ultraNarrow := ansi.Strip(app.View())
		for _, line := range strings.Split(ultraNarrow, "\n") {
			testassert.True(t, ansi.StringWidth(line) <= narrowW, "%d-col line overflowed (%d): %q", narrowW, ansi.StringWidth(line), line)
		}
		taskRow := strings.Split(ultraNarrow, "\n")[6]
		testassert.Contains(t, taskRow, "Working", "%d-col task row must preserve state", narrowW)
		testassert.Contains(t, taskRow, "任", "%d-col task row must preserve first CJK title rune instead of bare ellipsis: %q", narrowW, taskRow)
	}
}
