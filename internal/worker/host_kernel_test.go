package worker

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/statemachine/workerguards"
)

func TestWorkerGuardsHostAndLifecycleRefinement(t *testing.T) {
	// Refusal-unchanged negative control: out-of-range enum leaves state unchanged.
	initState := workerguards.Initial(workerGuardParams)
	if next, ok := workerguards.Step(initState, workerguards.HostTakeOrder{
		SameTarget: true,
		State:      workerguards.HostOrderState(workerguards.HostOrderStateCount),
	}, workerGuardParams); ok || next != initState {
		t.Fatalf("out-of-range HostTakeOrder must refuse unchanged: ok=%v next=%+v", ok, next)
	}

	// HostTakeOrder skips foreign targets regardless of state.
	for _, st := range []string{api.StartOrderPending, api.StartOrderAccepted, api.StartOrderFailed, api.StartOrderStarted} {
		if got := evalHostTakeOrder(api.StartOrder{TargetClientID: "c-other", State: st}, "c-mine"); got != workerguards.HostTakeActionSkip {
			t.Fatalf("foreign target state=%s got=%v want Skip", st, got)
		}
	}
	if got := evalHostTakeOrder(api.StartOrder{TargetClientID: "c-mine", State: api.StartOrderPending}, "c-mine"); got != workerguards.HostTakeActionAcceptThenQueue {
		t.Fatalf("pending same-target got=%v want AcceptThenQueue", got)
	}
	if got := evalHostTakeOrder(api.StartOrder{TargetClientID: "c-mine", State: api.StartOrderAccepted}, "c-mine"); got != workerguards.HostTakeActionQueueAccepted {
		t.Fatalf("accepted same-target got=%v want QueueAccepted", got)
	}

	// HostQueueOrder runs accepted orders once per process and retries due outcomes.
	if got := evalHostQueueOrder(true, false, false, false, false); got != workerguards.HostQueueActionQueueStart {
		t.Fatalf("new accepted order got=%v want QueueStart", got)
	}
	if got := evalHostQueueOrder(true, true, false, false, false); got != workerguards.HostQueueActionSkip {
		t.Fatalf("already-known accepted order without outcome got=%v want Skip", got)
	}
	if got := evalHostQueueOrder(true, true, true, false, true); got != workerguards.HostQueueActionQueueReport {
		t.Fatalf("known order with due unqueued outcome got=%v want QueueReport", got)
	}
	if got := evalHostQueueOrder(true, true, true, true, true); got != workerguards.HostQueueActionSkip {
		t.Fatalf("already-queued outcome got=%v want Skip", got)
	}

	// HostRunPrecheck only aborts on confirmed non-accepted read; read errors proceed.
	if got := evalHostRunPrecheck(true, false); got != workerguards.HostRunActionAbort {
		t.Fatalf("confirmed non-accepted precheck got=%v want Abort", got)
	}
	if got := evalHostRunPrecheck(false, false); got != workerguards.HostRunActionProceed {
		t.Fatalf("failed precheck read got=%v want Proceed", got)
	}

	// HostSettleInspect drops bound, non-accepted, and not-found orders; never reports fail on bound.
	if got := evalHostSettleInspect(nil, api.StartOrder{State: api.StartOrderAccepted, Generation: 1}); got != workerguards.HostSettleReadDrop {
		t.Fatalf("bound accepted order got=%v want Drop", got)
	}
	if got := evalHostSettleInspect(nil, api.StartOrder{State: api.StartOrderAccepted, Generation: 0}); got != workerguards.HostSettleReadReportFail {
		t.Fatalf("unbound accepted order got=%v want ReportFail", got)
	}
	if got := evalHostSettleInspect(&api.Error{Status: 404, Code: api.CodeNotFound}, api.StartOrder{}); got != workerguards.HostSettleReadDrop {
		t.Fatalf("not_found settle read got=%v want Drop", got)
	}
	if got := evalHostSettleInspect(errors.New("network"), api.StartOrder{}); got != workerguards.HostSettleReadRetryBackoff {
		t.Fatalf("transient settle read got=%v want RetryBackoff", got)
	}

	// HostSettleFailResult distinguishes 2xx, not_found, and transient retry.
	if got := evalHostSettleFailResult(nil); got != workerguards.HostSettlePostDropLogged {
		t.Fatalf("2xx fail report got=%v want DropLogged", got)
	}
	if got := evalHostSettleFailResult(&api.Error{Status: 404, Code: api.CodeNotFound}); got != workerguards.HostSettlePostDropSilent {
		t.Fatalf("not_found fail report got=%v want DropSilent", got)
	}
	if got := evalHostSettleFailResult(&api.Error{Status: 503, Code: api.CodeNotReady}); got != workerguards.HostSettlePostRetryBackoff {
		t.Fatalf("503 fail report got=%v want RetryBackoff", got)
	}
}

