package config

import (
	"cmp"
	"log/slog"
	"maps"
	"reflect"
	"slices"
	"strings"
)

const (
	IgnoredField = "field"

	IgnoredAgent = "agent"

	IgnoredMisplacedField = "misplaced_field"

	IgnoredLegacyAgentField = "legacy_agent_field"
)

var legacyAgentInlineFields = map[string]struct{}{
	"schema_version":   {},
	"path":             {},
	"process_name":     {},
	"dialect":          {},
	"args":             {},
	"session":          {},
	"prompt_delivery":  {},
	"review":           {},
	"exit_command":     {},
	"rename_command":   {},
	"rename_delivery":  {},
	"program_status":   {},
	"session_settings": {},
}

func IsLegacyAgentInlineField(key string) bool {
	_, ok := legacyAgentInlineFields[key]
	return ok
}

type Ignored struct {
	Path []string
	Kind string

	Reason string

	Value any

	Source string
}

func (i Ignored) PathString() string { return strings.Join(i.Path, ".") }

type AgentRef struct {
	Field string
	Agent string
}

type structSectionSpec struct {
	name             string
	known            map[string]struct{}
	requiresKnownKey bool
	omittedOnEmpty   bool
}

var (
	configTopKeys              = jsonKeys(reflect.TypeFor[Config]())
	tuiKnownKeys               = jsonKeys(reflect.TypeFor[TUI]())
	issueKnownKeys             = jsonKeys(reflect.TypeFor[Issue]())
	gitKnownKeys               = jsonKeys(reflect.TypeFor[Git]())
	serverKnownKeys            = jsonKeys(reflect.TypeFor[Server]())
	projectKnownKeys           = jsonKeys(reflect.TypeFor[Project]())
	hostKnownKeys              = jsonKeys(reflect.TypeFor[Host]())
	hostSettingKeys            = jsonKeys(reflect.TypeFor[AgentHostSettings]())
	combinedReviewEntryKeys    = map[string]struct{}{"agent": {}, "model": {}, "effort": {}}
	modelsTopKeys              = map[string]struct{}{"kanban": {}, "review": {}, "review_roles": {}, "chat": {}}
	historicalReviewRoleSetMap = makeKeySet(historicalReviewRoles)
	currentReviewRoleSetMap    = makeKeySet(ReviewRoles)
	reviewScaleSetMap          = makeKeySet(TaskScales)
	executionTierSetMap        = makeKeySet(ExecutionTiers)
	reviewRoleFieldKeys        = makeKeySet(reviewRoleModelFields)

	structSections = []structSectionSpec{
		{name: "tui", known: tuiKnownKeys, requiresKnownKey: true},
		{name: "issue", known: issueKnownKeys},
		{name: "git", known: gitKnownKeys},
		{name: "server", known: serverKnownKeys, omittedOnEmpty: true},
		{name: "project", known: projectKnownKeys, omittedOnEmpty: true},
		{name: "host", known: hostKnownKeys, omittedOnEmpty: true},
	}

	omittedConfigSections = func() []string {
		typ := reflect.TypeFor[Config]()
		var names []string
		for i := range typ.NumField() {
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
)

func makeKeySet(items []string) map[string]struct{} {
	out := make(map[string]struct{}, len(items))
	for _, item := range items {
		out[item] = struct{}{}
	}
	return out
}

func keySet(m map[string]string) map[string]struct{} {
	out := make(map[string]struct{}, len(m))
	for key := range m {
		out[key] = struct{}{}
	}
	return out
}

func containsKey(set map[string]struct{}, key string) bool {
	_, ok := set[key]
	return ok
}

func jsonKeys(t reflect.Type) map[string]struct{} {
	out := make(map[string]struct{}, t.NumField())
	for i := range t.NumField() {
		if name, ok := jsonName(t.Field(i)); ok {
			out[name] = struct{}{}
		}
	}
	return out
}

func jsonName(field reflect.StructField) (string, bool) {
	if !field.IsExported() {
		return "", false
	}
	tag := field.Tag.Get("json")
	if tag == "-" {
		return "", false
	}
	name, _, _ := strings.Cut(tag, ",")
	if name == "" {
		name = field.Name
	}
	return name, true
}

func mayCreate(prefix, full []string) bool {
	if len(prefix) <= 2 && prefix[0] == "combined_review" {
		return true
	}
	if prefix[0] == "agents" {
		return true
	}
	if len(prefix) == 1 {
		for _, sec := range structSections {
			if sec.omittedOnEmpty && sec.name == prefix[0] {
				return true
			}
		}
	}
	return len(full) == 4 && len(prefix) == 3 && prefix[0] == "models" && prefix[1] == "review_roles"
}

func validateSingleFieldObject[T any](raw any, notObjMsgID, field string, fallback T, parse func(any, *T) error) (T, error) {
	obj, ok := asObject(raw)
	if !ok {
		var zero T
		return zero, configErrorf(notObjMsgID)
	}
	out := fallback
	if value, exists := obj[field]; exists {
		if err := parse(value, &out); err != nil {
			var zero T
			return zero, err
		}
	}
	return out, nil
}

func validateAgentModelSection(
	sectionName string,
	provided map[string]any,
	allowedAgents []string,
	allowEmptyEffort bool,
	fieldsFor func(agent string) (dest map[string]string, known map[string]struct{}),
	onAgent func(agent string, entry map[string]any, fields map[string]string, providedFields map[string]bool),
) error {
	allowed := makeKeySet(allowedAgents)
	for agent, entryRaw := range provided {

		if _, ok := allowed[agent]; !ok {
			continue
		}
		entry, ok := entryRaw.(map[string]any)
		if !ok {
			return configErrorf("config.models_must_be_a_json_object_3", sectionName, agent)
		}
		fields, known := fieldsFor(agent)
		providedFields := make(map[string]bool, len(entry))
		for field, value := range entry {
			if _, ok := known[field]; !ok {
				continue
			}
			text, ok := value.(string)
			_, modelID := modelIDFields[field]
			emptyAllowed := text == "" && allowEmptyEffort
			if !ok || (!modelID && !emptyAllowed && strings.TrimSpace(text) == "") {
				kind := Text("config.non_empty_string")
				if modelID {
					kind = Text("config.string")
				}
				return configErrorf("config.models_must_be_a", sectionName, agent, field, kind)
			}
			if strings.ContainsAny(text, "\n\r\x00") {
				return configErrorf("config.models_must_not_contain_line_breaks_or_nul", sectionName, agent, field)
			}
			fields[field] = text
			providedFields[field] = true
		}
		if onAgent != nil {
			onAgent(agent, entry, fields, providedFields)
		}
	}
	return nil
}

func UnknownAgentRefs(cfg *Config) []AgentRef {
	if cfg == nil {
		return nil
	}
	var out []AgentRef
	add := func(field, agent string) {
		if agent != "" && !HasAgent(agent) {
			out = append(out, AgentRef{Field: field, Agent: agent})
		}
	}
	add("kanban_agent", cfg.KanbanAgent)
	for _, tier := range ExecutionTierDisplayOrder {
		add("kanban_agents."+tier, cfg.KanbanAgents[tier])
	}
	add("chat_agent", cfg.ChatAgent)
	for _, scale := range TaskScales {
		add("combined_review."+scale+".agent", cfg.CombinedReview[scale]["agent"])
		for _, role := range ReviewRoles {
			add("reviewers."+scale+"."+role, cfg.Reviewers[scale][role])
		}
	}
	return out
}

func UnavailableAgentError(name string) error {
	return configErrorf("config.agent_unknown_reference", name)
}

type addFunc func(kind string, value any, path ...string)

func scanIgnored(root map[string]any) []Ignored {
	var out []Ignored
	add := func(kind string, value any, path ...string) {
		out = append(out, Ignored{Path: slices.Clone(path), Kind: kind, Value: value})
	}
	names := AgentNames()
	for key, value := range root {
		if !containsKey(configTopKeys, key) {
			add(IgnoredField, value, key)
		}
	}
	scanKeys(root["kanban_agents"], executionTierSetMap, add, "kanban_agents")
	scanKeys(root["review_mode"], reviewScaleSetMap, add, "review_mode")
	scanKeys(root["combined_review"], reviewScaleSetMap, add, "combined_review")
	for _, scale := range TaskScales {
		entry, _ := OverlayGet(root, "combined_review", scale)
		scanKeys(entry, combinedReviewEntryKeys, add, "combined_review", scale)
	}
	for _, sec := range structSections {
		scanKeys(root[sec.name], sec.known, add, sec.name)
	}
	scanReviewSection(root["reviewers"], add, "reviewers")
	scanReviewSection(root["review_stages"], add, "review_stages")
	scanModels(root["models"], names, add)
	scanAgents(root["agents"], add, &out)
	slices.SortStableFunc(out, func(a, b Ignored) int {
		return cmp.Compare(a.PathString(), b.PathString())
	})
	return out
}

func scanKeys(raw any, known map[string]struct{}, add addFunc, path ...string) {
	obj, ok := asObject(raw)
	if !ok {
		return
	}
	for key, value := range obj {
		if !containsKey(known, key) {
			add(IgnoredField, value, append(slices.Clone(path), key)...)
		}
	}
}

func scanReviewSection(raw any, add addFunc, path ...string) {
	obj, ok := asObject(raw)
	if !ok {
		return
	}
	for key, value := range obj {
		switch {
		case containsKey(reviewScaleSetMap, key):
			scaleObj, ok := asObject(value)
			if !ok {
				continue
			}
			for role, roleValue := range scaleObj {
				if !containsKey(historicalReviewRoleSetMap, role) {
					add(IgnoredField, roleValue, append(slices.Clone(path), key, role)...)
				}
			}
		case containsKey(historicalReviewRoleSetMap, key):
		default:
			add(IgnoredField, value, append(slices.Clone(path), key)...)
		}
	}
}

func scanModels(raw any, names []string, add addFunc) {
	obj, ok := asObject(raw)
	if !ok {
		return
	}
	for key, value := range obj {
		if !containsKey(modelsTopKeys, key) {
			add(IgnoredField, value, "models", key)
		}
	}
	defaults := DefaultModels()
	reviewNames := ReviewAgentNames()
	scanAgentSection(obj["kanban"], names, func(agent string) map[string]struct{} { return keySet(defaults.Kanban[agent]) }, add, "models", "kanban")
	scanAgentSection(obj["review"], reviewNames, func(agent string) map[string]struct{} { return keySet(defaults.Review[agent]) }, add, "models", "review")
	scanAgentSection(obj["chat"], names, chatAllowedFields, add, "models", "chat")
	if roles, ok := asObject(obj["review_roles"]); ok {
		for role, entryRaw := range roles {
			if !containsKey(historicalReviewRoleSetMap, role) {
				add(IgnoredField, entryRaw, "models", "review_roles", role)
				continue
			}
			entry, ok := asObject(entryRaw)
			if !ok {
				continue
			}
			for field, value := range entry {
				if !containsKey(reviewRoleFieldKeys, field) {
					add(IgnoredField, value, "models", "review_roles", role, field)
				}
			}
		}
	}
}

func scanAgentSection(raw any, agents []string, fields func(agent string) map[string]struct{}, add addFunc, path ...string) {
	obj, ok := asObject(raw)
	if !ok {
		return
	}
	for agent, entryRaw := range obj {
		if !contains(agents, agent) {
			add(IgnoredAgent, entryRaw, append(slices.Clone(path), agent)...)
			continue
		}
		entry, ok := asObject(entryRaw)
		if !ok {
			continue
		}
		known := fields(agent)
		for field, value := range entry {
			if !containsKey(known, field) {
				add(IgnoredField, value, append(slices.Clone(path), agent, field)...)
			}
		}
	}
}

func scanAgents(raw any, add addFunc, out *[]Ignored) {
	obj, ok := asObject(raw)
	if !ok {
		return
	}
	addMisplaced := func(name, key, reasonID string, val any) {
		*out = append(*out, Ignored{Path: []string{"agents", name, key}, Kind: IgnoredMisplacedField, Reason: Text(reasonID), Value: val})
	}
	for name, value := range obj {
		entry, ok := asObject(value)
		if !ok {
			continue
		}
		for key, fieldVal := range entry {
			switch {
			case key == executorCodeModeKey:
				if name != CodeModeAgent {
					addMisplaced(name, key, "config.executor_code_mode_claude_only", fieldVal)
				}
			case key == "config_dir":
				if !isBuiltinAgent(name) {
					addMisplaced(name, key, "config.agent_config_dir_builtin_only", fieldVal)
				} else if isBuiltinFixedConfigHome(name) {
					addMisplaced(name, key, "config.agent_config_dir_fixed", fieldVal)
				}
			case containsKey(hostSettingKeys, key):
			case IsLegacyAgentInlineField(key):
				add(IgnoredLegacyAgentField, fieldVal, "agents", name, key)
			default:
				add(IgnoredField, fieldVal, "agents", name, key)
			}
		}
	}
}

func IgnoredNotice(item Ignored) string {
	var line string
	switch item.Kind {
	case IgnoredAgent:
		line = Text("config.ignored_agent", item.PathString())
	case IgnoredMisplacedField:
		line = Text("config.ignored_misplaced_field", item.PathString(), item.Reason)
	case IgnoredLegacyAgentField:
		agentName := ""
		if len(item.Path) >= 2 && item.Path[0] == "agents" {
			agentName = item.Path[1]
		}
		if item.Source != "" {
			line = Text("config.ignored_legacy_agent_field_overlay", item.PathString(), agentName)
		} else {
			line = Text("config.ignored_legacy_agent_field", item.PathString(), agentName)
		}
	default:
		line = Text("config.ignored_field", item.PathString())
	}
	if item.Source != "" {
		line = Text("config.ignored_from", line, item.Source)
	}
	return line
}

func UnknownAgentRefNotices(cfg *Config) []string {
	var out []string
	for _, ref := range UnknownAgentRefs(cfg) {
		out = append(out, Text("config.unknown_agent_reference_notice", ref.Field, ref.Agent))
	}
	return out
}

func LogIgnored(logger *slog.Logger, cfg *Config) {
	if logger == nil || cfg == nil {
		return
	}
	for _, item := range cfg.Ignored {
		logger.Warn("the configuration holds a setting this version ignores", "path", item.PathString(), "kind", item.Kind)
	}
}

func hasKnownKey(obj map[string]any, known map[string]struct{}) bool {
	for key := range maps.Keys(obj) {
		if containsKey(known, key) {
			return true
		}
	}
	return false
}
