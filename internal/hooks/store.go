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
	_ "modernc.org/sqlite"
)

const (
	// DispatchDBName is the default filename of the persistent hook delivery ledger.
	DispatchDBName = "dispatch.sqlite"

	dispatchSchemaVersion = 1
	storeReaderConns      = 4

	// Delivery lifecycle states persisted in dispatch.sqlite.
	DeliveryStatusPending   = "pending"
	DeliveryStatusRunning   = "running"
	DeliveryStatusRetryWait = "retry_wait"
	DeliveryStatusSucceeded = "succeeded"
	DeliveryStatusDead      = "dead"

	// DefaultPinMaxAge bounds how long a stale cursor may pin eventstore retention.
	DefaultPinMaxAge = 7 * 24 * time.Hour

	// Default retention limits for dispatch.sqlite pruning.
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
	// ErrCorrupt reports that dispatch.sqlite failed integrity or metadata checks.
	ErrCorrupt = errors.New("hook dispatch database is corrupt")
	// ErrUnsupportedSchema reports that dispatch.sqlite uses an unsupported schema_version.
	ErrUnsupportedSchema = errors.New("unsupported hook dispatch schema version")
	// ErrStoreClosed reports that an operation was attempted on a closed Store.
	ErrStoreClosed = errors.New("hook dispatch store is closed")
	// ErrInvalidQuery reports an invalid filter, requeue, or prune argument.
	ErrInvalidQuery = errors.New("invalid hook dispatch query")
	// ErrSnapshotChanged reports that dispatch.sqlite or a sidecar changed while
	// InspectReadOnly was reading a snapshot.
	ErrSnapshotChanged = errors.New("hook dispatch database changed during read-only inspection")
)

var dbSidecars = [...]string{"", "-wal", "-shm", "-journal"}

