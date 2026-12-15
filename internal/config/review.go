package config

import (
	"cmp"
	"slices"
	"strings"
)

// Review modes per task scale. A separate review runs PMQA and Security as two reviewer
// invocations; a combined review runs both roles in one (`kander review ... PMQA+Security`).
// The mode guides the agent that runs the review; kander review itself never reads it.
const (
	ReviewModeSeparate = "separate"
	ReviewModeCombined = "combined"
	// CombinedReviewRole is the selector for one first-round reviewer covering both
	// roles. It has no stage policy or card pin of its own.
	CombinedReviewRole = "PMQA+Security"
)

// ReviewModes lists the accepted review_mode values.
var ReviewModes = []string{ReviewModeSeparate, ReviewModeCombined}

// Historical four-role names remain readable in old documents. They fold into
// the two current roles before validation materializes a Config.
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

// reviewSectionSpec unifies normalization, validation, role folding, and
// missing-scale repair filling for the two scale->role sections (reviewers and
// review_stages).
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
	// Keys that are neither a scale nor a role are kept as they are; they stay out
	// of the validated values and scanIgnored reports them.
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

// fillMissingScales copies the present scale onto a missing one so doctor
// preserves a one-sided section instead of replacing the gap with defaults.
// Both missing keeps the encoded defaults.
func (s reviewSectionSpec) fillMissingScales(provided map[string]any) {
	raw, exists := provided[s.key]
	if !exists {
		return
	}
	normalized, err := s.normalize(raw)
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
	provided[s.key] = normalized
}

func (s reviewSectionSpec) foldRawRoleMap(obj map[string]any) map[string]any {
	if obj == nil {
		return obj
	}
	values := map[string]string{}
	for key, value := range obj {
		if !containsKey(historicalReviewRoleSetMap, key) {
			continue
		}
		parsed, ok := s.parseRaw(value)
		if !ok {
			return cloneRawObject(obj)
		}
		values[key] = parsed
	}
	if len(values) == 0 {
		return cloneRawObject(obj)
	}
	folded := s.foldRoles(values)
	out := map[string]any{}
	for key, value := range obj {
		if containsKey(historicalReviewRoleSetMap, key) {
			continue
		}
		out[key] = cloneRawValue(value)
	}
	for role, val := range folded {
		out[role] = val
	}
	return out
}

