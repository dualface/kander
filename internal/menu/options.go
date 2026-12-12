package menu

import (
	"errors"
	"strconv"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/terminal/builtin"
	"github.com/dualface/kander/v2/internal/terminal/direct"
	"strings"
)

// Choice is one selectable value in the options panel.
type Choice struct {
	Value string
	Label string
}

// ModelField is one editable field of "model and reasoning effort".
type ModelField struct {
	// Label is the full label used by the line-based menu, e.g. "kanban Codex model".
	Label string
	// Short is the short label used when nested under an agent option, e.g. "Codex model".
	Short string
	// Agent is the object this field belongs to (an agent on the execution side, a role on the review side),
	// and together with field it forms the deduplication key.
	Agent       string
	kind        string
	Prompt      string
	entry       map[string]string
	field       string
	get         func() string
	set         func(string)
	Placeholder string
	// reviewer is the agent a review field configures; Agent holds its role.
	reviewer string
	// emptyInherits marks a field whose stored empty value takes another value
	// instead of leaving the setting to the agent CLI, see Choices.
	emptyInherits bool
}

// Key uniquely identifies one config item. When two task scales or two review roles pick the same agent,
// they point at the very same config entry, which must appear only once in the UI.
func (f ModelField) Key() string { return f.Agent + "." + f.field }

// FieldName is the config key this field writes (model, effort, path, ...).
func (f ModelField) FieldName() string { return f.field }

// Kind is "kanban", "review", or "chat". Empty means kanban.
func (f ModelField) Kind() string {
	if f.kind == "" {
		return "kanban"
	}
	return f.kind
}

// Value returns the current value of the field; an empty string means the CLI default is used.
func (f ModelField) Value() string {
	if f.get != nil {
		return f.get()
	}
	return f.entry[f.field]
}

// Set writes the field.
func (f ModelField) Set(value string) {
	if f.set != nil {
		f.set(value)
		return
	}
	f.entry[f.field] = value
}

// Session carries the editable config of the options panel plus the one-shot environment probe results.
type Session struct {
	// Config is the config being edited; it does not reach disk before saving.
	Config *config.Config
	// Warnings are environment warnings raised while constructing the session; the caller decides how to display them.
	Warnings []ReportLine
	// Target is config.TargetScope (Global tab) or config.TargetOverlay (Project tab).
	Target string
	// OverlayLocation is the Project-tab read/write target, including when the file does not exist.
	OverlayLocation config.OverlayLocation
	// BasePath is the actual scope file in force, including KANDER_CONFIG.
	BasePath     string
	ScopeDirty   bool
	OverlayDirty bool

	existing        *config.Config
	scopeConfig     *config.Config
	scopeExisting   *config.Config
	scopeRaw        map[string]any
	overlayRaw      map[string]any
	overlayExisting map[string]any
	overlayDraft    bool
	agents          map[string]agentState
	exec            []Choice
	review          []Choice
	policy          sessionPolicy
	// modelMemory holds the latest model values per position and agent; it lives
	// and ends with the session.
	modelMemory map[modelMemoryKey]string
	// passing and passingOverlay hold what the selected agents of the Global and
	// the Project tab had before the selector reached them, until the user edits
	// their models or saves that tab.
	passing        map[positionAgent]priorModels
	passingOverlay map[positionAgent]priorOverlay
}

// NewSession probes agents and launchers, and prepares the editable config from existing.
// configValid means a schema-validated config already exists on disk.
func NewSession(existing *config.Config, configValid bool) (*Session, error) {
	session := &Session{existing: existing}
	var err error
	session.Warnings = CaptureReport(func() {
		err = session.prepare(configValid)
	})
	// A session is returned even on error, so the caller can still display the environment warnings collected so far.
	return session, err
}

