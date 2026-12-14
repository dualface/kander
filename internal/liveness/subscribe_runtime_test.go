package liveness

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

type runtimeEvents chan groupEvent

func (w runtimeEvents) Write(p []byte) (int, error) { return w.WriteContext(context.Background(), p) }
func (w runtimeEvents) WriteContext(ctx context.Context, p []byte) (int, error) {
	var event groupEvent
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

func nextRuntimeEvent(t *testing.T, events runtimeEvents, match func(groupEvent) bool) groupEvent {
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
			return groupEvent{}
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

// Reverse the historical audit: a real slow probe cannot hold the scan or stop.
func TestAuditProbeBlocksScanAndCancellation(t *testing.T) {
	root, opts, id := factsMember(t)
	testassert.NoErr(t, testassert.ErrOf(board.MoveEntry(currentEntry(t, root, id), root, "working")))
	setLocation(t, currentEntry(t, root, id).Document, "codex wanted", "herdr:w1:t1:w1:p0")
	dir := installBatchFake(t, false)
	events := make(runtimeEvents, 32)
	cancel, done := runRuntimeSubscription(t, root, opts, events)
	nextRuntimeEvent(t, events, func(e groupEvent) bool { return e.Event == "snapshot" })
	deadline := time.Now().Add(time.Second)
	for {
		if _, err := os.Stat(filepath.Join(dir, "w1:p0")); err == nil {
			break
		}
		testassert.False(t, time.Now().After(deadline), "probe never started")
		time.Sleep(time.Millisecond)
	}
	testassert.NoErr(t, testassert.ErrOf(board.MoveEntry(currentEntry(t, root, id), root, "review")))
	event := nextRuntimeEvent(t, events, func(e groupEvent) bool { return e.Event == "state-change" })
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
	setTaskGroup(t, path, opts.Group)
	setLocation(t, path, "codex wanted", "herdr:w1:t1:w1:p0")
	opts.Members = append(opts.Members, deadID)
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
	alive := nextRuntimeEvent(t, events, func(e groupEvent) bool { return e.Event == "heartbeat" && e.Liveness[deadID].Status == Alive })
	testassert.False(t, alive.Liveness[deadID].ObservedAt == nil || alive.Liveness[deadID].RuntimeState != "working", "observation=%+v", alive)
	testassert.NoErr(t, os.WriteFile(marker, []byte("dead"), 0600))
	// Continue changing one card while the other agent disappears.
	updates := make(chan struct{})
	updateErr := make(chan error, 1)
	go func() {
		defer close(updates)
		for {
			// Wait after each update, not on a fixed tick: when a slow fsync makes an
			// update outlast the tick, a ticker starts the next update the moment the
			// card lock is released, and the subscription's 10ms shared-lock poll can
			// miss every release window and starve behind this writer.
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
	stopped := nextRuntimeEvent(t, events, func(e groupEvent) bool { return e.Event == "heartbeat" && e.Liveness[deadID].Status == Stopped })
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
	testassert.NoErr(t, testassert.ErrOf(board.MoveEntry(currentEntry(t, root, id), root, "working")))
	s, err := newSubscription(opts)
	testassert.NoErr(t, err)
	facts, err := s.readContext(context.Background(), root)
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
	current, err := s.readContext(context.Background(), root)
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
	testassert.NoErr(t, testassert.ErrOf(board.MoveEntry(currentEntry(t, root, id), root, "working")))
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
	testassert.NoErr(t, testassert.ErrOf(board.MoveEntry(currentEntry(t, root, id), root, "review")))
	return root, subscribeOptions{Group: group, Members: []string{id}, Refresh: .001, Heartbeat: .02, Follow: true}, id
}

func factsUpdate(root, id string, change func(string) string) error {
	snapshot, err := board.ReadSnapshot(root, id)
	if err != nil {
		return err
	}
	return board.UpdateDocument(root, id, board.UpdateOptions{Document: "spec.md", Text: change(snapshot.Text), ExpectedRevision: snapshot.Revision})
}

func factsEvents(t *testing.T, root string, opts subscribeOptions, onEvent func(groupEvent) error) ([]groupEvent, error) {
	t.Helper()
	// Mutations in the snapshot callback must finish within one scan interval.
	// Output delivery is asynchronous; these facts tests intentionally use a
	// slower scan to exercise changes between observations.
	opts.Refresh = max(opts.Refresh, .25)
	opts.Heartbeat = max(opts.Heartbeat, .5)
	stop := make(chan struct{})
	var once sync.Once
	finish := func() { once.Do(func() { close(stop) }) }
	timer := time.AfterFunc(5*time.Second, finish)
	defer timer.Stop()
	writer := &clockEvents{onEvent: func(event groupEvent) error {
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

// Reverse the historical invisible round trip using committed directory moves.
func TestAuditRoundTripIsInvisible(t *testing.T) {
	for _, roundTrip := range []bool{false, true} {
		t.Run(map[bool]string{false: "same-state", true: "round-trip"}[roundTrip], func(t *testing.T) {
			root, opts, id := factsMember(t)
			opts.Refresh, opts.Heartbeat = 1, 1.5
			var dispatch board.Dispatch
			if roundTrip {
				dispatch = prepareSubscriptionDispatch(t, root, id, "sync", time.Minute)
			}
			events, err := factsEvents(t, root, opts, func(event groupEvent) error {
				if event.Event != "snapshot" {
					return nil
				}
				if roundTrip {
					if _, err := board.MoveWithOptions(currentEntry(t, root, id), root, "working", board.MoveOptions{Authorization: dispatch.Authorization}); err != nil {
						return err
					}
				}
				snapshot, err := board.ReadSnapshot(root, id)
				if err != nil {
					return err
				}
				if err := board.UpdateDocument(root, id, board.UpdateOptions{Document: "spec.md", Text: snapshot.Text + "\nDelivery updated.\n", ExpectedRevision: snapshot.Revision, Authorization: dispatch.Authorization}); err != nil {
					return err
				}
				if roundTrip {
					_, err := board.MoveWithOptions(currentEntry(t, root, id), root, "review", board.MoveOptions{Authorization: dispatch.Authorization, DeliveryCommit: strings.Repeat("b", 40)})
					return err
				}
				return nil
			})
			testassert.NoErr(t, err)
			testassert.False(t, len(events) != 3 || events[1].Event != "task-update" || !reflect.DeepEqual(events[1].Updated, []string{id}) || len(events[1].Changed) != 0, "events: %+v", events)
			delta := uint64(1)
			if roundTrip {
				delta = 3
			}
			testassert.False(t, events[1].TaskRevisions[id] != events[0].TaskRevisions[id]+delta || events[1].Tasks[id] != "review", "revision facts: %+v", events)
			if roundTrip {
				assertSubscriptionReceipt(t, events[1], id, dispatch, "review")
			} else if len(events[1].Dispatches) != 0 {
				t.Fatal("legacy update fabricated business completion")
			}
		})
	}
}

func addFactsExternal(t *testing.T, root, slug, group string) string {
	t.Helper()
	testassert.NoErr(t, testassert.ErrOf(board.NewTask(root, "chore", slug, "External", "en", false)))
	testassert.NoErr(t, factsUpdate(root, todayID(slug), func(text string) string { return strings.Replace(text, "- TASK_GROUP:", "- TASK_GROUP: "+group, 1) }))
	return todayID(slug)
}

// Reverse frozen group expansion and compare a restarted snapshot to dependencies.
func TestAuditWatchedGroupMembershipIsFrozen(t *testing.T) {
	root, opts, id := factsMember(t)
	group := "20260908-facts-external-group"
	first := addFactsExternal(t, root, "facts-first", group)
	opts.Watch = []string{group}
	var added string
	events, err := factsEvents(t, root, opts, func(event groupEvent) error {
		if event.Event == "snapshot" {
			added = addFactsExternal(t, root, "facts-added", group)
		}
		return nil
	})
	testassert.NoErr(t, err)
	testassert.False(t, len(events) != 3 || events[1].Event != "membership-change" || len(events[1].Watched) != 2 || events[1].Tasks[added] != "backlog" || events[1].TaskRevisions[added] == 0 || events[1].Tasks[first] != "backlog", "events: %+v", events)
	testassert.False(t, events[0].MembershipVersions[group] == events[1].MembershipVersions[group] || !reflect.DeepEqual(events[1].WatchReferences, opts.Watch), "missing membership version/reference")
	restarted, err := factsEvents(t, root, opts, nil)
	testassert.NoErr(t, err)
	scanned, err := board.Scan(root)
	testassert.NoErr(t, err)
	text, err := scanned.Document(id)
	testassert.NoErr(t, err)
	// Dependency resolution consumes the same immutable membership; only the
	// source contract is supplied separately to avoid changing a frozen card.
	docs := map[string]string{id: strings.Replace(text, "## DISCUSSION", "## DISCUSSION\n\n```text\nPREREQUISITES: "+group+"\n```", 1)}
	deps, err := board.TaskDependenciesOf(scanned.Entries[id], scanned, docs)
	testassert.NoErr(t, err)
	testassert.DeepEq(t, restarted[0].Watched, deps.ExpandedTaskIDs, "restart %v dependencies %v", restarted[0].Watched, deps.ExpandedTaskIDs)
}

func TestSubscribeMembershipRemovalRequiresReconciliation(t *testing.T) {
	for _, mode := range []string{"removed", "regrouped"} {
		t.Run(mode, func(t *testing.T) {
			root, opts, _ := factsMember(t)
			group := "20260908-removal-group"
			external := addFactsExternal(t, root, "facts-removal", group)
			opts.Watch = []string{group}
			events, err := factsEvents(t, root, opts, func(event groupEvent) error {
				if event.Event != "snapshot" {
					return nil
				}
				if mode == "removed" {
					return os.RemoveAll(currentEntry(t, root, external).Path)
				}
				return factsUpdate(root, external, func(text string) string { return strings.Replace(text, group, "20260908-another-group", 1) })
			})
			testassert.NoErr(t, err)
			testassert.False(t, len(events) != 3 || events[1].Event != "membership-change" || !reflect.DeepEqual(events[1].Removed, []string{external}) || len(events[1].Memberships[group]) != 0, "events: %+v", events)
			testassert.False(t, !events[1].ReconciliationRequired || !events[2].ReconciliationRequired || !events[2].MembershipComplete, "removal silently released dependency")
		})
	}
}

// Reverse silent omission, both on startup and after the initial snapshot.
func TestAuditWatchedGroupSilentlyOmitsUnreadableMember(t *testing.T) {
	for _, atStart := range []bool{true, false} {
		t.Run(map[bool]string{true: "startup", false: "refresh"}[atStart], func(t *testing.T) {
			root, opts, _ := factsMember(t)
			group := "20260908-unreadable-group"
			addFactsExternal(t, root, "facts-readable", group)
			bad := addFactsExternal(t, root, "facts-unreadable", group)
			opts.Watch = []string{group}
			corrupt := func() error { return os.WriteFile(currentEntry(t, root, bad).Document, []byte{0xff}, 0600) }
			if atStart {
				testassert.NoErr(t, corrupt())
			}
			events, err := factsEvents(t, root, opts, func(event groupEvent) error {
				if !atStart && event.Event == "snapshot" {
					return corrupt()
				}
				return nil
			})
			testassert.Err(t, err, "unreadable member accepted")
			last := events[len(events)-1]
			testassert.False(t, last.Event != "membership-unknown" || last.MembershipComplete || !last.ReconciliationRequired || last.ReadStatus != "invalid", "unsafe event: %+v", last)
			scanned, err := board.Scan(root)
			testassert.NoErr(t, err)
			testassert.NotNil(t, scanned.GroupMembership().ErrFor(), "lost document failure")
		})
	}
}

func TestSubscribeRejectsDuplicateTargetsAndUnknownStructure(t *testing.T) {
	for _, mode := range []string{"member-alias", "watch-alias", "overlap", "group-overlap", "duplicate-card", "missing-spec", "unrelated-invalid", "own-regrouped", "invalid-group", "duplicate-group"} {
		t.Run(mode, func(t *testing.T) {
			root, opts, id := factsMember(t)
			group := "20260908-duplicates-group"
			external := addFactsExternal(t, root, "facts-external", group)
			opts.Watch = []string{group}
			switch mode {
			case "member-alias":
				opts.Members = append(opts.Members, id+".md")
			case "watch-alias":
				opts.Watch = []string{external, external + ".md"}
			case "overlap":
				opts.Watch = []string{id}
			case "group-overlap":
				opts.Watch = append(opts.Watch, external)
			case "duplicate-card":
				data, err := os.ReadFile(currentEntry(t, root, external).Document)
				testassert.NoErr(t, err)
				testassert.NoErr(t, os.WriteFile(filepath.Join(root, "todo", external+".md"), data, 0600))
			case "missing-spec":
				testassert.NoErr(t, os.Remove(currentEntry(t, root, external).Document))
			case "unrelated-invalid":
				testassert.NoErr(t, os.WriteFile(filepath.Join(root, "backlog", "unknown.txt"), []byte("unknown owner"), 0600))
			case "invalid-group", "duplicate-group":
				path := currentEntry(t, root, external).Document
				data, err := os.ReadFile(path)
				testassert.NoErr(t, err)
				text := string(data)
				if mode == "invalid-group" {
					text = strings.Replace(text, group, "not-a-group", 1)
				} else {
					text = strings.Replace(text, "- TASK_GROUP:", "- TASK_GROUP: 20260908-other-group\n- TASK_GROUP:", 1)
				}
				testassert.NoErr(t, os.WriteFile(path, []byte(text), 0600))
			case "own-regrouped":
				opts.Group = "20260908-wrong-group"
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
	// Exercise the actual wire shape, including explicit completeness flags.
	raw := testkit.MarshalJSON(t, events[0])
	wire := testkit.UnmarshalJSON[map[string]any](t, raw)
	testassert.False(t, wire["task_revisions"] == nil || wire["membership_complete"] != true || wire["read_status"] != "committed", "wire: %s", raw)
}

func TestSubscribeRegroupWithinWatchedUnionRequiresReconciliation(t *testing.T) {
	root, opts, _ := factsMember(t)
	first, second := "20260908-first-group", "20260908-second-group"
	moved := addFactsExternal(t, root, "facts-regroup", first)
	addFactsExternal(t, root, "facts-stays", second)
	opts.Watch = []string{first, second}
	events, err := factsEvents(t, root, opts, func(event groupEvent) error {
		if event.Event == "snapshot" {
			return factsUpdate(root, moved, func(text string) string { return strings.Replace(text, first, second, 1) })
		}
		return nil
	})
	testassert.NoErr(t, err)
	found := false
	for _, event := range events {
		if event.Event == "membership-change" {
			found = true
			testassert.False(t, len(event.Watched) != 2 || !reflect.DeepEqual(event.Removed, []string{moved}) || !event.ReconciliationRequired, "ownership loss hidden by union: %+v", event)
		}
	}
	testassert.True(t, found, "missing ownership change")
}

func TestSubscribeWatchOnlyMonitorsCardsOutsideTaskGroups(t *testing.T) {
	if opts, errText := parseSubscribeArgs([]string{"--heartbeat", "600", "--watch", "a-task", "--watch", "b-task"}); errText != "" || opts.Group != "" || len(opts.Members) != 0 || len(opts.Watch) != 2 {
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
	testassert.False(t, snapshot["event"] != "snapshot" || snapshot["group_id"] != "", "snapshot=%s", buf.String())
	tasks, _ := snapshot["tasks"].(map[string]any)
	testassert.False(t, tasks[firstID] != "working" || tasks[secondID] != "working", "tasks=%v", snapshot["tasks"])
}
