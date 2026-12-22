//go:build linux

package server

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"log/slog"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/testassert"
	"golang.org/x/sys/unix"
	_ "modernc.org/sqlite"
)

const (
	sqliteShmDMSOffset      int64 = 128
	sqliteMainSharedStart   int64 = 1073741826
	sqliteMainSharedEnd     int64 = 1073742335
	procLocksRereadTimeout        = 2 * time.Second
	procLocksRereadInterval       = 5 * time.Millisecond
	externalSQLiteEnvFlag         = "KANDER_TEST_EXTERNAL_SQLITE"
	externalSQLiteEnvPath         = "KANDER_TEST_DB_PATH"
	externalSQLiteEnvMode         = "KANDER_TEST_DB_MODE"
	externalSQLiteEnvIters        = "KANDER_TEST_DB_ITERS"
)

func hasProcPOSIXReadLockOnce(t *testing.T, pidStr string, wantMajor, wantMinor, wantIno uint64, wantStart, wantEnd int64) bool {
	t.Helper()
	data, err := os.ReadFile("/proc/locks")
	testassert.NoErr(t, err)
	for line := range strings.SplitSeq(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 8 || fields[1] != "POSIX" || fields[3] != "READ" || fields[4] != pidStr {
			continue
		}
		devIno := strings.Split(fields[5], ":")
		if len(devIno) != 3 {
			continue
		}
		major, err1 := strconv.ParseUint(devIno[0], 16, 64)
		minor, err2 := strconv.ParseUint(devIno[1], 16, 64)
		ino, err3 := strconv.ParseUint(devIno[2], 10, 64)
		if err1 != nil || err2 != nil || err3 != nil {
			continue
		}
		if major != wantMajor || minor != wantMinor || ino != wantIno {
			continue
		}
		start, err := strconv.ParseInt(fields[6], 10, 64)
		if err != nil {
			continue
		}
		var end int64
		if fields[7] == "EOF" {
			end = wantEnd
		} else {
			end, err = strconv.ParseInt(fields[7], 10, 64)
			if err != nil {
				continue
			}
		}
		if start <= wantStart && end >= wantEnd {
			return true
		}
	}
	return false
}

func hasProcPOSIXReadLock(t *testing.T, pid int, path string, wantStart, wantEnd int64) bool {
	t.Helper()
	var st unix.Stat_t
	testassert.NoErr(t, unix.Stat(path, &st), "stat %s", path)
	wantMajor := uint64(unix.Major(uint64(st.Dev)))
	wantMinor := uint64(unix.Minor(uint64(st.Dev)))
	pidStr := strconv.Itoa(pid)
	deadline := time.Now().Add(procLocksRereadTimeout)
	for {
		if hasProcPOSIXReadLockOnce(t, pidStr, wantMajor, wantMinor, st.Ino, wantStart, wantEnd) {
			return true
		}
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return false
		}
		time.Sleep(min(procLocksRereadInterval, remaining))
	}
}

func assertStoreLocksHeld(t *testing.T, label, dbPath string) {
	t.Helper()
	pid := os.Getpid()
	shmPath := dbPath + "-shm"
	testassert.True(t, hasProcPOSIXReadLock(t, pid, shmPath, sqliteShmDMSOffset, sqliteShmDMSOffset), "%s: missing POSIX READ lock at byte 128 on %s", label, shmPath)
	testassert.True(t, hasProcPOSIXReadLock(t, pid, dbPath, sqliteMainSharedStart, sqliteMainSharedEnd), "%s: missing POSIX READ lock on %s", label, dbPath)
}

func assertSQLiteQuickCheckOK(t *testing.T, dbPath string) {
	t.Helper()
	u := (&url.URL{Scheme: "file", Path: filepath.ToSlash(dbPath), RawQuery: "mode=ro&_pragma=busy_timeout(5000)"}).String()
	db, err := sql.Open("sqlite", u)
	testassert.NoErr(t, err)
	defer db.Close()
	var result string
	testassert.NoErr(t, db.QueryRowContext(t.Context(), "PRAGMA quick_check").Scan(&result))
	testassert.Eq(t, result, "ok", "PRAGMA quick_check(%s) = %q, want ok", dbPath, result)
}

