package launch

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
)

const codeModeOnArg, codeModeOffArg = envClaudeCodeMode + "=1", envClaudeCodeMode + "=0"

func requireCodeMode(t *testing.T, session *remote.Session, task, intent string) remote.Credential {
	t.Helper()
	credential, found, err := session.Credential(task)
	if err != nil || !found || credential.CodeMode != intent {
		t.Fatalf("credential code mode=%q want %q (found=%t err=%v)", credential.CodeMode, intent, found, err)
	}
	command := lastCommand(t, filepath.Dir(os.Getenv("KANBAN_TMUX_LOG")))
	want := map[string]string{codeModeOn: codeModeOnArg, codeModeOff: codeModeOffArg}[intent]
	if want == "" && strings.Contains(command, envClaudeCodeMode) || want != "" && !strings.Contains(command, want) {
		t.Fatalf("intent %s, launched command: %s", intent, command)
	}
	return credential
}

// A new start of the claude executor follows the host switch, records the
// intent in the credential, and keeps it out of the receipt key.
func TestRemoteStartInjectsTheHostSwitch(t *testing.T) {
	skipOnWindows(t)
	for _, tc := range []struct {
		on   bool
		want string
	}{{true, codeModeOn}, {false, codeModeOff}} {
		t.Run(tc.want, func(t *testing.T) {
			cfg, session, card, _, _ := remoteLifecycleFixture(t, "code-mode-start-"+tc.want)
			config.SetExecutorCodeMode(cfg, tc.on)
			probed := stubAgentVersion(t, "2.1.323 (Claude Code)", nil)
			if _, err := StartRemote("claude", "tmux", card.TaskID); err != nil {
				t.Fatal(err)
			}
			requireCodeMode(t, session, card.TaskID, tc.want)
			if tc.on != (len(*probed) == 1) {
				t.Fatalf("probed=%v", *probed)
			}
			receipt, found, err := session.PeekAction("task-launch", launchReceiptInput{card.TaskID, remoteLaunchInput{Agent: "claude", Launcher: "tmux", TaskID: card.TaskID}})
			if err != nil || !found || receipt.CodeMode != tc.want {
				t.Fatalf("receipt found=%t code mode=%q err=%v", found, receipt.CodeMode, err)
			}
		})
	}
}

// A native resume injects what the previous generation recorded, whatever the
// switch says now; a takeover reads the switch again; a takeover by another
// agent, a dialect: claude wrapper included, records none, and the native
// resume after it injects nothing.
func TestRemoteResumePathsKeepOrReplaceTheIntent(t *testing.T) {
	skipOnWindows(t)
	session, card, _ := remoteGitFixture(t, "code-mode-resume")
	cfg, err := loadEffective()
	if err != nil {
		t.Fatal(err)
	}
	stubAgentVersion(t, "2.1.330 (Claude Code)", nil)
	config.SetExecutorCodeMode(cfg, true)
	t.Setenv("KANBAN_LAUNCH_CWD", taskWorktreePath(t, card.TaskID, "g1"))
	if _, err := StartRemote("claude", "tmux", card.TaskID); err != nil {
		t.Fatal(err)
	}
	first := requireCodeMode(t, session, card.TaskID, codeModeOn)

	config.SetExecutorCodeMode(cfg, false)
	probed := stubAgentVersion(t, "", errors.New("a native resume must not probe"))
	markRemoteExecutorStopped(t, session, card.TaskID)
	t.Setenv("KANBAN_LAUNCH_CWD", taskWorktreePath(t, card.TaskID, "g2"))
	if code := RunResumeRemote([]string{card.TaskID, "--message", "Continue"}); code != 0 {
		t.Fatalf("native resume exit %d", code)
	}
	second := requireCodeMode(t, session, card.TaskID, codeModeOn)
	if second.Generation != first.Generation+1 || second.Session != first.Session || len(*probed) != 0 {
		t.Fatalf("native resume: generation %d -> %d, session %q -> %q, probed %v", first.Generation, second.Generation, first.Session, second.Session, *probed)
	}

	markRemoteExecutorStopped(t, session, card.TaskID)
	t.Setenv("KANBAN_LAUNCH_CWD", taskWorktreePath(t, card.TaskID, "g3"))
	if code := RunResumeRemote([]string{card.TaskID, "--agent", "claude", "--decision", "code-mode-takeover", "--message", "Take over"}); code != 0 {
		t.Fatalf("takeover exit %d", code)
	}
	requireCodeMode(t, session, card.TaskID, codeModeOff)

	// An external wrapper agent is another agent: it never takes part.
	installGlobalAgent(t, "wrapper", map[string]any{
		"path":           "claude",
		"args":           map[string]any{"start": []string{"--session-id", "{session}"}, "resume": []string{"--resume", "{session}"}},
		"session":        map[string]any{"mode": "generated"},
		"rename_command": "",
	})
	cfg.Models.Kanban["wrapper"] = cfg.Models.Kanban["claude"]
	config.SetExecutorCodeMode(cfg, true)
	markRemoteExecutorStopped(t, session, card.TaskID)
	t.Setenv("KANBAN_LAUNCH_CWD", taskWorktreePath(t, card.TaskID, "g4"))
	if code := RunResumeRemote([]string{card.TaskID, "--agent", "wrapper", "--decision", "code-mode-wrapper", "--message", "Take over"}); code != 0 {
		t.Fatalf("wrapper takeover exit %d", code)
	}
	requireCodeMode(t, session, card.TaskID, codeModeNone)

	markRemoteExecutorStopped(t, session, card.TaskID)
	t.Setenv("KANBAN_LAUNCH_CWD", taskWorktreePath(t, card.TaskID, "g5"))
	if code := RunResumeRemote([]string{card.TaskID, "--message", "Continue"}); code != 0 {
		t.Fatalf("wrapper native resume exit %d", code)
	}
	requireCodeMode(t, session, card.TaskID, codeModeNone)
}

