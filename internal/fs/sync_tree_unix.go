//go:build unix && !linux

package fs

import "golang.org/x/sys/unix"

// SyncTree makes the tree below dir durable: its files, listed in files, and
// its directories, listed in dirs, both slash-separated and relative to dir.
// Without a file system wide flush, every file and directory is flushed, in
// parallel.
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
