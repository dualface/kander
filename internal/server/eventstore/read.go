package eventstore

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/dualface/kander/v2/api"
)

const selectEventColumns = `seq, at, project_id, project_name, kind, type, subject_kind, subject_id, task_id, group_id, state, prev_state, revision, generation, request_id, order_id, actor, source, hop, data`

type ReadPageRequest struct {
	Cursor    string
	ProjectID string
	Projects  []string
	TaskID    string
	GroupID   string
	Types     []string
	Limit     int
}

type HistoryRequest struct {
	ProjectID string
	Projects  []string
	TaskID    string
	GroupID   string
	Types     []string
	Since     *time.Time
	Until     *time.Time
	AfterSeq  uint64
	BeforeSeq uint64
	Order     string
	Limit     int
}

func (s *Store) ReadPage(ctx context.Context, req ReadPageRequest) (api.EventPage, error) {
	limit, err := normalizeLimit(req.Limit, api.DefaultEventLimit)
	if err != nil {
		return api.EventPage{}, err
	}
	if err := validateCommonFilters(req.Projects, req.Types); err != nil {
		return api.EventPage{}, err
	}
	if err := validateEntityFilters(req.TaskID, req.GroupID); err != nil {
		return api.EventPage{}, err
	}
	if s.closed.Load() {
		return api.EventPage{}, ErrClosed
	}

	tx, err := s.reader.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		if s.closed.Load() {
			return api.EventPage{}, ErrClosed
		}
		return api.EventPage{}, err
	}
	defer tx.Rollback()

	epoch, prunedThrough, headSeq, err := readHeadSnapshot(ctx, tx, s.path)
	if err != nil {
		return api.EventPage{}, err
	}

	floor := prunedThrough
	if req.ProjectID != "" {
		var resetSeq int64
		err := tx.QueryRowContext(ctx, "SELECT reset_seq FROM project_resets WHERE project_id = ?", req.ProjectID).Scan(&resetSeq)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			if isSQLiteCorruptError(err) {
				return api.EventPage{}, corruptError(s.path, err.Error())
			}
			return api.EventPage{}, err
		}
		if err == nil {
			if resetSeq < 0 {
				return api.EventPage{}, corruptError(s.path, fmt.Sprintf("negative reset_seq %d", resetSeq))
			}
			floor = max(floor, uint64(resetSeq))
		}
	}

	curEpoch, curSeq, ok := ParseCursor(req.Cursor)
	if !ok || curEpoch != epoch || curSeq > headSeq || curSeq < floor {
		return api.EventPage{
			Cursor: FormatCursor(epoch, headSeq),
			Reset:  true,
			Events: []api.Event{},
		}, nil
	}
	if curSeq == headSeq {
		return api.EventPage{
			Cursor: FormatCursor(epoch, headSeq),
			Events: []api.Event{},
		}, nil
	}

	conditions := []string{"seq > ?", "seq <= ?"}
	args := []any{int64(curSeq), int64(headSeq)}
	conditions, args = appendProjectAndTypePredicates(conditions, args, req.ProjectID, req.Projects, req.Types)
	conditions, args = appendEntityPredicates(conditions, args, req.TaskID, req.GroupID)

	query := "SELECT " + selectEventColumns + " FROM events WHERE " + strings.Join(conditions, " AND ") + " ORDER BY seq ASC LIMIT ?"
	args = append(args, limit+1)

	events, err := queryEvents(ctx, tx, epoch, query, args...)
	if err != nil {
		return api.EventPage{}, err
	}
	if len(events) > limit {
		events = events[:limit]
		return api.EventPage{
			Cursor:  FormatCursor(epoch, events[limit-1].Seq),
			HasMore: true,
			Events:  events,
		}, nil
	}
	return api.EventPage{
		Cursor: FormatCursor(epoch, headSeq),
		Events: events,
	}, nil
}

