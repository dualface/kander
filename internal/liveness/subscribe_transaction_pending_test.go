package liveness

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
)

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
	if snapshot.Event != "snapshot" {
		t.Fatalf("first event: %+v", snapshot)
	}
	if err := <-updated; err != nil {
		t.Fatal(err)
	}
	update := nextRuntimeEvent(t, events, func(e groupEvent) bool { return true })
	if update.Event != "task-update" || update.Seq != 2 || update.ReadStatus != "committed" || len(update.Updated) != 1 || update.Updated[0] != id || update.TaskRevisions[id] == snapshot.TaskRevisions[id] {
		t.Fatalf("change after the refusals compared with the wrong snapshot: %+v", update)
	}
	if calls := script.callCount(); calls < 5 {
		t.Fatalf("reads=%d", calls)
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel=%v", err)
	}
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
			if !errors.As(err, &refusal) || refusal.BoardCode != "board.transaction_pending" {
				t.Fatalf("exit=%v", err)
			}
			if failure.Event != "read-error" || failure.Seq != 2 || failure.ReadStatus != "recoverable" || failure.MembershipComplete || !failure.ReconciliationRequired || failure.Tasks[id] != snapshot.Tasks[id] || !strings.Contains(failure.Detail, "board.transaction_pending") {
				t.Fatalf("terminal event: %+v", failure)
			}
			if calls := script.callCount(); calls != 4 {
				t.Fatalf("reads=%d; want the third refusal, 30s after the first, to terminate", calls)
			}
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
			if err := <-done; err == nil {
				t.Fatal("terminal event ended with status 0")
			}
			if failure.Event != "read-error" || failure.ReadStatus != test.status {
				t.Fatalf("terminal event: %+v", failure)
			}
			if calls := script.callCount(); calls != 4 {
				t.Fatalf("reads=%d; want one window for both failures", calls)
			}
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
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel=%v", err)
	}
	noReadError(t, events)
}

func TestSubscribeInitialSnapshotTransactionPending(t *testing.T) {
	t.Run("retry", func(t *testing.T) {
		root, opts, id := factsMember(t)
		installContention(t, &contentionScript{steps: []contentionStep{pendingRefusal(10 * time.Second), pendingRefusal(10 * time.Second)}})
		events := make(runtimeEvents, 64)
		cancel, done := runRuntimeSubscription(t, root, opts, events)
		snapshot := nextRuntimeEvent(t, events, func(e groupEvent) bool { return true })
		if snapshot.Event != "snapshot" || snapshot.Seq != 1 || snapshot.Tasks[id] != "review" {
			t.Fatalf("first event: %+v", snapshot)
		}
		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Fatalf("cancel=%v", err)
		}
	})
	t.Run("limit", func(t *testing.T) {
		root, opts, _ := factsMember(t)
		installContention(t, &contentionScript{rest: pendingRefusal(15 * time.Second)})
		events := make(runtimeEvents, 64)
		_, done := runRuntimeSubscription(t, root, opts, events)
		failure := nextRuntimeEvent(t, events, func(e groupEvent) bool { return true })
		if err := <-done; err == nil {
			t.Fatal("terminal event ended with status 0")
		}
		if failure.Event != "read-error" || failure.Seq != 1 || failure.ReadStatus != "recoverable" || len(failure.Tasks) != 0 {
			t.Fatalf("terminal event: %+v", failure)
		}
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
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel=%v", err)
	}
	if time.Since(started) > 400*time.Millisecond {
		t.Fatal("cancellation waited for the retry interval")
	}
	if calls := script.callCount(); calls != 2 {
		t.Fatalf("reads=%d", calls)
	}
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
			if err := <-done; !errors.Is(err, test.refusal) {
				t.Fatalf("exit=%v", err)
			}
			if failure.Event != "membership-unknown" || failure.Seq != 2 || failure.ReadStatus != "invalid" {
				t.Fatalf("terminal event: %+v", failure)
			}
			if calls := script.callCount(); calls != 2 {
				t.Fatalf("reads=%d; want no retry", calls)
			}
		})
	}
}
