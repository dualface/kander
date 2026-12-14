package server

import (
	"errors"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/statemachine/boardrecovery"
	"github.com/dualface/kander/v2/internal/statemachine/projectbinding"
	"github.com/dualface/kander/v2/internal/statemachine/projectpolicy"
	"github.com/dualface/kander/v2/internal/statemachine/servergcreceipt"
)

func TestOpenConsumesRecoveryAdmission(t *testing.T) {
	f := newPolicyFixture(t, Hooks{})
	f.close()
	real := boardRecoveryStep
	defer func() { boardRecoveryStep = real }()
	for _, fault := range []string{"refuse", "unready", "index", "leases", "none"} {
		boardRecoveryStep = func(st boardrecovery.State, ev boardrecovery.Event, p boardrecovery.Params) (boardrecovery.State, bool) {
			next, ok := real(st, ev, p)
			if _, match := ev.(boardrecovery.OpenSucceed); match {
				switch fault {
				case "refuse":
					ok = false
				case "unready":
					next.Phase = boardrecovery.ProjectPhaseUnopened
				case "index":
					next.IndexValid = false
				case "leases":
					next.LeasesSettled = false
				}
			}
			return next, ok
		}
		s, err := Open(Options{DataDir: f.data, Logger: quietIndexLogger()})
		if s != nil {
			_ = s.Close()
		}
		if fault == "none" && err != nil || fault != "none" && (err == nil || !strings.Contains(err.Error(), "kernel refused opening")) {
			t.Fatalf("open %s: %v", fault, err)
		}
	}
}

func TestBrokenImportConsumesRecoveryAdmission(t *testing.T) {
	real := boardRecoveryStep
	defer func() { boardRecoveryStep = real }()
	for _, fault := range []string{"refuse", "ready", "valid", "inactive", "none"} {
		boardRecoveryStep = func(st boardrecovery.State, ev boardrecovery.Event, p boardrecovery.Params) (boardrecovery.State, bool) {
			next, ok := real(st, ev, p)
			if _, match := ev.(boardrecovery.MarkImportBroken); match {
				switch fault {
				case "refuse":
					ok = false
				case "ready":
					next.Phase = boardrecovery.ProjectPhaseReady
				case "valid":
					next.IndexValid = true
				case "inactive":
					next.WorkerActive = false
				}
			}
			return next, ok
		}
		p := &project{server: &Server{log: quietIndexLogger()}, importBroken: true, indexFull: true, indexWake: make(chan struct{}, 1)}
		p.mu.Lock()
		p.unlockBoard()
		if !p.indexRebuilding.Load() || (len(p.indexWake) > 0) != (fault == "none") {
			t.Fatalf("broken import %s: rebuilding=%t wakes=%d", fault, p.indexRebuilding.Load(), len(p.indexWake))
		}
	}
}

func TestGCReceiptPassConsumesKernelAdmission(t *testing.T) {
	real := serverGCReceiptStepFunc
	defer func() { serverGCReceiptStepFunc = real }()
	pending := errors.New("pending")
	for _, resume := range []bool{false, true} {
		serverGCReceiptStepFunc = real
		if err := admitReceiptPass(nil, nil, resume); err != nil {
			t.Fatal(err)
		}
		if err := admitReceiptPass(nil, pending, resume); !errors.Is(err, pending) {
			t.Fatalf("missing transaction fence: %v", err)
		}
		if err := admitReceiptPass(pending, nil, resume); !errors.Is(err, pending) {
			t.Fatalf("missing import fence: %v", err)
		}
		serverGCReceiptStepFunc = func(st servergcreceipt.State, e servergcreceipt.Event, p servergcreceipt.Params) (servergcreceipt.State, bool) {
			after, ok := real(st, e, p)
			return after, !ok
		}
		if err := admitReceiptPass(nil, nil, resume); err == nil {
			t.Fatal("ignored kernel refusal")
		}
		if err := admitReceiptPass(nil, pending, resume); err == nil || errors.Is(err, pending) {
			t.Fatal("ignored inconsistent admission")
		}
	}
}

func TestPolicyAndBindingAdmissionFacts(t *testing.T) {
	f := newPolicyFixture(t, Hooks{})
	p := f.policyProject()
	steps, mu := attachPolicyObserver(f.srv)
	for _, client := range []string{"", "client"} {
		result := p.putPolicy(receiptScope{key: "reusable"}, api.PolicyWrite{Values: []byte("{}")}, "Author", client)
		var apiErr *api.Error
		if !errors.As(result.err, &apiErr) || apiErr.Code != api.CodeInvalidRequest || (client == "") != strings.Contains(apiErr.Message, api.HeaderClientID) {
			t.Fatalf("client %q: %v", client, result.err)
		}
		mu.Lock()
		last := (*steps)[len(*steps)-1]
		mu.Unlock()
		admission, ok := last.event.(projectpolicy.AdmitPut)
		if !ok || last.ok || admission.ClientValid != (client != "") || admission.ValuesValid {
			t.Fatalf("bad admission %+v", last)
		}
	}
	if policy, audit := f.files(); len(policy)+len(audit) != 0 {
		t.Fatal("validation refusal wrote policy data")
	}
	if _, err := f.put("reusable", 0, policyValues("main-only")); err != nil {
		t.Fatal(err)
	}
	bindings, lock := attachBindingObserver(f.srv)
	for _, remote := range []string{"", "https://example.invalid/project.git"} {
		q := &project{server: f.srv, info: api.Project{Name: "example", Remote: remote}}
		if err := q.requireBoundForStartOrder(); (err != nil) != (remote == "") {
			t.Fatalf("remote %q: %v", remote, err)
		}
		lock.Lock()
		last := (*bindings)[len(*bindings)-1]
		lock.Unlock()
		if _, ok := last.event.(projectbinding.AllowStartHost); !ok || last.ok != (remote != "") {
			t.Fatalf("missing binding decision: %+v", last)
		}
	}
}
