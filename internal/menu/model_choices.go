package menu

import (
	"slices"
	"strings"

	"github.com/dualface/kander/v2/internal/config"
)

// CustomChoiceValue is the value of the option that turns a model or effort
// field into free text. It is a marker for the panel and is never written.
const CustomChoiceValue = "\x00custom"

// IsEffort reports whether the field holds a reasoning effort rather than a model.
func (f ModelField) IsEffort() bool {
	return f.field == "effort" || strings.HasSuffix(f.field, "_effort")
}

// choiceAgent is the agent whose built-in lists apply: the reviewer for a review
// field, whose Agent is the role, and Agent otherwise.
func (f ModelField) choiceAgent() string {
	if f.Kind() == "review" {
		return f.reviewer
	}
	return f.Agent
}

// modelValue is the model stored next to an effort field in the same entry, the
// model the effort applies to.
func (f ModelField) modelValue() string {
	return f.entry[strings.TrimSuffix(f.field, "effort")+"model"]
}

// Choices returns the options of the field in display order: the CLI default
// (empty value), the predefined values of the agent's built-in definition, the
// current value when it is not one of them, and the custom entry
// (CustomChoiceValue). It returns nil when the definition predefines nothing for
// the field, which then stays a text input. An effort field lists the efforts of
// its current model, or the agent's general efforts when the definition gives the
// model none. A field whose empty value inherits another value (a review role
// field) offers no CLI default, because choosing it would not run the CLI
// default; an empty current value is still listed, under the CLI default label.
func (f ModelField) Choices() []Choice {
	agent := f.choiceAgent()
	var listed []string
	if f.IsEffort() {
		listed = config.EffortChoices(agent, f.modelValue())
	} else {
		for _, choice := range config.ModelChoices(agent) {
			listed = append(listed, choice.ID)
		}
	}
	if len(listed) == 0 {
		return nil
	}
	out := make([]Choice, 0, len(listed)+3)
	if !f.emptyInherits || f.Value() == "" {
		out = append(out, Choice{Value: "", Label: config.Text("config.cli_default")})
	}
	for _, value := range listed {
		out = append(out, Choice{Value: value, Label: value})
	}
	if current := f.Value(); current != "" && !slices.Contains(listed, current) {
		out = append(out, Choice{Value: current, Label: current})
	}
	return append(out, Choice{Value: CustomChoiceValue, Label: config.Text("menu.custom_value")})
}
