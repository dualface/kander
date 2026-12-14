package server

import (
	"context"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/server/eventstore"
)

const subscriptionBuffer = 64

// eventSink keeps the fan-out independent of the Go envelope chosen by the
// subscriber. The hub leaf mutex serializes queue writes, resets, and closure.
type eventSink interface {
	matchesProject(projectID string) bool
	isServerWide() bool
	publish(events []api.Event, tipCursor string)
	reset(cursor string)
	close()
}

type eventSubscriber[T any] struct {
	projectID    string
	ch           chan T
	notification func(api.Event, string, bool) T
}

// Subscribe watches the same events as the project's HTTP event stream.
// notification maps each event or reset into the caller's Go envelope.
// The mapping runs under the hub lock and must not block or call the server.
func Subscribe[T any](ctx context.Context, s *Server, projectID, cursor string, notification func(api.Event, string, bool) T) (<-chan T, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := s.shutdown.Err(); err != nil {
		return nil, err
	}
	if _, err := s.project(projectID); err != nil {
		return nil, err
	}
	return subscribeEvents(s.events, projectID, ctx, s.shutdown, cursor, notification)
}

func subscribeEvents[T any](h *eventHub, projectID string, ctx, shutdown context.Context, cursor string, notification func(api.Event, string, bool) T) (<-chan T, error) {
	sub := &eventSubscriber[T]{
		projectID:    projectID,
		ch:           make(chan T, subscriptionBuffer),
		notification: notification,
	}
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return nil, closingError()
	}
	page, err := h.store.ReadPage(context.Background(), eventstore.ReadPageRequest{
		Cursor:    cursor,
		ProjectID: projectID,
		Limit:     subscriptionBuffer,
	})
	if err != nil {
		h.mu.Unlock()
		return nil, err
	}
	if page.Reset || page.HasMore {
		tipCursor := page.Cursor
		if page.HasMore {
			if head, _, headErr := h.store.HeadCursor(context.Background()); headErr == nil {
				tipCursor = head
			}
		}
		sub.reset(tipCursor)
	} else if len(page.Events) > 0 {
		sub.publish(page.Events, page.Cursor)
	}
	h.subs[sub] = struct{}{}
	h.mu.Unlock()

	subCtx, cancel := context.WithCancel(ctx)
	stopShutdown := context.AfterFunc(shutdown, cancel)
	context.AfterFunc(subCtx, func() {
		stopShutdown()
		h.removeSubscriber(sub)
	})
	return sub.ch, nil
}

func (s *eventSubscriber[T]) matchesProject(projectID string) bool {
	return s.projectID != "" && s.projectID == projectID
}

func (s *eventSubscriber[T]) isServerWide() bool {
	return s.projectID == ""
}

func (s *eventSubscriber[T]) publish(events []api.Event, tipCursor string) {
	var matched []api.Event
	if s.projectID == "" {
		matched = events
	} else {
		for _, ev := range events {
			if ev.ProjectID == s.projectID {
				matched = append(matched, ev)
			}
		}
	}
	if len(matched) == 0 {
		return
	}
	// Only the consumer can change the length while the hub lock is held, and
	// it can only shrink. None of the following sends can block a writer.
	if len(matched) > cap(s.ch)-len(s.ch) {
		s.reset(tipCursor)
		return
	}
	for _, ev := range matched {
		s.ch <- s.notification(ev, ev.EventID, false)
	}
}

func (s *eventSubscriber[T]) reset(cursor string) {
	for {
		select {
		case <-s.ch:
		default:
			s.ch <- s.notification(api.Event{}, cursor, true)
			return
		}
	}
}

func (s *eventSubscriber[T]) close() { close(s.ch) }
