package process

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestBoundedHelperProcess(t *testing.T) {
	mode := os.Getenv("KANDER_BOUNDED_HELPER_MODE")
	if mode == "" {
		return
	}
	switch mode {
	case "echo":
		data, _ := io.ReadAll(os.Stdin)
		_, _ = os.Stdout.WriteString("out:")
		_, _ = os.Stdout.Write(data)
		_, _ = os.Stderr.WriteString("err:ok")
		os.Exit(0)
	case "exit":
		code, _ := strconv.Atoi(os.Getenv("KANDER_BOUNDED_HELPER_CODE"))
		if msg := os.Getenv("KANDER_BOUNDED_HELPER_STDERR"); msg != "" {
			_, _ = os.Stderr.WriteString(msg)
		}
		os.Exit(code)
	case "stdout-flood":
		chunk := bytes.Repeat([]byte("a"), 1024)
		for range 128 {
			if _, err := os.Stdout.Write(chunk); err != nil {
				break
			}
		}
		time.Sleep(5 * time.Second)
		os.Exit(0)
	case "stderr-flood":
		chunk := bytes.Repeat([]byte("e"), 1024)
		for range 128 {
			if _, err := os.Stderr.Write(chunk); err != nil {
				break
			}
		}
		time.Sleep(5 * time.Second)
		os.Exit(0)
	case "sleep":
		time.Sleep(5 * time.Second)
		os.Exit(0)
	}
}

func boundedHelperSpec(t *testing.T, mode string, extraEnv ...string) BoundedCommand {
	t.Helper()
	env := append(os.Environ(), "KANDER_BOUNDED_HELPER_MODE="+mode)
	env = append(env, extraEnv...)
	return BoundedCommand{
		Name:        os.Args[0],
		Args:        []string{"-test.run=^TestBoundedHelperProcess$"},
		Env:         env,
		StdoutLimit: 64 << 10,
		StderrLimit: 64 << 10,
		Timeout:     10 * time.Second,
	}
}

func TestRunBoundedCaptureAndStdin(t *testing.T) {
	spec := boundedHelperSpec(t, "echo")
	spec.Stdin = []byte("hello\x00world")
	res, err := RunBounded(t.Context(), spec)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.ExitCode != 0 || res.ExitErr != nil {
		t.Fatalf("exit=%d err=%v, want 0/nil", res.ExitCode, res.ExitErr)
	}
	if string(res.Stdout) != "out:hello\x00world" {
		t.Fatalf("stdout=%q", res.Stdout)
	}
	if string(res.Stderr) != "err:ok" {
		t.Fatalf("stderr=%q", res.Stderr)
	}
}

func TestRunBoundedNonZeroExitPreservesExitErr(t *testing.T) {
	spec := boundedHelperSpec(t, "exit", "KANDER_BOUNDED_HELPER_CODE=7", "KANDER_BOUNDED_HELPER_STDERR=boom")
	res, err := RunBounded(t.Context(), spec)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.ExitCode != 7 {
		t.Fatalf("exit=%d, want 7", res.ExitCode)
	}
	var exitErr *exec.ExitError
	if !errors.As(res.ExitErr, &exitErr) || exitErr.ExitCode() != 7 {
		t.Fatalf("ExitErr=%v, want *exec.ExitError with code 7", res.ExitErr)
	}
	if string(res.Stderr) != "boom" {
		t.Fatalf("stderr=%q, want boom", res.Stderr)
	}
}

func TestRunBoundedStdoutOverflowCancelsAndTruncates(t *testing.T) {
	spec := boundedHelperSpec(t, "stdout-flood")
	spec.StdoutLimit = 100
	spec.Timeout = 10 * time.Second
	start := time.Now()
	res, err := RunBounded(t.Context(), spec)
	if !errors.Is(err, ErrBoundedOutputLimit) {
		t.Fatalf("err=%v, want ErrBoundedOutputLimit", err)
	}
	if !res.StdoutOverflow || res.StderrOverflow {
		t.Fatalf("overflow flags stdout=%v stderr=%v", res.StdoutOverflow, res.StderrOverflow)
	}
	if int64(len(res.Stdout)) != 100 {
		t.Fatalf("len(stdout)=%d, want 100", len(res.Stdout))
	}
	if elapsed := time.Since(start); elapsed > 4*time.Second {
		t.Fatalf("command did not cancel promptly on overflow: %v", elapsed)
	}
}

