package launch

import (
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/config"
)

// execChoice is the agent, model and effort one launch passes to the executing
// agent, plus the EXEC_RESOLVED record value; record is empty for a card that
// pins nothing, so such cards are written exactly as before.
type execChoice struct {
	Agent  string
	Model  string
	Effort string
	record string
}

// execMode says where the agent of a launch comes from.
type execMode int

const (
	// execStart takes an optional --agent and otherwise the card pin or the configuration.
	execStart execMode = iota
	// execTakeover takes the explicit --agent of `resume --agent`.
	execTakeover
	// execContinue relaunches the agent recorded on the card (plain resume).
	execContinue
)

// executionTier is the DIFFICULTY tier that selects the executor of a card.
// A card without the assessment lines, or with an empty or unknown DIFFICULTY,
// uses the legacy mapping of its SIZE: large -> hard, small -> standard.
func executionTier(size, text string) string {
	if a, err := board.AssessmentOf(size, text); err == nil && board.ValidDifficulty(a.Difficulty) {
		return a.Difficulty
	}
	return config.LegacyExecutionTierForSize(size)
}

// resolveExecution applies the card's EXEC_* pins on top of the configuration.
// A forced value must agree with an explicit command-line value or the card
// owner, otherwise the launch fails before any side effect.
func resolveExecution(cfg *config.Config, text, tier, agent string, mode execMode) (execChoice, error) {
	pins, err := board.CardPinsOf(cfg, text)
	if err != nil {
		return execChoice{}, err
	}
	pin := pins.Exec
	configSource := board.PinSourceConfig(tier)
	var agentItem board.ResolvedItem
	switch {
	case mode == execContinue:
		if pin.Agent != "" && pin.Agent != agent {
			return execChoice{}, launchError("launch.pin_owner_conflict", board.FieldExecAgent, pin.Agent, agent)
		}
		agentItem = board.ResolvedItem{Value: agent, Source: continuedAgentSource(cfg, pin, tier, agent)}
	case agent != "":
		if pin.Agent != "" && pin.Agent != agent {
			return execChoice{}, launchError("launch.pin_agent_conflict", board.FieldExecAgent, pin.Agent, agent)
		}
		agentItem = board.ResolvedItem{Value: agent, Source: board.PinSourceCLI}
		if pin.Agent != "" {
			agentItem.Source = board.PinSourceForced
		}
	case pin.Agent != "":
		agentItem = board.ResolvedItem{Value: pin.Agent, Source: board.PinSourceForced}
	default:
		configured, err := config.KanbanAgentFor(cfg, tier)
		if err != nil {
			return execChoice{}, err
		}
		agentItem = board.ResolvedItem{Value: configured, Source: configSource}
	}
	entry := cfg.Models.Kanban[agentItem.Value]
	modelItem := board.ResolvedItem{Value: config.KanbanModelFor(entry, tier), Source: configSource}
	if pin.Model != "" {
		modelItem = board.ResolvedItem{Value: pin.Model, Source: board.PinSourceForced}
	}
	effortItem := board.ResolvedItem{Value: config.KanbanEffortFor(entry, tier), Source: configSource}
	if pin.Effort != "" {
		effortItem = board.ResolvedItem{Value: pin.Effort, Source: board.PinSourceForced}
	}
	choice := execChoice{Agent: agentItem.Value, Model: modelItem.Value, Effort: effortItem.Value}
	if pins.Any() {
		recordedModel := modelItem
		recordedModel.NotApplicable = !config.ExecutionTakesModel(agentItem.Value)
		recorded := effortItem
		recorded.NotApplicable = !board.ExecutionTakesEffort(cfg, agentItem.Value)
		choice.record = board.Resolution{Agent: agentItem, Model: recordedModel, Effort: recorded}.Render()
	}
	return choice, nil
}

// continuedAgentSource labels the agent of a relaunch: the pin when there is
// one, the configuration when the owner is still the configured agent, and
// otherwise an earlier command-line choice.
func continuedAgentSource(cfg *config.Config, pin board.StagePin, tier, agent string) string {
	if pin.Agent != "" {
		return board.PinSourceForced
	}
	if configured, err := config.KanbanAgentFor(cfg, tier); err == nil && configured == agent {
		return board.PinSourceConfig(tier)
	}
	return board.PinSourceCLI
}

// execArguments renders the agent argv for a resolved choice.
func execArguments(choice execChoice, session AgentSession, resume bool, cfg *config.Config) ([]string, error) {
	return expandAgentInvocation(choice.Agent, choice.Model, choice.Effort, session, resume, cfg)
}
