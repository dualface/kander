package takeover

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/dualface/kander/v2/internal/launch"
	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/terminal"
)

type reportPane struct {
	terminal.Backend
	processOnly bool
	facts       terminal.PaneFacts
	output      string
	err         error
}

func (p *reportPane) Capabilities() terminal.Capabilities {
	return terminal.Capabilities{AgentIdentity: !p.processOnly}
}

func (p *reportPane) Executable() string { return "go" }
func (p *reportPane) PaneFacts(context.Context, terminal.Conn, string) (terminal.PaneFacts, error) {
	return p.facts, p.err
}
func (p *reportPane) ReadOutput(context.Context, terminal.Conn, string) (string, error) {
	return p.output, nil
}

func TestAutoDismissReportWait(t *testing.T) {
	session := launch.AgentSession{Agent: "claude", Reference: "session-1"}
	for _, mode := range []string{"status", "idle-with-question", "process", "stale-report", "busy-process", "blocked", "failed", "mismatch"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				p := &reportPane{facts: terminal.PaneFacts{Agent: "claude", AgentSession: "session-1", AgentStatus: "working"}}
				switch mode {
				case "process", "stale-report", "busy-process":
					p.processOnly = true
					p.facts = terminal.PaneFacts{Dead: "0", InMode: "0", Command: "claude", SessionMarker: "session-1"}
					p.output = "done (other-task)"
					if mode == "stale-report" {
						p.output = "Earlier message: done (this-task)"
					}
					if mode == "busy-process" {
						p.facts.AgentStatus = "working"
					}
				case "idle-with-question":
					p.facts.AgentStatus = "idle"
					p.output = "Close the GitHub issue?"
				case "blocked":
					p.facts.AgentStatus = "blocked"
				case "failed":
					p.err = errors.New("probe failed")
				case "mismatch":
					p.facts.AgentSession = "session-2"
				}
				done := make(chan error, 1)
				go func() { done <- waitForReport(t.Context(), p, terminal.Address{Pane: "t8"}, session, "this-task") }()
				synctest.Wait()
				if mode == "mismatch" || mode == "failed" {
					if err := <-done; err == nil || errors.Is(err, context.DeadlineExceeded) {
						t.Fatalf("expected immediate refusal, got %v", err)
					}
					return
				}
				busy := mode == "status" || mode == "busy-process" || mode == "blocked"
				if busy {
					p.output += "\ndone (this-task)"
				}
				time.Sleep(5 * time.Second)
				synctest.Wait()
				select {
				case err := <-done:
					t.Fatalf("dismissed before report: %v", err)
				default:
				}
				if mode == "blocked" {
					if err := <-done; !errors.Is(err, context.DeadlineExceeded) {
						t.Fatalf("expected timeout, got %v", err)
					}
					return
				}
				if busy {
					p.facts.AgentStatus = "idle"
				} else {
					p.output += "\ndone (this-\ntask)"
				}
				if err := <-done; err != nil {
					t.Fatal(err)
				}
			})
		})
	}
}

func TestAutoDismissUsesManualDismissReceipt(t *testing.T) {
	d := newRemoteDismiss(t, "auto-dismiss")
	d.retain(t, nil)
	t.Setenv("KANBAN_HERDR_AGENT_OUTPUT", "done ("+d.task+")")
	bindDismissProcess(t, dismissClaim, "")
	t.Setenv(process.EnvAutoDismiss, "wait/"+dismissClaim)
	if code, _, stderr := d.run(t); code != 0 || !d.terminalLog("close") || d.receiptPhase(t) != "complete" {
		t.Fatalf("automatic dismissal: %d %s", code, stderr)
	}
	bindDismissProcess(t, "", "")
	t.Setenv(process.EnvAutoDismiss, "")
	if code, _, stderr := d.run(t); code != 0 || len(d.receipts(t)) != 1 {
		t.Fatalf("manual replay: %d %s", code, stderr)
	}
}
