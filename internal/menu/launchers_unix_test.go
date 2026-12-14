//go:build unix

package menu

import (
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/i18n/langtest"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

// fakeHC answers --version only: doctor must not ask hc about the core,
// because every hc command starts a missing one.
const fakeHC = `#!/bin/sh
case "$1" in
--version) printf '%s\n' 'hc 0.1.17' ;;
*) printf '%s\n' "doctor ran hc $*" >&2; exit 9 ;;
esac
`

// listenCore serves a fake core socket for the doctor subprocess and returns
// its path.
func listenCore(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "core.sock")
	listener, err := net.Listen("unix", path)
	testassert.NoErr(t, err)
	t.Cleanup(func() { _ = listener.Close() })
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			_ = conn.Close()
		}
	}()
	return path
}

func TestDoctorReportsMissingHC(t *testing.T) {
	h := newHarness(t)
	h.installFake(true)
	h.writeDefault(map[string]any{"launcher": "herdr-core", "language": "en", "welcome_complete": true})
	_, out := h.mustRun("doctor")
	testassert.True(t, strings.Contains(out, "hc: not installed") || strings.Contains(out, config.Text("menu.not_installed", "hc")), "missing hc not reported: %s", out)
	// Doctor repairs a herdr-core launcher without hc like any unavailable launcher.
	testassert.NotEq(t, h.readConfig().Launcher, "herdr-core")
}

func TestDoctorReportsHerdrCoreNotRunning(t *testing.T) {
	h := newHarness(t)
	h.installFake(true)
	h.fakeCommand("hc", fakeHC)
	missing := filepath.Join(t.TempDir(), "core.sock")
	h.setenv("HC_SOCKET", missing)
	h.writeDefault(map[string]any{"launcher": "herdr-core", "language": "en", "welcome_complete": true})
	code, _, out := h.run("doctor")
	testassert.NotEq(t, code, 0)
	testassert.Contains(t, out, "herdr-core is not running")
	testassert.Contains(t, out, "no core listens at "+missing)
	testassert.NotContains(t, out, "doctor ran hc")
	testassert.Eq(t, h.readConfig().Launcher, "herdr-core")
}

// With herdr-core configured, doctor names the execution agents (both task
// scales and the chat agent) that do not report through OSC 7501, as a hint:
// they still run there, so the check stays healthy.
func TestDoctorListsHerdrCoreAgentsWithoutProgramStatus(t *testing.T) {
	h := newHarness(t)
	h.installFake(true)
	h.fakeCommand("hc", fakeHC)
	h.setenv("HC_SOCKET", listenCore(t))
	h.fakeCommand("cursor-agent", "")
	h.fakeCommand("opencode", "")
	payload := defaultPayload(map[string]any{"launcher": "herdr-core", "language": "en", "welcome_complete": true,
		"kanban_agents": map[string]any{"large": "claude", "small": "cursor"}, "chat_agent": "opencode"})
	h.writeConfig(payload)
	_, out := h.mustRun("doctor")
	testassert.Contains(t, out, "(program_status): cursor, opencode.")
	testassert.Contains(t, out, "herdr-core: running")
	payload["kanban_agents"] = map[string]any{"large": "claude", "small": "claude"}
	payload["chat_agent"] = "claude"
	h.writeConfig(payload)
	_, out = h.mustRun("doctor")
	testassert.Contains(t, out, "launcher=herdr-core opens a new herdr-core terminal")
	testassert.Contains(t, out, "herdr-core: running")
}

func englishLauncherSession(t *testing.T) *Session {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	langtest.PreserveSelection(t, config.CLILanguage, config.ApplyLanguageArgument)
	config.ApplyLanguageArgument([]string{"kander", "--lang", "en"})
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	return &Session{Config: cfg, existing: cfg}
}

func TestLauncherChoicesOfferHerdrCoreAndLuvus(t *testing.T) {
	t.Run("herdr-core", func(t *testing.T) {
		session := englishLauncherSession(t)
		t.Setenv("PATH", t.TempDir())
		testassert.False(t, slices.Contains(launcherValues(session.LauncherChoices()), "herdr-core"), "herdr-core offered without hc")
		session.Config.Launcher = "herdr-core"
		choices := session.LauncherChoices()
		index := slices.Index(launcherValues(choices), "herdr-core")
		testassert.True(t, index >= 0)
		testassert.Eq(t, choices[index].Label, config.Text("herdr_core.menu_choice")+config.Text("menu.not_currently_installed"))

		bin := t.TempDir()
		testkit.WriteExecutable(t, bin, "hc", "#!/bin/sh\nexit 0\n")
		t.Setenv("PATH", bin)
		session.Config.Launcher = "auto"
		choices = session.LauncherChoices()
		index = slices.Index(launcherValues(choices), "herdr-core")
		testassert.True(t, index >= 0)
		testassert.Eq(t, choices[index].Label, config.Text("herdr_core.menu_choice"))
	})

	t.Run("luvus", func(t *testing.T) {
		session := englishLauncherSession(t)
		t.Setenv("PATH", t.TempDir())
		testassert.False(t, slices.Contains(launcherValues(session.LauncherChoices()), "luvus"), "luvus offered without luvus")
		session.Config.Launcher = "luvus"
		choices := session.LauncherChoices()
		index := slices.Index(launcherValues(choices), "luvus")
		testassert.True(t, index >= 0)
		testassert.Eq(t, choices[index].Label, config.Text("luvus.menu_choice")+config.Text("menu.not_currently_installed"))

		bin := t.TempDir()
		testkit.WriteExecutable(t, bin, "luvus", "#!/bin/sh\nexit 0\n")
		testkit.WriteExecutable(t, bin, "tmux", "#!/bin/sh\nexit 0\n")
		t.Setenv("PATH", bin)
		session.Config.Launcher = "auto"
		choices = session.LauncherChoices()
		testassert.True(t, slices.Equal(launcherValues(choices)[:4], []string{"auto", "tmux", "tmux-session", "luvus"}))
		testassert.Eq(t, choices[0].Label, "choose herdr-core, herdr, luvus, or tmux from the current environment")
		testassert.Eq(t, choices[3].Label, config.Text("luvus.menu_choice"))
	})
}

