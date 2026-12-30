package worker

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/hooks"
	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/server"
	"github.com/dualface/kander/v2/internal/statemachine/workerguards"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

func TestWorkerGuardsHostAndLifecycleRefinement(t *testing.T) {

	initState := workerguards.Initial(workerGuardParams)
	next, ok := workerguards.Step(initState, workerguards.HostTakeOrder{SameTarget: true, State: workerguards.HostOrderState(workerguards.HostOrderStateCount)}, workerGuardParams)
	testassert.False(t, ok || next != initState, "out-of-range HostTakeOrder must refuse unchanged: ok=%v next=%+v", ok, next)

	for _, st := range []string{api.StartOrderPending, api.StartOrderAccepted, api.StartOrderFailed, api.StartOrderStarted} {
		got := evalHostTakeOrder(api.StartOrder{TargetClientID: "c-other", State: st}, "c-mine")
		testassert.False(t, got != workerguards.HostTakeActionSkip, "foreign target state=%s got=%v want Skip", st, got)
	}
	testassert.Eq(t, evalHostTakeOrder(api.StartOrder{TargetClientID: "c-mine", State: api.StartOrderPending}, "c-mine"), workerguards.HostTakeActionAcceptThenQueue, "pending same-target")
	testassert.Eq(t, evalHostTakeOrder(api.StartOrder{TargetClientID: "c-mine", State: api.StartOrderAccepted}, "c-mine"), workerguards.HostTakeActionQueueAccepted, "accepted same-target")
	testassert.Eq(

		t, evalHostQueueOrder(true, false, false, false, false), workerguards.HostQueueActionQueueStart, "new accepted order")
	testassert.Eq(t, evalHostQueueOrder(true, true, false, false, false), workerguards.HostQueueActionSkip, "already-known accepted order without outcome")
	testassert.Eq(t, evalHostQueueOrder(true, true, true, false, true), workerguards.HostQueueActionQueueReport, "known order with due unqueued outcome")
	testassert.Eq(t, evalHostQueueOrder(true, true, true, true, true), workerguards.HostQueueActionSkip, "already-queued outcome")
	testassert.Eq(

		t, evalHostRunPrecheck(true, false), workerguards.HostRunActionAbort, "confirmed non-accepted precheck")
	testassert.Eq(t, evalHostRunPrecheck(false, false), workerguards.HostRunActionProceed, "failed precheck read")
	testassert.Eq(

		t, evalHostSettleInspect(nil, api.StartOrder{State: api.StartOrderAccepted, Generation: 1}), workerguards.HostSettleReadDrop, "bound accepted order")
	testassert.Eq(t, evalHostSettleInspect(nil, api.StartOrder{State: api.StartOrderAccepted, Generation: 0}), workerguards.HostSettleReadReportFail, "unbound accepted order")
	testassert.Eq(t, evalHostSettleInspect(&api.Error{Status: 404, Code: api.CodeNotFound}, api.StartOrder{}), workerguards.HostSettleReadDrop, "not_found settle read")
	testassert.Eq(t, evalHostSettleInspect(errors.New("network"), api.StartOrder{}), workerguards.HostSettleReadRetryBackoff, "transient settle read")
	testassert.Eq(

		t, evalHostSettleFailResult(nil), workerguards.HostSettlePostDropLogged, "2xx fail report")
	testassert.Eq(t, evalHostSettleFailResult(&api.Error{Status: 404, Code: api.CodeNotFound}), workerguards.HostSettlePostDropSilent, "not_found fail report")
	testassert.Eq(t, evalHostSettleFailResult(&api.Error{Status: 503, Code: api.CodeNotReady}), workerguards.HostSettlePostRetryBackoff, "503 fail report")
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
	testassert.NoErr(t, err)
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

	orders := []api.StartOrder{
		{ID: "so-foreign", ProjectID: "p-1", TaskID: "20261211-f-task", TargetClientID: "c-other", State: api.StartOrderPending},
		{ID: "so-1", ProjectID: "p-1", TaskID: "20261211-t-task", TargetClientID: "c-host", State: api.StartOrderPending},
	}
	testassert.False(t, agent.takeOrders(t.Context(), logger, cl, orders), "takeOrders unexpectedly reported acceptance failure")
	if acceptCalls.Load() != 1 || len(agent.queue) != 1 {
		t.Fatalf("acceptCalls=%d queue=%d want 1, 1", acceptCalls.Load(), len(agent.queue))
	}
	<-agent.queue

	acceptedOrders := []api.StartOrder{
		{ID: "so-1", ProjectID: "p-1", TaskID: "20261211-t-task", TargetClientID: "c-host", State: api.StartOrderAccepted},
	}
	agent.takeOrders(t.Context(), logger, cl, acceptedOrders)
	testassert.Eq(t, len(agent.queue), 0, "known accepted order must not queue a second start: len")

	stateMu.Lock()
	failErrCode = api.CodeNotReady
	stateMu.Unlock()
	agent.fail(t.Context(), logger, cl.Project("p-1"), acceptedOrders[0], "start_failed", "boom")
	testassert.Eq(t, failCalls.Load(), 1, "failCalls")
	agent.mu.Lock()
	out := agent.outcomes["so-1"]
	if out == nil || out.backoff != minReportBackoff {
		agent.mu.Unlock()
		t.Fatalf("expected outcome with initial backoff %v, got %+v", minReportBackoff, out)
	}
	due := out.due
	agent.mu.Unlock()
	testassert.True(t, due.Equal(now.Add(minReportBackoff)), "retry scheduled outside injected clock: %s", due)
	now = due.Add(-time.Nanosecond)
	agent.takeOrders(t.Context(), logger, cl, acceptedOrders)
	testassert.Eq(t, len(agent.queue), 0, "queued before injected deadline")
	now = due

	agent.takeOrders(t.Context(), logger, cl, acceptedOrders)
	testassert.Eq(t, len(agent.queue), 1, "due outcome must queue report retry: len")
	q := <-agent.queue
	testassert.True(t, q.report, "expected queued report retry, got start")

	stateMu.Lock()
	failErrCode = ""
	stateMu.Unlock()
	agent.settle(t.Context(), logger, cl.Project("p-1"), "so-1")
	testassert.Eq(t, failCalls.Load(), 2, "retry settle must send second FailStartOrder: failCalls")
	agent.mu.Lock()
	_, stillPendingAfterRetry := agent.outcomes["so-1"]
	agent.mu.Unlock()
	testassert.False(t, stillPendingAfterRetry, "successful retry settle must drop pending outcome")

	stateMu.Lock()
	orderGen = 1
	stateMu.Unlock()
	agent.mu.Lock()
	agent.outcomes["so-1"] = &orderOutcome{failure: api.StartOrderFailure{Code: "start_failed", Message: "boom"}, key: "k-bound"}
	agent.mu.Unlock()
	beforeFailCalls := failCalls.Load()
	agent.settle(t.Context(), logger, cl.Project("p-1"), "so-1")
	testassert.Eq(t, failCalls.Load(), beforeFailCalls, "bound order must not call FailStartOrder: before")
	agent.mu.Lock()
	_, stillPending := agent.outcomes["so-1"]
	agent.mu.Unlock()
	testassert.False(t, stillPending, "bound order outcome must be dropped")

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
	testassert.Eq(t, execCalls.Load(), 0, "started order must abort in HostRunPrecheck before launching child: execCalls")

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
	testassert.False(t, !sawTake || !sawQueue || !sawPrecheckAbort || !sawSettleRead || !sawSettlePost, "expected all host kernel events observed: take=%v queue=%v precheckAbort=%v settleRead=%v settlePost=%v", sawTake, sawQueue, sawPrecheckAbort, sawSettleRead, sawSettlePost)
}

