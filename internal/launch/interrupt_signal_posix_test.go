//go:build !windows

package launch

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	ossignals "os/signal"
	"strings"
	"syscall"
	"testing"
	"time"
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
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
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
		if state.ExitCode() != want {
			t.Fatalf("%v: exit %d, want %d; stderr=%s", sig, state.ExitCode(), want, stderr)
		}
	}
	state, stderr := launchSignalRun(t, "second", syscall.SIGINT, "ready", "cleaning")
	status, ok := state.Sys().(syscall.WaitStatus)
	if !ok || !status.Signaled() || status.Signal() != syscall.SIGINT {
		t.Fatalf("second signal: %v; stderr=%s", state, stderr)
	}
}
