package config

import (
	"maps"
	"slices"
	"testing"

	"github.com/dualface/kander/v2/internal/fs"
)

type RepairResult struct {
	Path       string
	BackupPath string
	Created    bool
	Changed    bool
}

var repairAfterReplaceHook func(backupPath string)

func SetRepairAfterReplaceHookForTest(t testing.TB, hook func(backupPath string)) {
	t.Helper()
	prev := repairAfterReplaceHook
	repairAfterReplaceHook = hook
	t.Cleanup(func() { repairAfterReplaceHook = prev })
}

func Repair(adjust func(*Config)) (*Config, RepairResult, error) {
	return RepairWithBackupHook(adjust, nil)
}

func RepairWithBackupHook(adjust func(*Config), beforeReplace func(backupPath string)) (*Config, RepairResult, error) {
	path, err := ConfigPath()
	result := RepairResult{Path: path}
	if err != nil {
		return nil, result, err
	}
	var cfg *Config
	err = withConfigLock(path, func() error {
		var repairErr error
		cfg, result, repairErr = repairAt(path, adjust, beforeReplace)
		return repairErr
	})
	return cfg, result, err
}

func repairAt(path string, adjust func(*Config), beforeReplace func(string)) (*Config, RepairResult, error) {
	result := RepairResult{Path: path}
	abs, anchor, err := resolveFileAnchor(path)
	if err != nil {
		return nil, result, err
	}
	data, exists, err := fs.ReadRegularFileIfExists(anchor, abs)
	if err != nil {
		return nil, result, err
	}
	var origTree *jsonTree
	if exists {
		if parsed, parseErr := parseJSONTree(data); parseErr == nil {
			origTree = parsed
		}
	}

	var kept []Ignored
	var foldedTree *jsonTree
	if origTree != nil && origTree.kind == '{' {
		kept = ignoredOfTree(origTree)
		foldedTree = origTree.clone()
		dropRetiredTreeKeys(foldedTree)
		foldLegacyExecutionTierTreeKeys(foldedTree)
	}
	cfg, err := repairValuesTree(origTree)
	if err != nil {
		return nil, result, err
	}
	beforeAgents := maps.Clone(cfg.KanbanAgents)
	beforeModels := cloneNested(cfg.Models.Kanban)
	if adjust != nil {
		adjust(cfg)
	}
	outTree, err := encodeConfigKeepingTree(cfg, kept)
	if err != nil {
		return nil, result, err
	}
	if exists && foldedTree != nil {
		preserveExplicitExecutionKeysTree(outTree, foldedTree, beforeAgents, cfg.KanbanAgents, beforeModels, cfg.Models.Kanban)
	}
	if _, err := Validate(outTree.toAny()); err != nil {
		return nil, result, err
	}
	if exists && origTree.equal(outTree) {
		return cfg, result, nil
	}
	payload, err := outTree.formatIndent()
	if err != nil {
		return nil, result, err
	}
	if exists {
		backup, err := writeBackupAt(anchor, abs, data)
		if err != nil {
			return nil, result, err
		}
		result.BackupPath = backup
		if beforeReplace != nil {
			beforeReplace(backup)
		}
	}

	if err := writeTextAtomicAt(path, string(payload), true); err != nil {
		return nil, result, err
	}
	if repairAfterReplaceHook != nil {
		repairAfterReplaceHook(result.BackupPath)
	}
	result.Created = !exists
	result.Changed = true
	return cfg, result, nil
}

func repairValues(raw any) (*Config, error) {
	var tree *jsonTree
	if obj, ok := asObject(raw); ok {
		var err error
		tree, err = treeFromObject(obj)
		if err != nil {
			return nil, err
		}
	}
	return repairValuesTree(tree)
}

func repairValuesTree(origTree *jsonTree) (*Config, error) {
	defaults := DefaultConfig()

	defaults.Language = "en"
	if lang := CLILanguage(); contains(Languages, lang) {
		defaults.Language = lang
	}
	var providedTree *jsonTree
	if origTree != nil && origTree.kind == '{' {
		providedTree = origTree.clone()
		dropRetiredTreeKeys(providedTree)
	}

	if langNode, ok := providedTree.get("language"); ok {
		if lang, err := validateChoice(langNode.toAny(), Languages, "language"); err == nil {
			defaults.AgentLanguage = DefaultAgentLanguage(lang)
		} else {
			defaults.AgentLanguage = DefaultAgentLanguage(defaults.Language)
		}
	} else {
		defaults.AgentLanguage = DefaultAgentLanguage(defaults.Language)
	}
	if rawAgents, ok := providedTree.get("agents"); ok {
		hostSettings, err := agentHostEntries(rawAgents.toAny())
		if err != nil {
			return nil, err
		}
		defaults.Agents = hostSettings
	}
	if rawReviewers, ok := providedTree.get("reviewers"); ok && rawReviewers.kind == '{' {
		normWrap := newObjectTree()
		normWrap.setKey("reviewers", rawReviewers.clone())
		normalized := rawReviewers
		if reviewersSpec.normalizeTreeField(normWrap) == nil {
			if sec, ok := normWrap.get("reviewers"); ok && sec.kind == '{' {
				normalized = sec
			}
		}
		for _, scale := range TaskScales {
			roles, hasRoles := normalized.get(scale)
			hasRoles = hasRoles && roles.kind == '{'
			for _, role := range historicalReviewRoles {
				agent := ""
				if hasRoles {
					agent, _ = roles.stringAt(role)
				}
				if agent == "" {
					agent, _ = rawReviewers.stringAt(role)
				}
				if agent != "" && HasAgent(agent) && !HasReviewTemplate(agent) {
					path := "reviewers." + role
					if hasRoles {
						path = "reviewers." + scale + "." + role
					}
					return nil, configErrorf("config.reviewer_missing_template", path, agent)
				}
			}
		}
	}
	if kaNode, ok := providedTree.get("kanban_agent"); ok {
		if agent, err := validateAgentRef(kaNode.toAny(), AgentNames(), "kanban_agent"); err == nil {
			defaults.KanbanAgent = agent
			for _, tier := range ExecutionTiers {
				defaults.KanbanAgents[tier] = agent
			}
		}
	}
	root, err := DocumentFromConfig(defaults)
	if err != nil {
		return nil, err
	}
	if providedTree != nil {
		reviewStagesSpec.fillMissingScalesTree(providedTree)
		reviewersSpec.fillMissingScalesTree(providedTree)
		foldLegacyReviewRoleTreeKeys(providedTree)
		foldLegacyExecutionTierTreeKeys(providedTree)
	}
	provided := providedTree.objectMap()
	seedOmittedSections(root, provided)
	recoverConfigFields(root, provided, root)
	keepSharedKanbanModels(root, provided)
	fillMissingChatRaw(root, provided)
	return Validate(root)
}

