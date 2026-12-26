package launch

import (
	"os"
	"syscall"
)

// launchTerminateSignals are the signals besides os.Interrupt (Ctrl+C and Ctrl+Break) that a
// starter handles: Go delivers the console close, logoff and shutdown events as SIGTERM.
var launchTerminateSignals = []os.Signal{syscall.SIGTERM}

// exitWithLaunchSignal ends the process with the status of sig; Windows has no signal to raise.
func exitWithLaunchSignal(sig os.Signal) {
	os.Exit(launchSignalExitCode(sig))
}
