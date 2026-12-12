package worker

import (
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/statemachine/workeranswerreplay"
	"github.com/dualface/kander/v2/internal/statemachine/workerdelivery"
	"github.com/dualface/kander/v2/internal/statemachine/workerhandover"
	"github.com/dualface/kander/v2/internal/statemachine/workerschedule"
)

// marked reports whether a lease is marked lost and not stopped yet.
func (w *loop) marked() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return len(w.lostMarks) > 0
}

func TestScheduleRefusals(t *testing.T) {
	last := reclaimRoundBudget - remote.TaskWorktreeTimeout
	if !admitReclaimCard(false, last) || admitReclaimCard(false, last+1) || admitReclaimCard(true, 0) {
		t.Fatal("reclaim failed its cancellation or full-budget boundary")
	}
	for _, event := range []workerschedule.Event{
		workerschedule.StartLoop{Enabled: true, Running: true},
		workerschedule.Reclaim{Terminal: true, Cancelled: true},
		workerschedule.Reclaim{},
		workerschedule.QuietWait{Executor: true, Unconfirmed: true},
		workerschedule.EndLease{Stopped: true},
		workerschedule.EndLease{Integration: true},
		workerschedule.EnterOutage{Observed: true},
		workerschedule.MoveProbe{},
		workerschedule.AllowRenewal{FailedHere: true, Due: true, Selected: true},
		workerschedule.ClearMarks{Renewing: true},
		workerschedule.ClearMarks{Marked: true},
	} {
		if scheduleAllows(event) {
			t.Errorf("allowed %#v", event)
		}
	}
}

func TestScheduleProbeSaturation(t *testing.T) {
	var previous time.Duration
	for _, want := range []time.Duration{30, 60, 120, 240, 300, 300} {
		delay, ok := nextProbeDelay(previous, 5*time.Minute, true)
		if !ok || delay != want*time.Second {
			t.Fatalf("after %s got %s, %v", previous, delay, ok)
		}
		previous = delay
	}
	for _, limit := range []time.Duration{time.Millisecond, 30*time.Second + 1} {
		if d, ok := nextProbeDelay(30*time.Second, limit, true); !ok || d != limit {
			t.Fatalf("expected exact cap %s, got %s", limit, d)
		}
	}
	if d, ok := nextProbeDelay(previous, 5*time.Minute, false); !ok || d != 0 {
		t.Fatal("delay carried into normal renewal interval")
	}
}

func TestHandoverCannotReleaseEarlyOrResumeWithoutLock(t *testing.T) {
	flow := handoverFlow{state: workerhandover.Initial(workerhandover.Params{})}
	rejected := func(e workerhandover.Event) {
		t.Helper()
		before := flow.state
		if err := flow.apply(handoverStep{e, func() { t.Fatalf("ran rejected effect %T", e) }}); err == nil || flow.state != before {
			t.Fatalf("did not refuse %T", e)
		}
	}
	rejected(workerhandover.DrainRenewals{Idle: true, ProbePassed: true})
	rejected(workerhandover.ReleaseLock{})
	flow.state.Phase = workerhandover.HandoverPhaseReleased
	rejected(workerhandover.RetakeLock{})
	rejected(workerhandover.StartLog{})
	rejected(workerhandover.StartRenewals{})
}

func TestAnswerSettlementMustPassBothKernels(t *testing.T) {
	w := new(loop)
	for _, rechecked := range []bool{false, true} {
		a := &answerAttempt{kind: answerRejection, request: "r", srvState: workerdelivery.SrvStateOpen, rechecked: rechecked}
		if rechecked {
			a.srvState = workerdelivery.SrvStateReserved
		}
		table := &replayTable{attempts: []*answerAttempt{a}}
		c := remote.Credential{}
		slot := projectReplaySlot(table, a.request, a.kind, false, false, workeranswerreplay.SrvViewActiveNote)
		invalid := slot
		invalid.Attempt = workeranswerreplay.AttemptSlotNone
		before := a.srvState
		if w.settleAnswer(t.Context(), nil, c, table, a, invalid) || a.srvState != before {
			t.Fatal("empty slot advanced delivery")
		}
		c.Delivered = []string{"r"}
		if w.settleAnswer(t.Context(), nil, c, table, a, slot) || a.srvState != before || table.pending(a.request, a.kind) != a {
			t.Fatal("rejected transition changed the replay or delivery state")
		}
		c.Delivered = nil
		if !w.settleAnswer(t.Context(), nil, c, table, a, slot) || a.srvState != workerdelivery.SrvStateRejected {
			t.Fatalf("rejection not committed, rechecked=%t", rechecked)
		}
	}
}
