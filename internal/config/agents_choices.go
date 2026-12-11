package config

import (
	"slices"
	"strings"
)

// ModelChoice is one predefined model of an agent definition. Efforts lists the
// reasoning efforts that model accepts; empty means the agent's general effort
// list applies.
type ModelChoice struct {
	ID      string   `json:"id"`
	Efforts []string `json:"efforts,omitempty"`
}

// validateChoices checks models.choices and models.effort_choices of one agent
// definition.
func validateChoices(fileName string, models *AgentModels, supportsEffort bool) error {
	seenModels := map[string]bool{}
	for _, choice := range models.Choices {
		if !validChoiceText(choice.ID) || seenModels[choice.ID] {
			return embedAgentError(fileName, "models.choices.id")
		}
		seenModels[choice.ID] = true
		if len(choice.Efforts) > 0 && !supportsEffort {
			return embedAgentError(fileName, "models.choices.efforts")
		}
		if !validChoiceList(choice.Efforts) {
			return embedAgentError(fileName, "models.choices.efforts")
		}
	}
	if len(models.EffortChoices) > 0 && !supportsEffort {
		return embedAgentError(fileName, "models.effort_choices")
	}
	if !validChoiceList(models.EffortChoices) {
		return embedAgentError(fileName, "models.effort_choices")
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

// ModelChoices returns the predefined models of the active agent definition
// named name, in definition order.
func ModelChoices(name string) []ModelChoice {
	def, ok := LookupAgent(name)
	if !ok || def.Models == nil {
		return nil
	}
	out := make([]ModelChoice, 0, len(def.Models.Choices))
	for _, choice := range def.Models.Choices {
		out = append(out, ModelChoice{ID: choice.ID, Efforts: slices.Clone(choice.Efforts)})
	}
	return out
}

// EffortChoices returns the predefined reasoning efforts of the active agent
// named name for model: the model's own list when the definition lists the
// model with efforts, otherwise the agent's general effort list.
func EffortChoices(name, model string) []string {
	def, ok := LookupAgent(name)
	if !ok || def.Models == nil {
		return nil
	}
	for _, choice := range def.Models.Choices {
		if choice.ID == model && len(choice.Efforts) > 0 {
			return slices.Clone(choice.Efforts)
		}
	}
	return slices.Clone(def.Models.EffortChoices)
}
