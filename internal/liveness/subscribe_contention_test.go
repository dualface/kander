package liveness

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/terminal"
	"github.com/dualface/kander/v2/internal/testassert"
)

// contentionStep scripts one read: a failure that first advances the fake
// clock by advance and then returns fail, or a real read when fail is nil.
type contentionStep struct {
	fail    error
	advance time.Duration
}

func readOK() contentionStep { return contentionStep{} }

func lockTimeout(advance time.Duration) contentionStep {
	return contentionStep{fail: fmt.Errorf("board lock: %w", context.DeadlineExceeded), advance: advance}
}

type contentionScript struct {
	mu     sync.Mutex
	clock  time.Time
	steps  []contentionStep
	rest   contentionStep
	calls  int
	real   []time.Time
	onCall func(call int)
}

func (c *contentionScript) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.clock
}

func (c *contentionScript) callCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.calls
}

// installContention replaces the clock and the read seam for one test.
func installContention(t *testing.T, script *contentionScript) {
	t.Helper()
	script.clock = time.Now()
	oldNow, oldRead := nowFn, readSubscriptionFacts
	nowFn = script.now
	readSubscriptionFacts = func(s *subscription, ctx context.Context, root string) (subscriptionFacts, error) {
		script.mu.Lock()
		script.calls++
		call := script.calls
		script.real = append(script.real, time.Now())
		step := script.rest
		if call <= len(script.steps) {
			step = script.steps[call-1]
		}
		if step.fail != nil {
			script.clock = script.clock.Add(step.advance)
		}
		hook := script.onCall
		script.mu.Unlock()
		if hook != nil {
			hook(call)
		}
		if step.fail != nil {
			return subscriptionFacts{observedAt: script.now().UTC()}, step.fail
		}
		return oldRead(s, ctx, root)
	}
	t.Cleanup(func() { nowFn, readSubscriptionFacts = oldNow, oldRead })
}

// installFailureCrossesWindow keeps real reads but advances the fake clock by
// the whole unavailable window after each failed one, so a tolerated failure
// earns exactly one retry and the second one ends the subscription.
func installFailureCrossesWindow(t *testing.T) *contentionScript {
	t.Helper()
	script := &contentionScript{}
	installContention(t, script)
	realRead := readSubscriptionFacts
	readSubscriptionFacts = func(s *subscription, ctx context.Context, root string) (subscriptionFacts, error) {
		facts, err := realRead(s, ctx, root)
		if err != nil {
			script.mu.Lock()
			script.clock = script.clock.Add(subscriptionContentionLimit)
			script.mu.Unlock()
		}
		return facts, err
	}
	return script
}

func noReadError(t *testing.T, events runtimeEvents) {
	t.Helper()
	for {
		select {
		case event := <-events:
			testassert.False(t, event.Event == "read-error" || event.Event == "membership-unknown", "terminal event during short contention: %+v", event)
		default:
			return
		}
	}
}

func TestSubscribeShortContentionKeepsSnapshot(t *testing.T) {
	root, opts, id := factsMember(t)
	updated := make(chan error, 1)
	script := &contentionScript{steps: []contentionStep{readOK(), lockTimeout(10 * time.Second), lockTimeout(10 * time.Second), lockTimeout(10 * time.Second)}}
	script.onCall = func(call int) {
		if call == 2 {
			updated <- factsUpdate(root, id, func(text string) string { return text + "\nchanged during contention\n" })
		}
	}
	installContention(t, script)
	events := make(runtimeEvents, 64)
	cancel, done := runRuntimeSubscription(t, root, opts, events)
	snapshot := nextRuntimeEvent(t, events, func(e groupEvent) bool { return true })
	testassert.Eq(t, snapshot.Event, "snapshot", "first event")
	testassert.NoErr(t, <-updated)
	update := nextRuntimeEvent(t, events, func(e groupEvent) bool { return true })
	testassert.False(t, update.Event != "task-update" || update.Seq != 2 || len(update.Updated) != 1 || update.Updated[0] != id || update.TaskRevisions[id] == snapshot.TaskRevisions[id], "change after contention compared with the wrong snapshot: %+v", update)
	calls := script.callCount()
	testassert.False(t, calls < 5, "reads=%d", calls)
	cancel()
	testassert.ErrIs(t, <-done, context.Canceled, "cancel")
	noReadError(t, events)
}

