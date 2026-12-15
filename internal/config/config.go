// Package config resolves the Kander install scope, merges an optional project overlay,
// and reads/writes the schema-validated scope config.json plus sparse overlay edits.
package config

import (
	"encoding/json"
	"errors"
	"maps"
	"os"
	"runtime"
	"slices"
	"strings"
	"time"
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

	// ExtendedLaunchTimeout is the floor extended_launch_timeouts applies to the
	// launch-time waits: the launcher pane readiness, session discovery, and the
	// pane prompt-delivery readiness.
	ExtendedLaunchTimeout = 120 * time.Second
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
	if src == nil {
		return map[string]string{}
	}
	return maps.Clone(src)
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
		fields := make(map[string]string, len(reviewRoleModelFields))
		for _, field := range reviewRoleModelFields {
			fields[field] = ""
		}
		out[role] = fields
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

// LaunchTimeout returns the budget of one launch-time wait. With extended on,
// a base below ExtendedLaunchTimeout is raised to it; a longer base is kept,
// so the switch never shortens a wait.
func LaunchTimeout(extended bool, base time.Duration) time.Duration {
	if extended && base < ExtendedLaunchTimeout {
		return ExtendedLaunchTimeout
	}
	return base
}

// validateExtendedLaunchTimeouts accepts a missing key as off, so configs
// written before the key existed keep the original waits.
func validateExtendedLaunchTimeouts(obj map[string]any) (bool, error) {
	raw, exists := obj["extended_launch_timeouts"]
	if !exists {
		return false, nil
	}
	value, ok := raw.(bool)
	if !ok {
		return false, configErrorf("config.extended_launch_timeouts_must_be_a_boolean")
	}
	return value, nil
}

// FormatSwitch is the localized on/off label of a boolean setting.
func FormatSwitch(on bool) string {
	if on {
		return Text("config.switch_on")
	}
	return Text("config.switch_off")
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

func contains(list []string, value string) bool { return slices.Contains(list, value) }

func choiceError(name, expected string) *Error {
	return configErrorf("config.must_be_one_of", name, expected)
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
		return configErrorf("config.console_is_windows_only")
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
	names := ExecutionAgents
	if len(choices) > 0 {
		names = choices[0]
	}
	provided := make(map[string]bool, len(ExecutionTiers))
	for _, tier := range ExecutionTiers {
		if _, exists := obj[tier]; !exists {
			continue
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
	if cfg == nil || cfg.KanbanAgents == nil || !slices.Contains(ExecutionTiers, tier) {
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
	if chat := ChatAgentFor(cfg); chat != "" && !slices.Contains(out, chat) {
		out = append(out, chat)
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
		if hasKey(tier+"_model") || (tier == "routine" && hasKey("standard_model")) || (tier == "frontier" && hasKey("hard_model")) {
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

	sectionObj := func(name string) (map[string]any, bool, error) {
		rawSec, exists := obj[name]
		if !exists {
			return nil, false, nil
		}
		sec, ok := rawSec.(map[string]any)
		if !ok {
			return nil, false, configErrorf("config.models_must_be_a_json_object_2", name)
		}
		return sec, true, nil
	}

	if provided, exists, err := sectionObj("kanban"); err != nil {
		return Models{}, err
	} else if exists {
		err := validateAgentModelSection("kanban", provided, names, true,
			func(agent string) (map[string]string, map[string]struct{}) {
				fields := models.Kanban[agent]
				return fields, keySet(fields)
			},
			func(_ string, entry map[string]any, fields map[string]string, providedFields map[string]bool) {
				for _, suffix := range []string{"_model", "_effort"} {
					if _, known := fields["routine"+suffix]; known && !providedFields["routine"+suffix] && providedFields["standard"+suffix] {
						fields["routine"+suffix] = fields["standard"+suffix]
					}
					if _, known := fields["frontier"+suffix]; known && !providedFields["frontier"+suffix] && providedFields["hard"+suffix] {
						fields["frontier"+suffix] = fields["hard"+suffix]
					}
				}
				// An agent without a shared model field ignores the saved key.
				if _, shared := fields["model"]; shared {
					for _, key := range sharedOnlyModelKeys(entry) {
						fields[key] = ""
					}
				}
			},
		)
		if err != nil {
			return Models{}, err
		}
	}

	if provided, exists, err := sectionObj("review"); err != nil {
		return Models{}, err
	} else if exists {
		err := validateAgentModelSection("review", provided, reviewNames, false,
			func(agent string) (map[string]string, map[string]struct{}) {
				fields := models.Review[agent]
				return fields, keySet(fields)
			},
			nil,
		)
		if err != nil {
			return Models{}, err
		}
	}

	if provided, exists, err := sectionObj("review_roles"); err != nil {
		return Models{}, err
	} else if exists {
		folded, err := validateAndFoldReviewRoleModels(provided)
		if err != nil {
			return Models{}, err
		}
		for role, entry := range folded {
			maps.Copy(models.ReviewRoles[role], entry)
		}
	}

	if provided, exists, err := sectionObj("chat"); err != nil {
		return Models{}, err
	} else if exists {
		chat := make(map[string]map[string]string, len(provided))
		err := validateAgentModelSection("chat", provided, names, true,
			func(agent string) (map[string]string, map[string]struct{}) {
				fields := map[string]string{}
				chat[agent] = fields
				return fields, chatAllowedFields(agent)
			},
			nil,
		)
		if err != nil {
			return Models{}, err
		}
		models.Chat = chat
	}
	return models, nil
}

func validateInteger(value any, name string, minVal, maxVal int) (int, error) {
	number, ok := value.(json.Number)
	if !ok {
		return 0, configErrorf("config.must_be_an_integer", name)
	}
	parsed, err := number.Int64()
	if err != nil || parsed < int64(minVal) || parsed > int64(maxVal) {
		return 0, configErrorf("config.must_be_an_integer_from_to", name, minVal, maxVal)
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
	if len(obj) > 0 && !hasKnownKey(obj, tuiKnownKeys) {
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
	if rawVal, exists := obj["compact"]; exists {
		if compact, ok = rawVal.(bool); !ok {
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

func schemaVersionOf(raw any) any {
	if v, ok := raw.(json.Number); ok {
		if i, err := v.Int64(); err == nil {
			return int(i)
		}
		return v.String()
	}
	return raw
}

func optionalSection[T any](obj map[string]any, key string, fallback T, validate func(any) (T, error)) (T, error) {
	raw, exists := obj[key]
	if !exists {
		return fallback, nil
	}
	return validate(raw)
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
		return nil, configErrorf("config.unsupported_schema_version_only_is_supported", obj["schema_version"], SchemaVersion)
	}
	welcome, ok := obj["welcome_complete"].(bool)
	if !ok {
		return nil, configErrorf("config.welcome_complete_must_be_a_boolean")
	}
	hostSettings, err := optionalSection(obj, "agents", map[string]AgentHostSettings(nil), agentHostEntries)
	if err != nil {
		return nil, err
	}
	names := AgentNames()
	kanbanAgent, err := validateAgentRef(obj["kanban_agent"], names, "kanban_agent")
	if err != nil {
		return nil, err
	}
	var kanbanAgents map[string]string
	if rawKA, exists := obj["kanban_agents"]; exists {
		if kanbanAgents, err = validateKanbanAgents(rawKA, kanbanAgent, names); err != nil {
			return nil, err
		}
	} else {
		kanbanAgents = make(map[string]string, len(ExecutionTiers))
		for _, tier := range ExecutionTiers {
			kanbanAgents[tier] = kanbanAgent
		}
	}
	chatAgent, err := optionalSection(obj, "chat_agent", "", func(v any) (string, error) {
		return validateAgentRef(v, names, "chat_agent")
	})
	if err != nil {
		return nil, err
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
	stages, err := optionalSection(obj, "review_stages", DefaultReviewStages(), validateReviewStages)
	if err != nil {
		return nil, err
	}
	reviewMode, err := optionalSection(obj, "review_mode", DefaultReviewMode(), validateReviewMode)
	if err != nil {
		return nil, err
	}
	combinedReview, err := optionalSection(obj, "combined_review", map[string]map[string]string(nil), func(v any) (map[string]map[string]string, error) {
		return validateCombinedReview(v, reviewNames)
	})
	if err != nil {
		return nil, err
	}
	models, err := optionalSection(obj, "models", DefaultModels(), validateModels)
	if err != nil {
		return nil, err
	}
	tui, err := optionalSection(obj, "tui", DefaultTUI(), validateTUI)
	if err != nil {
		return nil, err
	}
	issue, err := optionalSection(obj, "issue", DefaultIssue(), validateIssue)
	if err != nil {
		return nil, err
	}
	server, err := optionalSection(obj, "server", Server{}, validateServer)
	if err != nil {
		return nil, err
	}
	project, err := optionalSection(obj, "project", Project{}, validateProject)
	if err != nil {
		return nil, err
	}
	host, err := optionalSection(obj, "host", Host{}, validateHost)
	if err != nil {
		return nil, err
	}
	git, err := optionalSection(obj, "git", DefaultGit(), validateGit)
	if err != nil {
		return nil, err
	}
	language, err := optionalSection(obj, "language", "en", func(v any) (string, error) {
		return validateChoice(v, Languages, "language")
	})
	if err != nil {
		return nil, err
	}
	agentLanguage, err := optionalSection(obj, "agent_language", DefaultAgentLanguage(language), validateAgentLanguage)
	if err != nil {
		return nil, err
	}
	cfg := &Config{
		SchemaVersion:          SchemaVersion,
		WelcomeComplete:        welcome,
		KanbanAgent:            kanbanAgent,
		KanbanAgents:           kanbanAgents,
		ChatAgent:              chatAgent,
		Launcher:               launcher,
		Reviewers:              reviewers,
		ReviewStages:           stages,
		ReviewMode:             reviewMode,
		CombinedReview:         combinedReview,
		Models:                 models,
		TUI:                    tui,
		Issue:                  issue,
		Server:                 server,
		Project:                project,
		Host:                   host,
		Git:                    git,
		Language:               language,
		AgentLanguage:          agentLanguage,
		Agents:                 hostSettings,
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
