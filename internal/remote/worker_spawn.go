package remote

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/install"
	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/svcinstall"
	"github.com/dualface/kander/v2/internal/version"
)

// WorkerLockName is the lock one worker per client home holds while it runs.
const WorkerLockName = "worker.lock"

// WorkerHeld reports whether a worker holds the lock of home.
func WorkerHeld(home string) (bool, error) {
	file, err := fs.OpenLockFile(home, filepath.Join(home, WorkerLockName))
	if err != nil {
		return false, err
	}
	defer file.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	lock, err := fs.LockExclusiveContext(ctx, file)
	if err != nil {
		return true, nil
	}
	return false, lock.Unlock()
}

// WorkerProcess is a worker process this process started. A goroutine reaps
// it, so Exited answers without leaving a zombie behind.
type WorkerProcess struct {
	pid  int
	done chan struct{}
}

// PID is the operating system process ID of the worker.
func (p *WorkerProcess) PID() int { return p.pid }

// Exited reports whether the worker process has ended.
func (p *WorkerProcess) Exited() bool {
	select {
	case <-p.done:
		return true
	default:
		return false
	}
}

// WorkerArguments is the command line, after the executable, that starts the worker.
func WorkerArguments() []string { return []string{"worker"} }

// workerCommand builds the worker command line. The worker is long-lived and
// independent of whoever starts it, so it runs in its client home, not in the
// starter's directory (which an agent worktree removal would need), and
// without the execution variables of the starting agent.
func workerCommand(home, executable string) *exec.Cmd {
	cmd := exec.Command(executable, WorkerArguments()...)
	cmd.Env = process.DaemonEnvironment(EnvClientHome + "=" + home)
	cmd.Dir = home
	return cmd
}

// StartWorker starts `<executable> worker` detached for home. The worker is
// independent of this process; a second worker exits on the lock. extraEnv
// ("NAME=value") is added to its environment: the handover of a managed worker
// on Windows passes KANDER_MANAGED=1 to its successor this way.
func StartWorker(home, executable string, extraEnv ...string) (*WorkerProcess, error) {
	log, err := fs.OpenAppendFile(home, filepath.Join(home, "worker.log"))
	if err != nil {
		return nil, err
	}
	defer log.Close()
	cmd := workerCommand(home, executable)
	cmd.Env = append(cmd.Env, extraEnv...)
	cmd.Stdout, cmd.Stderr = log.File, log.File
	process.Detach(cmd)
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	p := &WorkerProcess{pid: cmd.Process.Pid, done: make(chan struct{})}
	go func() {
		_ = cmd.Wait()
		close(p.done)
	}()
	return p, nil
}

// detachedWorkerExecutable is the kander a detached worker runs, as a worker
// service would: the Homebrew link when this host has a Homebrew kander, then the
// package executable of a WinGet kander, otherwise the running binary.
func detachedWorkerExecutable() (string, error) {
	if brew, ok := install.FindBrewKander(); ok {
		return brew.Link, nil
	}
	if winget, ok := install.FindWingetKander(); ok {
		return winget.Exe, nil
	}
	return os.Executable()
}

// startWorkerFor starts the worker of home, which no process runs: through the
// worker service when one is installed for home, otherwise detached with start.
func startWorkerFor(home string, start func(home, executable string) error) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if _, ok, err := svcinstall.ManagedForHome(ctx, svcinstall.KindWorker, home); err != nil {
		return err
	} else if ok {
		return svcinstall.Start(ctx, svcinstall.KindWorker)
	}
	executable, err := detachedWorkerExecutable()
	if err != nil {
		return err
	}
	return start(home, executable)
}

// EnsureWorker starts the background worker of home unless one runs. The
// worker is a detached `kander worker` process, independent of the TUI and
// of the command that started it, or the worker service when one is
// installed for home; a second worker exits on the lock.
// In a test binary without an injected worker starter it starts no detached
// process (see workerStartAllowed).
func EnsureWorker(home string) error {
	_, err := EnsureWorkerChecked(home)
	return err
}

// EnsureWorkerChecked is EnsureWorker that also compares a running worker with
// this binary. The notice is a localized warning or hint for the user and is
// empty when there is nothing to say: when this call started the worker (it is
// this binary), when the versions are the same, and when the worker record
// cannot be used (doctor reports that). Like EnsureWorker, it starts no
// detached process in a test binary.
func EnsureWorkerChecked(home string) (notice string, err error) {
	return ensureWorker(home, func(home, executable string) error {
		// In a test binary the executable is the test binary itself, or the
		// Homebrew kander of the host: the test binary started as a worker
		// runs every test again and keeps worker.log open, which a Windows
		// test cannot remove; a real worker would serve a temporary home.
		if !workerStartAllowed() {
			return nil
		}
		_, err := StartWorker(home, executable)
		return err
	})
}

func ensureWorker(home string, start func(home, executable string) error) (string, error) {
	held, err := WorkerHeld(home)
	if err != nil {
		return "", err
	}
	if !held {
		return "", startWorkerFor(home, start)
	}
	status := heldWorkerStatus(home)
	switch status.Finding(version.String()) {
	case WorkerFindingMismatch:
		self, _ := os.Executable()
		return status.MismatchText(version.String(), self), nil
	case WorkerFindingUnrecorded:
		return WorkerUnrecordedText(home), nil
	}
	return "", nil
}