func TestRenewTwoStageLazinessAndStandingNoKill(t *testing.T) {
	testassert.
		Eq(t, evalRenewInitial(&api.Error{Status: 409, Code: api.CodeRevisionConflict}, ""), workerguards.RenewFirstActionRetry, "task revision_conflict")
	testassert.Eq(

		t, evalRenewInitial(&api.Error{Status: 409, Code: api.CodeRevisionConflict}, "integration"), workerguards.RenewFirstActionInspectView, "integration revision_conflict")

	for _, st := range []string{api.ClaimActive, api.ClaimLapsed} {
		view := &api.ClaimView{Generation: 3, Status: st}
		got := evalRenewViewCheck(nil, view, 3, &api.Error{Status: 409, Code: api.CodeLeaseInvalid})
		testassert.Eq(t, got, workerguards.RenewViewActionRetryStillStanding, "same-gen standing (%s) got=%v want RetryStillStanding", st, got)
	}
	testassert.
		Eq(t, evalRenewViewCheck(nil, &api.ClaimView{Generation: 3, Status: api.ClaimActive}, 3, &api.Error{Status: 409, Code: api.CodeRevisionConflict}), workerguards.RenewViewActionMarkLost, "integration revision_conflict on standing view")
	testassert.Eq(

		t, evalRenewViewCheck(nil, &api.ClaimView{Generation: 3, Status: api.ClaimReleased}, 3, &api.Error{Status: 409, Code: api.CodeLeaseInvalid}), workerguards.RenewViewActionRemoveReleased, "same-gen released")
	testassert.Eq(

		t, evalRenewViewCheck(errors.New("timeout"), nil, 3, &api.Error{Status: 409, Code: api.CodeLeaseInvalid}), workerguards.RenewViewActionRetry, "transient lookup")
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
	testassert.NoErr(t, remote.WriteCredential(home, cred))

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

	w.stopLost(t.Context(), logger, cred)
	if readyCalls.Load() != 1 || stopCalls.Load() != 0 {
		t.Fatalf("after first not-found: readyCalls=%d stopCalls=%d want 1, 0", readyCalls.Load(), stopCalls.Load())
	}
	creds, err := remote.Credentials(home)
	testassert.False(t, err != nil || len(creds) != 1, "read credentials: len=%d err=%v", len(creds), err)
	if len(creds[0].StopAttempts) != 0 || !creds[0].StopUnfinished() {
		t.Fatalf("first not-run must leave StopAttempts empty and StopUnfinished=true: %+v", creds[0])
	}

	w.stopLost(t.Context(), logger, creds[0])
	testassert.Eq(t, readyCalls.Load(), 1, "same-instance unadvanced PATH must skip StopAgentReady lookup: readyCalls")

	w.instance = "inst-2"
	w.stopLost(t.Context(), logger, creds[0])
	if readyCalls.Load() != 2 || stopCalls.Load() != 0 {
		t.Fatalf("after retry not-found: readyCalls=%d stopCalls=%d want 2, 0", readyCalls.Load(), stopCalls.Load())
	}
	creds, err = remote.Credentials(home)
	testassert.False(t, err != nil || len(creds) != 1, "read sealed credentials: len=%d err=%v", len(creds), err)
	if len(creds[0].StopAttempts) != 1 || creds[0].StopUnfinished() {
		t.Fatalf("retry not-found must seal StopAttempts and clear StopUnfinished: %+v", creds[0])
	}

	w.stopLost(t.Context(), logger, creds[0])
	if readyCalls.Load() != 2 || stopCalls.Load() != 0 {
		t.Fatalf("sealed credential must never lookup or stop again: readyCalls=%d stopCalls=%d", readyCalls.Load(), stopCalls.Load())
	}
}