func (s *Store) QueryHistory(ctx context.Context, req HistoryRequest) (api.EventHistoryPage, error) {
	order := cmp.Or(req.Order, "desc")
	if order != "asc" && order != "desc" {
		return api.EventHistoryPage{}, fmt.Errorf("%w: unsupported order %q", ErrInvalidQuery, req.Order)
	}
	if req.AfterSeq > 0 && order == "desc" {
		return api.EventHistoryPage{}, fmt.Errorf("%w: after_seq cannot be combined with order=desc", ErrInvalidQuery)
	}
	if req.BeforeSeq > 0 && order == "asc" {
		return api.EventHistoryPage{}, fmt.Errorf("%w: before_seq cannot be combined with order=asc", ErrInvalidQuery)
	}
	if req.Since != nil && req.Until != nil && req.Since.After(*req.Until) {
		return api.EventHistoryPage{}, fmt.Errorf("%w: since must not be after until", ErrInvalidQuery)
	}
	limit, err := normalizeLimit(req.Limit, api.DefaultEventHistoryLimit)
	if err != nil {
		return api.EventHistoryPage{}, err
	}
	if err := validateCommonFilters(req.Projects, req.Types); err != nil {
		return api.EventHistoryPage{}, err
	}
	if err := validateEntityFilters(req.TaskID, req.GroupID); err != nil {
		return api.EventHistoryPage{}, err
	}
	if s.closed.Load() {
		return api.EventHistoryPage{}, ErrClosed
	}

	tx, err := s.reader.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		if s.closed.Load() {
			return api.EventHistoryPage{}, ErrClosed
		}
		return api.EventHistoryPage{}, err
	}
	defer tx.Rollback()

	epoch, prunedThrough, headSeq, err := readHeadSnapshot(ctx, tx, s.path)
	if err != nil {
		return api.EventHistoryPage{}, err
	}

	if order == "asc" && (req.AfterSeq > math.MaxInt64 || req.AfterSeq >= headSeq) {
		return emptyHistoryPage(epoch, prunedThrough, headSeq), nil
	}
	if req.Since != nil && req.Until != nil && req.Since.After(*req.Until) {
		return emptyHistoryPage(epoch, prunedThrough, headSeq), nil
	}
	if req.Since != nil && req.Since.After(maxTimestampNS) {
		return emptyHistoryPage(epoch, prunedThrough, headSeq), nil
	}
	if req.Until != nil && req.Until.Before(minTimestampNS) {
		return emptyHistoryPage(epoch, prunedThrough, headSeq), nil
	}

	conditions := []string{"seq <= ?"}
	args := []any{int64(headSeq)}
	conditions, args = appendProjectAndTypePredicates(conditions, args, req.ProjectID, req.Projects, req.Types)
	conditions, args = appendEntityPredicates(conditions, args, req.TaskID, req.GroupID)
	if req.Since != nil && !req.Since.Before(minTimestampNS) {
		conditions = append(conditions, "at_ns >= ?")
		args = append(args, req.Since.UTC().UnixNano())
	}
	if req.Until != nil && !req.Until.After(maxTimestampNS) {
		conditions = append(conditions, "at_ns <= ?")
		args = append(args, req.Until.UTC().UnixNano())
	}
	if order == "asc" && req.AfterSeq > 0 {
		conditions = append(conditions, "seq > ?")
		args = append(args, int64(req.AfterSeq))
	}
	if order == "desc" && req.BeforeSeq > 0 && req.BeforeSeq <= math.MaxInt64 {
		conditions = append(conditions, "seq < ?")
		args = append(args, int64(req.BeforeSeq))
	}

	dir := "DESC"
	if order == "asc" {
		dir = "ASC"
	}
	query := "SELECT " + selectEventColumns + " FROM events WHERE " + strings.Join(conditions, " AND ") + " ORDER BY seq " + dir + " LIMIT ?"
	args = append(args, limit+1)

	events, err := queryEvents(ctx, tx, epoch, query, args...)
	if err != nil {
		return api.EventHistoryPage{}, err
	}

	var hasMore bool
	var nextAfter, nextBefore uint64
	if len(events) > limit {
		events = events[:limit]
		hasMore = true
		if order == "asc" {
			nextAfter = events[limit-1].Seq
		} else {
			nextBefore = events[limit-1].Seq
		}
	}

	return api.EventHistoryPage{
		Epoch:         epoch,
		PrunedThrough: prunedThrough,
		HeadSeq:       headSeq,
		HasMore:       hasMore,
		NextAfterSeq:  nextAfter,
		NextBeforeSeq: nextBefore,
		Events:        events,
	}, nil
}

var (
	minTimestampNS = time.Unix(0, math.MinInt64).UTC()
	maxTimestampNS = time.Unix(0, math.MaxInt64).UTC()
)

func emptyHistoryPage(epoch string, prunedThrough, headSeq uint64) api.EventHistoryPage {
	return api.EventHistoryPage{
		Epoch:         epoch,
		PrunedThrough: prunedThrough,
		HeadSeq:       headSeq,
		Events:        []api.Event{},
	}
}

func normalizeLimit(limit, defaultLimit int) (int, error) {
	if limit < 0 {
		return 0, fmt.Errorf("%w: limit %d must be non-negative", ErrInvalidQuery, limit)
	}
	if limit == 0 {
		return defaultLimit, nil
	}
	return min(limit, api.MaxEventLimit), nil
}

func validateCommonFilters(projects, types []string) error {
	if len(projects) > api.MaxEventProjectFilters {
		return fmt.Errorf("%w: project filter count %d exceeds %d", ErrInvalidQuery, len(projects), api.MaxEventProjectFilters)
	}
	if len(types) > api.MaxEventTypeFilters {
		return fmt.Errorf("%w: type filter count %d exceeds %d", ErrInvalidQuery, len(types), api.MaxEventTypeFilters)
	}
	for _, t := range types {
		if !api.ValidEventTypeFilter(t) {
			return fmt.Errorf("%w: invalid type filter %q", ErrInvalidQuery, t)
		}
	}
	return nil
}

