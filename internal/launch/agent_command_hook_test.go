package launch

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/terminal"
)

// receiptCheckingBackend reads the launch receipt from disk when the agent command is sent.
type receiptCheckingBackend struct {
	*renameTestBackend
	receipt string
	sent    []string
}

func (b *receiptCheckingBackend) RunCommand(conn terminal.Conn, pane, cwd, command string, posix bool) error {
	data, err := os.ReadFile(b.receipt)
	if err != nil {
		return err
	}
	var action remote.LocalAction
	if err := json.Unmarshal(data, &action); err != nil {
		return err
	}
	b.sent = append(b.sent, action.AgentCommand)
	return b.renameTestBackend.RunCommand(conn, pane, cwd, command, posix)
}

// The launch receipt records that the agent command was sent before the command is sent, for an
// argv and a pane prompt alike; a failed save sends nothing.
func TestLaunchAgentRecordsTheAgentCommandBeforeSendingIt(t *testing.T) {
	resetLang(t)
	for _, tc := range []struct {
		name    string
		mode    string
		saveErr error
	}{
		{name: "argv", mode: "argv"},
		{name: "pane", mode: "pane"},
		{name: "save-failure", mode: "argv", saveErr: errors.New("disk full")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			session := &remote.Session{Info: api.Project{ID: "hook-project"}, ServerURL: "http://hook.invalid", Home: t.TempDir()}
			journal, _, err := session.BeginActionGated("task-launch", tc.name, true, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer journal.Close()
			journal.Value.Phase, journal.Value.AgentCommand = "launching", remote.AgentCommandPending
			if err := journal.Save(); err != nil {
				t.Fatal(err)
			}
			b := &receiptCheckingBackend{receipt: journal.Path, renameTestBackend: &renameTestBackend{
				name: "receipt-" + terminal.ProjectKey(dir), screens: []string{"ready"}, programStatus: true, agentIdentity: true,
				facts: terminal.PaneFacts{Agent: "sample", AgentApp: "sample", AgentStatus: "idle"},
			}}
			terminal.Register(b)
			plan := LaunchPlan{
				Launcher: b.Name(), agent: "sample", programStatusApp: "sample",
				PromptDelivery: config.PromptDelivery{Mode: tc.mode, Ready: &config.PromptReady{Match: "ready", TimeoutMS: 500}},
				warning:        func(string) {},
			}
			// The hook of a server-mode launch (remote_start.go).
			plan.beforeAgentCommand = func() error {
				if tc.saveErr != nil {
					return tc.saveErr
				}
				journal.Value.AgentCommand = remote.AgentCommandSent
				return journal.Save()
			}
			argv := attachPrompt(&plan, []string{"agent"}, "task instruction")
			_, err = launchAgent(plan, filepath.Join(dir, "context"), "task", process.ProcessInvocation{Argv: argv}, func(LaunchOutcome) error { return nil }, nil, nil, true)
			if tc.saveErr != nil {
				var failure *LaunchFailure
				if !errors.As(err, &failure) || !errors.Is(failure.Err, tc.saveErr) || failure.DeliveryUnknown {
					t.Fatalf("launch error = %v", err)
				}
				if len(b.sent) != 0 || b.command != "" {
					t.Fatalf("the agent command was sent after a failed save: %q", b.command)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if len(b.sent) != 1 || b.sent[0] != remote.AgentCommandSent {
				t.Fatalf("receipt when the agent command was sent: %q", b.sent)
			}
		})
	}
}

// receiptReadingLauncher is tmux whose RunCommand first reads the task-launch receipts of the
// client home from disk.
type receiptReadingLauncher struct {
	capsBackend
	home string
	seen *[]string
}

func (b receiptReadingLauncher) RunCommand(conn terminal.Conn, pane, cwd, command string, posix bool) error {
	paths, err := filepath.Glob(filepath.Join(b.home, "projects", "*", "launch-actions", "*.json"))
	if err != nil {
		return err
	}
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		var action remote.LocalAction
		if err := json.Unmarshal(data, &action); err != nil {
			return err
		}
		if action.Kind == "task-launch" {
			*b.seen = append(*b.seen, action.AgentCommand)
		}
	}
	return b.capsBackend.RunCommand(conn, pane, cwd, command, posix)
}

// A server-mode start binds the hook: when the agent command is sent, the receipt on disk
// already records it.
func TestRemoteStartRecordsTheAgentCommandBeforeSendingIt(t *testing.T) {
	skipOnWindows(t)
	t.Setenv(remote.EnvExecutionID, "")
	_, session, card, _, _ := remoteLifecycleFixture(t, "receipt-agent-command")
	tmux, ok := terminal.Lookup("tmux")
	if !ok {
		t.Fatal("tmux backend is not registered")
	}
	var seen []string
	// The backend registry keeps the first backend of a name, so every run registers its own.
	launcher := "receipt-reading-" + terminal.ProjectKey(t.TempDir())
	terminal.Register(receiptReadingLauncher{capsBackend: capsBackend{Backend: tmux, name: launcher, caps: tmux.Capabilities()}, home: session.Home, seen: &seen})
	if _, err := StartRemote("claude", launcher, card.TaskID); err != nil {
		t.Fatal(err)
	}
	if len(seen) != 1 || seen[0] != remote.AgentCommandSent {
		t.Fatalf("receipts when the agent command was sent: %q", seen)
	}
}

// A server-mode start flushes the sent mark before it sends the agent command: when the flush
// fails, the command is never sent.
func TestRemoteStartSendsNothingWhenTheSentMarkCannotBeFlushed(t *testing.T) {
	skipOnWindows(t)
	t.Setenv(remote.EnvExecutionID, "")
	_, session, card, _, _ := remoteLifecycleFixture(t, "receipt-flush-failure")
	tmux, ok := terminal.Lookup("tmux")
	if !ok {
		t.Fatal("tmux backend is not registered")
	}
	var seen []string
	launcher := "receipt-flush-" + terminal.ProjectKey(t.TempDir())
	terminal.Register(receiptReadingLauncher{capsBackend: capsBackend{Backend: tmux, name: launcher, caps: tmux.Capabilities()}, home: session.Home, seen: &seen})
	flushErr := errors.New("flush refused by the test")
	var flushed []string
	t.Cleanup(remote.UseActionSyncForTest(func(root, path string) error {
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		var receipt remote.LocalAction
		if err := json.Unmarshal(data, &receipt); err != nil {
			return err
		}
		marker := receipt.Phase + "/" + receipt.AgentCommand
		if len(receipt.Result) != 0 {
			var op launchAbandonment
			if err := json.Unmarshal(receipt.Result, &op); err != nil {
				return err
			}
			marker += "/" + op.Update.Action
		}
		flushed = append(flushed, marker)
		if receipt.AgentCommand == remote.AgentCommandSent {
			return flushErr
		}
		return nil
	}))
	if _, err := StartRemote("claude", launcher, card.TaskID); err == nil {
		t.Fatal("the start succeeded although the sent mark was not flushed")
	}
	if !slices.Equal(flushed, []string{"claim-pending/pending", "launching/pending", "launching/sent", "launching/sent/rollback"}) {
		t.Fatalf("unexpected launch flushes: %v", flushed)
	}
	if len(seen) != 0 {
		t.Fatalf("the agent command was sent after a failed flush: %q", seen)
	}
	current, err := session.Project.Show(t.Context(), card.TaskID)
	if err != nil || current.Claim == nil || !api.ClaimStands(current.Claim.Status) {
		t.Fatalf("rollback sent before the intent flush: %v %v", current.Claim, err)
	}
}
