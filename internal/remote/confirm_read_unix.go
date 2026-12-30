//go:build !windows

package remote

import (
	"context"
	"errors"
	"math"
	"os"
	"strings"

	"golang.org/x/sys/unix"
)

func readConfirmLineFile(waitCtx context.Context, f *os.File) (bool, bool) {
	if waitCtx.Err() != nil {
		return false, true
	}
	rawConn, err := f.SyscallConn()
	if err != nil {
		return false, false
	}
	wakeR, wakeW, err := os.Pipe()
	if err != nil {
		return false, false
	}
	defer wakeR.Close()
	defer wakeW.Close()

	stopWake := context.AfterFunc(waitCtx, func() {
		_, _ = wakeW.Write([]byte{0})
		_ = wakeW.Close()
	})
	defer stopWake()

	wakeRaw, err := wakeR.SyscallConn()
	if err != nil {
		return false, false
	}

	var line strings.Builder
	var b [1]byte
	for line.Len() < 1024 {
		if waitCtx.Err() != nil {
			return false, true
		}
		var ready bool
		var fallback bool
		ctrlErr := rawConn.Control(func(fd uintptr) {
			if fd > math.MaxInt32 {
				fallback = true
				return
			}
			wakeCtrlErr := wakeRaw.Control(func(wakeFd uintptr) {
				if wakeFd > math.MaxInt32 {
					fallback = true
					return
				}
				fds := []unix.PollFd{
					{Fd: int32(fd), Events: unix.POLLIN},
					{Fd: int32(wakeFd), Events: unix.POLLIN},
				}
				for {
					if waitCtx.Err() != nil {
						return
					}
					fds[0].Revents = 0
					fds[1].Revents = 0
					_, pollErr := unix.Poll(fds, -1)
					if errors.Is(pollErr, unix.EINTR) {
						continue
					}
					if pollErr != nil {
						fallback = true
						return
					}
					if fds[1].Revents != 0 || waitCtx.Err() != nil {
						return
					}
					if fds[0].Revents&unix.POLLNVAL != 0 {
						fallback = true
						return
					}
					if fds[0].Revents&(unix.POLLIN|unix.POLLHUP|unix.POLLERR) != 0 {
						ready = true
						return
					}
				}
			})
			if wakeCtrlErr != nil {
				fallback = true
			}
		})
		if ctrlErr != nil || fallback {
			if line.Len() == 0 {
				return false, false
			}
			return false, true
		}
		if !ready || waitCtx.Err() != nil {
			return false, true
		}
		n, err := f.Read(b[:])
		if err != nil || n != 1 {
			return false, true
		}
		if b[0] == '\n' {
			return isConfirmYes(line.String()), true
		}
		line.WriteByte(b[0])
	}
	return false, true
}
