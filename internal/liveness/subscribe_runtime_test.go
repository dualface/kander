package liveness

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/board/boardtest"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

type runtimeEvents chan subscriptionEvent

func (w runtimeEvents) Write(p []byte) (int, error) { return w.WriteContext(context.Background(), p) }
func (w runtimeEvents) WriteContext(ctx context.Context, p []byte) (int, error) {
	var event subscriptionEvent
	if err := json.Unmarshal(p, &event); err != nil {
		return 0, err
	}
	select {
	case w <- event:
		return len(p), nil
	case <-ctx.Done():
		return 0, ctx.Err()
	}
}

func nextRuntimeEvent(t *testing.T, events runtimeEvents, match func(subscriptionEvent) bool) subscriptionEvent {
	t.Helper()
	timer := time.NewTimer(2 * time.Second)
	defer timer.Stop()
	for {
		select {
		case event := <-events:
			if match(event) {
				return event
			}
		case <-timer.C:
			t.Fatal("subscription event deadline")
			return subscriptionEvent{}
		}
	}
}

func runRuntimeSubscription(t *testing.T, root string, opts subscribeOptions, w io.Writer) (context.CancelFunc, <-chan error) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	joined := make(chan struct{})
	go func() { done <- subscribeContext(ctx, root, opts, w, nil); close(joined) }()
	t.Cleanup(func() {
		cancel()
		select {
		case <-joined:
		case <-time.After(3 * time.Second):
			t.Error("subscription resources did not join")
		}
	})
	return cancel, done
}

func TestAuditProbeBlocksScanAndCancellation(t *testing.T) {
	root, opts, id := factsMember(t)
	testassert.NoErr(t, testassert.ErrOf(boardtest.MoveEntry(currentEntry(t, root, id), root, "working")))
	setLocation(t, currentEntry(t, root, id).Document, "codex wanted", "herdr:w1:t1:w1:p0")
	dir := installBatchFake(t, false)
	events := make(runtimeEvents, 32)
	cancel, done := runRuntimeSubscription(t, root, opts, events)
	nextRuntimeEvent(t, events, func(e subscriptionEvent) bool { return e.Event == "snapshot" })
	deadline := time.Now().Add(time.Second)
	for {
		if _, err := os.Stat(filepath.Join(dir, "w1:p0")); err == nil {
			break
		}
		testassert.False(t, time.Now().After(deadline), "probe never started")
		time.Sleep(time.Millisecond)
	}
	testassert.NoErr(t, testassert.ErrOf(boardtest.MoveEntry(currentEntry(t, root, id), root, "review")))
	event := nextRuntimeEvent(t, events, func(e subscriptionEvent) bool { return e.Event == "state-change" })
	testassert.Eq(t, event.Tasks[id], "review", "state")
	started := time.Now()
	cancel()
	testassert.ErrIs(t, <-done, context.Canceled, "cancel")
	testassert.False(t, time.Since(started) > 400*time.Millisecond, "cancellation waited for slow probe")
	assertBatchPeakAndCleanup(t, dir, 1, 1)
}