func TestLiveStoreRetainsShmLockAcrossServerOperations(t *testing.T) {
	t.Parallel()
	dir := FastTempDir(t)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	s1, err := Open(Options{DataDir: dir, Version: "test", Logger: logger})
	testassert.NoErr(t, err)
	h1 := httptest.NewServer(s1.Handler())
	c1, err := client.New(h1.URL, "lock-seed-host")
	testassert.NoErr(t, err)
	alphaInfo, err := c1.Register(t.Context(), "alpha", "")
	testassert.NoErr(t, err)
	_, err = c1.Project(alphaInfo.ID).NewTask(t.Context(), "", api.NewTask{Type: "chore", Slug: "seed", Title: "Seed task"})
	testassert.NoErr(t, err)
	h1.Close()
	testassert.NoErr(t, s1.Close())

	s, err := Open(Options{DataDir: dir, Version: "test", Logger: logger})
	testassert.NoErr(t, err)
	h := httptest.NewServer(s.Handler())
	t.Cleanup(func() { h.Close(); _ = s.Close() })

	c, err := client.New(h.URL, "lock-live-host")
	testassert.NoErr(t, err)
	alphaDB := projectBoardPath(dir, "alpha")
	eventsDB := filepath.Join(dir, "events.sqlite")
	assertStoreLocksHeld(t, "after server startup (alpha)", alphaDB)
	assertStoreLocksHeld(t, "after server startup (events)", eventsDB)

	betaInfo, err := c.Register(t.Context(), "beta", "")
	testassert.NoErr(t, err)
	betaTask, err := c.Project(betaInfo.ID).NewTask(t.Context(), "", api.NewTask{Type: "chore", Slug: "beta-1", Title: "Beta task"})
	testassert.NoErr(t, err)
	betaDB := projectBoardPath(dir, "beta")
	assertStoreLocksHeld(t, "after project open/register (beta)", betaDB)

	alphaProj := c.Project(alphaInfo.ID)
	betaProj := c.Project(betaInfo.ID)
	var wg sync.WaitGroup
	errCh := make(chan error, 32)
	for range 8 {
		wg.Go(func() {
			for range 10 {
				if _, err := alphaProj.List(t.Context(), ""); err != nil {
					errCh <- err
					return
				}
				if _, err := betaProj.Show(t.Context(), betaTask.TaskID); err != nil {
					errCh <- err
					return
				}
				if _, err := c.EventsHistory(t.Context(), api.EventHistoryOptions{Limit: 10}); err != nil {
					errCh <- err
					return
				}
			}
		})
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		testassert.NoErr(t, err)
	}
	_, err = alphaProj.Check(t.Context(), api.CheckQuery{All: true})
	testassert.NoErr(t, err)
	_, err = betaProj.Snapshot(t.Context(), api.SnapshotQuery{})
	testassert.NoErr(t, err)
	assertStoreLocksHeld(t, "after concurrent reads/check/snapshot (alpha)", alphaDB)
	assertStoreLocksHeld(t, "after concurrent reads/check/snapshot (beta)", betaDB)
	assertStoreLocksHeld(t, "after concurrent reads/check/snapshot (events)", eventsDB)

	s.pruneEventsOnce(t.Context())
	assertStoreLocksHeld(t, "after background event retention (alpha)", alphaDB)
	assertStoreLocksHeld(t, "after background event retention (beta)", betaDB)
	assertStoreLocksHeld(t, "after background event retention (events)", eventsDB)

	_, err = c.ServerGC(t.Context(), s.adminToken, api.ServerGCRequest{DryRun: true, OlderThan: "24h", LogKeep: 64 << 20})
	testassert.NoErr(t, err)
	assertStoreLocksHeld(t, "after online GC dry-run (alpha)", alphaDB)
	assertStoreLocksHeld(t, "after online GC dry-run (beta)", betaDB)
	assertStoreLocksHeld(t, "after online GC dry-run (events)", eventsDB)

	_, err = c.ServerGC(t.Context(), s.adminToken, api.ServerGCRequest{DryRun: false, OlderThan: "24h", LogKeep: 64 << 20})
	testassert.NoErr(t, err)
	assertStoreLocksHeld(t, "after online GC apply (alpha)", alphaDB)
	assertStoreLocksHeld(t, "after online GC apply (beta)", betaDB)
	assertStoreLocksHeld(t, "after online GC apply (events)", eventsDB)
}

