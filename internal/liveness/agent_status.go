package liveness

import (
	"context"
	"errors"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/probe"
	"github.com/dualface/kander/v2/internal/terminal"
	"github.com/dualface/kander/v2/internal/worker"
)

func init() { worker.ObserveAgent = observeWorkerAgent }

type AgentStatusInput struct {
	TaskID  string
	Session string
	Window  string
	Lookup  config.AgentLookup
}

var resolveWindow = terminal.ParseWindow

type agentTarget struct {
	index   int
	entry   board.Entry
	session TaskSession
	backend terminal.Backend
	address terminal.Address
	process bool
}

func ObserveAgentStatus(ctx context.Context, inputs []AgentStatusInput, options BatchOptions) []Report {
	options = options.normalize()
	ctx, cancel := context.WithTimeout(ctx, options.Budget)
	defer cancel()
	reports := make([]Report, len(inputs))
	groups, order, probes := groupAgentTargets(inputs, reports)
	for _, name := range order {
		probes = append(probes, observeBackend(ctx, groups[name], reports)...)
	}
	probePanes(ctx, probes, reports, options.Concurrency)
	observed := time.Now().UTC()
	for index := range reports {
		reports[index].ObservedAt = observed
		reports[index].ObservationValid = reports[index].Status != Unknown
	}
	return reports
}

func groupAgentTargets(inputs []AgentStatusInput, reports []Report) (map[string][]agentTarget, []string, []agentTarget) {
	groups := map[string][]agentTarget{}
	var order []string
	var processes []agentTarget
	for index, input := range inputs {
		entry := board.Entry{TaskID: input.TaskID}
		session := ParseSessionValue(input.Session)
		if session == nil {
			reports[index] = report(entry, nil, Unknown, "unknown", input.Window, t("liveness.missing_or_invalid_session_metadata"), "")
			continue
		}
		backend, address, ok := resolveWindow(input.Window)
		if !ok {
			reports[index] = report(entry, session, Unknown, "unknown", input.Window, t("liveness.window_metadata_is_empty_or_invalid"), "")
			continue
		}
		session.Lookup = input.Lookup
		target := agentTarget{index: index, entry: entry, session: *session, backend: backend, address: address}
		if caps := backend.Capabilities(); !caps.AgentIdentity {
			if caps.ForegroundProcess {
				target.process = true
				processes = append(processes, target)
				continue
			}
			reports[index] = report(entry, session, Unknown, input.Window, input.Window, t("liveness.this_launcher_has_no_probeable_address"), "")
			continue
		}
		name := backend.Name()
		if _, seen := groups[name]; !seen {
			order = append(order, name)
		}
		groups[name] = append(groups[name], target)
	}
	return groups, order, processes
}

func observeBackend(ctx context.Context, group []agentTarget, reports []Report) []agentTarget {
	backend := group[0].backend
	program, err := lookPath(backend.Executable())
	if err != nil {
		for _, target := range group {
			reports[target.index] = report(target.entry, &target.session, Unknown, backend.Name(), target.address.Container,
				t("terminal.executable_not_in_path", backend.Executable()), "")
		}
		return nil
	}
	lister, ok := backend.(terminal.AgentLister)
	if !ok {
		return group
	}
	panes, err := lister.AgentList(ctx, terminal.Conn{Program: program, Run: terminal.ProbeRunner})
	if errors.Is(err, terminal.ErrUnsupported) {
		return group
	}
	if err != nil {
		for _, target := range group {
			reports[target.index] = report(target.entry, &target.session, Unknown, backend.Name(), target.address.Container, probe.FailureDetail(err), "")
		}
		return nil
	}
	listed := make(map[string]terminal.PaneFacts, len(panes))
	for _, pane := range panes {
		listed[pane.Pane] = pane.Facts()
	}
	var missing []agentTarget
	for _, target := range group {
		facts, ok := listed[target.address.Pane]
		if !ok {
			missing = append(missing, target)
			continue
		}
		reports[target.index] = classifyAgentFacts(ctx, target.entry, target.session, backend, target.address, program, facts, staleSearch{})
	}
	return missing
}

func probePanes(ctx context.Context, targets []agentTarget, reports []Report, concurrency int) {
	runWorkerPool(ctx, concurrency, len(targets), func(i int) {
		target := targets[i]
		if err := ctx.Err(); err != nil {
			reports[target.index] = report(target.entry, &target.session, Unknown, target.backend.Name(), target.address.Container,
				t("liveness.batch_not_observed", probe.FailureDetail(err)), "")
			return
		}
		if target.process {
			reports[target.index] = classifyProcessPane(ctx, target.entry, target.session, target.backend, target.address, staleSearch{})
			return
		}
		reports[target.index] = classifyAgentPane(ctx, target.entry, target.session, target.backend, target.address, staleSearch{})
	}, nil)
}

func ObserveListAgents(ctx context.Context, requests []board.AgentStatusRequest) []board.ListAgent {
	inputs := make([]AgentStatusInput, len(requests))
	for index, request := range requests {
		inputs[index] = AgentStatusInput{TaskID: request.TaskID, Session: request.Session, Window: request.Window}
	}
	reports := ObserveAgentStatus(ctx, inputs, BatchOptions{})
	agents := make([]board.ListAgent, len(reports))
	for index, report := range reports {
		agents[index] = board.ListAgent{
			Status:       report.Status,
			RuntimeState: report.RuntimeState,
			Reason:       report.Detail,
			ObservedAt:   report.ObservedAt.UTC().Format(time.RFC3339),
			Valid:        report.ObservationValid,
		}
	}
	return agents
}

func observeWorkerAgent(ctx context.Context, address worker.AgentAddress) api.AgentObservation {
	input := AgentStatusInput{Window: address.Window, Session: address.Session}
	reports := ObserveAgentStatus(ctx, []AgentStatusInput{input}, BatchOptions{Budget: 2 * time.Second, Concurrency: 1})
	report := reports[0]
	status := "unknown"
	switch report.Status {
	case Alive, AliveOrphaned:
		status = "alive"
	case Stopped, IdentityMismatch:
		status = "stopped"
	}
	return api.AgentObservation{Status: status, Reason: report.Detail, RuntimeState: report.RuntimeState}
}
