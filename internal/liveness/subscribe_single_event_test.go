package liveness

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/board/boardtest"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/testassert"
)

func singleEvents(t *testing.T, root string, opts subscribeOptions, onEvent func(subscriptionEvent) error) ([]subscriptionEvent, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return singleEventsContext(ctx, root, opts, onEvent)
}

func singleEventsContext(ctx context.Context, root string, opts subscribeOptions, onEvent func(subscriptionEvent) error) ([]subscriptionEvent, error) {
	opts.Follow = false
	writer := &clockEvents{onEvent: func(event subscriptionEvent) error {
		if onEvent == nil {
			return nil
		}
		return onEvent(event)
	}}
	err := subscribeContext(ctx, root, opts, writer, nil)
	return writer.events, err
}

func eventNames(events []subscriptionEvent) []string {
	names := make([]string, len(events))
	for i, event := range events {
		names[i] = event.Event
	}
	return names
}

func requireEventNames(t *testing.T, events []subscriptionEvent, err error, want ...string) {
	t.Helper()
	testassert.NoErr(t, err, "single-event subscription ended with %v after %v", err, eventNames(events))
	got := eventNames(events)
	testassert.True(t, reflect.DeepEqual(got, want), "events=%v want %v", got, want)
}

func TestParseSubscribeFollow(t *testing.T) {
	const member = "20260907-clock-task"
	cases := []struct {
		name   string
		args   []string
		follow bool
	}{
		{"absent", []string{"--watch", member}, false},
		{"alone", []string{"--follow", "--watch", member}, true},
		{"after members", []string{"--watch", member, "--follow"}, true},
		{"explicit true", []string{"--follow=true", "--watch", member}, true},
		{"explicit false", []string{"--follow=false", "--watch", member}, false},
		{"with watch", []string{"--follow", "--watch", member}, true},
		{"watch before follow", []string{"--watch", member, "--follow"}, true},
		{"with group members", []string{"--follow", "--watch", "other-task"}, true},
		{"watch only without follow", []string{"--heartbeat", "600", "--watch", member}, false},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			opts, errText := parseSubscribeArgs(test.args)
			testassert.False(t, errText != "" || opts.Follow != test.follow, "follow=%v err=%q want follow=%v", opts.Follow, errText, test.follow)
		})
	}
	opts, _ := parseSubscribeArgs([]string{"--follow", "--heartbeat", "30", "--refresh", "2", "--watch", "other-task"})
	testassert.False(t, opts.Heartbeat != 30 || opts.Refresh != 2 || !reflect.DeepEqual(opts.Watch, []string{"other-task"}), "--follow disturbed other options: %+v", opts)
}

func TestParseSubscribeRejectsUntilEvent(t *testing.T) {
	called := false
	run := func(subscribeOptions) int { called = true; return 0 }
	code, _, stderr := commandtest.Capture(func() int {
		return commandtest.Run(newSubscribeCommand(run), "--until-event", "--watch", "20260907-clock-task")
	})
	testassert.False(t, code != 2 || called || !strings.Contains(stderr, "until-event"), "code=%d called=%v stderr=%q", code, called, stderr)
}

func TestSingleEventExitsAfterStateChange(t *testing.T) {
	root, opts, id := factsMember(t)
	opts.Refresh, opts.Heartbeat = .25, 3600
	events, err := singleEvents(t, root, opts, func(event subscriptionEvent) error {
		if event.Event == "snapshot" {
			_, err := boardtest.MoveEntry(currentEntry(t, root, id), root, "working")
			return err
		}
		return nil
	})
	requireEventNames(t, events, err, "snapshot", "state-change")
	testassert.False(t, events[1].Tasks[id] != "working" || len(events[1].Changed) != 1, "state-change: %+v", events[1])
}

