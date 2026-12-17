//go:build !windows

package eventcmd

import (
	"context"
	"os"
	"os/signal"
	"syscall"
)

var tailSignalContext = func() (context.Context, context.CancelFunc) {
	return signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
}