func TestRunBoundedStderrOverflowCancelsAndTruncates(t *testing.T) {
	spec := boundedHelperSpec(t, "stderr-flood")
	spec.StderrLimit = 64
	spec.Timeout = 10 * time.Second
	start := time.Now()
	res, err := RunBounded(t.Context(), spec)
	if !errors.Is(err, ErrBoundedOutputLimit) {
		t.Fatalf("err=%v, want ErrBoundedOutputLimit", err)
	}
	if res.StdoutOverflow || !res.StderrOverflow {
		t.Fatalf("overflow flags stdout=%v stderr=%v", res.StdoutOverflow, res.StderrOverflow)
	}
	if int64(len(res.Stderr)) != 64 {
		t.Fatalf("len(stderr)=%d, want 64", len(res.Stderr))
	}
	if elapsed := time.Since(start); elapsed > 4*time.Second {
		t.Fatalf("command did not cancel promptly on stderr overflow: %v", elapsed)
	}
}

func TestRunBoundedTimeoutAndParentDeadline(t *testing.T) {
	spec := boundedHelperSpec(t, "sleep")
	spec.Timeout = 100 * time.Millisecond
	res, err := RunBounded(t.Context(), spec)
	if !errors.Is(err, ErrBoundedTimeout) || !res.TimedOut {
		t.Fatalf("res=%+v err=%v, want ErrBoundedTimeout", res, err)
	}

	parentCtx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	spec2 := boundedHelperSpec(t, "sleep")
	spec2.Timeout = 0
	res2, err2 := RunBounded(parentCtx, spec2)
	if !errors.Is(err2, ErrBoundedTimeout) || !res2.TimedOut {
		t.Fatalf("parent deadline res=%+v err=%v, want ErrBoundedTimeout", res2, err2)
	}
}

func assertUniqueEnvKeys(t *testing.T, env []string) {
	t.Helper()
	seen := make(map[string]string, len(env))
	for _, kv := range env {
		key, _, _ := strings.Cut(kv, "=")
		upper := strings.ToUpper(key)
		if prev, exists := seen[upper]; exists {
			t.Fatalf("duplicate env key %q: %q and %q in %v", upper, prev, kv, env)
		}
		seen[upper] = kv
	}
}

func TestNonInteractiveGitEnv(t *testing.T) {
	base := []string{
		"PATH=/usr/bin",
		"git_terminal_prompt=1",
		"Gcm_Interactive=always",
		"gcm_gui_prompt=true",
		"Git_AskPass=/bin/ask",
		"ssh_askpass=/bin/ssh-ask",
		"Ssh_AskPass_Require=force",
		"custom_var=old",
	}
	orig := slices.Clone(base)

	got := NonInteractiveGitEnv(base, "CUSTOM_VAR=new")
	if !slices.Equal(base, orig) {
		t.Fatalf("base mutated: got %v, want %v", base, orig)
	}
	assertUniqueEnvKeys(t, got)
	for _, forbidden := range []string{
		"git_terminal_prompt=1",
		"Gcm_Interactive=always",
		"gcm_gui_prompt=true",
		"Git_AskPass=/bin/ask",
		"ssh_askpass=/bin/ssh-ask",
		"Ssh_AskPass_Require=force",
		"custom_var=old",
	} {
		if slices.Contains(got, forbidden) {
			t.Fatalf("stripped entry still present: %q in %v", forbidden, got)
		}
	}
	for _, want := range []string{
		"PATH=/usr/bin",
		"GIT_TERMINAL_PROMPT=0",
		"GCM_INTERACTIVE=never",
		"GCM_GUI_PROMPT=false",
		"GIT_ASKPASS=",
		"SSH_ASKPASS=",
		"SSH_ASKPASS_REQUIRE=never",
		"CUSTOM_VAR=new",
	} {
		if !slices.Contains(got, want) {
			t.Fatalf("missing %q in %v", want, got)
		}
	}

	overridden := NonInteractiveGitEnv(base, "GCM_INTERACTIVE=auto", "git_askpass=/custom/ask")
	if !slices.Equal(base, orig) {
		t.Fatalf("base mutated on override: got %v, want %v", base, orig)
	}
	assertUniqueEnvKeys(t, overridden)
	for _, want := range []string{
		"GCM_INTERACTIVE=auto",
		"git_askpass=/custom/ask",
		"GIT_TERMINAL_PROMPT=0",
		"GCM_GUI_PROMPT=false",
		"SSH_ASKPASS=",
		"SSH_ASKPASS_REQUIRE=never",
	} {
		if !slices.Contains(overridden, want) {
			t.Fatalf("override missing %q in %v", want, overridden)
		}
	}
	for _, forbidden := range []string{"GCM_INTERACTIVE=never", "GIT_ASKPASS="} {
		if slices.Contains(overridden, forbidden) {
			t.Fatalf("overridden default %q still present in %v", forbidden, overridden)
		}
	}
}

