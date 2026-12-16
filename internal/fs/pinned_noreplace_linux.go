//go:build linux

package fs

import "golang.org/x/sys/unix"

func renameNoReplaceAt(srcFD int, srcName string, dstFD int, dstName string) error {
	return unix.Renameat2(srcFD, srcName, dstFD, dstName, unix.RENAME_NOREPLACE)
}
