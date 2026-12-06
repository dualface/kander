package config

import (
	"bytes"
	"embed"
	"encoding/json"
	"io/fs"
	"path"
	"regexp"
	"slices"
	"strings"
)

//go:embed agents/*.json
var embeddedAgentFS embed.FS

const (
	embeddedAgentSchemaVersion = 1
	rulesIntegrationClaude     = "claude-import"
	rulesIntegrationMarkdown   = "markdown-reference"
)

// RulesIntegrations lists the rules_integration values an embedded definition may declare. The
// installer registers one reference style provider per name and a test keeps both sides
// aligned; config itself only knows the names.
func RulesIntegrations() []string {
	return []string{rulesIntegrationClaude, rulesIntegrationMarkdown}
}

// ExecutionAgents is the load order of embedded definition files in agents/index.json.
var ExecutionAgents []string

// AgentRulesSpec is the installer target and recognition strategy of one embedded agent.
type AgentRulesSpec struct {
	Global  string
	Project string
	// ProjectFallback is the project rules file the agent reads instead of Project when
	// Project does not exist (Claude Code reads AGENTS.md when the project has no CLAUDE.md);
	// empty when the agent reads no other file.
	ProjectFallback string
	Integration     string
	// ConfigHome is the default global config directory relative to the home
	// directory; Global lives below it.
	ConfigHome string
	// ConfigEnv lists, in precedence order, the environment variables the
	// agent itself reads to relocate ConfigHome.
	ConfigEnv []AgentConfigEnv
}

type PromptDelivery struct {
	Mode    string          `json:"mode"`
	Ready   *PromptReady    `json:"ready,omitempty"`
	Blocked []PromptBlocked `json:"blocked,omitempty"`
}

type PromptReady struct {
	Match     string `json:"match"`
	TimeoutMS int    `json:"timeout_ms"`
}

type PromptBlocked struct {
	Match  string `json:"match"`
	Reason string `json:"reason"`
	// Remedy, when set, is the steps that clear the dialog; it replaces the
	// general advice to answer the dialog in a manual run of the CLI, for a
	// dialog that such a run does not show.
	Remedy string `json:"remedy,omitempty"`
}

type agentRulesTarget struct {
	Global          string `json:"global"`
	Project         string `json:"project"`
	ProjectFallback string `json:"project_fallback"`
}

// embeddedReview is the review object of a built-in definition: the AgentReview a
// user definition can declare, plus the fields only built-in definitions can.
// Keeping them out of AgentReview is what makes a user definition that writes them
// an ignored key.
type embeddedReview struct {
	AgentReview
	// LastMessageReport marks a reviewer whose final message is the complete report,
	// so its review contract adds the output convention for that.
	LastMessageReport bool `json:"last_message_report,omitempty"`
}

type embeddedAgent struct {
	SchemaVersion    int                     `json:"schema_version"`
	Path             string                  `json:"path"`
	ProcessName      string                  `json:"process_name"`
	Args             AgentArgs               `json:"args"`
	Session          AgentSessionDefinition  `json:"session"`
	DisplayName      string                  `json:"display_name"`
	SupportsEffort   bool                    `json:"supports_effort"`
	PromptDelivery   PromptDelivery          `json:"prompt_delivery"`
	ExitCommand      string                  `json:"exit_command"`
	RenameCommand    embeddedRenameCommand   `json:"rename_command"`
	RenameDelivery   *RenameDelivery         `json:"rename_delivery"`
	ProgramStatus    *ProgramStatus          `json:"program_status"`
	SessionSettings  embeddedSessionSettings `json:"session_settings"`
	Review           embeddedReview          `json:"review"`
	RulesTarget      agentRulesTarget        `json:"rules_target"`
	ConfigHome       agentConfigHome         `json:"config_home"`
	RulesIntegration string                  `json:"rules_integration"`
	// ReviewReadGroups names local groups granted read-only access to the review runtime on Windows.
	ReviewReadGroups []string `json:"review_windows_read_groups"`
	LargeModel       string   `json:"large_model"`
	SmallModel       string   `json:"small_model"`
	LargeEffort      string   `json:"large_effort"`
	SmallEffort      string   `json:"small_effort"`
	Model            string   `json:"model"`
	Effort           string   `json:"effort"`
	// ModelChoices and EffortChoices are the predefined values the options panel
	// offers; only built-in definitions declare them, see agents_choices.go.
	ModelChoices  []ModelChoice `json:"model_choices"`
	EffortChoices []string      `json:"effort_choices"`
}

var embeddedAgents = map[string]embeddedAgent{}

func init() {
	if err := loadEmbeddedAgents(); err != nil {
		panic(err)
	}
}

