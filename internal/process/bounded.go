package process

import (
	"bytes"
	"context"
	"errors"
	"os/exec"
	"slices"
	"strings"
	"time"
)

const DefaultBoundedWaitDelay = 2 * time.Second

var (
	ErrBoundedOutputLimit = errors.New("command output limit exceeded")
	ErrBoundedTimeout     = errors.New("command deadline exceeded")
)

type BoundedCommand struct {
	Dir         string
	Name        string
	Args        []string
	Env         []string
	Stdin       []byte
	StdoutLimit int64
	StderrLimit int64
	Timeout     time.Duration
	WaitDelay   time.Duration
}

type BoundedResult struct {
	Stdout         []byte
	Stderr         []byte
	ExitCode       int
	StdoutOverflow bool
	StderrOverflow bool
	TimedOut       bool
	ExitErr        error
}

type limitedBuffer struct {
	limit      int64
	buf        bytes.Buffer
	overflowed bool
	cancel     context.CancelFunc
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if b.limit <= 0 {
		return b.buf.Write(p)
	}
	remaining := b.limit - int64(b.buf.Len())
	if remaining <= 0 {
		b.overflowed = true
		b.cancel()
		return 0, ErrBoundedOutputLimit
	}
	if int64(len(p)) > remaining {
		written, err := b.buf.Write(p[:remaining])
		if err != nil {
			return written, err
		}
		b.overflowed = true
		b.cancel()
		return written, ErrBoundedOutputLimit
	}
	return b.buf.Write(p)
}

func (b *limitedBuffer) Bytes() []byte { return b.buf.Bytes() }

func RunBounded(ctx context.Context, spec BoundedCommand) (BoundedResult, error) {
	var (
		cmdCtx context.Context
		cancel context.CancelFunc
	)
	if spec.Timeout > 0 {
		cmdCtx, cancel = context.WithTimeout(ctx, spec.Timeout)
	} else {
		cmdCtx, cancel = context.WithCancel(ctx)
	}
	defer cancel()

	waitDelay := spec.WaitDelay
	if waitDelay <= 0 {
		waitDelay = DefaultBoundedWaitDelay
	}

	cmd := CommandContext(cmdCtx, spec.Name, spec.Args...)
	cmd.Dir = spec.Dir
	if spec.Env != nil {
		cmd.Env = spec.Env
	}
	cmd.WaitDelay = waitDelay
	if len(spec.Stdin) > 0 {
		cmd.Stdin = bytes.NewReader(spec.Stdin)
	}
	stdout := &limitedBuffer{limit: spec.StdoutLimit, cancel: cancel}
	stderr := &limitedBuffer{limit: spec.StderrLimit, cancel: cancel}
	cmd.Stdout = stdout
	cmd.Stderr = stderr

	runErr := cmd.Run()
	res := BoundedResult{
		Stdout:         stdout.Bytes(),
		Stderr:         stderr.Bytes(),
		StdoutOverflow: stdout.overflowed,
		StderrOverflow: stderr.overflowed,
	}
	if stdout.overflowed || stderr.overflowed {
		return res, ErrBoundedOutputLimit
	}
	if errors.Is(cmdCtx.Err(), context.DeadlineExceeded) {
		res.TimedOut = true
		return res, ErrBoundedTimeout
	}
	if runErr == nil {
		return res, nil
	}
	var exitErr *exec.ExitError
	if errors.As(runErr, &exitErr) {
		res.ExitCode = exitErr.ExitCode()
		res.ExitErr = runErr
		return res, nil
	}
	return res, runErr
}

type envDefault struct {
	key   string
	entry string
}

var nonInteractiveGitDefaults = []envDefault{
	{"GIT_TERMINAL_PROMPT", "GIT_TERMINAL_PROMPT=0"},
	{"GCM_INTERACTIVE", "GCM_INTERACTIVE=never"},
	{"GCM_GUI_PROMPT", "GCM_GUI_PROMPT=false"},
	{"GIT_ASKPASS", "GIT_ASKPASS="},
	{"SSH_ASKPASS", "SSH_ASKPASS="},
	{"SSH_ASKPASS_REQUIRE", "SSH_ASKPASS_REQUIRE=never"},
}

var gitDeterministicDefaults = slices.Concat(nonInteractiveGitDefaults, []envDefault{
	{"GIT_OPTIONAL_LOCKS", "GIT_OPTIONAL_LOCKS=0"},
	{"GIT_NO_LAZY_FETCH", "GIT_NO_LAZY_FETCH=1"},
	{"LC_ALL", "LC_ALL=C"},
	{"LANG", "LANG=C"},
})

func mergeGitEnv(base []string, defaults []envDefault, stripOnly []string, extra []string) []string {
	strip := make(map[string]bool, len(defaults)+len(stripOnly)+len(extra))
	for _, item := range defaults {
		strip[item.key] = true
	}
	for _, key := range stripOnly {
		strip[key] = true
	}
	extraKeys := make(map[string]bool, len(extra))
	for _, kv := range extra {
		key, _, _ := strings.Cut(kv, "=")
		upper := strings.ToUpper(key)
		strip[upper] = true
		extraKeys[upper] = true
	}
	env := make([]string, 0, len(base)+len(defaults)+len(extra))
	for _, kv := range base {
		key, _, _ := strings.Cut(kv, "=")
		if strip[strings.ToUpper(key)] {
			continue
		}
		env = append(env, kv)
	}
	for _, item := range defaults {
		if !extraKeys[item.key] {
			env = append(env, item.entry)
		}
	}
	return append(env, extra...)
}

func NonInteractiveGitEnv(base []string, extra ...string) []string {
	return mergeGitEnv(base, nonInteractiveGitDefaults, nil, extra)
}

func GitDeterministicEnv(base []string, extra ...string) []string {
	return mergeGitEnv(base, gitDeterministicDefaults, []string{"LC_MESSAGES", "LANGUAGE"}, extra)
}
