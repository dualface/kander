package server

import (
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"sync"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/statemachine/projectrename"
	"github.com/dualface/kander/v2/internal/testassert"
)

type observedRenameStep struct {
	before projectrename.State
	event  projectrename.Event
	after  projectrename.State
	ok     bool
}

func attachRenameObserver(srv *Server) (*[]observedRenameStep, *sync.Mutex) {
	var mu sync.Mutex
	var steps []observedRenameStep
	srv.renameObserver = func(before projectrename.State, ev projectrename.Event, after projectrename.State, ok bool) {
		mu.Lock()
		defer mu.Unlock()
		steps = append(steps, observedRenameStep{before: before, event: ev, after: after, ok: ok})
	}
	return &steps, &mu
}

func hasObservedRenameStep(steps []observedRenameStep, match func(observedRenameStep) bool) bool {
	for _, s := range steps {
		if match(s) {
			return true
		}
	}
	return false
}

func TestRenameKernelRefinementAndRecovery(t *testing.T) {
	t.Parallel()

	t.Run("all four blocker categories and scan boundary", func(t *testing.T) {
		f := newPolicyFixture(t, Hooks{})
		p := f.policyProject()
		req := api.ProjectRename{ExpectedName: "golf", NewName: "golf-v2"}

		for _, tc := range []struct {
			name     string
			blockers BindingBlockers
		}{
			{"cards", BindingBlockers{Cards: []string{"t-1"}}},
			{"integrations", BindingBlockers{Integrations: []string{"i-1"}}},
			{"start_orders", BindingBlockers{StartOrders: []string{"so-1"}}},
			{"schedules", BindingBlockers{Schedules: []string{"sa-1"}}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				err := p.decideRenameCheck(req, false, tc.blockers, nil)
				requireAPICode(t, err, api.CodeBindingBusy, http.StatusConflict)
			})
		}

		incomplete := &bindingScanError{problem: board.Problem{Message: "broken unrelated card"}}
		if err := p.decideRenameCheck(req, false, BindingBlockers{}, incomplete); !errors.Is(err, incomplete) {
			t.Fatalf("incomplete err = %v, want %v", err, incomplete)
		}
		fatalErr := errors.New("store read failure")
		if err := p.decideRenameCheck(req, false, BindingBlockers{}, fatalErr); !errors.Is(err, fatalErr) {
			t.Fatalf("fatal err = %v, want %v", err, fatalErr)
		}
	})

	t.Run("writeRegistry rollback, broken latch recovery, and applied replay", func(t *testing.T) {
		f := newPolicyFixture(t, Hooks{})
		steps, mu := attachRenameObserver(f.srv)

		noop, err := f.project.Rename(t.Context(), "k-noop", api.ProjectRename{ExpectedName: "golf", NewName: "golf"})
		testassert.NoErr(t, err)
		testassert.Eq(t, noop.Name, "golf")
		testassert.Eq(t, f.srv.renameRevisions[f.info.ID], uint64(0))
		mu.Lock()
		testassert.True(t, hasObservedRenameStep(*steps, func(s observedRenameStep) bool {
			_, ok := s.event.(projectrename.RenameNoop)
			return ok && s.ok
		}), "expected RenameNoop step")
		*steps = nil
		mu.Unlock()

		f.srv.registryFault = func() error { return errors.New("injected registry failure") }
		_, err = f.project.Rename(t.Context(), "k-rollback", api.ProjectRename{ExpectedName: "golf", NewName: "golf-rb"})
		testassert.Err(t, err)
		f.srv.registryFault = nil
		testassert.Eq(t, f.policyProject().info.Name, "golf")
		testassert.Eq(t, f.policyProject().currentName(), "golf")
		testassert.Eq(t, f.srv.renameRevisions[f.info.ID], uint64(0))
		testassert.False(t, f.policyProject().renameBroken)
		mu.Lock()
		testassert.True(t, hasObservedRenameStep(*steps, func(s observedRenameStep) bool {
			_, ok := s.event.(projectrename.RenameVoid)
			return ok && s.ok && s.after.Attempt == projectrename.AttemptStatusVoided
		}), "expected RenameVoid step")
		*steps = nil
		mu.Unlock()

		f.srv.registryFault = func() error { return errors.New("injected registry failure") }
		brokenProj := f.policyProject()
		brokenProj.renameFaultHook = func(stage string) {
			if stage == "event-staged" {
				_ = brokenProj.store.Close()
			}
		}
		_, err = f.project.Rename(t.Context(), "k-broken", api.ProjectRename{ExpectedName: "golf", NewName: "golf-v2"})
		testassert.Err(t, err)
		f.srv.registryFault = nil
		brokenProj.renameFaultHook = nil
		testassert.True(t, brokenProj.renameBroken, "expected renameBroken latch after RenameVoidFailed")

		_, err = f.project.Rename(t.Context(), "k-while-broken", api.ProjectRename{ExpectedName: "wrong", NewName: "golf-v3"})
		requireAPICode(t, err, api.CodeNotReady, http.StatusServiceUnavailable)

		restartFixtureByID(t, f, f.info.ID)

		histBefore, err := f.project.EventsHistory(t.Context(), api.EventHistoryOptions{
			Types: []string{api.EventTypeProjectRenamed},
		})
		testassert.NoErr(t, err)
		testassert.Eq(t, len(histBefore.Events), 0, "ghost project.renamed event emitted after voided attempt")

		f.policyProject().renameFaultHook = func(stage string) {
			if stage == "registry-replaced" {
				panic("crash after registry replacement")
			}
		}
		_, err = f.project.Rename(t.Context(), "k-broken", api.ProjectRename{ExpectedName: "golf", NewName: "golf-v2"})
		testassert.Err(t, err)

		restartFixtureByID(t, f, f.info.ID)
		steps, mu = attachRenameObserver(f.srv)
		testassert.Eq(t, f.srv.renameRevisions[f.info.ID], uint64(1))

		histAfter, err := f.project.EventsHistory(t.Context(), api.EventHistoryOptions{
			Types: []string{api.EventTypeProjectRenamed},
		})
		testassert.NoErr(t, err)
		testassert.Eq(t, len(histAfter.Events), 1, "committed project.renamed event should drain on restart")

		_, err = f.project.Rename(t.Context(), "k-broken", api.ProjectRename{ExpectedName: "golf", NewName: "golf-different"})
		requireAPICode(t, err, api.CodeIdempotencyMismatch, http.StatusUnprocessableEntity)

		replayed, err := f.project.Rename(t.Context(), "k-broken", api.ProjectRename{ExpectedName: "golf", NewName: "golf-v2"})
		testassert.NoErr(t, err)
		testassert.Eq(t, replayed.Name, "golf-v2")
		testassert.Eq(t, f.srv.renameRevisions[f.info.ID], uint64(1))
		mu.Lock()
		testassert.True(t, hasObservedRenameStep(*steps, func(s observedRenameStep) bool {
			ev, ok := s.event.(projectrename.CheckApplied)
			return ok && s.ok && ev.ReceiptMatch
		}), "expected accepted CheckApplied step")
		mu.Unlock()
	})

	t.Run("crash after event-staged before writeRegistry emits no ghost event", func(t *testing.T) {
		f := newPolicyFixture(t, Hooks{})
		f.policyProject().renameFaultHook = func(stage string) {
			if stage == "event-staged" {
				panic("crash before writeRegistry")
			}
		}
		_, err := f.project.Rename(t.Context(), "k-crash-before-reg", api.ProjectRename{ExpectedName: "golf", NewName: "golf-ghost"})
		testassert.Err(t, err)

		restartFixtureByID(t, f, f.info.ID)
		info, err := f.project.Info(t.Context())
		testassert.NoErr(t, err)
		testassert.Eq(t, info.Name, "golf")
		testassert.Eq(t, f.srv.renameRevisions[f.info.ID], uint64(0))

		hist, err := f.project.EventsHistory(t.Context(), api.EventHistoryOptions{
			Types: []string{api.EventTypeProjectRenamed},
		})
		testassert.NoErr(t, err)
		testassert.Eq(t, len(hist.Events), 0, "ghost project.renamed event emitted after crash before writeRegistry")

		records, err := f.policyProject().readRenameAudit()
		testassert.NoErr(t, err)
		testassert.Eq(t, len(records), 2, "expected attempt row + startup void row")
		testassert.Eq(t, records[1].Void, records[0].Attempt)
	})
}

