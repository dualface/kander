package web

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/dualface/kander/v2/api"
)

const (
	defaultHistoryLimit = 50
	maxHistoryLimit     = 200
	eventPageLimit      = 200
)

type eventStreamer interface {
	EventStream(ctx context.Context, options api.EventStreamOptions) (api.EventPage, error)
}

type streamItem struct {
	page api.EventPage
	err  error
}

func writeSSE(w http.ResponseWriter, flusher http.Flusher, event string, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, data); err != nil {
		return err
	}
	flusher.Flush()
	return nil
}

func (s *server) pollEvents(ctx context.Context, reader eventStreamer, cursor string, types []string, out chan<- streamItem) {
	defer close(out)
	for ctx.Err() == nil {
		page, err := reader.EventStream(ctx, api.EventStreamOptions{Cursor: cursor, Wait: eventWait, Limit: eventPageLimit, Types: types})
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			select {
			case out <- streamItem{err: err}:
			case <-ctx.Done():
				return
			}
			select {
			case <-time.After(eventBackoff):
			case <-ctx.Done():
				return
			}
			continue
		}
		if page.Cursor != "" {
			cursor = page.Cursor
		}
		select {
		case out <- streamItem{page: page}:
		case <-ctx.Done():
			return
		}
		if page.Reset {
			return
		}
	}
}

func (s *server) handleEvents(w http.ResponseWriter, r *http.Request, reader ReadOnlyProject, _ bool) {
	s.serveEvents(w, r, reader)
}

func (s *server) serveEvents(w http.ResponseWriter, r *http.Request, reader eventStreamer) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeJSONError(w, http.StatusInternalServerError, "internal", "streaming unsupported")
		return
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	stop := context.AfterFunc(s.ctx, cancel)
	defer stop()
	cursor := r.URL.Query().Get("cursor")
	if cursor == "" {
		cursor = r.Header.Get("Last-Event-ID")
	}
	var types []string
	if raw := strings.TrimSpace(r.URL.Query().Get("types")); raw != "" {
		for pattern := range strings.SplitSeq(raw, ",") {
			pattern = strings.TrimSpace(pattern)
			if !api.ValidEventTypeFilter(pattern) {
				writeJSONError(w, http.StatusBadRequest, "invalid_request", "unknown event type filter")
				return
			}
			types = append(types, pattern)
		}
	}
	header := w.Header()
	header.Set("Content-Type", "text/event-stream")
	header.Set("Cache-Control", "no-cache")
	header.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	if _, err := fmt.Fprint(w, ": connected\n\n"); err != nil {
		return
	}
	flusher.Flush()
	items := make(chan streamItem)
	go s.pollEvents(ctx, reader, cursor, types, items)
	ticker := time.NewTicker(heartbeat)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if _, err := fmt.Fprint(w, ": ping\n\n"); err != nil {
				return
			}
			flusher.Flush()
		case item, open := <-items:
			if !open {
				return
			}
			var err error
			switch {
			case item.err != nil:
				_, code, message := classify(item.err)
				err = writeSSE(w, flusher, "stream_error", errorDetail{Code: code, Message: message})
			case item.page.Reset:
				err = writeSSE(w, flusher, "reset", item.page)
			case len(item.page.Events) > 0:
				err = writeSSE(w, flusher, "events", item.page)
			default:
				_, err = fmt.Fprint(w, ": ping\n\n")
				flusher.Flush()
			}
			if err != nil {
				return
			}
		}
	}
}

func (s *server) handleHistory(w http.ResponseWriter, r *http.Request, reader ReadOnlyProject, _ bool) {
	query := r.URL.Query()
	options := api.EventHistoryOptions{Order: "desc", Limit: defaultHistoryLimit}
	if raw := query.Get("task"); raw != "" {
		id, err := normalizeTask(raw)
		if err != nil {
			writeError(w, err)
			return
		}
		options.TaskID = id
	}
	if raw := query.Get("limit"); raw != "" {
		limit, err := strconv.Atoi(raw)
		if err != nil || limit < 1 {
			writeJSONError(w, http.StatusBadRequest, "invalid_request", "limit must be a positive integer")
			return
		}
		options.Limit = min(limit, maxHistoryLimit)
	}
	if raw := query.Get("before"); raw != "" {
		before, err := strconv.ParseUint(raw, 10, 64)
		if err != nil {
			writeJSONError(w, http.StatusBadRequest, "invalid_request", "before must be an event sequence number")
			return
		}
		options.BeforeSeq = before
	}
	ctx, cancel := context.WithTimeout(r.Context(), readTimeout)
	defer cancel()
	page, err := reader.EventHistory(ctx, options)
	if err != nil {
		writeError(w, err)
		return
	}
	if page.Events == nil {
		page.Events = []api.Event{}
	}
	writeJSON(w, http.StatusOK, page)
}
