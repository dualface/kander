// Package fs is Kander's cross-platform safe file boundary.
//
// On POSIX it opens component by component with openat and O_NOFOLLOW, creates private files 0600 and private directories 0700,
// takes blocking exclusive locks with flock, and replaces atomically with rename/os.replace-equivalent semantics.
// On Windows it rejects every reparse point component by component from the volume/UNC anchor and performs reads, writes,
// atomic replacement and locking through validated handles; a private object gets a protected DACL owned solely by the current user
// at creation time, never published with inherited ACLs and tightened afterwards. Any failure of a safe backend is reported explicitly,
// never silently downgraded to the ordinary path API.
package fs

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
)

const (
	privateFileMode       os.FileMode = 0o600
	privateDirMode        os.FileMode = 0o700
	inheritedDirMode      os.FileMode = 0o777
	tempCleanupMaxDepth               = 64
	tempCleanupMaxEntries             = 4096
	tempCleanupMaxPasses              = 16
	tempNameAttempts                  = 128

	// readScratchSize is the pooled per-read scratch length. Card bodies are
	// typically a few KiB; a 1 MiB buffer per read dominated allocation in the
	// TUI refresh path without changing I/O semantics.
	readScratchSize = 32 * 1024

	// readPreSizeLimit caps destination pre-allocation from stat size. Larger
	// files still read to EOF; they just grow the destination in chunks.
	readPreSizeLimit = 8 * 1024 * 1024
)

// ErrUnsafe means the path escaped its boundary, contains a reparse point or symlink, or the final object type violates the contract.
var ErrUnsafe = errors.New("unsafe path")

// ErrTempCleanup means a private temporary directory could not be fully cleaned up through its pinned handle.
var ErrTempCleanup = errors.New("private temporary directory cleanup failed")

// Kind is the type of a direct member as enumerated without following links.
type Kind string

const (
	KindFile      Kind = "file"
	KindDirectory Kind = "directory"
	KindOther     Kind = "other"
	// KindLink is a symlink (POSIX) or any reparse point (Windows: symlinks, junctions and the like).
	// Only ListDirectoryWithLinks reports it; ListDirectory refuses such a member instead.
	KindLink Kind = "link"
)

// DirEntry is a direct member returned by ListDirectory or ListDirectoryWithLinks. Callers must still open the leaf object through this package's primitives.
type DirEntry struct {
	Name string
	Kind Kind
}

// Identity is the stable identity of a pinned object. POSIX uses Dev/Ino; Windows uses Volume and FileIndex.
type Identity struct {
	Dev       uint64
	Ino       uint64
	Volume    uint32
	FileIndex uint64
}

func (id Identity) equal(other Identity) bool {
	return id.Dev == other.Dev && id.Ino == other.Ino && id.Volume == other.Volume && id.FileIndex == other.FileIndex
}

type pathError struct {
	Op   string
	Path string
	Err  error
}

func (e *pathError) Error() string {
	if e.Path == "" {
		return e.Op + ": " + e.Err.Error()
	}
	return e.Op + " " + e.Path + ": " + e.Err.Error()
}

func (e *pathError) Unwrap() error { return e.Err }

func failClosed(op, path, msg string) error {
	return &pathError{Op: op, Path: path, Err: fmt.Errorf("%w: %s", ErrUnsafe, msg)}
}

func wrap(op, path string, err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, ErrUnsafe) || errors.Is(err, ErrTempCleanup) {
		if _, ok := err.(*pathError); ok {
			return err
		}
		return &pathError{Op: op, Path: path, Err: err}
	}
	return &pathError{Op: op, Path: path, Err: err}
}

func existError(op, path, msg string) error {
	return &pathError{Op: op, Path: path, Err: fmt.Errorf("%s: %w", msg, os.ErrExist)}
}

func notExistError(op, path, msg string) error {
	return &pathError{Op: op, Path: path, Err: fmt.Errorf("%s: %w", msg, os.ErrNotExist)}
}

func isNotExist(err error) bool { return errors.Is(err, os.ErrNotExist) }
func isExist(err error) bool    { return errors.Is(err, os.ErrExist) }