func TestStartEnvironmentOfAnOrder(t *testing.T) {
	t.Setenv(process.EnvExecutionID, "exec-1")
	t.Setenv(process.EnvCoordinatorExecutionID, "exec-2")
	t.Setenv(process.EnvManaged, "1")
	t.Setenv("PATH", "/worker/bin")
	t.Setenv("KANDER_KEEP", "kept")
	record := remote.HostRecord{Scan: &remote.HostScan{Path: "/scanned/bin"}}
	scan := remote.ProjectScan{Agents: []remote.AgentScan{{Name: "claude", Env: map[string]string{"CLAUDE_CONFIG_DIR": "/accounts/two"}}}}
	env := startEnvironment("/client/home", "so-1", record, scan, os.Environ(), envSourceScanPath)
	for _, want := range []string{"PATH=/scanned/bin", "CLAUDE_CONFIG_DIR=/accounts/two", remote.EnvClientHome + "=/client/home", process.EnvStartOrder + "=so-1", "KANDER_KEEP=kept"} {
		testassert.True(t, slices.Contains(env, want), "%s missing from %v", want, env)
	}
	for _, entry := range env {
		name, _, _ := strings.Cut(entry, "=")
		testassert.False(t, name == process.EnvExecutionID || name == process.EnvCoordinatorExecutionID || name == process.EnvManaged || entry == "PATH=/worker/bin", "%s reached the start", entry)
	}
	got := startArguments(api.StartOrder{TaskID: "20261128-x-task", Agent: "codex", Launcher: "tmux-session"})
	testassert.True(t, slices.Equal(got, []string{"start", "--json", "--agent", "codex", "--launcher", "tmux-session", "20261128-x-task"}), "arguments = %v", got)
}

func TestStartOrderAuthEnvironmentPropagation(t *testing.T) {
	record := remote.HostRecord{}
	scan := remote.ProjectScan{}
	base := []string{"PATH=/usr/bin", process.EnvStartAuth + "=sa-inherited"}

	cases := []struct {
		name     string
		order    api.StartOrder
		wantAuth string
	}{
		{
			name:     "non-shared ordinary order without explicit launcher passes KANDER_START_AUTH",
			order:    api.StartOrder{ID: "so-1", AuthorizationID: "sa-1234", Shared: false, Launcher: ""},
			wantAuth: "sa-1234",
		},
		{
			name:     "shared order never passes KANDER_START_AUTH",
			order:    api.StartOrder{ID: "so-2", AuthorizationID: "sa-1234", Shared: true, Launcher: ""},
			wantAuth: "",
		},
		{
			name:     "order with explicit launcher never passes KANDER_START_AUTH",
			order:    api.StartOrder{ID: "so-3", AuthorizationID: "sa-1234", Shared: false, Launcher: "tmux-session"},
			wantAuth: "",
		},
		{
			name:     "order without authorization id never passes KANDER_START_AUTH",
			order:    api.StartOrder{ID: "so-4", AuthorizationID: "", Shared: false, Launcher: ""},
			wantAuth: "",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			auth := startOrderAuth(tc.order)
			testassert.Eq(t, auth, tc.wantAuth)
			env := startEnvironmentWithAuth("/client/home", tc.order.ID, auth, record, scan, base, envSourceScanPath)
			var seen []string
			for _, entry := range env {
				if name, val, ok := strings.Cut(entry, "="); ok && name == process.EnvStartAuth {
					seen = append(seen, val)
				}
			}
			if tc.wantAuth == "" {
				testassert.Len(t, seen, 0, "unexpected KANDER_START_AUTH in %v", env)
			} else {
				testassert.DeepEq(t, seen, []string{tc.wantAuth})
			}
		})
	}
}

func TestChildFailureTakesTheJSONError(t *testing.T) {
	exit := exec.Command("false").Run()
	code, message := childFailure([]byte("note\n{\"error\":{\"code\":\"held_by_other\",\"message\":\"task is already claimed\"}}\n"), exit)
	testassert.False(t, code != "held_by_other" || message != "task is already claimed", "code=%q message=%q", code, message)
	if code, message := childFailure([]byte("panic: boom\n"), exit); code != "start_failed" || message != "panic: boom" {
		t.Fatalf("plain failure code=%q message=%q", code, message)
	}
	if code, _ := childFailure(nil, errors.New("killed")); code != "start_not_finished" {
		t.Fatalf("unfinished code=%q", code)
	}
	if code, _ := childFailure(nil, nil); code != "" {
		t.Fatalf("a successful start reports %q", code)
	}
}

