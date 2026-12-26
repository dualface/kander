package server

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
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

	_ "modernc.org/sqlite"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/hooks"
	"github.com/dualface/kander/v2/internal/issue"
	"github.com/dualface/kander/v2/internal/server/eventstore"
	"github.com/dualface/kander/v2/internal/testassert"
)

func countEventRows(t *testing.T, s *Server) uint64 {
	t.Helper()
	_, seq, err := s.events.headCursor(t.Context())
	testassert.NoErr(t, err)

	return seq
}

func outboxFiles(t *testing.T, p *project) []string {
	t.Helper()
	var names []string
	testassert.NoErr(t, p.readTx(t.Context(), func(r *board.ReadTx) error {
		rows, err := r.ListOutbox(0)
		if err != nil {
			return err
		}
		for _, row := range rows {
			names = append(names, row.OpID)
		}
		return nil
	}))

	return names
}

func TestOutboxCrashZeroLossAndIdempotency(t *testing.T) {
	t.Parallel()
	t.Run("fault before outbox drain replays on restart", func(t *testing.T) {
		dir := FastTempDir(t)
		s, h := openTest(t, dir, nil)
		p, id := prepareTodo(t, h.URL)
		proj, err := s.project(p.ID())
		testassert.NoErr(t, err)

		shown, err := p.Show(t.Context(), id)
		testassert.NoErr(t, err)

		cursor := mustHeadCursor(t, s.events)

		s.publicationFault = func(stage string) error {
			if stage == "outbox-before-drain" {
				return errors.New("simulated crash before drain")
			}
			return nil
		}
		c, err := client.New(h.URL, "host-a")
		testassert.NoErr(t, err)

		c.Retries = 0
		doc := api.Document{Path: "notes.md", Text: "crash before drain\n", ExpectedRevision: shown.Revision}
		testassert.NoErr(t, testassert.ErrOf(c.Project(p.ID()).PutDocument(t.Context(), "crash-pre-drain", id, doc, nil)), "put document failed")

		if page := mustReadEvents(t, s.events, proj.info.ID, cursor, 0); page.Reset || len(page.Events) != 0 {
			t.Fatalf("undrained transaction leaked events: %+v", page)
		}
		h.Close()
		testassert.NoErr(t, s.Close())

		s2, h2 := openTest(t, dir, nil)
		defer func() { h2.Close(); _ = s2.Close() }()
		proj2, err := s2.project(p.ID())
		testassert.NoErr(t, err)

		page := mustReadEvents(t, s2.events, proj2.info.ID, cursor, 0)
		testassert.False(t, page.Reset || len(page.Events) != 1 || page.Events[0].Type != api.EventTypeTaskDocumentUpdated || page.Events[0].TaskID != id, "events after restart recovery = %+v, want 1 task.document_updated", page)

		if left := outboxFiles(t, proj2); len(left) != 0 {
			t.Fatalf("leftover outbox files after restart drain: %v", left)
		}
	})

	t.Run("fault after commit before outbox drain recovers on restart", func(t *testing.T) {
		dir := FastTempDir(t)
		s, h := openTest(t, dir, nil)
		p, id := prepareTodo(t, h.URL)
		proj, err := s.project(p.ID())
		testassert.NoErr(t, err)

		shown, err := p.Show(t.Context(), id)
		testassert.NoErr(t, err)

		cursor := mustHeadCursor(t, s.events)

		s.publicationFault = func(stage string) error {
			if stage == "outbox-before-drain" {
				return errors.New("injected drain interruption")
			}
			return nil
		}
		testassert.NoErr(t, testassert.ErrOf(p.PutDocument(t.Context(), "crash-before-drain", id, api.Document{Path: "notes.md", Text: "committed before drain\n", ExpectedRevision: shown.Revision}, nil)))

		if page := mustReadEvents(t, s.events, proj.info.ID, cursor, 0); page.Reset || len(page.Events) != 0 {
			t.Fatalf("events before drain should be empty: %+v", page)
		}
		if left := outboxFiles(t, proj); len(left) != 1 {
			t.Fatalf("expected 1 undrained outbox file, got %v", left)
		}
		h.Close()
		testassert.NoErr(t, s.Close())

		s2, h2 := openTest(t, dir, nil)
		defer func() { h2.Close(); _ = s2.Close() }()
		proj2, err := s2.project(p.ID())
		testassert.NoErr(t, err)

		page := mustReadEvents(t, s2.events, proj2.info.ID, cursor, 0)
		testassert.False(t, page.Reset || len(page.Events) != 1 || page.Events[0].Type != api.EventTypeTaskDocumentUpdated, "events after restart drain = %+v, want 1 task.document_updated", page)

		if left := outboxFiles(t, proj2); len(left) != 0 {
			t.Fatalf("leftover outbox files after restart drain: %v", left)
		}
	})

	t.Run("fault after sqlite insert before unlink produces zero duplicates", func(t *testing.T) {
		dir := FastTempDir(t)
		s, h := openTest(t, dir, nil)
		p, id := prepareTodo(t, h.URL)
		proj, err := s.project(p.ID())
		testassert.NoErr(t, err)

		shown, err := p.Show(t.Context(), id)
		testassert.NoErr(t, err)

		cursor := mustHeadCursor(t, s.events)

		s.publicationFault = func(stage string) error {
			if stage == "outbox-before-unlink" {
				return errors.New("injected unlink interruption")
			}
			return nil
		}
		testassert.NoErr(t, testassert.ErrOf(p.PutDocument(t.Context(), "crash-before-unlink", id, api.Document{Path: "notes.md", Text: "inserted before unlink\n", ExpectedRevision: shown.Revision}, nil)))

		if left := outboxFiles(t, proj); len(left) != 1 {
			t.Fatalf("expected 1 outbox file left before unlink, got %v", left)
		}
		firstPage := mustReadEvents(t, s.events, proj.info.ID, cursor, 0)
		testassert.False(t, firstPage.Reset || len(firstPage.Events) != 1, "events after insert before unlink = %+v, want 1", firstPage)

		h.Close()
		testassert.NoErr(t, s.Close())

		s2, h2 := openTest(t, dir, nil)
		defer func() { h2.Close(); _ = s2.Close() }()
		proj2, err := s2.project(p.ID())
		testassert.NoErr(t, err)

		if left := outboxFiles(t, proj2); len(left) != 0 {
			t.Fatalf("leftover outbox files after deduplicated restart drain: %v", left)
		}
		afterPage := mustReadEvents(t, s2.events, proj2.info.ID, cursor, 0)
		testassert.False(t, afterPage.Reset || len(afterPage.Events) != 1 || afterPage.Events[0].EventID != firstPage.Events[0].EventID, "duplicate event emitted on retry: before=%+v after=%+v", firstPage, afterPage)
	})
}

