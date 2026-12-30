//go:build windows

package process

import (
	"os/exec"
	"syscall"

	"golang.org/x/sys/windows"
)

func Detach(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.HideWindow = true
	cmd.SysProcAttr.CreationFlags = (cmd.SysProcAttr.CreationFlags &^ (windows.DETACHED_PROCESS | windows.CREATE_NEW_CONSOLE)) | windows.CREATE_NO_WINDOW | windows.CREATE_NEW_PROCESS_GROUP
}
