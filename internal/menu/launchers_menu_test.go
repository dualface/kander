package menu

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/terminal"
	"github.com/dualface/kander/v2/internal/terminal/builtin"
	"github.com/dualface/kander/v2/internal/terminal/terminaltest"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestHerdrCoreSocketResolution(t *testing.T) {
	cases := []struct {
		name   string
		env    map[string]string
		config string
		runDir bool
		want   string
		fails  bool
	}{
		{"explicit socket", map[string]string{"HC_SOCKET": "/s/core.sock", "HOME": "/h", "XDG_RUNTIME_DIR": "/run/x"}, `socket = "/cfg.sock"`, true, "/s/core.sock", false},
		{"config socket", map[string]string{"HOME": "/h", "XDG_RUNTIME_DIR": "/run/x"}, "# hc\nsocket = \"/cfg.sock\" # mine\n[machines]\nsocket = \"/other\"", true, "/cfg.sock", false},
		{"literal config socket", map[string]string{"HOME": "/h"}, "socket = '/lit.sock'", false, "/lit.sock", false},
		{"quoted config key", map[string]string{"HOME": "/h"}, "\"socket\" = \"/q.sock\"\n'socket' = '/ignored'", false, "/q.sock", false},
		{"literal quoted key", map[string]string{"HOME": "/h"}, "'socket'='/l.sock' # x", false, "/l.sock", false},
		{"unreadable config socket", map[string]string{"HOME": "/h"}, `socket = "/a\"b"`, false, "", true},
		{"table socket ignored", map[string]string{"HOME": "/h", "XDG_RUNTIME_DIR": "/run/x"}, "[machine]\nsocket = \"/m.sock\"", false, "/run/x/herdr-core/default.sock", false},
		{"runtime dir", map[string]string{"HOME": "/h", "XDG_RUNTIME_DIR": "/run/x", "HC_SESSION": " work "}, "", false, "/run/x/herdr-core/work.sock", false},
		{"uid runtime dir", map[string]string{"HOME": "/h"}, "", true, "/run/user/1000/herdr-core/default.sock", false},
		{"state dir", map[string]string{"HOME": "/h"}, "", false, "/h/.local/state/herdr-core/default/default.sock", false},
		{"xdg state dir", map[string]string{"HOME": "/h", "XDG_STATE_HOME": "/st"}, "", false, "/st/herdr-core/default/default.sock", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := herdrCoreSocketEnv{
				getenv: func(name string) string { return tc.env[name] },
				readFile: func(path string) ([]byte, error) {
					if tc.config == "" || filepath.ToSlash(path) != "/h/.config/herdr-core/config.toml" {
						return nil, os.ErrNotExist
					}
					return []byte(tc.config), nil
				},
				isDir: func(path string) bool { return tc.runDir && path == "/run/user/1000" },
				uid:   1000,
			}
			got, err := herdrCoreSocket(env)
			testassert.False(t, (err != nil) != tc.fails || filepath.ToSlash(got) != tc.want, "socket=%q err=%v; want %q fails=%v", got, err, tc.want, tc.fails)
		})
	}
	failing := herdrCoreSocketEnv{
		getenv:   func(string) string { return "" },
		readFile: func(string) ([]byte, error) { return nil, errors.New("permission denied") },
		isDir:    func(string) bool { return false },
	}
	testassert.Err(t, testassert.ErrOf(herdrCoreSocket(failing)), "unreadable config file accepted")
}

func useWindowsMenu(t *testing.T, windows bool) {
	t.Helper()
	saved := windowsOS
	windowsOS = windows
	t.Cleanup(func() { windowsOS = saved })
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("KANDER_CONFIG", filepath.Join(home, "config.json"))
	t.Setenv("KANDER_LANG", "en")
	// Only the embedded definitions: on Windows HOME does not move the share
	// directory, and a user's definition could name the real hc.
	useDefinitionDirs(t)
}

func useDefinitionDirs(t *testing.T, dirs ...terminal.DefinitionDir) {
	t.Helper()
	saved := terminal.DefinitionDirs
	terminal.DefinitionDirs = func() []terminal.DefinitionDir { return dirs }
	terminal.ReloadDefinitions()
	t.Cleanup(func() {
		terminal.DefinitionDirs = saved
		terminal.ReloadDefinitions()
	})
}