func TestImportCrashRecoveryResetsOnlyImportedProject(t *testing.T) {
	t.Parallel()
	dir := FastTempDir(t)
	source := v1Board(t)
	s, h := openTest(t, dir, nil)
	c, err := client.New(h.URL, "host-a")
	testassert.NoErr(t, err)

	infoA, err := c.Register(t.Context(), "proj-a", "")
	testassert.NoErr(t, err)

	infoB, err := c.Register(t.Context(), "proj-b", "")
	testassert.NoErr(t, err)

	pA := c.Project(infoA.ID)
	pB := c.Project(infoB.ID)
	testassert.NoErr(t, testassert.ErrOf(pA.NewTask(t.Context(), "seed-a", api.NewTask{Type: "feature", Slug: "seed-a", Title: "Seed A"})))
	testassert.NoErr(t, testassert.ErrOf(pB.NewTask(t.Context(), "seed-b", api.NewTask{Type: "feature", Slug: "seed-b", Title: "Seed B"})))

	cursorA := mustHeadCursor(t, s.events)
	cursorB := cursorA
	epochBefore := s.events.epoch()

	s.publicationFault = func(stage string) error {
		if stage == "outbox-before-drain" {
			return errors.New("crash before import outbox drain")
		}
		return nil
	}
	testassert.NoErr(t, testassert.ErrOf(s.Import("proj-a", "", source)), "import failed")

	h.Close()
	testassert.NoErr(t, s.Close())

	s2, h2 := openTest(t, dir, nil)
	defer func() { h2.Close(); _ = s2.Close() }()
	testassert.Eq(t, s2.events.epoch(), epochBefore, "global epoch changed across import recovery: %q -> %q", epochBefore, s2.events.epoch())

	c2, err := client.New(h2.URL, "host-a")
	testassert.NoErr(t, err)

	pA2 := c2.Project(infoA.ID)
	pB2 := c2.Project(infoB.ID)

	pageA, err := pA2.Events(t.Context(), cursorA, 0)
	testassert.False(t, err != nil || !pageA.Reset, "project A pre-import cursor did not reset: %+v, err=%v", pageA, err)

	allAfter, err := s2.events.store.ReadPage(t.Context(), eventstore.ReadPageRequest{Cursor: cursorA, ProjectID: ""})
	testassert.NoErr(t, err)

	foundImport := false
	for _, ev := range allAfter.Events {
		if ev.Type == api.EventTypeProjectImported && ev.ProjectID == infoA.ID {
			foundImport = true
		}
	}
	testassert.True(t, foundImport, "project.imported marker missing from events.sqlite: %+v", allAfter.Events)
	testassert.NoErr(t, testassert.ErrOf(pB2.NewTask(t.Context(), "after-import-b", api.NewTask{Type: "feature", Slug: "after-b", Title: "After B"})))

	pageB, err := pB2.Events(t.Context(), cursorB, 0)
	testassert.False(t, err != nil || pageB.Reset || len(pageB.Events) != 1 || pageB.Events[0].Type != api.EventTypeTaskCreated, "project B cursor broke on project A import: %+v, err=%v", pageB, err)
}

