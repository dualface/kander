package probe

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/dualface/kander/v2/internal/process"
)

type Result struct {
	Code     int
	Stdout   string
	Stderr   string
	Overflow bool
}

const DefaultCommandTimeout = 10 * time.Second

func WithDefaultTimeout(ctx context.Context) (context.Context, context.CancelFunc) {
	if _, ok := ctx.Deadline(); ok {
		return context.WithCancel(ctx)
	}
	return context.WithTimeout(ctx, DefaultCommandTimeout)
}

func TimeoutContext(timeout time.Duration) (context.Context, context.CancelFunc) {
	if timeout <= 0 {
		timeout = DefaultCommandTimeout
	}
	return context.WithTimeout(context.Background(), timeout)
}

func CaptureContext(ctx context.Context, program string, args []string) (Result, error) {
	return CaptureContextEnv(ctx, program, args, nil)
}

func CaptureContextEnv(ctx context.Context, program string, args, env []string) (Result, error) {
	ctx, cancel := WithDefaultTimeout(ctx)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	res, err := captureWithEnv(ctx, program, args, env)
	if contextErr := ctx.Err(); contextErr != nil && !errors.Is(err, contextErr) {
		return res, errors.Join(contextErr, err)
	}
	return res, err
}

func CaptureInput(ctx context.Context, program string, args []string, input string, limit int64) (Result, error) {
	return CaptureInputEnv(ctx, program, args, nil, input, limit)
}

func CaptureInputEnv(ctx context.Context, program string, args, env []string, input string, limit int64) (Result, error) {
	ctx, cancel := WithDefaultTimeout(ctx)
	defer cancel()
	return captureWithInput(ctx, program, args, env, "", limit, strings.NewReader(input))
}

func CaptureWithEnv(ctx context.Context, program string, args, env []string) (Result, error) {
	ctx, cancel := WithDefaultTimeout(ctx)
	defer cancel()
	return captureWithEnvDir(ctx, program, args, env, "")
}

func CaptureWithEnvDir(ctx context.Context, program string, args, env []string, dir string) (Result, error) {
	ctx, cancel := WithDefaultTimeout(ctx)
	defer cancel()
	return captureWithEnvDir(ctx, program, args, env, dir)
}

func CaptureWithEnvDirLimit(ctx context.Context, program string, args, env []string, dir string, limit int64) (Result, error) {
	ctx, cancel := WithDefaultTimeout(ctx)
	defer cancel()
	return captureWithEnvDirBound(ctx, program, args, env, dir, limit)
}

func captureWithEnv(ctx context.Context, program string, args, env []string) (Result, error) {
	return captureWithEnvDir(ctx, program, args, env, "")
}

type boundedBuffer struct {
	buf       bytes.Buffer
	max       int64
	truncated bool
}

func (b *boundedBuffer) Write(p []byte) (int, error) {
	if b.max <= 0 {
		_, err := b.buf.Write(p)
		return len(p), err
	}
	room := b.max - int64(b.buf.Len())
	if room < int64(len(p)) {
		b.truncated = true
		if room <= 0 {
			return len(p), nil
		}
		_, _ = b.buf.Write(p[:room])
		return len(p), nil
	}
	_, err := b.buf.Write(p)
	return len(p), err
}

func captureWithEnvDir(ctx context.Context, program string, args, env []string, dir string) (res Result, runErr error) {
	return captureWithEnvDirBound(ctx, program, args, env, dir, 0)
}

func captureWithEnvDirBound(ctx context.Context, program string, args, env []string, dir string, limit int64) (res Result, runErr error) {
	return captureWithInput(ctx, program, args, env, dir, limit, nil)
}

func captureWithInput(ctx context.Context, program string, args, env []string, dir string, limit int64, input io.Reader) (res Result, runErr error) {
	if err := ctx.Err(); err != nil {
		return res, err
	}
	cmd := process.Command(program, args...)
	cmd.Env = env
	cmd.Dir = dir
	cmd.Stdin = input
	tree, err := newProcessTree(cmd)
	if err != nil {
		return res, err
	}
	defer func() { runErr = errors.Join(runErr, tree.close()) }()
	stdout, stdoutWriter, err := os.Pipe()
	if err != nil {
		return res, err
	}
	defer stdout.Close()
	defer stdoutWriter.Close()
	stderr, stderrWriter, err := os.Pipe()
	if err != nil {
		return res, err
	}
	defer stderr.Close()
	defer stderrWriter.Close()
	cmd.Stdout, cmd.Stderr = stdoutWriter, stderrWriter
	if err := ctx.Err(); err != nil {
		return res, err
	}
	if err := tree.start(ctx); err != nil {
		if cmd.Process != nil {
			err = errors.Join(err, tree.kill())
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
		return res, err
	}
	_ = stdoutWriter.Close()
	_ = stderrWriter.Close()
	var out, diagnostic boundedBuffer
	if limit > 0 {
		out.max, diagnostic.max = limit, limit
	}
	reads := make(chan error, 2)
	go func() { _, err := io.Copy(&out, stdout); reads <- err }()
	go func() { _, err := io.Copy(&diagnostic, stderr); reads <- err }()
	var killOnce sync.Once
	var killErr error
	kill := func() { killOnce.Do(func() { killErr = tree.kill() }) }
	canceled := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		defer close(canceled)
		_ = stdout.Close()
		_ = stderr.Close()
		kill()
	})
	waitErr := cmd.Wait()
	kill()
	readErr := errors.Join(<-reads, <-reads)
	if !stop() {
		<-canceled
	}
	res.Stdout, res.Stderr = out.buf.String(), diagnostic.buf.String()
	res.Overflow = out.truncated || diagnostic.truncated
	if err := ctx.Err(); err != nil {
		return res, errors.Join(err, killErr)
	}
	if killErr != nil || readErr != nil {
		return res, errors.Join(killErr, readErr, waitErr)
	}
	if waitErr != nil {
		var exitErr *exec.ExitError
		if errors.As(waitErr, &exitErr) {
			res.Code = exitErr.ExitCode()
			return res, nil
		}
		return res, waitErr
	}
	return res, nil
}
