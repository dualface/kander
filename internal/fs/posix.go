//go:build unix

package fs

import (
	"io"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/sys/unix"
)

func openFlags(extra int) int {
	return extra | unix.O_CLOEXEC | unix.O_NOFOLLOW
}

func openRootDir(path string) (int, error) {
	fd, err := unix.Open(path, openFlags(unix.O_RDONLY|unix.O_DIRECTORY), 0)
	if err != nil {
		if isSymlinkErr(err) {
			return -1, failClosed("open", path, "symlink is not allowed")
		}
		return -1, wrap("open", path, err)
	}
	return fd, nil
}

// appendOpenat opens the leaf of OpenAppendFile. Only tests replace it.
var appendOpenat = openat

func openat(dirfd int, name string, flags int, mode uint32) (int, error) {
	fd, err := unix.Openat(dirfd, name, openFlags(flags), mode)
	if err != nil {
		return -1, err
	}
	return fd, nil
}

func isSymlinkErr(err error) bool {
	return err == unix.ELOOP || err == unix.ENOTDIR
}

func mapOpenErr(op, path string, err error) error {
	if err == nil {
		return nil
	}
	if isSymlinkErr(err) {
		return failClosed(op, path, "symlink is not allowed")
	}
	if err == unix.ENOENT {
		return notExistError(op, path, "protected path does not exist")
	}
	if err == unix.EEXIST {
		return existError(op, path, "protected path already exists")
	}
	return wrap(op, path, err)
}

type posixParent struct {
	path     string
	parentFD int
	name     string
}

func openPosixDirChain(rootAbs, candidate string, parts []string) (int, error) {
	dirfd, err := openRootDir(rootAbs)
	if err != nil {
		return -1, mapOpenErr("open", rootAbs, err)
	}
	for _, part := range parts {
		next, err := openat(dirfd, part, unix.O_RDONLY|unix.O_DIRECTORY, 0)
		unix.Close(dirfd)
		if err != nil {
			return -1, mapOpenErr("openat", candidate, err)
		}
		dirfd = next
	}
	return dirfd, nil
}

func openPosixParent(root, path string) (*posixParent, error) {
	rootAbs, candidate, parts, err := relativeParts(root, path)
	if err != nil {
		return nil, err
	}
	if len(parts) == 0 {
		return nil, failClosed("open", candidate, "protected path cannot be the root")
	}
	dirfd, err := openPosixDirChain(rootAbs, candidate, parts[:len(parts)-1])
	if err != nil {
		return nil, err
	}
	return &posixParent{path: candidate, parentFD: dirfd, name: parts[len(parts)-1]}, nil
}

func (p *posixParent) close() {
	if p != nil && p.parentFD >= 0 {
		unix.Close(p.parentFD)
		p.parentFD = -1
	}
}

type posixDir struct {
	path string
	fd   int
}

func openPosixDirectory(root, path string) (*posixDir, error) {
	rootAbs, candidate, parts, err := relativeParts(root, path)
	if err != nil {
		return nil, err
	}
	dirfd, err := openPosixDirChain(rootAbs, candidate, parts)
	if err != nil {
		return nil, err
	}
	return &posixDir{path: candidate, fd: dirfd}, nil
}

func (d *posixDir) close() {
	if d != nil && d.fd >= 0 {
		unix.Close(d.fd)
		d.fd = -1
	}
}

func requireRegular(fd int, path string) error {
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return wrap("fstat", path, err)
	}
	if st.Mode&unix.S_IFMT != unix.S_IFREG {
		return failClosed("fstat", path, "task document is not a regular file")
	}
	return nil
}

func posixIdentity(fd int) (Identity, error) {
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return Identity{}, err
	}
	return Identity{Dev: uint64(st.Dev), Ino: uint64(st.Ino)}, nil
}

func posixFileSize(fd int) int64 {
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil || st.Size <= 0 {
		return 0
	}
	return st.Size
}

func readFD(fd int) ([]byte, error) {
	scratch := acquireReadScratch()
	defer releaseReadScratch(scratch)
	buf := *scratch
	chunks := destForSize(posixFileSize(fd))
	for {
		n, err := unix.Read(fd, buf)
		if n > 0 {
			chunks = append(chunks, buf[:n]...)
		}
		if err != nil {
			return nil, err
		}
		if n == 0 {
			return chunks, nil
		}
	}
}

func writeFD(fd int, data []byte) error {
	if err := writeAllFD(fd, data); err != nil {
		return err
	}
	return unix.Fsync(fd)
}

