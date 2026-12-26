package cli_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"

	"github.com/dualface/kander/v2/cli"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/install"
	"github.com/dualface/kander/v2/internal/install/installtest"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/testtemp"
)

func TestMain(m *testing.M) {
	if strings.TrimSuffix(filepath.Base(os.Args[0]), ".exe") == "tmux" {
		fmt.Println("tmux 3.4")
		os.Exit(0)
	}
	if strings.TrimSuffix(filepath.Base(os.Args[0]), ".exe") == "herdr" {
		fmt.Println("herdr 0.0.0-test")
		os.Exit(0)
	}
	if os.Getenv("KANDER_CLI_EMBED_HELPER") == "1" {
		root, err := cli.NewRoot(cli.Options{Install: cli.InstallOptions{
			IgnoreHomebrewKander: os.Getenv("KANDER_CLI_IGNORE_BREW") == "1",
			NoServer:             true, NoWorkerService: true,
		}})
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
		os.Exit(cli.Execute(root, os.Args))
	}
	os.Exit(testtemp.Run(m))
}

func TestInstallControlsApplyOnlyAfterSuccessfulNewRoot(t *testing.T) {
	install.RestoreHostInstallPolicyForTest(t)
	before := install.CurrentHostInstallPolicy()
	all := cli.InstallOptions{IgnoreHomebrewKander: true, NoServer: true, NoWorkerService: true}
	root, err := cli.NewRoot(cli.Options{Install: all, Commands: []*cobra.Command{{Use: "server"}}})
	if err == nil || root != nil || install.CurrentHostInstallPolicy() != before {
		t.Fatalf("root=%v err=%v policy=%+v before=%+v", root, err, install.CurrentHostInstallPolicy(), before)
	}
	for _, p := range []cli.InstallOptions{{NoServer: true}, {IgnoreHomebrewKander: true}, {NoWorkerService: true}, {}} {
		if _, err := cli.NewRoot(cli.Options{Install: p}); err != nil {
			t.Fatal(err)
		}
	}
	if got := install.CurrentHostInstallPolicy(); got != install.HostInstallPolicy(all) {
		t.Fatalf("merged policy=%+v", got)
	}
}

func fakeHomebrewPrefix(t *testing.T) (prefix, link string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("Homebrew is POSIX only")
	}
	prefix = t.TempDir()
	cellar := filepath.Join(prefix, "Cellar", "kander-beta", "2.0.0-beta.9", "bin", "kander")
	writeInstallFile(t, cellar, []byte("fixture"))
	link = filepath.Join(prefix, "bin", "kander")
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../Cellar/kander-beta/2.0.0-beta.9/bin/kander", link); err != nil {
		t.Fatal(err)
	}
	return prefix, link
}

func writeInstallFile(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o755); err != nil {
		t.Fatal(err)
	}
}

// isolateInstallCLI keeps every doctor write and executable lookup in a temporary home.
func isolateInstallCLI(t *testing.T) (entry, home string) {
	t.Helper()
	t.Cleanup(func() { config.BindConfigLanguage(nil) })
	home = t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))
	t.Setenv(config.EnvConfig, filepath.Join(home, ".config", "kander", "config.json"))
	t.Setenv(remote.EnvClientHome, filepath.Join(home, "client"))
	installtest.IsolateAgentConfigEnv(t)
	for _, name := range []string{"KANDER_EXECUTION_ID", "KANDER_COORDINATOR_EXECUTION_ID", "KANDER_START_ORDER", "HOMEBREW_PREFIX", "KANDER_MANAGED"} {
		t.Setenv(name, "")
	}
	t.Setenv(config.EnvLang, "en")
	t.Setenv(config.EnvLangCLI, "")
	config.ApplyLanguageArgument(nil)
	t.Cleanup(func() { config.ApplyLanguageArgument(nil) })
	t.Chdir(t.TempDir())
	bin := filepath.Join(home, "tools")
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	name := "tmux"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	writeInstallFile(t, filepath.Join(bin, name), data)
	if runtime.GOOS == "windows" {
		// Native Windows skips tmux, so provide herdr to avoid an install decision in doctor.
		writeInstallFile(t, filepath.Join(bin, "herdr.exe"), data)
	}
	t.Setenv("PATH", bin)
	paths, err := config.GlobalInstallPaths()
	if err != nil {
		t.Fatal(err)
	}
	entry = filepath.Join(paths.BinDir, "kander")
	if runtime.GOOS == "windows" {
		entry += ".exe"
	}
	return entry, home
}