func TestSubscribeContentionLimitTerminates(t *testing.T) {
	root, opts, id := factsMember(t)
	script := &contentionScript{steps: []contentionStep{readOK(), lockTimeout(15 * time.Second), lockTimeout(15 * time.Second), lockTimeout(15 * time.Second)}, rest: readOK()}
	installContention(t, script)
	events := make(runtimeEvents, 64)
	_, done := runRuntimeSubscription(t, root, opts, events)
	snapshot := nextRuntimeEvent(t, events, func(e groupEvent) bool { return true })
	failure := nextRuntimeEvent(t, events, func(e groupEvent) bool { return true })
	testassert.ErrIs(t, <-done, context.DeadlineExceeded, "exit")
	testassert.False(t, failure.Event != "read-error" || failure.Seq != 2 || failure.ReadStatus != "maintenance" || failure.MembershipComplete || !failure.ReconciliationRequired || failure.Tasks[id] != snapshot.Tasks[id] || !strings.Contains(failure.Detail, context.DeadlineExceeded.Error()), "terminal event: %+v", failure)
	testassert.Eq(t, script.callCount(), 4, "reads")
}

func TestSubscribeSuccessfulReadClearsContentionStart(t *testing.T) {
	root, opts, _ := factsMember(t)
	reached := make(chan struct{})
	script := &contentionScript{steps: []contentionStep{
		readOK(), lockTimeout(20 * time.Second), lockTimeout(20 * time.Second), readOK(),
		lockTimeout(20 * time.Second), lockTimeout(20 * time.Second), readOK(),
	}}
	script.onCall = func(call int) {
		if call == 8 {
			close(reached)
		}
	}
	installContention(t, script)
	events := make(runtimeEvents, 64)
	cancel, done := runRuntimeSubscription(t, root, opts, events)
	select {
	case <-reached:
	case err := <-done:
		t.Fatalf("subscription ended: %v", err)
	case <-time.After(2 * time.Second):
		t.Fatal("reads stalled")
	}
	cancel()
	testassert.ErrIs(t, <-done, context.Canceled, "cancel")
	noReadError(t, events)
}

func TestSubscribeInitialSnapshotContention(t *testing.T) {
	t.Run("retry", func(t *testing.T) {
		root, opts, id := factsMember(t)
		installContention(t, &contentionScript{steps: []contentionStep{lockTimeout(10 * time.Second), lockTimeout(10 * time.Second)}})
		events := make(runtimeEvents, 64)
		cancel, done := runRuntimeSubscription(t, root, opts, events)
		snapshot := nextRuntimeEvent(t, events, func(e groupEvent) bool { return true })
		testassert.False(t, snapshot.Event != "snapshot" || snapshot.Seq != 1 || snapshot.Tasks[id] != "review", "first event: %+v", snapshot)
		cancel()
		testassert.ErrIs(t, <-done, context.Canceled, "cancel")
	})
	t.Run("limit", func(t *testing.T) {
		root, opts, _ := factsMember(t)
		installContention(t, &contentionScript{rest: lockTimeout(15 * time.Second)})
		events := make(runtimeEvents, 64)
		_, done := runRuntimeSubscription(t, root, opts, events)
		failure := nextRuntimeEvent(t, events, func(e groupEvent) bool { return true })
		testassert.ErrIs(t, <-done, context.DeadlineExceeded, "exit")
		testassert.False(t, failure.Event != "read-error" || failure.Seq != 1 || failure.ReadStatus != "maintenance" || len(failure.Tasks) != 0, "terminal event: %+v", failure)
	})
}

