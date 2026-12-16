//go:build unix && !linux

package fs

import "golang.org/x/sys/unix"

func renameNoReplaceAt(_ int, _ string, _ int, _ string) error {
	return unix.EOPNOTSUPP
}
