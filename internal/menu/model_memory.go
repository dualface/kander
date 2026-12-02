package menu

import (
	"cmp"
	"strings"

	"github.com/dualface/kander/v2/internal/config"
)

// modelPosition names one agent, model, and effort group of the options panel.
// Both tabs share a position.
type modelPosition struct {
	kind  string // "kanban", "review", or "chat"
	scale string // task scale; empty for chat
	role  string // review role; empty otherwise
}

// modelMemoryKey is one remembered field of one agent at one position. Input the
// user gave is shared by both tabs; a value a tab only showed belongs to that tab.
type modelMemoryKey struct {
	position modelPosition
	agent    string
	field    string // "model" or "effort"
	shownOn  string // tab that showed the value; empty for user input
}

// modelPair is the model and reasoning effort of one position.
type modelPair struct{ model, effort string }

// forField picks the value of a config field name such as "large_effort" or "model".
func (p modelPair) forField(name string) string {
	if strings.HasSuffix(name, "effort") {
		return p.effort
	}
	return p.model
}

func (s *Session) takesModel(position modelPosition, agent string) bool {
	return position.kind == "review" || config.ExecutionTakesModel(s.Config, agent)
}

func (s *Session) takesEffort(position modelPosition, agent string) bool {
	if position.kind == "review" {
		return config.ReviewModelSupportsEffort(s.Config, agent)
	}
	return config.AgentSupportsEffort(s.Config, agent)
}

// rememberModel keeps the latest value of one field for this session only; it
// never reaches a file. An empty value is the CLI default and is kept too.
func (s *Session) rememberModel(key modelMemoryKey, value string) {
	if s.modelMemory == nil {
		s.modelMemory = map[modelMemoryKey]string{}
	}
	s.modelMemory[key] = value
}

// recalledModel returns the value the session holds for a field on the active
// tab: the user's input, and without one, what this tab last showed.
func (s *Session) recalledModel(position modelPosition, agent, field string) (string, bool) {
	if value, ok := s.modelMemory[modelMemoryKey{position, agent, field, ""}]; ok {
		return value, true
	}
	value, ok := s.modelMemory[modelMemoryKey{position, agent, field, s.Target}]
	return value, ok
}

// rememberShownModels records what a position shows before its agent changes, so
// that switching back restores values the user saw but did not edit.
func (s *Session) rememberShownModels(position modelPosition, agent string, shown modelPair) {
	if agent == "" || !config.HasAgent(s.Config, agent) {
		return
	}
	if s.takesModel(position, agent) {
		s.rememberModel(modelMemoryKey{position, agent, "model", s.Target}, shown.model)
	}
	if s.takesEffort(position, agent) {
		s.rememberModel(modelMemoryKey{position, agent, "effort", s.Target}, shown.effort)
	}
}

// rememberModelEdit records a model field the user edited.
func (s *Session) rememberModelEdit(field ModelField, value string) {
	position := modelPosition{kind: field.Kind()}
	if position.kind == "chat" {
		s.rememberModel(modelMemoryKey{position, field.Agent, field.field, ""}, value)
		return
	}
	position.scale = kanbanScaleForField(field.field)
	// The legacy keys shared by both scales belong to no position.
	if position.scale == "" {
		return
	}
	agent := field.Agent
	if position.kind == "review" || isReviewRoleName(field.Agent) {
		position.kind, position.role = "review", field.Agent
		agent = config.ReviewerFor(s.Config, position.scale, position.role)
	}
	s.rememberModel(modelMemoryKey{position, agent, strings.TrimPrefix(field.field, position.scale+"_"), ""}, value)
}

// savedModels reads the values the edit buffer holds for agent at a position. A
// review role has its own values only for the agent its scale is bound to.
func (s *Session) savedModels(position modelPosition, agent string) modelPair {
	if position.kind != "review" {
		return positionModels(s.Config.Models, position, agent)
	}
	saved := positionModels(s.Config.Models, position, agent)
	role := s.Config.Models.ReviewRoles[position.role]
	if role[position.scale+"_agent"] == agent {
		saved.model = cmp.Or(role[position.scale+"_model"], saved.model)
		saved.effort = cmp.Or(role[position.scale+"_effort"], saved.effort)
	}
	return saved
}

// positionModels reads the per-agent entry a position kind takes its values from.
func positionModels(models config.Models, position modelPosition, agent string) modelPair {
	switch position.kind {
	case "review":
		entry := models.Review[agent]
		return modelPair{entry["model"], entry["effort"]}
	case "chat":
		entry := models.Chat[agent]
		return modelPair{entry["model"], entry["effort"]}
	default:
		entry := models.Kanban[agent]
		return modelPair{config.KanbanModelFor(entry, position.scale), entry[position.scale+"_effort"]}
	}
}

// switchedModels picks the values a position takes when it switches to agent: the
// session memory, then the saved value, then the built-in default. A remembered
// empty value does not fall back. Chat cannot store an empty effort, so without a
// saved or built-in one it keeps the large execution effort it inherits.
func (s *Session) switchedModels(position modelPosition, agent string) modelPair {
	saved := s.savedModels(position, agent)
	builtin := positionModels(config.DefaultModels(), position, agent)
	pick := func(field, saved, builtin string) string {
		if value, ok := s.recalledModel(position, agent, field); ok {
			return value
		}
		return cmp.Or(saved, builtin)
	}
	picked := modelPair{model: pick("model", saved.model, builtin.model)}
	if s.takesEffort(position, agent) {
		fallback := builtin.effort
		if position.kind == "chat" {
			fallback = cmp.Or(fallback, s.Config.Models.Kanban[agent]["large_effort"])
		}
		picked.effort = pick("effort", saved.effort, fallback)
	}
	return picked
}

// applyChatModels shows the values picked for a newly selected Chat Agent. A
// value the field already shows is left as it is, so an inherited field stays
// inherited. On the Project tab an older override is dropped when inheriting
// already gives the picked value; any other change is written.
func (s *Session) applyChatModels(picked modelPair) {
	for _, field := range s.ChatModelFieldsFor() {
		value := picked.forField(field.field)
		if value == field.Value() {
			continue
		}
		if !s.EditingOverlay() {
			field.Set(value)
		} else if s.inheritChatField(field, value) {
			continue
		}
		s.writeModelOverride(field, value)
	}
}

// inheritChatField removes the project override of a Chat field if the inherited
// value equals want. It reports false when the override has to be written instead,
// including when the overlay is a draft that does not merge.
func (s *Session) inheritChatField(field ModelField, want string) bool {
	path := []string{"models", "chat", field.Agent, field.field}
	candidate := config.CloneOverlay(s.overlayRaw)
	config.OverlayDelete(candidate, path...)
	inherited, err := config.MergeOverlayOnRaw(s.scopeRaw, candidate)
	if err != nil {
		return false
	}
	_, model, effort := config.ResolveChat(inherited)
	if (modelPair{model, effort}).forField(field.field) != want {
		return false
	}
	return s.applyOverlayEdit(func(overlay map[string]any) {
		config.OverlayDelete(overlay, path...)
	}) == nil
}