func TestSubscribeContentionRetryWaitsRefresh(t *testing.T) {
	root, opts, _ := factsMember(t)
	opts.Refresh, opts.Heartbeat = .15, .001
	script := &contentionScript{steps: []contentionStep{readOK(), lockTimeout(time.Second), lockTimeout(time.Second), lockTimeout(time.Second)}}
	installContention(t, script)
	events := make(runtimeEvents, 64)
	cancel, done := runRuntimeSubscription(t, root, opts, events)
	snapshot := nextRuntimeEvent(t, events, func(e groupEvent) bool { return true })
	next := nextRuntimeEvent(t, events, func(e groupEvent) bool { return true })
	cancel()
	testassert.ErrIs(t, <-done, context.Canceled, "cancel")
	testassert.
		// The heartbeat was due during the retries; it follows the next good read.
		False(t, next.Event != "heartbeat" || next.Seq != 2 || next.ObservedAt.Sub(snapshot.ObservedAt) < 3*time.Second, "event during contention: %+v", next)
	script.mu.Lock()
	defer script.mu.Unlock()
	for call := 2; call < 5; call++ {
		gap := script.real[call].Sub(script.real[call-1])
		testassert.False(t, gap < 150*time.Millisecond, "retry %d after %s; want the full refresh", call, gap)
	}
}

func TestSubscribeCancelDuringContentionRetry(t *testing.T) {
	root, opts, _ := factsMember(t)
	opts.Refresh = 3600
	retrying := make(chan struct{})
	script := &contentionScript{steps: []contentionStep{readOK()}, rest: lockTimeout(time.Second)}
	script.onCall = func(call int) {
		if call == 2 {
			close(retrying)
		}
	}
	installContention(t, script)
	events := make(runtimeEvents, 64)
	cancel, done := runRuntimeSubscription(t, root, opts, events)
	nextRuntimeEvent(t, events, func(e groupEvent) bool { return e.Event == "snapshot" })
	<-retrying
	// The scripted timeout returns at once; give it time to enter the wait.
	time.Sleep(50 * time.Millisecond)
	started := time.Now()
	cancel()
	testassert.ErrIs(t, <-done, context.Canceled, "cancel")
	testassert.False(t, time.Since(started) > 400*time.Millisecond, "cancellation waited for the retry interval")
	testassert.Eq(t, script.callCount(), 2, "reads")
	select {
	case event := <-events:
		t.Fatalf("event after cancellation: %+v", event)
	default:
	}
}

// These tests must not call subscriptionReadStatus: they also run against the
// implementation before the fix to show the defect.

// transactionPendingRefusal is the service answer to a snapshot read that an
// unfinished board transaction blocks, as the client returns it.
func transactionPendingRefusal() *api.Error {
	return &api.Error{Code: api.CodeNotReady, BoardCode: "board.transaction_pending", Message: "Board transaction op-test is unfinished", Status: http.StatusServiceUnavailable}
}

func failedRead(fail error, advance time.Duration) contentionStep {
	return contentionStep{fail: fail, advance: advance}
}

func pendingRefusal(advance time.Duration) contentionStep {
	return failedRead(transactionPendingRefusal(), advance)
}

// joinedPendingRefusal is the error of a read whose budget ran out while the
// client waited between retries of a refused request.
func joinedPendingRefusal(advance time.Duration) contentionStep {
	return failedRead(errors.Join(context.DeadlineExceeded, transactionPendingRefusal()), advance)
}

func TestSubscribeShortTransactionPendingKeepsSnapshot(t *testing.T) {
	root, opts, id := factsMember(t)
	updated := make(chan error, 1)
	script := &contentionScript{steps: []contentionStep{readOK(), pendingRefusal(10 * time.Second), pendingRefusal(10 * time.Second), pendingRefusal(10 * time.Second)}}
	script.onCall = func(call int) {
		if call == 2 {
			updated <- factsUpdate(root, id, func(text string) string { return text + "\nchanged during the refusal\n" })
		}
	}
	installContention(t, script)
	events := make(runtimeEvents, 64)
	cancel, done := runRuntimeSubscription(t, root, opts, events)
	snapshot := nextRuntimeEvent(t, events, func(e groupEvent) bool { return true })
	testassert.Eq(t, snapshot.Event, "snapshot", "first event")
	testassert.NoErr(t, <-updated)
	update := nextRuntimeEvent(t, events, func(e groupEvent) bool { return true })
	testassert.False(t, update.Event != "task-update" || update.Seq != 2 || update.ReadStatus != "committed" || len(update.Updated) != 1 || update.Updated[0] != id || update.TaskRevisions[id] == snapshot.TaskRevisions[id], "change after the refusals compared with the wrong snapshot: %+v", update)
	calls := script.callCount()
	testassert.False(t, calls < 5, "reads=%d", calls)
	cancel()
	testassert.ErrIs(t, <-done, context.Canceled, "cancel")
	noReadError(t, events)
}