func TestHostAgentTakeOrdersAndSettleThroughKernel(t *testing.T) {
	var mu sync.Mutex
	var traces []workerKernelTrace
	restore := setWorkerKernelObserver(func(tr workerKernelTrace) {
		mu.Lock()
		traces = append(traces, tr)
		mu.Unlock()
	})
	defer restore()

	var acceptCalls, failCalls, readCalls atomic.Int32
	orderState := api.StartOrderAccepted
	var orderGen uint64
	var failErrCode string
	var stateMu sync.Mutex

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/projects/p-1/start-orders/so-1/accept":
			acceptCalls.Add(1)
			_ = json.NewEncoder(w).Encode(api.StartOrder{ID: "so-1", ProjectID: "p-1", TaskID: "20261211-t-task", TargetClientID: "c-host", State: api.StartOrderAccepted})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/projects/p-1/start-orders/so-1":
			readCalls.Add(1)
			stateMu.Lock()
			st, gen := orderState, orderGen
			stateMu.Unlock()
			_ = json.NewEncoder(w).Encode(api.StartOrder{ID: "so-1", ProjectID: "p-1", TaskID: "20261211-t-task", TargetClientID: "c-host", State: st, Generation: gen})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/projects/p-1/start-orders/so-1/fail":
			failCalls.Add(1)
			stateMu.Lock()
			code := failErrCode
			stateMu.Unlock()
			if code != "" {
				w.WriteHeader(http.StatusServiceUnavailable)
				_ = json.NewEncoder(w).Encode(api.Error{Status: http.StatusServiceUnavailable, Code: code, Message: "unavailable"})
				return
			}
			_ = json.NewEncoder(w).Encode(api.StartOrder{ID: "so-1", ProjectID: "p-1", TaskID: "20261211-t-task", TargetClientID: "c-host", State: api.StartOrderFailed})
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()

	cl, err := client.New(ts.URL, "c-host")
	if err != nil {
		t.Fatal(err)
	}
	cl.Retries = 0
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	now := time.Unix(1000, 0)
	agent := &hostAgent{
		o:        Options{Home: t.TempDir(), Logger: logger, Now: func() time.Time { return now }},
		log:      logger,
		queue:    make(chan queuedOrder, 8),
		known:    map[string]string{},
		outcomes: map[string]*orderOutcome{},
	}

	// Foreign order skipped; own pending order accepted and queued once.
	orders := []api.StartOrder{
		{ID: "so-foreign", ProjectID: "p-1", TaskID: "20261211-f-task", TargetClientID: "c-other", State: api.StartOrderPending},
		{ID: "so-1", ProjectID: "p-1", TaskID: "20261211-t-task", TargetClientID: "c-host", State: api.StartOrderPending},
	}
	if agent.takeOrders(t.Context(), logger, cl, orders) {
		t.Fatal("takeOrders unexpectedly reported acceptance failure")
	}
	if acceptCalls.Load() != 1 || len(agent.queue) != 1 {
		t.Fatalf("acceptCalls=%d queue=%d want 1, 1", acceptCalls.Load(), len(agent.queue))
	}
	<-agent.queue

	// Repeat heartbeat with accepted order does not queue a second start in this process.
	acceptedOrders := []api.StartOrder{
		{ID: "so-1", ProjectID: "p-1", TaskID: "20261211-t-task", TargetClientID: "c-host", State: api.StartOrderAccepted},
	}
	agent.takeOrders(t.Context(), logger, cl, acceptedOrders)
	if len(agent.queue) != 0 {
		t.Fatalf("known accepted order must not queue a second start: len=%d", len(agent.queue))
	}

	// Pending outcome kept on transient 503 with growing backoff, then re-queued when due.
	stateMu.Lock()
	failErrCode = api.CodeNotReady
	stateMu.Unlock()
	agent.fail(t.Context(), logger, cl.Project("p-1"), acceptedOrders[0], "start_failed", "boom")
	if failCalls.Load() != 1 {
		t.Fatalf("failCalls=%d want 1", failCalls.Load())
	}
	agent.mu.Lock()
	out := agent.outcomes["so-1"]
	if out == nil || out.backoff != minReportBackoff {
		agent.mu.Unlock()
		t.Fatalf("expected outcome with initial backoff %v, got %+v", minReportBackoff, out)
	}
	due := out.due
	agent.mu.Unlock()
	if !due.Equal(now.Add(minReportBackoff)) {
		t.Fatalf("retry scheduled outside injected clock: %s", due)
	}
	now = due.Add(-time.Nanosecond)
	agent.takeOrders(t.Context(), logger, cl, acceptedOrders)
	if len(agent.queue) != 0 {
		t.Fatal("queued before injected deadline")
	}
	now = due

	agent.takeOrders(t.Context(), logger, cl, acceptedOrders)
	if len(agent.queue) != 1 {
		t.Fatalf("due outcome must queue report retry: len=%d", len(agent.queue))
	}
	if q := <-agent.queue; !q.report {
		t.Fatalf("expected queued report retry, got start")
	}

	// Retry settle once 503 clears succeeds, transitions order to failed, and drops outcome.
	stateMu.Lock()
	failErrCode = ""
	stateMu.Unlock()
	agent.settle(t.Context(), logger, cl.Project("p-1"), "so-1")
	if failCalls.Load() != 2 {
		t.Fatalf("retry settle must send second FailStartOrder: failCalls=%d want 2", failCalls.Load())
	}
	agent.mu.Lock()
	_, stillPendingAfterRetry := agent.outcomes["so-1"]
	agent.mu.Unlock()
	if stillPendingAfterRetry {
		t.Fatal("successful retry settle must drop pending outcome")
	}

	// Once the server shows Generation != 0 (bound to a claim), settle drops outcome without calling FailStartOrder.
	stateMu.Lock()
	orderGen = 1
	stateMu.Unlock()
	agent.mu.Lock()
	agent.outcomes["so-1"] = &orderOutcome{failure: api.StartOrderFailure{Code: "start_failed", Message: "boom"}, key: "k-bound"}
	agent.mu.Unlock()
	beforeFailCalls := failCalls.Load()
	agent.settle(t.Context(), logger, cl.Project("p-1"), "so-1")
	if failCalls.Load() != beforeFailCalls {
		t.Fatalf("bound order must not call FailStartOrder: before=%d after=%d", beforeFailCalls, failCalls.Load())
	}
	agent.mu.Lock()
	_, stillPending := agent.outcomes["so-1"]
	agent.mu.Unlock()
	if stillPending {
		t.Fatal("bound order outcome must be dropped")
	}

	// Started order (e.g. crash cut between server ExecutionConfirm and local complete receipt)
	// aborts in run() precheck without ever invoking StartExecutable.
	var execCalls atomic.Int32
	agent.o.StartExecutable = func() (string, error) {
		execCalls.Add(1)
		return "/bin/false", nil
	}
	stateMu.Lock()
	orderState = api.StartOrderStarted
	orderGen = 1
	stateMu.Unlock()
	agent.run(t.Context(), cl, acceptedOrders[0])
	if execCalls.Load() != 0 {
		t.Fatalf("started order must abort in HostRunPrecheck before launching child: execCalls=%d", execCalls.Load())
	}

	mu.Lock()
	sawTake, sawQueue, sawPrecheckAbort, sawSettleRead, sawSettlePost := false, false, false, false, false
	for _, tr := range traces {
		switch tr.Event.(type) {
		case workerguards.HostTakeOrder:
			sawTake = true
		case workerguards.HostQueueOrder:
			sawQueue = true
		case workerguards.HostRunPrecheck:
			if st, ok := tr.Expected.(workerguards.State); ok && st.RunAction == workerguards.HostRunActionAbort {
				sawPrecheckAbort = true
			}
		case workerguards.HostSettleInspect:
			sawSettleRead = true
		case workerguards.HostSettleFailResult:
			sawSettlePost = true
		}
	}
	mu.Unlock()
	if !sawTake || !sawQueue || !sawPrecheckAbort || !sawSettleRead || !sawSettlePost {
		t.Fatalf("expected all host kernel events observed: take=%v queue=%v precheckAbort=%v settleRead=%v settlePost=%v",
			sawTake, sawQueue, sawPrecheckAbort, sawSettleRead, sawSettlePost)
	}
}