func (s *Session) prepare(configValid bool) error {
	s.agents = findAgents(s.existing)
	labels := agentLabels()
	for name, state := range s.agents {
		if state.Path != "" && !agentUsable(state) {
			warning(config.Text(
				"menu.version_failed_unavailable_as_a_new_choice", labels[name], state.Path,
			))
		}
	}
	firstExecution := ""
	for _, name := range config.AgentNames() {
		state := s.agents[name]
		if labels[name] == "" {
			labels[name] = name
		}
		label := labels[name] + config.Text("menu.not_currently_installed")
		if agentUsable(state) {
			if firstExecution == "" {
				firstExecution = name
			}
			label = labels[name] + " (" + state.Version + ")"
		}
		// Unavailable agents remain selectable so their executable can be configured.
		s.exec = append(s.exec, Choice{Value: name, Label: label})
	}
	if firstExecution == "" && !s.existing.WelcomeComplete {
		return errors.New(config.Text("menu.no_usable_agent_found_install_a_built_in_agent"))
	}
	for _, name := range config.ReviewAgentNames() {
		if reviewerUsable(s.agents[name]) {
			s.review = append(s.review, Choice{Value: name, Label: labels[name] + " (" + reviewerState(s.agents[name]).Version + ")"})
		}
	}
	if len(s.review) == 0 && !s.existing.WelcomeComplete {
		return errors.New(config.Text(
			"menu.no_usable_reviewer_found_install_a_built_in_agent",
		))
	}

	cfg := config.DefaultConfig()
	cfg.Agents = config.CloneAgentHostSettings(s.existing.Agents)
	cfg.Ignored = s.existing.Ignored
	cfg.Models = copyModels(s.existing.Models)
	cfg.KanbanAgent = s.existing.KanbanAgent
	cfg.AgentLanguage = s.existing.AgentLanguage
	cfg.KanbanAgents = map[string]string{}
	for k, v := range s.existing.KanbanAgents {
		cfg.KanbanAgents[k] = v
	}
	cfg.ChatAgent = s.existing.ChatAgent
	if cfg.ChatAgent == "" {
		cfg.ChatAgent = cfg.KanbanAgents["hard"]
		if cfg.ChatAgent == "" {
			cfg.ChatAgent = s.existing.KanbanAgent
		}
	}
	// Before the welcome completes, a role whose agent is missing or known but not installed is
	// pointed at one that works. A role that names an agent this version does not know is
	// kept: a newer version wrote it, and only the user's own edit may replace it.
	replaceable := func(name string, usable func(string) bool) bool {
		return name == "" || (config.HasAgent(name) && !usable(name))
	}
	executionUsable := func(name string) bool { return agentUsable(s.agents[name]) }
	reviewerUsableByName := func(name string) bool { return reviewerUsable(s.agents[name]) }
	if !s.existing.WelcomeComplete {
		if replaceable(cfg.KanbanAgent, executionUsable) {
			cfg.KanbanAgent = firstExecution
		}
		// A scale that falls back takes an installed agent. kanban_agent may be the unknown
		// agent kept above, which no scale can start with.
		fallback := cfg.KanbanAgent
		if !executionUsable(fallback) {
			fallback = firstExecution
		}
		for _, tier := range config.ExecutionTiers {
			if replaceable(cfg.KanbanAgents[tier], executionUsable) {
				cfg.KanbanAgents[tier] = fallback
			}
		}
	}
	cfg.Reviewers = cloneReviewStages(s.existing.Reviewers)
	for _, scale := range config.TaskScales {
		if cfg.Reviewers[scale] == nil {
			cfg.Reviewers[scale] = map[string]string{}
		}
		for _, role := range config.ReviewRoles {
			previous := cfg.Reviewers[scale][role]
			if !s.existing.WelcomeComplete && replaceable(previous, reviewerUsableByName) {
				cfg.Reviewers[scale][role] = s.review[0].Value
			}
		}
	}
	copyScopeSections(cfg, s.existing)
	cfg.Launcher = s.existing.Launcher
	s.normalizeLauncher(cfg)
	cfg.ExtendedLaunchTimeouts = s.existing.ExtendedLaunchTimeouts
	cfg.TUI = s.existing.TUI
	cfg.ReviewStages = cloneReviewStages(s.existing.ReviewStages)
	cfg.ReviewMode = cloneStrings(s.existing.ReviewMode)
	if configValid {
		if stored := config.ConfiguredScopeLanguage(); stored != "" {
			cfg.Language = stored
		} else {
			cfg.Language = config.ResolveScopeLanguage()
		}
	} else {
		cfg.Language = config.ResolveScopeLanguage()
	}
	// Build the scope buffer from its explicit language or CLI/env fallback.
	// loadOverlayContext selects the merged buffer for a project install.
	// Callers bind the UI language after they accept this session.
	s.Config = cfg
	s.initOverlayState()
	return s.loadOverlayContext()
}

