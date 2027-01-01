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

const (
	sqliteReaderConns     = 32
	sqliteReaderIdleConns = 8
)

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
	var hasRenameAudit bool
	if files.main {
		size, err := storeRegularFileSize(absDir, absPath)
		if err != nil {
			return nil, err
		}
		if size == 0 && !files.wal && !files.journal {
			needsInit = true
		} else {
			hasRenameAudit, err = probeExistingProjectStore(context.Background(), absDir, absPath, files)
			if err != nil {
				return nil, err
			}
		}
	} else if err := fs.WriteTextAtomicPrivate(absDir, absPath, "", false); err != nil {
		return nil, err
	}

	writer, err := openStoreWriterDB(absPath)
	if err != nil {
		return nil, err
	}
	if err := initAndVerifyStoreDB(context.Background(), writer, absPath, needsInit, files.wal || files.journal, hasRenameAudit); err != nil {
		return nil, errors.Join(err, writer.Close())
	}
	reader, err := openStoreReaderDB(absPath, false)
	if err != nil {
		return nil, errors.Join(err, writer.Close())
	}
	reader.SetMaxOpenConns(sqliteReaderConns)
	reader.SetMaxIdleConns(sqliteReaderIdleConns)
	return &Store{writer: writer, reader: reader, path: absPath, now: time.Now}, nil
}

func initAndVerifyStoreDB(ctx context.Context, db *sql.DB, name string, needsInit, hadSidecar, hasRenameAudit bool) error {
	if needsInit {
		return initProjectStoreSchema(ctx, db)
	}
	if hadSidecar {
		var err error
		hasRenameAudit, err = inspectProjectStoreSchema(ctx, db, name)
		if err != nil {
			return err
		}
	} else if err := db.PingContext(ctx); err != nil {
		return wrapCorruptErr(name, err)
	}
	if !hasRenameAudit {
		if _, err := db.ExecContext(ctx, renameAuditTableDDL); err != nil {
			return wrapCorruptErr(name, err)
		}
	}
	if err := repairTaskStateRanks(ctx, db); err != nil {
		return wrapCorruptErr(name, err)
	}
	return nil
}

func OpenMemory() (*Store, error) {
	name := "kander_board_mem_" + strconv.FormatUint(memoryStoreSeq.Add(1), 10)
	writer, err := sql.Open("sqlite", "file:"+name+"?mode=memory&cache=shared&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)")
	if err != nil {
		return nil, err
	}
	writer.SetMaxOpenConns(1)
	writer.SetMaxIdleConns(1)
	if err := initAndVerifyStoreDB(context.Background(), writer, name, true, false, true); err != nil {
		return nil, errors.Join(err, writer.Close())
	}
	reader, err := sql.Open("sqlite", "file:"+name+"?mode=memory&cache=shared&_pragma=query_only(1)&_pragma=busy_timeout(5000)")
	if err != nil {
		return nil, errors.Join(err, writer.Close())
	}
	reader.SetMaxOpenConns(sqliteReaderConns)
	reader.SetMaxIdleConns(sqliteReaderIdleConns)
	return &Store{writer: writer, reader: reader, path: ":memory:" + name, memory: true, now: time.Now}, nil
}

func ctxOrBg(ctx context.Context) context.Context {
	if ctx != nil {
		return ctx
	}
	return context.Background()
}

func (s *Store) IntegrityCheck(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed.Load() {
		return ErrStoreClosed
	}
	ctx = ctxOrBg(ctx)
	lines, err := queryRows(&ReadTx{ctx: ctx, q: s.writer}, scanString, `PRAGMA integrity_check`)
	if err != nil {
		return wrapCorruptErr(s.path, err)
	}
	var problems []string
	for _, line := range lines {
		if line != "ok" {
			problems = append(problems, line)
		}
	}
	if len(problems) > 0 {
		return storeCorruptError(s.path, fmt.Sprintf("sqlite integrity_check failed: %s", strings.Join(problems, "; ")))
	}
	return checkStoreFTSIntegrity(ctx, s.writer, s.path)
}

