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
	h.writeConfig(defaultPayload(map[string]any{"launcher": "herdr-core", "language": "en", "welcome_complete": true}))
	code, _, out := h.run("doctor")
	testassert.Eq(t, code, 0, "%d %s", code, out)
	testassert.False(t, !strings.Contains(out, "hc: not installed") && !strings.Contains(out, config.Text("menu.not_installed", "hc")), "missing hc not reported: %s", out)
	// Doctor repairs a herdr-core launcher without hc like any unavailable launcher.
	if cfg := readDoctorConfig(t, h); cfg.Launcher == "herdr-core" {
		t.Fatalf("launcher=%s", cfg.Launcher)
	}
}

func TestDoctorReportsHerdrCoreNotRunning(t *testing.T) {
	h := newHarness(t)
	h.installFake(true)
	h.fakeCommand("hc", fakeHC)
	missing := filepath.Join(t.TempDir(), "core.sock")
	h.setenv("HC_SOCKET", missing)
	h.writeConfig(defaultPayload(map[string]any{"launcher": "herdr-core", "language": "en", "welcome_complete": true}))
	code, _, out := h.run("doctor")
	testassert.False(t, code == 0 || !strings.Contains(out, "herdr-core is not running") || !strings.Contains(out, "no core listens at "+missing) || strings.Contains(out, "doctor ran hc"), "%d %s", code, out)
	if cfg := readDoctorConfig(t, h); cfg.Launcher != "herdr-core" {
		t.Fatalf("launcher=%s", cfg.Launcher)
	}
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
	code, _, out := h.run("doctor")
	testassert.False(t, code != 0 || !strings.Contains(out, "(program_status): cursor, opencode.") || !strings.Contains(out, "herdr-core: running"), "%d %s", code, out)
	payload["kanban_agents"] = map[string]any{"large": "claude", "small": "claude"}
	payload["chat_agent"] = "claude"
	h.writeConfig(payload)
	if code, _, out = h.run("doctor"); code != 0 || !strings.Contains(out, "launcher=herdr-core opens a new herdr-core terminal") || !strings.Contains(out, "herdr-core: running") {
		t.Fatalf("%d %s", code, out)
	}
}

func TestLauncherChoicesOfferHerdrCore(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	langtest.PreserveSelection(t, config.CLILanguage, config.ApplyLanguageArgument)
	config.ApplyLanguageArgument([]string{"kander", "--lang", "en"})
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	session := &Session{Config: cfg, existing: cfg}

	t.Setenv("PATH", t.TempDir())
	if got := launcherValues(session.LauncherChoices()); slices.Contains(got, "herdr-core") {
		t.Fatalf("herdr-core offered without hc: %v", got)
	}
	cfg.Launcher = "herdr-core"
	choices := session.LauncherChoices()
	index := slices.Index(launcherValues(choices), "herdr-core")
	testassert.False(t, index < 0 || choices[index].Label != config.Text("herdr_core.menu_choice")+config.Text("menu.not_currently_installed"), "configured herdr-core: %+v", choices)

	bin := t.TempDir()
	writeFakeExecutable(t, bin, "hc")
	t.Setenv("PATH", bin)
	cfg.Launcher = "auto"
	choices = session.LauncherChoices()
	index = slices.Index(launcherValues(choices), "herdr-core")
	testassert.False(t, index < 0 || choices[index].Label != config.Text("herdr_core.menu_choice"), "with hc: %+v", choices)
}

func TestDoctorLuvusLauncher(t *testing.T) {
	h := newHarness(t)
	h.installFake(true)
	h.fakeCommand("luvus", "")
	h.writeConfig(defaultPayload(map[string]any{"launcher": "luvus", "language": "cn"}))
	code, _, out := h.run("doctor")
	testassert.Eq(t, code, 0, "%d %s", code, out)
	for _, want := range []string{"luvus: " + h.fakeBin, "launcher=luvus 需要当前处于 luvus pane (LUVUS_ENV=1)"} {
		testassert.Contains(t, out, want, "missing %q: %s", want, out)
	}
	h.setenv("LUVUS_ENV", "1")
	if code, _, out = h.run("doctor"); code == 0 || !strings.Contains(out, "LUVUS_PANE_ID 为空") {
		t.Fatalf("%d %s", code, out)
	}
	h.setenv("LUVUS_PANE_ID", "3")
	if code, _, out = h.run("doctor"); code != 0 || !strings.Contains(out, "launcher=luvus 会在 luvus 新标签中打开 pane") {
		t.Fatalf("%d %s", code, out)
	}
	if cfg := readDoctorConfig(t, h); cfg.Launcher != "luvus" {
		t.Fatalf("launcher=%s", cfg.Launcher)
	}
}

// Without luvus on PATH, doctor repairs a luvus launcher like an unavailable
// herdr; auto stays when luvus is the only terminal tool.
func TestDoctorRepairsUnavailableLuvus(t *testing.T) {
	h := newHarness(t)
	h.installFake(true)
	h.writeConfig(defaultPayload(map[string]any{"launcher": "luvus"}))
	if code, _, out := h.run("doctor"); code != 0 {
		t.Fatalf("%d %s", code, out)
	}
	if cfg := readDoctorConfig(t, h); cfg.Launcher != "tmux-session" {
		t.Fatalf("launcher=%s", cfg.Launcher)
	}

	h = newHarness(t)
	h.installFake(false)
	h.fakeCommand("luvus", "")
	h.writeConfig(defaultPayload(map[string]any{"launcher": "auto"}))
	code, _, out := h.run("doctor")
	testassert.False(t, code != 0 || strings.Contains(out, "https://herdr.dev/install.sh"), "%d %s", code, out)
	testassert.Contains(t, out, "处于 luvus 则新建 luvus tab", "auto hint does not mention luvus: %s", out)
	if cfg := readDoctorConfig(t, h); cfg.Launcher != "auto" {
		t.Fatalf("launcher=%s", cfg.Launcher)
	}
}

