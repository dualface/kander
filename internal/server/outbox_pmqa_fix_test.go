package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/server/eventstore"
	"github.com/dualface/kander/v2/internal/testassert"
)

func pendingControlFiles(t *testing.T, p *project) []string {
	t.Helper()
	var names []string
	testassert.NoErr(t, p.readTx(t.Context(), func(r *board.ReadTx) error {
		ctrl, err := r.ListPendingControlEvents()
		if err != nil {
			return err
		}
		for _, c := range ctrl {
			names = append(names, c.EventKey)
		}
		ob, err := r.ListOutbox(0)
		if err != nil {
			return err
		}
		for _, o := range ob {
			names = append(names, o.OpID)
		}
		return nil
	}))

	slices.Sort(names)
	return names
}

func readProjectEventsHTTP(t *testing.T, baseURL, projectID, after string) api.EventPage {
	t.Helper()
	endpoint := baseURL + "/api/v1/projects/" + projectID + "/events?wait=0"
	if after != "" {
		endpoint += "&cursor=" + after
	}
	req, err := http.NewRequest(http.MethodGet, endpoint, nil)
	testassert.NoErr(t, err)

	req.Header.Set(api.HeaderProtocol, strconv.Itoa(api.ProtocolVersion))
	resp, err := http.DefaultClient.Do(req)
	testassert.NoErr(t, err)

	defer func() { _ = resp.Body.Close() }()
	testassert.Eq(t, resp.StatusCode, http.StatusOK, "GET %s status = %d, want 200", endpoint, resp.StatusCode)

	var page api.EventPage
	testassert.NoErr(t, json.NewDecoder(resp.Body).Decode(&page))

	return page
}

func readProjectHistory(t *testing.T, s *Server, projectID string) []api.Event {
	t.Helper()
	page, err := s.events.store.QueryHistory(t.Context(), eventstore.HistoryRequest{Projects: []string{projectID}, Order: "asc", Limit: 200})
	testassert.NoErr(t, err)

	return page.Events
}

