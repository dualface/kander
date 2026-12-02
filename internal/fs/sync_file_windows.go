package fs

import "golang.org/x/sys/windows"

// SyncFile makes the regular file at path durable. NTFS journals directory entries, so the
// file's entry needs no flush of its own.
func SyncFile(root, path string) error {
	candidate, handle, cleanup, err := openChain(root, path, windows.GENERIC_WRITE|windows.FILE_READ_ATTRIBUTES, kindFile)
	if err != nil {
		return err
	}
	defer cleanup()
	if err := windows.FlushFileBuffers(handle); err != nil {
		return wrap("flush", candidate, err)
	}
	return nil
}