func TestRenameRecordsValidEnforcement(t *testing.T) {
	t.Parallel()

	t.Run("validateRenameRecords catches corrupt logs", func(t *testing.T) {
		okLog := []renameAudit{
			{Attempt: "a1", Revision: 1, Receipt: "r1"},
			{Void: "a1"},
			{Attempt: "a2", Revision: 1, Receipt: "r1"},
			{Attempt: "a3", Revision: 2, Receipt: "r2"},
		}
		testassert.NoErr(t, validateRenameRecords(2, okLog))

		testassert.Err(t, validateRenameRecords(1, []renameAudit{
			{Attempt: "a1", Revision: 1, Receipt: "r1"},
			{Attempt: "a1", Revision: 2, Receipt: "r2"},
		}), "duplicate attempt must be rejected")

		testassert.Err(t, validateRenameRecords(2, []renameAudit{
			{Attempt: "a1", Revision: 1, Receipt: "r-dup"},
			{Attempt: "a2", Revision: 2, Receipt: "r-dup"},
		}), "duplicate applied receipt must be rejected")

		testassert.Err(t, validateRenameRecords(2, []renameAudit{
			{Attempt: "a1", Revision: 2, Receipt: "r2"},
		}), "missing historical revision must be rejected")
	})

	t.Run("corrupt audit refuses project open and append without voiding", func(t *testing.T) {
		f := newPolicyFixture(t, Hooks{})
		_, err := f.project.Rename(t.Context(), "k-valid-1", api.ProjectRename{ExpectedName: "golf", NewName: "golf-v2"})
		testassert.NoErr(t, err)

		records, err := f.policyProject().readRenameAudit()
		testassert.NoErr(t, err)
		testassert.Eq(t, len(records), 1)
		dup := records[0]
		dup.Revision = 2
		testassert.NoErr(t, f.policyProject().appendRenameAudit(dup))

		p := f.policyProject()
		p.server.mu.Lock()
		directOut := p.writeRename(receiptScope{key: "k-valid-1"}, "golf-v2", "golf-v3", "policy-client")
		p.server.mu.Unlock()
		requireAPICode(t, directOut.err, api.CodeEvidenceIncomplete, http.StatusUnprocessableEntity)

		testassert.Err(t, p.openRenameAudit(), "openRenameAudit must refuse duplicate attempt")
		afterRecords, err := p.readRenameAudit()
		testassert.NoErr(t, err)
		testassert.Eq(t, len(afterRecords), 2, "corrupt log must not append void rows")
	})

	t.Run("writeRename refuses already-applied receipt", func(t *testing.T) {
		f := newPolicyFixture(t, Hooks{})
		_, err := f.project.Rename(t.Context(), "k-once", api.ProjectRename{ExpectedName: "golf", NewName: "golf-v2"})
		testassert.NoErr(t, err)

		p := f.policyProject()
		p.server.mu.Lock()
		out := p.writeRename(receiptScope{key: "k-once"}, "golf-v2", "golf-v3", "policy-client")
		p.server.mu.Unlock()
		requireAPICode(t, out.err, api.CodeEvidenceIncomplete, http.StatusUnprocessableEntity)
	})
}