func TestCheckRegistration(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	srv, err := server.Open(server.Options{DataDir: t.TempDir(), Logger: logger})
	testassert.NoErr(t, err)
	defer srv.Close()
	h := httptest.NewServer(srv.Handler())
	defer h.Close()
	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))
	testassert.NoErr(t, testassert.ErrOf(config.Save(config.DefaultConfig())))
	c, err := client.New(h.URL, "c-0123456789ab-host")
	testassert.NoErr(t, err)
	testassert.NoErr(t, testassert.ErrOf(c.Register(t.Context(), "app", "https://example.invalid/app.git")))
	repo := filepath.Join(t.TempDir(), "app")
	for _, args := range [][]string{{"init", "-q", repo}, {"-C", repo, "remote", "add", "origin", "https://example.invalid/app.git"}} {
		out, err := exec.Command("git", args...).CombinedOutput()
		testassert.False(t, err != nil, "git %v: %v\n%s", args, err, out)
	}
	overlay := `{"server":{"url":"` + h.URL + `"},"project":{"name":"app"}}`
	testkit.WriteFile(t, filepath.Join(repo, config.OverlayFilename), overlay)
	reg := remote.ProjectRegistration{ServerURL: h.URL, Project: "app", Root: repo, RegisteredAt: time.Now()}
	home := t.TempDir()
	testassert.NoErr(t, remote.CheckRegistration(t.Context(), c, reg, home), "a valid registration")
	for name, change := range map[string]func(remote.ProjectRegistration) remote.ProjectRegistration{
		"missing directory": func(r remote.ProjectRegistration) remote.ProjectRegistration { r.Root += "-gone"; return r },
		"other project":     func(r remote.ProjectRegistration) remote.ProjectRegistration { r.Project = "other"; return r },
		"not a checkout":    func(r remote.ProjectRegistration) remote.ProjectRegistration { r.Root = t.TempDir(); return r },
	} {
		testassert.Err(t, remote.CheckRegistration(t.Context(), c, change(reg), home), "%s passed the check", name)
	}
	if out, err := exec.Command("git", "-C", repo, "remote", "set-url", "origin", "https://example.invalid/fork.git").CombinedOutput(); err != nil {
		t.Fatalf("git: %v\n%s", err, out)
	}
	var mismatch remote.RegistrationError
	if err := remote.CheckRegistration(t.Context(), c, reg, home); !errors.As(err, &mismatch) {
		t.Fatalf("another origin: %v", err)
	}
}

func TestHeartbeatLoopKeepsBackoffAndBoundsHourOfFailures(t *testing.T) {
	h := newHarness(t)
	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))
	testassert.NoErr(t, testassert.ErrOf(config.Save(config.DefaultConfig())))
	testassert.NoErr(

		t, remote.UpdateHostRecord(h.home, func(*remote.HostRecord) error { return nil }))
	url := h.http.URL
	h.partition()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	logs := &recording{}
	o := h.workerOptions()
	o.Version = func() string { return "test" }
	o.HeartbeatWait = time.Second
	var waits []time.Duration
	start := h.now()
	o.After = func(d time.Duration) <-chan time.Time {
		waits = append(waits, d)
		h.advance(d)
		if h.now().Sub(start) >= time.Hour {
			cancel()
		}
		ch := make(chan time.Time, 1)
		ch <- h.now()
		return ch
	}
	host := &hostAgent{o: o, log: slog.New(logs), workerID: "test-worker"}
	host.wg.Add(1)
	host.heartbeats(ctx, url)
	testassert.False(t, len(waits) < 5 || !slices.Equal(waits[:5], []time.Duration{5 * time.Second, 10 * time.Second, 20 * time.Second, 40 * time.Second, time.Minute}), "heartbeat backoff changed: %v", waits)
	testassert.Eq(t, len(logs.find(slog.LevelWarn, "host heartbeat failed")), 1, "first heartbeat failure logs")
	n := len(logs.find(slog.LevelWarn, "host heartbeat still failing"))
	testassert.False(t, n > 6, "hour summaries: %d", n)
}

func TestForgetServerEndsWorkerRenewalsAndOutage(t *testing.T) {
	h := newHarness(t)
	t.Setenv(remote.EnvClientHome, h.home)
	h.claimed("forgotten")
	logs := &recording{}
	h.loop.o.Logger = slog.New(logs)
	var calls atomic.Int64
	client.SetDefaultTransport(countRenewalsTransport{calls: &calls})
	defer client.SetDefaultTransport(nil)
	h.partition()
	h.advance(15 * time.Second)
	h.pass(t.Context())
	testassert.False(t, calls.Load() == 0 || len(h.loop.servers) == 0, "fixture did not enter outage")
	plan, err := remote.PlanServerForget(h.home, h.http.URL)
	testassert.NoErr(t, err)
	plan.Execute(t.Context())
	testassert.False(t, plan.Credentials.Removed != 1 || len(plan.Kept) != 0, "forget failed %+v", plan)
	before := calls.Load()
	h.advance(time.Second)
	h.pass(t.Context())
	h.advance(time.Hour)
	h.pass(t.Context())
	testassert.False(t, calls.Load() != before || len(h.loop.servers) != 0 || len(logs.find(slog.LevelWarn, "renewal server still unreachable")) != 0, "removed server still renews or logs")
}