func TestIdempotencyReplayEmitsZeroDuplicateEvents(t *testing.T) {
	t.Parallel()
	s, h := openTest(t, FastTempDir(t), nil)
	defer func() { h.Close(); _ = s.Close() }()
	c, err := client.New(h.URL, "host-idem")
	testassert.NoErr(t, err)

	info, err := c.Register(t.Context(), "idem-proj", "https://example.invalid/idem.git")
	testassert.NoErr(t, err)

	p := c.Project(info.ID)
	ctx := t.Context()

	assertReplaySilent := func(name string, op func() error) {
		t.Helper()
		before := countEventRows(t, s)
		if err := op(); err != nil {
			t.Fatalf("%s first call: %v", name, err)
		}
		afterFirst := countEventRows(t, s)
		testassert.False(t, afterFirst <= before, "%s first call emitted 0 events (before=%d after=%d)", name, before, afterFirst)

		if err := op(); err != nil {
			t.Fatalf("%s replay call: %v", name, err)
		}
		if afterReplay := countEventRows(t, s); afterReplay != afterFirst {
			t.Fatalf("%s replay emitted duplicate events: first=%d replay=%d", name, afterFirst, afterReplay)
		}
	}

	assertReplaySilent("Rebind", func() error {
		_, err := p.Rebind(ctx, "idem-rebind", api.ProjectBindingUpdate{ExpectedRemote: "https://example.invalid/idem.git", Remote: "https://example.invalid/idem-rebound.git"})

		return err
	})

	var card api.Task
	assertReplaySilent("NewTask", func() error {
		var err error
		card, err = p.NewTask(ctx, "idem-new-task", api.NewTask{Type: "feature", Slug: "idem", Title: "Idem task", Submitter: "alice"})

		return err
	})

	text := strings.ReplaceAll(card.Text, "<FILL_IN>", "filled")
	text = strings.Replace(text, "- SIZE: small\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: small\n- DIFFICULTY: standard\n- RISK: low\n- SCALE: S\n", 1)
	text = strings.Replace(text, "## DISCUSSION\n", "## DISCUSSION\n\nSELF_REVIEW: PASS\n\nCARD_REVIEW: PASS\n", 1)
	card, err = p.PutDocument(ctx, "idem-fill-spec", card.TaskID, api.Document{Path: "spec.md", Text: text, ExpectedRevision: card.Revision}, nil)
	testassert.NoErr(t, err)

	var moved api.Task
	assertReplaySilent("Move", func() error {
		var err error
		moved, err = p.Move(ctx, "idem-move", card.TaskID, api.Move{State: "todo", ExpectedRevision: &card.Revision}, nil)
		return err
	})

	var grant api.ClaimGrant
	assertReplaySilent("Claim", func() error {
		var err error
		grant, err = p.Claim(ctx, "idem-claim", moved.TaskID, api.ClaimRequest{BranchMode: "main-develop", ClientID: "host-idem", ExecutionID: "exec-idem-1", Owner: "codex"})

		return err
	})
	proof := client.Claim{Token: grant.Token, Generation: grant.Claim.Generation}

	assertReplaySilent("Decision", func() error {
		_, err := p.RecordDecision(ctx, "idem-decision", moved.TaskID, board.DecisionHuman, api.DecisionInput{Question: "Proceed with deployment?", Options: []board.DecisionOption{{Key: "A", Label: "Proceed"}, {Key: "B", Label: "Hold"}}, Answer: "A", RecordedBy: "alice", Channel: "cli"})
		return err
	})

	assertReplaySilent("Residual", func() error {
		_, err := p.RecordResiduals(ctx, "idem-residual", moved.TaskID, api.ResidualRecord{None: true, RecordedBy: "alice"}, &proof)

		return err
	})

	plan := board.ReviewPlan{
		Schema:         1,
		Sealed:         true,
		PlanID:         "idem-plan",
		Author:         "codex",
		Basis:          "idempotency fixture",
		CWD:            "project:" + info.ID,
		ReportLanguage: "en",
		TaskIDs:        []string{moved.TaskID},
		Batches:        []board.ReviewPlanBatch{{BatchID: "idem-batch", TaskIDs: []string{moved.TaskID}, Base: "N/A", TargetCommit: "N/A", Requirements: map[string]string{"PMQA": "N/A: test", "Security": "N/A: repo policy"}}},
	}
	assertReplaySilent("ReviewPlan", func() error {
		_, err := p.ReviewPlan(ctx, "idem-review-plan", plan, &proof)
		return err
	})

	pol, err := p.Policy(ctx)
	testassert.NoErr(t, err)

	assertReplaySilent("PutPolicy", func() error {
		_, err := p.PutPolicy(ctx, "idem-policy", api.PolicyWrite{ExpectedRevision: pol.Revision, Values: policyValues("main-develop"), Submitter: "alice"})

		return err
	})
}

