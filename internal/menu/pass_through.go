package menu

import (
	"slices"

	"github.com/dualface/kander/v2/internal/config"
)

// The agent selectors of the options panel apply every step of the arrow keys, so
// a switch writes the models of agents the user only passes over. Both tabs give
// such an agent back what it held when the selector leaves it. Each tab keeps its
// own records, and a save of a tab ends only that tab's.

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

// priorOverlay is what the Project buffer held for an agent at a position before
// the selector switched to it.
type priorOverlay struct {
	values map[string]any // only the position keys that were present
	// emptyObjects are the paths above those keys that were present and that the
	// project file holds as empty objects. Deleting the last key below one prunes
	// it. Whether the file holds it empty matters because another position may
	// have filled or created a shared parent before this record was taken.
	emptyObjects [][]string
}

// holdOverlay records a Project position of agent. It must run before anything is
// written for that agent.
func (s *Session) holdOverlay(position modelPosition, agent string) {
	path := []string{"models", position.kind, agent}
	value, _ := config.OverlayGet(s.overlayRaw, path...)
	entry, hasEntry := value.(map[string]any)
	prior := priorOverlay{values: holdModels(entry, hasEntry, positionFields(position)).values}
	for depth := 1; depth <= len(path); depth++ {
		saved, _ := config.OverlayGet(s.overlayExisting, path[:depth]...)
		object, isObject := saved.(map[string]any)
		if isObject && len(object) == 0 && config.OverlayHas(s.overlayRaw, path[:depth]...) {
			prior.emptyObjects = append(prior.emptyObjects, path[:depth])
		}
	}
	if s.passingOverlay == nil {
		s.passingOverlay = map[positionAgent]priorOverlay{}
	}
	s.passingOverlay[positionAgent{position, agent}] = prior
}

// takeBackOverlay edits the Project buffer for a selector that leaves a passed
// agent: its keys are put back, then also applies the rest of the switch. It
// reports false, changing nothing, when the agent was not passed. An invalid draft
// takes the edit too, because repairing the draft must not save what the pass wrote.
func (s *Session) takeBackOverlay(position modelPosition, agent string, also func(map[string]any)) bool {
	key := positionAgent{position, agent}
	prior, ok := s.passingOverlay[key]
	if !ok {
		return false
	}
	edit := func(overlay map[string]any) {
		prior.putBack(overlay, key)
		if also != nil {
			also(overlay)
		}
	}
	if err := s.applyOverlayEdit(edit); err != nil {
		s.keepOverlayDraft(edit)
	}
	delete(s.passingOverlay, key)
	return true
}

func (p priorOverlay) putBack(overlay map[string]any, key positionAgent) {
	for _, field := range positionFields(key.position) {
		path := []string{"models", key.position.kind, key.agent, field}
		if value, had := p.values[field]; had {
			config.OverlaySet(overlay, value, path...)
		} else {
			config.OverlayDelete(overlay, path...)
		}
	}
	for _, path := range p.emptyObjects {
		if !config.OverlayHas(overlay, path...) {
			config.OverlaySet(overlay, map[string]any{}, path...)
		}
	}
}

// overlayPaths are the Project overlay paths a position of an agent is stored at:
// the selector and the two model keys.
func (p positionAgent) overlayPaths() [][]string {
	selector := []string{"chat_agent"}
	if p.position.kind == "kanban" {
		selector = []string{"kanban_agents", p.position.scale}
	}
	paths := [][]string{selector}
	for _, field := range positionFields(p.position) {
		paths = append(paths, []string{"models", p.position.kind, p.agent, field})
	}
	return paths
}

// forgetRestoredOverlay ends the passing of every Project position that restoring
// root to inheritance clears, so a later switch cannot write its keys back.
func (s *Session) forgetRestoredOverlay(root []string) {
	for key := range s.passingOverlay {
		if slices.ContainsFunc(key.overlayPaths(), func(path []string) bool {
			return len(root) <= len(path) && slices.Equal(root, path[:len(root)])
		}) {
			delete(s.passingOverlay, key)
		}
	}
}

// chooseAgent ends the passing of an agent on the active tab: its models are no
// longer taken back when the selector leaves.
func (s *Session) chooseAgent(position modelPosition, agent string) {
	if s.EditingOverlay() {
		delete(s.passingOverlay, positionAgent{position, agent})
		return
	}
	delete(s.passing, positionAgent{position, agent})
}
