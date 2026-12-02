package launch

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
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
