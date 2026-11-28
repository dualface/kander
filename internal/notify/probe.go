package notify

import (
	"context"
	"errors"
	"time"

	"github.com/dualface/kander/v2/internal/liveness"
	"github.com/dualface/kander/v2/internal/probe"
	"github.com/dualface/kander/v2/internal/terminal"
)

// TargetProbe is the probe of a direct-delivery target: ready / busy / stale / fallback.
// Session marks a probe that failed on the pane's session identity: a
// reported session that differs or cannot be verified, or a session marker
// that is missing or differs.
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

// AgentNotifyTarget validates that an existing pane of an agent-aware backend
// accepts direct delivery (idle/done + matching identity). An agent that does
// not report on a program status terminal has no status to check: its
// matching session marker alone accepts the delivery.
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

// matchSession resolves the reported pane session identity against the card
// reference within the default probe budget. The marker is the only identity
// of an agent that does not report, so without a card reference such a pane
// stays uncertain instead of differing.
func matchSession(session liveness.TaskSession, pane terminal.PaneFacts, match terminal.AgentMatch) (terminal.SessionMatch, string) {
	if match == terminal.AgentUnreported && session.Reference == "" {
		return terminal.SessionUncertain, t("program_status.unreported_without_session")
	}
	ctx, cancel := probe.WithDefaultTimeout(context.Background())
	defer cancel()
	return terminal.MatchAgentSessionWith(ctx, session.Lookup, session.Agent, pane.AgentSessionKind, pane.AgentSession, session.Reference)
}

// AgentNotifyProbe classifies an agent-aware target: stale / busy / ready. A
// mismatched identity is stale; only a status refused by acceptsDelivery is
// busy and retried. An agent that does not report is ready once its session
// marker matches.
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
		// Nothing is delivered before the pane reports its program status;
		// the wait loop retries until it does or the timeout ends.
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
	// An agent that does not report has no status; the marker proved it, and
	// the delivery does not wait for idle, as on a process pane.
	if match != terminal.AgentUnreported && !acceptsDelivery(pane.AgentStatus) {
		return TargetProbe{State: "busy", Detail: t(
			"notify.pane_status_does_not_accept_delivery", paneID, orNA(pane.AgentStatus),
		)}
	}
	return TargetProbe{State: "ready"}
}

// acceptsDelivery reports whether an agent status takes a direct delivery. A
// working agent queues the prompt and handles it later; blocked (possibly a
// permission or confirmation dialog) and unknown states are still refused.
func acceptsDelivery(status string) bool {
	return status == "idle" || status == "done" || status == "working"
}

// ExplicitPaneTarget resolves the container of a --pane override, without
// stale-address reverse lookup.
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

func agentCommandName(session liveness.TaskSession) (string, error) {
	definition, err := session.Lookup.Agent(session.Agent)
	return definition.ProcessName, err
}

// ProcessNotifyTarget validates that an existing pane identified by its
// foreground process and session marker accepts direct delivery.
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
	expected, err := agentCommandName(session)
	if err != nil {
		return err
	}
	if facts.Command != expected {
		return notifyError(
			"launch.tmux_foreground_process_mismatch_expected_actual", expected, orNA(facts.Command),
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

// ProcessNotifyProbe classifies a process-identified target. A missing marker
// is fallback (no direct-delivery channel), a mismatched one is stale.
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
	expected, err := agentCommandName(session)
	if err != nil {
		return TargetProbe{State: "fallback", Detail: err.Error()}
	}
	if facts.Command != expected {
		return TargetProbe{State: "stale", Detail: t(
			"launch.tmux_foreground_process_mismatch_expected_actual", expected, orNA(facts.Command),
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

// notifyProbe dispatches to the probe matching the backend capabilities.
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
