package install

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/testassert"
)

func TestHandoffProcessDefaultsAndDelegation(t *testing.T) {
	saved := handoff
	t.Cleanup(func() { handoff = saved })

	var gotDest string
	var gotArgv, gotEnv []string
	wantErr := errors.New("handoff boom")
	handoff = func(dest string, argv, env []string) error {
		gotDest = dest
		gotArgv = slices.Clone(argv)
		if env == nil {
			gotEnv = nil
		} else {
			gotEnv = slices.Clone(env)
		}
		return wantErr
	}

	t.Run("explicit argv and env", func(t *testing.T) {
		err := HandoffProcess("/tmp/kander", []string{"kander", "tui"}, []string{"FOO=bar"})
		testassert.ErrIs(t, err, wantErr)
		testassert.Eq(t, gotDest, "/tmp/kander")
		testassert.DeepEq(t, gotArgv, []string{"kander", "tui"})
		testassert.DeepEq(t, gotEnv, []string{"FOO=bar"})
	})

	t.Run("nil argv and nil env apply defaults", func(t *testing.T) {
		t.Setenv("KANDER_TEST_HANDOFF_DEFAULT_ENV", "present")
		err := HandoffProcess("/tmp/kander", nil, nil)
		testassert.ErrIs(t, err, wantErr)
		testassert.Eq(t, gotDest, "/tmp/kander")
		testassert.DeepEq(t, gotArgv, []string{"/tmp/kander"})
		testassert.True(t, slices.Contains(gotEnv, "KANDER_TEST_HANDOFF_DEFAULT_ENV=present"), "default env missing inherited variable")
	})

	t.Run("empty argv defaults while non-nil empty env is preserved", func(t *testing.T) {
		err := HandoffProcess("/tmp/kander", []string{}, []string{})
		testassert.ErrIs(t, err, wantErr)
		testassert.Eq(t, gotDest, "/tmp/kander")
		testassert.DeepEq(t, gotArgv, []string{"/tmp/kander"})
		testassert.True(t, gotEnv != nil && len(gotEnv) == 0, "expected non-nil empty env, got %#v", gotEnv)
	})
}

func buildProbeVersionHelper(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	src := filepath.Join(dir, "main.go")
	code := `package main

import (
	"fmt"
	"os"
	"strconv"
	"time"
)

func main() {
	if len(os.Args) != 2 || os.Args[1] != "version" {
		os.Exit(99)
	}
	if ms := os.Getenv("KANDER_TEST_PROBE_SLEEP_MS"); ms != "" {
		if n, err := strconv.Atoi(ms); err == nil && n > 0 {
			time.Sleep(time.Duration(n) * time.Millisecond)
		}
	}
	if out := os.Getenv("KANDER_TEST_PROBE_OUT"); out != "" {
		fmt.Print(out)
	}
	if exitStr := os.Getenv("KANDER_TEST_PROBE_EXIT"); exitStr != "" {
		if n, err := strconv.Atoi(exitStr); err == nil {
			os.Exit(n)
		}
	}
}
`
	testassert.NoErr(t, os.WriteFile(src, []byte(code), 0o600))
	name := "probe-helper"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	bin := filepath.Join(dir, name)
	cmd := exec.CommandContext(t.Context(), "go", "build", "-o", bin, src)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build probe helper: %v\n%s", err, out)
	}
	return bin
}

