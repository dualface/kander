package tui

import (
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/menu"
)

// Model edits may pin the agent and the paired field, even when the edited
// field was already overridden. Rebuild all affected inheritance labels.
func (p *optionsPanel) modelSelectionOverrides(field menu.ModelField) [3]bool {
	path := modelOverlayPath(field)
	if field.Kind() == "chat" {
		return [3]bool{
			p.overridePresence("chat_agent"),
			p.overridePresence("models", "chat", field.Agent, "model"),
			p.overridePresence("models", "chat", field.Agent, "effort"),
		}
	}
	if field.Agent == config.CombinedReviewRole {
		scale := path[1]
		return [3]bool{
			p.overridePresence("combined_review", scale, "agent"),
			p.overridePresence("combined_review", scale, "model"),
			p.overridePresence("combined_review", scale, "effort"),
		}
	}
	if len(path) != 4 {
		return [3]bool{}
	}
	if path[1] == "kanban" {
		for _, tier := range config.ExecutionTiers {
			if field.FieldName() != tier+"_model" && field.FieldName() != tier+"_effort" {
				continue
			}
			return [3]bool{
				p.overridePresence("kanban_agents", tier),
				p.overridePresence("models", "kanban", field.Agent, tier+"_model"),
				p.overridePresence("models", "kanban", field.Agent, tier+"_effort"),
			}
		}
		return [3]bool{}
	}
	for _, scale := range config.TaskScales {
		if field.FieldName() != scale+"_model" && field.FieldName() != scale+"_effort" {
			continue
		}
		agent := p.overridePresence("reviewers", scale, field.Agent)
		return [3]bool{
			agent,
			p.overridePresence("models", path[1], field.Agent, scale+"_model"),
			p.overridePresence("models", path[1], field.Agent, scale+"_effort"),
		}
	}
	return [3]bool{}
}
