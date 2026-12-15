package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
)

func setStageFault(s *Server, fail bool) {
	if !fail {
		s.publicationFault = nil
		return
	}
	s.publicationFault = func(stage string) error {
		if stage == "pending-control-stage" || stage == "outbox-stage" {
			return errors.New("injected staging failure")
		}
		return nil
	}
}

func countPendingControlInDB(t *testing.T, dbPath string) int {
	t.Helper()
	st, err := board.OpenStore(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	var n int
	if err := st.Read(t.Context(), func(r *board.ReadTx) error {
		rows, err := r.ListPendingControlEvents()
		n = len(rows)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestPMQA002ControlEventStagingFailureAbortsCommit(t *testing.T) {
	t.Run("policy staging failure aborts commit and voids audit attempt", func(t *testing.T) {
		f := newPolicyFixture(t, Hooks{})
		cursor := mustHeadCursor(t, f.srv.events)
		setStageFault(f.srv, true)

		if _, err := f.put("pol-stage-fail", 0, policyValues("main-only")); err == nil {
			t.Fatal("expected policy write to fail when outbox staging fails")
		}
		if cur := f.policyProject().policyView(); cur.Revision != 0 {
			t.Fatalf("policy advanced despite staging failure: %+v", cur)
		}
		records := f.auditRecords()
		if len(records) != 2 || records[0].Void != nil || records[1].Void == nil || records[1].Void.Attempt != records[0].Attempt {
			t.Fatalf("expected appended policy attempt to be voided, got audit=%+v", records)
		}
		if page := mustReadEvents(t, f.srv.events, f.info.ID, cursor, 0); len(page.Events) != 0 {
			t.Fatalf("unexpected events emitted on staging failure: %+v", page.Events)
		}

		setStageFault(f.srv, false)
		got, err := f.put("pol-stage-ok", 0, policyValues("main-only"))
		if err != nil || got.Revision != 1 {
			t.Fatalf("policy write after unblocking failed: got=%+v err=%v", got, err)
		}
		page := mustReadEvents(t, f.srv.events, f.info.ID, cursor, 0)
		if len(page.Events) != 1 || page.Events[0].Type != api.EventTypeProjectPolicyUpdated || page.Events[0].Revision != 1 {
			t.Fatalf("expected 1 policy event rev=1 after unblocking, got %+v", page.Events)
		}
	})

	t.Run("rebind staging failure aborts commit and voids audit attempt", func(t *testing.T) {
		f := newRebindFixture(t)
		cursor := mustHeadCursor(t, f.srv.events)
		origRemote := rebindOldRemote
		setStageFault(f.srv, true)

		if _, err := f.project.Rebind(t.Context(), "bind-stage-fail", api.ProjectBindingUpdate{
			ExpectedRemote: origRemote,
			Remote:         "https://example.com/team/golf-failed.git",
		}); err == nil {
			t.Fatal("expected rebind to fail when control staging fails")
		}
		if got := f.policyProject().view().Remote; got != origRemote {
			t.Fatalf("project remote changed despite staging failure: got=%q want=%q", got, origRemote)
		}
		if rev := f.srv.bindingRevisions[f.info.ID]; rev != 0 {
			t.Fatalf("binding revision advanced despite staging failure: %d", rev)
		}
		recs := bindingRecords(t, f.policyProject())
		if len(recs) != 2 || recs[0].Void != "" || recs[1].Void != recs[0].Attempt {
			t.Fatalf("expected appended binding attempt to be voided, got %+v", recs)
		}
		if page := mustReadEvents(t, f.srv.events, f.info.ID, cursor, 0); len(page.Events) != 0 {
			t.Fatalf("unexpected events emitted on rebind staging failure: %+v", page.Events)
		}

		setStageFault(f.srv, false)
		rebound, err := f.project.Rebind(t.Context(), "bind-stage-ok", api.ProjectBindingUpdate{
			ExpectedRemote: origRemote,
			Remote:         "https://example.com/team/golf-ok.git",
		})
		if err != nil || rebound.Remote != "https://example.com/team/golf-ok.git" {
			t.Fatalf("rebind after unblocking failed: got=%+v err=%v", rebound, err)
		}
		page := mustReadEvents(t, f.srv.events, f.info.ID, cursor, 0)
		if len(page.Events) != 1 || page.Events[0].Type != api.EventTypeProjectRebound {
			t.Fatalf("expected 1 project.rebound after unblocking, got %+v", page.Events)
		}
	})

	t.Run("first-bind staging failure aborts registry commit", func(t *testing.T) {
		dir := t.TempDir()
		s, h := openTest(t, dir, nil)
		defer func() { h.Close(); _ = s.Close() }()
		c, err := client.New(h.URL, "host-a")
		if err != nil {
			t.Fatal(err)
		}
		info, err := c.Register(t.Context(), "unbound-proj", "")
		if err != nil {
			t.Fatal(err)
		}
		proj, err := s.project(info.ID)
		if err != nil {
			t.Fatal(err)
		}
		cursor := mustHeadCursor(t, s.events)
		setStageFault(s, true)

		if _, err := c.Register(t.Context(), "unbound-proj", "https://example.com/team/first-fail.git"); err == nil {
			t.Fatal("expected late first-bind to fail when control staging fails")
		}
		if got := proj.view().Remote; got != "" {
			t.Fatalf("project bound despite staging failure: %q", got)
		}
		if page := mustReadEvents(t, s.events, info.ID, cursor, 0); len(page.Events) != 0 {
			t.Fatalf("unexpected events on first-bind staging failure: %+v", page.Events)
		}

		setStageFault(s, false)
		bound, err := c.Register(t.Context(), "unbound-proj", "https://example.com/team/first-ok.git")
		if err != nil || bound.Remote != "https://example.com/team/first-ok.git" {
			t.Fatalf("first-bind after unblocking failed: got=%+v err=%v", bound, err)
		}
		page := mustReadEvents(t, s.events, info.ID, cursor, 0)
		if len(page.Events) != 1 || page.Events[0].Type != api.EventTypeProjectRebound {
			t.Fatalf("expected 1 project.rebound after unblocking, got %+v", page.Events)
		}
	})

	t.Run("register staging failure aborts registry commit and cleans server maps", func(t *testing.T) {
		dir := t.TempDir()
		s, h := openTest(t, dir, nil)
		defer func() { h.Close(); _ = s.Close() }()
		c, err := client.New(h.URL, "host-a")
		if err != nil {
			t.Fatal(err)
		}
		setStageFault(s, true)
		cursor := mustHeadCursor(t, s.events)

		if _, err := c.Register(t.Context(), "reg-fail", "https://example.com/team/reg-fail.git"); err == nil {
			t.Fatal("expected register to fail when control staging fails")
		}
		if regs, err := readRegistry(dir); err != nil || len(regs) != 0 {
			t.Fatalf("registry persisted project despite staging failure: regs=%+v err=%v", regs, err)
		}
		if _, err := s.projectByName("reg-fail"); !api.IsCode(err, api.CodeNotFound) {
			t.Fatalf("server kept failed project in memory: err=%v", err)
		}
		if page := mustReadEvents(t, s.events, "", cursor, 0); len(page.Events) != 0 {
			t.Fatalf("unexpected events on register staging failure: %+v", page.Events)
		}

		setStageFault(s, false)
		info, err := c.Register(t.Context(), "reg-fail", "https://example.com/team/reg-ok.git")
		if err != nil || info.Remote != "https://example.com/team/reg-ok.git" {
			t.Fatalf("register after unblocking failed: got=%+v err=%v", info, err)
		}
		evs := readProjectHistory(t, s, info.ID)
		if len(evs) != 1 || evs[0].Type != api.EventTypeProjectRegistered {
			t.Fatalf("expected 1 project.registered after unblocking, got %+v", evs)
		}
	})
}

func TestPMQA011AbortedRegisterIntentDiscardedOnRetryWithDifferentCaller(t *testing.T) {
	t.Run("interrupted register before writeRegistry does not shadow retry by another caller", func(t *testing.T) {
		dir := t.TempDir()
		fixedNow := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)

		s1, err := Open(Options{
			DataDir: dir,
			Version: "test",
			Now:     func() time.Time { return fixedNow },
			Hooks: Hooks{
				Attribution: func(context.Context) (string, bool) { return "alice", true },
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		s1.controlStageHook = func(kind string) {
			if kind == "register" {
				panic("simulated crash after register intent staged before writeRegistry")
			}
		}
		func() {
			defer func() { _ = recover() }()
			_, _, _ = s1.register(api.RegisterProject{
				Name:   "shared-name",
				Remote: "https://example.com/team/alice-repo.git",
			}, registerMeta{ctx: context.WithValue(context.Background(), attributionKey{}, callerAttribution{value: "alice", found: true})})
		}()
		s1.controlStageHook = nil

		if n := countPendingControlInDB(t, projectBoardPath(dir, "shared-name")); n != 1 {
			t.Fatalf("expected 1 staged register intent in sqlite before restart, got %d", n)
		}
		if regs, err := readRegistry(dir); err != nil || len(regs) != 0 {
			t.Fatalf("aborted registration should not be in projects.json: regs=%+v err=%v", regs, err)
		}
		if err := s1.Close(); err != nil {
			t.Fatal(err)
		}

		s2, err := Open(Options{
			DataDir: dir,
			Version: "test",
			Now:     func() time.Time { return fixedNow },
			Hooks: Hooks{
				Attribution: func(context.Context) (string, bool) { return "bob", true },
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		h2 := httptest.NewServer(s2.Handler())
		defer func() { h2.Close(); _ = s2.Close() }()

		c, err := client.New(h2.URL, "host-bob")
		if err != nil {
			t.Fatal(err)
		}
		info, err := c.Register(t.Context(), "shared-name", "https://example.com/team/bob-repo.git")
		if err != nil {
			t.Fatal(err)
		}
		evs := readProjectHistory(t, s2, info.ID)
		if len(evs) != 1 || evs[0].Type != api.EventTypeProjectRegistered {
			t.Fatalf("events after bob retry = %+v, want exactly 1 project.registered", evs)
		}
		if evs[0].Actor != "bob" {
			t.Fatalf("project.registered actor = %q, want bob (stale alice intent leaked)", evs[0].Actor)
		}
		var data struct {
			Remote string `json:"remote"`
		}
		if err := json.Unmarshal(evs[0].Data, &data); err != nil {
			t.Fatal(err)
		}
		if data.Remote != "https://example.com/team/bob-repo.git" {
			t.Fatalf("project.registered remote = %q, want bob-repo.git", data.Remote)
		}
		if n := countPendingControlInDB(t, projectBoardPath(dir, "shared-name")); n != 0 {
			t.Fatalf("pending control events should be empty after clean drain, got %d", n)
		}
	})

	t.Run("committed register before drain recovers on restart", func(t *testing.T) {
		dir := t.TempDir()
		s1, err := Open(Options{
			DataDir: dir,
			Version: "test",
			Hooks: Hooks{
				Attribution: func(context.Context) (string, bool) { return "carol", true },
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		s1.publicationFault = func(stage string) error {
			if stage == "outbox-before-drain" {
				return errors.New("sqlite unavailable after writeRegistry")
			}
			return nil
		}
		h1 := httptest.NewServer(s1.Handler())
		c1, err := client.New(h1.URL, "host-carol")
		if err != nil {
			t.Fatal(err)
		}
		info, err := c1.Register(t.Context(), "committed-reg", "https://example.com/team/carol.git")
		if err != nil {
			t.Fatal(err)
		}
		if evs := readProjectHistory(t, s1, info.ID); len(evs) != 0 {
			t.Fatalf("expected 0 events before restart drain, got %+v", evs)
		}
		h1.Close()
		if err := s1.Close(); err != nil {
			t.Fatal(err)
		}

		s2, h2 := openTest(t, dir, nil)
		defer func() { h2.Close(); _ = s2.Close() }()
		evs := readProjectHistory(t, s2, info.ID)
		if len(evs) != 1 || evs[0].Type != api.EventTypeProjectRegistered || evs[0].Actor != "carol" {
			t.Fatalf("recovered register events = %+v, want 1 project.registered by carol", evs)
		}
	})
}

func TestPMQA012StagedUncommittedIntentsDiscardedOnRecovery(t *testing.T) {
	t.Run("first-bind staged intent before writeRegistry is discarded on restart", func(t *testing.T) {
		dir := t.TempDir()
		s1, h1 := openTest(t, dir, nil)
		c1, err := client.New(h1.URL, "host-a")
		if err != nil {
			t.Fatal(err)
		}
		info, err := c1.Register(t.Context(), "fb-abort", "")
		if err != nil {
			t.Fatal(err)
		}
		proj1, err := s1.project(info.ID)
		if err != nil {
			t.Fatal(err)
		}
		cursor := mustHeadCursor(t, s1.events)

		s1.controlStageHook = func(kind string) {
			if kind == "first-bind" {
				panic("simulated crash after staging first-bind intent before writeRegistry")
			}
		}
		func() {
			defer func() { _ = recover() }()
			_, _, _ = s1.bindRepository(proj1, api.RegisterProject{
				Name:   "fb-abort",
				Remote: "https://example.com/team/fb-aborted.git",
			})
		}()
		s1.controlStageHook = nil

		if staged := pendingControlFiles(t, proj1); len(staged) != 1 {
			t.Fatalf("expected 1 staged first-bind intent before restart, got %v", staged)
		}
		if proj1.view().Remote != "" {
			t.Fatalf("project bound before writeRegistry: %q", proj1.view().Remote)
		}
		h1.Close()
		if err := s1.Close(); err != nil {
			t.Fatal(err)
		}

		s2, h2 := openTest(t, dir, nil)
		defer func() { h2.Close(); _ = s2.Close() }()
		proj2, err := s2.project(info.ID)
		if err != nil {
			t.Fatal(err)
		}
		if left := pendingControlFiles(t, proj2); len(left) != 0 {
			t.Fatalf("uncommitted first-bind intent not discarded on restart: %v", left)
		}
		if proj2.view().Remote != "" {
			t.Fatalf("project unexpectedly bound after restart: %q", proj2.view().Remote)
		}
		if page := mustReadEvents(t, s2.events, info.ID, cursor, 0); len(page.Events) != 0 {
			t.Fatalf("uncommitted first-bind leaked events: %+v", page.Events)
		}
	})
}
