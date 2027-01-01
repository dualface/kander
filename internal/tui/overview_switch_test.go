package tui

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/issue"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/server"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
	"github.com/dualface/kander/v2/internal/version"
)

func newTwoProjectTestServer(t *testing.T) (*httptest.Server, *client.Client, api.Project, api.Project) {
	t.Helper()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	srv, err := server.Open(server.Options{
		Version:       version.String(),
		DataDir:       t.TempDir(),
		TTL:           10 * time.Second,
		RenewInterval: time.Second,
		Logger:        logger,
	})
	testassert.NoErr(t, err)
	httpServer := httptest.NewServer(srv.Handler())
	t.Cleanup(func() { httpServer.Close(); _ = srv.Close() })

	conn, err := client.New(httpServer.URL, "c-0123456789ab-switchhost")
	testassert.NoErr(t, err)
	projA, err := conn.Register(t.Context(), "proj-alpha", "")
	testassert.NoErr(t, err)
	projB, err := conn.Register(t.Context(), "proj-beta", "")
	testassert.NoErr(t, err)
	return httpServer, conn, projA, projB
}

func makeRemoteSession(httpServer *httptest.Server, conn *client.Client, proj api.Project, home string) *remote.Session {
	return &remote.Session{
		ServerURL: httpServer.URL,
		Client:    conn,
		Project:   conn.Project(proj.ID),
		Info:      proj,
		Home:      home,
	}
}

func createServerCard(t *testing.T, p *client.Project, slug, title string) api.Task {
	t.Helper()
	created, err := p.NewTask(t.Context(), client.NewKey(), api.NewTask{
		Type: "feature", Slug: slug, Title: title, Language: "en", Difficulty: "standard", Risk: "low", Scale: "S",
	})
	testassert.NoErr(t, err)
	return created
}

func TestResolveOverviewLocalRootAndLoaderHostRecord(t *testing.T) {
	older := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	newer := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	newest := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)

	existingDirs := map[string]bool{
		"/work/alpha-old": true,
		"/work/alpha-new": true,
		"/work/other":     true,
	}
	isDir := func(p string) bool { return existingDirs[p] }

	regs := []remote.ProjectRegistration{
		{ServerURL: "http://127.0.0.1:7979/", Project: "alpha", Root: "/work/alpha-old", RegisteredAt: older},
		{ServerURL: "HTTP://127.0.0.1:7979", Project: "alpha", Root: "/work/alpha-new", RegisteredAt: newer},
		{ServerURL: "http://127.0.0.1:7979", Project: "alpha", Root: "/work/alpha-missing", RegisteredAt: newest},
		{ServerURL: "http://127.0.0.1:8080", Project: "other-origin", Root: "/work/other", RegisteredAt: newer},
		{ServerURL: "http://127.0.0.1:7979", Project: "missing-dir", Root: "/work/does-not-exist", RegisteredAt: newer},
		{ServerURL: "http://127.0.0.1:7979", Project: "different-name", Root: "/work/other", RegisteredAt: newer},
	}

	testassert.Eq(t, resolveOverviewLocalRoot(regs, api.ProjectID("alpha"), "http://127.0.0.1:7979", isDir), "/work/alpha-new")
	testassert.Eq(t, resolveOverviewLocalRoot(regs, api.ProjectID("wrong-name"), "http://127.0.0.1:7979", isDir), "")
	testassert.Eq(t, resolveOverviewLocalRoot(regs, api.ProjectID("other-origin"), "http://127.0.0.1:7979", isDir), "")
	testassert.Eq(t, resolveOverviewLocalRoot(regs, api.ProjectID("missing-dir"), "http://127.0.0.1:7979", isDir), "")

	renamed := []remote.ProjectRegistration{{ServerURL: "http://127.0.0.1:7979", ProjectID: "p-00000000000000aa", Project: "alpha", Root: "/work/alpha-old"}}
	testassert.Eq(t, resolveOverviewLocalRoot(renamed, "p-00000000000000aa", "http://127.0.0.1:7979", isDir), "/work/alpha-old")
	testassert.Eq(t, resolveOverviewLocalRoot(renamed, api.ProjectID("alpha"), "http://127.0.0.1:7979", isDir), "")

	home := t.TempDir()
	t.Setenv(remote.EnvClientHome, home)
	httpServer, conn, projA, projB := newTwoProjectTestServer(t)
	projC, err := conn.Register(t.Context(), "proj-missing-dir", "")
	testassert.NoErr(t, err)
	projD, err := conn.Register(t.Context(), "proj-other-origin", "")
	testassert.NoErr(t, err)

	dirB := t.TempDir()
	dirOther := t.TempDir()
	missingDir := filepath.Join(t.TempDir(), "removed")

	err = remote.UpdateHostRecord(home, func(r *remote.HostRecord) error {
		r.Projects = []remote.ProjectRegistration{
			{ServerURL: httpServer.URL + "/", Project: projB.Name, Root: dirB, RegisteredAt: newer},
			{ServerURL: httpServer.URL, Project: projC.Name, Root: missingDir, RegisteredAt: newer},
			{ServerURL: "http://127.0.0.1:9999", Project: projD.Name, Root: dirOther, RegisteredAt: newer},
			{ServerURL: httpServer.URL, Project: "unrelated-proj", Root: dirOther, RegisteredAt: newer},
		}
		return nil
	})
	testassert.NoErr(t, err)

	loader := newRemoteOverviewLoader(makeRemoteSession(httpServer, conn, projA, home))
	snap, err := loader(t.Context())
	testassert.NoErr(t, err)

	byName := map[string]OverviewProject{}
	for _, p := range snap.Projects {
		byName[p.Name] = p
	}
	testassert.Eq(t, byName[projB.Name].LocalRoot, dirB, "matching project must populate LocalRoot")
	testassert.Eq(t, byName[projC.Name].LocalRoot, "", "missing directory must yield empty LocalRoot")
	testassert.Eq(t, byName[projD.Name].LocalRoot, "", "different server origin must yield empty LocalRoot")
	testassert.Eq(t, byName[projA.Name].LocalRoot, "", "unmatched project name must yield empty LocalRoot")
}

