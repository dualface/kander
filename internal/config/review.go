package config

import (
	"cmp"
	"slices"
	"strings"
)

const (
	ReviewModeSeparate = "separate"
	ReviewModeCombined = "combined"

	CombinedReviewRole = "PMQA+Security"

	ReviewStageSelf = "self"
)

var ReviewModes = []string{ReviewModeSeparate, ReviewModeCombined}

var historicalReviewRoles = []string{"PM", "QA", "CSA", "Hacker", "PMQA", "Security"}

var reviewRoleSources = map[string][]string{
	"PMQA":     {"PMQA", "PM", "QA"},
	"Security": {"Security", "CSA", "Hacker"},
}

var reviewRoleModelFields = []string{
	"model", "effort",
	"large_model", "small_model",
	"large_effort", "small_effort",
	"large_agent", "small_agent",
}

type reviewSectionSpec struct {
	key            string
	notObjMsg      string
	mixesMsg       string
	scaleNotObjMsg string
	defaultRoles   func() map[string]string
	parseRaw       func(any) (string, bool)
	foldRoles      func(map[string]string) map[string]string
}

var reviewersSpec = reviewSectionSpec{
	key:            "reviewers",
	notObjMsg:      "config.reviewers_must_be_a_json_object",
	mixesMsg:       "config.reviewers_mixes_scale_and_role_keys",
	scaleNotObjMsg: "config.reviewers_scale_must_be_a_json_object",
	defaultRoles:   func() map[string]string { return defaultReviewerRoles(defaultAgentName()) },
	parseRaw: func(v any) (string, bool) {
		s, ok := v.(string)
		return s, ok
	},
	foldRoles: foldReviewerAgents,
}

var reviewStagesSpec = reviewSectionSpec{
	key:            "review_stages",
	notObjMsg:      "config.review_stages_must_be_a_json_object",
	mixesMsg:       "config.review_stages_mixes_scale_and_role_keys",
	scaleNotObjMsg: "config.review_stages_scale_must_be_a_json_object",
	defaultRoles:   defaultReviewStageRoles,
	parseRaw: func(v any) (string, bool) {
		s, ok := v.(string)
		return s, ok && stageRank(s) >= 0
	},
	foldRoles: foldReviewStageModes,
}

func (s reviewSectionSpec) defaultSection() map[string]map[string]string {
	out := make(map[string]map[string]string, len(TaskScales))
	for _, scale := range TaskScales {
		out[scale] = s.defaultRoles()
	}
	return out
}

func (s reviewSectionSpec) normalize(raw any) (map[string]any, error) {
	obj, ok := raw.(map[string]any)
	if !ok {
		return nil, configErrorf(s.notObjMsg)
	}
	scales, roles, _ := classifyReviewSection(obj)
	if len(scales) > 0 && len(roles) > 0 {
		conflict := append(slices.Clone(scales), roles...)
		slices.Sort(conflict)
		return nil, configErrorf(s.mixesMsg, strings.Join(conflict, ", "))
	}

	if len(roles) > 0 || (len(scales) == 0 && reviewSectionLooksFlat(obj)) {
		return expandFlatRoles(obj), nil
	}
	return cloneRawObject(obj), nil
}

func (s reviewSectionSpec) normalizeField(doc map[string]any) error {
	raw, exists := doc[s.key]
	if !exists {
		return nil
	}
	normalized, err := s.normalize(raw)
	if err != nil {
		return err
	}
	doc[s.key] = normalized
	return nil
}

func (s reviewSectionSpec) normalizeTreeField(tree *jsonTree) error {
	sec, exists := tree.get(s.key)
	if !exists {
		return nil
	}
	if sec.kind != '{' {
		return configErrorf(s.notObjMsg)
	}
	var scales, roles []string
	for _, key := range sec.keys {
		switch {
		case containsKey(reviewScaleSetMap, key):
			scales = append(scales, key)
		case containsKey(historicalReviewRoleSetMap, key):
			roles = append(roles, key)
		}
	}
	if len(scales) > 0 && len(roles) > 0 {
		conflict := append(scales, roles...)
		slices.Sort(conflict)
		return configErrorf(s.mixesMsg, strings.Join(conflict, ", "))
	}
	looksFlat := len(sec.keys) > 0 && !slices.ContainsFunc(sec.keys, func(k string) bool {
		return sec.attrs[k] != nil && sec.attrs[k].kind == '{'
	})
	if len(roles) > 0 || (len(scales) == 0 && looksFlat) {
		flat := newObjectTree()
		out := newObjectTree()
		for _, key := range sec.keys {
			val := sec.attrs[key]
			if containsKey(historicalReviewRoleSetMap, key) {
				flat.setKey(key, val.clone())
			} else {
				out.setKey(key, val.clone())
			}
		}
		for _, scale := range TaskScales {
			out.setKey(scale, flat.clone())
		}
		tree.setKey(s.key, out)
	}
	return nil
}

