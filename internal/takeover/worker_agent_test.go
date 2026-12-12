package takeover

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/config"

	"github.com/dualface/kander/v2/internal/launch"
	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/terminal"
	"github.com/dualface/kander/v2/internal/worker"
)

func TestWorkerStopsBusySessionAndPreservesItsContainer(t *testing.T) {
	setupBoard(t)
	t.Setenv("KANBAN_HERDR_AGENT", "claude")
	t.Setenv("KANBAN_HERDR_STATUS", "working")
	backend, address, ok := terminal.ParseWindow("herdr:w1:t8:w1:p8")
	if !ok {
		t.Fatal("fixture address")
	}
	program, err := lookPath(backend.Executable())
	if err != nil {
		t.Fatal(err)
	}
	// Hide the optional process inspector to exercise the supported exit-command
	// fallback of a backend with session facts alone.
	plain := struct{ terminal.Backend }{backend}
	if err := stopWorkerPane(t.Context(), plain, program, address, launch.AgentSession{Agent: "claude", Reference: "session-1"}, nil, workerProcessOps{}); err != nil {
		t.Fatal(err)
	}
	log, err := os.ReadFile(os.Getenv("KANBAN_HERDR_LOG") + ".prompt")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(log), "/exit") {
		t.Fatalf("missing exit delivery: %s", log)
	}
	if _, err := os.Stat(os.Getenv("KANBAN_HERDR_LOG") + ".close"); !os.IsNotExist(err) {
		t.Fatal("worker closed the retained container")
	}

}
func TestWorkerRefusesAReplacedTerminalSession(t *testing.T) {
	setupBoard(t)
	t.Setenv("KANBAN_HERDR_AGENT", "claude")
	t.Setenv("KANBAN_HERDR_SESSION", "replacement")
	if err := stopWorkerAgent(t.Context(), worker.AgentAddress{Window: "herdr:w1:t8:w1:p8", Session: "claude session-1"}); err == nil {
		t.Fatal("stopped another session")
	}
	if _, err := os.Stat(os.Getenv("KANBAN_HERDR_LOG") + ".prompt"); !os.IsNotExist(err) {
		t.Fatal("delivered an exit to another session")
	}
}

// The readiness hook only looks the terminal program up: a missing program is ErrNotFound and
// nothing reaches the pane, a found one is ready.
func TestWorkerStopReadinessOnlyLooksTheProgramUp(t *testing.T) {
	setupBoard(t)
	address := worker.AgentAddress{Window: "herdr:w1:t8:w1:p8", Session: "claude session-1"}
	if err := worker.StopAgentReady(address); err != nil {
		t.Fatalf("a terminal program on PATH is not ready: %v", err)
	}
	saved := lookPath
	t.Cleanup(func() { lookPath = saved })
	lookPath = func(name string) (string, error) { return "", &exec.Error{Name: name, Err: exec.ErrNotFound} }
	if err := worker.StopAgentReady(address); !errors.Is(err, exec.ErrNotFound) {
		t.Fatalf("a missing terminal program = %v", err)
	}
	if _, err := os.Stat(os.Getenv("KANBAN_HERDR_LOG") + ".prompt"); !os.IsNotExist(err) {
		t.Fatal("the readiness check typed into the pane")
	}
}

type recheckedWorkerPane struct {
	terminal.Backend
	first, second terminal.PaneFacts
	calls         []string
}

func (*recheckedWorkerPane) Capabilities() terminal.Capabilities {
	return terminal.Capabilities{Container: true, PaneMetadata: true, ForegroundProcess: true}
}

func (b *recheckedWorkerPane) PaneFacts(context.Context, terminal.Conn, string) (terminal.PaneFacts, error) {
	b.calls = append(b.calls, "pane")
	if len(b.calls) == 1 {
		return b.first, nil
	}
	return b.second, nil
}

func (b *recheckedWorkerPane) ProcessFacts(context.Context, terminal.Conn, string) ([]terminal.ForegroundProcess, error) {
	b.calls = append(b.calls, "inspect")
	return []terminal.ForegroundProcess{{PID: 123, Name: "agent"}}, nil
}

func (b *recheckedWorkerPane) DeliverText(context.Context, terminal.Conn, string, string) error {
	b.calls = append(b.calls, "text")
	return errors.New("unexpected exit command")
}

func TestWorkerPaneStillOwnedAfterProcessCollection(t *testing.T) {
	address := terminal.Address{Container: "original", Pane: "pane"}
	session := launch.AgentSession{Agent: "agent", Reference: "session"}
	lookup := func(string) (config.AgentDefinition, error) {
		return config.AgentDefinition{ProcessName: "agent", ExitCommand: "/exit"}, nil
	}
	first := terminal.PaneFacts{Container: address.Container, Command: "agent", SessionMarker: session.Reference, Dead: "0", InMode: "0"}
	for _, tc := range []struct {
		name, container string
		gone, stable    bool
	}{
		{name: "gone", container: address.Container, gone: true},
		{name: "missing container"},
		{name: "moved", container: "other"},
		{name: "stable", container: address.Container, stable: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := &recheckedWorkerPane{first: first, second: first}
			b.second.Gone, b.second.Container = tc.gone, tc.container
			target := process.ProcessFacts{PID: 123, Executable: "agent", Start: "fake-start"}
			// Stop the positive control at the fake terminator, before the exit wait.
			terminated := errors.New("fake termination")
			ops := workerProcessOps{
				observe: func(_ context.Context, pid int) (process.ProcessFacts, error) {
					b.calls = append(b.calls, "observe")
					if pid != target.PID {
						t.Fatalf("observed PID %d", pid)
					}
					return target, nil
				},
				boot: func() (string, error) {
					b.calls = append(b.calls, "boot")
					return "fake-boot", nil
				},
				terminate: func(_ context.Context, facts process.ProcessFacts, boot string) error {
					b.calls = append(b.calls, "terminate")
					if facts != target || boot != "fake-boot" {
						t.Fatalf("unexpected target: %+v %q", facts, boot)
					}
					return terminated
				},
			}
			err := stopWorkerPane(t.Context(), b, "fake", address, session, lookup, ops)
			want := []string{"pane", "inspect", "observe", "boot", "pane"}
			if tc.stable {
				want = append(want, "terminate")
			}
			if err == nil || errors.Is(err, terminated) != tc.stable || !slices.Equal(b.calls, want) {
				t.Fatalf("calls %v, want %v, error %v", b.calls, want, err)
			}
		})
	}
}
