package board

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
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

const sqliteReaderConns = 4

var sqliteSidecars = [...]string{"", "-wal", "-shm", "-journal"}

var memoryStoreSeq atomic.Uint64

var (
	ErrStoreCorrupt           = errors.New("project store database is corrupt")
	ErrUnsupportedStoreSchema = errors.New("unsupported project store schema version")
	ErrStoreClosed            = errors.New("project store is closed")
	ErrSnapshotChanged        = errors.New("project store snapshot changed concurrently")
)

type Store struct {
	mu     sync.Mutex
	closed atomic.Bool
	writer *sql.DB
	reader *sql.DB
	path   string
	memory bool
	now    func() time.Time
}

func OpenStore(dbPath string) (*Store, error) {
	if strings.TrimSpace(dbPath) == "" {
		return nil, errors.New("board: database path is required")
	}
	absPath, err := filepath.Abs(dbPath)
	if err != nil {
		return nil, err
	}
	absDir := filepath.Dir(absPath)
	if err := ensureStoreParentDir(absDir); err != nil {
		return nil, err
	}
	files, err := inspectStoreFiles(absDir, absPath)
	if err != nil {
		return nil, err
	}
	if !files.main && files.anySidecar() {
		return nil, storeCorruptError(absPath, "database file is missing while SQLite sidecar files exist")
	}

	needsInit := !files.main
	if files.main {
		size, err := storeRegularFileSize(absDir, absPath)
		if err != nil {
			return nil, err
		}
		if size == 0 && !files.wal && !files.journal {
			needsInit = true
		} else {
			if err := probeExistingProjectStore(context.Background(), absDir, absPath, files); err != nil {
				return nil, err
			}
		}
	} else {
		if err := fs.WriteTextAtomicPrivate(absDir, absPath, "", false); err != nil {
			return nil, err
		}
	}

	writer, err := openStoreWriterDB(absPath)
	if err != nil {
		return nil, err
	}
	if err := checkStoreQuickCheck(context.Background(), writer, absPath); err != nil {
		return nil, errors.Join(err, writer.Close())
	}
	if needsInit {
		if err := initProjectStoreSchema(context.Background(), writer); err != nil {
			return nil, errors.Join(err, writer.Close())
		}
	} else {
		if err := verifyProjectStoreSchema(context.Background(), writer, absPath); err != nil {
			return nil, errors.Join(err, writer.Close())
		}
	}
	if err := checkStoreFTSIntegrity(context.Background(), writer, absPath); err != nil {
		return nil, errors.Join(err, writer.Close())
	}

	reader, err := openStoreReaderDB(absPath, false)
	if err != nil {
		return nil, errors.Join(err, writer.Close())
	}
	reader.SetMaxOpenConns(sqliteReaderConns)

	return &Store{
		writer: writer,
		reader: reader,
		path:   absPath,
		now:    time.Now,
	}, nil
}

func OpenMemory() (*Store, error) {
	seq := memoryStoreSeq.Add(1)
	name := "kander_board_mem_" + strconv.FormatUint(seq, 10)
	writerDSN := "file:" + name + "?mode=memory&cache=shared&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)"
	writer, err := sql.Open("sqlite", writerDSN)
	if err != nil {
		return nil, err
	}
	writer.SetMaxOpenConns(1)
	writer.SetMaxIdleConns(1)

	if err := initProjectStoreSchema(context.Background(), writer); err != nil {
		return nil, errors.Join(err, writer.Close())
	}
	if err := checkStoreQuickCheck(context.Background(), writer, name); err != nil {
		return nil, errors.Join(err, writer.Close())
	}
	if err := checkStoreFTSIntegrity(context.Background(), writer, name); err != nil {
		return nil, errors.Join(err, writer.Close())
	}

	readerDSN := "file:" + name + "?mode=memory&cache=shared&_pragma=query_only(1)&_pragma=busy_timeout(5000)"
	reader, err := sql.Open("sqlite", readerDSN)
	if err != nil {
		return nil, errors.Join(err, writer.Close())
	}
	reader.SetMaxOpenConns(sqliteReaderConns)

	return &Store{
		writer: writer,
		reader: reader,
		path:   ":memory:" + name,
		memory: true,
		now:    time.Now,
	}, nil
}

func (s *Store) IntegrityCheck(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if s.closed.Load() {
		return ErrStoreClosed
	}
	rows, err := s.writer.QueryContext(ctx, `PRAGMA integrity_check`)
	if err != nil {
		return err
	}
	defer rows.Close()
	var problems []string
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			return err
		}
		if line != "ok" {
			problems = append(problems, line)
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if len(problems) > 0 {
		return fmt.Errorf("sqlite integrity_check failed: %s", strings.Join(problems, "; "))
	}
	return nil
}

func (s *Store) Path() string {
	return s.path
}

func (s *Store) WithClock(now func() time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if now == nil {
		s.now = time.Now
		return
	}
	s.now = now
}

func (s *Store) nowUTC() time.Time {
	if s.now != nil {
		return s.now().UTC()
	}
	return time.Now().UTC()
}

func (s *Store) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed.Swap(true) {
		return nil
	}
	readerErr := s.reader.Close()
	var checkpointErr error
	if !s.memory {
		_, checkpointErr = s.writer.ExecContext(context.Background(), "PRAGMA wal_checkpoint(TRUNCATE)")
	}
	writerErr := s.writer.Close()
	return errors.Join(readerErr, checkpointErr, writerErr)
}

