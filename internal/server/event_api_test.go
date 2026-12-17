package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/server/eventstore"
	"github.com/dualface/kander/v2/internal/testassert"
)

func doEventHTTP(t *testing.T, baseURL, path string, protocol int) (int, []byte) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, baseURL+path, nil)
	testassert.NoErr(t, err)

	req.Header.Set(api.HeaderProtocol, strconv.Itoa(protocol))
	req.Header.Set(api.HeaderClientID, "event-test-client")
	resp, err := http.DefaultClient.Do(req)
	testassert.NoErr(t, err)

	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	testassert.NoErr(t, err)

	return resp.StatusCode, body
}

func TestEventRoutesAuthorization(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	var seen []Request
	deny := false

	s, err := Open(Options{
		DataDir: FastTempDir(t),
		Version: "test",
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
		Hooks: Hooks{
			Authorize: func(_ context.Context, r Request) error {
				mu.Lock()
				defer mu.Unlock()
				seen = append(seen, r)
				if deny {
					return errors.New("denied by host")
				}
				return nil
			},
		},
	})
	testassert.NoErr(t, err)

	h := httptest.NewServer(s.Handler())
	t.Cleanup(func() { h.Close(); s.Close() })

	c, err := client.New(h.URL, "auth-client")
	testassert.NoErr(t, err)

	info, err := c.Register(t.Context(), "alpha", "")
	testassert.NoErr(t, err)

	mu.Lock()
	seen = nil
	deny = true
	mu.Unlock()

	cases := []struct {
		path      string
		pattern   string
		projectID string
		project   string
	}{
		{"/api/v1/events?wait=0", "GET /api/v1/events", "", ""},
		{"/api/v1/events/history", "GET /api/v1/events/history", "", ""},
		{"/api/v1/projects/" + info.ID + "/events/history", "GET /api/v1/projects/{project}/events/history", info.ID, "alpha"},
	}
	for _, tc := range cases {
		code, body := doEventHTTP(t, h.URL, tc.path, api.ProtocolVersion)
		testassert.Eq(t, code, http.StatusForbidden, "GET %s = %d (%s), want 403", tc.path, code, string(body))

		var apiErr api.Error
		if err := json.Unmarshal(body, &apiErr); err != nil {
			t.Fatalf("decode error body %q: %v", string(body), err)
		}
		testassert.Eq(t, apiErr.Code, api.CodeForbidden, "GET %s error code = %q, want %q", tc.path, apiErr.Code, api.CodeForbidden)
	}

	mu.Lock()
	gotSeen := append([]Request(nil), seen...)
	mu.Unlock()
	testassert.Eq(t, len(gotSeen), len(cases), "Authorize called %d times, want %d: %+v", len(gotSeen), len(cases), gotSeen)

	for i, tc := range cases {
		testassert.False(t, gotSeen[i].Pattern != tc.pattern || gotSeen[i].ProjectID != tc.projectID || gotSeen[i].Project != tc.project, "case %d Authorize request = %+v, want pattern=%q projectID=%q project=%q", i, gotSeen[i], tc.pattern, tc.projectID, tc.project)
	}
}