func (s reviewSectionSpec) foldRawSection(doc map[string]any) {
	raw, exists := doc[s.key]
	if !exists {
		return
	}
	obj, ok := raw.(map[string]any)
	if !ok {
		return
	}
	scales, roles, _ := classifyReviewSection(obj)
	if len(scales) > 0 && len(roles) > 0 {
		return
	}
	if len(scales) > 0 {
		out := cloneRawObject(obj)
		for _, scale := range scales {
			nested, ok := out[scale].(map[string]any)
			if !ok {
				continue
			}
			out[scale] = s.foldRawRoleMap(nested)
		}
		doc[s.key] = out
		return
	}
	if len(roles) > 0 || hasKnownKey(obj, historicalReviewRoleSetMap) {
		doc[s.key] = s.foldRawRoleMap(obj)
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

// expandFlatRoles rewrites a legacy flat {role: value} object into the two-scale
// form. Only the known roles move into the scales; a key this version does not know
// stays where it was written, so its path and its source stay true.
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

// DefaultReviewers returns both task scales with every role pointing at the default agent.
func DefaultReviewers() map[string]map[string]string {
	return reviewersSpec.defaultSection()
}

// NormalizeReviewers rewrites a raw reviewers JSON value into the two-scale object form.
// A legacy flat {role: agent} object is copied onto both scales so a later deep-merge
// cannot mix the two shapes. Mixed scale and role keys at the same level are rejected.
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

// NormalizeReviewStages rewrites a raw review_stages JSON value into the two-scale
// object form. A legacy flat {role: mode} object is copied onto both scales so a
// later deep-merge cannot mix the two shapes. Mixed scale and role keys at the
// same level are rejected with the conflicting names.
func NormalizeReviewStages(raw any) (map[string]any, error) {
	return reviewStagesSpec.normalize(raw)
}

func validateReviewStages(raw any) (map[string]map[string]string, error) {
	return reviewStagesSpec.validate(raw, func(val any, field string) (string, error) {
		return validateChoice(val, ReviewStageModes, field)
	})
}

// ReviewerFor picks the configured reviewer agent for one role at one task scale.
// A missing scale or role falls back to the default agent name.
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

// ReviewModelFor resolves overrides only for their owning reviewer. Bound entries
// inherit empty values directly from that agent, never from legacy role keys.
// Unbound legacy entries belong to the configured reviewer at the requested scale.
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

// ReviewStageFor picks the stage policy of one review role for one task scale.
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

// DefaultReviewMode is separate for every task scale.
func DefaultReviewMode() map[string]string {
	mode := make(map[string]string, len(TaskScales))
	for _, scale := range TaskScales {
		mode[scale] = ReviewModeSeparate
	}
	return mode
}

// validateReviewMode reads the review_mode object. A missing scale is separate; a scale key
// this version does not know is ignored and reported by the ignored-key scan.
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

// ReviewModeFor returns the review mode of a task scale; anything unset is separate.
func ReviewModeFor(cfg *Config, scale string) string {
	if cfg == nil || cfg.ReviewMode[scale] == "" {
		return ReviewModeSeparate
	}
	return cfg.ReviewMode[scale]
}

// FormatReviewModeSummary returns one line when both scales match, or one line per scale
// (large then small) when they differ.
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

// mergeReviewModelOwners keeps a role's inherited values with their source
// reviewer. A project binding to another reviewer starts from that agent's
// defaults; deleting one project field must not expose another agent's value.
// Inputs have normalized reviewer shapes but still need ordinary validation.
func mergeReviewModelOwners(scope, overlay, merged map[string]any) {
	for _, role := range ReviewRoles {
		entry, _ := OverlayGet(merged, "models", "review_roles", role)
		if _, ok := entry.(map[string]any); !ok {
			continue
		}
		for _, scale := range TaskScales {
			path := []string{"models", "review_roles", role}
			ownerKey := scale + "_agent"
			baseOwner := cmp.Or(rawReviewModelString(scope, role, ownerKey), rawReviewer(scope, scale, role))
			owner := rawReviewModelString(overlay, role, ownerKey)
			if owner == "" {
				owner = baseOwner
				for _, field := range []string{"model", "effort", scale + "_model", scale + "_effort"} {
					if OverlayHas(overlay, append(path, field)...) {
						owner = rawReviewer(merged, scale, role)
						break
					}
				}
			}
			if owner == baseOwner && owner == rawReviewer(merged, scale, role) {
				// Preserve compatible legacy fallback in either direction without
				// replacing a nonempty scale value or an explicit Project scale key.
				var legacy map[string]any
				projectBound := rawReviewModelString(overlay, role, ownerKey) != ""
				scopeBound := rawReviewModelString(scope, role, ownerKey) != ""
				if projectBound && !scopeBound {
					legacy = merged
				} else if !projectBound && scopeBound {
					legacy = overlay
				}
				for _, field := range []string{"model", "effort"} {
					key := scale + "_" + field
					if !OverlayHas(overlay, append(path, key)...) && rawReviewModelString(merged, role, key) == "" {
						if value, ok := OverlayGet(legacy, append(path, field)...); ok {
							OverlaySet(merged, value, append(path, key)...)
						}
					}
				}
				continue
			}
			// Do not replace malformed explicit values: validation must reject them.
			if !OverlayHas(overlay, append(path, ownerKey)...) {
				OverlaySet(merged, owner, append(path, ownerKey)...)
			}
			if owner == baseOwner {
				continue
			}
			for _, field := range []string{"model", "effort"} {
				key := scale + "_" + field
				if !OverlayHas(overlay, append(path, key)...) {
					value := any("")
					if shared, ok := OverlayGet(overlay, append(path, field)...); ok {
						value = shared
					}
					OverlaySet(merged, value, append(path, key)...)
				}
			}
		}
	}
}

func rawReviewModelString(raw map[string]any, role, field string) string {
	value, _ := OverlayGet(raw, "models", "review_roles", role, field)
	text, _ := value.(string)
	return text
}

func rawReviewer(raw map[string]any, scale, role string) string {
	value, _ := OverlayGet(raw, "reviewers", scale, role)
	if agent, ok := value.(string); ok && agent != "" {
		return agent
	}
	return defaultAgentName()
}

// ReviewRoleSourceNames is the fold order for one current role: itself, then
// the first constituent, then the second. Unknown names return only themselves.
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
	case "auto":
		return 1
	case "required":
		return 2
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

func foldRawReviewRoleModels(doc map[string]any) {
	modelsRaw, ok := doc["models"].(map[string]any)
	if !ok {
		return
	}
	rolesRaw, ok := modelsRaw["review_roles"].(map[string]any)
	if !ok {
		return
	}
	parsed := map[string]map[string]string{}
	unknownRoles := map[string]any{}
	// Fields this version does not know stay with the role they were written for.
	extras := map[string]map[string]any{}
	for role, entryRaw := range rolesRaw {
		if !containsKey(historicalReviewRoleSetMap, role) {
			unknownRoles[role] = entryRaw
			continue
		}
		entry, ok := entryRaw.(map[string]any)
		if !ok {
			return
		}
		fields := map[string]string{}
		for field, value := range entry {
			if !containsKey(reviewRoleFieldKeys, field) {
				if extras[role] == nil {
					extras[role] = map[string]any{}
				}
				extras[role][field] = value
				continue
			}
			text, ok := value.(string)
			if !ok {
				return
			}
			fields[field] = text
		}
		parsed[role] = fields
	}
	folded := foldReviewRoleModelEntries(parsed)
	out := map[string]any{}
	for role, entry := range folded {
		fields := map[string]any{}
		for field, value := range entry {
			fields[field] = value
		}
		out[role] = fields
	}
	// A role keeps the fields this version does not know under its own name. A legacy
	// role key is folded into its current role, and what is left of it is an object of
	// only those fields, so their path stays what the file has.
	for role, fields := range extras {
		entry, _ := out[role].(map[string]any)
		if entry == nil {
			entry = map[string]any{}
			out[role] = entry
		}
		for field, value := range fields {
			entry[field] = value
		}
	}
	for role, entry := range unknownRoles {
		out[role] = entry
	}
	modelsRaw["review_roles"] = out
}

// FoldLegacyReviewRoleKeys rewrites review_stages, reviewers, and
// models.review_roles in a raw document: the known settings of a legacy role move
// into its current role. A legacy role object that still holds fields this version
// does not know stays, with only those fields, at its own path.
// Mixed scale/role objects and invalid stage values are left for Validate.
func FoldLegacyReviewRoleKeys(doc map[string]any) {
	if doc == nil {
		return
	}
	reviewStagesSpec.foldRawSection(doc)
	reviewersSpec.foldRawSection(doc)
	foldRawReviewRoleModels(doc)
}

func validateAndFoldReviewRoleModels(provided map[string]any) (map[string]map[string]string, error) {
	parsed := make(map[string]map[string]string, len(provided))
	for role, entryRaw := range provided {
		// A role this version does not know is ignored; see scanIgnored.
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

// OverlayHasReviewPath reports overlay presence for a current review role,
// including historical constituent keys on the original document.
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

// OverlayDeleteReviewRole removes a current role and its historical sources
// from a section, both the scaled path and a flat role key.
func OverlayDeleteReviewRole(overlay map[string]any, section, scale, role string) {
	for _, src := range ReviewRoleSourceNames(role) {
		OverlayDelete(overlay, section, scale, src)
		OverlayDelete(overlay, section, src)
	}
}

// OverlayDeleteReviewRoleModel removes a current role's model fields and the
// same fields on historical sources.
func OverlayDeleteReviewRoleModel(overlay map[string]any, role, field string) {
	for _, src := range ReviewRoleSourceNames(role) {
		if field == "" {
			OverlayDelete(overlay, "models", "review_roles", src)
			continue
		}
		OverlayDelete(overlay, "models", "review_roles", src, field)
	}
}
