package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/statemachine/projectbinding"
	"github.com/dualface/kander/v2/internal/testassert"
)

type observedBindingStep struct {
	before projectbinding.State
	event  projectbinding.Event
	after  projectbinding.State
	ok     bool
}

func attachBindingObserver(srv *Server) (*[]observedBindingStep, *sync.Mutex) {
	var mu sync.Mutex
	var steps []observedBindingStep
	srv.bindingObserver = func(before projectbinding.State, ev projectbinding.Event, after projectbinding.State, ok bool) {
		mu.Lock()
		defer mu.Unlock()
		steps = append(steps, observedBindingStep{before: before, event: ev, after: after, ok: ok})
	}
	return &steps, &mu
}

func hasObservedBindingStep(steps []observedBindingStep, match func(observedBindingStep) bool) bool {
	for _, s := range steps {
		if match(s) {
			return true
		}
	}
	return false
}

func TestBindingKernelRefinement(t *testing.T) {
	t.Parallel()
	originA := "https://example.invalid/team/a.git"
	originB := "https://example.invalid/team/b.git"
	localA := api.LocalRemote("host-a", strings.Repeat("a", 64))
	localB := api.LocalRemote("host-b", strings.Repeat("b", 64))

	t.Run("registration matrix, rollback, and silent rebind refusal", func(t *testing.T) {
		f := newPolicyFixture(t, Hooks{})
		steps, mu := attachBindingObserver(f.srv)

		f.srv.registryFault = func() error { return errors.New("injected registry failure") }
		testassert.Err(t, testassert.ErrOf(f.client.RegisterBinding(t.Context(), api.RegisterProject{Name: "golf", Local: localA, Mode: "local"})), "expected registry write failure")

		f.srv.registryFault = nil
		testassert.Eq(t, f.policyProject().info.Remote, "", "failed first bind left remote %q", f.policyProject().info.Remote)

		mu.Lock()
		testassert.True(t, hasObservedBindingStep(*steps, func(s observedBindingStep) bool {
			_, ok := s.event.(projectbinding.RollbackFirstBind)
			return ok && s.ok && s.after.Kind == projectbinding.BindingKindUnbound
		}), "expected RollbackFirstBind step: %+v", *steps)

		*steps = nil
		mu.Unlock()

		got, err := f.client.RegisterBinding(t.Context(), api.RegisterProject{Name: "golf", Local: localA, Mode: "local"})
		testassert.False(t, err != nil || got.Remote != localA, "first local bind = %+v %v", got, err)

		_, err = f.client.RegisterBinding(t.Context(), api.RegisterProject{Name: "golf", Local: localB})
		requireAPICode(t, err, api.CodeProjectMismatch, http.StatusConflict)
		testassert.Eq(t, f.policyProject().info.Remote, localA, "mismatched registration changed binding to %q", f.policyProject().info.Remote)

		explicit, err := f.client.RegisterBinding(t.Context(), api.RegisterProject{Name: "explicit-local", Remote: originA, Local: localA, Mode: "local"})
		testassert.False(t, err != nil || explicit.Remote != localA, "explicit local new project = %+v %v", explicit, err)

		originProj, err := f.client.RegisterBinding(t.Context(), api.RegisterProject{Name: "origin-only", Remote: originA})
		testassert.False(t, err != nil || originProj.Remote != originA, "origin new project = %+v %v", originProj, err)

		_, err = f.client.RegisterBinding(t.Context(), api.RegisterProject{Name: "origin-only", Local: localA, Mode: "local"})
		requireAPICode(t, err, api.CodeProjectMismatch, http.StatusConflict)
		_, err = f.client.RegisterBinding(t.Context(), api.RegisterProject{Name: "origin-only", Remote: originB})
		requireAPICode(t, err, api.CodeProjectMismatch, http.StatusConflict)
	})

	t.Run("all five blocker categories and scan boundary", func(t *testing.T) {
		f := newPolicyFixture(t, Hooks{})
		p := f.policyProject()

		allFive := []struct {
			name     string
			blockers BindingBlockers
		}{
			{"cards", BindingBlockers{Cards: []string{"t-1"}}},
			{"integrations", BindingBlockers{Integrations: []string{"i-1"}}},
			{"group_leases", BindingBlockers{GroupLeases: []string{"g-1"}}},
			{"start_orders", BindingBlockers{StartOrders: []string{"so-1"}}},
			{"groups", BindingBlockers{Groups: []string{"grp-1"}}},
		}
		for _, tc := range allFive {
			t.Run(tc.name, func(t *testing.T) {

				next, _, err := p.decideRegisterExisting(api.RegisterProject{Name: "golf", Local: localA}, tc.blockers, nil)
				testassert.False(t, err != nil || next.LastAction != projectbinding.RegActionDeferUnbound, "auto mode with %s: next=%+v err=%v", tc.name, next, err)

				_, _, err = p.decideRegisterExisting(api.RegisterProject{Name: "golf", Local: localA, Mode: "local"}, tc.blockers, nil)
				requireAPICode(t, err, api.CodeBindingBusy, http.StatusConflict)
			})
		}

		incomplete := &bindingScanError{problem: board.Problem{Message: "broken unrelated card"}}
		next, _, err := p.decideRegisterExisting(api.RegisterProject{Name: "golf", Local: localA}, BindingBlockers{}, incomplete)
		testassert.False(t, err != nil || next.LastAction != projectbinding.RegActionDeferUnbound, "auto mode incomplete scan: next=%+v err=%v", next, err)

		if _, _, err = p.decideRegisterExisting(api.RegisterProject{Name: "golf", Local: localA, Mode: "local"}, BindingBlockers{}, incomplete); !errors.Is(err, incomplete) {
			t.Fatalf("explicit mode incomplete scan err=%v, want %v", err, incomplete)
		}

		fatalErr := errors.New("group g1 member m1 cannot be read")
		if _, _, err = p.decideRegisterExisting(api.RegisterProject{Name: "golf", Local: localA}, BindingBlockers{}, fatalErr); !errors.Is(err, fatalErr) {
			t.Fatalf("auto mode fatal scan err=%v, want %v", err, fatalErr)
		}
		testassert.NoErr(t, testassert.ErrOf(f.client.RegisterBinding(t.Context(), api.RegisterProject{Name: "golf", Remote: originA})))

		req := api.ProjectBindingUpdate{ExpectedRemote: originA, Remote: localA}
		for _, tc := range allFive {
			if err := p.decideRebindCheck(req, tc.blockers, nil); err == nil {
				t.Fatalf("rebindCheck accepted blocker %s", tc.name)
			} else {
				requireAPICode(t, err, api.CodeBindingBusy, http.StatusConflict)
			}
		}
		if err := p.decideRebindCheck(req, BindingBlockers{}, incomplete); !errors.Is(err, incomplete) {
			t.Fatalf("rebindCheck incomplete err=%v, want %v", err, incomplete)
		}
		if err := p.decideRebindCheck(req, BindingBlockers{}, fatalErr); !errors.Is(err, fatalErr) {
			t.Fatalf("rebindCheck fatal err=%v, want %v", err, fatalErr)
		}
	})

	t.Run("rebind broken latch recovery and applied replay", func(t *testing.T) {
		f := newRebindFixture(t)
		steps, mu := attachBindingObserver(f.srv)

		noop, err := f.project.Rebind(t.Context(), "k-noop", api.ProjectBindingUpdate{ExpectedRemote: rebindOldRemote, Remote: rebindOldRemote})
		testassert.False(t, err != nil || noop.Remote != rebindOldRemote, "noop = %+v %v", noop, err)
		testassert.Eq(t, f.srv.bindingRevisions[f.info.ID], 0, "noop incremented revision to %d", f.srv.bindingRevisions[f.info.ID])

		mu.Lock()
		testassert.True(t, hasObservedBindingStep(*steps, func(s observedBindingStep) bool {
			_, ok := s.event.(projectbinding.RebindNoop)
			return ok && s.ok && s.after.LastAction == projectbinding.RegActionRebindNoop
		}), "expected RebindNoop step: %+v", *steps)

		*steps = nil
		mu.Unlock()

		f.srv.registryFault = func() error { return errors.New("injected registry failure") }
		brokenProj := f.policyProject()
		brokenProj.bindingFaultHook = func(stage string) {
			if stage == "audit-appended" {
				_ = brokenProj.store.Close()
			}
		}
		testassert.Err(t, testassert.ErrOf(f.project.Rebind(t.Context(), "k-broken", api.ProjectBindingUpdate{ExpectedRemote: rebindOldRemote, Remote: localA})), "expected rebind error")

		f.srv.registryFault = nil
		f.policyProject().bindingFaultHook = nil
		testassert.True(t, f.policyProject().bindingBroken, "expected bindingBroken latch after RebindVoidFailed")

		_, err = f.project.Rebind(t.Context(), "k-while-broken", api.ProjectBindingUpdate{ExpectedRemote: "https://example.invalid/wrong.git", Remote: localB})
		requireAPICode(t, err, api.CodeNotReady, http.StatusServiceUnavailable)

		f.restart()

		f.policyProject().bindingFaultHook = func(stage string) {
			if stage == "registry-replaced" {
				panic("crash after registry replacement")
			}
		}
		testassert.Err(t, testassert.ErrOf(f.project.Rebind(t.Context(), "k-broken", api.ProjectBindingUpdate{ExpectedRemote: rebindOldRemote, Remote: localA})), "expected injected crash")

		f.restart()
		steps, mu = attachBindingObserver(f.srv)
		testassert.Eq(t, f.srv.bindingRevisions[f.info.ID], 1, "bindingRevision after registry-replaced crash = %d, want 1", f.srv.bindingRevisions[f.info.ID])

		replayed, err := f.project.Rebind(t.Context(), "k-broken", api.ProjectBindingUpdate{ExpectedRemote: rebindOldRemote, Remote: localA})
		testassert.False(t, err != nil || replayed.Remote != localA, "replayed = %+v %v", replayed, err)
		testassert.Eq(t, f.srv.bindingRevisions[f.info.ID], 1, "replay bumped revision to %d", f.srv.bindingRevisions[f.info.ID])

		mu.Lock()
		testassert.True(t, hasObservedBindingStep(*steps, func(s observedBindingStep) bool {
			ev, ok := s.event.(projectbinding.CheckApplied)
			return ok && s.ok && ev.ReceiptMatch
		}), "expected accepted CheckApplied step: %+v", *steps)

		mu.Unlock()
	})

	t.Run("local start-order single-host restriction observed through kernel", func(t *testing.T) {
		f := newPolicyFixture(t, Hooks{})
		steps, mu := attachBindingObserver(f.srv)
		taskID := f.todo("host-check")

		_, err := f.project.CreateStartOrder(t.Context(), "k-so-unbound", api.NewStartOrder{TaskID: taskID, Host: "box-a"})
		requireAPICode(t, err, api.CodeRemoteRequired, http.StatusUnprocessableEntity)
		mu.Lock()
		testassert.True(t, hasObservedBindingStep(*steps, func(s observedBindingStep) bool {
			_, ok := s.event.(projectbinding.AllowStartHost)
			return ok && !s.ok && s.before.Kind == projectbinding.BindingKindUnbound
		}), "expected refused AllowStartHost on unbound project: %+v", *steps)

		*steps = nil
		mu.Unlock()
		testassert.NoErr(t, testassert.ErrOf(f.client.RegisterBinding(t.Context(), api.RegisterProject{Name: "golf", Local: localA, Mode: "local"})))

		for _, h := range []struct{ clientID, name string }{{"host-a", "box-a"}, {"host-b", "box-b"}} {
			hc, err := client.New(f.http.URL, h.clientID)
			testassert.NoErr(t, err)

			hc.Retries = 0
			testassert.NoErr(t, testassert.ErrOf(hc.Heartbeat(t.Context(), api.HostHeartbeat{ClientID: h.clientID, WorkerID: "w-" + h.clientID, Version: "2.0.0-test", Name: h.name, Accepting: true, OrderProtocol: api.StartOrderProtocol, Projects: []api.HostProject{{Project: "golf"}}}, 0)))
		}

		_, err = f.project.CreateStartOrder(t.Context(), "k-so-foreign", api.NewStartOrder{TaskID: taskID, Host: "box-b"})
		requireAPICode(t, err, api.CodeRemoteRequired, http.StatusUnprocessableEntity)

		order, err := f.project.CreateStartOrder(t.Context(), "k-so-bound", api.NewStartOrder{TaskID: taskID, Host: "box-a"})
		testassert.False(t, err != nil || order.TargetClientID != "host-a", "bound start order = %+v %v", order, err)

		mu.Lock()
		testassert.False(t, !hasObservedBindingStep(*steps, func(s observedBindingStep) bool {
			ev, ok := s.event.(projectbinding.AllowStartHost)
			return ok && !s.ok && !ev.SameHost && s.before.Kind == projectbinding.BindingKindLocal
		}) || !hasObservedBindingStep(*steps, func(s observedBindingStep) bool {
			ev, ok := s.event.(projectbinding.AllowStartHost)
			return ok && s.ok && ev.SameHost && s.before.Kind == projectbinding.BindingKindLocal
		}), "missing expected AllowStartHost steps: %+v", *steps)

		mu.Unlock()
	})
}