func TestProjectEventsStreamFilterLimitAndCompat(t *testing.T) {
	t.Parallel()
	s, err := Open(Options{DataDir: FastTempDir(t), Version: "test", Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	testassert.NoErr(t, err)

	h := httptest.NewServer(s.Handler())
	t.Cleanup(func() { h.Close(); s.Close() })

	c, err := client.New(h.URL, "stream-client")
	testassert.NoErr(t, err)

	info, err := c.Register(t.Context(), "alpha", "")
	testassert.NoErr(t, err)

	p := c.Project(info.ID)
	startCursor := mustHeadCursor(t, s.events)

	task1 := gcTodoTask(t, p, "one", "")
	task2 := gcTodoTask(t, p, "two", "")
	testassert.NoErr(t, testassert.ErrOf(p.Claim(t.Context(), "", task1.TaskID, api.ClaimRequest{BranchMode: "main-only", ClientID: "stream-client", ExecutionID: "exec-1", Owner: "claude"})))

	code, body := doEventHTTP(t, h.URL, "/api/v1/projects/"+info.ID+"/events?cursor="+startCursor+"&wait=0", 10)
	testassert.Eq(t, code, http.StatusOK, "proto 10 events = %d (%s)", code, string(body))
	testassert.NotContains(t, string(body), `"has_more"`, "proto 10 compat response unexpectedly included has_more: %s", string(body))

	var allPage api.EventPage
	testassert.NoErr(t, json.Unmarshal(body, &allPage))
	testassert.False(t, allPage.Reset || len(allPage.Events) < 6, "unexpected proto 10 event page: reset=%v count=%d", allPage.Reset, len(allPage.Events))

	var collected []api.Event
	cur := startCursor
	for {
		page, err := p.EventsWithOptions(t.Context(), api.EventStreamOptions{Cursor: cur, Limit: 2})
		testassert.NoErr(t, err)
		testassert.False(t, page.Reset, "unexpected reset while paging from %s", cur)
		testassert.False(t, len(page.Events) > 2, "limit=2 returned %d events", len(page.Events))

		collected = append(collected, page.Events...)
		cur = page.Cursor
		if !page.HasMore {
			break
		}
	}
	testassert.Eq(t, len(collected), len(allPage.Events), "paged events count = %d, want %d", len(collected), len(allPage.Events))

	movedPage, err := p.EventsWithOptions(t.Context(), api.EventStreamOptions{Cursor: startCursor, Types: []string{api.EventTypeTaskMoved}})
	testassert.NoErr(t, err)
	testassert.Eq(t, len(movedPage.Events), 2, "task.moved count = %d, want 2: %+v", len(movedPage.Events), movedPage.Events)

	for _, ev := range movedPage.Events {
		testassert.Eq(t, ev.Type, api.EventTypeTaskMoved, "unexpected event type %q in task.moved filter", ev.Type)
	}

	claimPage, err := p.EventsWithOptions(t.Context(), api.EventStreamOptions{Cursor: startCursor, Types: []string{"claim.*"}})
	testassert.NoErr(t, err)
	testassert.NotEq(t, len(claimPage.Events), 0, "claim.* filter returned no events")

	for _, ev := range claimPage.Events {
		testassert.True(t, strings.HasPrefix(ev.Type, "claim."), "unexpected event type %q in claim.* filter", ev.Type)
	}
	_ = task2

	manyTypes := make([]string, api.MaxEventTypeFilters+1)
	for i := range manyTypes {
		manyTypes[i] = api.EventTypeTaskCreated
	}
	for _, bad := range []string{
		"/api/v1/projects/" + info.ID + "/events?wait=0&limit=0",
		"/api/v1/projects/" + info.ID + "/events?wait=0&limit=1001",
		"/api/v1/projects/" + info.ID + "/events?wait=0&limit=abc",
		"/api/v1/projects/" + info.ID + "/events?wait=0&types=not_valid",
		"/api/v1/projects/" + info.ID + "/events?wait=0&types=*",
		"/api/v1/projects/" + info.ID + "/events?wait=0&types=" + strings.Join(manyTypes, ","),
	} {
		code, body := doEventHTTP(t, h.URL, bad, api.ProtocolVersion)
		testassert.Eq(t, code, http.StatusBadRequest, "GET %s = %d (%s), want 400", bad, code, string(body))
	}
}

func TestAllEventsStreamMultiProjectFilterAndImportIsolation(t *testing.T) {
	t.Parallel()
	s, err := Open(Options{DataDir: FastTempDir(t), Version: "test", Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	testassert.NoErr(t, err)

	h := httptest.NewServer(s.Handler())
	t.Cleanup(func() { h.Close(); s.Close() })

	c, err := client.New(h.URL, "global-client")
	testassert.NoErr(t, err)

	alphaInfo, err := c.Register(t.Context(), "alpha", "")
	testassert.NoErr(t, err)

	betaInfo, err := c.Register(t.Context(), "beta", "")
	testassert.NoErr(t, err)

	startCursor := mustHeadCursor(t, s.events)
	testassert.NoErr(t, testassert.ErrOf(c.Project(alphaInfo.ID).NewTask(t.Context(), "", api.NewTask{Type: "feature", Slug: "a1", Title: "Alpha One"})))
	testassert.NoErr(t, testassert.ErrOf(c.Project(betaInfo.ID).NewTask(t.Context(), "", api.NewTask{Type: "feature", Slug: "b1", Title: "Beta One"})))

	page, err := c.Events(t.Context(), api.EventStreamOptions{Cursor: startCursor})
	testassert.NoErr(t, err)
	testassert.False(t, page.Reset || len(page.Events) != 2, "global stream = %+v, want 2 events without reset", page)
	testassert.False(t, page.PolicyEpoch != "" || page.PolicyRevision != 0, "global stream must omit policy fields, got epoch=%q rev=%d", page.PolicyEpoch, page.PolicyRevision)
	testassert.False(t, page.Events[0].Seq >= page.Events[1].Seq, "non-monotonic seqs: %d >= %d", page.Events[0].Seq, page.Events[1].Seq)

	byID, err := c.Events(t.Context(), api.EventStreamOptions{Cursor: startCursor, Projects: []string{alphaInfo.ID}})
	testassert.NoErr(t, err)
	testassert.False(t, len(byID.Events) != 1 || byID.Events[0].ProjectID != alphaInfo.ID, "projects by ID = %+v", byID.Events)

	byName, err := c.Events(t.Context(), api.EventStreamOptions{Cursor: startCursor, Projects: []string{"beta"}})
	testassert.NoErr(t, err)
	testassert.False(t, len(byName.Events) != 1 || byName.Events[0].ProjectID != betaInfo.ID, "projects by name = %+v", byName.Events)

	code, _ := doEventHTTP(t, h.URL, "/api/v1/events?wait=0&projects=no-such-proj", api.ProtocolVersion)
	testassert.Eq(t, code, http.StatusNotFound, "unknown project = %d, want 404", code)

	code, _ = doEventHTTP(t, h.URL, "/api/v1/events?wait=0&projects=bad/name", api.ProtocolVersion)
	testassert.Eq(t, code, http.StatusBadRequest, "invalid project = %d, want 400", code)

	manyProjs := make([]string, api.MaxEventProjectFilters+1)
	for i := range manyProjs {
		manyProjs[i] = alphaInfo.ID
	}
	code, _ = doEventHTTP(t, h.URL, "/api/v1/events?wait=0&projects="+strings.Join(manyProjs, ","), api.ProtocolVersion)
	testassert.Eq(t, code, http.StatusBadRequest, "too many projects = %d, want 400", code)

	tipCursor := page.Cursor
	waitDone := make(chan api.EventPage, 1)
	waitErr := make(chan error, 1)
	var wg sync.WaitGroup
	wg.Go(func() {
		got, err := c.Events(t.Context(), api.EventStreamOptions{Cursor: tipCursor, Wait: 3 * time.Second})
		if err != nil {
			waitErr <- err
			return
		}
		waitDone <- got
	})
	time.Sleep(30 * time.Millisecond)
	testassert.NoErr(t, testassert.ErrOf(c.Project(betaInfo.ID).NewTask(t.Context(), "", api.NewTask{Type: "feature", Slug: "b2", Title: "Beta Two"})))

	select {
	case err := <-waitErr:
		t.Fatal(err)
	case woken := <-waitDone:
		testassert.False(t, woken.Reset || len(woken.Events) != 1 || woken.Events[0].ProjectID != betaInfo.ID, "long-poll woken page = %+v", woken)

		tipCursor = woken.Cursor
	case <-time.After(2 * time.Second):
		t.Fatal("global long-poll did not wake up on new event")
	}
	wg.Wait()
	testassert.NoErr(t, testassert.ErrOf(s.events.recordProjectReset(t.Context(), alphaInfo.ID, eventstore.Record{OutboxID: "import-test-1", Event: api.Event{Kind: "project_imported", Type: api.EventTypeProjectImported, ProjectID: alphaInfo.ID, ProjectName: "alpha", At: time.Now().UTC(), Source: "import"}})))

	projAfterReset, err := c.Project(alphaInfo.ID).Events(t.Context(), tipCursor, 0)
	testassert.NoErr(t, err)
	testassert.True(t, projAfterReset.Reset, "expected project stream reset after recordProjectReset, got %+v", projAfterReset)

	globalAfterReset, err := c.Events(t.Context(), api.EventStreamOptions{Cursor: tipCursor})
	testassert.NoErr(t, err)
	testassert.False(t, globalAfterReset.Reset || len(globalAfterReset.Events) != 1 || globalAfterReset.Events[0].Type != api.EventTypeProjectImported, "global stream must emit project.imported without reset: %+v", globalAfterReset)
}

func TestEventsHistoryQueriesPaginationFiltersAndNoBoardLock(t *testing.T) {
	t.Parallel()
	clock := &gcClock{}
	baseTime := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	clock.at.Store(baseTime.UnixNano())

	s, err := Open(Options{DataDir: FastTempDir(t), Now: clock.now, Version: "test", Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	testassert.NoErr(t, err)

	h := httptest.NewServer(s.Handler())
	t.Cleanup(func() { h.Close(); s.Close() })

	c, err := client.New(h.URL, "hist-client")
	testassert.NoErr(t, err)

	alphaInfo, err := c.Register(t.Context(), "alpha", "")
	testassert.NoErr(t, err)

	betaInfo, err := c.Register(t.Context(), "beta", "")
	testassert.NoErr(t, err)

	alpha := c.Project(alphaInfo.ID)
	beta := c.Project(betaInfo.ID)

	clock.advance(time.Minute)
	tAlpha := gcTodoTask(t, alpha, "alpha-card", "20261201-grp-group")
	clock.advance(time.Minute)
	midTime := clock.now().UTC()
	clock.advance(time.Minute)
	tBeta := gcTodoTask(t, beta, "beta-card", "")

	var descAll []api.Event
	var before uint64
	for {
		page, err := c.EventsHistory(t.Context(), api.EventHistoryOptions{Limit: 2, BeforeSeq: before})
		testassert.NoErr(t, err)
		testassert.False(t, page.Epoch == "" || page.HeadSeq == 0, "missing epoch/head_seq in history page: %+v", page)

		descAll = append(descAll, page.Events...)
		if !page.HasMore {
			break
		}
		testassert.NotEq(t, page.NextBeforeSeq, 0, "has_more=true without next_before_seq: %+v", page)

		before = page.NextBeforeSeq
	}
	for i := 1; i < len(descAll); i++ {
		testassert.False(t, descAll[i-1].Seq <= descAll[i].Seq, "desc history not strictly descending at %d: %d <= %d", i, descAll[i-1].Seq, descAll[i].Seq)
	}

	var ascAll []api.Event
	var after uint64
	for {
		page, err := c.EventsHistory(t.Context(), api.EventHistoryOptions{Order: "asc", Limit: 2, AfterSeq: after})
		testassert.NoErr(t, err)

		ascAll = append(ascAll, page.Events...)
		if !page.HasMore {
			break
		}
		testassert.NotEq(t, page.NextAfterSeq, 0, "has_more=true without next_after_seq: %+v", page)

		after = page.NextAfterSeq
	}
	testassert.False(t, len(ascAll) != len(descAll) || len(ascAll) == 0, "asc count = %d, desc count = %d", len(ascAll), len(descAll))
	testassert.Eq(t, ascAll[0].Seq, descAll[len(descAll)-1].Seq, "asc/desc endpoints mismatch: %d vs %d", ascAll[0].Seq, descAll[len(descAll)-1].Seq)

	byTask, err := alpha.EventsHistory(t.Context(), api.EventHistoryOptions{TaskID: tAlpha.TaskID})
	testassert.NoErr(t, err)
	testassert.NotEq(t, len(byTask.Events), 0, "project history by task_id returned empty")

	for _, ev := range byTask.Events {
		testassert.False(t, ev.TaskID != tAlpha.TaskID || ev.ProjectID != alphaInfo.ID, "unexpected event in task_id filter: %+v", ev)
	}

	byGroup, err := c.EventsHistory(t.Context(), api.EventHistoryOptions{GroupID: "20261201-grp-group"})
	testassert.NoErr(t, err)
	testassert.NotEq(t, len(byGroup.Events), 0, "global history by group_id returned empty")

	for _, ev := range byGroup.Events {
		testassert.Eq(t, ev.GroupID, "20261201-grp-group", "unexpected event in group_id filter: %+v", ev)
	}

	sincePage, err := c.EventsHistory(t.Context(), api.EventHistoryOptions{Since: &midTime, Projects: []string{"beta"}, Types: []string{api.EventTypeTaskCreated}})
	testassert.NoErr(t, err)
	testassert.False(t, len(sincePage.Events) != 1 || sincePage.Events[0].TaskID != tBeta.TaskID, "since+projects+types = %+v", sincePage.Events)

	for _, route := range []string{"/api/v1/events/history", "/api/v1/projects/" + alphaInfo.ID + "/events/history"} {
		for _, q := range []string{"?until=9999-12-31T00:00:00Z", "?since=0001-01-01T00:00:00Z", "?since=0001-01-01T00:00:00Z&until=9999-12-31T00:00:00Z"} {
			code, body := doEventHTTP(t, h.URL, route+q, api.ProtocolVersion)
			testassert.Eq(t, code, http.StatusOK, "GET %s%s = %d (%s), want 200", route, q, code, string(body))

			var page api.EventHistoryPage
			testassert.NoErr(t, json.Unmarshal(body, &page))
			testassert.NotEq(t, len(page.Events), 0, "GET %s%s returned empty history (nanosecond wrap-around): %s", route, q, string(body))
		}
		for _, q := range []string{"?since=9999-12-31T00:00:00Z", "?until=0001-01-01T00:00:00Z"} {
			code, body := doEventHTTP(t, h.URL, route+q, api.ProtocolVersion)
			testassert.Eq(t, code, http.StatusOK, "GET %s%s = %d (%s), want 200", route, q, code, string(body))

			var page api.EventHistoryPage
			testassert.NoErr(t, json.Unmarshal(body, &page))
			testassert.Eq(t, len(page.Events), 0, "GET %s%s = %d events, want 0", route, q, len(page.Events))
		}
	}

	for _, bad := range []string{
		"/api/v1/events/history?wait=1",
		"/api/v1/projects/" + alphaInfo.ID + "/events/history?wait=0",
		"/api/v1/projects/" + alphaInfo.ID + "/events/history?projects=" + betaInfo.ID,
		"/api/v1/events/history?after_seq=1&before_seq=5",
		"/api/v1/events/history?before_seq=0",
		"/api/v1/events/history?after_seq=1&order=desc",
		"/api/v1/events/history?before_seq=5&order=asc",
		"/api/v1/events/history?order=sideways",
		"/api/v1/events/history?since=not-a-time",
		"/api/v1/events/history?until=not-a-time",
		"/api/v1/events/history?since=2027-01-01T00:00:00Z&until=2026-01-01T00:00:00Z",
		"/api/v1/events/history?limit=0",
		"/api/v1/events/history?limit=1001",
	} {
		code, body := doEventHTTP(t, h.URL, bad, api.ProtocolVersion)
		testassert.Eq(t, code, http.StatusBadRequest, "GET %s = %d (%s), want 400", bad, code, string(body))
	}

	proj, err := s.project(alphaInfo.ID)
	testassert.NoErr(t, err)

	proj.lockBoard()
	done := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
		defer cancel()
		page, err := alpha.EventsHistory(ctx, api.EventHistoryOptions{Limit: 10})
		if err != nil {
			done <- err
			return
		}
		if len(page.Events) == 0 {
			done <- fmt.Errorf("expected events while board lock held")
			return
		}
		done <- nil
	}()
	select {
	case err := <-done:
		proj.unlockBoard()
		testassert.NoErr(t, err, "history query failed while board lock held")

	case <-time.After(time.Second):
		proj.unlockBoard()
		t.Fatal("GET /projects/{project}/events/history blocked on p.lockBoard()")
	}
}

func TestEventStreamTaskAndGroupFiltersAndLongPollCursorAdvance(t *testing.T) {
	t.Parallel()
	s, err := Open(Options{DataDir: FastTempDir(t), Version: "test", Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	testassert.NoErr(t, err)

	h := httptest.NewServer(s.Handler())
	t.Cleanup(func() { h.Close(); s.Close() })

	c, err := client.New(h.URL, "filter-stream-client")
	testassert.NoErr(t, err)

	alphaInfo, err := c.Register(t.Context(), "alpha", "")
	testassert.NoErr(t, err)
	betaInfo, err := c.Register(t.Context(), "beta", "")
	testassert.NoErr(t, err)

	alpha := c.Project(alphaInfo.ID)
	beta := c.Project(betaInfo.ID)
	startCursor := mustHeadCursor(t, s.events)

	t1 := gcTodoTask(t, alpha, "task-one", "20261217-grp-a-group")
	t2 := gcTodoTask(t, alpha, "task-two", "20261217-grp-b-group")
	t3 := gcTodoTask(t, beta, "task-three", "20261217-grp-a-group")

	byTask, err := alpha.EventsWithOptions(t.Context(), api.EventStreamOptions{Cursor: startCursor, TaskID: t1.TaskID})
	testassert.NoErr(t, err)
	testassert.NotEq(t, len(byTask.Events), 0, "project stream task_id filter returned empty")
	for _, ev := range byTask.Events {
		testassert.Eq(t, ev.TaskID, t1.TaskID)
		testassert.Eq(t, ev.ProjectID, alphaInfo.ID)
	}

	byGroupProj, err := alpha.EventsWithOptions(t.Context(), api.EventStreamOptions{Cursor: startCursor, GroupID: "20261217-grp-b-group"})
	testassert.NoErr(t, err)
	testassert.NotEq(t, len(byGroupProj.Events), 0, "project stream group_id filter returned empty")
	for _, ev := range byGroupProj.Events {
		testassert.Eq(t, ev.GroupID, "20261217-grp-b-group")
		testassert.Eq(t, ev.TaskID, t2.TaskID)
	}

	byGroupGlobal, err := c.Events(t.Context(), api.EventStreamOptions{Cursor: startCursor, GroupID: "20261217-grp-a-group", Types: []string{api.EventTypeTaskMoved}})
	testassert.NoErr(t, err)
	testassert.Eq(t, len(byGroupGlobal.Events), 2, "global group_id stream = %+v", byGroupGlobal.Events)
	for _, ev := range byGroupGlobal.Events {
		testassert.Eq(t, ev.GroupID, "20261217-grp-a-group")
	}

	byTaskGlobal, err := c.Events(t.Context(), api.EventStreamOptions{Cursor: startCursor, TaskID: t3.TaskID})
	testassert.NoErr(t, err)
	testassert.NotEq(t, len(byTaskGlobal.Events), 0)
	for _, ev := range byTaskGlobal.Events {
		testassert.Eq(t, ev.TaskID, t3.TaskID)
		testassert.Eq(t, ev.ProjectID, betaInfo.ID)
	}

	tipCursor := byTask.Cursor
	waitDone := make(chan api.EventPage, 1)
	waitErr := make(chan error, 1)
	var wg sync.WaitGroup
	wg.Go(func() {
		got, err := alpha.EventsWithOptions(t.Context(), api.EventStreamOptions{
			Cursor: tipCursor,
			TaskID: t1.TaskID,
			Wait:   3 * time.Second,
		})
		if err != nil {
			waitErr <- err
			return
		}
		waitDone <- got
	})

	time.Sleep(30 * time.Millisecond)
	testassert.NoErr(t, testassert.ErrOf(alpha.Assign(t.Context(), "", t2.TaskID, api.Assign{Assignee: "alice"})))
	testassert.NoErr(t, testassert.ErrOf(beta.Assign(t.Context(), "", t3.TaskID, api.Assign{Assignee: "bob"})))
	time.Sleep(30 * time.Millisecond)

	select {
	case err := <-waitErr:
		t.Fatalf("filtered long-poll failed on unrelated writes: %v", err)
	case early := <-waitDone:
		t.Fatalf("filtered long-poll woke early on unrelated writes: %+v", early)
	default:
	}

	testassert.NoErr(t, testassert.ErrOf(alpha.Assign(t.Context(), "", t1.TaskID, api.Assign{Assignee: "carol"})))

	select {
	case err := <-waitErr:
		t.Fatal(err)
	case woken := <-waitDone:
		testassert.False(t, woken.Reset || len(woken.Events) != 1, "filtered long-poll page = %+v", woken)
		testassert.Eq(t, woken.Events[0].TaskID, t1.TaskID)
		testassert.Eq(t, woken.Events[0].Type, api.EventTypeTaskAssigned)
	case <-time.After(2 * time.Second):
		t.Fatal("filtered long-poll did not wake on matching event")
	}
	wg.Wait()

	beforeTimeoutCursor := mustHeadCursor(t, s.events)
	var timeoutWg sync.WaitGroup
	timeoutDone := make(chan api.EventPage, 1)
	timeoutErr := make(chan error, 1)
	timeoutWg.Go(func() {
		got, err := alpha.EventsWithOptions(t.Context(), api.EventStreamOptions{
			Cursor: beforeTimeoutCursor,
			TaskID: t1.TaskID,
			Wait:   1 * time.Second,
		})
		if err != nil {
			timeoutErr <- err
			return
		}
		timeoutDone <- got
	})
	time.Sleep(30 * time.Millisecond)
	testassert.NoErr(t, testassert.ErrOf(alpha.Assign(t.Context(), "", t2.TaskID, api.Assign{Assignee: "dave"})))
	select {
	case err := <-timeoutErr:
		t.Fatal(err)
	case page := <-timeoutDone:
		testassert.False(t, page.Reset || len(page.Events) != 0, "expected empty timeout page, got %+v", page)
		testassert.NotEq(t, page.Cursor, beforeTimeoutCursor, "timeout cursor must advance past skipped unrelated writes")
	case <-time.After(3 * time.Second):
		t.Fatal("filtered long-poll did not time out")
	}
	timeoutWg.Wait()

	tooLong := strings.Repeat("a", 257)
	for _, bad := range []string{
		"/api/v1/events?wait=0&task_id=a&task_id=b",
		"/api/v1/events?wait=0&group_id=g1&group_id=g2",
		"/api/v1/events?wait=0&task_id=" + tooLong,
		"/api/v1/events?wait=0&group_id=" + tooLong,
		"/api/v1/events?wait=0&task_id=bad%00id",
		"/api/v1/events?wait=0&group_id=bad%00id",
		"/api/v1/events?wait=0&task_id=%ff",
		"/api/v1/projects/" + alphaInfo.ID + "/events?wait=0&projects=" + betaInfo.ID,
		"/api/v1/projects/" + alphaInfo.ID + "/events?wait=0&task_id=a&task_id=b",
		"/api/v1/projects/" + alphaInfo.ID + "/events?wait=0&group_id=" + tooLong,
		"/api/v1/projects/" + alphaInfo.ID + "/events?wait=0&group_id=bad%00id",
	} {
		code, body := doEventHTTP(t, h.URL, bad, api.ProtocolVersion)
		testassert.Eq(t, code, http.StatusBadRequest, "GET %s = %d (%s), want 400", bad, code, string(body))
	}
}