func loadEmbeddedAgents() error {
	names, agents, err := loadEmbeddedAgentsFrom(embeddedAgentFS)
	if err != nil {
		return err
	}
	ExecutionAgents = names
	embeddedAgents = agents
	return nil
}

func loadEmbeddedAgentsFrom(fsys fs.FS) ([]string, map[string]embeddedAgent, error) {
	indexData, err := fs.ReadFile(fsys, "agents/index.json")
	if err != nil {
		// Tests pass a rooted FS whose index lives at the root.
		indexData, err = fs.ReadFile(fsys, "index.json")
		if err != nil {
			return nil, nil, embedAgentError("index.json", err.Error())
		}
	}
	var names []string
	dec := json.NewDecoder(bytes.NewReader(indexData))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&names); err != nil {
		return nil, nil, embedAgentError("index.json", err.Error())
	}
	if len(names) == 0 {
		return nil, nil, embedAgentError("index.json", "names")
	}
	out := make(map[string]embeddedAgent, len(names))
	for _, name := range names {
		if !ValidAgentName(name) {
			return nil, nil, embedAgentError(name+".json", "name")
		}
		fileName := name + ".json"
		data, err := fs.ReadFile(fsys, path.Join("agents", fileName))
		if err != nil {
			data, err = fs.ReadFile(fsys, fileName)
			if err != nil {
				return nil, nil, embedAgentError(fileName, err.Error())
			}
		}
		agent, err := parseEmbeddedAgentFile(fileName, data)
		if err != nil {
			return nil, nil, err
		}
		out[name] = agent
	}
	return append([]string{}, names...), out, nil
}

func parseEmbeddedAgentFile(fileName string, data []byte) (embeddedAgent, error) {
	var agent embeddedAgent
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&agent); err != nil {
		return embeddedAgent{}, embedAgentError(fileName, err.Error())
	}
	if agent.SchemaVersion != embeddedAgentSchemaVersion {
		return embeddedAgent{}, embedAgentError(fileName, "schema_version")
	}
	if !validAgentText(agent.Path) {
		return embeddedAgent{}, embedAgentError(fileName, "path")
	}
	if !validAgentText(agent.ProcessName) {
		return embeddedAgent{}, embedAgentError(fileName, "process_name")
	}
	if agent.Args.Start == nil {
		return embeddedAgent{}, embedAgentError(fileName, "args.start")
	}
	for _, args := range [][]string{agent.Args.Start, agent.Args.Resume} {
		for _, arg := range args {
			if !validAgentText(arg) || invalidPlaceholder(arg) {
				return embeddedAgent{}, embedAgentError(fileName, "args")
			}
		}
	}
	if agent.SessionSettings != nil && !validateSessionSettingsValue(map[string]any(agent.SessionSettings)) {
		return embeddedAgent{}, embedAgentError(fileName, "session_settings")
	}
	if argsUseSessionSettings(&agent.Args) && agent.SessionSettings == nil {
		return embeddedAgent{}, embedAgentError(fileName, "args")
	}
	if !validDeclaredSessionMode(agent.Session.Mode) {
		return embeddedAgent{}, embedAgentError(fileName, "session.mode: "+agent.Session.Mode)
	}
	if err := validateSessionDiscovery(fileName, &agent.Session); err != nil {
		return embeddedAgent{}, err
	}
	if err := validateSessionFile(fileName, &agent.Session); err != nil {
		return embeddedAgent{}, err
	}
	if !validExitCommandText(agent.ExitCommand) {
		return embeddedAgent{}, embedAgentError(fileName, "exit_command")
	}
	if !validRenameCommand(string(agent.RenameCommand)) {
		return embeddedAgent{}, embedAgentError(fileName, "rename_command")
	}
	if err := validateRenameDelivery(fileName, agent.RenameDelivery); err != nil {
		return embeddedAgent{}, err
	}
	if !validAgentText(agent.DisplayName) {
		return embeddedAgent{}, embedAgentError(fileName, "display_name")
	}
	if err := validatePromptDelivery(fileName, &agent.PromptDelivery); err != nil {
		return embeddedAgent{}, err
	}
	// Every embedded agent declares OSC 7501, even when it does not report,
	// so a terminal that relies on the reports never guesses for a built-in.
	if agent.ProgramStatus == nil || !validProgramStatus(agent.ProgramStatus) {
		return embeddedAgent{}, embedAgentError(fileName, "program_status")
	}
	if agent.RulesTarget.Global != "" && !validAgentText(agent.RulesTarget.Global) {
		return embeddedAgent{}, embedAgentError(fileName, "rules_target.global")
	}
	if agent.RulesTarget.Project != "" && !validAgentText(agent.RulesTarget.Project) {
		return embeddedAgent{}, embedAgentError(fileName, "rules_target.project")
	}
	if fallback := agent.RulesTarget.ProjectFallback; fallback != "" && (!validAgentText(fallback) || agent.RulesTarget.Project == "" || fallback == agent.RulesTarget.Project) {
		return embeddedAgent{}, embedAgentError(fileName, "rules_target.project_fallback")
	}
	if !contains(RulesIntegrations(), agent.RulesIntegration) {
		return embeddedAgent{}, embedAgentError(fileName, "rules_integration")
	}
	if err := validateConfigHome(fileName, agent); err != nil {
		return embeddedAgent{}, err
	}
	seenGroups := map[string]bool{}
	for _, group := range agent.ReviewReadGroups {
		key := strings.ToLower(group)
		if !validAgentText(group) || strings.ContainsAny(group, `\/@`) || seenGroups[key] {
			return embeddedAgent{}, embedAgentError(fileName, "review_windows_read_groups")
		}
		seenGroups[key] = true
	}
	if strings.ContainsAny(agent.LargeModel+agent.SmallModel+agent.LargeEffort+agent.SmallEffort+agent.Model+agent.Effort, "\n\r\x00") {
		return embeddedAgent{}, embedAgentError(fileName, "model")
	}
	if err := validateReviewDefinition(fileName, AgentDefinition{Args: &agent.Args, Review: &agent.Review.AgentReview}); err != nil {
		return embeddedAgent{}, err
	}
	if err := validateChoices(fileName, agent); err != nil {
		return embeddedAgent{}, err
	}
	return agent, nil
}