func TestRenewTwoStageLazinessAndStandingNoKill(t *testing.T) {
	// Task revision_conflict retries directly without inspecting view.
	if got := evalRenewInitial(&api.Error{Status: 409, Code: api.CodeRevisionConflict}, ""); got != workerguards.RenewFirstActionRetry {
		t.Fatalf("task revision_conflict got=%v want Retry", got)
	}
	// Integration revision_conflict inspects view.
	if got := evalRenewInitial(&api.Error{Status: 409, Code: api.CodeRevisionConflict}, "integration"); got != workerguards.RenewFirstActionInspectView {
		t.Fatalf("integration revision_conflict got=%v want InspectView", got)
	}
	// Same-generation standing claim (active or lapsed) without revision_conflict never marks lost.
	for _, st := range []string{api.ClaimActive, api.ClaimLapsed} {
		view := &api.ClaimView{Generation: 3, Status: st}
		got := evalRenewViewCheck(nil, view, 3, &api.Error{Status: 409, Code: api.CodeLeaseInvalid})
		if got != workerguards.RenewViewActionRetryStillStanding {
			t.Fatalf("same-gen standing (%s) got=%v want RetryStillStanding", st, got)
		}
	}
	// Integration revision_conflict marks lost even if the claim view still stands at the same generation.
	if got := evalRenewViewCheck(nil, &api.ClaimView{Generation: 3, Status: api.ClaimActive}, 3, &api.Error{Status: 409, Code: api.CodeRevisionConflict}); got != workerguards.RenewViewActionMarkLost {
		t.Fatalf("integration revision_conflict on standing view got=%v want MarkLost", got)
	}
	// Same-generation released claim removes credential.
	if got := evalRenewViewCheck(nil, &api.ClaimView{Generation: 3, Status: api.ClaimReleased}, 3, &api.Error{Status: 409, Code: api.CodeLeaseInvalid}); got != workerguards.RenewViewActionRemoveReleased {
		t.Fatalf("same-gen released got=%v want RemoveReleased", got)
	}
	// Non-not_found lookup error retries rather than marking lost.
	if got := evalRenewViewCheck(errors.New("timeout"), nil, 3, &api.Error{Status: 409, Code: api.CodeLeaseInvalid}); got != workerguards.RenewViewActionRetry {
		t.Fatalf("transient lookup error got=%v want Retry", got)
	}
}

