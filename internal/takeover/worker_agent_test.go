package takeover

import (
	"errors"
	"os/exec"

	"github.com/dualface/kander/v2/internal/launch"
	"github.com/dualface/kander/v2/internal/terminal"
	"github.com/dualface/kander/v2/internal/worker"
	"os"
	"strings"
	"testing"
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
	if err := stopWorkerPane(t.Context(), plain, program, address, launch.AgentSession{Agent: "claude", Reference: "session-1"}, nil); err != nil {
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

func TestWorkerPaneStillOwnedAfterProcessCollection(t *testing.T) {
	_, address, ok := terminal.ParseWindow("herdr:w1:t8:w1:p8")
	if !ok || address.Container == "" {
		t.Fatal("fixture needs an owned container")
	}
	current := terminal.PaneFacts{Container: address.Container}
	if !workerPaneStillOwned(current, address) {
		t.Fatal("stable container refused")
	}
	current.Gone = true
	if workerPaneStillOwned(current, address) {
		t.Fatal("disappeared pane accepted")
	}
	current.Gone = false
	current.Container = ""
	if workerPaneStillOwned(current, address) {
		t.Fatal("missing container accepted")
	}
	_, other, _ := terminal.ParseWindow("herdr:w1:t9:w1:p8")
	current.Container = other.Container
	if workerPaneStillOwned(current, address) {
		t.Fatal("moved pane accepted")
	}
}
