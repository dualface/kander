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
	"strings"
	"sync"
	"testing"
	"time"

	_ "modernc.org/sqlite"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/issue"
	"github.com/dualface/kander/v2/internal/server/eventstore"
)

func countEventRows(t *testing.T, s *Server) uint64 {
	t.Helper()
	_, seq, err := s.events.headCursor(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return seq
}

func outboxFiles(t *testing.T, p *project) []string {
	t.Helper()
	dir := filepath.Join(p.root, servicePath("outbox"))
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

func TestOutboxCrashZeroLossAndIdempotency(t *testing.T) {
	t.Run("fault before commit emits zero events until restart recovery", func(t *testing.T) {
		dir := t.TempDir()
		s, h := openTest(t, dir, nil)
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

		// Block background index recovery so the prepared tx stays uncommitted until restart.
		s.InterruptBoardPublication("prepared")
		c, err := client.New(h.URL, "host-a")
		if err != nil {
			t.Fatal(err)
		}
		c.Retries = 0
		doc := api.Document{Path: "notes.md", Text: "crash before commit\n", ExpectedRevision: shown.Revision}
		if _, err := c.Project(p.ID()).PutDocument(t.Context(), "crash-pre-commit", id, doc, nil); !api.IsCode(err, api.CodeInternal) {
			t.Fatalf("expected 500 on injected prepared fault, got %v", err)
		}
		if page := mustReadEvents(t, s.events, proj.info.ID, cursor, 0); page.Reset || len(page.Events) != 0 {
			t.Fatalf("uncommitted transaction leaked events: %+v", page)
		}
		h.Close()
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}

		// Restart recovers the prepared board transaction and drains the outbox once.
		s2, h2 := openTest(t, dir, nil)
		defer func() { h2.Close(); _ = s2.Close() }()
		proj2, err := s2.project(p.ID())
		if err != nil {
			t.Fatal(err)
		}
		page := mustReadEvents(t, s2.events, proj2.info.ID, cursor, 0)
		if page.Reset || len(page.Events) != 1 || page.Events[0].Type != api.EventTypeTaskDocumentUpdated || page.Events[0].TaskID != id {
			t.Fatalf("events after restart recovery = %+v, want 1 task.document_updated", page)
		}
		if left := outboxFiles(t, proj2); len(left) != 0 {
			t.Fatalf("leftover outbox files after restart drain: %v", left)
		}
	})

	t.Run("fault after commit before outbox drain recovers on restart", func(t *testing.T) {
		dir := t.TempDir()
		s, h := openTest(t, dir, nil)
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

		s.publicationFault = func(stage string) error {
			if stage == "outbox-before-drain" {
				return errors.New("injected drain interruption")
			}
			return nil
		}
		if _, err := p.PutDocument(t.Context(), "crash-before-drain", id, api.Document{
			Path: "notes.md", Text: "committed before drain\n", ExpectedRevision: shown.Revision,
		}, nil); err != nil {
			t.Fatal(err)
		}
		if page := mustReadEvents(t, s.events, proj.info.ID, cursor, 0); page.Reset || len(page.Events) != 0 {
			t.Fatalf("events before drain should be empty: %+v", page)
		}
		if left := outboxFiles(t, proj); len(left) != 1 {
			t.Fatalf("expected 1 undrained outbox file, got %v", left)
		}
		h.Close()
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}

		s2, h2 := openTest(t, dir, nil)
		defer func() { h2.Close(); _ = s2.Close() }()
		proj2, err := s2.project(p.ID())
		if err != nil {
			t.Fatal(err)
		}
		page := mustReadEvents(t, s2.events, proj2.info.ID, cursor, 0)
		if page.Reset || len(page.Events) != 1 || page.Events[0].Type != api.EventTypeTaskDocumentUpdated {
			t.Fatalf("events after restart drain = %+v, want 1 task.document_updated", page)
		}
		if left := outboxFiles(t, proj2); len(left) != 0 {
			t.Fatalf("leftover outbox files after restart drain: %v", left)
		}
	})

	t.Run("fault after sqlite insert before unlink produces zero duplicates", func(t *testing.T) {
		dir := t.TempDir()
		s, h := openTest(t, dir, nil)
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

		s.publicationFault = func(stage string) error {
			if stage == "outbox-before-unlink" {
				return errors.New("injected unlink interruption")
			}
			return nil
		}
		if _, err := p.PutDocument(t.Context(), "crash-before-unlink", id, api.Document{
			Path: "notes.md", Text: "inserted before unlink\n", ExpectedRevision: shown.Revision,
		}, nil); err != nil {
			t.Fatal(err)
		}
		if left := outboxFiles(t, proj); len(left) != 1 {
			t.Fatalf("expected 1 outbox file left before unlink, got %v", left)
		}
		firstPage := mustReadEvents(t, s.events, proj.info.ID, cursor, 0)
		if firstPage.Reset || len(firstPage.Events) != 1 {
			t.Fatalf("events after insert before unlink = %+v, want 1", firstPage)
		}
		h.Close()
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}

		// Restart retries draining the same outbox file; INSERT OR IGNORE deduplicates it and unlinks the file.
		s2, h2 := openTest(t, dir, nil)
		defer func() { h2.Close(); _ = s2.Close() }()
		proj2, err := s2.project(p.ID())
		if err != nil {
			t.Fatal(err)
		}
		if left := outboxFiles(t, proj2); len(left) != 0 {
			t.Fatalf("leftover outbox files after deduplicated restart drain: %v", left)
		}
		afterPage := mustReadEvents(t, s2.events, proj2.info.ID, cursor, 0)
		if afterPage.Reset || len(afterPage.Events) != 1 || afterPage.Events[0].EventID != firstPage.Events[0].EventID {
			t.Fatalf("duplicate event emitted on retry: before=%+v after=%+v", firstPage, afterPage)
		}
	})
}

