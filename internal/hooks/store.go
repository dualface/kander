package hooks

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/fs"
	"modernc.org/sqlite"
)

const (
	DispatchDBName = "dispatch.sqlite"

	dispatchSchemaVersion = 1
	storeReaderConns      = 4

	DeliveryStatusPending   = "pending"
	DeliveryStatusRunning   = "running"
	DeliveryStatusRetryWait = "retry_wait"
	DeliveryStatusSucceeded = "succeeded"
	DeliveryStatusDead      = "dead"

	DefaultPinMaxAge = 7 * 24 * time.Hour

	DefaultSucceededMaxAge  = 7 * 24 * time.Hour
	DefaultSucceededMaxRows = 50_000
	DefaultDeadMaxAge       = 30 * 24 * time.Hour
	DefaultDeadMaxRows      = 10_000
	DefaultPruneBatchSize   = 1000

	DefaultDeliveryListLimit = 50
	MaxDeliveryListLimit     = 500

	interruptedExitError = "interrupted during process exit"
)

var (
	ErrCorrupt = errors.New("hook dispatch database is corrupt")

	ErrUnsupportedSchema = errors.New("unsupported hook dispatch schema version")

	ErrStoreClosed = errors.New("hook dispatch store is closed")

	ErrInvalidQuery = errors.New("invalid hook dispatch query")

	ErrSnapshotChanged = errors.New("hook dispatch database changed during read-only inspection")
)

var dbSidecars = [...]string{"", "-wal", "-shm", "-journal"}

var renameDBFile = os.Rename

const dispatchSchemaDDL = `
CREATE TABLE dispatch_meta (
	id             INTEGER PRIMARY KEY CHECK (id = 1),
	schema_version INTEGER NOT NULL,
	created_at     TEXT    NOT NULL
);

CREATE TABLE hook_cursors (
	server_key    TEXT    NOT NULL,
	hook_name     TEXT    NOT NULL,
	epoch         TEXT    NOT NULL,
	last_seq      INTEGER NOT NULL,
	initial_seq   INTEGER NOT NULL DEFAULT 0,
	reset_count   INTEGER NOT NULL DEFAULT 0,
	last_reset_at TEXT    NOT NULL DEFAULT '',
	updated_at    TEXT    NOT NULL,
	updated_at_ns INTEGER NOT NULL,
	PRIMARY KEY (server_key, hook_name)
);

CREATE TABLE deliveries (
	id                 INTEGER PRIMARY KEY AUTOINCREMENT,
	server_key         TEXT    NOT NULL,
	hook_name          TEXT    NOT NULL,
	mode               TEXT    NOT NULL DEFAULT '',
	dedupe_key         TEXT    NOT NULL,
	event_id           TEXT    NOT NULL,
	seq                INTEGER NOT NULL,
	event_type         TEXT    NOT NULL,
	project_id         TEXT    NOT NULL DEFAULT '',
	payload            TEXT    NOT NULL,
	status             TEXT    NOT NULL,
	attempts           INTEGER NOT NULL DEFAULT 0,
	max_attempts       INTEGER NOT NULL,
	next_attempt_at_ns INTEGER NOT NULL DEFAULT 0,
	last_status_code   INTEGER NOT NULL DEFAULT 0,
	last_error         TEXT    NOT NULL DEFAULT '',
	created_at_ns      INTEGER NOT NULL,
	updated_at_ns      INTEGER NOT NULL,
	UNIQUE (server_key, hook_name, dedupe_key)
);

CREATE INDEX idx_deliveries_due   ON deliveries (status, next_attempt_at_ns, id);
CREATE INDEX idx_deliveries_hook  ON deliveries (server_key, hook_name, status, seq, id);
CREATE INDEX idx_deliveries_prune ON deliveries (status, updated_at_ns, id);
CREATE INDEX idx_deliveries_legacy_mode ON deliveries (status, id) WHERE mode = '';
`

const legacyModeIndexDDL = `CREATE INDEX IF NOT EXISTS idx_deliveries_legacy_mode ON deliveries (status, id) WHERE mode = ''`

