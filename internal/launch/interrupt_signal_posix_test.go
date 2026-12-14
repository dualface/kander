//go:build !windows

package launch

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	ossignals "os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/terminal"
	"github.com/dualface/kander/v2/internal/testassert"
)

const launchSignalChild = "KANDER_LAUNCH_SIGNAL_CHILD"

// TestLaunchSignalChild is the child process of TestLaunchSignalsEndTheStarter: it installs the
// production registration and forwarding goroutine and runs a stand-in for a launch with one
// checkpoint. It writes "ready" before the checkpoint, and in the "second" scenario "cleaning"
// in a cleanup that never ends. Without the variable it does nothing.
func TestLaunchSignalChild(t *testing.T) {
	scenario := os.Getenv(launchSignalChild)
	if scenario == "" {
		t.Skip("child of TestLaunchSignalsEndTheStarter")
	}
	li := installLaunchInterrupt()
	defer li.close()
	fmt.Println("ready")
	<-li.done
	err := li.checkpoint()
	if scenario == "second" {
		fmt.Println("cleaning")
		select {}
	}
	proveCancelled(err, "signal-task", cancelUnclaimed)
	li.finish()
	os.Exit(exitLaunch(err))
}

// launchSignalRun runs the child for scenario, sends sig when the child wrote each of the lines in
// signalAt, and returns how the child ended. One deadline bounds the whole run.
func launchSignalRun(t *testing.T, scenario string, sig syscall.Signal, signalAt ...string) (*os.ProcessState, string) {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestLaunchSignalChild$")
	cmd.Env = append(os.Environ(), launchSignalChild+"="+scenario)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.StdoutPipe()
	testassert.NoErr(t, err)
	testassert.NoErr(t, cmd.Start())
	ended := make(chan error, 1)
	go func() {
		reader := bufio.NewReader(out)
		for _, want := range signalAt {
			line, err := reader.ReadString('\n')
			if err != nil || strings.TrimSpace(line) != want {
				ended <- fmt.Errorf("line %q (%v), want %q", line, err, want)
				return
			}
			if err := syscall.Kill(cmd.Process.Pid, sig); err != nil {
				ended <- err
				return
			}
		}
		_, _ = reader.ReadString(0)
		ended <- cmd.Wait()
	}()
	select {
	case err := <-ended:
		var exit *exec.ExitError
		if err != nil && !errors.As(err, &exit) {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
			t.Fatalf("%s: %v; stderr=%s", scenario, err, stderr.String())
		}
	case <-time.After(60 * time.Second):
		_ = cmd.Process.Kill()
		<-ended
		t.Fatalf("%s: the child did not end in time; stderr=%s", scenario, stderr.String())
	}
	return cmd.ProcessState, stderr.String()
}

// A real signal reaches the starter through the production registration: the first one stops
// the launch at its checkpoint with 128 plus the signal number, and a second one during the
// cleanup ends the process by that signal.
func TestLaunchSignalsEndTheStarter(t *testing.T) {
	if ossignals.Ignored(syscall.SIGINT) {
		t.Skip("SIGINT is ignored in this environment")
	}
	resetLang(t)
	for sig, want := range map[syscall.Signal]int{syscall.SIGINT: 130, syscall.SIGTERM: 143, syscall.SIGHUP: 129} {
		state, stderr := launchSignalRun(t, "first", sig, "ready")
		testassert.Eq(t, state.ExitCode(), want, "%v: exit %d, want %d; stderr=%s", sig, state.ExitCode(), want, stderr)
	}
	state, stderr := launchSignalRun(t, "second", syscall.SIGINT, "ready", "cleaning")
	status, ok := state.Sys().(syscall.WaitStatus)
	testassert.False(t, !ok || !status.Signaled() || status.Signal() != syscall.SIGINT, "second signal: %v; stderr=%s", state, stderr)
}

// realTmux is one tmux server on a private socket. Every Kander call goes
// through wrapper, so nothing reaches a server this test did not start.
type realTmux struct {
	t       *testing.T
	binary  string
	socket  string
	wrapper string
	session string
	// before runs in the wrapper ahead of respawn-pane, after the launch
	// validated the startup directory and created the container.
	before string
}

const realTmuxSession = "kander-startup"

// startRealTmux starts the server in serverDir with the given environment.
func startRealTmux(t *testing.T, serverDir string, env ...string) *realTmux {
	t.Helper()
	binary, err := exec.LookPath("tmux")
	if err != nil {
		t.Skip("tmux is not installed; real tmux regression not run")
	}
	// A test temp directory embeds the test name, and a socket path has a limit
	// of about 100 bytes, which a long TMPDIR would pass.
	root, err := os.MkdirTemp("", "ktmux")
	testassert.NoErr(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	server := &realTmux{t: t, binary: binary, socket: filepath.Join(root, "socket"), wrapper: filepath.Join(root, "tmux"), session: realTmuxSession}
	t.Setenv("HOME", root)
	t.Setenv("SHELL", "/bin/sh")
	t.Setenv("TMUX", "")
	t.Setenv("TMUX_PANE", "")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	start := exec.CommandContext(ctx, binary, "-S", server.socket, "-f", "/dev/null", "new-session", "-d", "-s", realTmuxSession, "-n", "keep", "/bin/sh")
	start.Dir = serverDir
	start.Env = append(os.Environ(), env...)
	out, err := start.CombinedOutput()
	testassert.False(t, err != nil, "start isolated tmux: %v %s", err, out)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = exec.CommandContext(ctx, binary, "-S", server.socket, "kill-server").Run()
	})
	server.writeWrapper()
	return server
}