func TestOverviewUnregisteredPanelTitleAndTruncation(t *testing.T) {
	snap := OverviewSnapshot{
		GeneratedAt: time.Date(2026, 12, 19, 16, 0, 0, 0, time.UTC),
		Projects: []OverviewProject{
			{ID: "p-cur", Name: "current-no-reg", Current: true, LocalRoot: ""},
			{ID: "p-reg", Name: "registered-proj", Current: false, LocalRoot: "/tmp/reg"},
			{ID: "p-unreg", Name: "very-long-unregistered-project-name-for-narrow-width", Current: false, LocalRoot: ""},
		},
	}

	app := openOverviewWithSnapshot(t, 44, 24, snap)
	plain := ansi.Strip(app.View())
	var topBorders []string
	for _, line := range strings.Split(plain, "\n") {
		if strings.HasPrefix(line, borderTopLeft) {
			topBorders = append(topBorders, line)
		}
	}
	testassert.Eq(t, len(topBorders), 3)

	unregTag := config.Text("tui.overview_project_unregistered")
	testassert.NotContains(t, topBorders[0], unregTag, "current project must not show unregistered tag even without LocalRoot")
	testassert.Contains(t, topBorders[0], overviewCurrentMarker+" current-no-reg")

	testassert.NotContains(t, topBorders[1], unregTag, "registered project must not show unregistered tag")
	testassert.Contains(t, topBorders[1], "registered-proj")

	testassert.Contains(t, topBorders[2], unregTag, "unregistered non-current project must show unregistered tag even when name is long")
	testassert.Contains(t, topBorders[2], "very-long", "name prefix must stay visible alongside unregistered tag")
}

func TestOverviewEnterOnCurrentProjectClosesWithoutOpening(t *testing.T) {
	app := openOverviewWithSnapshot(t, 80, 24, OverviewSnapshot{
		GeneratedAt: time.Date(2026, 12, 19, 16, 5, 0, 0, time.UTC),
		Projects: []OverviewProject{
			{ID: "p-cur", Name: "alpha", Current: true, LocalRoot: "/tmp/alpha"},
			{ID: "p-other", Name: "beta", Current: false, LocalRoot: "/tmp/beta"},
		},
	})
	app.Model.SetBoard(BoardPayload{Tasks: []Task{{TaskID: "20261219-keep-task", Title: "Keep", State: "todo"}}})
	app.Model.Query = "Keep"
	app.Model.Normalize()

	openCalls := 0
	chdirCalls := 0
	app.OpenProjectSession = func(context.Context, string, string, string) (*remote.Session, []string, error) {
		openCalls++
		return nil, nil, nil
	}
	app.ChangeWorkDir = func(string) error {
		chdirCalls++
		return nil
	}

	app.HandleKey("enter")
	testassert.NotNil(t, app.Overview.dialog, "first Enter must open task dialog")
	app.HandleKey("enter")
	testassert.Nil(t, app.Overview, "Enter in current project dialog must close overview")
	testassert.Eq(t, openCalls, 0, "Enter on current project must not open a session")
	testassert.Eq(t, chdirCalls, 0, "Enter on current project must not change workdir")
	testassert.Nil(t, app.pendingWork, "Enter on current project must not queue pendingWork")
	testassert.Eq(t, app.Model.Query, "Keep", "search filter must stay unchanged")
	testassert.Eq(t, len(app.Model.Tasks), 1, "board snapshot must stay unchanged")
}

