package menu

import (
	"slices"

	"github.com/dualface/kander/v2/internal/config"
)

type positionAgent struct {
	position modelPosition
	agent    string
}

type priorModels struct {
	buffer         heldModels[string]
	base           heldModels[any]
	hasBaseSection bool
}

type heldModels[V any] struct {
	hasEntry bool
	values   map[string]V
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
	if position.kind == "chat" || position.kind == "orchestrator" {
		return []string{"model", "effort"}
	}
	return []string{position.scale + "_model", position.scale + "_effort"}
}

func (s *Session) positionEntries(position modelPosition) map[string]map[string]string {
	switch position.kind {
	case "chat":
		return s.Config.Models.Chat
	case "orchestrator":
		return s.Config.Models.Orchestrator
	default:
		return s.Config.Models.Kanban
	}
}

func (s *Session) baseModels(position modelPosition) map[string]any {
	value, _ := config.OverlayGet(s.scopeRaw, "models", position.kind)
	section, _ := value.(map[string]any)
	return section
}

func (s *Session) moveSelector(position modelPosition, from, to string) {
	s.restorePriorModels(position, from)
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
	if !prior.hasBaseSection && section != nil && len(section) == 0 {
		config.OverlayDelete(s.scopeRaw, "models", position.kind)
	}
}

type priorOverlay struct {
	values       map[string]any
	emptyObjects [][]string
}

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

func (p positionAgent) overlayPaths() [][]string {
	var selector []string
	switch p.position.kind {
	case "chat":
		selector = []string{"chat_agent"}
	case "orchestrator":
		selector = []string{"orchestrator_agent"}
	default:
		selector = []string{"kanban_agents", p.position.scale}
	}
	paths := [][]string{selector}
	for _, field := range positionFields(p.position) {
		paths = append(paths, []string{"models", p.position.kind, p.agent, field})
	}
	return paths
}

func (s *Session) forgetRestoredOverlay(root []string) {
	for key := range s.passingOverlay {
		if slices.ContainsFunc(key.overlayPaths(), func(path []string) bool {
			return len(root) <= len(path) && slices.Equal(root, path[:len(root)])
		}) {
			delete(s.passingOverlay, key)
		}
	}
}

func (s *Session) chooseAgent(position modelPosition, agent string) {
	if s.EditingOverlay() {
		delete(s.passingOverlay, positionAgent{position, agent})
		return
	}
	delete(s.passing, positionAgent{position, agent})
}
