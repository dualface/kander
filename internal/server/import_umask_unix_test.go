//go:build unix

package server

import "syscall"

func setImportUmask(mask int) int { return syscall.Umask(mask) }
