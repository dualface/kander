//go:build windows

package process

import (
	"context"
	"os/exec"
	"syscall"

	"golang.org/x/sys/windows"
)

func Command(name string, args ...string) *exec.Cmd {
	cmd := exec.Command(name, args...)
	applyNoWindow(cmd)
	return cmd
}

func CommandContext(ctx context.Context, name string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, name, args...)
	applyNoWindow(cmd)
	return cmd
}

func CommandNoConsole(name string, args ...string) *exec.Cmd {
	cmd := exec.Command(name, args...)
	applyNoConsole(cmd)
	return cmd
}

func applyNoConsole(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	if cmd.SysProcAttr.CreationFlags&(windows.DETACHED_PROCESS|windows.CREATE_NEW_CONSOLE) == 0 {
		cmd.SysProcAttr.CreationFlags |= windows.CREATE_NO_WINDOW
	}
}

func applyNoWindow(cmd *exec.Cmd) {
	applyNoConsole(cmd)
	cmd.SysProcAttr.HideWindow = true
}
