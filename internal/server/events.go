package server

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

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

func (h *eventHub) queryHistory(ctx context.Context, req eventstore.HistoryRequest) (api.EventHistoryPage, error) {
	h.mu.Lock()
	closed := h.closed
	h.mu.Unlock()
	if closed {
		return api.EventHistoryPage{}, eventstore.ErrClosed
	}
	return h.store.QueryHistory(ctx, req)
}

func (h *eventHub) prune(ctx context.Context, req eventstore.PruneRequest) (eventstore.PruneResult, error) {
	h.mu.Lock()
	closed := h.closed
	h.mu.Unlock()
	if closed {
		return eventstore.PruneResult{}, eventstore.ErrClosed
	}
	res, err := h.store.Prune(ctx, req)
	if err != nil {
		return res, err
	}
	if !req.DryRun && res.Pruned > 0 {
		h.mu.Lock()
		if !h.closed {
			h.wakeLocked()
		}
		h.mu.Unlock()
	}
	return res, nil
}

func (h *eventHub) checkpoint(ctx context.Context) error {
	h.mu.Lock()
	closed := h.closed
	h.mu.Unlock()
	if closed {
		return eventstore.ErrClosed
	}
	return h.store.Checkpoint(ctx)
}

// runEventRetention periodically prunes aged or excess events from
// events.sqlite according to EventMaxAge, EventMaxRows, and MinPinnedEventSeq.
func (s *Server) runEventRetention() {
	ticker := time.NewTicker(s.eventRetentionInterval)
	defer ticker.Stop()
	for {
		select {
		case <-s.shutdown.Done():
			return
		case <-ticker.C:
			s.pruneEventsOnce(s.shutdown)
		}
	}
}

func (s *Server) pruneEventsOnce(ctx context.Context) {
	if s.events == nil {
		return
	}
	now := s.now()
	protectedIDs, err := collectPendingReplayOutboxIDs(s.data)
	if err != nil {
		s.log.Error("event retention outbox scan failed", "error", err)
		return
	}
	var pinned uint64
	if s.minPinnedEventSeq != nil {
		pinned = s.minPinnedEventSeq()
	}
	res, err := s.events.prune(ctx, eventstore.PruneRequest{
		MaxAge:             s.eventMaxAge,
		MaxRows:            s.eventMaxRows,
		MinPinnedSeq:       pinned,
		ProtectedOutboxIDs: protectedIDs,
		Now:                now,
	})
	if err != nil {
		if !errors.Is(err, context.Canceled) && !errors.Is(err, eventstore.ErrClosed) {
			s.log.Error("event retention prune failed", "error", err)
		}
		return
	}
	if res.Pruned > 0 {
		s.log.Info("event retention pruned", "pruned", res.Pruned, "pruned_through_seq", res.PrunedThrough)
	}
}

func (s *Server) projectEventsRoute(p *project, r *http.Request) outcome {
	q, err := parseQueryValues(r.URL.RawQuery)
	if err != nil {
		return outcome{err: err}
	}
	wait, err := parseEventWait(q)
	if err != nil {
		return outcome{err: err}
	}
	limit, err := parseEventLimit(q, api.DefaultEventLimit)
	if err != nil {
		return outcome{err: err}
	}
	types, err := parseEventTypes(q)
	if err != nil {
		return outcome{err: err}
	}
	cursor, err := singleQueryParam(q, "cursor")
	if err != nil {
		return outcome{err: err}
	}
	// Long polls have no writes to drain and should not delay shutdown.
	ctx, cancel := context.WithCancel(r.Context())
	stop := context.AfterFunc(s.shutdown, cancel)
	defer stop()
	defer cancel()
	page, readErr := s.events.read(ctx, eventstore.ReadPageRequest{
		Cursor:    cursor,
		ProjectID: p.info.ID,
		Types:     types,
		Limit:     limit,
	}, wait)
	if readErr != nil {
		return outcome{err: mapEventStoreError(readErr)}
	}
	// Read after the events: a policy write publishes the policy before its
	// event, so the version is never older than an event of the page.
	policy := p.policyView()
	page.PolicyEpoch, page.PolicyRevision = policy.Epoch, policy.Revision
	return outcome{status: http.StatusOK, body: page}
}

