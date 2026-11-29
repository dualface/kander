//go:build !windows

package worker

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
)

// EnvMark carries the random mark the resolution script prints around the environment. The
// script reads it from the environment, so no value is ever spliced into the script.
const EnvMark = "KANDER_ENV_MARK"

// resolveScript is the fixed script the login shell runs. It prints the environment
// NUL-separated between two copies of `\0<mark>\0`, so text the startup files print is told
// apart from the environment.
const resolveScript = `printf '\0%s\0' "$KANDER_ENV_MARK"; /usr/bin/env -0; printf '\0%s\0' "$KANDER_ENV_MARK"`

// The bounds of one resolution: the output kept, the tail of the diagnostics kept, and how long
// Wait waits for the diagnostics of a descendant that left the process group.
const (
	resolveOutputLimit = 1 << 20
	resolveStderrTail  = 2 << 10
	resolveWaitDelay   = 2 * time.Second
)

// defaultResolver resolves the user environment through the login shell.
func defaultResolver() EnvironmentResolver { return loginShellResolver{}.resolve }

// loginShellResolver runs `<shell> -l -i -c <script>` once. Tests set the fields; zero values
// are the defaults.
type loginShellResolver struct {
	// shell overrides the lookup of the login shell.
	shell string
	// waitDelay overrides resolveWaitDelay.
	waitDelay time.Duration
}

func (r loginShellResolver) resolve(ctx context.Context, service []string) (Resolution, error) {
	shell := r.shell
	if shell == "" {
		var err error
		if shell, err = loginShell(ctx, service); err != nil {
			return Resolution{}, err
		}
	}
	result := Resolution{Source: envSourceLoginShell, Shell: shell}
	markBytes := make([]byte, 16)
	if _, err := rand.Read(markBytes); err != nil {
		return result, err
	}
	mark := hex.EncodeToString(markBytes)
	home, _ := lookupEnv(service, "HOME", false)
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	env := withEnv(withEnv(withEnv(service, "TERM", "dumb", false), EnvResolving, "1", false), EnvMark, mark, false)
	cmd := exec.Command(shell, "-l", "-i", "-c", resolveScript)
	cmd.Env = env
	cmd.Dir = home
	// Stdin stays nil, the null device: startup code that reads input gets end of file at once.
	// A new session has no controlling terminal, so `exec tmux` or `tmux attach` in a startup
	// file fails at once instead of taking over or hanging. It is also the process group killed
	// at the end.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	stderr := &tailBuffer{max: resolveStderrTail}
	cmd.Stderr = stderr
	cmd.WaitDelay = resolveWaitDelay
	if r.waitDelay > 0 {
		cmd.WaitDelay = r.waitDelay
	}
	stdout, writer, err := os.Pipe()
	if err != nil {
		return result, err
	}
	defer stdout.Close()
	cmd.Stdout = writer
	if err := cmd.Start(); err != nil {
		_ = writer.Close()
		return result, err
	}
	_ = writer.Close()
	read := make(chan readResult, 1)
	go func() { read <- readEnvDump(stdout, mark) }()
	var out readResult
	select {
	case out = <-read:
	case <-ctx.Done():
		out.err = ctx.Err()
	}
	// The startup files may leave descendants that keep the output open; the whole group goes,
	// and closing the read end stops the reader even for one that left the group.
	_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	_ = stdout.Close()
	_ = cmd.Wait()
	if out.err == nil && ctx.Err() == nil {
		// A read that ended with the deadline is no result, even if it found the marks.
		parsed, err := parseEnvDump(out.data, mark)
		if err == nil {
			result.Env = parsed
			return result, nil
		}
		out.err = err
	}
	if out.err == nil {
		out.err = ctx.Err()
	}
	if errors.Is(out.err, context.DeadlineExceeded) {
		out.err = fmt.Errorf("the login shell did not finish within %s", resolveTimeout)
	}
	if tail := strings.TrimSpace(stderr.String()); tail != "" {
		return result, fmt.Errorf("%w: %s", out.err, tail)
	}
	return result, out.err
}

type readResult struct {
	data []byte
	err  error
}

// readEnvDump reads the output until it holds the second mark, ends, or passes the output limit.
func readEnvDump(r io.Reader, mark string) readResult {
	delimiter := []byte("\x00" + mark + "\x00")
	var data []byte
	buf := make([]byte, 32<<10)
	for {
		n, err := r.Read(buf)
		data = append(data, buf[:n]...)
		if len(data) > resolveOutputLimit {
			return readResult{err: fmt.Errorf("the login shell printed more than %d bytes", resolveOutputLimit)}
		}
		if first := bytes.Index(data, delimiter); first >= 0 && bytes.Contains(data[first+len(delimiter):], delimiter) {
			return readResult{data: data}
		}
		if err != nil {
			// The output ended without the second mark; the parse reports what is missing.
			return readResult{data: data}
		}
	}
}

// tailBuffer keeps the last max bytes written to it.
type tailBuffer struct {
	data []byte
	max  int
}

func (b *tailBuffer) Write(p []byte) (int, error) {
	b.data = append(b.data, p...)
	if over := len(b.data) - b.max; over > 0 {
		b.data = b.data[over:]
	}
	return len(p), nil
}

func (b *tailBuffer) String() string { return string(b.data) }

// loginShell is the SHELL of the worker's environment when it names an existing absolute file,
// else the login shell of the user database.
func loginShell(ctx context.Context, service []string) (string, error) {
	if shell, _ := lookupEnv(service, "SHELL", false); usableShell(shell) {
		return shell, nil
	}
	current, err := user.Current()
	if err != nil {
		return "", fmt.Errorf("the login shell is unknown: %w", err)
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	var shell string
	if runtime.GOOS == "darwin" {
		shell = darwinUserShell(ctx, current.Username)
	} else {
		shell = passwdShell(ctx, current.Uid)
	}
	if !usableShell(shell) {
		return "", errors.New("the login shell is unknown: SHELL is not set and the user database names none")
	}
	return shell, nil
}

func usableShell(shell string) bool {
	if shell == "" || !filepath.IsAbs(shell) {
		return false
	}
	info, err := os.Stat(shell)
	return err == nil && info.Mode().IsRegular()
}

// passwdShell reads the seventh field of the user's passwd entry, through getent and else from
// /etc/passwd.
func passwdShell(ctx context.Context, uid string) string {
	if out, err := exec.CommandContext(ctx, "getent", "passwd", uid).Output(); err == nil {
		if shell := passwdField(strings.TrimSpace(string(out))); shell != "" {
			return shell
		}
	}
	data, err := os.ReadFile("/etc/passwd")
	if err != nil {
		return ""
	}
	for line := range strings.SplitSeq(string(data), "\n") {
		fields := strings.Split(line, ":")
		if len(fields) >= 7 && fields[2] == uid {
			return fields[6]
		}
	}
	return ""
}

func passwdField(line string) string {
	fields := strings.Split(line, ":")
	if len(fields) < 7 {
		return ""
	}
	return fields[6]
}

// darwinUserShell reads UserShell from the directory service.
func darwinUserShell(ctx context.Context, name string) string {
	out, err := exec.CommandContext(ctx, "/usr/bin/dscl", ".", "-read", "/Users/"+name, "UserShell").Output()
	if err != nil {
		return ""
	}
	_, shell, _ := strings.Cut(strings.TrimSpace(string(out)), "UserShell:")
	return strings.TrimSpace(shell)
}