// ExclusiveLock is a cross-process blocking exclusive lock. Unlock must be paired with it.
type ExclusiveLock struct {
	file *os.File
}

// LockSharedContext waits for a shared lock without leaving a blocked worker.
// Cancellation bounds lock contention; opening files and kernel I/O remain OS-bound.
func LockSharedContext(ctx context.Context, file *os.File) (*ExclusiveLock, error) {
	return lockContext(ctx, file, true)
}

// LockExclusiveContext cancels contention without leaving a blocked worker.
func LockExclusiveContext(ctx context.Context, file *os.File) (*ExclusiveLock, error) {
	return lockContext(ctx, file, false)
}

// TryLockExclusive tries the exclusive lock once and never waits. The bool is
// false, with a nil error, when another handle holds the lock.
func TryLockExclusive(file *os.File) (*ExclusiveLock, bool, error) {
	return tryLockOnce(file, false)
}

// TryLockShared tries the shared lock once and never waits. The bool is false,
// with a nil error, when another handle holds the lock exclusively.
func TryLockShared(file *os.File) (*ExclusiveLock, bool, error) {
	return tryLockOnce(file, true)
}

func tryLockOnce(file *os.File, shared bool) (*ExclusiveLock, bool, error) {
	if file == nil {
		return nil, false, wrap("lock", "", os.ErrInvalid)
	}
	locked, err := tryContextLock(file, shared)
	if err != nil {
		return nil, false, wrap("lock", file.Name(), err)
	}
	if !locked {
		return nil, false, nil
	}
	return &ExclusiveLock{file: file}, true, nil
}

func lockContext(ctx context.Context, file *os.File, shared bool) (*ExclusiveLock, error) {
	if file == nil {
		return nil, wrap("lock", "", os.ErrInvalid)
	}
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		locked, err := tryContextLock(file, shared)
		if err != nil {
			return nil, wrap("lock", file.Name(), err)
		}
		if locked {
			return &ExclusiveLock{file: file}, nil
		}
		timer := time.NewTimer(10 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, ctx.Err()
		case <-timer.C:
		}
	}
}

// AppendFile is an append stream on a pinned leaf handle. Close syncs before closing.
type AppendFile struct {
	*os.File
}

// Close syncs before closing, matching the fsync-on-exit behavior of onevoke.
func (f *AppendFile) Close() error {
	if f == nil || f.File == nil {
		return nil
	}
	syncErr := f.File.Sync()
	closeErr := f.File.Close()
	f.File = nil
	if syncErr != nil {
		return syncErr
	}
	return closeErr
}

// AppendUniqueLine appends one deduplicated line through a single pinned leaf handle, leaving existing ACLs/modes untouched.
// It is meant for neutral objects such as the Git exclude. Lines are matched by exact full-line comparison, excluding the newline.
func AppendUniqueLine(root, path, line string) error {
	file, err := OpenAppendFile(root, path)
	if err != nil {
		return err
	}
	defer file.Close()
	lock, err := LockExclusive(file.File)
	if err != nil {
		return err
	}
	defer lock.Unlock()
	if _, err := file.Seek(0, 0); err != nil {
		return wrap("seek", path, err)
	}
	data, err := io.ReadAll(file)
	if err != nil {
		return wrap("read", path, err)
	}
	normalized := bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n"))
	for existing := range bytes.SplitSeq(normalized, []byte("\n")) {
		if string(existing) == line {
			return nil
		}
	}
	addition := line + "\n"
	if len(data) > 0 && !bytes.HasSuffix(data, []byte("\n")) {
		addition = "\n" + addition
	}
	if _, err := file.Write([]byte(addition)); err != nil {
		return wrap("write", path, err)
	}
	return nil
}

// TempDir is a private temporary directory with a pinned identity. Close cleans it up through the same root handle.
// POSIX unlinks a symlink member as a non-directory (removing the link only); Windows fails the close on any reparse point.
type TempDir struct {
	Path string
	impl tempDirImpl
}

// Close cleans up and removes the temporary directory.
func (d *TempDir) Close() error {
	if d == nil || d.impl == nil {
		return nil
	}
	err := d.impl.close()
	d.impl = nil
	return err
}