func (s reviewSectionSpec) validate(raw any, validateVal func(any, string) (string, error)) (map[string]map[string]string, error) {
	normalized, err := s.normalize(raw)
	if err != nil {
		return nil, err
	}
	section := s.defaultSection()
	for _, scale := range TaskScales {
		provided, exists := normalized[scale]
		if !exists {
			continue
		}
		path := s.key + "." + scale
		obj, ok := provided.(map[string]any)
		if !ok {
			return nil, configErrorf(s.scaleNotObjMsg, path)
		}
		values := map[string]string{}
		for key := range obj {
			if !containsKey(historicalReviewRoleSetMap, key) {
				continue
			}
			val, err := validateVal(obj[key], path+"."+key)
			if err != nil {
				return nil, err
			}
			values[key] = val
		}
		roles := s.defaultRoles()
		for role, val := range s.foldRoles(values) {
			roles[role] = val
		}
		section[scale] = roles
	}
	return section, nil
}

func (s reviewSectionSpec) fillMissingScalesTree(provided *jsonTree) {
	if provided == nil || provided.kind != '{' {
		return
	}
	if err := s.normalizeTreeField(provided); err != nil {
		return
	}
	sec, ok := provided.get(s.key)
	if !ok || sec.kind != '{' {
		return
	}
	large, hasLarge := sec.get("large")
	hasLarge = hasLarge && large.kind == '{'
	small, hasSmall := sec.get("small")
	hasSmall = hasSmall && small.kind == '{'
	switch {
	case hasLarge && !hasSmall:
		sec.setKey("small", large.clone())
	case hasSmall && !hasLarge:
		sec.setKey("large", small.clone())
	}
}

func classifyReviewSection(obj map[string]any) (scales, roles, unknown []string) {
	for key := range obj {
		switch {
		case containsKey(reviewScaleSetMap, key):
			scales = append(scales, key)
		case containsKey(historicalReviewRoleSetMap, key):
			roles = append(roles, key)
		default:
			unknown = append(unknown, key)
		}
	}
	slices.Sort(scales)
	slices.Sort(roles)
	slices.Sort(unknown)
	return scales, roles, unknown
}

func expandFlatRoles(obj map[string]any) map[string]any {
	flat := map[string]any{}
	out := make(map[string]any, len(TaskScales))
	for key, value := range obj {
		if containsKey(historicalReviewRoleSetMap, key) {
			flat[key] = value
		} else {
			out[key] = value
		}
	}
	for _, scale := range TaskScales {
		out[scale] = cloneRawObject(flat)
	}
	return out
}

func reviewSectionLooksFlat(obj map[string]any) bool {
	if len(obj) == 0 {
		return false
	}
	for _, value := range obj {
		if _, ok := value.(map[string]any); ok {
			return false
		}
	}
	return true
}

func defaultReviewerRoles(agent string) map[string]string {
	out := make(map[string]string, len(ReviewRoles))
	for _, role := range ReviewRoles {
		out[role] = agent
	}
	return out
}

func DefaultReviewers() map[string]map[string]string {
	return reviewersSpec.defaultSection()
}

func NormalizeReviewers(raw any) (map[string]any, error) {
	return reviewersSpec.normalize(raw)
}

func validateReviewers(raw any, reviewNames []string) (map[string]map[string]string, error) {
	return reviewersSpec.validate(raw, func(val any, field string) (string, error) {
		return validateReviewerChoice(val, field, reviewNames)
	})
}

func defaultReviewStageRoles() map[string]string {
	out := make(map[string]string, len(ReviewRoles))
	for _, role := range ReviewRoles {
		out[role] = "auto"
	}
	return out
}

func DefaultReviewStages() map[string]map[string]string {
	return reviewStagesSpec.defaultSection()
}

func NormalizeReviewStages(raw any) (map[string]any, error) {
	return reviewStagesSpec.normalize(raw)
}

