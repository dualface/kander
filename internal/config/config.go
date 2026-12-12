// Package config resolves the Kander install scope, merges an optional project overlay,
// and reads/writes the schema-validated scope config.json plus sparse overlay edits.
package config

import (
	"encoding/json"
	"errors"
	"maps"
	"os"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	SchemaVersion = 1
	// LegacyProjectInstallDirname is the directory a retired project install wrote into the
	// Git main worktree; doctor reports and removes what is left of it.
	LegacyProjectInstallDirname = ".kander"
	// LegacyProjectGitExcludePattern is the line a retired project install appended to the
	// repository's info/exclude.
	LegacyProjectGitExcludePattern = "/.kander/"
	EnvConfig                      = "KANDER_CONFIG"
	EnvLang                        = "KANDER_LANG"
	EnvLangCLI                     = "KANDER_LANG_CLI"
)

var (
	TaskScales                = []string{"large", "small"}
	ExecutionTiers            = []string{"routine", "standard", "hard", "frontier"}
	ExecutionTierDisplayOrder = []string{"frontier", "hard", "standard", "routine"}
	ReviewRoles               = []string{"PMQA", "Security"}
	ReviewStageModes          = []string{"auto", "skip", "required"}
	Languages                 = []string{"cn", "en", "ja"}
	TUIThemes                 = []string{"auto", "light", "light-warm", "light-contrast", "dark", "dark-soft", "dark-contrast", "tide", "dusk", "slate-dark", "slate-light", "matcha-zen", "bamboo-multiplex"}
)

const (
	DefaultTUIColumns        = 5
	MinTUIColumns            = 1
	MaxTUIColumns            = 7
	DefaultTUIMinColumnWidth = 40
	MinTUIMinColumnWidth     = 20
	MaxTUIMinColumnWidth     = 60
	DefaultTUIRefresh        = 30
	DefaultTUIThemeLight     = "light"
	DefaultTUIThemeDark      = "dark"
	MinTUIRefresh            = 1
	MaxTUIRefresh            = 3600
)

var modelIDFields = map[string]struct{}{
	"model":          {},
	"large_model":    {},
	"small_model":    {},
	"routine_model":  {},
	"standard_model": {},
	"hard_model":     {},
	"frontier_model": {},
}

var languageLabels = map[string]string{
	"cn": "config.languageLabels.cn",
	"en": "config.languageLabels.en",
	"ja": "config.languageLabels.ja",
}

// Error means the config is unreadable or violates the schema.
type Error struct {
	Msg string
	Err error
}

func (e *Error) Error() string {
	if e == nil {
		return ""
	}
	return e.Msg
}

func (e *Error) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

func configErrorf(id string, args ...any) *Error {
	return &Error{Msg: Text(id, args...)}
}

func configErrorfWrap(err error, id string, args ...any) *Error {
	return &Error{Msg: Text(id, args...), Err: err}
}

func IsError(err error) bool {
	var target *Error
	return errors.As(err, &target)
}

// InstallPaths holds the shared paths of the install, which always lives under the user's
// HOME: there is one global kander per user, whatever directory the binary runs from.
type InstallPaths struct {
	ConfigPath string
	RulesDir   string
	BinDir     string
	ShareDir   string
}

// Models matches the models section of the onevoke schema.
// ReviewRoles holds per-role overrides. Empty values inherit the selected reviewer's
// models.review entry. Prefer large_*/small_* when set; otherwise fall back to the
// shared model/effort keys for legacy entries. A large_agent/small_agent binding
// restricts that scale's overrides to its reviewer and disables legacy fallback.
type Models struct {
	Kanban      map[string]map[string]string `json:"kanban"`
	Review      map[string]map[string]string `json:"review"`
	ReviewRoles map[string]map[string]string `json:"review_roles"`
	Chat        map[string]map[string]string `json:"chat"`
}

