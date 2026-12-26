package web

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
)

type fakeEventSource struct {
	err   error
	calls int
}

func (f *fakeEventSource) EventsWithOptions(context.Context, api.EventStreamOptions) (api.EventPage, error) {
	f.calls++
	return api.EventPage{Cursor: "protocol-11"}, f.err
}

func (f *fakeEventSource) EventsHistory(context.Context, api.EventHistoryOptions) (api.EventHistoryPage, error) {
	return api.EventHistoryPage{}, f.err
}

func TestEventStreamFallsBackToTheBasicEventsOfAnOlderServer(t *testing.T) {
	var gotCursor string
	var gotWait time.Duration
	basic := func(_ context.Context, cursor string, wait time.Duration) (api.EventPage, error) {
		gotCursor, gotWait = cursor, wait
		return api.EventPage{Cursor: "basic"}, nil
	}
	options := api.EventStreamOptions{Cursor: "c1", Wait: 7 * time.Second}

	source := &fakeEventSource{}
	backend := &sessionBackend{events: source, basicEvents: basic}
	if page, err := backend.EventStream(t.Context(), options); err != nil || page.Cursor != "protocol-11" || gotCursor != "" {
		t.Fatalf("protocol 11 page = %+v, %v", page, err)
	}

	source = &fakeEventSource{err: &api.Error{Code: api.CodeProtocolIncompatible, Message: "old"}}
	backend = &sessionBackend{events: source, basicEvents: basic}
	page, err := backend.EventStream(t.Context(), options)
	if err != nil || page.Cursor != "basic" || gotCursor != "c1" || gotWait != 7*time.Second || source.calls != 1 {
		t.Fatalf("fallback page = %+v, %v, cursor %q wait %s", page, err, gotCursor, gotWait)
	}

	failure := errors.New("unreachable")
	backend = &sessionBackend{events: &fakeEventSource{err: failure}, basicEvents: basic}
	if _, err := backend.EventStream(t.Context(), options); !errors.Is(err, failure) {
		t.Fatalf("other errors must pass through: %v", err)
	}

	backend = &sessionBackend{basicEvents: basic}
	if page, err := backend.EventStream(t.Context(), options); err != nil || page.Cursor != "basic" {
		t.Fatalf("no protocol 11 source: %+v, %v", page, err)
	}
	backend = &sessionBackend{}
	if _, err := backend.EventStream(t.Context(), options); !errors.Is(err, errEventsUnavailable) {
		t.Fatalf("no source at all: %v", err)
	}
	if _, err := (&sessionBackend{}).EventHistory(t.Context(), api.EventHistoryOptions{}); !errors.Is(err, errEventsUnavailable) {
		t.Fatalf("history without protocol 11: %v", err)
	}
}
