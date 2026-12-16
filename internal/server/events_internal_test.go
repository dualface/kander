package server

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/hooks"
	"github.com/dualface/kander/v2/internal/server/eventstore"
	"github.com/dualface/kander/v2/internal/testassert"
)

func openTestEventHub(t *testing.T, root string) *eventHub {
	t.Helper()
	store, err := eventstore.Open(root, nil)
	testassert.NoErr(t, err)

	hub := newEventHub(store)
	t.Cleanup(func() { _ = hub.close() })
	return hub
}

func mustHeadCursor(t *testing.T, hub *eventHub) string {
	t.Helper()
	cursor, _, err := hub.headCursor(t.Context())
	testassert.NoErr(t, err)

	return cursor
}

func mustReadEvents(t *testing.T, hub *eventHub, projectID, cursor string, wait time.Duration) api.EventPage {
	t.Helper()
	page, err := hub.read(t.Context(), eventstore.ReadPageRequest{Cursor: cursor, ProjectID: projectID}, wait)
	testassert.NoErr(t, err)

	return page
}

func TestEventProjectResetInvalidatesTheObservableCursor(t *testing.T) {
	t.Parallel()
	const projectID = "p-test-reset"
	hub := openTestEventHub(t, FastTempDir(t))
	testassert.NoErr(t, testassert.ErrOf(hub.appendBatch(t.Context(), []eventstore.Record{{OutboxID: "evt-1", Event: api.Event{Kind: api.EventTaskChanged, Type: api.EventTypeTaskCreated, ProjectID: projectID, TaskID: "20261112-event-task"}}})))

	cursor := mustHeadCursor(t, hub)
	subscriber := subscribeForTest(t, hub, t.Context(), projectID, cursor)
	testassert.NoErr(t, testassert.ErrOf(hub.recordProjectReset(t.Context(), projectID, eventstore.Record{OutboxID: "evt-import", Event: api.Event{Kind: api.EventProjectChanged, Type: api.EventTypeProjectImported, ProjectID: projectID}})))

	page := mustReadEvents(t, hub, projectID, cursor, 0)
	testassert.False(t, !page.Reset || page.Cursor == cursor, "project reset was invisible: %+v", page)

	if got := receiveNotification(t, subscriber); !got.Reset || got.Cursor != page.Cursor {
		t.Fatalf("subscriber = %+v, long poll = %+v", got, page)
	}
}

func TestEventStreamRestartPreservesEpochAndResumesCursor(t *testing.T) {
	t.Parallel()
	const projectID = "p-test-restart"
	root := FastTempDir(t)
	store, err := eventstore.Open(root, nil)
	testassert.NoErr(t, err)

	hub := newEventHub(store)
	testassert.NoErr(t, testassert.ErrOf(hub.appendBatch(t.Context(), []eventstore.Record{{OutboxID: "before-restart", Event: api.Event{Kind: api.EventTaskChanged, Type: api.EventTypeTaskCreated, ProjectID: projectID, TaskID: "20261112-restart-task"}}})))

	cursor := mustHeadCursor(t, hub)
	testassert.NoErr(t, hub.close())

	restartedStore, err := eventstore.Open(root, nil)
	testassert.NoErr(t, err)

	restarted := newEventHub(restartedStore)
	t.Cleanup(func() { _ = restarted.close() })
	testassert.NoErr(t, testassert.ErrOf(restarted.appendBatch(t.Context(), []eventstore.Record{{OutboxID: "after-restart", Event: api.Event{Kind: api.EventTaskChanged, Type: api.EventTypeTaskMoved, ProjectID: projectID, TaskID: "20261112-restart-task"}}})))

	page := mustReadEvents(t, restarted, projectID, cursor, 0)
	testassert.False(t, page.Reset || len(page.Events) != 1 || page.Events[0].Type != api.EventTypeTaskMoved, "restart broke durable cursor continuity: %+v", page)
}

func TestEventSubscribersReplayAndResetWithLongPoll(t *testing.T) {
	t.Parallel()
	const projectID = "p-test-replay"
	hub := openTestEventHub(t, FastTempDir(t))
	cursor := mustHeadCursor(t, hub)
	testassert.NoErr(t, testassert.ErrOf(hub.appendBatch(t.Context(), []eventstore.Record{{OutboxID: "replay-1", Event: api.Event{Kind: api.EventTaskChanged, Type: api.EventTypeTaskCreated, ProjectID: projectID}}})))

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
	testassert.NoErr(t, testassert.ErrOf(hub.recordProjectReset(t.Context(), projectID, eventstore.Record{OutboxID: "replay-reset", Event: api.Event{Kind: api.EventProjectChanged, Type: api.EventTypeProjectImported, ProjectID: projectID}})))

	head := mustHeadCursor(t, hub)
	for _, sub := range []<-chan testNotification{replay, fresh} {
		if got := receiveNotification(t, sub); !got.Reset || got.Cursor == page.Cursor || got.Cursor != head {
			t.Fatalf("project reset = %+v, want cursor %s", got, head)
		}
	}
	cancel()
	select {
	case _, ok := <-replay:
		testassert.False(t, ok, "unexpected queued event after cancellation")

	case <-time.After(time.Second):
		t.Fatal("cancellation did not close the subscription")
	}
}