// RefreshCopy re-translates cached agent labels after the UI language changes.
// Sessions built without a probe keep their existing labels.
func (s *Session) RefreshCopy() {
	if s == nil || s.agents == nil {
		return
	}
	labels := agentLabels()
	for i, choice := range s.exec {
		name := choice.Value
		label := labels[name]
		if label == "" {
			label = name
		}
		state := s.agents[name]
		if agentUsable(state) {
			s.exec[i].Label = label + " (" + state.Version + ")"
			continue
		}
		s.exec[i].Label = label + config.Text("menu.not_currently_installed")
	}
	for i, choice := range s.review {
		name := choice.Value
		label := labels[name]
		if label == "" {
			label = name
		}
		if reviewerUsable(s.agents[name]) {
			s.review[i].Label = label + " (" + reviewerState(s.agents[name]).Version + ")"
		}
	}
}

func (s *Session) normalizeLauncher(cfg *config.Config) {
	if s.existing.WelcomeComplete {
		return
	}
	switch {
	case isWindowsOS() && (cfg.Launcher == builtin.Tmux || cfg.Launcher == builtin.TmuxSession):
		cfg.Launcher = direct.Console
		warning(config.Text(
			"menu.windows_does_not_support_tmux_using_console",
		))
	case (cfg.Launcher == builtin.Tmux || cfg.Launcher == builtin.TmuxSession) && lookPath(builtin.TmuxExecutable) == "":
		cfg.Launcher = direct.Foreground
		warning(config.Text(
			"menu.tmux_is_not_installed_using_foreground_the_launcher_menu",
		))
	// On POSIX auto holds as long as tmux exists, so a missing herdr must not
	// rewrite it; on Windows auto lands only on herdr-core or herdr, so it is
	// rewritten when both are missing.
	case lookPath(builtin.HerdrExecutable) == "" && (cfg.Launcher == builtin.Herdr ||
		(cfg.Launcher == "auto" && isWindowsOS() && !herdrCoreInstalled())):
		switch {
		case isWindowsOS():
			cfg.Launcher = direct.Console
		case lookPath(builtin.TmuxExecutable) != "":
			cfg.Launcher = builtin.Tmux
		default:
			cfg.Launcher = direct.Foreground
		}
		warning(config.Text(
			"menu.herdr_is_not_installed_using", cfg.Launcher,
		))
	}
}

// ExecutionChoices returns the execution agents currently available.
func (s *Session) ExecutionChoices() []Choice {
	return append([]Choice{}, s.exec...)
}

// ExecutionChoicesFor prepends the current value to the available list, so a configured but unavailable agent is not silently replaced.
func (s *Session) ExecutionChoicesFor(current string) []Choice {
	return choicesWithCurrent(s.exec, current)
}

// ReviewerChoicesFor returns the candidate reviewers for one review role.
func (s *Session) ReviewerChoicesFor(current string) []Choice {
	return choicesWithCurrent(s.review, current)
}

// SetExecutionAgent sets the execution agent of one task scale (large/small).
// A change of agent also sets that scale's model fields, see switchedModels. An
// agent that is switched away from unedited and unsaved gets back what it had. On
// the Project tab the choice is written as an override and the model fields are
// copied into the overlay so they stop showing as inherited globals; any other
// agent that is switched away from loses its overrides of that scale.
func (s *Session) SetExecutionAgent(scale, agent string) {
	prev := ""
	if s.Config != nil && s.Config.KanbanAgents != nil {
		prev = s.Config.KanbanAgents[scale]
	}
	beforeTiers := s.snapshotExecutionTiers()
	position := modelPosition{kind: "kanban", scale: scale}
	switched := prev != agent
	var picked modelPair
	if switched {
		s.rememberShownModels(position, prev, s.savedModels(position, prev))
		picked = s.switchedModels(position, agent)
	}
	s.Config.KanbanAgents[scale] = agent
	// kanban_agent is the legacy mirror of the hard tier: it follows an edit of the
	// hard tier only while it names a known agent and still equals the value being
	// replaced. A value that differs, or a reference to an agent this version does
	// not know, is not the user's edit and stays as written.
	mirrorLegacy := scale == "hard" && (s.Config.KanbanAgent == "" || s.Config.KanbanAgent == prev && config.HasAgent(prev))
	if mirrorLegacy {
		s.Config.KanbanAgent = agent
	}
	if !s.EditingOverlay() {
		s.noteOverride([]string{"kanban_agents", scale}, agent)
		if mirrorLegacy {
			s.noteOverride([]string{"kanban_agent"}, agent)
		}
		if !switched {
			return
		}
		s.moveSelector(position, prev, agent)
		for _, field := range s.ExecutionModelFieldsFor(scale) {
			// An unchanged value stays as stored, so no empty effort key appears.
			if value := picked.forField(field.field); value != field.Value() {
				field.Set(value)
				s.writeModelOverride(field, value)
			}
		}
		return
	}
	pin := func(candidate map[string]any) {
		config.OverlaySet(candidate, agent, "kanban_agents", scale)
		if mirrorLegacy {
			config.OverlaySet(candidate, agent, "kanban_agent")
		}
		s.preserveSiblingExecutionTiers(candidate, scale, beforeTiers)
	}
	if !switched || !s.takeBackOverlay(position, prev, pin) {
		leave := func(candidate map[string]any) {
			// An agent this version does not know keeps its model overrides.
			if prev != "" && switched && config.HasAgent(prev) {
				deleteKanbanScaleModelKeys(candidate, prev, scale)
			}
			pin(candidate)
		}
		// An invalid draft takes the switch too, or the selector would jump back.
		if err := s.applyOverlayEdit(leave); err != nil {
			s.keepOverlayDraft(leave)
		}
	}
	if switched {
		s.holdOverlay(position, agent)
	}
	for _, field := range s.ExecutionModelFieldsFor(scale) {
		value := field.Value()
		if switched {
			value = picked.forField(field.field)
		}
		s.writeModelOverride(field, value)
	}
}