func TestForgetServerCancelsHostHeartbeatAtRescan(t *testing.T) {
	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))
	testassert.NoErr(t, testassert.ErrOf(config.Save(config.DefaultConfig())))

	started := make(chan struct{}, 1)
	cancelled := make(chan struct{}, 1)
	h := newHarnessWrapped(t, 0, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodPost && r.URL.Path == "/api/v1/hosts/heartbeat" {
				io.Copy(io.Discard, r.Body)
				select {
				case started <- struct{}{}:
				default:
				}
				<-r.Context().Done()
				select {
				case cancelled <- struct{}{}:
				default:
				}
				return
			}
			next.ServeHTTP(w, r)
		})
	})
	t.Setenv(remote.EnvClientHome, h.home)
	testassert.NoErr(t, testassert.ErrOf(remote.RegisterProject(h.home, h.http.URL, api.ProjectID("test"), "test", t.TempDir(), h.now())))
	h.loop.o.AcceptOrders = true
	h.loop.o.Version = func() string { return "dev" }
	h.loop.o.HeartbeatWait = time.Second
	h.loop.o.HostRescan = 20 * time.Millisecond
	stop := h.loop.startHostAgent(t.Context())
	defer stop()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("no heartbeat")
	}
	plan, err := remote.PlanServerForget(h.home, h.http.URL)
	testassert.NoErr(t, err)
	plan.Execute(t.Context())
	testassert.Eq(t, plan.HostRegistrations.Removed, 1, "registration not removed")
	select {
	case <-cancelled:
	case <-time.After(10 * h.loop.o.HostRescan):
		t.Fatal("heartbeat not cancelled on rescan")
	}
	select {
	case <-started:
		t.Fatal("heartbeat restarted after forget")
	case <-time.After(2 * h.loop.o.HostRescan):
	}
}

func TestHostRegistrationComparesLocalIdentity(t *testing.T) {
	srv, err := server.Open(server.Options{DataDir: t.TempDir(), Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	testassert.NoErr(t, err)
	defer srv.Close()
	hs := httptest.NewServer(srv.Handler())
	defer hs.Close()
	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))
	testassert.NoErr(t, testassert.ErrOf(config.Save(config.DefaultConfig())))
	home := filepath.Join(t.TempDir(), "client")
	id, err := remote.ClientID(home)
	testassert.NoErr(t, err)
	c, err := client.New(hs.URL, id)
	testassert.NoErr(t, err)
	repo := t.TempDir()
	out, err := exec.CommandContext(t.Context(), "git", "init", "-q", repo).CombinedOutput()
	testassert.False(t, err != nil, "init %s %v", out, err)
	binding, err := remote.ResolveRepositoryBinding(t.Context(), home, repo, true)
	testassert.NoErr(t, err)
	testassert.NoErr(t, testassert.ErrOf(c.RegisterBinding(t.Context(), api.RegisterProject{Name: "local-host", Local: binding.Local, Mode: "local"})))
	overlay := `{"server":{"url":"` + hs.URL + `"},"project":{"name":"local-host"}}`
	testassert.NoErr(t, os.WriteFile(filepath.Join(repo, config.OverlayFilename), []byte(overlay), 0600))
	reg := remote.ProjectRegistration{ServerURL: hs.URL, Project: "local-host", Root: repo, RegisteredAt: time.Now()}
	testassert.NoErr(t, remote.CheckRegistration(t.Context(), c, reg, home))
	other := t.TempDir()
	if out, err := exec.CommandContext(t.Context(), "git", "init", "-q", other).CombinedOutput(); err != nil {
		t.Fatalf("init %s %v", out, err)
	}
	testassert.NoErr(t, os.WriteFile(filepath.Join(other, config.OverlayFilename), []byte(overlay), 0600))
	reg.Root = other
	testassert.Err(t, remote.CheckRegistration(t.Context(), c, reg, home), "accepted another local repository")
	reg.Root = repo
	testassert.Err(t, remote.CheckRegistration(t.Context(), c, reg, filepath.Join(t.TempDir(), "missing-home")), "accepted another client home")
}