func embedAgentError(fileName, field string) error {
	return configErrorf("config.agent_embed_invalid", fileName, field)
}

func embeddedByName(name string) (embeddedAgent, bool) {
	agent, ok := embeddedAgents[name]
	return agent, ok
}

func defaultAgentName() string {
	if len(ExecutionAgents) == 0 {
		return ""
	}
	return ExecutionAgents[0]
}

func AgentExecutableName(agent string) string {
	if emb, ok := embeddedByName(agent); ok && emb.Path != "" {
		return emb.Path
	}
	return agent
}

func AgentDisplayName(name string) string {
	if emb, ok := embeddedByName(name); ok && emb.DisplayName != "" {
		return emb.DisplayName
	}
	return name
}

func embeddedSupportsEffort(name string) bool {
	emb, ok := embeddedByName(name)
	return ok && emb.SupportsEffort
}

// AgentSupportsEffort reports whether the options panel and summaries show effort.
// User-supplied argv templates always accept effort; otherwise the named or dialect
// embedded definition decides, matching the previous Cursor-only hide rule.
func AgentSupportsEffort(cfg *Config, name string) bool {
	dialect := name
	userArgs := false
	if cfg != nil {
		if user, ok := cfg.Agents[name]; ok {
			userArgs = user.Args != nil
			if user.Dialect != "" {
				dialect = user.Dialect
			}
		}
	}
	if userArgs {
		return true
	}
	if emb, ok := embeddedByName(dialect); ok {
		return emb.SupportsEffort
	}
	if emb, ok := embeddedByName(name); ok {
		return emb.SupportsEffort
	}
	return true
}

// ExecutionTakesModel reports whether the agent's start argv template consumes
// {model}. An agent whose template does not is launched without a model, so a
// model pin is rejected and the options panel offers no execution or Chat model.
func ExecutionTakesModel(cfg *Config, name string) bool {
	def := AgentFor(cfg, name)
	if def.Args == nil {
		return false
	}
	for _, arg := range def.Args.Start {
		if strings.Contains(arg, "{model}") {
			return true
		}
	}
	return false
}

// ReviewModelSupportsEffort reports whether models.review.<agent> stores an
// effort key. User argv overlays must not invent a review effort field that
// configuredModel would discard.
func ReviewModelSupportsEffort(cfg *Config, name string) bool {
	if cfg != nil {
		if entry, ok := cfg.Models.Review[name]; ok {
			_, has := entry["effort"]
			return has
		}
	}
	if emb, ok := embeddedByName(name); ok {
		return emb.SupportsEffort
	}
	return false
}

func RulesSpec(name string) (AgentRulesSpec, bool) {
	emb, ok := embeddedByName(name)
	if !ok {
		return AgentRulesSpec{}, false
	}
	return AgentRulesSpec{
		Global:          emb.RulesTarget.Global,
		Project:         emb.RulesTarget.Project,
		ProjectFallback: emb.RulesTarget.ProjectFallback,
		Integration:     emb.RulesIntegration,
		ConfigHome:      emb.ConfigHome.Default,
		ConfigEnv:       slices.Clone(emb.ConfigHome.Env),
	}, true
}

