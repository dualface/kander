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
)

// Result is the exit code and output of one external program run.
type Result struct {
	Code   int
	Stdout string
	Stderr string
	// Overflow marks output truncated by a caller byte limit; the process still
	// ran to completion because the drain continues after the cap.
	Overflow bool
}

// DefaultCommandTimeout bounds probes without a caller-owned deadline.
const DefaultCommandTimeout = 10 * time.Second

// WithDefaultTimeout preserves a caller deadline, or supplies the default budget.
// The caller must cancel the returned context when its entire operation ends.
func WithDefaultTimeout(ctx context.Context) (context.Context, context.CancelFunc) {
	if _, ok := ctx.Deadline(); ok {
		return context.WithCancel(ctx)
	}
	return context.WithTimeout(ctx, DefaultCommandTimeout)
}

// TimeoutContext bounds a probe by timeout, or by the default budget when the
// timeout is not positive.
func TimeoutContext(timeout time.Duration) (context.Context, context.CancelFunc) {
	if timeout <= 0 {
		timeout = DefaultCommandTimeout
	}
	return context.WithTimeout(context.Background(), timeout)
}

// CaptureContext runs an external program within the caller deadline, or the
// default budget, and joins an expired deadline into the result error.
func CaptureContext(ctx context.Context, program string, args []string) (Result, error) {
	return CaptureContextEnv(ctx, program, args, nil)
}

// CaptureContextEnv is CaptureContext with an explicit environment; a nil environment inherits.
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

// CaptureInput sends finite input and closes stdin, bounding the command and
// both output streams while retaining the usual process-tree ownership.
func CaptureInput(ctx context.Context, program string, args []string, input string, limit int64) (Result, error) {
	return CaptureInputEnv(ctx, program, args, nil, input, limit)
}

// CaptureInputEnv is CaptureInput with an explicit environment; a nil environment inherits.
func CaptureInputEnv(ctx context.Context, program string, args, env []string, input string, limit int64) (Result, error) {
	ctx, cancel := WithDefaultTimeout(ctx)
	defer cancel()
	return captureWithInput(ctx, program, args, env, "", limit, strings.NewReader(input))
}

// CaptureWithEnv runs an argv command with explicit environment and the same
// deadline and process-tree ownership as probes. A nil environment inherits.
func CaptureWithEnv(ctx context.Context, program string, args, env []string) (Result, error) {
	ctx, cancel := WithDefaultTimeout(ctx)
	defer cancel()
	return captureWithEnvDir(ctx, program, args, env, "")
}

// CaptureWithEnvDir is CaptureWithEnv with an explicit working directory.
func CaptureWithEnvDir(ctx context.Context, program string, args, env []string, dir string) (Result, error) {
	ctx, cancel := WithDefaultTimeout(ctx)
	defer cancel()
	return captureWithEnvDir(ctx, program, args, env, dir)
}

// CaptureWithEnvDirLimit is CaptureWithEnvDir with a byte cap on captured
// stdout and stderr. Output beyond the cap is drained but dropped and marks
// Result.Overflow instead of failing the run.
func CaptureWithEnvDirLimit(ctx context.Context, program string, args, env []string, dir string, limit int64) (Result, error) {
	ctx, cancel := WithDefaultTimeout(ctx)
	defer cancel()
	return captureWithEnvDirBound(ctx, program, args, env, dir, limit)
}

func captureWithEnv(ctx context.Context, program string, args, env []string) (Result, error) {
	return captureWithEnvDir(ctx, program, args, env, "")
}

// boundedBuffer drains all writes but retains at most max bytes, flagging the
// overflow so the caller can reject untrusted oversized output.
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
	cmd := exec.Command(program, args...)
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
			// Assignment/resume can fail before the Windows job owns the process.
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
		return res, err
	}
	// Only the child owns the write ends. Own the read ends so cancellation can
	// unblock even an escaped descendant retaining an inherited output handle.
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
		// Close first: pipe readers do not depend on process termination completing.
		_ = stdout.Close()
		_ = stderr.Close()
		kill()
	})
	// Wait reaps the direct child; it owns no output-copy goroutines because its
	// streams are *os.File. OS process creation/reaping itself is not interruptible.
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
