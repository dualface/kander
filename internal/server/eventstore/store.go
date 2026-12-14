// Package eventstore implements the server-level authoritative SQLite event
// store at <data-dir>/events.sqlite. It is intentionally separate from the
// disposable per-project task index (index.sqlite).
package eventstore

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dualface/kander/v2/internal/fs"
	_ "modernc.org/sqlite"
)

const (
	filename      = "events.sqlite"
	schemaVersion = 1
	readerConns   = 4
	recoveryHint  = "kander server maintain --reset-events --maintenance"
)

var sidecars = [...]string{"", "-wal", "-shm", "-journal"}

// renameFile is overridden only in tests to fault-inject partial sidecar renames.
var renameFile = os.Rename

var (
	// ErrCorrupt reports that events.sqlite failed integrity or metadata checks.
	// Open never deletes or repairs a corrupt database automatically.
	ErrCorrupt = errors.New("event store database is corrupt")
	// ErrUnsupportedSchema reports that events.sqlite uses a schema version this
	// binary does not support.
	ErrUnsupportedSchema = errors.New("unsupported event store schema version")
	// ErrInvalidRecord reports that a record passed to AppendBatch or
	// RecordProjectReset failed validation.
	ErrInvalidRecord = errors.New("invalid event record")
	// ErrInvalidQuery reports that a query or prune request failed validation.
	ErrInvalidQuery = errors.New("invalid event query")
	// ErrClosed reports that an operation was attempted on a closed Store.
	ErrClosed = errors.New("event store is closed")
)

const schemaDDL = `
CREATE TABLE event_meta (
	id                 INTEGER PRIMARY KEY CHECK (id = 1),
	schema_version     INTEGER NOT NULL,
	epoch              TEXT    NOT NULL,
	pruned_through_seq INTEGER NOT NULL DEFAULT 0,
	created_at         TEXT    NOT NULL
);

CREATE TABLE project_resets (
	project_id TEXT    PRIMARY KEY,
	reset_seq  INTEGER NOT NULL
);

CREATE TABLE events (
	seq          INTEGER PRIMARY KEY AUTOINCREMENT,
	outbox_id    TEXT    UNIQUE,
	at           TEXT    NOT NULL,
	at_ns        INTEGER NOT NULL,
	project_id   TEXT    NOT NULL DEFAULT '',
	project_name TEXT    NOT NULL DEFAULT '',
	kind         TEXT    NOT NULL,
	type         TEXT    NOT NULL,
	subject_kind TEXT    NOT NULL DEFAULT '',
	subject_id   TEXT    NOT NULL DEFAULT '',
	task_id      TEXT    NOT NULL DEFAULT '',
	group_id     TEXT    NOT NULL DEFAULT '',
	state        TEXT    NOT NULL DEFAULT '',
	prev_state   TEXT    NOT NULL DEFAULT '',
	revision     TEXT    NOT NULL DEFAULT '0',
	generation   TEXT    NOT NULL DEFAULT '0',
	request_id   TEXT    NOT NULL DEFAULT '',
	order_id     TEXT    NOT NULL DEFAULT '',
	actor        TEXT    NOT NULL DEFAULT '',
	source       TEXT    NOT NULL DEFAULT '',
	hop          INTEGER NOT NULL DEFAULT 0,
	data         TEXT    NOT NULL DEFAULT ''
);

CREATE INDEX idx_events_project_seq       ON events (project_id, seq);
CREATE INDEX idx_events_type_seq          ON events (type, seq);
CREATE INDEX idx_events_project_task_seq  ON events (project_id, task_id, seq)  WHERE task_id != '';
CREATE INDEX idx_events_project_group_seq ON events (project_id, group_id, seq) WHERE group_id != '';
CREATE INDEX idx_events_at_ns             ON events (at_ns);
`

// Store manages the authoritative server event database. All write operations
// serialize under mu on a single writer connection; read operations execute on
// a separate read-only connection pool without blocking writers.
type Store struct {
	mu     sync.Mutex
	closed atomic.Bool
	writer *sql.DB
	reader *sql.DB
	epoch  string
	path   string
	now    func() time.Time
}

