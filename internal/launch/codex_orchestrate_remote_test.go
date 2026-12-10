package launch

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/terminal"
)

// orchestratorRolloutWriter reads what the terminal actually received, rather
// than discovery's facts, so a mismatched instruction or directory fails.
type orchestratorRolloutWriter struct {
	sessionDiscoverer
	t        *testing.T
	fakeRoot string
	pane     bool
	written  *bool
}

const orchestratorCodexSession = "codex-orchestrator-of-this-launch"

func (w orchestratorRolloutWriter) Scan(l sessionLaunch, previous map[string]struct{}) (sessionScan, error) {
	if !*w.written {
		*w.written = true
		command := lastCommand(w.t, w.fakeRoot)
		directory, rest, ok := strings.Cut(command, " && exec ")
		if !ok || !strings.HasPrefix(directory, "cd -- ") {
			w.t.Fatalf("missing launch directory: %q", command)
		}
		cwd := decodeOrchestratorShellWord(w.t, strings.TrimPrefix(directory, "cd -- "))
		var prompt string
		if w.pane {
			data, err := os.ReadFile(filepath.Join(w.fakeRoot, "tmux.log.send-keys"))
			if err != nil {
				w.t.Fatal(err)
			}
			for line := range strings.SplitSeq(string(data), "\n") {
				if strings.HasPrefix(line, "Orchestrate ") {
					prompt = line
				}
			}
			if prompt == "" || strings.Contains(command, prompt) {
				w.t.Fatalf("instruction was not exclusively delivered to the pane: command=%q sent=%q", command, data)
			}
		} else {
			_, quoted, found := strings.Cut(rest, " 'Orchestrate ")
			if !found {
				w.t.Fatalf("missing argv instruction: %q", command)
			}
			prompt = decodeOrchestratorShellWord(w.t, "'Orchestrate "+strings.TrimSuffix(quoted, "\n"))
		}
		writeTestRollout(w.t, orchestratorCodexSession, cwd, prompt, nowFn().UTC())
	}
	return w.sessionDiscoverer.Scan(l, previous)
}

func decodeOrchestratorShellWord(t *testing.T, word string) string {
	t.Helper()
	if word != "" && !strings.ContainsAny(word, "'\" \t\n\\") {
		return word
	}
	if len(word) < 2 || word[0] != '\'' || word[len(word)-1] != '\'' {
		t.Fatalf("expected a POSIX single-quoted word: %q", word)
	}
	return strings.ReplaceAll(word[1:len(word)-1], `'"'"'`, "'")
}

func fakeOrchestratorRollout(t *testing.T, fakeRoot string, pane bool) {
	t.Helper()
	const mode = "hook:codex-rollout"
	previous := sessionProviders[mode]
	sessionProviders[mode] = orchestratorRolloutWriter{
		sessionDiscoverer: previous.(sessionDiscoverer), t: t,
		fakeRoot: fakeRoot, pane: pane, written: new(bool),
	}
	t.Cleanup(func() { sessionProviders[mode] = previous })
}

func cleanupOrchestratorTaskFile(t *testing.T, service *remote.Session, request OrchestrateRequest) {
	t.Helper()
	t.Cleanup(func() {
		input := orchestrateReceiptInput{request.References, request.Handover, request.Agent, request.Launcher, request.OperationID}
		receipt, found, err := service.PeekAction("orchestrate", input)
		if err != nil {
			t.Error(err)
		} else if found && receipt.TaskFile != "" {
			if err := os.Remove(receipt.TaskFile); err != nil && !os.IsNotExist(err) {
				t.Error(err)
			}
		}
	})
}