// writeAllFD writes data without flushing it to stable storage.
func writeAllFD(fd int, data []byte) error {
	for len(data) > 0 {
		n, err := unix.Write(fd, data)
		if n > 0 {
			data = data[n:]
		}
		if err != nil {
			return err
		}
		if n == 0 {
			return unix.EIO
		}
	}
	return nil
}

// openPosixRegular pins the parent chain, opens the leaf with flags (preserving
// O_NONBLOCK when requested so writerless FIFOs fail requireRegular immediately),
// and validates that the leaf is a regular file. When optional is true, a missing
// parent or leaf returns (-1, "", nil).
func openPosixRegular(root, path, op string, flags int, optional bool) (int, string, error) {
	parent, err := openPosixParent(root, path)
	if err != nil {
		if optional && isNotExist(err) {
			return -1, "", nil
		}
		return -1, "", err
	}
	defer parent.close()
	fd, err := openat(parent.parentFD, parent.name, flags, 0)
	if err != nil {
		if optional && err == unix.ENOENT {
			return -1, "", nil
		}
		return -1, "", mapOpenErr(op, parent.path, err)
	}
	if err := requireRegular(fd, parent.path); err != nil {
		unix.Close(fd)
		return -1, "", err
	}
	return fd, parent.path, nil
}

// ReadRegularFile reads a regular file relative to a protected root without following links.
// The leaf opens non-blocking so a FIFO or another special file fails
// requireRegular instead of hanging the caller; O_NONBLOCK is a no-op on
// regular files.
func ReadRegularFile(root, path string) ([]byte, error) {
	fd, resolved, err := openPosixRegular(root, path, "read", unix.O_RDONLY|unix.O_NONBLOCK, false)
	if err != nil {
		return nil, err
	}
	defer unix.Close(fd)
	data, err := readFD(fd)
	if err != nil {
		return nil, wrap("read", resolved, err)
	}
	return data, nil
}

// RegularFileExists detects a regular file with a non-blocking no-follow open, so a FIFO cannot hang it.
func RegularFileExists(root, path string) (bool, error) {
	fd, _, err := openPosixRegular(root, path, "exists", unix.O_RDONLY|unix.O_NONBLOCK, true)
	if err != nil || fd < 0 {
		return false, err
	}
	unix.Close(fd)
	return true, nil
}

// OpenRegularFileIfExists safely opens an optional regular file. Absence returns (nil, nil).
// The leaf opens non-blocking so a FIFO or another special file fails
// requireRegular instead of hanging the caller; O_NONBLOCK is a no-op on the
// regular files this function returns.
func OpenRegularFileIfExists(root, path string) (*os.File, error) {
	fd, resolved, err := openPosixRegular(root, path, "open", unix.O_RDONLY|unix.O_NONBLOCK, true)
	if err != nil || fd < 0 {
		return nil, err
	}
	return os.NewFile(uintptr(fd), resolved), nil
}

// OpenWritableRegularFile opens an existing regular file for overwriting relative to a protected root, without following links.
func OpenWritableRegularFile(root, path string) (*os.File, error) {
	fd, resolved, err := openPosixRegular(root, path, "open", unix.O_WRONLY, false)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(fd), resolved), nil
}

// OpenSharedRegularFileIfExists is OpenRegularFileIfExists for a file that
// other handles keep open for writing. POSIX has no share modes, so the two are
// the same; on Windows the handle shares write access.
func OpenSharedRegularFileIfExists(root, path string) (*os.File, error) {
	return OpenRegularFileIfExists(root, path)
}

// OpenSharedWritableRegularFile is OpenWritableRegularFile for a file that
// other handles keep open for writing; see OpenSharedRegularFileIfExists.
func OpenSharedWritableRegularFile(root, path string) (*os.File, error) {
	return OpenWritableRegularFile(root, path)
}

// MakeRegularFileReadOnly sets a regular file to 0400 through an already validated handle.
func MakeRegularFileReadOnly(root, path string) error {
	fd, resolved, err := openPosixRegular(root, path, "open", unix.O_RDONLY, false)
	if err != nil {
		return err
	}
	defer unix.Close(fd)
	if err := unix.Fchmod(fd, 0o400); err != nil {
		return wrap("fchmod", resolved, err)
	}
	return nil
}

// CopyRegularFile copies at most limit bytes without following links.
func CopyRegularFile(dst io.Writer, root, path string, limit int64) (int64, error) {
	fd, resolved, err := openPosixRegular(root, path, "read", unix.O_RDONLY|unix.O_NONBLOCK, false)
	if err != nil {
		return 0, err
	}
	f := os.NewFile(uintptr(fd), resolved)
	defer f.Close()
	return copyFileBytes(dst, f, limit)
}

