package launch

import (
	"context"

	"github.com/dualface/kander/internal/board"
	"github.com/dualface/kander/internal/config"
	"github.com/dualface/kander/internal/liveness"
)

func agentPreflight(cfg *config.Config, agent string) error {
	if !config.HasAgent(cfg, agent) {
		return unavailableAgentError(cfg, agent)
	}
	return nil
}

func launchPreflight(cfg *config.Config, agent *string, text string) error {
	name := ""
	if agent != nil {
		name = *agent
	} else if session := parseTaskSession(text); session != nil {
		name = session.Agent
	}
	if name == "" {
		return nil
	}
	return agentPreflight(cfg, name)
}

func dispatchExists(root, task, id string) bool {
	if id == "" {
		return false
	}
	_, err := board.ReadDispatch(root, task, id)
	return err == nil
}

func RecoveryPreflight(text string) error {
	session := parseTaskSession(text)
	if session == nil {
		return nil
	}
	cfg, err := loadEffective()
	if err != nil {
		return err
	}
	return agentPreflight(cfg, session.Agent)
}

func NotifyPreflight(ctx context.Context, root string, s board.Snapshot, id, paneOverride string) error {
	if paneOverride != "" || dispatchExists(root, s.Entry.TaskID, id) {
		return nil
	}
	refusal := RecoveryPreflight(s.Text)
	if refusal == nil {
		return nil
	}
	if DispatchObservation(ctx, s).Status != liveness.Stopped {
		return nil
	}
	return refusal
}