func TestOverviewEnterSwitchRunsAsyncAndIgnoresDuplicateEnter(t *testing.T) {
	app := openOverviewWithSnapshot(t, 80, 24, OverviewSnapshot{
		GeneratedAt: time.Date(2026, 12, 19, 16, 10, 0, 0, time.UTC),
		Projects: []OverviewProject{
			{ID: "p-cur", Name: "alpha", Current: true, LocalRoot: "/tmp/alpha"},
			{ID: "p-beta", Name: "beta", Current: false, LocalRoot: "/tmp/beta"},
		},
	})

	gate := make(chan struct{})
	var openCalls atomic.Int32
	app.OpenProjectSession = func(ctx context.Context, root, expectedID, _ string) (*remote.Session, []string, error) {
		openCalls.Add(1)
		<-gate
		return nil, nil, errors.New("done")
	}

	app.HandleKey("tab")
	app.HandleKey("enter")
	testassert.NotNil(t, app.Overview.dialog, "first Enter must open task dialog")
	app.HandleKey("enter")
	testassert.Eq(t, openCalls.Load(), int32(0), "HandleKey(enter) must not run opener synchronously")
	testassert.NotNil(t, app.Overview.switching)
	testassert.Contains(t, ansi.Strip(app.View()), config.Text("tui.overview_switching", "beta"))

	cmd := app.takePending()
	testassert.NotNil(t, cmd)
	testassert.Eq(t, app.workInFlight, 1, "takePending must increment workInFlight")

	done := make(chan tea.Msg, 1)
	go func() { done <- cmd() }()

	app.HandleKey("enter")
	testassert.Nil(t, app.pendingWork, "duplicate Enter during switching must not start a second open")

	close(gate)
	msg := <-done
	testassert.Eq(t, openCalls.Load(), int32(1), "opener must be called only once")

	m := program{app: app}
	_, _ = m.Update(msg)
	testassert.Eq(t, app.workInFlight, 0, "handling dispatched result must decrement workInFlight")
}

