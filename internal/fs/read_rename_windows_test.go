//go:build windows

package fs

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"

	"github.com/dualface/kander/v2/internal/testassert"
	"golang.org/x/sys/windows"
)

func TestWindowsReadingLockedFilesPreservesEmptyAndNonemptySemantics(t *testing.T) {
	for _, content := range []string{"", "locked content\n"} {
		t.Run(content, func(t *testing.T) {
			root := t.TempDir()
			path := filepath.Join(root, "source.lock")
			testassert.NoErr(t, WriteTextAtomic(root, path, content, false))
			file, err := OpenLockFile(root, path)
			testassert.NoErr(t, err)
			defer file.Close()
			lock, err := LockExclusive(file)
			testassert.NoErr(t, err)
			defer lock.Unlock()
			data, err := ReadRegularFile(root, path)
			if content == "" {
				testassert.False(t, err != nil || len(data) != 0, "empty locked file: %q %v", data, err)
			} else if !errors.Is(err, windows.ERROR_LOCK_VIOLATION) {
				t.Fatalf("nonempty locked file: got %v; byte-range protection must remain", err)
			}
		})
	}
}

func makeJunction(t *testing.T, link, target string) {
	t.Helper()
	if out, err := exec.Command("cmd.exe", "/d", "/c", "mklink", "/J", link, target).CombinedOutput(); err != nil {
		t.Fatalf("mklink /J: %v: %s", err, out)
	}
	t.Cleanup(func() { _ = os.Remove(link) })
}

func TestWindowsReadOnlyLeafAccess(t *testing.T) {
	read := uint32(windows.GENERIC_READ | windows.FILE_READ_ATTRIBUTES)
	testassert.True(t, readOnlyLeafAccess(read), "GENERIC_READ|FILE_READ_ATTRIBUTES must be read-only")
	testassert.True(t, readOnlyLeafAccess(read|windows.SYNCHRONIZE), "SYNCHRONIZE must not break a read-only access")
	testassert.False(t, readOnlyLeafAccess(windows.FILE_READ_ATTRIBUTES), "an attribute-only access has no data to read")
	for name, extra := range map[string]uint32{
		"GENERIC_WRITE":       windows.GENERIC_WRITE,
		"DELETE":              windows.DELETE,
		"WRITE_DAC":           windows.WRITE_DAC,
		"FILE_LIST_DIRECTORY": windows.FILE_LIST_DIRECTORY,
		"FILE_TRAVERSE":       windows.FILE_TRAVERSE,
	} {
		testassert.False(t, readOnlyLeafAccess(read|extra), "%s must not be read-only", name)
	}
}

// TestWindowsReadRejectsReparseLeafSwappedInTheWindow swaps the leaf for a link to a file outside the root at the
// moment the open is about to produce its handle. Whatever the open does, no data of the link target may come back.
func TestWindowsReadRejectsReparseLeafSwappedInTheWindow(t *testing.T) {
	kinds := map[string]func(t *testing.T, outside, link string){
		"symlink": func(t *testing.T, outside, link string) {
			testassert.NoErr(t, os.Symlink(filepath.Join(outside, "secret.txt"), link), "symlink")
		},
		"junction": func(t *testing.T, outside, link string) { makeJunction(t, link, outside) },
	}
	for kind, swap := range kinds {
		for _, reader := range leafReaders {
			t.Run(kind+"/"+reader.name, func(t *testing.T) {
				root := t.TempDir()
				outside := t.TempDir()
				testassert.NoErr(t, os.WriteFile(filepath.Join(outside, "secret.txt"), []byte("secret"), 0o600))
				target := filepath.Join(root, "target.json")
				testassert.NoErr(t, WriteBytesAtomicInherited(root, target, []byte("old"), true))
				calls := setLeafOpenHook(t, target, anyAccess, func() {
					testassert.NoErr(t, os.Remove(target), "remove target")
					swap(t, outside, target)
				})
				content, found, err := reader.read(root, target)
				testassert.NotEq(t, *calls, 0, "hook did not run for the target")
				testassert.Err(t, err, "read of a swapped %s succeeded with %q", kind, content)
				testassert.False(t, found || content != "", "a rejected %s handed back data or a file: found=%v content=%q", kind, found, content)
				testassert.ErrIs(t, err, ErrUnsafe, "error is not ErrUnsafe")
			})
		}
	}
}