// Open validates and opens (or initializes) <data-dir>/events.sqlite.
// Symlinks, reparse points, corrupt databases, and unsupported schema versions
// fail fast without modifying or deleting existing files.
func Open(dataDir string, now func() time.Time) (*Store, error) {
	if now == nil {
		now = time.Now
	}
	absDir, err := ensureDataDir(dataDir)
	if err != nil {
		return nil, err
	}
	path := filepath.Join(absDir, filename)
	files, err := inspectDatabaseFiles(absDir, path)
	if err != nil {
		return nil, err
	}
	if !files.main && files.anySidecar() {
		return nil, corruptError(path, "database file is missing while SQLite sidecar files exist")
	}

	var epoch string
	needsInit := !files.main
	if files.main {
		size, err := regularFileSize(absDir, path)
		if err != nil {
			return nil, err
		}
		if size == 0 && !files.wal && !files.journal {
			needsInit = true
		} else {
			var probedEpoch string
			probedEpoch, err = probeExistingDB(context.Background(), absDir, path, files.wal || files.journal)
			if err != nil {
				return nil, err
			}
			epoch = probedEpoch
		}
	} else {
		if err := fs.WriteTextAtomicPrivate(absDir, path, "", false); err != nil {
			return nil, err
		}
	}

	writer, err := openWriterDB(path)
	if err != nil {
		return nil, err
	}
	if err := checkQuickCheck(context.Background(), writer, path); err != nil {
		return nil, errors.Join(err, writer.Close())
	}
	if needsInit {
		epoch, err = initFreshSchema(context.Background(), writer, now().UTC())
		if err != nil {
			return nil, errors.Join(err, writer.Close())
		}
	} else {
		verifiedEpoch, _, err := verifySchemaMeta(context.Background(), writer, path)
		if err != nil {
			return nil, errors.Join(err, writer.Close())
		}
		epoch = verifiedEpoch
	}

	reader, err := openReaderDB(path, false)
	if err != nil {
		return nil, errors.Join(err, writer.Close())
	}
	reader.SetMaxOpenConns(readerConns)

	return &Store{
		writer: writer,
		reader: reader,
		epoch:  epoch,
		path:   path,
		now:    now,
	}, nil
}

// Close closes the reader pool, checkpoints and truncates the WAL on the
// writer, and closes the writer connection. Close is idempotent.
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

// Epoch returns the immutable random epoch identifier of this event database.
func (s *Store) Epoch() string {
	return s.epoch
}

// HeadCursor returns the current <epoch>:<head_seq> cursor and head sequence.
func (s *Store) HeadCursor(ctx context.Context) (string, uint64, error) {
	if s.closed.Load() {
		return "", 0, ErrClosed
	}
	tx, err := s.reader.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		if s.closed.Load() {
			return "", 0, ErrClosed
		}
		return "", 0, err
	}
	defer tx.Rollback()

	epoch, _, headSeq, err := readHeadSnapshot(ctx, tx, s.path)
	if err != nil {
		return "", 0, err
	}
	return FormatCursor(epoch, headSeq), headSeq, nil
}

// FormatCursor formats an event stream cursor as <epoch>:<seq>.
func FormatCursor(epoch string, seq uint64) string {
	return epoch + ":" + strconv.FormatUint(seq, 10)
}

// ParseCursor parses a canonical <epoch>:<seq> cursor.
func ParseCursor(cursor string) (epoch string, seq uint64, ok bool) {
	epoch, raw, found := strings.Cut(cursor, ":")
	if !found || epoch == "" || raw == "" {
		return "", 0, false
	}
	parsed, err := strconv.ParseUint(raw, 10, 64)
	if err != nil || strconv.FormatUint(parsed, 10) != raw {
		return "", 0, false
	}
	return epoch, parsed, true
}

