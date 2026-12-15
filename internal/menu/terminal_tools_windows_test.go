//go:build windows

package menu

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

// Native Windows has no tmux, so doctor must neither probe nor report it — even
// when a runnable tmux (msys/cygwin) happens to sit on PATH, because kander
// still rejects the tmux launcher on Windows.
func TestCheckTerminalToolsSkipsTmuxOnWindows(t *testing.T) {
	bin := t.TempDir()
	testkit.WriteExecutable(t, bin, "tmux.cmd", "@echo off")
	t.Setenv("PATH", bin)
	t.Setenv("LOCALAPPDATA", t.TempDir())
	testassert.NotEq(t, lookPath("tmux"), "", "fake tmux is not discoverable; the assertion below would be vacuous")
	testassert.Eq(t, CheckTerminalTools().Tmux, TerminalTool{}, "tmux probed on windows")
}

// The official installer only writes herdr into the registry PATH, which the
// current process cannot see. Finding it in the default install directory must
// not be reported as "not installed", nor prompt for another install.
func TestHerdrDetectedOutsidePathOnWindows(t *testing.T) {
	local := t.TempDir()
	binary := testkit.WriteExecutable(t, filepath.Join(local, "Programs", "Herdr", "bin"), "herdr.exe", "fake")
	t.Setenv("PATH", t.TempDir())
	t.Setenv("LOCALAPPDATA", local)

	tools := CheckTerminalTools()
	testassert.False(t, tools.Herdr.Available(), "off-PATH herdr must not count as available: %+v", tools.Herdr)
	testassert.Eq(t, tools.Herdr.OffPath, binary, "off-PATH herdr not found: %+v", tools.Herdr)
	testassert.False(t, tools.NeedsHerdrInstall(), "herdr is already installed; must not offer to install it again")
}

// herdr has a native Windows build, so doctor must stop calling herdr/auto unavailable.
func TestDoctorLauncherAvailableOnWindows(t *testing.T) {
	installed := TerminalTools{Herdr: TerminalTool{Path: `C:\herdr.exe`}}
	// Installed but not on PATH yet: doctor should say to reopen the terminal rather than rewrite the launcher.
	offPath := TerminalTools{Herdr: TerminalTool{OffPath: `C:\herdr.exe`}}
	missing := TerminalTools{}
	for _, tc := range []struct {
		launcher string
		tools    TerminalTools
		want     bool
	}{
		{"console", missing, true},
		{"foreground", missing, true},
		{"herdr", installed, true},
		{"herdr", offPath, true},
		{"herdr", missing, false},
		{"auto", installed, true},
		{"auto", offPath, true},
		{"auto", missing, false},
		{"tmux", installed, false},
		{"tmux-session", installed, false},
	} {
		testassert.Eq(t, doctorLauncherAvailable(tc.launcher, tc.tools), tc.want, "%s (herdr=%v)", tc.launcher, tc.tools.Herdr.Available())
	}
}

// doctor's launcher validation must not hard-reject herdr on Windows either:
// with herdr installed and the process already inside herdr, it should only hint
// that herdr creates a tab in the current workspace, never warn about herdr.
func TestValidateConfiguredResourcesAcceptsHerdrOnWindows(t *testing.T) {
	t.Setenv("HERDR_ENV", "1")
	t.Setenv("HERDR_WORKSPACE_ID", "w1")

	cfg := config.DefaultConfig()
	cfg.Launcher, cfg.WelcomeComplete = "herdr", true
	agents := map[string]agentState{}
	for _, name := range config.ExecutionAgents {
		agents[name] = agentState{Path: `C:\agent.exe`, Version: "1", Review: true}
	}

	herdrWarning := func(tools TerminalTools) (bool, []ReportLine) {
		lines := CaptureReport(func() { validateConfiguredResources(cfg, agents, tools) })
		warned := slices.ContainsFunc(lines, func(l ReportLine) bool {
			return l.Level == LevelWarning && strings.Contains(l.Text, "herdr")
		})
		return warned, lines
	}

	warned, lines := herdrWarning(TerminalTools{Herdr: TerminalTool{Path: `C:\herdr.exe`}})
	testassert.False(t, warned, "herdr rejected on Windows: %+v", lines)
	testassert.True(t, slices.ContainsFunc(lines, func(l ReportLine) bool { return strings.Contains(l.Text, "herdr") }), "missing herdr report line: %+v", lines)

	// It must still warn when herdr is unavailable, otherwise the assertion above is vacuous.
	warned, lines = herdrWarning(TerminalTools{})
	testassert.True(t, warned, "expected warning when herdr unavailable: %+v", lines)
}