// installFakeHC copies the test binary onto an otherwise empty PATH as hc.
func installFakeHC(t *testing.T, replies ...terminaltest.Reply) *terminaltest.Fake {
	t.Helper()
	fake := terminaltest.New(t, replies...)
	bin := t.TempDir()
	name := builtin.HerdrCoreExecutable
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	terminaltest.CopyExecutable(t, filepath.Join(bin, name))
	t.Setenv("PATH", bin)
	return fake
}

func TestWindowsHerdrCoreDoctor(t *testing.T) {
	version := terminaltest.Reply{Args: []string{"--version"}, Stdout: "hc 0.1.21\n"}
	status := []string{"server", "status", "--json"}
	for _, tc := range []struct {
		name  string
		reply terminaltest.Reply
		want  string
	}{
		{"running", terminaltest.Reply{Stdout: `{"pid":42,"version":"0.1.21"}`}, "running"},
		{"unavailable on stderr", terminaltest.Reply{Code: 5, Stderr: `{"error":{"kind":"unavailable","message":"no core"}}`}, "down"},
		{"unavailable on stdout", terminaltest.Reply{Code: 5, Stdout: `{"error":{"kind":"unavailable","message":"no core"}}`}, "down"},
		{"exit 0 without pid", terminaltest.Reply{Stdout: `{"version":"0.1.21"}`}, "unknown"},
		{"exit 0 with a textual pid", terminaltest.Reply{Stdout: `{"pid":"42"}`}, "unknown"},
		{"exit 0 not JSON", terminaltest.Reply{Stdout: "running"}, "unknown"},
		{"exit 0 unavailable", terminaltest.Reply{Stdout: `{"error":{"kind":"unavailable"}}`}, "unknown"},
		{"other failure", terminaltest.Reply{Code: 1, Stderr: `{"error":{"kind":"usage"}}`}, "unknown"},
		{"timeout", terminaltest.Reply{Sleep: 8 * time.Second}, "unknown"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			useWindowsMenu(t, true)
			if tc.name == "timeout" {
				saved := herdrCoreStatusTimeout
				herdrCoreStatusTimeout = 300 * time.Millisecond
				t.Cleanup(func() { herdrCoreStatusTimeout = saved })
			}
			tc.reply.Args = status
			installFakeHC(t, version, tc.reply)
			tools := CheckTerminalTools()
			got := "running"
			switch {
			case tools.HerdrCoreUnknown != "":
				got = "unknown"
			case tools.HerdrCoreDown != "":
				got = "down"
			}
			testassert.False(t, !tools.HerdrCore.Available() || got != tc.want, "state=%s, want %s: %+v", got, tc.want, tools)
			text := reportText(CaptureReport(func() { reportTerminalTools(tools) }))
			testassert.Contains(t, text, "hc: ", "doctor does not report hc:\n%s", text)
			testassert.Eq(t, strings.Contains(text, config.Text("herdr_core.doctor_running")), (tc.want == "running"), "reported running")
			testassert.False(t, tc.want == "unknown" && !strings.Contains(text, tools.HerdrCoreUnknown), "the undecidable state is not reported:\n%s", text)
			testassert.False(t, tc.want == "down" && !strings.Contains(text, config.Text("herdr_core.doctor_not_running", tools.HerdrCoreDown)), "the stopped state is not reported:\n%s", text)
			cfg := config.DefaultConfig()
			testassert.Eq(t, validateHerdrCoreLauncher(cfg, tools), (tc.want == "running"), "configured launcher healthy")
		})
	}
	t.Run("missing hc", func(t *testing.T) {
		useWindowsMenu(t, true)
		t.Setenv("PATH", t.TempDir())
		text := reportText(CaptureReport(func() { reportTerminalTools(CheckTerminalTools()) }))
		testassert.Contains(t, text, config.Text("menu.not_installed", "hc"), "a missing hc is not reported:\n%s", text)
	})
	t.Run("POSIX never asks hc", func(t *testing.T) {
		useWindowsMenu(t, false)
		t.Setenv("HC_SOCKET", filepath.Join(t.TempDir(), "absent.sock"))
		fake := installFakeHC(t, version)
		CheckTerminalTools()
		for _, call := range fake.Calls(t) {
			testassert.False(t, slices.Equal(call, status), "POSIX ran hc server status, which starts a missing core")
		}
	})
	t.Run("auto with only hc", func(t *testing.T) {
		useWindowsMenu(t, true)
		tools := TerminalTools{HerdrCore: TerminalTool{Path: `C:\hc.exe`}}
		cfg := config.DefaultConfig()
		cfg.Launcher, cfg.WelcomeComplete = "auto", true
		text := reportText(CaptureReport(func() {
			validateConfiguredResources(cfg, map[string]agentState{}, tools)
		}))
		testassert.NotContains(t, text, config.Text("menu.the_configured_launcher_is_auto_but_herdr_is_not_available"), "auto reported unavailable:\n%s", text)
		ready := config.Text("menu.launcher_auto_chooses_at_start_on_windows")
		testassert.False(t, !strings.Contains(text, ready) || strings.Contains(ready, "tmux") || strings.Contains(ready, "luvus"), "the Windows auto hint is wrong:\n%s", text)
	})
	for _, launcher := range []string{"auto", builtin.HerdrCore} {
		t.Run("repair keeps "+launcher, func(t *testing.T) {
			useWindowsMenu(t, true)
			tools := TerminalTools{HerdrCore: TerminalTool{Path: `C:\hc.exe`}}
			cfg := config.DefaultConfig()
			cfg.Launcher = launcher
			repairConfiguredTools(cfg, cfg, map[string]agentState{}, tools, toolRepairDecisions{}, nil)
			testassert.Eq(t, cfg.Launcher, launcher, "repair rewrote %s to %s", launcher, cfg.Launcher)
		})
	}
}