// TUI holds the persistent terminal UI preferences. Command-line flags only affect the current run and never change these values.
type TUI struct {
	Compact        bool   `json:"compact"`
	Columns        int    `json:"columns"`
	MinColumnWidth int    `json:"min_column_width"`
	Refresh        int    `json:"refresh"`
	Single         bool   `json:"single"`
	Theme          string `json:"theme"`
	// ThemeLight and ThemeDark are the named themes "auto" picks for a light
	// or dark terminal background. They never take "auto" themselves.
	ThemeLight string `json:"theme_light"`
	ThemeDark  string `json:"theme_dark"`
}

// Config is the schema-validated configuration.
type Config struct {
	SchemaVersion   int                          `json:"schema_version"`
	WelcomeComplete bool                         `json:"welcome_complete"`
	KanbanAgent     string                       `json:"kanban_agent"`
	KanbanAgents    map[string]string            `json:"kanban_agents"`
	ChatAgent       string                       `json:"chat_agent"`
	Launcher        string                       `json:"launcher"`
	Reviewers       map[string]map[string]string `json:"reviewers"`
	ReviewStages    map[string]map[string]string `json:"review_stages"`
	ReviewMode      map[string]string            `json:"review_mode"`
	CombinedReview  map[string]map[string]string `json:"combined_review,omitempty"`
	Models          Models                       `json:"models"`
	TUI             TUI                          `json:"tui"`
	Issue           Issue                        `json:"issue"`
	Server          Server                       `json:"server,omitzero"`
	Project         Project                      `json:"project,omitzero"`
	Host            Host                         `json:"host,omitzero"`
	Git             Git                          `json:"git"`
	Language        string                       `json:"language"`
	AgentLanguage   string                       `json:"agent_language"`
	Agents          map[string]AgentHostSettings `json:"agents,omitempty"`

	// ExtendedLaunchTimeouts raises the launch-time waits to
	// ExtendedLaunchTimeout; see LaunchTimeout.
	ExtendedLaunchTimeouts bool `json:"extended_launch_timeouts"`

	// Ignored lists what this version skipped while loading: keys it does not
	// define, models entries of unknown agents, and misplaced host settings.
	// Save writes them back unchanged. It is never serialized from the struct.
	Ignored []Ignored `json:"-"`
	// Policy says where the project policy values (git, review_stages, rules,
	// agent_language, issue) come from; Load replaces them with the cached
	// server policy of the bound project. It is never serialized from the struct.
	Policy PolicyState `json:"-"`
	// policyLocal are the file values a policy replaced; nil while none did.
	policyLocal *PolicyValues
	// layered marks a configuration that holds more than the scope file: a project
	// overlay or a project policy merged by Load, or the display of kander config.
	// Save refuses it, so neither ever lands in config.json.
	layered bool
}

// Clone deep-copies the config so a long-lived editing session can keep its baseline.
func Clone(src *Config) *Config {
	if src == nil {
		return nil
	}
	out := *src
	out.Agents = CloneAgentHostSettings(src.Agents)
	out.Ignored = slices.Clone(src.Ignored)
	out.KanbanAgents = cloneStringMap(src.KanbanAgents)
	out.ChatAgent = src.ChatAgent
	out.Reviewers = cloneNested(src.Reviewers)
	out.ReviewStages = cloneNested(src.ReviewStages)
	if src.CombinedReview != nil {
		out.CombinedReview = cloneNested(src.CombinedReview)
	}
	if src.ReviewMode != nil {
		out.ReviewMode = cloneStringMap(src.ReviewMode)
	}
	out.Models = Models{
		Kanban:      cloneNested(src.Models.Kanban),
		Review:      cloneNested(src.Models.Review),
		ReviewRoles: cloneNested(src.Models.ReviewRoles),
		Chat:        cloneNested(src.Models.Chat),
	}
	return &out
}

func cloneStringMap(src map[string]string) map[string]string {
	out := make(map[string]string, len(src))
	for k, v := range src {
		out[k] = v
	}
	return out
}

func cloneNested(src map[string]map[string]string) map[string]map[string]string {
	out := make(map[string]map[string]string, len(src))
	for k, v := range src {
		out[k] = cloneStringMap(v)
	}
	return out
}

