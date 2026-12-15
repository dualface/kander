package hooks

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/dualface/kander/v2/internal/fs"
)

// InspectOptions scopes InspectReadOnly queries.
type InspectOptions struct {
	ServerKey string
	HookName  string
	Status    string
	BeforeID  int64
	Limit     int
}

// ReadOnlySnapshot holds the result of a zero-write inspection of dispatch.sqlite.
type ReadOnlySnapshot struct {
	Exists       bool
	Cursors      []Cursor
	CountsByHook map[string]map[string]HookCounts // server_key -> hook_name -> counts
	Deliveries   []Delivery
	HasMore      bool
	NextBeforeID int64
}

// ResetCorrupt moves an existing dispatch.sqlite and its sidecars to
// dispatch.sqlite.corrupt-<YYYYMMDDTHHMMSSZ> (with collision suffix if needed)
// and creates a fresh Schema v1 database.
func ResetCorrupt(dbPath string, now time.Time) (backupPath string, err error) {
	if now.IsZero() {
		now = time.Now().UTC()
	} else {
		now = now.UTC()
	}
	absDir, absPath, err := ensureStoreParentDir(dbPath)
	if err != nil {
		return "", err
	}

	present := make([]string, 0, len(dbSidecars))
	for _, suffix := range dbSidecars {
		exists, err := fs.RegularFileExists(absDir, absPath+suffix)
		if err != nil {
			return "", err
		}
		if exists {
			present = append(present, suffix)
		}
	}

	if len(present) > 0 {
		ts := now.Format("20060102T150405Z")
		base, err := pickCorruptDBBackupBase(absDir, absPath+".corrupt-"+ts)
		if err != nil {
			return "", err
		}
		moved := make([]string, 0, len(present))
		for _, suffix := range present {
			if err := renameDBFile(absPath+suffix, base+suffix); err != nil {
				var rbErrs []error
				for j := len(moved) - 1; j >= 0; j-- {
					s := moved[j]
					if rbErr := renameDBFile(base+s, absPath+s); rbErr != nil {
						rbErrs = append(rbErrs, fmt.Errorf("rollback %s -> %s: %w", base+s, absPath+s, rbErr))
					}
				}
				if len(rbErrs) > 0 {
					return base, fmt.Errorf("rename %s -> %s: %w (rollback errors: %w)", absPath+suffix, base+suffix, err, errors.Join(rbErrs...))
				}
				return "", err
			}
			moved = append(moved, suffix)
		}
		backupPath = base
	}

	store, err := OpenStore(absPath, func() time.Time { return now })
	if err != nil {
		return backupPath, err
	}
	if err := store.Close(); err != nil {
		return backupPath, err
	}
	return backupPath, nil
}

// InspectReadOnly reads cursors, per-hook status counts, and optional delivery
// pages from dbPath without creating directories, creating database or -shm
// sidecar files, or writing bytes. When dispatch.sqlite-wal or
// dispatch.sqlite-journal exists, it overlays hot journal pages and committed
// WAL frames through a pure-Go read-only VFS without opening -shm.
func InspectReadOnly(ctx context.Context, dbPath string, opts InspectOptions) (ReadOnlySnapshot, error) {
	empty := ReadOnlySnapshot{
		Exists:       false,
		CountsByHook: make(map[string]map[string]HookCounts),
	}
	if strings.TrimSpace(dbPath) == "" {
		return empty, fmt.Errorf("%w: database path is required", ErrInvalidQuery)
	}
	absPath, err := filepath.Abs(dbPath)
	if err != nil {
		return empty, err
	}
	absDir := filepath.Dir(absPath)
	dirExists, err := fs.DirectoryExists(absDir, absDir)
	if err != nil {
		return empty, err
	}
	if !dirExists {
		return empty, nil
	}

	files, err := inspectDBFiles(absDir, absPath)
	if err != nil {
		return empty, err
	}
	if !files.main {
		if files.anySidecar() {
			return empty, corruptDBError(absPath, "database file is missing while SQLite sidecar files exist")
		}
		return empty, nil
	}

	var snap ReadOnlySnapshot
	err = withDispatchReadOnlySnapshot(ctx, absDir, absPath, files, func(q sqlQueryRunner) error {
		if err := checkDispatchQuickCheck(ctx, q, absPath); err != nil {
			return err
		}
		if err := verifyDispatchSchema(ctx, q, absPath); err != nil {
			return err
		}
		cols, err := inspectDeliveriesColumns(ctx, q)
		if err != nil {
			return err
		}

		cursors, err := queryCursors(ctx, q, opts.ServerKey)
		if err != nil {
			return err
		}
		counts, err := queryAllHookCounts(ctx, q, opts.ServerKey)
		if err != nil {
			return err
		}
		deliveries, hasMore, nextBeforeID, err := queryDeliveriesWithMode(ctx, q, DeliveryFilter{
			ServerKey: opts.ServerKey,
			HookName:  opts.HookName,
			Status:    opts.Status,
			BeforeID:  opts.BeforeID,
			Limit:     opts.Limit,
		}, cols["mode"])
		if err != nil {
			return err
		}
		snap = ReadOnlySnapshot{
			Exists:       true,
			Cursors:      cursors,
			CountsByHook: counts,
			Deliveries:   deliveries,
			HasMore:      hasMore,
			NextBeforeID: nextBeforeID,
		}
		return nil
	})
	if err != nil {
		return empty, err
	}
	return snap, nil
}

