package notify

import (
	"context"
	"errors"
	"time"

	"github.com/dualface/kander/v2/internal/liveness"
	"github.com/dualface/kander/v2/internal/probe"
	"github.com/dualface/kander/v2/internal/terminal"
)

type TargetProbe struct {
	State   string
	Detail  string
	Session bool
}

func probeConn(program string) terminal.Conn {
	return terminal.Conn{Program: program, Run: terminal.ProbeRunner}
}

func paneFactsWithin(backend terminal.Backend, program, paneID string, timeout time.Duration) (terminal.PaneFacts, error) {
	ctx, cancel := probe.TimeoutContext(timeout)
	defer cancel()
	return backend.PaneFacts(ctx, probeConn(program), paneID)
}

func agentPane(backend terminal.Backend, program, paneID string) (terminal.PaneFacts, error) {
	facts, err := paneFactsWithin(backend, program, paneID, 0)
	if err != nil {
		return terminal.PaneFacts{}, err
	}
	if facts.Gone {
		return terminal.PaneFacts{}, notifyError(
			"launch.pane_does_not_exist", paneID, facts.GoneDetail,
		)
	}
	return facts, nil
}

func AgentNotifyTarget(backend terminal.Backend, program, paneID string, session liveness.TaskSession) (terminal.PaneFacts, error) {
	pane, err := agentPane(backend, program, paneID)
	if err != nil {
		return terminal.PaneFacts{}, err
	}
	match := pane.MatchAgentWith(session.Agent, session.Lookup)
	switch match {
	case terminal.AgentDiffers:
		return terminal.PaneFacts{}, notifyError(
			"notify.agent_mismatch_task_pane", session.Agent, orNA(pane.ReportedAgent()),
		)
	case terminal.AgentUndecided:
		return terminal.PaneFacts{}, notifyError("program_status.pane_unreported", paneID)
	}
	if match != terminal.AgentUnreported && pane.AgentStatus != "idle" && pane.AgentStatus != "done" {
		return terminal.PaneFacts{}, notifyError(
			"notify.pane_status_does_not_accept_delivery", paneID, orNA(pane.AgentStatus),
		)
	}
	verdict, detail := matchSession(session, pane, match)
	switch verdict {
	case terminal.SessionDiffers:
		return terminal.PaneFacts{}, notifyError(
			"notify.session_mismatch_task_pane", session.Reference, orNA(pane.AgentSession),
		)
	case terminal.SessionUncertain:
		return terminal.PaneFacts{}, &UncertainError{Message: t(
			"notify.session_uncertain_task_pane", detail,
		)}
	}
	return pane, nil
}

func matchSession(session liveness.TaskSession, pane terminal.PaneFacts, match terminal.AgentMatch) (terminal.SessionMatch, string) {
	if match == terminal.AgentUnreported && session.Reference == "" {
		return terminal.SessionUncertain, t("program_status.unreported_without_session")
	}
	ctx, cancel := probe.WithDefaultTimeout(context.Background())
	defer cancel()
	return terminal.MatchAgentSessionWith(ctx, session.Lookup, session.Agent, pane.AgentSessionKind, pane.AgentSession, session.Reference)
}

func AgentNotifyProbe(backend terminal.Backend, program, paneID string, session liveness.TaskSession, timeout time.Duration) TargetProbe {
	pane, err := paneFactsWithin(backend, program, paneID, timeout)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return TargetProbe{State: "busy", Detail: t("notify.target_probe_timed_out")}
		}
		return TargetProbe{State: "stale", Detail: err.Error()}
	}
	if pane.Gone {
		return TargetProbe{State: "stale", Detail: t(
			"launch.pane_does_not_exist", paneID, pane.GoneDetail,
		)}
	}
	match := pane.MatchAgentWith(session.Agent, session.Lookup)
	switch match {
	case terminal.AgentDiffers:
		return TargetProbe{State: "stale", Detail: t(
			"notify.agent_mismatch_task_pane", session.Agent, orNA(pane.ReportedAgent()),
		)}
	case terminal.AgentUndecided:
		return TargetProbe{State: "busy", Detail: t("program_status.pane_unreported", paneID)}
	}
	verdict, detail := matchSession(session, pane, match)
	switch verdict {
	case terminal.SessionDiffers:
		return TargetProbe{State: "stale", Session: true, Detail: t(
			"notify.session_mismatch_task_pane", session.Reference, orNA(pane.AgentSession),
		)}
	case terminal.SessionUncertain:
		return TargetProbe{State: "uncertain", Session: true, Detail: t(
			"notify.session_uncertain_task_pane", detail,
		)}
	}
	if match != terminal.AgentUnreported && !acceptsDelivery(pane.AgentStatus) {
		return TargetProbe{State: "busy", Detail: t(
			"notify.pane_status_does_not_accept_delivery", paneID, orNA(pane.AgentStatus),
		)}
	}
	return TargetProbe{State: "ready"}
}

