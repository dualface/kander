package config

import (
	"bytes"
	"encoding/json"
	"io"
	"maps"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/dualface/kander/v2/internal/process"
)

// AgentSchemaVersion is the current schema_version for standalone agent
// definition files (both embedded and global).
const AgentSchemaVersion = 2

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

func cloneAgent(d AgentDefinition) AgentDefinition {
	d.Env = maps.Clone(d.Env)
	d.Args = AgentArgs{
		Start:  slices.Clone(d.Args.Start),
		Resume: slices.Clone(d.Args.Resume),
		Review: slices.Clone(d.Args.Review),
	}
	d.Review = cloneReview(d.Review)
	d.Session = cloneSessionValue(d.Session)
	d.PromptDelivery = clonePromptDelivery(d.PromptDelivery)
	d.RenameDelivery = cloneRenameDelivery(d.RenameDelivery)
	d.ProgramStatus = cloneProgramStatus(d.ProgramStatus)
	d.SessionSettings = cloneSessionSettings(d.SessionSettings)
	d.Models = cloneAgentModels(d.Models)
	d.Rules = cloneAgentRules(d.Rules)
	d.ConfigHome = cloneAgentConfigHome(d.ConfigHome)
	return d
}

func cloneAgentModels(src *AgentModels) *AgentModels {
	if src == nil {
		return nil
	}
	out := *src
	if src.SupportsEffort != nil {
		v := *src.SupportsEffort
		out.SupportsEffort = &v
	}
	if src.Choices != nil {
		out.Choices = make([]ModelChoice, len(src.Choices))
		for i, c := range src.Choices {
			out.Choices[i] = ModelChoice{ID: c.ID, Efforts: slices.Clone(c.Efforts)}
		}
	}
	out.EffortChoices = slices.Clone(src.EffortChoices)
	return &out
}

func cloneAgentRules(src *AgentRules) *AgentRules {
	if src == nil {
		return nil
	}
	out := *src
	return &out
}

func cloneAgentConfigHome(src *AgentConfigHome) *AgentConfigHome {
	if src == nil {
		return nil
	}
	out := *src
	out.Env = slices.Clone(src.Env)
	return &out
}

