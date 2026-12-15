package terminal

import (
	"context"
	"fmt"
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

func ProbeInputRunner(ctx context.Context, program string, args []string, input string) (probe.Result, error) {
	return probe.CaptureInputEnv(ctx, program, args, process.Environ(), input, 4<<20)
}

func ProbeEnvRunner(ctx context.Context, program string, args []string, unset []string) (probe.Result, error) {
	return probe.CaptureWithEnv(ctx, program, args, withoutEnv(process.Environ(), unset, runtime.GOOS == "windows"))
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
	deadline, bounded := ctx.Deadline()
	if bounded && time.Until(deadline) <= 0 {
		return probe.Result{}, fmt.Errorf("%s: %w", program, context.DeadlineExceeded)
	}
	cmd := exec.Command(program, args...)
	cmd.Env = process.Environ()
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
	return func(ctx context.Context, program string, args []string) (probe.Result, error) {
		ctx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		return SpawnRunner(ctx, program, args)
	}
}

func VersionOutput(path string, args []string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, args...)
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