func validateReviewStages(raw any) (map[string]map[string]string, error) {
	return reviewStagesSpec.validate(raw, func(val any, field string) (string, error) {
		return validateChoice(val, ReviewStageModes, field)
	})
}

func ReviewerFor(cfg *Config, scale, role string) string {
	fallback := defaultAgentName()
	if cfg == nil {
		return fallback
	}
	if role == CombinedReviewRole {
		return cmp.Or(cfg.CombinedReview[scale]["agent"], ReviewerFor(cfg, scale, "PMQA"))
	}
	if !contains(TaskScales, scale) || !contains(ReviewRoles, role) {
		return fallback
	}
	if cfg.Reviewers[scale] == nil {
		return fallback
	}
	return cmp.Or(cfg.Reviewers[scale][role], fallback)
}

func ReviewModelFor(cfg *Config, agent, role, scale string) (model, effort string) {
	if cfg == nil {
		return "", ""
	}
	if role == CombinedReviewRole {
		return combinedReviewModel(cfg, agent, scale)
	}
	agentEntry := cfg.Models.Review[agent]
	roleEntry := cfg.Models.ReviewRoles[role]
	owner := roleEntry[scale+"_agent"]
	if owner != "" && owner != agent || owner == "" && ReviewerFor(cfg, scale, role) != agent {
		return agentEntry["model"], agentEntry["effort"]
	}
	model = roleEntry[scale+"_model"]
	if model == "" && owner == "" {
		model = roleEntry["model"]
	}
	model = cmp.Or(model, agentEntry["model"])
	effort = roleEntry[scale+"_effort"]
	if effort == "" && owner == "" {
		effort = roleEntry["effort"]
	}
	effort = cmp.Or(effort, agentEntry["effort"])
	return model, effort
}

func ReviewStageFor(cfg *Config, scale, role string) (string, error) {
	if cfg == nil || cfg.ReviewStages == nil || !contains(TaskScales, scale) {
		return "", configErrorf("config.unknown_task_scale", scale)
	}
	if !containsKey(currentReviewRoleSetMap, role) {
		return "", configErrorf("config.review_stages_has_unknown_roles", role)
	}
	if cfg.ReviewStages[scale] == nil {
		return "auto", nil
	}
	return cmp.Or(cfg.ReviewStages[scale][role], "auto"), nil
}

func DefaultReviewMode() map[string]string {
	mode := make(map[string]string, len(TaskScales))
	for _, scale := range TaskScales {
		mode[scale] = ReviewModeSeparate
	}
	return mode
}

func validateReviewMode(raw any) (map[string]string, error) {
	obj, ok := asObject(raw)
	if !ok {
		return nil, configErrorf("config.review_mode_must_be_a_json_object")
	}
	mode := DefaultReviewMode()
	for _, scale := range TaskScales {
		value, exists := obj[scale]
		if !exists {
			continue
		}
		text, err := validateChoice(value, ReviewModes, "review_mode."+scale)
		if err != nil {
			return nil, err
		}
		mode[scale] = text
	}
	return mode, nil
}

func ReviewModeFor(cfg *Config, scale string) string {
	if cfg == nil || cfg.ReviewMode[scale] == "" {
		return ReviewModeSeparate
	}
	return cfg.ReviewMode[scale]
}

func ReviewSettingsRole(cfg *Config, scale, role string) string {
	if slices.Contains(ReviewRoles, role) && ReviewModeFor(cfg, scale) == ReviewModeCombined && cfg.CombinedReview[scale]["agent"] != "" {
		return CombinedReviewRole
	}
	return role
}

func FormatReviewModeSummary(cfg *Config) []string {
	large, small := ReviewModeFor(cfg, "large"), ReviewModeFor(cfg, "small")
	if large == small {
		return []string{Text("config.review_mode") + ": " + large}
	}
	return []string{
		Text("config.review_mode") + " " + Text("config.large") + ": " + large,
		Text("config.review_mode") + " " + Text("config.small") + ": " + small,
	}
}