func TestPMQA001ImportPendingRetainedUntilResetRecorded(t *testing.T) {
	t.Parallel()
	t.Run("crash at recorded checkpoint preserves metadata and recovers reset on restart", func(t *testing.T) {
		dir := FastTempDir(t)
		source := v1Board(t)
		s, err := Open(Options{
			DataDir: dir,
			Version: "test",
			Hooks: Hooks{
				Attribution: func(context.Context) (string, bool) { return "import-admin", true },
			},
		})
		testassert.NoErr(t, err)

		h := httptest.NewServer(s.Handler())
		c, err := client.New(h.URL, "host-a")
		testassert.NoErr(t, err)

		infoA, err := c.Register(t.Context(), "proj-a", "")
		testassert.NoErr(t, err)

		infoB, err := c.Register(t.Context(), "proj-b", "")
		testassert.NoErr(t, err)
		testassert.NoErr(t, testassert.ErrOf(c.Project(infoA.ID).NewTask(t.Context(), "seed-a", api.NewTask{Type: "feature", Slug: "seed-a", Title: "Seed A"})))
		testassert.NoErr(t, testassert.ErrOf(c.Project(infoB.ID).NewTask(t.Context(), "seed-b", api.NewTask{Type: "feature", Slug: "seed-b", Title: "Seed B"})))

		cursorBefore := mustHeadCursor(t, s.events)

		s.publicationFault = func(stage string) error {
			if stage == "outbox-before-drain" {
				return errors.New("crash before outbox drain")
			}
			return nil
		}
		testassert.NoErr(t, testassert.ErrOf(uploadTestBoard(t, h.URL, api.ImportRequest{Project: "proj-a", From: source})), "upload import failed")

		projA, err := s.project(infoA.ID)
		testassert.NoErr(t, err)

		if left := outboxFiles(t, projA); len(left) == 0 {
			t.Fatalf("expected undrained import outbox row in SQLite")
		}
		h.Close()
		testassert.NoErr(t, s.Close())

		s2, h2 := openTest(t, dir, nil)
		defer func() { h2.Close(); _ = s2.Close() }()
		projA2, err := s2.project(infoA.ID)
		testassert.NoErr(t, err)

		if left := outboxFiles(t, projA2); len(left) != 0 {
			t.Fatalf("outbox not drained after restart: %v", left)
		}
		pageA := readProjectEventsHTTP(t, h2.URL, infoA.ID, cursorBefore)
		testassert.True(t, pageA.Reset, "imported project A old cursor did not receive reset: %+v", pageA)

		pageB := readProjectEventsHTTP(t, h2.URL, infoB.ID, cursorBefore)
		testassert.False(t, pageB.Reset, "unrelated project B cursor unexpectedly reset: %+v", pageB)

		allA := readProjectHistory(t, s2, infoA.ID)
		var imported []api.Event
		for _, ev := range allA {
			if ev.Type == api.EventTypeProjectImported {
				imported = append(imported, ev)
			}
		}
		testassert.Eq(t, len(imported), 1, "project.imported count = %d, want 1 (%+v)", len(imported), imported)
		testassert.Eq(t, imported[0].Actor, "import-admin", "recovered project.imported actor = %q, want import-admin", imported[0].Actor)
		testassert.NoErr(t, testassert.ErrOf(s2.Import("proj-a", "", source)))

		allAAfter := readProjectHistory(t, s2, infoA.ID)
		importedCount := 0
		for _, ev := range allAAfter {
			if ev.Type == api.EventTypeProjectImported {
				importedCount++
			}
		}
		testassert.Eq(t, importedCount, 1, "same-snapshot replay duplicated project.imported: count = %d", importedCount)
	})

	t.Run("crash at event-recorded checkpoint removes intent idempotently on restart", func(t *testing.T) {
		dir := FastTempDir(t)
		source := v1Board(t)
		s, h := openTest(t, dir, nil)
		c, err := client.New(h.URL, "host-a")
		testassert.NoErr(t, err)

		infoA, err := c.Register(t.Context(), "proj-evrec", "")
		testassert.NoErr(t, err)

		cursorBefore := mustHeadCursor(t, s.events)

		s.publicationFault = func(stage string) error {
			if stage == "outbox-before-drain" {
				return errors.New("crash before outbox drain")
			}
			return nil
		}
		testassert.NoErr(t, testassert.ErrOf(s.Import("proj-evrec", "", source)), "import failed")

		projA, err := s.project(infoA.ID)
		testassert.NoErr(t, err)

		if left := outboxFiles(t, projA); len(left) == 0 {
			t.Fatalf("expected undrained import outbox row in SQLite")
		}
		h.Close()
		testassert.NoErr(t, s.Close())

		s2, h2 := openTest(t, dir, nil)
		defer func() { h2.Close(); _ = s2.Close() }()
		projA2, err := s2.project(infoA.ID)
		testassert.NoErr(t, err)

		if left := outboxFiles(t, projA2); len(left) != 0 {
			t.Fatalf("outbox not drained on restart: %v", left)
		}
		pageA := readProjectEventsHTTP(t, h2.URL, infoA.ID, cursorBefore)
		testassert.True(t, pageA.Reset, "expected reset for old cursor after event-recorded recovery: %+v", pageA)

		all := readProjectHistory(t, s2, infoA.ID)
		count := 0
		for _, ev := range all {
			if ev.Type == api.EventTypeProjectImported {
				count++
			}
		}
		testassert.Eq(t, count, 1, "event-recorded crash recovery duplicated project.imported: count = %d", count)
	})

	t.Run("sqlite error during RecordProjectReset retains intent until restart", func(t *testing.T) {
		dir := FastTempDir(t)
		source := v1Board(t)
		s, h := openTest(t, dir, nil)
		c, err := client.New(h.URL, "host-a")
		testassert.NoErr(t, err)

		infoA, err := c.Register(t.Context(), "proj-sqlerr", "")
		testassert.NoErr(t, err)

		cursorBefore := mustHeadCursor(t, s.events)

		s.importFault = func(step string) error {
			if step == "prepared" {
				_ = s.events.store.Close()
			}
			return nil
		}
		testassert.NoErr(t, testassert.ErrOf(s.Import("proj-sqlerr", "", source)), "import commit failed")

		projA, err := s.project(infoA.ID)
		testassert.NoErr(t, err)

		if left := outboxFiles(t, projA); len(left) == 0 {
			t.Fatal("import outbox row was deleted despite RecordProjectReset failure")
		}
		h.Close()
		_ = s.Close()

		s2, h2 := openTest(t, dir, nil)
		defer func() { h2.Close(); _ = s2.Close() }()
		projA2, err := s2.project(infoA.ID)
		testassert.NoErr(t, err)

		if left := outboxFiles(t, projA2); len(left) != 0 {
			t.Fatalf("import outbox row not cleaned after restart recovery: %v", left)
		}
		pageA := readProjectEventsHTTP(t, h2.URL, infoA.ID, cursorBefore)
		testassert.True(t, pageA.Reset, "old cursor was not reset after restart recovery: %+v", pageA)
	})
}