func TestSubscribeTransactionPendingLimitTerminates(t *testing.T) {
	for _, test := range []struct {
		name string
		step func(time.Duration) contentionStep
	}{
		{"refusal", pendingRefusal},
		{"joined-deadline", joinedPendingRefusal},
	} {
		t.Run(test.name, func(t *testing.T) {
			root, opts, id := factsMember(t)
			script := &contentionScript{steps: []contentionStep{readOK(), test.step(15 * time.Second), test.step(15 * time.Second), test.step(15 * time.Second)}, rest: readOK()}
			installContention(t, script)
			events := make(runtimeEvents, 64)
			_, done := runRuntimeSubscription(t, root, opts, events)
			snapshot := nextRuntimeEvent(t, events, func(e groupEvent) bool { return true })
			failure := nextRuntimeEvent(t, events, func(e groupEvent) bool { return true })
			err := <-done
			var refusal *api.Error
			testassert.False(t, !errors.As(err, &refusal) || refusal.BoardCode != "board.transaction_pending", "exit=%v", err)
			testassert.False(t, failure.Event != "read-error" || failure.Seq != 2 || failure.ReadStatus != "recoverable" || failure.MembershipComplete || !failure.ReconciliationRequired || failure.Tasks[id] != snapshot.Tasks[id] || !strings.Contains(failure.Detail, "board.transaction_pending"), "terminal event: %+v", failure)
			testassert.Eq(t, script.callCount(), 4, "reads")
		})
	}
}

func TestSubscribeContentionAndTransactionPendingShareWindow(t *testing.T) {
	for _, test := range []struct {
		name   string
		steps  []contentionStep
		status string
	}{
		{"ends-on-refusal", []contentionStep{readOK(), lockTimeout(15 * time.Second), pendingRefusal(15 * time.Second), pendingRefusal(15 * time.Second)}, "recoverable"},
		{"ends-on-timeout", []contentionStep{readOK(), pendingRefusal(15 * time.Second), pendingRefusal(15 * time.Second), lockTimeout(15 * time.Second)}, "maintenance"},
	} {
		t.Run(test.name, func(t *testing.T) {
			root, opts, _ := factsMember(t)
			script := &contentionScript{steps: test.steps, rest: readOK()}
			installContention(t, script)
			events := make(runtimeEvents, 64)
			_, done := runRuntimeSubscription(t, root, opts, events)
			nextRuntimeEvent(t, events, func(e groupEvent) bool { return e.Event == "snapshot" })
			failure := nextRuntimeEvent(t, events, func(e groupEvent) bool { return true })
			testassert.Err(t, <-done, "terminal event ended with status 0")
			testassert.False(t, failure.Event != "read-error" || failure.ReadStatus != test.status, "terminal event: %+v", failure)
			testassert.Eq(t, script.callCount(), 4, "reads")
		})
	}
}

func TestSubscribeSuccessfulReadClearsTransactionPendingStart(t *testing.T) {
	root, opts, _ := factsMember(t)
	reached := make(chan struct{})
	script := &contentionScript{steps: []contentionStep{
		readOK(), pendingRefusal(20 * time.Second), pendingRefusal(20 * time.Second), readOK(),
		pendingRefusal(20 * time.Second), pendingRefusal(20 * time.Second), readOK(),
	}}
	script.onCall = func(call int) {
		if call == 8 {
			close(reached)
		}
	}
	installContention(t, script)
	events := make(runtimeEvents, 64)
	cancel, done := runRuntimeSubscription(t, root, opts, events)
	select {
	case <-reached:
	case err := <-done:
		t.Fatalf("subscription ended: %v", err)
	case <-time.After(2 * time.Second):
		t.Fatal("reads stalled")
	}
	cancel()
	testassert.ErrIs(t, <-done, context.Canceled, "cancel")
	noReadError(t, events)
}