func TestStopReadyPreLazySkipAndPostRetrySeal(t *testing.T) {
	home := t.TempDir()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	cred := remote.Credential{
		ServerURL:   "http://127.0.0.1:7979",
		ClientID:    "c-host",
		ProjectID:   "p-1",
		TaskID:      "20261211-stop-task",
		ExecutionID: "x-stop-1",
		Generation:  1,
		Token:       "tok-1",
		Window:      "tmux:%1",
		Session:     "codex sess-1",
		Lost:        true,
	}
	if err := remote.WriteCredential(home, cred); err != nil {
		t.Fatal(err)
	}

	var readyCalls, stopCalls atomic.Int32
	prevStop, prevReady := StopAgent, StopAgentReady
	StopAgent = func(context.Context, AgentAddress) error {
		stopCalls.Add(1)
		return nil
	}
	StopAgentReady = func(AgentAddress) error {
		readyCalls.Add(1)
		return exec.ErrNotFound
	}
	defer func() { StopAgent, StopAgentReady = prevStop, prevReady }()

	env := &environment{}
	w := &loop{
		o:          Options{Home: home, Logger: logger},
		env:        env,
		instance:   "inst-1",
		deliveries: map[credentialKey]*deliveryScope{},
		replays:    map[credentialKey]*replayTable{},
	}

	// First call: lookup runs once, returns ErrNotFound, writes not-run without sealing StopAttempts.
	w.stopLost(t.Context(), logger, cred)
	if readyCalls.Load() != 1 || stopCalls.Load() != 0 {
		t.Fatalf("after first not-found: readyCalls=%d stopCalls=%d want 1, 0", readyCalls.Load(), stopCalls.Load())
	}
	creds, err := remote.Credentials(home)
	if err != nil || len(creds) != 1 {
		t.Fatalf("read credentials: len=%d err=%v", len(creds), err)
	}
	if len(creds[0].StopAttempts) != 0 || !creds[0].StopUnfinished() {
		t.Fatalf("first not-run must leave StopAttempts empty and StopUnfinished=true: %+v", creds[0])
	}

	// Second call in same worker instance with unadvanced PATH: StopReadyPre defers BEFORE calling StopAgentReady.
	w.stopLost(t.Context(), logger, creds[0])
	if readyCalls.Load() != 1 {
		t.Fatalf("same-instance unadvanced PATH must skip StopAgentReady lookup: readyCalls=%d want 1", readyCalls.Load())
	}

	// Advance PATH generation (or switch worker instance): retry runs StopAgentReady and seals StopAttempts + unresolved.
	w.instance = "inst-2"
	w.stopLost(t.Context(), logger, creds[0])
	if readyCalls.Load() != 2 || stopCalls.Load() != 0 {
		t.Fatalf("after retry not-found: readyCalls=%d stopCalls=%d want 2, 0", readyCalls.Load(), stopCalls.Load())
	}
	creds, err = remote.Credentials(home)
	if err != nil || len(creds) != 1 {
		t.Fatalf("read sealed credentials: len=%d err=%v", len(creds), err)
	}
	if len(creds[0].StopAttempts) != 1 || creds[0].StopUnfinished() {
		t.Fatalf("retry not-found must seal StopAttempts and clear StopUnfinished: %+v", creds[0])
	}

	// Third call after seal: StopLostGate skips permanently.
	w.stopLost(t.Context(), logger, creds[0])
	if readyCalls.Load() != 2 || stopCalls.Load() != 0 {
		t.Fatalf("sealed credential must never lookup or stop again: readyCalls=%d stopCalls=%d", readyCalls.Load(), stopCalls.Load())
	}
}