func acceptsDelivery(status string) bool {
	return status == "idle" || status == "done" || status == "working"
}

func ExplicitPaneTarget(backend terminal.Backend, program, paneID string) (container, resolvedPane string, err error) {
	pane, err := agentPane(backend, program, paneID)
	if err != nil {
		return "", "", err
	}
	if pane.Container == "" {
		return "", "", notifyError(
			"notify.pane_has_no_usable_tab_id", paneID,
		)
	}
	return pane.Container, paneID, nil
}

func ProcessNotifyTarget(backend terminal.Backend, program, paneID string, session liveness.TaskSession) error {
	facts, err := paneFactsWithin(backend, program, paneID, 0)
	if err != nil {
		return err
	}
	if facts.Gone {
		return notifyError(
			"launch.tmux_pane_does_not_exist", paneID, facts.GoneDetail,
		)
	}
	if facts.Dead != "0" {
		return notifyError("launch.tmux_pane_is_dead", paneID)
	}
	if facts.InMode != "0" {
		return notifyError("launch.tmux_pane_is_in_copy_mode", paneID)
	}
	definition, err := session.Lookup.Agent(session.Agent)
	if err != nil {
		return err
	}
	if !definition.MatchesProcessName(facts.Command) {
		return notifyError(
			"launch.tmux_foreground_process_mismatch_expected_actual", definition.ProcessName, orNA(facts.Command),
		)
	}
	if facts.SessionMarker == "" {
		return notifyError("launch.tmux_pane_has_no_session_marker", paneID)
	}
	if facts.SessionMarker != session.Reference {
		return notifyError(
			"launch.tmux_session_mismatch_task_pane", session.Reference, facts.SessionMarker,
		)
	}
	return nil
}

func ProcessNotifyProbe(backend terminal.Backend, program, paneID string, session liveness.TaskSession, timeout time.Duration) TargetProbe {
	facts, err := paneFactsWithin(backend, program, paneID, timeout)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return TargetProbe{State: "busy", Detail: t("notify.target_probe_timed_out")}
		}
		return TargetProbe{State: "stale", Detail: err.Error()}
	}
	if facts.Gone {
		return TargetProbe{State: "stale", Detail: t(
			"launch.tmux_pane_does_not_exist", paneID, facts.GoneDetail,
		)}
	}
	if facts.Dead != "0" {
		return TargetProbe{State: "stale", Detail: t("launch.tmux_pane_is_dead", paneID)}
	}
	definition, err := session.Lookup.Agent(session.Agent)
	if err != nil {
		return TargetProbe{State: "fallback", Detail: err.Error()}
	}
	if !definition.MatchesProcessName(facts.Command) {
		return TargetProbe{State: "stale", Detail: t(
			"launch.tmux_foreground_process_mismatch_expected_actual", definition.ProcessName, orNA(facts.Command),
		)}
	}
	if facts.SessionMarker == "" {
		return TargetProbe{State: "fallback", Session: true, Detail: t(
			"launch.tmux_pane_has_no_session_marker", paneID,
		)}
	}
	if facts.SessionMarker != session.Reference {
		return TargetProbe{State: "stale", Session: true, Detail: t(
			"launch.tmux_session_mismatch_task_pane", session.Reference, facts.SessionMarker,
		)}
	}
	if facts.InMode != "0" {
		return TargetProbe{State: "busy", Detail: t(
			"launch.tmux_pane_is_in_copy_mode", paneID,
		)}
	}
	return TargetProbe{State: "ready"}
}

func notifyProbe(backend terminal.Backend, program, paneID string, session liveness.TaskSession, timeout time.Duration) TargetProbe {
	if backend.Capabilities().AgentIdentity {
		return AgentNotifyProbe(backend, program, paneID, session, timeout)
	}
	return ProcessNotifyProbe(backend, program, paneID, session, timeout)
}

func orNA(v string) string {
	if v == "" {
		return "N/A"
	}
	return v
}