func TestLauncherChoicesOfferLuvus(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	langtest.PreserveSelection(t, config.CLILanguage, config.ApplyLanguageArgument)
	config.ApplyLanguageArgument([]string{"kander", "--lang", "en"})
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	session := &Session{Config: cfg, existing: cfg}

	t.Setenv("PATH", t.TempDir())
	if got := launcherValues(session.LauncherChoices()); slices.Contains(got, "luvus") {
		t.Fatalf("luvus offered without luvus: %v", got)
	}
	cfg.Launcher = "luvus"
	choices := session.LauncherChoices()
	index := slices.Index(launcherValues(choices), "luvus")
	testassert.False(t, index < 0 || choices[index].Label != config.Text("luvus.menu_choice")+config.Text("menu.not_currently_installed"), "configured luvus: %+v", choices)

	bin := t.TempDir()
	writeFakeExecutable(t, bin, "luvus")
	writeFakeExecutable(t, bin, "tmux")
	t.Setenv("PATH", bin)
	cfg.Launcher = "auto"
	choices = session.LauncherChoices()
	got := launcherValues(choices)
	testassert.True(t, slices.Equal(got[:4], []string{"auto", "tmux", "tmux-session", "luvus"}), "with luvus: %v", got)
	testassert.False(t, choices[0].Label != "choose herdr-core, herdr, luvus, or tmux from the current environment" || choices[3].Label != config.Text("luvus.menu_choice"), "labels: %+v", choices)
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
			if got := CheckTerminalTools(); got.NeedsHerdrInstall() != tc.wantInstall {
				t.Fatalf("tools=%+v, want recommendation=%v", got, tc.wantInstall)
			}
		})
	}
}

func TestDoctorDoesNotRecommendHerdrWhenHerdrCoreIsRunning(t *testing.T) {
	h := newHarness(t)
	h.installFake(false)
	h.fakeCommand("hc", fakeHC)
	h.setenv("HC_SOCKET", listenCore(t))
	h.writeConfig(defaultPayload(map[string]any{"launcher": "foreground", "language": "en", "welcome_complete": true}))

	code, _, out := h.run("doctor")
	testassert.False(t, code != 0 || !strings.Contains(out, "herdr-core: running"), "doctor did not detect a running herdr-core: code=%d output=%s", code, out)
	testassert.NotContains(t, out, HerdrInstallCommand(), "doctor recommended installing herdr with herdr-core running: %s", out)
}

func TestTerminalToolProbeTimeout(t *testing.T) {
	h := newHarness(t)
	t.Setenv("PATH", h.fakeBin)
	h.fakeCommand("herdr", "#!/bin/sh\nexec /bin/sleep 30\n")
	started := time.Now()
	result := probeTerminalTool(herdrBackend())
	if result.Available() || result.Error == "" || time.Since(started) > 10*time.Second {
		t.Fatalf("probe must time out: %+v, elapsed=%v", result, time.Since(started))
	}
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
			h.writeConfig(defaultPayload(map[string]any{"launcher": "foreground"}))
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
			testassert.False(t, code != 0 || !strings.Contains(out, tc.message) || !strings.Contains(out, "检查完成："), "doctor did not continue: code=%d output=%s", code, out)
			testassert.False(t, tc.name == "noninteractive" && !strings.Contains(out, "curl -fsSL https://herdr.dev/install.sh"), "non-interactive doctor must print the install command: %s", out)
			_, err := os.Stat(marker)
			testassert.Eq(t, (err == nil), tc.run, "installer ran=%v, want %v", err == nil, tc.run)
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
	testassert.False(t, !ok || !CheckTerminalTools().Herdr.Available(), "installation failed: %+v", lines)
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
	data, err := os.ReadFile(record)
	testassert.NoErr(t, err)
	testassert.Eq(t, string(data), "-ExecutionPolicy\nBypass\n-c\nirm https://herdr.dev/install.ps1 | iex\n", "argv: %q", data)
	testassert.Contains(t, lines[len(lines)-1].Text, "herdr", "missing failure report: %+v", lines)
}

// The official installer only edits PATH in a shell rc, which the current
// process cannot see. Finding herdr in the default install directory must not be
// reported as "not installed", and must not prompt for a second install.
// This is the POSIX twin of TestHerdrDetectedOutsidePathOnWindows.
func TestHerdrDetectedOutsidePathOnPOSIX(t *testing.T) {
	h := newHarness(t)
	bin := filepath.Join(h.home, ".local", "bin")
	testassert.NoErr(t, os.MkdirAll(bin, 0o755))
	binary := filepath.Join(bin, "herdr")
	testassert.NoErr(t, os.WriteFile(binary, []byte("#!/bin/sh\nexit 0\n"), 0o755))
	t.Setenv("PATH", h.fakeBin)

	tools := CheckTerminalTools()
	testassert.False(t, tools.Herdr.Available(), "off-PATH herdr must not count as available: %+v", tools.Herdr)
	testassert.Eq(t, tools.Herdr.OffPath, binary, "off-PATH herdr not found: %+v", tools.Herdr)
	testassert.False(t, tools.NeedsHerdrInstall(), "herdr is already installed; must not offer to install it again")
}