func TestOverviewSwitchSuccessResetsBoardReattachesAndPreservesChatDraft(t *testing.T) {
	home := t.TempDir()
	t.Setenv(remote.EnvClientHome, home)
	httpServer, conn, projA, projB := newTwoProjectTestServer(t)

	createServerCard(t, conn.Project(projA.ID), "alpha-card", "Alpha Card")
	createServerCard(t, conn.Project(projB.ID), "beta-card", "Beta Card")

	dirB := t.TempDir()
	err := remote.UpdateHostRecord(home, func(r *remote.HostRecord) error {
		r.Projects = []remote.ProjectRegistration{
			{ServerURL: httpServer.URL, Project: projB.Name, Root: dirB, RegisteredAt: time.Now().UTC()},
		}
		return nil
	})
	testassert.NoErr(t, err)

	sessionA := makeRemoteSession(httpServer, conn, projA, home)
	sessionB := makeRemoteSession(httpServer, conn, projB, home)

	app := newOverviewTestApp(t, nil)
	app.Width, app.Height = 100, 28
	attachRemoteBoard(app, sessionA)

	initialBoard, err := app.GetBoard()
	testassert.NoErr(t, err)
	app.Model.SetBoard(initialBoard)
	app.Model.Query = "alpha"
	app.Model.ShowArchived = true
	app.Model.ColumnIndex = 2
	app.Model.Scrolls["todo"] = 5
	app.agents.statuses = map[string]agentStatus{"old": {class: agentWorking, window: "w1"}}
	app.issuesRepo = &issue.Repository{Host: "github.com", Owner: "old", Name: "repo"}
	app.chatDraft = "keep this chat draft"

	oldEventCanceled := false
	app.boardEvents.inFlight = 1
	app.boardEvents.cancel = func() { oldEventCanceled = true }

	oldBoardReadCanceled := false
	app.boardInFlightSeq = 1
	app.boardReadCancel = func() { oldBoardReadCanceled = true }

	oldAgentCanceled := false
	app.agents.inFlight = 1
	app.agents.cancel = func() { oldAgentCanceled = true }

	app.HandleKey("p")
	loadMsg := runSingleCmd(t, app.takePending())
	m := program{app: app}
	_, _ = m.Update(loadMsg)

	app.Detail = &Task{TaskID: "old-detail", Title: "Old"}
	app.DetailScroll = 4
	app.Issues = &issuesState{state: issue.IssueStateOpen}

	oldOverviewCanceled := false
	app.overviewInFlightSeq = 99
	app.overviewReadCancel = func() { oldOverviewCanceled = true }

	var chdirTargets []string
	app.ChangeWorkDir = func(dir string) error {
		chdirTargets = append(chdirTargets, dir)
		return nil
	}
	app.OpenProjectSession = func(ctx context.Context, root, expectedID, _ string) (*remote.Session, []string, error) {
		testassert.Eq(t, root, dirB)
		testassert.Eq(t, expectedID, projB.ID)
		return sessionB, nil, nil
	}

	sel, ok := app.overviewSelectedProject()
	testassert.True(t, ok)
	if sel.ID != projB.ID {
		for i, p := range app.Overview.snapshot.Projects {
			if p.ID == projB.ID {
				app.Overview.selected = i
				app.Overview.selectedID = p.ID
				break
			}
		}
	}

	app.HandleKey("enter")
	testassert.NotNil(t, app.Overview.dialog)
	app.HandleKey("enter")
	switchMsg := runSingleCmd(t, app.takePending())
	_, nextCmd := m.Update(switchMsg)

	testassert.DeepEq(t, chdirTargets, []string{dirB}, "ChangeWorkDir must be called once with registered root")
	testassert.Nil(t, app.Overview, "overview must close on successful switch")
	testassert.True(t, oldEventCanceled, "old board events poll must be canceled")
	testassert.True(t, oldBoardReadCanceled, "old board read must be canceled")
	testassert.True(t, oldAgentCanceled, "old agent observation must be canceled")
	testassert.True(t, oldOverviewCanceled, "old overview read must be canceled")

	testassert.Eq(t, app.projectName, projB.Name, "projectName must update to new project")
	testassert.Eq(t, app.Model.Query, "", "search filter must reset")
	testassert.False(t, app.Model.ShowArchived, "show archived must reset")
	testassert.Eq(t, app.Model.ColumnIndex, 0, "column focus must reset")
	testassert.Eq(t, app.Model.Scrolls["todo"], 0, "scroll positions must reset")
	testassert.Nil(t, app.Detail, "detail must reset")
	testassert.Nil(t, app.agents.statuses, "agent statuses must reset")
	testassert.Nil(t, app.Issues, "issues overlay state must reset")
	testassert.Nil(t, app.issuesRepo, "cached issues repo must reset")
	testassert.Eq(t, app.chatDraft, "keep this chat draft", "chat draft must be preserved")

	for _, wm := range executeWorkCmd(nextCmd) {
		_, _ = m.Update(wm)
	}
	testassert.Eq(t, len(app.Model.Tasks), 1)
	testassert.Eq(t, app.Model.Tasks[0].Title, "Beta Card", "GetBoardCtx must load tasks from new session")
	testassert.Contains(t, ansi.Strip(app.View()), projB.Name, "board header must display new project name")

	app.HandleKey("p")
	reopenMsg := runSingleCmd(t, app.takePending())
	_, _ = m.Update(reopenMsg)
	selAfter, ok := app.overviewSelectedProject()
	testassert.True(t, ok)
	testassert.True(t, selAfter.Current && selAfter.ID == projB.ID, "reopening overview must mark new project as current")
}

func TestOverviewSwitchOnFailedReadRegisteredProject(t *testing.T) {
	app := openOverviewWithSnapshot(t, 80, 24, OverviewSnapshot{
		GeneratedAt: time.Date(2026, 12, 19, 16, 12, 0, 0, time.UTC),
		FailedCount: 1,
		Projects: []OverviewProject{
			{ID: "p-cur", Name: "alpha", Current: true, LocalRoot: "/tmp/alpha", WorkingCount: 1},
			{ID: "p-fail", Name: "broken-reg", Current: false, LocalRoot: "/tmp/broken", Err: "not_ready"},
		},
	})

	var chdirGot string
	app.ChangeWorkDir = func(dir string) error { chdirGot = dir; return nil }
	app.OpenProjectSession = func(ctx context.Context, root, expectedID, _ string) (*remote.Session, []string, error) {
		return &remote.Session{Info: api.Project{ID: expectedID, Name: "broken-reg"}, ServerURL: "http://127.0.0.1:7979"}, nil, nil
	}

	app.HandleKey("tab")
	app.HandleKey("enter")
	testassert.NotNil(t, app.Overview.dialog)
	app.HandleKey("enter")
	msg := runSingleCmd(t, app.takePending())
	m := program{app: app}
	_, _ = m.Update(msg)

	testassert.Nil(t, app.Overview, "registered project whose overview read failed must still switch")
	testassert.Eq(t, chdirGot, "/tmp/broken")
	testassert.Eq(t, app.projectName, "broken-reg")
}

