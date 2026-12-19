package config

import (
	"slices"
	"strings"
)

var legacyExecutionTierSources = map[string]string{
	"routine":  "small",
	"standard": "small",
	"hard":     "large",
	"frontier": "large",
}

func LegacyExecutionTierForSize(size string) string {
	if size == "small" {
		return "standard"
	}
	return "hard"
}

func hasLegacyExecutionTierKeys(doc map[string]any) bool {
	if doc == nil {
		return false
	}
	if agents, ok := doc["kanban_agents"].(map[string]any); ok {
		if _, ok := agents["large"]; ok {
			return true
		}
		if _, ok := agents["small"]; ok {
			return true
		}
	}
	if models, ok := doc["models"].(map[string]any); ok {
		if kanban, ok := models["kanban"].(map[string]any); ok {
			for _, entryRaw := range kanban {
				if entry, ok := entryRaw.(map[string]any); ok && entryHasLegacyKanbanKeys(entry) {
					return true
				}
			}
		}
	}
	return false
}

func withoutLegacyExecutionTierKeys(doc map[string]any) map[string]any {
	if !hasLegacyExecutionTierKeys(doc) {
		return doc
	}
	copied := cloneRawObjectDeep(doc)
	FoldLegacyExecutionTierKeys(copied)
	return copied
}

func FoldLegacyExecutionTierKeys(doc map[string]any) {
	if doc == nil {
		return
	}
	if agentsRaw, ok := doc["kanban_agents"].(map[string]any); ok {
		if sub, err := treeFromObject(agentsRaw); err == nil {
			wrap := newObjectTree()
			wrap.setKey("kanban_agents", sub)
			foldLegacyExecutionTierTreeKeys(wrap)
			if updated, ok := wrap.get("kanban_agents"); ok {
				doc["kanban_agents"] = updated.objectMap()
			}
		}
	}
	if modelsRaw, ok := doc["models"].(map[string]any); ok {
		if kanbanRaw, ok := modelsRaw["kanban"].(map[string]any); ok {
			if sub, err := treeFromObject(kanbanRaw); err == nil {
				modelsWrap := newObjectTree()
				modelsWrap.setKey("kanban", sub)
				wrap := newObjectTree()
				wrap.setKey("models", modelsWrap)
				foldLegacyExecutionTierTreeKeys(wrap)
				if updated, ok := wrap.get("models", "kanban"); ok {
					modelsOut := cloneRawObject(modelsRaw)
					modelsOut["kanban"] = updated.objectMap()
					doc["models"] = modelsOut
				}
			}
		}
	}
}

func entryHasLegacyKanbanKeys(entry map[string]any) bool {
	return slices.ContainsFunc([]string{"large_model", "small_model", "large_effort", "small_effort"}, func(key string) bool {
		_, exists := entry[key]
		return exists
	})
}

func entryHasLegacyKanbanTreeKeys(entry *jsonTree) bool {
	if entry == nil || entry.kind != '{' {
		return false
	}
	return slices.ContainsFunc([]string{"large_model", "small_model", "large_effort", "small_effort"}, func(key string) bool {
		return entry.has(key)
	})
}

func hasLegacyExecutionTierTreeKeys(tree *jsonTree) bool {
	if tree == nil || tree.kind != '{' {
		return false
	}
	if agents, ok := tree.get("kanban_agents"); ok && agents.kind == '{' {
		if agents.has("large") || agents.has("small") {
			return true
		}
	}
	if kanban, ok := tree.get("models", "kanban"); ok && kanban.kind == '{' {
		for _, name := range kanban.keys {
			if entryHasLegacyKanbanTreeKeys(kanban.attrs[name]) {
				return true
			}
		}
	}
	return false
}

