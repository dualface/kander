package menu

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/install"
	"github.com/dualface/kander/v2/internal/install/installtest"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/version"
)

func writeRulesFile(t *testing.T, path, contents string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(contents), 0o644); err != nil {
		t.Fatal(err)
	}
}

func hasWarning(lines []ReportLine) bool {
	for _, line := range lines {
		if line.Level == LevelWarning {
			return true
		}
	}
	return false
}

// TestGlobalOperationsNeverWriteOutsideAllowedDirectories verifies the global write boundary:
// after pre-creating ~/.claude/, ~/.codex/, and ~/.pi/agent/ in an isolated HOME, running
// install.Perform, doctor repair, version refresh, legacy cleanup, and Options Finish/Save
// creates or modifies paths only under ~/.agents/kander/, ~/.config/kander/,
// ~/.local/share/kander/, or ~/.local/bin/.
func TestGlobalOperationsNeverWriteOutsideAllowedDirectories(t *testing.T) {
	isolateOverlay(t)
	home := t.TempDir()
	if resolved, err := filepath.EvalSymlinks(home); err == nil {
		home = resolved
	}
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("XDG_DATA_HOME", "")
	t.Setenv("PATH", t.TempDir())
	t.Setenv(config.EnvConfig, filepath.Join(home, ".config", "kander", "config.json"))
	t.Setenv(remote.EnvClientHome, filepath.Join(home, ".local", "share", "kander", "client"))
	installtest.IsolateAgentConfigEnv(t)
	t.Chdir(t.TempDir())

	preCreated := []string{
		filepath.Join(home, ".claude"),
		filepath.Join(home, ".codex"),
		filepath.Join(home, ".pi", "agent"),
	}
	for _, dir := range preCreated {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	// 1. install.Perform
	if _, err := install.Perform(install.Request{Language: "en"}); err != nil {
		t.Fatalf("install.Perform: %v", err)
	}

	// 2. doctor (with repair)
	DoctorReport(TerminalTools{})

	// 3. version refresh
	oldVersion := version.Version
	version.Version = "2.99.0"
	versionRefreshInjected.Store(true)
	oldGlobal := runningFromGlobalEntry
	runningFromGlobalEntry = func() (bool, error) { return true, nil }
	t.Cleanup(func() {
		version.Version = oldVersion
		versionRefreshInjected.Store(false)
		runningFromGlobalEntry = oldGlobal
	})
	if res := RefreshForVersion(); res.Status != VersionRefreshDone {
		t.Fatalf("RefreshForVersion = %+v", res)
	}

	// 4. shared legacy cleanup (both automatic-mode and forced)
	paths, err := config.GlobalInstallPaths()
	if err != nil {
		t.Fatal(err)
	}
	if res := install.CleanLegacy(paths, false); res.Err != nil {
		t.Fatalf("CleanLegacy(false): %v", res.Err)
	}
	if res := install.CleanLegacy(paths, true); res.Err != nil {
		t.Fatalf("CleanLegacy(true): %v", res.Err)
	}

	// 5. Options session Finish + SaveAllDirty
	cfg, err := config.LoadScope(false)
	if err != nil {
		t.Fatal(err)
	}
	session, err := NewSessionForTest(cfg)
	if err != nil {
		t.Fatal(err)
	}
	session.SetTUIField("theme", "dark")
	if _, err := session.Finish(); err != nil {
		t.Fatalf("session.Finish: %v", err)
	}
	if _, err := session.SaveAllDirty(); err != nil {
		t.Fatalf("session.SaveAllDirty: %v", err)
	}

	// Walk the entire temporary HOME and assert every path is either a pre-created agent dir
	// (still completely empty) or inside the four allowed Kander directories (and their ancestors).
	allowedRoots := []string{
		filepath.Join(home, ".agents", "kander"),
		filepath.Join(home, ".config", "kander"),
		filepath.Join(home, ".local", "share", "kander"),
		filepath.Join(home, ".local", "bin"),
	}
	allowedExact := map[string]bool{
		home:                                   true,
		filepath.Join(home, ".agents"):         true,
		filepath.Join(home, ".config"):         true,
		filepath.Join(home, ".local"):          true,
		filepath.Join(home, ".local", "share"): true,
		filepath.Join(home, ".claude"):         true,
		filepath.Join(home, ".codex"):          true,
		filepath.Join(home, ".pi"):             true,
		filepath.Join(home, ".pi", "agent"):    true,
	}
	isAllowed := func(p string) bool {
		if allowedExact[p] {
			return true
		}
		for _, root := range allowedRoots {
			if p == root || strings.HasPrefix(p, root+string(filepath.Separator)) {
				return true
			}
		}
		return false
	}
	if err := filepath.WalkDir(home, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !isAllowed(p) {
			t.Errorf("unexpected path written outside allowed Kander directories: %s", p)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	for _, dir := range preCreated {
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		if len(entries) != 0 {
			t.Fatalf("agent directory %s is not empty: %v", dir, entries)
		}
	}
}