// TestWindowsReadStaysOnTheOriginalParentWhenItIsReplacedByAJunction renames the parent directory and puts a junction
// to a directory outside the root in its place while the leaf is being opened. The read goes through the pinned
// parent handle, so it may return the original content or fail, and never the content behind the junction.
func TestWindowsReadStaysOnTheOriginalParentWhenItIsReplacedByAJunction(t *testing.T) {
	for _, reader := range leafReaders {
		t.Run(reader.name, func(t *testing.T) {
			root := t.TempDir()
			outside := t.TempDir()
			testassert.NoErr(t, os.WriteFile(filepath.Join(outside, "target.json"), []byte("other"), 0o600))
			dir := filepath.Join(root, "d")
			testassert.NoErr(t, os.Mkdir(dir, 0o755))
			target := filepath.Join(dir, "target.json")
			testassert.NoErr(t, WriteBytesAtomicInherited(root, target, []byte("old"), true))
			calls := setLeafOpenHook(t, target, anyAccess, func() {
				testassert.NoErr(t, os.Rename(dir, dir+".moved"), "rename parent")
				makeJunction(t, dir, outside)
			})
			content, found, err := reader.read(root, target)
			testassert.NotEq(t, *calls, 0, "hook did not run for the target")
			testassert.False(t, err == nil && found && content != "old", "content = %q, want old or an error", content)
			t.Logf("%s: found=%v content=%q err=%v", reader.name, found, content, err)
		})
	}
}

// TestWindowsWritableOpenKeepsTheIdentityCheck pins the boundary of the read-only change: an open that asks for write
// access still compares the probed and the reopened object.
func TestWindowsWritableOpenKeepsTheIdentityCheck(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "target.json")
	testassert.NoErr(t, WriteBytesAtomicInherited(root, target, []byte("old"), true))
	calls := setLeafOpenHook(t, target, func(access uint32) bool { return access&windows.GENERIC_WRITE != 0 }, func() {
		testassert.CheckNoErr(t, WriteBytesAtomicInherited(root, target, []byte("new"), true), "replace")
	})
	file, err := OpenWritableRegularFile(root, target)
	if err == nil {
		file.Close()
		t.Fatal("writable open survived a replacement between probe and reopen")
	}
	testassert.NotEq(t, *calls, 0, "hook did not run for the target")
	testassert.False(t, !errors.Is(err, ErrUnsafe) || !strings.Contains(err.Error(), "identity changed"), "error = %v, want an unsafe identity-changed error", err)
}

// leafReader reads one file through a public read entrance. found reports whether the entrance handed anything back,
// data or a file, whatever its error; an entrance that rejects a path must hand back nothing. ReadRegularFile also
// counts as found when it returns no error, because it returns nil data for an empty file.
type leafReader struct {
	name string
	read func(root, path string) (content string, found bool, err error)
}

var leafReaders = []leafReader{
	{"ReadRegularFile", func(root, path string) (string, bool, error) {
		data, err := ReadRegularFile(root, path)
		return string(data), err == nil || data != nil, err
	}},
	{"ReadRegularFileIfExists", func(root, path string) (string, bool, error) {
		data, found, err := ReadRegularFileIfExists(root, path)
		return string(data), found, err
	}},
	{"OpenRegularFileIfExists", func(root, path string) (string, bool, error) {
		file, err := OpenRegularFileIfExists(root, path)
		if file == nil {
			return "", false, err
		}
		defer file.Close()
		data, readErr := io.ReadAll(file)
		if err == nil {
			err = readErr
		}
		return string(data), true, err
	}},
}

