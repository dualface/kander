//go:build unix && !linux

package fs

import "golang.org/x/sys/unix"

func SyncTree(root, dir string, files, dirs []string) error {
	err := eachParallel(treePaths(dir, files), func(path string) error {
		fd, _, err := openPosixRegular(root, path, "open", unix.O_RDONLY, false)
		if err != nil {
			return err
		}
		defer unix.Close(fd)
		return wrap("fsync", path, unix.Fsync(fd))
	})
	if err != nil {
		return err
	}
	return eachParallel(append(treePaths(dir, dirs), dir), func(path string) error {
		d, err := openPosixDirectory(root, path)
		if err != nil {
			return err
		}
		defer d.close()
		return wrap("fsync", path, unix.Fsync(d.fd))
	})
}
