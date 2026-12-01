//go:build !windows

package remote

import (
	"errors"
	"syscall"
)

func isForgetDialRefusal(err error) bool {
	return errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, syscall.EHOSTUNREACH) || errors.Is(err, syscall.ENETUNREACH)
}