func TestImportCrashRecoveryResetsOnlyImportedProject(t *testing.T) {
	dir := t.TempDir()
	source := v1Board(t)
	s, h := openTest(t, dir, nil)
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
	pA := c.Project(infoA.ID)
	pB := c.Project(infoB.ID)
	if _, err := pA.NewTask(t.Context(), "seed-a", api.NewTask{Type: "feature", Slug: "seed-a", Title: "Seed A"}); err != nil {
		t.Fatal(err)
	}
	if _, err := pB.NewTask(t.Context(), "seed-b", api.NewTask{Type: "feature", Slug: "seed-b", Title: "Seed B"}); err != nil {
		t.Fatal(err)
	}
	cursorA := mustHeadCursor(t, s.events)
	cursorB := cursorA
	epochBefore := s.events.epoch()

	// Crash after directory swap ("published") before importPublished runs.
	crashErr := fmt.Errorf("crash after swap: %w", errImportCrash)
	s.importFault = func(step string) error {
		if step == "published" {
			return crashErr
		}
		return nil
	}
	if _, err := s.Import("proj-a", "", source); !errors.Is(err, crashErr) {
		t.Fatalf("expected crash error on import, got %v", err)
	}
	h.Close()
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	// Restart triggers p.recoverImport() on proj-a, emitting project.imported and advancing only proj-a's reset watermark.
	s2, h2 := openTest(t, dir, nil)
	defer func() { h2.Close(); _ = s2.Close() }()
	if s2.events.epoch() != epochBefore {
		t.Fatalf("global epoch changed across import recovery: %q -> %q", epochBefore, s2.events.epoch())
	}
	c2, err := client.New(h2.URL, "host-a")
	if err != nil {
		t.Fatal(err)
	}
	pA2 := c2.Project(infoA.ID)
	pB2 := c2.Project(infoB.ID)

	// Project A's pre-crash cursor MUST reset.
	pageA, err := pA2.Events(t.Context(), cursorA, 0)
	if err != nil || !pageA.Reset {
		t.Fatalf("project A pre-import cursor did not reset: %+v, err=%v", pageA, err)
	}
	// Verify project.imported was actually recorded in events.sqlite.
	allAfter, err := s2.events.store.ReadPage(t.Context(), eventstore.ReadPageRequest{Cursor: cursorA, ProjectID: ""})
	if err != nil {
		t.Fatal(err)
	}
	foundImport := false
	for _, ev := range allAfter.Events {
		if ev.Type == api.EventTypeProjectImported && ev.ProjectID == infoA.ID {
			foundImport = true
		}
	}
	if !foundImport {
		t.Fatalf("project.imported marker missing from events.sqlite: %+v", allAfter.Events)
	}

	// Project B's cursor MUST NOT reset and continues receiving new events seamlessly.
	if _, err := pB2.NewTask(t.Context(), "after-import-b", api.NewTask{Type: "feature", Slug: "after-b", Title: "After B"}); err != nil {
		t.Fatal(err)
	}
	pageB, err := pB2.Events(t.Context(), cursorB, 0)
	if err != nil || pageB.Reset || len(pageB.Events) != 1 || pageB.Events[0].Type != api.EventTypeTaskCreated {
		t.Fatalf("project B cursor broke on project A import: %+v, err=%v", pageB, err)
	}
}

