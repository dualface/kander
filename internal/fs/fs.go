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

	readScratchSize = 32 * 1024

	readPreSizeLimit = 8 * 1024 * 1024
)

var ErrUnsafe = errors.New("unsafe path")

var ErrTempCleanup = errors.New("private temporary directory cleanup failed")

type Kind string

const (
	KindFile      Kind = "file"
	KindDirectory Kind = "directory"
	KindOther     Kind = "other"
	KindLink      Kind = "link"
)

type DirEntry struct {
	Name string
	Kind Kind
}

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

type ExclusiveLock struct {
	file *os.File
}

func LockSharedContext(ctx context.Context, file *os.File) (*ExclusiveLock, error) {
	return lockContext(ctx, file, true)
}

func LockExclusiveContext(ctx context.Context, file *os.File) (*ExclusiveLock, error) {
	return lockContext(ctx, file, false)
}

func TryLockExclusive(file *os.File) (*ExclusiveLock, bool, error) { return tryLockOnce(file, false) }

func TryLockShared(file *os.File) (*ExclusiveLock, bool, error) { return tryLockOnce(file, true) }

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

type AppendFile struct {
	*os.File
}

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

type TempDir struct {
	Path string
	impl tempDirImpl
}

func (d *TempDir) Close() error {
	if d == nil || d.impl == nil {
		return nil
	}
	err := d.impl.close()
	d.impl = nil
	return err
}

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

type DirectoryWriter struct {
	path string
	impl directoryWriterImpl
}

func (w *DirectoryWriter) Path() string { return w.path }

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
	kindAnyWithReparse
)

type writeStyle int

const (
	writePrivate writeStyle = iota
	writePrivateStrict
	writeInherited
	writeExecutableInherited
)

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

func WriteTextAtomic(root, path, text string, replace bool) error {
	return writeBytesAtomic(root, path, []byte(text), replace, writePrivate)
}

func WriteBytesAtomic(root, path string, data []byte, replace bool) error {
	return writeBytesAtomic(root, path, data, replace, writePrivate)
}

func WriteTextAtomicPrivate(root, path, text string, replace bool) error {
	return writeBytesAtomic(root, path, []byte(text), replace, writePrivateStrict)
}

func WriteTextAtomicInherited(root, path, text string, replace bool) error {
	return writeBytesAtomic(root, path, []byte(text), replace, writeInherited)
}

func WriteBytesAtomicInherited(root, path string, data []byte, replace bool) error {
	return writeBytesAtomic(root, path, data, replace, writeInherited)
}

func WriteExecutableAtomicInherited(root, path string, data []byte, replace bool) error {
	return writeBytesAtomic(root, path, data, replace, writeExecutableInherited)
}

func itoa(v int) string     { return strconv.Itoa(v) }
func itoa64(v int64) string { return strconv.FormatInt(v, 10) }

var unixNano = func() int64 { return time.Now().UnixNano() }

var lastTempStamp atomic.Int64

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

func acquireReadScratch() *[]byte { return readScratchPool.Get().(*[]byte) }

func releaseReadScratch(buf *[]byte) {
	if buf == nil {
		return
	}
	if *buf = (*buf)[:cap(*buf)]; cap(*buf) == readScratchSize {
		readScratchPool.Put(buf)
	}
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

var renameBackoff = []time.Duration{10 * time.Millisecond, 20 * time.Millisecond, 40 * time.Millisecond, 80 * time.Millisecond, 160 * time.Millisecond, 320 * time.Millisecond}

func nextRenameWait(backoff []time.Duration, attempt int, busy bool) (time.Duration, bool) {
	if !busy || attempt >= len(backoff) {
		return 0, false
	}
	return backoff[attempt], true
}

var syncWorkers = min(8, runtime.GOMAXPROCS(0))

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

func treePaths(dir string, rels []string) []string {
	paths := make([]string, len(rels))
	for i, rel := range rels {
		paths[i] = filepath.Join(dir, filepath.FromSlash(rel))
	}
	return paths
}
