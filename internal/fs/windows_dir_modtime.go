//go:build windows

package fs

import (
	"time"

	"golang.org/x/sys/windows"
)

// DirectoryModTime pins the directory chain without following reparse points
// and returns the leaf directory's modification time.
func DirectoryModTime(root, path string) (time.Time, error) {
	candidate, handle, cleanup, err := openChain(root, path, windows.FILE_READ_ATTRIBUTES, kindDirectory)
	if err != nil {
		return time.Time{}, err
	}
	defer cleanup()
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(handle, &info); err != nil {
		return time.Time{}, wrap("stat", candidate, err)
	}
	return time.Unix(0, info.LastWriteTime.Nanoseconds()), nil
}
