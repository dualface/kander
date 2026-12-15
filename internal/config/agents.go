package config

import (
	"bytes"
	"encoding/json"
	"io"
	"maps"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/dualface/kander/v2/internal/process"
)

// AgentSchemaVersion is the current schema_version for standalone agent
// definition files (both embedded and global).
const AgentSchemaVersion = 2

// CodeModeAgent is the one agent whose entry agents.<name>.executor_code_mode
// applies to: the built-in claude.
const (
	CodeModeAgent       = "claude"
	executorCodeModeKey = "executor_code_mode"
)

// AgentLookup reads the definition of an agent by name. The zero value reads
// it from the global agent registry via LoadAgent.
type AgentLookup func(name string) (AgentDefinition, error)

// Agent reads the definition of name through l, or through LoadAgent when l
// is nil.
func (l AgentLookup) Agent(name string) (AgentDefinition, error) {
	if l == nil {
		return LoadAgent(name)
	}
	return l(name)
}

// AgentDefinition is the unified Schema v2 definition of an execution/review
// agent loaded from embedded agents/*.json or ~/.local/share/kander/agents/<name>.json.
type AgentDefinition struct {
	SchemaVersion   int                    `json:"schema_version"`
	Name            string                 `json:"name"`
	DisplayName     string                 `json:"display_name,omitempty"`
	Path            string                 `json:"path"`
	ProcessName     string                 `json:"process_name,omitempty"`
	Env             map[string]string      `json:"env,omitempty"`
	Args            AgentArgs              `json:"args"`
	Session         AgentSessionDefinition `json:"session"`
	PromptDelivery  *PromptDelivery        `json:"prompt_delivery,omitempty"`
	Review          *AgentReview           `json:"review,omitempty"`
	ExitCommand     string                 `json:"exit_command,omitempty"`
	RenameCommand   string                 `json:"rename_command,omitempty"`
	RenameDelivery  *RenameDelivery        `json:"rename_delivery,omitempty"`
	ProgramStatus   *ProgramStatus         `json:"program_status,omitempty"`
	SessionSettings map[string]any         `json:"session_settings,omitempty"`
	Models          *AgentModels           `json:"models,omitempty"`
	Rules           *AgentRules            `json:"rules,omitempty"`
	ConfigHome      *AgentConfigHome       `json:"config_home,omitempty"`
	// DefinitionDir is runtime-only (json:"-"): populated for global files as
	// the canonical absolute directory of the JSON file, empty for embedded.
	DefinitionDir string `json:"-"`
}

// AgentModels declares an agent's effort capability, default model/effort values,
// and predefined selector choices.
type AgentModels struct {
	SupportsEffort *bool              `json:"supports_effort,omitempty"`
	Defaults       AgentModelDefaults `json:"defaults,omitzero"`
	Choices        []ModelChoice      `json:"choices,omitempty"`
	EffortChoices  []string           `json:"effort_choices,omitempty"`
}

// ModelChoice is one predefined model of an agent definition. Efforts lists the
// reasoning efforts that model accepts; empty means the agent's general effort
// list applies.
type ModelChoice struct {
	ID      string   `json:"id"`
	Efforts []string `json:"efforts,omitempty"`
}

// AgentModelDefaults holds default model and effort strings for kanban and review.
type AgentModelDefaults struct {
	LargeModel   string `json:"large_model,omitempty"`
	SmallModel   string `json:"small_model,omitempty"`
	LargeEffort  string `json:"large_effort,omitempty"`
	SmallEffort  string `json:"small_effort,omitempty"`
	ReviewModel  string `json:"review_model,omitempty"`
	ReviewEffort string `json:"review_effort,omitempty"`
}

// AgentRules declares project-level rules file targets for an agent.
type AgentRules struct {
	Project         string `json:"project,omitempty"`
	ProjectFallback string `json:"project_fallback,omitempty"`
	Integration     string `json:"integration,omitempty"`
}