func (s *Server) allEventsRoute(r *http.Request) outcome {
	q, err := parseQueryValues(r.URL.RawQuery)
	if err != nil {
		return outcome{err: err}
	}
	wait, err := parseEventWait(q)
	if err != nil {
		return outcome{err: err}
	}
	limit, err := parseEventLimit(q, api.DefaultEventLimit)
	if err != nil {
		return outcome{err: err}
	}
	types, err := parseEventTypes(q)
	if err != nil {
		return outcome{err: err}
	}
	rawProjects, err := parseCommaList(q, "projects", api.MaxEventProjectFilters)
	if err != nil {
		return outcome{err: err}
	}
	projects, err := s.resolveEventProjects(rawProjects)
	if err != nil {
		return outcome{err: err}
	}
	cursor, err := singleQueryParam(q, "cursor")
	if err != nil {
		return outcome{err: err}
	}
	ctx, cancel := context.WithCancel(r.Context())
	stop := context.AfterFunc(s.shutdown, cancel)
	defer stop()
	defer cancel()
	page, readErr := s.events.read(ctx, eventstore.ReadPageRequest{
		Cursor:   cursor,
		Projects: projects,
		Types:    types,
		Limit:    limit,
	}, wait)
	if readErr != nil {
		return outcome{err: mapEventStoreError(readErr)}
	}
	return outcome{status: http.StatusOK, body: page}
}

func (s *Server) projectEventsHistoryRoute(p *project, r *http.Request) outcome {
	req, err := s.parseEventHistoryRequest(r.URL.RawQuery, false)
	if err != nil {
		return outcome{err: err}
	}
	req.ProjectID = p.info.ID
	page, readErr := s.events.queryHistory(r.Context(), req)
	if readErr != nil {
		return outcome{err: mapEventStoreError(readErr)}
	}
	return outcome{status: http.StatusOK, body: page}
}

func (s *Server) allEventsHistoryRoute(r *http.Request) outcome {
	req, err := s.parseEventHistoryRequest(r.URL.RawQuery, true)
	if err != nil {
		return outcome{err: err}
	}
	page, readErr := s.events.queryHistory(r.Context(), req)
	if readErr != nil {
		return outcome{err: mapEventStoreError(readErr)}
	}
	return outcome{status: http.StatusOK, body: page}
}

func mapEventStoreError(err error) error {
	switch {
	case errors.Is(err, eventstore.ErrClosed):
		return closingError()
	case errors.Is(err, eventstore.ErrInvalidQuery):
		return apiError(api.CodeInvalidRequest, err.Error())
	default:
		return err
	}
}

func parseQueryValues(raw string) (url.Values, *api.Error) {
	q, err := url.ParseQuery(raw)
	if err != nil {
		return nil, apiError(api.CodeInvalidRequest, "malformed query string")
	}
	return q, nil
}

func singleQueryParam(q url.Values, name string) (string, *api.Error) {
	vals := q[name]
	if len(vals) > 1 {
		return "", apiError(api.CodeInvalidRequest, name+" query parameter must not be repeated")
	}
	if len(vals) == 0 {
		return "", nil
	}
	return vals[0], nil
}

func parseEventWait(q url.Values) (time.Duration, *api.Error) {
	raw, err := singleQueryParam(q, "wait")
	if err != nil {
		return 0, err
	}
	if raw == "" {
		return 0, nil
	}
	seconds, convErr := strconv.Atoi(raw)
	if convErr != nil || seconds < 0 {
		return 0, apiError(api.CodeInvalidRequest, "wait must be a non-negative number of seconds")
	}
	return min(time.Duration(seconds)*time.Second, maxWait), nil
}

func parseEventLimit(q url.Values, defaultLimit int) (int, *api.Error) {
	if !q.Has("limit") {
		return defaultLimit, nil
	}
	raw, err := singleQueryParam(q, "limit")
	if err != nil {
		return 0, err
	}
	v, convErr := strconv.Atoi(raw)
	if convErr != nil || v < 1 || v > api.MaxEventLimit || strconv.Itoa(v) != raw {
		return 0, apiError(api.CodeInvalidRequest, fmt.Sprintf("limit must be an integer between 1 and %d", api.MaxEventLimit))
	}
	return v, nil
}