func TestPMQA002ControlEventsWriteAheadAndMultiOpQueue(t *testing.T) {
	t.Parallel()
	t.Run("policy commit cutpoint recovers event and aborted cutpoint emits zero", func(t *testing.T) {
		f := newPolicyFixture(t, Hooks{})
		cursor := mustHeadCursor(t, f.srv.events)

		p := f.policyProject()
		f.client.Retries = 0
		p.policyFaultHook = func(stage string) {
			if stage == "audit-appended" {
				panic("simulated crash before policy commit")
			}
		}
		_, _ = f.put("pol-abort", 0, policyValues("main-only"))
		f.http.Close()
		if staged := pendingControlFiles(t, p); len(staged) != 0 {
			t.Fatalf("aborted policy attempt staged unexpected outbox rows: %v", staged)
		}
		f.restart()
		page := mustReadEvents(t, f.srv.events, f.info.ID, cursor, 0)
		for _, ev := range page.Events {
			testassert.NotEq(t, ev.Type, api.EventTypeProjectPolicyUpdated, "aborted policy attempt leaked event: %+v", ev)
		}
		if left := pendingControlFiles(t, f.policyProject()); len(left) != 0 {
			t.Fatalf("aborted pending control files not discarded on startup: %v", left)
		}

		p = f.policyProject()
		p.policyFaultHook = func(stage string) {
			if stage == "policy-replaced" {
				panic("simulated crash at policy-replaced")
			}
		}
		func() {
			defer func() { _ = recover() }()
			_, _ = f.put("pol-commit", 0, policyValues("main-only"))
		}()
		f.restart()
		page = mustReadEvents(t, f.srv.events, f.info.ID, cursor, 0)
		var policyEvs []api.Event
		for _, ev := range page.Events {
			if ev.Type == api.EventTypeProjectPolicyUpdated {
				policyEvs = append(policyEvs, ev)
			}
		}
		testassert.False(t, len(policyEvs) != 1 || policyEvs[0].Revision != 1, "policy events after policy-replaced crash = %+v, want 1 rev=1", policyEvs)
		testassert.NoErr(t, testassert.ErrOf(f.put("pol-commit", 0, policyValues("main-only"))))

		page = mustReadEvents(t, f.srv.events, f.info.ID, cursor, 0)
		count := 0
		for _, ev := range page.Events {
			if ev.Type == api.EventTypeProjectPolicyUpdated {
				count++
			}
		}
		testassert.Eq(t, count, 1, "policy retry duplicated event: count = %d", count)
	})

	t.Run("two consecutive policy updates during drain failure do not overwrite each other", func(t *testing.T) {
		f := newPolicyFixture(t, Hooks{})
		cursor := mustHeadCursor(t, f.srv.events)
		f.srv.publicationFault = func(stage string) error {
			if stage == "outbox-before-drain" {
				return errors.New("temporary sqlite outage")
			}
			return nil
		}
		testassert.NoErr(t, testassert.ErrOf(f.put("pol-1", 0, policyValues("main-only"))))
		testassert.NoErr(t, testassert.ErrOf(f.put("pol-2", 1, policyValues("main-develop"))))

		queued := pendingControlFiles(t, f.policyProject())
		testassert.Eq(t, len(queued), 2, "queued pending control files = %v, want 2 distinct files", queued)

		if page := mustReadEvents(t, f.srv.events, f.info.ID, cursor, 0); len(page.Events) != 0 {
			t.Fatalf("expected 0 drained events during outage, got %+v", page.Events)
		}

		f.restart()
		page := mustReadEvents(t, f.srv.events, f.info.ID, cursor, 0)
		var revs []uint64
		for _, ev := range page.Events {
			if ev.Type == api.EventTypeProjectPolicyUpdated {
				revs = append(revs, ev.Revision)
			}
		}
		testassert.True(t, slices.Equal(revs, []uint64{1, 2}), "drained policy revisions = %v, want [1 2]", revs)

		if left := pendingControlFiles(t, f.policyProject()); len(left) != 0 {
			t.Fatalf("leftover pending control files after drain: %v", left)
		}
	})

	t.Run("binding commit cutpoint recovers event and aborted cutpoint emits zero", func(t *testing.T) {
		f := newRebindFixture(t)
		cursor := mustHeadCursor(t, f.srv.events)

		p := f.policyProject()
		f.client.Retries = 0
		f.srv.controlStageHook = func(kind string) {
			if kind == "binding" {
				panic("simulated crash after staging binding intent")
			}
		}
		_, _ = f.project.Rebind(t.Context(), "bind-abort", api.ProjectBindingUpdate{ExpectedRemote: rebindOldRemote, Remote: "https://example.com/team/golf-aborted.git"})

		f.http.Close()
		if staged := pendingControlFiles(t, p); len(staged) != 1 {
			t.Fatalf("expected 1 staged binding intent before restart, got %v", staged)
		}
		f.restart()
		page := mustReadEvents(t, f.srv.events, f.info.ID, cursor, 0)
		for _, ev := range page.Events {
			testassert.NotEq(t, ev.Type, api.EventTypeProjectRebound, "aborted rebind leaked event: %+v", ev)
		}
		if left := pendingControlFiles(t, f.policyProject()); len(left) != 0 {
			t.Fatalf("aborted binding intent not discarded on startup: %v", left)
		}

		p = f.policyProject()
		p.bindingFaultHook = func(stage string) {
			if stage == "registry-replaced" {
				panic("simulated crash at registry-replaced")
			}
		}
		func() {
			defer func() { _ = recover() }()
			_, _ = f.project.Rebind(t.Context(), "bind-commit", api.ProjectBindingUpdate{ExpectedRemote: rebindOldRemote, Remote: "https://example.com/team/golf-rebound.git"})
		}()
		f.restart()
		page = mustReadEvents(t, f.srv.events, f.info.ID, cursor, 0)
		var rebound []api.Event
		for _, ev := range page.Events {
			if ev.Type == api.EventTypeProjectRebound {
				rebound = append(rebound, ev)
			}
		}
		testassert.Eq(t, len(rebound), 1, "project.rebound events after registry-replaced crash = %+v, want 1", rebound)

		var data struct {
			BindingRevision uint64 `json:"binding_revision"`
			Remote          string `json:"remote"`
		}
		testassert.NoErr(t, json.Unmarshal(rebound[0].Data, &data))
		testassert.False(t, data.BindingRevision != 1 || data.Remote != "https://example.com/team/golf-rebound.git", "rebound event data = %+v", data)
	})
}