// AgentHostSettings holds the host-local switches permitted under
// config.json's agents.<name>. Protocol definitions live in standalone JSON
// files under ~/.local/share/kander/agents/<name>.json.
type AgentHostSettings struct {
	// ConfigDir relocates a built-in agent's global config directory for legacy
	// cleanup; only the scope config file's value takes effect.
	ConfigDir string `json:"config_dir,omitempty"`
	// ExecutorCodeMode turns Claude Code's Code Mode on for the executions of
	// the built-in claude agent that this host starts; see ExecutorCodeMode.
	ExecutorCodeMode bool `json:"executor_code_mode,omitzero"`
}

func (s AgentHostSettings) isZero() bool {
	return s.ConfigDir == "" && !s.ExecutorCodeMode
}

type AgentArgs struct {
	Start  []string `json:"start"`
	Resume []string `json:"resume,omitzero"`
	Review []string `json:"review,omitzero"`
}

// SessionAllocate declares the command and output parser used to allocate a
// session ID before launch when session.mode is "allocated".
type SessionAllocate struct {
	Command   []string            `json:"command"`
	Output    *process.OutputSpec `json:"output,omitempty"`
	TimeoutMS int                 `json:"timeout_ms,omitzero"`
}

const (
	sessionAllocateDefaultTimeoutMS = 10000
	sessionAllocateMinTimeoutMS     = 1000
	sessionAllocateMaxTimeoutMS     = 120000
)

// Timeout returns the command budget for session allocation.
func (a *SessionAllocate) Timeout() time.Duration {
	if a == nil || a.TimeoutMS <= 0 {
		return time.Duration(sessionAllocateDefaultTimeoutMS) * time.Millisecond
	}
	return time.Duration(a.TimeoutMS) * time.Millisecond
}

// AgentSessionDefinition declares how an agent manages session identities.
type AgentSessionDefinition struct {
	Mode      string            `json:"mode"`
	Allocate  *SessionAllocate  `json:"allocate,omitempty"`
	Discovery *SessionDiscovery `json:"discovery,omitempty"`
	File      *SessionFile      `json:"file,omitempty"`
}

// SessionFile declares the format of the on-disk session file an agent
// writes, letting a reported path-kind session identity resolve to the real
// session id inside it.
type SessionFile struct {
	Format    string `json:"format"`
	IDField   string `json:"id_field"`
	TypeField string `json:"type_field,omitempty"`
	TypeValue string `json:"type_value,omitempty"`
	MaxBytes  int    `json:"max_bytes,omitzero"`
}

const (
	// DefaultSessionFileMaxBytes bounds a session header read when the
	// declaration omits max_bytes.
	DefaultSessionFileMaxBytes = 8 * 1024
	// MaxSessionFileMaxBytes caps the declared bound of a session header read.
	MaxSessionFileMaxBytes = 1024 * 1024
)

// SessionFileFormats are the file layouts a session.file declaration may
// name; "jsonl_header" reads the first JSON line as the session header.
var SessionFileFormats = []string{"jsonl_header"}

// ProgramStatus is an agent's OSC 7501 (Program Status Protocol) declaration:
// whether the agent reports its status to the terminal, and the status.app
// value it reports. A terminal that identifies agents by these reports (the
// herdr-core launcher) runs only agents that declare Reports.
type ProgramStatus struct {
	Reports bool   `json:"reports"`
	App     string `json:"app,omitempty"`
}

// RenameDelivery describes the screens around an interactive client's rename
// command. It is separate from baseline prompt delivery so that disabling
// rename restores the original launch policy without changing any arguments.
type RenameDelivery struct {
	// Ready is still validated so older definitions keep loading, but no
	// launch reads it: readiness for a rename comes from the agent state the
	// terminal reports, never from composer text.
	Ready     *PromptReady    `json:"ready,omitempty"`
	Blocked   []PromptBlocked `json:"blocked,omitempty"`
	Complete  string          `json:"complete,omitempty"`
	AfterArgv bool            `json:"after_argv,omitzero"`
}

