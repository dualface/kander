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
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/server/eventstore"
)

type eventHub struct {
	store   *eventstore.Store
	mu      sync.Mutex
	closed  bool
	changed chan struct{}
	subs    map[eventSink]struct{}
}

func newEventHub(store *eventstore.Store) *eventHub {
	return &eventHub{store: store, changed: make(chan struct{}), subs: map[eventSink]struct{}{}}
}

func (h *eventHub) epoch() string { return h.store.Epoch() }
func (h *eventHub) headCursor(ctx context.Context) (string, uint64, error) {
	return h.store.HeadCursor(ctx)
}

func (h *eventHub) isClosed() bool {
	h.mu.Lock()
	closed := h.closed
	h.mu.Unlock()
	return closed
}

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
	if err != nil || len(inserted) == 0 {
		return nil, err
	}
	tipCursor := inserted[len(inserted)-1].EventID
	for sub := range h.subs {
		sub.publish(inserted, tipCursor)
	}
	h.wakeLocked()
	return inserted, nil
}

func (h *eventHub) recordProjectReset(ctx context.Context, projectID string, marker eventstore.Record) ([]api.Event, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return nil, eventstore.ErrClosed
	}
	inserted, err := h.store.RecordProjectReset(ctx, projectID, marker)
	if err != nil || len(inserted) == 0 {
		return nil, err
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

func (h *eventHub) read(ctx context.Context, req eventstore.ReadPageRequest, wait time.Duration) (api.EventPage, error) {
	var timeout <-chan time.Time
	if wait > 0 {
		timer := time.NewTimer(wait)
		defer timer.Stop()
		timeout = timer.C
	}
	for {
		h.mu.Lock()
		changed, closed := h.changed, h.closed
		h.mu.Unlock()
		if closed {
			return api.EventPage{}, eventstore.ErrClosed
		}
		page, err := h.store.ReadPage(ctx, req)
		if err != nil || page.Reset || len(page.Events) > 0 || wait <= 0 {
			return page, err
		}
		if page.Cursor != "" {
			req.Cursor = page.Cursor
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
	if h.isClosed() {
		return api.EventHistoryPage{}, eventstore.ErrClosed
	}
	return h.store.QueryHistory(ctx, req)
}

func (h *eventHub) prune(ctx context.Context, req eventstore.PruneRequest) (eventstore.PruneResult, error) {
	if h.isClosed() {
		return eventstore.PruneResult{}, eventstore.ErrClosed
	}
	res, err := h.store.Prune(ctx, req)
	if err == nil && !req.DryRun && res.Pruned > 0 {
		h.mu.Lock()
		if !h.closed {
			h.wakeLocked()
		}
		h.mu.Unlock()
	}
	return res, err
}

func (h *eventHub) checkpoint(ctx context.Context) error {
	if h.isClosed() {
		return eventstore.ErrClosed
	}
	return h.store.Checkpoint(ctx)
}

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
	protectedIDs, err := s.collectPendingReplayOutboxIDs(ctx)
	if err != nil {
		s.log.Error("event retention outbox scan failed", "error", err)
		return
	}
	var pinned uint64
	if s.minPinnedEventSeq != nil {
		pinned = s.minPinnedEventSeq()
	}
	res, err := s.events.prune(ctx, eventstore.PruneRequest{
		MaxAge: s.eventMaxAge, MaxRows: s.eventMaxRows, MinPinnedSeq: pinned, ProtectedOutboxIDs: protectedIDs, Now: s.now(),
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

func (s *Server) readStreamRoute(r *http.Request, projectID string, withProjects bool) (api.EventPage, error) {
	q, err := parseQueryValues(r.URL.RawQuery)
	if err != nil {
		return api.EventPage{}, err
	}
	wait, err := parseEventWait(q)
	if err != nil {
		return api.EventPage{}, err
	}
	limit, err := parseEventLimit(q, api.DefaultEventLimit)
	if err != nil {
		return api.EventPage{}, err
	}
	types, err := parseEventTypes(q)
	if err != nil {
		return api.EventPage{}, err
	}
	var projects []string
	if withProjects {
		rawProjects, projErr := parseCommaList(q, "projects", api.MaxEventProjectFilters)
		if projErr != nil {
			return api.EventPage{}, projErr
		}
		if projects, projErr = s.resolveEventProjects(rawProjects); projErr != nil {
			return api.EventPage{}, projErr
		}
	} else if q.Has("projects") {
		return api.EventPage{}, apiError(api.CodeInvalidRequest, "projects filter is only valid on /api/v1/events")
	}
	taskID, err := singleQueryParam(q, "task_id")
	if err != nil {
		return api.EventPage{}, err
	}
	if err := validateEventEntityFilter("task_id", taskID); err != nil {
		return api.EventPage{}, err
	}
	if q.Has("group_id") || q.Has("group") {
		return api.EventPage{}, apiError(api.CodeInvalidRequest, config.Text("board.groups_retired"))
	}
	cursor, err := singleQueryParam(q, "cursor")
	if err != nil {
		return api.EventPage{}, err
	}
	ctx, cancel := context.WithCancel(r.Context())
	stop := context.AfterFunc(s.shutdown, cancel)
	defer stop()
	defer cancel()
	page, readErr := s.events.read(ctx, eventstore.ReadPageRequest{Cursor: cursor, ProjectID: projectID, Projects: projects, TaskID: taskID, Types: types, Limit: limit}, wait)
	if readErr != nil {
		return api.EventPage{}, mapEventStoreError(readErr)
	}
	return page, nil
}

func (s *Server) resolveEventProjectName(r *http.Request) {
	if r.Pattern != projectEvents && r.Pattern != projectEventsHistory {
		return
	}
	name := r.PathValue("project")
	if api.ValidProjectID(name) || !api.ValidProjectName(name) {
		return
	}
	s.mu.Lock()
	id := cmp.Or(s.byName[name], s.unopenedByName[name])
	s.mu.Unlock()
	if id != "" {
		r.SetPathValue("project", id)
	}
}

func (s *Server) projectEventsRoute(p *project, r *http.Request) outcome {
	page, err := s.readStreamRoute(r, p.info.ID, false)
	if err != nil {
		return outcome{err: err}
	}
	policy := p.policyView()
	page.ProjectID = p.info.ID
	page.PolicyEpoch, page.PolicyRevision = policy.Epoch, policy.Revision
	return outcome{status: http.StatusOK, body: page}
}

func (s *Server) allEventsRoute(r *http.Request) outcome {
	page, err := s.readStreamRoute(r, "", true)
	return result(http.StatusOK, page, err)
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
	page.ProjectID = p.info.ID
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
	if err != nil || raw == "" {
		return 0, err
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
		case s.projects[token] != nil, s.unopened[token] != nil:
			id = token
		default:
			if mapped, ok := s.byName[token]; ok {
				id = mapped
			} else if mapped, ok := s.unopenedByName[token]; ok {
				id = mapped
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
		if projects, projErr = s.resolveEventProjects(rawProjects); projErr != nil {
			return eventstore.HistoryRequest{}, projErr
		}
	} else if q.Has("projects") {
		return eventstore.HistoryRequest{}, apiError(api.CodeInvalidRequest, "projects is only supported on global event history routes")
	}
	taskID, err := singleQueryParam(q, "task_id")
	if err != nil {
		return eventstore.HistoryRequest{}, err
	}
	if err := validateEventEntityFilter("task_id", taskID); err != nil {
		return eventstore.HistoryRequest{}, err
	}
	if q.Has("group_id") || q.Has("group") {
		return eventstore.HistoryRequest{}, apiError(api.CodeInvalidRequest, config.Text("board.groups_retired"))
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
		Projects: projects, TaskID: taskID, Types: types,
		Since: since, Until: until, AfterSeq: afterSeq, BeforeSeq: beforeSeq, Order: order, Limit: limit,
	}, nil
}

func validateEventEntityFilter(name, value string) *api.Error {
	if len(value) > 256 || !utf8.ValidString(value) || strings.ContainsRune(value, 0) {
		return apiError(api.CodeInvalidRequest, "invalid "+name+" filter")
	}
	return nil
}

func parseEventTimeParam(q url.Values, name string) (*time.Time, *api.Error) {
	if !q.Has(name) {
		return nil, nil
	}
	raw, err := singleQueryParam(q, name)
	if err != nil {
		return nil, err
	}
	parsed, parseErr := time.Parse(time.RFC3339Nano, raw)
	if raw == "" || parseErr != nil {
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
	v, parseErr := strconv.ParseUint(raw, 10, 64)
	if raw == "" || parseErr != nil || strconv.FormatUint(v, 10) != raw {
		return 0, apiError(api.CodeInvalidRequest, name+" must be a non-negative integer")
	}
	return v, nil
}