func createRegularFile(root, path string, mode uint32, private bool) (*os.File, error) {
	parent, err := openPosixParent(root, path)
	if err != nil {
		return nil, err
	}
	defer parent.close()
	fd, err := openat(parent.parentFD, parent.name, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL, mode)
	if err == unix.EEXIST {
		return nil, existError("create", parent.path, "protected file already exists")
	}
	if err != nil {
		return nil, mapOpenErr("create", parent.path, err)
	}
	if private {
		if err := unix.Fchmod(fd, mode); err != nil {
			unix.Close(fd)
			_ = unix.Unlinkat(parent.parentFD, parent.name, 0)
			return nil, wrap("fchmod", parent.path, err)
		}
	}
	return os.NewFile(uintptr(fd), parent.path), nil
}

// CreatePrivateRegularFile opens a new writable 0600 file through a pinned
// parent. It never replaces an entry. The caller owns the returned file.
func CreatePrivateRegularFile(root, path string) (*os.File, error) {
	return createRegularFile(root, path, uint32(privateFileMode), true)
}

// CreateInheritedRegularFile is CreatePrivateRegularFile for a file that
// takes the inherited permissions of DirectoryWriter.CreateInherited: mode
// 0666 less the umask. The caller owns the returned file.
func CreateInheritedRegularFile(root, path string) (*os.File, error) {
	return createRegularFile(root, path, 0o666, false)
}

// RemoveRegularFileIfExists removes one regular file without following links.
// The type probe opens non-blocking, so a FIFO or another special file fails
// requireRegular and stays in place instead of hanging the caller.
func RemoveRegularFileIfExists(root, path string) (bool, error) {
	parent, err := openPosixParent(root, path)
	if err != nil {
		return false, err
	}
	defer parent.close()
	fd, err := openat(parent.parentFD, parent.name, unix.O_RDONLY|unix.O_NONBLOCK, 0)
	if err == unix.ENOENT {
		return false, nil
	}
	if err != nil {
		return false, mapOpenErr("remove", parent.path, err)
	}
	if err := requireRegular(fd, parent.path); err != nil {
		unix.Close(fd)
		return false, err
	}
	if err := unix.Close(fd); err != nil {
		return false, wrap("close", parent.path, err)
	}
	if err := unix.Unlinkat(parent.parentFD, parent.name, 0); err != nil {
		if err == unix.ENOENT {
			return false, nil
		}
		return false, mapOpenErr("remove", parent.path, err)
	}
	return true, nil
}

// RemoveNonDirectoryIfExists unlinks a regular file or symlink. Directories are rejected.
func RemoveNonDirectoryIfExists(root, path string) (bool, error) {
	parent, err := openPosixParent(root, path)
	if err != nil {
		return false, err
	}
	defer parent.close()
	var st unix.Stat_t
	err = unix.Fstatat(parent.parentFD, parent.name, &st, unix.AT_SYMLINK_NOFOLLOW)
	if err == unix.ENOENT {
		return false, nil
	}
	if err != nil {
		return false, mapOpenErr("lstat", parent.path, err)
	}
	if st.Mode&unix.S_IFMT == unix.S_IFDIR {
		return false, failClosed("remove", parent.path, "refusing to remove a directory")
	}
	if err := unix.Unlinkat(parent.parentFD, parent.name, 0); err != nil {
		if err == unix.ENOENT {
			return false, nil
		}
		return false, mapOpenErr("remove", parent.path, err)
	}
	return true, nil
}

// SyncFile makes the regular file at path and its entry in the parent directory durable: it
// flushes the file and then the directory, and reports an error of either flush. Unlike SyncTree
// on Linux, it never relies on syncfs, which does not report writeback errors before Linux 5.8.
func SyncFile(root, path string) error {
	parent, err := openPosixParent(root, path)
	if err != nil {
		return err
	}
	defer parent.close()
	fd, err := openat(parent.parentFD, parent.name, unix.O_RDONLY, 0)
	if err != nil {
		return mapOpenErr("open", path, err)
	}
	defer unix.Close(fd)
	if err := requireRegular(fd, path); err != nil {
		return err
	}
	if err := unix.Fsync(fd); err != nil {
		return wrap("fsync", path, err)
	}
	if err := unix.Fsync(parent.parentFD); err != nil {
		return wrap("fsync", filepath.Dir(path), err)
	}
	return nil
}

