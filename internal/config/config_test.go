package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"testing/fstest"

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

type testRepo struct {
	root, main, scope, overlay string
}

func setupRepo(t *testing.T) testRepo {
	t.Helper()
	setupHome(t)
	root := t.TempDir()
	main := initGitRepo(t, filepath.Join(root, "repo"))
	t.Chdir(main)
	scope := filepath.Join(root, "config.json")
	t.Setenv(EnvConfig, scope)
	return testRepo{root: root, main: main, scope: scope, overlay: filepath.Join(main, OverlayFilename)}
}

func setupRepoScope(t *testing.T) testRepo {
	t.Helper()
	r := setupRepo(t)
	writeScopeFile(t, r.scope)
	return r
}

func completeDefaultConfig() *Config {
	cfg := DefaultConfig()
	cfg.WelcomeComplete = true
	return cfg
}

func writeJSONFile(t *testing.T, path string, payload any) []byte {
	t.Helper()
	testkit.WriteConfig(t, path, payload)
	return []byte(testkit.ReadFile(t, path))
}

func writeScopeFile(t *testing.T, path string) *Config {
	t.Helper()
	t.Setenv(EnvConfig, path)
	cfg := completeDefaultConfig()
	testassert.NoErr(t, testassert.ErrOf(Save(cfg)))
	return cfg
}

func defaultRaw(t *testing.T) map[string]any {
	t.Helper()
	raw, err := decodeJSON(testkit.MarshalJSON(t, DefaultConfig()))
	testassert.NoErr(t, err)
	return raw.(map[string]any)
}

func scopeDocument(t *testing.T) map[string]any {
	t.Helper()
	raw := defaultRaw(t)
	raw["welcome_complete"] = true
	return raw
}

func writeScope(t *testing.T, doc map[string]any) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.json")
	testkit.WriteConfig(t, path, doc, testkit.SetConfigEnv())
	return path
}

func writeRawScope(t *testing.T, raw string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.json")
	testkit.WriteConfig(t, path, raw, testkit.SetConfigEnv())
	return path
}

func readScope(t *testing.T, path string) map[string]any {
	t.Helper()
	raw, err := decodeJSON([]byte(testkit.ReadFile(t, path)))
	testassert.NoErr(t, err)
	return raw.(map[string]any)
}

func jsonPath(doc map[string]any, path ...string) (any, bool) { return OverlayGet(doc, path...) }

func mustDocument(t *testing.T, cfg *Config) map[string]any {
	t.Helper()
	raw, err := DocumentFromConfig(cfg)
	return testassert.Must(t, raw, err)
}

func mustLoad(t *testing.T, allowIncomplete bool) *Config {
	t.Helper()
	cfg, err := Load(allowIncomplete)
	return testassert.Must(t, cfg, err)
}

func mustLoadScope(t *testing.T, allowIncomplete bool) *Config {
	t.Helper()
	cfg, err := LoadScope(allowIncomplete)
	return testassert.Must(t, cfg, err)
}

func mustValidate(t *testing.T, doc map[string]any) *Config {
	t.Helper()
	cfg, err := Validate(doc)
	return testassert.Must(t, cfg, err)
}

func mustValidateJSON(t *testing.T, data []byte) *Config {
	t.Helper()
	cfg, err := ValidateJSON(data)
	return testassert.Must(t, cfg, err)
}

func mustReadOverlay(t *testing.T, path string) map[string]any {
	t.Helper()
	raw, err := ReadOverlayFile(path)
	return testassert.Must(t, raw, err)
}

func mustRepair(t *testing.T) (*Config, RepairResult) {
	t.Helper()
	cfg, res, err := Repair(nil)
	testassert.NoErr(t, err)
	return cfg, res
}

func mustFormatLines(t *testing.T, cfg *Config) string {
	t.Helper()
	lines, err := FormatConfigLines(cfg, "")
	testassert.NoErr(t, err)
	return strings.Join(lines, "\n")
}

func mustApplyOverlay(t *testing.T, scope *Config, overlay map[string]any) *Config {
	t.Helper()
	cfg, err := ApplyOverlay(scope, overlay)
	return testassert.Must(t, cfg, err)
}

func mustMergeOverlayOnRaw(t *testing.T, raw, overlay map[string]any) *Config {
	t.Helper()
	cfg, err := MergeOverlayOnRaw(raw, overlay)
	return testassert.Must(t, cfg, err)
}

func assertNotExist(t *testing.T, path string, msg ...any) {
	t.Helper()
	_, err := os.Stat(path)
	testassert.True(t, os.IsNotExist(err), msg...)
}

func parseAgentDoc(t *testing.T, name string, doc map[string]any) (AgentDefinition, error) {
	t.Helper()
	return parseAgentDefinitionFile(name+".json", name, testkit.MarshalJSON(t, doc))
}

