package launch

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

const (
	envFakeGitDepth      = "KANDER_TEST_FAKE_GIT_DEPTH"
	envFakeGitTwiceChild = "KANDER_TEST_FAKE_GIT_TWICE_CHILD"
	fakeGitMaxDepth      = 8
)

var fakeGitReal, fakeGitRealErr = resolveFakeGitReal()

var fakeGitInstalled bool

func resolveFakeGitReal() (string, error) {
	if inherited := os.Getenv(envFakeGitReal); inherited != "" {
		return inherited, nil
	}
	return exec.LookPath("git")
}

func guardFakeGitForward(real string) {
	if err := checkFakeGitForward(real); err != nil {
		fmt.Fprintf(os.Stderr, "fake git: %v\n", err)
		os.Exit(127)
	}
}

func checkFakeGitForward(real string) error {
	self, err := os.Executable()
	if err != nil {
		return fmt.Errorf("locate this fake git: %w", err)
	}
	selfInfo, err := os.Stat(self)
	if err != nil {
		return fmt.Errorf("stat this fake git: %w", err)
	}
	realInfo, err := os.Stat(real)
	if err != nil {
		return fmt.Errorf("stat %s %s: %w", envFakeGitReal, real, err)
	}
	if os.SameFile(selfInfo, realInfo) {
		return fmt.Errorf("%s %s is this fake git itself", envFakeGitReal, real)
	}
	depth := 0
	if value := os.Getenv(envFakeGitDepth); value != "" {
		depth, err = strconv.Atoi(value)
		if err != nil || depth < 0 {
			return fmt.Errorf("invalid %s %q", envFakeGitDepth, value)
		}
	}
	if depth >= fakeGitMaxDepth {
		return fmt.Errorf("refusing to forward at nesting depth %d", depth)
	}
	return os.Setenv(envFakeGitDepth, strconv.Itoa(depth+1))
}

func fakeGitName() string {
	if runtime.GOOS == "windows" {
		return "git.exe"
	}
	return "git"
}

func writeFakeGit(t *testing.T) string {
	t.Helper()
	self, err := os.Executable()
	testassert.NoErr(t, err)
	path := filepath.Join(t.TempDir(), fakeGitName())
	testassert.NoErr(t, os.WriteFile(path, []byte(testkit.ReadFile(t, self)), 0o700))
	return path
}

func installFakeGit(t *testing.T) string {
	t.Helper()
	if fakeGitInstalled {
		t.Fatal("fake git is already installed in this test; truncate the log the first call returned instead")
	}
	if fakeGitRealErr != nil {
		t.Skipf("git: %v", fakeGitRealErr)
	}
	path := writeFakeGit(t)
	log := filepath.Join(t.TempDir(), "git.log")
	fakeGitInstalled = true
	t.Cleanup(func() { fakeGitInstalled = false })
	t.Setenv(envFakeGitReal, fakeGitReal)
	t.Setenv(envFakeGitLog, log)
	t.Setenv("GORACE", os.Getenv("GORACE")+" atexit_sleep_ms=0")
	t.Setenv("PATH", filepath.Dir(path)+string(os.PathListSeparator)+os.Getenv("PATH"))
	return log
}

func runFakeGit(t *testing.T, path string, env []string, args ...string) (int, string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Env = append(os.Environ(), "GORACE="+os.Getenv("GORACE")+" atexit_sleep_ms=0", envFakeGitLog+"=", envFakeGitDepth+"=")
	cmd.Env = append(cmd.Env, env...)
	out, err := cmd.CombinedOutput()
	testassert.NoErr(t, ctx.Err(), "fake git did not finish: %s", out)
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return exit.ExitCode(), string(out)
	}
	testassert.NoErr(t, err)
	return 0, string(out)
}

func TestFakeGitRefusesToForwardToItself(t *testing.T) {
	path := writeFakeGit(t)
	alias := filepath.Join(filepath.Dir(path), "fake-git-alias"+filepath.Ext(path))
	testassert.NoErr(t, os.Link(path, alias))
	code, out := runFakeGit(t, path, []string{envFakeGitReal + "=" + alias}, "-test.run=^$")
	testassert.Eq(t, code, 127, out)
	testassert.Contains(t, out, "is this fake git itself")
}

func TestFakeGitBoundsNestedForwarding(t *testing.T) {
	testkit.SkipOnWindows(t, "forwards to the POSIX env program")
	env, err := exec.LookPath("env")
	if err != nil {
		t.Skipf("env: %v", err)
	}
	path := writeFakeGit(t)
	real := envFakeGitReal + "=" + env
	code, out := runFakeGit(t, path, []string{real})
	testassert.Eq(t, code, 0, out)
	testassert.Contains(t, out, envFakeGitDepth+"=1\n")
	code, out = runFakeGit(t, path, []string{real, envFakeGitDepth + "=" + strconv.Itoa(fakeGitMaxDepth-1)})
	testassert.Eq(t, code, 0, out)
	testassert.Contains(t, out, envFakeGitDepth+"="+strconv.Itoa(fakeGitMaxDepth)+"\n")
	code, out = runFakeGit(t, path, []string{real, envFakeGitDepth + "=" + strconv.Itoa(fakeGitMaxDepth)})
	testassert.Eq(t, code, 127, out)
	testassert.Contains(t, out, "refusing to forward at nesting depth "+strconv.Itoa(fakeGitMaxDepth))
}

func TestInstallFakeGitIgnoresGitOnPathAtInstall(t *testing.T) {
	if fakeGitRealErr != nil {
		t.Skipf("git: %v", fakeGitRealErr)
	}
	standIn := t.TempDir()
	testassert.NoErr(t, os.WriteFile(filepath.Join(standIn, fakeGitName()), []byte("not git\n"), 0o700))
	t.Setenv("PATH", standIn+string(os.PathListSeparator)+os.Getenv("PATH"))
	log := installFakeGit(t)
	testassert.Eq(t, os.Getenv(envFakeGitReal), fakeGitReal)
	out, err := exec.Command("git", "--version").CombinedOutput()
	testassert.NoErr(t, err, "%s", out)
	testassert.Contains(t, string(out), "git version")
	testassert.Eq(t, len(fakeGitCalls(t, log, "--version")), 1)
}

func TestInstallFakeGitTwiceFails(t *testing.T) {
	if os.Getenv(envFakeGitTwiceChild) == "1" {
		installFakeGit(t)
		installFakeGit(t)
		return
	}
	if fakeGitRealErr != nil {
		t.Skipf("git: %v", fakeGitRealErr)
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestInstallFakeGitTwiceFails$", "-test.count=1")
	cmd.Env = append(os.Environ(), envFakeGitTwiceChild+"=1")
	out, err := cmd.CombinedOutput()
	testassert.NoErr(t, ctx.Err(), "child test did not finish: %s", out)
	var exit *exec.ExitError
	testassert.True(t, errors.As(err, &exit), "child test passed: %v\n%s", err, out)
	testassert.Contains(t, string(out), "fake git is already installed in this test")
}
