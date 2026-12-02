//go:build unix

package fs

import (
	"path/filepath"

	"golang.org/x/sys/unix"
)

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