func TestEmbeddedHomebrewLookupAndEntry(t *testing.T) {
	install.RestoreHostInstallPolicyForTest(t)
	entry, _ := isolateInstallCLI(t)
	prefix, link := fakeHomebrewPrefix(t)
	t.Setenv("HOMEBREW_PREFIX", prefix)
	if _, err := cli.NewRoot(cli.Options{}); err != nil {
		t.Fatal(err)
	}
	if found, ok := install.FindBrewKander(); !ok || found.Link != link {
		t.Fatalf("default lookup=%+v %v, want %s", found, ok, link)
	}
	writeInstallFile(t, entry, []byte("copy"))
	if _, err := cli.NewRoot(cli.Options{Install: cli.InstallOptions{IgnoreHomebrewKander: true}}); err != nil {
		t.Fatal(err)
	}
	if found, ok := install.FindBrewKander(); ok {
		t.Fatalf("disabled lookup=%+v", found)
	}
	if other, ok := install.RunningOtherBinary(); ok {
		t.Fatalf("other binary=%+v", other)
	}
	if got, err := install.GlobalEntry(); err != nil || got != entry {
		t.Fatalf("entry=%q %v, want %s", got, err, entry)
	}
}

func TestEmbeddedHomebrewCommandsInSubprocess(t *testing.T) {
	for _, ignore := range []bool{false, true} {
		t.Run(fmt.Sprint(ignore), func(t *testing.T) {
			_, _ = isolateInstallCLI(t)
			prefix, _ := fakeHomebrewPrefix(t)
			t.Setenv("HOMEBREW_PREFIX", prefix)
			t.Setenv("KANDER_CLI_EMBED_HELPER", "1")
			t.Setenv("KANDER_CLI_IGNORE_BREW", "0")
			if ignore {
				t.Setenv("KANDER_CLI_IGNORE_BREW", "1")
			}
			self, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			for _, args := range [][]string{{"doctor", "--json"}, {"install"}} {
				ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
				cmd := exec.CommandContext(ctx, self, args...)
				var stdout, stderr bytes.Buffer
				cmd.Stdout, cmd.Stderr = &stdout, &stderr
				err := cmd.Run()
				cancel()
				var exit *exec.ExitError
				if err != nil && (!errors.As(err, &exit) || exit.ExitCode() != 1) {
					t.Fatalf("helper %v: %v stdout=%s stderr=%s", args, err, stdout.String(), stderr.String())
				}
				message := "The running kander is not the Homebrew kander"
				output := stdout.String()
				if args[0] == "install" {
					message = "Install stopped: the running kander is not the Homebrew kander"
					output = stderr.String()
				}
				if strings.Contains(output, message) == ignore {
					t.Fatalf("ignore=%v %v: stdout=%s stderr=%s", ignore, args, stdout.String(), stderr.String())
				}
				if args[0] == "doctor" && !strings.HasPrefix(stdout.String(), "{") {
					t.Fatalf("doctor did not emit JSON: %s %s", stdout.String(), stderr.String())
				}
				if ignore && args[0] == "install" && !strings.Contains(stderr.String(), config.Text("install.requires_terminal")) {
					t.Fatalf("install did not reach the interactive guard: %s", stderr.String())
				}
			}
		})
	}
}