func TestSilentWriteRoutesEmitZeroEvents(t *testing.T) {
	t.Parallel()
	var clock indexTestClock
	clock.seconds.Store(time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC).Unix())
	s, h := openTest(t, FastTempDir(t), clock.now)
	defer func() { h.Close(); _ = s.Close() }()
	c, err := client.New(h.URL, "host-silent")
	testassert.NoErr(t, err)

	info, err := c.Register(t.Context(), "silent-proj", "https://example.invalid/silent.git")
	testassert.NoErr(t, err)

	p := c.Project(info.ID)
	ctx := t.Context()

	assertZeroEvents := func(name string, fn func() error) {
		t.Helper()
		before := countEventRows(t, s)
		if err := fn(); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if after := countEventRows(t, s); after != before {
			t.Fatalf("%s wrote %d unexpected events", name, after-before)
		}
	}

	card, err := p.NewTask(ctx, "s-new", api.NewTask{Type: "feature", Slug: "silent", Title: "Silent task"})
	testassert.NoErr(t, err)

	text := strings.ReplaceAll(card.Text, "<FILL_IN>", "filled")
	text = strings.Replace(text, "- SIZE: small\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: small\n- DIFFICULTY: standard\n- RISK: low\n- SCALE: S\n", 1)
	text = strings.Replace(text, "## DISCUSSION\n", "## DISCUSSION\n\nSELF_REVIEW: PASS\n\nCARD_REVIEW: PASS\n", 1)
	card, err = p.PutDocument(ctx, "s-fill", card.TaskID, api.Document{Path: "spec.md", Text: text, ExpectedRevision: card.Revision}, nil)
	testassert.NoErr(t, err)

	card, err = p.Move(ctx, "s-todo", card.TaskID, api.Move{State: "todo", ExpectedRevision: &card.Revision}, nil)
	testassert.NoErr(t, err)

	grant, err := p.Claim(ctx, "s-claim", card.TaskID, api.ClaimRequest{BranchMode: "main-develop", ClientID: "host-silent", ExecutionID: "exec-silent", Owner: "codex"})
	testassert.NoErr(t, err)

	proof := client.Claim{Token: grant.Token, Generation: grant.Claim.Generation}

	assertZeroEvents("task renew", func() error {
		_, err := p.Renew(ctx, card.TaskID, proof)
		return err
	})

	obs := api.AgentObservation{Status: "alive", RuntimeState: "running", Reason: "ok", ObservedAt: clock.now()}
	testassert.NoErr(t, testassert.ErrOf(p.ObserveAgent(ctx, "obs-1", card.TaskID, obs, proof)))

	assertZeroEvents("unchanged task observation", func() error {
		_, err := p.ObserveAgent(ctx, "obs-2", card.TaskID, obs, proof)
		return err
	})

	hb := api.HostHeartbeat{ClientID: "host-silent", Name: "silent-box", WorkerID: "worker-silent", Version: "v2.0.0-test", Accepting: true, OrderProtocol: api.StartOrderProtocol, Projects: []api.HostProject{{Project: info.Name, ProjectID: info.ID}}}
	testassert.NoErr(t, testassert.ErrOf(c.Heartbeat(ctx, hb, 0)))

	assertZeroEvents("steady host heartbeat", func() error {
		_, err := c.Heartbeat(ctx, hb, 0)
		return err
	})

	assertZeroEvents("no-op rebind", func() error {
		_, err := p.Rebind(ctx, "noop-rebind", api.ProjectBindingUpdate{ExpectedRemote: "https://example.invalid/silent.git", Remote: "https://example.invalid/silent.git"})

		return err
	})

	assertZeroEvents("0-record residuals accept", func() error {
		_, err := p.AcceptResidualProposals(ctx, "accept-empty", api.ResidualAuthorHuman, api.ResidualAcceptRequest{RecordedBy: "alice"})

		return err
	})

	repo := issue.Repository{Host: "github.com", Owner: "test", Name: "silent", URL: "https://github.com/test/silent"}
	snap, err := issue.BuildImportSnapshot(issue.IssueSnapshot{Repository: repo, Number: 9, Title: "Silent issue", URL: "https://github.com/test/silent/issues/9", State: "open", CreatedAt: clock.now(), UpdatedAt: clock.now(), FetchedAt: clock.now()})
	testassert.NoErr(t, err)

	enc, err := issue.MarshalImportSnapshot(snap)
	testassert.NoErr(t, err)
	testassert.NoErr(t, testassert.ErrOf(p.ImportIssue(ctx, "iss-1", api.IssueImport{Snapshot: enc, Language: "en"})))

	assertZeroEvents("reused issue import", func() error {
		_, err := p.ImportIssue(ctx, "iss-2", api.IssueImport{Snapshot: enc, Language: "en"})
		return err
	})

	assertZeroEvents("server gc", func() error {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, h.URL+"/api/v1/server/gc", bytes.NewReader([]byte(`{"dry_run":true,"older_than":"24h","log_keep":1048576}`)))
		if err != nil {
			return err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set(api.HeaderProtocol, strconv.Itoa(api.ProtocolVersion))
		req.Header.Set(api.HeaderAdminToken, s.adminToken)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			body, _ := io.ReadAll(resp.Body)
			return fmt.Errorf("gc status %d: %s", resp.StatusCode, body)
		}
		return nil
	})
}

