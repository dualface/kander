package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

func TestProjectWritesOfAnUpgradedBinaryChangeNothingWithoutTheServer(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the global entry of this fixture is a POSIX path")
	}
	home := t.TempDir()
	prefix := filepath.Join(home, "brew")
	binary, entry := filepath.Join(prefix, "Cellar", "kander", "2.9.9", "bin", "kander"), filepath.Join(prefix, "bin", "kander")
	build := exec.Command("go", "build", "-ldflags", "-X github.com/dualface/kander/v2/internal/version.Version=v2.9.9", "-o", binary, ".")
	out, err := build.CombinedOutput()
	testassert.NoErr(t, err, string(out))
	testassert.NoErr(t, os.MkdirAll(filepath.Dir(entry), 0o755))
	testassert.NoErr(t, os.Symlink(binary, entry))
	t.Setenv(config.EnvConfig, filepath.Join(home, "config.json"))
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete, cfg.Language, cfg.Server.URL, cfg.Project.Name = true, "en", "http://127.0.0.1:1", "golf"
	testassert.NoErr(t, testassert.ErrOf(config.Save(cfg)))

	clientHome, checkout := filepath.Join(home, "client"), t.TempDir()
	files := map[string]string{
		filepath.Join(clientHome, remote.HostRecordName):             `{"schema":1,"version":"v2.0.0","projects":[]}`,
		filepath.Join(home, ".agents", "kander", "KANDER-AGENTS.md"): "old rules\n",
		filepath.Join(checkout, config.OverlayFilename):              "{}\n",
	}
	for path, text := range files {
		testkit.WriteFile(t, path, text)
	}
	files[filepath.Join(home, "config.json")] = testkit.ReadFile(t, filepath.Join(home, "config.json"))
	env := []string{"HOME=" + home, "HOMEBREW_PREFIX=" + prefix, "PATH=" + filepath.Dir(entry) + string(os.PathListSeparator) + os.Getenv("PATH"),
		"XDG_DATA_HOME=" + filepath.Join(home, "data"), config.EnvConfig + "=" + filepath.Join(home, "config.json"), remote.EnvClientHome + "=" + clientHome}
	for _, args := range [][]string{
		{"rename", "tennis", "--yes"},
		{"rebind", "--remote", "https://example.invalid/new.git", "--yes"},
		{"policy", "init", "--yes"},
		{"policy", "set", "agent_language", "en"},
	} {
		c := exec.Command(entry, append([]string{"project", "--json"}, args...)...)
		c.Dir, c.Env = checkout, env
		out, err := c.CombinedOutput()
		var exit *exec.ExitError
		testassert.True(t, errors.As(err, &exit) && exit.ExitCode() == 1, "%v: %v %s", args, err, out)
		testassert.True(t, strings.Contains(string(out), `"error"`), "%v: %s", args, out)
		for path, text := range files {
			testassert.Eq(t, testkit.ReadFile(t, path), text, "%v changed %s", args, path)
		}
		entries, err := os.ReadDir(clientHome)
		testassert.False(t, err != nil || len(entries) != 1, "%v wrote into the client home: %v %v", args, entries, err)

		fresh := filepath.Join(home, "fresh-client")
		c = exec.Command(entry, append([]string{"project", "--json"}, args...)...)
		c.Dir, c.Env = checkout, append(env, remote.EnvClientHome+"="+fresh)
		out, err = c.CombinedOutput()
		testassert.True(t, errors.As(err, &exit) && exit.ExitCode() == 1 && strings.Contains(string(out), `"code":"unreachable"`), "%v: %v %s", args, err, out)
		testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Stat(fresh))), "%v created the client home", args)
	}
}
