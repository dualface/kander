package menu

import (
	"errors"
	"maps"
	"strings"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/terminal/builtin"
	"github.com/dualface/kander/v2/internal/terminal/direct"
)

type Choice struct {
	Value string
	Label string
}

type ModelField struct {
	Label string

	Short string

	Agent       string
	kind        string
	Prompt      string
	entry       map[string]string
	field       string
	get         func() string
	set         func(string)
	Placeholder string

	reviewer string

	emptyInherits bool
}

func (f ModelField) Key() string {
	if f.kind == "orchestrator" {
		return "orchestrator:" + f.Agent + "." + f.field
	}
	return f.Agent + "." + f.field
}

func (f ModelField) FieldName() string { return f.field }

func (f ModelField) Kind() string {
	if f.kind == "" {
		return "kanban"
	}
	return f.kind
}

func (f ModelField) Value() string {
	if f.get != nil {
		return f.get()
	}
	return f.entry[f.field]
}

func (f ModelField) Set(value string) {
	if f.set != nil {
		f.set(value)
		return
	}
	f.entry[f.field] = value
}

type Session struct {
	Config *config.Config

	Warnings []ReportLine

	Target string

	OverlayLocation config.OverlayLocation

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

	modelMemory map[modelMemoryKey]string

	passing        map[positionAgent]priorModels
	passingOverlay map[positionAgent]priorOverlay
}

func NewSession(existing *config.Config, configValid bool) (*Session, error) {
	session := &Session{existing: existing}
	var err error
	session.Warnings = CaptureReport(func() {
		err = session.prepare(configValid)
	})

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

	cfg := cloneSessionConfig(s.existing)

	replaceable := func(name string, usable func(string) bool) bool {
		return name == "" || (config.HasAgent(name) && !usable(name))
	}
	executionUsable := func(name string) bool { return agentUsable(s.agents[name]) }
	reviewerUsableByName := func(name string) bool { return reviewerUsable(s.agents[name]) }
	if !s.existing.WelcomeComplete {
		if replaceable(cfg.KanbanAgent, executionUsable) {
			cfg.KanbanAgent = firstExecution
		}

		fallback := cfg.KanbanAgent
		if !executionUsable(fallback) {
			fallback = firstExecution
		}
		for _, tier := range config.ExecutionTiers {
			if replaceable(cfg.KanbanAgents[tier], executionUsable) {
				cfg.KanbanAgents[tier] = fallback
			}
		}
		if replaceable(cfg.OrchestratorAgent, executionUsable) {
			cfg.OrchestratorAgent = cfg.KanbanAgents["hard"]
			if !executionUsable(cfg.OrchestratorAgent) {
				cfg.OrchestratorAgent = fallback
			}
		}
	}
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
	s.normalizeLauncher(cfg)
	if configValid {
		if stored := config.ConfiguredScopeLanguage(); stored != "" {
			cfg.Language = stored
		} else {
			cfg.Language = config.ResolveScopeLanguage()
		}
	} else {
		cfg.Language = config.ResolveScopeLanguage()
	}

	s.Config = cfg
	s.initOverlayState()
	return s.loadOverlayContext()
}

func agentDisplayName(labels map[string]string, name string) string {
	if label := labels[name]; label != "" {
		return label
	}
	return name
}

func execChoiceLabel(labels map[string]string, name string, state agentState) string {
	label := agentDisplayName(labels, name)
	if agentUsable(state) {
		return label + " (" + state.Version + ")"
	}
	return label + config.Text("menu.not_currently_installed")
}