// The recovery of a launch that crashed after its claim writes the credential
// with the intent the launch froze, not with the switch it reads now.
func TestRemoteLaunchRecoveryWritesTheFrozenIntent(t *testing.T) {
	skipOnWindows(t)
	cfg, session, card, _, _ := remoteLifecycleFixture(t, "code-mode-recovery")
	config.SetExecutorCodeMode(cfg, true)
	stubAgentVersion(t, "2.1.323", nil)
	if _, err := StartRemote("claude", "tmux", card.TaskID); err != nil {
		t.Fatal(err)
	}
	credential, _, err := session.Credential(card.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	// Lose the credential and leave the receipt in the launching phase, as a
	// crash between the claim and the confirmation would.
	logical := launchReceiptInput{card.TaskID, remoteLaunchInput{Agent: "claude", Launcher: "tmux", TaskID: card.TaskID}}
	journal, _, err := session.BeginAction("task-launch", logical)
	if err != nil {
		t.Fatal(err)
	}
	journal.Value.Phase = "launching"
	if err := journal.Save(); err != nil {
		t.Fatal(err)
	}
	_ = journal.Close()
	files, err := filepath.Glob(filepath.Join(session.Home, "executions", "*", card.TaskID, credential.ExecutionID+".json"))
	if err != nil || len(files) != 1 {
		t.Fatalf("credential files %v %v", files, err)
	}
	if err := os.Remove(files[0]); err != nil {
		t.Fatal(err)
	}
	config.SetExecutorCodeMode(cfg, false)
	stubAgentVersion(t, "", errors.New("a recovery must not probe"))
	if _, err := StartRemote("claude", "tmux", card.TaskID); err == nil {
		t.Fatal("the recovery reported a confirmed launch")
	}
	recovered, found, err := session.Credential(card.TaskID)
	if err != nil || !found || recovered.CodeMode != codeModeOn || recovered.ExecutionID != credential.ExecutionID {
		t.Fatalf("recovered credential=%+v found=%t err=%v", recovered, found, err)
	}
}

// A credential that cannot be saved stops the launch before the agent starts.
func TestRemoteStartStopsWhenTheIntentCannotBeRecorded(t *testing.T) {
	skipOnWindows(t)
	cfg, session, card, _, _ := remoteLifecycleFixture(t, "code-mode-record-failure")
	config.SetExecutorCodeMode(cfg, true)
	stubAgentVersion(t, "2.1.323", nil)
	// A file where the credential directory belongs makes every credential write fail.
	if err := os.WriteFile(filepath.Join(session.Home, "executions"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	log := os.Getenv("KANBAN_TMUX_LOG")
	before, _ := os.ReadFile(log)
	if _, err := StartRemote("claude", "tmux", card.TaskID); err == nil {
		t.Fatal("the launch went on without its record")
	}
	if after, _ := os.ReadFile(log); len(after) != len(before) {
		t.Fatalf("the terminal was used without the record:\n%s", after[len(before):])
	}
}

// Chat, orchestrator, issue triage, and the local start without a server never
// inject the variable, whatever the switch says.
func TestOtherLaunchesNeverInjectCodeMode(t *testing.T) {
	skipOnWindows(t)
	root, _, _ := setupBoard(t)
	probed := stubAgentVersion(t, "2.1.400", nil)
	previous := loadEffective
	loadEffective = func() (*config.Config, error) {
		cfg := codeModeConfig(true)
		cfg.ChatAgent = "claude"
		return cfg, nil
	}
	t.Cleanup(func() { loadEffective = previous })
	check := func(name string) {
		t.Helper()
		if command := lastCommand(t, root); strings.Contains(command, envClaudeCodeMode) {
			t.Fatalf("%s injected Code Mode: %s", name, command)
		}
	}
	id, _ := makeTodo(t, root, "code-mode-local")
	if _, err := localStart(root, "claude", "tmux", id); err != nil {
		t.Fatal(err)
	}
	check("local start")
	if _, err := StartChat(ChatRequest{Root: root, Message: "hello"}); err != nil {
		t.Fatal(err)
	}
	check("chat")
	second, _ := makeTodo(t, root, "code-mode-orchestrated")
	if _, err := startOrchestratorLocal(OrchestrateRequest{Root: root, References: []string{second}, Handover: "Run it.", Agent: "claude", Launcher: "tmux"}); err != nil {
		t.Fatal(err)
	}
	check("orchestrator")
	request := triageRequest(t, root)
	request.Agent, request.Launcher = "claude", "tmux"
	if _, err := StartTriage(request); err != nil {
		t.Fatal(err)
	}
	check("triage")
	if len(*probed) != 0 {
		t.Fatalf("probed %v", *probed)
	}
}

// The first Code Mode dialog of Claude Code blocks the launch on an observable
// terminal, and the report gives the steps that clear it instead of the general
// advice to answer the dialog in a manual run, which would not show it.
func TestCodeModeDialogBlocksTheLaunchWithItsSteps(t *testing.T) {
	skipOnWindows(t)
	cfg, _, card, _, _ := remoteLifecycleFixture(t, "code-mode-dialog")
	config.SetExecutorCodeMode(cfg, true)
	stubAgentVersion(t, "2.1.323", nil)
	freezeClock(t)
	cfg.Agents["claude"] = config.AgentHostSettings{ExecutorCodeMode: true}
	claudeDef := config.AgentFor("claude")
	claudeDef.RenameCommand = "/rename {name}"
	installGlobalAgentDef(t, "claude", claudeDef)
	dialog := "Code Mode (experimental)\n> 1. No, start without it\n  2. Yes, turn on Code Mode"
	t.Setenv("KANBAN_TMUX_PANE_OUTPUT", dialog)
	launcher := registerStatusLauncher(t, "status-code-mode-dialog", "claude")
	var rule config.PromptBlocked
	for _, item := range config.AgentFor("claude").RenameDelivery.Blocked {
		if item.Match == "Yes, turn on Code Mode" {
			rule = item
		}
	}
	if rule.Remedy == "" || !strings.Contains(rule.Remedy, "CLAUDE_CODE_EXPERIMENTAL_CODE_MODE=1 claude") || !strings.Contains(rule.Remedy, "kander resume") {
		t.Fatalf("the embedded claude definition lacks the Code Mode steps: %+v", rule)
	}
	_, err := StartRemote("claude", launcher, card.TaskID)
	if err == nil || err.Error() != config.Text("launch.pane_ready_blocked_remedy", rule.Reason, rule.Remedy, dialog) {
		t.Fatalf("launch with the Code Mode dialog: %v", err)
	}
}
