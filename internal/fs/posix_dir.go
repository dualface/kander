//go:build unix

package fs

import (
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

func walkPosixDirs(rootAbs, candidate string, parts []string, mode uint32, create, tighten bool) error {
	dirfd, err := openRootDir(rootAbs)
	if err != nil {
		return mapOpenErr("open", candidate, err)
	}
	for _, part := range parts {
		next, err := openat(dirfd, part, unix.O_RDONLY|unix.O_DIRECTORY, 0)
		if err == unix.ENOENT {
			if !create {
				unix.Close(dirfd)
				return notExistError("openat", candidate, "protected directory does not exist")
			}
			if err := unix.Mkdirat(dirfd, part, mode); err != nil && err != unix.EEXIST {
				unix.Close(dirfd)
				return mapOpenErr("mkdir", candidate, err)
			}
			next, err = openat(dirfd, part, unix.O_RDONLY|unix.O_DIRECTORY, 0)
		}
		if err != nil {
			unix.Close(dirfd)
			return mapOpenErr("openat", candidate, err)
		}
		if tighten {
			if err := unix.Fchmod(next, mode); err != nil {
				unix.Close(next)
				unix.Close(dirfd)
				return wrap("fchmod", candidate, err)
			}
		}
		unix.Close(dirfd)
		dirfd = next
	}
	unix.Close(dirfd)
	return nil
}

func walkEnsure(path string) error {
	candidate, err := absolutePath(path)
	if err != nil {
		return err
	}
	anchor, err := pathAnchor(candidate)
	if err != nil {
		return err
	}
	_, _, parts, err := relativeParts(anchor, candidate)
	if err != nil {
		return err
	}
	return walkPosixDirs(anchor, candidate, parts, uint32(inheritedDirMode), true, false)
}

// EnsureInheritedDirectoryPath creates directories component by component, keeping existing modes and letting new directories take the caller's umask.
func EnsureInheritedDirectoryPath(path string) error {
	return walkEnsure(path)
}

// DirectoryIdentity pins the directory chain level by level and returns the identity of the leaf directory.
func DirectoryIdentity(root, path string) (Identity, error) {
	dir, err := openPosixDirectory(root, path)
	if err != nil {
		return Identity{}, err
	}
	defer dir.close()
	id, err := posixIdentity(dir.fd)
	if err != nil {
		return Identity{}, wrap("fstat", dir.path, err)
	}
	return id, nil
}

// DirectoryModTime pins the directory chain level by level without following symlinks
// and returns the leaf directory's modification time.
func DirectoryModTime(root, path string) (time.Time, error) {
	dir, err := openPosixDirectory(root, path)
	if err != nil {
		return time.Time{}, err
	}
	f := os.NewFile(uintptr(dir.fd), dir.path)
	dir.fd = -1
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return time.Time{}, wrap("fstat", dir.path, err)
	}
	return info.ModTime(), nil
}

// RemoveEmptyDirectoryIfExists removes one empty directory relative to a
// no-follow parent. A symlink, a non-directory, or a non-empty directory fails.
func RemoveEmptyDirectoryIfExists(root, path string) (bool, error) {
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
	if st.Mode&unix.S_IFMT != unix.S_IFDIR {
		return false, failClosed("rmdir", parent.path, "not a directory")
	}
	if err := unix.Unlinkat(parent.parentFD, parent.name, unix.AT_REMOVEDIR); err != nil {
		if err == unix.ENOENT {
			return false, nil
		}
		return false, wrap("rmdir", parent.path, err)
	}
	return true, nil
}

// directoryNames reads non-dot entry names from a pinned directory descriptor.
// When remaining >= 0, exceeding remaining entries fails closed with a cleanup budget error.
func directoryNames(directoryFD int, directory string, remaining int) ([]string, error) {
	if _, err := unix.Seek(directoryFD, 0, 0); err != nil {
		return nil, wrap("seek", directory, err)
	}
	buf := make([]byte, 8192)
	var names []string
	for {
		n, err := unix.ReadDirent(directoryFD, buf)
		if err != nil {
			return nil, wrap("getdents", directory, err)
		}
		if n == 0 {
			break
		}
		_, _, names = unix.ParseDirent(buf[:n], -1, names)
	}
	filtered := names[:0]
	for _, name := range names {
		if name == "." || name == ".." {
			continue
		}
		filtered = append(filtered, name)
		if remaining >= 0 && len(filtered) > remaining {
			return nil, failClosed("cleanup", directory, "private temporary directory cleanup entry budget exceeded")
		}
	}
	return filtered, nil
}

