package config

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
)

const (
	PolicyKeyGit           = "git"
	PolicyKeyReviewStages  = "review_stages"
	PolicyKeyAgentLanguage = "agent_language"
	PolicyKeyIssue         = "issue"
)

var PolicyKeys = []string{PolicyKeyGit, PolicyKeyReviewStages, PolicyKeyAgentLanguage, PolicyKeyIssue}

const retiredPolicyKey = "rules"

func WithoutRetiredPolicyKeys(data []byte) []byte {
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(data, &doc); err != nil || doc == nil {
		return data
	}
	if _, ok := doc[retiredPolicyKey]; !ok {
		return data
	}
	delete(doc, retiredPolicyKey)
	out, err := json.Marshal(doc)
	if err != nil {
		return data
	}
	return out
}

type PolicyValues struct {
	Git           Git                          `json:"git"`
	ReviewStages  map[string]map[string]string `json:"review_stages"`
	AgentLanguage string                       `json:"agent_language"`
	Issue         Issue                        `json:"issue"`
}

func PolicyValuesOf(cfg *Config) PolicyValues {
	return PolicyValues{
		Git:           cfg.Git,
		ReviewStages:  cloneNested(cfg.ReviewStages),
		AgentLanguage: cfg.AgentLanguage,
		Issue:         cfg.Issue,
	}
}

func (v PolicyValues) ApplyTo(cfg *Config) {
	cfg.Git = v.Git
	cfg.ReviewStages = cloneNested(v.ReviewStages)
	cfg.AgentLanguage = v.AgentLanguage
	cfg.Issue = v.Issue
}

func MergePolicyValues(base json.RawMessage, values PolicyValues) (json.RawMessage, error) {
	baseObj := map[string]any{}
	if len(base) > 0 {
		if err := json.Unmarshal(base, &baseObj); err != nil {
			return nil, err
		}
	}
	data, err := json.Marshal(values)
	if err != nil {
		return nil, err
	}
	var edited map[string]any
	if err := json.Unmarshal(data, &edited); err != nil {
		return nil, err
	}
	merged := deepMerge(baseObj, edited)
	delete(merged, retiredPolicyKey)
	return json.Marshal(merged)
}

type PolicyLeaf struct {
	Path  string
	Value string
}

func (v PolicyValues) Leaves() []PolicyLeaf {
	paths := PolicyLeafPaths()
	leaves := make([]PolicyLeaf, 0, len(paths))
	for _, path := range paths {
		value, _ := v.leaf(path)
		leaves = append(leaves, PolicyLeaf{Path: path, Value: value})
	}
	return leaves
}

func (v PolicyValues) leaf(path string) (string, bool) {
	parts := strings.Split(path, ".")
	switch {
	case path == "git.branch_mode":
		return v.Git.BranchMode, true
	case path == "issue.result_on_done":
		return v.Issue.ResultOnDone, true
	case path == PolicyKeyAgentLanguage:
		return v.AgentLanguage, true
	case len(parts) == 3 && parts[0] == PolicyKeyReviewStages:
		mode, ok := v.ReviewStages[parts[1]][parts[2]]
		return mode, ok
	}
	return "", false
}

func PolicyLeafPaths() []string {
	paths := []string{"git.branch_mode"}
	for _, scale := range TaskScales {
		for _, role := range ReviewRoles {
			paths = append(paths, PolicyKeyReviewStages+"."+scale+"."+role)
		}
	}
	return append(paths, PolicyKeyAgentLanguage, "issue.result_on_done")
}

type PolicyProblems struct {
	Missing []string
	Unknown []string
	Invalid []string
}

func (p *PolicyProblems) empty() bool {
	return len(p.Missing) == 0 && len(p.Unknown) == 0 && len(p.Invalid) == 0
}

func (p *PolicyProblems) Error() string {
	var parts []string
	if len(p.Missing) > 0 {
		parts = append(parts, Text("policy.values_missing", strings.Join(p.Missing, ", ")))
	}
	if len(p.Unknown) > 0 {
		parts = append(parts, Text("policy.values_unknown", strings.Join(p.Unknown, ", ")))
	}
	parts = append(parts, p.Invalid...)
	return Text("policy.values_invalid", strings.Join(parts, "; "))
}

func ValidatePolicyValues(data []byte) (PolicyValues, error) {
	values, problems := parsePolicyValues(data)
	if !problems.empty() {
		return PolicyValues{}, problems
	}
	return values, nil
}

func ReadPolicyValues(data []byte) (PolicyValues, []string, error) {
	values, problems := parsePolicyValues(data)
	ignored := problems.Unknown
	problems.Unknown = nil
	if !problems.empty() {
		return PolicyValues{}, nil, problems
	}
	return values, ignored, nil
}