func foldLegacyExecutionTierTreeKeys(tree *jsonTree) {
	if tree == nil || tree.kind != '{' {
		return
	}
	if agents, ok := tree.get("kanban_agents"); ok && agents.kind == '{' {
		if agents.has("large") || agents.has("small") {
			for _, tier := range ExecutionTiers {
				if agents.has(tier) {
					continue
				}
				if val, exists := agents.get(legacyExecutionTierSources[tier]); exists {
					agents.setKey(tier, val.clone())
				}
			}
			agents.deleteKey("large")
			agents.deleteKey("small")
		}
	}
	if kanban, ok := tree.get("models", "kanban"); ok && kanban.kind == '{' {
		for _, agent := range kanban.keys {
			entry := kanban.attrs[agent]
			if !HasAgent(agent) || !entryHasLegacyKanbanTreeKeys(entry) {
				continue
			}
			for _, suffix := range []string{"_model", "_effort"} {
				for _, tier := range ExecutionTiers {
					key := tier + suffix
					if entry.has(key) {
						continue
					}
					if val, exists := entry.get(legacyExecutionTierSources[tier] + suffix); exists {
						entry.setKey(key, val.clone())
					}
				}
				entry.deleteKey("large" + suffix)
				entry.deleteKey("small" + suffix)
			}
		}
	}
}

func OverlayHasExecutionPath(overlay map[string]any, path ...string) bool {
	if OverlayHas(overlay, path...) {
		return true
	}
	if len(path) == 2 && path[0] == "kanban_agents" {
		if src, ok := legacyExecutionTierSources[path[1]]; ok {
			return OverlayHas(overlay, "kanban_agents", src)
		}
	}
	if len(path) == 4 && path[0] == "models" && path[1] == "kanban" {
		for _, suffix := range []string{"_model", "_effort"} {
			for _, tier := range ExecutionTiers {
				if path[3] == tier+suffix {
					return OverlayHas(overlay, "models", "kanban", path[2], legacyExecutionTierSources[tier]+suffix)
				}
			}
		}
	}
	return false
}

type ChatSettings struct {
	Agent  string
	Model  string
	Effort string
}

func fillChatAgentFromKanban(cfg *Config, agent string) {

	if cfg == nil || agent == "" || !HasAgent(agent) {
		return
	}
	if cfg.Models.Chat == nil {
		cfg.Models.Chat = map[string]map[string]string{}
	}
	entry := cfg.Models.Chat[agent]
	if entry == nil {
		entry = map[string]string{}
		cfg.Models.Chat[agent] = entry
	}
	if _, ok := entry["model"]; !ok {
		entry["model"] = KanbanModelFor(cfg.Models.Kanban[agent], "hard")
	}
	if AgentSupportsEffort(agent) {
		if _, ok := entry["effort"]; !ok {
			entry["effort"] = KanbanEffortFor(cfg.Models.Kanban[agent], "hard")
		}
	}
}

func EnsureChatEntry(cfg *Config, agent string) {
	fillChatAgentFromKanban(cfg, agent)
}

func applyChatFallbacks(cfg *Config, raw map[string]any) {
	if cfg == nil {
		return
	}
	if cfg.ChatAgent == "" {
		cfg.ChatAgent = cfg.KanbanAgents["hard"]
	}
	if cfg.Models.Chat == nil {
		cfg.Models.Chat = map[string]map[string]string{}
	}
	modelsRaw, _ := asObject(raw["models"])
	if _, hasChat := modelsRaw["chat"]; !hasChat {
		for _, agent := range AgentNames() {
			fillChatAgentFromKanban(cfg, agent)
		}
		return
	}
	fillChatAgentFromKanban(cfg, cfg.ChatAgent)
}

func derivedChatObject(kanban map[string]any) map[string]any {
	out := map[string]any{}
	for agent, entryRaw := range kanban {
		entry, _ := asObject(entryRaw)
		fields := map[string]any{"model": KanbanModelFor(stringMapFromRaw(entry), "hard")}
		if AgentSupportsEffort(agent) {
			fields["effort"] = entry["hard_effort"]
			if fields["effort"] == nil {
				fields["effort"] = ""
			}
		}
		out[agent] = fields
	}
	return out
}

func stringMapFromRaw(entry map[string]any) map[string]string {
	out := make(map[string]string, len(entry))
	for key, value := range entry {
		text, _ := value.(string)
		out[key] = text
	}
	return out
}

func fillMissingChatRaw(root, provided map[string]any) {
	if root == nil {
		return
	}
	if provided == nil {
		provided = map[string]any{}
	}
	source := withoutLegacyExecutionTierKeys(root)
	if _, exists := provided["chat_agent"]; !exists {
		root["chat_agent"] = chatAgentFromRaw(source)
	}
	if OverlayHas(provided, "models", "chat") {
		return
	}
	modelsRoot, ok := asObject(root["models"])
	if !ok {
		return
	}
	sourceModels, _ := asObject(source["models"])
	kanban, _ := asObject(sourceModels["kanban"])
	modelsRoot["chat"] = derivedChatObject(kanban)
}