// sameLeafPath compares two paths the way the hook has to: cleaned, and without case.
func sameLeafPath(a, b string) bool {
	return strings.EqualFold(filepath.Clean(a), filepath.Clean(b))
}

// setLeafOpenHook installs leafOpenHook for one test and returns the number of times it saw target. The hook is
// a package-level variable, so tests that call it never run in parallel. act runs on the first call for target
// whose access mask is accepted by match; calls for other paths return at once.
func setLeafOpenHook(t *testing.T, target string, match func(access uint32) bool, act func()) *int {
	t.Helper()
	calls := new(int)
	acted := false
	leafOpenHook = func(path string, access uint32) {
		if !sameLeafPath(path, target) {
			return
		}
		*calls++
		if acted || !match(access) {
			return
		}
		acted = true
		act()
	}
	t.Cleanup(func() { leafOpenHook = nil })
	return calls
}

func anyAccess(uint32) bool { return true }

func TestWindowsReadSurvivesAtomicReplacementBetweenProbeAndReopen(t *testing.T) {
	for _, reader := range leafReaders {
		t.Run(reader.name, func(t *testing.T) {
			root := t.TempDir()
			target := filepath.Join(root, "target.json")
			testassert.NoErr(t, WriteBytesAtomicInherited(root, target, []byte("old"), true))
			calls := setLeafOpenHook(t, target, anyAccess, func() {
				testassert.CheckNoErr(t, WriteBytesAtomicInherited(root, target, []byte("new"), true), "replace")
			})
			content, found, err := reader.read(root, target)
			testassert.NotEq(t, *calls, 0, "hook did not run for the target")
			testassert.NoErr(t, err, "read")
			testassert.True(t, found, "file reported missing")
			testassert.False(t, content != "old" && content != "new", "content = %q, want old or new", content)
		})
	}
}

// TestWindowsReadUnderContinuousAtomicReplacement runs lock-free readers against a writer that keeps replacing one
// file. A read returns one complete version or a sharing violation; an identity error is a failure.
//
// A read holds the file open without FILE_SHARE_DELETE, so a replacement succeeds only at a moment when no reader
// has it open. Each reader therefore pauses after a read for readers-1 times the length of that read: a reader holds
// the file at most 1/readers of the time, and on average at most one reader holds it at once. Free moments then
// depend much less on how fast the machine runs the readers. Without the pause the readers made about 10,000 reads per
// second when the test had the CPUs to itself, and the writer made 54 to 67 of its 200 replacements in two minutes
// (gate runs 46138371949 and 46139428803); the test passed only when other test processes slowed the readers to
// 3,200 to 4,800 reads per second (-p 4, runs 46132427480, 46135953607 and 46136634393). That load is the cause is
// inferred from these runs; whether the pause removes the failure is for the next Windows gate run to confirm.
func TestWindowsReadUnderContinuousAtomicReplacement(t *testing.T) {
	const (
		replacements = 200
		readers      = 16
		deadline     = 2 * time.Minute
	)
	root := t.TempDir()
	target := filepath.Join(root, "target.json")
	version := func(n int) []byte { return []byte(fmt.Sprintf("version %08d %s end", n, strings.Repeat("x", 4096))) }
	complete := func(data []byte) bool {
		var n int
		_, err := fmt.Sscanf(string(data), "version %d", &n)
		return err == nil && string(data) == string(version(n))
	}
	testassert.NoErr(t, WriteBytesAtomicInherited(root, target, version(0), true))
	var stop atomic.Bool
	var okReads, sharingReads, otherReads, partialReads, busyWrites atomic.Int64
	var wg sync.WaitGroup
	for range readers {
		wg.Go(func() {
			for !stop.Load() {
				started := time.Now()
				data, err := ReadRegularFile(root, target)
				held := time.Since(started)
				switch {
				case err == nil && complete(data):
					okReads.Add(1)
				case err == nil:
					partialReads.Add(1)
				case IsSharingViolation(err):
					sharingReads.Add(1)
				default:
					otherReads.Add(1)
				}
				time.Sleep(time.Duration(readers-1) * held)
			}
		})
	}
	replaced := 0
	end := time.Now().Add(deadline)
	var writeFailure error
	for replaced < replacements && time.Now().Before(end) {
		err := WriteBytesAtomicInherited(root, target, version(replaced+1), true)
		switch {
		case err == nil:
			replaced++
		case IsBusyFile(err):
			busyWrites.Add(1)
		default:
			writeFailure = err
		}
		if writeFailure != nil {
			break
		}
	}
	stop.Store(true)
	wg.Wait()
	t.Logf("replacements=%d busy_writes=%d reads_ok=%d reads_sharing=%d reads_other=%d reads_partial=%d",
		replaced, busyWrites.Load(), okReads.Load(), sharingReads.Load(), otherReads.Load(), partialReads.Load())
	testassert.Nil(t, writeFailure, "writer failed with an error that is not a busy file")
	testassert.False(t, replaced < replacements, "only %d replacements succeeded, want %d", replaced, replacements)
	testassert.False(t, otherReads.Load() != 0 || partialReads.Load() != 0, "reads with other errors = %d, partial content = %d", otherReads.Load(), partialReads.Load())
	testassert.NotEq(t, okReads.Load(), 0, "no read succeeded")
}