func TestIdempotencyReplayEmitsZeroDuplicateEvents(t *testing.T) {
	s, h := openTest(t, t.TempDir(), nil)
	defer func() { h.Close(); _ = s.Close() }()
	c, err := client.New(h.URL, "host-idem")
	if err != nil {
		t.Fatal(err)
	}
	info, err := c.Register(t.Context(), "idem-proj", "https://example.invalid/idem.git")
	if err != nil {
		t.Fatal(err)
	}
	p := c.Project(info.ID)
	ctx := t.Context()

	assertReplaySilent := func(name string, op func() error) {
		t.Helper()
		before := countEventRows(t, s)
		if err := op(); err != nil {
			t.Fatalf("%s first call: %v", name, err)
		}
		afterFirst := countEventRows(t, s)
		if afterFirst <= before {
			t.Fatalf("%s first call emitted 0 events (before=%d after=%d)", name, before, afterFirst)
		}
		if err := op(); err != nil {
			t.Fatalf("%s replay call: %v", name, err)
		}
		if afterReplay := countEventRows(t, s); afterReplay != afterFirst {
			t.Fatalf("%s replay emitted duplicate events: first=%d replay=%d", name, afterFirst, afterReplay)
		}
	}

	// 1. Binding (before creating in-flight work)
	assertReplaySilent("Rebind", func() error {
		_, err := p.Rebind(ctx, "idem-rebind", api.ProjectBindingUpdate{
			ExpectedRemote: "https://example.invalid/idem.git",
			Remote:         "https://example.invalid/idem-rebound.git",
		})
		return err
	})

	// 2. NewTask
	var card api.Task
	assertReplaySilent("NewTask", func() error {
		var err error
		card, err = p.NewTask(ctx, "idem-new-task", api.NewTask{
			Type: "feature", Slug: "idem", Title: "Idem task", Submitter: "alice",
		})
		return err
	})
	// Fill required sections so move to todo succeeds.
	text := strings.ReplaceAll(card.Text, "<FILL_IN>", "filled")
	text = strings.Replace(text, "- SIZE: small\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: small\n- DIFFICULTY: standard\n- RISK: low\n- SCALE: S\n", 1)
	text = strings.Replace(text, "## DISCUSSION\n", "## DISCUSSION\n\nSELF_REVIEW: PASS\n\nCARD_REVIEW: PASS\n", 1)
	card, err = p.PutDocument(ctx, "idem-fill-spec", card.TaskID, api.Document{Path: "spec.md", Text: text, ExpectedRevision: card.Revision}, nil)
	if err != nil {
		t.Fatal(err)
	}

	// 2. Move
	var moved api.Task
	assertReplaySilent("Move", func() error {
		var err error
		moved, err = p.Move(ctx, "idem-move", card.TaskID, api.Move{State: "todo", ExpectedRevision: &card.Revision}, nil)
		return err
	})

	// 3. Claim
	var grant api.ClaimGrant
	assertReplaySilent("Claim", func() error {
		var err error
		grant, err = p.Claim(ctx, "idem-claim", moved.TaskID, api.ClaimRequest{
			BranchMode: "main-develop", ClientID: "host-idem", ExecutionID: "exec-idem-1", Owner: "codex",
		})
		return err
	})
	proof := client.Claim{Token: grant.Token, Generation: grant.Claim.Generation}

	// 4. Decision
	assertReplaySilent("Decision", func() error {
		_, err := p.RecordDecision(ctx, "idem-decision", moved.TaskID, board.DecisionHuman, api.DecisionInput{
			Question:   "Proceed with deployment?",
			Options:    []board.DecisionOption{{Key: "A", Label: "Proceed"}, {Key: "B", Label: "Hold"}},
			Answer:     "A",
			RecordedBy: "alice",
			Channel:    "cli",
		})
		return err
	})

	// 5. Residual
	assertReplaySilent("Residual", func() error {
		_, err := p.RecordResiduals(ctx, "idem-residual", moved.TaskID, api.ResidualRecord{
			None:       true,
			RecordedBy: "alice",
		}, &proof)
		return err
	})

	// 6. ReviewPlan (before policy revision changes)
	plan := board.ReviewPlan{
		Schema:         1,
		Sealed:         true,
		PlanID:         "idem-plan",
		Author:         "codex",
		Basis:          "idempotency fixture",
		CWD:            "project:" + info.ID,
		ReportLanguage: "en",
		TaskIDs:        []string{moved.TaskID},
		Batches: []board.ReviewPlanBatch{{
			BatchID:      "idem-batch",
			TaskIDs:      []string{moved.TaskID},
			Base:         "N/A",
			TargetCommit: "N/A",
			Requirements: map[string]string{"PMQA": "N/A: test", "Security": "N/A: repo policy"},
		}},
	}
	assertReplaySilent("ReviewPlan", func() error {
		_, err := p.ReviewPlan(ctx, "idem-review-plan", plan, &proof)
		return err
	})

	// 7. Policy
	pol, err := p.Policy(ctx)
	if err != nil {
		t.Fatal(err)
	}
	assertReplaySilent("PutPolicy", func() error {
		_, err := p.PutPolicy(ctx, "idem-policy", api.PolicyWrite{
			ExpectedRevision: pol.Revision,
			Values:           policyValues("main-develop"),
			Submitter:        "alice",
		})
		return err
	})
}