// ListDeliveries queries persisted deliveries in descending ID order with
// keyset pagination.
func (s *Store) ListDeliveries(ctx context.Context, filter DeliveryFilter) ([]Delivery, bool, int64, error) {
	if s.closed.Load() {
		return nil, false, 0, ErrStoreClosed
	}
	tx, err := s.reader.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		if s.closed.Load() {
			return nil, false, 0, ErrStoreClosed
		}
		return nil, false, 0, err
	}
	defer tx.Rollback()
	return queryDeliveries(ctx, tx, filter)
}

// CountDeliveriesByHook returns status counts grouped by hook_name for serverKey.
func (s *Store) CountDeliveriesByHook(ctx context.Context, serverKey string) (map[string]HookCounts, error) {
	if s.closed.Load() {
		return nil, ErrStoreClosed
	}
	tx, err := s.reader.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		if s.closed.Load() {
			return nil, ErrStoreClosed
		}
		return nil, err
	}
	defer tx.Rollback()
	all, err := queryAllHookCounts(ctx, tx, serverKey)
	if err != nil {
		return nil, err
	}
	out := make(map[string]HookCounts)
	for _, byHook := range all {
		for hookName, c := range byHook {
			prev := out[hookName]
			prev.Pending += c.Pending
			prev.Running += c.Running
			prev.RetryWait += c.RetryWait
			prev.Succeeded += c.Succeeded
			prev.Dead += c.Dead
			out[hookName] = prev
		}
	}
	return out, nil
}

// Prune deletes aged and excess succeeded/dead delivery records in bounded
// batches (default 1000 rows per transaction). Active rows (pending, running,
// retry_wait) are never pruned.
func (s *Store) Prune(ctx context.Context, opts PruneOptions) (PruneResult, error) {
	now := opts.Now
	if now.IsZero() {
		now = s.now().UTC()
	} else {
		now = now.UTC()
	}
	succeededAge := cmp.Or(opts.SucceededMaxAge, DefaultSucceededMaxAge)
	succeededRows := cmp.Or(opts.SucceededMaxRows, int64(DefaultSucceededMaxRows))
	deadAge := cmp.Or(opts.DeadMaxAge, DefaultDeadMaxAge)
	deadRows := cmp.Or(opts.DeadMaxRows, int64(DefaultDeadMaxRows))
	batchSize := cmp.Or(opts.BatchSize, DefaultPruneBatchSize)

	var res PruneResult
	n, err := s.pruneStatus(ctx, DeliveryStatusSucceeded, now.Add(-succeededAge).UnixNano(), succeededRows, batchSize)
	res.SucceededDeleted = n
	if err != nil {
		return res, err
	}
	n, err = s.pruneStatus(ctx, DeliveryStatusDead, now.Add(-deadAge).UnixNano(), deadRows, batchSize)
	res.DeadDeleted = n
	return res, err
}

func (s *Store) pruneStatus(ctx context.Context, status string, cutoffNS, maxRows int64, batchSize int) (int64, error) {
	var total int64
	// Phase 1: age-based pruning in bounded batches.
	for {
		if err := ctx.Err(); err != nil {
			return total, err
		}
		deleted, err := s.pruneAgeBatch(ctx, status, cutoffNS, batchSize)
		if err != nil {
			return total, err
		}
		total += deleted
		if deleted < int64(batchSize) {
			break
		}
	}
	// Phase 2: row-count cap pruning in bounded batches.
	for {
		if err := ctx.Err(); err != nil {
			return total, err
		}
		deleted, more, err := s.pruneExcessBatch(ctx, status, maxRows, batchSize)
		if err != nil {
			return total, err
		}
		total += deleted
		if !more {
			break
		}
	}
	return total, nil
}

