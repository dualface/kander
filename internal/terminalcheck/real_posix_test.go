//go:build !windows

package terminalcheck

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/terminal/builtin"
)

func TestEmbeddedTmuxConformance(t *testing.T) {
	t.Run("native shell", func(t *testing.T) { embeddedTmuxConformance(t, "") })
	t.Run("sh trampoline", func(t *testing.T) {
		bash, err := exec.LookPath("bash")
		if err != nil {
			t.Skip("bash is not installed for the sh trampoline regression")
		}
		embeddedTmuxConformance(t, bash)
	})
}

func embeddedTmuxConformance(t *testing.T, shellTarget string) {
	tmux := findTestTmux(t)
	root := t.TempDir()
	socket := filepath.Join(root, "socket")
	t.Setenv("HOME", root)
	t.Setenv("XDG_CONFIG_HOME", root)
	t.Setenv("SHELL", "/bin/sh")
	t.Setenv("TMUX", "")
	t.Setenv("TMUX_PANE", "")
	t.Setenv(config.EnvLang, "en")
	t.Setenv(config.EnvLangCLI, "1")
	config.ApplyLanguageArgument([]string{"kander", "--lang", "en"})
	command := func(args ...string) string {
		t.Helper()
		return isolatedTmuxCommand(t, tmux, socket, args...)
	}
	pane, server := startIsolatedTmux(t, tmux, socket, os.Getpid(), watchdogLifetime(t))
	// Emulate platforms where sh execs another executable image. The terminal
	// must report bash, while the checker still launches a path named sh.
	if shellTarget != "" {
		if err := os.WriteFile(filepath.Join(root, "sh"), []byte("#!/bin/sh\nexec "+quote(shellTarget)+" \"$@\"\n"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	// Every Backend invocation, including Prepare, uses this private socket.
	wrapper := filepath.Join(root, "tmux")
	if err := os.WriteFile(wrapper, []byte("#!/bin/sh\nexec "+quote(tmux)+" -S "+quote(socket)+" \"$@\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", root+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("TMUX", fmt.Sprintf("%s,%d,0", socket, server))
	t.Setenv("TMUX_PANE", pane)
	attached := attachIsolatedClient(t, tmux, socket)
	if attached {
		deadline := time.Now().Add(5 * time.Second)
		for command("list-clients", "-F", "#{client_tty}") == "" {
			if time.Now().After(deadline) {
				t.Fatal("PTY client did not attach")
			}
			time.Sleep(30 * time.Millisecond)
		}
	}
	backend, err := builtin.DefinitionBackend("tmux", "tmux", os.Getenv)
	if err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	err = Check(backend, Options{}, &output)
	t.Log("embedded tmux definition:\n" + output.String())
	if err != nil {
		t.Error(err)
	}
	if shellTarget != "" && !strings.Contains(output.String(), ":bash") {
		t.Fatalf("missing actual bash process marker\n%s", output.String())
	}
	want := "skip Focus"
	if attached {
		want = "pass Focus"
	}
	if !strings.Contains(output.String(), want) {
		t.Fatalf("expected %s", want)
	}
	// The permanent seed pane must survive the check's container cleanup.
	if got := command("list-panes", "-a", "-F", "#{pane_id}"); got != pane {
		t.Fatalf("unexpected surviving panes: %q", got)
	}
	if attached {
		for _, client := range strings.Fields(command("list-clients", "-F", "#{client_tty}")) {
			command("detach-client", "-t", client)
		}
		deadline := time.Now().Add(5 * time.Second)
		for command("list-clients", "-F", "#{client_tty}") != "" {
			if time.Now().After(deadline) {
				t.Fatal("client did not detach")
			}
			time.Sleep(30 * time.Millisecond)
		}
	}
	output.Reset()
	if err := Check(backend, Options{}, &output); err != nil {
		t.Errorf("no-client run: %v\n%s", err, output.String())
	}
	if !strings.Contains(output.String(), "skip Focus") || !strings.Contains(output.String(), "no attached terminal client") {
		t.Fatalf("no-client skip missing\n%s", output.String())
	}
	t.Log("tmux no-client check:\n" + output.String())
}

func findTestTmux(t *testing.T) string {
	t.Helper()
	path, err := exec.LookPath("tmux")
	if err != nil {
		t.Skip("tmux is not installed")
	}
	path, err = filepath.Abs(path)
	if err != nil {
		t.Fatal(err)
	}
	return path
}

func isolatedTmuxCommand(t *testing.T, tmux, socket string, args ...string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, tmux, append([]string{"-S", socket}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("isolated tmux %q: %v %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func startIsolatedTmux(t *testing.T, tmux, socket string, watch int, lifetime time.Duration) (string, int) {
	t.Helper()
	var server int
	t.Cleanup(func() {
		stopIsolatedTmux(t, tmux, socket, server)
	})

	// The tmux server daemonizes, and cleanup never runs if a signal or the test
	// timeout ends the test process. The seed pane's watchdog stops it then.
	out := isolatedTmuxCommand(t, tmux, socket, "-f", "/dev/null", "new-session", "-d", "-s", "conformance",
		"-P", "-F", "#{pane_id} #{pid}", watchdogScript(tmux, socket, watch, lifetime))
	fields := strings.Fields(out)
	if len(fields) != 2 {
		t.Fatalf("isolated tmux: expected pane ID and server PID, got %q", out)
	}
	pid, err := strconv.Atoi(fields[1])
	if err != nil || pid <= 0 {
		t.Fatalf("isolated tmux: invalid server PID in %q", out)
	}
	server = pid
	if !strings.HasPrefix(fields[0], "%") {
		t.Fatalf("isolated tmux: invalid pane ID in %q", out)
	}
	return fields[0], server
}

func stopIsolatedTmux(t *testing.T, tmux, socket string, server int) {
	t.Helper()
	// The watchdog may already have stopped the server. Check the process
	// independently of the exit status of kill-server.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	_ = exec.CommandContext(ctx, tmux, "-S", socket, "kill-server").Run()
	cancel()
	if server == 0 || waitForTmuxServerExit(context.Background(), server, socket, 5*time.Second) {
		return
	}

	// Check the socket argument again before signaling a possibly reused PID.
	probe, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if !tmuxServerRunning(probe, server, socket) {
		return
	}
	err := syscall.Kill(server, syscall.SIGKILL)
	t.Errorf("isolated tmux server %d on %s survived kill-server (SIGKILL: %v)", server, socket, err)
}

func tmuxServerRunning(ctx context.Context, server int, socket string) bool {
	if syscall.Kill(server, 0) != nil {
		return false
	}
	// A narrow COLUMNS can otherwise truncate the socket argument.
	out, err := exec.CommandContext(ctx, "ps", "-o", "args=", "-p", strconv.Itoa(server), "-ww").Output()
	return err == nil && strings.Contains(string(out), socket)
}

func waitForTmuxServerExit(parent context.Context, server int, socket string, timeout time.Duration) bool {
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()
	ticker := time.Tick(75 * time.Millisecond)
	for {
		running := tmuxServerRunning(ctx, server, socket)
		if ctx.Err() != nil {
			return false
		}
		if !running {
			return true
		}
		select {
		case <-ctx.Done():
			return false
		case <-ticker:
		}
	}
}

func watchdogScript(tmux, socket string, watch int, lifetime time.Duration) string {
	seconds := max(1, (lifetime+time.Second-1)/time.Second)
	return fmt.Sprintf(`i=0; while [ "$i" -lt %d ] && kill -0 %d 2>/dev/null; do sleep 1; i=$((i+1)); done; exec %s -S %s kill-server`,
		seconds, watch, quote(tmux), quote(socket))
}

func watchdogLifetime(t *testing.T) time.Duration {
	if deadline, ok := t.Deadline(); ok {
		return time.Until(deadline) + time.Minute
	}
	return 30 * time.Minute
}

func TestTmuxWatchdog(t *testing.T) {
	tmux := findTestTmux(t)
	start := func(t *testing.T, watch int, lifetime time.Duration) (string, int) {
		t.Helper()
		socket := filepath.Join(t.TempDir(), "socket")
		t.Setenv("SHELL", "/bin/sh")
		t.Setenv("TMUX", "")
		t.Setenv("TMUX_PANE", "")
		t.Setenv("COLUMNS", "40")
		_, server := startIsolatedTmux(t, tmux, socket, watch, lifetime)
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		if !tmuxServerRunning(ctx, server, socket) {
			t.Fatalf("isolated tmux server %d on %s did not start", server, socket)
		}
		return socket, server
	}

	t.Run("parent", func(t *testing.T) {
		helper := exec.Command("sleep", "300")
		if err := helper.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if helper.ProcessState == nil {
				_ = helper.Process.Kill()
				_ = helper.Wait()
			}
		})
		socket, server := start(t, helper.Process.Pid, 5*time.Minute)
		if err := helper.Process.Kill(); err != nil {
			t.Fatal(err)
		}
		// Reap the helper because kill -0 still succeeds for a zombie.
		_ = helper.Wait()
		if !waitForTmuxServerExit(t.Context(), server, socket, 10*time.Second) {
			t.Fatalf("watchdog left tmux server %d on %s after the watched process exited", server, socket)
		}
	})

	t.Run("lifetime", func(t *testing.T) {
		const lifetime = 2 * time.Second
		started := time.Now()
		socket, server := start(t, os.Getpid(), lifetime)
		if !waitForTmuxServerExit(t.Context(), server, socket, 15*time.Second) {
			t.Fatalf("watchdog left tmux server %d on %s after its lifetime expired", server, socket)
		}
		if elapsed := time.Since(started); elapsed < lifetime {
			t.Fatalf("watchdog stopped tmux server %d on %s after %s, before its %s lifetime", server, socket, elapsed, lifetime)
		}
	})
}
