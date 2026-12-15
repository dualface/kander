//go:build unix

package fs

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/testassert"
	"golang.org/x/sys/unix"
)

const (
	appendCreateRounds = 2000
	appendCreateRacers = 8
)

// Eight goroutines open one new file at once in each round. Every open must succeed and
// every descriptor of a round must name the same file.
func TestOpenAppendFileConcurrentCreate(t *testing.T) {
	root := t.TempDir()
	for round := 0; round < appendCreateRounds; round++ {
		dir := filepath.Join(root, fmt.Sprint(round))
		testassert.NoErr(t, os.Mkdir(dir, 0o700), "round %d", round)
		target := filepath.Join(dir, "server.log")

		start := make(chan struct{})
		files := make([]*AppendFile, appendCreateRacers)
		errs := make([]error, appendCreateRacers)
		var wg sync.WaitGroup
		for i := range files {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				files[i], errs[i] = OpenAppendFile(root, target)
			}()
		}
		close(start)
		wg.Wait()

		var first Identity
		var haveFirst bool
		var failure error
		for i, file := range files {
			if errs[i] != nil {
				failure = errs[i]
				continue
			}
			id, err := posixIdentity(int(file.Fd()))
			if err != nil {
				failure = err
				continue
			}
			if !haveFirst {
				first, haveFirst = id, true
			} else if id != first {
				failure = fmt.Errorf("descriptors name different files: %v and %v", first, id)
			}
		}
		for _, file := range files {
			if file != nil {
				// Skip the fsync of AppendFile.Close: 16000 of them would dominate the run.
				_ = file.File.Close()
			}
		}
		testassert.Nil(t, failure, "round %d: %v", round, failure)
	}
}

// stubAppendOpen replaces the append open and the backoff for one test. The stub gets the call number, counted from
// one; a non-nil result fails that call, nil runs the real open. The result lists the directory descriptor of every call.
func stubAppendOpen(t *testing.T, backoff []time.Duration, stub func(call int) error) *[]int {
	t.Helper()
	oldOpen, oldBackoff := appendOpenat, appendCreateBackoff
	t.Cleanup(func() { appendOpenat, appendCreateBackoff = oldOpen, oldBackoff })
	appendCreateBackoff = backoff
	var dirfds []int
	appendOpenat = func(dirfd int, name string, flags int, mode uint32) (int, error) {
		dirfds = append(dirfds, dirfd)
		if err := stub(len(dirfds)); err != nil {
			return -1, err
		}
		return openat(dirfd, name, flags, mode)
	}
	return &dirfds
}

func threeMillisecondWaits() []time.Duration {
	return []time.Duration{time.Millisecond, time.Millisecond, time.Millisecond}
}

func TestOpenAppendFileRetriesAVanishedCreate(t *testing.T) {
	dir := t.TempDir()
	dirfds := stubAppendOpen(t, threeMillisecondWaits(), func(call int) error {
		if call < 3 {
			return unix.ENOENT
		}
		return nil
	})
	file, err := OpenAppendFile(dir, filepath.Join(dir, "server.log"))
	testassert.NoErr(t, err)
	testassert.NotNil(t, file, "OpenAppendFile returned no file and no error")
	defer file.Close()
	testassert.Eq(t, len(*dirfds), 3, "opens=%d, want 3", len(*dirfds))
	testassert.False(t, (*dirfds)[0] != (*dirfds)[1] || (*dirfds)[1] != (*dirfds)[2], "directory descriptors differ across the retries: %v", *dirfds)
}

func TestOpenAppendFileGivesUpOnAPersistentENOENT(t *testing.T) {
	dir := t.TempDir()
	dirfds := stubAppendOpen(t, threeMillisecondWaits(), func(int) error { return unix.ENOENT })
	_, err := OpenAppendFile(dir, filepath.Join(dir, "server.log"))
	testassert.Err(t, err, "OpenAppendFile succeeded, want the missing-path error")
	testassert.Eq(t, len(*dirfds), len(threeMillisecondWaits())+1, "opens=%d, want %d", len(*dirfds), len(threeMillisecondWaits())+1)
	if text := err.Error(); !strings.Contains(text, "append") || !strings.Contains(text, "protected path does not exist") {
		t.Fatalf("error %q lacks the operation or the cause", text)
	}
	testassert.True(t, isNotExist(err), "error %v is not a not-exist error", err)
}

func TestOpenAppendFileDoesNotRetryOtherErrors(t *testing.T) {
	dir := t.TempDir()
	dirfds := stubAppendOpen(t, threeMillisecondWaits(), func(int) error { return unix.ELOOP })
	_, err := OpenAppendFile(dir, filepath.Join(dir, "server.log"))
	if err == nil || !strings.Contains(err.Error(), "symlink is not allowed") {
		t.Fatalf("error %v, want the symlink refusal", err)
	}
	testassert.Eq(t, len(*dirfds), 1, "opens=%d, want 1", len(*dirfds))
}

