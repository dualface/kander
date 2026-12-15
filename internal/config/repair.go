package config

import (
	"encoding/json"
	"maps"
	"reflect"
	"slices"

	"github.com/dualface/kander/v2/internal/fs"
)

// RepairResult records what doctor changed in the on-disk config, without holding any config value.
type RepairResult struct {
	Path       string
	BackupPath string
	Created    bool
	Changed    bool
}

// Repair fixes the schema, then calls adjust for environment-dependent choices, and backs up and atomically saves once validation passes.
// A plain Load never repairs; a read failure leaves the file untouched, and a config that is already valid and needs no adjustment is not rewritten.
func Repair(adjust func(*Config)) (*Config, RepairResult, error) {
	path, err := ConfigPath()
	result := RepairResult{Path: path}
	if err != nil {
		return nil, result, err
	}
	var cfg *Config
	err = withConfigLock(path, func() error {
		var repairErr error
		cfg, result, repairErr = repairAt(path, adjust)
		return repairErr
	})
	return cfg, result, err
}

func repairAt(path string, adjust func(*Config)) (*Config, RepairResult, error) {
	result := RepairResult{Path: path}
	abs, anchor, err := resolveFileAnchor(path)
	if err != nil {
		return nil, result, err
	}
	data, exists, err := fs.ReadRegularFileIfExists(anchor, abs)
	if err != nil {
		return nil, result, err
	}
	raw, _ := decodeJSON(data)
	// Broken JSON is never guessed at; a parseable object keeps every legal setting field by field.
	if !json.Valid(data) {
		raw = nil
	}
	// Repair works on the settings this version knows. What it ignores stays in the
	// file: encodeConfigKeeping writes it back, and the comparison below counts it as kept.
	var kept []Ignored
	var foldedProvided map[string]any
	if obj, ok := raw.(map[string]any); ok {
		kept = ignoredOfDocument(obj)
		foldedProvided = cloneRawObjectDeep(obj)
		DropRetiredKeys(foldedProvided)
		FoldLegacyExecutionTierKeys(foldedProvided)
	}
	cfg, err := repairValues(raw)
	if err != nil {
		return nil, result, err
	}
	beforeAgents := maps.Clone(cfg.KanbanAgents)
	beforeModels := cloneNested(cfg.Models.Kanban)
	if adjust != nil {
		adjust(cfg)
	}
	var payload []byte
	if exists && foldedProvided != nil {
		tree, err := encodeConfigKeepingTree(cfg, kept)
		if err != nil {
			return nil, result, err
		}
		preserveExplicitExecutionKeysTree(tree, foldedProvided, beforeAgents, cfg.KanbanAgents, beforeModels, cfg.Models.Kanban)
		payload, err = tree.formatIndent()
		if err != nil {
			return nil, result, err
		}
	} else {
		payload, err = encodeConfigKeeping(cfg, kept)
		if err != nil {
			return nil, result, err
		}
	}
	normalized, err := decodeJSON(payload)
	if err != nil {
		return nil, result, err
	}
	if _, err := Validate(cloneRawValue(normalized)); err != nil {
		return nil, result, err
	}
	if exists && reflect.DeepEqual(raw, normalized) {
		return cfg, result, nil
	}
	if exists {
		backup, err := writeBackupAt(anchor, abs, data)
		if err != nil {
			return nil, result, err
		}
		result.BackupPath = backup
	}
	// Directory creation and permission behavior follow Save; no legacy config migration or private permission check is introduced.
	if err := writeTextAtomicAt(path, string(payload), true); err != nil {
		return nil, result, err
	}
	result.Created = !exists
	result.Changed = true
	return cfg, result, nil
}

func repairValues(raw any) (*Config, error) {
	defaults := DefaultConfig()
	// doctor defaults to English when the config names no valid language.
	defaults.Language = "en"
	if lang := CLILanguage(); contains(Languages, lang) {
		defaults.Language = lang
	}
	provided, ok := asObject(raw)
	if ok {
		// Clone so later review_stages backfill cannot alias the raw map that
		// repairAt compares against the encoded result to decide whether to write.
		provided = cloneRawObjectDeep(provided)
		DropRetiredKeys(provided)
	}
	// A missing agent_language follows the interface language the config will end up with, so a Chinese
	// config repaired by doctor keeps talking Chinese instead of picking up doctor's English default.
	if lang, err := validateChoice(provided["language"], Languages, "language"); err == nil {
		defaults.AgentLanguage = DefaultAgentLanguage(lang)
	} else {
		defaults.AgentLanguage = DefaultAgentLanguage(defaults.Language)
	}
	if rawAgents, ok := provided["agents"]; ok {
		hostSettings, err := agentHostEntries(rawAgents)
		if err != nil {
			return nil, err
		}
		defaults.Agents = hostSettings
	}
	if rawReviewers, ok := asObject(provided["reviewers"]); ok {
		normalized, normErr := NormalizeReviewers(rawReviewers)
		if normErr != nil {
			// Fall back to the raw object so a flat legacy map is still scanned.
			normalized = rawReviewers
		}
		for _, scale := range TaskScales {
			roles, _ := asObject(normalized[scale])
			for _, role := range historicalReviewRoles {
				agent := ""
				if roles != nil {
					agent, _ = roles[role].(string)
				}
				if agent == "" {
					agent, _ = rawReviewers[role].(string)
				}
				if agent != "" && HasAgent(agent) && !HasReviewTemplate(agent) {
					path := "reviewers." + role
					if roles != nil {
						path = "reviewers." + scale + "." + role
					}
					return nil, configErrorf("config.reviewer_missing_template", path, agent)
				}
			}
		}
	}
	if agent, err := validateAgentRef(provided["kanban_agent"], AgentNames(), "kanban_agent"); err == nil {
		defaults.KanbanAgent = agent
		for _, tier := range ExecutionTiers {
			defaults.KanbanAgents[tier] = agent
		}
	}
	root, err := DocumentFromConfig(defaults)
	if err != nil {
		return nil, err
	}
	reviewStagesSpec.fillMissingScales(provided)
	reviewersSpec.fillMissingScales(provided)
	FoldLegacyReviewRoleKeys(provided)
	FoldLegacyExecutionTierKeys(provided)
	seedOmittedSections(root, provided)
	recoverConfigFields(root, provided, root)
	keepSharedKanbanModels(root, provided)
	fillMissingChatRaw(root, provided)
	return Validate(root)
}