func TestLiveStoreExternalSQLiteHelper(t *testing.T) {
	if os.Getenv(externalSQLiteEnvFlag) != "1" {
		return
	}
	dbPath := os.Getenv(externalSQLiteEnvPath)
	mode := os.Getenv(externalSQLiteEnvMode)
	iters, err := strconv.Atoi(os.Getenv(externalSQLiteEnvIters))
	testassert.NoErr(t, err)
	uri := (&url.URL{
		Scheme:   "file",
		Path:     filepath.ToSlash(dbPath),
		RawQuery: "mode=" + mode + "&_pragma=busy_timeout(5000)",
	}).String()
	for i := range iters {
		db, err := sql.Open("sqlite", uri)
		testassert.NoErr(t, err, "iter %d mode=%s open", i, mode)
		db.SetMaxOpenConns(1)
		var count int
		queryErr := db.QueryRowContext(t.Context(), "SELECT COUNT(*) FROM tasks").Scan(&count)
		closeErr := db.Close()
		testassert.NoErr(t, queryErr, "iter %d mode=%s query", i, mode)
		testassert.NoErr(t, closeErr, "iter %d mode=%s close", i, mode)
		testassert.True(t, count > 0, "iter %d mode=%s count=%d, want > 0", i, mode, count)
	}
}

func TestLiveStoreSurvivesExternalSQLiteReaders(t *testing.T) {
	t.Parallel()
	dir := FastTempDir(t)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	s, err := Open(Options{
		DataDir:                dir,
		Version:                "test",
		eventRetentionInterval: 50 * time.Millisecond,
		Logger:                 logger,
	})
	testassert.NoErr(t, err)
	h := httptest.NewServer(s.Handler())
	closed := false
	t.Cleanup(func() {
		if !closed {
			h.Close()
			_ = s.Close()
		}
	})

	c, err := client.New(h.URL, "ext-reader-host")
	testassert.NoErr(t, err)
	info, err := c.Register(t.Context(), "live", "")
	testassert.NoErr(t, err)
	proj := c.Project(info.ID)
	for i := range 10 {
		_, err := proj.NewTask(t.Context(), "", api.NewTask{
			Type:  "chore",
			Slug:  fmt.Sprintf("seed-%d", i),
			Title: fmt.Sprintf("Seed task %d", i),
		})
		testassert.NoErr(t, err)
	}

	dbPath := projectBoardPath(dir, "live")
	eventsDB := filepath.Join(dir, "events.sqlite")
	assertStoreLocksHeld(t, "before external readers (live)", dbPath)
	assertStoreLocksHeld(t, "before external readers (events)", eventsDB)

	workCtx, stopWork := context.WithCancel(t.Context())
	var wg sync.WaitGroup
	var workerErr atomic.Pointer[error]
	recordErr := func(err error) {
		if err == nil || workCtx.Err() != nil {
			return
		}
		workerErr.CompareAndSwap(nil, &err)
		stopWork()
	}

	for range 2 {
		wg.Go(func() {
			for workCtx.Err() == nil {
				if _, err := proj.List(workCtx, ""); err != nil {
					recordErr(err)
					return
				}
			}
		})
	}
	wg.Go(func() {
		var seq int
		for workCtx.Err() == nil {
			seq++
			if _, err := proj.NewTask(workCtx, "", api.NewTask{
				Type:  "chore",
				Slug:  fmt.Sprintf("live-%d", seq),
				Title: fmt.Sprintf("Live task %d", seq),
			}); err != nil {
				recordErr(err)
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
	})
	wg.Go(func() {
		ticker := time.NewTicker(40 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-workCtx.Done():
				return
			case <-ticker.C:
				if _, err := c.ServerGC(workCtx, s.adminToken, api.ServerGCRequest{
					DryRun:    true,
					OlderThan: "24h",
					LogKeep:   64 << 20,
				}); err != nil {
					recordErr(err)
					return
				}
			}
		}
	})

	exe, err := os.Executable()
	testassert.NoErr(t, err)
	baseEnv := make([]string, 0, len(os.Environ())+4)
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "KANDER_") {
			baseEnv = append(baseEnv, kv)
		}
	}

	for _, mode := range []string{"ro", "rw"} {
		cmd := exec.CommandContext(t.Context(), exe, "-test.run=^TestLiveStoreExternalSQLiteHelper$", "-test.v")
		cmd.Env = append(append([]string(nil), baseEnv...),
			externalSQLiteEnvFlag+"=1",
			externalSQLiteEnvPath+"="+dbPath,
			externalSQLiteEnvMode+"="+mode,
			externalSQLiteEnvIters+"=200",
		)
		out, err := cmd.CombinedOutput()
		if err != nil {
			stopWork()
			wg.Wait()
			t.Fatalf("external sqlite reader mode=%s failed: %v\n%s", mode, err, out)
		}
	}

	stopWork()
	wg.Wait()
	if errPtr := workerErr.Load(); errPtr != nil {
		t.Fatalf("concurrent server request failed during external reads: %v", *errPtr)
	}
	assertStoreLocksHeld(t, "after external readers (live)", dbPath)
	assertStoreLocksHeld(t, "after external readers (events)", eventsDB)

	h.Close()
	testassert.NoErr(t, s.Close())
	closed = true

	assertSQLiteQuickCheckOK(t, dbPath)
	assertSQLiteQuickCheckOK(t, eventsDB)
}

