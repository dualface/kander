//go:build unix

package fs

import (
	"errors"
	"os"

	"golang.org/x/sys/unix"
)

func lockFlock(file *os.File, how int) (*ExclusiveLock, error) {
	if file == nil {
		return nil, wrap("lock", "", os.ErrInvalid)
	}
	if err := unix.Flock(int(file.Fd()), how); err != nil {
		return nil, wrap("lock", file.Name(), err)
	}
	return &ExclusiveLock{file: file}, nil
}

func LockExclusive(file *os.File) (*ExclusiveLock, error) { return lockFlock(file, unix.LOCK_EX) }

func LockShared(file *os.File) (*ExclusiveLock, error) { return lockFlock(file, unix.LOCK_SH) }

func (l *ExclusiveLock) Unlock() error {
	if l == nil || l.file == nil {
		return nil
	}
	err := unix.Flock(int(l.file.Fd()), unix.LOCK_UN)
	l.file = nil
	if err != nil {
		return wrap("unlock", "", err)
	}
	return nil
}

func tryContextLock(file *os.File, shared bool) (bool, error) {
	mode := unix.LOCK_EX
	if shared {
		mode = unix.LOCK_SH
	}
	err := unix.Flock(int(file.Fd()), mode|unix.LOCK_NB)
	if errors.Is(err, unix.EWOULDBLOCK) || errors.Is(err, unix.EAGAIN) || errors.Is(err, unix.EINTR) {
		return false, nil
	}
	return err == nil, err
}

func OpenLockFile(root, path string) (*os.File, error) {
	parent, err := openPosixParent(root, path)
	if err != nil {
		return nil, err
	}
	defer parent.close()
	fd, err := openat(parent.parentFD, parent.name, unix.O_RDWR, 0)
	if errors.Is(err, unix.ENOENT) {
		fd, err = openat(parent.parentFD, parent.name, unix.O_RDWR|unix.O_CREAT|unix.O_EXCL, uint32(privateFileMode))
		if errors.Is(err, unix.EEXIST) {
			fd, err = openat(parent.parentFD, parent.name, unix.O_RDWR, 0)
		}
	}
	if err != nil {
		return nil, mapOpenErr("lock-open", path, err)
	}
	if err = requireRegular(fd, path); err != nil {
		unix.Close(fd)
		return nil, err
	}
	return os.NewFile(uintptr(fd), path), nil
}

func OpenExistingLockFile(root, path string) (*os.File, error) {
	fd, _, err := openPosixRegular(root, path, "lock-open", unix.O_RDWR, true)
	if err != nil || fd < 0 {
		return nil, err
	}
	return os.NewFile(uintptr(fd), path), nil
}