// SetReviewer changes a role's reviewer and sets the role's model fields at that
// scale, see switchedModels. The old values belong to the old reviewer and would
// otherwise be misattributed.
func (s *Session) SetReviewer(scale, role, agent string) {
	previous := config.ReviewerFor(s.Config, scale, role)
	if previous == agent {
		return
	}
	position := modelPosition{kind: "review", scale: scale, role: role}
	model, effort := config.ReviewModelFor(s.Config, previous, role, scale)
	s.rememberShownModels(position, previous, modelPair{model, effort})
	picked := s.switchedModels(position, agent)
	if role == config.CombinedReviewRole {
		s.setCombinedReviewSelection(scale, agent, picked.model, picked.effort)
		return
	}
	if s.Config.Reviewers == nil {
		s.Config.Reviewers = map[string]map[string]string{}
	}
	if s.Config.Reviewers[scale] == nil {
		s.Config.Reviewers[scale] = map[string]string{}
	}
	s.Config.Reviewers[scale][role] = agent
	if s.EditingOverlay() {
		s.expandOverlayReviewers()
	}
	s.noteOverride([]string{"reviewers", scale, role}, agent)
	s.setReviewRoleSelection(role, scale, agent, picked.model, picked.effort)
}

// SetReviewMode sets whether the reviews of one task scale run PMQA and Security separately or
// as one combined review. Like the reviewers it is client configuration and never project
// policy: the Project tab writes it to the overlay.
func (s *Session) SetReviewMode(scale, mode string) {
	if mode == config.ReviewModeCombined && config.ReviewModeFor(s.Config, scale) != mode && s.Config.CombinedReview[scale]["agent"] == "" {
		// Save the selection the combined form will display. Loading an old
		// combined configuration still keeps the legacy reviewer checks.
		reviewer := config.ReviewerFor(s.Config, scale, config.CombinedReviewRole)
		model, effort := config.ReviewModelFor(s.Config, reviewer, config.CombinedReviewRole, scale)
		s.setCombinedReviewSelection(scale, reviewer, model, effort)
	}
	if s.Config.ReviewMode == nil {
		s.Config.ReviewMode = config.DefaultReviewMode()
	}
	s.Config.ReviewMode[scale] = mode
	s.noteOverride([]string{"review_mode", scale}, mode)
}

// SetReviewStage sets the stage policy of one review role for one task scale.
func (s *Session) SetReviewStage(scale, role, mode string) {
	if s.policyEdit(func(cfg *config.Config) { setReviewStage(cfg, scale, role, mode) }) {
		return
	}
	setReviewStage(s.Config, scale, role, mode)
	if s.EditingOverlay() {
		s.expandOverlayReviewStages()
	}
	s.noteOverride([]string{"review_stages", scale, role}, mode)
}

// SetLanguage sets the default output language and applies it immediately.
func (s *Session) SetLanguage(language string) {
	s.Config.Language = language
	s.noteOverride([]string{"language"}, language)
	config.BindConfigLanguage(s.Config)
}

// SetAgentLanguage sets the language the agent uses when talking to the user.
func (s *Session) SetAgentLanguage(language string) {
	if s.policyEdit(func(cfg *config.Config) { cfg.AgentLanguage = strings.TrimSpace(language) }) {
		return
	}
	s.Config.AgentLanguage = strings.TrimSpace(language)
	s.noteOverride([]string{"agent_language"}, s.Config.AgentLanguage)
}