type Cursor struct {
	ServerKey   string
	HookName    string
	Epoch       string
	LastSeq     uint64
	InitialSeq  uint64
	ResetCount  uint64
	LastResetAt time.Time
	UpdatedAt   time.Time
}

type Delivery struct {
	ID             int64
	ServerKey      string
	HookName       string
	Mode           string
	DedupeKey      string
	EventID        string
	Seq            uint64
	EventType      string
	ProjectID      string
	Payload        string
	Status         string
	Attempts       int
	MaxAttempts    int
	NextAttemptAt  time.Time
	LastStatusCode int
	LastError      string
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

func (d Delivery) ToAPI() api.ServerHookDelivery {
	return api.ServerHookDelivery{
		ID:             d.ID,
		ServerKey:      d.ServerKey,
		HookName:       d.HookName,
		EventID:        d.EventID,
		Seq:            d.Seq,
		EventType:      d.EventType,
		ProjectID:      d.ProjectID,
		Status:         d.Status,
		Attempts:       d.Attempts,
		MaxAttempts:    d.MaxAttempts,
		NextAttemptAt:  d.NextAttemptAt,
		LastStatusCode: d.LastStatusCode,
		LastError:      d.LastError,
		CreatedAt:      d.CreatedAt,
		UpdatedAt:      d.UpdatedAt,
	}
}

type HookCounts struct {
	Pending   int64
	Running   int64
	RetryWait int64
	Succeeded int64
	Dead      int64
}

type claimPairKey struct {
	serverKey string
	hookName  string
}

func compareClaimPair(a, b claimPairKey) int {
	if a.serverKey != b.serverKey {
		return strings.Compare(a.serverKey, b.serverKey)
	}
	return strings.Compare(a.hookName, b.hookName)
}

type Store struct {
	mu                   sync.Mutex
	closed               atomic.Bool
	needsLegacyModeIndex atomic.Bool
	writer               *sql.DB
	reader               *sql.DB
	path                 string
	now                  func() time.Time
	lastReplayNS         int64
	lastClaimPair        claimPairKey
	hasClaimPair         bool
	beforeMarkHook       func(op string, id int64) error
}

func OpenStore(dbPath string, now func() time.Time) (*Store, error) {
	if now == nil {
		now = time.Now
	}
	absDir, absPath, err := ensureStoreParentDir(dbPath)
	if err != nil {
		return nil, err
	}
	files, err := inspectDBFiles(absDir, absPath)
	if err != nil {
		return nil, err
	}
	if !files.main && files.anySidecar() {
		return nil, corruptDBError(absPath, "database file is missing while SQLite sidecar files exist")
	}

	needsInit := !files.main
	if files.main {
		info, err := regularDBFileInfo(absDir, absPath)
		if err != nil {
			return nil, err
		}
		size := info.Size()
		if size == 0 && !files.wal && !files.journal {
			needsInit = true
		} else {
			if err := probeExistingDispatchDB(context.Background(), absDir, absPath, files); err != nil {
				return nil, err
			}
		}
		if err := checkStoreFileMode(absPath, info.Mode()); err != nil {
			return nil, err
		}
	} else {
		if err := fs.WriteTextAtomicPrivate(absDir, absPath, "", false); err != nil {
			return nil, err
		}
	}

	writer, err := openDispatchWriterDB(absPath)
	if err != nil {
		return nil, err
	}
	needsLegacyModeIndex := false
	if needsInit {
		if err := initDispatchSchema(context.Background(), writer, now().UTC()); err != nil {
			return nil, errors.Join(err, writer.Close())
		}
	} else {
		if files.wal || files.journal {
			if err := verifyDispatchSchema(context.Background(), writer, absPath); err != nil {
				return nil, errors.Join(err, writer.Close())
			}
		} else if err := writer.PingContext(context.Background()); err != nil {
			if isSQLiteCorrupt(err) {
				return nil, errors.Join(corruptDBError(absPath, err.Error()), writer.Close())
			}
			return nil, errors.Join(err, writer.Close())
		}
		needsLegacyModeIndex, err = ensureDeliveriesModeColumn(context.Background(), writer, now().UTC())
		if err != nil {
			if isSQLiteCorrupt(err) {
				err = corruptDBError(absPath, err.Error())
			}
			return nil, errors.Join(err, writer.Close())
		}
	}
	if err := ensureHookRecoveryExtensions(context.Background(), writer); err != nil {
		if isSQLiteCorrupt(err) {
			err = corruptDBError(absPath, err.Error())
		}
		return nil, errors.Join(err, writer.Close())
	}

	reader, err := openDispatchReaderDB(absPath, false)
	if err != nil {
		return nil, errors.Join(err, writer.Close())
	}
	reader.SetMaxOpenConns(storeReaderConns)

	store := &Store{
		writer: writer,
		reader: reader,
		path:   absPath,
		now:    now,
	}
	store.needsLegacyModeIndex.Store(needsLegacyModeIndex)
	return store, nil
}

func (s *Store) NeedsLegacyModeIndex() bool {
	return s.needsLegacyModeIndex.Load()
}

func (s *Store) EnsureLegacyModeIndex(ctx context.Context) error {
	if !s.needsLegacyModeIndex.Load() {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.ensureLegacyModeIndexLocked(ctx)
}

func (s *Store) ensureLegacyModeIndexLocked(ctx context.Context) error {
	if !s.needsLegacyModeIndex.Load() {
		return nil
	}
	if s.closed.Load() {
		return ErrStoreClosed
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if _, err := s.writer.ExecContext(ctx, legacyModeIndexDDL); err != nil {
		if isSQLiteCorrupt(err) {
			return corruptDBError(s.path, err.Error())
		}
		return err
	}
	var hasLegacyUnfinished int
	err := s.writer.QueryRowContext(ctx,
		`SELECT 1 FROM deliveries
		 WHERE mode = '' AND status IN (?, ?, ?)
		 LIMIT 1`,
		DeliveryStatusPending, DeliveryStatusRunning, DeliveryStatusRetryWait,
	).Scan(&hasLegacyUnfinished)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		if isSQLiteCorrupt(err) {
			return corruptDBError(s.path, err.Error())
		}
		return err
	}
	if err == nil {
		if _, err := s.writer.ExecContext(ctx,
			`UPDATE deliveries
			 SET status = ?, next_attempt_at_ns = 0, last_error = ?, updated_at_ns = ?
			 WHERE mode = '' AND status IN (?, ?, ?)`,
			DeliveryStatusDead, legacyUnknownModeError, s.now().UTC().UnixNano(),
			DeliveryStatusPending, DeliveryStatusRunning, DeliveryStatusRetryWait,
		); err != nil {
			if isSQLiteCorrupt(err) {
				return corruptDBError(s.path, err.Error())
			}
			return err
		}
	}
	s.needsLegacyModeIndex.Store(false)
	return nil
}

func (s *Store) WriterCacheStats(ctx context.Context) (hit, miss, write int, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed.Load() {
		return 0, 0, 0, ErrStoreClosed
	}
	if ctx == nil {
		ctx = context.Background()
	}
	conn, err := s.writer.Conn(ctx)
	if err != nil {
		return 0, 0, 0, err
	}
	defer conn.Close()
	err = conn.Raw(func(dc any) error {
		st, ok := dc.(sqlite.DBStatus)
		if !ok {
			return fmt.Errorf("driver conn %T does not implement sqlite.DBStatus", dc)
		}
		var stErr error
		if hit, _, stErr = st.Status(sqlite.DBStatusCacheHit, false); stErr != nil {
			return stErr
		}
		if miss, _, stErr = st.Status(sqlite.DBStatusCacheMiss, false); stErr != nil {
			return stErr
		}
		if write, _, stErr = st.Status(sqlite.DBStatusCacheWrite, false); stErr != nil {
			return stErr
		}
		return nil
	})
	return hit, miss, write, err
}

func (s *Store) Path() string {
	return s.path
}

func (s *Store) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed.Swap(true) {
		return nil
	}
	readerErr := s.reader.Close()
	_, checkpointErr := s.writer.ExecContext(context.Background(), "PRAGMA wal_checkpoint(TRUNCATE)")
	writerErr := s.writer.Close()
	return errors.Join(readerErr, checkpointErr, writerErr)
}

func (s *Store) EnsureCursorTail(ctx context.Context, serverKey, hookName, epoch string, headSeq uint64) (Cursor, bool, error) {
	serverKey = NormalizeServerKey(serverKey)
	if serverKey == "" || hookName == "" || epoch == "" {
		return Cursor{}, false, fmt.Errorf("%w: server_key, hook_name, and epoch are required", ErrInvalidQuery)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed.Load() {
		return Cursor{}, false, ErrStoreClosed
	}

	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return Cursor{}, false, err
	}
	defer tx.Rollback()

	existing, found, err := queryCursor(ctx, tx, serverKey, hookName)
	if err != nil {
		return Cursor{}, false, err
	}
	if found {
		return existing, false, nil
	}

	now := s.now().UTC()
	nowStr := now.Format(time.RFC3339Nano)
	nowNS := now.UnixNano()
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO hook_cursors (server_key, hook_name, epoch, last_seq, initial_seq, reset_count, last_reset_at, updated_at, updated_at_ns)
		 VALUES (?, ?, ?, ?, ?, 0, '', ?, ?)`,
		serverKey, hookName, epoch, int64(headSeq), int64(headSeq), nowStr, nowNS,
	); err != nil {
		return Cursor{}, false, err
	}
	if err := tx.Commit(); err != nil {
		return Cursor{}, false, err
	}
	return Cursor{
		ServerKey:  serverKey,
		HookName:   hookName,
		Epoch:      epoch,
		LastSeq:    headSeq,
		InitialSeq: headSeq,
		UpdatedAt:  now,
	}, true, nil
}

func (s *Store) RecordCursorReset(ctx context.Context, serverKey, hookName, newEpoch string, newSeq uint64) (Cursor, error) {
	serverKey = NormalizeServerKey(serverKey)
	if serverKey == "" || hookName == "" || newEpoch == "" {
		return Cursor{}, fmt.Errorf("%w: server_key, hook_name, and epoch are required", ErrInvalidQuery)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed.Load() {
		return Cursor{}, ErrStoreClosed
	}

	now := s.now().UTC()
	nowStr := now.Format(time.RFC3339Nano)
	nowNS := now.UnixNano()

	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return Cursor{}, err
	}
	defer tx.Rollback()

	if _, err := tx.ExecContext(ctx,
		`INSERT INTO hook_cursors (server_key, hook_name, epoch, last_seq, initial_seq, reset_count, last_reset_at, updated_at, updated_at_ns)
		 VALUES (?, ?, ?, ?, ?, 1, ?, ?, ?)
		 ON CONFLICT (server_key, hook_name) DO UPDATE SET
		   initial_seq = CASE WHEN hook_cursors.epoch = excluded.epoch THEN hook_cursors.initial_seq ELSE excluded.initial_seq END,
		   epoch = excluded.epoch,
		   last_seq = excluded.last_seq,
		   reset_count = hook_cursors.reset_count + 1,
		   last_reset_at = excluded.last_reset_at,
		   updated_at = excluded.updated_at,
		   updated_at_ns = excluded.updated_at_ns`,
		serverKey, hookName, newEpoch, int64(newSeq), int64(newSeq), nowStr, nowStr, nowNS,
	); err != nil {
		return Cursor{}, err
	}
	cur, _, err := queryCursor(ctx, tx, serverKey, hookName)
	if err != nil {
		return Cursor{}, err
	}
	if err := tx.Commit(); err != nil {
		return Cursor{}, err
	}
	return cur, nil
}

func (s *Store) AdvanceCursor(ctx context.Context, serverKey, hookName, epoch string, seq uint64) (Cursor, error) {
	serverKey = NormalizeServerKey(serverKey)
	if serverKey == "" || hookName == "" || epoch == "" {
		return Cursor{}, fmt.Errorf("%w: server_key, hook_name, and epoch are required", ErrInvalidQuery)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed.Load() {
		return Cursor{}, ErrStoreClosed
	}

	now := s.now().UTC()
	nowStr := now.Format(time.RFC3339Nano)
	nowNS := now.UnixNano()

	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return Cursor{}, err
	}
	defer tx.Rollback()

	if _, err := tx.ExecContext(ctx,
		`UPDATE hook_cursors
		 SET last_seq = MAX(last_seq, ?),
		     updated_at = ?,
		     updated_at_ns = ?
		 WHERE server_key = ? AND hook_name = ? AND epoch = ?`,
		int64(seq), nowStr, nowNS, serverKey, hookName, epoch,
	); err != nil {
		return Cursor{}, err
	}
	cur, _, err := queryCursor(ctx, tx, serverKey, hookName)
	if err != nil {
		return Cursor{}, err
	}
	if err := tx.Commit(); err != nil {
		return Cursor{}, err
	}
	return cur, nil
}

func (s *Store) GetCursor(ctx context.Context, serverKey, hookName string) (Cursor, bool, error) {
	if s.closed.Load() {
		return Cursor{}, false, ErrStoreClosed
	}
	serverKey = NormalizeServerKey(serverKey)
	tx, err := s.reader.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		if s.closed.Load() {
			return Cursor{}, false, ErrStoreClosed
		}
		return Cursor{}, false, err
	}
	defer tx.Rollback()
	return queryCursor(ctx, tx, serverKey, hookName)
}

func (s *Store) ListCursors(ctx context.Context, serverKey string) ([]Cursor, error) {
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
	return queryCursors(ctx, tx, serverKey)
}

func (s *Store) MinPinnedSeq(ctx context.Context, serverKey, epoch string, activeHooks []string, now time.Time, pinMaxAge time.Duration) (uint64, error) {
	if s.closed.Load() {
		return 0, ErrStoreClosed
	}
	if len(activeHooks) == 0 || strings.TrimSpace(epoch) == "" {
		return 0, nil
	}
	serverKey = NormalizeServerKey(serverKey)
	if now.IsZero() {
		now = s.now().UTC()
	} else {
		now = now.UTC()
	}
	if pinMaxAge <= 0 {
		pinMaxAge = DefaultPinMaxAge
	}
	cutoffNS := now.Add(-pinMaxAge).UnixNano()

	tx, err := s.reader.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		if s.closed.Load() {
			return 0, ErrStoreClosed
		}
		return 0, err
	}
	defer tx.Rollback()

	const chunkSize = 500
	var minSeq uint64
	hasAny := false
	for start := 0; start < len(activeHooks); start += chunkSize {
		end := min(start+chunkSize, len(activeHooks))
		chunk := activeHooks[start:end]
		placeholders := strings.Repeat("?,", len(chunk)-1) + "?"
		args := make([]any, 0, len(chunk)+3)
		args = append(args, serverKey, epoch, cutoffNS)
		for _, name := range chunk {
			args = append(args, name)
		}
		var val sql.NullInt64
		err := tx.QueryRowContext(
			ctx,
			"SELECT MIN(last_seq) FROM hook_cursors WHERE server_key = ? AND epoch = ? AND updated_at_ns >= ? AND hook_name IN ("+placeholders+")",
			args...,
		).Scan(&val)
		if err != nil {
			return 0, err
		}
		if val.Valid && val.Int64 >= 0 {
			u := uint64(val.Int64)
			if !hasAny || u < minSeq {
				minSeq = u
				hasAny = true
			}
		}
	}
	if !hasAny {
		return 0, nil
	}
	if minSeq == 0 {
		return 1, nil
	}
	return minSeq, nil
}

type dbFilePresence struct {
	main    bool
	wal     bool
	shm     bool
	journal bool
}

func (p dbFilePresence) anySidecar() bool {
	return p.wal || p.shm || p.journal
}

func ensureStoreParentDir(dbPath string) (absDir, absPath string, err error) {
	if strings.TrimSpace(dbPath) == "" {
		return "", "", errors.New("hooks: dispatch database path is required")
	}
	absPath, err = filepath.Abs(dbPath)
	if err != nil {
		return "", "", err
	}
	absDir = filepath.Dir(absPath)
	exists, err := fs.DirectoryExists(absDir, absDir)
	if err != nil {
		return "", "", err
	}
	if !exists {
		if err := os.MkdirAll(absDir, 0o700); err != nil {
			return "", "", err
		}
	}
	if err := fs.EnsurePrivateDirectory(filepath.Dir(absDir), absDir, false); err != nil {
		return "", "", err
	}
	return absDir, absPath, nil
}

func inspectDBFiles(absDir, absPath string) (dbFilePresence, error) {
	var files dbFilePresence
	for _, suffix := range dbSidecars {
		found, err := fs.RegularFileExists(absDir, absPath+suffix)
		if err != nil {
			return dbFilePresence{}, err
		}
		switch suffix {
		case "":
			files.main = found
		case "-wal":
			files.wal = found
		case "-shm":
			files.shm = found
		case "-journal":
			files.journal = found
		}
	}
	return files, nil
}

func regularDBFileInfo(absDir, absPath string) (os.FileInfo, error) {
	f, err := fs.OpenRegularFileIfExists(absDir, absPath)
	if err != nil {
		return nil, err
	}
	if f == nil {
		return nil, corruptDBError(absPath, "database file disappeared")
	}
	defer f.Close()
	return f.Stat()
}

func dispatchSQLiteURI(path, rawQuery string) string {
	name := filepath.ToSlash(path)
	if name == "" || name[0] != '/' {
		name = "/" + name
	}
	uri := url.URL{Scheme: "file", Path: name, RawQuery: rawQuery}
	return uri.String()
}

func openDispatchWriterDB(path string) (*sql.DB, error) {
	dsn := dispatchSQLiteURI(path, "mode=rw&_pragma=journal_mode(WAL)&_pragma=synchronous(FULL)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)")
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	return db, nil
}

func openDispatchReaderDB(path string, immutable bool) (*sql.DB, error) {
	query := "mode=ro&_pragma=query_only(1)&_pragma=busy_timeout(5000)"
	if immutable {
		query += "&immutable=1"
	}
	return sql.Open("sqlite", dispatchSQLiteURI(path, query))
}

func probeExistingDispatchDB(ctx context.Context, absDir, path string, files dbFilePresence) error {
	var lastErr error
	for attempt := range 8 {
		if err := ctx.Err(); err != nil {
			return err
		}
		if attempt > 0 {
			var err error
			files, err = inspectDBFiles(absDir, path)
			if err != nil {
				return err
			}
			if !files.main {
				if files.anySidecar() {
					return corruptDBError(path, "database file is missing while SQLite sidecar files exist")
				}
				return os.ErrNotExist
			}
		}
		err := withDispatchReadOnlySnapshot(ctx, absDir, path, files, func(q sqlQueryRunner) error {
			return verifyDispatchSchema(ctx, q, path)
		})
		if err == nil || !errors.Is(err, ErrSnapshotChanged) {
			return err
		}
		lastErr = err
		if attempt+1 < 8 {
			timer := time.NewTimer(time.Duration(attempt+1) * 10 * time.Millisecond)
			select {
			case <-timer.C:
			case <-ctx.Done():
				timer.Stop()
				return ctx.Err()
			}
		}
	}
	return lastErr
}

type sqlQueryRunner interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

func (s *Store) IntegrityCheck(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed.Load() {
		return ErrStoreClosed
	}
	if ctx == nil {
		ctx = context.Background()
	}
	return runDispatchPragmaCheck(ctx, s.writer, s.path, "PRAGMA integrity_check")
}

func checkDispatchQuickCheck(ctx context.Context, q sqlQueryRunner, path string) error {
	return runDispatchPragmaCheck(ctx, q, path, "PRAGMA quick_check")
}

func runDispatchPragmaCheck(ctx context.Context, q sqlQueryRunner, path, pragma string) error {
	rows, err := q.QueryContext(ctx, pragma)
	if err != nil {
		if isSQLiteCorrupt(err) {
			return corruptDBError(path, err.Error())
		}
		return err
	}
	defer rows.Close()
	var lines []string
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			if isSQLiteCorrupt(err) {
				return corruptDBError(path, err.Error())
			}
			return err
		}
		lines = append(lines, line)
	}
	if err := rows.Err(); err != nil {
		if isSQLiteCorrupt(err) {
			return corruptDBError(path, err.Error())
		}
		return err
	}
	if len(lines) != 1 || lines[0] != "ok" {
		return corruptDBError(path, fmt.Sprintf("%s returned %q", pragma, strings.Join(lines, "; ")))
	}
	return nil
}

func verifyDispatchSchema(ctx context.Context, q sqlQueryRunner, path string) error {
	var tableName string
	err := q.QueryRowContext(ctx, "SELECT name FROM sqlite_master WHERE type = 'table' AND name = 'dispatch_meta'").Scan(&tableName)
	if errors.Is(err, sql.ErrNoRows) {
		return corruptDBError(path, "dispatch_meta table is missing")
	}
	if err != nil {
		if isSQLiteCorrupt(err) {
			return corruptDBError(path, err.Error())
		}
		return err
	}

	var version int
	err = q.QueryRowContext(ctx, "SELECT schema_version FROM dispatch_meta WHERE id = 1").Scan(&version)
	if errors.Is(err, sql.ErrNoRows) {
		return corruptDBError(path, "dispatch_meta row is missing")
	}
	if err != nil {
		if isSQLiteCorrupt(err) {
			return corruptDBError(path, err.Error())
		}
		return err
	}
	if version != dispatchSchemaVersion {
		return fmt.Errorf("%w: %s has schema_version %d (supported: %d)", ErrUnsupportedSchema, path, version, dispatchSchemaVersion)
	}
	for _, required := range []string{"hook_cursors", "deliveries"} {
		var name string
		if err := q.QueryRowContext(ctx, "SELECT name FROM sqlite_master WHERE type = 'table' AND name = ?", required).Scan(&name); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return corruptDBError(path, fmt.Sprintf("required table %s is missing", required))
			}
			if isSQLiteCorrupt(err) {
				return corruptDBError(path, err.Error())
			}
			return err
		}
	}
	cols, err := inspectDeliveriesColumns(ctx, q)
	if err != nil {
		if isSQLiteCorrupt(err) {
			return corruptDBError(path, err.Error())
		}
		return err
	}
	for _, col := range []string{
		"id", "server_key", "hook_name", "dedupe_key", "event_id", "seq",
		"event_type", "project_id", "payload", "status", "attempts",
		"max_attempts", "next_attempt_at_ns", "last_status_code",
		"last_error", "created_at_ns", "updated_at_ns",
	} {
		if !cols[col] {
			return corruptDBError(path, fmt.Sprintf("deliveries column %s is missing", col))
		}
	}
	return nil
}

func inspectDeliveriesColumns(ctx context.Context, q sqlQueryRunner) (map[string]bool, error) {
	rows, err := q.QueryContext(ctx, "PRAGMA table_info(deliveries)")
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	cols := make(map[string]bool)
	for rows.Next() {
		var (
			cid        int
			name       string
			colType    string
			notNull    int
			defaultVal sql.NullString
			pk         int
		)
		if err := rows.Scan(&cid, &name, &colType, &notNull, &defaultVal, &pk); err != nil {
			return nil, err
		}
		cols[name] = true
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return cols, nil
}

const legacyUnknownModeError = "legacy delivery predates driver mode tracking; inspect and replay manually if still needed"

func ensureDeliveriesModeColumn(ctx context.Context, db *sql.DB, now time.Time) (bool, error) {
	cols, err := inspectDeliveriesColumns(ctx, db)
	if err != nil {
		return false, err
	}
	hasMode := cols["mode"]
	var hasLegacyModeIdx int
	if err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type = 'index' AND name = 'idx_deliveries_legacy_mode')`).Scan(&hasLegacyModeIdx); err != nil {
		return false, err
	}
	needsIndex := hasLegacyModeIdx == 0
	if hasMode {
		if needsIndex {
			return true, nil
		}
		var hasLegacyUnfinished int
		err := db.QueryRowContext(ctx,
			`SELECT 1 FROM deliveries
			 WHERE mode = '' AND status IN (?, ?, ?)
			 LIMIT 1`,
			DeliveryStatusPending, DeliveryStatusRunning, DeliveryStatusRetryWait,
		).Scan(&hasLegacyUnfinished)
		if errors.Is(err, sql.ErrNoRows) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
	}

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()

	if !hasMode {
		if _, err := tx.ExecContext(ctx, "ALTER TABLE deliveries ADD COLUMN mode TEXT NOT NULL DEFAULT ''"); err != nil {
			return false, err
		}
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE deliveries
		 SET status = ?, next_attempt_at_ns = 0, last_error = ?, updated_at_ns = ?
		 WHERE mode = '' AND status IN (?, ?, ?)`,
		DeliveryStatusDead, legacyUnknownModeError, now.UTC().UnixNano(),
		DeliveryStatusPending, DeliveryStatusRunning, DeliveryStatusRetryWait,
	); err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	return needsIndex, nil
}

func initDispatchSchema(ctx context.Context, db *sql.DB, now time.Time) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if _, err := tx.ExecContext(ctx, dispatchSchemaDDL); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx,
		"INSERT INTO dispatch_meta (id, schema_version, created_at) VALUES (1, ?, ?)",
		dispatchSchemaVersion, now.UTC().Format(time.RFC3339Nano),
	); err != nil {
		return err
	}
	return tx.Commit()
}

func pickCorruptDBBackupBase(absDir, base string) (string, error) {
	for attempt := 0; ; attempt++ {
		candidate := base
		if attempt > 0 {
			candidate = fmt.Sprintf("%s-%d", base, attempt)
		}
		collision := false
		for _, suffix := range dbSidecars {
			exists, err := fs.RegularFileExists(absDir, candidate+suffix)
			if err != nil {
				return "", err
			}
			if exists {
				collision = true
				break
			}
		}
		if !collision {
			return candidate, nil
		}
	}
}

func corruptDBError(path, detail string) error {
	return fmt.Errorf("%w (%s): %s", ErrCorrupt, path, detail)
}

func isSQLiteCorrupt(err error) bool {
	if err == nil {
		return false
	}
	type sqliteCoder interface{ Code() int }
	var coded sqliteCoder
	if errors.As(err, &coded) {
		switch coded.Code() & 0xff {
		case 11, 24, 26:
			return true
		}
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "not a database") ||
		strings.Contains(msg, "malformed") ||
		strings.Contains(msg, "corrupt")
}

func queryCursor(ctx context.Context, q sqlQueryRunner, serverKey, hookName string) (Cursor, bool, error) {
	var c Cursor
	var lastSeq, initialSeq, resetCount, updatedNS int64
	var lastResetStr, updatedStr string
	err := q.QueryRowContext(ctx,
		`SELECT server_key, hook_name, epoch, last_seq, initial_seq, reset_count, last_reset_at, updated_at, updated_at_ns
		 FROM hook_cursors WHERE server_key = ? AND hook_name = ?`,
		serverKey, hookName,
	).Scan(&c.ServerKey, &c.HookName, &c.Epoch, &lastSeq, &initialSeq, &resetCount, &lastResetStr, &updatedStr, &updatedNS)
	if errors.Is(err, sql.ErrNoRows) {
		return Cursor{}, false, nil
	}
	if err != nil {
		return Cursor{}, false, err
	}
	c.LastSeq = uint64(max(lastSeq, 0))
	c.InitialSeq = uint64(max(initialSeq, 0))
	c.ResetCount = uint64(max(resetCount, 0))
	if lastResetStr != "" {
		if parsed, err := time.Parse(time.RFC3339Nano, lastResetStr); err == nil {
			c.LastResetAt = parsed.UTC()
		}
	}
	if updatedNS > 0 {
		c.UpdatedAt = time.Unix(0, updatedNS).UTC()
	} else if updatedStr != "" {
		if parsed, err := time.Parse(time.RFC3339Nano, updatedStr); err == nil {
			c.UpdatedAt = parsed.UTC()
		}
	}
	return c, true, nil
}

func queryCursors(ctx context.Context, q sqlQueryRunner, serverKey string) ([]Cursor, error) {
	return queryCursorsWithInitialSeq(ctx, q, serverKey, true)
}
