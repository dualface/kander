package config

import (
	"slices"
	"strings"
)

// ModelChoice is one predefined model of a built-in agent definition. Efforts
// lists the reasoning efforts that model accepts; empty means the agent's
// general effort list applies.
type ModelChoice struct {
	ID      string   `json:"id"`
	Efforts []string `json:"efforts,omitempty"`
}

// validateChoices checks model_choices and effort_choices of one built-in
// definition. They are development data, so any defect fails the load.
func validateChoices(fileName string, agent embeddedAgent) error {
	seenModels := map[string]bool{}
	for _, choice := range agent.ModelChoices {
		if !validChoiceText(choice.ID) || seenModels[choice.ID] {
			return embedAgentError(fileName, "model_choices.id")
		}
		seenModels[choice.ID] = true
		if len(choice.Efforts) > 0 && !agent.SupportsEffort {
			return embedAgentError(fileName, "model_choices.efforts")
		}
		if !validChoiceList(choice.Efforts) {
			return embedAgentError(fileName, "model_choices.efforts")
		}
	}
	if len(agent.EffortChoices) > 0 && !agent.SupportsEffort {
		return embedAgentError(fileName, "effort_choices")
	}
	if !validChoiceList(agent.EffortChoices) {
		return embedAgentError(fileName, "effort_choices")
	}
	return nil
}

func validChoiceText(s string) bool {
	return validAgentText(s) && strings.TrimSpace(s) == s
}

func validChoiceList(values []string) bool {
	seen := map[string]bool{}
	for _, value := range values {
		if !validChoiceText(value) || seen[value] {
			return false
		}
		seen[value] = true
	}
	return true
}

// ModelChoices returns the predefined models of the built-in definition named
// name, in definition order. Only the built-in name counts: a custom agent gets
// none, even when its dialect names a built-in agent, because its executable may
// accept different models.
func ModelChoices(name string) []ModelChoice {
	emb, ok := embeddedByName(name)
	if !ok {
		return nil
	}
	out := make([]ModelChoice, 0, len(emb.ModelChoices))
	for _, choice := range emb.ModelChoices {
		out = append(out, ModelChoice{ID: choice.ID, Efforts: slices.Clone(choice.Efforts)})
	}
	return out
}

// EffortChoices returns the predefined reasoning efforts of the built-in agent
// named name for model: the model's own list when the definition lists the
// model with efforts, otherwise the agent's general effort list.
func EffortChoices(name, model string) []string {
	emb, ok := embeddedByName(name)
	if !ok {
		return nil
	}
	for _, choice := range emb.ModelChoices {
		if choice.ID == model && len(choice.Efforts) > 0 {
			return slices.Clone(choice.Efforts)
		}
	}
	return slices.Clone(emb.EffortChoices)
}
