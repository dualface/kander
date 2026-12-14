package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

func setupHome(t *testing.T) string {
	t.Helper()
	home := testkit.IsolatedHome(t)
	t.Setenv(EnvLang, "cn")
	t.Setenv(EnvLangCLI, "")
	_ = os.Unsetenv("GIT_DIR")
	_ = os.Unsetenv("GIT_WORK_TREE")
	_ = os.Unsetenv("GIT_COMMON_DIR")
	resetLanguageState()
	isolateInheritedOverlay(t)
	return home
}

// isolateInheritedOverlay moves the test into a temporary working directory
// unless that directory is itself the overlay's project root (a fixture the
// test created). During go test the package directory resolves its overlay to
// the main worktree's .kander-config.json, which Load merges but
// SaveIfUnchanged does not, so a developer's own overlay would surface as a
// concurrent edit. It runs after the Git variables are cleared so resolution
// sees the same repository the test later uses. t.Chdir restores the package
// directory after the test.
func isolateInheritedOverlay(t *testing.T) {
	t.Helper()
	cwd, err := os.Getwd()
	testassert.NoErr(t, err)
	location, err := ResolveOverlayLocation(cwd)
	testassert.NoErr(t, err)
	if location.ProjectRoot != cwd {
		t.Chdir(t.TempDir())
	}
}

func resetLanguageState() {
	langMu.Lock()
	cliLanguageOverride = ""
	configLanguage = ""
	langMu.Unlock()
	_ = os.Unsetenv(EnvLangCLI)
}

func initGitRepo(t *testing.T, path string) string {
	t.Helper()
	return testkit.InitGitRepo(t, testkit.WithDir(path), testkit.WithInitialCommit())
}

func runGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	if len(args) >= 2 && args[0] == "-C" && args[1] == dir {
		args = args[2:]
	}
	testkit.RunGit(t, dir, args...)
}

func sameRealPath(t *testing.T, left, right string) bool {
	t.Helper()
	a, err := filepath.EvalSymlinks(left)
	if err != nil {
		a = left
	}
	b, err := filepath.EvalSymlinks(right)
	if err != nil {
		b = right
	}
	a, _ = filepath.Abs(a)
	b, _ = filepath.Abs(b)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

func assertSameRealPath(t *testing.T, left, right string) {
	t.Helper()
	testassert.True(t, sameRealPath(t, left, right), "%s != %s", left, right)
}

func minimalPayload(overrides map[string]any) map[string]any {
	payload := map[string]any{
		"schema_version":   1,
		"welcome_complete": true,
		"kanban_agent":     "cursor",
		"launcher":         "tmux",
		"reviewers":        map[string]any{},
		"models":           map[string]any{},
	}
	reviewers := map[string]any{}
	for _, role := range ReviewRoles {
		reviewers[role] = "cursor"
	}
	payload["reviewers"] = reviewers
	for k, v := range overrides {
		payload[k] = v
	}
	return payload
}

func TestInstallPathsAreGlobalWhateverTheEntry(t *testing.T) {
	home := setupHome(t)
	paths, err := CurrentInstallPaths()
	testassert.NoErr(t, err)
	want := InstallPaths{
		ConfigPath: filepath.Join(home, ".config", "kander", "config.json"),
		RulesDir:   filepath.Join(home, ".agents", "kander"),
		BinDir:     filepath.Join(home, ".local", "bin"),
		ShareDir:   filepath.Join(home, ".local", "share", "kander"),
	}
	testassert.Eq(t, paths, want, "paths=%+v want %+v", paths, want)
}

func TestLegacyProjectEntryIsOnlyNamed(t *testing.T) {
	root := setupHome(t)
	project := initGitRepo(t, filepath.Join(root, "app"))
	entry := filepath.Join(project, ".kander", "bin", "kander")
	got, ok := LegacyProjectInstallRootOf(entry)
	testassert.False(t, !ok || got != filepath.Join(project, ".kander"), "legacy root=%q ok=%v", got, ok)
	for _, entry := range []string{
		filepath.Join(root, "src", "cmd", "kander", "kander"),
		filepath.Join(root, "app", ".kander", "kander"),
		filepath.Join(root, "app", "kander", "bin", "kander"),
	} {
		if got, ok := LegacyProjectInstallRootOf(entry); ok {
			t.Fatalf("%s named a legacy root %q", entry, got)
		}
	}
}

func TestPosixUppercaseKanderDirIsNotLegacyProject(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows treats .KANDER as the project directory")
	}
	root := setupHome(t)
	if got, ok := LegacyProjectInstallRootOf(filepath.Join(root, "cased", ".KANDER", "bin", "kander")); ok {
		t.Fatalf("legacy root=%q", got)
	}
}