func TestGitDeterministicEnv(t *testing.T) {
	base := []string{
		"PATH=/usr/bin",
		"git_optional_locks=1",
		"GIT_TERMINAL_PROMPT=1",
		"Gcm_Interactive=always",
		"gcm_gui_prompt=true",
		"Git_AskPass=/bin/ask",
		"ssh_askpass=/bin/ssh-ask",
		"Ssh_AskPass_Require=force",
		"git_no_lazy_fetch=0",
		"lc_all=zh_CN.UTF-8",
		"lang=zh_CN.UTF-8",
		"lc_messages=zh_CN.UTF-8",
		"Language=zh_CN",
		"git_attr_nosystem=0",
	}
	orig := slices.Clone(base)

	got := GitDeterministicEnv(base, "GIT_ATTR_NOSYSTEM=1")
	if !slices.Equal(base, orig) {
		t.Fatalf("base mutated: got %v, want %v", base, orig)
	}
	assertUniqueEnvKeys(t, got)
	for _, forbidden := range []string{
		"git_optional_locks=1",
		"GIT_TERMINAL_PROMPT=1",
		"Gcm_Interactive=always",
		"gcm_gui_prompt=true",
		"Git_AskPass=/bin/ask",
		"ssh_askpass=/bin/ssh-ask",
		"Ssh_AskPass_Require=force",
		"git_no_lazy_fetch=0",
		"lc_all=zh_CN.UTF-8",
		"lang=zh_CN.UTF-8",
		"lc_messages=zh_CN.UTF-8",
		"Language=zh_CN",
		"git_attr_nosystem=0",
	} {
		if slices.Contains(got, forbidden) {
			t.Fatalf("stripped entry still present: %q in %v", forbidden, got)
		}
	}
	for _, want := range []string{
		"PATH=/usr/bin",
		"GIT_OPTIONAL_LOCKS=0",
		"GIT_TERMINAL_PROMPT=0",
		"GCM_INTERACTIVE=never",
		"GCM_GUI_PROMPT=false",
		"GIT_ASKPASS=",
		"SSH_ASKPASS=",
		"SSH_ASKPASS_REQUIRE=never",
		"GIT_NO_LAZY_FETCH=1",
		"LC_ALL=C",
		"LANG=C",
		"GIT_ATTR_NOSYSTEM=1",
	} {
		if !slices.Contains(got, want) {
			t.Fatalf("missing %q in %v", want, got)
		}
	}
	for _, kv := range got {
		key, _, _ := strings.Cut(kv, "=")
		upper := strings.ToUpper(key)
		if upper == "LC_MESSAGES" || upper == "LANGUAGE" {
			t.Fatalf("unexpected leaked locale var %q in %v", kv, got)
		}
	}

	overridden := GitDeterministicEnv(base, "LC_MESSAGES=C", "LANGUAGE=", "LANG=C.UTF-8")
	assertUniqueEnvKeys(t, overridden)
	if !slices.Contains(overridden, "LC_MESSAGES=C") || !slices.Contains(overridden, "LANGUAGE=") || !slices.Contains(overridden, "LANG=C.UTF-8") {
		t.Fatalf("overrides missing in %v", overridden)
	}
	if slices.Contains(overridden, "LANG=C") {
		t.Fatalf("duplicate LANG=C present when overridden in %v", overridden)
	}
}