func TestHostRegistrationUnsafeOrigin(t *testing.T) {
	srv, err := server.Open(server.Options{DataDir: t.TempDir(), Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	testassert.NoErr(t, err)
	defer srv.Close()
	hs := httptest.NewServer(srv.Handler())
	defer hs.Close()
	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(t.TempDir(), "absent"))
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	testassert.NoErr(t, testassert.ErrOf(config.Save(config.DefaultConfig())))
	home := filepath.Join(t.TempDir(), "client")
	id, err := remote.ClientID(home)
	testassert.NoErr(t, err)
	c, err := client.New(hs.URL, id)
	testassert.NoErr(t, err)
	repo := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		out, err := exec.CommandContext(t.Context(), "git", append([]string{"-C", repo}, args...)...).CombinedOutput()
		testassert.False(t, err != nil, "git %v: %s %v", args, out, err)
	}
	git("init", "-q")
	binding, err := remote.ResolveRepositoryBinding(t.Context(), home, repo, true)
	testassert.NoErr(t, err)
	for _, local := range []bool{true, false} {
		name := map[bool]string{true: "local-host", false: "origin-host"}[local]
		req := api.RegisterProject{Name: name, Remote: "https://example.invalid/x.git"}
		if local {
			req.Local, req.Mode = binding.Local, "local"
		}
		testassert.NoErr(t, testassert.ErrOf(c.RegisterBinding(t.Context(), req)))
		overlay := `{"server":{"url":"` + hs.URL + `"},"project":{"name":"` + name + `"}}`
		testassert.NoErr(t, os.WriteFile(filepath.Join(repo, config.OverlayFilename), []byte(overlay), 0600))
		reg := remote.ProjectRegistration{ServerURL: hs.URL, Project: name, Root: repo, RegisteredAt: time.Now()}
		for _, origin := range []string{"https://kander-secret-user:kander-secret-token@example.invalid/x.git", "multiple", "git@example.invalid:x.git"} {
			value := origin
			if origin == "multiple" {
				value = "https://example.invalid/x.git"
			}
			git("config", "--replace-all", "remote.origin.url", value)
			if origin == "multiple" {
				git("config", "--add", "remote.origin.url", "https://example.invalid/y.git")
			}
			err := remote.CheckRegistration(t.Context(), c, reg, home)
			testassert.False(t, local && err != nil, "local %s: %v", origin, err)
			testassert.False(t, !local && err == nil, "origin binding accepted %s", origin)
		}
	}
}

func TestHeartbeatReportsRenamedProjectWithoutWarning(t *testing.T) {
	srv, err := server.Open(server.Options{DataDir: t.TempDir(), Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	testassert.NoErr(t, err)
	defer srv.Close()
	hs := httptest.NewServer(srv.Handler())
	defer hs.Close()
	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))
	testassert.NoErr(t, testassert.ErrOf(config.Save(config.DefaultConfig())))
	home := filepath.Join(t.TempDir(), "client")
	id, err := remote.ClientID(home)
	testassert.NoErr(t, err)
	c, err := client.New(hs.URL, id)
	testassert.NoErr(t, err)
	const origin = "https://example.invalid/app.git"
	info, err := c.Register(t.Context(), "golf", origin)
	testassert.NoErr(t, err)
	otherInfo, err := c.Register(t.Context(), "other", "https://example.invalid/other.git")
	testassert.NoErr(t, err)
	repo := testkit.InitGitRepo(t, testkit.WithDir(filepath.Join(t.TempDir(), "app")))
	testkit.RunGit(t, repo, "remote", "add", "origin", origin)
	otherRepo := testkit.InitGitRepo(t, testkit.WithDir(filepath.Join(t.TempDir(), "other")))
	testkit.RunGit(t, otherRepo, "remote", "add", "origin", "https://example.invalid/other.git")
	bind := func(name string) {
		testkit.WriteFile(t, filepath.Join(repo, config.OverlayFilename), `{"server":{"url":"`+hs.URL+`"},"project":{"name":"`+name+`","id":"`+info.ID+`"}}`)
		testassert.NoErr(t, testassert.ErrOf(remote.RegisterProject(home, hs.URL, info.ID, name, repo, time.Now())))
	}
	bind("golf")
	testkit.WriteFile(t, filepath.Join(otherRepo, config.OverlayFilename), `{"server":{"url":"`+hs.URL+`"},"project":{"name":"other","id":"`+otherInfo.ID+`"}}`)
	testassert.NoErr(t, testassert.ErrOf(remote.RegisterProject(home, hs.URL, otherInfo.ID, "other", otherRepo, time.Now())))
	var logs bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logs, nil))
	agent := &hostAgent{o: Options{Home: home, Logger: log, Version: func() string { return "test" }, HeartbeatWait: 0}, env: &environment{state: environmentState{source: envSourceInherited}}, workerID: "w-test", log: log}
	reported := func() []api.HostProject {
		t.Helper()
		result, _, err := agent.beat(t.Context(), hs.URL)
		testassert.NoErr(t, err)
		return result.Host.Projects
	}
	projects := reported()
	testassert.Len(t, projects, 2)
	testassert.NoErr(t, testassert.ErrOf(c.Project(info.ID).Rename(t.Context(), client.NewKey(), api.ProjectRename{ExpectedName: "golf", NewName: "tennis"})))
	for range 3 {
		projects = reported()
		testassert.Len(t, projects, 2)
		testassert.Eq(t, projects[0].ProjectID, info.ID)
		testassert.Eq(t, projects[0].Project, "golf")
		testassert.Eq(t, projects[1].ProjectID, otherInfo.ID)
		testassert.Eq(t, projects[1].Project, "other")
	}
	testassert.Eq(t, strings.Count(logs.String(), "level=WARN"), 0, "%s", logs.String())
	bind("tennis")
	projects = reported()
	testassert.Len(t, projects, 2)
	testassert.Eq(t, projects[0].ProjectID, otherInfo.ID)
	testassert.Eq(t, projects[0].Project, "other")
	testassert.Eq(t, projects[1].ProjectID, info.ID)
	testassert.Eq(t, projects[1].Project, "tennis")
	record, err := remote.ReadHostRecord(home)
	testassert.NoErr(t, err)
	reg, ok := registrationFor(record, c, info.ID)
	testassert.True(t, ok && reg.Project == "tennis", "%+v", reg)
	testkit.RunGit(t, repo, "remote", "set-url", "origin", "https://example.invalid/fork.git")
	testassert.Len(t, reported(), 2)
	testassert.Eq(t, strings.Count(logs.String(), "level=WARN"), 0, "%s", logs.String())
}