// SetLauncher sets the launcher.
func (s *Session) SetLauncher(launcher string) {
	s.Config.Launcher = launcher
	s.noteOverride([]string{"launcher"}, launcher)
}

// SetExtendedLaunchTimeouts turns the extended launch-time waits on or off.
func (s *Session) SetExtendedLaunchTimeouts(on bool) {
	s.Config.ExtendedLaunchTimeouts = on
	s.noteOverride([]string{"extended_launch_timeouts"}, on)
}

// SetExecutorCodeMode turns Code Mode of the claude executors this host starts
// on or off. It is a host setting the project overlay cannot hold, so only the
// Global tab edits it; on the Project tab the call changes nothing.
func (s *Session) SetExecutorCodeMode(on bool) {
	if s.EditingOverlay() {
		return
	}
	config.SetExecutorCodeMode(s.Config, on)
	s.noteOverride([]string{"agents", config.CodeModeAgent, "executor_code_mode"}, on)
}

// LauncherInstallValue is the value of the "install tmux" item in the launcher list.
const LauncherInstallValue = "install-tmux"

// LauncherChoices returns the launchers available on the current platform, plus the install item when tmux is missing.
func (s *Session) LauncherChoices() []Choice {
	if isWindowsOS() {
		return windowsLauncherChoices(s.Config)
	}
	foreground := Choice{Value: direct.Foreground, Label: config.Text("menu.foreground_in_this_terminal")}
	choices := []Choice{autoLauncherChoice()}
	if lookPath(builtin.TmuxExecutable) != "" {
		choices = append(choices, tmuxLauncherChoices()...)
		choices = append(choices, herdrLauncherChoices(s.Config)...)
		choices = append(choices, luvusLauncherChoices(s.Config)...)
		choices = append(choices, herdrCoreLauncherChoices(s.Config)...)
		choices = append(choices, definitionLauncherChoices()...)
		return append(choices, foreground)
	}
	unavailable := config.Text("menu.not_currently_installed")
	for _, item := range tmuxLauncherChoices() {
		if s.Config.Launcher == item.Value {
			choices = append(choices, Choice{Value: item.Value, Label: item.Label + unavailable})
		}
	}
	choices = append(choices, herdrLauncherChoices(s.Config)...)
	choices = append(choices, luvusLauncherChoices(s.Config)...)
	choices = append(choices, herdrCoreLauncherChoices(s.Config)...)
	choices = append(choices, definitionLauncherChoices()...)
	return append(choices, foreground, Choice{
		Value: LauncherInstallValue,
		Label: config.Text("menu.install_tmux_and_use_a_new_window"),
	})
}

// TmuxModeChoices returns the two tmux launchers available once tmux is installed.
func (s *Session) TmuxModeChoices() []Choice {
	return tmuxLauncherChoices()
}

// InstallTmux installs tmux through the system package manager. It takes over the current terminal, so the TUI must suspend the screen first.
func (s *Session) InstallTmux() ([]ReportLine, bool) {
	installed := false
	lines := CaptureReport(func() {
		installed = installTmux()
	})
	return lines, installed
}

// ReviewStageChoices returns the candidate review stage policies.
func (s *Session) ReviewStageChoices() []Choice {
	return reviewStageChoices()
}

// LanguageChoices returns the candidate default languages.
func (s *Session) LanguageChoices() []Choice {
	return languageChoices()
}

// AgentLanguageChoices returns the fixed agent communication languages, plus the
// current stored value when it is not in that list.
func (s *Session) AgentLanguageChoices() []Choice {
	return agentLanguageChoices(s.Config.AgentLanguage)
}

// ModelFields builds the editable model fields for the execution agents and reviewers actually in use.
func (s *Session) ModelFields() []ModelField {
	return append(s.ExecutionModelFields(), s.ReviewModelFields()...)
}

// kanbanModelField builds one model field on the execution side.
func (s *Session) kanbanModelField(agent, field, label, short, prompt string) ModelField {
	return ModelField{
		Label:  label,
		Short:  short,
		Agent:  agent,
		Prompt: prompt,
		entry:  s.Config.Models.Kanban[agent],
		field:  field,
	}
}