func TestWindowsHerdrCoreOptions(t *testing.T) {
	useWindowsMenu(t, true)
	bin := t.TempDir()
	writeFakeExecutable(t, bin, builtin.HerdrCoreExecutable)
	t.Setenv("PATH", bin)

	cfg := config.DefaultConfig()
	cfg.Launcher = "auto"
	session := &Session{Config: cfg, existing: config.DefaultConfig()}
	session.existing.WelcomeComplete = false
	session.normalizeLauncher(cfg)
	testassert.Eq(t, cfg.Launcher, "auto", "auto rewritten to %s although hc is installed", cfg.Launcher)
	if got := launcherValues(session.LauncherChoices()); !slices.Contains(got, builtin.HerdrCore) {
		t.Fatalf("choices lack herdr-core: %v", got)
	}
}

// A user definition that still says posix replaces the built-in one: the menus
// must refuse what auto skips and start refuses.
func TestWindowsHerdrCorePOSIXOverride(t *testing.T) {
	useWindowsMenu(t, true)
	useHerdrCoreOverride(t, `"platform": "posix"`)
	if backend, ok := terminal.Lookup(builtin.HerdrCore); !ok || !backend.Capabilities().POSIXOnly {
		t.Fatal("the override is not active")
	}
	fake := installFakeHC(t, terminaltest.Reply{Args: []string{"--version"}, Stdout: "hc 0.1.21\n"})

	tools := CheckTerminalTools()
	testassert.False(t, tools.HerdrCore.Available() || len(fake.Calls(t)) != 0, "an unsupported definition was probed as available: %+v", tools)
	unsupported := config.Text("terminal.platform_unsupported_posix", builtin.HerdrCore)
	if text := reportText(CaptureReport(func() { reportTerminalTools(tools) })); !strings.Contains(text, unsupported) {
		t.Fatalf("doctor does not explain the override:\n%s", text)
	}
	if text := reportText(CaptureReport(func() {
		testassert.CheckFalse(t, validateHerdrCoreLauncher(config.DefaultConfig(), tools), "the configured launcher is healthy")
	})); !strings.Contains(text, unsupported) {
		t.Fatalf("the configured launcher is not explained:\n%s", text)
	}
	for _, launcher := range []string{"auto", builtin.HerdrCore} {
		testassert.CheckFalse(t, doctorLauncherAvailable(launcher, tools), "doctor repair keeps %s", launcher)
	}
	cfg := config.DefaultConfig()
	cfg.Launcher = "auto"
	session := &Session{Config: cfg, existing: config.DefaultConfig()}
	session.existing.WelcomeComplete = false
	CaptureReport(func() { session.normalizeLauncher(cfg) })
	testassert.CheckEq(t, cfg.Launcher, "console", "normalization kept %s", cfg.Launcher)
	if got := launcherValues(session.LauncherChoices()); slices.Contains(got, builtin.HerdrCore) {
		t.Errorf("options offer herdr-core: %v", got)
	}

	// auto still resolves to herdr, or to nothing: neither hint may offer herdr-core.
	auto := config.DefaultConfig()
	auto.Launcher, auto.WelcomeComplete = "auto", true
	for key, available := range map[string]TerminalTools{
		"menu.launcher_auto_chooses_at_start_on_windows_only_herdr":   {Herdr: TerminalTool{Path: `C:\herdr.exe`}},
		"menu.the_configured_launcher_is_auto_but_only_herdr_can_run": {},
	} {
		text := reportText(CaptureReport(func() {
			validateConfiguredResources(auto, map[string]agentState{}, available)
		}))
		testassert.CheckContains(t, text, config.Text(key), "want %s:\n%s", key, text)
		for _, wrong := range []string{"menu.launcher_auto_chooses_at_start_on_windows", "menu.the_configured_launcher_is_auto_but_herdr_is_not_available"} {
			testassert.CheckNotContains(t, text, config.Text(wrong), "%s offers the skipped definition:\n%s", wrong, text)
		}
	}
}