// OpenAppendFile pins a regular file descriptor for reading and appending, leaving the existing mode untouched.
func OpenAppendFile(root, path string) (*AppendFile, error) {
	parent, err := openPosixParent(root, path)
	if err != nil {
		return nil, err
	}
	defer parent.close()
	// The parent stays pinned across the attempts and O_NOFOLLOW stays set, so a retry never resolves the path again.
	var fd int
	for attempt := 0; ; attempt++ {
		fd, err = appendOpenat(parent.parentFD, parent.name, unix.O_RDWR|unix.O_CREAT|unix.O_APPEND, 0o666)
		wait, retry := nextRenameWait(appendCreateBackoff, attempt, err == unix.ENOENT)
		if !retry {
			break
		}
		time.Sleep(wait)
	}
	if err != nil {
		return nil, mapOpenErr("append", parent.path, err)
	}
	if err := requireRegular(fd, parent.path); err != nil {
		unix.Close(fd)
		return nil, err
	}
	return &AppendFile{File: os.NewFile(uintptr(fd), parent.path)}, nil
}

// IsBusyFile reports whether err means a target file is occupied and cannot be replaced in place.
// POSIX always returns false: in-place replacement of a running binary is allowed.
func IsBusyFile(err error) bool { return false }

// IsSharingViolation reports whether err means another open handle blocked this open through its share mode.
// POSIX has no share modes, so it always returns false.
func IsSharingViolation(err error) bool { return false }

// IsReparsePoint reports whether the path is a symlink, without following it.
func IsReparsePoint(path string) bool {
	info, err := os.Lstat(path)
	if err != nil {
		return false
	}
	return info.Mode()&os.ModeSymlink != 0
}

// beforePublish, when set by a test, sees the written temporary file just before it is renamed
// into place.
var beforePublish func(parentFD int, tempName string)

// modeRule says which mode the replacement of an existing file gets.
type modeRule int

const (
	// keepMode keeps the mode of the file it replaces.
	keepMode modeRule = iota
	// keepModeExecutable keeps that mode with the execute bits added.
	keepModeExecutable
	// forceCreateMode gives it the create mode, which the umask does not narrow.
	forceCreateMode
)

func writeBytesAtomic(root, path string, data []byte, replace bool, style writeStyle) error {
	var createMode uint32
	var rule modeRule
	switch style {
	case writePrivate:
		createMode, rule = uint32(privateFileMode), keepMode
	case writePrivateStrict:
		createMode, rule = uint32(privateFileMode), forceCreateMode
	case writeInherited:
		createMode, rule = 0o666, keepMode
	case writeExecutableInherited:
		createMode, rule = 0o755, keepModeExecutable
	}
	parent, err := openPosixParent(root, path)
	if err != nil {
		return err
	}
	defer parent.close()
	var mode *uint32
	// The probe of an existing target opens non-blocking: a FIFO or another
	// special file then fails requireRegular instead of hanging the writer,
	// which may hold a board lock. O_NONBLOCK is a no-op on a regular file.
	existing, err := openat(parent.parentFD, parent.name, unix.O_RDONLY|unix.O_NONBLOCK, 0)
	if err != nil && err != unix.ENOENT {
		return mapOpenErr("write", parent.path, err)
	}
	if existing >= 0 {
		if err := requireRegular(existing, parent.path); err != nil {
			unix.Close(existing)
			return err
		}
		var st unix.Stat_t
		if err := unix.Fstat(existing, &st); err != nil {
			unix.Close(existing)
			return wrap("fstat", parent.path, err)
		}
		m := uint32(st.Mode & 0o777)
		if rule == keepModeExecutable {
			m |= 0o111
		}
		mode = &m
		unix.Close(existing)
		if !replace {
			return existError("write", parent.path, "protected file already exists")
		}
	}
	if rule == forceCreateMode {
		mode = &createMode
	}
	tempName := tempSiblingName(parent.name)
	tempFD, err := openat(parent.parentFD, tempName, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL, createMode)
	if err != nil {
		return mapOpenErr("write", parent.path, err)
	}
	moved := false
	defer func() {
		if tempFD >= 0 {
			unix.Close(tempFD)
		}
		if !moved {
			_ = unix.Unlinkat(parent.parentFD, tempName, 0)
		}
	}()
	if mode != nil {
		if err := unix.Fchmod(tempFD, *mode); err != nil {
			return wrap("fchmod", parent.path, err)
		}
	}
	if err := writeFD(tempFD, data); err != nil {
		return wrap("write", parent.path, err)
	}
	if err := unix.Close(tempFD); err != nil {
		tempFD = -1
		return wrap("close", parent.path, err)
	}
	tempFD = -1
	if beforePublish != nil {
		beforePublish(parent.parentFD, tempName)
	}
	if replace {
		if err := unix.Renameat(parent.parentFD, tempName, parent.parentFD, parent.name); err != nil {
			return mapOpenErr("rename", parent.path, err)
		}
		moved = true
		return nil
	}
	if err := exclusivePublish(parent.parentFD, tempName, parent.name, parent.path); err != nil {
		return err
	}
	moved = true
	return nil
}