func keepSharedKanbanModels(root, provided map[string]any) {
	models, _ := asObject(provided["models"])
	saved, _ := asObject(models["kanban"])
	repairedModels, _ := asObject(root["models"])
	repaired, _ := asObject(repairedModels["kanban"])
	defaults := DefaultModels().Kanban
	for agent, raw := range saved {
		entry, _ := asObject(raw)
		target, ok := asObject(repaired[agent])
		if _, shared := defaults[agent]["model"]; !ok || !shared {
			continue
		}
		sharedModel, _ := target["model"].(string)
		if sharedModel == "" {
			continue
		}
		effective := map[string]any{"model": sharedModel}
		for key, val := range entry {
			if key == "model" {
				continue
			}
			if str, ok := val.(string); ok {
				if targetStr, ok := target[key].(string); ok && targetStr == str {
					effective[key] = str
				}
			}
		}
		for _, key := range sharedOnlyModelKeys(effective) {
			target[key] = ""
		}
	}
}

func seedOmittedSections(root, provided map[string]any) {
	for _, name := range omittedConfigSections {
		if _, present := root[name]; present {
			continue
		}
		if _, ok := asObject(provided[name]); ok {
			section := map[string]any{}
			if name == "combined_review" {

				for _, scale := range TaskScales {
					section[scale] = map[string]any{}
				}
			}
			root[name] = section
		}
	}
}

func recoverConfigFields(target, provided, root map[string]any) {
	for _, key := range slices.Sorted(maps.Keys(target)) {
		value, exists := provided[key]
		if !exists {
			continue
		}
		previous := target[key]
		target[key] = value
		if _, err := Validate(root); err == nil {
			continue
		}
		target[key] = previous
		oldObject, oldOK := asObject(previous)
		newObject, newOK := asObject(value)
		if oldOK && newOK {
			recoverConfigFields(oldObject, newObject, root)
		}
	}
}

func preserveExplicitExecutionKeysTree(
	tree, foldedProvided *jsonTree,
	beforeAgents, afterAgents map[string]string,
	beforeModels, afterModels map[string]map[string]string,
) {
	if tree == nil || tree.kind != '{' {
		return
	}
	if docAgents, ok := tree.get("kanban_agents"); ok && docAgents.kind == '{' {
		origAgents, hasOrigAgents := foldedProvided.get("kanban_agents")
		hasOrigAgents = hasOrigAgents && origAgents.kind == '{'
		for _, tier := range ExecutionTiers {
			if (!hasOrigAgents || !origAgents.has(tier)) && afterAgents[tier] == beforeAgents[tier] {
				docAgents.deleteKey(tier)
			}
		}
		if len(docAgents.keys) == 0 && !hasOrigAgents {
			tree.deleteKey("kanban_agents")
		}
	}
	if docModels, ok := tree.get("models"); ok && docModels.kind == '{' {
		if docKanban, ok := docModels.get("kanban"); ok && docKanban.kind == '{' {
			origKanban, hasOrigKanban := foldedProvided.get("models", "kanban")
			hasOrigKanban = hasOrigKanban && origKanban.kind == '{'
			for _, agent := range slices.Clone(docKanban.keys) {
				if !HasAgent(agent) {
					continue
				}
				docEntry := docKanban.attrs[agent]
				if docEntry == nil || docEntry.kind != '{' {
					continue
				}
				origEntry, hasOrigEntry := origKanban.get(agent)
				hasOrigEntry = hasOrigEntry && origEntry.kind == '{'
				for _, key := range slices.Clone(docEntry.keys) {
					if (!hasOrigEntry || !origEntry.has(key)) && afterModels[agent][key] == beforeModels[agent][key] {
						docEntry.deleteKey(key)
					}
				}
				if len(docEntry.keys) == 0 && !hasOrigEntry {
					docKanban.deleteKey(agent)
				}
			}
			if len(docKanban.keys) == 0 && !hasOrigKanban {
				docModels.deleteKey("kanban")
			}
		}
	}
}