func TestEventProvenanceHopCircuitBreakerAndActorAttribution(t *testing.T) {
	t.Parallel()
	const attributedCaller = "verified-alice"
	s, err := Open(Options{
		DataDir: FastTempDir(t),
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
		Hooks: Hooks{
			Attribution: func(context.Context) (string, bool) {
				return attributedCaller, true
			},
		},
	})
	testassert.NoErr(t, err)

	h := httptest.NewServer(s.Handler())
	defer func() { h.Close(); _ = s.Close() }()

	post := func(path string, body string, headers map[string]string) (*http.Response, []byte) {
		t.Helper()
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, h.URL+path, strings.NewReader(body))
		testassert.NoErr(t, err)

		req.Header.Set("Content-Type", "application/json")
		req.Header.Set(api.HeaderProtocol, strconv.Itoa(api.ProtocolVersion))
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		resp, err := http.DefaultClient.Do(req)
		testassert.NoErr(t, err)

		raw, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		testassert.NoErr(t, err)

		return resp, raw
	}

	resp, raw := post("/api/v1/projects", `{"name":"prov-proj"}`, nil)
	testassert.Eq(t, resp.StatusCode, http.StatusCreated, "register = %d %s", resp.StatusCode, raw)

	var proj api.Project
	testassert.NoErr(t, json.Unmarshal(raw, &proj))

	tasksPath := "/api/v1/projects/" + proj.ID + "/tasks"

	for _, badSource := range []string{"bad source!", "../escape", "has/slash"} {
		r, b := post(tasksPath, `{"type":"feature","slug":"bad-src","title":"Bad"}`, map[string]string{api.HeaderEventSource: badSource})

		var apiErr api.Error
		testassert.False(t, r.StatusCode != http.StatusBadRequest || json.Unmarshal(b, &apiErr) != nil || apiErr.Code != api.CodeInvalidRequest, "source %q = %d %s, want 400 invalid_request", badSource, r.StatusCode, b)
	}

	for _, badHop := range []string{"-1", "01", "abc", "+2"} {
		r, b := post(tasksPath, `{"type":"feature","slug":"bad-hop","title":"Bad"}`, map[string]string{api.HeaderEventHop: badHop})

		var apiErr api.Error
		testassert.False(t, r.StatusCode != http.StatusBadRequest || json.Unmarshal(b, &apiErr) != nil || apiErr.Code != api.CodeInvalidRequest, "hop %q = %d %s, want 400 invalid_request", badHop, r.StatusCode, b)
	}

	seqBefore := countEventRows(t, s)
	r17, b17 := post(tasksPath, `{"type":"feature","slug":"hop17","title":"Hop 17"}`, map[string]string{api.HeaderEventSource: "webhook-loop", api.HeaderEventHop: "17"})

	var hopErr api.Error
	testassert.False(t, r17.StatusCode != http.StatusBadRequest || json.Unmarshal(b17, &hopErr) != nil || hopErr.Code != api.CodeEventHopLimit, "hop=17 = %d %s, want 400 %s", r17.StatusCode, b17, api.CodeEventHopLimit)
	testassert.Eq(t, countEventRows(t, s), seqBefore, "hop=17 mutated events.sqlite")

	cursor := mustHeadCursor(t, s.events)
	r16, b16 := post(tasksPath, `{"type":"feature","slug":"hop16","title":"Hop 16","submitter":"spoofed-bob"}`, map[string]string{api.HeaderIdempotencyKey: "hop16-create-key", api.HeaderEventSource: "automation-bot", api.HeaderEventHop: "16"})
	testassert.Eq(t, r16.StatusCode, http.StatusCreated, "hop=16 = %d %s, want 201", r16.StatusCode, b16)

	var created api.Task
	testassert.NoErr(t, json.Unmarshal(b16, &created))

	page := mustReadEvents(t, s.events, proj.ID, cursor, 0)
	testassert.Eq(t, len(page.Events), 1, "expected 1 event for hop=16, got %+v", page.Events)

	ev := page.Events[0]
	testassert.False(t, ev.Source != "automation-bot" || ev.Hop != 16 || ev.Actor != attributedCaller, "provenance/actor mismatch: source=%q hop=%d actor=%q (want automation-bot/16/%s)", ev.Source, ev.Hop, ev.Actor, attributedCaller)

	cursor = mustHeadCursor(t, s.events)
	decResp, decBody := post("/api/v1/projects/"+proj.ID+"/tasks/"+created.TaskID+"/decisions/human",
		`{"question":"Approve?","options":[{"key":"A","label":"Yes"},{"key":"B","label":"No"}],"answer":"A","recorded_by":"spoofed-charlie","channel":"cli"}`,
		map[string]string{api.HeaderIdempotencyKey: "hop16-decision-key"})
	testassert.Eq(t, decResp.StatusCode, http.StatusCreated, "decision = %d %s", decResp.StatusCode, decBody)

	decPage := mustReadEvents(t, s.events, proj.ID, cursor, 0)
	testassert.False(t, len(decPage.Events) != 1 || decPage.Events[0].Actor != attributedCaller, "decision actor was spoofed: %+v", decPage.Events)

	highHop := map[string]string{api.HeaderEventHop: "99"}
	for _, tc := range []struct {
		name    string
		path    string
		body    string
		headers map[string]string
	}{
		{"check", "/api/v1/projects/" + proj.ID + "/check", `{}`, highHop},
		{"snapshot", "/api/v1/projects/" + proj.ID + "/snapshot", `{}`, highHop},
		{"reviews/members", "/api/v1/projects/" + proj.ID + "/reviews/members", `{"task_ids":[]}`, highHop},
		{"resolution-facts", "/api/v1/projects/" + proj.ID + "/reviews/actions/resolution-facts", `{}`, highHop},
		{"server/gc", "/api/v1/server/gc", `{"dry_run":true}`, map[string]string{api.HeaderEventHop: "99", api.HeaderAdminToken: s.adminToken}},
	} {
		resp, body := post(tc.path, tc.body, tc.headers)
		var apiErr api.Error
		testassert.False(t, json.Unmarshal(body, &apiErr) == nil && apiErr.Code == api.CodeEventHopLimit, "non-mutating/admin route %s was wrongly gated by hop limit: %d %s", tc.name, resp.StatusCode, body)
	}
}