// ExecutionModelFieldsFor returns the model fields of the agent currently selected for one task scale (large/small).
// Model and reasoning effort are stored per scale, so large and small tasks each keep their own
// independently editable values even when they select the same agent. An agent whose start template
// takes no {model} has no model field.
func (s *Session) ExecutionModelFieldsFor(scale string) []ModelField {
	agent := s.Config.KanbanAgents[scale]
	// An agent this version does not know has no model settings to edit here; its
	// entry stays in the file as written.
	if agent == "" || !config.HasAgent(agent) {
		return nil
	}
	// When a legacy config only has the shared model key, the scale models are filled in with the same concrete value,
	// so the UI never shows a field that looks empty but actually has a value.
	if entry := s.Config.Models.Kanban[agent]; entry != nil {
		if entry[scale+"_model"] == "" && entry["model"] != "" {
			entry[scale+"_model"] = entry["model"]
		}
	}
	label := agentLabels()[agent]
	if label == "" {
		label = agent
	}
	if s.Config.Models.Kanban[agent] == nil {
		s.Config.Models.Kanban[agent] = map[string]string{}
	}
	scaleLabel := config.Text("tiers.model_" + scale)
	var fields []ModelField
	if config.ExecutionTakesModel(agent) {
		fields = append(fields, s.kanbanModelField(agent, scale+"_model",
			config.Text("menu.kanban_model", label, scaleLabel),
			config.Text("menu.field_model"),
			config.Text("menu.full_model_id_for_s", scaleLabel)))
	}
	if !config.AgentSupportsEffort(agent) {
		return fields
	}
	return append(fields, s.kanbanModelField(agent, scale+"_effort",
		config.Text("menu.kanban_reasoning_effort", label, scaleLabel),
		config.Text("menu.field_effort"),
		config.Text("menu.reasoning_effort_for_s", scaleLabel)))
}

// ExecutionModelFields is the flattened, order-preserving deduplication of the per-tier fields, for the line-based menu.
func (s *Session) ExecutionModelFields() []ModelField {
	var out []ModelField
	seen := map[string]struct{}{}
	for _, tier := range config.ExecutionTierDisplayOrder {
		for _, field := range s.ExecutionModelFieldsFor(tier) {
			if _, ok := seen[field.Key()]; ok {
				continue
			}
			seen[field.Key()] = struct{}{}
			out = append(out, field)
		}
	}
	return out
}

// SetChatAgent sets the TUI chat execution agent. A change of agent also sets
// the Chat model fields, see switchedModels, and gives an agent that is switched
// away from unedited and unsaved back what it had. Project edits write chat_agent,
// and a model field only where it differs from the inherited value.
func (s *Session) SetChatAgent(agent string) {
	if s == nil || s.Config == nil {
		return
	}
	previous := config.ChatAgentFor(s.Config)
	position := modelPosition{kind: "chat"}
	switched := previous != agent
	if switched {
		_, model, effort := config.ResolveChat(s.Config)
		s.rememberShownModels(position, previous, modelPair{model, effort})
	}
	// Pick before materializing: the entry filled there holds the large execution
	// values, which are not saved Chat values.
	var picked modelPair
	if switched {
		// What the switch to a passed agent wrote must not decide what the new
		// agent has saved: without a models.chat section in config.json, one
		// Project Chat override ends the derived entries of every other agent.
		if s.EditingOverlay() {
			s.takeBackOverlay(position, previous, nil)
		}
		picked = s.switchedModels(position, agent)
		if s.EditingOverlay() {
			s.holdOverlay(position, agent)
		} else {
			s.moveSelector(position, previous, agent)
		}
	}
	s.materializeChatEntry(agent)
	s.Config.ChatAgent = agent
	s.noteOverride([]string{"chat_agent"}, agent)
	if switched {
		s.applyChatModels(picked)
	}
}

func (s *Session) materializeChatEntry(agent string) {
	if s == nil || s.Config == nil || agent == "" {
		return
	}
	config.EnsureChatEntry(s.Config, agent)
}

// ChatModelFieldsFor returns the model fields of the current Chat Agent, without
// the model field when its start template takes no {model}.
func (s *Session) ChatModelFieldsFor() []ModelField {
	if s == nil || s.Config == nil {
		return nil
	}
	agent := s.Config.ChatAgent
	if agent == "" {
		agent = s.Config.KanbanAgents["hard"]
	}
	if agent == "" || !config.HasAgent(agent) {
		return nil
	}
	s.materializeChatEntry(agent)
	label := agentLabels()[agent]
	if label == "" {
		label = agent
	}
	var fields []ModelField
	if config.ExecutionTakesModel(agent) {
		fields = append(fields, ModelField{
			Label:  config.Text("menu.chat_model"),
			Short:  config.Text("menu.field_model"),
			Agent:  agent,
			kind:   "chat",
			Prompt: config.Text("menu.full_model_id_for_s", label),
			entry:  s.Config.Models.Chat[agent],
			field:  "model",
		})
	}
	if !config.AgentSupportsEffort(agent) {
		return fields
	}
	return append(fields, ModelField{
		Label:  config.Text("menu.chat_effort"),
		Short:  config.Text("menu.field_effort"),
		Agent:  agent,
		kind:   "chat",
		Prompt: config.Text("menu.reasoning_effort_for", label),
		entry:  s.Config.Models.Chat[agent],
		field:  "effort",
	})
}