func TestSingleEventExitWaitsForWorkers(t *testing.T) {
	for _, first := range []string{"output", "probe"} {
		t.Run("release "+first+" first", func(t *testing.T) {
			root, opts, id := factsMember(t)
			testassert.NoErr(t, testassert.ErrOf(boardtest.MoveEntry(currentEntry(t, root, id), root, "working")))
			setLocation(t, currentEntry(t, root, id).Document, "codex wanted", "herdr:w1:t1:w1:p0")
			dir := installBatchFake(t, false)
			opts.Refresh, opts.Heartbeat = .05, 3600
			releaseOutput, releaseProbe := make(chan struct{}), make(chan struct{})
			outputHeld, probeHeld := make(chan struct{}), make(chan struct{})
			release := closeOnce
			oldHook := probeWorkerTailHook
			probeWorkerTailHook = func() {
				closeOnce(probeHeld)
				<-releaseProbe
			}
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			done := make(chan struct{})

			t.Cleanup(func() {
				cancel()
				closeOnce(releaseOutput)
				closeOnce(releaseProbe)
				select {
				case <-done:
					probeWorkerTailHook = oldHook
				case <-time.After(10 * time.Second):
					t.Error("the subscription goroutine did not end after cancel and release")
				}
			})
			var events []subscriptionEvent
			var err error
			go func() {
				defer close(done)

				events, err = singleEventsContext(ctx, root, opts, func(event subscriptionEvent) error {
					switch event.Event {
					case "snapshot":
						if err := batchProbeStarted(dir, "w1:p0"); err != nil {
							return err
						}
						snapshot, err := boardtest.ReadSnapshot(root, id)
						if err != nil {
							return err
						}
						_, err = boardtest.MoveEntry(snapshot.Entry, root, "review")
						return err
					case "state-change":
						closeOnce(outputHeld)
						<-releaseOutput
					}
					return nil
				})
			}()
			for _, held := range []chan struct{}{outputHeld, probeHeld} {
				select {
				case <-held:
				case <-time.After(10 * time.Second):
					t.Fatal("a worker barrier was never reached")
				}
			}
			releases := map[string]chan struct{}{"output": releaseOutput, "probe": releaseProbe}
			second := map[string]string{"output": "probe", "probe": "output"}[first]
			release(releases[first])
			select {
			case <-done:
				t.Fatalf("subscribeContext returned while the %s worker was still held", second)
			case <-time.After(300 * time.Millisecond):
			}
			release(releases[second])
			select {
			case <-done:
			case <-time.After(10 * time.Second):
				t.Fatal("subscribeContext did not return after both workers were released")
			}
			requireEventNames(t, events, err, "snapshot", "state-change")
			assertBatchPeakAndCleanup(t, dir, 1, 1)
		})
	}
}

func closeOnce(ch chan struct{}) {
	select {
	case <-ch:
	default:
		close(ch)
	}
}

func TestSingleEventExitsAfterEachWakeEvent(t *testing.T) {
	cases := []struct {
		name   string
		setup  func(t *testing.T, root string, opts *subscribeOptions)
		mutate func(t *testing.T, root string, opts subscribeOptions, id string)
		want   []string
	}{
		{
			name: "task-update",
			mutate: func(t *testing.T, root string, _ subscribeOptions, id string) {
				testassert.NoErr(t, factsUpdate(root, id, func(s string) string { return s + "\nChanged.\n" }))
			},
			want: []string{"snapshot", "task-update"},
		},
		{
			name: "heartbeat",
			setup: func(t *testing.T, root string, opts *subscribeOptions) {
				opts.Refresh, opts.Heartbeat = 3600, .2
			},
			want: []string{"snapshot", "heartbeat"},
		},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			root, opts, id := factsMember(t)
			opts.Refresh, opts.Heartbeat = .25, 3600
			if test.setup != nil {
				test.setup(t, root, &opts)
			}
			events, err := singleEvents(t, root, opts, func(event subscriptionEvent) error {
				if event.Event == "snapshot" && test.mutate != nil {
					test.mutate(t, root, opts, id)
				}
				return nil
			})
			requireEventNames(t, events, err, test.want...)
		})
	}
}

func injectTransactionPending(t *testing.T, targetRoot string) {
	t.Helper()
	testInjectedReadMu.Lock()
	testInjectedReadErr[targetRoot] = &board.Error{Code: "board.transaction_pending", Message: "transaction pending"}
	testInjectedReadMu.Unlock()
	t.Cleanup(func() {
		testInjectedReadMu.Lock()
		delete(testInjectedReadErr, targetRoot)
		testInjectedReadMu.Unlock()
	})
}