func TestHasProcPOSIXReadLockReportsMissingAndReleased(t *testing.T) {
	t.Parallel()
	t.Run("unlocked", func(t *testing.T) {
		t.Parallel()
		path := filepath.Join(FastTempDir(t), "unlocked.shm")
		f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_TRUNC, 0o600)
		testassert.NoErr(t, err)
		defer f.Close()
		_, err = f.Write(make([]byte, 256))
		testassert.NoErr(t, err)
		testassert.False(t, hasProcPOSIXReadLock(t, os.Getpid(), path, sqliteShmDMSOffset, sqliteShmDMSOffset), "expected missing POSIX READ lock on unlocked file")
	})
	t.Run("released", func(t *testing.T) {
		t.Parallel()
		path := filepath.Join(FastTempDir(t), "released.shm")
		f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_TRUNC, 0o600)
		testassert.NoErr(t, err)
		defer f.Close()
		_, err = f.Write(make([]byte, 256))
		testassert.NoErr(t, err)
		lock := unix.Flock_t{
			Type:   unix.F_RDLCK,
			Whence: io.SeekStart,
			Start:  sqliteShmDMSOffset,
			Len:    1,
		}
		testassert.NoErr(t, unix.FcntlFlock(f.Fd(), unix.F_SETLK, &lock))
		testassert.True(t, hasProcPOSIXReadLock(t, os.Getpid(), path, sqliteShmDMSOffset, sqliteShmDMSOffset), "expected POSIX READ lock while held")
		unlock := unix.Flock_t{
			Type:   unix.F_UNLCK,
			Whence: io.SeekStart,
			Start:  sqliteShmDMSOffset,
			Len:    1,
		}
		testassert.NoErr(t, unix.FcntlFlock(f.Fd(), unix.F_SETLK, &unlock))
		testassert.False(t, hasProcPOSIXReadLock(t, os.Getpid(), path, sqliteShmDMSOffset, sqliteShmDMSOffset), "expected missing POSIX READ lock after release")
	})
}
