package terminal

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/probe"
)

// AgentPane is one agent pane reported by an agent list, with the same
// meaning as the AgentIdentity fields of PaneFacts.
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

// Facts returns the pane facts the agent list reported for this pane.
func (p AgentPane) Facts() PaneFacts {
	facts := PaneFacts{Agent: p.Agent, AgentStatus: p.AgentStatus, AgentSession: p.AgentSession, AgentSessionKind: p.AgentSessionKind, SessionMarker: p.SessionMarker}
	if p.ProgramStatus {
		facts = programStatusFacts(facts, p.AgentApp)
	}
	return facts
}

// AgentLister is an optional Backend extension of AgentIdentity backends: one
// call reports every agent pane, so observing many cards costs one process
// instead of one PaneFacts call per card. A pane missing from the list is not
// proof that it is gone; callers confirm it with PaneFacts.
type AgentLister interface {
	AgentList(context.Context, Conn) ([]AgentPane, error)
}

// AgentList runs the agent_list operation within the default probe budget.
// A definition that does not declare it returns ErrUnsupported.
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

// PaneDirectoryReader is an optional Backend extension: the working directory
// of the pane's foreground process. A launch uses it to prove that the pane
// entered the startup directory. Definitions without pane_directory stay valid
// and answer ErrUnsupported.
type PaneDirectoryReader interface {
	// PaneDirectory returns an empty directory while the pane has no process
	// to report yet.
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

// ContainerPlacer is an optional Backend extension. It places a container
// that CreateContainer just made in the caller's layout and names it, and it
// reports a problem as a warning because placement never fails a launch. A
// backend whose definition declares no place_container hook returns an empty
// warning without doing anything.
type ContainerPlacer interface {
	PlaceContainer(conn Conn, address Address, target Target, label string) (warning string)
}

// PlaceContainer calls the place_container hook once. A degraded result is the
// warning; a failed result cannot stop the launch, so its error is the warning
// too. An empty target title falls back to the container label.
func (b *DeclarativeBackend) PlaceContainer(conn Conn, address Address, target Target, label string) string {
	hook, ok := b.hook(HookPointPlaceContainer)
	if !ok {
		return ""
	}
	result := runHook(context.Background(), hook, HookCall{
		Launcher: b.launcher, Point: HookPointPlaceContainer, Conn: conn, Getenv: b.getenv,
		Values: map[string]string{
			"container": address.Container, "pane": address.Pane, "title": containerTitle(target, label), "label": label,
		},
	})
	switch result.Status {
	case HookDegraded:
		return result.Note
	case HookFailed:
		return result.Err.Error()
	}
	return ""
}

// containerTitle is the display title of a new container.
func containerTitle(target Target, label string) string {
	if target.Title != "" {
		return target.Title
	}
	return label
}

// ForegroundProcess identifies a process the backend observes in a pane's job.
type ForegroundProcess struct {
	PID  int    `json:"pid"`
	Name string `json:"name"`
}

// ProcessInspector is an optional Backend extension. Older definitions and
// backends remain valid; without evidence they cannot repair missing identity.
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