// ResetCorrupt moves an existing events.sqlite and its sidecars to
// events.sqlite.corrupt-<YYYYMMDDTHHMMSSZ> (with collision suffix if needed)
// and initializes a fresh Schema v1 database with a new epoch. When no
// database file exists, backupPath is empty and a fresh database is initialized.
func ResetCorrupt(dataDir string, now time.Time) (backupPath string, freshEpoch string, err error) {
	if now.IsZero() {
		now = time.Now().UTC()
	} else {
		now = now.UTC()
	}
	absDir, err := ensureDataDir(dataDir)
	if err != nil {
		return "", "", err
	}
	path := filepath.Join(absDir, filename)

	present := make([]string, 0, len(sidecars))
	for _, suffix := range sidecars {
		candidate := path + suffix
		exists, err := fs.RegularFileExists(absDir, candidate)
		if err != nil {
			return "", "", err
		}
		if exists {
			present = append(present, suffix)
		}
	}

	if len(present) > 0 {
		ts := now.Format("20060102T150405Z")
		base, err := pickCorruptBackupBase(absDir, path+".corrupt-"+ts)
		if err != nil {
			return "", "", err
		}
		moved := make([]string, 0, len(present))
		for i, suffix := range present {
			if err := renameFile(path+suffix, base+suffix); err != nil {
				var rollbackErrs []error
				var stuck []string
				var rolledBack []string
				for j := len(moved) - 1; j >= 0; j-- {
					s := moved[j]
					if rbErr := renameFile(base+s, path+s); rbErr != nil {
						rollbackErrs = append(rollbackErrs, fmt.Errorf("rollback %s -> %s: %w", base+s, path+s, rbErr))
						stuck = append(stuck, base+s)
					} else {
						rolledBack = append(rolledBack, path+s)
					}
				}
				if len(rollbackErrs) > 0 {
					remaining := append(rolledBack, make([]string, 0, len(present)-i)...)
					for _, rem := range present[i:] {
						remaining = append(remaining, path+rem)
					}
					return base, "", fmt.Errorf("rename %s -> %s: %w (rollback failed; backed up: %s; remaining: %s): %w",
						path+suffix, base+suffix, err,
						strings.Join(stuck, ", "),
						strings.Join(remaining, ", "),
						errors.Join(rollbackErrs...))
				}
				return "", "", err
			}
			moved = append(moved, suffix)
		}
		backupPath = base
	}

	store, err := Open(absDir, func() time.Time { return now })
	if err != nil {
		return backupPath, "", err
	}
	freshEpoch = store.Epoch()
	if err := store.Close(); err != nil {
		return backupPath, freshEpoch, err
	}
	return backupPath, freshEpoch, nil
}

