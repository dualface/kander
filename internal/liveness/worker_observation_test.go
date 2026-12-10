package liveness

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/terminal"
	"github.com/dualface/kander/v2/internal/worker"
)

func processNameOverride(t *testing.T) {
	t.Helper()
	// The user environment is kept out before useFakeBackends saves the scope
	// configuration, whose launcher check loads the terminal definitions.
	global := filepath.Join(t.TempDir(), "gitconfig")
	if err := os.WriteFile(global, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", t.TempDir())
	t.Setenv("GIT_CONFIG_GLOBAL", global)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	terminal.ReloadDefinitions()
	t.Cleanup(terminal.ReloadDefinitions)
	useFakeBackends(t, &fakeAgentBackend{name: "proc", process: true, facts: map[string]terminal.PaneFacts{
		"p1": {Command: "codex-project", Dead: "0", InMode: "0", SessionMarker: "id-1"},
	}})
	installGlobalAgent(t, "codex", `{
  "schema_version": 2,
  "name": "codex",
  "path": "codex",
  "process_name": "codex-project",
  "args": {"start": [], "resume": ["resume", "{session}"]},
  "session": {"mode": "discovered", "discovery": {"command": ["{path}", "sessions"], "format": "lines", "timeout_ms": 5000}}
}`)
}

func requireAlive(t *testing.T, address worker.AgentAddress) {
	t.Helper()
	if got := observeWorkerAgent(t.Context(), address); got.Status != "alive" {
		t.Fatalf("observation = %+v, want alive", got)
	}
}

func TestWorkerObservationReadsTheProcessNameOfGlobalAgentDefinition(t *testing.T) {
	processNameOverride(t)
	requireAlive(t, worker.AgentAddress{Window: "proc:p1", Session: "codex id-1"})
}

func TestWorkerObservationOfACoordinatorReadsGlobalAgentDefinition(t *testing.T) {
	processNameOverride(t)
	home := t.TempDir()
	const server, client, projectID, execution = "http://server", "c-1", "project", "exec-orchestrator"
	if err := remote.SaveExecutionContext(home, remote.ExecutionContext{ServerURL: server, ClientID: client, ProjectID: projectID, ExecutionID: execution, Window: "proc:p1", Session: "codex id-1", ProjectDir: t.TempDir()}); err != nil {
		t.Fatal(err)
	}
	c := remote.Credential{ResourceKind: "group", ServerURL: server, ClientID: client, ProjectID: projectID, TaskID: "20261127-coordinated-group", ExecutionID: execution, Generation: 1, Token: "group-secret"}
	if err := remote.RefreshExecutionContext(home, &c); err != nil {
		t.Fatal(err)
	}
	requireAlive(t, worker.AgentAddress{Window: c.Window, Session: c.Session})
}
