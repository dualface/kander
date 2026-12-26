package ghcli

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/issue"
	"github.com/dualface/kander/v2/internal/process"
)

const (
	DefaultTimeout     = 30 * time.Second
	DefaultStdoutLimit = 1 << 20
	DefaultStderrLimit = 64 << 10
	probeWaitDelay     = 2 * time.Second
)

type CommandRunner interface {
	Run(ctx context.Context, directory string, argv []string, stdoutLimit int64) (stdout []byte, stderr []byte, err error)
}

type ExecRunner struct {
	Program     string
	MissingKind issue.ErrorKind
	Timeout     time.Duration
	StdoutLimit int64
	StderrLimit int64
}

func (r *ExecRunner) Run(ctx context.Context, directory string, argv []string, stdoutLimit int64) ([]byte, []byte, error) {
	program := strings.TrimSpace(r.Program)
	if program == "" {
		program = "gh"
	}
	missing := r.MissingKind
	if missing == "" {
		missing = issue.ErrorCLIUnavailable
	}
	path, err := resolveProgram(program)
	if err != nil {
		if errors.Is(err, errBatchWrapper) {
			return nil, nil, issue.WrapError(err, issue.ErrorCLIUnsupported, program, issue.Sanitize(err.Error()))
		}
		return nil, nil, issue.WrapError(err, missing, program, issue.Sanitize(err.Error()))
	}
	dir, err := validatedDirectory(directory)
	if err != nil {
		return nil, nil, err
	}
	if len(argv) == 0 {
		return nil, nil, issue.NewError(issue.ErrorCommandFailed, program, "empty argument list")
	}
	return runCommand(ctx, r, path, dir, argv, stdoutLimit)
}

func runCommand(ctx context.Context, runner *ExecRunner, path, dir string, argv []string, stdoutLimit int64) ([]byte, []byte, error) {
	limit := stdoutLimit
	if limit <= 0 {
		limit = runner.StdoutLimit
	}
	if limit <= 0 {
		limit = DefaultStdoutLimit
	}
	stderrLimit := runner.StderrLimit
	if stderrLimit <= 0 {
		stderrLimit = DefaultStderrLimit
	}
	timeout := runner.Timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	res, err := process.RunBounded(ctx, process.BoundedCommand{
		Dir:         dir,
		Name:        path,
		Args:        argv,
		Env:         os.Environ(),
		StdoutLimit: limit,
		StderrLimit: stderrLimit,
		Timeout:     timeout,
		WaitDelay:   probeWaitDelay,
	})
	if errors.Is(err, process.ErrBoundedOutputLimit) {
		return res.Stdout, res.Stderr, issue.NewError(issue.ErrorOutputLimit, path, "output limit exceeded")
	}
	if errors.Is(err, process.ErrBoundedTimeout) {
		return res.Stdout, res.Stderr, issue.WrapError(context.DeadlineExceeded, issue.ErrorTimeout, path, "deadline exceeded")
	}
	runErr := err
	if runErr == nil {
		runErr = res.ExitErr
	}
	if runErr != nil {
		detail := issue.Sanitize(string(res.Stderr))
		if detail == "" {
			detail = issue.Sanitize(runErr.Error())
		}
		return res.Stdout, res.Stderr, issue.WrapError(runErr, issue.ErrorCommandFailed, path, detail)
	}
	return res.Stdout, res.Stderr, nil
}

var errBatchWrapper = errors.New("batch wrapper executables are not supported")

func resolveProgram(name string) (string, error) {
	path, err := exec.LookPath(name)
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(path) {
		absolute, err := filepath.Abs(path)
		if err != nil {
			return "", err
		}
		path = absolute
	}
	if runtime.GOOS == "windows" {
		switch strings.ToLower(filepath.Ext(path)) {
		case ".cmd", ".bat":
			return "", errBatchWrapper
		}
	}
	return path, nil
}

func validatedDirectory(directory string) (string, error) {
	if strings.TrimSpace(directory) == "" {
		return "", issue.NewError(issue.ErrorInvalidDirectory, "directory", "empty")
	}
	absolute, err := filepath.Abs(directory)
	if err != nil {
		return "", issue.WrapError(err, issue.ErrorInvalidDirectory, "directory", issue.Sanitize(err.Error()))
	}
	resolved, err := filepath.EvalSymlinks(absolute)
	if err != nil {
		return "", issue.WrapError(err, issue.ErrorInvalidDirectory, "directory", issue.Sanitize(err.Error()))
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return "", issue.WrapError(err, issue.ErrorInvalidDirectory, "directory", issue.Sanitize(err.Error()))
	}
	if !info.IsDir() {
		return "", issue.NewError(issue.ErrorInvalidDirectory, "directory", issue.Sanitize(resolved))
	}
	if fs.IsReparsePoint(resolved) {
		return "", issue.NewError(issue.ErrorInvalidDirectory, "directory", issue.Sanitize(resolved))
	}
	return resolved, nil
}