func (s *Store) pruneAgeBatch(ctx context.Context, status string, cutoffNS int64, batchSize int) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed.Load() {
		return 0, ErrStoreClosed
	}
	res, err := s.writer.ExecContext(ctx,
		`DELETE FROM deliveries WHERE id IN (
			SELECT id FROM deliveries WHERE status = ? AND updated_at_ns < ?
			ORDER BY updated_at_ns ASC, id ASC LIMIT ?
		)`,
		status, cutoffNS, batchSize,
	)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func (s *Store) pruneExcessBatch(ctx context.Context, status string, maxRows int64, batchSize int) (int64, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed.Load() {
		return 0, false, ErrStoreClosed
	}
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return 0, false, err
	}
	defer tx.Rollback()

	var count int64
	if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM deliveries WHERE status = ?", status).Scan(&count); err != nil {
		return 0, false, err
	}
	if count <= maxRows {
		return 0, false, nil
	}
	excess := count - maxRows
	toDelete := min(excess, int64(batchSize))
	res, err := tx.ExecContext(ctx,
		`DELETE FROM deliveries WHERE id IN (
			SELECT id FROM deliveries WHERE status = ?
			ORDER BY updated_at_ns ASC, id ASC LIMIT ?
		)`,
		status, toDelete,
	)
	if err != nil {
		return 0, false, err
	}
	deleted, err := res.RowsAffected()
	if err != nil {
		return 0, false, err
	}
	if err := tx.Commit(); err != nil {
		return 0, false, err
	}
	return deleted, excess > toDelete, nil
}

func queryDeliveries(ctx context.Context, q sqlQueryRunner, filter DeliveryFilter) ([]Delivery, bool, int64, error) {
	return queryDeliveriesWithMode(ctx, q, filter, true)
}

func queryDeliveriesWithMode(ctx context.Context, q sqlQueryRunner, filter DeliveryFilter, hasModeCol bool) ([]Delivery, bool, int64, error) {
	limit := filter.Limit
	if limit <= 0 {
		limit = DefaultDeliveryListLimit
	}
	if limit > MaxDeliveryListLimit {
		limit = MaxDeliveryListLimit
	}

	var (
		where []string
		args  []any
	)
	if strings.TrimSpace(filter.ServerKey) != "" {
		where = append(where, "server_key = ?")
		args = append(args, NormalizeServerKey(filter.ServerKey))
	}
	if strings.TrimSpace(filter.HookName) != "" {
		where = append(where, "hook_name = ?")
		args = append(args, filter.HookName)
	}
	if strings.TrimSpace(filter.Status) != "" {
		if !validDeliveryStatus(filter.Status) {
			return nil, false, 0, fmt.Errorf("%w: unsupported status %q", ErrInvalidQuery, filter.Status)
		}
		where = append(where, "status = ?")
		args = append(args, filter.Status)
	}
	if filter.BeforeID > 0 {
		where = append(where, "id < ?")
		args = append(args, filter.BeforeID)
	}

	modeExpr := "mode"
	if !hasModeCol {
		modeExpr = "''"
	}
	query := `SELECT id, server_key, hook_name, ` + modeExpr + `, dedupe_key, event_id, seq, event_type, project_id,
	                 payload, status, attempts, max_attempts, next_attempt_at_ns,
	                 last_status_code, last_error, created_at_ns, updated_at_ns
	          FROM deliveries`
	if len(where) > 0 {
		query += " WHERE " + strings.Join(where, " AND ")
	}
	query += " ORDER BY id DESC LIMIT ?"
	args = append(args, limit+1)

	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, false, 0, err
	}
	defer rows.Close()

	out := make([]Delivery, 0, limit)
	hasMore := false
	for rows.Next() {
		if len(out) == limit {
			hasMore = true
			break
		}
		d, err := scanDelivery(rows)
		if err != nil {
			return nil, false, 0, err
		}
		out = append(out, d)
	}
	if err := rows.Err(); err != nil {
		return nil, false, 0, err
	}
	var nextBefore int64
	if hasMore && len(out) > 0 {
		nextBefore = out[len(out)-1].ID
	}
	return out, hasMore, nextBefore, nil
}

