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
)

func doEventHTTP(t *testing.T, baseURL, path string, protocol int) (int, []byte) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, baseURL+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set(api.HeaderProtocol, strconv.Itoa(protocol))
	req.Header.Set(api.HeaderClientID, "event-test-client")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, body
}

func TestEventRoutesAuthorization(t *testing.T) {
	var mu sync.Mutex
	var seen []Request
	deny := false

	s, err := Open(Options{
		DataDir: t.TempDir(),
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
	if err != nil {
		t.Fatal(err)
	}
	h := httptest.NewServer(s.Handler())
	t.Cleanup(func() { h.Close(); s.Close() })

	c, err := client.New(h.URL, "auth-client")
	if err != nil {
		t.Fatal(err)
	}
	info, err := c.Register(t.Context(), "alpha", "")
	if err != nil {
		t.Fatal(err)
	}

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
		if code != http.StatusForbidden {
			t.Fatalf("GET %s = %d (%s), want 403", tc.path, code, string(body))
		}
		var apiErr api.Error
		if err := json.Unmarshal(body, &apiErr); err != nil {
			t.Fatalf("decode error body %q: %v", string(body), err)
		}
		if apiErr.Code != api.CodeForbidden {
			t.Fatalf("GET %s error code = %q, want %q", tc.path, apiErr.Code, api.CodeForbidden)
		}
	}

	mu.Lock()
	gotSeen := append([]Request(nil), seen...)
	mu.Unlock()
	if len(gotSeen) != len(cases) {
		t.Fatalf("Authorize called %d times, want %d: %+v", len(gotSeen), len(cases), gotSeen)
	}
	for i, tc := range cases {
		if gotSeen[i].Pattern != tc.pattern || gotSeen[i].ProjectID != tc.projectID || gotSeen[i].Project != tc.project {
			t.Fatalf("case %d Authorize request = %+v, want pattern=%q projectID=%q project=%q", i, gotSeen[i], tc.pattern, tc.projectID, tc.project)
		}
	}
}

func TestProjectEventsStreamFilterLimitAndCompat(t *testing.T) {
	s, err := Open(Options{
		DataDir: t.TempDir(),
		Version: "test",
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	if err != nil {
		t.Fatal(err)
	}
	h := httptest.NewServer(s.Handler())
	t.Cleanup(func() { h.Close(); s.Close() })

	c, err := client.New(h.URL, "stream-client")
	if err != nil {
		t.Fatal(err)
	}
	info, err := c.Register(t.Context(), "alpha", "")
	if err != nil {
		t.Fatal(err)
	}
	p := c.Project(info.ID)
	startCursor := mustHeadCursor(t, s.events)

	// Generate distinct event types: task.created, task.updated, task.moved.
	task1 := gcTodoTask(t, p, "one", "")
	task2 := gcTodoTask(t, p, "two", "")
	if _, err := p.Claim(t.Context(), "", task1.TaskID, api.ClaimRequest{BranchMode: "main-only", ClientID: "stream-client", ExecutionID: "exec-1", Owner: "claude"}); err != nil {
		t.Fatal(err)
	}

	// Protocol 10 backward compatibility: omitting limit/types returns all <= 256 events without has_more.
	code, body := doEventHTTP(t, h.URL, "/api/v1/projects/"+info.ID+"/events?cursor="+startCursor+"&wait=0", 10)
	if code != http.StatusOK {
		t.Fatalf("proto 10 events = %d (%s)", code, string(body))
	}
	if strings.Contains(string(body), `"has_more"`) {
		t.Fatalf("proto 10 compat response unexpectedly included has_more: %s", string(body))
	}
	var allPage api.EventPage
	if err := json.Unmarshal(body, &allPage); err != nil {
		t.Fatal(err)
	}
	if allPage.Reset || len(allPage.Events) < 6 {
		t.Fatalf("unexpected proto 10 event page: reset=%v count=%d", allPage.Reset, len(allPage.Events))
	}

	// Paginated read with limit=2 and has_more chaining.
	var collected []api.Event
	cur := startCursor
	for {
		page, err := p.EventsWithOptions(t.Context(), api.EventStreamOptions{Cursor: cur, Limit: 2})
		if err != nil {
			t.Fatal(err)
		}
		if page.Reset {
			t.Fatalf("unexpected reset while paging from %s", cur)
		}
		if len(page.Events) > 2 {
			t.Fatalf("limit=2 returned %d events", len(page.Events))
		}
		collected = append(collected, page.Events...)
		cur = page.Cursor
		if !page.HasMore {
			break
		}
	}
	if len(collected) != len(allPage.Events) {
		t.Fatalf("paged events count = %d, want %d", len(collected), len(allPage.Events))
	}

	// Exact type filter.
	movedPage, err := p.EventsWithOptions(t.Context(), api.EventStreamOptions{
		Cursor: startCursor,
		Types:  []string{api.EventTypeTaskMoved},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(movedPage.Events) != 2 {
		t.Fatalf("task.moved count = %d, want 2: %+v", len(movedPage.Events), movedPage.Events)
	}
	for _, ev := range movedPage.Events {
		if ev.Type != api.EventTypeTaskMoved {
			t.Fatalf("unexpected event type %q in task.moved filter", ev.Type)
		}
	}

	// Domain wildcard filter: claim.*
	claimPage, err := p.EventsWithOptions(t.Context(), api.EventStreamOptions{
		Cursor: startCursor,
		Types:  []string{"claim.*"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(claimPage.Events) == 0 {
		t.Fatal("claim.* filter returned no events")
	}
	for _, ev := range claimPage.Events {
		if !strings.HasPrefix(ev.Type, "claim.") {
			t.Fatalf("unexpected event type %q in claim.* filter", ev.Type)
		}
	}
	_ = task2

	// Invalid query parameters return HTTP 400.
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
		if code != http.StatusBadRequest {
			t.Fatalf("GET %s = %d (%s), want 400", bad, code, string(body))
		}
	}
}

func TestAllEventsStreamMultiProjectFilterAndImportIsolation(t *testing.T) {
	s, err := Open(Options{
		DataDir: t.TempDir(),
		Version: "test",
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	if err != nil {
		t.Fatal(err)
	}
	h := httptest.NewServer(s.Handler())
	t.Cleanup(func() { h.Close(); s.Close() })

	c, err := client.New(h.URL, "global-client")
	if err != nil {
		t.Fatal(err)
	}
	alphaInfo, err := c.Register(t.Context(), "alpha", "")
	if err != nil {
		t.Fatal(err)
	}
	betaInfo, err := c.Register(t.Context(), "beta", "")
	if err != nil {
		t.Fatal(err)
	}
	startCursor := mustHeadCursor(t, s.events)

	if _, err := c.Project(alphaInfo.ID).NewTask(t.Context(), "", api.NewTask{Type: "feature", Slug: "a1", Title: "Alpha One"}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Project(betaInfo.ID).NewTask(t.Context(), "", api.NewTask{Type: "feature", Slug: "b1", Title: "Beta One"}); err != nil {
		t.Fatal(err)
	}

	// Unfiltered global stream returns both projects in monotonic seq order and omits policy metadata.
	page, err := c.Events(t.Context(), api.EventStreamOptions{Cursor: startCursor})
	if err != nil {
		t.Fatal(err)
	}
	if page.Reset || len(page.Events) != 2 {
		t.Fatalf("global stream = %+v, want 2 events without reset", page)
	}
	if page.PolicyEpoch != "" || page.PolicyRevision != 0 {
		t.Fatalf("global stream must omit policy fields, got epoch=%q rev=%d", page.PolicyEpoch, page.PolicyRevision)
	}
	if page.Events[0].Seq >= page.Events[1].Seq {
		t.Fatalf("non-monotonic seqs: %d >= %d", page.Events[0].Seq, page.Events[1].Seq)
	}

	// Filter by project ID and by registered project name.
	byID, err := c.Events(t.Context(), api.EventStreamOptions{Cursor: startCursor, Projects: []string{alphaInfo.ID}})
	if err != nil {
		t.Fatal(err)
	}
	if len(byID.Events) != 1 || byID.Events[0].ProjectID != alphaInfo.ID {
		t.Fatalf("projects by ID = %+v", byID.Events)
	}
	byName, err := c.Events(t.Context(), api.EventStreamOptions{Cursor: startCursor, Projects: []string{"beta"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(byName.Events) != 1 || byName.Events[0].ProjectID != betaInfo.ID {
		t.Fatalf("projects by name = %+v", byName.Events)
	}

	// Unknown project returns 404; invalid or >64 projects return 400.
	code, _ := doEventHTTP(t, h.URL, "/api/v1/events?wait=0&projects=no-such-proj", api.ProtocolVersion)
	if code != http.StatusNotFound {
		t.Fatalf("unknown project = %d, want 404", code)
	}
	code, _ = doEventHTTP(t, h.URL, "/api/v1/events?wait=0&projects=bad/name", api.ProtocolVersion)
	if code != http.StatusBadRequest {
		t.Fatalf("invalid project = %d, want 400", code)
	}
	manyProjs := make([]string, api.MaxEventProjectFilters+1)
	for i := range manyProjs {
		manyProjs[i] = alphaInfo.ID
	}
	code, _ = doEventHTTP(t, h.URL, "/api/v1/events?wait=0&projects="+strings.Join(manyProjs, ","), api.ProtocolVersion)
	if code != http.StatusBadRequest {
		t.Fatalf("too many projects = %d, want 400", code)
	}

	// Long-poll wakes promptly when a new event is appended.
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
	if _, err := c.Project(betaInfo.ID).NewTask(t.Context(), "", api.NewTask{Type: "feature", Slug: "b2", Title: "Beta Two"}); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-waitErr:
		t.Fatal(err)
	case woken := <-waitDone:
		if woken.Reset || len(woken.Events) != 1 || woken.Events[0].ProjectID != betaInfo.ID {
			t.Fatalf("long-poll woken page = %+v", woken)
		}
		tipCursor = woken.Cursor
	case <-time.After(2 * time.Second):
		t.Fatal("global long-poll did not wake up on new event")
	}
	wg.Wait()

	// Single-project reset resets project stream for alpha without resetting global stream.
	if _, err := s.events.recordProjectReset(t.Context(), alphaInfo.ID, eventstore.Record{
		OutboxID: "import-test-1",
		Event: api.Event{
			Kind:        "project_imported",
			Type:        api.EventTypeProjectImported,
			ProjectID:   alphaInfo.ID,
			ProjectName: "alpha",
			At:          time.Now().UTC(),
			Source:      "import",
		},
	}); err != nil {
		t.Fatal(err)
	}
	projAfterReset, err := c.Project(alphaInfo.ID).Events(t.Context(), tipCursor, 0)
	if err != nil {
		t.Fatal(err)
	}
	if !projAfterReset.Reset {
		t.Fatalf("expected project stream reset after recordProjectReset, got %+v", projAfterReset)
	}
	globalAfterReset, err := c.Events(t.Context(), api.EventStreamOptions{Cursor: tipCursor})
	if err != nil {
		t.Fatal(err)
	}
	if globalAfterReset.Reset || len(globalAfterReset.Events) != 1 || globalAfterReset.Events[0].Type != api.EventTypeProjectImported {
		t.Fatalf("global stream must emit project.imported without reset: %+v", globalAfterReset)
	}
}

func TestEventsHistoryQueriesPaginationFiltersAndNoBoardLock(t *testing.T) {
	clock := &gcClock{}
	baseTime := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	clock.at.Store(baseTime.UnixNano())

	s, err := Open(Options{
		DataDir: t.TempDir(),
		Now:     clock.now,
		Version: "test",
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	if err != nil {
		t.Fatal(err)
	}
	h := httptest.NewServer(s.Handler())
	t.Cleanup(func() { h.Close(); s.Close() })

	c, err := client.New(h.URL, "hist-client")
	if err != nil {
		t.Fatal(err)
	}
	alphaInfo, err := c.Register(t.Context(), "alpha", "")
	if err != nil {
		t.Fatal(err)
	}
	betaInfo, err := c.Register(t.Context(), "beta", "")
	if err != nil {
		t.Fatal(err)
	}
	alpha := c.Project(alphaInfo.ID)
	beta := c.Project(betaInfo.ID)

	clock.advance(time.Minute)
	tAlpha := gcTodoTask(t, alpha, "alpha-card", "20261201-grp-group")
	clock.advance(time.Minute)
	midTime := clock.now().UTC()
	clock.advance(time.Minute)
	tBeta := gcTodoTask(t, beta, "beta-card", "")

	// Default order is desc; paginate through all history via next_before_seq.
	var descAll []api.Event
	var before uint64
	for {
		page, err := c.EventsHistory(t.Context(), api.EventHistoryOptions{Limit: 2, BeforeSeq: before})
		if err != nil {
			t.Fatal(err)
		}
		if page.Epoch == "" || page.HeadSeq == 0 {
			t.Fatalf("missing epoch/head_seq in history page: %+v", page)
		}
		descAll = append(descAll, page.Events...)
		if !page.HasMore {
			break
		}
		if page.NextBeforeSeq == 0 {
			t.Fatalf("has_more=true without next_before_seq: %+v", page)
		}
		before = page.NextBeforeSeq
	}
	for i := 1; i < len(descAll); i++ {
		if descAll[i-1].Seq <= descAll[i].Seq {
			t.Fatalf("desc history not strictly descending at %d: %d <= %d", i, descAll[i-1].Seq, descAll[i].Seq)
		}
	}

	// Asc order pagination via next_after_seq matches reversed desc.
	var ascAll []api.Event
	var after uint64
	for {
		page, err := c.EventsHistory(t.Context(), api.EventHistoryOptions{Order: "asc", Limit: 2, AfterSeq: after})
		if err != nil {
			t.Fatal(err)
		}
		ascAll = append(ascAll, page.Events...)
		if !page.HasMore {
			break
		}
		if page.NextAfterSeq == 0 {
			t.Fatalf("has_more=true without next_after_seq: %+v", page)
		}
		after = page.NextAfterSeq
	}
	if len(ascAll) != len(descAll) || len(ascAll) == 0 {
		t.Fatalf("asc count = %d, desc count = %d", len(ascAll), len(descAll))
	}
	if ascAll[0].Seq != descAll[len(descAll)-1].Seq {
		t.Fatalf("asc/desc endpoints mismatch: %d vs %d", ascAll[0].Seq, descAll[len(descAll)-1].Seq)
	}

	// Filters: task_id, group_id, types, since/until, projects.
	byTask, err := alpha.EventsHistory(t.Context(), api.EventHistoryOptions{TaskID: tAlpha.TaskID})
	if err != nil {
		t.Fatal(err)
	}
	if len(byTask.Events) == 0 {
		t.Fatal("project history by task_id returned empty")
	}
	for _, ev := range byTask.Events {
		if ev.TaskID != tAlpha.TaskID || ev.ProjectID != alphaInfo.ID {
			t.Fatalf("unexpected event in task_id filter: %+v", ev)
		}
	}

	byGroup, err := c.EventsHistory(t.Context(), api.EventHistoryOptions{GroupID: "20261201-grp-group"})
	if err != nil {
		t.Fatal(err)
	}
	if len(byGroup.Events) == 0 {
		t.Fatal("global history by group_id returned empty")
	}
	for _, ev := range byGroup.Events {
		if ev.GroupID != "20261201-grp-group" {
			t.Fatalf("unexpected event in group_id filter: %+v", ev)
		}
	}

	sincePage, err := c.EventsHistory(t.Context(), api.EventHistoryOptions{
		Since:    &midTime,
		Projects: []string{"beta"},
		Types:    []string{api.EventTypeTaskCreated},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(sincePage.Events) != 1 || sincePage.Events[0].TaskID != tBeta.TaskID {
		t.Fatalf("since+projects+types = %+v", sincePage.Events)
	}

	// Out-of-int64-nanosecond-range valid RFC3339 sentinels must not wrap around.
	for _, route := range []string{
		"/api/v1/events/history",
		"/api/v1/projects/" + alphaInfo.ID + "/events/history",
	} {
		for _, q := range []string{
			"?until=9999-12-31T00:00:00Z",
			"?since=0001-01-01T00:00:00Z",
			"?since=0001-01-01T00:00:00Z&until=9999-12-31T00:00:00Z",
		} {
			code, body := doEventHTTP(t, h.URL, route+q, api.ProtocolVersion)
			if code != http.StatusOK {
				t.Fatalf("GET %s%s = %d (%s), want 200", route, q, code, string(body))
			}
			var page api.EventHistoryPage
			if err := json.Unmarshal(body, &page); err != nil {
				t.Fatal(err)
			}
			if len(page.Events) == 0 {
				t.Fatalf("GET %s%s returned empty history (nanosecond wrap-around): %s", route, q, string(body))
			}
		}
		for _, q := range []string{
			"?since=9999-12-31T00:00:00Z",
			"?until=0001-01-01T00:00:00Z",
		} {
			code, body := doEventHTTP(t, h.URL, route+q, api.ProtocolVersion)
			if code != http.StatusOK {
				t.Fatalf("GET %s%s = %d (%s), want 200", route, q, code, string(body))
			}
			var page api.EventHistoryPage
			if err := json.Unmarshal(body, &page); err != nil {
				t.Fatal(err)
			}
			if len(page.Events) != 0 {
				t.Fatalf("GET %s%s = %d events, want 0", route, q, len(page.Events))
			}
		}
	}

	// Invalid history query parameters return HTTP 400.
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
		if code != http.StatusBadRequest {
			t.Fatalf("GET %s = %d (%s), want 400", bad, code, string(body))
		}
	}

	// Concurrency proof: GET /projects/{project}/events/history does NOT acquire p.lockBoard().
	proj, err := s.project(alphaInfo.ID)
	if err != nil {
		t.Fatal(err)
	}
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
		if err != nil {
			t.Fatalf("history query failed while board lock held: %v", err)
		}
	case <-time.After(time.Second):
		proj.unlockBoard()
		t.Fatal("GET /projects/{project}/events/history blocked on p.lockBoard()")
	}
}