func (s *Session) RefreshCopy() {
	if s == nil || s.agents == nil {
		return
	}
	labels := agentLabels()
	for i, choice := range s.exec {
		s.exec[i].Label = execChoiceLabel(labels, choice.Value, s.agents[choice.Value])
	}
	for i, choice := range s.review {
		if reviewerUsable(s.agents[choice.Value]) {
			s.review[i].Label = agentDisplayName(labels, choice.Value) + " (" + reviewerState(s.agents[choice.Value]).Version + ")"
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

func (s *Session) ExecutionChoices() []Choice {
	return append([]Choice{}, s.exec...)
}

func (s *Session) ExecutionChoicesFor(current string) []Choice {
	return choicesWithCurrent(s.exec, current)
}

func (s *Session) ReviewerChoicesFor(current string) []Choice {
	return choicesWithCurrent(s.review, current)
}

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

			if prev != "" && switched && config.HasAgent(prev) {
				deleteKanbanScaleModelKeys(candidate, prev, scale)
			}
			pin(candidate)
		}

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
		expandReviewersOverlay(s.overlayRaw)
	}
	s.noteOverride([]string{"reviewers", scale, role}, agent)
	s.setReviewRoleSelection(role, scale, agent, picked.model, picked.effort)
}

func (s *Session) SetReviewMode(scale, mode string) {
	if mode == config.ReviewModeCombined && config.ReviewModeFor(s.Config, scale) != mode && s.Config.CombinedReview[scale]["agent"] == "" {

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

func (s *Session) SetReviewStage(scale, role, mode string) {
	if s.policyEdit(func(cfg *config.Config) { setReviewStage(cfg, scale, role, mode) }) {
		return
	}
	setReviewStage(s.Config, scale, role, mode)
	if s.EditingOverlay() {
		expandReviewStagesOverlay(s.overlayRaw)
	}
	s.noteOverride([]string{"review_stages", scale, role}, mode)
}

func (s *Session) SetLanguage(language string) {
	s.Config.Language = language
	s.noteOverride([]string{"language"}, language)
	config.BindConfigLanguage(s.Config)
}

func (s *Session) SetAgentLanguage(language string) {
	if s.policyEdit(func(cfg *config.Config) { cfg.AgentLanguage = strings.TrimSpace(language) }) {
		return
	}
	s.Config.AgentLanguage = strings.TrimSpace(language)
	s.noteOverride([]string{"agent_language"}, s.Config.AgentLanguage)
}

func (s *Session) SetLauncher(launcher string) {
	s.Config.Launcher = launcher
	s.noteOverride([]string{"launcher"}, launcher)
}

func (s *Session) SetExtendedLaunchTimeouts(on bool) {
	s.Config.ExtendedLaunchTimeouts = on
	s.noteOverride([]string{"extended_launch_timeouts"}, on)
}

func (s *Session) SetExecutorCodeMode(on bool) {
	if s.EditingOverlay() {
		return
	}
	config.SetExecutorCodeMode(s.Config, on)
	s.noteOverride([]string{"agents", config.CodeModeAgent, "executor_code_mode"}, on)
}

const LauncherInstallValue = "install-tmux"

func (s *Session) LauncherChoices() []Choice {
	if isWindowsOS() {
		return windowsLauncherChoices(s.Config)
	}
	foreground := Choice{Value: direct.Foreground, Label: config.Text("menu.foreground_in_this_terminal")}
	choices := []Choice{autoLauncherChoice()}
	hasTmux := lookPath(builtin.TmuxExecutable) != ""
	if hasTmux {
		choices = append(choices, tmuxLauncherChoices()...)
	} else {
		unavailable := config.Text("menu.not_currently_installed")
		for _, item := range tmuxLauncherChoices() {
			if s.Config.Launcher == item.Value {
				choices = append(choices, Choice{Value: item.Value, Label: item.Label + unavailable})
			}
		}
	}
	choices = append(choices, herdrLauncherChoices(s.Config)...)
	choices = append(choices, luvusLauncherChoices(s.Config)...)
	choices = append(choices, herdrCoreLauncherChoices(s.Config)...)
	choices = append(choices, definitionLauncherChoices()...)
	choices = append(choices, foreground)
	if !hasTmux {
		choices = append(choices, Choice{Value: LauncherInstallValue, Label: config.Text("menu.install_tmux_and_use_a_new_window")})
	}
	return choices
}

func (s *Session) InstallTmux() ([]ReportLine, bool) {
	installed := false
	lines := CaptureReport(func() {
		installed = installTmux()
	})
	return lines, installed
}

func (s *Session) LanguageChoices() []Choice {
	return languageChoices()
}

func (s *Session) AgentLanguageChoices() []Choice {
	return agentLanguageChoices(s.Config.AgentLanguage)
}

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

func (s *Session) ExecutionModelFieldsFor(scale string) []ModelField {
	agent := s.Config.KanbanAgents[scale]

	if agent == "" || !config.HasAgent(agent) {
		return nil
	}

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

	var picked modelPair
	if switched {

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

func (s *Session) SetOrchestratorAgent(agent string) {
	if s == nil || s.Config == nil {
		return
	}
	previous := config.OrchestratorAgentFor(s.Config)
	position := modelPosition{kind: "orchestrator"}
	switched := previous != agent
	if switched {
		_, model, effort := config.ResolveOrchestrator(s.Config)
		s.rememberShownModels(position, previous, modelPair{model, effort})
	}
	var picked modelPair
	if switched {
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
	s.materializeOrchestratorEntry(agent)
	s.Config.OrchestratorAgent = agent
	s.noteOverride([]string{"orchestrator_agent"}, agent)
	if switched {
		s.applyOrchestratorModels(picked)
	}
}

func (s *Session) materializeOrchestratorEntry(agent string) {
	if s == nil || s.Config == nil || agent == "" {
		return
	}
	config.EnsureOrchestratorEntry(s.Config, agent)
}

func (s *Session) OrchestratorModelFieldsFor() []ModelField {
	if s == nil || s.Config == nil {
		return nil
	}
	agent := config.OrchestratorAgentFor(s.Config)
	if agent == "" || !config.HasAgent(agent) {
		return nil
	}
	s.materializeOrchestratorEntry(agent)
	label := agentLabels()[agent]
	if label == "" {
		label = agent
	}
	var fields []ModelField
	if config.ExecutionTakesModel(agent) {
		fields = append(fields, ModelField{
			Label:  config.Text("menu.orchestrator_model"),
			Short:  config.Text("menu.field_model"),
			Agent:  agent,
			kind:   "orchestrator",
			Prompt: config.Text("menu.full_model_id_for_s", label),
			entry:  s.Config.Models.Orchestrator[agent],
			field:  "model",
		})
	}
	if !config.AgentSupportsEffort(agent) {
		return fields
	}
	return append(fields, ModelField{
		Label:  config.Text("menu.orchestrator_effort"),
		Short:  config.Text("menu.field_effort"),
		Agent:  agent,
		kind:   "orchestrator",
		Prompt: config.Text("menu.reasoning_effort_for", label),
		entry:  s.Config.Models.Orchestrator[agent],
		field:  "effort",
	})
}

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

		emptyInherits: true,
	})
}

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

		return map[string]string{scale + "_model": model, scale + "_effort": effort}
	}
	entry[scale+"_model"] = model
	entry[scale+"_effort"] = effort
	return entry
}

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