func TestOverviewSwitchFailureTimeoutAndIDMismatchPreserveOldSession(t *testing.T) {
	cases := []struct {
		name     string
		opener   func(context.Context, string, string, string) (*remote.Session, []string, error)
		wantInUI string
		notInUI  string
	}{
		{
			name: "open error sanitized",
			opener: func(context.Context, string, string, string) (*remote.Session, []string, error) {
				return nil, nil, errors.New("\x1b[31mboom\nline2\x1b[0m")
			},
			wantInUI: "boom line2",
			notInUI:  "\x1b[31m",
		},
		{
			name: "timeout",
			opener: func(context.Context, string, string, string) (*remote.Session, []string, error) {
				return nil, nil, context.DeadlineExceeded
			},
			wantInUI: context.DeadlineExceeded.Error(),
		},
		{
			name: "project id mismatch",
			opener: func(context.Context, string, string, string) (*remote.Session, []string, error) {
				return &remote.Session{Info: api.Project{ID: "p-wrong", Name: "wrong"}}, nil, nil
			},
			wantInUI: config.Text("tui.overview_switch_id_mismatch"),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			oldBoard := BoardPayload{Tasks: []Task{{TaskID: "old-1", Title: "Old Task", State: "todo"}}}
			oldSession := &remote.Session{Info: api.Project{ID: "p-cur", Name: "alpha"}, ServerURL: "http://127.0.0.1:7979"}
			app := openOverviewWithSnapshot(t, 100, 24, OverviewSnapshot{
				GeneratedAt: time.Date(2026, 12, 19, 16, 15, 0, 0, time.UTC),
				Projects: []OverviewProject{
					{ID: "p-cur", Name: "alpha", Current: true, LocalRoot: "/tmp/alpha"},
					{ID: "p-beta", Name: "beta", Current: false, LocalRoot: "/tmp/beta"},
				},
			})
			app.remoteSession = oldSession
			app.projectName = "alpha"
			oldReaderCalls := 0
			app.GetBoardCtx = func(context.Context) (BoardPayload, error) {
				oldReaderCalls++
				return oldBoard, nil
			}
			app.Model.SetBoard(oldBoard)

			chdirCalls := 0
			app.ChangeWorkDir = func(string) error { chdirCalls++; return nil }
			app.OpenProjectSession = tc.opener

			app.HandleKey("tab")
			app.HandleKey("enter")
			testassert.NotNil(t, app.Overview.dialog)
			app.HandleKey("enter")
			msg := runSingleCmd(t, app.takePending())
			m := program{app: app}
			_, _ = m.Update(msg)

			testassert.Eq(t, chdirCalls, 0, "workdir must not change on failure")
			testassert.NotNil(t, app.Overview, "overview must stay open on failure")
			testassert.NotNil(t, app.Overview.dialog, "task dialog must stay open on failure")
			testassert.Nil(t, app.Overview.switching, "switching state must clear on failure")
			testassert.Eq(t, app.projectName, "alpha", "projectName must stay on old project")
			testassert.Eq(t, app.remoteSession, oldSession, "session must stay on old project")
			_, err := app.GetBoardCtx(t.Context())
			testassert.NoErr(t, err)
			testassert.Eq(t, oldReaderCalls, 1, "board reader must still point to old session")

			rawView := app.View()
			plain := ansi.Strip(rawView)
			testassert.Contains(t, plain, tc.wantInUI)
			if tc.notInUI != "" {
				testassert.NotContains(t, rawView, tc.notInUI)
			}
		})
	}
}