func TestSilentWriteRoutesEmitZeroEvents(t *testing.T) {
	var clock indexTestClock
	clock.seconds.Store(time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC).Unix())
	s, h := openTest(t, t.TempDir(), clock.now)
	defer func() { h.Close(); _ = s.Close() }()
	c, err := client.New(h.URL, "host-silent")
	if err != nil {
		t.Fatal(err)
	}
	info, err := c.Register(t.Context(), "silent-proj", "https://example.invalid/silent.git")
	if err != nil {
		t.Fatal(err)
	}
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

	// Create and claim a task + group.
	card, err := p.NewTask(ctx, "s-new", api.NewTask{Type: "feature", Slug: "silent", Title: "Silent task"})
	if err != nil {
		t.Fatal(err)
	}
	text := strings.ReplaceAll(card.Text, "<FILL_IN>", "filled")
	text = strings.Replace(text, "- SIZE: small\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: small\n- DIFFICULTY: standard\n- RISK: low\n- SCALE: S\n", 1)
	text = strings.Replace(text, "## DISCUSSION\n", "## DISCUSSION\n\nSELF_REVIEW: PASS\n\nCARD_REVIEW: PASS\n", 1)
	card, err = p.PutDocument(ctx, "s-fill", card.TaskID, api.Document{Path: "spec.md", Text: text, ExpectedRevision: card.Revision}, nil)
	if err != nil {
		t.Fatal(err)
	}
	card, err = p.Move(ctx, "s-todo", card.TaskID, api.Move{State: "todo", ExpectedRevision: &card.Revision}, nil)
	if err != nil {
		t.Fatal(err)
	}
	grant, err := p.Claim(ctx, "s-claim", card.TaskID, api.ClaimRequest{
		BranchMode: "main-develop", ClientID: "host-silent", ExecutionID: "exec-silent", Owner: "codex",
	})
	if err != nil {
		t.Fatal(err)
	}
	proof := client.Claim{Token: grant.Token, Generation: grant.Claim.Generation}

	// 1. Task renew
	assertZeroEvents("task renew", func() error {
		_, err := p.Renew(ctx, card.TaskID, proof)
		return err
	})

	// 2. Unchanged task observation (first emits, identical repeat is silent)
	obs := api.AgentObservation{Status: "alive", RuntimeState: "running", Reason: "ok", ObservedAt: clock.now()}
	if _, err := p.ObserveAgent(ctx, "obs-1", card.TaskID, obs, proof); err != nil {
		t.Fatal(err)
	}
	assertZeroEvents("unchanged task observation", func() error {
		_, err := p.ObserveAgent(ctx, "obs-2", card.TaskID, obs, proof)
		return err
	})

	// 3. Group renew & unchanged group observation
	const groupID = "20261215-silent-group"
	gCard, err := p.NewTask(ctx, "g-member-new", api.NewTask{Type: "feature", Slug: "g-member", Title: "Group member"})
	if err != nil {
		t.Fatal(err)
	}
	gText := strings.Replace(gCard.Text, "- TASK_GROUP:\n", "- TASK_GROUP: "+groupID+"\n", 1)
	gCard, err = p.PutDocument(ctx, "g-member-set", gCard.TaskID, api.Document{Path: "spec.md", Text: gText, ExpectedRevision: gCard.Revision}, nil)
	if err != nil {
		t.Fatal(err)
	}
	gGrant, err := p.ClaimGroup(ctx, "g-claim", groupID, api.GroupClaim{
		ExecutionID: "coord-silent",
		BranchMode:  "main-develop",
		Request: board.CoordinatorClaim{
			GroupID: groupID,
			Owner:   "coordinator",
			Token:   "coord-tok-silent",
			Basis:   "silent-fixture",
			Members: []string{gCard.TaskID},
		},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	gProof := client.Claim{Token: gGrant.Token, Generation: gGrant.Claim.Generation}
	assertZeroEvents("group renew", func() error {
		_, err := p.RenewGroup(ctx, groupID, gProof)
		return err
	})
	if _, err := p.ObserveGroup(ctx, "g-obs-1", groupID, obs, gProof); err != nil {
		t.Fatal(err)
	}
	assertZeroEvents("unchanged group observation", func() error {
		_, err := p.ObserveGroup(ctx, "g-obs-2", groupID, obs, gProof)
		return err
	})

	// 4. Steady host heartbeat (first online emits, subsequent heartbeat is silent)
	hb := api.HostHeartbeat{
		ClientID: "host-silent", Name: "silent-box", WorkerID: "worker-silent", Version: "v2.0.0-test",
		Accepting: true, OrderProtocol: api.StartOrderProtocol,
		Projects: []api.HostProject{{Project: info.Name}},
	}
	if _, err := c.Heartbeat(ctx, hb, 0); err != nil {
		t.Fatal(err)
	}
	assertZeroEvents("steady host heartbeat", func() error {
		_, err := c.Heartbeat(ctx, hb, 0)
		return err
	})

	// 5. Same-target no-op binding
	assertZeroEvents("no-op rebind", func() error {
		_, err := p.Rebind(ctx, "noop-rebind", api.ProjectBindingUpdate{
			ExpectedRemote: "https://example.invalid/silent.git",
			Remote:         "https://example.invalid/silent.git",
		})
		return err
	})

	// 6. 0-record residuals/accept
	assertZeroEvents("0-record residuals accept", func() error {
		_, err := p.AcceptResidualProposals(ctx, "accept-empty", api.ResidualAuthorHuman, api.ResidualAcceptRequest{
			RecordedBy: "alice",
		})
		return err
	})

	// 7. Re-imported issue (reuse path)
	repo := issue.Repository{Host: "github.com", Owner: "test", Name: "silent", URL: "https://github.com/test/silent"}
	snap, err := issue.BuildImportSnapshot(issue.IssueSnapshot{
		Repository: repo, Number: 9, Title: "Silent issue",
		URL: "https://github.com/test/silent/issues/9", State: "open",
		CreatedAt: clock.now(), UpdatedAt: clock.now(), FetchedAt: clock.now(),
	})
	if err != nil {
		t.Fatal(err)
	}
	enc, err := issue.MarshalImportSnapshot(snap)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.ImportIssue(ctx, "iss-1", api.IssueImport{Snapshot: enc, Language: "en"}); err != nil {
		t.Fatal(err)
	}
	assertZeroEvents("reused issue import", func() error {
		_, err := p.ImportIssue(ctx, "iss-2", api.IssueImport{Snapshot: enc, Language: "en"})
		return err
	})

	// 8. Admin server/gc
	assertZeroEvents("server gc", func() error {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, h.URL+"/api/v1/server/gc", bytes.NewReader([]byte(`{"dry_run":true,"older_than":"24h","log_keep":1048576}`)))
		if err != nil {
			return err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set(api.HeaderProtocol, "11")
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
	const attributedCaller = "verified-alice"
	s, err := Open(Options{
		DataDir: t.TempDir(),
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
		Hooks: Hooks{
			Attribution: func(context.Context) (string, bool) {
				return attributedCaller, true
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	h := httptest.NewServer(s.Handler())
	defer func() { h.Close(); _ = s.Close() }()

	post := func(path string, body string, headers map[string]string) (*http.Response, []byte) {
		t.Helper()
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, h.URL+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set(api.HeaderProtocol, "11")
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil {
			t.Fatal(err)
		}
		return resp, raw
	}

	// Register project with default origin.
	resp, raw := post("/api/v1/projects", `{"name":"prov-proj"}`, nil)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("register = %d %s", resp.StatusCode, raw)
	}
	var proj api.Project
	if err := json.Unmarshal(raw, &proj); err != nil {
		t.Fatal(err)
	}
	tasksPath := "/api/v1/projects/" + proj.ID + "/tasks"

	// 1. Invalid Kander-Event-Source -> 400 invalid_request.
	for _, badSource := range []string{"bad source!", "../escape", "has/slash"} {
		r, b := post(tasksPath, `{"type":"feature","slug":"bad-src","title":"Bad"}`, map[string]string{
			api.HeaderEventSource: badSource,
		})
		var apiErr api.Error
		if r.StatusCode != http.StatusBadRequest || json.Unmarshal(b, &apiErr) != nil || apiErr.Code != api.CodeInvalidRequest {
			t.Fatalf("source %q = %d %s, want 400 invalid_request", badSource, r.StatusCode, b)
		}
	}

	// 2. Invalid Kander-Event-Hop -> 400 invalid_request.
	for _, badHop := range []string{"-1", "01", "abc", "+2"} {
		r, b := post(tasksPath, `{"type":"feature","slug":"bad-hop","title":"Bad"}`, map[string]string{
			api.HeaderEventHop: badHop,
		})
		var apiErr api.Error
		if r.StatusCode != http.StatusBadRequest || json.Unmarshal(b, &apiErr) != nil || apiErr.Code != api.CodeInvalidRequest {
			t.Fatalf("hop %q = %d %s, want 400 invalid_request", badHop, r.StatusCode, b)
		}
	}

	// 3. Hop = 17 -> 400 event_hop_limit with zero board mutation and zero event.
	seqBefore := countEventRows(t, s)
	r17, b17 := post(tasksPath, `{"type":"feature","slug":"hop17","title":"Hop 17"}`, map[string]string{
		api.HeaderEventSource: "webhook-loop",
		api.HeaderEventHop:    "17",
	})
	var hopErr api.Error
	if r17.StatusCode != http.StatusBadRequest || json.Unmarshal(b17, &hopErr) != nil || hopErr.Code != api.CodeEventHopLimit {
		t.Fatalf("hop=17 = %d %s, want 400 %s", r17.StatusCode, b17, api.CodeEventHopLimit)
	}
	if countEventRows(t, s) != seqBefore {
		t.Fatal("hop=17 mutated events.sqlite")
	}

	// 4. Hop = 16 allowed, records source/hop AND Hooks.Attribution overrides Submitter in Actor.
	cursor := mustHeadCursor(t, s.events)
	r16, b16 := post(tasksPath, `{"type":"feature","slug":"hop16","title":"Hop 16","submitter":"spoofed-bob"}`, map[string]string{
		api.HeaderIdempotencyKey: "hop16-create-key",
		api.HeaderEventSource:    "automation-bot",
		api.HeaderEventHop:       "16",
	})
	if r16.StatusCode != http.StatusCreated {
		t.Fatalf("hop=16 = %d %s, want 201", r16.StatusCode, b16)
	}
	var created api.Task
	if err := json.Unmarshal(b16, &created); err != nil {
		t.Fatal(err)
	}
	page := mustReadEvents(t, s.events, proj.ID, cursor, 0)
	if len(page.Events) != 1 {
		t.Fatalf("expected 1 event for hop=16, got %+v", page.Events)
	}
	ev := page.Events[0]
	if ev.Source != "automation-bot" || ev.Hop != 16 || ev.Actor != attributedCaller {
		t.Fatalf("provenance/actor mismatch: source=%q hop=%d actor=%q (want automation-bot/16/%s)", ev.Source, ev.Hop, ev.Actor, attributedCaller)
	}

	// 5. Hooks.Attribution also overrides RecordedBy on decision routes.
	cursor = mustHeadCursor(t, s.events)
	decResp, decBody := post("/api/v1/projects/"+proj.ID+"/tasks/"+created.TaskID+"/decisions/human",
		`{"question":"Approve?","options":[{"key":"A","label":"Yes"},{"key":"B","label":"No"}],"answer":"A","recorded_by":"spoofed-charlie","channel":"cli"}`,
		map[string]string{api.HeaderIdempotencyKey: "hop16-decision-key"})
	if decResp.StatusCode != http.StatusCreated {
		t.Fatalf("decision = %d %s", decResp.StatusCode, decBody)
	}
	decPage := mustReadEvents(t, s.events, proj.ID, cursor, 0)
	if len(decPage.Events) != 1 || decPage.Events[0].Actor != attributedCaller {
		t.Fatalf("decision actor was spoofed: %+v", decPage.Events)
	}

	// 6. Read-only POST queries, resolution-facts, and admin routes are NOT gated by hop header.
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
		if json.Unmarshal(body, &apiErr) == nil && apiErr.Code == api.CodeEventHopLimit {
			t.Fatalf("non-mutating/admin route %s was wrongly gated by hop limit: %d %s", tc.name, resp.StatusCode, body)
		}
	}
}

func TestLargeGroupReviewEventTruncatesMemberIDsAt64(t *testing.T) {
	ids := make([]string, 70)
	for i := range 70 {
		ids[i] = fmt.Sprintf("20261215-member-%03d-task", 70-i) // intentionally unsorted
	}
	info := api.Project{ID: "p-large", Name: "large"}
	ev, err := newReviewPlanUpdatedEvent(info, "plan", "plan-70", "batch-70", true, "20261215-big-group", ids, 0, defaultAPIOrigin, "coordinator", time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if ev.Kind != api.EventTaskChanged || ev.Type != api.EventTypeReviewPlanUpdated || ev.GroupID != "20261215-big-group" || ev.TaskID != "" {
		t.Fatalf("unexpected envelope: %+v", ev)
	}
	if len(ev.Data) > api.MaxEventDataBytes {
		t.Fatalf("event data size %d exceeds %d", len(ev.Data), api.MaxEventDataBytes)
	}
	var payload struct {
		MemberCount        int      `json:"member_count"`
		MemberIDs          []string `json:"member_ids"`
		MemberIDsTruncated bool     `json:"member_ids_truncated"`
	}
	if err := json.Unmarshal(ev.Data, &payload); err != nil {
		t.Fatal(err)
	}
	if payload.MemberCount != 70 || len(payload.MemberIDs) != api.MaxEventMemberIDs || !payload.MemberIDsTruncated {
		t.Fatalf("unexpected group aggregation payload: %+v", payload)
	}
	if !slices.IsSorted(payload.MemberIDs) || payload.MemberIDs[0] != "20261215-member-001-task" || payload.MemberIDs[63] != "20261215-member-064-task" {
		t.Fatalf("member_ids not sorted/truncated properly: first=%q last=%q", payload.MemberIDs[0], payload.MemberIDs[len(payload.MemberIDs)-1])
	}
}

func TestHostOnlineOfflineTransitionsAndLateFirstBindingEvent(t *testing.T) {
	var clock indexTestClock
	clock.seconds.Store(time.Date(2026, 12, 15, 15, 0, 0, 0, time.UTC).Unix())
	s, h := openTest(t, t.TempDir(), clock.now)
	defer func() { h.Close(); _ = s.Close() }()
	c, err := client.New(h.URL, "host-life")
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()

	// 1. Register unbound project -> project.registered.
	cursor := mustHeadCursor(t, s.events)
	info, err := c.Register(ctx, "late-bind", "")
	if err != nil {
		t.Fatal(err)
	}
	page := mustReadEvents(t, s.events, info.ID, cursor, 0)
	if len(page.Events) != 1 || page.Events[0].Type != api.EventTypeProjectRegistered {
		t.Fatalf("register events = %+v, want 1 project.registered", page.Events)
	}

	// 2. Late first-binding via POST /api/v1/projects -> project.rebound.
	cursor = mustHeadCursor(t, s.events)
	bound, err := c.Register(ctx, "late-bind", "https://example.invalid/late-bind.git")
	if err != nil || bound.Remote != "https://example.invalid/late-bind.git" {
		t.Fatalf("late first bind: %+v %v", bound, err)
	}
	page = mustReadEvents(t, s.events, info.ID, cursor, 0)
	if len(page.Events) != 1 || page.Events[0].Type != api.EventTypeProjectRebound {
		t.Fatalf("late first-binding events = %+v, want 1 project.rebound", page.Events)
	}
	var bindData map[string]any
	if err := json.Unmarshal(page.Events[0].Data, &bindData); err != nil {
		t.Fatal(err)
	}
	if bindData["prev_remote"] != "" || bindData["remote"] != "https://example.invalid/late-bind.git" || bindData["prev_kind"] != "none" || bindData["kind"] != "origin" {
		t.Fatalf("unexpected late first-binding data: %v", bindData)
	}

	// 3. Host online -> steady (silent) -> sweepStartOrders offline -> online again.
	cursor = mustHeadCursor(t, s.events)
	hb := api.HostHeartbeat{
		ClientID: "host-life", Name: "life-box", WorkerID: "worker-life", Version: "v2.0.0-test",
		Accepting: true, OrderProtocol: api.StartOrderProtocol,
		Projects: []api.HostProject{{Project: info.Name}},
	}
	if _, err := c.Heartbeat(ctx, hb, 0); err != nil {
		t.Fatal(err)
	}
	onlinePage, err := s.events.store.ReadPage(ctx, eventstore.ReadPageRequest{Cursor: cursor})
	if err != nil || len(onlinePage.Events) != 1 || onlinePage.Events[0].Type != api.EventTypeHostOnline || onlinePage.Events[0].SubjectID != "host-life" {
		t.Fatalf("host online events = %+v, err=%v", onlinePage, err)
	}

	// Steady heartbeat within online window emits 0 events.
	cursor = onlinePage.Cursor
	clock.seconds.Add(5)
	if _, err := c.Heartbeat(ctx, hb, 0); err != nil {
		t.Fatal(err)
	}
	if steady, err := s.events.store.ReadPage(ctx, eventstore.ReadPageRequest{Cursor: cursor}); err != nil || len(steady.Events) != 0 {
		t.Fatalf("steady heartbeat emitted events: %+v, err=%v", steady, err)
	}

	// Advance clock past online window and run sweepStartOrders -> host.offline (reason: expired).
	clock.seconds.Add(int64(api.HostOnlineWindow/time.Second) + 10)
	s.sweepStartOrders()
	offlinePage, err := s.events.store.ReadPage(ctx, eventstore.ReadPageRequest{Cursor: cursor})
	if err != nil || len(offlinePage.Events) != 1 || offlinePage.Events[0].Type != api.EventTypeHostOffline || offlinePage.Events[0].Source != "server" {
		t.Fatalf("host offline events = %+v, err=%v", offlinePage, err)
	}
	var offData map[string]string
	if err := json.Unmarshal(offlinePage.Events[0].Data, &offData); err != nil || offData["reason"] != "expired" {
		t.Fatalf("host offline data = %s (err=%v), want reason=expired", offlinePage.Events[0].Data, err)
	}

	// Second sweep while already offline emits 0 events.
	cursor = offlinePage.Cursor
	s.sweepStartOrders()
	if again, err := s.events.store.ReadPage(ctx, eventstore.ReadPageRequest{Cursor: cursor}); err != nil || len(again.Events) != 0 {
		t.Fatalf("repeated offline sweep emitted duplicate events: %+v, err=%v", again, err)
	}

	// Returning heartbeat emits host.online again.
	if _, err := c.Heartbeat(ctx, hb, 0); err != nil {
		t.Fatal(err)
	}
	backPage, err := s.events.store.ReadPage(ctx, eventstore.ReadPageRequest{Cursor: cursor})
	if err != nil || len(backPage.Events) != 1 || backPage.Events[0].Type != api.EventTypeHostOnline {
		t.Fatalf("returning host online events = %+v, err=%v", backPage, err)
	}
}

func TestEventStoreFailFastAndServerCloseSubscriberRace(t *testing.T) {
	t.Run("corrupt sqlite fails fast on Open", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "events.sqlite"), []byte("not-a-valid-sqlite-database"), 0o600); err != nil {
			t.Fatal(err)
		}
		if s, err := Open(Options{DataDir: dir, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}); err == nil {
			_ = s.Close()
			t.Fatal("Open succeeded on corrupt events.sqlite")
		}
	})

	t.Run("unsupported higher schema version fails fast on Open", func(t *testing.T) {
		dir := t.TempDir()
		s, err := Open(Options{DataDir: dir, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
		if err != nil {
			t.Fatal(err)
		}
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		db, err := sql.Open("sqlite", filepath.Join(dir, "events.sqlite"))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec("UPDATE event_meta SET schema_version = 99 WHERE id = 1"); err != nil {
			_ = db.Close()
			t.Fatal(err)
		}
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
		if s2, err := Open(Options{DataDir: dir, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}); err == nil {
			_ = s2.Close()
			t.Fatal("Open succeeded on unsupported higher schema version")
		}
	})

	t.Run("concurrent subscribe cancel publish and Server.Close under race", func(t *testing.T) {
		s, h := openTest(t, t.TempDir(), nil)
		defer h.Close()
		c, err := client.New(h.URL, "host-race")
		if err != nil {
			t.Fatal(err)
		}
		info, err := c.Register(t.Context(), "race-proj", "")
		if err != nil {
			t.Fatal(err)
		}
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
			if err != nil {
				t.Fatal(err)
			}
			channels[i] = ch
			wg.Go(func() {
				for range ch {
				}
			})
		}

		// Interleave concurrent writes, half subscriber cancellations, and Server.Close.
		var writers sync.WaitGroup
		for i := range 8 {
			idx := i
			writers.Go(func() {
				_, _ = s.events.appendBatch(context.Background(), []eventstore.Record{{
					OutboxID: fmt.Sprintf("race-write-%d", idx),
					Event: api.Event{
						Kind:      api.EventTaskChanged,
						Type:      api.EventTypeTaskDocumentUpdated,
						ProjectID: info.ID,
					},
				}})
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
		if err := <-closeDone; err != nil {
			t.Fatalf("Server.Close returned error: %v", err)
		}
		wg.Wait()
	})
}