func TestBindingRevisionUint64CeilingAndLargeRevision(t *testing.T) {
	t.Parallel()
	const originB = "https://example.invalid/team/b.git"

	seedBindingRev := func(t *testing.T, f *policyFixture, rev uint64) {
		t.Helper()
		f.close()
		regPath := filepath.Join(f.data, "projects.json")
		data, err := os.ReadFile(regPath)
		testassert.NoErr(t, err)

		var reg registry
		testassert.NoErr(t, json.Unmarshal(data, &reg))

		if reg.BindingRevisions == nil {
			reg.BindingRevisions = map[string]uint64{}
		}
		reg.BindingRevisions[f.info.ID] = rev
		out, err := json.MarshalIndent(reg, "", "  ")
		testassert.NoErr(t, err)
		testassert.NoErr(t, os.WriteFile(regPath, append(out, '\n'), 0o600))

		f.open()
		if got := f.srv.bindingRevisions[f.info.ID]; got != rev {
			t.Fatalf("reopened bindingRevision = %d, want %d", got, rev)
		}
	}

	t.Run("revision above uint32 increments normally", func(t *testing.T) {
		f := newRebindFixture(t)
		const highRev uint64 = (uint64(1) << 33) + 5
		seedBindingRev(t, f, highRev)
		got, err := f.project.Rebind(t.Context(), "k-high", api.ProjectBindingUpdate{ExpectedRemote: rebindOldRemote, Remote: originB})
		testassert.False(t, err != nil || got.Remote != originB, "rebind at high rev = %+v %v", got, err)

		if rev := f.srv.bindingRevisions[f.info.ID]; rev != highRev+1 {
			t.Fatalf("bindingRevision = %d, want %d", rev, highRev+1)
		}
	})

	t.Run("math.MaxUint64 allows no-op, preserves blocker priority, and refuses real rebind without wrap", func(t *testing.T) {
		f := newRebindFixture(t)
		seedBindingRev(t, f, math.MaxUint64)
		steps, mu := attachBindingObserver(f.srv)

		noop, err := f.project.Rebind(t.Context(), "k-ceil-noop", api.ProjectBindingUpdate{ExpectedRemote: rebindOldRemote, Remote: rebindOldRemote})
		testassert.False(t, err != nil || noop.Remote != rebindOldRemote, "noop at ceiling = %+v %v", noop, err)
		testassert.Eq(t, f.srv.bindingRevisions[f.info.ID], math.MaxUint64, "noop changed revision to %d", f.srv.bindingRevisions[f.info.ID])

		regPath := filepath.Join(f.data, "projects.json")
		regBefore, err := os.ReadFile(regPath)
		testassert.NoErr(t, err)

		auditBefore, err := f.policyProject().readBindingAudit()
		testassert.NoErr(t, err)

		_, err = f.project.Rebind(t.Context(), "k-ceil-real", api.ProjectBindingUpdate{ExpectedRemote: rebindOldRemote, Remote: originB})
		requireAPICode(t, err, api.CodeRevisionConflict, http.StatusConflict)

		regAfter, err := os.ReadFile(regPath)
		testassert.NoErr(t, err)

		auditAfter, err := f.policyProject().readBindingAudit()
		testassert.NoErr(t, err)
		testassert.False(t, !bytes.Equal(regBefore, regAfter) || len(auditBefore) != len(auditAfter), "ceiling refusal modified projects.json or binding_audit")
		testassert.Eq(t, f.srv.bindingRevisions[f.info.ID], math.MaxUint64, "bindingRevision wrapped to %d", f.srv.bindingRevisions[f.info.ID])

		if _, found, err := f.policyProject().readReceipt(receiptScope{key: "k-ceil-real"}.receipt(bindingOperation).key()); err != nil || found {
			t.Fatalf("expected no receipt after pre-check ceiling refusal, found=%t err=%v", found, err)
		}

		p := f.policyProject()
		p.server.mu.Lock()
		directOut := p.writeBinding(receiptScope{key: "k-direct"}, rebindOldRemote, originB, "policy-client")
		p.server.mu.Unlock()
		requireAPICode(t, directOut.err, api.CodeRevisionConflict, http.StatusConflict)

		p.server.mu.Lock()
		blockerErr := p.decideRebindCheck(api.ProjectBindingUpdate{ExpectedRemote: rebindOldRemote, Remote: originB}, BindingBlockers{Cards: []string{"t-1"}}, nil)

		p.server.mu.Unlock()
		requireAPICode(t, blockerErr, api.CodeBindingBusy, http.StatusConflict)

		mu.Lock()
		testassert.False(t, !hasObservedBindingStep(*steps, func(s observedBindingStep) bool {
			ev, ok := s.event.(projectbinding.RebindCheck)
			return ok && !s.ok && !ev.Room
		}) || !hasObservedBindingStep(*steps, func(s observedBindingStep) bool {
			ev, ok := s.event.(projectbinding.RebindBegin)
			return ok && !s.ok && !ev.Room
		}), "expected refused RebindCheck and RebindBegin with Room=false: %+v", *steps)

		mu.Unlock()
	})
}