func TestSubscribeInitialSnapshotTransactionPending(t *testing.T) {
	t.Run("retry", func(t *testing.T) {
		root, opts, id := factsMember(t)
		installContention(t, &contentionScript{steps: []contentionStep{pendingRefusal(10 * time.Second), pendingRefusal(10 * time.Second)}})
		events := make(runtimeEvents, 64)
		cancel, done := runRuntimeSubscription(t, root, opts, events)
		snapshot := nextRuntimeEvent(t, events, func(e groupEvent) bool { return true })
		testassert.False(t, snapshot.Event != "snapshot" || snapshot.Seq != 1 || snapshot.Tasks[id] != "review", "first event: %+v", snapshot)
		cancel()
		testassert.ErrIs(t, <-done, context.Canceled, "cancel")
	})
	t.Run("limit", func(t *testing.T) {
		root, opts, _ := factsMember(t)
		installContention(t, &contentionScript{rest: pendingRefusal(15 * time.Second)})
		events := make(runtimeEvents, 64)
		_, done := runRuntimeSubscription(t, root, opts, events)
		failure := nextRuntimeEvent(t, events, func(e groupEvent) bool { return true })
		testassert.Err(t, <-done, "terminal event ended with status 0")
		testassert.False(t, failure.Event != "read-error" || failure.Seq != 1 || failure.ReadStatus != "recoverable" || len(failure.Tasks) != 0, "terminal event: %+v", failure)
		select {
		case event := <-events:
			t.Fatalf("event after the terminal one: %+v", event)
		default:
		}
	})
}

func TestSubscribeCancelDuringTransactionPendingRetry(t *testing.T) {
	root, opts, _ := factsMember(t)
	opts.Refresh = 3600
	retrying := make(chan struct{})
	script := &contentionScript{steps: []contentionStep{readOK()}, rest: pendingRefusal(time.Second)}
	script.onCall = func(call int) {
		if call == 2 {
			close(retrying)
		}
	}
	installContention(t, script)
	events := make(runtimeEvents, 64)
	cancel, done := runRuntimeSubscription(t, root, opts, events)
	nextRuntimeEvent(t, events, func(e groupEvent) bool { return e.Event == "snapshot" })
	<-retrying
	// The scripted refusal returns at once; give it time to enter the wait.
	time.Sleep(50 * time.Millisecond)
	started := time.Now()
	cancel()
	testassert.ErrIs(t, <-done, context.Canceled, "cancel")
	testassert.False(t, time.Since(started) > 400*time.Millisecond, "cancellation waited for the retry interval")
	testassert.Eq(t, script.callCount(), 2, "reads")
	select {
	case event := <-events:
		t.Fatalf("event after cancellation: %+v", event)
	default:
	}
}

func TestSubscribeOtherServiceRefusalsEndAtOnce(t *testing.T) {
	for _, test := range []struct {
		name    string
		refusal *api.Error
	}{
		{"not-ready-without-board-code", &api.Error{Code: api.CodeNotReady, Message: "server is recovering", Status: http.StatusServiceUnavailable}},
		{"internal", &api.Error{Code: api.CodeInternal, Status: http.StatusInternalServerError}},
	} {
		t.Run(test.name, func(t *testing.T) {
			root, opts, _ := factsMember(t)
			script := &contentionScript{steps: []contentionStep{readOK(), failedRead(test.refusal, 0)}, rest: readOK()}
			installContention(t, script)
			events := make(runtimeEvents, 64)
			_, done := runRuntimeSubscription(t, root, opts, events)
			nextRuntimeEvent(t, events, func(e groupEvent) bool { return e.Event == "snapshot" })
			failure := nextRuntimeEvent(t, events, func(e groupEvent) bool { return true })
			testassert.ErrIs(t, <-done, test.refusal, "exit")
			testassert.False(t, failure.Event != "membership-unknown" || failure.Seq != 2 || failure.ReadStatus != "invalid", "terminal event: %+v", failure)
			testassert.Eq(t, script.callCount(), 2, "reads")
		})
	}
}