func TestLargeReviewEventTruncatesMemberIDsAt64(t *testing.T) {
	t.Parallel()
	ids := make([]string, 70)
	for i := range 70 {
		ids[i] = fmt.Sprintf("20261215-member-%03d-task", 70-i)
	}
	info := api.Project{ID: "p-large", Name: "large"}
	ev, err := newReviewPlanUpdatedEvent(info, "plan", "plan-70", "batch-70", true, ids, 0, defaultAPIOrigin, "owner", time.Now().UTC())
	testassert.NoErr(t, err)
	testassert.False(t, ev.Kind != api.EventTaskChanged || ev.Type != api.EventTypeReviewPlanUpdated || ev.GroupID != "" || ev.TaskID != "", "unexpected envelope: %+v", ev)
	testassert.False(t, len(ev.Data) > api.MaxEventDataBytes, "event data size %d exceeds %d", len(ev.Data), api.MaxEventDataBytes)

	var payload struct {
		MemberCount        int      `json:"member_count"`
		MemberIDs          []string `json:"member_ids"`
		MemberIDsTruncated bool     `json:"member_ids_truncated"`
	}
	testassert.NoErr(t, json.Unmarshal(ev.Data, &payload))
	testassert.False(t, payload.MemberCount != 70 || len(payload.MemberIDs) != api.MaxEventMemberIDs || !payload.MemberIDsTruncated, "unexpected group aggregation payload: %+v", payload)
	testassert.False(t, !slices.IsSorted(payload.MemberIDs) || payload.MemberIDs[0] != "20261215-member-001-task" || payload.MemberIDs[63] != "20261215-member-064-task", "member_ids not sorted/truncated properly: first=%q last=%q", payload.MemberIDs[0], payload.MemberIDs[len(payload.MemberIDs)-1])
}