func TestOverviewSwitchChdirFailureRestoresOldSessionAndEvents(t *testing.T) {
	home := t.TempDir()
	t.Setenv(remote.EnvClientHome, home)
	httpServer, conn, projA, projB := newTwoProjectTestServer(t)
	createServerCard(t, conn.Project(projA.ID), "alpha-stay", "Alpha Stay")

	sessionA := makeRemoteSession(httpServer, conn, projA, home)
	sessionB := makeRemoteSession(httpServer, conn, projB, home)

	app := newOverviewTestApp(t, nil)
	app.Width, app.Height = 100, 24
	attachRemoteBoard(app, sessionA)
	initial, err := app.GetBoard()
	testassert.NoErr(t, err)
	app.Model.SetBoard(initial)

	app.GetOverviewCtx = func(context.Context) (OverviewSnapshot, error) {
		return OverviewSnapshot{
			GeneratedAt: time.Date(2026, 12, 19, 16, 20, 0, 0, time.UTC),
			Projects: []OverviewProject{
				{ID: projA.ID, Name: projA.Name, Current: true, LocalRoot: "/tmp/a"},
				{ID: projB.ID, Name: projB.Name, Current: false, LocalRoot: "/tmp/b"},
			},
		}, nil
	}
	app.HandleKey("p")
	m := program{app: app}
	_, _ = m.Update(runSingleCmd(t, app.takePending()))

	app.OpenProjectSession = func(context.Context, string, string, string) (*remote.Session, []string, error) {
		return sessionB, nil, nil
	}
	app.ChangeWorkDir = func(string) error {
		return errors.New("permission denied")
	}

	app.HandleKey("tab")
	app.HandleKey("enter")
	testassert.NotNil(t, app.Overview.dialog)
	app.HandleKey("enter")
	msg := runSingleCmd(t, app.takePending())
	_, _ = m.Update(msg)

	testassert.NotNil(t, app.Overview, "overview must remain open on chdir failure")
	testassert.NotNil(t, app.Overview.dialog, "task dialog must remain open on chdir failure")
	testassert.Contains(t, ansi.Strip(app.View()), "permission denied")
	testassert.Eq(t, app.remoteSession, sessionA, "remoteSession must remain on old session")
	testassert.Eq(t, app.projectName, projA.Name)

	gotBoard, err := app.GetBoardCtx(t.Context())
	testassert.NoErr(t, err)
	testassert.Eq(t, len(gotBoard.Tasks), 1)
	testassert.Eq(t, gotBoard.Tasks[0].Title, "Alpha Stay", "GetBoardCtx must remain bound to old session")

	testassert.NotNil(t, app.boardEvents.poll, "old boardEvents poll must be restored")
	testassert.True(t, app.boardEvents.inFlight != 0, "board events must resume polling after chdir failure")
	app.cancelBoardEvents()
	testassert.NotNil(t, app.takeBoardEvents(), "restored boardEvents must schedule new polls")
}

func TestOverviewSwitchEscCancelsAndDiscardsLateResult(t *testing.T) {
	oldSession := &remote.Session{Info: api.Project{ID: "p-cur", Name: "alpha"}, ServerURL: "http://127.0.0.1:7979"}
	app := openOverviewWithSnapshot(t, 80, 24, OverviewSnapshot{
		GeneratedAt: time.Date(2026, 12, 19, 16, 25, 0, 0, time.UTC),
		Projects: []OverviewProject{
			{ID: "p-cur", Name: "alpha", Current: true, LocalRoot: "/tmp/a"},
			{ID: "p-beta", Name: "beta", Current: false, LocalRoot: "/tmp/b"},
		},
	})
	app.remoteSession = oldSession
	app.projectName = "alpha"

	started := make(chan struct{})
	ctxCanceled := make(chan struct{})
	app.OpenProjectSession = func(ctx context.Context, root, expectedID, _ string) (*remote.Session, []string, error) {
		close(started)
		<-ctx.Done()
		close(ctxCanceled)
		return &remote.Session{Info: api.Project{ID: expectedID, Name: "beta"}}, nil, nil
	}
	chdirCalls := 0
	app.ChangeWorkDir = func(string) error { chdirCalls++; return nil }

	app.HandleKey("tab")
	app.HandleKey("enter")
	testassert.NotNil(t, app.Overview.dialog)
	app.HandleKey("enter")
	cmd := app.takePending()
	testassert.Eq(t, app.workInFlight, 1)

	late := make(chan tea.Msg, 1)
	go func() { late <- cmd() }()
	<-started

	app.HandleKey("esc")
	testassert.NotNil(t, app.Overview, "Esc during switch must stay in overview")
	testassert.NotNil(t, app.Overview.dialog, "Esc during switch must stay in task dialog")
	testassert.Nil(t, app.Overview.switching, "Esc during switch must clear switching state")
	select {
	case <-ctxCanceled:
	case <-time.After(2 * time.Second):
		t.Fatal("Esc did not cancel opener context")
	}

	msg := <-late
	m := program{app: app}
	_, _ = m.Update(msg)

	testassert.Eq(t, app.workInFlight, 0, "canceled late result must still decrement workInFlight")
	testassert.Eq(t, chdirCalls, 0, "late result after Esc must not change workdir")
	testassert.Eq(t, app.remoteSession, oldSession, "late result after Esc must not replace session")
	testassert.Eq(t, app.projectName, "alpha", "late result after Esc must not change projectName")
}