func TestAppendCreateBackoffIsDarwinOnly(t *testing.T) {
	var total time.Duration
	for _, wait := range appendCreateBackoff {
		total += wait
	}
	if runtime.GOOS != "darwin" {
		testassert.Eq(t, len(appendCreateBackoff), 0, "backoff %v on %s, want none", appendCreateBackoff, runtime.GOOS)
		return
	}
	testassert.False(t, len(appendCreateBackoff) == 0 || total > 100*time.Millisecond, "backoff %v adds up to %v, want a non-empty list of at most 100ms", appendCreateBackoff, total)
}

func TestOpenAppendFileRejectsASymlinkLeaf(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "target")
	leaf := filepath.Join(dir, "server.log")
	if err := os.Symlink(target, leaf); err != nil {
		t.Skip(err)
	}
	file, err := OpenAppendFile(dir, leaf)
	if file != nil {
		_ = file.Close()
	}
	if err == nil || !strings.Contains(err.Error(), "symlink is not allowed") {
		t.Fatalf("error %v, want the symlink refusal", err)
	}
	if _, err := os.Lstat(target); !os.IsNotExist(err) {
		t.Fatalf("the link target was created: %v", err)
	}
}

func TestOpenAppendFileRejectsAFIFOLeaf(t *testing.T) {
	dir := t.TempDir()
	leaf := filepath.Join(dir, "server.log")
	if err := unix.Mkfifo(leaf, 0o600); err != nil {
		t.Skip(err)
	}
	type result struct {
		file *AppendFile
		err  error
	}
	done := make(chan result, 1)
	go func() {
		file, err := OpenAppendFile(dir, leaf)
		done <- result{file, err}
	}()
	select {
	case got := <-done:
		if got.file != nil {
			_ = got.file.Close()
			t.Fatal("a FIFO opened as an append file")
		}
		testassert.False(t, got.err == nil || !strings.Contains(got.err.Error(), "task document is not a regular file"), "error %v, want the regular-file refusal", got.err)
	case <-time.After(5 * time.Second):
		t.Fatal("OpenAppendFile blocked on a FIFO")
	}
}

// mixedDirectory builds a directory holding one regular file, one
// subdirectory, a symlink to a file outside the root, a dangling symlink, a
// symlink to a directory and a FIFO without a writer. It returns the root, the
// directory, the outside target and the missing target of the dangling link.
func mixedDirectory(t *testing.T) (root, dir, outside, missing string) {
	t.Helper()
	root = t.TempDir()
	dir = filepath.Join(root, "dir")
	testassert.NoErr(t, os.Mkdir(dir, 0o700))
	testassert.NoErr(t, os.WriteFile(filepath.Join(dir, "file"), []byte("file\n"), 0o600))
	testassert.NoErr(t, os.Mkdir(filepath.Join(dir, "sub"), 0o700))
	outside = filepath.Join(t.TempDir(), "outside.txt")
	testassert.NoErr(t, os.WriteFile(outside, []byte("keep\n"), 0o600))
	testassert.NoErr(t, os.Symlink(outside, filepath.Join(dir, "file-link")))
	missing = filepath.Join(t.TempDir(), "missing")
	testassert.NoErr(t, os.Symlink(missing, filepath.Join(dir, "dangling-link")))
	testassert.NoErr(t, os.Symlink(filepath.Join(dir, "sub"), filepath.Join(dir, "dir-link")))
	if err := unix.Mkfifo(filepath.Join(dir, "pipe"), 0o600); err != nil {
		t.Skipf("mkfifo unavailable: %v", err)
	}
	return root, dir, outside, missing
}

// ListDirectoryWithLinks reports every member of a directory that holds
// links and a FIFO, never follows or opens a link, and never blocks on the
// FIFO.
func TestListDirectoryWithLinksReportsEveryMemberKind(t *testing.T) {
	root, dir, outside, missing := mixedDirectory(t)
	type result struct {
		entries []DirEntry
		err     error
	}
	done := make(chan result, 1)
	go func() {
		entries, err := ListDirectoryWithLinks(root, dir)
		done <- result{entries, err}
	}()
	var got result
	select {
	case got = <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("the listing blocked past the bound")
	}
	testassert.Nil(t, got.err, "listing failed: %v", got.err)
	testassert.Eq(t, len(got.entries), 6, "got %d entries, want 6: %v", len(got.entries), got.entries)
	want := map[string]Kind{
		"file":          KindFile,
		"sub":           KindDirectory,
		"file-link":     KindLink,
		"dangling-link": KindLink,
		"dir-link":      KindLink,
		"pipe":          KindOther,
	}
	kinds := map[string]Kind{}
	for _, entry := range got.entries {
		kinds[entry.Name] = entry.Kind
	}
	for name, kind := range want {
		testassert.Eq(t, kinds[name], kind, "%s: kind %q, want %q (all: %v)", name, kinds[name], kind, got.entries)
	}
	data, err := os.ReadFile(outside)
	testassert.False(t, err != nil || string(data) != "keep\n", "the link target changed: %q %v", data, err)
	testassert.ErrIs(t, testassert.ErrOf(os.Lstat(missing)), os.ErrNotExist, "the dangling link target appeared")
}

