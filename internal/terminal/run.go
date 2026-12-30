package terminal

import (
	"context"
	"fmt"
	"maps"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/dualface/kander/v2/internal/probe"
	"github.com/dualface/kander/v2/internal/process"
)

func ProbeRunner(ctx context.Context, program string, args []string) (probe.Result, error) {
	return probe.CaptureContextEnv(ctx, program, args, process.Environ())
}

func ProbeRunnerWithEnv(extra map[string]string) Runner {
	if len(extra) == 0 {
		return ProbeRunner
	}
	copied := maps.Clone(extra)
	return func(ctx context.Context, program string, args []string) (probe.Result, error) {
		return probe.CaptureContextEnv(ctx, program, args, overlayEnviron(process.Environ(), copied, runtime.GOOS == "windows"))
	}
}

func ProbeInputRunner(ctx context.Context, program string, args []string, input string) (probe.Result, error) {
	return probe.CaptureInputEnv(ctx, program, args, process.Environ(), input, 4<<20)
}

func ProbeInputRunnerWithEnv(extra map[string]string) InputRunner {
	if len(extra) == 0 {
		return ProbeInputRunner
	}
	copied := maps.Clone(extra)
	return func(ctx context.Context, program string, args []string, input string) (probe.Result, error) {
		return probe.CaptureInputEnv(ctx, program, args, overlayEnviron(process.Environ(), copied, runtime.GOOS == "windows"), input, 4<<20)
	}
}

func ProbeEnvRunner(ctx context.Context, program string, args []string, unset []string) (probe.Result, error) {
	return probe.CaptureWithEnv(ctx, program, args, withoutEnv(process.Environ(), unset, runtime.GOOS == "windows"))
}

func ProbeEnvRunnerWithEnv(extra map[string]string) EnvRunner {
	if len(extra) == 0 {
		return ProbeEnvRunner
	}
	copied := maps.Clone(extra)
	return func(ctx context.Context, program string, args []string, unset []string) (probe.Result, error) {
		env := overlayEnviron(process.Environ(), copied, runtime.GOOS == "windows")
		return probe.CaptureWithEnv(ctx, program, args, withoutEnv(env, unset, runtime.GOOS == "windows"))
	}
}

func overlayEnviron(base []string, extra map[string]string, foldCase bool) []string {
	if len(extra) == 0 {
		return base
	}
	keys := slices.Sorted(maps.Keys(extra))
	same := func(a, b string) bool { return a == b }
	if foldCase {
		same = strings.EqualFold
	}
	out := make([]string, 0, len(base)+len(keys))
	for _, entry := range base {
		name, _, _ := strings.Cut(entry, "=")
		if slices.ContainsFunc(keys, func(target string) bool { return same(name, target) }) {
			continue
		}
		out = append(out, entry)
	}
	for _, key := range keys {
		out = append(out, key+"="+extra[key])
	}
	return out
}

func withoutEnv(environ, unset []string, foldCase bool) []string {
	same := func(a, b string) bool { return a == b }
	if foldCase {
		same = strings.EqualFold
	}
	kept := make([]string, 0, len(environ))
	for _, entry := range environ {
		name, _, _ := strings.Cut(entry, "=")
		if !slices.ContainsFunc(unset, func(target string) bool { return same(name, target) }) {
			kept = append(kept, entry)
		}
	}
	return kept
}

func SpawnRunner(ctx context.Context, program string, args []string) (probe.Result, error) {
	return spawnWithEnv(ctx, program, args, process.Environ())
}

func SpawnRunnerWithEnv(extra map[string]string) Runner {
	if len(extra) == 0 {
		return SpawnRunner
	}
	copied := maps.Clone(extra)
	return func(ctx context.Context, program string, args []string) (probe.Result, error) {
		return spawnWithEnv(ctx, program, args, overlayEnviron(process.Environ(), copied, runtime.GOOS == "windows"))
	}
}

func spawnWithEnv(ctx context.Context, program string, args, env []string) (probe.Result, error) {
	deadline, bounded := ctx.Deadline()
	if bounded && time.Until(deadline) <= 0 {
		return probe.Result{}, fmt.Errorf("%s: %w", program, context.DeadlineExceeded)
	}
	cmd := process.CommandNoConsole(program, args...)
	cmd.Env = env
	var stdout, stderr strings.Builder
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return probe.Result{}, err
	}
	if bounded {
		timer := time.AfterFunc(time.Until(deadline), func() { _ = cmd.Process.Kill() })
		defer timer.Stop()
	}
	err := cmd.Wait()
	res := probe.Result{Stdout: stdout.String(), Stderr: stderr.String()}
	if err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok {
			res.Code = exitErr.ExitCode()
			return res, nil
		}
		return res, err
	}
	return res, nil
}

func SpawnRunnerWithin(timeout time.Duration) Runner {
	return SpawnRunnerWithinWithEnv(timeout, nil)
}

func SpawnRunnerWithinWithEnv(timeout time.Duration, extra map[string]string) Runner {
	run := SpawnRunnerWithEnv(extra)
	return func(ctx context.Context, program string, args []string) (probe.Result, error) {
		ctx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		return run(ctx, program, args)
	}
}

func VersionOutput(path string, args []string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := process.CommandContext(ctx, path, args...)
	cmd.Env = process.Environ()
	cmd.WaitDelay = time.Second
	out, err := cmd.CombinedOutput()
	return string(out), err
}

var powerShellQuotes = strings.NewReplacer(
	"'", "''",
	"\u2018", "\u2018\u2018",
	"\u2019", "\u2019\u2019",
	"\u201a", "\u201a\u201a",
	"\u201b", "\u201b\u201b",
)

func PowerShellQuote(value string) string {
	return "'" + powerShellQuotes.Replace(value) + "'"
}

var forwardedEnv = []string{"KANBAN_DIR", "KANDER_CONFIG", "KANDER_LANG", "KANDER_CLIENT_HOME"}

func ForwardedEnv() []string { return slices.Clone(forwardedEnv) }

func powerShellEnv(getenv func(string) string) string {
	var statements strings.Builder
	for _, name := range forwardedEnv {
		value := "$null"
		if current := getenv(name); current != "" {
			value = PowerShellQuote(current)
		}
		statements.WriteString("$env:" + name + "=" + value + "; ")
	}
	return statements.String()
}