func TestDoctorLuvusLauncher(t *testing.T) {
	h := newHarness(t)
	h.installFake(true)
	h.fakeCommand("luvus", "")
	h.writeDefault(map[string]any{"launcher": "luvus", "language": "cn"})
	_, out := h.mustRun("doctor")
	testassert.Contains(t, out, "luvus: "+h.fakeBin)
	testassert.Contains(t, out, "launcher=luvus 需要当前处于 luvus pane (LUVUS_ENV=1)")
	h.setenv("LUVUS_ENV", "1")
	code, _, out := h.run("doctor")
	testassert.NotEq(t, code, 0)
	testassert.Contains(t, out, "LUVUS_PANE_ID 为空")
	h.setenv("LUVUS_PANE_ID", "3")
	_, out = h.mustRun("doctor")
	testassert.Contains(t, out, "launcher=luvus 会在 luvus 新标签中打开 pane")
	testassert.Eq(t, h.readConfig().Launcher, "luvus")
}

// Without luvus on PATH, doctor repairs a luvus launcher like an unavailable
// herdr; auto stays when luvus is the only terminal tool.
func TestDoctorRepairsUnavailableLuvus(t *testing.T) {
	h := newHarness(t)
	h.installFake(true)
	h.writeDefault(map[string]any{"launcher": "luvus"})
	h.mustRun("doctor")
	testassert.Eq(t, h.readConfig().Launcher, "tmux-session")

	h = newHarness(t)
	h.installFake(false)
	h.fakeCommand("luvus", "")
	h.writeDefault(map[string]any{"launcher": "auto"})
	_, out := h.mustRun("doctor")
	testassert.NotContains(t, out, "https://herdr.dev/install.sh")
	testassert.Contains(t, out, "处于 luvus 则新建 luvus tab")
	testassert.Eq(t, h.readConfig().Launcher, "auto")
}

func TestTerminalToolsProbe(t *testing.T) {
	for _, tc := range []struct {
		name, herdr, tmux, hc string
		wantInstall           bool
	}{
		{"missing", "", "", "", true},
		{"herdr", "echo herdr-version", "", "", false},
		{"tmux", "", "echo tmux-version", "", false},
		{"herdr-core-not-running", "", "", "echo hc-version", false},
		{"broken", "exit 1", "exit 1", "", true},
		{"broken-herdr-core", "", "", "exit 1", true},
		{"empty", "exit 0", "exit 0", "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t)
			t.Setenv("PATH", h.fakeBin)
			t.Setenv("HC_SOCKET", filepath.Join(h.root, "absent.sock"))
			for name, script := range map[string]string{"herdr": tc.herdr, "tmux": tc.tmux, "hc": tc.hc} {
				if script != "" {
					flag := "--version"
					if name == "tmux" {
						flag = "-V"
					}
					h.fakeCommand(name, "#!/bin/sh\n[ \"$1\" = \""+flag+"\" ] || exit 2\n"+script+"\n")
				}
			}
			testassert.Eq(t, CheckTerminalTools().NeedsHerdrInstall(), tc.wantInstall)
		})
	}
}

func TestDoctorDoesNotRecommendHerdrWhenHerdrCoreIsRunning(t *testing.T) {
	h := newHarness(t)
	h.installFake(false)
	h.fakeCommand("hc", fakeHC)
	h.setenv("HC_SOCKET", listenCore(t))
	h.writeDefault(map[string]any{"launcher": "foreground", "language": "en", "welcome_complete": true})
	_, out := h.mustRun("doctor")
	testassert.Contains(t, out, "herdr-core: running")
	testassert.NotContains(t, out, HerdrInstallCommand())
}

func TestTerminalToolProbeTimeout(t *testing.T) {
	h := newHarness(t)
	t.Setenv("PATH", h.fakeBin)
	h.fakeCommand("herdr", "#!/bin/sh\nexec /bin/sleep 30\n")
	started := time.Now()
	result := probeTerminalTool(herdrBackend())
	testassert.False(t, result.Available())
	testassert.NotEq(t, result.Error, "")
	testassert.True(t, time.Since(started) <= 10*time.Second, "probe took %v", time.Since(started))
}