func queryAllHookCounts(ctx context.Context, q sqlQueryRunner, serverKey string) (map[string]map[string]HookCounts, error) {
	var (
		rows *sql.Rows
		err  error
	)
	if strings.TrimSpace(serverKey) != "" {
		rows, err = q.QueryContext(ctx,
			`SELECT server_key, hook_name, status, COUNT(*) FROM deliveries
			 WHERE server_key = ? GROUP BY server_key, hook_name, status`,
			NormalizeServerKey(serverKey),
		)
	} else {
		rows, err = q.QueryContext(ctx,
			`SELECT server_key, hook_name, status, COUNT(*) FROM deliveries
			 GROUP BY server_key, hook_name, status`,
		)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make(map[string]map[string]HookCounts)
	for rows.Next() {
		var sk, hk, st string
		var cnt int64
		if err := rows.Scan(&sk, &hk, &st, &cnt); err != nil {
			return nil, err
		}
		byHook := out[sk]
		if byHook == nil {
			byHook = make(map[string]HookCounts)
			out[sk] = byHook
		}
		c := byHook[hk]
		switch st {
		case DeliveryStatusPending:
			c.Pending = cnt
		case DeliveryStatusRunning:
			c.Running = cnt
		case DeliveryStatusRetryWait:
			c.RetryWait = cnt
		case DeliveryStatusSucceeded:
			c.Succeeded = cnt
		case DeliveryStatusDead:
			c.Dead = cnt
		}
		byHook[hk] = c
	}
	return out, rows.Err()
}

type deliveryScanner interface {
	Scan(dest ...any) error
}

func scanDelivery(s deliveryScanner) (Delivery, error) {
	var d Delivery
	var seq, nextNS, createdNS, updatedNS int64
	if err := s.Scan(
		&d.ID, &d.ServerKey, &d.HookName, &d.Mode, &d.DedupeKey, &d.EventID,
		&seq, &d.EventType, &d.ProjectID, &d.Payload, &d.Status,
		&d.Attempts, &d.MaxAttempts, &nextNS, &d.LastStatusCode,
		&d.LastError, &createdNS, &updatedNS,
	); err != nil {
		return Delivery{}, err
	}
	d.Seq = uint64(max(seq, 0))
	if nextNS > 0 {
		d.NextAttemptAt = time.Unix(0, nextNS).UTC()
	}
	if createdNS > 0 {
		d.CreatedAt = time.Unix(0, createdNS).UTC()
	}
	if updatedNS > 0 {
		d.UpdatedAt = time.Unix(0, updatedNS).UTC()
	}
	return d, nil
}

func validDeliveryStatus(status string) bool {
	switch status {
	case DeliveryStatusPending, DeliveryStatusRunning, DeliveryStatusRetryWait, DeliveryStatusSucceeded, DeliveryStatusDead:
		return true
	}
	return false
}

// truncateErrorText caps text to limit UTF-8 bytes without splitting a rune.
func truncateErrorText(s string, limit int) string {
	if limit <= 0 {
		return ""
	}
	if !utf8.ValidString(s) {
		s = strings.ToValidUTF8(s, "\uFFFD")
	}
	if len(s) <= limit {
		return s
	}
	cutoff := limit
	for cutoff > 0 && !utf8.RuneStart(s[cutoff]) {
		cutoff--
	}
	return s[:cutoff]
}

// tailBuffer captures at most limit trailing bytes written to it, preserving
// the end of combined stdout/stderr output for exec diagnostics.
type tailBuffer struct {
	mu    sync.Mutex
	limit int
	buf   []byte
}

func newTailBuffer(limit int) *tailBuffer {
	return &tailBuffer{limit: limit}
}

func (b *tailBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.limit <= 0 {
		return len(p), nil
	}
	if len(p) >= b.limit {
		b.buf = append(b.buf[:0], p[len(p)-b.limit:]...)
		return len(p), nil
	}
	total := len(b.buf) + len(p)
	if total > b.limit {
		drop := total - b.limit
		copy(b.buf, b.buf[drop:])
		b.buf = b.buf[:len(b.buf)-drop]
	}
	b.buf = append(b.buf, p...)
	return len(p), nil
}

func (b *tailBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.buf) == 0 {
		return ""
	}
	raw := b.buf
	// If truncation sliced the start of a multi-byte UTF-8 rune, advance past
	// leading continuation bytes so the tail starts on a clean rune boundary.
	for len(raw) > 0 && !utf8.RuneStart(raw[0]) {
		raw = raw[1:]
	}
	s := string(raw)
	if !utf8.ValidString(s) {
		s = strings.ToValidUTF8(s, "\uFFFD")
	}
	return s
}