func TestPMQA003RollbackEventSharesRedactedBoundedReason(t *testing.T) {
	t.Parallel()
	dir := FastTempDir(t)
	s, h := openTest(t, dir, nil)
	defer func() { h.Close(); _ = s.Close() }()
	p, id := prepareTodo(t, h.URL)
	grant, err := p.Claim(t.Context(), "claim-rb", id, api.ClaimRequest{Owner: "claude", ClientID: "host-a", ExecutionID: "exec-rb-1", BranchMode: "main-develop", Start: &api.StartInput{Session: "s1", Window: "w1", ExecResolved: "claude"}})
	testassert.NoErr(t, err)

	cursor := mustHeadCursor(t, s.events)

	secretReason := "launch failed: Authorization: Bearer super-secret-token-xyz token=ghp_1234567890abcdefghijklmnop " + strings.Repeat("diagnostic-detail ", 30)
	claim := client.Claim{Token: grant.Token, Generation: grant.Claim.Generation}
	testassert.NoErr(t, testassert.ErrOf(p.Execution(t.Context(), "exec-rb", id, api.ExecutionUpdate{Action: api.ExecutionRollback, Reason: secretReason}, claim)))

	rec, err := p.ExecutionRecord(t.Context(), id)
	testassert.NoErr(t, err)
	testassert.False(t, strings.Contains(rec.Failure, "super-secret-token-xyz") || strings.Contains(rec.Failure, "ghp_1234567890abcdefghijklmnop"), "board execution record leaked secret: %q", rec.Failure)

	page := readProjectEventsHTTP(t, h.URL, p.ID(), cursor)
	var released *api.Event
	for i := range page.Events {
		if page.Events[i].Type == api.EventTypeClaimReleased && page.Events[i].TaskID == id {
			released = &page.Events[i]
			break
		}
	}
	testassert.NotNil(t, released, "expected claim.released event, got %+v", page.Events)

	var payload struct {
		Reason string `json:"reason"`
	}
	testassert.NoErr(t, json.Unmarshal(released.Data, &payload))
	testassert.NotEq(t, payload.Reason, "", "claim.released reason is empty")
	testassert.False(t, len(payload.Reason) > 300, "claim.released reason length = %d, want <= 300", len(payload.Reason))
	testassert.False(t, strings.Contains(payload.Reason, "super-secret-token-xyz") || strings.Contains(payload.Reason, "ghp_1234567890abcdefghijklmnop"), "claim.released event leaked secret: %q", payload.Reason)
	testassert.Contains(t, payload.Reason, "[REDACTED]", "expected redacted marker in event reason, got %q", payload.Reason)
	testassert.Eq(t, payload.Reason, rec.Failure, "event reason %q != board execution failure %q", payload.Reason, rec.Failure)
}