// useHerdrCoreOverride activates a user copy of the built-in definition with
// the given platform line and further replacements.
func useHerdrCoreOverride(t *testing.T, platform string, replacements ...string) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(packageDir, "..", "terminal", "builtin", "definitions", "herdr-core.json"))
	testassert.NoErr(t, err)
	testassert.Contains(t, string(data), `"platform": "any"`, "the embedded platform was not found")
	pairs := append([]string{`"platform": "any"`, platform}, replacements...)
	share := t.TempDir()
	dir := filepath.Join(share, terminal.DefinitionsDirName)
	testassert.NoErr(t, os.Mkdir(dir, 0o700))
	testassert.NoErr(t, os.WriteFile(filepath.Join(dir, "herdr-core.json"), []byte(strings.NewReplacer(pairs...).Replace(string(data))), 0o600))
	useDefinitionDirs(t, terminal.DefinitionDir{Source: terminal.SourceGlobal, Root: share, Path: dir})
}

// The platform check works in both directions: POSIX does not offer a
// Windows-only override whose program is installed, because start refuses it.
func TestWindowsHerdrCoreOnlyOverrideOnPOSIX(t *testing.T) {
	useWindowsMenu(t, false)
	const wrapper = "kander-hc-wrapper"
	useHerdrCoreOverride(t, `"platform": "windows"`, `"binary": "hc"`, `"binary": "`+wrapper+`"`)
	backend, ok := terminal.Lookup(builtin.HerdrCore)
	testassert.False(t, !ok || backend.Executable() != wrapper, "the override is not active")
	bin := t.TempDir()
	writeFakeExecutable(t, bin, wrapper)
	t.Setenv("PATH", bin)
	cfg := config.DefaultConfig()
	cfg.Launcher = "foreground"
	session := &Session{Config: cfg, existing: cfg}
	if got := launcherValues(session.LauncherChoices()); slices.Contains(got, builtin.HerdrCore) {
		t.Fatalf("options offer a Windows-only definition on POSIX: %v", got)
	}
	tools := CheckTerminalTools()
	testassert.False(t, tools.HerdrCore.Available() || doctorLauncherAvailable(builtin.HerdrCore, tools), "a Windows-only definition counts as available: %+v", tools.HerdrCore)
	unsupported := config.Text("terminal.platform_unsupported_windows", builtin.HerdrCore)
	if text := reportText(CaptureReport(func() { reportTerminalTools(tools) })); !strings.Contains(text, unsupported) {
		t.Fatalf("doctor does not explain the override:\n%s", text)
	}
	cfg.Launcher = builtin.HerdrCore
	if label := session.LauncherChoices(); !slices.Contains(label, Choice{Value: builtin.HerdrCore, Label: unsupported}) {
		t.Fatalf("the configured launcher is not labelled: %v", label)
	}
}

// writeFakeExecutable only has to be discoverable by lookPath; it never runs.
func writeFakeExecutable(t *testing.T, dir, name string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		name += ".cmd"
	}
	testassert.NoErr(t, os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\nexit 0\n"), 0o755))
}

