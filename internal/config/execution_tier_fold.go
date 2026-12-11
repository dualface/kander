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

func executionTierSet() map[string]struct{} {
	allowed := make(map[string]struct{}, len(ExecutionTiers))
	for _, tier := range ExecutionTiers {
		allowed[tier] = struct{}{}
	}
	return allowed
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
				entry, ok := entryRaw.(map[string]any)
				if !ok {
					continue
				}
				for _, key := range []string{"large_model", "small_model", "large_effort", "small_effort"} {
					if _, exists := entry[key]; exists {
						return true
					}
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
		src := legacyExecutionTierSources[tier]
		if val, exists := out[src]; exists {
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
		if !HasAgent(agent) {
			kanbanOut[agent] = entryRaw
			continue
		}
		entry, ok := entryRaw.(map[string]any)
		if !ok {
			kanbanOut[agent] = entryRaw
			continue
		}
		if !entryHasLegacyKanbanKeys(entry) {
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
				srcKey := legacyExecutionTierSources[tier] + suffix
				if val, exists := out[srcKey]; exists {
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
					src := legacyExecutionTierSources[tier] + suffix
					return OverlayHas(overlay, "models", "kanban", path[2], src)
				}
			}
		}
	}
	return false
}
