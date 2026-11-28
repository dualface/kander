//go:build linux

package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestInstallWizardAsksOnlyLanguageAndWritesNoAgentFiles drives kander install:
// cancelling at the language step writes nothing, and completing the language step
// installs without showing any agent file plan or writing into ~/.claude/.
func TestInstallWizardAsksOnlyLanguageAndWritesNoAgentFiles(t *testing.T) {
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
	// Cancel at the language step: nothing is written.
	cancel := startPTYAt(t, home, bin, childEnv, "--lang", "en", "install")
	if !cancel.waitForPlain("enter submit", 10*time.Second) {
		t.Fatalf("missing language step: %s", cancel.text())
	}
	cancel.send("\x03")
	select {
	case <-cancel.done:
	case <-time.After(10 * time.Second):
		t.Fatalf("install did not exit: %s", cancel.text())
	}
	if !strings.Contains(cancel.text(), "installation cancelled") {
		t.Fatalf("missing cancel notice: %s", cancel.text())
	}
	for _, path := range []string{
		filepath.Join(home, ".agents"),
		filepath.Join(home, ".config", "kander"),
		filepath.Join(home, ".local"),
		filepath.Join(home, ".claude", "CLAUDE.md"),
	} {
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Fatalf("cancelled install wrote %s: %v", path, err)
		}
	}
	// Confirming Language completes directly without any agent file plan or multi-select.
	run := startPTYAt(t, home, bin, childEnv, "--lang", "en", "install")
	if !run.waitForPlain("enter submit", 10*time.Second) {
		t.Fatalf("missing language step: %s", run.text())
	}
	run.send("\r")
	if !run.waitForPlain("Doctor report above", 20*time.Second) {
		t.Fatalf("install did not complete after language confirmation: %s", run.text())
	}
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