func TestPMQA004SubscribeAndHTTPConcurrentlyWithClose(t *testing.T) {
	t.Parallel()
	for iter := range 10 {
		dir := FastTempDir(t)
		s, h := openTest(t, dir, nil)
		c, err := client.New(h.URL, "host-a")
		testassert.NoErr(t, err)

		info, err := c.Register(t.Context(), "race-close", "")
		testassert.NoErr(t, err)

		start := make(chan struct{})
		var wg sync.WaitGroup
		for range 8 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				ch, err := Subscribe(context.Background(), s, info.ID, "", func(ev api.Event, _ string, _ bool) api.Event {
					return ev
				})
				if err != nil {
					return
				}
				for range ch {
				}
			}()
		}
		for range 4 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				req := httptest.NewRequest(http.MethodGet, "/api/v1/projects/"+info.ID+"/events?wait=0", nil)
				rec := httptest.NewRecorder()
				s.Handler().ServeHTTP(rec, req)
			}()
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_ = s.Close()
		}()

		close(start)
		wg.Wait()
		testassert.NotNil(t, s.events, "Close cleared s.events pointer to nil")

		expectCode(t, testassert.ErrOf(subscribeEvents(s.events, info.ID, context.Background(), context.Background(), "", func(ev api.Event, _ string, _ bool) api.Event {
			return ev
		})), api.CodeNotReady)

		h.Close()
		_ = iter
	}
}

