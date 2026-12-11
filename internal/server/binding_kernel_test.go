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

// TestBindingKernelRefinement verifies registration, binding matrix, 5-category
// blockers, scan fail-closed vs automatic deferral, explicit rebind lifecycle,
// bindingBroken latch recovery, pending-receipt replay, and local start-order
// host restriction against the proved projectbinding kernel.
func TestBindingKernelRefinement(t *testing.T) {
	originA := "https://example.invalid/team/a.git"
	originB := "https://example.invalid/team/b.git"
	localA := api.LocalRemote("host-a", strings.Repeat("a", 64))
	localB := api.LocalRemote("host-b", strings.Repeat("b", 64))

	t.Run("registration matrix, rollback, and silent rebind refusal", func(t *testing.T) {
		f := newPolicyFixture(t, Hooks{})
		steps, mu := attachBindingObserver(f.srv)

		// Unbound -> local first bind rolls back cleanly when writeRegistry fails.
		f.srv.registryFault = func() error { return errors.New("injected registry failure") }
		if _, err := f.client.RegisterBinding(t.Context(), api.RegisterProject{Name: "golf", Local: localA, Mode: "local"}); err == nil {
			t.Fatal("expected registry write failure")
		}
		f.srv.registryFault = nil
		if f.policyProject().info.Remote != "" {
			t.Fatalf("failed first bind left remote %q", f.policyProject().info.Remote)
		}
		mu.Lock()
		if !hasObservedBindingStep(*steps, func(s observedBindingStep) bool {
			_, ok := s.event.(projectbinding.RollbackFirstBind)
			return ok && s.ok && s.after.Kind == projectbinding.BindingKindUnbound
		}) {
			t.Fatalf("expected RollbackFirstBind step: %+v", *steps)
		}
		*steps = nil
		mu.Unlock()

		// Clean first local bind commits via CommitFirstBind.
		got, err := f.client.RegisterBinding(t.Context(), api.RegisterProject{Name: "golf", Local: localA, Mode: "local"})
		if err != nil || got.Remote != localA {
			t.Fatalf("first local bind = %+v %v", got, err)
		}
		// Bound local refuses different local without mutating kind.
		_, err = f.client.RegisterBinding(t.Context(), api.RegisterProject{Name: "golf", Local: localB})
		requireAPICode(t, err, api.CodeProjectMismatch, http.StatusConflict)
		if f.policyProject().info.Remote != localA {
			t.Fatalf("mismatched registration changed binding to %q", f.policyProject().info.Remote)
		}

		// Registering a brand-new project with explicit mode=local wins over remote.
		explicit, err := f.client.RegisterBinding(t.Context(), api.RegisterProject{Name: "explicit-local", Remote: originA, Local: localA, Mode: "local"})
		if err != nil || explicit.Remote != localA {
			t.Fatalf("explicit local new project = %+v %v", explicit, err)
		}
		// Origin-bound project refuses mode=local and different remote.
		originProj, err := f.client.RegisterBinding(t.Context(), api.RegisterProject{Name: "origin-only", Remote: originA})
		if err != nil || originProj.Remote != originA {
			t.Fatalf("origin new project = %+v %v", originProj, err)
		}
		_, err = f.client.RegisterBinding(t.Context(), api.RegisterProject{Name: "origin-only", Local: localA, Mode: "local"})
		requireAPICode(t, err, api.CodeProjectMismatch, http.StatusConflict)
		_, err = f.client.RegisterBinding(t.Context(), api.RegisterProject{Name: "origin-only", Remote: originB})
		requireAPICode(t, err, api.CodeProjectMismatch, http.StatusConflict)
	})

	t.Run("all five blocker categories and scan boundary", func(t *testing.T) {
		f := newPolicyFixture(t, Hooks{})
		p := f.policyProject()
		// Exercise each of the 5 blocker categories individually through decideRegisterExisting & decideRebindCheck.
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
				// Automatic mode defers to unbound.
				next, _, err := p.decideRegisterExisting(api.RegisterProject{Name: "golf", Local: localA}, tc.blockers, nil)
				if err != nil || next.LastAction != projectbinding.RegActionDeferUnbound {
					t.Fatalf("auto mode with %s: next=%+v err=%v", tc.name, next, err)
				}
				// Explicit mode=local refuses with CodeBindingBusy.
				_, _, err = p.decideRegisterExisting(api.RegisterProject{Name: "golf", Local: localA, Mode: "local"}, tc.blockers, nil)
				requireAPICode(t, err, api.CodeBindingBusy, http.StatusConflict)
			})
		}

		// Incomplete inventory defers in automatic mode, refuses in explicit mode=local, and fails closed in rebind.
		incomplete := &bindingScanError{problem: board.Problem{Message: "broken unrelated card"}}
		next, _, err := p.decideRegisterExisting(api.RegisterProject{Name: "golf", Local: localA}, BindingBlockers{}, incomplete)
		if err != nil || next.LastAction != projectbinding.RegActionDeferUnbound {
			t.Fatalf("auto mode incomplete scan: next=%+v err=%v", next, err)
		}
		if _, _, err = p.decideRegisterExisting(api.RegisterProject{Name: "golf", Local: localA, Mode: "local"}, BindingBlockers{}, incomplete); !errors.Is(err, incomplete) {
			t.Fatalf("explicit mode incomplete scan err=%v, want %v", err, incomplete)
		}
		// Fatal checkpoint error fails closed even in automatic mode.
		fatalErr := errors.New("group g1 member m1 cannot be read")
		if _, _, err = p.decideRegisterExisting(api.RegisterProject{Name: "golf", Local: localA}, BindingBlockers{}, fatalErr); !errors.Is(err, fatalErr) {
			t.Fatalf("auto mode fatal scan err=%v, want %v", err, fatalErr)
		}

		// Bind to originA and verify rebindCheck fails closed on all 5 blockers + incomplete + fatal.
		if _, err := f.client.RegisterBinding(t.Context(), api.RegisterProject{Name: "golf", Remote: originA}); err != nil {
			t.Fatal(err)
		}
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

		// Same-target no-op succeeds without incrementing bindingRevisions.
		noop, err := f.project.Rebind(t.Context(), "k-noop", api.ProjectBindingUpdate{ExpectedRemote: rebindOldRemote, Remote: rebindOldRemote})
		if err != nil || noop.Remote != rebindOldRemote {
			t.Fatalf("noop = %+v %v", noop, err)
		}
		if f.srv.bindingRevisions[f.info.ID] != 0 {
			t.Fatalf("noop incremented revision to %d", f.srv.bindingRevisions[f.info.ID])
		}
		mu.Lock()
		if !hasObservedBindingStep(*steps, func(s observedBindingStep) bool {
			_, ok := s.event.(projectbinding.RebindNoop)
			return ok && s.ok && s.after.LastAction == projectbinding.RegActionRebindNoop
		}) {
			t.Fatalf("expected RebindNoop step: %+v", *steps)
		}
		*steps = nil
		mu.Unlock()

		// Inject writeRegistry failure + read-only audit file so voidBinding fails and latches bindingBroken.
		f.srv.registryFault = func() error { return errors.New("injected registry failure") }
		auditPath := filepath.Join(f.root(), bindingAuditFile)
		f.policyProject().bindingFaultHook = func(stage string) {
			if stage == "audit-appended" {
				_ = os.Chmod(auditPath, 0o400)
			}
		}
		if _, err := f.project.Rebind(t.Context(), "k-broken", api.ProjectBindingUpdate{ExpectedRemote: rebindOldRemote, Remote: localA}); err == nil {
			t.Fatal("expected rebind error")
		}
		f.srv.registryFault = nil
		f.policyProject().bindingFaultHook = nil
		if !f.policyProject().bindingBroken {
			t.Fatal("expected bindingBroken latch after RebindVoidFailed")
		}
		// While broken, rebind refuses with CodeNotReady even when ExpectedRemote mismatches.
		_, err = f.project.Rebind(t.Context(), "k-while-broken", api.ProjectBindingUpdate{ExpectedRemote: "https://example.invalid/wrong.git", Remote: localB})
		requireAPICode(t, err, api.CodeNotReady, http.StatusServiceUnavailable)

		// Make audit file writable again and restart: openBindingAudit voids unapplied attempt and clears latch.
		if err := os.Chmod(auditPath, 0o600); err != nil {
			t.Fatal(err)
		}
		f.restart()

		// Crash at registry-replaced on retry, then restart and replay via CheckApplied without incrementing again.
		f.policyProject().bindingFaultHook = func(stage string) {
			if stage == "registry-replaced" {
				panic("crash after registry replacement")
			}
		}
		if _, err := f.project.Rebind(t.Context(), "k-broken", api.ProjectBindingUpdate{ExpectedRemote: rebindOldRemote, Remote: localA}); err == nil {
			t.Fatal("expected injected crash")
		}
		f.restart()
		steps, mu = attachBindingObserver(f.srv)
		if f.srv.bindingRevisions[f.info.ID] != 1 {
			t.Fatalf("bindingRevision after registry-replaced crash = %d, want 1", f.srv.bindingRevisions[f.info.ID])
		}
		replayed, err := f.project.Rebind(t.Context(), "k-broken", api.ProjectBindingUpdate{ExpectedRemote: rebindOldRemote, Remote: localA})
		if err != nil || replayed.Remote != localA {
			t.Fatalf("replayed = %+v %v", replayed, err)
		}
		if f.srv.bindingRevisions[f.info.ID] != 1 {
			t.Fatalf("replay bumped revision to %d", f.srv.bindingRevisions[f.info.ID])
		}
		mu.Lock()
		if !hasObservedBindingStep(*steps, func(s observedBindingStep) bool {
			ev, ok := s.event.(projectbinding.CheckApplied)
			return ok && s.ok && ev.ReceiptMatch
		}) {
			t.Fatalf("expected accepted CheckApplied step: %+v", *steps)
		}
		mu.Unlock()
	})

	t.Run("local start-order single-host restriction observed through kernel", func(t *testing.T) {
		f := newPolicyFixture(t, Hooks{})
		steps, mu := attachBindingObserver(f.srv)
		taskID := f.todo("host-check")

		// Unbound project refuses start orders through requireBoundForStartOrder -> AllowStartHost(false).
		_, err := f.project.CreateStartOrder(t.Context(), "k-so-unbound", api.NewStartOrder{TaskID: taskID, Host: "box-a"})
		requireAPICode(t, err, api.CodeRemoteRequired, http.StatusUnprocessableEntity)
		mu.Lock()
		if !hasObservedBindingStep(*steps, func(s observedBindingStep) bool {
			_, ok := s.event.(projectbinding.AllowStartHost)
			return ok && !s.ok && s.before.Kind == projectbinding.BindingKindUnbound
		}) {
			t.Fatalf("expected refused AllowStartHost on unbound project: %+v", *steps)
		}
		*steps = nil
		mu.Unlock()

		// Bind to localA and register bound host and foreign host heartbeats.
		if _, err := f.client.RegisterBinding(t.Context(), api.RegisterProject{Name: "golf", Local: localA, Mode: "local"}); err != nil {
			t.Fatal(err)
		}
		for _, h := range []struct{ clientID, name string }{{"host-a", "box-a"}, {"host-b", "box-b"}} {
			hc, err := client.New(f.http.URL, h.clientID)
			if err != nil {
				t.Fatal(err)
			}
			hc.Retries = 0
			if _, err := hc.Heartbeat(t.Context(), api.HostHeartbeat{
				ClientID: h.clientID, WorkerID: "w-" + h.clientID, Version: "2.0.0-test",
				Name: h.name, Accepting: true, OrderProtocol: api.StartOrderProtocol,
				Projects: []api.HostProject{{Project: "golf"}},
			}, 0); err != nil {
				t.Fatal(err)
			}
		}
		// Foreign host refused by AllowStartHost(false) with CodeRemoteRequired.
		_, err = f.project.CreateStartOrder(t.Context(), "k-so-foreign", api.NewStartOrder{TaskID: taskID, Host: "box-b"})
		requireAPICode(t, err, api.CodeRemoteRequired, http.StatusUnprocessableEntity)
		// Bound host accepted by AllowStartHost(true).
		order, err := f.project.CreateStartOrder(t.Context(), "k-so-bound", api.NewStartOrder{TaskID: taskID, Host: "box-a"})
		if err != nil || order.TargetClientID != "host-a" {
			t.Fatalf("bound start order = %+v %v", order, err)
		}
		mu.Lock()
		if !hasObservedBindingStep(*steps, func(s observedBindingStep) bool {
			ev, ok := s.event.(projectbinding.AllowStartHost)
			return ok && !s.ok && !ev.SameHost && s.before.Kind == projectbinding.BindingKindLocal
		}) || !hasObservedBindingStep(*steps, func(s observedBindingStep) bool {
			ev, ok := s.event.(projectbinding.AllowStartHost)
			return ok && s.ok && ev.SameHost && s.before.Kind == projectbinding.BindingKindLocal
		}) {
			t.Fatalf("missing expected AllowStartHost steps: %+v", *steps)
		}
		mu.Unlock()
	})
}