// GrantLocalGroupRead adds a read-only access entry for each named local group to the directory and to every
// entry currently inside it; directories also pass the entry on to objects created in them later. Only Windows
// changes anything: a name must resolve to a local group of this machine's account domain, builtin and
// well-known groups are rejected, and a name that does not resolve is skipped. The current user's full control
// and the protected DACL stay unchanged. Other platforms return nil.
func (d *TempDir) GrantLocalGroupRead(groups []string) error {
	if d == nil || d.impl == nil || len(groups) == 0 {
		return nil
	}
	return d.impl.grantLocalGroupRead(groups)
}

type tempDirImpl interface {
	close() error
	grantLocalGroupRead(groups []string) error
}

// DirectoryWriter creates new files in one pinned directory. It writes each
// file once, without a temporary file and without flushing it: it is meant
// for a private, single-use tree that the caller makes durable as a whole
// with SyncTree before anything relies on it. A file that already exists is
// never replaced. Methods may be called from several goroutines.
type DirectoryWriter struct {
	path string
	impl directoryWriterImpl
}

// Path is the directory the writer creates files in.
func (w *DirectoryWriter) Path() string { return w.path }

// Close releases the directory handle.
func (w *DirectoryWriter) Close() error {
	if w == nil || w.impl == nil {
		return nil
	}
	err := w.impl.close()
	w.impl = nil
	return err
}

type objectKind int

const (
	kindAny objectKind = iota
	kindFile
	kindDirectory
	// kindAnyWithReparse accepts a reparse-point leaf opened without following it.
	// Only removal and the attribute probe of ListDirectoryWithLinks use it; every other open keeps rejecting reparse points.
	kindAnyWithReparse
)

// writeStyle controls creation permissions and existing-file mode handling across platforms.
type writeStyle int

const (
	writePrivate writeStyle = iota
	writePrivateStrict
	writeInherited
	writeExecutableInherited
)

// ReadRegularFileIfExists reads an optional regular file; only genuine absence yields (nil, false).
func ReadRegularFileIfExists(root, path string) ([]byte, bool, error) {
	data, err := ReadRegularFile(root, path)
	if isNotExist(err) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return data, true, nil
}

// DirectoryExists safely tells a missing directory apart from a symlink/reparse point or a type error.
func DirectoryExists(root, path string) (bool, error) {
	_, err := DirectoryIdentity(root, path)
	if isNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

// WriteTextAtomic atomically writes UTF-8 text relative to a pinned parent directory.
// With replace=false it claims the new entry exclusively and fails when it already exists.
func WriteTextAtomic(root, path, text string, replace bool) error {
	return writeBytesAtomic(root, path, []byte(text), replace, writePrivate)
}

// WriteTextAtomicPrivate is WriteTextAtomic for a file that is private on every write: the
// replacement is private (0600 on POSIX, protected DACL on Windows) before it is renamed into
// place, whatever mode or ACL the file it replaces had, so the path never shows wider access.
func WriteTextAtomicPrivate(root, path, text string, replace bool) error {
	return writeBytesAtomic(root, path, []byte(text), replace, writePrivateStrict)
}

// WriteTextAtomicInherited keeps the existing file mode/ACL and creates new files with inherited permissions.
func WriteTextAtomicInherited(root, path, text string, replace bool) error {
	return writeBytesAtomic(root, path, []byte(text), replace, writeInherited)
}

// WriteBytesAtomicInherited writes arbitrary bytes with inherited permissions.
func WriteBytesAtomicInherited(root, path string, data []byte, replace bool) error {
	return writeBytesAtomic(root, path, data, replace, writeInherited)
}

// WriteExecutableAtomicInherited writes a replacement executable with inherited permissions
// (0755/umask and execute bits added on POSIX; inherited ACLs on Windows).
func WriteExecutableAtomicInherited(root, path string, data []byte, replace bool) error {
	return writeBytesAtomic(root, path, data, replace, writeExecutableInherited)
}

func itoa(v int) string     { return strconv.Itoa(v) }
func itoa64(v int64) string { return strconv.FormatInt(v, 10) }

// unixNano is the clock of the temporary sibling names. Tests replace it to
// reproduce two writers that read the same clock value.
var unixNano = func() int64 { return time.Now().UnixNano() }

// lastTempStamp is the stamp tempSiblingName handed out last in this process.
var lastTempStamp atomic.Int64

// nextTempStamp returns the clock in nanoseconds, raised above every stamp
// this process handed out before. The clock alone is not unique: macOS counts
// microseconds and Windows has coarse timer ticks, so concurrent writers of
// one process can read the same value and collide on the exclusive temp create.
func nextTempStamp() int64 {
	for {
		last := lastTempStamp.Load()
		stamp := unixNano()
		if stamp <= last {
			stamp = last + 1
		}
		if lastTempStamp.CompareAndSwap(last, stamp) {
			return stamp
		}
	}
}

// tempSiblingName names the temporary sibling of name as
// "." + name + "." + pid + "." + stamp + ".tmp"; internal/board recognizes an
// interrupted write by this shape. The pid separates processes and the stamp
// separates the writers of one process.
func tempSiblingName(name string) string {
	return "." + name + "." + itoa(os.Getpid()) + "." + itoa64(nextTempStamp()) + ".tmp"
}

func randomHex(n int) string {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		return itoa64(unixNano())
	}
	return hex.EncodeToString(buf)
}