func CloneAgentHostSettings(src map[string]AgentHostSettings) map[string]AgentHostSettings {
	return maps.Clone(src)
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

func cloneSessionValue(src AgentSessionDefinition) AgentSessionDefinition {
	out := src
	out.Allocate = cloneSessionAllocate(src.Allocate)
	out.Discovery = cloneDiscovery(src.Discovery)
	if src.File != nil {
		file := *src.File
		out.File = &file
	}
	return out
}

func cloneSessionAllocate(src *SessionAllocate) *SessionAllocate {
	if src == nil {
		return nil
	}
	out := *src
	out.Command = slices.Clone(src.Command)
	out.Output = cloneOutputSpec(src.Output)
	return &out
}

func cloneOutputSpec(src *process.OutputSpec) *process.OutputSpec {
	if src == nil {
		return nil
	}
	cp := *src
	if src.Select != nil {
		cp.Select = slices.Clone(src.Select)
	}
	if src.Success != nil {
		cp.Success = slices.Clone(src.Success)
	}
	if src.Join != nil {
		join := *src.Join
		cp.Join = &join
	}
	return &cp
}

// validateAgentProgram checks only the form of a program value. It never
// probes the file system: a program that does not resolve leaves the
// configuration valid and is reported by the step that runs it.
func validateAgentProgram(path string) bool {
	if !validAgentText(path) {
		return false
	}
	return !strings.ContainsAny(path, `/\`) || filepath.IsAbs(path)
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
			if !validAgentText(arg) || invalidPlaceholder(arg) {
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
	if !supportsEffort {
		if d.LargeEffort != "" || d.SmallEffort != "" || d.ReviewEffort != "" {
			return embedAgentError(filePath, "models.defaults")
		}
	}
	return validateChoices(filePath, m, supportsEffort)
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

func invalidAllocateArgPlaceholder(arg string) bool {
	rest := strings.NewReplacer(
		"{cwd}", "",
		"{task_id}", "",
		"{model}", "",
		"{effort}", "",
		"{agent}", "",
		"{def_dir}", "",
	).Replace(arg)
	return strings.ContainsAny(rest, "{}")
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
	alloc := s.Allocate
	if alloc == nil || len(alloc.Command) == 0 {
		return agentDefinitionError(name, Text("config.agent_allocate"))
	}
	if !validateAgentProgramForDef(alloc.Command[0], defDir, true) {
		return agentDefinitionError(name, Text("config.agent_allocate"))
	}
	for _, arg := range alloc.Command[1:] {
		if !validAgentText(arg) || invalidAllocateArgPlaceholder(arg) {
			return agentDefinitionError(name, Text("config.agent_allocate"))
		}
		if defDir == "" && strings.Contains(arg, defDirPlaceholder) {
			return agentDefinitionError(name, Text("config.agent_allocate"))
		}
	}
	if alloc.TimeoutMS != 0 && (alloc.TimeoutMS < sessionAllocateMinTimeoutMS || alloc.TimeoutMS > sessionAllocateMaxTimeoutMS) {
		return agentDefinitionError(name, Text("config.agent_allocate"))
	}
	if alloc.Output != nil {
		if err := process.ValidateAllocateOutput(*alloc.Output); err != nil {
			return agentDefinitionError(name, Text("config.agent_allocate"))
		}
	}
	return nil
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
	names := make([]string, 0, len(obj))
	for name := range obj {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if !ValidAgentName(name) {
			return nil, agentDefinitionError(name, Text("config.agent_name"))
		}
		fields, ok := asObject(obj[name])
		if !ok {
			return nil, agentDefinitionError(name, Text("config.agent_object"))
		}
		if err := validateExecutorCodeMode(name, fields); err != nil {
			return nil, err
		}
		if v, exists := fields["config_dir"]; exists {
			s, ok := v.(string)
			if !ok || !validConfigDirValue(s) {
				return nil, agentDefinitionError(name, Text("config.agent_config_dir"))
			}
		}
		data, _ := json.Marshal(pruneToStruct(fields, reflect.TypeFor[AgentHostSettings]()))
		var settings AgentHostSettings
		dec := json.NewDecoder(bytes.NewReader(data))
		dec.UseNumber()
		if err := dec.Decode(&settings); err != nil {
			return nil, agentDefinitionError(name, err.Error())
		}
		if name != CodeModeAgent {
			settings.ExecutorCodeMode = false
		}
		if settings.ConfigDir != "" && (!isBuiltinAgent(name) || isBuiltinFixedConfigHome(name)) {
			settings.ConfigDir = ""
		}
		if !settings.isZero() {
			out[name] = settings
		}
	}
	return out, nil
}

func invalidPlaceholder(arg string) bool {
	rest := strings.NewReplacer(
		"{session=}", "",
		"{session_settings}", "",
		"{prompt_file}", "",
		"{prompt}", "",
		"{model}", "",
		"{effort}", "",
		"{session}", "",
		"{cwd}", "",
		"{task_id}", "",
		"{def_dir}", "",
	).Replace(arg)
	return strings.ContainsAny(rest, "{}")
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

// ExpandAgentArgs replaces text within individual argv elements in a single
// non-recursive pass, never shell text. An empty placeholder (other than
// {session=}) removes its element and its immediately preceding literal flag.
// {session=} always substitutes, including an empty value, so a session flag
// can stay present when the id is not yet known.
func ExpandAgentArgs(template []string, values AgentArgValues) []string {
	checks := []struct {
		key   string
		value string
	}{
		{"{model}", values.Model},
		{"{effort}", values.Effort},
		{"{session}", values.Session},
		{"{session_settings}", values.SessionSettings},
		{"{cwd}", values.CWD},
		{"{task_id}", values.TaskID},
		{"{def_dir}", values.DefDir},
		{"{prompt}", values.Prompt},
		{"{prompt_file}", values.PromptFile},
	}
	replacer := strings.NewReplacer(
		"{session=}", values.Session,
		"{session_settings}", values.SessionSettings,
		"{prompt_file}", values.PromptFile,
		"{prompt}", values.Prompt,
		"{model}", values.Model,
		"{effort}", values.Effort,
		"{session}", values.Session,
		"{cwd}", values.CWD,
		"{task_id}", values.TaskID,
		"{def_dir}", values.DefDir,
	)
	var out []string
	for i, arg := range template {
		omit := false
		keepEmptySession := strings.Contains(arg, "{session=}")
		for _, c := range checks {
			if c.value == "" && strings.Contains(arg, c.key) {
				if c.key == "{session}" && keepEmptySession {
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
