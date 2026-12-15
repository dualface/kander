package config

import (
	"bytes"
	"cmp"
	"embed"
	"encoding/json"
	"fmt"
	iofs "io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/dualface/kander/v2/internal/fs"
)

//go:embed agents/*.json
var embeddedAgentFS embed.FS

// Agent definition sources in ascending precedence.
const (
	AgentSourceEmbedded     = "embedded"
	AgentSourceGlobal       = "global"
	AgentDefinitionsDirName = "agents"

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
	// only for built-in agents from builtinLegacyGlobalRules.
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

// AgentDefinitionDir is one user agent definition directory.
type AgentDefinitionDir struct {
	Source string
	// Root is the trusted share directory; Path is its agents directory.
	Root string
	Path string
}

// AgentDefinitionReport is the load outcome of one agent definition source:
// an embedded definition, a user definition file, or a user definitions
// directory that could not be listed.
type AgentDefinitionReport struct {
	Source      string
	Path        string
	Name        string
	DisplayName string
	// Active is false when a higher-precedence file of the same name replaced
	// this one or when loading failed.
	Active bool
	Err    error
}

type loadedAgentDefinition struct {
	source string
	path   string
	def    AgentDefinition
}

type agentFileFingerprint struct {
	name    string
	kind    fs.Kind
	size    int64
	modTime int64
}

type agentDirFingerprint struct {
	source  string
	root    string
	path    string
	exists  bool
	listErr string
	files   []agentFileFingerprint
}

var (
	embeddedAgents = map[string]AgentDefinition{}
	agentRegistry  struct {
		sync.Mutex
		embedded     []*loadedAgentDefinition
		userLoaded   bool
		fingerprint  []agentDirFingerprint
		active       []*loadedAgentDefinition
		activeByName map[string]*loadedAgentDefinition
		reports      []AgentDefinitionReport
	}
)

// builtinReviewWindowsReadGroups holds the Windows local groups granted
// read-only access to a built-in reviewer's private runtime directory.
// Keeping this table in Go prevents external agent JSON definitions from
// widening Windows review runtime ACLs.
var builtinReviewWindowsReadGroups = map[string][]string{
	"codex": {"CodexSandboxUsers"},
}

// builtinLegacyGlobalTarget records the immutable built-in global rules path
// and config home used by legacy v1 global cleanup. External overrides of a
// built-in agent definition never alter these paths.
type builtinLegacyGlobalTarget struct {
	GlobalRulesPath   string
	ConfigHomeDefault string
	ConfigHomeEnv     []AgentConfigEnv
	ConfigHomeFixed   bool
}

var builtinLegacyGlobalRules = map[string]builtinLegacyGlobalTarget{
	"codex": {
		GlobalRulesPath:   ".codex/AGENTS.md",
		ConfigHomeDefault: ".codex",
		ConfigHomeEnv:     []AgentConfigEnv{{Name: "CODEX_HOME"}},
	},
	"claude": {
		GlobalRulesPath:   ".claude/CLAUDE.md",
		ConfigHomeDefault: ".claude",
		ConfigHomeEnv:     []AgentConfigEnv{{Name: "CLAUDE_CONFIG_DIR"}},
	},
	"grok": {
		GlobalRulesPath:   ".grok/AGENTS.md",
		ConfigHomeDefault: ".grok",
		ConfigHomeEnv:     []AgentConfigEnv{{Name: "GROK_HOME"}},
	},
	"cursor": {
		GlobalRulesPath:   ".cursor/rules/kander.mdc",
		ConfigHomeDefault: ".cursor",
		ConfigHomeFixed:   true,
	},
	"pi": {
		GlobalRulesPath:   ".pi/agent/AGENTS.md",
		ConfigHomeDefault: ".pi/agent",
		ConfigHomeEnv:     []AgentConfigEnv{{Name: "PI_CODING_AGENT_DIR"}},
	},
	"devin": {
		GlobalRulesPath:   ".config/devin/AGENTS.md",
		ConfigHomeDefault: ".config/devin",
		ConfigHomeEnv:     []AgentConfigEnv{{Name: "XDG_CONFIG_HOME", Join: "devin", AbsoluteOnly: true}},
	},
	"opencode": {
		GlobalRulesPath:   ".config/opencode/AGENTS.md",
		ConfigHomeDefault: ".config/opencode",
		ConfigHomeEnv: []AgentConfigEnv{
			{Name: "OPENCODE_CONFIG_DIR"},
			{Name: "XDG_CONFIG_HOME", Join: "opencode", AbsoluteOnly: true},
		},
	},
	"kimi": {
		GlobalRulesPath:   ".kimi-code/AGENTS.md",
		ConfigHomeDefault: ".kimi-code",
		ConfigHomeEnv:     []AgentConfigEnv{{Name: "KIMI_CODE_HOME"}},
	},
	"droid": {
		GlobalRulesPath:   ".factory/AGENTS.md",
		ConfigHomeDefault: ".factory",
		ConfigHomeFixed:   true,
	},
	"agy": {
		GlobalRulesPath:   ".gemini/AGENTS.md",
		ConfigHomeDefault: ".gemini",
		ConfigHomeFixed:   true,
	},
}

// ReviewWindowsReadGroups returns the local groups granted read-only access to
// the review runtime of the named built-in agent on Windows.
func ReviewWindowsReadGroups(name string) []string {
	groups, ok := builtinReviewWindowsReadGroups[name]
	if !ok {
		return nil
	}
	return slices.Clone(groups)
}

func builtinLegacyTarget(name string) (builtinLegacyGlobalTarget, bool) {
	target, ok := builtinLegacyGlobalRules[name]
	return target, ok
}

func isBuiltinAgent(name string) bool {
	_, ok := embeddedAgents[name]
	return ok
}

func isBuiltinFixedConfigHome(name string) bool {
	target, ok := builtinLegacyGlobalRules[name]
	return ok && target.ConfigHomeFixed
}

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
	resetUserRegistryLocked()
	agentRegistry.Unlock()
	return nil
}