func TestSubscribeChangesStillObserveAgentDeath(t *testing.T) {
	root, opts, id := factsMember(t)
	deadID, path := makeWorking(t, "runtime-death", "Agent")
	setLocation(t, path, "codex wanted", "herdr:w1:t1:w1:p0")
	opts.Watch = append(opts.Watch, deadID)
	opts.Heartbeat = .06
	installPOSIXFakes(t, true)
	marker := filepath.Join(t.TempDir(), "dead")
	t.Setenv("RUNTIME_DEAD", marker)
	script := `#!/bin/sh
if [ -f "$RUNTIME_DEAD" ]; then
 if [ "$2" = list ]; then echo '{"result":{"panes":[]}}'; else echo '{"id":"cli:pane:get","error":{"code":"pane_not_found","message":"gone"}}' >&2; exit 1; fi
else
 echo '{"result":{"pane":{"pane_id":"w1:p0","agent":"codex","agent_status":"working","agent_session":{"value":"wanted"}}}}'
fi
`
	testassert.NoErr(t, os.WriteFile(filepath.Join(os.Getenv("PATH"), "herdr"), []byte(script), 0700))
	events := make(runtimeEvents, 64)
	cancel, done := runRuntimeSubscription(t, root, opts, events)
	alive := nextRuntimeEvent(t, events, func(e subscriptionEvent) bool { return e.Event == "heartbeat" && e.Liveness[deadID].Status == Alive })
	testassert.False(t, alive.Liveness[deadID].ObservedAt == nil || alive.Liveness[deadID].RuntimeState != "working", "observation=%+v", alive)
	testassert.NoErr(t, os.WriteFile(marker, []byte("dead"), 0600))

	updates := make(chan struct{})
	updateErr := make(chan error, 1)
	go func() {
		defer close(updates)
		for {

			select {
			case <-done:
				return
			case <-time.After(8 * time.Millisecond):
				if err := factsUpdate(root, id, func(s string) string { return s + "\nChanged.\n" }); err != nil {
					updateErr <- err
					return
				}
			}
		}
	}()
	stopped := nextRuntimeEvent(t, events, func(e subscriptionEvent) bool { return e.Event == "heartbeat" && e.Liveness[deadID].Status == Stopped })
	testassert.False(t, stopped.Liveness[deadID].ObservedAt == nil || !stopped.Liveness[deadID].ObservedAt.After(*alive.Liveness[deadID].ObservedAt), "no new death observation: %+v", stopped)
	cancel()
	<-updates
	select {
	case err := <-updateErr:
		t.Fatal(err)
	default:
	}
}

func TestSubscriptionRejectsSupersededObservations(t *testing.T) {
	root, opts, id := factsMember(t)
	testassert.NoErr(t, testassert.ErrOf(boardtest.MoveEntry(currentEntry(t, root, id), root, "working")))
	s, err := newSubscription(opts)
	testassert.NoErr(t, err)
	facts, err := readSubscriptionFacts(s, context.Background(), root)
	testassert.NoErr(t, err)
	text, _ := facts.scanned.Document(id)
	p := newSubscriptionProbes(context.Background())
	defer p.finish()
	report := Report{TaskID: id, Agent: "codex", Status: Alive, RuntimeState: "working", ObservationValid: true, ObservedAt: time.Now(), Identity: identityFrom(facts.scanned.Entries[id], text)}
	cache := func() { p.cached[id] = subscriptionObservation{revision: facts.revisions[id], report: report} }
	cache()
	live := p.liveness(facts, time.Second)[id]
	testassert.False(t, !live.ObservationValid || live.ObservedAt == nil, "valid report lost: %+v", live)
	report.ObservedAt = time.Now().Add(-time.Minute)
	cache()
	if live := p.liveness(facts, time.Second)[id]; !live.Stale || live.Status != Unknown || live.ObservationValid {
		t.Fatalf("expired alive report reused: %+v", live)
	}
	report.ObservedAt = time.Now()
	cache()
	testassert.NoErr(t, factsUpdate(root, id, func(text string) string { return text + "\nUpdated.\n" }))
	current, err := readSubscriptionFacts(s, context.Background(), root)
	testassert.NoErr(t, err)
	if live := p.liveness(current, time.Second)[id]; live.Status != Unknown || live.ObservedAt != nil {
		t.Fatalf("old revision reused: %+v", live)
	}
	facts = current
	cache()
	report.Identity.Session = "old-session"
	cache()
	if live := p.liveness(current, time.Second)[id]; live.Status != Unknown || live.ObservedAt != nil {
		t.Fatalf("old session reused: %+v", live)
	}
}

type waitingWriter struct {
	started  chan struct{}
	returned chan struct{}
}

func (w *waitingWriter) Write([]byte) (int, error) { panic("uncancellable Write called") }
func (w *waitingWriter) WriteContext(ctx context.Context, p []byte) (int, error) {
	close(w.started)
	defer close(w.returned)
	<-ctx.Done()
	return 0, ctx.Err()
}

type unsupportedWriter struct{ called bool }

func (w *unsupportedWriter) Write(p []byte) (int, error) { w.called = true; return len(p), nil }

