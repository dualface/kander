//go:build !windows

package launch

import (
	"os"
	"os/signal"
	"syscall"
)

// launchTerminateSignals are the signals besides SIGINT that a starter handles.
var launchTerminateSignals = []os.Signal{syscall.SIGTERM, syscall.SIGHUP}

// exitWithLaunchSignal ends the process by sig, so its parent sees the signal. A signal ignored
// since the process started stays ignored after the reset; the exit status then reports it.
func exitWithLaunchSignal(sig os.Signal) {
	signal.Reset(sig)
	if s, ok := sig.(syscall.Signal); ok {
		_ = syscall.Kill(os.Getpid(), s)
	}
	os.Exit(launchSignalExitCode(sig))
}