func (s *Store) Checkpoint(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed.Load() {
		return ErrStoreClosed
	}
	if s.memory {
		return nil
	}
	_, err := s.writer.ExecContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)")
	return err
}

func (s *Store) Write(ctx context.Context, fn func(*Tx) error) error {
	if ctx == nil {
		ctx = context.Background()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed.Load() {
		return ErrStoreClosed
	}
	conn, err := s.writer.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()

	if _, err := conn.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		return err
	}
	committed := false
	defer func() {
		if !committed {
			_, _ = conn.ExecContext(context.Background(), "ROLLBACK")
		}
	}()

	opID, err := operationID()
	if err != nil {
		return err
	}
	tx := &Tx{
		ReadTx: ReadTx{
			ctx: ctx,
			q:   conn,
		},
		exec:         conn,
		opID:         opID,
		now:          s.nowUTC(),
		changedTasks: map[string]bool{},
	}
	if err := fn(tx); err != nil {
		return err
	}
	if _, err := conn.ExecContext(ctx, "COMMIT"); err != nil {
		return err
	}
	committed = true
	return nil
}

func (s *Store) Read(ctx context.Context, fn func(*ReadTx) error) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if s.closed.Load() {
		return ErrStoreClosed
	}
	sqlTx, err := s.reader.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		if s.closed.Load() {
			return ErrStoreClosed
		}
		return err
	}
	defer sqlTx.Rollback()

	rtx := &ReadTx{
		ctx: ctx,
		q:   sqlTx,
	}
	return fn(rtx)
}

func ensureStoreParentDir(absDir string) error {
	exists, err := fs.DirectoryExists(absDir, absDir)
	if err != nil {
		return err
	}
	if !exists {
		if err := os.MkdirAll(absDir, 0o700); err != nil {
			return err
		}
	}
	return fs.EnsurePrivateDirectory(filepath.Dir(absDir), absDir, false)
}

type storeFilePresence struct {
	main    bool
	wal     bool
	shm     bool
	journal bool
}

func (p storeFilePresence) anySidecar() bool {
	return p.wal || p.shm || p.journal
}

func inspectStoreFiles(absDir, path string) (storeFilePresence, error) {
	var files storeFilePresence
	for _, suffix := range sqliteSidecars {
		found, err := fs.RegularFileExists(absDir, path+suffix)
		if err != nil {
			return storeFilePresence{}, err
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

func storeRegularFileSize(absDir, path string) (int64, error) {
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

func sqliteStoreFileURI(path, rawQuery string) string {
	name := filepath.ToSlash(path)
	if name == "" || name[0] != '/' {
		name = "/" + name
	}
	uri := url.URL{Scheme: "file", Path: name, RawQuery: rawQuery}
	return uri.String()
}

func openStoreWriterDB(path string) (*sql.DB, error) {
	dsn := sqliteStoreFileURI(path, "mode=rw&_pragma=journal_mode(WAL)&_pragma=synchronous(FULL)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)")
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	return db, nil
}

func openStoreReaderDB(path string, immutable bool) (*sql.DB, error) {
	query := "mode=ro&_pragma=query_only(1)&_pragma=busy_timeout(5000)"
	if immutable {
		query += "&immutable=1"
	}
	return sql.Open("sqlite", sqliteStoreFileURI(path, query))
}

func probeExistingProjectStore(ctx context.Context, absDir, path string, files storeFilePresence) error {
	return withBoardReadOnlySnapshotOnce(ctx, absDir, path, files, func(q storeQueryRunner) error {
		if err := checkStoreQuickCheck(ctx, q, path); err != nil {
			return err
		}
		return verifyProjectStoreSchema(ctx, q, path)
	})
}

func checkStoreQuickCheck(ctx context.Context, q storeQueryRunner, path string) error {
	rows, err := q.QueryContext(ctx, "PRAGMA quick_check")
	if err != nil {
		if isStoreSQLiteCorruptError(err) {
			return storeCorruptError(path, err.Error())
		}
		return err
	}
	defer rows.Close()
	var results []string
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			if isStoreSQLiteCorruptError(err) {
				return storeCorruptError(path, err.Error())
			}
			return err
		}
		results = append(results, line)
	}
	if err := rows.Err(); err != nil {
		if isStoreSQLiteCorruptError(err) {
			return storeCorruptError(path, err.Error())
		}
		return err
	}
	if len(results) != 1 || results[0] != "ok" {
		return storeCorruptError(path, fmt.Sprintf("PRAGMA quick_check returned %q", strings.Join(results, "; ")))
	}
	return nil
}

func checkStoreFTSIntegrity(ctx context.Context, db *sql.DB, path string) error {
	if _, err := db.ExecContext(ctx, "INSERT INTO tasks_fts(tasks_fts, rank) VALUES('integrity-check', 1)"); err != nil {
		if isStoreSQLiteCorruptError(err) {
			return storeCorruptError(path, err.Error())
		}
		return err
	}
	return nil
}

func storeCorruptError(path, detail string) error {
	return fmt.Errorf("%w (%s): %s", ErrStoreCorrupt, path, detail)
}

func isStoreSQLiteCorruptError(err error) bool {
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

type storeQueryRower interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

type storeQueryRunner interface {
	storeQueryRower
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

type storeExecRunner interface {
	storeQueryRunner
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}