// fileSupportsPosixUnlinkRename is FILE_SUPPORTS_POSIX_UNLINK_RENAME, which the x/sys release in use does not define.
const fileSupportsPosixUnlinkRename = 0x00000400

const (
	shareWithoutDelete = windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE
	shareWithDelete    = windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE | windows.FILE_SHARE_DELETE
)

func newRenameTarget(t *testing.T) (root, target string) {
	t.Helper()
	root = t.TempDir()
	target = filepath.Join(root, "target.json")
	testassert.NoErr(t, os.WriteFile(target, []byte("old"), 0o644))
	return root, target
}

func openContender(t *testing.T, path string, share uint32) windows.Handle {
	t.Helper()
	handle, err := windows.CreateFile(
		windows.StringToUTF16Ptr(path),
		windows.GENERIC_READ,
		share,
		nil,
		windows.OPEN_EXISTING,
		windows.FILE_ATTRIBUTE_NORMAL,
		0,
	)
	testassert.NoErr(t, err)
	return handle
}

func readTarget(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	testassert.NoErr(t, err)
	return string(data)
}

func TestWindowsRenameRetriesUntilContenderCloses(t *testing.T) {
	root, target := newRenameTarget(t)
	contender := openContender(t, target, shareWithoutDelete)
	retries := renameStats.busyRetries.Load()
	// The contender is released about 200ms after the replacement was refused as busy once, so the success below can
	// only come from a retry, however long the setup before the first rename takes.
	done := make(chan struct{})
	var released sync.WaitGroup
	released.Add(1)
	go func() {
		defer released.Done()
		for renameStats.busyRetries.Load() == retries {
			select {
			case <-done:
				closeHandle(contender)
				return
			case <-time.After(time.Millisecond):
			}
		}
		time.Sleep(200 * time.Millisecond)
		closeHandle(contender)
	}()
	err := WriteTextAtomic(root, target, "new", true)
	close(done)
	released.Wait()
	testassert.NoErr(t, err)
	testassert.False(t, renameStats.busyRetries.Load() <= retries, "the replacement succeeded without a busy retry")
	if got := readTarget(t, target); got != "new" {
		t.Fatalf("got %q, want new content", got)
	}
}

