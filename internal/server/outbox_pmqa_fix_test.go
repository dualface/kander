package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/server/eventstore"
)

func pendingControlFiles(t *testing.T, p *project) []string {
	t.Helper()
	dir := filepath.Join(p.root, pendingControlDirRel())
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".json") {
			names = append(names, entry.Name())
		}
	}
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
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set(api.HeaderProtocol, strconv.Itoa(api.ProtocolVersion))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET %s status = %d, want 200", endpoint, resp.StatusCode)
	}
	var page api.EventPage
	if err := json.NewDecoder(resp.Body).Decode(&page); err != nil {
		t.Fatal(err)
	}
	return page
}

func readProjectHistory(t *testing.T, s *Server, projectID string) []api.Event {
	t.Helper()
	page, err := s.events.store.QueryHistory(t.Context(), eventstore.HistoryRequest{
		Projects: []string{projectID},
		Order:    "asc",
		Limit:    200,
	})
	if err != nil {
		t.Fatal(err)
	}
	return page.Events
}

func TestPMQA001ImportPendingRetainedUntilResetRecorded(t *testing.T) {
	t.Run("crash at recorded checkpoint preserves metadata and recovers reset on restart", func(t *testing.T) {
		dir := t.TempDir()
		source := v1Board(t)
		s, err := Open(Options{
			DataDir: dir,
			Version: "test",
			Hooks: Hooks{
				Attribution: func(context.Context) (string, bool) { return "import-admin", true },
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		h := httptest.NewServer(s.Handler())
		c, err := client.New(h.URL, "host-a")
		if err != nil {
			t.Fatal(err)
		}
		infoA, err := c.Register(t.Context(), "proj-a", "")
		if err != nil {
			t.Fatal(err)
		}
		infoB, err := c.Register(t.Context(), "proj-b", "")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := c.Project(infoA.ID).NewTask(t.Context(), "seed-a", api.NewTask{Type: "feature", Slug: "seed-a", Title: "Seed A"}); err != nil {
			t.Fatal(err)
		}
		if _, err := c.Project(infoB.ID).NewTask(t.Context(), "seed-b", api.NewTask{Type: "feature", Slug: "seed-b", Title: "Seed B"}); err != nil {
			t.Fatal(err)
		}
		cursorBefore := mustHeadCursor(t, s.events)

		crashErr := fmt.Errorf("crash after receipt before reset: %w", errImportCrash)
		s.importFault = func(step string) error {
			if step == "recorded" {
				return crashErr
			}
			return nil
		}
		if _, err := uploadTestBoard(t, h.URL, api.ImportRequest{Project: "proj-a", From: source}); err == nil {
			t.Fatal("expected upload import to fail at recorded checkpoint")
		}
		projA, err := s.project(infoA.ID)
		if err != nil {
			t.Fatal(err)
		}
		pendingPath := filepath.Join(projA.root, "control", "import-pending.json")
		if _, err := os.Stat(pendingPath); err != nil {
			t.Fatalf("import-pending.json must remain on disk until reset is recorded: %v", err)
		}
		h.Close()
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}

		// Restart recovers the pending intent, records project reset, and removes intent.
		s2, h2 := openTest(t, dir, nil)
		defer func() { h2.Close(); _ = s2.Close() }()
		if _, err := os.Stat(pendingPath); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("import-pending.json should be removed after recovery, stat err = %v", err)
		}
		pageA := readProjectEventsHTTP(t, h2.URL, infoA.ID, cursorBefore)
		if !pageA.Reset {
			t.Fatalf("imported project A old cursor did not receive reset: %+v", pageA)
		}
		pageB := readProjectEventsHTTP(t, h2.URL, infoB.ID, cursorBefore)
		if pageB.Reset {
			t.Fatalf("unrelated project B cursor unexpectedly reset: %+v", pageB)
		}
		allA := readProjectHistory(t, s2, infoA.ID)
		var imported []api.Event
		for _, ev := range allA {
			if ev.Type == api.EventTypeProjectImported {
				imported = append(imported, ev)
			}
		}
		if len(imported) != 1 {
			t.Fatalf("project.imported count = %d, want 1 (%+v)", len(imported), imported)
		}
		if imported[0].Actor != "import-admin" {
			t.Fatalf("recovered project.imported actor = %q, want import-admin", imported[0].Actor)
		}

		// Replaying the same snapshot must stay idempotent with zero duplicate events.
		if _, err := s2.Import("proj-a", "", source); err != nil {
			t.Fatal(err)
		}
		allAAfter := readProjectHistory(t, s2, infoA.ID)
		importedCount := 0
		for _, ev := range allAAfter {
			if ev.Type == api.EventTypeProjectImported {
				importedCount++
			}
		}
		if importedCount != 1 {
			t.Fatalf("same-snapshot replay duplicated project.imported: count = %d", importedCount)
		}
	})

	t.Run("crash at event-recorded checkpoint removes intent idempotently on restart", func(t *testing.T) {
		dir := t.TempDir()
		source := v1Board(t)
		s, h := openTest(t, dir, nil)
		c, err := client.New(h.URL, "host-a")
		if err != nil {
			t.Fatal(err)
		}
		infoA, err := c.Register(t.Context(), "proj-evrec", "")
		if err != nil {
			t.Fatal(err)
		}
		cursorBefore := mustHeadCursor(t, s.events)

		crashErr := fmt.Errorf("crash after reset before unlink: %w", errImportCrash)
		s.importFault = func(step string) error {
			if step == "event-recorded" {
				return crashErr
			}
			return nil
		}
		if _, err := s.Import("proj-evrec", "", source); !errors.Is(err, crashErr) {
			t.Fatalf("expected crash at event-recorded, got %v", err)
		}
		projA, err := s.project(infoA.ID)
		if err != nil {
			t.Fatal(err)
		}
		pendingPath := filepath.Join(projA.root, "control", "import-pending.json")
		if _, err := os.Stat(pendingPath); err != nil {
			t.Fatalf("import-pending.json should still exist after event-recorded crash: %v", err)
		}
		h.Close()
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}

		s2, h2 := openTest(t, dir, nil)
		defer func() { h2.Close(); _ = s2.Close() }()
		if _, err := os.Stat(pendingPath); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("import-pending.json not cleaned on restart: %v", err)
		}
		pageA := readProjectEventsHTTP(t, h2.URL, infoA.ID, cursorBefore)
		if !pageA.Reset {
			t.Fatalf("expected reset for old cursor after event-recorded recovery: %+v", pageA)
		}
		all := readProjectHistory(t, s2, infoA.ID)
		count := 0
		for _, ev := range all {
			if ev.Type == api.EventTypeProjectImported {
				count++
			}
		}
		if count != 1 {
			t.Fatalf("event-recorded crash recovery duplicated project.imported: count = %d", count)
		}
	})

	t.Run("sqlite error during RecordProjectReset retains intent until restart", func(t *testing.T) {
		dir := t.TempDir()
		source := v1Board(t)
		s, h := openTest(t, dir, nil)
		c, err := client.New(h.URL, "host-a")
		if err != nil {
			t.Fatal(err)
		}
		infoA, err := c.Register(t.Context(), "proj-sqlerr", "")
		if err != nil {
			t.Fatal(err)
		}
		cursorBefore := mustHeadCursor(t, s.events)

		// Close the event store right when "recorded" runs so RecordProjectReset fails.
		s.importFault = func(step string) error {
			if step == "recorded" {
				_ = s.events.store.Close()
			}
			return nil
		}
		if _, err := s.Import("proj-sqlerr", "", source); err == nil {
			t.Fatal("expected import to fail when RecordProjectReset fails")
		}
		projA, err := s.project(infoA.ID)
		if err != nil {
			t.Fatal(err)
		}
		pendingPath := filepath.Join(projA.root, "control", "import-pending.json")
		if _, err := os.Stat(pendingPath); err != nil {
			t.Fatalf("import-pending.json was deleted despite RecordProjectReset failure: %v", err)
		}
		h.Close()
		_ = s.Close()

		s2, h2 := openTest(t, dir, nil)
		defer func() { h2.Close(); _ = s2.Close() }()
		if _, err := os.Stat(pendingPath); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("import-pending.json not cleaned after restart recovery: %v", err)
		}
		pageA := readProjectEventsHTTP(t, h2.URL, infoA.ID, cursorBefore)
		if !pageA.Reset {
			t.Fatalf("old cursor was not reset after restart recovery: %+v", pageA)
		}
	})
}

