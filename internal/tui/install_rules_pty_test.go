//go:build linux

package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestInstallWizardConfirmsBeforeWritingAndWritesNoAgentFiles drives kander install: the notice
// comes first, cancelling at the language step or on the confirmation page writes nothing, and
// confirming installs without showing an agent file plan or writing into ~/.claude/.
func TestInstallWizardConfirmsBeforeWritingAndWritesNoAgentFiles(t *testing.T) {
	bin := buildKander(t)
	home, env := isolatedHome(t)
	for _, dir := range []string{".agents", ".local"} {
		if err := os.RemoveAll(filepath.Join(home, dir)); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(home, ".claude"), 0o755); err != nil {
		t.Fatal(err)
	}
	var childEnv []string
	for _, item := range childEnvWithoutKander(t, env) {
		if !strings.HasPrefix(item, "KANDER_CONFIG=") {
			childEnv = append(childEnv, item)
		}
	}
	nothingWritten := func(stage string) {
		t.Helper()
		for _, path := range []string{
			filepath.Join(home, ".agents"),
			filepath.Join(home, ".config", "kander"),
			filepath.Join(home, ".local"),
			filepath.Join(home, ".claude", "CLAUDE.md"),
		} {
			if _, err := os.Lstat(path); !os.IsNotExist(err) {
				t.Fatalf("install cancelled at %s wrote %s: %v", stage, path, err)
			}
		}
	}
	step := func(run *ptySession, text string) {
		t.Helper()
		if !run.waitForPlain(text, 15*time.Second) {
			t.Fatalf("missing %q: %s", text, run.text())
		}
	}
	// Each run must have exited before the next one starts and before the test ends: the
	// doctor report streams, so its last line shows while install still writes into the
	// temporary home, and a process killed by the cleanup can still be writing when
	// t.TempDir removes the home.
	exited := func(run *ptySession) {
		t.Helper()
		select {
		case <-run.done:
		case <-time.After(10 * time.Second):
			t.Fatalf("install did not exit: %s", run.text())
		}
	}
	// Ctrl+C at the language step: nothing is written.
	cancel := startPTYAt(t, home, bin, childEnv, "--lang", "en", "install")
	step(cancel, "Language")
	cancel.send("\x03")
	exited(cancel)
	step(cancel, "Installation cancelled")
	nothingWritten("the language step")
	// Cancel on the confirmation page: still nothing is written.
	declined := startPTYAt(t, home, bin, childEnv, "--lang", "en", "install")
	step(declined, "Language")
	declined.send("\r")
	step(declined, "does not change the global configuration files")
	declined.send("\r")
	step(declined, "Install a server on this host")
	declined.send("\r")
	step(declined, "Server listen scope")
	declined.send("\r")
	step(declined, "Confirm the installation")
	declined.send("\x1b[B")
	declined.send("\r")
	step(declined, "Installation cancelled")
	exited(declined)
	nothingWritten("the confirmation page")
	// Confirming installs and prints the doctor report with the kander init example.
	run := startPTYAt(t, home, bin, childEnv, "--lang", "en", "install")
	step(run, "Language")
	run.send("\r")
	step(run, "does not change the global configuration files")
	run.send("\r")
	step(run, "Install a server on this host")
	run.send("\r")
	step(run, "Server listen scope")
	run.send("\r")
	step(run, "Confirm the installation")
	run.send("\r")
	step(run, "kander init")
	exited(run)
	out := run.text()
	for _, forbidden := range []string{"Kander will write these agent files", "kander-leader/SKILL.md", "Choose the agents"} {
		if strings.Contains(out, forbidden) {
			t.Fatalf("wizard showed retired agent-file prompt %q: %s", forbidden, out)
		}
	}
	if _, err := os.Stat(filepath.Join(home, ".agents", "kander", "leader", "leader.md")); err != nil {
		t.Fatalf("leader.md not extracted: %v", err)
	}
	entries, err := os.ReadDir(filepath.Join(home, ".claude"))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("install wrote into ~/.claude/: %v", entries)
	}
}