// keepSharedKanbanModels clears the default size models that recovery left beside
// a saved legacy shared model; see sharedOnlyModelKeys.
func keepSharedKanbanModels(root, provided map[string]any) {
	models, _ := asObject(provided["models"])
	saved, _ := asObject(models["kanban"])
	repairedModels, _ := asObject(root["models"])
	repaired, _ := asObject(repairedModels["kanban"])
	defaults := DefaultModels().Kanban
	for agent, raw := range saved {
		entry, _ := asObject(raw)
		target, ok := asObject(repaired[agent])
		// An agent without a shared model field ignores the saved key. Only the
		// defaults tell: recovery copies the saved key into root either way.
		if _, shared := defaults[agent]["model"]; !ok || !shared {
			continue
		}
		for _, key := range sharedOnlyModelKeys(entry) {
			target[key] = ""
		}
	}
}

// seedOmittedSections gives root an empty object for each omitted section that the
// file holds as an object. recoverConfigFields only revisits keys root already has,
// so without the seed a valid server or project binding is dropped. With the seed
// it first tries the file's whole section; when that fails validation the section
// falls back to the empty object, which the encoding omits. A section with several
// known keys therefore keeps its valid keys only if every key is valid.
func seedOmittedSections(root, provided map[string]any) {
	for _, name := range omittedConfigSections {
		if _, present := root[name]; present {
			continue
		}
		if _, ok := asObject(provided[name]); ok {
			section := map[string]any{}
			if name == "combined_review" {
				// Recover either valid scale even when the other fails validation.
				for _, scale := range TaskScales {
					section[scale] = map[string]any{}
				}
			}
			root[name] = section
		}
	}
}

// A wholly valid section is accepted as is; otherwise it is restored key by key from the default schema, and validation always goes through Validate.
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

// preserveExplicitExecutionKeysTree keeps repaired execution tier keys explicit
// only where the folded input already declared them or an adjust callback
// changed them, mutating the jsonTree directly to preserve key order without
// re-decoding. Materializing default-only tier keys in global config.json would
// block adjacent tier fallbacks from sparse project overlays after version
// refresh or doctor repair.
func preserveExplicitExecutionKeysTree(
	tree *jsonTree,
	foldedProvided map[string]any,
	beforeAgents, afterAgents map[string]string,
	beforeModels, afterModels map[string]map[string]string,
) {
	if tree == nil || tree.kind != '{' {
		return
	}
	if docAgents, ok := tree.get("kanban_agents"); ok && docAgents.kind == '{' {
		origAgents, hasOrigAgents := asObject(foldedProvided["kanban_agents"])
		for _, tier := range ExecutionTiers {
			_, inOrig := origAgents[tier]
			if !inOrig && afterAgents[tier] == beforeAgents[tier] {
				docAgents.deleteKey(tier)
			}
		}
		if len(docAgents.keys) == 0 && !hasOrigAgents {
			tree.deleteKey("kanban_agents")
		}
	}
	if docModels, ok := tree.get("models"); ok && docModels.kind == '{' {
		if docKanban, ok := docModels.get("kanban"); ok && docKanban.kind == '{' {
			origModels, _ := asObject(foldedProvided["models"])
			origKanban, hasOrigKanban := asObject(origModels["kanban"])
			for _, agent := range slices.Clone(docKanban.keys) {
				if !HasAgent(agent) {
					continue
				}
				docEntry := docKanban.attrs[agent]
				if docEntry == nil || docEntry.kind != '{' {
					continue
				}
				origEntry, hasOrigEntry := asObject(origKanban[agent])
				for _, key := range slices.Clone(docEntry.keys) {
					_, inOrig := origEntry[key]
					if !inOrig && afterModels[agent][key] == beforeModels[agent][key] {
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
