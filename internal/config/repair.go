package config

import (
	"encoding/json"
	"maps"
	"path/filepath"
	"reflect"
	"strings"
	"time"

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
	abs, err := lexicalAbsolute(path)
	if err != nil {
		return nil, result, err
	}
	anchor, err := volumeAnchor(abs)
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
	beforeModels := cloneKanbanModels(cfg.Models.Kanban)
	if adjust != nil {
		adjust(cfg)
	}
	payload, err := encodeConfigKeeping(cfg, kept)
	if err != nil {
		return nil, result, err
	}
	if exists && foldedProvided != nil {
		payload, err = preserveExplicitExecutionKeys(payload, foldedProvided, beforeAgents, cfg.KanbanAgents, beforeModels, cfg.Models.Kanban)
		if err != nil {
			return nil, result, err
		}
	}
	if _, err := ValidateJSON(payload); err != nil {
		return nil, result, err
	}
	normalized, err := decodeJSON(payload)
	if err != nil {
		return nil, result, err
	}
	if exists && reflect.DeepEqual(raw, normalized) {
		return cfg, result, nil
	}
	if exists {
		backup := abs + ".bak." + time.Now().UTC().Format("20060102T150405.000000000")
		if err := fs.WriteTextAtomicInherited(anchor, backup, string(data), false); err != nil {
			return nil, result, err
		}
		result.BackupPath = backup
	}
	// Directory creation and permission behavior follow Save; no legacy config migration or private permission check is introduced.
	if err := fs.EnsureInheritedDirectoryPath(filepath.Dir(abs)); err != nil {
		return nil, result, wrapSaveError(path, err)
	}
	if err := fs.WriteTextAtomicInherited(anchor, abs, string(payload), true); err != nil {
		return nil, result, wrapSaveError(path, err)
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
	if raw, ok := provided["agents"]; ok {
		hostSettings, err := agentHostEntries(raw)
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
	data, err := encodeConfig(defaults)
	if err != nil {
		return nil, err
	}
	decoded, err := decodeJSON(data)
	if err != nil {
		return nil, err
	}
	root, _ := asObject(decoded)
	fillMissingReviewStageScales(provided)
	fillMissingReviewerScales(provided)
	FoldLegacyReviewRoleKeys(provided)
	FoldLegacyExecutionTierKeys(provided)
	seedOmittedSections(root, provided)
	recoverConfigFields(root, provided, root)
	keepSharedKanbanModels(root, provided)
	fillMissingChatRaw(root, provided)
	cfg, err := Validate(root)
	if err != nil {
		return nil, err
	}
	return cfg, nil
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

// omittedSections lists the JSON names of the Config sections whose encoding drops
// an empty value, so the encoded defaults carry no key for them. agents is left out:
// repairValues restores it from its own entries.
var omittedSections = func() []string {
	typ := reflect.TypeOf(Config{})
	var names []string
	for i := 0; i < typ.NumField(); i++ {
		name, ok := jsonName(typ.Field(i))
		if !ok || name == "agents" {
			continue
		}
		_, options, _ := strings.Cut(typ.Field(i).Tag.Get("json"), ",")
		if strings.Contains(options, "omitzero") || strings.Contains(options, "omitempty") {
			names = append(names, name)
		}
	}
	return names
}()

// seedOmittedSections gives root an empty object for each omitted section that the
// file holds as an object. recoverConfigFields only revisits keys root already has,
// so without the seed a valid server or project binding is dropped. With the seed
// it first tries the file's whole section; when that fails validation the section
// falls back to the empty object, which the encoding omits. A section with several
// known keys therefore keeps its valid keys only if every key is valid.
func seedOmittedSections(root, provided map[string]any) {
	for _, name := range omittedSections {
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

// fillMissingReviewerScales copies the present scale onto a missing one so
// doctor preserves a one-sided reviewers object instead of replacing the gap
// with defaults. Both missing keeps the encoded defaults.
func fillMissingReviewerScales(provided map[string]any) {
	raw, exists := provided["reviewers"]
	if !exists {
		return
	}
	normalized, err := NormalizeReviewers(raw)
	if err != nil {
		return
	}
	large, hasLarge := asObject(normalized["large"])
	small, hasSmall := asObject(normalized["small"])
	switch {
	case hasLarge && !hasSmall:
		normalized["small"] = cloneRawObject(large)
	case hasSmall && !hasLarge:
		normalized["large"] = cloneRawObject(small)
	}
	provided["reviewers"] = normalized
}

// fillMissingReviewStageScales copies the present scale onto a missing one so
// doctor preserves a one-sided review_stages object instead of replacing the
// gap with defaults. Both missing keeps the encoded defaults.
func fillMissingReviewStageScales(provided map[string]any) {
	raw, exists := provided["review_stages"]
	if !exists {
		return
	}
	normalized, err := NormalizeReviewStages(raw)
	if err != nil {
		return
	}
	large, hasLarge := asObject(normalized["large"])
	small, hasSmall := asObject(normalized["small"])
	switch {
	case hasLarge && !hasSmall:
		normalized["small"] = cloneRawObject(large)
	case hasSmall && !hasLarge:
		normalized["large"] = cloneRawObject(small)
	}
	provided["review_stages"] = normalized
}

// A wholly valid section is accepted as is; otherwise it is restored key by key from the default schema, and validation always goes through Validate.
func recoverConfigFields(target, provided, root map[string]any) {
	keys := make([]string, 0, len(target))
	for key := range target {
		keys = append(keys, key)
	}
	for _, key := range sorted(keys) {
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

func cloneKanbanModels(src map[string]map[string]string) map[string]map[string]string {
	if src == nil {
		return nil
	}
	out := make(map[string]map[string]string, len(src))
	for agent, entry := range src {
		out[agent] = maps.Clone(entry)
	}
	return out
}

// preserveExplicitExecutionKeys keeps repaired execution tier keys explicit only
// where the folded input already declared them or an adjust callback changed them.
// Materializing default-only tier keys in global config.json would block adjacent
// tier fallbacks from sparse project overlays after version refresh or doctor repair.
func preserveExplicitExecutionKeys(
	payload []byte,
	foldedProvided map[string]any,
	beforeAgents, afterAgents map[string]string,
	beforeModels, afterModels map[string]map[string]string,
) ([]byte, error) {
	decoded, err := decodeJSON(payload)
	if err != nil {
		return nil, err
	}
	doc, ok := asObject(decoded)
	if !ok {
		return payload, nil
	}
	if docAgents, ok := asObject(doc["kanban_agents"]); ok {
		origAgents, hasOrigAgents := asObject(foldedProvided["kanban_agents"])
		for _, tier := range ExecutionTiers {
			_, inOrig := origAgents[tier]
			adjusted := afterAgents[tier] != beforeAgents[tier]
			if !inOrig && !adjusted {
				delete(docAgents, tier)
			}
		}
		if len(docAgents) == 0 && !hasOrigAgents {
			delete(doc, "kanban_agents")
		}
	}
	if docModels, ok := asObject(doc["models"]); ok {
		if docKanban, ok := asObject(docModels["kanban"]); ok {
			origModels, _ := asObject(foldedProvided["models"])
			origKanban, hasOrigKanban := asObject(origModels["kanban"])
			for agent, entryRaw := range docKanban {
				if !HasAgent(agent) {
					continue
				}
				docEntry, ok := asObject(entryRaw)
				if !ok {
					continue
				}
				origEntry, hasOrigEntry := asObject(origKanban[agent])
				for key := range docEntry {
					_, inOrig := origEntry[key]
					adjusted := afterModels[agent][key] != beforeModels[agent][key]
					if !inOrig && !adjusted {
						delete(docEntry, key)
					}
				}
				if len(docEntry) == 0 && !hasOrigEntry {
					delete(docKanban, agent)
				}
			}
			if len(docKanban) == 0 && !hasOrigKanban {
				delete(docModels, "kanban")
			}
		}
	}
	encoded, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(encoded, '\n'), nil
}
