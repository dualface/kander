package config

import "slices"

// Legacy execution tier mappings fold large/small keys into the four difficulty
// tiers before merging or validation.
var legacyExecutionTierSources = map[string]string{
	"routine":  "small",
	"standard": "small",
	"hard":     "large",
	"frontier": "large",
}

// LegacyExecutionTierForSize maps a legacy SIZE value ("large" or "small") to
// its execution tier ("hard" or "standard").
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

// withoutLegacyExecutionTierKeys returns doc unchanged when it carries no legacy
// execution tier keys, or a deep copy with those keys folded into the four tiers.
func withoutLegacyExecutionTierKeys(doc map[string]any) map[string]any {
	if !hasLegacyExecutionTierKeys(doc) {
		return doc
	}
	copied := cloneRawObjectDeep(doc)
	FoldLegacyExecutionTierKeys(copied)
	return copied
}

// FoldLegacyExecutionTierKeys rewrites legacy large/small keys under
// kanban_agents and models.kanban.* into routine/standard/hard/frontier keys
// in place, keeping any explicit tier key and deleting the legacy keys.
func FoldLegacyExecutionTierKeys(doc map[string]any) {
	if doc == nil {
		return
	}
	foldRawKanbanAgents(doc)
	foldRawKanbanModels(doc)
}

func foldRawKanbanAgents(doc map[string]any) {
	agentsRaw, ok := doc["kanban_agents"].(map[string]any)
	if !ok {
		return
	}
	_, hasLarge := agentsRaw["large"]
	_, hasSmall := agentsRaw["small"]
	if !hasLarge && !hasSmall {
		return
	}
	out := cloneRawObjectDeep(agentsRaw)
	for _, tier := range ExecutionTiers {
		if _, exists := out[tier]; exists {
			continue
		}
		if val, exists := out[legacyExecutionTierSources[tier]]; exists {
			out[tier] = cloneRawValue(val)
		}
	}
	delete(out, "large")
	delete(out, "small")
	doc["kanban_agents"] = out
}

func foldRawKanbanModels(doc map[string]any) {
	modelsRaw, ok := doc["models"].(map[string]any)
	if !ok {
		return
	}
	kanbanRaw, ok := modelsRaw["kanban"].(map[string]any)
	if !ok {
		return
	}
	changed := false
	kanbanOut := make(map[string]any, len(kanbanRaw))
	for agent, entryRaw := range kanbanRaw {
		entry, ok := entryRaw.(map[string]any)
		if !HasAgent(agent) || !ok || !entryHasLegacyKanbanKeys(entry) {
			kanbanOut[agent] = entryRaw
			continue
		}
		changed = true
		out := cloneRawObjectDeep(entry)
		for _, suffix := range []string{"_model", "_effort"} {
			for _, tier := range ExecutionTiers {
				key := tier + suffix
				if _, exists := out[key]; exists {
					continue
				}
				if val, exists := out[legacyExecutionTierSources[tier]+suffix]; exists {
					out[key] = cloneRawValue(val)
				}
			}
			delete(out, "large"+suffix)
			delete(out, "small"+suffix)
		}
		kanbanOut[agent] = out
	}
	if !changed {
		return
	}
	modelsOut := cloneRawObject(modelsRaw)
	modelsOut["kanban"] = kanbanOut
	doc["models"] = modelsOut
}

func entryHasLegacyKanbanKeys(entry map[string]any) bool {
	return slices.ContainsFunc([]string{"large_model", "small_model", "large_effort", "small_effort"}, func(key string) bool {
		_, exists := entry[key]
		return exists
	})
}

// OverlayHasExecutionPath reports overlay presence for an execution tier path,
// including legacy large/small keys that fold into that tier on the original document.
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

// ChatSettings is the execution agent and model pair a TUI chat session uses.
type ChatSettings struct {
	Agent  string
	Model  string
	Effort string
}

func chatAllowedFields(agent string) map[string]struct{} {
	allowed := map[string]struct{}{"model": {}}
	if AgentSupportsEffort(agent) {
		allowed["effort"] = struct{}{}
	}
	return allowed
}

func chatFieldsFromKanban(agent string, kanban map[string]string) map[string]string {
	out := map[string]string{"model": KanbanModelFor(kanban, "hard")}
	if AgentSupportsEffort(agent) {
		out["effort"] = KanbanEffortFor(kanban, "hard")
	}
	return out
}

func chatModelDefaults() map[string]map[string]string {
	kanban := kanbanModelDefaults()
	names := AgentNames()
	out := make(map[string]map[string]string, len(names))
	for _, name := range names {
		out[name] = chatFieldsFromKanban(name, kanban[name])
	}
	return out
}

func fillChatAgentFromKanban(cfg *Config, agent string) {
	// An agent this version does not know has no Chat entry to fill; creating one
	// would shadow the entry a newer version wrote for it.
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

// EnsureChatEntry fills missing Chat model/effort keys for agent from that
// agent's effective kanban hard values, so Options can show a concrete field.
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

// fillMissingChatRaw replaces default Chat values with this document's kanban
// hard settings when the source omitted chat_agent or models.chat.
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

// ChatAgentFor returns the execution agent a chat session uses. A missing
// chat_agent falls back to the effective hard execution agent.
func ChatAgentFor(cfg *Config) string {
	if cfg == nil {
		return ""
	}
	if cfg.ChatAgent != "" {
		return cfg.ChatAgent
	}
	return cfg.KanbanAgents["hard"]
}

// ResolveChat returns the effective chat agent, model, and effort. Missing
// chat fields fall back to the agent's effective kanban hard values.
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

// ChatSettingsFor is the shared resolver PreviewChat and StartChat use for
// the effective Chat agent, model, and effort.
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
