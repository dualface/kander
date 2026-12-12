package config

import (
	"cmp"
	"strings"
)

func defaultReviewerRoles(agent string) map[string]string {
	out := make(map[string]string, len(ReviewRoles))
	for _, role := range ReviewRoles {
		out[role] = agent
	}
	return out
}

// DefaultReviewers returns both task scales with every role pointing at the default agent.
func DefaultReviewers() map[string]map[string]string {
	agent := defaultAgentName()
	out := make(map[string]map[string]string, len(TaskScales))
	for _, scale := range TaskScales {
		out[scale] = defaultReviewerRoles(agent)
	}
	return out
}

// NormalizeReviewers rewrites a raw reviewers JSON value into the two-scale object form.
// A legacy flat {role: agent} object is copied onto both scales so a later deep-merge
// cannot mix the two shapes. Mixed scale and role keys at the same level are rejected.
func NormalizeReviewers(raw any) (map[string]any, error) {
	obj, ok := raw.(map[string]any)
	if !ok {
		return nil, configErrorf("config.reviewers_must_be_a_json_object")
	}
	scales, roles, _ := classifyReviewStages(obj)
	if len(scales) > 0 && len(roles) > 0 {
		conflict := append(append([]string{}, scales...), roles...)
		return nil, configErrorf(
			"config.reviewers_mixes_scale_and_role_keys", strings.Join(sorted(conflict), ", "),
		)
	}
	// Keys that are neither a scale nor a role are kept as they are; they stay out
	// of the validated values and scanIgnored reports them.
	if len(roles) > 0 || (len(scales) == 0 && reviewStagesLooksFlat(obj)) {
		return expandFlatRoles(obj), nil
	}
	return cloneRawObject(obj), nil
}

func validateReviewerRoles(raw any, path string, reviewNames []string) (map[string]string, error) {
	obj, ok := raw.(map[string]any)
	if !ok {
		return nil, configErrorf("config.reviewers_scale_must_be_a_json_object", path)
	}
	values := map[string]string{}
	for key := range obj {
		if _, known := historicalReviewRoleSet()[key]; !known {
			continue
		}
		agent, err := validateReviewerChoice(obj[key], path+"."+key, reviewNames)
		if err != nil {
			return nil, err
		}
		values[key] = agent
	}
	reviewers := defaultReviewerRoles(defaultAgentName())
	for role, agent := range foldReviewerAgents(values) {
		reviewers[role] = agent
	}
	return reviewers, nil
}

func validateReviewers(raw any, reviewNames []string) (map[string]map[string]string, error) {
	normalized, err := NormalizeReviewers(raw)
	if err != nil {
		return nil, err
	}
	reviewers := DefaultReviewers()
	for _, scale := range TaskScales {
		provided, exists := normalized[scale]
		if !exists {
			continue
		}
		roles, err := validateReviewerRoles(provided, "reviewers."+scale, reviewNames)
		if err != nil {
			return nil, err
		}
		reviewers[scale] = roles
	}
	return reviewers, nil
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
	agent := cfg.Reviewers[scale][role]
	if agent == "" {
		return fallback
	}
	return agent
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
	if model == "" {
		model = agentEntry["model"]
	}
	effort = roleEntry[scale+"_effort"]
	if effort == "" && owner == "" {
		effort = roleEntry["effort"]
	}
	if effort == "" {
		effort = agentEntry["effort"]
	}
	return model, effort
}

func normalizeReviewersField(obj map[string]any) error {
	raw, exists := obj["reviewers"]
	if !exists {
		return nil
	}
	normalized, err := NormalizeReviewers(raw)
	if err != nil {
		return err
	}
	obj["reviewers"] = normalized
	return nil
}
