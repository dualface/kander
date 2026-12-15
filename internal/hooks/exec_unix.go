//go:build unix

package hooks

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os/exec"
	"syscall"
	"time"

	"github.com/dualface/kander/v2/internal/process"
)

const (
	unixTermGrace = 200 * time.Millisecond
	unixWaitGrace = 5 * time.Second
)

// runProcessGroup launches inv in its own POSIX session/process group so
// timeout or cancellation terminates both the child and any grandchild
// processes cleanly via SIGTERM -> bounded grace -> SIGKILL.
func runProcessGroup(ctx context.Context, inv process.ProcessInvocation, cwd string, stdinData []byte, output io.Writer) (err error, timedOut bool) {
	if err := ctx.Err(); err != nil {
		return err, errors.Is(err, context.DeadlineExceeded)
	}
	cmd := exec.Command(inv.Argv[0], inv.Argv[1:]...)
	cmd.Dir = cwd
	cmd.Env = flattenExecEnv(inv.Env)
	cmd.Stdin = bytes.NewReader(stdinData)
	cmd.Stdout = output
	cmd.Stderr = output
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}

	if err := cmd.Start(); err != nil {
		return err, false
	}

	waitDone := make(chan error, 1)
	go func() {
		waitDone <- cmd.Wait()
	}()

	select {
	case waitErr := <-waitDone:
		return waitErr, false
	case <-ctx.Done():
		ctxErr := ctx.Err()
		pid := cmd.Process.Pid
		_ = syscall.Kill(-pid, syscall.SIGTERM)
		select {
		case <-waitDone:
		case <-time.After(unixTermGrace):
			_ = syscall.Kill(-pid, syscall.SIGKILL)
			select {
			case <-waitDone:
			case <-time.After(unixWaitGrace):
			}
		}
		// Ensure no descendant survived in the process group after the leader exited.
		_ = syscall.Kill(-pid, syscall.SIGKILL)
		return ctxErr, errors.Is(ctxErr, context.DeadlineExceeded)
	}
}