func TestClassifyTaskSharesForwardAndReverseDeadline(t *testing.T) {
	for _, channel := range []string{"herdr", "tmux"} {
		t.Run(channel, func(t *testing.T) {
			resetLang(t)
			installPOSIXFakes(t, true)
			script := "#!/bin/sh\n"
			window := "tmux:$1:@1:%1"
			if channel == "herdr" {
				window = "herdr:w1:t1:w1:p1"
				script += `if [ "$2" = get ]; then
 echo '{"error":{"code":"pane_not_found"}}' >&2
 exit 1
fi
`
			} else {
				script += `if [ "$1" = display-message ]; then
 echo "can't find pane" >&2
 exit 1
fi
`
			}
			marker := filepath.Join(t.TempDir(), "reverse-started")
			t.Setenv("PROBE_REVERSE_STARTED", marker)
			script += "echo started > \"$PROBE_REVERSE_STARTED\"\nexec /bin/sleep 3\n"
			testassert.NoErr(t, os.WriteFile(filepath.Join(os.Getenv("PATH"), channel), []byte(script), 0o755))
			text := "- SESSION: codex wanted\n- WINDOW: " + window + "\n"
			ctx, cancel := context.WithTimeout(context.Background(), 400*time.Millisecond)
			defer cancel()
			deadline, _ := ctx.Deadline()
			rep := ClassifyTaskContext(ctx, board.Entry{TaskID: "budget"}, text)
			returned := time.Now()
			testassert.False(t, rep.Status != Unknown || rep.NewWindow != "" || !strings.Contains(rep.Detail, "反查:") || !strings.Contains(rep.Detail, "探测期限已耗尽"), "report=%+v", rep)
			// Both bounds start at the deadline itself: a clock read beside
			// WithTimeout drifts under load. The reverse fake sleeps 3s, so a
			// reverse probe outside the deadline exceeds the upper bound, while
			// the delay of reaping a killed process stays far below it. A shorter
			// separate budget stays inside the bound; the next test catches that.
			overrun := returned.Sub(deadline)
			testassert.False(t, overrun < 0 || overrun > 1500*time.Millisecond, "returned %s after the shared 400ms deadline", overrun)
			testassert.NoErr(t, testassert.ErrOf(os.Stat(marker)), "reverse stage was not reached")
		})
	}
}

type deadlineBackend struct {
	terminal.Backend
	deadline time.Time
}

func (b *deadlineBackend) ReverseLookup(ctx context.Context, _ terminal.Conn, _ terminal.Identity) (terminal.Address, error) {
	b.deadline, _ = ctx.Deadline()
	return terminal.Address{}, context.DeadlineExceeded
}

// The end-to-end test above bounds time only loosely. This one catches any
// separate reverse budget, however short, by comparing the deadline itself.
func TestReverseLookupInheritsCallerDeadline(t *testing.T) {
	resetLang(t)
	ctx, cancel := context.WithTimeout(context.Background(), time.Hour)
	defer cancel()
	want, _ := ctx.Deadline()
	backend := &deadlineBackend{}
	staleReport(ctx, board.Entry{TaskID: "budget"}, TaskSession{Agent: "codex", Reference: "wanted"}, "fake", "fake", "stale", "fake", backend, staleSearch{reverse: true})
	testassert.True(t, backend.deadline.Equal(want), "reverse deadline=%s; want %s", backend.deadline, want)
}