func (s *realTmux) writeWrapper() {
	s.t.Helper()
	script := "#!/bin/sh\nif [ \"$1\" = respawn-pane ]; then\n" + s.before + "\n:\nfi\nexec " + posixQuote(s.binary) + " -S " + posixQuote(s.socket) + " \"$@\"\n"
	testassert.NoErr(s.t, os.WriteFile(s.wrapper, []byte(script), 0o700))
}

// removeBeforeRespawn deletes dir between the validation and the cd.
func (s *realTmux) removeBeforeRespawn(dir string) {
	s.before = "rm -rf -- " + posixQuote(dir)
	s.writeWrapper()
}

func (s *realTmux) run(args ...string) string {
	s.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, s.binary, append([]string{"-S", s.socket}, args...)...).CombinedOutput()
	testassert.NoErr(s.t, err, "isolated tmux %q: %v %s", args, err, out)
	return strings.TrimSpace(string(out))
}

func (s *realTmux) plan() LaunchPlan {
	return LaunchPlan{Launcher: "tmux", processName: "sleep", Target: terminal.Target{Program: s.wrapper, Session: s.session}}
}

func (s *realTmux) windowNames() []string {
	s.t.Helper()
	return strings.Fields(s.run("list-windows", "-t", s.session, "-F", "#{window_name}"))
}

// cwdAgent records its working directory, its PWD, and then stays alive so the
// launch sees a running process.
func cwdAgent(t *testing.T) (process.ProcessInvocation, string) {
	t.Helper()
	dir := t.TempDir()
	report := filepath.Join(dir, "report")
	agent := filepath.Join(dir, "agent")
	script := "#!/bin/sh\n{ pwd -P; printf '%s\\n' \"$PWD\"; } > " + posixQuote(report+".tmp") + "\nmv " + posixQuote(report+".tmp") + " " + posixQuote(report) + "\nexec sleep 30\n"
	testassert.NoErr(t, os.WriteFile(agent, []byte(script), 0o700))
	return process.ProcessInvocation{Argv: []string{agent, "--model", "m", "--approval", "never"}}, report
}

func wantAgentCwd(t *testing.T, report, startupDir string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	var data []byte
	for {
		var err error
		if data, err = os.ReadFile(report); err == nil {
			break
		}
		testassert.False(t, time.Now().After(deadline), "agent never reported: %v", err)
		time.Sleep(20 * time.Millisecond)
	}
	want, err := filepath.EvalSymlinks(startupDir)
	testassert.NoErr(t, err)
	lines := strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
	testassert.False(t, len(lines) != 2 || lines[0] != want, "agent cwd report %q, want %q", lines, want)
	if got, err := filepath.EvalSymlinks(lines[1]); err != nil || got != want {
		t.Fatalf("agent PWD %q (%q, %v), want %q", lines[1], got, err, want)
	}
}

func TestRealTmuxAgentRunsInStartupDirectory(t *testing.T) {
	resetLang(t)
	for _, tc := range []struct {
		name       string
		subdir     string
		env        []string
		deleteHome bool
		// directoryOnly drops the process name, so only pane_directory can
		// prove the entry.
		directoryOnly bool
	}{
		{name: "server directory deleted", subdir: "project", deleteHome: true},
		{name: "plain directory", subdir: "project"},
		{name: "space and apostrophe", subdir: "pro ject's dir"},
		{name: "stale PWD", subdir: "project", env: []string{"PWD=/kander/stale/pwd"}},
		{name: "trailing space proven by the directory", subdir: "project ", directoryOnly: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			serverDir := t.TempDir()
			server := startRealTmux(t, serverDir, tc.env...)
			if tc.deleteHome {
				testassert.NoErr(t, os.RemoveAll(serverDir))
			}
			if len(tc.env) > 0 {
				server.run("set-environment", "-g", "PWD", "/kander/stale/pwd")
			}
			startupDir := filepath.Join(t.TempDir(), tc.subdir)
			testassert.NoErr(t, os.Mkdir(startupDir, 0o700))
			invocation, report := cwdAgent(t)
			plan := server.plan()
			if tc.directoryOnly {
				plan.processName = ""
			}
			testassert.NoErr(t, testassert.ErrOf(launchAgent(plan, filepath.Join(startupDir, "kanban"), "task", invocation, nil, nil, nil)))
			wantAgentCwd(t, report, startupDir)
		})
	}
}

