package config

import (
	"slices"

	"github.com/dualface/kander/v2/internal/fs"
)

type V1ConfigSummary struct {
	Path                 string   `json:"path"`
	Exists               bool     `json:"exists"`
	HasServerURL         bool     `json:"has_server_url"`
	PreservedKeys        []string `json:"preserved_keys,omitempty"`
	LegacyExecutionTiers []string `json:"legacy_execution_tiers,omitempty"`
	RetiredKeys          []string `json:"retired_keys,omitempty"`
	LegacyInlineAgents   []string `json:"legacy_inline_agents,omitempty"`
}

var v1PreservedTopKeys = map[string]struct{}{
	"welcome_complete":         {},
	"language":                 {},
	"agent_language":           {},
	"launcher":                 {},
	"kanban_agent":             {},
	"kanban_agents":            {},
	"chat_agent":               {},
	"reviewers":                {},
	"review_stages":            {},
	"review_mode":              {},
	"combined_review":          {},
	"models":                   {},
	"tui":                      {},
	"issue":                    {},
	"git":                      {},
	"server":                   {},
	"project":                  {},
	"host":                     {},
	"extended_launch_timeouts": {},
	"auto_dismiss":             {},
	"rules_auto_update":        {},
}

func InspectV1ConfigMigration() (V1ConfigSummary, error) {
	path, err := ConfigPath()
	if err != nil {
		return V1ConfigSummary{}, err
	}
	return InspectV1ConfigMigrationAt(path)
}

func InspectV1ConfigMigrationAt(path string) (V1ConfigSummary, error) {
	summary := V1ConfigSummary{Path: path}
	abs, anchor, err := resolveFileAnchor(path)
	if err != nil {
		return summary, err
	}
	data, exists, err := fs.ReadRegularFileIfExists(anchor, abs)
	if err != nil {
		return summary, configErrorfWrap(err, "config.failed_to_read_config", path, err.Error())
	}
	if !exists {
		return summary, nil
	}
	tree, err := parseJSONTree(data)
	if err != nil {
		return summary, configErrorfWrap(err, "config.failed_to_read_config", path, err.Error())
	}
	if tree.kind != '{' {
		return summary, configErrorf("config.config_root_must_be_a_json_object")
	}
	summary.Exists = true
	if serverNode, ok := tree.get("server"); ok && serverNode.kind == '{' {
		if url, ok := serverNode.stringAt("url"); ok && url != "" {
			summary.HasServerURL = true
		}
	}
	for _, key := range tree.keys {
		if containsKey(v1PreservedTopKeys, key) {
			summary.PreservedKeys = append(summary.PreservedKeys, key)
		}
		if slices.Contains(retiredTopLevelKeys, key) {
			summary.RetiredKeys = append(summary.RetiredKeys, key)
		}
	}
	if agents, ok := tree.get("kanban_agents"); ok && agents.kind == '{' {
		for _, legacy := range []string{"large", "small"} {
			if agents.has(legacy) {
				summary.LegacyExecutionTiers = append(summary.LegacyExecutionTiers, "kanban_agents."+legacy)
			}
		}
	}
	if kanbanModels, ok := tree.get("models", "kanban"); ok && kanbanModels.kind == '{' {
		for _, agent := range kanbanModels.keys {
			entry := kanbanModels.attrs[agent]
			if entry == nil || entry.kind != '{' {
				continue
			}
			for _, field := range []string{"large_model", "small_model", "large_effort", "small_effort"} {
				if entry.has(field) {
					summary.LegacyExecutionTiers = append(summary.LegacyExecutionTiers, "models.kanban."+agent+"."+field)
				}
			}
		}
	}
	if agentsNode, ok := tree.get("agents"); ok && agentsNode.kind == '{' {
		for _, name := range agentsNode.keys {
			entry := agentsNode.attrs[name]
			if entry == nil || entry.kind != '{' {
				continue
			}
			hasLegacyInline := false
			for _, field := range entry.keys {
				switch {
				case field == "install_rules":
					summary.RetiredKeys = append(summary.RetiredKeys, "agents."+name+".install_rules")
				case containsKey(hostSettingKeys, field):
					summary.PreservedKeys = append(summary.PreservedKeys, "agents."+name+"."+field)
				case IsLegacyAgentInlineField(field):
					hasLegacyInline = true
				}
			}
			if hasLegacyInline {
				summary.LegacyInlineAgents = append(summary.LegacyInlineAgents, name)
			}
		}
	}
	slices.Sort(summary.PreservedKeys)
	slices.Sort(summary.LegacyExecutionTiers)
	slices.Sort(summary.RetiredKeys)
	slices.Sort(summary.LegacyInlineAgents)
	return summary, nil
}
