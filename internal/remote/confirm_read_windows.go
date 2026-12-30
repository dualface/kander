//go:build windows

package remote

import (
	"context"
	"os"
	"strings"
	"time"

	"golang.org/x/sys/windows"
)

func readConfirmLineFile(waitCtx context.Context, f *os.File) (bool, bool) {
	if waitCtx.Err() != nil {
		return false, true
	}
	h := windows.Handle(f.Fd())
	done := make(chan struct{})
	cancelDone := make(chan struct{})
	stopCancel := context.AfterFunc(waitCtx, func() {
		defer close(cancelDone)
		for {
			_ = windows.CancelIoEx(h, nil)
			select {
			case <-done:
				return
			case <-time.After(20 * time.Millisecond):
			}
		}
	})
	defer func() {
		close(done)
		if !stopCancel() {
			<-cancelDone
		}
	}()

	var line strings.Builder
	var b [1]byte
	for line.Len() < 1024 {
		if waitCtx.Err() != nil {
			return false, true
		}
		n, err := f.Read(b[:])
		if waitCtx.Err() != nil || err != nil || n != 1 {
			return false, true
		}
		if b[0] == '\n' {
			return isConfirmYes(line.String()), true
		}
		line.WriteByte(b[0])
	}
	return false, true
}
