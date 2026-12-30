//go:build windows

package process

import (
	"os/exec"
	"testing"

	"golang.org/x/sys/windows"
)

func TestCommandSetsNoWindowFlagsOnWindows(t *testing.T) {
	cases := []struct {
		name string
		cmd  *exec.Cmd
	}{
		{name: "Command", cmd: Command("git", "status")},
		{name: "CommandContext", cmd: CommandContext(t.Context(), "git", "status")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.cmd.SysProcAttr == nil {
				t.Fatal("SysProcAttr is nil")
			}
			if !tc.cmd.SysProcAttr.HideWindow {
				t.Fatal("HideWindow = false, want true")
			}
			flags := tc.cmd.SysProcAttr.CreationFlags
			if flags&windows.CREATE_NO_WINDOW == 0 {
				t.Fatalf("CreationFlags = %#x, missing CREATE_NO_WINDOW", flags)
			}
			if flags&windows.DETACHED_PROCESS != 0 {
				t.Fatalf("CreationFlags = %#x, unexpectedly contains DETACHED_PROCESS", flags)
			}
		})
	}
}

func TestCommandNoConsoleSetsCreateNoWindowWithoutHideWindow(t *testing.T) {
	cmd := CommandNoConsole("herdr-core", "list")
	if cmd.SysProcAttr == nil {
		t.Fatal("SysProcAttr is nil")
	}
	if cmd.SysProcAttr.HideWindow {
		t.Fatal("HideWindow = true, want false")
	}
	flags := cmd.SysProcAttr.CreationFlags
	if flags&windows.CREATE_NO_WINDOW == 0 {
		t.Fatalf("CreationFlags = %#x, missing CREATE_NO_WINDOW", flags)
	}
	if flags&(windows.DETACHED_PROCESS|windows.CREATE_NEW_CONSOLE) != 0 {
		t.Fatalf("CreationFlags = %#x, unexpectedly contains DETACHED_PROCESS or CREATE_NEW_CONSOLE", flags)
	}
	if flags != windows.CREATE_NO_WINDOW {
		t.Fatalf("CreationFlags = %#x, want %#x", flags, uint32(windows.CREATE_NO_WINDOW))
	}
}

func TestDetachUsesNoWindowAndPreservesExistingSysProcAttr(t *testing.T) {
	t.Run("fresh command", func(t *testing.T) {
		cmd := exec.Command("kander", "worker")
		Detach(cmd)
		if cmd.SysProcAttr == nil {
			t.Fatal("SysProcAttr is nil")
		}
		if !cmd.SysProcAttr.HideWindow {
			t.Fatal("HideWindow = false, want true")
		}
		want := uint32(windows.CREATE_NO_WINDOW | windows.CREATE_NEW_PROCESS_GROUP)
		if cmd.SysProcAttr.CreationFlags != want {
			t.Fatalf("CreationFlags = %#x, want %#x", cmd.SysProcAttr.CreationFlags, want)
		}
	})

	t.Run("clears conflicting console flags and preserves other fields", func(t *testing.T) {
		cmd := Command("kander", "worker")
		cmd.SysProcAttr.CmdLine = "kander worker"
		cmd.SysProcAttr.NoInheritHandles = true
		cmd.SysProcAttr.CreationFlags |= windows.DETACHED_PROCESS | windows.CREATE_NEW_CONSOLE | windows.CREATE_SUSPENDED
		Detach(cmd)
		if !cmd.SysProcAttr.HideWindow {
			t.Fatal("HideWindow = false, want true")
		}
		if cmd.SysProcAttr.CmdLine != "kander worker" {
			t.Fatalf("CmdLine = %q, want preserved value", cmd.SysProcAttr.CmdLine)
		}
		if !cmd.SysProcAttr.NoInheritHandles {
			t.Fatal("NoInheritHandles = false, want preserved true")
		}
		flags := cmd.SysProcAttr.CreationFlags
		if flags&windows.CREATE_NO_WINDOW == 0 || flags&windows.CREATE_NEW_PROCESS_GROUP == 0 {
			t.Fatalf("CreationFlags = %#x, missing CREATE_NO_WINDOW or CREATE_NEW_PROCESS_GROUP", flags)
		}
		if flags&windows.CREATE_SUSPENDED == 0 {
			t.Fatalf("CreationFlags = %#x, dropped pre-existing CREATE_SUSPENDED", flags)
		}
		if flags&(windows.DETACHED_PROCESS|windows.CREATE_NEW_CONSOLE) != 0 {
			t.Fatalf("CreationFlags = %#x, still contains conflicting console flags", flags)
		}
	})
}
