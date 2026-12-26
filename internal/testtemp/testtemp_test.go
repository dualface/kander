package testtemp_test

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/testtemp"
)

type runnerFunc func() int

func (f runnerFunc) Run() int { return f() }

const (
	testExitCode = 3
	markerEnv    = "TESTTEMP_DIR"
)

func TestRunCreatesAndRemovesPrivateDirectory(t *testing.T) {
	skipWindows(t)
	t.Setenv("TMPDIR", t.TempDir())
	t.Setenv(markerEnv, "")
	if err := os.Unsetenv(markerEnv); err != nil {
		t.Fatal(err)
	}
	checkPrivateDirectory(t)
}

func TestRunReusesParentDirectory(t *testing.T) {
	skipWindows(t)
	root := t.TempDir()
	for _, name := range []string{".", "sub", "..x"} {
		t.Run(name, func(t *testing.T) {
			dir := filepath.Join(root, name)
			if name != "." {
				if err := os.Mkdir(dir, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			t.Setenv("TMPDIR", dir)
			t.Setenv(markerEnv, root)
			code := testtemp.Run(runnerFunc(func() int {
				if got := os.Getenv("TMPDIR"); got != dir {
					t.Errorf("TMPDIR = %q, want %q", got, dir)
				}
				if got := os.Getenv(markerEnv); got != root {
					t.Errorf("%s = %q, want %q", markerEnv, got, root)
				}
				return testExitCode
			}))
			checkExitCode(t, code)
			if _, err := os.Stat(dir); err != nil {
				t.Errorf("reused directory %q: %v", dir, err)
			}
		})
	}
}

func TestRunIgnoresStaleMarker(t *testing.T) {
	skipWindows(t)
	t.Setenv(markerEnv, t.TempDir())
	t.Setenv("TMPDIR", t.TempDir())
	checkPrivateDirectory(t)
}

func TestRunLeavesWindowsEnvironmentUnchanged(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows-only behavior")
	}
	t.Setenv("TMPDIR", t.TempDir())
	t.Setenv(markerEnv, t.TempDir())
	t.Setenv("TMP", t.TempDir())
	t.Setenv("TEMP", t.TempDir())
	want := map[string]string{
		"TMPDIR":  os.Getenv("TMPDIR"),
		markerEnv: os.Getenv(markerEnv),
		"TMP":     os.Getenv("TMP"),
		"TEMP":    os.Getenv("TEMP"),
	}
	code := testtemp.Run(runnerFunc(func() int {
		for name, value := range want {
			if got := os.Getenv(name); got != value {
				t.Errorf("%s = %q, want %q", name, got, value)
			}
		}
		return testExitCode
	}))
	checkExitCode(t, code)
}

func skipWindows(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("Windows does not redirect the temporary directory")
	}
}

func checkExitCode(t *testing.T, code int) {
	t.Helper()
	if code != testExitCode {
		t.Errorf("Run returned %d, want %d", code, testExitCode)
	}
}

func checkPrivateDirectory(t *testing.T) {
	t.Helper()
	base, err := filepath.EvalSymlinks("/tmp")
	if err != nil {
		t.Fatal(err)
	}
	var dir string
	code := testtemp.Run(runnerFunc(func() int {
		dir = os.TempDir()
		if dir != os.Getenv("TMPDIR") || dir != os.Getenv(markerEnv) {
			t.Errorf("os.TempDir() = %q, TMPDIR = %q, %s = %q", dir, os.Getenv("TMPDIR"), markerEnv, os.Getenv(markerEnv))
		}
		if filepath.Dir(dir) != base || !strings.HasPrefix(filepath.Base(dir), "ktmp-") {
			t.Errorf("temporary directory %q is not a ktmp-* directory under %q", dir, base)
			return testExitCode
		}
		if err := os.WriteFile(filepath.Join(dir, "task.md"), []byte("test task"), 0o600); err != nil {
			t.Error(err)
		}
		subdir := filepath.Join(dir, "sub")
		if err := os.Mkdir(subdir, 0o700); err != nil {
			t.Error(err)
		} else if err := os.WriteFile(filepath.Join(subdir, "task.md"), []byte("nested test task"), 0o600); err != nil {
			t.Error(err)
		}
		return testExitCode
	}))
	checkExitCode(t, code)
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("temporary directory %q should have been removed, stat error: %v", dir, err)
	}
}