func TestOverviewEnterUnregisteredShowsHintWithoutOpening(t *testing.T) {
	app := openOverviewWithSnapshot(t, 120, 24, OverviewSnapshot{
		GeneratedAt: time.Date(2026, 12, 19, 16, 30, 0, 0, time.UTC),
		Projects: []OverviewProject{
			{ID: "p-cur", Name: "alpha", Current: true, LocalRoot: "/tmp/a"},
			{ID: "p-unreg", Name: "remote-only", Current: false, LocalRoot: ""},
		},
	})

	openCalls := 0
	app.OpenProjectSession = func(context.Context, string, string, string) (*remote.Session, []string, error) {
		openCalls++
		return nil, nil, nil
	}

	app.HandleKey("tab")
	app.HandleKey("enter")
	testassert.NotNil(t, app.Overview.dialog)
	app.HandleKey("enter")

	testassert.Eq(t, openCalls, 0, "unregistered project must not invoke opener")
	testassert.Nil(t, app.pendingWork)
	testassert.NotNil(t, app.Overview, "overview must stay open")
	testassert.NotNil(t, app.Overview.dialog, "dialog must stay open for unregistered project")
	testassert.Contains(t, ansi.Strip(app.View()), config.Text("tui.overview_switch_unregistered", "remote-only"))
}

func TestOverviewSwitchBlockedByWorkInFlightAndFocusRunning(t *testing.T) {
	snap := OverviewSnapshot{
		GeneratedAt: time.Date(2026, 12, 19, 16, 35, 0, 0, time.UTC),
		Projects: []OverviewProject{
			{ID: "p-cur", Name: "alpha", Current: true, LocalRoot: "/tmp/a"},
			{ID: "p-beta", Name: "beta", Current: false, LocalRoot: "/tmp/b"},
		},
	}

	t.Run("blocked by dispatched pendingWork", func(t *testing.T) {
		app := openOverviewWithSnapshot(t, 100, 24, snap)
		openCalls := 0
		app.OpenProjectSession = func(context.Context, string, string, string) (*remote.Session, []string, error) {
			openCalls++
			return nil, nil, nil
		}

		app.pendingWork = func() any { return "other-work" }
		otherCmd := app.takePending()
		testassert.Eq(t, app.workInFlight, 1, "takePending must increment workInFlight")
		testassert.Nil(t, app.pendingWork, "takePending clears pendingWork on dispatch")

		app.HandleKey("tab")
		app.HandleKey("enter")
		testassert.NotNil(t, app.Overview.dialog)
		app.HandleKey("enter")
		testassert.Eq(t, openCalls, 0, "workInFlight > 0 must prevent switch")
		testassert.Nil(t, app.pendingWork)
		testassert.Contains(t, ansi.Strip(app.View()), config.Text("tui.overview_switch_busy"))

		m := program{app: app}
		_, _ = m.Update(otherCmd())
		testassert.Eq(t, app.workInFlight, 0, "processing dispatched result must decrement workInFlight")

		app.HandleKey("enter")
		testassert.NotNil(t, app.Overview.switching, "switch must be allowed once workInFlight returns to 0")
		testassert.NotNil(t, app.pendingWork)
	})

	t.Run("blocked by focusRunning", func(t *testing.T) {
		app := openOverviewWithSnapshot(t, 100, 24, snap)
		openCalls := 0
		app.OpenProjectSession = func(context.Context, string, string, string) (*remote.Session, []string, error) {
			openCalls++
			return nil, nil, nil
		}
		app.focusRunning = true

		app.HandleKey("tab")
		app.HandleKey("enter")
		testassert.NotNil(t, app.Overview.dialog)
		app.HandleKey("enter")
		testassert.Eq(t, openCalls, 0, "focusRunning must prevent switch")
		testassert.Nil(t, app.pendingWork)
		testassert.Contains(t, ansi.Strip(app.View()), config.Text("tui.overview_switch_busy"))
	})
}

func TestNonPendingWorkMsgDoesNotChangeWorkInFlight(t *testing.T) {
	app := newOverviewTestApp(t, nil)
	app.pendingWork = func() any { return "tracked" }
	trackedCmd := app.takePending()
	testassert.Eq(t, app.workInFlight, 1)

	m := program{app: app}
	nonPendingMsgs := []workMsg{
		{payload: boardReadResult{seq: 99}},
		{payload: detailReadResult{seq: 99}},
		{payload: boardEventResult{seq: 99}},
		{payload: overviewReadResult{instance: 99, seq: 99}},
		{payload: policyResult{seq: 99}},
		{payload: agentStatusResult{seq: 99}},
		{payload: doctorLines{}},
	}
	for _, msg := range nonPendingMsgs {
		_, _ = m.Update(msg)
		testassert.Eq(t, app.workInFlight, 1, "non-pendingWork workMsg (%T) must not change workInFlight", msg.payload)
	}

	_, _ = m.Update(trackedCmd())
	testassert.Eq(t, app.workInFlight, 0, "only pendingWork workMsg may decrement workInFlight")
}