func TestWindowsRenameFailsWhileContenderStaysOpen(t *testing.T) {
	root, target := newRenameTarget(t)
	contender := openContender(t, target, shareWithoutDelete)
	started := time.Now()
	err := WriteTextAtomic(root, target, "new", true)
	elapsed := time.Since(started)
	closeHandle(contender)
	testassert.Err(t, err, "replacement succeeded while a handle without DELETE sharing is open")
	testassert.True(t, IsBusyFile(err), "got %v, want a busy error", err)
	testassert.False(t, elapsed >= 5*time.Second, "the retries took %v, want less than 5s", elapsed)
	if got := readTarget(t, target); got != "old" {
		t.Fatalf("got %q, want the original content", got)
	}
	entries, err := os.ReadDir(root)
	testassert.NoErr(t, err)
	for _, entry := range entries {
		testassert.False(t, strings.HasSuffix(entry.Name(), ".tmp"), "temporary file %q was left behind", entry.Name())
	}
}

func TestWindowsRenameSucceedsAgainstContenderSharingDelete(t *testing.T) {
	root, target := newRenameTarget(t)
	contender := openContender(t, target, shareWithDelete)
	defer closeHandle(contender)
	var flags uint32
	testassert.NoErr(t, windows.GetVolumeInformationByHandle(contender, nil, 0, nil, nil, &flags, nil, 0))
	if flags&fileSupportsPosixUnlinkRename == 0 {
		t.Skipf("the volume does not support POSIX rename semantics (file system flags 0x%x)", flags)
	}
	fallbacks := renameStats.classicFallbacks.Load()
	testassert.NoErr(t, WriteTextAtomic(root, target, "new", true))
	if got := readTarget(t, target); got != "new" {
		t.Fatalf("got %q, want new content", got)
	}
	testassert.Eq(t, renameStats.classicFallbacks.Load(), fallbacks, "the volume reports POSIX rename support, but the replacement used the classic rename")
}

func TestWindowsRenameUsesExInformationClass(t *testing.T) {
	var info fileRenameInformationEx
	testassert.Eq(t, unsafe.Offsetof(info.RootDirectory), 8, "RootDirectory offset")
	testassert.Eq(t, unsafe.Offsetof(info.FileNameLength), 16, "FileNameLength offset")
	testassert.Eq(t, unsafe.Offsetof(info.FileName), 20, "FileName offset")

	root, target := newRenameTarget(t)
	calls := renameStats.exCalls.Load()
	fallbacks := renameStats.classicFallbacks.Load()
	testassert.NoErr(t, WriteTextAtomic(root, target, "new", true))
	testassert.False(t, renameStats.exCalls.Load() <= calls, "the replacement did not use the FileRenameInformationEx class")
	// A volume without POSIX rename support legitimately falls back, so the fallback is only checked where it is declared.
	handle := openContender(t, target, shareWithDelete)
	defer closeHandle(handle)
	var flags uint32
	testassert.NoErr(t, windows.GetVolumeInformationByHandle(handle, nil, 0, nil, nil, &flags, nil, 0))
	testassert.False(t, flags&fileSupportsPosixUnlinkRename != 0 && renameStats.classicFallbacks.Load() != fallbacks, "the volume reports POSIX rename support, but the replacement used the classic rename")
}

func TestWindowsRenameBusyClassification(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		busy bool
	}{
		{"access denied", windows.STATUS_ACCESS_DENIED, true},
		{"sharing violation", windows.STATUS_SHARING_VIOLATION, true},
		{"reparse point", statusReparsePointEncountered, false},
		{"name collision", windows.STATUS_OBJECT_NAME_COLLISION, false},
		{"missing name", windows.STATUS_OBJECT_NAME_NOT_FOUND, false},
		{"not an NT status", errors.New("other"), false},
	} {
		testassert.CheckEq(t, isBusyRename(tc.err), tc.busy, "%s: isBusyRename", tc.name)
	}
}