func parseCommaList(q url.Values, name string, maxItems int) ([]string, *api.Error) {
	if !q.Has(name) {
		return nil, nil
	}
	var items []string
	for _, group := range q[name] {
		for item := range strings.SplitSeq(group, ",") {
			if item == "" {
				return nil, apiError(api.CodeInvalidRequest, name+" filter must not contain empty entries")
			}
			items = append(items, item)
			if len(items) > maxItems {
				return nil, apiError(api.CodeInvalidRequest, fmt.Sprintf("%s filter count exceeds maximum %d", name, maxItems))
			}
		}
	}
	if len(items) == 0 {
		return nil, apiError(api.CodeInvalidRequest, name+" filter must not be empty")
	}
	return items, nil
}

func parseEventTypes(q url.Values) ([]string, *api.Error) {
	types, err := parseCommaList(q, "types", api.MaxEventTypeFilters)
	if err != nil || len(types) == 0 {
		return types, err
	}
	for _, t := range types {
		if !api.ValidEventTypeFilter(t) {
			return nil, apiError(api.CodeInvalidRequest, fmt.Sprintf("invalid event type filter %q", t))
		}
	}
	return types, nil
}

// resolveEventProjects validates and resolves project IDs or registered project
// names to canonical project IDs. Invalid syntax or >64 items return
// invalid_request; an unknown registered project returns not_found.
func (s *Server) resolveEventProjects(raw []string) ([]string, *api.Error) {
	if len(raw) == 0 {
		return nil, nil
	}
	if len(raw) > api.MaxEventProjectFilters {
		return nil, apiError(api.CodeInvalidRequest, fmt.Sprintf("projects filter count exceeds maximum %d", api.MaxEventProjectFilters))
	}
	for _, token := range raw {
		if token == "" || (!api.ValidProjectName(token) && !api.ValidIdentity(token)) {
			return nil, apiError(api.CodeInvalidRequest, fmt.Sprintf("invalid project filter %q", token))
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	resolved := make([]string, 0, len(raw))
	seen := make(map[string]struct{}, len(raw))
	for _, token := range raw {
		var id string
		switch {
		case s.projects[token] != nil:
			id = token
		case s.unopened[token] != nil:
			id = token
		default:
			if mapped, ok := s.byName[token]; ok {
				id = mapped
			} else if api.ValidProjectName(token) {
				if u := s.unopened[api.ProjectID(token)]; u != nil && u.info.Name == token {
					id = u.info.ID
				}
			}
		}
		if id == "" {
			return nil, apiError(api.CodeNotFound, "project "+token+" does not exist")
		}
		if _, dup := seen[id]; !dup {
			seen[id] = struct{}{}
			resolved = append(resolved, id)
		}
	}
	return resolved, nil
}

func (s *Server) parseEventHistoryRequest(rawQuery string, allowProjects bool) (eventstore.HistoryRequest, *api.Error) {
	q, err := parseQueryValues(rawQuery)
	if err != nil {
		return eventstore.HistoryRequest{}, err
	}
	if q.Has("wait") {
		return eventstore.HistoryRequest{}, apiError(api.CodeInvalidRequest, "wait is not supported on event history routes")
	}
	limit, err := parseEventLimit(q, api.DefaultEventHistoryLimit)
	if err != nil {
		return eventstore.HistoryRequest{}, err
	}
	types, err := parseEventTypes(q)
	if err != nil {
		return eventstore.HistoryRequest{}, err
	}
	var projects []string
	if allowProjects {
		rawProjects, projErr := parseCommaList(q, "projects", api.MaxEventProjectFilters)
		if projErr != nil {
			return eventstore.HistoryRequest{}, projErr
		}
		projects, projErr = s.resolveEventProjects(rawProjects)
		if projErr != nil {
			return eventstore.HistoryRequest{}, projErr
		}
	} else if q.Has("projects") {
		return eventstore.HistoryRequest{}, apiError(api.CodeInvalidRequest, "projects is only supported on global event history routes")
	}
	taskID, err := singleQueryParam(q, "task_id")
	if err != nil {
		return eventstore.HistoryRequest{}, err
	}
	groupID, err := singleQueryParam(q, "group_id")
	if err != nil {
		return eventstore.HistoryRequest{}, err
	}
	for _, value := range []string{taskID, groupID} {
		if len(value) > 256 || !utf8.ValidString(value) || strings.ContainsRune(value, 0) {
			return eventstore.HistoryRequest{}, apiError(api.CodeInvalidRequest, "invalid event history filter")
		}
	}
	since, err := parseEventTimeParam(q, "since")
	if err != nil {
		return eventstore.HistoryRequest{}, err
	}
	until, err := parseEventTimeParam(q, "until")
	if err != nil {
		return eventstore.HistoryRequest{}, err
	}
	if since != nil && until != nil && since.After(*until) {
		return eventstore.HistoryRequest{}, apiError(api.CodeInvalidRequest, "since must not be after until")
	}
	afterSeq, err := parseEventSeqParam(q, "after_seq")
	if err != nil {
		return eventstore.HistoryRequest{}, err
	}
	beforeSeq, err := parseEventSeqParam(q, "before_seq")
	if err != nil {
		return eventstore.HistoryRequest{}, err
	}
	if q.Has("after_seq") && q.Has("before_seq") {
		return eventstore.HistoryRequest{}, apiError(api.CodeInvalidRequest, "after_seq and before_seq cannot be combined")
	}
	if q.Has("before_seq") && beforeSeq == 0 {
		return eventstore.HistoryRequest{}, apiError(api.CodeInvalidRequest, "before_seq must be a positive integer")
	}
	order, err := singleQueryParam(q, "order")
	if err != nil {
		return eventstore.HistoryRequest{}, err
	}
	if q.Has("order") && order != "asc" && order != "desc" {
		return eventstore.HistoryRequest{}, apiError(api.CodeInvalidRequest, fmt.Sprintf("invalid order %q: must be asc or desc", order))
	}
	order = cmp.Or(order, "desc")
	if q.Has("after_seq") && order == "desc" {
		return eventstore.HistoryRequest{}, apiError(api.CodeInvalidRequest, "after_seq cannot be combined with order=desc")
	}
	if q.Has("before_seq") && order == "asc" {
		return eventstore.HistoryRequest{}, apiError(api.CodeInvalidRequest, "before_seq cannot be combined with order=asc")
	}
	return eventstore.HistoryRequest{
		Projects:  projects,
		TaskID:    taskID,
		GroupID:   groupID,
		Types:     types,
		Since:     since,
		Until:     until,
		AfterSeq:  afterSeq,
		BeforeSeq: beforeSeq,
		Order:     order,
		Limit:     limit,
	}, nil
}

func parseEventTimeParam(q url.Values, name string) (*time.Time, *api.Error) {
	if !q.Has(name) {
		return nil, nil
	}
	raw, err := singleQueryParam(q, name)
	if err != nil {
		return nil, err
	}
	if raw == "" {
		return nil, apiError(api.CodeInvalidRequest, name+" must be an RFC3339 timestamp")
	}
	parsed, parseErr := time.Parse(time.RFC3339Nano, raw)
	if parseErr != nil {
		return nil, apiError(api.CodeInvalidRequest, name+" must be an RFC3339 timestamp")
	}
	utc := parsed.UTC()
	return &utc, nil
}

func parseEventSeqParam(q url.Values, name string) (uint64, *api.Error) {
	if !q.Has(name) {
		return 0, nil
	}
	raw, err := singleQueryParam(q, name)
	if err != nil {
		return 0, err
	}
	if raw == "" {
		return 0, apiError(api.CodeInvalidRequest, name+" must be a non-negative integer")
	}
	v, parseErr := strconv.ParseUint(raw, 10, 64)
	if parseErr != nil || strconv.FormatUint(v, 10) != raw {
		return 0, apiError(api.CodeInvalidRequest, name+" must be a non-negative integer")
	}
	return v, nil
}