func validateEntityFilters(taskID, groupID string) error {
	if err := validateEntityFilter("task_id", taskID); err != nil {
		return err
	}
	return validateEntityFilter("group_id", groupID)
}

func validateEntityFilter(name, value string) error {
	if len(value) > 256 || !utf8.ValidString(value) || strings.ContainsRune(value, 0) {
		return fmt.Errorf("%w: invalid %s filter", ErrInvalidQuery, name)
	}
	return nil
}

func appendEntityPredicates(conditions []string, args []any, taskID, groupID string) ([]string, []any) {
	if taskID != "" {
		conditions = append(conditions, "task_id = ?")
		args = append(args, taskID)
	}
	if groupID != "" {
		conditions = append(conditions, "group_id = ?")
		args = append(args, groupID)
	}
	return conditions, args
}

func appendProjectAndTypePredicates(conditions []string, args []any, projectID string, projects, types []string) ([]string, []any) {
	if projectID != "" {
		conditions = append(conditions, "project_id = ?")
		args = append(args, projectID)
	}
	if len(projects) > 0 {
		seen := make(map[string]struct{}, len(projects))
		placeholders := make([]string, 0, len(projects))
		for _, p := range projects {
			if _, dup := seen[p]; dup {
				continue
			}
			seen[p] = struct{}{}
			placeholders = append(placeholders, "?")
			args = append(args, p)
		}
		conditions = append(conditions, "project_id IN ("+strings.Join(placeholders, ", ")+")")
	}
	if len(types) > 0 {
		exactSeen := make(map[string]struct{})
		domainSeen := make(map[string]struct{})
		var exacts []string
		var domains []string
		for _, pattern := range types {
			if domain, ok := strings.CutSuffix(pattern, ".*"); ok {
				if _, dup := domainSeen[domain]; !dup {
					domainSeen[domain] = struct{}{}
					domains = append(domains, domain)
				}
			} else {
				if _, dup := exactSeen[pattern]; !dup {
					exactSeen[pattern] = struct{}{}
					exacts = append(exacts, pattern)
				}
			}
		}
		var clauses []string
		if len(exacts) == 1 {
			clauses = append(clauses, "type = ?")
			args = append(args, exacts[0])
		} else if len(exacts) > 1 {
			placeholders := make([]string, len(exacts))
			for i, ex := range exacts {
				placeholders[i] = "?"
				args = append(args, ex)
			}
			clauses = append(clauses, "type IN ("+strings.Join(placeholders, ", ")+")")
		}
		for _, d := range domains {
			clauses = append(clauses, "(type > ? AND type < ?)")
			args = append(args, d+".", d+"/")
		}
		conditions = append(conditions, "("+strings.Join(clauses, " OR ")+")")
	}
	return conditions, args
}

func queryEvents(ctx context.Context, tx *sql.Tx, epoch, query string, args ...any) ([]api.Event, error) {
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	events := []api.Event{}
	for rows.Next() {
		ev, err := scanEvent(rows, epoch)
		if err != nil {
			return nil, err
		}
		events = append(events, ev)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return events, nil
}

func scanEvent(src interface{ Scan(...any) error }, epoch string) (api.Event, error) {
	var (
		ev       api.Event
		seq      int64
		atText   string
		revText  string
		genText  string
		dataText string
	)
	if err := src.Scan(
		&seq,
		&atText,
		&ev.ProjectID,
		&ev.ProjectName,
		&ev.Kind,
		&ev.Type,
		&ev.SubjectKind,
		&ev.SubjectID,
		&ev.TaskID,
		&ev.GroupID,
		&ev.State,
		&ev.PrevState,
		&revText,
		&genText,
		&ev.RequestID,
		&ev.OrderID,
		&ev.Actor,
		&ev.Source,
		&ev.Hop,
		&dataText,
	); err != nil {
		return api.Event{}, err
	}
	if seq < 0 {
		return api.Event{}, fmt.Errorf("%w: negative event seq %d", ErrCorrupt, seq)
	}
	at, err := time.Parse(time.RFC3339Nano, atText)
	if err != nil {
		return api.Event{}, fmt.Errorf("%w: invalid timestamp %q: %v", ErrCorrupt, atText, err)
	}
	rev, err := strconv.ParseUint(revText, 10, 64)
	if err != nil {
		return api.Event{}, fmt.Errorf("%w: invalid revision %q: %v", ErrCorrupt, revText, err)
	}
	gen, err := strconv.ParseUint(genText, 10, 64)
	if err != nil {
		return api.Event{}, fmt.Errorf("%w: invalid generation %q: %v", ErrCorrupt, genText, err)
	}
	ev.Seq = uint64(seq)
	ev.EventID = FormatCursor(epoch, ev.Seq)
	ev.At = at.UTC()
	ev.Revision = rev
	ev.Generation = gen
	if dataText != "" {
		ev.Data = json.RawMessage(dataText)
	}
	return ev, nil
}
