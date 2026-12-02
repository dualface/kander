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

// priorModels is what an agent held at a kanban or Chat position before the Global
// selector switched to it. The edit buffer fills values the file lacks, so it and
// the base document of the Project tab are each put back to their own state.
type priorModels struct {
	buffer heldModels[string]
	base   heldModels[any]
	// hasBaseSection is false when the base document had no models.<kind>.
	hasBaseSection bool
}

// heldModels is the part of one agent entry a switch can write.
type heldModels[V any] struct {
	hasEntry bool
	values   map[string]V // only the keys that were present
}

func holdModels[V any](entry map[string]V, hasEntry bool, fields []string) heldModels[V] {
	held := heldModels[V]{hasEntry: hasEntry, values: map[string]V{}}
	for _, field := range fields {
		if value, ok := entry[field]; ok {
			held.values[field] = value
		}
	}
	return held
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

// baseModels returns models.<kind> of the base document, nil when it has none.
func (s *Session) baseModels(position modelPosition) map[string]any {
	value, _ := config.OverlayGet(s.scopeRaw, "models", position.kind)
	section, _ := value.(map[string]any)
	return section
}

// moveSelector follows the selector of a Global position from one agent to
// another. It must run before anything is written for the new agent.
func (s *Session) moveSelector(position modelPosition, from, to string) {
	s.restorePriorModels(position, from)
	// A write below a missing section copies the whole filled section into the base
	// document. An empty models loads like a missing one and keeps each write of the
	// switch to its own path.
	if s.scopeRaw != nil && !config.OverlayHas(s.scopeRaw, "models") {
		config.OverlaySet(s.scopeRaw, map[string]any{}, "models")
	}
	fields := positionFields(position)
	entry, hasEntry := s.positionEntries(position)[to]
	section := s.baseModels(position)
	baseEntry, hasBaseEntry := section[to].(map[string]any)
	if s.passing == nil {
		s.passing = map[positionAgent]priorModels{}
	}
	s.passing[positionAgent{position, to}] = priorModels{
		buffer:         holdModels(entry, hasEntry, fields),
		base:           holdModels(baseEntry, hasBaseEntry, fields),
		hasBaseSection: section != nil,
	}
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
	fields := positionFields(position)
	entries := s.positionEntries(position)
	entry := entries[agent]
	for _, field := range fields {
		if value, had := prior.buffer.values[field]; had {
			entry[field] = value
		} else {
			delete(entry, field)
		}
	}
	if !prior.buffer.hasEntry && len(entry) == 0 {
		delete(entries, agent)
	}
	s.restoreBaseModels(position, agent, prior)
}

// restoreBaseModels takes back only what a switch added to or changed in the base
// document: a value it did not have must stay derived on the Project tab.
func (s *Session) restoreBaseModels(position modelPosition, agent string, prior priorModels) {
	section := s.baseModels(position)
	entry, _ := section[agent].(map[string]any)
	for _, field := range positionFields(position) {
		if value, had := prior.base.values[field]; had {
			config.OverlaySet(s.scopeRaw, value, "models", position.kind, agent, field)
		} else {
			delete(entry, field)
		}
	}
	if !prior.base.hasEntry && entry != nil && len(entry) == 0 {
		delete(section, agent)
	}
	// An empty models.chat loads differently from a missing one.
	if !prior.hasBaseSection && section != nil && len(section) == 0 {
		config.OverlayDelete(s.scopeRaw, "models", position.kind)
	}
}

// chooseAgent ends the passing of an agent on the Global tab: its models are no
// longer taken back when the selector leaves.
func (s *Session) chooseAgent(position modelPosition, agent string) {
	if !s.EditingOverlay() {
		delete(s.passing, positionAgent{position, agent})
	}
}