func parsePolicyValues(data []byte) (PolicyValues, *PolicyProblems) {
	problems := &PolicyProblems{}
	raw, err := decodeJSON(bytes.TrimSpace(data))
	if err != nil {
		problems.Invalid = append(problems.Invalid, Text("policy.values_not_object"))
		return PolicyValues{}, problems
	}
	obj, ok := asObject(raw)
	if !ok {
		problems.Invalid = append(problems.Invalid, Text("policy.values_not_object"))
		return PolicyValues{}, problems
	}
	delete(obj, retiredPolicyKey)
	var values PolicyValues
	for _, key := range slices.Sorted(maps.Keys(obj)) {
		if !slices.Contains(PolicyKeys, key) {
			problems.Unknown = append(problems.Unknown, key)
		}
	}
	for _, key := range PolicyKeys {
		if _, ok := obj[key]; !ok {
			problems.Missing = append(problems.Missing, key)
		}
	}
	if value, ok := obj[PolicyKeyGit]; ok {
		values.Git = Git{BranchMode: policyChoice(value, PolicyKeyGit, "branch_mode", GitBranchModes, problems)}
	}
	if value, ok := obj[PolicyKeyIssue]; ok {
		values.Issue = Issue{ResultOnDone: policyChoice(value, PolicyKeyIssue, "result_on_done", IssueResultModes, problems)}
	}
	if value, ok := obj[PolicyKeyReviewStages]; ok {
		values.ReviewStages = policyReviewStages(value, problems)
	}
	if value, ok := obj[PolicyKeyAgentLanguage]; ok {
		language, err := validateAgentLanguage(value)
		if err != nil {
			problems.Invalid = append(problems.Invalid, err.Error())
		}
		values.AgentLanguage = language
	}
	return values, problems
}

func policyChoice(raw any, section, key string, choices []string, problems *PolicyProblems) string {
	obj, ok := asObject(raw)
	if !ok {
		problems.Invalid = append(problems.Invalid, Text("policy.section_not_object", section))
		return ""
	}
	for _, name := range slices.Sorted(maps.Keys(obj)) {
		if name != key {
			problems.Unknown = append(problems.Unknown, section+"."+name)
		}
	}
	value, exists := obj[key]
	if !exists {
		problems.Missing = append(problems.Missing, section+"."+key)
		return ""
	}
	mode, err := validateChoice(value, choices, section+"."+key)
	if err != nil {
		problems.Invalid = append(problems.Invalid, err.Error())
	}
	return mode
}

func policyReviewStages(raw any, problems *PolicyProblems) map[string]map[string]string {

	if obj, ok := asObject(raw); ok {
		for _, key := range slices.Sorted(maps.Keys(obj)) {
			if !containsKey(reviewScaleSetMap, key) && !containsKey(historicalReviewRoleSetMap, key) {
				problems.Unknown = append(problems.Unknown, PolicyKeyReviewStages+"."+key)
			}
		}
	}
	normalized, err := NormalizeReviewStages(raw)
	if err != nil {

		if obj, ok := asObject(raw); ok {
			for _, scale := range TaskScales {
				if roles, ok := asObject(obj[scale]); ok {
					for _, key := range slices.Sorted(maps.Keys(roles)) {
						if !containsKey(currentReviewRoleSetMap, key) {
							problems.Unknown = append(problems.Unknown, PolicyKeyReviewStages+"."+scale+"."+key)
						}
					}
				}
			}
		}
		problems.Invalid = append(problems.Invalid, err.Error())
		return nil
	}
	stages := map[string]map[string]string{}
	for _, scale := range TaskScales {
		path := PolicyKeyReviewStages + "." + scale
		value, exists := normalized[scale]
		if !exists {
			problems.Missing = append(problems.Missing, path)
			continue
		}
		roles, ok := asObject(value)
		if !ok {
			problems.Invalid = append(problems.Invalid, Text("policy.section_not_object", path))
			continue
		}
		for _, key := range slices.Sorted(maps.Keys(roles)) {
			if !containsKey(currentReviewRoleSetMap, key) {
				problems.Unknown = append(problems.Unknown, path+"."+key)
			}
		}
		stages[scale] = map[string]string{}
		for _, role := range ReviewRoles {
			mode, exists := roles[role]
			if !exists {
				problems.Missing = append(problems.Missing, path+"."+role)
				continue
			}
			valid, err := validateChoice(mode, ReviewStageModes, path+"."+role)
			if err != nil {
				problems.Invalid = append(problems.Invalid, err.Error())
				continue
			}
			stages[scale][role] = valid
		}
	}
	return stages
}

type PolicyOverride struct {
	Path   string `json:"path"`
	Source string `json:"source"`
	Local  string `json:"local"`
	Policy string `json:"policy"`
}

func policyOverrides(values PolicyValues, layers []policyLayer) []PolicyOverride {
	var overrides []PolicyOverride
	for _, layer := range layers {
		if layer.doc == nil {
			continue
		}
		doc := cloneRawObjectDeep(layer.doc)
		if reviewStagesSpec.normalizeField(doc) != nil {
			continue
		}
		FoldLegacyReviewRoleKeys(doc)
		for _, leaf := range values.Leaves() {
			local, ok := rawLeaf(doc, strings.Split(leaf.Path, "."))
			if ok && local != leaf.Value {
				overrides = append(overrides, PolicyOverride{Path: leaf.Path, Source: layer.path, Local: local, Policy: leaf.Value})
			}
		}
	}
	return overrides
}

type policyLayer struct {
	path string
	doc  map[string]any
}

func rawLeaf(doc map[string]any, path []string) (string, bool) {
	current, ok := OverlayGet(doc, path...)
	if !ok {
		return "", false
	}
	switch value := current.(type) {
	case string:
		return value, true
	case bool:
		return strconv.FormatBool(value), true
	case json.Number:
		return value.String(), true
	}
	data, err := json.Marshal(current)
	if err != nil {
		return fmt.Sprint(current), true
	}
	return string(data), true
}
