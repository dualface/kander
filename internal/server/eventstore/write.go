package eventstore

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/dualface/kander/v2/api"
)

// Record is one event pending insertion into the store. An empty OutboxID maps
// to SQL NULL and disables outbox deduplication for that row.
type Record struct {
	OutboxID string
	Event    api.Event
}

const insertEventSQL = `
INSERT OR IGNORE INTO events (
	outbox_id, at, at_ns, project_id, project_name, kind, type,
	subject_kind, subject_id, task_id, group_id, state, prev_state,
	revision, generation, request_id, order_id, actor, source, hop, data
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
`

// AppendBatch atomically validates and appends records in one write
// transaction. Duplicate outbox_id entries are silently ignored and omitted
// from the returned slice of newly inserted events.
func (s *Store) AppendBatch(ctx context.Context, records []Record) ([]api.Event, error) {
	if len(records) == 0 {
		if s.closed.Load() {
			return nil, ErrClosed
		}
		return nil, nil
	}

	now := s.now().UTC()
	prepared := make([]preparedRecord, len(records))
	for i, rec := range records {
		p, err := prepareRecord(rec, now)
		if err != nil {
			return nil, fmt.Errorf("%w: record[%d]: %v", ErrInvalidRecord, i, err)
		}
		prepared[i] = p
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed.Load() {
		return nil, ErrClosed
	}

	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	stmt, err := tx.PrepareContext(ctx, insertEventSQL)
	if err != nil {
		return nil, err
	}
	defer stmt.Close()

	var inserted []api.Event
	for _, p := range prepared {
		ev, ok, err := execInsertEvent(ctx, stmt, s.epoch, p)
		if err != nil {
			return nil, err
		}
		if ok {
			inserted = append(inserted, ev)
		}
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return inserted, nil
}

// RecordProjectReset inserts marker idempotently and monotonically advances
// project_resets[projectID] to at least the marker's seq in the same SQLite
// write transaction. It returns the marker event only when it was newly
// inserted (empty on duplicate outbox_id replay).
func (s *Store) RecordProjectReset(ctx context.Context, projectID string, marker Record) ([]api.Event, error) {
	if strings.TrimSpace(projectID) == "" {
		return nil, fmt.Errorf("%w: project_id is required", ErrInvalidRecord)
	}
	if marker.Event.ProjectID == "" {
		marker.Event.ProjectID = projectID
	} else if marker.Event.ProjectID != projectID {
		return nil, fmt.Errorf("%w: marker project_id %q does not match %q", ErrInvalidRecord, marker.Event.ProjectID, projectID)
	}

	prepared, err := prepareRecord(marker, s.now().UTC())
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidRecord, err)
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed.Load() {
		return nil, ErrClosed
	}

	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	stmt, err := tx.PrepareContext(ctx, insertEventSQL)
	if err != nil {
		return nil, err
	}
	defer stmt.Close()

	ev, ok, err := execInsertEvent(ctx, stmt, s.epoch, prepared)
	if err != nil {
		return nil, err
	}

	var markerSeq uint64
	var inserted []api.Event
	if ok {
		markerSeq = ev.Seq
		inserted = []api.Event{ev}
	} else {
		var existing int64
		if err := tx.QueryRowContext(ctx, "SELECT seq FROM events WHERE outbox_id = ?", prepared.outboxID.String).Scan(&existing); err != nil {
			return nil, err
		}
		if existing < 0 {
			return nil, corruptError(s.path, fmt.Sprintf("negative seq %d for outbox_id %q", existing, prepared.outboxID.String))
		}
		markerSeq = uint64(existing)
	}

	if _, err := tx.ExecContext(
		ctx,
		`INSERT INTO project_resets (project_id, reset_seq) VALUES (?, ?)
		 ON CONFLICT(project_id) DO UPDATE SET reset_seq = MAX(project_resets.reset_seq, excluded.reset_seq)`,
		projectID,
		int64(markerSeq),
	); err != nil {
		return nil, err
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return inserted, nil
}

type preparedRecord struct {
	outboxID sql.NullString
	event    api.Event
	atText   string
	atNS     int64
	dataText string
}

func prepareRecord(rec Record, defaultNow time.Time) (preparedRecord, error) {
	ev := rec.Event
	if strings.TrimSpace(ev.Kind) == "" {
		return preparedRecord{}, fmt.Errorf("kind is required")
	}
	if !api.ValidEventType(ev.Type) {
		return preparedRecord{}, fmt.Errorf("invalid event type %q", ev.Type)
	}
	if ev.Hop < 0 {
		return preparedRecord{}, fmt.Errorf("hop %d must be non-negative", ev.Hop)
	}
	dataText, err := validateEventData(ev.Data)
	if err != nil {
		return preparedRecord{}, err
	}
	if ev.At.IsZero() {
		ev.At = defaultNow
	} else {
		ev.At = ev.At.UTC()
	}
	if len(ev.Data) > 0 {
		ev.Data = bytes.Clone(ev.Data)
	} else {
		ev.Data = nil
	}

	var outbox sql.NullString
	if rec.OutboxID != "" {
		outbox = sql.NullString{String: rec.OutboxID, Valid: true}
	}
	return preparedRecord{
		outboxID: outbox,
		event:    ev,
		atText:   ev.At.Format(time.RFC3339Nano),
		atNS:     ev.At.UnixNano(),
		dataText: dataText,
	}, nil
}

func validateEventData(raw json.RawMessage) (string, error) {
	if len(raw) == 0 {
		return "", nil
	}
	if len(raw) > api.MaxEventDataBytes {
		return "", fmt.Errorf("data size %d exceeds maximum %d bytes", len(raw), api.MaxEventDataBytes)
	}
	if !utf8.Valid(raw) {
		return "", fmt.Errorf("data is not valid UTF-8")
	}
	if raw[0] != '{' || raw[len(raw)-1] != '}' {
		return "", fmt.Errorf("data must be a compact JSON object")
	}
	var compacted bytes.Buffer
	compacted.Grow(len(raw))
	if err := json.Compact(&compacted, raw); err != nil {
		return "", fmt.Errorf("data is not valid JSON: %v", err)
	}
	if !bytes.Equal(compacted.Bytes(), raw) {
		return "", fmt.Errorf("data must be compact JSON without superfluous whitespace")
	}
	return string(raw), nil
}

func execInsertEvent(ctx context.Context, stmt *sql.Stmt, epoch string, p preparedRecord) (api.Event, bool, error) {
	ev := p.event
	res, err := stmt.ExecContext(
		ctx,
		p.outboxID,
		p.atText,
		p.atNS,
		ev.ProjectID,
		ev.ProjectName,
		ev.Kind,
		ev.Type,
		ev.SubjectKind,
		ev.SubjectID,
		ev.TaskID,
		ev.GroupID,
		ev.State,
		ev.PrevState,
		strconv.FormatUint(ev.Revision, 10),
		strconv.FormatUint(ev.Generation, 10),
		ev.RequestID,
		ev.OrderID,
		ev.Actor,
		ev.Source,
		ev.Hop,
		p.dataText,
	)
	if err != nil {
		return api.Event{}, false, err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return api.Event{}, false, err
	}
	if affected == 0 {
		return api.Event{}, false, nil
	}
	id, err := res.LastInsertId()
	if err != nil {
		return api.Event{}, false, err
	}
	if id < 0 {
		return api.Event{}, false, fmt.Errorf("negative last insert seq %d", id)
	}
	ev.Seq = uint64(id)
	ev.EventID = FormatCursor(epoch, ev.Seq)
	return ev, true, nil
}