func TestDoctorHerdrInstallConfirmation(t *testing.T) {
	for _, tc := range []struct {
		name, answers, curl string
		tty, tmux, run      bool
		message             string
	}{
		{"noninteractive", "", "exit 9", false, false, false, "安装 herdr："},
		{"decline", "2", "exit 9", true, false, false, "认证未验证"},
		{"default-skip", "", "exit 9", true, false, false, "认证未验证"},
		{"tmux-available", "", "exit 9", true, true, false, "认证未验证"},
		{"download-fails", "1", "exit 22", true, false, true, "herdr 安装失败"},
		{"installer-fails", "1", "printf '%s\\n' 'exit 9'", true, false, true, "herdr 安装失败"},
		{"installed-outside-path", "1", "printf '%s\\n' 'exit 0'", true, false, true, "当前进程仍无法使用 herdr"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t)
			h.installFake(tc.tmux)
			h.writeDefault(map[string]any{"launcher": "foreground"})
			marker := filepath.Join(h.root, "installer-ran")
			h.setenv("INSTALL_MARKER", marker)
			h.fakeCommand("curl", "#!/bin/sh\n[ \"$1\" = -fsSL ] && [ \"$2\" = https://herdr.dev/install.sh ] || exit 3\n: > \"$INSTALL_MARKER\"\n"+tc.curl+"\n")
			testassert.NoErr(t, os.Symlink("/bin/sh", filepath.Join(h.fakeBin, "sh")))
			var code int
			var out string
			if tc.tty {
				answers := tc.answers
				if tc.name == "default-skip" {
					answers = "\n"
				}
				code, out = h.runOnTTY(answers, "doctor")
			} else {
				code, _, out = h.run("doctor")
			}
			testassert.Eq(t, code, 0, "output=%s", out)
			testassert.Contains(t, out, tc.message)
			testassert.Contains(t, out, "检查完成：")
			if tc.name == "noninteractive" {
				testassert.Contains(t, out, "curl -fsSL https://herdr.dev/install.sh")
			}
			_, err := os.Stat(marker)
			testassert.Eq(t, err == nil, tc.run, "installer ran")
		})
	}
}

func TestHerdrInstallRechecksAvailability(t *testing.T) {
	h := newHarness(t)
	t.Setenv("PATH", h.fakeBin)
	t.Setenv("TEST_HERDR_BIN", filepath.Join(h.fakeBin, "herdr"))
	testassert.NoErr(t, os.Symlink("/bin/sh", filepath.Join(h.fakeBin, "sh")))
	h.fakeCommand("curl", "#!/bin/sh\nprintf '%s\\n' 'printf \"#!/bin/sh\\necho herdr-version\\n\" > \"$TEST_HERDR_BIN\"' '/bin/chmod +x \"$TEST_HERDR_BIN\"'\n")
	lines, ok := (&Session{}).InstallHerdr()
	testassert.True(t, ok && CheckTerminalTools().Herdr.Available(), "installation failed: %+v", lines)
}

func TestHerdrWindowsInstallerArguments(t *testing.T) {
	h := newHarness(t)
	t.Setenv("PATH", h.fakeBin)
	record := filepath.Join(h.root, "argv")
	t.Setenv("INSTALL_ARGS", record)
	h.fakeCommand("powershell", "#!/bin/sh\nprintf '%s\\n' \"$@\" > \"$INSTALL_ARGS\"\nexit 7\n")
	previous := windowsOS
	windowsOS = true
	t.Cleanup(func() { windowsOS = previous })
	lines, ok := (&Session{}).InstallHerdr()
	testassert.False(t, ok, "installer failure reported as success")
	testassert.Eq(t, testkit.ReadFile(t, record), "-ExecutionPolicy\nBypass\n-c\nirm https://herdr.dev/install.ps1 | iex\n")
	testassert.Contains(t, lines[len(lines)-1].Text, "herdr")
}

// The official installer only edits PATH in a shell rc, which the current
// process cannot see. Finding herdr in the default install directory must not be
// reported as "not installed", and must not prompt for a second install.
// This is the POSIX twin of TestHerdrDetectedOutsidePathOnWindows.
func TestHerdrDetectedOutsidePathOnPOSIX(t *testing.T) {
	h := newHarness(t)
	binary := testkit.WriteExecutable(t, filepath.Join(h.home, ".local", "bin"), "herdr", "#!/bin/sh\nexit 0\n")
	t.Setenv("PATH", h.fakeBin)

	tools := CheckTerminalTools()
	testassert.False(t, tools.Herdr.Available(), "off-PATH herdr must not count as available: %+v", tools.Herdr)
	testassert.Eq(t, tools.Herdr.OffPath, binary, "off-PATH herdr not found: %+v", tools.Herdr)
	testassert.False(t, tools.NeedsHerdrInstall(), "herdr is already installed; must not offer to install it again")
}