func launcherValues(choices []Choice) []string {
	out := make([]string, 0, len(choices))
	for _, choice := range choices {
		out = append(out, choice.Value)
	}
	return out
}

func TestLauncherChoicesWindowsOffersHerdrWhenInstalled(t *testing.T) {
	orig := windowsOS
	windowsOS = true
	t.Cleanup(func() { windowsOS = orig })

	home := t.TempDir()
	cfgPath := filepath.Join(home, ".config", "kander", "config.json")
	t.Setenv("HOME", home)
	t.Setenv("KANDER_CONFIG", cfgPath)
	t.Setenv("KANDER_LANG", "cn")

	cfg := config.DefaultConfig()
	cfg.Launcher = "console"
	cfg.WelcomeComplete = true
	session := &Session{Config: cfg, existing: cfg}

	// Without herdr: Windows offers console and foreground only, never tmux.
	t.Setenv("PATH", t.TempDir())
	got := launcherValues(session.LauncherChoices())
	testassert.False(t, len(got) != 2 || got[0] != "console" || got[1] != "foreground", "without herdr: %v", got)

	// With herdr installed: it has a native Windows build, so it must be selectable.
	bin := t.TempDir()
	writeFakeExecutable(t, bin, "herdr")
	t.Setenv("PATH", bin)
	got = launcherValues(session.LauncherChoices())
	testassert.False(t, len(got) != 3 || got[0] != "console" || got[1] != "herdr" || got[2] != "foreground", "with herdr: %v", got)

	session.SetLauncher("herdr")
	testassert.NoErr(t, testassert.ErrOf(config.Save(cfg)))
	raw, err := os.ReadFile(cfgPath)
	testassert.NoErr(t, err)
	var saved map[string]any
	testassert.NoErr(t, json.Unmarshal(raw, &saved))
	testassert.Eq(t, saved["launcher"], "herdr", "%v", saved)
}

// The first welcome normalization must only push tmux off Windows and keep an
// installed herdr; otherwise welcome quietly undoes herdr on Windows entirely.
func TestNormalizeLauncherWindowsOnlyDropsTmux(t *testing.T) {
	orig := windowsOS
	windowsOS = true
	t.Cleanup(func() { windowsOS = orig })

	bin := t.TempDir()
	writeFakeExecutable(t, bin, "herdr")
	t.Setenv("PATH", bin)

	fresh := func(launcher string) *config.Config {
		cfg := config.DefaultConfig()
		cfg.Launcher = launcher
		cfg.WelcomeComplete = false
		return cfg
	}
	for _, tc := range []struct{ launcher, want string }{
		{"herdr", "herdr"},
		{"auto", "auto"},
		{"console", "console"},
		{"foreground", "foreground"},
		{"tmux", "console"},
		{"tmux-session", "console"},
	} {
		cfg := fresh(tc.launcher)
		session := &Session{Config: cfg, existing: fresh(tc.launcher)}
		session.normalizeLauncher(cfg)
		testassert.Eq(t, cfg.Launcher, tc.want, "%s -> %s, want %s", tc.launcher, cfg.Launcher, tc.want)
	}

	// Without herdr, Windows sends herdr/auto to console rather than tmux/foreground.
	t.Setenv("PATH", t.TempDir())
	for _, launcher := range []string{"herdr", "auto"} {
		cfg := fresh(launcher)
		session := &Session{Config: cfg, existing: fresh(launcher)}
		session.normalizeLauncher(cfg)
		testassert.Eq(t, cfg.Launcher, "console", "%s without herdr -> %s", launcher, cfg.Launcher)
	}
}