func TestHookProjectRootFollowsTheProjectID(t *testing.T) {
	const url, renamed = "http://127.0.0.1:7979", "p-00000000000000aa"
	key := hooks.NormalizeServerKey(url)
	projects := []remote.ProjectRegistration{
		{ServerURL: url, ProjectID: "p-00000000000000bb", Project: "golf", Root: "/w/new"},
		{ServerURL: url, ProjectID: renamed, Project: "tennis", Root: "/w/old"},
	}
	agent := &hookAgent{servers: map[string]hookServerEntry{key: {projects: projects}}}
	testassert.Eq(t, agent.resolveProjectRoot(key, renamed, "golf"), "/w/old")
	testassert.Eq(t, agent.resolveProjectRoot(key, "", "golf"), "/w/new")
	testassert.Eq(t, agent.resolveProjectRoot(key, "p-00000000000000cc", "golf"), "")
	changed := slices.Clone(projects)
	changed[0].ProjectID = "p-00000000000000cc"
	testassert.NotEq(t, hookProjectsSignature(projects), hookProjectsSignature(changed))
	changed[1].Project = "golf"
	agent.servers[key] = hookServerEntry{projects: changed}
	testassert.Eq(t, agent.resolveProjectRoot(key, "", "golf"), "")
	testassert.Eq(t, agent.resolveProjectRoot(key, renamed, "golf"), "/w/old")
}

func TestWorkerStopsLateAgentFactsWithoutRepeatingUncertainEffect(t *testing.T) {
	h := newHarness(t)
	_, c := h.claimed("late-agent")
	c.AgentPID = 0
	testassert.
		NoErr(t, remote.WriteCredential(h.home, c))

	c.ExecutionID = "late-observation"
	testassert.NoErr(t, remote.WriteCredential(h.home, c))
	c.Lost = true
	testassert.NoErr(t, remote.WriteCredential(h.home, c))
	h.loop.stopLost(t.Context(), h.loop.o.Logger, c)
	testassert.Eq(t, len(h.stopped), 0, "stopped an unknown target")
	c.AgentPID = 5252
	testassert.NoErr(t, remote.WriteCredential(h.home, c))
	attempts := 0
	h.loop.o.Stop = func(pid int) error {
		attempts++
		all, err := remote.Credentials(h.home)
		testassert.NoErr(t, err)
		for _, saved := range all {
			testassert.False(t, saved.ExecutionID == c.ExecutionID && (!saved.Lost || len(saved.StopAttempts) != 1), "external stop preceded durable loss/intent")
		}
		return errors.New("uncertain process stop")
	}
	h.loop.stopLost(t.Context(), h.loop.o.Logger, c)
	all, err := remote.Credentials(h.home)
	testassert.NoErr(t, err)
	for _, saved := range all {
		if saved.ExecutionID == c.ExecutionID {
			testassert.True(t, strings.HasPrefix(saved.StopResult, "unresolved:"), saved.StopResult)
			h.loop.stopLost(t.Context(), h.loop.o.Logger, saved)
		}
	}
	testassert.Eq(t, attempts, 1, "uncertain stop repeated")
	h.advance(100 * time.Second)
}

func TestWorkerDoesNotRepeatAnUncertainRequestDelivery(t *testing.T) {
	h := newHarness(t)
	_, credential := h.claimed("uncertain-delivery", true)
	sender := h.project("host-b")
	request, err := sender.CreateRequest(t.Context(), "", credential.TaskID, api.NewCollabRequest{Kind: api.RequestNote, TargetGeneration: credential.Generation, Message: "check this once"})
	testassert.NoErr(t, err)
	calls := 0
	h.loop.o.Resolve = func(AgentAddress) (*Target, error) {
		return &Target{Prompt: func(text string) error {
			calls++
			saved := h.credential()
			testassert.True(t, slices.Contains(saved.Delivered, request.ID), "typed before saving the delivery intent")
			return errors.New("transport closed after possible terminal delivery")
		}}, nil
	}
	for range 2 {
		h.advance(16 * time.Second)
		testassert.NoErr(t, testassert.ErrOf(h.pass(t.Context())))
	}
	testassert.Eq(t, calls, 1, "uncertain delivery was replayed")
	requests, err := sender.Requests(t.Context(), credential.TaskID)
	testassert.False(t, err != nil || requests[0].Status != api.RequestAccepted || !strings.Contains(requests[0].Note, "uncertain"), "lost delivery uncertainty: %+v %v", requests, err)
}

type stopRig struct {
	*harness
	t       *testing.T
	c       remote.Credential
	found   bool
	readies int
	stops   int
	stopErr error
}