func TestSlowEventSubscriberResetsWithoutBlockingOtherReaders(t *testing.T) {
	t.Parallel()
	const projectID = "p-test-slow"
	hub := openTestEventHub(t, FastTempDir(t))
	cursor := mustHeadCursor(t, hub)
	slow := subscribeForTest(t, hub, t.Context(), projectID, cursor)
	fast := subscribeForTest(t, hub, t.Context(), projectID, cursor)
	appended := make(chan error, 1)
	for i := range subscriptionBuffer + 1 {
		idx := i
		go func() {
			_, err := hub.appendBatch(t.Context(), []eventstore.Record{{OutboxID: fmt.Sprintf("slow-%d", idx), Event: api.Event{Kind: api.EventTaskChanged, Type: api.EventTypeTaskDocumentUpdated, ProjectID: projectID}}})

			appended <- err
		}()
		select {
		case err := <-appended:
			testassert.NoErr(t, err)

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
	testassert.NoErr(t, testassert.ErrOf(hub.appendBatch(t.Context(), []eventstore.Record{{OutboxID: "slow-after-reset", Event: api.Event{Kind: api.EventTaskChanged, Type: api.EventTypeTaskDocumentUpdated, ProjectID: projectID}}})))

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
	testassert.NoErr(t, err)

	return ch
}

func receiveNotification(t *testing.T, ch <-chan testNotification) testNotification {
	t.Helper()
	select {
	case notification, ok := <-ch:
		testassert.True(t, ok, "subscription closed before notification")

		return notification
	case <-time.After(time.Second):
		t.Fatal("no subscription notification")
		return testNotification{}
	}
}

func TestServerEventHooksOfflineGCUsesPersistedAbsoluteHooksDirAcrossCWDs(t *testing.T) {
	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	var clockMu sync.Mutex
	now := base
	clock := func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return now
	}
	advance := func(d time.Duration) {
		clockMu.Lock()
		now = now.Add(d)
		clockMu.Unlock()
	}

	dataDir := FastTempDir(t)
	hooksDir := FastTempDir(t)
	otherDir := FastTempDir(t)

	wh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer wh.Close()
	writeHookJSONFile(t, hooksDir, "cwd-pin-hook", map[string]any{"schema_version": 1, "name": "cwd-pin-hook", "mode": "webhook", "match": map[string]any{"events": []string{"task.created"}}, "webhook": map[string]any{"url": wh.URL}})

	t.Chdir(hooksDir)

	s, err := Open(Options{DataDir: dataDir, Version: "test-v2", Now: clock, Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), HooksPolicy: ServerHooksPolicy{Enabled: true, HooksDir: ".", AllowPrivateWebhookTargets: true, PinMaxAge: 7 * 24 * time.Hour}})
	testassert.NoErr(t, err)

	registerProjectAndCreateTask(t, s, "cwd-proj", "t1")
	waitForHookCondition(t, 10*time.Second, "cursor advanced past first task", func() bool {
		return s.minPinnedEventSeq() >= 2
	})
	testassert.NoErr(t, s.Close())

	st, err := hooks.OpenStore(filepath.Join(dataDir, hooks.DispatchDBName), clock)
	testassert.NoErr(t, err)

	ep, found, err := eventstore.ReadEpochReadOnly(t.Context(), dataDir)
	if err != nil || !found {
		_ = st.Close()
		t.Fatalf("ReadEpochReadOnly = (%q, %v, %v)", ep, found, err)
	}
	if _, err := st.RecordCursorReset(t.Context(), serverHookKey, "cwd-pin-hook", ep, 1); err != nil {
		_ = st.Close()
		t.Fatal(err)
	}
	testassert.NoErr(t, st.Close())

	t.Chdir(otherDir)

	advance(3 * 24 * time.Hour)
	offlineProtected, err := OpenOfflineGC(dataDir, "test-v2")
	testassert.NoErr(t, err)

	offlineProtected.run.now = clock
	protRep, err := offlineProtected.Run(t.Context(), api.ServerGCRequest{DryRun: false, OlderThan: (24 * time.Hour).String(), LogKeep: 64 << 20})

	_ = offlineProtected.Close()
	testassert.NoErr(t, err)
	testassert.False(t, protRep.Events == nil || len(protRep.Events.Kept) > 0 || protRep.Events.Pruned != 0, "offline GC from different CWD within pin_max_age must protect pinned events, got %+v", protRep.Events)

	advance(5 * 24 * time.Hour)
	offlineExpired, err := OpenOfflineGC(dataDir, "test-v2")
	testassert.NoErr(t, err)

	offlineExpired.run.now = clock
	expRep, err := offlineExpired.Run(t.Context(), api.ServerGCRequest{DryRun: false, OlderThan: (24 * time.Hour).String(), LogKeep: 64 << 20})

	_ = offlineExpired.Close()
	testassert.NoErr(t, err)
	testassert.False(t, expRep.Events == nil || len(expRep.Events.Kept) > 0 || expRep.Events.Pruned == 0, "offline GC from different CWD after pin_max_age must prune events, got %+v", expRep.Events)
}