// ListDirectory enumerates direct members through a pinned directory descriptor and rejects symlinks.
func ListDirectory(root, path string) ([]DirEntry, error) {
	return listDirectory(root, path, false)
}

// ListDirectoryWithLinks enumerates direct members like ListDirectory but reports a symlink member as KindLink
// instead of failing the whole listing. It never follows or opens a link; the directory itself is still opened
// without following links.
func ListDirectoryWithLinks(root, path string) ([]DirEntry, error) {
	return listDirectory(root, path, true)
}

func listDirectory(root, path string, reportLinks bool) ([]DirEntry, error) {
	dir, err := openPosixDirectory(root, path)
	if err != nil {
		return nil, err
	}
	defer dir.close()
	names, err := directoryNames(dir.fd, dir.path, -1)
	if err != nil {
		return nil, err
	}
	entries := make([]DirEntry, 0, len(names))
	for _, name := range names {
		child := filepath.Join(dir.path, name)
		var st unix.Stat_t
		if err := unix.Fstatat(dir.fd, name, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
			if err == unix.ENOENT {
				continue
			}
			return nil, mapOpenErr("lstat", child, err)
		}
		kind := KindOther
		switch st.Mode & unix.S_IFMT {
		case unix.S_IFREG:
			kind = KindFile
		case unix.S_IFDIR:
			kind = KindDirectory
		case unix.S_IFLNK:
			if !reportLinks {
				return nil, failClosed("readdir", child, "symlink is not allowed")
			}
			kind = KindLink
		}
		entries = append(entries, DirEntry{Name: name, Kind: kind})
	}
	return entries, nil
}

// CreatePrivateDirectory strictly creates a single 0700 directory relative to a no-follow parent directory.
func CreatePrivateDirectory(root, path string) error {
	parent, err := openPosixParent(root, path)
	if err != nil {
		return err
	}
	defer parent.close()
	if err := unix.Mkdirat(parent.parentFD, parent.name, uint32(privateDirMode)); err != nil {
		if err == unix.EEXIST {
			return existError("mkdir", parent.path, "protected directory already exists")
		}
		return mapOpenErr("mkdir", parent.path, err)
	}
	directoryFD := -1
	defer func() {
		if directoryFD >= 0 {
			unix.Close(directoryFD)
		}
	}()
	directoryFD, err = openat(parent.parentFD, parent.name, unix.O_RDONLY|unix.O_DIRECTORY, 0)
	if err != nil {
		_ = unix.Unlinkat(parent.parentFD, parent.name, unix.AT_REMOVEDIR)
		return mapOpenErr("openat", parent.path, err)
	}
	if err := unix.Fchmod(directoryFD, uint32(privateDirMode)); err != nil {
		unix.Close(directoryFD)
		directoryFD = -1
		_ = unix.Unlinkat(parent.parentFD, parent.name, unix.AT_REMOVEDIR)
		return wrap("fchmod", parent.path, err)
	}
	return nil
}

// EnsurePrivateDirectory creates or opens directories level by level and tightens both new and existing leaf directories to 0700.
func EnsurePrivateDirectory(root, path string, create bool) error {
	rootAbs, candidate, parts, err := relativeParts(root, path)
	if err != nil {
		return err
	}
	return walkPosixDirs(rootAbs, candidate, parts, uint32(privateDirMode), create, true)
}

func openPosixRenameParents(op, root, source, target, depthMsg string) (*posixParent, *posixParent, error) {
	rootAbs, sourceAbs, sourceParts, err := relativeParts(root, source)
	if err != nil {
		return nil, nil, err
	}
	_, targetAbs, targetParts, err := relativeParts(root, target)
	if err != nil {
		return nil, nil, err
	}
	if len(sourceParts) < 2 || len(targetParts) < 2 {
		return nil, nil, failClosed(op, sourceAbs, depthMsg)
	}
	srcParent, err := openPosixParent(rootAbs, sourceAbs)
	if err != nil {
		return nil, nil, err
	}
	dstParent, err := openPosixParent(rootAbs, targetAbs)
	if err != nil {
		srcParent.close()
		return nil, nil, err
	}
	return srcParent, dstParent, nil
}