// ListDirectory keeps refusing a directory that holds a link.
func TestListDirectoryStillRejectsLinks(t *testing.T) {
	root, dir, _, _ := mixedDirectory(t)
	if _, err := ListDirectory(root, dir); !errors.Is(err, ErrUnsafe) {
		t.Fatalf("ListDirectory error = %v, want ErrUnsafe", err)
	}
}

// The directory being listed is opened without following links like every
// other path in this package; a missing directory reports not-exist.
func TestListDirectoryWithLinksRejectsALinkedOrMissingDirectory(t *testing.T) {
	root := t.TempDir()
	real := filepath.Join(root, "real")
	testassert.NoErr(t, os.Mkdir(real, 0o700))
	linked := filepath.Join(root, "linked")
	testassert.NoErr(t, os.Symlink(real, linked))
	if _, err := ListDirectoryWithLinks(root, linked); !errors.Is(err, ErrUnsafe) {
		t.Fatalf("linked directory error = %v, want ErrUnsafe", err)
	}
	if _, err := ListDirectoryWithLinks(root, filepath.Join(root, "missing")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing directory error = %v, want not-exist", err)
	}
}

// A private write replaces a wider file with one that is 0600, and the replacement is 0600
// before the rename publishes it.
func TestWriteTextAtomicPrivateNarrowsBeforeRename(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "secret.json")
	testassert.NoErr(t, os.WriteFile(path, []byte("old\n"), 0o644))
	testassert.NoErr(t, os.Chmod(path, 0o644))
	var seen []uint32
	beforePublish = func(parentFD int, tempName string) {
		var st unix.Stat_t
		if err := unix.Fstatat(parentFD, tempName, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
			t.Errorf("stat temp: %v", err)
			return
		}
		seen = append(seen, uint32(st.Mode&0o777))
	}
	t.Cleanup(func() { beforePublish = nil })
	testassert.NoErr(t, WriteTextAtomicPrivate(root, path, "new\n", true))
	testassert.False(t, len(seen) != 1 || seen[0] != 0o600, "modes before the rename: %o", seen)
	st, err := os.Stat(path)
	testassert.NoErr(t, err)
	testassert.Eq(t, st.Mode().Perm(), 0o600, "mode=%o", st.Mode().Perm())
	testassert.NoErr(t, // The ordinary private write keeps the mode of the file it replaces.
		os.Chmod(path, 0o644))
	testassert.NoErr(t, WriteTextAtomic(root, path, "kept\n", true))
	if st, _ := os.Stat(path); st.Mode().Perm() != 0o644 {
		t.Fatalf("WriteTextAtomic changed the mode to %o", st.Mode().Perm())
	}
}

// A new private file is 0600, an exclusive write refuses an existing file, and a symlink at the
// path is refused without writing through it.
func TestWriteTextAtomicPrivateCreatesAndRefusesSymlink(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "key")
	testassert.NoErr(t, WriteTextAtomicPrivate(root, path, "k\n", false))
	if st, _ := os.Stat(path); st.Mode().Perm() != 0o600 {
		t.Fatalf("mode=%o", st.Mode().Perm())
	}
	testassert.ErrIs(t, WriteTextAtomicPrivate(root, path, "other\n", false), os.ErrExist, "exclusive write over an existing file")
	target := filepath.Join(t.TempDir(), "target")
	testassert.NoErr(t, os.WriteFile(target, []byte("target\n"), 0o644))
	link := filepath.Join(root, "link")
	testassert.NoErr(t, os.Symlink(target, link))
	testassert.ErrIs(t, WriteTextAtomicPrivate(root, link, "x\n", true), ErrUnsafe, "write through a symlink")
	if data, _ := os.ReadFile(target); string(data) != "target\n" {
		t.Fatalf("the symlink target changed: %q", data)
	}
}