func (s *Store) Path() string { return s.path }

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
	return errors.Join(readerErr, checkpointErr, s.writer.Close())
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
	ctx = ctxOrBg(ctx)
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
	tx := &Tx{ReadTx: ReadTx{ctx: ctx, q: conn}, exec: conn, opID: opID, now: s.nowUTC(), changedTasks: map[string]bool{}}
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
	ctx = ctxOrBg(ctx)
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
	return fn(&ReadTx{ctx: ctx, q: sqlTx})
}

func (s *Store) ReadPinned(ctx context.Context, onPinned func() error, fn func(*ReadTx) error) error {
	ctx = ctxOrBg(ctx)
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
	var one int
	if err := sqlTx.QueryRowContext(ctx, `SELECT 1 FROM sqlite_schema LIMIT 1`).Scan(&one); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if onPinned != nil {
		if err := onPinned(); err != nil {
			return err
		}
	}
	return fn(&ReadTx{ctx: ctx, q: sqlTx})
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

type storeFilePresence struct{ main, wal, shm, journal bool }

func (p storeFilePresence) anySidecar() bool { return p.wal || p.shm || p.journal }

func inspectStoreFiles(absDir, path string) (storeFilePresence, error) {
	var files storeFilePresence
	targets := []*bool{&files.main, &files.wal, &files.shm, &files.journal}
	for i, suffix := range sqliteSidecars {
		found, err := fs.RegularFileExists(absDir, path+suffix)
		if err != nil {
			return storeFilePresence{}, err
		}
		*targets[i] = found
	}
	return files, nil
}

func storeRegularFileSize(absDir, path string) (int64, error) {
	f, err := fs.OpenSharedRegularFileIfExists(absDir, path)
	if err != nil || f == nil {
		return 0, err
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
	return (&url.URL{Scheme: "file", Path: name, RawQuery: rawQuery}).String()
}

func openStoreWriterDB(path string) (*sql.DB, error) {
	db, err := sql.Open("sqlite", sqliteStoreFileURI(path, "mode=rw&_pragma=journal_mode(WAL)&_pragma=synchronous(FULL)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)"))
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

func probeExistingProjectStore(ctx context.Context, absDir, path string, files storeFilePresence) (bool, error) {
	var lastErr error
	var hasRenameAudit bool
	for attempt := range snapshotMaxAttempts {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		if attempt > 0 {
			var err error
			files, err = inspectStoreFiles(absDir, path)
			if err != nil {
				return false, err
			}
			if !files.main {
				if files.anySidecar() {
					return false, storeCorruptError(path, "database file is missing while SQLite sidecar files exist")
				}
				return false, os.ErrNotExist
			}
		}
		err := withBoardReadOnlySnapshotOnce(ctx, absDir, path, files, func(q storeQueryRunner) error {
			var checkErr error
			hasRenameAudit, checkErr = inspectProjectStoreSchema(ctx, q, path)
			return checkErr
		})
		if err == nil {
			return hasRenameAudit, nil
		}
		if !errors.Is(err, ErrSnapshotChanged) {
			return false, err
		}
		lastErr = err
		if attempt+1 < snapshotMaxAttempts {
			timer := time.NewTimer(time.Duration(attempt+1) * 10 * time.Millisecond)
			select {
			case <-timer.C:
			case <-ctx.Done():
				timer.Stop()
				return false, ctx.Err()
			}
		}
	}
	return false, lastErr
}

func checkStoreFTSIntegrity(ctx context.Context, db *sql.DB, path string) error {
	if _, err := db.ExecContext(ctx, "INSERT INTO tasks_fts(tasks_fts, rank) VALUES('integrity-check', 1)"); err != nil {
		return wrapCorruptErr(path, err)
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
	return strings.Contains(msg, "not a database") || strings.Contains(msg, "malformed") || strings.Contains(msg, "corrupt")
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
