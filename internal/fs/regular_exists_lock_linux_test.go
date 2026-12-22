//go:build linux

package fs

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/testassert"
	"golang.org/x/sys/unix"
)

const (
	procLocksRereadTimeout  = 2 * time.Second
	procLocksRereadInterval = 5 * time.Millisecond
)

func procLocksHasReadLockOnce(t *testing.T, pidStr string, wantMajor, wantMinor, wantIno uint64, wantStart, wantEnd int64) bool {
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

func procLocksHasReadLock(t *testing.T, pid int, path string, wantStart, wantEnd int64) bool {
	t.Helper()
	var st unix.Stat_t
	testassert.NoErr(t, unix.Stat(path, &st), "stat %s", path)
	wantMajor := uint64(unix.Major(uint64(st.Dev)))
	wantMinor := uint64(unix.Minor(uint64(st.Dev)))
	pidStr := strconv.Itoa(pid)
	deadline := time.Now().Add(procLocksRereadTimeout)
	for {
		if procLocksHasReadLockOnce(t, pidStr, wantMajor, wantMinor, st.Ino, wantStart, wantEnd) {
			return true
		}
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return false
		}
		time.Sleep(min(procLocksRereadInterval, remaining))
	}
}

func TestRegularFileExistsPreservesPOSIXLock(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, "locked.shm")
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_TRUNC, 0o600)
	testassert.NoErr(t, err)
	defer f.Close()
	_, err = f.Write(make([]byte, 256))
	testassert.NoErr(t, err)

	lock := unix.Flock_t{
		Type:   unix.F_RDLCK,
		Whence: io.SeekStart,
		Start:  128,
		Len:    1,
	}
	testassert.NoErr(t, unix.FcntlFlock(f.Fd(), unix.F_SETLK, &lock))
	testassert.True(t, procLocksHasReadLock(t, os.Getpid(), path, 128, 128), "expected POSIX read lock before RegularFileExists")

	exists, err := RegularFileExists(dir, path)
	testassert.NoErr(t, err)
	testassert.True(t, exists, "expected RegularFileExists to report true")
	testassert.True(t, procLocksHasReadLock(t, os.Getpid(), path, 128, 128), "RegularFileExists released POSIX read lock")

	missing, err := RegularFileExists(dir, filepath.Join(dir, "missing"))
	testassert.NoErr(t, err)
	testassert.False(t, missing, "expected missing file to report false")

	subDir := filepath.Join(dir, "sub")
	testassert.NoErr(t, os.Mkdir(subDir, 0o700))
	_, err = RegularFileExists(dir, subDir)
	testassert.True(t, errors.Is(err, ErrUnsafe), "expected ErrUnsafe for directory, got %v", err)

	link := filepath.Join(dir, "link")
	testassert.NoErr(t, os.Symlink(path, link))
	_, err = RegularFileExists(dir, link)
	testassert.True(t, errors.Is(err, ErrUnsafe), "expected ErrUnsafe for symlink, got %v", err)
}

func TestProcLocksHasReadLockReportsMissingAndReleased(t *testing.T) {
	t.Parallel()
	t.Run("unlocked", func(t *testing.T) {
		t.Parallel()
		path := filepath.Join(t.TempDir(), "unlocked.shm")
		f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_TRUNC, 0o600)
		testassert.NoErr(t, err)
		defer f.Close()
		_, err = f.Write(make([]byte, 256))
		testassert.NoErr(t, err)
		testassert.False(t, procLocksHasReadLock(t, os.Getpid(), path, 128, 128), "expected missing POSIX READ lock on unlocked file")
	})
	t.Run("released", func(t *testing.T) {
		t.Parallel()
		path := filepath.Join(t.TempDir(), "released.shm")
		f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_TRUNC, 0o600)
		testassert.NoErr(t, err)
		defer f.Close()
		_, err = f.Write(make([]byte, 256))
		testassert.NoErr(t, err)
		lock := unix.Flock_t{
			Type:   unix.F_RDLCK,
			Whence: io.SeekStart,
			Start:  128,
			Len:    1,
		}
		testassert.NoErr(t, unix.FcntlFlock(f.Fd(), unix.F_SETLK, &lock))
		testassert.True(t, procLocksHasReadLock(t, os.Getpid(), path, 128, 128), "expected POSIX READ lock while held")
		unlock := unix.Flock_t{
			Type:   unix.F_UNLCK,
			Whence: io.SeekStart,
			Start:  128,
			Len:    1,
		}
		testassert.NoErr(t, unix.FcntlFlock(f.Fd(), unix.F_SETLK, &unlock))
		testassert.False(t, procLocksHasReadLock(t, os.Getpid(), path, 128, 128), "expected missing POSIX READ lock after release")
	})
}
