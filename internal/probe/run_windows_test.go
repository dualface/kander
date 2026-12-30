//go:build windows

package probe

import (
	"os/exec"
	"testing"

	"github.com/dualface/kander/v2/internal/process"
	"golang.org/x/sys/windows"
)

func detachProbeHelper(cmd *exec.Cmd) {}

func helperProcessRunning(pid int) bool {
	proc, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return err != windows.ERROR_INVALID_PARAMETER
	}
	defer windows.CloseHandle(proc)
	status, err := windows.WaitForSingleObject(proc, 0)
	return err != nil || status == uint32(windows.WAIT_TIMEOUT)
}

func TestNewProcessTreePreservesNoWindowFlags(t *testing.T) {
	cmd := process.Command("git", "--version")
	tree, err := newProcessTree(cmd)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = tree.close()
	}()
	if cmd.SysProcAttr == nil {
		t.Fatal("SysProcAttr is nil")
	}
	if !cmd.SysProcAttr.HideWindow {
		t.Fatal("HideWindow = false, want true")
	}
	flags := cmd.SysProcAttr.CreationFlags
	if flags&windows.CREATE_NO_WINDOW == 0 {
		t.Fatalf("CreationFlags = %#x, missing CREATE_NO_WINDOW", flags)
	}
	if flags&windows.CREATE_SUSPENDED == 0 {
		t.Fatalf("CreationFlags = %#x, missing CREATE_SUSPENDED", flags)
	}
}