func TestRenameUint64CeilingAndSQLiteHighRevision(t *testing.T) {
	t.Parallel()
	f := newPolicyFixture(t, Hooks{})
	p := f.policyProject()

	const highRev uint64 = (uint64(1) << 63) + 5
	for _, rev := range []uint64{highRev, math.MaxUint64} {
		payload, err := json.Marshal(renameAudit{Attempt: "hi", Revision: rev, Receipt: "rcpt"})
		testassert.NoErr(t, err)
		testassert.NoErr(t, p.writeTx(t.Context(), func(tx *board.Tx) error {
			_, err := tx.AppendRenameAudit(board.StoredRenameAudit{
				Attempt: "hi", Revision: rev, Payload: payload,
			})
			return err
		}))
	}
	var stored []board.StoredRenameAudit
	testassert.NoErr(t, p.readTx(t.Context(), func(r *board.ReadTx) error {
		var err error
		stored, err = r.ListRenameAudit()
		return err
	}))
	testassert.Eq(t, len(stored), 2)
	testassert.Eq(t, stored[0].Revision, highRev)
	testassert.Eq(t, stored[1].Revision, uint64(math.MaxUint64))

	steps, mu := attachRenameObserver(f.srv)
	p.server.mu.Lock()
	p.server.renameRevisions[p.info.ID] = math.MaxUint64
	p.renameRevision = math.MaxUint64

	testassert.NoErr(t, p.decideRenameNoop(api.ProjectRename{ExpectedName: "golf", NewName: "golf"}))
	testassert.NoErr(t, p.decideRenameCheck(api.ProjectRename{ExpectedName: "golf", NewName: "golf"}, false, BindingBlockers{Cards: []string{"t-1"}}, nil))

	ceilErr := p.decideRenameCheck(api.ProjectRename{ExpectedName: "golf", NewName: "golf-v2"}, false, BindingBlockers{}, nil)
	requireAPICode(t, ceilErr, api.CodeRevisionConflict, http.StatusConflict)

	blockerErr := p.decideRenameCheck(api.ProjectRename{ExpectedName: "golf", NewName: "golf-v2"}, false, BindingBlockers{Schedules: []string{"sa-1"}}, nil)
	requireAPICode(t, blockerErr, api.CodeBindingBusy, http.StatusConflict)

	directOut := p.writeRename(receiptScope{key: "k-ceil-direct"}, "golf", "golf-v2", "policy-client")
	requireAPICode(t, directOut.err, api.CodeRevisionConflict, http.StatusConflict)
	p.server.mu.Unlock()

	mu.Lock()
	testassert.True(t, hasObservedRenameStep(*steps, func(s observedRenameStep) bool {
		ev, ok := s.event.(projectrename.RenameCheck)
		return ok && !s.ok && !ev.Room
	}), "expected refused RenameCheck with Room=false")
	testassert.True(t, hasObservedRenameStep(*steps, func(s observedRenameStep) bool {
		ev, ok := s.event.(projectrename.RenameBegin)
		return ok && !s.ok && !ev.Room
	}), "expected refused RenameBegin with Room=false")
	mu.Unlock()
}