const menuDefinition = `{
  "schema_version": 1,
  "name": "zellij",
  "binary": "zellij",
  "capabilities": {"container": true, "pane_metadata": true, "foreground_process": true},
  "address": [{"name": "container"}, {"name": "pane"}],
  "errors": {},
  "launchers": {"zellij": {"requires": {"platform": "any", "binary": true, "inside_session": false}}},
  "ops": {
    "create_container": {"steps": [{"store": "new", "argv": ["new"], "fields": {"window": "regex:^(\\S+)", "pane": "regex:(\\S+)$"}}], "result": {"container": "{step.new.window}", "pane": "{step.new.pane}"}},
    "run_command": {"steps": [{"argv": ["run", "{pane}", "{command}"]}]},
    "set_session_marker": {"steps": [{"argv": ["meta", "{pane}", "{value}"]}]},
    "pane_facts": {"steps": [{"argv": ["facts", "{pane}"]}]},
    "read_output": {"steps": [{"argv": ["read", "{pane}"]}]},
    "deliver_text": {"steps": [{"argv": ["type", "{pane}", "{text}"]}]},
    "topology": {"steps": [{"argv": ["topology", "{pane}"]}]},
    "container_exists": {"steps": [{"argv": ["exists", "{container}"]}]},
    "reverse_lookup": {"steps": [{"store": "list", "argv": ["list"]}], "rows": {"from": "list", "fields": {"pane": "raw"}, "match": "field:row.pane={reference}", "result": {"container": "{row.pane}", "pane": "{row.pane}"}}},
    "close_container": {"steps": [{"argv": ["close", "{container}"]}]}
  }
}`

// A launcher from a user definition is offered in the launcher list and kept
// by doctor repair only while its program is on PATH.
func TestDefinitionLauncherChoicesAndRepair(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake terminal program is a POSIX executable")
	}
	share := t.TempDir()
	dir := filepath.Join(share, terminal.DefinitionsDirName)
	testassert.NoErr(t, os.MkdirAll(dir, 0o755))
	testassert.NoErr(t, os.WriteFile(filepath.Join(dir, "zellij.json"), []byte(menuDefinition), 0o644))
	saved := terminal.DefinitionDirs
	terminal.DefinitionDirs = func() []terminal.DefinitionDir {
		return []terminal.DefinitionDir{{Source: terminal.SourceGlobal, Root: share, Path: dir}}
	}
	terminal.ReloadDefinitions()
	t.Cleanup(func() {
		terminal.DefinitionDirs = saved
		terminal.ReloadDefinitions()
	})

	t.Setenv("PATH", t.TempDir())
	testassert.False(t, doctorLauncherAvailable("zellij", TerminalTools{}), "definition launcher kept without its program")
	bin := t.TempDir()
	testassert.NoErr(t, os.WriteFile(filepath.Join(bin, "zellij"), []byte("#!/bin/sh\n"), 0o755))
	t.Setenv("PATH", bin)
	testassert.True(t, doctorLauncherAvailable("zellij", TerminalTools{}), "definition launcher replaced although its program is on PATH")
	session := &Session{Config: config.DefaultConfig()}
	found := false
	for _, choice := range session.LauncherChoices() {
		if choice.Value == "zellij" {
			found = choice.Label == config.Text("terminal.launcher_choice", "zellij")
		}
	}
	if !found {
		t.Fatalf("launcher choices=%+v", session.LauncherChoices())
	}
	testassert.False(t, testassert.OkOf(definitionLauncher("tmux")), "the built-in tmux definition keeps its tool-specific choices")
}

// Doctor consumes the same load errors and sources as terminal list; it does
// not decode an invalid override differently or hide the embedded fallback.
func TestDoctorTerminalInventoryMatchesLoadErrors(t *testing.T) {
	share := t.TempDir()
	dir := filepath.Join(share, terminal.DefinitionsDirName)
	testassert.NoErr(t, os.Mkdir(dir, 0700))
	path := filepath.Join(dir, "broken.json")
	testassert.NoErr(t, os.WriteFile(path, []byte("broken definition"), 0600))
	saved := terminal.DefinitionDirs
	terminal.DefinitionDirs = func() []terminal.DefinitionDir {
		return []terminal.DefinitionDir{{Source: terminal.SourceGlobal, Root: share, Path: dir}}
	}
	terminal.ReloadDefinitions()
	t.Cleanup(func() { terminal.DefinitionDirs = saved; terminal.ReloadDefinitions() })
	var diagnostic string
	for _, report := range terminal.DefinitionInventory() {
		if report.Path == path && report.Err != nil {
			diagnostic = config.Text("terminal.definition_invalid", report.Err.Error())
		}
	}
	testassert.NotEq(t, diagnostic, "", "missing inventory error")
	healthy := true
	lines := CaptureReport(func() { healthy = reportTerminalDefinitions() })
	testassert.False(t, healthy, "doctor accepted the invalid definition")
	for _, line := range lines {
		if line.Text == diagnostic {
			return
		}
	}
	t.Fatalf("doctor lost inventory diagnostic: %q, lines=%+v", diagnostic, lines)
}