func newStopRig(t *testing.T) *stopRig {
	r := &stopRig{harness: newHarness(t), t: t}
	_, c := r.claimed("terminal-stop")

	c.ExecutionID, c.AgentPID = "terminal-stop", 0
	c.Window, c.Session = "herdr:w1:t8:w1:p8", "claude session-1"
	c.Lost = true
	testassert.NoErr(t, remote.WriteCredential(r.home, c))
	r.c = c
	savedStop, savedReady := StopAgent, StopAgentReady
	t.Cleanup(func() { StopAgent, StopAgentReady = savedStop, savedReady })
	StopAgentReady = func(AgentAddress) error {
		r.readies++
		saved := r.saved()
		testassert.False(t, len(saved.StopAttempts) != 0 && !strings.HasPrefix(saved.StopResult, stopNotRun), "the lookup ran after the stop intent was saved")
		if r.found {
			return nil
		}
		return &exec.Error{Name: "herdr", Err: exec.ErrNotFound}
	}
	StopAgent = func(context.Context, AgentAddress) error {
		r.stops++
		testassert.Eq(t, len(r.saved().StopAttempts), 1, "the stop ran before its intent was saved")
		return r.stopErr
	}
	return r
}

func (r *stopRig) saved() remote.Credential {
	all, err := remote.Credentials(r.home)
	testassert.NoErr(r.t, err)
	for _, c := range all {
		if c.ExecutionID == r.c.ExecutionID {
			return c
		}
	}
	r.t.Fatal("the credential is gone")
	return remote.Credential{}
}

func (r *stopRig) stop() remote.Credential {
	r.loop.stopLost(r.t.Context(), r.loop.o.Logger, r.saved())
	return r.saved()
}

func TestStopWithoutTheTerminalProgramRunsNothing(t *testing.T) {
	r := newStopRig(t)
	saved := r.stop()
	want := fmt.Sprintf("instance=%s path-gen=0", r.loop.instance)
	testassert.False(t, !strings.HasPrefix(saved.StopResult, stopNotRun) || !strings.HasSuffix(saved.StopResult, want), "StopResult %q", saved.StopResult)
	testassert.False(t, len(saved.StopAttempts) != 0 || r.stops != 0, "a not-run stop recorded %v and stopped %d times", saved.StopAttempts, r.stops)

	r.stop()
	testassert.False(t, r.readies != 1 || r.stops != 0, "lookups %d, stops %d", r.readies, r.stops)
}

func TestStopWithTheTerminalProgramKeepsItsOrder(t *testing.T) {
	r := newStopRig(t)
	r.found = true
	saved := r.stop()
	testassert.False(t, r.stops != 1 || len(saved.StopAttempts) != 1 || !strings.HasPrefix(saved.StopResult, "stopped: "), "stops %d, %+v", r.stops, saved)
}

func TestNotRunStopRetriesOnceAfterThePathChanged(t *testing.T) {
	r := newStopRig(t)
	r.loop.env = &environment{}
	r.stop()
	r.loop.env.pathGen = 1
	r.found = true
	saved := r.stop()
	testassert.False(t, r.readies != 2 || r.stops != 1 || !strings.HasPrefix(saved.StopResult, "stopped: "), "lookups %d, stops %d, %q", r.readies, r.stops, saved.StopResult)
}

func TestNotRunStopOfAnotherInstanceEndsUnresolved(t *testing.T) {
	r := newStopRig(t)
	r.stop()
	r.loop.instance = newWorkerID()
	saved := r.stop()
	testassert.False(t, r.readies != 2 || r.stops != 0 || len(saved.StopAttempts) != 1 || !strings.HasPrefix(saved.StopResult, stopUnresolved) || !strings.Contains(saved.StopResult, "executable not found"), "lookups %d, stops %d, %+v", r.readies, r.stops, saved)
	r.stop()
	r.loop.instance = newWorkerID()
	r.found = true
	r.stop()
	testassert.False(t, r.readies != 2 || r.stops != 0, "an unresolved stop was tried again: lookups %d, stops %d", r.readies, r.stops)
}

func TestFailedStopIsNotRetried(t *testing.T) {
	r := newStopRig(t)
	r.found = true
	r.stopErr = errors.New("pane moved")
	saved := r.stop()
	testassert.False(t, !strings.HasPrefix(saved.StopResult, stopUnresolved) || len(saved.StopAttempts) != 1, "%+v", saved)
	r.loop.env = &environment{pathGen: 5}
	r.loop.instance = newWorkerID()
	r.stop()
	testassert.False(t, r.stops != 1 || r.readies != 1, "a failed stop was repeated: stops %d, lookups %d", r.stops, r.readies)
}

func TestParseNotRun(t *testing.T) {
	instance, generation, ok := parseNotRun("not-run: abc instance=w-1f path-gen=3", "abc")
	testassert.False(t, !ok || instance != "w-1f" || generation != 3, "%q %d %v", instance, generation, ok)
	for _, result := range []string{"not-run: other instance=w-1f path-gen=3", "pending: abc", "not-run: abc instance=w-1f"} {
		_, _, ok := parseNotRun(result, "abc")
		testassert.False(t, ok, "parsed %q", result)
	}
}

func TestNotRunStopKeepsThePathGenerationOfItsLookup(t *testing.T) {
	r := newStopRig(t)
	r.loop.env = &environment{}
	ready := StopAgentReady
	StopAgentReady = func(address AgentAddress) error {
		err := ready(address)
		r.loop.env.pathGen++
		return err
	}
	saved := r.stop()
	testassert.True(t, strings.HasSuffix(saved.StopResult, "path-gen=0"), "StopResult %q", saved.StopResult)
	r.found = true
	r.stop()
	testassert.False(t, r.readies != 2 || r.stops != 1, "lookups %d, stops %d", r.readies, r.stops)
}
