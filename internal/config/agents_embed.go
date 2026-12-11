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
	rulesIntegrationClaude   = "claude-import"
	rulesIntegrationMarkdown = "markdown-reference"
)

// RulesIntegrations lists the rules.integration values an agent definition may
// declare. The installer registers one reference style provider per name and a
// test keeps both sides aligned; config itself only knows the names.
func RulesIntegrations() []string {
	return []string{rulesIntegrationClaude, rulesIntegrationMarkdown}
}

// ExecutionAgents is the load order of embedded definition files in agents/index.json.
var ExecutionAgents []string

// EmbeddedAgentNames returns the built-in agent names in agents/index.json order.
func EmbeddedAgentNames() []string {
	return slices.Clone(ExecutionAgents)
}

// AgentRulesSpec is the installer target and recognition strategy of one agent.
type AgentRulesSpec struct {
	// Global is the legacy v1 home-relative global rules file path, populated
	// only for built-in agents from builtin_internal.go.
	Global  string
	Project string
	// ProjectFallback is the project rules file the agent reads instead of Project when
	// Project does not exist (Claude Code reads AGENTS.md when the project has no CLAUDE.md);
	// empty when the agent reads no other file.
	ProjectFallback string
	Integration     string
	// ConfigHome is the active definition's default global config directory
	// relative to the home directory.
	ConfigHome string
	// ConfigEnv lists, in precedence order, the environment variables the
	// active definition reads to relocate ConfigHome.
	ConfigEnv []AgentConfigEnv
	// LegacyConfigHome and LegacyConfigEnv hold the immutable built-in config
	// home used by legacy v1 global cleanup, unaffected by external overrides.
	LegacyConfigHome string
	LegacyConfigEnv  []AgentConfigEnv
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

var embeddedAgents = map[string]AgentDefinition{}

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
	embeddedList := make([]*loadedAgentDefinition, 0, len(names))
	for _, name := range names {
		embeddedList = append(embeddedList, &loadedAgentDefinition{
			source: AgentSourceEmbedded,
			path:   "agents/" + name + ".json",
			def:    agents[name],
		})
	}
	agentRegistry.Lock()
	agentRegistry.embedded = embeddedList
	agentRegistry.userLoaded = false
	agentRegistry.fingerprint = nil
	agentRegistry.active = nil
	agentRegistry.activeByName = nil
	agentRegistry.reports = nil
	agentRegistry.Unlock()
	return nil
}

func loadEmbeddedAgentsFrom(fsys fs.FS) ([]string, map[string]AgentDefinition, error) {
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
	out := make(map[string]AgentDefinition, len(names))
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
		agent, err := parseAgentDefinitionFile(fileName, name, data)
		if err != nil {
			return nil, nil, err
		}
		out[name] = agent
	}
	return slices.Clone(names), out, nil
}

func embedAgentError(fileName, field string) error {
	return configErrorf("config.agent_embed_invalid", fileName, field)
}

func embeddedByName(name string) (AgentDefinition, bool) {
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
	if def, ok := LookupAgent(agent); ok && def.Path != "" {
		return def.Path
	}
	return agent
}

func AgentDisplayName(name string) string {
	if def, ok := LookupAgent(name); ok && def.DisplayName != "" {
		return def.DisplayName
	}
	return name
}

// AgentSupportsEffort reports whether the options panel and summaries show effort.
func AgentSupportsEffort(name string) bool {
	if def, ok := LookupAgent(name); ok {
		return def.effectiveSupportsEffort()
	}
	return false
}

// ExecutionTakesModel reports whether the agent's start argv template consumes
// {model}. An agent whose template does not is launched without a model, so a
// model pin is rejected and the options panel offers no execution or Chat model.
func ExecutionTakesModel(name string) bool {
	def := AgentFor(name)
	return argsContainPlaceholder(def.Args.Start, "{model}")
}

// ReviewModelSupportsEffort reports whether models.review.<agent> stores an
// effort key.
func ReviewModelSupportsEffort(cfg *Config, name string) bool {
	if cfg != nil {
		if entry, ok := cfg.Models.Review[name]; ok {
			_, has := entry["effort"]
			return has
		}
	}
	if def, ok := LookupAgent(name); ok {
		return def.effectiveSupportsEffort() || argsContainPlaceholder(def.Args.Review, "{effort}")
	}
	return false
}

func RulesSpec(name string) (AgentRulesSpec, bool) {
	def, ok := LookupAgent(name)
	if !ok {
		return AgentRulesSpec{}, false
	}
	var spec AgentRulesSpec
	if def.Rules != nil {
		spec.Project = def.Rules.Project
		spec.ProjectFallback = def.Rules.ProjectFallback
		spec.Integration = def.Rules.Integration
		if spec.Project != "" && spec.Integration == "" {
			spec.Integration = rulesIntegrationMarkdown
		}
	}
	if def.ConfigHome != nil {
		spec.ConfigHome = def.ConfigHome.Default
		spec.ConfigEnv = slices.Clone(def.ConfigHome.Env)
	}
	if legacy, ok := builtinLegacyTarget(name); ok {
		spec.Global = legacy.GlobalRulesPath
		spec.LegacyConfigHome = legacy.ConfigHomeDefault
		spec.LegacyConfigEnv = slices.Clone(legacy.ConfigHomeEnv)
	}
	return spec, true
}

// ReviewLastMessageReport reports whether the active definition of the named
// agent declares review.last_message_report.
func ReviewLastMessageReport(name string) bool {
	def, ok := LookupAgent(name)
	return ok && def.Review != nil && def.Review.LastMessageReport
}

func (d AgentDefinition) kanbanFields() map[string]string {
	var defaults AgentModelDefaults
	if d.Models != nil {
		defaults = d.Models.Defaults
	}
	if d.effectiveSupportsEffort() {
		return map[string]string{
			"model":           "",
			"routine_model":   defaults.SmallModel,
			"standard_model":  defaults.SmallModel,
			"hard_model":      defaults.LargeModel,
			"frontier_model":  defaults.LargeModel,
			"routine_effort":  defaults.SmallEffort,
			"standard_effort": defaults.SmallEffort,
			"hard_effort":     defaults.LargeEffort,
			"frontier_effort": defaults.LargeEffort,
		}
	}
	return map[string]string{
		"routine_model":  defaults.SmallModel,
		"standard_model": defaults.SmallModel,
		"hard_model":     defaults.LargeModel,
		"frontier_model": defaults.LargeModel,
	}
}

func (d AgentDefinition) reviewFields() map[string]string {
	var defaults AgentModelDefaults
	if d.Models != nil {
		defaults = d.Models.Defaults
	}
	if d.effectiveSupportsEffort() || argsContainPlaceholder(d.Args.Review, "{effort}") {
		effort := defaults.ReviewEffort
		if effort == "" {
			effort = "high"
		}
		return map[string]string{"model": defaults.ReviewModel, "effort": effort}
	}
	return map[string]string{"model": defaults.ReviewModel}
}

func kanbanModelDefaults() map[string]map[string]string {
	names := AgentNames()
	out := make(map[string]map[string]string, len(names))
	for _, name := range names {
		if def, ok := LookupAgent(name); ok {
			out[name] = def.kanbanFields()
		}
	}
	return out
}

func reviewModelDefaults() map[string]map[string]string {
	names := ReviewAgentNames()
	out := make(map[string]map[string]string, len(names))
	for _, name := range names {
		if def, ok := LookupAgent(name); ok {
			out[name] = def.reviewFields()
		}
	}
	return out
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
		out.Blocked = slices.Clone(src.Blocked)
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