func TestHostOnlineOfflineTransitionsAndLateFirstBindingEvent(t *testing.T) {
	t.Parallel()
	var clock indexTestClock
	clock.seconds.Store(time.Date(2026, 12, 15, 15, 0, 0, 0, time.UTC).Unix())
	s, h := openTest(t, FastTempDir(t), clock.now)
	defer func() { h.Close(); _ = s.Close() }()
	c, err := client.New(h.URL, "host-life")
	testassert.NoErr(t, err)

	ctx := t.Context()

	cursor := mustHeadCursor(t, s.events)
	info, err := c.Register(ctx, "late-bind", "")
	testassert.NoErr(t, err)

	page := mustReadEvents(t, s.events, info.ID, cursor, 0)
	testassert.False(t, len(page.Events) != 1 || page.Events[0].Type != api.EventTypeProjectRegistered, "register events = %+v, want 1 project.registered", page.Events)

	cursor = mustHeadCursor(t, s.events)
	bound, err := c.Register(ctx, "late-bind", "https://example.invalid/late-bind.git")
	testassert.False(t, err != nil || bound.Remote != "https://example.invalid/late-bind.git", "late first bind: %+v %v", bound, err)

	page = mustReadEvents(t, s.events, info.ID, cursor, 0)
	testassert.False(t, len(page.Events) != 1 || page.Events[0].Type != api.EventTypeProjectRebound, "late first-binding events = %+v, want 1 project.rebound", page.Events)

	var bindData map[string]any
	testassert.NoErr(t, json.Unmarshal(page.Events[0].Data, &bindData))
	testassert.False(t, bindData["prev_remote"] != "" || bindData["remote"] != "https://example.invalid/late-bind.git" || bindData["prev_kind"] != "none" || bindData["kind"] != "origin", "unexpected late first-binding data: %v", bindData)

	cursor = mustHeadCursor(t, s.events)
	hb := api.HostHeartbeat{ClientID: "host-life", Name: "life-box", WorkerID: "worker-life", Version: "v2.0.0-test", Accepting: true, OrderProtocol: api.StartOrderProtocol, Projects: []api.HostProject{{Project: info.Name, ProjectID: info.ID}}}
	testassert.NoErr(t, testassert.ErrOf(c.Heartbeat(ctx, hb, 0)))

	onlinePage, err := s.events.store.ReadPage(ctx, eventstore.ReadPageRequest{Cursor: cursor})
	testassert.False(t, err != nil || len(onlinePage.Events) != 1 || onlinePage.Events[0].Type != api.EventTypeHostOnline || onlinePage.Events[0].SubjectID != "host-life", "host online events = %+v, err=%v", onlinePage, err)

	cursor = onlinePage.Cursor
	clock.seconds.Add(5)
	testassert.NoErr(t, testassert.ErrOf(c.Heartbeat(ctx, hb, 0)))

	if steady, err := s.events.store.ReadPage(ctx, eventstore.ReadPageRequest{Cursor: cursor}); err != nil || len(steady.Events) != 0 {
		t.Fatalf("steady heartbeat emitted events: %+v, err=%v", steady, err)
	}

	clock.seconds.Add(int64(api.HostOnlineWindow/time.Second) + 10)
	s.sweepStartOrders()
	offlinePage, err := s.events.store.ReadPage(ctx, eventstore.ReadPageRequest{Cursor: cursor})
	testassert.False(t, err != nil || len(offlinePage.Events) != 1 || offlinePage.Events[0].Type != api.EventTypeHostOffline || offlinePage.Events[0].Source != "server", "host offline events = %+v, err=%v", offlinePage, err)

	var offData map[string]string
	if err := json.Unmarshal(offlinePage.Events[0].Data, &offData); err != nil || offData["reason"] != "expired" {
		t.Fatalf("host offline data = %s (err=%v), want reason=expired", offlinePage.Events[0].Data, err)
	}

	cursor = offlinePage.Cursor
	s.sweepStartOrders()
	if again, err := s.events.store.ReadPage(ctx, eventstore.ReadPageRequest{Cursor: cursor}); err != nil || len(again.Events) != 0 {
		t.Fatalf("repeated offline sweep emitted duplicate events: %+v, err=%v", again, err)
	}
	testassert.NoErr(t, testassert.ErrOf(c.Heartbeat(ctx, hb, 0)))

	backPage, err := s.events.store.ReadPage(ctx, eventstore.ReadPageRequest{Cursor: cursor})
	testassert.False(t, err != nil || len(backPage.Events) != 1 || backPage.Events[0].Type != api.EventTypeHostOnline, "returning host online events = %+v, err=%v", backPage, err)
}