func TestPMQA002ControlEventsWriteAheadAndMultiOpQueue(t *testing.T) {
	t.Run("policy commit cutpoint recovers event and aborted cutpoint emits zero", func(t *testing.T) {
		f := newPolicyFixture(t, Hooks{})
		cursor := mustHeadCursor(t, f.srv.events)

		// Crash AFTER pending policy intent is written and BEFORE policy.json is replaced.
		p := f.policyProject()
		f.client.Retries = 0
		f.srv.controlStageHook = func(kind string) {
			if kind == "policy" {
				panic("simulated crash after staging policy intent")
			}
		}
		_, _ = f.put("pol-abort", 0, policyValues("main-only"))
		f.http.Close()
		if staged := pendingControlFiles(t, p); len(staged) != 1 {
			t.Fatalf("expected 1 staged policy intent before restart, got %v", staged)
		}
		f.restart()
		page := mustReadEvents(t, f.srv.events, f.info.ID, cursor, 0)
		for _, ev := range page.Events {
			if ev.Type == api.EventTypeProjectPolicyUpdated {
				t.Fatalf("aborted policy attempt leaked event: %+v", ev)
			}
		}
		if left := pendingControlFiles(t, f.policyProject()); len(left) != 0 {
			t.Fatalf("aborted pending control files not discarded on startup: %v", left)
		}

		// Crash at policy-replaced (after policy.json replaced, before drain): must recover event.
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
		if len(policyEvs) != 1 || policyEvs[0].Revision != 1 {
			t.Fatalf("policy events after policy-replaced crash = %+v, want 1 rev=1", policyEvs)
		}
		// Idempotent retry must emit zero duplicates.
		if _, err := f.put("pol-commit", 0, policyValues("main-only")); err != nil {
			t.Fatal(err)
		}
		page = mustReadEvents(t, f.srv.events, f.info.ID, cursor, 0)
		count := 0
		for _, ev := range page.Events {
			if ev.Type == api.EventTypeProjectPolicyUpdated {
				count++
			}
		}
		if count != 1 {
			t.Fatalf("policy retry duplicated event: count = %d", count)
		}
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
		if _, err := f.put("pol-1", 0, policyValues("main-only")); err != nil {
			t.Fatal(err)
		}
		if _, err := f.put("pol-2", 1, policyValues("main-develop")); err != nil {
			t.Fatal(err)
		}
		queued := pendingControlFiles(t, f.policyProject())
		if len(queued) != 2 {
			t.Fatalf("queued pending control files = %v, want 2 distinct files", queued)
		}
		if page := mustReadEvents(t, f.srv.events, f.info.ID, cursor, 0); len(page.Events) != 0 {
			t.Fatalf("expected 0 drained events during outage, got %+v", page.Events)
		}

		// Clear fault and restart: both events drain in order rev=1, rev=2.
		f.restart()
		page := mustReadEvents(t, f.srv.events, f.info.ID, cursor, 0)
		var revs []uint64
		for _, ev := range page.Events {
			if ev.Type == api.EventTypeProjectPolicyUpdated {
				revs = append(revs, ev.Revision)
			}
		}
		if !slices.Equal(revs, []uint64{1, 2}) {
			t.Fatalf("drained policy revisions = %v, want [1 2]", revs)
		}
		if left := pendingControlFiles(t, f.policyProject()); len(left) != 0 {
			t.Fatalf("leftover pending control files after drain: %v", left)
		}
	})

	t.Run("binding commit cutpoint recovers event and aborted cutpoint emits zero", func(t *testing.T) {
		f := newRebindFixture(t)
		cursor := mustHeadCursor(t, f.srv.events)

		// Crash AFTER pending binding intent is written and BEFORE projects.json is replaced.
		p := f.policyProject()
		f.client.Retries = 0
		f.srv.controlStageHook = func(kind string) {
			if kind == "binding" {
				panic("simulated crash after staging binding intent")
			}
		}
		_, _ = f.project.Rebind(t.Context(), "bind-abort", api.ProjectBindingUpdate{
			ExpectedRemote: rebindOldRemote,
			Remote:         "https://example.com/team/golf-aborted.git",
		})
		f.http.Close()
		if staged := pendingControlFiles(t, p); len(staged) != 1 {
			t.Fatalf("expected 1 staged binding intent before restart, got %v", staged)
		}
		f.restart()
		page := mustReadEvents(t, f.srv.events, f.info.ID, cursor, 0)
		for _, ev := range page.Events {
			if ev.Type == api.EventTypeProjectRebound {
				t.Fatalf("aborted rebind leaked event: %+v", ev)
			}
		}
		if left := pendingControlFiles(t, f.policyProject()); len(left) != 0 {
			t.Fatalf("aborted binding intent not discarded on startup: %v", left)
		}

		// Crash at registry-replaced: must emit project.rebound rev=1 on restart.
		p = f.policyProject()
		p.bindingFaultHook = func(stage string) {
			if stage == "registry-replaced" {
				panic("simulated crash at registry-replaced")
			}
		}
		func() {
			defer func() { _ = recover() }()
			_, _ = f.project.Rebind(t.Context(), "bind-commit", api.ProjectBindingUpdate{
				ExpectedRemote: rebindOldRemote,
				Remote:         "https://example.com/team/golf-rebound.git",
			})
		}()
		f.restart()
		page = mustReadEvents(t, f.srv.events, f.info.ID, cursor, 0)
		var rebound []api.Event
		for _, ev := range page.Events {
			if ev.Type == api.EventTypeProjectRebound {
				rebound = append(rebound, ev)
			}
		}
		if len(rebound) != 1 {
			t.Fatalf("project.rebound events after registry-replaced crash = %+v, want 1", rebound)
		}
		var data struct {
			BindingRevision uint64 `json:"binding_revision"`
			Remote          string `json:"remote"`
		}
		if err := json.Unmarshal(rebound[0].Data, &data); err != nil {
			t.Fatal(err)
		}
		if data.BindingRevision != 1 || data.Remote != "https://example.com/team/golf-rebound.git" {
			t.Fatalf("rebound event data = %+v", data)
		}
	})
}