func TestSingleEventTerminalEventsMatchFollow(t *testing.T) {
	cases := []struct {
		event      string
		readStatus string
		arrange    func(t *testing.T, root string, opts *subscribeOptions, id string) func(subscriptionEvent) error
	}{
		{"read-error", "recoverable", func(t *testing.T, root string, _ *subscribeOptions, _ string) func(subscriptionEvent) error {
			injectTransactionPending(t, root)
			return nil
		}},
		{"membership-unknown", "invalid", func(t *testing.T, root string, opts *subscribeOptions, _ string) func(subscriptionEvent) error {
			const group = "20260908-terminal-group"
			addFactsExternal(t, root, "terminal-readable", group)
			bad := addFactsExternal(t, root, "terminal-unreadable", group)
			opts.Watch = []string{bad}
			return func(event subscriptionEvent) error {
				if event.Event == "snapshot" {
					return boardtest.PutDocumentRaw(root, bad, "spec.md", []byte{0xff})
				}
				return nil
			}
		}},
	}
	for _, test := range cases {
		t.Run(test.event, func(t *testing.T) {
			if test.readStatus == "recoverable" {

				installFailureCrossesWindow(t)
			}
			run := func(follow bool) ([]subscriptionEvent, string) {
				root, opts, id := factsMember(t)
				opts.Refresh, opts.Heartbeat = .25, 3600
				onEvent := test.arrange(t, root, &opts, id)
				opts.Follow = follow
				ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer cancel()
				writer := &clockEvents{onEvent: func(event subscriptionEvent) error {
					if onEvent == nil {
						return nil
					}
					return onEvent(event)
				}}
				err := subscribeContext(ctx, root, opts, writer, nil)
				testassert.Err(t, err, "follow=%v: terminal event ended with status 0", follow)

				return writer.events, strings.ReplaceAll(err.Error(), root, "<root>")
			}
			followed, followErr := run(true)
			single, singleErr := run(false)
			testassert.Eq(t, followErr, singleErr, "follow")
			testassert.DeepEq(t, eventNames(followed), eventNames(single), "follow=%v single=%v", eventNames(followed), eventNames(single))
			testassert.NotEq(t, len(single), 0, "no terminal event written")
			last := single[len(single)-1]
			testassert.False(t, last.Event != test.event || last.ReadStatus != test.readStatus || last.MembershipComplete || !last.ReconciliationRequired, "terminal event: %+v", last)
		})
	}
}

func TestSingleEventOutputFailureCancellationAndStopMatchFollow(t *testing.T) {
	failure := errors.New("output refused")
	cases := []struct {
		name string
		run  func(t *testing.T, root string, opts subscribeOptions) ([]subscriptionEvent, error)
		want func(err error) bool
	}{
		{"output failure", func(t *testing.T, root string, opts subscribeOptions) ([]subscriptionEvent, error) {
			writer := &clockEvents{onEvent: func(subscriptionEvent) error { return failure }}
			err := subscribeContext(t.Context(), root, opts, writer, nil)
			return writer.events, err
		}, func(err error) bool { return errors.Is(err, failure) }},
		{"cancellation", func(t *testing.T, root string, opts subscribeOptions) ([]subscriptionEvent, error) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			writer := &clockEvents{onEvent: func(event subscriptionEvent) error {
				if event.Event == "snapshot" {
					cancel()
				}
				return nil
			}}
			err := subscribeContext(ctx, root, opts, writer, nil)
			return writer.events, err
		}, func(err error) bool { return errors.Is(err, context.Canceled) }},
		{"closed stop channel", func(t *testing.T, root string, opts subscribeOptions) ([]subscriptionEvent, error) {
			stop := make(chan struct{})
			writer := &clockEvents{onEvent: func(event subscriptionEvent) error {
				if event.Event == "snapshot" {
					close(stop)
				}
				return nil
			}}
			err := Subscribe(root, opts, writer, stop)
			return writer.events, err
		}, func(err error) bool { return err == nil }},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			run := func(follow bool) ([]string, error) {
				root, opts, _ := factsMember(t)
				opts.Refresh, opts.Heartbeat, opts.Follow = .25, 3600, follow
				events, err := test.run(t, root, opts)
				return eventNames(events), err
			}
			followed, followErr := run(true)
			single, singleErr := run(false)
			testassert.False(t, !test.want(followErr) || !test.want(singleErr), "follow err=%v single err=%v", followErr, singleErr)
			testassert.False(t, !reflect.DeepEqual(followed, single) || len(single) == 0 || single[0] != "snapshot", "follow=%v single=%v", followed, single)
		})
	}
}

func TestFollowSurvivesAllCardsDone(t *testing.T) {
	root, opts, id := factsMember(t)
	testassert.NoErr(t, factsUpdate(root, id, func(text string) string {
		body, _ := board.SectionBody(text, board.SectionSummary)
		return strings.Replace(text, "## SUMMARY\n\n"+body, "## SUMMARY\n\nLifecycle fixture completed.", 1)
	}))
	closeSubscriptionFixture(t, root, id)
	opts.Refresh, opts.Heartbeat = .05, 3600
	events := make(runtimeEvents, 32)
	cancel, done := runRuntimeSubscription(t, root, opts, events)
	nextRuntimeEvent(t, events, func(e subscriptionEvent) bool { return e.Event == "snapshot" })
	testassert.NoErr(t, testassert.ErrOf(boardtest.MoveWithOptions(currentEntry(t, root, id), root, "done", board.MoveOptions{Result: "completed"})))
	nextRuntimeEvent(t, events, func(e subscriptionEvent) bool { return e.Event == "state-change" && e.Tasks[id] == "done" })
	select {
	case err := <-done:
		t.Fatalf("follow subscription ended after all cards were done: %v", err)
	case <-time.After(400 * time.Millisecond):
	}
	cancel()
	testassert.Eq(t, <-done, context.Canceled, "cancel")
}