func TestSubscriptionOutputBounds(t *testing.T) {
	t.Run("queue-full", func(t *testing.T) {
		writer := &waitingWriter{started: make(chan struct{}), returned: make(chan struct{})}
		q := newSubscriptionOutput(context.Background(), writer)
		testassert.NoErr(t, testassert.ErrOf(q.Write([]byte("first\n"))))
		<-writer.started
		for n := 0; n < subscriptionQueueSize; n++ {
			testassert.NoErr(t, testassert.ErrOf(q.Write([]byte("next\n"))))
		}
		testassert.ErrContains(t, testassert.ErrOf(q.Write([]byte("overflow\n"))), "16", "overflow")
		testassert.ErrIs(t, q.finish(), context.Canceled, "join")
		select {
		case <-writer.returned:
		default:
			t.Fatal("writer survived exit")
		}
	})
	t.Run("line-limit", func(t *testing.T) {
		q := newSubscriptionOutput(context.Background(), contextWriteFunc(func(ctx context.Context, p []byte) (int, error) { return len(p), nil }))
		testassert.Err(t, testassert.ErrOf(q.Write(make([]byte, subscriptionMaxLine+1))), "unbounded line accepted")
		testassert.NoErr(t, q.finish())
	})
	t.Run("unsupported", func(t *testing.T) {
		root, opts, _ := factsMember(t)
		writer := &unsupportedWriter{}
		err := subscribeContext(context.Background(), root, opts, writer, nil)
		testassert.False(t, err == nil || writer.called, "unsupported writer invoked: %v", err)
	})
	t.Run("deadline-includes-queue", func(t *testing.T) {
		writer := &waitingWriter{started: make(chan struct{}), returned: make(chan struct{})}
		q := newSubscriptionOutput(context.Background(), writer)
		q.lines <- queuedLine{data: []byte("expired"), deadline: time.Now().Add(-time.Second)}
		testassert.ErrIs(t, q.finish(), context.DeadlineExceeded, "deadline")
		select {
		case <-writer.returned:
		default:
			t.Fatal("writer survived deadline")
		}
	})
}

func moveRuntimeWorking(t *testing.T, root, id string) {
	t.Helper()
	testassert.NoErr(t, testassert.ErrOf(boardtest.MoveEntry(currentEntry(t, root, id), root, "working")))
}

func TestSubscribeQueueOverflowIsNotSuccessfulCancellation(t *testing.T) {
	root, opts, _ := factsMember(t)
	opts.Heartbeat = .001
	writer := &waitingWriter{started: make(chan struct{}), returned: make(chan struct{})}
	started := time.Now()
	testassert.ErrContains(t, Subscribe(root, opts, writer, make(chan struct{})), "16", "queue overflow masked as successful stop")
	testassert.False(t, time.Since(started) > time.Second, "queue overflow failed to cancel output")
	select {
	case <-writer.returned:
	default:
		t.Fatal("writer survived overflow")
	}
}

func factsMember(t *testing.T) (string, subscribeOptions, string) {
	t.Helper()
	root := tempBoard(t)
	id, path := makeWorking(t, "facts-member", "Member")
	group := "20260908-facts-group"
	setTaskGroup(t, path, group)
	testassert.NoErr(t, testassert.ErrOf(boardtest.MoveEntry(currentEntry(t, root, id), root, "review")))
	return root, subscribeOptions{Watch: []string{id}, Refresh: .001, Heartbeat: .02, Follow: true}, id
}

func factsUpdate(root, id string, change func(string) string) error {
	snapshot, err := boardtest.ReadSnapshot(root, id)
	if err != nil {
		return err
	}
	return boardtest.UpdateDocument(root, id, board.UpdateOptions{Document: "spec.md", Text: change(snapshot.Text), ExpectedRevision: snapshot.Revision})
}

