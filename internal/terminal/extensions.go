package terminal

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/probe"
)

type AgentPane struct {
	Pane             string
	Agent            string
	AgentStatus      string
	AgentSession     string
	AgentSessionKind string
	SessionMarker    string
	AgentApp         string
	ProgramStatus    bool
}

func (p AgentPane) Facts() PaneFacts {
	facts := PaneFacts{Agent: p.Agent, AgentStatus: p.AgentStatus, AgentSession: p.AgentSession, AgentSessionKind: p.AgentSessionKind, SessionMarker: p.SessionMarker}
	if p.ProgramStatus {
		facts = programStatusFacts(facts, p.AgentApp)
	}
	return facts
}

type AgentLister interface {
	AgentList(context.Context, Conn) ([]AgentPane, error)
}

func (b *DeclarativeBackend) AgentList(ctx context.Context, conn Conn) ([]AgentPane, error) {
	op, ok := b.op(OpAgentList)
	if !ok {
		return nil, ErrUnsupported
	}
	ctx, cancel := probe.WithDefaultTimeout(ctx)
	defer cancel()
	e := b.newExecution(ctx, conn, b.getenv, map[string]string{})
	if _, err := e.runOp(op); err != nil {
		return nil, err
	}
	rows, err := e.scanRows(op.Rows, nil)
	if err != nil {
		return nil, err
	}
	panes := make([]AgentPane, 0, len(rows))
	seen := make(map[string]bool, len(rows))
	for _, row := range rows {
		if seen[row["pane"]] {
			return nil, errors.New(config.Text("terminal.agent_list_duplicate_pane", row["pane"]))
		}
		seen[row["pane"]] = true
		panes = append(panes, AgentPane{
			Pane: row["pane"], Agent: row["agent"], AgentStatus: row["agent_status"],
			AgentSession: row["agent_session"], AgentSessionKind: row["agent_session_kind"],
			SessionMarker: row["session_marker"], AgentApp: row["agent_app"], ProgramStatus: b.def.Capabilities.ProgramStatus,
		})
	}
	return panes, nil
}

type PaneDirectoryReader interface {
	PaneDirectory(ctx context.Context, conn Conn, pane string) (string, error)
}

func (b *DeclarativeBackend) PaneDirectory(ctx context.Context, conn Conn, pane string) (string, error) {
	if _, ok := b.op(OpPaneDirectory); !ok {
		return "", ErrUnsupported
	}
	result, err := b.probeOp(ctx, OpPaneDirectory, conn, map[string]string{"pane": pane}, false)
	if err != nil {
		return "", err
	}
	return result["directory"], nil
}

type ContainerPlacer interface {
	PlaceContainer(conn Conn, address Address, target Target, label string) (warning string)
}

func (b *DeclarativeBackend) PlaceContainer(conn Conn, address Address, target Target, label string) string {
	hook, ok := b.hook(HookPointPlaceContainer)
	if !ok {
		return ""
	}
	values := map[string]string{
		"container": address.Container, "pane": address.Pane, "title": containerTitle(target, label), "label": label, "project": target.Project,
	}
	if target.FallbackSpace != "" {
		values["fallback_space"] = target.FallbackSpace
	}
	if target.OriginFallback {
		values["origin_fallback"] = "true"
	}
	result := runHook(context.Background(), hook, HookCall{
		Launcher: b.launcher, Point: HookPointPlaceContainer, Conn: conn, Getenv: b.getenv,
		Values: values,
	})
	switch result.Status {
	case HookDegraded:
		return result.Note
	case HookFailed:
		return result.Err.Error()
	}
	return ""
}

func containerTitle(target Target, label string) string {
	if target.Title != "" {
		return target.Title
	}
	return label
}

type ForegroundProcess struct {
	PID  int    `json:"pid"`
	Name string `json:"name"`
}

type ProcessInspector interface {
	ProcessFacts(context.Context, Conn, string) ([]ForegroundProcess, error)
}

func (b *DeclarativeBackend) ProcessFacts(ctx context.Context, conn Conn, pane string) ([]ForegroundProcess, error) {
	if _, ok := b.op(OpProcessFacts); !ok {
		return nil, ErrUnsupported
	}
	result, err := b.probeOp(ctx, OpProcessFacts, conn, map[string]string{"pane": pane}, false)
	if err != nil {
		return nil, err
	}
	if result["pane"] != pane {
		return nil, errors.New(config.Text("terminal.process_facts_wrong_pane"))
	}
	var processes []ForegroundProcess
	if err := json.Unmarshal([]byte(result["processes"]), &processes); err != nil {
		return nil, errors.New(config.Text("terminal.process_facts_invalid"))
	}
	if len(processes) > 64 {
		return nil, errors.New(config.Text("terminal.process_facts_limit"))
	}
	seen := make(map[int]bool)
	for _, process := range processes {
		if process.PID <= 0 || process.Name == "" || seen[process.PID] {
			return nil, errors.New(config.Text("terminal.process_facts_identity_invalid"))
		}
		seen[process.PID] = true
	}
	return processes, nil
}