func TestEventStoreFailFastAndServerCloseSubscriberRace(t *testing.T) {
	t.Parallel()
	t.Run("corrupt sqlite fails fast on Open", func(t *testing.T) {
		dir := FastTempDir(t)
		testassert.NoErr(t, os.WriteFile(filepath.Join(dir, "events.sqlite"), []byte("not-a-valid-sqlite-database"), 0o600))

		if s, err := Open(Options{DataDir: dir, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}); err == nil {
			_ = s.Close()
			t.Fatal("Open succeeded on corrupt events.sqlite")
		}
	})

	t.Run("unsupported higher schema version fails fast on Open", func(t *testing.T) {
		dir := FastTempDir(t)
		s, err := Open(Options{DataDir: dir, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
		testassert.NoErr(t, err)
		testassert.NoErr(t, s.Close())

		db, err := sql.Open("sqlite", filepath.Join(dir, "events.sqlite"))
		testassert.NoErr(t, err)

		if _, err := db.Exec("UPDATE event_meta SET schema_version = 99 WHERE id = 1"); err != nil {
			_ = db.Close()
			t.Fatal(err)
		}
		testassert.NoErr(t, db.Close())

		if s2, err := Open(Options{DataDir: dir, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}); err == nil {
			_ = s2.Close()
			t.Fatal("Open succeeded on unsupported higher schema version")
		}
	})

	t.Run("concurrent subscribe cancel publish and Server.Close under race", func(t *testing.T) {
		s, h := openTest(t, FastTempDir(t), nil)
		defer h.Close()
		c, err := client.New(h.URL, "host-race")
		testassert.NoErr(t, err)

		info, err := c.Register(t.Context(), "race-proj", "")
		testassert.NoErr(t, err)

		cursor := mustHeadCursor(t, s.events)

		const subCount = 16
		var wg sync.WaitGroup
		cancels := make([]context.CancelFunc, subCount)
		channels := make([]<-chan testNotification, subCount)
		for i := range subCount {
			subCtx, cancel := context.WithCancel(t.Context())
			cancels[i] = cancel
			ch, err := Subscribe(subCtx, s, info.ID, cursor, func(ev api.Event, cur string, reset bool) testNotification {
				return testNotification{Event: ev, Cursor: cur, Reset: reset}
			})
			testassert.NoErr(t, err)

			channels[i] = ch
			wg.Go(func() {
				for range ch {
				}
			})
		}

		var writers sync.WaitGroup
		for i := range 8 {
			idx := i
			writers.Go(func() {
				_, _ = s.events.appendBatch(context.Background(), []eventstore.Record{{OutboxID: fmt.Sprintf("race-write-%d", idx), Event: api.Event{Kind: api.EventTaskChanged, Type: api.EventTypeTaskDocumentUpdated, ProjectID: info.ID}}})
			})
		}
		for i := range subCount / 2 {
			cancels[i]()
		}
		closeDone := make(chan error, 1)
		go func() {
			closeDone <- s.Close()
		}()
		for i := subCount / 2; i < subCount; i++ {
			cancels[i]()
		}
		writers.Wait()
		testassert.NoErr(t, <-closeDone, "Server.Close returned error")

		wg.Wait()
	})
}

func TestRetiredOutboxRestart(t *testing.T) {
	dir := FastTempDir(t)
	s, h := openTest(t, dir, nil)
	cl, id := prepareTodo(t, h.URL)
	p, err := s.project(cl.ID())
	testassert.NoErr(t, err)
	cursor := mustHeadCursor(t, s.events)
	group := "20261219-history-group"
	old := api.Event{Kind: "group_changed", Type: "group.released", GroupID: group}
	legacy := stagedOutboxBatch{OpID: "last-release", Events: []api.Event{old, {Kind: api.EventTaskChanged, Type: "dispatch.changed", TaskID: id}}}
	regular := stagedOutboxBatch{OpID: "after-release", Events: []api.Event{{Kind: api.EventTaskChanged, Type: api.EventTypeTaskDocumentUpdated, TaskID: id}}}
	for _, ev := range legacy.Events {
		testassert.Err(t, validateStagedEvent(ev))
		testassert.False(t, api.ValidEventTypeFilter(ev.Type))
		domain, _, _ := strings.Cut(ev.Type, ".")
		testassert.False(t, api.ValidEventTypeFilter(domain+".*"))
		_, err = s.events.store.AppendBatch(t.Context(), []eventstore.Record{{Event: ev, OutboxID: "new-write"}})
		testassert.True(t, errors.Is(err, eventstore.ErrInvalidRecord))
	}
	for _, record := range []eventstore.Record{eventstore.OutboxRecord("", old), eventstore.OutboxRecord("future", api.Event{Kind: "group", Type: "group.unknown"})} {
		_, err = s.events.store.AppendBatch(t.Context(), []eventstore.Record{record})
		testassert.True(t, errors.Is(err, eventstore.ErrInvalidRecord))
	}
	for i := 0; i < 2; i++ {
		testassert.NoErr(t, p.writeTx(t.Context(), func(tx *board.Tx) error {
			for _, b := range []stagedOutboxBatch{legacy, regular} {
				payload, err := json.Marshal(b)
				if err != nil {
					return err
				}
				if _, err = tx.EnqueueOutbox(b.OpID, payload); err != nil {
					return err
				}
			}
			return nil
		}))
		h.Close()
		testassert.NoErr(t, s.Close())
		s, h = openTest(t, dir, nil)
		p, err = s.project(cl.ID())
		testassert.NoErr(t, err)
		page := mustReadEvents(t, s.events, p.info.ID, cursor, 0)
		left := outboxFiles(t, p)
		if len(left) != 0 || len(page.Events) != 3 || page.Events[0].Type != old.Type || page.Events[0].GroupID != group || page.Events[1].Type != "dispatch.changed" || page.Events[2].Type != api.EventTypeTaskDocumentUpdated || page.Events[2].TaskID != id {
			h.Close()
			s.Close()
			t.Fatalf("restart %d: pending %v events %+v", i, left, page.Events)
		}
		hook := hooks.Definition{Match: hooks.MatchRule{Events: []string{"task.*"}}}
		for j, ev := range page.Events {
			matched, _ := hooks.Matches(hook, serverHookKey, ev)
			testassert.Eq(t, matched, j == 2, "live hook match for %s", ev.Type)
		}
	}
	h.Close()
	testassert.NoErr(t, s.Close())
}
