package install

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
)

func TestCleanLegacyRemovesReferencesOnEveryRunAndTheOldMarker(t *testing.T) {
	home := setupInstallHome(t)
	paths, _ := config.GlobalInstallPaths()
	marker := filepath.Join(paths.RulesDir, globalCleanupFileName)
	writeIntegrateFile(t, marker, `{"version":2,"config_dirs":[]}`+"\n")
	claude := filepath.Join(home, ".claude", "CLAUDE.md")
	writeIntegrateFile(t, claude, "# Mine\n\n@~/.agents/kander/KANDER-AGENTS.md\n")

	first := CleanLegacy(paths)
	if !first.Ran || first.Err != nil || !slices.Equal(first.Removed, []string{claude, marker}) || !first.GlobalRulesChanged {
		t.Fatalf("first=%+v", first)
	}
	if got := readBytes(t, claude); got != "# Mine\n" {
		t.Fatalf("CLAUDE.md=%q", got)
	}
	if _, err := os.Lstat(marker); !os.IsNotExist(err) {
		t.Fatalf("old startup marker kept: %v", err)
	}
	// No marker skips the next run: a reference written afterwards is removed by the next doctor.
	writeIntegrateFile(t, claude, "@~/.agents/kander/KANDER-AGENTS.md\n")
	again := CleanLegacy(paths)
	if !again.Ran || again.Err != nil || !slices.Equal(again.Removed, []string{claude}) {
		t.Fatalf("again=%+v", again)
	}
	if _, err := os.Lstat(marker); !os.IsNotExist(err) {
		t.Fatalf("cleanup wrote a marker: %v", err)
	}
}

func TestCleanLegacySkipsWhileAnotherProcessHoldsTheLock(t *testing.T) {
	home := setupInstallHome(t)
	paths, _ := config.GlobalInstallPaths()
	claude := filepath.Join(home, ".claude", "CLAUDE.md")
	writeIntegrateFile(t, claude, "@~/.agents/kander/KANDER-AGENTS.md\n")
	if err := fs.EnsureInheritedDirectoryPath(paths.RulesDir); err != nil {
		t.Fatal(err)
	}
	lockPath := filepath.Join(paths.RulesDir, globalCleanupLockName)
	anchor, err := fileAnchor(lockPath)
	if err != nil {
		t.Fatal(err)
	}
	file, err := fs.OpenLockFile(anchor, lockPath)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	lock, taken, err := fs.TryLockExclusive(file)
	if err != nil || !taken {
		t.Fatalf("lock taken=%v err=%v", taken, err)
	}
	if result := CleanLegacy(paths); result.Ran || result.Err != nil {
		t.Fatalf("cleanup ran under another holder: %+v", result)
	}
	if got := readBytes(t, claude); !strings.Contains(got, "KANDER-AGENTS.md") {
		t.Fatalf("file changed under another holder: %q", got)
	}
	if err := lock.Unlock(); err != nil {
		t.Fatal(err)
	}
	if result := CleanLegacy(paths); !result.Ran || len(result.Removed) != 1 {
		t.Fatalf("cleanup after release=%+v", result)
	}
}

func TestCleanLegacyFailureIsRetriedByTheNextRun(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX permissions")
	}
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	home := setupInstallHome(t)
	paths, _ := config.GlobalInstallPaths()
	dir := filepath.Join(home, ".codex")
	writeIntegrateFile(t, filepath.Join(dir, "AGENTS.md"), "# Mine\n\n@~/.agents/kander/KANDER-AGENTS.md\n")
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
	if result := CleanLegacy(paths); !result.Ran || result.Err == nil {
		t.Fatalf("result=%+v", result)
	}
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if retry := CleanLegacy(paths); !retry.Ran || retry.Err != nil || len(retry.Removed) != 1 {
		t.Fatalf("retry=%+v", retry)
	}
}

// A global rules file that links to another account's file is edited in the real file; the
// link stays, and nothing is deleted through it.
func TestGlobalCleanupEditsTheRealFileOfALinkedRulesFile(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need privileges on Windows")
	}
	home := setupInstallHome(t)
	paths, _ := config.GlobalInstallPaths()
	real := filepath.Join(home, ".claude", "CLAUDE.md")
	writeIntegrateFile(t, real, "@~/.agents/kander/KANDER-AGENTS.md\n")
	account := filepath.Join(home, ".claude-account2")
	if err := os.MkdirAll(account, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(account, "CLAUDE.md")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CLAUDE_CONFIG_DIR", account)
	result := CleanLegacy(paths)
	if result.Err != nil || len(result.Removed) != 1 {
		t.Fatalf("result=%+v", result)
	}
	if info, err := os.Lstat(link); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("link removed: %v", err)
	}
	if got := readBytes(t, real); got != "" {
		t.Fatalf("real file=%q", got)
	}
}

func TestGlobalCleanupKeepsUserContent(t *testing.T) {
	home := setupInstallHome(t)
	paths, _ := config.GlobalInstallPaths()
	codex := filepath.Join(home, ".codex", "AGENTS.md")
	body := "# Mine\n\nSee `~/.agents/kander/KANDER-AGENTS.md` for the workflow.\n\n<!-- @~/.agents/kander/KANDER-AGENTS.md -->\n"
	writeIntegrateFile(t, codex, body)
	if result := CleanLegacy(paths); result.Err != nil || result.Changed() {
		t.Fatalf("result=%+v", result)
	}
	if got := readBytes(t, codex); got != body {
		t.Fatalf("user content changed: %q", got)
	}
}

// A home with only the flat layout of earlier releases (~/.agents/KANDER-AGENTS.md, no
// ~/.agents/kander/) still has its global injection removed.
func TestCleanLegacyRunsForTheFlatLegacyLayout(t *testing.T) {
	home := setupInstallHome(t)
	paths, _ := config.GlobalInstallPaths()
	writeIntegrateFile(t, legacyRulesEntry(paths), "# Kander entry\n")
	claude := filepath.Join(home, ".claude", "CLAUDE.md")
	writeIntegrateFile(t, claude, "# Mine\n\n@~/.agents/KANDER-AGENTS.md\n")
	codex := filepath.Join(home, ".codex", "AGENTS.md")
	if err := os.MkdirAll(filepath.Dir(codex), 0o755); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		if err := os.Symlink(legacyRulesEntry(paths), codex); err != nil {
			t.Fatal(err)
		}
	}
	result := CleanLegacy(paths)
	if !result.Ran || result.Err != nil || !slices.Contains(result.Removed, claude) {
		t.Fatalf("result=%+v", result)
	}
	if got := readBytes(t, claude); got != "# Mine\n" {
		t.Fatalf("CLAUDE.md=%q", got)
	}
	if runtime.GOOS != "windows" {
		if _, err := os.Lstat(codex); !os.IsNotExist(err) {
			t.Fatalf("link to the flat entry kept: %v", err)
		}
	}
}
