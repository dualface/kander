//go:build windows

package launch

import (
	"os/exec"
	"testing"

	"github.com/dualface/kander/v2/internal/testassert"
	"golang.org/x/sys/windows"
)

func TestApplyConsoleAttr(t *testing.T) {
	cmd := exec.Command("cmd")
	applyConsoleAttr(cmd)
	testassert.NotNil(t, cmd.SysProcAttr, "SysProcAttr is nil")
	want := uint32(windows.CREATE_NEW_CONSOLE | windows.CREATE_NEW_PROCESS_GROUP)
	testassert.Eq(t, cmd.SysProcAttr.CreationFlags&want, want, "CreationFlags")
}
