package server

import (
	"context"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/server/eventstore"
)

func openTestEventHub(t *testing.T, root string) *eventHub {
	t.Helper()
	store, err := eventstore.Open(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	hub := newEventHub(store)
	t.Cleanup(func() { _ = hub.close() })
	return hub
}

func mustHeadCursor(t *testing.T, hub *eventHub) string {
	t.Helper()
	cursor, _, err := hub.headCursor(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return cursor
}

func mustReadEvents(t *testing.T, hub *eventHub, projectID, cursor string, wait time.Duration) api.EventPage {
	t.Helper()
	page, err := hub.read(t.Context(), eventstore.ReadPageRequest{Cursor: cursor, ProjectID: projectID}, wait)
	if err != nil {
		t.Fatal(err)
	}
	return page
}

func TestEventProjectResetInvalidatesTheObservableCursor(t *testing.T) {
	const projectID = "p-test-reset"
	hub := openTestEventHub(t, t.TempDir())
	if _, err := hub.appendBatch(t.Context(), []eventstore.Record{{
		OutboxID: "evt-1",
		Event: api.Event{
			Kind:      api.EventTaskChanged,
			Type:      api.EventTypeTaskCreated,
			ProjectID: projectID,
			TaskID:    "20261112-event-task",
		},
	}}); err != nil {
		t.Fatal(err)
	}
	cursor := mustHeadCursor(t, hub)
	subscriber := subscribeForTest(t, hub, t.Context(), projectID, cursor)
	if _, err := hub.recordProjectReset(t.Context(), projectID, eventstore.Record{
		OutboxID: "evt-import",
		Event: api.Event{
			Kind:      api.EventProjectChanged,
			Type:      api.EventTypeProjectImported,
			ProjectID: projectID,
		},
	}); err != nil {
		t.Fatal(err)
	}
	page := mustReadEvents(t, hub, projectID, cursor, 0)
	if !page.Reset || page.Cursor == cursor {
		t.Fatalf("project reset was invisible: %+v", page)
	}
	if got := receiveNotification(t, subscriber); !got.Reset || got.Cursor != page.Cursor {
		t.Fatalf("subscriber = %+v, long poll = %+v", got, page)
	}
}

func TestEventStreamRestartPreservesEpochAndResumesCursor(t *testing.T) {
	const projectID = "p-test-restart"
	root := t.TempDir()
	store, err := eventstore.Open(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	hub := newEventHub(store)
	if _, err := hub.appendBatch(t.Context(), []eventstore.Record{{
		OutboxID: "before-restart",
		Event: api.Event{
			Kind:      api.EventTaskChanged,
			Type:      api.EventTypeTaskCreated,
			ProjectID: projectID,
			TaskID:    "20261112-restart-task",
		},
	}}); err != nil {
		t.Fatal(err)
	}
	cursor := mustHeadCursor(t, hub)
	if err := hub.close(); err != nil {
		t.Fatal(err)
	}

	restartedStore, err := eventstore.Open(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	restarted := newEventHub(restartedStore)
	t.Cleanup(func() { _ = restarted.close() })

	if _, err := restarted.appendBatch(t.Context(), []eventstore.Record{{
		OutboxID: "after-restart",
		Event: api.Event{
			Kind:      api.EventTaskChanged,
			Type:      api.EventTypeTaskMoved,
			ProjectID: projectID,
			TaskID:    "20261112-restart-task",
		},
	}}); err != nil {
		t.Fatal(err)
	}
	page := mustReadEvents(t, restarted, projectID, cursor, 0)
	if page.Reset || len(page.Events) != 1 || page.Events[0].Type != api.EventTypeTaskMoved {
		t.Fatalf("restart broke durable cursor continuity: %+v", page)
	}
}

func TestEventSubscribersReplayAndResetWithLongPoll(t *testing.T) {
	const projectID = "p-test-replay"
	hub := openTestEventHub(t, t.TempDir())
	cursor := mustHeadCursor(t, hub)
	if _, err := hub.appendBatch(t.Context(), []eventstore.Record{{
		OutboxID: "replay-1",
		Event: api.Event{
			Kind:      api.EventTaskChanged,
			Type:      api.EventTypeTaskCreated,
			ProjectID: projectID,
		},
	}}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	replay := subscribeForTest(t, hub, ctx, projectID, cursor)
	page := mustReadEvents(t, hub, projectID, cursor, 0)
	if got := receiveNotification(t, replay); got.Reset || got.Cursor != page.Cursor || !reflect.DeepEqual(got.Event, page.Events[0]) {
		t.Fatalf("subscriber = %+v, long poll = %+v", got, page)
	}
	fresh := subscribeForTest(t, hub, t.Context(), projectID, "")
	if got := receiveNotification(t, fresh); !got.Reset || got.Cursor != page.Cursor {
		t.Fatalf("empty cursor did not reset: %+v", got)
	}
	if _, err := hub.recordProjectReset(t.Context(), projectID, eventstore.Record{
		OutboxID: "replay-reset",
		Event: api.Event{
			Kind:      api.EventProjectChanged,
			Type:      api.EventTypeProjectImported,
			ProjectID: projectID,
		},
	}); err != nil {
		t.Fatal(err)
	}
	head := mustHeadCursor(t, hub)
	for _, sub := range []<-chan testNotification{replay, fresh} {
		if got := receiveNotification(t, sub); !got.Reset || got.Cursor == page.Cursor || got.Cursor != head {
			t.Fatalf("project reset = %+v, want cursor %s", got, head)
		}
	}
	cancel()
	select {
	case _, ok := <-replay:
		if ok {
			t.Fatal("unexpected queued event after cancellation")
		}
	case <-time.After(time.Second):
		t.Fatal("cancellation did not close the subscription")
	}
}

func TestSlowEventSubscriberResetsWithoutBlockingOtherReaders(t *testing.T) {
	const projectID = "p-test-slow"
	hub := openTestEventHub(t, t.TempDir())
	cursor := mustHeadCursor(t, hub)
	slow := subscribeForTest(t, hub, t.Context(), projectID, cursor)
	fast := subscribeForTest(t, hub, t.Context(), projectID, cursor)
	appended := make(chan error, 1)
	for i := range subscriptionBuffer + 1 {
		idx := i
		go func() {
			_, err := hub.appendBatch(t.Context(), []eventstore.Record{{
				OutboxID: fmt.Sprintf("slow-%d", idx),
				Event: api.Event{
					Kind:      api.EventTaskChanged,
					Type:      api.EventTypeTaskDocumentUpdated,
					ProjectID: projectID,
				},
			}})
			appended <- err
		}()
		select {
		case err := <-appended:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("event append blocked on a subscriber")
		}
		if got := receiveNotification(t, fast); got.Reset || got.Event.Seq != uint64(i+1) {
			t.Fatalf("fast reader event %d = %+v", i, got)
		}
	}
	if got := receiveNotification(t, slow); !got.Reset || !reflect.DeepEqual(got.Event, api.Event{}) || got.Cursor != mustHeadCursor(t, hub) {
		t.Fatalf("slow reader = %+v, want reset at %s", got, mustHeadCursor(t, hub))
	}
	if _, err := hub.appendBatch(t.Context(), []eventstore.Record{{
		OutboxID: "slow-after-reset",
		Event: api.Event{
			Kind:      api.EventTaskChanged,
			Type:      api.EventTypeTaskDocumentUpdated,
			ProjectID: projectID,
		},
	}}); err != nil {
		t.Fatal(err)
	}
	if got := receiveNotification(t, slow); got.Reset || got.Event.Seq != subscriptionBuffer+2 {
		t.Fatalf("slow reader did not resume after reset: %+v", got)
	}
}

type testNotification struct {
	Event  api.Event
	Cursor string
	Reset  bool
}

func subscribeForTest(t *testing.T, hub *eventHub, ctx context.Context, projectID, cursor string) <-chan testNotification {
	t.Helper()
	ch, err := subscribeEvents(hub, projectID, ctx, ctx, cursor, func(event api.Event, cursor string, reset bool) testNotification {
		return testNotification{Event: event, Cursor: cursor, Reset: reset}
	})
	if err != nil {
		t.Fatal(err)
	}
	return ch
}

func receiveNotification(t *testing.T, ch <-chan testNotification) testNotification {
	t.Helper()
	select {
	case notification, ok := <-ch:
		if !ok {
			t.Fatal("subscription closed before notification")
		}
		return notification
	case <-time.After(time.Second):
		t.Fatal("no subscription notification")
		return testNotification{}
	}
}