// A FIFO or another special file must fail the open instead of blocking the
// reader: the leaf opens non-blocking and requireRegular rejects it.
func TestOpenRegularFileIfExistsRejectsFIFOWithoutBlocking(t *testing.T) {
	dir := t.TempDir()
	fifo := filepath.Join(dir, "pipe")
	if err := unix.Mkfifo(fifo, 0o600); err != nil {
		t.Skip(err)
	}
	done := make(chan error, 1)
	go func() {
		file, err := OpenRegularFileIfExists(dir, fifo)
		if file != nil {
			_ = file.Close()
		}
		done <- err
	}()
	select {
	case err := <-done:
		testassert.Err(t, err, "FIFO must not open as a regular file")
	case <-time.After(5 * time.Second):
		t.Fatal("FIFO open blocked past the bound")
	}
}

// requireFIFORefusal runs op against a FIFO without a writer: it must fail
// within the bound and leave the FIFO where it was.
func requireFIFORefusal(t *testing.T, op func(root, path string) error) {
	t.Helper()
	dir := t.TempDir()
	fifo := filepath.Join(dir, "pipe")
	if err := unix.Mkfifo(fifo, 0o600); err != nil {
		t.Skip(err)
	}
	done := make(chan error, 1)
	go func() { done <- op(dir, fifo) }()
	select {
	case err := <-done:
		testassert.Err(t, err, "a FIFO target was accepted as a regular file")
	case <-time.After(2 * time.Second):
		t.Fatal("the FIFO open blocked past the bound")
	}
	var st unix.Stat_t
	testassert.NoErr(t, unix.Lstat(fifo, &st), "the FIFO is gone")
	testassert.Eq(t, st.Mode&unix.S_IFMT, unix.S_IFIFO, "%s is no longer a FIFO: mode %o", fifo, st.Mode)
}

func TestWriteTextAtomicRefusesFIFOTargetWithoutBlocking(t *testing.T) {
	requireFIFORefusal(t, func(root, path string) error {
		return WriteTextAtomic(root, path, "replacement\n", true)
	})
}

func TestRemoveRegularFileIfExistsRefusesFIFOWithoutBlocking(t *testing.T) {
	requireFIFORefusal(t, func(root, path string) error {
		_, err := RemoveRegularFileIfExists(root, path)
		return err
	})
}

func TestReadRegularFileRefusesFIFOWithoutBlocking(t *testing.T) {
	requireFIFORefusal(t, func(root, path string) error {
		_, err := ReadRegularFile(root, path)
		return err
	})
}

// TestWriteTextAtomicSameClockWritersUseDistinctTempNames reproduces two
// writers of one process that read the same clock value, as on macOS, whose
// clock counts microseconds: the first writer's temporary sibling is still in
// place when the second one creates its own. The second write must not fail
// with "protected path already exists", and it must not touch the first
// writer's temporary file.
func TestWriteTextAtomicSameClockWritersUseDistinctTempNames(t *testing.T) {
	previous := unixNano
	unixNano = func() int64 { return 1_789_464_141_307_356_000 }
	t.Cleanup(func() { unixNano = previous })

	root := t.TempDir()
	target := filepath.Join(root, "projects", "p", "project.json")
	testassert.NoErr(t, EnsurePrivateDirectory(root, filepath.Dir(target), true))
	inFlight := filepath.Join(filepath.Dir(target), tempSiblingName(filepath.Base(target)))
	testassert.NoErr(t, os.WriteFile(inFlight, []byte("first writer\n"), 0o600))
	testassert.NoErr(t, WriteTextAtomic(root, target, "second writer\n", false), "write beside a same-clock temporary file")
	if data, err := os.ReadFile(target); err != nil || string(data) != "second writer\n" {
		t.Fatalf("target = %q, %v", data, err)
	}
	if data, err := os.ReadFile(inFlight); err != nil || string(data) != "first writer\n" {
		t.Fatalf("first writer's temporary file = %q, %v", data, err)
	}

	// internal/board recognizes interrupted writes by this name shape.
	shape := regexp.MustCompile(`^\.project\.json\.[1-9][0-9]{0,9}\.[1-9][0-9]{0,18}\.tmp$`)
	if name := tempSiblingName("project.json"); !shape.MatchString(name) {
		t.Fatalf("temporary name %q lost the remnant shape", name)
	}
}

func TestIsSharingViolationIsAlwaysFalseOnPOSIX(t *testing.T) {
	for _, err := range []error{nil, errors.New("busy"), unix.EBUSY, unix.EACCES, &pathError{Op: "open", Path: "x", Err: unix.ETXTBSY}} {
		testassert.False(t, IsSharingViolation(err), "POSIX has no share modes, but %v was reported as a sharing violation", err)
	}
}

func unixUmask(mask int) int { return syscall.Umask(mask) }