func defaultReviewRoles() map[string]map[string]string {
	out := make(map[string]map[string]string, len(ReviewRoles))
	for _, role := range ReviewRoles {
		// Empty by default: the role inherits the value of its reviewer.
		out[role] = map[string]string{
			"model": "", "effort": "",
			"large_model": "", "small_model": "",
			"large_effort": "", "small_effort": "",
			"large_agent": "", "small_agent": "",
		}
	}
	return out
}

func DefaultModels() Models {
	return Models{
		Kanban:      cloneNested(kanbanModelDefaults()),
		Review:      cloneNested(reviewModelDefaults()),
		ReviewRoles: defaultReviewRoles(),
		Chat:        cloneNested(chatModelDefaults()),
	}
}

func DefaultTUI() TUI {
	return TUI{
		Columns:        DefaultTUIColumns,
		MinColumnWidth: DefaultTUIMinColumnWidth,
		Refresh:        DefaultTUIRefresh,
		Theme:          "auto",
		ThemeLight:     DefaultTUIThemeLight,
		ThemeDark:      DefaultTUIThemeDark,
	}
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

func DefaultLauncher() string {
	if runtime.GOOS == "windows" {
		return "console"
	}
	return "auto"
}

func DefaultConfig() *Config {
	agent := defaultAgentName()
	agents := make(map[string]string, len(ExecutionTiers))
	for _, tier := range ExecutionTiers {
		agents[tier] = agent
	}
	return &Config{
		SchemaVersion:   SchemaVersion,
		WelcomeComplete: false,
		KanbanAgent:     agent,
		KanbanAgents:    agents,
		ChatAgent:       agent,
		Launcher:        DefaultLauncher(),
		Reviewers:       DefaultReviewers(),
		ReviewStages:    DefaultReviewStages(),
		ReviewMode:      DefaultReviewMode(),
		Models:          DefaultModels(),
		TUI:             DefaultTUI(),
		Issue:           DefaultIssue(),
		Git:             DefaultGit(),
		Language:        "en",
		AgentLanguage:   DefaultAgentLanguage("en"),
	}
}

// agentLanguageDefaults maps an interface language to the agent communication language a config
// without agent_language falls back to.
var agentLanguageDefaults = map[string]string{
	"cn": "zh-CN",
	"en": "en",
	"ja": "ja",
}

// DefaultAgentLanguage returns the agent communication language derived from an interface language.
func DefaultAgentLanguage(language string) string {
	if value, ok := agentLanguageDefaults[language]; ok {
		return value
	}
	return agentLanguageDefaults["en"]
}

// agentLanguageMaxRunes bounds agent_language so it stays a language name rather than a prompt.
const agentLanguageMaxRunes = 64

// ValidateAgentLanguage normalizes an agent communication language given outside config.json, such as the
// LANGUAGE of a new task card, under the same rule as the agent_language key.
func ValidateAgentLanguage(value string) (string, error) {
	return validateAgentLanguage(value)
}

// validateAgentLanguage accepts any non-empty single-line language name of at most 64 characters, such as en, zh-CN, or ja.
func validateAgentLanguage(value any) (string, error) {
	text, ok := value.(string)
	if !ok {
		return "", configErrorf("config.agent_language_invalid")
	}
	// Scan before trimming: TrimSpace would silently swallow a line separator at either end.
	for _, r := range text {
		// Control characters cover CR, LF, NEL and DEL; the two Unicode separators are category Z, so they are named explicitly.
		if unicode.IsControl(r) || r == '\u2028' || r == '\u2029' {
			return "", configErrorf("config.agent_language_invalid")
		}
	}
	text = strings.TrimSpace(text)
	if text == "" || utf8.RuneCountInString(text) > agentLanguageMaxRunes {
		return "", configErrorf("config.agent_language_invalid")
	}
	return text, nil
}

func contains(list []string, value string) bool {
	for _, item := range list {
		if item == value {
			return true
		}
	}
	return false
}

func choiceError(name, expected string) *Error {
	return configErrorf(
		"config.must_be_one_of", name, expected,
	)
}

func validateChoice(value any, choices []string, name string) (string, error) {
	text, ok := value.(string)
	if !ok || !contains(choices, text) {
		return "", choiceError(name, strings.Join(choices, ", "))
	}
	return text, nil
}

// validateAgentRef accepts a role's agent name: a known agent, or a well-formed name
// this version does not know, which a newer version may have written. The unknown
// name stays in the configuration and only fails when the role is used.
func validateAgentRef(value any, names []string, field string) (string, error) {
	text, ok := value.(string)
	if !ok || (!contains(names, text) && !ValidAgentName(text)) {
		return "", choiceError(field, strings.Join(names, ", "))
	}
	return text, nil
}

// launcherPlatformError now covers a single platform conflict: console is
// Windows-only. tmux's platform limit is reported by launch at start time, and
// herdr/auto work on both sides.
func launcherPlatformError() *Error {
	return configErrorf("config.console_is_windows_only")
}

func validateLauncher(value any) (string, error) {
	return validateLauncherIn(value, LauncherNames)
}

// validateLauncherIn is validateLauncher against the launcher names that
// names returns.
func validateLauncherIn(value any, names func() []string) (string, error) {
	launcher, err := validateChoice(value, names(), "launcher")
	if err != nil {
		return "", err
	}
	if err := CheckLauncherPlatform(launcher); err != nil {
		return "", err
	}
	return launcher, nil
}

// CheckLauncherPlatform validates the launcher against the current OS.
// herdr has shipped a native Windows build since 0.8, so auto/herdr are no
// longer POSIX-only; tmux still needs POSIX, but launch reports that at start.
func CheckLauncherPlatform(launcher string) error {
	if launcher == "console" && runtime.GOOS != "windows" {
		return launcherPlatformError()
	}
	return nil
}

func validateKanbanAgents(raw any, defaultAgent string, choices ...[]string) (map[string]string, error) {
	obj, ok := raw.(map[string]any)
	if !ok {
		return nil, configErrorf("config.kanban_agents_must_be_a_json_object")
	}
	agents := make(map[string]string, len(ExecutionTiers))
	for _, tier := range ExecutionTiers {
		agents[tier] = defaultAgent
	}
	provided := make(map[string]bool, len(ExecutionTiers))
	for _, tier := range ExecutionTiers {
		if _, exists := obj[tier]; !exists {
			continue
		}
		names := ExecutionAgents
		if len(choices) > 0 {
			names = choices[0]
		}
		agent, err := validateAgentRef(obj[tier], names, "kanban_agents."+tier)
		if err != nil {
			return nil, err
		}
		agents[tier] = agent
		provided[tier] = true
	}
	if !provided["routine"] && provided["standard"] {
		agents["routine"] = agents["standard"]
	}
	if !provided["frontier"] && provided["hard"] {
		agents["frontier"] = agents["hard"]
	}
	return agents, nil
}

// KanbanAgentFor picks the execution agent for an execution tier; an unknown tier is rejected.
func KanbanAgentFor(cfg *Config, tier string) (string, error) {
	if cfg == nil || cfg.KanbanAgents == nil {
		return "", configErrorf("tiers.unknown_execution_tier", tier)
	}
	if !slices.Contains(ExecutionTiers, tier) {
		return "", configErrorf("tiers.unknown_execution_tier", tier)
	}
	return cfg.KanbanAgents[tier], nil
}

// KanbanAgentsInUse lists the execution agents bound to execution tiers,
// deduplicated in display order (frontier, hard, standard, routine).
// kander config kanban-model lines and the Options summary use this set so a
// Chat-only agent is not labeled as a kanban model.
func KanbanAgentsInUse(cfg *Config) []string {
	seen := map[string]struct{}{}
	var out []string
	for _, tier := range ExecutionTierDisplayOrder {
		agent := cfg.KanbanAgents[tier]
		if _, ok := seen[agent]; ok {
			continue
		}
		seen[agent] = struct{}{}
		out = append(out, agent)
	}
	return out
}

// ExecutionAgentsInUse lists the execution agents that will actually be launched,
// deduplicated in execution tier display order, then the Chat Agent when it is
// not already in that set. Doctor uses this inventory only for configured-agent
// availability checks; the rules integration coverage set lives in
// internal/install (IntegrationAgents).
func ExecutionAgentsInUse(cfg *Config) []string {
	out := KanbanAgentsInUse(cfg)
	seen := map[string]struct{}{}
	for _, agent := range out {
		seen[agent] = struct{}{}
	}
	if chat := ChatAgentFor(cfg); chat != "" {
		if _, ok := seen[chat]; !ok {
			out = append(out, chat)
		}
	}
	return out
}

// sharedOnlyModelKeys names the tier models that a saved kanban entry leaves out
// (with no adjacent tier providing one) while it writes the legacy shared model.
// Their built-in defaults must stay empty, so that KanbanModelFor falls back to
// the shared value.
func sharedOnlyModelKeys(saved map[string]any) []string {
	if shared, _ := saved["model"].(string); shared == "" {
		return nil
	}
	hasKey := func(key string) bool {
		_, ok := saved[key]
		return ok
	}
	var keys []string
	for _, tier := range ExecutionTiers {
		if hasKey(tier + "_model") {
			continue
		}
		if tier == "routine" && hasKey("standard_model") {
			continue
		}
		if tier == "frontier" && hasKey("hard_model") {
			continue
		}
		keys = append(keys, tier+"_model")
	}
	return keys
}

func validateModels(raw any) (Models, error) {
	models := DefaultModels()
	names := AgentNames()
	reviewNames := ReviewAgentNames()
	obj, ok := raw.(map[string]any)
	if !ok {
		return Models{}, configErrorf("config.models_must_be_a_json_object")
	}
	models.Chat = map[string]map[string]string{}
	sections := []struct {
		name string
		// agents lists the keys allowed in this section: the first two sections use agent names, review_roles uses review role names.
		agents []string
		dest   map[string]map[string]string
		// When allowEmpty is true the values of this section may be empty strings; review_roles uses an empty string to mean inherit.
		allowEmpty bool
	}{
		{"kanban", names, models.Kanban, false},
		{"review", reviewNames, models.Review, false},
		{"review_roles", ReviewRoles, models.ReviewRoles, true},
	}
	for _, section := range sections {
		providedRaw, exists := obj[section.name]
		if !exists {
			continue
		}
		provided, ok := providedRaw.(map[string]any)
		if !ok {
			return Models{}, configErrorf(
				"config.models_must_be_a_json_object_2", section.name,
			)
		}
		if section.name == "review_roles" {
			folded, err := validateAndFoldReviewRoleModels(provided)
			if err != nil {
				return Models{}, err
			}
			for role, entry := range folded {
				fields := section.dest[role]
				for field, text := range entry {
					fields[field] = text
				}
			}
			continue
		}
		allowed := map[string]struct{}{}
		for _, agent := range section.agents {
			allowed[agent] = struct{}{}
		}
		for agent, entryRaw := range provided {
			// An agent this version does not know keeps its entry in the file; see scanIgnored.
			if _, ok := allowed[agent]; !ok {
				continue
			}
			entry, ok := entryRaw.(map[string]any)
			if !ok {
				return Models{}, configErrorf(
					"config.models_must_be_a_json_object_3", section.name, agent,
				)
			}
			fields := section.dest[agent]
			providedFields := make(map[string]bool, len(entry))
			for field, value := range entry {
				if _, known := fields[field]; !known {
					continue
				}
				text, ok := value.(string)
				_, modelID := modelIDFields[field]
				if section.allowEmpty {
					modelID = true
				}
				// An empty kanban effort is the CLI default: the launch drops the flag.
				// The review runner replaces an empty effort, so review keeps rejecting it.
				emptyAllowed := text == "" && section.name == "kanban"
				if !ok || (!modelID && !emptyAllowed && strings.TrimSpace(text) == "") {
					kind := Text("config.non_empty_string")
					if modelID {
						kind = Text("config.string")
					}
					return Models{}, configErrorf(
						"config.models_must_be_a", section.name, agent, field, kind,
					)
				}
				if strings.ContainsAny(text, "\n\r\x00") {
					return Models{}, configErrorf(
						"config.models_must_not_contain_line_breaks_or_nul", section.name, agent, field,
					)
				}
				if section.name == "review_roles" && strings.HasSuffix(field, "_agent") && text != "" && !ValidAgentName(text) {
					return Models{}, agentDefinitionError("models.review_roles."+agent+"."+field, Text("config.agent_name"))
				}
				fields[field] = text
				providedFields[field] = true
			}
			if section.name == "kanban" {
				for _, suffix := range []string{"_model", "_effort"} {
					if _, known := fields["routine"+suffix]; known && !providedFields["routine"+suffix] && providedFields["standard"+suffix] {
						fields["routine"+suffix] = fields["standard"+suffix]
					}
					if _, known := fields["frontier"+suffix]; known && !providedFields["frontier"+suffix] && providedFields["hard"+suffix] {
						fields["frontier"+suffix] = fields["hard"+suffix]
					}
				}
			}
			// An agent without a shared model field ignores the saved key.
			if _, shared := fields["model"]; shared && section.name == "kanban" {
				for _, key := range sharedOnlyModelKeys(entry) {
					fields[key] = ""
				}
			}
		}
	}
	if providedRaw, exists := obj["chat"]; exists {
		provided, ok := providedRaw.(map[string]any)
		if !ok {
			return Models{}, configErrorf("config.models_must_be_a_json_object_2", "chat")
		}
		chat, err := validateChatModels(provided, names)
		if err != nil {
			return Models{}, err
		}
		models.Chat = chat
	}
	return models, nil
}

func validateInteger(value any, name string, min, max int) (int, error) {
	number, ok := value.(json.Number)
	if !ok {
		return 0, configErrorf("config.must_be_an_integer", name)
	}
	parsed, err := number.Int64()
	if err != nil || parsed < int64(min) || parsed > int64(max) {
		return 0, configErrorf(
			"config.must_be_an_integer_from_to", name, min, max,
		)
	}
	return int(parsed), nil
}

func validateTUI(raw any) (TUI, error) {
	obj, ok := asObject(raw)
	if !ok {
		return TUI{}, configErrorf("config.tui_must_be_a_json_object")
	}
	// A section that holds only keys this version does not know, such as a project
	// overlay that sets a newer tui key over a scope file without a tui section, is
	// the same as no section: it must not fail on the missing required keys.
	if known := jsonKeys(reflect.TypeOf(TUI{})); len(obj) > 0 && !slices.ContainsFunc(slices.Collect(maps.Keys(obj)), func(key string) bool { return containsKey(known, key) }) {
		return DefaultTUI(), nil
	}
	columns, err := validateInteger(obj["columns"], "tui.columns", MinTUIColumns, MaxTUIColumns)
	if err != nil {
		return TUI{}, err
	}
	width, err := validateInteger(obj["min_column_width"], "tui.min_column_width", MinTUIMinColumnWidth, MaxTUIMinColumnWidth)
	if err != nil {
		return TUI{}, err
	}
	refresh, err := validateInteger(obj["refresh"], "tui.refresh", MinTUIRefresh, MaxTUIRefresh)
	if err != nil {
		return TUI{}, err
	}
	single, ok := obj["single"].(bool)
	if !ok {
		return TUI{}, configErrorf("config.tui_single_must_be_a_boolean")
	}
	compact := false
	if raw, exists := obj["compact"]; exists {
		var ok bool
		compact, ok = raw.(bool)
		if !ok {
			return TUI{}, configErrorf("config.tui_compact_must_be_a_boolean")
		}
	}
	theme, err := validateChoice(obj["theme"], TUIThemes, "tui.theme")
	if err != nil {
		return TUI{}, err
	}
	themeLight, err := validateAutoVariantTheme(obj, "theme_light", DefaultTUIThemeLight)
	if err != nil {
		return TUI{}, err
	}
	themeDark, err := validateAutoVariantTheme(obj, "theme_dark", DefaultTUIThemeDark)
	if err != nil {
		return TUI{}, err
	}
	return TUI{
		Compact: compact, Columns: columns, MinColumnWidth: width, Refresh: refresh, Single: single,
		Theme: theme, ThemeLight: themeLight, ThemeDark: themeDark,
	}, nil
}

// validateAutoVariantTheme reads an optional "auto" variant key: a missing key
// keeps the built-in default so older configs stay valid, while a present key
// must name a concrete theme. The light/dark family is not checked here, so a
// hand-edited cross-family choice is honored.
func validateAutoVariantTheme(obj map[string]any, key, fallback string) (string, error) {
	raw, exists := obj[key]
	if !exists {
		return fallback, nil
	}
	return validateChoice(raw, NamedTUIThemes(), "tui."+key)
}

// NamedTUIThemes lists the concrete themes, that is TUIThemes without "auto".
func NamedTUIThemes() []string {
	return slices.DeleteFunc(slices.Clone(TUIThemes), func(name string) bool { return name == "auto" })
}

func asObject(raw any) (map[string]any, bool) {
	obj, ok := raw.(map[string]any)
	return obj, ok
}

func schemaVersionOf(raw any) any {
	switch v := raw.(type) {
	case json.Number:
		if i, err := v.Int64(); err == nil {
			return int(i)
		}
		return v.String()
	default:
		return v
	}
}

// Validate checks and completes the schema; an unknown scale or an illegal agent is rejected.
func Validate(raw any) (*Config, error) {
	return validateWithLaunchers(raw, LauncherNames)
}

// validateWithLaunchers is Validate with the launcher checked against the
// names that launchers returns.
func validateWithLaunchers(raw any, launchers func() []string) (*Config, error) {
	obj, ok := asObject(raw)
	if !ok {
		return nil, configErrorf("config.config_root_must_be_a_json_object")
	}
	// Accept and drop retired keys (install_rules, rules) without failing or reporting them as ignored.
	obj = withoutRetiredKeys(obj)
	// Fold legacy large/small execution tier keys into the four difficulty tiers.
	obj = withoutLegacyExecutionTierKeys(obj)
	if schemaVersionOf(obj["schema_version"]) != SchemaVersion {
		return nil, configErrorf(
			"config.unsupported_schema_version_only_is_supported", obj["schema_version"], SchemaVersion,
		)
	}
	welcome, ok := obj["welcome_complete"].(bool)
	if !ok {
		return nil, configErrorf("config.welcome_complete_must_be_a_boolean")
	}
	var hostSettings map[string]AgentHostSettings
	var err error
	if raw, exists := obj["agents"]; exists {
		hostSettings, err = agentHostEntries(raw)
		if err != nil {
			return nil, err
		}
	}
	names := AgentNames()
	kanbanAgent, err := validateAgentRef(obj["kanban_agent"], names, "kanban_agent")
	if err != nil {
		return nil, err
	}
	var kanbanAgents map[string]string
	if _, exists := obj["kanban_agents"]; exists {
		kanbanAgents, err = validateKanbanAgents(obj["kanban_agents"], kanbanAgent, names)
		if err != nil {
			return nil, err
		}
	} else {
		kanbanAgents = make(map[string]string, len(ExecutionTiers))
		for _, tier := range ExecutionTiers {
			kanbanAgents[tier] = kanbanAgent
		}
	}
	chatAgent := ""
	if _, exists := obj["chat_agent"]; exists {
		chatAgent, err = validateAgentRef(obj["chat_agent"], names, "chat_agent")
		if err != nil {
			return nil, err
		}
	}
	launcher, err := validateLauncherIn(obj["launcher"], launchers)
	if err != nil {
		return nil, err
	}
	extendedTimeouts, err := validateExtendedLaunchTimeouts(obj)
	if err != nil {
		return nil, err
	}
	reviewersRaw, ok := asObject(obj["reviewers"])
	if !ok {
		return nil, configErrorf("config.reviewers_must_be_a_json_object")
	}
	reviewNames := ReviewAgentNames()
	reviewers, err := validateReviewers(reviewersRaw, reviewNames)
	if err != nil {
		return nil, err
	}
	var stages map[string]map[string]string
	if _, exists := obj["review_stages"]; exists {
		stages, err = validateReviewStages(obj["review_stages"])
		if err != nil {
			return nil, err
		}
	} else {
		stages = DefaultReviewStages()
	}
	reviewMode := DefaultReviewMode()
	if _, exists := obj["review_mode"]; exists {
		if reviewMode, err = validateReviewMode(obj["review_mode"]); err != nil {
			return nil, err
		}
	}
	var combinedReview map[string]map[string]string
	if raw, exists := obj["combined_review"]; exists {
		combinedReview, err = validateCombinedReview(raw, reviewNames)
		if err != nil {
			return nil, err
		}
	}
	var models Models
	if _, exists := obj["models"]; exists {
		models, err = validateModels(obj["models"])
		if err != nil {
			return nil, err
		}
	} else {
		models = DefaultModels()
	}
	tui := DefaultTUI()
	if _, exists := obj["tui"]; exists {
		tui, err = validateTUI(obj["tui"])
		if err != nil {
			return nil, err
		}
	}
	issue := DefaultIssue()
	if _, exists := obj["issue"]; exists {
		issue, err = validateIssue(obj["issue"])
		if err != nil {
			return nil, err
		}
	}
	var server Server
	if _, exists := obj["server"]; exists {
		if server, err = validateServer(obj["server"]); err != nil {
			return nil, err
		}
	}
	var project Project
	if _, exists := obj["project"]; exists {
		if project, err = validateProject(obj["project"]); err != nil {
			return nil, err
		}
	}
	var host Host
	if _, exists := obj["host"]; exists {
		if host, err = validateHost(obj["host"]); err != nil {
			return nil, err
		}
	}
	git := DefaultGit()
	if _, exists := obj["git"]; exists {
		git, err = validateGit(obj["git"])
		if err != nil {
			return nil, err
		}
	}
	languageRaw, hasLanguage := obj["language"]
	if !hasLanguage {
		languageRaw = "en"
	}
	language, err := validateChoice(languageRaw, Languages, "language")
	if err != nil {
		return nil, err
	}
	agentLanguageRaw, hasAgentLanguage := obj["agent_language"]
	if !hasAgentLanguage {
		agentLanguageRaw = DefaultAgentLanguage(language)
	}
	agentLanguage, err := validateAgentLanguage(agentLanguageRaw)
	if err != nil {
		return nil, err
	}
	cfg := &Config{
		SchemaVersion:   SchemaVersion,
		WelcomeComplete: welcome,
		KanbanAgent:     kanbanAgent,
		KanbanAgents:    kanbanAgents,
		ChatAgent:       chatAgent,
		Launcher:        launcher,
		Reviewers:       reviewers,
		ReviewStages:    stages,
		ReviewMode:      reviewMode,
		CombinedReview:  combinedReview,
		Models:          models,
		TUI:             tui,
		Issue:           issue,
		Server:          server,
		Project:         project,
		Host:            host,
		Git:             git,
		Language:        language,
		AgentLanguage:   agentLanguage,
		Agents:          hostSettings,

		ExtendedLaunchTimeouts: extendedTimeouts,
	}
	cfg.Ignored = scanIgnored(obj)
	applyChatFallbacks(cfg, obj)
	return cfg, nil
}

func ValidateJSON(data []byte) (*Config, error) {
	raw, err := decodeJSON(data)
	if err != nil {
		return nil, err
	}
	return Validate(raw)
}

func decodeJSON(data []byte) (any, error) {
	dec := json.NewDecoder(strings.NewReader(string(data)))
	dec.UseNumber()
	var raw any
	if err := dec.Decode(&raw); err != nil {
		return nil, err
	}
	if dec.More() {
		return nil, configErrorf("config.config_contains_trailing_json")
	}
	return raw, nil
}

func sorted(values []string) []string {
	out := append([]string(nil), values...)
	for i := 0; i < len(out); i++ {
		for j := i + 1; j < len(out); j++ {
			if out[j] < out[i] {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	return out
}

func expandUser(path string) string {
	if path == "~" || strings.HasPrefix(path, "~/") || strings.HasPrefix(path, `~\`) {
		home, err := os.UserHomeDir()
		if err != nil {
			return path
		}
		if path == "~" {
			return home
		}
		return home + path[1:]
	}
	return path
}