func TestRealTmuxDirectoryRemovedAfterValidationFailsTheLaunch(t *testing.T) {
	resetLang(t)
	for _, tc := range []struct {
		name         string
		remainOnExit bool
		durable      bool
	}{
		{name: "pane closes"},
		{name: "remain-on-exit keeps the dead pane", remainOnExit: true},
		{name: "durable dispatch", durable: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := startRealTmux(t, t.TempDir())
			if tc.remainOnExit {
				server.run("set-option", "-g", "remain-on-exit", "on")
			}
			server.run("new-window", "-d", "-t", server.session+":", "-n", "other", "/bin/sh")
			startupDir := filepath.Join(t.TempDir(), "project")
			testassert.NoErr(t, os.Mkdir(startupDir, 0o700))
			server.removeBeforeRespawn(startupDir)
			invocation, report := cwdAgent(t)
			_, err := launchAgent(server.plan(), filepath.Join(startupDir, "kanban"), "task", invocation, nil, nil, nil, tc.durable)
			var failure *LaunchFailure
			testassert.False(t, !errors.As(err, &failure) || failure.DeliveryUnknown || failure.CloseError != "", "err=%#v", err)
			testassert.Contains(t, err.Error(), startupDir, "failure names no directory")
			testassert.ErrIs(t, testassert.ErrOf(os.Stat(report)), os.ErrNotExist, "agent ran")
			testassert.Eq(t, strings.Join(server.windowNames(), " "), "keep other", "windows after the failed launch")
		})
	}
}

// A shell that needs longer than the first polls to reach cd is still decided by
// the cd: an open pane alone never counts as started.
func TestRealTmuxSlowShellThatCannotEnterFailsTheLaunch(t *testing.T) {
	resetLang(t)
	server := startRealTmux(t, t.TempDir())
	slowShell := filepath.Join(filepath.Dir(server.wrapper), "slow-sh")
	testassert.NoErr(t, os.WriteFile(slowShell, []byte("#!/bin/sh\nsleep 3\nexec /bin/sh \"$@\"\n"), 0o700))
	server.run("set-option", "-g", "default-shell", slowShell)
	startupDir := filepath.Join(t.TempDir(), "project")
	testassert.NoErr(t, os.Mkdir(startupDir, 0o700))
	server.removeBeforeRespawn(startupDir)
	invocation, report := cwdAgent(t)
	testassert.ErrContains(t, testassert.ErrOf(launchAgent(server.plan(), filepath.Join(startupDir, "kanban"), "task", invocation, nil, nil, nil)), startupDir)
	testassert.ErrIs(t, testassert.ErrOf(os.Stat(report)), os.ErrNotExist, "agent ran")
	testassert.Eq(t, strings.Join(server.windowNames(), " "), "keep", "windows after the failed launch")
}

// The fork of a respawned pane reports the server's directory for a moment, so
// a server started in the project must not read as an entered pane.
func TestRealTmuxServerInTheStartupDirectoryIsNotEntry(t *testing.T) {
	resetLang(t)
	startupDir := filepath.Join(t.TempDir(), "project")
	testassert.NoErr(t, os.Mkdir(startupDir, 0o700))
	for attempt := 0; attempt < 20; attempt++ {
		server := startRealTmux(t, startupDir)
		server.removeBeforeRespawn(startupDir)
		invocation, report := cwdAgent(t)
		testassert.Err(t, testassert.ErrOf(launchAgent(server.plan(), filepath.Join(startupDir, "kanban"), "task", invocation, nil, nil, nil)), "launch succeeded without entering the directory")
		testassert.ErrIs(t, testassert.ErrOf(os.Stat(report)), os.ErrNotExist, "agent ran")
		server.run("kill-server")
		testassert.NoErr(t, os.Mkdir(startupDir, 0o700))
	}
}

// StartChat passes no paneSession, so nothing after run_command would notice
// the missing agent without the pane watch.
func TestRealTmuxChatFailsWhenTheDirectoryIsRemovedAfterValidation(t *testing.T) {
	resetLang(t)
	// setupBoard puts a fake tmux on PATH, so the real one is resolved first.
	server := startRealTmux(t, t.TempDir())
	_, _, bin := setupBoard(t)
	useChatConfig(t, "claude", "tmux")
	ran := filepath.Join(filepath.Dir(server.wrapper), "agent-ran")
	agent := "#!/bin/sh\n: > " + posixQuote(ran) + "\nexec sleep 30\n"
	testassert.NoErr(t, os.WriteFile(filepath.Join(bin, "claude"), []byte(agent), 0o700))
	startupDir := filepath.Join(t.TempDir(), "project")
	testassert.NoErr(t, os.Mkdir(startupDir, 0o700))
	server.removeBeforeRespawn(startupDir)
	t.Setenv("PATH", filepath.Dir(server.wrapper)+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("TMUX", server.socket+",1,0")
	t.Setenv("TMUX_PANE", server.run("list-panes", "-t", server.session, "-F", "#{pane_id}"))
	testassert.ErrContains(t, testassert.ErrOf(StartChat(ChatRequest{Root: filepath.Join(startupDir, "kanban"), Message: "hello"})), startupDir)
	testassert.ErrIs(t, testassert.ErrOf(os.Stat(ran)), os.ErrNotExist, "agent ran")
	testassert.Eq(t, strings.Join(server.windowNames(), " "), "keep", "windows after the failed chat")
}