func TestMainWorktreeIgnoresGitDirEnv(t *testing.T) {
	root := setupHome(t)
	main := initGitRepo(t, filepath.Join(root, "app"))
	other := initGitRepo(t, filepath.Join(root, "other"))
	linked := filepath.Join(root, "app-linked")
	runGit(t, main, "-C", main, "worktree", "add", "-q", linked, "HEAD")
	t.Setenv("GIT_DIR", filepath.Join(other, ".git"))
	got, err := MainWorktree(linked)
	testassert.NoErr(t, err)
	assertSameRealPath(t, main, got)
	exclude, err := GitInfoExcludePath(main)
	testassert.NoErr(t, err)
	assertSameRealPath(t, filepath.Join(main, ".git", "info", "exclude"), exclude)
	plain := filepath.Join(root, "plain")
	testassert.NoErr(t, os.Mkdir(plain, 0o755))
	t.Setenv("GIT_DIR", "")
	if got, err := MainWorktree(plain); err != nil || got != "" {
		t.Fatalf("non-Git main=%q err=%v", got, err)
	}
}

func TestConfigPathKeepsEnvOverride(t *testing.T) {
	root := setupHome(t)
	override := filepath.Join(root, "override-config.json")
	t.Setenv(EnvConfig, override)
	got, err := ConfigPath()
	testassert.NoErr(t, err)
	testassert.Eq(t, got, override, "got %s", got)
}

func TestConfigPathWithoutOverrideFollowsGlobalScope(t *testing.T) {
	home := setupHome(t)
	got, err := ConfigPath()
	testassert.NoErr(t, err)
	want := filepath.Join(home, ".config", "kander", "config.json")
	testassert.Eq(t, got, want)
}

func TestValidateTUI(t *testing.T) {
	testassert.Eq(t, DefaultTUI().Columns, 5, "default columns")
	valid := minimalPayload(map[string]any{
		"tui": map[string]any{
			"columns": 4, "min_column_width": 36, "refresh": 10,
			"compact": true, "single": true, "theme": "dark",
		},
	})
	payload, err := json.Marshal(valid)
	testassert.NoErr(t, err)
	cfg, err := ValidateJSON(payload)
	testassert.NoErr(t, err)
	testassert.False(t, cfg.TUI.Columns != 4 || cfg.TUI.Theme != "dark" || !cfg.TUI.Single || !cfg.TUI.Compact, "tui=%+v", cfg.TUI)
	legacy := minimalPayload(map[string]any{"tui": map[string]any{
		"columns": 4, "min_column_width": 36, "refresh": 10,
		"single": false, "theme": "dark",
	}})
	legacyPayload, err := json.Marshal(legacy)
	testassert.NoErr(t, err)
	legacyConfig, err := ValidateJSON(legacyPayload)
	testassert.False(t, err != nil || legacyConfig.TUI.Compact, "legacy compact=%v err=%v", legacyConfig.TUI.Compact, err)

	for name, tui := range map[string]any{
		"compact type":  map[string]any{"compact": "yes", "columns": 3, "min_column_width": 40, "refresh": 30, "single": false, "theme": "auto"},
		"columns range": map[string]any{"columns": 8, "min_column_width": 40, "refresh": 30, "single": false, "theme": "auto"},
		"refresh type":  map[string]any{"columns": 3, "min_column_width": 40, "refresh": "fast", "single": false, "theme": "auto"},
		"unknown theme": map[string]any{"columns": 3, "min_column_width": 40, "refresh": 30, "single": false, "theme": "blue"},
	} {
		t.Run(name, func(t *testing.T) {
			raw := minimalPayload(map[string]any{"tui": tui})
			data, err := json.Marshal(raw)
			testassert.NoErr(t, err)
			if _, err := ValidateJSON(data); !IsError(err) {
				t.Fatalf("expected config error, got %v", err)
			}
		})
	}
}