func TestPMQA003RollbackEventSharesRedactedBoundedReason(t *testing.T) {
	dir := t.TempDir()
	s, h := openTest(t, dir, nil)
	defer func() { h.Close(); _ = s.Close() }()
	p, id := prepareTodo(t, h.URL)
	grant, err := p.Claim(t.Context(), "claim-rb", id, api.ClaimRequest{
		Owner:       "claude",
		ClientID:    "host-a",
		ExecutionID: "exec-rb-1",
		BranchMode:  "main-develop",
		Start:       &api.StartInput{Session: "s1", Window: "w1", ExecResolved: "claude"},
	})
	if err != nil {
		t.Fatal(err)
	}
	cursor := mustHeadCursor(t, s.events)

	secretReason := "launch failed: Authorization: Bearer super-secret-token-xyz token=ghp_1234567890abcdefghijklmnop " + strings.Repeat("diagnostic-detail ", 30)
	claim := client.Claim{Token: grant.Token, Generation: grant.Claim.Generation}
	if _, err := p.Execution(t.Context(), "exec-rb", id, api.ExecutionUpdate{
		Action: api.ExecutionRollback,
		Reason: secretReason,
	}, claim); err != nil {
		t.Fatal(err)
	}

	rec, err := p.ExecutionRecord(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(rec.Failure, "super-secret-token-xyz") || strings.Contains(rec.Failure, "ghp_1234567890abcdefghijklmnop") {
		t.Fatalf("board execution record leaked secret: %q", rec.Failure)
	}

	page := readProjectEventsHTTP(t, h.URL, p.ID(), cursor)
	var released *api.Event
	for i := range page.Events {
		if page.Events[i].Type == api.EventTypeClaimReleased && page.Events[i].TaskID == id {
			released = &page.Events[i]
			break
		}
	}
	if released == nil {
		t.Fatalf("expected claim.released event, got %+v", page.Events)
	}
	var payload struct {
		Reason string `json:"reason"`
	}
	if err := json.Unmarshal(released.Data, &payload); err != nil {
		t.Fatal(err)
	}
	if payload.Reason == "" {
		t.Fatal("claim.released reason is empty")
	}
	if len(payload.Reason) > 300 {
		t.Fatalf("claim.released reason length = %d, want <= 300", len(payload.Reason))
	}
	if strings.Contains(payload.Reason, "super-secret-token-xyz") || strings.Contains(payload.Reason, "ghp_1234567890abcdefghijklmnop") {
		t.Fatalf("claim.released event leaked secret: %q", payload.Reason)
	}
	if !strings.Contains(payload.Reason, "[REDACTED]") {
		t.Fatalf("expected redacted marker in event reason, got %q", payload.Reason)
	}
	if payload.Reason != rec.Failure {
		t.Fatalf("event reason %q != board execution failure %q", payload.Reason, rec.Failure)
	}
}

func TestPMQA004SubscribeAndHTTPConcurrentlyWithClose(t *testing.T) {
	for iter := range 10 {
		dir := t.TempDir()
		s, h := openTest(t, dir, nil)
		c, err := client.New(h.URL, "host-a")
		if err != nil {
			t.Fatal(err)
		}
		info, err := c.Register(t.Context(), "race-close", "")
		if err != nil {
			t.Fatal(err)
		}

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
		if s.events == nil {
			t.Fatal("Close cleared s.events pointer to nil")
		}
		if _, err := subscribeEvents(s.events, info.ID, context.Background(), context.Background(), "", func(ev api.Event, _ string, _ bool) api.Event {
			return ev
		}); !api.IsCode(err, api.CodeNotReady) {
			t.Fatalf("subscribeEvents after Close = %v, want not_ready", err)
		}
		h.Close()
		_ = iter
	}
}

func TestPMQA005OutboxBacklogDrainsInCommitOrder(t *testing.T) {
	dir := t.TempDir()
	s, h := openTest(t, dir, nil)
	defer func() { h.Close(); _ = s.Close() }()
	p, id := prepareTodo(t, h.URL)
	proj, err := s.project(p.ID())
	if err != nil {
		t.Fatal(err)
	}
	shown, err := p.Show(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	cursor := mustHeadCursor(t, s.events)

	// Block outbox draining across 6 sequential writes to the same card.
	s.publicationFault = func(stage string) error {
		if stage == "outbox-before-drain" {
			return errors.New("temporary sqlite failure")
		}
		return nil
	}
	rev := shown.Revision
	wantRevs := make([]uint64, 0, 6)
	for i := 1; i <= 6; i++ {
		updated, err := p.PutDocument(t.Context(), fmt.Sprintf("backlog-%d", i), id, api.Document{
			Path:             "notes.md",
			Text:             fmt.Sprintf("revision write %d\n", i),
			ExpectedRevision: rev,
		}, nil)
		if err != nil {
			t.Fatal(err)
		}
		rev = updated.Revision
		wantRevs = append(wantRevs, rev)
	}

	files := outboxFiles(t, proj)
	if len(files) != 6 {
		t.Fatalf("backlogged outbox files = %v, want 6", files)
	}
	for i, name := range files {
		if seq := parseSeqPrefix(name); seq == 0 {
			t.Fatalf("outbox file %q missing monotonic sequence prefix", name)
		} else if i > 0 && seq <= parseSeqPrefix(files[i-1]) {
			t.Fatalf("outbox files not strictly ordered by sequence: %v", files)
		}
	}

	// Unblock and drain: events must land in strictly ascending commit revision order.
	s.publicationFault = nil
	proj.mu.Lock()
	proj.drainOutbox()
	proj.mu.Unlock()

	page := mustReadEvents(t, s.events, proj.info.ID, cursor, 0)
	var gotRevs []uint64
	var prevSeq uint64
	for _, ev := range page.Events {
		if ev.Type == api.EventTypeTaskDocumentUpdated && ev.TaskID == id {
			if ev.Seq <= prevSeq {
				t.Fatalf("event seq did not increase: prev=%d cur=%d", prevSeq, ev.Seq)
			}
			prevSeq = ev.Seq
			gotRevs = append(gotRevs, ev.Revision)
		}
	}
	if !slices.Equal(gotRevs, wantRevs) {
		t.Fatalf("drained revisions = %v, want %v", gotRevs, wantRevs)
	}
	if left := outboxFiles(t, proj); len(left) != 0 {
		t.Fatalf("outbox files remained after drain: %v", left)
	}
}

func TestPMQA006LongMoveReasonBoundedUTF8AndSucceeds(t *testing.T) {
	dir := t.TempDir()
	s, h := openTest(t, dir, nil)
	defer func() { h.Close(); _ = s.Close() }()
	p, id := prepareTodo(t, h.URL)
	cursor := mustHeadCursor(t, s.events)

	longReason := strings.Repeat("排查记录<detail>&\"说明\" ", 800) // > 20 KiB UTF-8 + JSON-escaped chars
	moved, err := p.Move(t.Context(), "archive-long-reason", id, api.Move{
		State:    "archived",
		Result:   "cancelled",
		Reason:   longReason,
		Decision: "user 2026-12-15: archive with detailed diagnostics",
	}, nil)
	if err != nil {
		t.Fatalf("archive with long reason failed: %v", err)
	}
	if moved.State != "archived" {
		t.Fatalf("task state = %q, want archived", moved.State)
	}

	page := mustReadEvents(t, s.events, p.ID(), cursor, 0)
	var moveEv *api.Event
	for i := range page.Events {
		if page.Events[i].Type == api.EventTypeTaskMoved && page.Events[i].TaskID == id {
			moveEv = &page.Events[i]
			break
		}
	}
	if moveEv == nil {
		t.Fatalf("expected task.moved event, got %+v", page.Events)
	}
	if len(moveEv.Data) > api.MaxEventDataBytes {
		t.Fatalf("task.moved data size = %d > %d", len(moveEv.Data), api.MaxEventDataBytes)
	}
	var payload struct {
		Result string `json:"result"`
		Reason string `json:"reason"`
	}
	if err := json.Unmarshal(moveEv.Data, &payload); err != nil {
		t.Fatal(err)
	}
	if !utf8.ValidString(payload.Reason) {
		t.Fatalf("truncated reason is not valid UTF-8: %q", payload.Reason)
	}
	if len(payload.Reason) > maxEventTextBytes || !strings.HasSuffix(payload.Reason, "...") {
		t.Fatalf("reason was not bounded cleanly: len=%d suffix=%q", len(payload.Reason), payload.Reason[max(0, len(payload.Reason)-10):])
	}
}

func TestPMQA007ActorValidationAndUploadRegistrationAttribution(t *testing.T) {
	t.Run("direct register rejects invalid Client-Id as event actor", func(t *testing.T) {
		dir := t.TempDir()
		s, h := openTest(t, dir, nil)
		defer func() { h.Close(); _ = s.Close() }()

		body := bytes.NewBufferString(`{"name":"invalid-actor-proj"}`)
		req, err := http.NewRequest(http.MethodPost, h.URL+"/api/v1/projects", body)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set(api.HeaderProtocol, strconv.Itoa(api.ProtocolVersion))
		req.Header.Set(api.HeaderClientID, "bad client id!")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("register status = %d, want 201", resp.StatusCode)
		}
		var info api.Project
		if err := json.NewDecoder(resp.Body).Decode(&info); err != nil {
			t.Fatal(err)
		}
		events := readProjectHistory(t, s, info.ID)
		if len(events) != 1 || events[0].Type != api.EventTypeProjectRegistered {
			t.Fatalf("events = %+v, want 1 project.registered", events)
		}
		if events[0].Actor != "" {
			t.Fatalf("invalid Client-Id leaked into actor: %q", events[0].Actor)
		}
	})

	t.Run("upload import creating new project preserves Hooks.Attribution on register and import", func(t *testing.T) {
		dir := t.TempDir()
		source := v1Board(t)
		s, err := Open(Options{
			DataDir: dir,
			Version: "test",
			Hooks: Hooks{
				Attribution: func(context.Context) (string, bool) { return "host-user-alice", true },
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		h := httptest.NewServer(s.Handler())
		defer func() { h.Close(); _ = s.Close() }()

		res, err := uploadTestBoard(t, h.URL, api.ImportRequest{Project: "upload-new-proj", From: source})
		if err != nil {
			t.Fatal(err)
		}
		events := readProjectHistory(t, s, res.Project.ID)
		var sawRegistered, sawImported bool
		for _, ev := range events {
			switch ev.Type {
			case api.EventTypeProjectRegistered:
				sawRegistered = true
				if ev.Actor != "host-user-alice" {
					t.Fatalf("project.registered actor = %q, want host-user-alice", ev.Actor)
				}
			case api.EventTypeProjectImported:
				sawImported = true
				if ev.Actor != "host-user-alice" {
					t.Fatalf("project.imported actor = %q, want host-user-alice", ev.Actor)
				}
			}
		}
		if !sawRegistered || !sawImported {
			t.Fatalf("missing events: registered=%v imported=%v (%+v)", sawRegistered, sawImported, events)
		}
	})
}

func TestPMQA008ReviewFindingUpdatedTruncatesLargeMemberList(t *testing.T) {
	ids := make([]string, 70)
	for i := range ids {
		ids[i] = fmt.Sprintf("20261215-member-%03d-task", 70-i)
	}
	ev, err := newReviewFindingUpdatedEvent(
		api.Project{ID: "p-test", Name: "test"},
		"assign", "batch-1", "run-1", "20261215-large-group", ids, 3, 0,
		defaultAPIOrigin, "coordinator", time.Now().UTC(),
	)
	if err != nil {
		t.Fatal(err)
	}
	if ev.GroupID != "20261215-large-group" || ev.TaskID != "" {
		t.Fatalf("unexpected scope: group=%q task=%q", ev.GroupID, ev.TaskID)
	}
	var payload struct {
		Action             string   `json:"action"`
		Count              int      `json:"count"`
		MemberCount        int      `json:"member_count"`
		MemberIDs          []string `json:"member_ids"`
		MemberIDsTruncated bool     `json:"member_ids_truncated"`
	}
	if err := json.Unmarshal(ev.Data, &payload); err != nil {
		t.Fatal(err)
	}
	if payload.MemberCount != 70 || len(payload.MemberIDs) != api.MaxEventMemberIDs || !payload.MemberIDsTruncated {
		t.Fatalf("unexpected member aggregation payload: %+v", payload)
	}
	if !slices.IsSorted(payload.MemberIDs) {
		t.Fatalf("member_ids not sorted: %v", payload.MemberIDs)
	}
}

func TestPMQA009HostOfflineOnlineSerializedAndNoDroppedOffline(t *testing.T) {
	t.Run("returning heartbeat after HostOnlineWindow before sweep emits offline then online", func(t *testing.T) {
		dir := t.TempDir()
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
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = s.Close() }()

		hb := api.HostHeartbeat{ClientID: "host-gap", Name: "host-gap", WorkerID: "w-1"}
		if _, err := s.recordHeartbeat(hb); err != nil {
			t.Fatal(err)
		}
		cursor := mustHeadCursor(t, s.events)

		// Advance past HostOnlineWindow WITHOUT running sweepOfflineHosts.
		clockMu.Lock()
		now = now.Add(api.HostOnlineWindow + 5*time.Second)
		clockMu.Unlock()

		hb.WorkerID = "w-2"
		if _, err := s.recordHeartbeat(hb); err != nil {
			t.Fatal(err)
		}
		page := mustReadEvents(t, s.events, "", cursor, 0)
		var types []string
		for _, ev := range page.Events {
			if ev.SubjectID == "host-gap" {
				types = append(types, ev.Type)
			}
		}
		if !slices.Equal(types, []string{api.EventTypeHostOffline, api.EventTypeHostOnline}) {
			t.Fatalf("events on returning heartbeat after window = %v, want [host.offline host.online]", types)
		}
	})

	t.Run("barrier interleaving keeps sweep host.offline strictly before concurrent returning host.online", func(t *testing.T) {
		dir := t.TempDir()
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
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = s.Close() }()

		hb := api.HostHeartbeat{ClientID: "host-race", Name: "host-race", WorkerID: "w-1"}
		if _, err := s.recordHeartbeat(hb); err != nil {
			t.Fatal(err)
		}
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

		// Confirm heartbeat is serialized behind sweep while sweep holds s.hosts.mu.
		select {
		case err := <-hbDone:
			t.Fatalf("returning heartbeat bypassed sweep lock: err=%v", err)
		case <-time.After(30 * time.Millisecond):
		}

		close(release)
		wg.Wait()
		if err := <-hbDone; err != nil {
			t.Fatal(err)
		}

		page := mustReadEvents(t, s.events, "", cursor, 0)
		var hostEvs []api.Event
		for _, ev := range page.Events {
			if ev.SubjectID == "host-race" {
				hostEvs = append(hostEvs, ev)
			}
		}
		if len(hostEvs) != 2 || hostEvs[0].Type != api.EventTypeHostOffline || hostEvs[1].Type != api.EventTypeHostOnline || hostEvs[0].Seq >= hostEvs[1].Seq {
			t.Fatalf("host transition order = %+v, want host.offline (lower seq) then host.online", hostEvs)
		}
	})
}
