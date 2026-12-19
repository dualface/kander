package menu

import (
	"cmp"
	"strings"

	"github.com/dualface/kander/v2/internal/config"
)

type modelPosition struct {
	kind  string
	scale string
	role  string
}

type modelMemoryKey struct {
	position modelPosition
	agent    string
	field    string
	shownOn  string
}

type modelPair struct{ model, effort string }

func (p modelPair) forField(name string) string {
	if strings.HasSuffix(name, "effort") {
		return p.effort
	}
	return p.model
}

func (s *Session) takesModel(position modelPosition, agent string) bool {
	return position.kind == "review" || config.ExecutionTakesModel(agent)
}

func (s *Session) takesEffort(position modelPosition, agent string) bool {
	if position.kind == "review" {
		return config.ReviewModelSupportsEffort(s.Config, agent)
	}
	return config.AgentSupportsEffort(agent)
}

func (s *Session) rememberModel(key modelMemoryKey, value string) {
	if s.modelMemory == nil {
		s.modelMemory = map[modelMemoryKey]string{}
	}
	s.modelMemory[key] = value
}

func (s *Session) recalledModel(position modelPosition, agent, field string) (string, bool) {
	if value, ok := s.modelMemory[modelMemoryKey{position, agent, field, ""}]; ok {
		return value, true
	}
	value, ok := s.modelMemory[modelMemoryKey{position, agent, field, s.Target}]
	return value, ok
}

func (s *Session) rememberShownModels(position modelPosition, agent string, shown modelPair) {
	if agent == "" || !config.HasAgent(agent) {
		return
	}
	if s.takesModel(position, agent) {
		s.rememberModel(modelMemoryKey{position, agent, "model", s.Target}, shown.model)
	}
	if s.takesEffort(position, agent) {
		s.rememberModel(modelMemoryKey{position, agent, "effort", s.Target}, shown.effort)
	}
}

func (s *Session) rememberModelEdit(field ModelField, value string) {
	position := modelPosition{kind: field.Kind()}
	if position.kind == "chat" || position.kind == "orchestrator" {
		s.chooseAgent(position, field.Agent)
		s.rememberModel(modelMemoryKey{position, field.Agent, field.field, ""}, value)
		return
	}
	if position.kind == "review" || isReviewRoleName(field.Agent) {
		position.scale = reviewScaleForField(field.field)
	} else {
		position.scale = kanbanScaleForField(field.field)
	}
	if position.scale == "" {
		return
	}
	agent := field.Agent
	if position.kind == "review" || isReviewRoleName(field.Agent) {
		position.kind, position.role = "review", field.Agent
		agent = config.ReviewerFor(s.Config, position.scale, position.role)
	}
	s.chooseAgent(position, agent)
	s.rememberModel(modelMemoryKey{position, agent, strings.TrimPrefix(field.field, position.scale+"_"), ""}, value)
}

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

func positionModels(models config.Models, position modelPosition, agent string) modelPair {
	switch position.kind {
	case "review":
		entry := models.Review[agent]
		return modelPair{entry["model"], entry["effort"]}
	case "chat":
		entry := models.Chat[agent]
		return modelPair{entry["model"], entry["effort"]}
	case "orchestrator":
		entry := models.Orchestrator[agent]
		return modelPair{entry["model"], entry["effort"]}
	default:
		entry := models.Kanban[agent]
		return modelPair{config.KanbanModelFor(entry, position.scale), entry[position.scale+"_effort"]}
	}
}

func (s *Session) switchedModels(position modelPosition, agent string) modelPair {
	saved := s.savedModels(position, agent)
	builtin := positionModels(config.DefaultModels(), position, agent)
	var explicitEntry map[string]string
	if position.kind == "orchestrator" && s.Config != nil {
		explicitEntry = s.Config.Models.Orchestrator[agent]
	}
	pick := func(field, saved, builtin string) string {
		if value, ok := s.recalledModel(position, agent, field); ok {
			return value
		}
		if explicitEntry != nil {
			if value, ok := explicitEntry[field]; ok {
				return value
			}
		}
		return cmp.Or(saved, builtin)
	}
	picked := modelPair{model: pick("model", saved.model, builtin.model)}
	if s.takesEffort(position, agent) {
		picked.effort = pick("effort", saved.effort, builtin.effort)
	}
	return picked
}

func (s *Session) applySingletonModels(fields []ModelField, picked modelPair, section string, resolve func(*config.Config) (string, string, string)) {
	for _, field := range fields {
		value := picked.forField(field.field)
		if value == field.Value() {
			continue
		}
		if !s.EditingOverlay() {
			field.Set(value)
		} else if s.inheritSingletonField(field, value, section, resolve) {
			continue
		}
		s.writeModelOverride(field, value)
	}
}

func (s *Session) inheritSingletonField(field ModelField, want, section string, resolve func(*config.Config) (string, string, string)) bool {
	path := []string{"models", section, field.Agent, field.field}
	candidate := config.CloneOverlay(s.overlayRaw)
	config.OverlayDelete(candidate, path...)
	inherited, err := config.MergeOverlayOnRaw(s.scopeRaw, candidate)
	if err != nil {
		return false
	}
	_, model, effort := resolve(inherited)
	if (modelPair{model, effort}).forField(field.field) != want {
		return false
	}
	return s.applyOverlayEdit(func(overlay map[string]any) {
		config.OverlayDelete(overlay, path...)
	}) == nil
}

func (s *Session) applyChatModels(picked modelPair) {
	s.applySingletonModels(s.ChatModelFieldsFor(), picked, "chat", config.ResolveChat)
}

func (s *Session) applyOrchestratorModels(picked modelPair) {
	s.applySingletonModels(s.OrchestratorModelFieldsFor(), picked, "orchestrator", config.ResolveOrchestrator)
}