func validateCombinedReview(raw any, reviewNames []string) (map[string]map[string]string, error) {
	obj, ok := asObject(raw)
	if !ok {
		return nil, configErrorf("config.combined_review_object", "combined_review")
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
			return nil, configErrorf("config.combined_review_object", path)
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
				if !ok || strings.ContainsAny(value, "\n\r\x00") {
					return nil, configErrorf("config.combined_review_value", path+"."+field)
				}
				values[field] = value
			}
		}
		if len(values) > 0 {
			if values["agent"] == "" {
				return nil, configErrorf("config.combined_review_agent_required", path)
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

func mergeCombinedReviewOwnersTree(scope, overlay, merged *jsonTree) {
	for _, scale := range TaskScales {
		agent, ok := overlay.stringAt("combined_review", scale, "agent")
		if !ok {
			continue
		}
		baseAgent, _ := scope.stringAt("combined_review", scale, "agent")
		if agent == baseAgent {
			continue
		}
		for _, field := range []string{"model", "effort"} {
			if !overlay.has("combined_review", scale, field) {
				merged.deletePath(true, "combined_review", scale, field)
			}
		}
	}
}

func mergeReviewModelOwnersTree(scope, overlay, merged *jsonTree) {
	for _, role := range ReviewRoles {
		entry, ok := merged.get("models", "review_roles", role)
		if !ok || entry.kind != '{' {
			continue
		}
		for _, scale := range TaskScales {
			ownerKey := scale + "_agent"
			baseOwner := cmp.Or(treeReviewModelString(scope, role, ownerKey), treeReviewer(scope, scale, role))
			owner := treeReviewModelString(overlay, role, ownerKey)
			if owner == "" {
				owner = baseOwner
				for _, field := range []string{"model", "effort", scale + "_model", scale + "_effort"} {
					if overlay.has("models", "review_roles", role, field) {
						owner = treeReviewer(merged, scale, role)
						break
					}
				}
			}
			if owner == baseOwner && owner == treeReviewer(merged, scale, role) {
				var legacy *jsonTree
				projectBound := treeReviewModelString(overlay, role, ownerKey) != ""
				scopeBound := treeReviewModelString(scope, role, ownerKey) != ""
				if projectBound && !scopeBound {
					legacy = merged
				} else if !projectBound && scopeBound {
					legacy = overlay
				}
				for _, field := range []string{"model", "effort"} {
					key := scale + "_" + field
					if !overlay.has("models", "review_roles", role, key) && treeReviewModelString(merged, role, key) == "" {
						if value, ok := legacy.get("models", "review_roles", role, field); ok {
							merged.setPath(value.clone(), "models", "review_roles", role, key)
						}
					}
				}
				continue
			}

			if !overlay.has("models", "review_roles", role, ownerKey) {
				merged.setPath(newStringTree(owner), "models", "review_roles", role, ownerKey)
			}
			if owner == baseOwner {
				continue
			}
			for _, field := range []string{"model", "effort"} {
				key := scale + "_" + field
				if !overlay.has("models", "review_roles", role, key) {
					value := newStringTree("")
					if shared, ok := overlay.get("models", "review_roles", role, field); ok {
						value = shared.clone()
					}
					merged.setPath(value, "models", "review_roles", role, key)
				}
			}
		}
	}
}

func treeReviewModelString(tree *jsonTree, role, field string) string {
	text, _ := tree.stringAt("models", "review_roles", role, field)
	return text
}

func treeReviewer(tree *jsonTree, scale, role string) string {
	if agent, ok := tree.stringAt("reviewers", scale, role); ok && agent != "" {
		return agent
	}
	return defaultAgentName()
}

func ReviewRoleSourceNames(role string) []string {
	if sources, ok := reviewRoleSources[role]; ok {
		return slices.Clone(sources)
	}
	return []string{role}
}

func stageRank(mode string) int {
	switch mode {
	case "skip":
		return 0
	case ReviewStageSelf:
		return 1
	case "auto":
		return 2
	case "required":
		return 3
	default:
		return -1
	}
}

func foldReviewStageModes(modes map[string]string) map[string]string {
	out := make(map[string]string, len(ReviewRoles))
	for _, target := range ReviewRoles {
		strongest := ""
		rank := -1
		for _, src := range reviewRoleSources[target] {
			mode, ok := modes[src]
			if !ok {
				continue
			}
			if r := stageRank(mode); r > rank {
				rank = r
				strongest = mode
			}
		}
		if rank >= 0 {
			out[target] = strongest
		}
	}
	return out
}

func foldReviewerAgents(values map[string]string) map[string]string {
	def := defaultAgentName()
	out := make(map[string]string, len(ReviewRoles))
	for _, target := range ReviewRoles {
		chosen := ""
		saw := false
		for _, src := range reviewRoleSources[target] {
			agent, ok := values[src]
			if !ok {
				continue
			}
			saw = true
			if agent != "" && agent != def {
				chosen = agent
				break
			}
			if chosen == "" && agent != "" {
				chosen = agent
			}
		}
		if !saw {
			continue
		}
		out[target] = cmp.Or(chosen, def)
	}
	return out
}

func foldReviewRoleModelEntries(roles map[string]map[string]string) map[string]map[string]string {
	out := make(map[string]map[string]string, len(ReviewRoles))
	for _, target := range ReviewRoles {
		entry := map[string]string{}
		anyField := false
		for _, field := range reviewRoleModelFields {
			for _, src := range reviewRoleSources[target] {
				if srcEntry, ok := roles[src]; ok {
					if value := srcEntry[field]; value != "" {
						entry[field] = value
						anyField = true
						break
					}
				}
			}
		}
		if anyField {
			out[target] = entry
		}
	}
	return out
}

func FoldLegacyReviewRoleKeys(doc map[string]any) {
	if doc == nil {
		return
	}
	for _, spec := range []reviewSectionSpec{reviewStagesSpec, reviewersSpec} {
		raw, exists := doc[spec.key]
		if !exists {
			continue
		}
		sub, err := treeFromAny(raw)
		if err != nil || sub.kind != '{' {
			continue
		}
		wrap := newObjectTree()
		wrap.setKey(spec.key, sub)
		spec.foldTreeSection(wrap)
		if updated, ok := wrap.get(spec.key); ok {
			doc[spec.key] = updated.toAny()
		}
	}
	if modelsRaw, ok := doc["models"].(map[string]any); ok {
		if rolesRaw, exists := modelsRaw["review_roles"]; exists {
			if sub, err := treeFromAny(rolesRaw); err == nil && sub.kind == '{' {
				modelsWrap := newObjectTree()
				modelsWrap.setKey("review_roles", sub)
				wrap := newObjectTree()
				wrap.setKey("models", modelsWrap)
				foldTreeReviewRoleModels(wrap)
				if updated, ok := wrap.get("models", "review_roles"); ok {
					modelsRaw["review_roles"] = updated.toAny()
				}
			}
		}
	}
}

func (s reviewSectionSpec) foldTreeRoleMap(obj *jsonTree) *jsonTree {
	values := map[string]string{}
	for _, key := range obj.keys {
		if !containsKey(historicalReviewRoleSetMap, key) {
			continue
		}
		parsed, ok := s.parseRaw(obj.attrs[key].toAny())
		if !ok {
			return obj.clone()
		}
		values[key] = parsed
	}
	if len(values) == 0 {
		return obj.clone()
	}
	folded := s.foldRoles(values)
	out := newObjectTree()
	for _, key := range obj.keys {
		if containsKey(historicalReviewRoleSetMap, key) {
			continue
		}
		out.setKey(key, obj.attrs[key].clone())
	}
	for _, role := range ReviewRoles {
		if val, ok := folded[role]; ok {
			out.setKey(role, newStringTree(val))
		}
	}
	return out
}

func (s reviewSectionSpec) foldTreeSection(tree *jsonTree) {
	sec, ok := tree.get(s.key)
	if !ok || sec.kind != '{' {
		return
	}
	var scales, roles []string
	for _, key := range sec.keys {
		switch {
		case containsKey(reviewScaleSetMap, key):
			scales = append(scales, key)
		case containsKey(historicalReviewRoleSetMap, key):
			roles = append(roles, key)
		}
	}
	if len(scales) > 0 && len(roles) > 0 {
		return
	}
	if len(scales) > 0 {
		for _, scale := range scales {
			if nested := sec.attrs[scale]; nested != nil && nested.kind == '{' {
				sec.setKey(scale, s.foldTreeRoleMap(nested))
			}
		}
		return
	}
	if len(roles) > 0 {
		tree.setKey(s.key, s.foldTreeRoleMap(sec))
	}
}

func foldTreeReviewRoleModels(tree *jsonTree) {
	modelsNode, ok := tree.get("models")
	if !ok || modelsNode.kind != '{' {
		return
	}
	rolesNode, ok := modelsNode.get("review_roles")
	if !ok || rolesNode.kind != '{' {
		return
	}
	parsed := map[string]map[string]string{}
	unknownRoles := make([]string, 0)
	extras := map[string]*jsonTree{}
	for _, role := range rolesNode.keys {
		entryNode := rolesNode.attrs[role]
		if !containsKey(historicalReviewRoleSetMap, role) {
			unknownRoles = append(unknownRoles, role)
			continue
		}
		if entryNode == nil || entryNode.kind != '{' {
			return
		}
		fields := map[string]string{}
		for _, field := range entryNode.keys {
			valNode := entryNode.attrs[field]
			if !containsKey(reviewRoleFieldKeys, field) {
				if extras[role] == nil {
					extras[role] = newObjectTree()
				}
				extras[role].setKey(field, valNode.clone())
				continue
			}
			text, ok := valNode.scalar.(string)
			if !ok {
				return
			}
			fields[field] = text
		}
		parsed[role] = fields
	}
	folded := foldReviewRoleModelEntries(parsed)
	out := newObjectTree()
	for _, role := range ReviewRoles {
		entry, ok := folded[role]
		if !ok {
			continue
		}
		fields := newObjectTree()
		for _, field := range reviewRoleModelFields {
			if value, exists := entry[field]; exists {
				fields.setKey(field, newStringTree(value))
			}
		}
		out.setKey(role, fields)
	}
	for _, role := range rolesNode.keys {
		extra, ok := extras[role]
		if !ok {
			continue
		}
		entry, ok := out.get(role)
		if !ok || entry.kind != '{' {
			entry = newObjectTree()
			out.setKey(role, entry)
		}
		for _, field := range extra.keys {
			entry.setKey(field, extra.attrs[field].clone())
		}
	}
	for _, role := range unknownRoles {
		out.setKey(role, rolesNode.attrs[role].clone())
	}
	modelsNode.setKey("review_roles", out)
}

func foldLegacyReviewRoleTreeKeys(tree *jsonTree) {
	if tree == nil || tree.kind != '{' {
		return
	}
	reviewStagesSpec.foldTreeSection(tree)
	reviewersSpec.foldTreeSection(tree)
	foldTreeReviewRoleModels(tree)
}

func validateAndFoldReviewRoleModels(provided map[string]any) (map[string]map[string]string, error) {
	parsed := make(map[string]map[string]string, len(provided))
	for role, entryRaw := range provided {

		if !containsKey(historicalReviewRoleSetMap, role) {
			continue
		}
		entry, ok := entryRaw.(map[string]any)
		if !ok {
			return nil, configErrorf("config.models_must_be_a_json_object_3", "review_roles", role)
		}
		fields := map[string]string{}
		for field, value := range entry {
			if !containsKey(reviewRoleFieldKeys, field) {
				continue
			}
			text, ok := value.(string)
			if !ok {
				return nil, configErrorf("config.models_must_be_a", "review_roles", role, field, Text("config.string"))
			}
			if strings.ContainsAny(text, "\n\r\x00") {
				return nil, configErrorf("config.models_must_not_contain_line_breaks_or_nul", "review_roles", role, field)
			}
			if strings.HasSuffix(field, "_agent") && text != "" && !ValidAgentName(text) {
				return nil, agentDefinitionError("models.review_roles."+role+"."+field, Text("config.agent_name"))
			}
			fields[field] = text
		}
		parsed[role] = fields
	}
	return foldReviewRoleModelEntries(parsed), nil
}

func OverlayHasReviewPath(overlay map[string]any, path ...string) bool {
	if OverlayHas(overlay, path...) {
		return true
	}
	if len(path) == 3 && (path[0] == "review_stages" || path[0] == "reviewers") {
		return slices.ContainsFunc(ReviewRoleSourceNames(path[2]), func(src string) bool {
			return OverlayHas(overlay, path[0], path[1], src) || OverlayHas(overlay, path[0], src)
		})
	}
	if (len(path) == 3 || len(path) == 4) && path[0] == "models" && path[1] == "review_roles" {
		field := ""
		if len(path) == 4 {
			field = path[3]
		}
		return slices.ContainsFunc(ReviewRoleSourceNames(path[2]), func(src string) bool {
			if field == "" {
				return OverlayHas(overlay, "models", "review_roles", src)
			}
			return OverlayHas(overlay, "models", "review_roles", src, field)
		})
	}
	return false
}

func OverlayDeleteReviewRole(overlay map[string]any, section, scale, role string) {
	for _, src := range ReviewRoleSourceNames(role) {
		OverlayDelete(overlay, section, scale, src)
		OverlayDelete(overlay, section, src)
	}
}

func OverlayDeleteReviewRoleModel(overlay map[string]any, role, field string) {
	for _, src := range ReviewRoleSourceNames(role) {
		if field == "" {
			OverlayDelete(overlay, "models", "review_roles", src)
			continue
		}
		OverlayDelete(overlay, "models", "review_roles", src, field)
	}
}