// ReviewWindowsReadGroups returns the local groups that get read-only access to the
// review runtime of the named agent on Windows. Only embedded definitions declare it;
// a user or project agents.<name> overlay cannot add, change, or remove it, so an
// untrusted project configuration cannot widen access to review inputs.
func ReviewWindowsReadGroups(name string) []string {
	emb, ok := embeddedByName(name)
	if !ok {
		return nil
	}
	return slices.Clone(emb.ReviewReadGroups)
}

// EmbeddedReviewLastMessageReport reports whether the built-in definition of the
// named agent declares review.last_message_report. Only the built-in definition of
// that exact name counts: a user overlay cannot set or remove it, and a custom
// agent does not inherit it through its dialect.
func EmbeddedReviewLastMessageReport(name string) bool {
	emb, ok := embeddedByName(name)
	return ok && emb.Review.LastMessageReport
}

func (e embeddedAgent) kanbanFields() map[string]string {
	if e.SupportsEffort {
		return map[string]string{
			"model":        "",
			"large_model":  e.LargeModel,
			"small_model":  e.SmallModel,
			"large_effort": e.LargeEffort,
			"small_effort": e.SmallEffort,
		}
	}
	return map[string]string{
		"large_model": e.LargeModel,
		"small_model": e.SmallModel,
	}
}

func (e embeddedAgent) reviewFields() map[string]string {
	if e.SupportsEffort {
		return map[string]string{"model": e.Model, "effort": e.Effort}
	}
	return map[string]string{"model": e.Model}
}

func kanbanModelDefaults() map[string]map[string]string {
	out := make(map[string]map[string]string, len(ExecutionAgents))
	for _, name := range ExecutionAgents {
		if emb, ok := embeddedByName(name); ok {
			out[name] = emb.kanbanFields()
		}
	}
	return out
}

func reviewModelDefaults() map[string]map[string]string {
	out := make(map[string]map[string]string, len(ExecutionAgents))
	for _, name := range ExecutionAgents {
		if emb, ok := embeddedByName(name); ok {
			out[name] = emb.reviewFields()
		}
	}
	return out
}

func cloneArgs(src *AgentArgs) *AgentArgs {
	if src == nil {
		return nil
	}
	out := *src
	out.Start = slices.Clone(src.Start)
	out.Resume = slices.Clone(src.Resume)
	out.Review = slices.Clone(src.Review)
	return &out
}

func clonePromptDelivery(src *PromptDelivery) *PromptDelivery {
	if src == nil {
		return nil
	}
	out := *src
	if src.Ready != nil {
		ready := *src.Ready
		out.Ready = &ready
	}
	if src.Blocked != nil {
		out.Blocked = append([]PromptBlocked{}, src.Blocked...)
	}
	return &out
}

func validatePromptDelivery(name string, d *PromptDelivery) error {
	if d == nil {
		return nil
	}
	switch d.Mode {
	case "", "argv":
		if d.Mode == "" {
			d.Mode = "argv"
		}
		if d.Ready != nil || len(d.Blocked) > 0 {
			return agentDefinitionError(name, Text("config.agent_prompt_delivery", "ready"))
		}
	case "pane":
		if d.Ready == nil {
			return agentDefinitionError(name, Text("config.agent_prompt_delivery", "ready"))
		}
		if field := invalidDeliveryReadiness(d.Ready, d.Blocked); field != "" {
			return agentDefinitionError(name, Text("config.agent_prompt_delivery", field))
		}
	default:
		return agentDefinitionError(name, Text("config.agent_prompt_delivery", "mode"))
	}
	return nil
}

func invalidDeliveryReadiness(ready *PromptReady, blocked []PromptBlocked) string {
	if ready != nil {
		if !validAgentText(ready.Match) || compileDeliveryPattern(ready.Match) != nil {
			return "ready.match"
		}
		if ready.TimeoutMS <= 0 {
			return "ready.timeout_ms"
		}
	}
	for _, item := range blocked {
		if !validAgentText(item.Match) || compileDeliveryPattern(item.Match) != nil {
			return "blocked.match"
		}
		if strings.TrimSpace(item.Reason) == "" || strings.ContainsAny(item.Reason, "\n\r") {
			return "blocked.reason"
		}
		if item.Remedy != "" && (strings.TrimSpace(item.Remedy) == "" || strings.ContainsAny(item.Remedy, "\n\r")) {
			return "blocked.remedy"
		}
	}
	return ""
}

func compileDeliveryPattern(match string) error {
	if strings.HasPrefix(match, "regex:") {
		_, err := regexp.Compile(strings.TrimPrefix(match, "regex:"))
		return err
	}
	return nil
}
