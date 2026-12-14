package launch

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/config"
)

// lateDiscoveryFailure makes the session discovery of a launch fail. during runs
// inside the launch, after the agent started and before discovery gives up.
func lateDiscoveryFailure(t *testing.T, during func()) {
	t.Helper()
	expired := false
	stubDiscovery(t, func(call int) []string {
		if call == 2 {
			during()
			expired = true
		}
		return []string{"existing"}
	})
	previous := nowFn
	nowFn = func() time.Time {
		if expired {
			return previous().Add(time.Hour)
		}
		return previous()
	}
	t.Cleanup(func() { nowFn = previous })
}

func skipOnWindows(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("tmux fakes are POSIX")
	}
}

func containerClosed(root string) bool {
	_, err := os.Stat(filepath.Join(root, "tmux.log.kill"))
	return err == nil
}

func requireUnresolved(t *testing.T, err error) *UnresolvedError {
	t.Helper()
	var unresolved *UnresolvedError
	if !errors.As(err, &unresolved) {
		t.Fatalf("err=%v", err)
	}
	return unresolved
}

func foregroundAgent(t *testing.T, bin string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(bin, "devin"), []byte("#!/bin/sh\nexec sleep 30\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	stdinIsTTY, stdoutIsTTY, stderrIsTTY = func() bool { return true }, func() bool { return true }, func() bool { return true }
	t.Cleanup(func() {
		stdinIsTTY = func() bool { return fileIsTTY(os.Stdin) }
		stdoutIsTTY = func() bool { return fileIsTTY(os.Stdout) }
		stderrIsTTY = func() bool { return fileIsTTY(os.Stderr) }
	})
}

// An unmarked pane leaves only takeover (after stopping the old executor by hand)
// in exitLaunch's output and exits with exitUnresolved.
func TestUnresolvedOutputAndExitStatus(t *testing.T) {
	setupBoard(t)
	task := "20261214-late-output-task"
	err := &UnresolvedError{
		TaskID:   task,
		Window:   "tmux:@9",
		Reason:   "session discovery timed out",
		Command:  commandName,
		Unmarked: true,
	}
	code := 0
	out, _, _ := capture(t, func() error { code = exitLaunch(err); return nil })
	if code != exitUnresolved || code == 1 {
		t.Fatalf("code=%d", code)
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if !strings.HasPrefix(lines[0], "started-unresolved: "+task+" window=tmux:") || !strings.Contains(lines[0], " reason=") {
		t.Fatalf("out=%q", out)
	}
	steps := 0
	for _, line := range lines {
		if strings.Contains(line, "resume "+task) {
			steps++
			if !strings.Contains(line, "--decision <reference>") || strings.Contains(line, "--adopt") {
				t.Fatalf("next step: %q", line)
			}
		}
	}
	window := strings.TrimPrefix(strings.Fields(lines[0])[2], "window=")
	if steps != 1 || !strings.Contains(out, config.Text("launch.unmarked_executor_stop_first", window)) {
		t.Fatalf("out=%q", out)
	}
	code = 0
	_, _, _ = capture(t, func() error { code = exitLaunch(errors.New("plain")); return nil })
	if code != 1 {
		t.Fatalf("plain failure code=%d", code)
	}
}

func TestResumeRefusesMixedAdoptOptions(t *testing.T) {
	setupBoard(t)
	for _, args := range [][]string{
		{"--adopt", "task"},
		{"--adopt", "--decision", "user", "--agent", "claude", "task"},
		{"--adopt", "--decision", "user", "--message", "go", "task"},
		{"--adopt", "--decision", "user", "--launcher", "tmux", "task"},
		{"--adopt", "--decision", "user", "--timeout", "90", "task"},
		{"--adopt", "--decision", "user", "--kind", "sync", "task"},
	} {
		code := 0
		_, _, _ = capture(t, func() error { code = RunResumeRemote(args); return nil })
		if code != 2 {
			t.Errorf("%v: code=%d", args, code)
		}
	}
}
