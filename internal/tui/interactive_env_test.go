package tui

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/dualface/kander/v2/internal/install"
	"github.com/dualface/kander/v2/internal/menu"
	"github.com/dualface/kander/v2/internal/remote"
)

// snapshotTerminal makes the test process a terminal without the execution variables of an
// agent session, with its own client home, and returns that home.
func snapshotTerminal(t *testing.T) string {
	t.Helper()
	for _, name := range []string{"KANDER_EXECUTION_ID", "KANDER_COORDINATOR_EXECUTION_ID", "KANDER_START_ORDER"} {
		t.Setenv(name, "")
		if err := os.Unsetenv(name); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(remote.UseInteractiveTerminalForTest(func() bool { return true }))
	home := filepath.Join(t.TempDir(), "client")
	t.Setenv(remote.EnvClientHome, home)
	return home
}

// Bare kander records the interactive snapshot at its startup check, as the last entry of the
// run: after the install flow that may record one too.
func TestBareKanderRecordsTheSnapshot(t *testing.T) {
	startupGateTestEnv(t)
	home := snapshotTerminal(t)
	stubStartupInstall(t, menu.StartupInstall{Enter: true, StepsPending: true}, true)
	bindStartupService(t)
	if code := Run(); code != 0 {
		t.Fatalf("Run exit=%d", code)
	}
	snapshot, ok, err := remote.ReadInteractiveEnv(home)
	if !ok || err != nil || snapshot.Command != remote.InteractiveEnvTUI {
		t.Fatalf("snapshot %+v ok=%v err=%v", snapshot, ok, err)
	}
}

// A start that skips the startup check (right after install) records nothing, and neither does
// a process without a terminal.
func TestBareKanderSkipsTheSnapshot(t *testing.T) {
	t.Run("post install", func(t *testing.T) {
		startupGateTestEnv(t)
		home := snapshotTerminal(t)
		t.Setenv(install.EnvPostInstall, "1")
		bindStartupService(t)
		if code := Run(); code != 0 {
			t.Fatalf("Run exit=%d", code)
		}
		if _, err := os.Stat(remote.InteractiveEnvPath(home)); !os.IsNotExist(err) {
			t.Fatalf("a snapshot after install: %v", err)
		}
	})
	t.Run("no terminal", func(t *testing.T) {
		startupGateTestEnv(t)
		home := snapshotTerminal(t)
		t.Cleanup(remote.UseInteractiveTerminalForTest(func() bool { return false }))
		stampStartupVersion(t)
		bindStartupService(t)
		if code := Run(); code != 0 {
			t.Fatalf("Run exit=%d", code)
		}
		if _, err := os.Stat(remote.InteractiveEnvPath(home)); !os.IsNotExist(err) {
			t.Fatalf("a snapshot without a terminal: %v", err)
		}
	})
}
