package takeover

import (
	"context"
	"strings"
	"time"

	"github.com/dualface/kander/v2/internal/launch"
	"github.com/dualface/kander/v2/internal/probe"
	"github.com/dualface/kander/v2/internal/terminal"
)

const reportWait = 5 * time.Minute

func waitForReport(ctx context.Context, backend terminal.Backend, address terminal.Address, session launch.AgentSession, task string) error {
	program, err := lookPath(backend.Executable())
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, reportWait)
	defer cancel()
	conn := probeConn(program)
	signal := "done(" + task + ")"
	initialCount := -1
	ready := false
	for {
		check, finish := context.WithTimeout(ctx, probe.DefaultCommandTimeout)
		pane, err := backend.PaneFacts(check, conn, address.Pane)
		if err == nil && !pane.Gone {
			err = sameWorkerPane(check, backend, pane, session, nil)
		}
		if err != nil || pane.Gone {
			finish()
			return err
		}
		idle := pane.AgentStatus == "idle" || pane.AgentStatus == "done"
		if pane.AgentStatus == "" {
			idle = !backend.Capabilities().AgentIdentity || pane.MatchAgent(session.Agent) == terminal.AgentUnreported
		}
		if idle || initialCount < 0 {
			output, readErr := backend.ReadOutput(check, conn, address.Pane)
			if readErr != nil {
				finish()
				return readErr
			}
			count := strings.Count(strings.Join(strings.Fields(output), ""), signal)
			if initialCount < 0 {
				initialCount = count
			}
			idle = idle && count > initialCount
		}
		finish()
		if ready && idle {
			return nil
		}
		ready = idle
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
}