func readEmbeddedDoc(t *testing.T, name string) map[string]any {
	t.Helper()
	data, err := embeddedAgentFS.ReadFile("agents/" + name + ".json")
	testassert.NoErr(t, err)
	var doc map[string]any
	testassert.NoErr(t, json.Unmarshal(data, &doc))
	return doc
}

func loadEmbeddedDoc(t *testing.T, name string, doc map[string]any) (map[string]AgentDefinition, error) {
	t.Helper()
	_, agents, err := loadEmbeddedAgentsFrom(fstest.MapFS{
		"index.json":   {Data: []byte(`["` + name + `"]`)},
		name + ".json": {Data: testkit.MarshalJSON(t, doc)},
	})
	return agents, err
}

func minimalPayload(overrides map[string]any) map[string]any {
	reviewers := map[string]any{}
	for _, role := range ReviewRoles {
		reviewers[role] = "cursor"
	}
	payload := map[string]any{
		"schema_version":   1,
		"welcome_complete": true,
		"kanban_agent":     "cursor",
		"launcher":         "tmux",
		"reviewers":        reviewers,
		"models":           map[string]any{},
	}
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
	testassert.Eq(t, paths, want)
}

func TestLegacyProjectEntryIsOnlyNamed(t *testing.T) {
	root := setupHome(t)
	project := initGitRepo(t, filepath.Join(root, "app"))
	got, ok := LegacyProjectInstallRootOf(filepath.Join(project, ".kander", "bin", "kander"))
	testassert.True(t, ok)
	testassert.Eq(t, got, filepath.Join(project, ".kander"))
	for _, entry := range []string{
		filepath.Join(root, "src", "cmd", "kander", "kander"),
		filepath.Join(root, "app", ".kander", "kander"),
		filepath.Join(root, "app", "kander", "bin", "kander"),
	} {
		testassert.False(t, testassert.OkOf(LegacyProjectInstallRootOf(entry)), "%s named a legacy root", entry)
	}
}

func TestPosixUppercaseKanderDirIsNotLegacyProject(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows treats .KANDER as the project directory")
	}
	root := setupHome(t)
	testassert.False(t, testassert.OkOf(LegacyProjectInstallRootOf(filepath.Join(root, "cased", ".KANDER", "bin", "kander"))))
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
	got, err = MainWorktree(plain)
	testassert.NoErr(t, err)
	testassert.Eq(t, got, "", "non-Git main")
}

func TestConfigPath(t *testing.T) {
	t.Run("keeps env override", func(t *testing.T) {
		override := filepath.Join(setupHome(t), "override-config.json")
		t.Setenv(EnvConfig, override)
		got, err := ConfigPath()
		testassert.NoErr(t, err)
		testassert.Eq(t, got, override)
	})
	t.Run("follows global scope without override", func(t *testing.T) {
		home := setupHome(t)
		got, err := ConfigPath()
		testassert.NoErr(t, err)
		testassert.Eq(t, got, filepath.Join(home, ".config", "kander", "config.json"))
	})
}

func TestValidateTUI(t *testing.T) {
	testassert.Eq(t, DefaultTUI().Columns, 5, "default columns")
	cfg := mustValidateJSON(t, testkit.MarshalJSON(t, minimalPayload(map[string]any{
		"tui": map[string]any{
			"columns": 4, "min_column_width": 36, "refresh": 10,
			"compact": true, "single": true, "theme": "dark",
		},
	})))
	testassert.False(t, cfg.TUI.Columns != 4 || cfg.TUI.Theme != "dark" || !cfg.TUI.Single || !cfg.TUI.Compact, "tui=%+v", cfg.TUI)
	legacyConfig := mustValidateJSON(t, testkit.MarshalJSON(t, minimalPayload(map[string]any{"tui": map[string]any{
		"columns": 4, "min_column_width": 36, "refresh": 10, "single": false, "theme": "dark",
	}})))
	testassert.False(t, legacyConfig.TUI.Compact, "legacy compact")

	for name, tui := range map[string]any{
		"compact type":  map[string]any{"compact": "yes", "columns": 3, "min_column_width": 40, "refresh": 30, "single": false, "theme": "auto"},
		"columns range": map[string]any{"columns": 8, "min_column_width": 40, "refresh": 30, "single": false, "theme": "auto"},
		"refresh type":  map[string]any{"columns": 3, "min_column_width": 40, "refresh": "fast", "single": false, "theme": "auto"},
		"unknown theme": map[string]any{"columns": 3, "min_column_width": 40, "refresh": 30, "single": false, "theme": "blue"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := ValidateJSON(testkit.MarshalJSON(t, minimalPayload(map[string]any{"tui": tui})))
			testassert.True(t, IsError(err), "expected config error, got %v", err)
		})
	}
}