// TestBindingRevisionUint64CeilingAndLargeRevision verifies order-preserving
// revision projection above uint32 and fail-closed math.MaxUint64 ceiling
// protection while keeping same-target no-ops and blocker priority intact.
func TestBindingRevisionUint64CeilingAndLargeRevision(t *testing.T) {
	const originB = "https://example.invalid/team/b.git"

	seedBindingRev := func(t *testing.T, f *policyFixture, rev uint64) {
		t.Helper()
		f.close()
		regPath := filepath.Join(f.data, "projects.json")
		data, err := os.ReadFile(regPath)
		if err != nil {
			t.Fatal(err)
		}
		var reg registry
		if err := json.Unmarshal(data, &reg); err != nil {
			t.Fatal(err)
		}
		if reg.BindingRevisions == nil {
			reg.BindingRevisions = map[string]uint64{}
		}
		reg.BindingRevisions[f.info.ID] = rev
		out, err := json.MarshalIndent(reg, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(regPath, append(out, '\n'), 0o600); err != nil {
			t.Fatal(err)
		}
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
		if err != nil || got.Remote != originB {
			t.Fatalf("rebind at high rev = %+v %v", got, err)
		}
		if rev := f.srv.bindingRevisions[f.info.ID]; rev != highRev+1 {
			t.Fatalf("bindingRevision = %d, want %d", rev, highRev+1)
		}
	})

	t.Run("math.MaxUint64 allows no-op, preserves blocker priority, and refuses real rebind without wrap", func(t *testing.T) {
		f := newRebindFixture(t)
		seedBindingRev(t, f, math.MaxUint64)
		steps, mu := attachBindingObserver(f.srv)

		// No-op still succeeds at ceiling without changing revision or audit log.
		noop, err := f.project.Rebind(t.Context(), "k-ceil-noop", api.ProjectBindingUpdate{ExpectedRemote: rebindOldRemote, Remote: rebindOldRemote})
		if err != nil || noop.Remote != rebindOldRemote {
			t.Fatalf("noop at ceiling = %+v %v", noop, err)
		}
		if f.srv.bindingRevisions[f.info.ID] != math.MaxUint64 {
			t.Fatalf("noop changed revision to %d", f.srv.bindingRevisions[f.info.ID])
		}

		regPath := filepath.Join(f.data, "projects.json")
		auditPath := filepath.Join(f.root(), bindingAuditFile)
		regBefore, err := os.ReadFile(regPath)
		if err != nil {
			t.Fatal(err)
		}
		auditBefore, _ := os.ReadFile(auditPath)

		// Real rebind refuses with non-transient CodeRevisionConflict (409) and zero disk writes.
		_, err = f.project.Rebind(t.Context(), "k-ceil-real", api.ProjectBindingUpdate{ExpectedRemote: rebindOldRemote, Remote: originB})
		requireAPICode(t, err, api.CodeRevisionConflict, http.StatusConflict)

		regAfter, err := os.ReadFile(regPath)
		if err != nil {
			t.Fatal(err)
		}
		auditAfter, _ := os.ReadFile(auditPath)
		if !bytes.Equal(regBefore, regAfter) || !bytes.Equal(auditBefore, auditAfter) {
			t.Fatal("ceiling refusal modified projects.json or binding-audit.jsonl")
		}
		if f.srv.bindingRevisions[f.info.ID] != math.MaxUint64 {
			t.Fatalf("bindingRevision wrapped to %d", f.srv.bindingRevisions[f.info.ID])
		}
		// Failed in pre-receipt check, so no receipt was left behind.
		receiptFile := filepath.Join(f.root(), receiptScope{key: "k-ceil-real"}.receipt(bindingOperation).rel())
		if _, statErr := os.Stat(receiptFile); !os.IsNotExist(statErr) {
			t.Fatalf("expected no receipt after pre-check ceiling refusal, statErr=%v", statErr)
		}

		// Defense in depth: direct writeBinding also refuses at math.MaxUint64.
		p := f.policyProject()
		p.server.mu.Lock()
		directOut := p.writeBinding(receiptScope{key: "k-direct"}, rebindOldRemote, originB, "policy-client")
		p.server.mu.Unlock()
		requireAPICode(t, directOut.err, api.CodeRevisionConflict, http.StatusConflict)

		// When a blocker also exists at ceiling, blocker error priority still wins.
		p.server.mu.Lock()
		blockerErr := p.decideRebindCheck(
			api.ProjectBindingUpdate{ExpectedRemote: rebindOldRemote, Remote: originB},
			BindingBlockers{Cards: []string{"t-1"}},
			nil,
		)
		p.server.mu.Unlock()
		requireAPICode(t, blockerErr, api.CodeBindingBusy, http.StatusConflict)

		mu.Lock()
		if !hasObservedBindingStep(*steps, func(s observedBindingStep) bool {
			ev, ok := s.event.(projectbinding.RebindCheck)
			return ok && !s.ok && !ev.Room
		}) || !hasObservedBindingStep(*steps, func(s observedBindingStep) bool {
			ev, ok := s.event.(projectbinding.RebindBegin)
			return ok && !s.ok && !ev.Room
		}) {
			t.Fatalf("expected refused RebindCheck and RebindBegin with Room=false: %+v", *steps)
		}
		mu.Unlock()
	})
}

