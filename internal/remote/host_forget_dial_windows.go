package remote

import (
	"errors"
	"golang.org/x/sys/windows"
)

func isForgetDialRefusal(err error) bool {
	return errors.Is(err, windows.WSAECONNREFUSED) || errors.Is(err, windows.WSAEHOSTUNREACH) || errors.Is(err, windows.WSAENETUNREACH)
}
