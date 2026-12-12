package config

import (
	"cmp"
	"strings"
)

// CombinedReviewRole is the selector for one first-round reviewer covering both
// roles. It has no stage policy or card pin of its own.
const CombinedReviewRole = "PMQA+Security"

func validateCombinedReview(raw any, reviewNames []string) (map[string]map[string]string, error) {
	obj, ok := asObject(raw)
	if !ok {
		return nil, agentDefinitionError("combined_review", Text("config.agent_object"))
	}
	settings := make(map[string]map[string]string, len(TaskScales))
	for _, scale := range TaskScales {
		rawEntry, exists := obj[scale]
		if !exists {
			continue
		}
		entry, ok := asObject(rawEntry)
		path := "combined_review." + scale
		if !ok {
			return nil, agentDefinitionError(path, Text("config.agent_object"))
		}
		values := map[string]string{}
		if rawAgent, exists := entry["agent"]; exists {
			agent, err := validateReviewerChoice(rawAgent, path+".agent", reviewNames)
			if err != nil {
				return nil, err
			}
			values["agent"] = agent
		}
		for _, field := range []string{"model", "effort"} {
			if rawValue, exists := entry[field]; exists {
				value, ok := rawValue.(string)
				if !ok {
					return nil, agentDefinitionError(path+"."+field, Text("config.string"))
				}
				if strings.ContainsAny(value, "\n\r\x00") {
					return nil, configErrorf("config.models_must_not_contain_line_breaks_or_nul", "combined_review", scale, field)
				}
				values[field] = value
			}
		}
		if len(values) > 0 {
			if values["agent"] == "" {
				return nil, agentDefinitionError(path+".agent", Text("config.agent_name"))
			}
			settings[scale] = values
		}
	}
	if len(settings) == 0 {
		return nil, nil
	}
	return settings, nil
}

func combinedReviewModel(cfg *Config, agent, scale string) (string, string) {
	entry := cfg.CombinedReview[scale]
	if len(entry) == 0 {
		return ReviewModelFor(cfg, agent, "PMQA", scale)
	}
	defaults := cfg.Models.Review[agent]
	if ReviewerFor(cfg, scale, CombinedReviewRole) != agent {
		return defaults["model"], defaults["effort"]
	}
	return cmp.Or(entry["model"], defaults["model"]), cmp.Or(entry["effort"], defaults["effort"])
}

// mergeCombinedReviewOwners keeps inherited model and effort only when the
// overlay selects the same owner. A project may still override either field.
func mergeCombinedReviewOwners(scope, overlay, merged map[string]any) {
	for _, scale := range TaskScales {
		rawAgent, _ := OverlayGet(overlay, "combined_review", scale, "agent")
		agent, ok := rawAgent.(string)
		if !ok {
			continue
		}
		rawBaseAgent, _ := OverlayGet(scope, "combined_review", scale, "agent")
		baseAgent, _ := rawBaseAgent.(string)
		if agent == baseAgent {
			continue
		}
		for _, field := range []string{"model", "effort"} {
			path := []string{"combined_review", scale, field}
			if !OverlayHas(overlay, path...) {
				OverlayDelete(merged, path...)
			}
		}
	}
}