// ReviewModelFieldsFor returns the model fields of one review role at one task scale.
// Fields display the runtime values for the selected reviewer. Stored overrides
// owned by another agent remain unchanged until the selection is edited.
func (s *Session) ReviewModelFieldsFor(role, scale string) []ModelField {
	reviewer := config.ReviewerFor(s.Config, scale, role)
	if reviewer == "" || !config.HasAgent(reviewer) {
		return nil
	}
	entry := s.seedReviewRole(role, scale, reviewer)
	scaleLabel := config.Text("menu.large_task")
	if scale == "small" {
		scaleLabel = config.Text("menu.small_task")
	}
	fields := []ModelField{{
		Label:    config.Text("menu.review_model", role) + " (" + scaleLabel + ")",
		Short:    config.Text("menu.field_model"),
		Agent:    role,
		reviewer: reviewer,
		kind:     "review",
		Prompt:   config.Text("menu.which_model_should_use", role),
		entry:    entry,
		field:    scale + "_model",
		// An empty role model inherits the reviewer's model, which is the CLI
		// default only when that model is empty too.
		emptyInherits: s.Config.Models.Review[reviewer]["model"] != "",
	}}
	if !config.ReviewModelSupportsEffort(s.Config, reviewer) {
		return fields
	}
	return append(fields, ModelField{
		Label:    config.Text("menu.review_reasoning_effort", role) + " (" + scaleLabel + ")",
		Short:    config.Text("menu.field_effort"),
		Agent:    role,
		reviewer: reviewer,
		kind:     "review",
		Prompt:   config.Text("menu.reasoning_effort_for", role),
		entry:    entry,
		field:    scale + "_effort",
		// An empty role effort inherits the reviewer's effort, and the review
		// runner replaces an empty one, so it never means the CLI default.
		emptyInherits: true,
	})
}

// seedReviewRole presents the same effective values used by the review runner.
func (s *Session) seedReviewRole(role, scale, reviewer string) map[string]string {
	if role == config.CombinedReviewRole {
		model, effort := config.ReviewModelFor(s.Config, reviewer, role, scale)
		return map[string]string{scale + "_model": model, scale + "_effort": effort}
	}
	entry := s.Config.Models.ReviewRoles[role]
	if entry == nil {
		entry = map[string]string{}
		s.Config.Models.ReviewRoles[role] = entry
	}
	model, effort := config.ReviewModelFor(s.Config, reviewer, role, scale)
	if owner := entry[scale+"_agent"]; owner != "" && owner != reviewer {
		// Presentation must not relabel another agent's stored values on Save.
		return map[string]string{scale + "_model": model, scale + "_effort": effort}
	}
	entry[scale+"_model"] = model
	entry[scale+"_effort"] = effort
	return entry
}

// ReviewModelFields is the flattened, order-preserving deduplication of the per-role fields, for the line-based menu.
func (s *Session) ReviewModelFields() []ModelField {
	var out []ModelField
	seen := map[string]struct{}{}
	for _, role := range config.ReviewRoles {
		for _, scale := range config.TaskScales {
			for _, field := range s.ReviewModelFieldsFor(role, scale) {
				if _, ok := seen[field.Key()]; ok {
					continue
				}
				seen[field.Key()] = struct{}{}
				out = append(out, field)
			}
		}
	}
	return out
}

// Finish wraps up before saving: it reports how the rules were installed and marks initialization complete.
func (s *Session) Finish() ([]ReportLine, error) {
	var err error
	lines := CaptureReport(func() {
		err = s.finish()
	})
	return lines, err
}

func (s *Session) finish() error {
	note(config.Text(
		"menu.note_kanban_start_uses_the_agent_s_no_confirmation",
	))
	if !s.EditingOverlay() {
		s.Config.WelcomeComplete = true
	}
	return nil
}

// Save writes the active tab: scope config.json or the project overlay. A
// successful save scans this host again, so the agents and launchers the
// worker reports follow the new configuration.
func (s *Session) Save() (path string, err error) {
	defer func() {
		if err == nil {
			refreshHostScan()
		}
	}()
	if s.EditingOverlay() {
		return s.saveOverlay()
	}
	return s.saveScope()
}