func resetUserRegistryLocked() {
	agentRegistry.userLoaded = false
	agentRegistry.fingerprint = nil
	agentRegistry.active = nil
	agentRegistry.activeByName = nil
	agentRegistry.reports = nil
}

func loadEmbeddedAgentsFrom(fsys iofs.FS) ([]string, map[string]AgentDefinition, error) {
	indexData, err := iofs.ReadFile(fsys, "agents/index.json")
	if err != nil {
		// Tests pass a rooted FS whose index lives at the root.
		indexData, err = iofs.ReadFile(fsys, "index.json")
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
		data, err := iofs.ReadFile(fsys, path.Join("agents", fileName))
		if err != nil {
			data, err = iofs.ReadFile(fsys, fileName)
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

// AgentDefinitionDirs lists the user agent definition directories in ascending
// precedence. Tests replace it to isolate from the host's share directory.
var AgentDefinitionDirs = defaultAgentDefinitionDirs

func defaultAgentDefinitionDirs() []AgentDefinitionDir {
	global, err := GlobalInstallPaths()
	if err != nil {
		return nil
	}
	return []AgentDefinitionDir{{
		Source: AgentSourceGlobal,
		Root:   global.ShareDir,
		Path:   filepath.Join(global.ShareDir, AgentDefinitionsDirName),
	}}
}

// ReloadAgentDefinitions discards the cached user agent definitions; the next
// lookup reads the definition directories again.
func ReloadAgentDefinitions() {
	agentRegistry.Lock()
	defer agentRegistry.Unlock()
	resetUserRegistryLocked()
}

// AgentDefinitionReports returns the load outcome of every user agent
// definition file (and any directory listing error).
func AgentDefinitionReports() []AgentDefinitionReport {
	agentRegistry.Lock()
	defer agentRegistry.Unlock()
	ensureAgentDefinitionsLocked()
	return slices.Clone(agentRegistry.reports)
}

// AgentDefinitionInventory includes embedded and user load outcomes in
// precedence order. Invalid overrides remain visible alongside the active
// fallback.
func AgentDefinitionInventory() []AgentDefinitionReport {
	agentRegistry.Lock()
	defer agentRegistry.Unlock()
	ensureAgentDefinitionsLocked()
	reports := make([]AgentDefinitionReport, 0, len(agentRegistry.embedded)+len(agentRegistry.reports))
	for _, emb := range agentRegistry.embedded {
		active := agentRegistry.activeByName[emb.def.Name] == emb
		reports = append(reports, AgentDefinitionReport{
			Source:      emb.source,
			Path:        emb.path,
			Name:        emb.def.Name,
			DisplayName: effectiveDisplayName(emb.def),
			Active:      active,
		})
	}
	return append(reports, agentRegistry.reports...)
}

// LookupAgent returns a detached deep copy of the active definition for name.
func LookupAgent(name string) (AgentDefinition, bool) {
	def, _, _, ok := LookupAgentEntry(name)
	return def, ok
}

// LookupAgentEntry returns a detached deep copy of the active definition for
// name along with its source ("embedded" or "global") and definition path.
func LookupAgentEntry(name string) (AgentDefinition, string, string, bool) {
	agentRegistry.Lock()
	defer agentRegistry.Unlock()
	ensureAgentDefinitionsLocked()
	loaded, ok := agentRegistry.activeByName[name]
	if !ok {
		return AgentDefinition{}, "", "", false
	}
	return cloneAgent(loaded.def), loaded.source, loaded.path, true
}

// LookupBuiltinAgent returns a detached deep copy of the embedded built-in
// definition for name and its embedded path, unaffected by global overrides.
func LookupBuiltinAgent(name string) (AgentDefinition, string, bool) {
	agentRegistry.Lock()
	defer agentRegistry.Unlock()
	for _, emb := range agentRegistry.embedded {
		if emb.def.Name == name {
			return cloneAgent(emb.def), emb.path, true
		}
	}
	return AgentDefinition{}, "", false
}

// IsBuiltinAgent reports whether name is an embedded built-in agent.
func IsBuiltinAgent(name string) bool {
	return isBuiltinAgent(name)
}

// AgentNames returns all active agent names: built-in agents in
// agents/index.json order followed by valid external agents in sorted order.
func AgentNames() []string {
	agentRegistry.Lock()
	defer agentRegistry.Unlock()
	ensureAgentDefinitionsLocked()
	names := make([]string, 0, len(agentRegistry.active))
	var custom []string
	for _, loaded := range agentRegistry.active {
		if isBuiltinAgent(loaded.def.Name) {
			names = append(names, loaded.def.Name)
		} else {
			custom = append(custom, loaded.def.Name)
		}
	}
	slices.Sort(custom)
	return append(names, custom...)
}

// HasAgent reports whether name is an active agent in the registry.
func HasAgent(name string) bool {
	_, ok := LookupAgent(name)
	return ok
}

func effectiveDisplayName(def AgentDefinition) string {
	return cmp.Or(def.DisplayName, def.Name)
}

func ensureAgentDefinitionsLocked() {
	dirs := AgentDefinitionDirs()
	fp, listed := scanAgentDirFingerprints(dirs)
	if agentRegistry.userLoaded && fingerprintsMatch(agentRegistry.fingerprint, fp) {
		return
	}
	active, byName, reports := loadAgentDefinitions(agentRegistry.embedded, dirs, listed)
	agentRegistry.active = active
	agentRegistry.activeByName = byName
	agentRegistry.reports = reports
	agentRegistry.fingerprint = fp
	agentRegistry.userLoaded = true
}

type listedAgentDir struct {
	entries []fs.DirEntry
	err     error
	missing bool
}

func scanAgentDirFingerprints(dirs []AgentDefinitionDir) ([]agentDirFingerprint, []listedAgentDir) {
	fps := make([]agentDirFingerprint, len(dirs))
	listed := make([]listedAgentDir, len(dirs))
	for i, dir := range dirs {
		root := cmp.Or(dir.Root, dir.Path)
		fp := agentDirFingerprint{source: dir.Source, root: root, path: dir.Path}
		if _, err := os.Lstat(dir.Path); os.IsNotExist(err) {
			listed[i].missing = true
			fps[i] = fp
			continue
		}
		fp.exists = true
		entries, err := fs.ListDirectory(root, dir.Path)
		if err != nil {
			fp.listErr = err.Error()
			listed[i].err = err
			fps[i] = fp
			continue
		}
		slices.SortFunc(entries, func(a, b fs.DirEntry) int {
			return cmp.Compare(a.Name, b.Name)
		})
		listed[i].entries = entries
		for _, entry := range entries {
			if !strings.HasSuffix(entry.Name, ".json") {
				continue
			}
			entryPath := filepath.Join(dir.Path, entry.Name)
			var size, modTime int64
			if info, statErr := os.Lstat(entryPath); statErr == nil {
				size = info.Size()
				modTime = info.ModTime().UnixNano()
			}
			fp.files = append(fp.files, agentFileFingerprint{
				name:    entry.Name,
				kind:    entry.Kind,
				size:    size,
				modTime: modTime,
			})
		}
		fps[i] = fp
	}
	return fps, listed
}

func fingerprintsMatch(a, b []agentDirFingerprint) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		// Never reuse a cached directory listing error so recovery is immediate.
		if a[i].listErr != "" || b[i].listErr != "" {
			return false
		}
		if a[i].source != b[i].source || a[i].root != b[i].root || a[i].path != b[i].path || a[i].exists != b[i].exists {
			return false
		}
		if !slices.Equal(a[i].files, b[i].files) {
			return false
		}
	}
	return true
}

func loadAgentDefinitions(embedded []*loadedAgentDefinition, dirs []AgentDefinitionDir, listed []listedAgentDir) ([]*loadedAgentDefinition, map[string]*loadedAgentDefinition, []AgentDefinitionReport) {
	active := slices.Clone(embedded)
	byName := make(map[string]*loadedAgentDefinition, len(active))
	for _, loaded := range active {
		byName[loaded.def.Name] = loaded
	}
	var reports []AgentDefinitionReport
	for i, dir := range dirs {
		if listed[i].missing {
			continue
		}
		if listed[i].err != nil {
			reports = append(reports, AgentDefinitionReport{Source: dir.Source, Path: dir.Path, Err: listed[i].err})
			continue
		}
		root := cmp.Or(dir.Root, dir.Path)
		for _, entry := range listed[i].entries {
			if !strings.HasSuffix(entry.Name, ".json") {
				continue
			}
			filePath := filepath.Join(dir.Path, entry.Name)
			expectedName := strings.TrimSuffix(entry.Name, ".json")
			report := AgentDefinitionReport{Source: dir.Source, Path: filePath, Name: expectedName}
			if entry.Kind != fs.KindFile {
				report.Err = fmt.Errorf("%s: not a regular file", filePath)
				reports = append(reports, report)
				continue
			}
			data, err := fs.ReadRegularFile(root, filePath)
			if err != nil {
				report.Err = err
				reports = append(reports, report)
				continue
			}
			defDir := filepath.Clean(filepath.Dir(filePath))
			if absPath, absErr := filepath.Abs(filePath); absErr == nil {
				defDir = filepath.Clean(filepath.Dir(absPath))
			}
			def, err := parseAgentDefinitionFileWithDir(filePath, expectedName, defDir, data)
			if err != nil {
				report.Err = err
				reports = append(reports, report)
				continue
			}
			report.Name = def.Name
			report.DisplayName = effectiveDisplayName(def)
			for idx := range reports {
				if reports[idx].Active && reports[idx].Name == def.Name {
					reports[idx].Active = false
				}
			}
			report.Active = true
			reports = append(reports, report)
			loaded := &loadedAgentDefinition{source: dir.Source, path: filePath, def: def}
			active = replaceLoadedAgent(active, loaded)
			byName[def.Name] = loaded
		}
	}
	return active, byName, reports
}

func replaceLoadedAgent(active []*loadedAgentDefinition, loaded *loadedAgentDefinition) []*loadedAgentDefinition {
	for i, existing := range active {
		if existing.def.Name == loaded.def.Name {
			out := slices.Clone(active)
			out[i] = loaded
			return out
		}
	}
	return append(active, loaded)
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
	return argsContainPlaceholder(AgentFor(name).Args.Start, "{model}")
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
	fields := map[string]string{
		"routine_model":  defaults.SmallModel,
		"standard_model": defaults.SmallModel,
		"hard_model":     defaults.LargeModel,
		"frontier_model": defaults.LargeModel,
	}
	if d.effectiveSupportsEffort() {
		fields["model"] = ""
		fields["routine_effort"] = defaults.SmallEffort
		fields["standard_effort"] = defaults.SmallEffort
		fields["hard_effort"] = defaults.LargeEffort
		fields["frontier_effort"] = defaults.LargeEffort
	}
	return fields
}

func (d AgentDefinition) reviewFields() map[string]string {
	var defaults AgentModelDefaults
	if d.Models != nil {
		defaults = d.Models.Defaults
	}
	if d.effectiveSupportsEffort() || argsContainPlaceholder(d.Args.Review, "{effort}") {
		return map[string]string{"model": defaults.ReviewModel, "effort": cmp.Or(defaults.ReviewEffort, "high")}
	}
	return map[string]string{"model": defaults.ReviewModel}
}

func collectModelDefaults(names []string, fields func(AgentDefinition) map[string]string) map[string]map[string]string {
	out := make(map[string]map[string]string, len(names))
	for _, name := range names {
		if def, ok := LookupAgent(name); ok {
			out[name] = fields(def)
		}
	}
	return out
}

func kanbanModelDefaults() map[string]map[string]string {
	return collectModelDefaults(AgentNames(), AgentDefinition.kanbanFields)
}

func reviewModelDefaults() map[string]map[string]string {
	return collectModelDefaults(ReviewAgentNames(), AgentDefinition.reviewFields)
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
	if expr, ok := strings.CutPrefix(match, "regex:"); ok {
		_, err := regexp.Compile(expr)
		return err
	}
	return nil
}
