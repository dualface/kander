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

const AgentSchemaVersion = 2

const (
	CodeModeAgent       = "claude"
	executorCodeModeKey = "executor_code_mode"
)

type AgentLookup func(name string) (AgentDefinition, error)

func (l AgentLookup) Agent(name string) (AgentDefinition, error) {
	if l == nil {
		return LoadAgent(name)
	}
	return l(name)
}

type AgentDefinition struct {
	SchemaVersion      int                    `json:"schema_version"`
	Name               string                 `json:"name"`
	DisplayName        string                 `json:"display_name,omitempty"`
	Path               string                 `json:"path"`
	ProcessName        string                 `json:"process_name,omitempty"`
	ProcessNamePattern string                 `json:"process_name_pattern,omitempty"`
	Env                map[string]string      `json:"env,omitempty"`
	Args               AgentArgs              `json:"args"`
	Session            AgentSessionDefinition `json:"session"`
	PromptDelivery     *PromptDelivery        `json:"prompt_delivery,omitempty"`
	Review             *AgentReview           `json:"review,omitempty"`
	ExitCommand        string                 `json:"exit_command,omitempty"`
	RenameCommand      string                 `json:"rename_command,omitempty"`
	RenameDelivery     *RenameDelivery        `json:"rename_delivery,omitempty"`
	ProgramStatus      *ProgramStatus         `json:"program_status,omitempty"`
	SessionSettings    map[string]any         `json:"session_settings,omitempty"`
	Models             *AgentModels           `json:"models,omitempty"`
	Rules              *AgentRules            `json:"rules,omitempty"`
	ConfigHome         *AgentConfigHome       `json:"config_home,omitempty"`

	DefinitionDir string `json:"-"`

	processNameRe *regexp.Regexp
}

func compileProcessNamePattern(pattern string) (*regexp.Regexp, error) {
	if _, err := regexp.Compile(pattern); err != nil {
		return nil, err
	}
	return regexp.Compile(`\A(?:` + pattern + `)\z`)
}

func (d AgentDefinition) MatchesProcessName(actual string) bool {
	if actual == "" {
		return false
	}
	if d.ProcessName != "" && actual == d.ProcessName {
		return true
	}
	if d.processNameRe != nil {
		return d.processNameRe.MatchString(actual)
	}
	if d.ProcessNamePattern == "" {
		return false
	}
	re, err := compileProcessNamePattern(d.ProcessNamePattern)
	return err == nil && re.MatchString(actual)
}

type AgentModels struct {
	SupportsEffort *bool              `json:"supports_effort,omitempty"`
	Defaults       AgentModelDefaults `json:"defaults,omitzero"`
	Choices        []ModelChoice      `json:"choices,omitempty"`
	EffortChoices  []string           `json:"effort_choices,omitempty"`
}

type ModelChoice struct {
	ID      string   `json:"id"`
	Efforts []string `json:"efforts,omitempty"`
}

type AgentModelDefaults struct {
	LargeModel   string `json:"large_model,omitempty"`
	SmallModel   string `json:"small_model,omitempty"`
	LargeEffort  string `json:"large_effort,omitempty"`
	SmallEffort  string `json:"small_effort,omitempty"`
	ReviewModel  string `json:"review_model,omitempty"`
	ReviewEffort string `json:"review_effort,omitempty"`
}

type AgentRules struct {
	Project         string `json:"project,omitempty"`
	ProjectFallback string `json:"project_fallback,omitempty"`
	Integration     string `json:"integration,omitempty"`
}

type AgentHostSettings struct {
	ConfigDir string `json:"config_dir,omitempty"`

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

func (a *SessionAllocate) Timeout() time.Duration {
	if a == nil || a.TimeoutMS <= 0 {
		return time.Duration(sessionAllocateDefaultTimeoutMS) * time.Millisecond
	}
	return time.Duration(a.TimeoutMS) * time.Millisecond
}

type AgentSessionDefinition struct {
	Mode      string            `json:"mode"`
	Allocate  *SessionAllocate  `json:"allocate,omitempty"`
	Discovery *SessionDiscovery `json:"discovery,omitempty"`
	File      *SessionFile      `json:"file,omitempty"`
}

type SessionFile struct {
	Format    string `json:"format"`
	IDField   string `json:"id_field"`
	TypeField string `json:"type_field,omitempty"`
	TypeValue string `json:"type_value,omitempty"`
	MaxBytes  int    `json:"max_bytes,omitzero"`
}

const (
	DefaultSessionFileMaxBytes = 8 * 1024

	MaxSessionFileMaxBytes = 1024 * 1024
)

var SessionFileFormats = []string{"jsonl_header"}

type ProgramStatus struct {
	Reports bool   `json:"reports"`
	App     string `json:"app,omitempty"`
}

type RenameDelivery struct {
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

func TemplateUsesPrompt(template []string) bool {
	return argsContainPlaceholder(template, "{prompt}")
}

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

func parseAgentDefinitionFile(filePath, expectedName string, data []byte) (AgentDefinition, error) {
	return parseAgentDefinitionFileWithDir(filePath, expectedName, "", data)
}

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
	if def.ProcessNamePattern != "" {
		if !validAgentText(def.ProcessNamePattern) {
			return AgentDefinition{}, embedAgentError(filePath, "process_name_pattern")
		}
		re, err := compileProcessNamePattern(def.ProcessNamePattern)
		if err != nil {
			return AgentDefinition{}, embedAgentError(filePath, "process_name_pattern")
		}
		def.processNameRe = re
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

func validProgramStatus(status *ProgramStatus) bool {
	if status == nil {
		return true
	}
	if status.Reports {
		return validAgentText(status.App)
	}
	return status.App == ""
}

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

func ExecutorCodeMode(cfg *Config) bool {
	return cfg != nil && cfg.Agents[CodeModeAgent].ExecutorCodeMode
}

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

func AgentWarnings() []string {
	var out []string
	for _, name := range AgentNames() {
		if AgentFor(name).Session.Mode == "none" {
			out = append(out, Text("config.agent_no_resume", name))
		}
	}
	return out
}