func TestBindingKernelNegativeControls(t *testing.T) {
	t.Parallel()
	params := projectbinding.Params{MaxRev: 3}
	origin := projectbinding.State{Registered: true, Kind: projectbinding.BindingKindOrigin, BindingRev: 2, Phase: projectbinding.OpPhaseIdle}

	if _, ok := projectbinding.Step(origin, projectbinding.RebindBegin{TargetKind: projectbinding.BindingKindLocal, ClientValid: true, TargetValid: true, ExpectedMatch: true, ScanStatus: projectbinding.ScanStatusClean, Room: false}, params); ok {
		t.Fatal("RebindBegin with Room=false must be refused")
	}

	broken := origin
	broken.Broken = true
	if _, ok := projectbinding.Step(broken, projectbinding.RebindBegin{TargetKind: projectbinding.BindingKindLocal, ClientValid: true, TargetValid: true, ExpectedMatch: true, ScanStatus: projectbinding.ScanStatusClean, Room: true}, params); ok {
		t.Fatal("RebindBegin while Broken=true must be refused")
	}

	if _, ok := projectbinding.Step(origin, projectbinding.RebindBegin{TargetKind: projectbinding.BindingKindLocal, ClientValid: true, TargetValid: true, ExpectedMatch: true, ScanStatus: projectbinding.ScanStatusIncompleteInventory, Room: true}, params); ok {
		t.Fatal("RebindBegin with incomplete inventory must fail closed")
	}

	local := projectbinding.State{Registered: true, Kind: projectbinding.BindingKindLocal, Phase: projectbinding.OpPhaseIdle}

	if _, ok := projectbinding.Step(local, projectbinding.AllowStartHost{SameHost: false}, params); ok {
		t.Fatal("AllowStartHost(false) on local project must be refused")
	}
}