func chatAgentFromRaw(root map[string]any) string {
	if agents, ok := asObject(root["kanban_agents"]); ok {
		if text, ok := agents["hard"].(string); ok && text != "" {
			return text
		}
	}
	if text, ok := root["kanban_agent"].(string); ok && text != "" {
		return text
	}
	return defaultAgentName()
}

func ChatAgentFor(cfg *Config) string {
	if cfg == nil {
		return ""
	}
	if cfg.ChatAgent != "" {
		return cfg.ChatAgent
	}
	return cfg.KanbanAgents["hard"]
}

func ResolveChat(cfg *Config) (agent, model, effort string) {
	if cfg == nil {
		return "", "", ""
	}
	agent = ChatAgentFor(cfg)
	entry := cfg.Models.Chat[agent]
	if _, ok := entry["model"]; ok {
		model = entry["model"]
	} else {
		model = KanbanModelFor(cfg.Models.Kanban[agent], "hard")
	}
	if AgentSupportsEffort(agent) {
		if _, ok := entry["effort"]; ok {
			effort = entry["effort"]
		} else {
			effort = KanbanEffortFor(cfg.Models.Kanban[agent], "hard")
		}
	}
	return agent, model, effort
}

func ChatSettingsFor(cfg *Config) ChatSettings {
	agent, model, effort := ResolveChat(cfg)
	return ChatSettings{Agent: agent, Model: model, Effort: effort}
}

func FormatChatModelSummary(cfg *Config, agent string, entry map[string]string) string {
	model := ""
	if entry != nil {
		model = entry["model"]
	}
	if model == "" {
		model = Text("config.cli_default")
	}
	if !AgentSupportsEffort(agent) {
		return model
	}
	effort := ""
	if entry != nil {
		effort = entry["effort"]
	}
	return formatModelEffort(model, effort)
}

type OrchestratorSettings struct {
	Agent  string
	Model  string
	Effort string
}

func fillOrchestratorAgentFromKanban(cfg *Config, agent string) {
	if cfg == nil || agent == "" || !HasAgent(agent) {
		return
	}
	if cfg.Models.Orchestrator == nil {
		cfg.Models.Orchestrator = map[string]map[string]string{}
	}
	entry := cfg.Models.Orchestrator[agent]
	if entry == nil {
		entry = map[string]string{}
		cfg.Models.Orchestrator[agent] = entry
	}
	if _, ok := entry["model"]; !ok {
		entry["model"] = KanbanModelFor(cfg.Models.Kanban[agent], "hard")
	}
	if AgentSupportsEffort(agent) {
		if _, ok := entry["effort"]; !ok {
			entry["effort"] = KanbanEffortFor(cfg.Models.Kanban[agent], "hard")
		}
	}
}

func EnsureOrchestratorEntry(cfg *Config, agent string) {
	if cfg == nil || agent == "" || !HasAgent(agent) {
		return
	}
	if cfg.Models.Orchestrator == nil {
		cfg.Models.Orchestrator = map[string]map[string]string{}
	}
	entry := cfg.Models.Orchestrator[agent]
	if entry == nil {
		entry = map[string]string{}
		cfg.Models.Orchestrator[agent] = entry
	}
	var defaults map[string]string
	defaultFor := func() map[string]string {
		if defaults == nil {
			defaults = DefaultModels().Orchestrator[agent]
		}
		return defaults
	}
	if _, ok := entry["model"]; !ok {
		entry["model"] = defaultFor()["model"]
	}
	if AgentSupportsEffort(agent) {
		if _, ok := entry["effort"]; !ok {
			entry["effort"] = defaultFor()["effort"]
		}
	}
}

func applyOrchestratorFallbacks(cfg *Config, raw map[string]any) {
	if cfg == nil {
		return
	}
	if cfg.OrchestratorAgent == "" {
		cfg.OrchestratorAgent = cfg.KanbanAgents["hard"]
	}
	if cfg.Models.Orchestrator == nil {
		cfg.Models.Orchestrator = map[string]map[string]string{}
	}
	modelsRaw, _ := asObject(raw["models"])
	if _, hasOrch := modelsRaw["orchestrator"]; !hasOrch {
		for _, agent := range AgentNames() {
			fillOrchestratorAgentFromKanban(cfg, agent)
		}
	}
}