// TestBindingKernelNegativeControls verifies direct kernel refusals for
// ceiling exhaustion, broken-latch writes, incomplete-scan fail-closed, and
// foreign-host local start orders.
func TestBindingKernelNegativeControls(t *testing.T) {
	params := projectbinding.Params{MaxRev: 3}
	origin := projectbinding.State{
		Registered: true, Kind: projectbinding.BindingKindOrigin, BindingRev: 2, Phase: projectbinding.OpPhaseIdle,
	}

	if _, ok := projectbinding.Step(origin, projectbinding.RebindBegin{
		TargetKind: projectbinding.BindingKindLocal, ClientValid: true, TargetValid: true,
		ExpectedMatch: true, ScanStatus: projectbinding.ScanStatusClean, Room: false,
	}, params); ok {
		t.Fatal("RebindBegin with Room=false must be refused")
	}

	broken := origin
	broken.Broken = true
	if _, ok := projectbinding.Step(broken, projectbinding.RebindBegin{
		TargetKind: projectbinding.BindingKindLocal, ClientValid: true, TargetValid: true,
		ExpectedMatch: true, ScanStatus: projectbinding.ScanStatusClean, Room: true,
	}, params); ok {
		t.Fatal("RebindBegin while Broken=true must be refused")
	}

	if _, ok := projectbinding.Step(origin, projectbinding.RebindBegin{
		TargetKind: projectbinding.BindingKindLocal, ClientValid: true, TargetValid: true,
		ExpectedMatch: true, ScanStatus: projectbinding.ScanStatusIncompleteInventory, Room: true,
	}, params); ok {
		t.Fatal("RebindBegin with incomplete inventory must fail closed")
	}

	local := projectbinding.State{
		Registered: true, Kind: projectbinding.BindingKindLocal, Phase: projectbinding.OpPhaseIdle,
	}
	if _, ok := projectbinding.Step(local, projectbinding.AllowStartHost{SameHost: false}, params); ok {
		t.Fatal("AllowStartHost(false) on local project must be refused")
	}

	if !strings.Contains(bindingAuditFile, "binding-audit.jsonl") {
		t.Fatalf("unexpected bindingAuditFile %q", bindingAuditFile)
	}
}