func TestPMQA005OutboxBacklogDrainsInCommitOrder(t *testing.T) {
	t.Parallel()
	dir := FastTempDir(t)
	s, h := openTest(t, dir, nil)
	defer func() { h.Close(); _ = s.Close() }()
	p, id := prepareTodo(t, h.URL)
	proj, err := s.project(p.ID())
	testassert.NoErr(t, err)

	shown, err := p.Show(t.Context(), id)
	testassert.NoErr(t, err)

	cursor := mustHeadCursor(t, s.events)

	s.publicationFault = func(stage string) error {
		if stage == "outbox-before-drain" {
			return errors.New("temporary sqlite failure")
		}
		return nil
	}
	rev := shown.Revision
	wantRevs := make([]uint64, 0, 6)
	for i := 1; i <= 6; i++ {
		updated, err := p.PutDocument(t.Context(), fmt.Sprintf("backlog-%d", i), id, api.Document{Path: "notes.md", Text: fmt.Sprintf("revision write %d\n", i), ExpectedRevision: rev}, nil)
		testassert.NoErr(t, err)

		rev = updated.Revision
		wantRevs = append(wantRevs, rev)
	}

	files := outboxFiles(t, proj)
	testassert.Eq(t, len(files), 6, "backlogged outbox rows = %v, want 6", files)

	s.publicationFault = nil
	proj.mu.Lock()
	proj.drainOutbox()
	proj.mu.Unlock()

	page := mustReadEvents(t, s.events, proj.info.ID, cursor, 0)
	var gotRevs []uint64
	var prevSeq uint64
	for _, ev := range page.Events {
		if ev.Type == api.EventTypeTaskDocumentUpdated && ev.TaskID == id {
			testassert.False(t, ev.Seq <= prevSeq, "event seq did not increase: prev=%d cur=%d", prevSeq, ev.Seq)

			prevSeq = ev.Seq
			gotRevs = append(gotRevs, ev.Revision)
		}
	}
	testassert.True(t, slices.Equal(gotRevs, wantRevs), "drained revisions = %v, want %v", gotRevs, wantRevs)

	if left := outboxFiles(t, proj); len(left) != 0 {
		t.Fatalf("outbox files remained after drain: %v", left)
	}
}

func TestPMQA006LongMoveReasonBoundedUTF8AndSucceeds(t *testing.T) {
	t.Parallel()
	dir := FastTempDir(t)
	s, h := openTest(t, dir, nil)
	defer func() { h.Close(); _ = s.Close() }()
	p, id := prepareTodo(t, h.URL)
	cursor := mustHeadCursor(t, s.events)

	longReason := strings.Repeat("排查记录<detail>&\"说明\" ", 800)
	moved, err := p.Move(t.Context(), "archive-long-reason", id, api.Move{State: "archived", Result: "cancelled", Reason: longReason, Decision: "user 2026-12-15: archive with detailed diagnostics"}, nil)
	testassert.NoErr(t, err, "archive with long reason failed")
	testassert.Eq(t, moved.State, "archived", "task state = %q, want archived", moved.State)

	page := mustReadEvents(t, s.events, p.ID(), cursor, 0)
	var moveEv *api.Event
	for i := range page.Events {
		if page.Events[i].Type == api.EventTypeTaskMoved && page.Events[i].TaskID == id {
			moveEv = &page.Events[i]
			break
		}
	}
	testassert.NotNil(t, moveEv, "expected task.moved event, got %+v", page.Events)
	testassert.False(t, len(moveEv.Data) > api.MaxEventDataBytes, "task.moved data size = %d > %d", len(moveEv.Data), api.MaxEventDataBytes)

	var payload struct {
		Result string `json:"result"`
		Reason string `json:"reason"`
	}
	testassert.NoErr(t, json.Unmarshal(moveEv.Data, &payload))
	testassert.True(t, utf8.ValidString(payload.Reason), "truncated reason is not valid UTF-8: %q", payload.Reason)
	testassert.False(t, len(payload.Reason) > maxEventTextBytes || !strings.HasSuffix(payload.Reason, "..."), "reason was not bounded cleanly: len=%d suffix=%q", len(payload.Reason), payload.Reason[max(0, len(payload.Reason)-10):])
}

