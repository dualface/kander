package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/install"
	"github.com/dualface/kander/v2/internal/menu"
)

func TestStartupMaintenanceExemptions(t *testing.T) {
	root := NewRoot()
	for _, tt := range []struct {
		args   []string
		exempt bool
	}{
		{[]string{"version"}, true},
		{[]string{"install"}, true},
		{[]string{"uninstall"}, true},
		{[]string{"guard-write"}, true},
		{[]string{"service", "run"}, true},
		{[]string{"service", "msix-startup"}, true},
		{[]string{"service", "msix-supervise"}, true},
		{[]string{"service", "status"}, false},
		{[]string{"doctor"}, false},
		{[]string{"init"}, false},
		{[]string{"config"}, false},
	} {
		c, _, err := root.Find(tt.args)
		if err != nil || c == root {
			t.Fatalf("%v: %v", tt.args, err)
		}
		if got := startupExempt(c); got != tt.exempt {
			t.Errorf("%v: exempt=%v want %v", tt.args, got, tt.exempt)
		}
	}
	if startupExempt(root) {
		t.Fatal("bare kander must run the startup maintenance")
	}
	host := &cobra.Command{Use: "host"}
	forget := &cobra.Command{Use: "forget"}
	host.AddCommand(forget)
	root.AddCommand(host)
	if !startupExempt(forget) {
		t.Fatal("host forget must not run automatic writes")
	}
	server := &cobra.Command{Use: "server"}
	start := &cobra.Command{Use: "start", RunE: func(*cobra.Command, []string) error { return nil }}
	start.Flags().Bool("foreground", false, "")
	server.AddCommand(start)
	worker := &cobra.Command{Use: "worker", RunE: func(*cobra.Command, []string) error { return nil }}
	root.AddCommand(server, worker)
	if startupExempt(start) {
		t.Fatal("a detached server start must run the startup maintenance")
	}
	if err := start.Flags().Set("foreground", "true"); err != nil {
		t.Fatal(err)
	}
	if !startupExempt(start) || !startupExempt(worker) {
		t.Fatal("the foreground server and the worker are exempt")
	}
}

func stubRefresh(t *testing.T, outcome menu.VersionRefresh) *int {
	t.Helper()
	calls := new(int)
	old := refreshForVersion
	refreshForVersion = func() menu.VersionRefresh { *calls++; return outcome }
	t.Cleanup(func() { refreshForVersion = old })
	return calls
}

func TestVersionRefreshSkipsExemptCommands(t *testing.T) {
	resetLang(t)
	calls := stubRefresh(t, menu.VersionRefresh{Status: menu.VersionRefreshCurrent})
	oldRunner := DefaultRunner
	DefaultRunner = func() int { return 0 }
	t.Cleanup(func() { DefaultRunner = oldRunner })
	for _, args := range [][]string{
		{"kander", "version"}, {"kander", "help"}, {"kander", "help", "doctor"}, {"kander", "--help"},
		{"kander", "doctor", "--help"}, {"kander", "guard-write", "--help"}, {"kander"},
	} {
		if code, _, stderr := captureRun(t, args); code != 0 {
			t.Fatalf("%v: code=%d stderr=%q", args, code, stderr)
		}
		if *calls != 0 {
			t.Fatalf("%v ran the version refresh", args)
		}
	}
	root := NewRoot()
	for _, args := range [][]string{{"uninstall"}, {"guard-write"}, {"version"}, {"service", "run"}, {"service", "msix-startup"}, {"service", "msix-supervise"}} {
		c, _, err := root.Find(args)
		if err != nil {
			t.Fatal(err)
		}
		startupMaintenance(c)
		if *calls != 0 {
			t.Fatalf("%v ran the version refresh", args)
		}
	}
	worker := &cobra.Command{Use: "worker", RunE: func(*cobra.Command, []string) error { return nil }}
	root.AddCommand(worker)
	startupMaintenance(worker)
	if *calls != 0 {
		t.Fatal("the worker ran the version refresh")
	}
	doctor, _, err := root.Find([]string{"doctor"})
	if err != nil {
		t.Fatal(err)
	}
	startupMaintenance(doctor)
	if *calls != 1 {
		t.Fatalf("doctor ran the version refresh %d times", *calls)
	}
}

