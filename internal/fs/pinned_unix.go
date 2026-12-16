//go:build unix

package fs

import (
	"errors"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

type PinnedDir struct {
	path string
	fd   int
	id   Identity
}

func StatIdentity(path string) (Identity, error) {
	var st unix.Stat_t
	if err := unix.Stat(path, &st); err != nil {
		return Identity{}, wrap("stat", path, err)
	}
	return Identity{Dev: uint64(st.Dev), Ino: uint64(st.Ino)}, nil
}

func OpenPinnedAnchor(anchor string) (*PinnedDir, error) {
	abs, err := absolutePath(anchor)
	if err != nil {
		return nil, err
	}
	fd, err := openRootDir(abs)
	if err != nil {
		return nil, err
	}
	id, err := posixIdentity(fd)
	if err != nil {
		unix.Close(fd)
		return nil, wrap("fstat", abs, err)
	}
	return &PinnedDir{path: abs, fd: fd, id: id}, nil
}

func (d *PinnedDir) Close() error {
	if d == nil || d.fd < 0 {
		return nil
	}
	err := unix.Close(d.fd)
	d.fd = -1
	return err
}

func (d *PinnedDir) Path() string { return d.path }

func (d *PinnedDir) Identity() Identity { return d.id }

func (d *PinnedDir) OpenSubdir(name string) (*PinnedDir, error) {
	child := filepath.Join(d.path, name)
	if err := validateComponent(name, child); err != nil {
		return nil, err
	}
	fd, err := openat(d.fd, name, unix.O_RDONLY|unix.O_DIRECTORY, 0)
	if err != nil {
		return nil, mapOpenErr("openat", child, err)
	}
	id, err := posixIdentity(fd)
	if err != nil {
		unix.Close(fd)
		return nil, wrap("fstat", child, err)
	}
	return &PinnedDir{path: child, fd: fd, id: id}, nil
}

func (d *PinnedDir) createSubdir(name string, mode uint32, tighten bool) (*PinnedDir, error) {
	child := filepath.Join(d.path, name)
	if err := validateComponent(name, child); err != nil {
		return nil, err
	}
	if err := unix.Mkdirat(d.fd, name, mode); err != nil {
		return nil, mapOpenErr("mkdir", child, err)
	}
	fd, err := openat(d.fd, name, unix.O_RDONLY|unix.O_DIRECTORY, 0)
	if err != nil {
		_ = unix.Unlinkat(d.fd, name, unix.AT_REMOVEDIR)
		return nil, mapOpenErr("openat", child, err)
	}
	if tighten {
		if err := unix.Fchmod(fd, mode); err != nil {
			unix.Close(fd)
			_ = unix.Unlinkat(d.fd, name, unix.AT_REMOVEDIR)
			return nil, wrap("fchmod", child, err)
		}
	}
	id, err := posixIdentity(fd)
	if err != nil {
		unix.Close(fd)
		_ = unix.Unlinkat(d.fd, name, unix.AT_REMOVEDIR)
		return nil, wrap("fstat", child, err)
	}
	return &PinnedDir{path: child, fd: fd, id: id}, nil
}

func (d *PinnedDir) CreatePrivateSubdir(name string) (*PinnedDir, error) {
	return d.createSubdir(name, uint32(privateDirMode), true)
}

func (d *PinnedDir) CreateInheritedSubdir(name string) (*PinnedDir, error) {
	return d.createSubdir(name, uint32(inheritedDirMode), false)
}

func (d *PinnedDir) ListWithLinks() ([]DirEntry, error) {
	names, err := directoryNames(d.fd, d.path, -1)
	if err != nil {
		return nil, err
	}
	entries := make([]DirEntry, 0, len(names))
	for _, name := range names {
		child := filepath.Join(d.path, name)
		var st unix.Stat_t
		if err := unix.Fstatat(d.fd, name, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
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
			kind = KindLink
		}
		entries = append(entries, DirEntry{Name: name, Kind: kind})
	}
	return entries, nil
}

func (d *PinnedDir) ReadRegularFile(name string) ([]byte, error) {
	child := filepath.Join(d.path, name)
	if err := validateComponent(name, child); err != nil {
		return nil, err
	}
	fd, err := openat(d.fd, name, unix.O_RDONLY, 0)
	if err != nil {
		return nil, mapOpenErr("openat", child, err)
	}
	defer unix.Close(fd)
	if err := requireRegular(fd, child); err != nil {
		return nil, err
	}
	data, err := readFD(fd)
	if err != nil {
		return nil, wrap("read", child, err)
	}
	return data, nil
}

func (d *PinnedDir) WritePrivateFileExclusive(name string, data []byte) error {
	child := filepath.Join(d.path, name)
	if err := validateComponent(name, child); err != nil {
		return err
	}
	fd, err := openat(d.fd, name, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL, uint32(privateFileMode))
	if err != nil {
		return mapOpenErr("openat", child, err)
	}
	cleanup := func(cause error) error {
		_ = unix.Close(fd)
		_ = unix.Unlinkat(d.fd, name, 0)
		return cause
	}
	if err := unix.Fchmod(fd, uint32(privateFileMode)); err != nil {
		return cleanup(wrap("fchmod", child, err))
	}
	if err := writeAllFD(fd, data); err != nil {
		return cleanup(wrap("write", child, err))
	}
	if err := unix.Fsync(fd); err != nil {
		return cleanup(wrap("fsync", child, err))
	}
	if err := unix.Close(fd); err != nil {
		_ = unix.Unlinkat(d.fd, name, 0)
		return wrap("close", child, err)
	}
	return nil
}

func (d *PinnedDir) MoveFileNoReplace(srcName string, dstDir *PinnedDir, dstName string) error {
	srcPath := filepath.Join(d.path, srcName)
	dstPath := filepath.Join(dstDir.path, dstName)
	if err := validateComponent(srcName, srcPath); err != nil {
		return err
	}
	if err := validateComponent(dstName, dstPath); err != nil {
		return err
	}
	var st unix.Stat_t
	if err := unix.Fstatat(d.fd, srcName, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return mapOpenErr("lstat", srcPath, err)
	}
	if st.Mode&unix.S_IFMT != unix.S_IFREG {
		return failClosed("rename", srcPath, "rename source is not a regular file")
	}
	if err := unix.Fstatat(dstDir.fd, dstName, &st, unix.AT_SYMLINK_NOFOLLOW); err == nil {
		return existError("rename", dstPath, "rename target already exists")
	} else if err != unix.ENOENT {
		return mapOpenErr("lstat", dstPath, err)
	}
	err := unix.Linkat(d.fd, srcName, dstDir.fd, dstName, 0)
	if err == nil {
		if unlinkErr := unix.Unlinkat(d.fd, srcName, 0); unlinkErr != nil && unlinkErr != unix.ENOENT {
			_ = unix.Unlinkat(dstDir.fd, dstName, 0)
			return mapOpenErr("unlink", srcPath, unlinkErr)
		}
		return nil
	}
	if err == unix.EEXIST {
		return existError("rename", dstPath, "rename target already exists")
	}
	if err == unix.EPERM || err == unix.EOPNOTSUPP {
		if rerr := renameNoReplaceAt(d.fd, srcName, dstDir.fd, dstName); rerr == nil {
			return nil
		} else if rerr == unix.EEXIST {
			return existError("rename", dstPath, "rename target already exists")
		} else {
			return mapOpenErr("rename", dstPath, rerr)
		}
	}
	return mapOpenErr("link", dstPath, err)
}

func (d *PinnedDir) ReplaceRegularFile(srcName string, dstDir *PinnedDir, dstName string) error {
	srcPath := filepath.Join(d.path, srcName)
	dstPath := filepath.Join(dstDir.path, dstName)
	if err := validateComponent(srcName, srcPath); err != nil {
		return err
	}
	if err := validateComponent(dstName, dstPath); err != nil {
		return err
	}
	var st unix.Stat_t
	if err := unix.Fstatat(d.fd, srcName, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return mapOpenErr("lstat", srcPath, err)
	}
	if st.Mode&unix.S_IFMT != unix.S_IFREG {
		return failClosed("replace", srcPath, "replacement source is not a regular file")
	}
	if err := unix.Fstatat(dstDir.fd, dstName, &st, unix.AT_SYMLINK_NOFOLLOW); err == nil {
		if st.Mode&unix.S_IFMT != unix.S_IFREG {
			return failClosed("replace", dstPath, "replacement target is not a regular file")
		}
	} else if err != unix.ENOENT {
		return mapOpenErr("lstat", dstPath, err)
	}
	if err := unix.Renameat(d.fd, srcName, dstDir.fd, dstName); err != nil {
		return mapOpenErr("rename", dstPath, err)
	}
	return nil
}

func (d *PinnedDir) RemoveRegularFileIfExists(name string) (bool, error) {
	child := filepath.Join(d.path, name)
	if err := validateComponent(name, child); err != nil {
		return false, err
	}
	var st unix.Stat_t
	if err := unix.Fstatat(d.fd, name, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		if err == unix.ENOENT {
			return false, nil
		}
		return false, mapOpenErr("lstat", child, err)
	}
	if st.Mode&unix.S_IFMT != unix.S_IFREG {
		return false, failClosed("unlink", child, "not a regular file")
	}
	if err := unix.Unlinkat(d.fd, name, 0); err != nil {
		if err == unix.ENOENT {
			return false, nil
		}
		return false, wrap("unlink", child, err)
	}
	return true, nil
}

func (d *PinnedDir) RemoveEmptySubdirIfExists(name string) (bool, error) {
	child := filepath.Join(d.path, name)
	if err := validateComponent(name, child); err != nil {
		return false, err
	}
	var st unix.Stat_t
	if err := unix.Fstatat(d.fd, name, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		if err == unix.ENOENT {
			return false, nil
		}
		return false, mapOpenErr("lstat", child, err)
	}
	if st.Mode&unix.S_IFMT != unix.S_IFDIR {
		return false, failClosed("rmdir", child, "not a directory")
	}
	if err := unix.Unlinkat(d.fd, name, unix.AT_REMOVEDIR); err != nil {
		if err == unix.ENOENT {
			return false, nil
		}
		return false, wrap("rmdir", child, err)
	}
	return true, nil
}

func (d *PinnedDir) RemovePrivateTreeIfExists(name string) error {
	sub, err := d.OpenSubdir(name)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	entries, listErr := sub.ListWithLinks()
	if listErr != nil {
		_ = sub.Close()
		return listErr
	}
	for _, entry := range entries {
		if entry.Kind == KindDirectory {
			if err := sub.RemovePrivateTreeIfExists(entry.Name); err != nil {
				_ = sub.Close()
				return err
			}
			continue
		}
		if entry.Kind != KindFile {
			_ = sub.Close()
			return failClosed("cleanup", filepath.Join(sub.path, entry.Name), "unexpected non-file entry in private tree")
		}
		if _, err := sub.RemoveRegularFileIfExists(entry.Name); err != nil {
			_ = sub.Close()
			return err
		}
	}
	_ = sub.Close()
	_, err = d.RemoveEmptySubdirIfExists(name)
	return err
}