// renameDBFile is replaced only in tests to fault-inject sidecar renames.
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
`

// Cursor tracks a hook's durable event-stream progress for one server.
type Cursor struct {
	ServerKey   string
	HookName    string
	Epoch       string
	LastSeq     uint64
	ResetCount  uint64
	LastResetAt time.Time
	UpdatedAt   time.Time
}

// Delivery is one persistent delivery record in dispatch.sqlite.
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

// ToAPI converts d into the secret-free wire DTO.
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

// HookCounts summarizes delivery counts by status for one hook.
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

// Store manages the persistent dispatch.sqlite delivery ledger. Writes
// serialize under mu on a single writer connection; read queries run on a
// separate read-only connection pool.
type Store struct {
	mu             sync.Mutex
	closed         atomic.Bool
	writer         *sql.DB
	reader         *sql.DB
	path           string
	now            func() time.Time
	lastReplayNS   int64
	lastClaimPair  claimPairKey
	hasClaimPair   bool
	beforeMarkHook func(op string, id int64) error // test-only fault injection seam
}

// OpenStore validates and opens (or creates with 0600 permissions) the
// persistent dispatch.sqlite database at dbPath. Symlinks, reparse points,
// corrupt databases, and unsupported schema versions fail fast without
// modifying or deleting existing files.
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
		} else if !files.wal && !files.journal {
			if err := probeExistingDispatchDB(context.Background(), absPath); err != nil {
				return nil, err
			}
		} else if size > 0 {
			if err := verifySQLiteHeader(absDir, absPath); err != nil {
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
	if err := checkDispatchQuickCheck(context.Background(), writer, absPath); err != nil {
		return nil, errors.Join(err, writer.Close())
	}
	if needsInit {
		if err := initDispatchSchema(context.Background(), writer, now().UTC()); err != nil {
			return nil, errors.Join(err, writer.Close())
		}
	} else {
		if err := verifyDispatchSchema(context.Background(), writer, absPath); err != nil {
			return nil, errors.Join(err, writer.Close())
		}
		if err := ensureDeliveriesModeColumn(context.Background(), writer, now().UTC()); err != nil {
			return nil, errors.Join(err, writer.Close())
		}
	}

	reader, err := openDispatchReaderDB(absPath, false)
	if err != nil {
		return nil, errors.Join(err, writer.Close())
	}
	reader.SetMaxOpenConns(storeReaderConns)

	return &Store{
		writer: writer,
		reader: reader,
		path:   absPath,
		now:    now,
	}, nil
}

// Path returns the canonical path of the underlying dispatch.sqlite file.
func (s *Store) Path() string {
	return s.path
}

// Close closes the reader pool, checkpoints and truncates the WAL on the
// writer, and closes the writer. Close is idempotent.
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

// EnsureCursorTail initializes a new hook cursor at (epoch, headSeq) if no
// cursor exists for (serverKey, hookName) yet. Existing cursors are preserved.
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
		`INSERT INTO hook_cursors (server_key, hook_name, epoch, last_seq, reset_count, last_reset_at, updated_at, updated_at_ns)
		 VALUES (?, ?, ?, ?, 0, '', ?, ?)`,
		serverKey, hookName, epoch, int64(headSeq), nowStr, nowNS,
	); err != nil {
		return Cursor{}, false, err
	}
	if err := tx.Commit(); err != nil {
		return Cursor{}, false, err
	}
	return Cursor{
		ServerKey: serverKey,
		HookName:  hookName,
		Epoch:     epoch,
		LastSeq:   headSeq,
		UpdatedAt: now,
	}, true, nil
}

// RecordCursorReset advances/resets the cursor for (serverKey, hookName) to
// (newEpoch, newSeq) and increments reset_count with the current timestamp.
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
		`INSERT INTO hook_cursors (server_key, hook_name, epoch, last_seq, reset_count, last_reset_at, updated_at, updated_at_ns)
		 VALUES (?, ?, ?, ?, 1, ?, ?, ?)
		 ON CONFLICT (server_key, hook_name) DO UPDATE SET
		   epoch = excluded.epoch,
		   last_seq = excluded.last_seq,
		   reset_count = hook_cursors.reset_count + 1,
		   last_reset_at = excluded.last_reset_at,
		   updated_at = excluded.updated_at,
		   updated_at_ns = excluded.updated_at_ns`,
		serverKey, hookName, newEpoch, int64(newSeq), nowStr, nowStr, nowNS,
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

// GetCursor reads one hook cursor.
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

// ListCursors returns all cursors, optionally filtered by serverKey.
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

// MinPinnedSeq returns the smallest last_seq among currently enabled active
// hooks for (serverKey, epoch) whose cursor updated_at is within pinMaxAge of
// now (default 7d). It returns 0 when no active cursor qualifies.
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
	return minSeq, nil
}

// --- Internal SQLite open, schema verification, and cursor query helpers ---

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

func probeExistingDispatchDB(ctx context.Context, path string) error {
	db, err := openDispatchReaderDB(path, true)
	if err != nil {
		return err
	}
	db.SetMaxOpenConns(1)
	defer db.Close()

	if err := checkDispatchQuickCheck(ctx, db, path); err != nil {
		return err
	}
	return verifyDispatchSchema(ctx, db, path)
}

func verifySQLiteHeader(absDir, absPath string) error {
	const sqliteMagic = "SQLite format 3\x00"
	f, err := fs.OpenRegularFileIfExists(absDir, absPath)
	if err != nil {
		return err
	}
	if f == nil {
		return corruptDBError(absPath, "database file disappeared")
	}
	defer f.Close()
	var hdr [16]byte
	n, err := f.ReadAt(hdr[:], 0)
	if err != nil || n < len(sqliteMagic) || string(hdr[:]) != sqliteMagic {
		return corruptDBError(absPath, "file is not a SQLite database")
	}
	return nil
}

type sqlQueryRunner interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

func checkDispatchQuickCheck(ctx context.Context, q sqlQueryRunner, path string) error {
	rows, err := q.QueryContext(ctx, "PRAGMA quick_check")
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
		return corruptDBError(path, fmt.Sprintf("PRAGMA quick_check returned %q", strings.Join(lines, "; ")))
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

func ensureDeliveriesModeColumn(ctx context.Context, db *sql.DB, now time.Time) error {
	cols, err := inspectDeliveriesColumns(ctx, db)
	if err != nil {
		return err
	}
	hasMode := cols["mode"]
	if hasMode {
		var hasLegacyUnfinished int
		err := db.QueryRowContext(ctx,
			`SELECT 1 FROM deliveries
			 WHERE status IN (?, ?, ?) AND mode = ''
			 LIMIT 1`,
			DeliveryStatusPending, DeliveryStatusRunning, DeliveryStatusRetryWait,
		).Scan(&hasLegacyUnfinished)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
	}

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if !hasMode {
		if _, err := tx.ExecContext(ctx, "ALTER TABLE deliveries ADD COLUMN mode TEXT NOT NULL DEFAULT ''"); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE deliveries
		 SET status = ?, next_attempt_at_ns = 0, last_error = ?, updated_at_ns = ?
		 WHERE status IN (?, ?, ?) AND mode = ''`,
		DeliveryStatusDead, legacyUnknownModeError, now.UTC().UnixNano(),
		DeliveryStatusPending, DeliveryStatusRunning, DeliveryStatusRetryWait,
	); err != nil {
		return err
	}
	return tx.Commit()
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
		case 11, 24, 26: // SQLITE_CORRUPT, SQLITE_FORMAT, SQLITE_NOTADB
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
	var lastSeq, resetCount, updatedNS int64
	var lastResetStr, updatedStr string
	err := q.QueryRowContext(ctx,
		`SELECT server_key, hook_name, epoch, last_seq, reset_count, last_reset_at, updated_at, updated_at_ns
		 FROM hook_cursors WHERE server_key = ? AND hook_name = ?`,
		serverKey, hookName,
	).Scan(&c.ServerKey, &c.HookName, &c.Epoch, &lastSeq, &resetCount, &lastResetStr, &updatedStr, &updatedNS)
	if errors.Is(err, sql.ErrNoRows) {
		return Cursor{}, false, nil
	}
	if err != nil {
		return Cursor{}, false, err
	}
	c.LastSeq = uint64(max(lastSeq, 0))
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
	var (
		rows *sql.Rows
		err  error
	)
	if strings.TrimSpace(serverKey) != "" {
		rows, err = q.QueryContext(ctx,
			`SELECT server_key, hook_name, epoch, last_seq, reset_count, last_reset_at, updated_at, updated_at_ns
			 FROM hook_cursors WHERE server_key = ? ORDER BY server_key ASC, hook_name ASC`,
			NormalizeServerKey(serverKey),
		)
	} else {
		rows, err = q.QueryContext(ctx,
			`SELECT server_key, hook_name, epoch, last_seq, reset_count, last_reset_at, updated_at, updated_at_ns
			 FROM hook_cursors ORDER BY server_key ASC, hook_name ASC`,
		)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []Cursor
	for rows.Next() {
		var c Cursor
		var lastSeq, resetCount, updatedNS int64
		var lastResetStr, updatedStr string
		if err := rows.Scan(&c.ServerKey, &c.HookName, &c.Epoch, &lastSeq, &resetCount, &lastResetStr, &updatedStr, &updatedNS); err != nil {
			return nil, err
		}
		c.LastSeq = uint64(max(lastSeq, 0))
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
		out = append(out, c)
	}
	return out, rows.Err()
}