func TestOverviewSwitchCapturesRemoteRemarksWithoutStderr(t *testing.T) {
	home := t.TempDir()
	t.Setenv(remote.EnvClientHome, home)
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	httpServer, conn, projA, projB := newTwoProjectTestServer(t)

	cfgPath := filepath.Join(home, ".config", "kander", "config.json")
	cfg := config.DefaultConfig()
	cfg.Server.URL = httpServer.URL
	cfg.Project.Name = projA.Name
	testkit.WriteConfig(t, cfgPath, cfg, testkit.SetConfigEnv())

	dirB := t.TempDir()
	overlay := `{"server":{"url":"` + httpServer.URL + `"},"project":{"name":"` + projB.Name + `"}}`
	testassert.NoErr(t, os.WriteFile(filepath.Join(dirB, config.OverlayFilename), []byte(overlay), 0o600))

	clientID, err := remote.ClientID(home)
	testassert.NoErr(t, err)
	seed := makeRemoteSession(httpServer, conn, projB, home)
	err = seed.SaveCredential(remote.Credential{
		ServerURL:   httpServer.URL,
		ClientID:    clientID,
		ProjectID:   projB.ID,
		TaskID:      "20261219-remark-task",
		ExecutionID: "x-remark1234",
		Generation:  1,
		Token:       "tok-remark",
		TTL:         api.DurationOf(time.Minute),
		RenewedAt:   time.Now().UTC(),
	})
	testassert.NoErr(t, err)

	restoreWorker := remote.UseWorkerStarterForTest(func(string, string) (*remote.WorkerProcess, error) {
		return nil, errors.New("worker remark probe")
	})
	t.Cleanup(restoreWorker)

	restoreQuestions := remote.SuspendServerQuestions()
	t.Cleanup(restoreQuestions)

	origStderr := os.Stderr
	rPipe, wPipe, err := os.Pipe()
	testassert.NoErr(t, err)
	os.Stderr = wPipe
	stderrOut := make(chan string, 1)
	go func() {
		var buf bytes.Buffer
		_, _ = io.Copy(&buf, rPipe)
		stderrOut <- buf.String()
	}()
	restorePipe := func() string {
		if os.Stderr == wPipe {
			os.Stderr = origStderr
			_ = wPipe.Close()
		}
		got := <-stderrOut
		_ = rPipe.Close()
		return got
	}
	t.Cleanup(func() {
		if os.Stderr == wPipe {
			os.Stderr = origStderr
			_ = wPipe.Close()
			<-stderrOut
			_ = rPipe.Close()
		}
	})

	app := openOverviewWithSnapshot(t, 220, 24, OverviewSnapshot{
		GeneratedAt: time.Date(2026, 12, 19, 16, 40, 0, 0, time.UTC),
		Projects: []OverviewProject{
			{ID: projA.ID, Name: projA.Name, Current: true, LocalRoot: t.TempDir()},
			{ID: "p-mismatch-id", Name: projB.Name, Current: false, LocalRoot: dirB},
		},
	})
	app.OpenProjectSession = defaultOverviewProjectOpener
	app.ChangeWorkDir = func(string) error { return nil }

	app.HandleKey("tab")
	app.HandleKey("enter")
	testassert.NotNil(t, app.Overview.dialog)
	app.HandleKey("enter")
	msg := runSingleCmd(t, app.takePending())
	m := program{app: app}
	_, _ = m.Update(msg)

	capturedStderr := restorePipe()
	testassert.Eq(t, capturedStderr, "", "remote remarks during overview switch must not write to os.Stderr")
	testassert.NotNil(t, app.Overview)
	testassert.Contains(t, ansi.Strip(app.View()), "worker remark probe", "captured remote remark must appear in overview preview")
}

func TestOverviewHelpGroupIncludesEnterSwitch(t *testing.T) {
	app := newOverviewTestApp(t, nil)
	groups := app.boardHelpGroups()
	idx := slices.IndexFunc(groups, func(g helpGroup) bool {
		return g.Title == config.Text("tui.overview_help_title")
	})
	testassert.True(t, idx >= 0, "overview help group missing")
	entries := groups[idx].Entries
	testassert.True(t, slices.ContainsFunc(entries, func(e helpEntry) bool {
		return e.Keys == "Enter" && e.Desc == config.Text("tui.overview_help_switch")
	}), "overview help must document Enter switch")
}
