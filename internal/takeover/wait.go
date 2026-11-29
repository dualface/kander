package takeover

import (
	"context"
	"strings"
	"time"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/launch"
	"github.com/dualface/kander/v2/internal/probe"
	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/terminal"
)

// waitProbeError renders a failed pane probe while waiting for the agent to
// exit: a run failure keeps its original error, a response failure keeps the
// diagnostics of the wait loop.
func waitProbeError(err error) error {
	commandErr, ok := terminal.AsCommandError(err)
	if !ok {
		return err
	}
	switch commandErr.Kind {
	case terminal.KindExec:
		return commandErr.Cause
	case terminal.KindExit:
		return takeoverError("takeover.failed_to_probe_the_pane_while_waiting_for_the", commandErr.Detail())
	case terminal.KindNotJSON:
		return &probe.Error{Message: config.Text(commandErr.Cause.Error(), commandErr.Cause.Error())}
	case terminal.KindNotObject, terminal.KindMissingResult:
		return &probe.Error{Message: config.Text("probe.herdr_response_is_missing_result")}
	default:
		return takeoverError("takeover.herdr_pane_get_returned_an_invalid_response")
	}
}

// waitRunner runs one pane probe of the exit wait, bounded by budget, with process.Environ.
func waitRunner(budget time.Duration) terminal.Runner {
	return func(_ context.Context, name string, args []string) (probe.Result, error) {
		ctx, cancel := probe.TimeoutContext(budget)
		defer cancel()
		return probe.CaptureContextEnv(ctx, name, args, process.Environ())
	}
}

// agentWaitExit waits for the agent of session to leave its pane, with the
// agent definition read through lookup; a nil lookup reads it with
// config.LoadAgent.
func agentWaitExit(backend terminal.Backend, program string, address terminal.Address, session launch.AgentSession, timeout float64, lookup config.AgentLookup) (paneExists bool, err error) {
	tabID, paneID := address.Container, address.Pane
	deadline := nowFn().Add(time.Duration(timeout * float64(time.Second)))
	for {
		remaining := deadline.Sub(nowFn())
		if remaining <= 0 {
			return false, takeoverError("takeover.timed_out_waiting_for_the_agent_to_exit", paneID)
		}
		// Only the pane get command is bounded by the remaining budget: a
		// response that arrived in time is classified even if the budget
		// expires while it is parsed.
		conn := terminal.Conn{Program: program, Run: waitRunner(remaining)}
		pane, probeErr := backend.PaneFacts(context.Background(), conn, paneID)
		if probeErr != nil {
			return false, waitProbeError(probeErr)
		}
		if pane.Gone {
			topology, listErr := backend.Topology(context.Background(), probeConn(program), address)
			if listErr != nil {
				return false, listErr
			}
			if len(topology.Panes) > 0 {
				return false, takeoverError(
					"takeover.the_target_herdr_pane_disappeared_while_its_tab_still", tabID, strings.Join(topology.Panes, ","),
				)
			}
			return false, nil
		}
		if pane.Container != tabID {
			return false, takeoverError(
				"takeover.the_herdr_pane_moved_to_another_tab_while_waiting", tabID, orNA(pane.Container),
			)
		}
		match := pane.MatchAgentWith(session.Agent, lookup)
		if match == terminal.AgentDiffers && pane.ReportedAgent() == "" {
			if err := validateAgentContainer(backend, program, address, pane); err != nil {
				return false, err
			}
			return true, nil
		}
		if match == terminal.AgentDiffers {
			return false, takeoverError(
				"takeover.the_pane_changed_to_another_agent_while_waiting_for", session.Agent, pane.ReportedAgent(),
			)
		}
		if match == terminal.AgentUnreported && pane.AgentSession == "" {
			// The session marker is the whole identity of an agent that does
			// not report; with the marker cleared the agent left its pane.
			if err := validateAgentContainer(backend, program, address, pane); err != nil {
				return false, err
			}
			return true, nil
		}
		if match == terminal.AgentUndecided {
			// The pane reports no program status at the moment; the agent
			// has not exited, so keep waiting.
			if remaining := deadline.Sub(nowFn()); remaining > 0 {
				sleepFn(min(pollInterval, remaining))
			}
			continue
		}
		if session.Reference == "" {
			return false, takeoverError(
				"takeover.the_pane_session_changed_while_waiting_for_exit_task", orNA(session.Reference), orNA(pane.AgentSession),
			)
		}
		mctx, cancel := probe.WithDefaultTimeout(context.Background())
		verdict, detail := terminal.MatchAgentSessionWith(mctx, lookup, session.Agent, pane.AgentSessionKind, pane.AgentSession, session.Reference)
		cancel()
		switch verdict {
		case terminal.SessionMatches:
		case terminal.SessionUncertain:
			return false, takeoverError(
				"takeover.the_pane_session_uncertain_while_waiting_for_exit", detail,
			)
		default:
			return false, takeoverError(
				"takeover.the_pane_session_changed_while_waiting_for_exit_task", orNA(session.Reference), orNA(pane.AgentSession),
			)
		}
		remaining = deadline.Sub(nowFn())
		if remaining > 0 {
			d := pollInterval
			if remaining < d {
				d = remaining
			}
			sleepFn(d)
		}
	}
}

// processWaitExit waits for the agent process of session to leave its pane,
// with the agent definition read through lookup; a nil lookup reads it with
// config.LoadAgent.
func processWaitExit(backend terminal.Backend, program string, address terminal.Address, session launch.AgentSession, timeout float64, lookup config.AgentLookup) (windowExists bool, err error) {
	paneID, windowID := address.Pane, address.Container
	deadline := nowFn().Add(time.Duration(timeout * float64(time.Second)))
	expected, err := agentCommandName(lookup, session.Agent)
	if err != nil {
		return false, err
	}
	for {
		remaining := deadline.Sub(nowFn())
		if remaining <= 0 {
			return false, takeoverError("takeover.timed_out_waiting_for_the_agent_to_exit", paneID)
		}
		facts, probeErr := paneFacts(backend, program, paneID, remaining)
		if probeErr != nil {
			return false, probeErr
		}
		if facts.Gone {
			exists, existsErr := backend.ContainerExists(context.Background(), probeConn(program), address)
			if existsErr != nil {
				return false, existsErr
			}
			if !exists {
				return false, nil
			}
			return false, takeoverError(
				"takeover.the_target_tmux_pane_disappeared_while_its_window_still", paneID, windowID,
			)
		}
		if facts.Dead == "1" {
			if err := validateProcessContainer(backend, program, address); err != nil {
				return false, err
			}
			return backend.ContainerExists(context.Background(), probeConn(program), address)
		}
		if facts.Dead != "0" {
			return false, takeoverError(
				"takeover.tmux_pane_returned_an_invalid_dead_state", orNA(facts.Dead),
			)
		}
		if facts.Command != expected {
			return false, takeoverError(
				"takeover.the_tmux_foreground_process_changed_while_waiting_for_exit", expected, orNA(facts.Command),
			)
		}
		if session.Reference == "" || facts.SessionMarker != session.Reference {
			return false, takeoverError(
				"takeover.the_tmux_pane_session_changed_while_waiting_for_exit", orNA(session.Reference), orNA(facts.SessionMarker),
			)
		}
		if err := validateProcessContainer(backend, program, address); err != nil {
			return false, err
		}
		remaining = deadline.Sub(nowFn())
		if remaining > 0 {
			d := pollInterval
			if remaining < d {
				d = remaining
			}
			sleepFn(d)
		}
	}
}
