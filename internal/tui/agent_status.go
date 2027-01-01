package tui

import (
	"context"
	"strings"
	"time"
	"unicode"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/dualface/kander/v2/internal/liveness"
	"github.com/dualface/kander/v2/internal/terminal"
)

const agentStatusInterval = 5 * time.Second

type agentClass int

const (
	agentUnknown agentClass = iota
	agentWorking
	agentBlocked
	agentWaiting
	agentLost
	agentUnreported
)

var agentClassGlyphs = map[agentClass]string{
	agentWorking:    "◐",
	agentBlocked:    "!",
	agentWaiting:    "○",
	agentLost:       "×",
	agentUnreported: "◌",
	agentUnknown:    "?",
}

var agentClassLabels = map[agentClass]string{
	agentWorking:    "tui.agent_status_working",
	agentBlocked:    "tui.agent_status_blocked",
	agentWaiting:    "tui.agent_status_waiting",
	agentLost:       "tui.agent_status_lost",
	agentUnreported: "tui.agent_status_unreported",
	agentUnknown:    "tui.agent_status_unknown",
}

type agentStatus struct {
	class    agentClass
	window   string
	detail   string
	observed time.Time
}

type agentStatusTracker struct {
	statuses map[string]agentStatus
	seq      uint64
	inFlight uint64
	cancel   context.CancelFunc
	queued   bool
	last     time.Time
}

type agentStatusResult struct {
	seq     uint64
	inputs  []liveness.AgentStatusInput
	reports []liveness.Report
}

func observeAgentStatus(ctx context.Context, inputs []liveness.AgentStatusInput) []liveness.Report {
	return liveness.ObserveAgentStatus(ctx, inputs, liveness.BatchOptions{})
}

func agentClassOf(report liveness.Report) agentClass {
	switch report.Status {
	case liveness.Stopped:
		return agentLost
	case liveness.Alive:
		switch report.RuntimeState {
		case "working":
			return agentWorking
		case "blocked":
			return agentBlocked
		case "idle", "done":
			return agentWaiting
		case liveness.RuntimeUnreported:
			return agentUnreported
		}
	}
	return agentUnknown
}

func agentObservable(task Task) bool {
	if task.State != "working" && task.State != "review" {
		return false
	}
	backend, _, ok := terminal.ParseWindow(task.Window)
	return ok && backend.Capabilities().AgentIdentity
}

func (a *App) agentStatusTick() {
	if a.Now().Sub(a.agents.last) >= agentStatusInterval {
		a.agents.queued = true
	}
}

func (a *App) requestAgentStatus() {
	a.agents.queued = true
}

func (a *App) agentStatusInputs() []liveness.AgentStatusInput {
	var inputs []liveness.AgentStatusInput
	for _, task := range a.Model.Tasks {
		if agentObservable(task) {
			inputs = append(inputs, liveness.AgentStatusInput{TaskID: task.TaskID, Session: task.Session, Window: task.Window})
		}
	}
	return inputs
}

func (a *App) takeAgentStatus() tea.Cmd {
	if !a.agents.queued || a.agents.inFlight != 0 || a.ObserveAgents == nil {
		return nil
	}
	a.agents.queued = false
	inputs := a.agentStatusInputs()
	if len(inputs) == 0 {
		a.agents.statuses = nil
		return nil
	}
	a.agents.last = a.Now()
	a.agents.seq++
	seq := a.agents.seq
	a.agents.inFlight = seq
	ctx, cancel := context.WithCancel(context.Background())
	a.agents.cancel = cancel
	observe := a.ObserveAgents
	return func() tea.Msg {
		return workMsg{payload: agentStatusResult{seq: seq, inputs: inputs, reports: observe(ctx, inputs)}}
	}
}

func (a *App) applyAgentStatus(result agentStatusResult) {
	if result.seq != a.agents.inFlight {
		return
	}
	a.agents.inFlight = 0
	a.agents.cancel = nil
	statuses := make(map[string]agentStatus, len(result.inputs))
	for index, input := range result.inputs {
		if index >= len(result.reports) {
			break
		}
		report := result.reports[index]
		statuses[input.TaskID] = agentStatus{
			class: agentClassOf(report), window: input.Window,
			detail: sanitizeAgentDetail(report.Detail), observed: report.ObservedAt,
		}
	}
	a.agents.statuses = statuses
}

func (a *App) cancelAgentStatus() {
	if a.agents.cancel != nil {
		a.agents.cancel()
		a.agents.cancel = nil
	}
	a.agents.inFlight = 0
	a.agents.queued = false
	a.agents.seq++
}

func sanitizeAgentDetail(detail string) string {
	plain := ansi.Strip(detail)
	plain = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, plain)
	return strings.Join(strings.Fields(plain), " ")
}

func serverAgentStatusFor(task Task) (agentStatus, bool) {
	if task.State != "working" && task.State != "review" {
		return agentStatus{}, false
	}
	if task.ClaimStatus == "lost" {
		detail := t("remote.error_lease_invalid")
		if task.AgentObservation != nil {
			detail = task.AgentObservation.Reason
		}
		return agentStatus{class: agentLost, window: task.Window, detail: sanitizeAgentDetail(detail)}, true
	}
	if agent := task.AgentObservation; agent != nil {
		observed, _ := time.Parse(time.RFC3339Nano, agent.ObservedAt)
		return agentStatus{class: agentClassOf(liveness.Report{Status: agent.Status, RuntimeState: agent.RuntimeState}), window: task.Window, detail: sanitizeAgentDetail(agent.Reason), observed: observed}, true
	}
	return agentStatus{}, false
}

func (a *App) agentStatusFor(task Task) (agentStatus, bool) {
	if status, ok := serverAgentStatusFor(task); ok {
		return status, true
	}
	if task.State != "working" && task.State != "review" {
		return agentStatus{}, false
	}

	status, ok := a.agents.statuses[task.TaskID]
	if !ok || status.window != task.Window || (task.State != "working" && task.State != "review") {
		return agentStatus{}, false
	}
	return status, true
}

func agentClassColor(p palette, class agentClass) lipgloss.Color {
	switch class {
	case agentWorking:
		return p.OK
	case agentBlocked, agentLost:
		return p.Warn
	case agentWaiting:
		return p.Accent
	case agentUnreported:
		return p.Base
	}
	return p.Dim
}

func (a *App) blockedCount(tasks []Task) int {
	return a.boardPane().blockedCount(tasks)
}

func (a *App) agentStatusLine(task Task) string {
	status, ok := a.agentStatusFor(task)
	if !ok {
		return ""
	}
	observed := ""
	if !status.observed.IsZero() {
		observed = status.observed.Local().Format("15:04:05")
	}
	return t("tui.agent_status_line", agentClassGlyphs[status.class], t(agentClassLabels[status.class]), observed, status.detail)
}

func agentStatusHelpEntries() []helpEntry {
	entries := make([]helpEntry, 0, len(agentClassGlyphs))
	for _, class := range []agentClass{agentWorking, agentBlocked, agentWaiting, agentLost, agentUnreported, agentUnknown} {
		entries = append(entries, helpEntry{agentClassGlyphs[class], t(agentClassLabels[class])})
	}
	return entries
}