func factsEvents(t *testing.T, root string, opts subscribeOptions, onEvent func(subscriptionEvent) error) ([]subscriptionEvent, error) {
	t.Helper()

	opts.Refresh = max(opts.Refresh, .25)
	opts.Heartbeat = max(opts.Heartbeat, .5)
	stop := make(chan struct{})
	var once sync.Once
	finish := func() { once.Do(func() { close(stop) }) }
	timer := time.AfterFunc(5*time.Second, finish)
	defer timer.Stop()
	writer := &clockEvents{onEvent: func(event subscriptionEvent) error {
		if onEvent != nil {
			if err := onEvent(event); err != nil {
				return err
			}
		}
		if event.Event == "heartbeat" {
			finish()
		}
		return nil
	}}
	err := Subscribe(root, opts, writer, stop)
	for i, event := range writer.events {
		testassert.False(t, event.SchemaVersion != 1 || event.Seq != uint64(i+1) || len(event.SubscriptionID) != 32 || event.ObservedAt.IsZero(), "invalid envelope: %+v", event)
		testassert.Eq(t, event.SubscriptionID, writer.events[0].SubscriptionID, "subscription ID changed")
	}
	return writer.events, err
}

func addFactsExternal(t *testing.T, root, slug, group string) string {
	t.Helper()
	testassert.NoErr(t, testassert.ErrOf(boardtest.NewTask(root, "chore", slug, "External", "en", false)))
	testassert.NoErr(t, factsUpdate(root, todayID(slug), func(text string) string { return strings.Replace(text, "- TASK_GROUP:", "- TASK_GROUP: "+group, 1) }))
	return todayID(slug)
}

func TestSubscribeRejectsDuplicateTargetsAndUnknownStructure(t *testing.T) {
	for _, mode := range []string{"member-alias", "duplicate"} {
		t.Run(mode, func(t *testing.T) {
			root, opts, id := factsMember(t)
			switch mode {
			case "member-alias":
				opts.Watch = append(opts.Watch, id+".md")
			case "duplicate":
				opts.Watch = append(opts.Watch, id)
			}
			testassert.Err(t, testassert.ErrOf(factsEvents(t, root, opts, nil)), "invalid membership accepted")
		})
	}
}

func TestSubscribeExplicitTargetsIgnoreUnrelatedKnownProblems(t *testing.T) {
	root, opts, _ := factsMember(t)
	testassert.NoErr(t, os.WriteFile(filepath.Join(root, "backlog", "unrelated.txt"), []byte("invalid"), 0600))
	events, err := factsEvents(t, root, opts, nil)
	testassert.False(t, err != nil || len(events) != 2, "unrelated scan: %+v %v", events, err)

	raw := testkit.MarshalJSON(t, events[0])
	wire := testkit.UnmarshalJSON[map[string]any](t, raw)
	testassert.False(t, wire["task_revisions"] == nil || wire["membership_complete"] != true || wire["read_status"] != "committed", "wire: %s", raw)
}

func TestSubscribeMonitorsExplicitTasks(t *testing.T) {
	if opts, errText := parseSubscribeArgs([]string{"--heartbeat", "600", "--watch", "a-task", "--watch", "b-task"}); errText != "" || len(opts.Watch) != 2 {
		t.Fatalf("watch-only args: opts=%+v err=%q", opts, errText)
	}
	for _, args := range [][]string{{}, {"20260913-only-group"}, {"--refresh", "1"}} {
		_, errText := parseSubscribeArgs(args)
		testassert.False(t, errText == "", "args %v: err=%q", args, errText)
	}
	root := tempBoard(t)
	firstID, _ := makeWorking(t, "watch-only-first", "独立一")
	secondID, _ := makeWorking(t, "watch-only-second", "独立二")
	buf, _, finish := startTestSubscription(t, root, subscribeOptions{Watch: []string{firstID, secondID}, Refresh: 0.05, Heartbeat: 2})
	deadline := time.Now().Add(2 * time.Second)
	var snapshot map[string]any
	for time.Now().Before(deadline) && snapshot["event"] != "snapshot" {
		if line := firstJSONLine(buf.String()); line != "" {
			_ = json.Unmarshal([]byte(line), &snapshot)
		}
		time.Sleep(20 * time.Millisecond)
	}
	finish()
	testassert.False(t, snapshot["event"] != "snapshot" || snapshot["group_id"] != nil, "snapshot=%s", buf.String())
	tasks, _ := snapshot["tasks"].(map[string]any)
	testassert.False(t, tasks[firstID] != "working" || tasks[secondID] != "working", "tasks=%v", snapshot["tasks"])
}