func TestPMQA007ActorValidationAndUploadRegistrationAttribution(t *testing.T) {
	t.Parallel()
	t.Run("direct register rejects invalid Client-Id as event actor", func(t *testing.T) {
		dir := FastTempDir(t)
		s, h := openTest(t, dir, nil)
		defer func() { h.Close(); _ = s.Close() }()

		body := bytes.NewBufferString(`{"name":"invalid-actor-proj"}`)
		req, err := http.NewRequest(http.MethodPost, h.URL+"/api/v1/projects", body)
		testassert.NoErr(t, err)

		req.Header.Set("Content-Type", "application/json")
		req.Header.Set(api.HeaderProtocol, strconv.Itoa(api.ProtocolVersion))
		req.Header.Set(api.HeaderClientID, "bad client id!")
		resp, err := http.DefaultClient.Do(req)
		testassert.NoErr(t, err)

		defer func() { _ = resp.Body.Close() }()
		testassert.Eq(t, resp.StatusCode, http.StatusCreated, "register status = %d, want 201", resp.StatusCode)

		var info api.Project
		testassert.NoErr(t, json.NewDecoder(resp.Body).Decode(&info))

		events := readProjectHistory(t, s, info.ID)
		testassert.False(t, len(events) != 1 || events[0].Type != api.EventTypeProjectRegistered, "events = %+v, want 1 project.registered", events)
		testassert.Eq(t, events[0].Actor, "", "invalid Client-Id leaked into actor: %q", events[0].Actor)
	})

	t.Run("upload import creating new project preserves Hooks.Attribution on register and import", func(t *testing.T) {
		dir := FastTempDir(t)
		source := v1Board(t)
		s, err := Open(Options{
			DataDir: dir,
			Version: "test",
			Hooks: Hooks{
				Attribution: func(context.Context) (string, bool) { return "host-user-alice", true },
			},
		})
		testassert.NoErr(t, err)

		h := httptest.NewServer(s.Handler())
		defer func() { h.Close(); _ = s.Close() }()

		res, err := uploadTestBoard(t, h.URL, api.ImportRequest{Project: "upload-new-proj", From: source})
		testassert.NoErr(t, err)

		events := readProjectHistory(t, s, res.Project.ID)
		var sawRegistered, sawImported bool
		for _, ev := range events {
			switch ev.Type {
			case api.EventTypeProjectRegistered:
				sawRegistered = true
				testassert.Eq(t, ev.Actor, "host-user-alice", "project.registered actor = %q, want host-user-alice", ev.Actor)

			case api.EventTypeProjectImported:
				sawImported = true
				testassert.Eq(t, ev.Actor, "host-user-alice", "project.imported actor = %q, want host-user-alice", ev.Actor)
			}
		}
		testassert.False(t, !sawRegistered || !sawImported, "missing events: registered=%v imported=%v (%+v)", sawRegistered, sawImported, events)
	})
}

func TestPMQA008ReviewFindingUpdatedTruncatesLargeMemberList(t *testing.T) {
	t.Parallel()
	ids := make([]string, 70)
	for i := range ids {
		ids[i] = fmt.Sprintf("20261215-member-%03d-task", 70-i)
	}
	ev, err := newReviewFindingUpdatedEvent(api.Project{ID: "p-test", Name: "test"}, "assign", "batch-1", "run-1", "20261215-large-group", ids, 3, 0, defaultAPIOrigin, "coordinator", time.Now().UTC())
	testassert.NoErr(t, err)
	testassert.False(t, ev.GroupID != "20261215-large-group" || ev.TaskID != "", "unexpected scope: group=%q task=%q", ev.GroupID, ev.TaskID)

	var payload struct {
		Action             string   `json:"action"`
		Count              int      `json:"count"`
		MemberCount        int      `json:"member_count"`
		MemberIDs          []string `json:"member_ids"`
		MemberIDsTruncated bool     `json:"member_ids_truncated"`
	}
	testassert.NoErr(t, json.Unmarshal(ev.Data, &payload))
	testassert.False(t, payload.MemberCount != 70 || len(payload.MemberIDs) != api.MaxEventMemberIDs || !payload.MemberIDsTruncated, "unexpected member aggregation payload: %+v", payload)
	testassert.True(t, slices.IsSorted(payload.MemberIDs), "member_ids not sorted: %v", payload.MemberIDs)
}