func TestProbeBinaryVersion(t *testing.T) {
	helper := buildProbeVersionHelper(t)

	t.Run("valid version line", func(t *testing.T) {
		t.Setenv("KANDER_TEST_PROBE_OUT", "kander v2.4.0\n")
		t.Setenv("KANDER_TEST_PROBE_EXIT", "0")
		t.Setenv("KANDER_TEST_PROBE_SLEEP_MS", "")
		got, err := ProbeBinaryVersion(t.Context(), helper)
		testassert.NoErr(t, err)
		testassert.Eq(t, got, "v2.4.0")
	})

	t.Run("trims whitespace and ignores trailing lines", func(t *testing.T) {
		t.Setenv("KANDER_TEST_PROBE_OUT", "kander   v2.4.0-beta.2  \r\nextra info\r\n")
		t.Setenv("KANDER_TEST_PROBE_EXIT", "0")
		t.Setenv("KANDER_TEST_PROBE_SLEEP_MS", "")
		got, err := ProbeBinaryVersion(t.Context(), helper)
		testassert.NoErr(t, err)
		testassert.Eq(t, got, "v2.4.0-beta.2")
	})

	for _, tc := range []struct {
		name string
		out  string
		exit string
	}{
		{name: "missing kander prefix", out: "v2.4.0\n", exit: "0"},
		{name: "leading whitespace before kander prefix", out: " kander v2.4.0\n", exit: "0"},
		{name: "missing space after kander", out: "kanderv2.4.0\n", exit: "0"},
		{name: "empty version after prefix", out: "kander   \r\n", exit: "0"},
		{name: "empty stdout", out: "", exit: "0"},
		{name: "non-zero exit code", out: "kander v2.4.0\n", exit: "2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("KANDER_TEST_PROBE_OUT", tc.out)
			t.Setenv("KANDER_TEST_PROBE_EXIT", tc.exit)
			t.Setenv("KANDER_TEST_PROBE_SLEEP_MS", "")
			_, err := ProbeBinaryVersion(t.Context(), helper)
			testassert.Err(t, err)
		})
	}

	t.Run("missing binary returns error", func(t *testing.T) {
		_, err := ProbeBinaryVersion(t.Context(), filepath.Join(t.TempDir(), "does-not-exist"))
		testassert.Err(t, err)
	})

	t.Run("empty path returns error", func(t *testing.T) {
		_, err := ProbeBinaryVersion(t.Context(), "   ")
		testassert.Err(t, err)
	})

	t.Run("caller cancellation terminates probe", func(t *testing.T) {
		t.Setenv("KANDER_TEST_PROBE_OUT", "kander v2.4.0\n")
		t.Setenv("KANDER_TEST_PROBE_EXIT", "0")
		t.Setenv("KANDER_TEST_PROBE_SLEEP_MS", "30000")
		ctx, cancel := context.WithCancel(t.Context())
		time.AfterFunc(120*time.Millisecond, cancel)
		start := time.Now()
		_, err := ProbeBinaryVersion(ctx, helper)
		testassert.ErrIs(t, err, context.Canceled)
		testassert.True(t, time.Since(start) < 5*time.Second, "probe took too long after cancel: %v", time.Since(start))
	})

	t.Run("caller deadline terminates probe", func(t *testing.T) {
		t.Setenv("KANDER_TEST_PROBE_OUT", "kander v2.4.0\n")
		t.Setenv("KANDER_TEST_PROBE_EXIT", "0")
		t.Setenv("KANDER_TEST_PROBE_SLEEP_MS", "30000")
		ctx, cancel := context.WithTimeout(t.Context(), 150*time.Millisecond)
		defer cancel()
		start := time.Now()
		_, err := ProbeBinaryVersion(ctx, helper)
		testassert.ErrIs(t, err, context.DeadlineExceeded)
		testassert.True(t, time.Since(start) < 5*time.Second, "probe took too long after deadline: %v", time.Since(start))
	})

	t.Run("default timeout applies when context has no deadline", func(t *testing.T) {
		savedTimeout := versionProbeTimeout
		versionProbeTimeout = 150 * time.Millisecond
		t.Cleanup(func() { versionProbeTimeout = savedTimeout })
		t.Setenv("KANDER_TEST_PROBE_OUT", "kander v2.4.0\n")
		t.Setenv("KANDER_TEST_PROBE_EXIT", "0")
		t.Setenv("KANDER_TEST_PROBE_SLEEP_MS", "30000")
		start := time.Now()
		_, err := ProbeBinaryVersion(context.Background(), helper)
		testassert.ErrIs(t, err, context.DeadlineExceeded)
		testassert.True(t, time.Since(start) < 5*time.Second, "probe took too long for default timeout: %v", time.Since(start))
	})
}
