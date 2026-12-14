package server

import (
	"context"
	"sync"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/server/eventstore"
)

// eventHub wraps the server-level authoritative SQLite event store and fans out
// committed events to long-polling HTTP readers and in-process subscribers.
// Lock order: p.maintenance -> p.mu / s.mu -> s.events.mu (leaf lock).
// eventHub never calls back into Server or project while holding mu.
type eventHub struct {
	store   *eventstore.Store
	mu      sync.Mutex
	closed  bool
	changed chan struct{}
	subs    map[eventSink]struct{}
}

func newEventHub(store *eventstore.Store) *eventHub {
	return &eventHub{
		store:   store,
		changed: make(chan struct{}),
		subs:    map[eventSink]struct{}{},
	}
}

func (h *eventHub) epoch() string {
	return h.store.Epoch()
}

func (h *eventHub) headCursor(ctx context.Context) (string, uint64, error) {
	return h.store.HeadCursor(ctx)
}

// appendBatch persists records via INSERT OR IGNORE and wakes waiters and
// subscribers only for rows actually inserted.
func (h *eventHub) appendBatch(ctx context.Context, records []eventstore.Record) ([]api.Event, error) {
	if len(records) == 0 {
		return nil, nil
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return nil, eventstore.ErrClosed
	}
	inserted, err := h.store.AppendBatch(ctx, records)
	if err != nil {
		return nil, err
	}
	if len(inserted) == 0 {
		return nil, nil
	}
	tipCursor := inserted[len(inserted)-1].EventID
	for sub := range h.subs {
		sub.publish(inserted, tipCursor)
	}
	h.wakeLocked()
	return inserted, nil
}

// recordProjectReset atomically inserts the import marker and advances the
// project's reset watermark without rotating the global epoch. Project-scoped
// subscribers of projectID receive Reset=true; other projects are unaffected.
func (h *eventHub) recordProjectReset(ctx context.Context, projectID string, marker eventstore.Record) ([]api.Event, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return nil, eventstore.ErrClosed
	}
	inserted, err := h.store.RecordProjectReset(ctx, projectID, marker)
	if err != nil {
		return nil, err
	}
	if len(inserted) == 0 {
		return nil, nil
	}
	tipCursor := inserted[len(inserted)-1].EventID
	for sub := range h.subs {
		if sub.matchesProject(projectID) {
			sub.reset(tipCursor)
		} else if sub.isServerWide() {
			sub.publish(inserted, tipCursor)
		}
	}
	h.wakeLocked()
	return inserted, nil
}

// read returns the next page after req.Cursor, long-polling up to wait when no
// matching events are currently available and no reset is required.
func (h *eventHub) read(ctx context.Context, req eventstore.ReadPageRequest, wait time.Duration) (api.EventPage, error) {
	var timer *time.Timer
	var timeout <-chan time.Time
	if wait > 0 {
		timer = time.NewTimer(wait)
		defer timer.Stop()
		timeout = timer.C
	}
	for {
		// Snapshot the wakeup channel before reading SQLite so any commit that
		// lands during or after ReadPage closes changed and wakes this reader.
		h.mu.Lock()
		changed := h.changed
		closed := h.closed
		h.mu.Unlock()
		if closed {
			return api.EventPage{}, eventstore.ErrClosed
		}
		page, err := h.store.ReadPage(ctx, req)
		if err != nil {
			return api.EventPage{}, err
		}
		if page.Reset || len(page.Events) > 0 || wait <= 0 {
			return page, nil
		}
		select {
		case <-changed:
		case <-timeout:
			return page, nil
		case <-ctx.Done():
			return page, nil
		}
	}
}

func (h *eventHub) wakeLocked() {
	close(h.changed)
	h.changed = make(chan struct{})
}

func (h *eventHub) removeSubscriber(sub eventSink) {
	h.mu.Lock()
	if _, ok := h.subs[sub]; ok {
		delete(h.subs, sub)
		sub.close()
	}
	h.mu.Unlock()
}

// close idempotently detaches and closes every active subscriber channel under
// the hub leaf lock, wakes any long pollers, and closes the underlying store.
func (h *eventHub) close() error {
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return nil
	}
	h.closed = true
	for sub := range h.subs {
		delete(h.subs, sub)
		sub.close()
	}
	h.wakeLocked()
	h.mu.Unlock()
	return h.store.Close()
}