var readScratchPool = sync.Pool{
	New: func() any {
		buf := make([]byte, readScratchSize)
		return &buf
	},
}

func acquireReadScratch() *[]byte {
	return readScratchPool.Get().(*[]byte)
}

func releaseReadScratch(buf *[]byte) {
	if buf == nil {
		return
	}
	*buf = (*buf)[:cap(*buf)]
	if cap(*buf) != readScratchSize {
		return
	}
	readScratchPool.Put(buf)
}

func destForSize(size int64) []byte {
	if size <= 0 {
		return nil
	}
	n := min(size, readPreSizeLimit)
	if int64(int(n)) != n {
		return nil
	}
	return make([]byte, 0, int(n))
}

func copyFileBytes(dst io.Writer, src io.Reader, limit int64) (int64, error) {
	scratch := acquireReadScratch()
	defer releaseReadScratch(scratch)
	return io.CopyBuffer(dst, io.LimitReader(src, limit), *scratch)
}

// renameBackoff lists the waits between the attempts of a rename that another handle keeps busy. The waits add up to
// 630ms, so a persistently busy target fails after well under a second. Tests may replace it with a shorter list.
var renameBackoff = []time.Duration{
	10 * time.Millisecond,
	20 * time.Millisecond,
	40 * time.Millisecond,
	80 * time.Millisecond,
	160 * time.Millisecond,
	320 * time.Millisecond,
}

// nextRenameWait decides what follows the failed attempt with the zero-based index attempt. Only a busy failure is
// retried, and only while the backoff list has a wait left; the wait is the entry for that attempt.
func nextRenameWait(backoff []time.Duration, attempt int, busy bool) (time.Duration, bool) {
	if !busy || attempt >= len(backoff) {
		return 0, false
	}
	return backoff[attempt], true
}

// syncWorkers bounds the parallel flushes of SyncTree where the platform has
// no file system wide flush.
var syncWorkers = min(8, runtime.GOMAXPROCS(0))

// eachParallel runs fn for every item on a bounded number of goroutines and
// returns the first error. Items not yet started when an error occurs are
// skipped.
func eachParallel(items []string, fn func(string) error) error {
	work := make(chan string)
	var (
		wg    sync.WaitGroup
		once  sync.Once
		first error
		stop  = make(chan struct{})
	)
	for range syncWorkers {
		wg.Go(func() {
			for item := range work {
				if err := fn(item); err != nil {
					once.Do(func() {
						first = err
						close(stop)
					})
				}
			}
		})
	}
feed:
	for _, item := range items {
		select {
		case work <- item:
		case <-stop:
			break feed
		}
	}
	close(work)
	wg.Wait()
	return first
}

// treePaths joins slash-separated paths relative to dir.
func treePaths(dir string, rels []string) []string {
	paths := make([]string, len(rels))
	for i, rel := range rels {
		paths[i] = filepath.Join(dir, filepath.FromSlash(rel))
	}
	return paths
}
