//go:build unix

package menu

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/install/installtest"
)

// TestOptionsAndDoctorCompatWithLegacyInstallRules verifies that legacy install_rules keys in
// scope config.json and project .kander-config.json produce no config_ignored notices, keep
// custom agents usable, and are dropped on Options scope and overlay saves without writing
// anything into agent directories.
func TestOptionsAndDoctorCompatWithLegacyInstallRules(t *testing.T) {
	preserveBoundLanguage(t)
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
