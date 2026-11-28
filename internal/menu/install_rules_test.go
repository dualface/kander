package menu

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/command/commandtest"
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

// TestOptionsAndDoctorCompatWithLegacyInstallRules verifies that legacy install_rules keys in
// scope config.json and project .kander-config.json produce no config_ignored notices, keep
// custom agents usable, and are dropped on Options scope and overlay saves without writing
// anything into agent directories.
func TestOptionsAndDoctorCompatWithLegacyInstallRules(t *testing.T) {
	isolateOverlay(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	installtest.IsolateAgentConfigEnv(t)
	work := t.TempDir()
	t.Chdir(work)
	scopePath := filepath.Join(t.TempDir(), "config.json")
	t.Setenv(config.EnvConfig, scopePath)

	scopeDoc := defaultPayload(map[string]any{
		"welcome_complete": true,
		"language":         "en",
		"install_rules":    "legacy-string",
		"agents": map[string]any{
			"codex":   map[string]any{"install_rules": false},
			"pi":      map[string]any{"install_rules": false, "config_dir": filepath.Join(home, ".pi", "agent")},
			"wrapper": map[string]any{"path": "claude", "dialect": "claude", "install_rules": false},
		},
	})
	rawScope, err := json.Marshal(scopeDoc)
	if err != nil {
		t.Fatal(err)
	}
	writeRulesFile(t, scopePath, string(rawScope))
	overlayPath := filepath.Join(work, config.OverlayFilename)
	writeRulesFile(t, overlayPath, `{"install_rules":false,"launcher":"tmux","agents":{"codex":{"install_rules":false},"wrapper":{"install_rules":"bad"}}}`)

	loaded, err := config.Load(false)
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.Ignored) != 0 || len(loaded.UnusableAgents) != 0 || !config.HasAgent(loaded, "wrapper") {
		t.Fatalf("ignored=%+v unusable=%+v hasWrapper=%v", loaded.Ignored, loaded.UnusableAgents, config.HasAgent(loaded, "wrapper"))
	}

	// kander config --json emits no install_rules key and no config_ignored notice for it.
	code, stdout, stderr := commandtest.Capture(func() int {
		return commandtest.Run(NewConfigCommand(), "--json")
	})
	if code != 0 || stderr != "" {
		t.Fatalf("config --json: code=%d stderr=%q stdout=%s", code, stderr, stdout)
	}
	if strings.Contains(stdout, "install_rules") || strings.Contains(stdout, "config_ignored") {
		t.Fatalf("config --json leaked install_rules or config_ignored: %s", stdout)
	}

	// Doctor does not report legacy install_rules as ignored.
	lines := CaptureReport(func() {
		reportIgnoredConfig(loaded)
	})
	if text := reportText(lines); text != "" {
		t.Fatalf("doctor reported legacy install_rules as forward-compat issue:\n%s", text)
	}

	// Options saves drop legacy install_rules from both scope config.json and project overlay.
	rawOverlay, err := config.ReadOverlayFile(overlayPath)
	if err != nil {
		t.Fatal(err)
	}
	session, err := NewSessionForTest(loaded)
	if err != nil {
		t.Fatal(err)
	}
	session.AttachOverlay(config.OverlayLocation{Path: overlayPath}, rawOverlay)
	session.SetTUIField("theme", "dark")
	if err := session.SetTarget(config.TargetOverlay); err != nil {
		t.Fatal(err)
	}
	session.SetLauncher("foreground")
	if _, err := session.Finish(); err != nil {
		t.Fatal(err)
	}
	if _, err := session.SaveAllDirty(); err != nil {
		t.Fatal(err)
	}
	savedScope, err := os.ReadFile(scopePath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(savedScope), "install_rules") {
		t.Fatalf("scope save kept install_rules: %s", savedScope)
	}
	savedOverlay, err := os.ReadFile(overlayPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(savedOverlay), "install_rules") {
		t.Fatalf("overlay save kept install_rules: %s", savedOverlay)
	}
	reloaded, err := config.LoadScope(false)
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.Agents["pi"].ConfigDir != filepath.Join(home, ".pi", "agent") || !config.HasAgent(reloaded, "wrapper") {
		t.Fatalf("scope save lost surviving agents: %+v", reloaded.Agents)
	}
}