// ReplaceRegularFile renames the regular file source over target in one
// atomic step under a protected root. Target may be missing; when it exists it
// must be a regular file, never a link or a directory. Readers see either the
// old or the new content at target, never neither.
func ReplaceRegularFile(root, source, target string) error {
	srcParent, dstParent, err := openPosixRenameParents("replace", root, source, target, "protected replacement must stay below state directories")
	if err != nil {
		return err
	}
	defer srcParent.close()
	defer dstParent.close()
	var st unix.Stat_t
	if err := unix.Fstatat(srcParent.parentFD, srcParent.name, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return mapOpenErr("lstat", srcParent.path, err)
	}
	if st.Mode&unix.S_IFMT != unix.S_IFREG {
		return failClosed("replace", srcParent.path, "replacement source is not a regular file")
	}
	if err := unix.Fstatat(dstParent.parentFD, dstParent.name, &st, unix.AT_SYMLINK_NOFOLLOW); err == nil {
		if st.Mode&unix.S_IFMT != unix.S_IFREG {
			return failClosed("replace", dstParent.path, "replacement target is not a regular file")
		}
	} else if err != unix.ENOENT {
		return mapOpenErr("lstat", dstParent.path, err)
	}
	if err := unix.Renameat(srcParent.parentFD, srcParent.name, dstParent.parentFD, dstParent.name); err != nil {
		return mapOpenErr("rename", dstParent.path, err)
	}
	return nil
}

// Rename renames atomically under a protected root; the target must not exist. POSIX requires the entry to live under a state directory.
func Rename(root, source, target string) error {
	srcParent, dstParent, err := openPosixRenameParents("rename", root, source, target, "protected rename must stay below state directories")
	if err != nil {
		return err
	}
	defer srcParent.close()
	defer dstParent.close()
	var st unix.Stat_t
	if err := unix.Fstatat(dstParent.parentFD, dstParent.name, &st, unix.AT_SYMLINK_NOFOLLOW); err == nil {
		return existError("rename", dstParent.path, "rename target already exists")
	} else if err != unix.ENOENT {
		return mapOpenErr("lstat", dstParent.path, err)
	}
	if err := unix.Renameat(srcParent.parentFD, srcParent.name, dstParent.parentFD, dstParent.name); err != nil {
		return mapOpenErr("rename", dstParent.path, err)
	}
	return nil
}

type directoryWriterImpl = *posixDirectoryWriter

type posixDirectoryWriter struct{ dir *posixDir }

func (d *posixDirectoryWriter) close() error {
	d.dir.close()
	return nil
}

// OpenDirectoryWriter pins the directory path below root without following
// links.
func OpenDirectoryWriter(root, path string) (*DirectoryWriter, error) {
	dir, err := openPosixDirectory(root, path)
	if err != nil {
		return nil, err
	}
	return &DirectoryWriter{path: dir.path, impl: &posixDirectoryWriter{dir: dir}}, nil
}

// CreateInherited writes data to the new file name. The file is created with
// mode 0666 less the umask, like the other inherited writes of this package.
func (w *DirectoryWriter) CreateInherited(name string, data []byte) error {
	path := filepath.Join(w.path, name)
	if !validChildName(name) {
		return failClosed("create", path, "invalid file name")
	}
	fd, err := openat(w.impl.dir.fd, name, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL, 0o666)
	if err == unix.EEXIST {
		return existError("create", path, "protected file already exists")
	}
	if err != nil {
		return mapOpenErr("create", path, err)
	}
	if err := writeAllFD(fd, data); err != nil {
		unix.Close(fd)
		return wrap("write", path, err)
	}
	if err := unix.Close(fd); err != nil {
		return wrap("close", path, err)
	}
	return nil
}

// validChildName accepts exactly one POSIX path component. A backslash is
// an ordinary character here, as it is for the other writes of this package.
func validChildName(name string) bool {
	return name != "" && name != "." && name != ".." && !strings.ContainsAny(name, "/\x00")
}