func pickCorruptBackupBase(absDir, base string) (string, error) {
	for attempt := 0; ; attempt++ {
		candidate := base
		if attempt > 0 {
			candidate = fmt.Sprintf("%s-%d", base, attempt)
		}
		collision := false
		for _, suffix := range sidecars {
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

func ensureDataDir(dataDir string) (string, error) {
	if strings.TrimSpace(dataDir) == "" {
		return "", errors.New("eventstore: data directory is required")
	}
	absDir, err := filepath.Abs(dataDir)
	if err != nil {
		return "", err
	}
	exists, err := fs.DirectoryExists(absDir, absDir)
	if err != nil {
		return "", err
	}
	if !exists {
		if err := os.MkdirAll(absDir, 0o700); err != nil {
			return "", err
		}
	}
	if err := fs.EnsurePrivateDirectory(filepath.Dir(absDir), absDir, false); err != nil {
		return "", err
	}
	return absDir, nil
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

func inspectDatabaseFiles(absDir, path string) (dbFilePresence, error) {
	var files dbFilePresence
	for _, suffix := range sidecars {
		found, err := fs.RegularFileExists(absDir, path+suffix)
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

func regularFileSize(absDir, path string) (int64, error) {
	f, err := fs.OpenRegularFileIfExists(absDir, path)
	if err != nil {
		return 0, err
	}
	if f == nil {
		return 0, nil
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return 0, err
	}
	return info.Size(), nil
}

func sqliteFileURI(path, rawQuery string) string {
	name := filepath.ToSlash(path)
	if name == "" || name[0] != '/' {
		name = "/" + name // Windows drive path in a SQLite file URI.
	}
	uri := url.URL{Scheme: "file", Path: name, RawQuery: rawQuery}
	return uri.String()
}

func openWriterDB(path string) (*sql.DB, error) {
	dsn := sqliteFileURI(path, "mode=rw&_pragma=journal_mode(WAL)&_pragma=synchronous(FULL)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)")
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	return db, nil
}

func openReaderDB(path string, immutable bool) (*sql.DB, error) {
	query := "mode=ro&_pragma=query_only(1)&_pragma=busy_timeout(5000)"
	if immutable {
		query += "&immutable=1"
	}
	db, err := sql.Open("sqlite", sqliteFileURI(path, query))
	if err != nil {
		return nil, err
	}
	return db, nil
}

// withReadOnlySnapshot runs fn against a view of events.sqlite that never
// writes to, checkpoints, or creates sidecars in absDir. When no -wal or
// -journal sidecar exists, it opens path directly with mode=ro&immutable=1.
// When -wal or -journal exists, it streams read-only copies of the main
// database and journal/WAL files into a private temporary directory (omitting
// -shm so SQLite reconstructs the WAL index privately) and removes the copy
// when done.
func withReadOnlySnapshot(ctx context.Context, absDir, path string, needsSnapshotCopy bool, fn func(db *sql.DB) error) error {
	if !needsSnapshotCopy {
		db, err := openReaderDB(path, true)
		if err != nil {
			return err
		}
		db.SetMaxOpenConns(1)
		defer db.Close()
		return fn(db)
	}

	tempDir, err := fs.CreatePrivateTempDir(resolveTempRoot(), "kander-eventstore-probe-")
	if err != nil {
		return err
	}
	defer tempDir.Close()

	copyPath := filepath.Join(tempDir.Path, filename)
	if err := copyRegularSnapshotFile(absDir, path, tempDir.Path, copyPath, true); err != nil {
		return err
	}
	for _, suffix := range []string{"-wal", "-journal"} {
		if err := copyRegularSnapshotFile(absDir, path+suffix, tempDir.Path, copyPath+suffix, false); err != nil {
			return err
		}
	}

	db, err := sql.Open("sqlite", sqliteFileURI(copyPath, "mode=rw&_pragma=busy_timeout(5000)"))
	if err != nil {
		return err
	}
	db.SetMaxOpenConns(1)
	defer db.Close()
	fnErr := fn(db)
	closeErr := db.Close()
	if fnErr != nil {
		return fnErr
	}
	return closeErr
}

func resolveTempRoot() string {
	dir := os.TempDir()
	if resolved, err := filepath.EvalSymlinks(dir); err == nil {
		return resolved
	}
	return filepath.Clean(dir)
}

func copyRegularSnapshotFile(srcRoot, srcPath, dstRoot, dstPath string, required bool) error {
	src, err := fs.OpenSharedRegularFileIfExists(srcRoot, srcPath)
	if err != nil {
		return err
	}
	if src == nil {
		if required {
			return os.ErrNotExist
		}
		return nil
	}
	defer src.Close()

	dst, err := fs.CreatePrivateRegularFile(dstRoot, dstPath)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(dst, src)
	closeErr := dst.Close()
	return errors.Join(copyErr, closeErr)
}

// probeExistingDB validates integrity and schema version without writing to
// the source database or its sidecars, even when an uncheckpointed WAL exists.
func probeExistingDB(ctx context.Context, absDir, path string, needsSnapshotCopy bool) (string, error) {
	var epoch string
	err := withReadOnlySnapshot(ctx, absDir, path, needsSnapshotCopy, func(db *sql.DB) error {
		if err := checkQuickCheck(ctx, db, path); err != nil {
			return err
		}
		var err error
		epoch, _, err = verifySchemaMeta(ctx, db, path)
		return err
	})
	if err != nil {
		return "", err
	}
	return epoch, nil
}

func checkQuickCheck(ctx context.Context, db *sql.DB, path string) error {
	rows, err := db.QueryContext(ctx, "PRAGMA quick_check")
	if err != nil {
		if isSQLiteCorruptError(err) {
			return corruptError(path, err.Error())
		}
		return err
	}
	defer rows.Close()
	var results []string
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			if isSQLiteCorruptError(err) {
				return corruptError(path, err.Error())
			}
			return err
		}
		results = append(results, line)
	}
	if err := rows.Err(); err != nil {
		if isSQLiteCorruptError(err) {
			return corruptError(path, err.Error())
		}
		return err
	}
	if len(results) != 1 || results[0] != "ok" {
		return corruptError(path, fmt.Sprintf("PRAGMA quick_check returned %q", strings.Join(results, "; ")))
	}
	return nil
}

func verifySchemaMeta(ctx context.Context, q queryRower, path string) (epoch string, prunedThrough uint64, err error) {
	var metaTable string
	err = q.QueryRowContext(ctx, "SELECT name FROM sqlite_master WHERE type = 'table' AND name = 'event_meta'").Scan(&metaTable)
	if errors.Is(err, sql.ErrNoRows) {
		return "", 0, corruptError(path, "event_meta table is missing")
	}
	if err != nil {
		if isSQLiteCorruptError(err) {
			return "", 0, corruptError(path, err.Error())
		}
		return "", 0, err
	}

	var version int
	var pruned int64
	err = q.QueryRowContext(ctx, "SELECT schema_version, epoch, pruned_through_seq FROM event_meta WHERE id = 1").Scan(&version, &epoch, &pruned)
	if errors.Is(err, sql.ErrNoRows) {
		return "", 0, corruptError(path, "event_meta row is missing")
	}
	if err != nil {
		if isSQLiteCorruptError(err) {
			return "", 0, corruptError(path, err.Error())
		}
		return "", 0, err
	}
	if version != schemaVersion {
		return "", 0, fmt.Errorf("%w: %s has schema_version %d (supported: %d)", ErrUnsupportedSchema, path, version, schemaVersion)
	}
	if strings.TrimSpace(epoch) == "" {
		return "", 0, corruptError(path, "event_meta epoch is empty")
	}
	if pruned < 0 {
		return "", 0, corruptError(path, fmt.Sprintf("event_meta pruned_through_seq is negative (%d)", pruned))
	}

	for _, table := range []string{"project_resets", "events"} {
		var name string
		if err := q.QueryRowContext(ctx, "SELECT name FROM sqlite_master WHERE type = 'table' AND name = ?", table).Scan(&name); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return "", 0, corruptError(path, fmt.Sprintf("required table %s is missing", table))
			}
			if isSQLiteCorruptError(err) {
				return "", 0, corruptError(path, err.Error())
			}
			return "", 0, err
		}
	}
	return epoch, uint64(pruned), nil
}

func initFreshSchema(ctx context.Context, db *sql.DB, now time.Time) (string, error) {
	epoch, err := generateEpoch()
	if err != nil {
		return "", err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()

	if _, err := tx.ExecContext(ctx, schemaDDL); err != nil {
		return "", err
	}
	if _, err := tx.ExecContext(
		ctx,
		"INSERT INTO event_meta (id, schema_version, epoch, pruned_through_seq, created_at) VALUES (1, ?, ?, 0, ?)",
		schemaVersion,
		epoch,
		now.UTC().Format(time.RFC3339Nano),
	); err != nil {
		return "", err
	}
	if err := tx.Commit(); err != nil {
		return "", err
	}
	return epoch, nil
}

func generateEpoch() (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(raw[:]), nil
}

func corruptError(path, detail string) error {
	return fmt.Errorf("%w (%s): %s; recover with `%s`", ErrCorrupt, path, detail, recoveryHint)
}

func isSQLiteCorruptError(err error) bool {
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

type queryRower interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func readHeadSnapshot(ctx context.Context, q queryRower, path string) (epoch string, prunedThrough, headSeq uint64, err error) {
	var pruned int64
	if err := q.QueryRowContext(ctx, "SELECT epoch, pruned_through_seq FROM event_meta WHERE id = 1").Scan(&epoch, &pruned); err != nil {
		if errors.Is(err, sql.ErrNoRows) || isSQLiteCorruptError(err) {
			return "", 0, 0, corruptError(path, err.Error())
		}
		return "", 0, 0, err
	}
	if pruned < 0 {
		return "", 0, 0, corruptError(path, fmt.Sprintf("negative pruned_through_seq %d", pruned))
	}
	var maxEvent int64
	if err := q.QueryRowContext(ctx, "SELECT COALESCE(MAX(seq), 0) FROM events").Scan(&maxEvent); err != nil {
		if isSQLiteCorruptError(err) {
			return "", 0, 0, corruptError(path, err.Error())
		}
		return "", 0, 0, err
	}
	if maxEvent < 0 {
		return "", 0, 0, corruptError(path, fmt.Sprintf("negative max event seq %d", maxEvent))
	}
	prunedThrough = uint64(pruned)
	headSeq = max(uint64(maxEvent), prunedThrough)
	return epoch, prunedThrough, headSeq, nil
}