func TestHerdrRevalidationUsesRemainingBudget(t *testing.T) {
	resetLang(t)
	installPOSIXFakes(t, true)
	script := `#!/bin/sh
if [ "$2" = list ]; then
 /bin/sleep 0.3
 echo '{"result":{"panes":[{"tab_id":"w1:t2","pane_id":"w1:p2","agent":"codex","agent_session":{"value":"wanted"}}]}}'
elif [ "$3" = w1:p1 ]; then
 /bin/sleep 0.3
 echo '{"error":{"code":"pane_not_found"}}' >&2
 exit 1
else
 echo started > "$PROBE_RECHECK_STARTED"
 exec /bin/sleep 3
fi
`
	marker := filepath.Join(t.TempDir(), "recheck")
	t.Setenv("PROBE_RECHECK_STARTED", marker)
	testassert.NoErr(t, os.WriteFile(filepath.Join(os.Getenv("PATH"), "herdr"), []byte(script), 0o755))
	// The fakes spend 600ms of the budget and leave 400ms to reach the recheck, the
	// time three process starts take on a macOS runner. A recheck with a budget of
	// its own returns about 600ms after the deadline.
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	deadline, _ := ctx.Deadline()
	rep := ClassifyTaskContext(ctx, board.Entry{TaskID: "recheck"}, "- SESSION: codex wanted\n- WINDOW: herdr:w1:t1:w1:p1\n")
	overrun := time.Since(deadline)
	testassert.False(t, overrun < 0 || overrun > 500*time.Millisecond, "returned %s after the 1s deadline", overrun)
	testassert.False(t, rep.Status != Unknown || rep.NewWindow != "" || !strings.Contains(rep.Detail, "探测期限已耗尽"), "report=%+v", rep)
	testassert.NoErr(t, testassert.ErrOf(os.Stat(marker)), "recheck not reached")
}

func TestClassifyCanceledBeforeLookupDoesNotLaunch(t *testing.T) {
	resetLang(t)
	original := lookPath
	lookPath = func(string) (string, error) { t.Fatal("looked up an executable with no budget"); return "", nil }
	defer func() { lookPath = original }()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	rep := ClassifyTaskContext(ctx, board.Entry{TaskID: "canceled"}, "- SESSION: codex wanted\n- WINDOW: tmux:$1:@1:%1\n")
	testassert.False(t, rep.Status != Unknown || !strings.Contains(rep.Detail, "探测已取消"), "report=%+v", rep)
}

func TestClassifyCancellationDuringReverseLookup(t *testing.T) {
	for _, channel := range []string{"herdr", "tmux"} {
		t.Run(channel, func(t *testing.T) {
			resetLang(t)
			installPOSIXFakes(t, true)
			marker := filepath.Join(t.TempDir(), "started")
			t.Setenv("PROBE_REVERSE_STARTED", marker)
			script := "#!/bin/sh\n"
			window := "tmux:$1:@1:%1"
			if channel == "herdr" {
				window = "herdr:w1:t1:w1:p1"
				script += `if [ "$2" = get ]; then
 echo '{"error":{"code":"pane_not_found"}}' >&2
 exit 1
fi
`
			} else {
				script += `if [ "$1" = display-message ]; then
 echo "can't find pane" >&2
 exit 1
fi
`
			}
			script += "echo ready > \"$PROBE_REVERSE_STARTED\"\nexec /bin/sleep 3\n"
			testassert.NoErr(t, os.WriteFile(filepath.Join(os.Getenv("PATH"), channel), []byte(script), 0o755))
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			done := make(chan Report, 1)
			go func() {
				done <- ClassifyTaskContext(ctx, board.Entry{TaskID: "cancel-reverse"}, "- SESSION: codex wanted\n- WINDOW: "+window+"\n")
			}()
			ready := false
			for deadline := time.Now().Add(time.Second); time.Now().Before(deadline); {
				if _, err := os.Stat(marker); err == nil {
					ready = true
					break
				}
				time.Sleep(time.Millisecond)
			}
			started := time.Now()
			cancel()
			rep := <-done
			testassert.True(t, ready, "reverse lookup did not start")
			elapsed := time.Since(started)
			testassert.False(t, elapsed > 300*time.Millisecond, "cancel took %s", elapsed)
			testassert.False(t, rep.Status != Unknown || rep.NewWindow != "" || !strings.Contains(rep.Detail, "探测已取消") || !strings.Contains(rep.Detail, "反查:"), "report=%+v", rep)
		})
	}
}
