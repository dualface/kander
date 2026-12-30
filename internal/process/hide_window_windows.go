//go:build windows

package process

import (
	"os/exec"
	"syscall"
)

// HideWindow configures the command so its console window is not shown.
// Background git calls otherwise flash a console window on Windows.
func HideWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
}