// Summary returns the "current configuration" overview shown in the menu title and at the top of the panel.
func (s *Session) Summary() []string {
	cfg := s.Config
	lines := []string{config.Text("menu.current_configuration")}
	for _, agent := range config.KanbanAgentsInUse(cfg) {
		entry := cfg.Models.Kanban[agent]
		lines = append(lines, "  kanban "+agent+": "+config.FormatKanbanModelSummary(s.Config, agent, entry))
	}
	seen := map[string]struct{}{}
	for _, scale := range config.TaskScales {
		for _, role := range config.ReviewRoles {
			reviewer := config.ReviewerFor(cfg, scale, role)
			if _, ok := seen[reviewer]; ok {
				continue
			}
			seen[reviewer] = struct{}{}
			entry := cfg.Models.Review[reviewer]
			lines = append(lines, "  review "+reviewer+": "+config.FormatReviewModelSummary(entry))
		}
	}
	return lines
}

func modelFieldValueLabel(value string) string {
	if value == "" {
		return config.Text("config.cli_default")
	}
	return value
}

func choiceLabelFor(choices []Choice, value string) string {
	for _, item := range choices {
		if item.Value == value {
			return item.Label
		}
	}
	return value
}

func indexLabel(index int) string {
	return strconv.Itoa(index + 1)
}

// NewSessionForTest builds a session that skips environment probing; it is for tests only.
// The candidate agents are simply every value the schema allows, and no agent executable is invoked.
func NewSessionForTest(existing *config.Config) (*Session, error) {
	session := &Session{existing: existing}
	labels := agentLabels()
	for _, name := range config.AgentNames() {
		session.exec = append(session.exec, Choice{Value: name, Label: labels[name]})
	}
	for _, name := range config.ReviewAgentNames() {
		session.review = append(session.review, Choice{Value: name, Label: labels[name]})
	}
	cfg := config.DefaultConfig()
	cfg.Agents = config.CloneAgentHostSettings(existing.Agents)
	cfg.Ignored = existing.Ignored
	cfg.Models = copyModels(existing.Models)
	cfg.KanbanAgent = existing.KanbanAgent
	cfg.KanbanAgents = cloneStrings(existing.KanbanAgents)
	cfg.ChatAgent = existing.ChatAgent
	if cfg.ChatAgent == "" {
		cfg.ChatAgent = cfg.KanbanAgents["hard"]
		if cfg.ChatAgent == "" {
			cfg.ChatAgent = existing.KanbanAgent
		}
	}
	cfg.Reviewers = cloneReviewStages(existing.Reviewers)
	cfg.ReviewStages = cloneReviewStages(existing.ReviewStages)
	cfg.ReviewMode = cloneStrings(existing.ReviewMode)
	copyScopeSections(cfg, existing)
	cfg.Launcher = existing.Launcher
	cfg.ExtendedLaunchTimeouts = existing.ExtendedLaunchTimeouts
	cfg.TUI = existing.TUI
	cfg.Language = existing.Language
	cfg.AgentLanguage = existing.AgentLanguage
	session.Config = cfg
	session.initOverlayState()
	if path, err := config.ConfigPath(); err == nil {
		session.BasePath = path
	}
	return session, nil
}

// copyScopeSections carries the sections that Options has no page for, or that it
// edits only through a setter, from the loaded scope file into a new edit buffer.
// The buffer starts from config.DefaultConfig, so a section left out here is saved
// as empty or default: the omitzero server, project, and host sections vanish from
// the file, and git and issue fall back to their defaults. Every buffer builder
// calls this one function, so the list cannot drift between them. The sections hold
// plain strings only, so a value copy shares nothing with src.
func copyScopeSections(dst, src *config.Config) {
	if src.CombinedReview != nil {
		dst.CombinedReview = cloneReviewStages(src.CombinedReview)
	}
	dst.Server = src.Server
	dst.Project = src.Project
	dst.Host = src.Host
	dst.Git = src.Git
	dst.Issue = src.Issue
}

func cloneStrings(src map[string]string) map[string]string {
	out := make(map[string]string, len(src))
	for k, v := range src {
		out[k] = v
	}
	return out
}

func cloneReviewStages(src map[string]map[string]string) map[string]map[string]string {
	out := make(map[string]map[string]string, len(src))
	for scale, roles := range src {
		out[scale] = cloneStrings(roles)
	}
	return out
}