func requireCodexOrchestratorSession(t *testing.T, service *remote.Session, request OrchestrateRequest, fakeRoot string) {
	t.Helper()
	input := orchestrateReceiptInput{request.References, request.Handover, request.Agent, request.Launcher, request.OperationID}
	receipt, found, err := service.PeekAction("orchestrate", input)
	if err != nil || !found || receipt.Phase != "complete" {
		t.Fatalf("launch receipt=%+v found=%t err=%v", receipt, found, err)
	}
	files, err := filepath.Glob(filepath.Join(service.Home, "sessions", "*", "*.json"))
	if err != nil || len(files) != 1 {
		t.Fatalf("private session contexts=%v err=%v", files, err)
	}
	data, err := os.ReadFile(files[0])
	if err != nil {
		t.Fatal(err)
	}
	var value remote.ExecutionContext
	if err := json.Unmarshal(data, &value); err != nil {
		t.Fatal(err)
	}
	if value.Session != "codex "+orchestratorCodexSession {
		t.Fatalf("private session=%q", value.Session)
	}
	if got := paneMarker(t, fakeRoot); got != orchestratorCodexSession {
		t.Fatalf("pane marker=%q", got)
	}
}

func TestRemoteCodexOrchestratorRecordsTheArgvInstructionRollout(t *testing.T) {
	skipOnWindows(t)
	_, service, task, _, fakeRoot := remoteLifecycleFixture(t, "orchestrate-codex-argv")
	freezeClock(t)
	t.Setenv("KANBAN_TMUX_SKIP_CODEX_ROLLOUT", "1")
	fakeOrchestratorRollout(t, fakeRoot, false)
	request := OrchestrateRequest{References: []string{task.TaskID}, Handover: "Run the confirmed plan.", Agent: "codex", Launcher: "tmux"}
	cleanupOrchestratorTaskFile(t, service, request)
	if _, err := StartOrchestrator(request); err != nil {
		t.Fatal(err)
	}
	requireCodexOrchestratorSession(t, service, request, fakeRoot)
}

func TestRemoteCodexOrchestratorRecordsThePaneInstructionRollout(t *testing.T) {
	skipOnWindows(t)
	_, service, task, _, fakeRoot := remoteLifecycleFixture(t, "orchestrate-codex-pane")
	freezeClock(t)
	codexDef := config.AgentFor("codex")
	codexDef.RenameCommand = "/rename {name}"
	installGlobalAgentDef(t, "codex", codexDef)
	tmux, ok := terminal.Lookup("tmux")
	if !ok {
		t.Fatal("tmux backend is not registered")
	}
	const launcher = "codex-orchestrator-pane"
	caps := terminal.Capabilities{Container: true, PaneMetadata: true, AgentIdentity: true}
	terminal.Register(statusCapsBackend{capsBackend{Backend: tmux, name: launcher, caps: caps}, "codex"})
	t.Setenv("KANBAN_TMUX_PANE_OUTPUT", "READY")
	t.Setenv("KANBAN_TMUX_SKIP_CODEX_ROLLOUT", "1")
	fakeOrchestratorRollout(t, fakeRoot, true)
	request := OrchestrateRequest{References: []string{task.TaskID}, Handover: "Run the confirmed plan.", Agent: "codex", Launcher: launcher}
	cleanupOrchestratorTaskFile(t, service, request)
	if _, err := StartOrchestrator(request); err != nil {
		t.Fatal(err)
	}
	requireCodexOrchestratorSession(t, service, request, fakeRoot)
}

func TestRemoteCodexOrchestratorWithoutRolloutKeepsThePane(t *testing.T) {
	skipOnWindows(t)
	_, service, task, _, fakeRoot := remoteLifecycleFixture(t, "orchestrate-codex-no-rollout")
	freezeClock(t)
	t.Setenv("KANBAN_TMUX_SKIP_CODEX_ROLLOUT", "1")
	request := OrchestrateRequest{References: []string{task.TaskID}, Handover: "Run the confirmed plan.", Agent: "codex", Launcher: "tmux"}
	cleanupOrchestratorTaskFile(t, service, request)
	_, err := StartOrchestrator(request)
	if err == nil || !strings.Contains(err.Error(), config.Text("launch.the_newly_started_codex_session_has_not_appeared_yet")) {
		t.Fatalf("missing discovery failure: %v", err)
	}
	if containerClosed(fakeRoot) {
		t.Fatal("undiscovered orchestrator pane was closed")
	}
}
