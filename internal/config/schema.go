package config

import (
	"cmp"
	"log/slog"
	"maps"
	"reflect"
	"slices"
	"strings"
)

// Forward compatibility: a configuration file written by a newer Kander may carry
// keys and values this version does not know. Loading ignores them and reports
// them; saving writes them back unchanged, so a temporary rollback to this version
// neither fails nor loses the newer settings.

// Kinds of Ignored items.
const (
	// IgnoredField is a key the schema of this version does not define.
	IgnoredField = "field"
	// IgnoredAgent is a models.* entry for an agent this version does not know.
	IgnoredAgent = "agent"
	// IgnoredMisplacedField is a key this version defines for other entries than
	// the one it sits on. Reason says where it applies; the entry stays usable.
	IgnoredMisplacedField = "misplaced_field"
	// IgnoredLegacyAgentField is a retired Schema v1 inline agent definition key
	// under agents.<name> that now belongs in ~/.local/share/kander/agents/<name>.json.
	IgnoredLegacyAgentField = "legacy_agent_field"
)

// legacyAgentInlineFields is the exact set of 13 top-level keys that Schema v1
// (up to v2.0.0-beta.16) accepted inline under config.json's agents.<name>.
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

// IsLegacyAgentInlineField reports whether key is one of the retired Schema v1
// inline agent definition keys under agents.<name>.
func IsLegacyAgentInlineField(key string) bool {
	_, ok := legacyAgentInlineFields[key]
	return ok
}

// Ignored is one piece of configuration the current version does not use.
type Ignored struct {
	// Path is the JSON path as key segments; an array element is a decimal segment.
	Path []string
	Kind string
	// Reason is set for IgnoredMisplacedField.
	Reason string
	// Value is the decoded JSON value, written back unchanged on save.
	Value any
	// Source is the project overlay path when the item came from there, else "".
	Source string
}

// PathString renders the path with dots, the form doctor and config print.
func (i Ignored) PathString() string { return strings.Join(i.Path, ".") }

// AgentRef is a role field naming an agent this version cannot use.
type AgentRef struct {
	Field string
	Agent string
}

// structSectionSpec declares a top-level struct-backed config section.
type structSectionSpec struct {
	name             string
	known            map[string]struct{}
	requiresKnownKey bool // true for tui: unknown-only section falls back to default / is dropped in display
	omittedOnEmpty   bool // true for server, project, host: mayCreate recreates parent on save
}

// Cached schema key sets initialized once at package startup (zero hot-path reflection).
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

	// omittedConfigSections lists the JSON names of Config sections whose encoding
	// drops an empty value, so the encoded defaults carry no key for them. agents
	// is excluded: repairValues restores it from its own entries.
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

// jsonKeys lists the JSON names of the exported fields of a struct type.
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

// mayCreate says whether the missing object at prefix may be created to hold the
// item at full. Only parents that exist for no reason but the kept content are: the
// agents object, an agents entry, or a section of an entry that the encoding left
// out, combined_review and its scale entries, the omitted top-level struct sections
// (server, project, host), and the legacy role object of models.review_roles that
// holds only unknown fields.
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

// validateSingleFieldObject validates a top-level section object holding a single
// known optional field (git, issue, server, project, host).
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

// validateAgentModelSection validates one agent-keyed models subsection
// (models.kanban, models.review, or models.chat) against allowed agents and
// per-agent allowed fields.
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
		// An agent this version does not know keeps its entry in the file; see scanIgnored.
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

// UnknownAgentRefs lists role fields (kanban_agent, kanban_agents.*, chat_agent,
// reviewers.*.*) whose agent name is not available in the active registry.
// Their values stay in the configuration; only using the role fails.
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

// UnavailableAgentError explains why the named agent cannot be used.
func UnavailableAgentError(name string) error {
	return configErrorf("config.agent_unknown_reference", name)
}

type addFunc func(kind string, value any, path ...string)

// scanIgnored walks a raw configuration object and lists everything this version
// ignores. It tolerates wrongly typed sections; Validate reports those separately.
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

// scanReviewSection handles reviewers and review_stages: either the two-scale form
// (scale -> role -> value) or the legacy flat role form. Historical role names are
// known keys, since they fold into the current roles.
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

// scanAgentSection handles models.kanban, models.review and models.chat: entries for
// agents this version does not know, and unknown fields inside known entries.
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

// scanAgents reports unknown, retired Schema v1 inline, and misplaced host-setting
// keys inside agents.<name> in a single pass over root["agents"].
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

// IgnoredNotice renders the localized line for one ignored item.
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

// UnknownAgentRefNotices renders one localized line per role that names an agent
// this version cannot use.
func UnknownAgentRefNotices(cfg *Config) []string {
	var out []string
	for _, ref := range UnknownAgentRefs(cfg) {
		out = append(out, Text("config.unknown_agent_reference_notice", ref.Field, ref.Agent))
	}
	return out
}

// LogIgnored writes one warning for each item cfg ignores, for a long-running process (the
// server, the worker) that would otherwise drop the settings of a newer version without a
// trace. Only the JSON path and the kind are logged: the value may be a setting this version
// does not understand and that is sensitive.
func LogIgnored(logger *slog.Logger, cfg *Config) {
	if logger == nil || cfg == nil {
		return
	}
	for _, item := range cfg.Ignored {
		logger.Warn("the configuration holds a setting this version ignores", "path", item.PathString(), "kind", item.Kind)
	}
}

// hasKnownKey reports whether obj contains at least one key in known.
func hasKnownKey(obj map[string]any, known map[string]struct{}) bool {
	for key := range maps.Keys(obj) {
		if containsKey(known, key) {
			return true
		}
	}
	return false
}