var agentNamePattern = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,63}$`)

func ValidAgentName(name string) bool { return agentNamePattern.MatchString(name) }

func argsContainPlaceholder(args []string, placeholder string) bool {
	return slices.ContainsFunc(args, func(arg string) bool {
		return strings.Contains(arg, placeholder)
	})
}

// TemplateUsesPrompt reports whether any element in template references {prompt}.
func TemplateUsesPrompt(template []string) bool {
	return argsContainPlaceholder(template, "{prompt}")
}

// TemplateUsesPromptFile reports whether any element in template references {prompt_file}.
func TemplateUsesPromptFile(template []string) bool {
	return argsContainPlaceholder(template, "{prompt_file}")
}

func (d AgentDefinition) effectiveSupportsEffort() bool {
	if d.Models != nil && d.Models.SupportsEffort != nil {
		return *d.Models.SupportsEffort
	}
	return argsContainPlaceholder(d.Args.Start, "{effort}")
}

func normalizeAgentDefaults(d AgentDefinition) AgentDefinition {
	if d.ProcessName == "" && d.Path != "" {
		d.ProcessName = filepath.Base(d.Path)
	}
	if d.PromptDelivery == nil {
		d.PromptDelivery = &PromptDelivery{Mode: "argv"}
	} else if d.PromptDelivery.Mode == "" {
		d.PromptDelivery.Mode = "argv"
	}
	return d
}

// AgentFor returns a detached definition for name from the active registry
// with runtime defaults resolved. When name is not in the registry, it returns
// a fallback skeleton carrying Name, Path, and ProcessName equal to name.
func AgentFor(name string) AgentDefinition {
	if def, ok := LookupAgent(name); ok {
		return normalizeAgentDefaults(def)
	}
	return AgentDefinition{
		Name:           name,
		Path:           name,
		ProcessName:    name,
		PromptDelivery: &PromptDelivery{Mode: "argv"},
		Session:        AgentSessionDefinition{Mode: "generated"},
	}
}

func AgentPath(name string) string        { return AgentFor(name).Path }
func AgentProcessName(name string) string { return AgentFor(name).ProcessName }

// LoadAgent resolves the active definition of name from the agent registry.
func LoadAgent(name string) (AgentDefinition, error) {
	if def, ok := LookupAgent(name); ok {
		return normalizeAgentDefaults(def), nil
	}
	return AgentDefinition{}, UnavailableAgentError(name)
}

func clonePtr[T any](src *T) *T {
	if src == nil {
		return nil
	}
	cp := *src
	return &cp
}

func clonePtrWith[T any](src *T, fix func(*T)) *T {
	if src == nil {
		return nil
	}
	cp := *src
	fix(&cp)
	return &cp
}

func cloneAgent(d AgentDefinition) AgentDefinition {
	d.Env = maps.Clone(d.Env)
	d.Args = AgentArgs{
		Start:  slices.Clone(d.Args.Start),
		Resume: slices.Clone(d.Args.Resume),
		Review: slices.Clone(d.Args.Review),
	}
	d.Review = clonePtrWith(d.Review, func(r *AgentReview) {
		r.Env = maps.Clone(r.Env)
		r.PromptFiles = slices.Clone(r.PromptFiles)
		r.Output = cloneOutputSpec(r.Output)
	})
	d.Session = cloneSessionValue(d.Session)
	d.PromptDelivery = clonePtrWith(d.PromptDelivery, func(p *PromptDelivery) {
		p.Ready = clonePtr(p.Ready)
		p.Blocked = slices.Clone(p.Blocked)
	})
	d.RenameDelivery = clonePtrWith(d.RenameDelivery, func(r *RenameDelivery) {
		r.Ready = clonePtr(r.Ready)
		r.Blocked = slices.Clone(r.Blocked)
	})
	d.ProgramStatus = clonePtr(d.ProgramStatus)
	d.SessionSettings = cloneSessionSettings(d.SessionSettings)
	d.Models = clonePtrWith(d.Models, func(m *AgentModels) {
		m.SupportsEffort = clonePtr(m.SupportsEffort)
		if m.Choices != nil {
			choices := make([]ModelChoice, len(m.Choices))
			for i, c := range m.Choices {
				choices[i] = ModelChoice{ID: c.ID, Efforts: slices.Clone(c.Efforts)}
			}
			m.Choices = choices
		}
		m.EffortChoices = slices.Clone(m.EffortChoices)
	})
	d.Rules = clonePtr(d.Rules)
	d.ConfigHome = clonePtrWith(d.ConfigHome, func(c *AgentConfigHome) {
		c.Env = slices.Clone(c.Env)
	})
	return d
}

func CloneAgentHostSettings(src map[string]AgentHostSettings) map[string]AgentHostSettings {
	return maps.Clone(src)
}

func cloneSessionValue(src AgentSessionDefinition) AgentSessionDefinition {
	out := src
	out.Allocate = cloneSessionAllocate(src.Allocate)
	out.Discovery = clonePtrWith(src.Discovery, func(d *SessionDiscovery) {
		d.Command = slices.Clone(d.Command)
		d.Match = slices.Clone(d.Match)
	})
	out.File = clonePtr(src.File)
	return out
}

func cloneSessionAllocate(src *SessionAllocate) *SessionAllocate {
	return clonePtrWith(src, func(a *SessionAllocate) {
		a.Command = slices.Clone(a.Command)
		a.Output = cloneOutputSpec(a.Output)
	})
}

func cloneOutputSpec(src *process.OutputSpec) *process.OutputSpec {
	return clonePtrWith(src, func(o *process.OutputSpec) {
		o.Select = slices.Clone(o.Select)
		o.Success = slices.Clone(o.Success)
		o.Join = clonePtr(o.Join)
	})
}

func agentDefinitionError(name, detail string) error {
	return configErrorf("config.agent_definition_invalid", name, detail)
}

func validAgentText(s string) bool {
	return strings.TrimSpace(s) != "" && strings.IndexFunc(s, unicode.IsControl) < 0
}

func validExitCommandText(s string) bool {
	return strings.IndexFunc(s, unicode.IsControl) < 0
}

// hasUnknownPlaceholder reports whether s contains any '{' or '}' outside the
// allowed placeholder tokens.
func hasUnknownPlaceholder(s string, allowed ...string) bool {
	pairs := make([]string, 0, len(allowed)*2)
	for _, p := range allowed {
		pairs = append(pairs, p, "")
	}
	return strings.ContainsAny(strings.NewReplacer(pairs...).Replace(s), "{}")
}

var (
	agentArgPlaceholders     = []string{"{session=}", "{session_settings}", "{prompt_file}", "{prompt}", "{model}", "{effort}", "{session}", "{cwd}", "{task_id}", "{def_dir}"}
	allocateArgPlaceholders  = []string{"{cwd}", "{task_id}", "{model}", "{effort}", "{agent}", "{def_dir}"}
	agentEnvPlaceholders     = []string{"{session=}", "{session_settings}", "{model}", "{effort}", "{session}", "{cwd}", "{task_id}", "{def_dir}", "{path}"}
	discoveryArgPlaceholders = []string{"{cwd}", "{task_id}", "{agent}", "{phase}", "{launch_start}", "{prompt_file}", "{def_dir}"}
)

// validateHelperCommand validates command[0] (allowing {path} and {def_dir}/...)
// and command[1:] placeholders for session.allocate and session.discovery.
func validateHelperCommand(cmd []string, defDir string, allowedPlaceholders []string) bool {
	if len(cmd) == 0 || !validateAgentProgramForDef(cmd[0], defDir, true) {
		return false
	}
	for _, arg := range cmd[1:] {
		if !validAgentText(arg) || hasUnknownPlaceholder(arg, allowedPlaceholders...) {
			return false
		}
		if defDir == "" && strings.Contains(arg, defDirPlaceholder) {
			return false
		}
	}
	return true
}

// parseAgentDefinitionFile decodes and strictly validates one Schema v2 agent
// definition file (embedded, with no DefinitionDir).
func parseAgentDefinitionFile(filePath, expectedName string, data []byte) (AgentDefinition, error) {
	return parseAgentDefinitionFileWithDir(filePath, expectedName, "", data)
}

// parseAgentDefinitionFileWithDir decodes and strictly validates one Schema v2
// agent definition file. defDir is non-empty for global files and empty for
// embedded definitions.
func parseAgentDefinitionFileWithDir(filePath, expectedName, defDir string, data []byte) (AgentDefinition, error) {
	var def AgentDefinition
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	dec.UseNumber()
	if err := dec.Decode(&def); err != nil {
		return AgentDefinition{}, embedAgentError(filePath, err.Error())
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return AgentDefinition{}, embedAgentError(filePath, "trailing JSON")
	}
	if defDir != "" {
		def.DefinitionDir = filepath.Clean(defDir)
	}
	if def.SchemaVersion != AgentSchemaVersion {
		return AgentDefinition{}, embedAgentError(filePath, "schema_version")
	}
	if !ValidAgentName(def.Name) || (expectedName != "" && def.Name != expectedName) {
		return AgentDefinition{}, embedAgentError(filePath, "name")
	}
	if !validateAgentProgramForDef(def.Path, def.DefinitionDir, false) {
		return AgentDefinition{}, embedAgentError(filePath, "path")
	}
	if def.ProcessName != "" && !validAgentText(def.ProcessName) {
		return AgentDefinition{}, embedAgentError(filePath, "process_name")
	}
	if def.DisplayName != "" && !validAgentText(def.DisplayName) {
		return AgentDefinition{}, embedAgentError(filePath, "display_name")
	}
	if err := validateAgentEnv(filePath, def.DefinitionDir, def.Env); err != nil {
		return AgentDefinition{}, err
	}
	if def.Args.Start == nil {
		return AgentDefinition{}, embedAgentError(filePath, "args.start")
	}
	for _, args := range [][]string{def.Args.Start, def.Args.Resume} {
		for _, arg := range args {
			if !validAgentText(arg) || hasUnknownPlaceholder(arg, agentArgPlaceholders...) {
				return AgentDefinition{}, embedAgentError(filePath, "args")
			}
			if def.DefinitionDir == "" && strings.Contains(arg, defDirPlaceholder) {
				return AgentDefinition{}, embedAgentError(filePath, "args")
			}
		}
	}
	if def.SessionSettings != nil && !validateSessionSettingsValue(def.SessionSettings) {
		return AgentDefinition{}, embedAgentError(filePath, "session_settings")
	}
	if argsUseSessionSettings(&def.Args) && def.SessionSettings == nil {
		return AgentDefinition{}, embedAgentError(filePath, "session_settings")
	}
	if !validDeclaredSessionMode(def.Session.Mode) {
		return AgentDefinition{}, embedAgentError(filePath, "session.mode: "+def.Session.Mode)
	}
	if def.Session.Mode != "none" && def.Args.Resume == nil {
		return AgentDefinition{}, embedAgentError(filePath, "args.resume")
	}
	if err := validateSessionAllocate(filePath, def.DefinitionDir, &def.Session); err != nil {
		return AgentDefinition{}, err
	}
	if err := validateSessionDiscovery(filePath, def.DefinitionDir, &def.Session); err != nil {
		return AgentDefinition{}, err
	}
	if err := validateSessionFile(filePath, &def.Session); err != nil {
		return AgentDefinition{}, err
	}
	if !validExitCommandText(def.ExitCommand) {
		return AgentDefinition{}, embedAgentError(filePath, "exit_command")
	}
	if !validRenameCommand(def.RenameCommand) {
		return AgentDefinition{}, embedAgentError(filePath, "rename_command")
	}
	if err := validateRenameDelivery(filePath, def.RenameDelivery); err != nil {
		return AgentDefinition{}, err
	}
	if err := validatePromptDelivery(filePath, def.PromptDelivery); err != nil {
		return AgentDefinition{}, err
	}
	if def.PromptDelivery != nil && def.PromptDelivery.Mode == "pane" {
		if TemplateUsesPrompt(def.Args.Start) || TemplateUsesPromptFile(def.Args.Start) ||
			TemplateUsesPrompt(def.Args.Resume) || TemplateUsesPromptFile(def.Args.Resume) {
			return AgentDefinition{}, agentDefinitionError(filePath, Text("config.agent_prompt_delivery", "args"))
		}
	}
	if !validProgramStatus(def.ProgramStatus) {
		return AgentDefinition{}, embedAgentError(filePath, "program_status")
	}
	if err := validateReviewDefinition(filePath, def); err != nil {
		return AgentDefinition{}, err
	}
	if err := validateAgentModels(filePath, def); err != nil {
		return AgentDefinition{}, err
	}
	if err := validateAgentRules(filePath, def.Rules); err != nil {
		return AgentDefinition{}, err
	}
	if err := validateConfigHome(filePath, def.ConfigHome); err != nil {
		return AgentDefinition{}, err
	}
	return def, nil
}

func validateAgentModels(filePath string, def AgentDefinition) error {
	if def.Models == nil {
		return nil
	}
	m := def.Models
	d := m.Defaults
	if strings.ContainsAny(d.LargeModel+d.SmallModel+d.LargeEffort+d.SmallEffort+d.ReviewModel+d.ReviewEffort, "\n\r\x00") {
		return embedAgentError(filePath, "models.defaults")
	}
	supportsEffort := def.effectiveSupportsEffort()
	if !supportsEffort && (d.LargeEffort != "" || d.SmallEffort != "" || d.ReviewEffort != "") {
		return embedAgentError(filePath, "models.defaults")
	}
	return validateChoices(filePath, m, supportsEffort)
}

func validateChoices(fileName string, models *AgentModels, supportsEffort bool) error {
	seenModels := map[string]bool{}
	for _, choice := range models.Choices {
		if !validChoiceText(choice.ID) || seenModels[choice.ID] {
			return embedAgentError(fileName, "models.choices.id")
		}
		seenModels[choice.ID] = true
		if (len(choice.Efforts) > 0 && !supportsEffort) || !validChoiceList(choice.Efforts) {
			return embedAgentError(fileName, "models.choices.efforts")
		}
	}
	if (len(models.EffortChoices) > 0 && !supportsEffort) || !validChoiceList(models.EffortChoices) {
		return embedAgentError(fileName, "models.effort_choices")
	}
	return nil
}

func validChoiceText(s string) bool {
	return validAgentText(s) && strings.TrimSpace(s) == s
}

func validChoiceList(values []string) bool {
	seen := map[string]bool{}
	for _, value := range values {
		if !validChoiceText(value) || seen[value] {
			return false
		}
		seen[value] = true
	}
	return true
}

// ModelChoices returns the predefined models of the active agent definition
// named name, in definition order.
func ModelChoices(name string) []ModelChoice {
	def, ok := LookupAgent(name)
	if !ok || def.Models == nil {
		return nil
	}
	out := make([]ModelChoice, 0, len(def.Models.Choices))
	for _, choice := range def.Models.Choices {
		out = append(out, ModelChoice{ID: choice.ID, Efforts: slices.Clone(choice.Efforts)})
	}
	return out
}

// EffortChoices returns the predefined reasoning efforts of the active agent
// named name for model: the model's own list when the definition lists the
// model with efforts, otherwise the agent's general effort list.
func EffortChoices(name, model string) []string {
	def, ok := LookupAgent(name)
	if !ok || def.Models == nil {
		return nil
	}
	for _, choice := range def.Models.Choices {
		if choice.ID == model && len(choice.Efforts) > 0 {
			return slices.Clone(choice.Efforts)
		}
	}
	return slices.Clone(def.Models.EffortChoices)
}

func validateAgentRules(filePath string, rules *AgentRules) error {
	if rules == nil {
		return nil
	}
	if rules.Project != "" && !cleanRelativeSlashPath(rules.Project) {
		return embedAgentError(filePath, "rules.project")
	}
	if rules.ProjectFallback != "" {
		if !cleanRelativeSlashPath(rules.ProjectFallback) || rules.Project == "" || rules.ProjectFallback == rules.Project {
			return embedAgentError(filePath, "rules.project_fallback")
		}
	}
	if rules.Integration != "" && !contains(RulesIntegrations(), rules.Integration) {
		return embedAgentError(filePath, "rules.integration")
	}
	return nil
}

func validateSessionAllocate(name, defDir string, s *AgentSessionDefinition) error {
	if s == nil {
		return nil
	}
	if s.Mode != "allocated" {
		if s.Allocate != nil {
			return agentDefinitionError(name, Text("config.agent_allocate_only"))
		}
		return nil
	}
	invalid := func() error { return agentDefinitionError(name, Text("config.agent_allocate")) }
	alloc := s.Allocate
	if alloc == nil || !validateHelperCommand(alloc.Command, defDir, allocateArgPlaceholders) {
		return invalid()
	}
	if alloc.TimeoutMS != 0 && (alloc.TimeoutMS < sessionAllocateMinTimeoutMS || alloc.TimeoutMS > sessionAllocateMaxTimeoutMS) {
		return invalid()
	}
	if alloc.Output != nil && process.ValidateAllocateOutput(*alloc.Output) != nil {
		return invalid()
	}
	return nil
}

// validProgramStatus requires an app exactly when the agent reports.
func validProgramStatus(status *ProgramStatus) bool {
	if status == nil {
		return true
	}
	if status.Reports {
		return validAgentText(status.App)
	}
	return status.App == ""
}

// ProgramStatusApp returns the status.app an agent declares it reports, or
// false when the agent has no declaration or declares that it does not report.
func ProgramStatusApp(definition AgentDefinition) (string, bool) {
	if definition.ProgramStatus == nil || !definition.ProgramStatus.Reports {
		return "", false
	}
	return definition.ProgramStatus.App, true
}

func validRenameCommand(value string) bool {
	return value == "" || (strings.Contains(value, "{name}") &&
		!strings.ContainsFunc(value, func(r rune) bool {
			return unicode.Is(unicode.Cc, r) || unicode.Is(unicode.Cf, r) ||
				unicode.Is(unicode.Zl, r) || unicode.Is(unicode.Zp, r)
		}))
}

func validateRenameDelivery(name string, delivery *RenameDelivery) error {
	if delivery == nil {
		return nil
	}
	field := invalidDeliveryReadiness(delivery.Ready, delivery.Blocked)
	if field == "" && delivery.Complete != "" &&
		(!validAgentText(delivery.Complete) || compileDeliveryPattern(strings.ReplaceAll(delivery.Complete, "{name}", "example")) != nil) {
		field = "complete"
	}
	if field != "" {
		return agentDefinitionError(name, Text("config.agent_rename_delivery", field))
	}
	return nil
}

// ExecutorCodeMode reports agents.claude.executor_code_mode: whether the claude
// executions this host starts run with Claude Code's Code Mode. A missing key
// is false. The value is a host setting: Load drops it from the project
// overlay before the merge (see dropOverlayScopeOnlyFields), so only the scope
// config file decides it.
func ExecutorCodeMode(cfg *Config) bool {
	return cfg != nil && cfg.Agents[CodeModeAgent].ExecutorCodeMode
}

// SetExecutorCodeMode writes agents.claude.executor_code_mode and nothing else
// of the agents section: the rest of the claude entry stays as it is, a
// configuration without that entry gets one that holds only this key, and an
// entry left empty by turning the switch off goes.
func SetExecutorCodeMode(cfg *Config, on bool) {
	if cfg.Agents == nil {
		cfg.Agents = map[string]AgentHostSettings{}
	}
	entry := cfg.Agents[CodeModeAgent]
	entry.ExecutorCodeMode = on
	if entry.isZero() {
		delete(cfg.Agents, CodeModeAgent)
		return
	}
	cfg.Agents[CodeModeAgent] = entry
}

// agentHostEntries validates the agents section of config.json, which only
// accepts AgentHostSettings (config_dir and executor_code_mode). Retired inline
// agent definition keys are reported as IgnoredLegacyAgentField and other unknown
// keys as IgnoredField by scanIgnored; well-formed config_dir or executor_code_mode
// placed on an inapplicable agent are cleared here and reported as IgnoredMisplacedField.
func agentHostEntries(raw any) (map[string]AgentHostSettings, error) {
	obj, ok := asObject(raw)
	if !ok {
		return nil, agentDefinitionError("agents", Text("config.agent_object"))
	}
	out := map[string]AgentHostSettings{}
	for _, name := range slices.Sorted(maps.Keys(obj)) {
		if !ValidAgentName(name) {
			return nil, agentDefinitionError(name, Text("config.agent_name"))
		}
		fields, ok := asObject(obj[name])
		if !ok {
			return nil, agentDefinitionError(name, Text("config.agent_object"))
		}
		var settings AgentHostSettings
		if v, exists := fields[executorCodeModeKey]; exists {
			b, ok := v.(bool)
			if !ok {
				return nil, agentDefinitionError(name, Text("config.agent_executor_code_mode"))
			}
			if name == CodeModeAgent {
				settings.ExecutorCodeMode = b
			}
		}
		if v, exists := fields["config_dir"]; exists {
			s, ok := v.(string)
			if !ok || !validConfigDirValue(s) {
				return nil, agentDefinitionError(name, Text("config.agent_config_dir"))
			}
			if isBuiltinAgent(name) && !isBuiltinFixedConfigHome(name) {
				settings.ConfigDir = s
			}
		}
		if !settings.isZero() {
			out[name] = settings
		}
	}
	return out, nil
}

// AgentArgValues holds the placeholder values for args.start and args.resume.
type AgentArgValues struct {
	Model           string
	Effort          string
	Session         string
	SessionSettings string
	CWD             string
	TaskID          string
	DefDir          string
	Prompt          string
	PromptFile      string
}

type templatePair struct {
	key       string
	value     string
	keepEmpty bool
}

// expandArgvTemplate replaces placeholders within individual argv elements in a
// single non-recursive pass. An element referencing an empty placeholder (other
// than a keepEmpty pair such as {session=}) is omitted along with its
// immediately preceding literal flag.
func expandArgvTemplate(template []string, pairs []templatePair) []string {
	if len(template) == 0 {
		return nil
	}
	replPairs := make([]string, 0, len(pairs)*2)
	for _, p := range pairs {
		replPairs = append(replPairs, p.key, p.value)
	}
	replacer := strings.NewReplacer(replPairs...)
	var out []string
	for i, arg := range template {
		omit := false
		keepEmptySession := strings.Contains(arg, "{session=}")
		for _, p := range pairs {
			if p.keepEmpty || p.value != "" {
				continue
			}
			if strings.Contains(arg, p.key) {
				if p.key == "{session}" && keepEmptySession {
					continue
				}
				omit = true
				break
			}
		}
		if omit {
			if i > 0 && strings.HasPrefix(template[i-1], "-") && !strings.ContainsAny(template[i-1], "{}=") && len(out) > 0 && out[len(out)-1] == template[i-1] {
				out = out[:len(out)-1]
			}
			continue
		}
		out = append(out, replacer.Replace(arg))
	}
	return out
}

// ExpandAgentArgs replaces text within individual argv elements in a single
// non-recursive pass, never shell text. An empty placeholder (other than
// {session=}) removes its element and its immediately preceding literal flag.
// {session=} always substitutes, including an empty value, so a session flag
// can stay present when the id is not yet known.
func ExpandAgentArgs(template []string, values AgentArgValues) []string {
	return expandArgvTemplate(template, []templatePair{
		{key: "{session=}", value: values.Session, keepEmpty: true},
		{key: "{session_settings}", value: values.SessionSettings},
		{key: "{prompt_file}", value: values.PromptFile},
		{key: "{prompt}", value: values.Prompt},
		{key: "{model}", value: values.Model},
		{key: "{effort}", value: values.Effort},
		{key: "{session}", value: values.Session},
		{key: "{cwd}", value: values.CWD},
		{key: "{task_id}", value: values.TaskID},
		{key: "{def_dir}", value: values.DefDir},
	})
}

func RewriteKeepSession(template []string, dropEmpty bool) []string {
	if !dropEmpty {
		return template
	}
	out := slices.Clone(template)
	for i, arg := range out {
		out[i] = strings.ReplaceAll(arg, "{session=}", "{session}")
	}
	return out
}

// AgentWarnings makes intentional loss of resume/direct-notify support visible.
func AgentWarnings() []string {
	var out []string
	for _, name := range AgentNames() {
		if AgentFor(name).Session.Mode == "none" {
			out = append(out, Text("config.agent_no_resume", name))
		}
	}
	return out
}
