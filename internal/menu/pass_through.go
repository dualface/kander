package menu

import "github.com/dualface/kander/v2/internal/config"

// The agent selectors of the options panel apply every step of the arrow keys, so
// a switch fills the models of agents the user only passes over. The Global tab
// saves the entry of every agent, so a passed agent gets back what it held.

// positionAgent names one agent at one position.
type positionAgent struct {
	position modelPosition
	agent    string
}

// priorModels is what the Global edit buffer held for an agent at a kanban or Chat
// position before the selector switched to it.
type priorModels struct {
	hasEntry bool
	values   map[string]string // only the keys that were present
}

func positionFields(position modelPosition) []string {
	if position.kind == "chat" {
		return []string{"model", "effort"}
	}
	return []string{position.scale + "_model", position.scale + "_effort"}
}

func (s *Session) positionEntries(position modelPosition) map[string]map[string]string {
	if position.kind == "chat" {
		return s.Config.Models.Chat
	}
	return s.Config.Models.Kanban
}

// moveSelector follows the selector of a Global position from one agent to
// another. It must run before anything is written for the new agent.
func (s *Session) moveSelector(position modelPosition, from, to string) {
	s.restorePriorModels(position, from)
	entry, hasEntry := s.positionEntries(position)[to]
	prior := priorModels{hasEntry: hasEntry, values: map[string]string{}}
	for _, field := range positionFields(position) {
		if value, ok := entry[field]; ok {
			prior.values[field] = value
		}
	}
	if s.passing == nil {
		s.passing = map[positionAgent]priorModels{}
	}
	s.passing[positionAgent{position, to}] = prior
}

// restorePriorModels puts a passed agent back, in the edit buffer and in the base
// document of the Project tab.
func (s *Session) restorePriorModels(position modelPosition, agent string) {
	key := positionAgent{position, agent}
	prior, ok := s.passing[key]
	if !ok {
		return
	}
	delete(s.passing, key)
	entries := s.positionEntries(position)
	entry := entries[agent]
	baseSection, _ := config.OverlayGet(s.scopeRaw, "models", position.kind)
	base, _ := baseSection.(map[string]any)
	baseEntry, _ := base[agent].(map[string]any)
	for _, field := range positionFields(position) {
		if value, had := prior.values[field]; had {
			entry[field] = value
			s.syncScopeRaw([]string{"models", position.kind, agent, field}, value)
			continue
		}
		delete(entry, field)
		delete(baseEntry, field)
	}
	// The section stays even when empty: a missing models.chat loads differently.
	if !prior.hasEntry && len(entry) == 0 {
		delete(entries, agent)
		delete(base, agent)
	}
}

// chooseAgent ends the passing of an agent on the Global tab: its models are no
// longer taken back when the selector leaves.
func (s *Session) chooseAgent(position modelPosition, agent string) {
	if !s.EditingOverlay() {
		delete(s.passing, positionAgent{position, agent})
	}
}