func TestPMQA009HostOfflineOnlineSerializedAndNoDroppedOffline(t *testing.T) {
	t.Parallel()
	t.Run("returning heartbeat after HostOnlineWindow before sweep emits offline then online", func(t *testing.T) {
		dir := FastTempDir(t)
		var clockMu sync.Mutex
		now := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
		s, err := Open(Options{
			DataDir: dir,
			Version: "test",
			Now: func() time.Time {
				clockMu.Lock()
				defer clockMu.Unlock()
				return now
			},
		})
		testassert.NoErr(t, err)

		defer func() { _ = s.Close() }()

		hb := api.HostHeartbeat{ClientID: "host-gap", Name: "host-gap", WorkerID: "w-1"}
		testassert.NoErr(t, testassert.ErrOf(s.recordHeartbeat(hb)))

		cursor := mustHeadCursor(t, s.events)

		clockMu.Lock()
		now = now.Add(api.HostOnlineWindow + 5*time.Second)
		clockMu.Unlock()

		hb.WorkerID = "w-2"
		testassert.NoErr(t, testassert.ErrOf(s.recordHeartbeat(hb)))

		page := mustReadEvents(t, s.events, "", cursor, 0)
		var types []string
		for _, ev := range page.Events {
			if ev.SubjectID == "host-gap" {
				types = append(types, ev.Type)
			}
		}
		testassert.True(t, slices.Equal(types, []string{api.EventTypeHostOffline, api.EventTypeHostOnline}), "events on returning heartbeat after window = %v, want [host.offline host.online]", types)
	})

	t.Run("barrier interleaving keeps sweep host.offline strictly before concurrent returning host.online", func(t *testing.T) {
		dir := FastTempDir(t)
		var clockMu sync.Mutex
		now := time.Date(2026, 12, 15, 11, 0, 0, 0, time.UTC)
		s, err := Open(Options{
			DataDir: dir,
			Version: "test",
			Now: func() time.Time {
				clockMu.Lock()
				defer clockMu.Unlock()
				return now
			},
		})
		testassert.NoErr(t, err)

		defer func() { _ = s.Close() }()

		hb := api.HostHeartbeat{ClientID: "host-race", Name: "host-race", WorkerID: "w-1"}
		testassert.NoErr(t, testassert.ErrOf(s.recordHeartbeat(hb)))

		cursor := mustHeadCursor(t, s.events)

		clockMu.Lock()
		now = now.Add(api.HostOnlineWindow + 10*time.Second)
		clockMu.Unlock()

		entered := make(chan struct{})
		release := make(chan struct{})
		var once sync.Once
		s.hosts.mu.Lock()
		s.hosts.sweepHook = func(stage string) {
			if stage == "before-append" {
				once.Do(func() { close(entered) })
				<-release
			}
		}
		s.hosts.mu.Unlock()

		var wg sync.WaitGroup
		wg.Add(1)
		go func() {
			defer wg.Done()
			s.sweepOfflineHosts()
		}()

		<-entered
		hbDone := make(chan error, 1)
		go func() {
			hb2 := api.HostHeartbeat{ClientID: "host-race", Name: "host-race", WorkerID: "w-2"}
			_, err := s.recordHeartbeat(hb2)
			hbDone <- err
		}()

		select {
		case err := <-hbDone:
			t.Fatalf("returning heartbeat bypassed sweep lock: err=%v", err)
		case <-time.After(30 * time.Millisecond):
		}

		close(release)
		wg.Wait()
		testassert.NoErr(t, <-hbDone)

		page := mustReadEvents(t, s.events, "", cursor, 0)
		var hostEvs []api.Event
		for _, ev := range page.Events {
			if ev.SubjectID == "host-race" {
				hostEvs = append(hostEvs, ev)
			}
		}
		testassert.False(t, len(hostEvs) != 2 || hostEvs[0].Type != api.EventTypeHostOffline || hostEvs[1].Type != api.EventTypeHostOnline || hostEvs[0].Seq >= hostEvs[1].Seq, "host transition order = %+v, want host.offline (lower seq) then host.online", hostEvs)
	})
}