func TestVersionRefreshOnlyAddsNotices(t *testing.T) {
	resetLang(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv(config.EnvConfig, filepath.Join(home, "config.json"))
	t.Chdir(t.TempDir())
	if _, err := config.Save(config.DefaultConfig()); err != nil {
		t.Fatal(err)
	}
	run := func(outcome menu.VersionRefresh, args ...string) (map[string]any, string, string) {
		t.Helper()
		calls := stubRefresh(t, outcome)
		code, stdout, stderr := captureRun(t, append([]string{"kander"}, args...))
		if code != 0 || *calls != 1 {
			t.Fatalf("%v: code=%d calls=%d stderr=%q", args, code, *calls, stderr)
		}
		var object map[string]any
		if slices.Contains(args, "--json") {
			if err := json.Unmarshal([]byte(stdout), &object); err != nil {
				t.Fatalf("%v: %v\n%s", args, err, stdout)
			}
		}
		return object, stdout, stderr
	}
	refreshed := menu.VersionRefresh{Status: menu.VersionRefreshDone, Running: "2.0.0", Elapsed: time.Second}
	plain, _, _ := run(menu.VersionRefresh{Status: menu.VersionRefreshCurrent}, "config", "--json")
	withRefresh, _, _ := run(refreshed, "config", "--json")
	notices, _ := withRefresh["notices"].([]any)
	if len(notices) != 1 || notices[0].(map[string]any)["code"] != menu.NoticeVersionRefreshed {
		t.Fatalf("notices = %v", withRefresh["notices"])
	}
	delete(withRefresh, "notices")
	delete(plain, "notices")
	if !reflect.DeepEqual(plain, withRefresh) {
		t.Fatalf("the refresh changed the result object:\n%v\n%v", plain, withRefresh)
	}
	_, plainOut, _ := run(menu.VersionRefresh{Status: menu.VersionRefreshCurrent}, "config")
	_, refreshedOut, stderr := run(refreshed, "config")
	if refreshedOut != plainOut || strings.Count(stderr, "\n") != 1 || !strings.Contains(stderr, "2.0.0") {
		t.Fatalf("stdout changed or stderr is not one line: %q", stderr)
	}
}

func TestStartupMaintenanceLeavesLegacyFilesToDoctor(t *testing.T) {
	resetLang(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	stubRefresh(t, menu.VersionRefresh{Status: menu.VersionRefreshCurrent})
	oldOther := runningOtherBinary
	t.Cleanup(func() { runningOtherBinary = oldOther })
	runningOtherBinary = func() (install.OtherBinary, bool) { return install.OtherBinary{}, false }
	paths, err := config.GlobalInstallPaths()
	if err != nil {
		t.Fatal(err)
	}
	entry := filepath.Join(paths.RulesDir, "KANDER-AGENTS.md")
	claude := filepath.Join(home, ".claude", "CLAUDE.md")
	reference := "# Mine\n\n@~/.agents/kander/KANDER-AGENTS.md\n"
	for path, body := range map[string]string{entry: "# Kander entry\n", claude: reference} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	root := NewRoot()
	for _, args := range [][]string{nil, {"config"}, {"doctor"}, {"list"}} {
		c := root
		if args != nil {
			if c, _, err = root.Find(args); err != nil {
				t.Fatal(err)
			}
		}
		startupMaintenance(c)
		if got, err := os.ReadFile(claude); err != nil || string(got) != reference {
			t.Fatalf("%v changed %s before its body: %q, %v", args, claude, got, err)
		}
	}
}

func TestStartupBindsEffectiveLanguage(t *testing.T) {
	for _, tc := range []struct {
		name    string
		welcome bool
		args    []string
		want    string
	}{
		{"configured", true, nil, "cn"},
		{"explicit", true, []string{"--lang", "en"}, "en"},
		{"uninitialized", false, nil, "en"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resetLang(t)
			t.Chdir(t.TempDir())
			t.Setenv(config.EnvLang, "en")
			t.Setenv("LC_ALL", "en_US.UTF-8")
			cfg := config.DefaultConfig()
			cfg.Language, cfg.WelcomeComplete = "cn", tc.welcome
			if _, err := config.Save(cfg); err != nil {
				t.Fatal(err)
			}
			config.ApplyLanguageArgument(tc.args)
			stubRefresh(t, menu.VersionRefresh{Status: menu.VersionRefreshCurrent})
			root := NewRoot()
			doctor, _, _ := root.Find([]string{"doctor"})
			startupMaintenance(doctor)
			if got := config.ResolveLanguage(); got != tc.want {
				t.Fatalf("language=%s want %s", got, tc.want)
			}
			expected := "Configure project.name with kander init --project <name>."
			if tc.want == "cn" {
				expected = "请运行 kander init --project <name> 配置 project.name。"
			}
			if got := config.Text("remote.not_configured"); got != expected {
				t.Fatalf("output=%q", got)
			}
			config.BindConfigLanguage(nil)
			version, _, _ := root.Find([]string{"version"})
			startupMaintenance(version)
			if config.BoundConfigLanguage() != "" {
				t.Fatal("exempt command bound the language")
			}
		})
	}
}

func TestHostForgetSkipsStartupWrites(t *testing.T) {
	resetLang(t)
	t.Chdir(t.TempDir())
	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))
	home := filepath.Join(t.TempDir(), "absent-client")
	t.Setenv(config.EnvClientHome, home)
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	cfg.Server.URL = "http://127.0.0.1:7979"
	if _, err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	calls := stubRefresh(t, menu.VersionRefresh{Status: menu.VersionRefreshDone})
	for _, tc := range []struct {
		args []string
		code int
	}{
		{[]string{"host", "forget", "--json"}, 2},
		{[]string{"host", "forget", "file:///invalid", "--yes", "--json"}, 2},
		{[]string{"host", "forget", "http://127.0.0.1:17881", "--json"}, 2},
		{[]string{"host", "forget", "http://127.0.0.1:17881", "--dry-run", "--json"}, 0},
		{[]string{"host", "--help"}, 0},
		{[]string{"help", "--json", "host"}, 0},
	} {
		code, out, errOut := captureRun(t, append([]string{"kander"}, tc.args...))
		if code != tc.code || *calls != 0 {
			t.Fatalf("%v: code %d refresh %d %s %s", tc.args, code, *calls, out, errOut)
		}
		if _, err := os.Stat(home); !os.IsNotExist(err) {
			t.Fatal("host forget created client home", err)
		}
		if tc.code == 0 && tc.args[0] == "help" && !strings.Contains(out, "forget <server-url>") {
			t.Fatal(out)
		}
	}
}

func TestBareKanderRoutesMSIXStartupActivationWithoutTUIOrMaintenance(t *testing.T) {
	resetLang(t)
	refreshCalls := stubRefresh(t, menu.VersionRefresh{Status: menu.VersionRefreshDone})
	oldDefault := DefaultRunner
	oldAct := isMSIXStartupActivation
	oldRun := runMSIXStartup
	t.Cleanup(func() {
		DefaultRunner = oldDefault
		isMSIXStartupActivation = oldAct
		runMSIXStartup = oldRun
	})

	var tuiCalls, startupCalls int
	DefaultRunner = func() int { tuiCalls++; return 0 }
	isMSIXStartupActivation = func() bool { return true }
	runMSIXStartup = func() int { startupCalls++; return 0 }

	code, _, stderr := captureRun(t, []string{"kander"})
	if code != 0 || stderr != "" {
		t.Fatalf("code=%d stderr=%q", code, stderr)
	}
	if startupCalls != 1 || tuiCalls != 0 || *refreshCalls != 0 {
		t.Fatalf("startupCalls=%d tuiCalls=%d refreshCalls=%d", startupCalls, tuiCalls, *refreshCalls)
	}
}