func derivedOrchestratorObject(kanban map[string]map[string]string) map[string]any {
	out := map[string]any{}
	for _, agent := range AgentNames() {
		entry := kanban[agent]
		fields := map[string]any{"model": KanbanModelFor(entry, "hard")}
		if AgentSupportsEffort(agent) {
			fields["effort"] = KanbanEffortFor(entry, "hard")
		}
		out[agent] = fields
	}
	return out
}

func validModelFieldString(raw any) (string, bool) {
	text, ok := raw.(string)
	if !ok || strings.ContainsAny(text, "\n\r\x00") {
		return "", false
	}
	return text, true
}

func fillMissingOrchestratorRaw(root, provided map[string]any) {
	if root == nil {
		return
	}
	if provided == nil {
		provided = map[string]any{}
	}
	source := withoutLegacyExecutionTierKeys(root)
	rawAgent, hasAgent := provided["orchestrator_agent"]
	if !hasAgent {
		root["orchestrator_agent"] = chatAgentFromRaw(source)
	} else if _, err := validateAgentRef(rawAgent, AgentNames(), "orchestrator_agent"); err != nil {
		root["orchestrator_agent"] = chatAgentFromRaw(source)
	}
	modelsRoot, ok := asObject(root["models"])
	if !ok {
		return
	}
	resolvedModels := DefaultModels()
	if rawModels, exists := source["models"]; exists {
		if validated, err := validateModels(rawModels); err == nil {
			resolvedModels = validated
		}
	}
	providedModels, _ := asObject(provided["models"])
	providedOrch, hasProvidedOrch := asObject(providedModels["orchestrator"])
	if !hasProvidedOrch {
		modelsRoot["orchestrator"] = derivedOrchestratorObject(resolvedModels.Kanban)
		return
	}
	out := map[string]any{}
	for _, agent := range AgentNames() {
		hardMap := resolvedModels.Kanban[agent]
		provEntry, _ := asObject(providedOrch[agent])
		entry := map[string]any{}
		if val, ok := validModelFieldString(provEntry["model"]); ok {
			entry["model"] = val
		} else {
			entry["model"] = KanbanModelFor(hardMap, "hard")
		}
		if AgentSupportsEffort(agent) {
			if val, ok := validModelFieldString(provEntry["effort"]); ok {
				entry["effort"] = val
			} else {
				entry["effort"] = KanbanEffortFor(hardMap, "hard")
			}
		}
		out[agent] = entry
	}
	modelsRoot["orchestrator"] = out
}

func OrchestratorAgentFor(cfg *Config) string {
	if cfg == nil {
		return ""
	}
	if cfg.OrchestratorAgent != "" {
		return cfg.OrchestratorAgent
	}
	return cfg.KanbanAgents["hard"]
}

func OrchestratorModelFor(cfg *Config, agent string) (model, effort string) {
	if cfg == nil || agent == "" {
		return "", ""
	}
	entry := cfg.Models.Orchestrator[agent]
	var defaults map[string]string
	defaultFor := func() map[string]string {
		if defaults == nil {
			defaults = DefaultModels().Orchestrator[agent]
		}
		return defaults
	}
	if value, ok := entry["model"]; ok {
		model = value
	} else {
		model = defaultFor()["model"]
	}
	if AgentSupportsEffort(agent) {
		if value, ok := entry["effort"]; ok {
			effort = value
		} else {
			effort = defaultFor()["effort"]
		}
	}
	return model, effort
}

func ResolveOrchestrator(cfg *Config) (agent, model, effort string) {
	if cfg == nil {
		return "", "", ""
	}
	agent = OrchestratorAgentFor(cfg)
	model, effort = OrchestratorModelFor(cfg, agent)
	return agent, model, effort
}

func OrchestratorSettingsFor(cfg *Config) OrchestratorSettings {
	agent, model, effort := ResolveOrchestrator(cfg)
	return OrchestratorSettings{Agent: agent, Model: model, Effort: effort}
}

func FormatOrchestratorModelSummary(cfg *Config, agent string) string {
	model, effort := OrchestratorModelFor(cfg, agent)
	if model == "" {
		model = Text("config.cli_default")
	}
	if !AgentSupportsEffort(agent) {
		return model
	}
	return formatModelEffort(model, effort)
}