func NewSessionForTest(existing *config.Config) (*Session, error) {
	session := &Session{existing: existing}
	labels := agentLabels()
	for _, name := range config.AgentNames() {
		session.exec = append(session.exec, Choice{Value: name, Label: labels[name]})
	}
	for _, name := range config.ReviewAgentNames() {
		session.review = append(session.review, Choice{Value: name, Label: labels[name]})
	}
	session.Config = cloneSessionConfig(existing)
	session.initOverlayState()
	if path, err := config.ConfigPath(); err == nil {
		session.BasePath = path
	}
	return session, nil
}

func cloneSessionConfig(existing *config.Config) *config.Config {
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
	cfg.OrchestratorAgent = existing.OrchestratorAgent
	if cfg.OrchestratorAgent == "" {
		cfg.OrchestratorAgent = cfg.KanbanAgents["hard"]
		if cfg.OrchestratorAgent == "" {
			cfg.OrchestratorAgent = existing.KanbanAgent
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
	return cfg
}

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
	if len(src) == 0 {
		return map[string]string{}
	}
	return maps.Clone(src)
}

func cloneReviewStages(src map[string]map[string]string) map[string]map[string]string {
	out := make(map[string]map[string]string, len(src))
	for scale, roles := range src {
		out[scale] = cloneStrings(roles)
	}
	return out
}
