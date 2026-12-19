package config

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
)

type LayeredConfig struct {
	Loaded *Config

	Display *Config

	Language string
}

func LoadWithDisplay(missingOK bool) (LayeredConfig, error) {
	layers, err := readLayers("", missingOK)
	if err != nil {
		return LayeredConfig{}, err
	}
	_, merged, err := layers.effective()
	if err != nil {
		return LayeredConfig{}, err
	}

	language := explicitConfigLanguageTree(merged)
	bindLanguage(language)
	if layers.scopeConfig, err = Validate(layers.scopeMap()); err != nil {
		return LayeredConfig{}, err
	}
	loaded, _, err := layers.effective()
	if err != nil {
		return LayeredConfig{}, err
	}

	display, err := layers.reference(loaded)
	loaded = layers.withPolicy(loaded)
	if err != nil {
		display = Clone(loaded)
	} else {
		display = Clone(display)
		if loaded.Policy.Applied() {
			PolicyValuesOf(loaded).ApplyTo(display)
		}
		display.Policy = loaded.Policy
		display.layered = true
	}
	populateEffectiveOrchestratorDisplay(display)
	return LayeredConfig{Loaded: loaded, Display: display, Language: language}, nil
}

func populateEffectiveOrchestratorDisplay(cfg *Config) {
	if cfg == nil {
		return
	}
	if cfg.Models.Orchestrator == nil {
		cfg.Models.Orchestrator = map[string]map[string]string{}
	}
	fill := func(agent string) {
		if agent == "" || !HasAgent(agent) {
			return
		}
		model, effort := OrchestratorModelFor(cfg, agent)
		entry := cfg.Models.Orchestrator[agent]
		if entry == nil {
			entry = map[string]string{}
			cfg.Models.Orchestrator[agent] = entry
		}
		entry["model"] = model
		if AgentSupportsEffort(agent) {
			entry["effort"] = effort
		}
	}
	fill(OrchestratorAgentFor(cfg))
	for agent := range cfg.Models.Orchestrator {
		fill(agent)
	}
}

func (l layerDocuments) reference(loaded *Config) (*Config, error) {
	scopeDoc, err := l.scopeDoc()
	if err != nil {
		return nil, err
	}
	scope := scopeDoc.clone()
	dropRetiredTreeKeys(scope)
	layers := []*jsonTree{scope}
	overlayDoc, err := l.overlayDoc()
	if err != nil {
		return nil, err
	}
	var overlay *jsonTree
	if overlayDoc != nil {
		overlay = l.effectiveOverlayTree(scopeDoc, overlayDoc).clone()
		dropRetiredTreeKeys(overlay)
		layers = append(layers, overlay)
	}
	for _, layer := range layers {
		dropUnknownRolesTree(layer)
		pruneAgentEntriesTree(layer)
	}
	dropUnfilledSectionsTree(layers)

	if name, ok := scope.stringAt("kanban_agent"); ok && !HasAgent(name) {
		scope.setKey("kanban_agent", newStringTree(defaultAgentName()))
	}
	if overlay != nil {
		if name, ok := overlay.stringAt("kanban_agent"); ok && !HasAgent(name) {
			overlay.deleteKey("kanban_agent")
		}
	}
	display, _, err := validateLayerTreesWith(scope, overlay, LauncherNames)
	return display, err
}

func dropUnknownRolesTree(layer *jsonTree) {
	unknown := func(node *jsonTree) bool {
		if node == nil {
			return false
		}
		name, ok := node.scalar.(string)
		return ok && name != "" && !HasAgent(name)
	}
	if node, ok := layer.get("chat_agent"); ok && unknown(node) {
		layer.deleteKey("chat_agent")
	}
	if node, ok := layer.get("orchestrator_agent"); ok && unknown(node) {
		layer.deleteKey("orchestrator_agent")
	}
	if agents, ok := layer.get("kanban_agents"); ok && agents.kind == '{' {
		for _, tier := range ExecutionTiers {
			if node, exists := agents.get(tier); exists && unknown(node) {
				agents.deleteKey(tier)
			}
		}
		for _, scale := range TaskScales {
			if node, exists := agents.get(scale); exists && unknown(node) {
				agents.deleteKey(scale)
			}
		}
	}

	if err := reviewersSpec.normalizeTreeField(layer); err != nil {
		return
	}
	reviewers, ok := layer.get("reviewers")
	if !ok || reviewers.kind != '{' {
		return
	}
	for _, scale := range TaskScales {
		roles, ok := reviewers.get(scale)
		if !ok || roles.kind != '{' {
			continue
		}
		for _, role := range historicalReviewRoles {
			if node, exists := roles.get(role); exists && unknown(node) {
				roles.deleteKey(role)
			}
		}
	}
}

func pruneAgentEntriesTree(layer *jsonTree) {
	agents, ok := layer.get("agents")
	if !ok || agents.kind != '{' {
		return
	}
	for _, name := range slices.Clone(agents.keys) {
		fields := agents.attrs[name]
		if fields == nil || fields.kind != '{' {
			continue
		}
		origLen := len(fields.keys)
		for _, key := range slices.Clone(fields.keys) {
			if !containsKey(hostSettingKeys, key) {
				fields.deleteKey(key)
			}
		}
		if len(fields.keys) == 0 && origLen > 0 {
			agents.deleteKey(name)
		}
	}
}

func dropUnfilledSectionsTree(layers []*jsonTree) {
	for _, sec := range structSections {
		if !sec.requiresKnownKey {
			continue
		}
		filled := false
		for _, layer := range layers {
			if obj, ok := layer.get(sec.name); ok && hasKnownTreeKey(obj, sec.known) {
				filled = true
				break
			}
		}
		if filled {
			continue
		}
		for _, layer := range layers {
			layer.deleteKey(sec.name)
		}
	}
}

func FormatLanguageSummary(language string) string {
	labels, ok := languageLabels[language]
	if !ok {
		return language
	}
	return Text(labels)
}

func FormatKanbanAgentsSummary(cfg *Config) string {
	agents := cfg.KanbanAgents
	unique := map[string]struct{}{}
	for _, tier := range ExecutionTierDisplayOrder {
		unique[agents[tier]] = struct{}{}
	}
	if len(unique) == 1 {
		return agents[ExecutionTierDisplayOrder[0]]
	}
	parts := make([]string, 0, len(ExecutionTierDisplayOrder))
	for _, tier := range ExecutionTierDisplayOrder {
		parts = append(parts, Text("tiers."+tier)+" "+agents[tier])
	}
	return strings.Join(parts, " / ")
}

func KanbanModelFor(entry map[string]string, tier string) string {
	return cmp.Or(entry[tier+"_model"], entry["model"])
}

func KanbanEffortFor(entry map[string]string, tier string) string {
	return entry[tier+"_effort"]
}

func FormatKanbanModelSummary(cfg *Config, agent string, entry map[string]string) string {
	cliDefault := Text("config.cli_default")
	supportsEffort := AgentSupportsEffort(agent)
	parts := make([]string, 0, len(ExecutionTierDisplayOrder))
	for _, tier := range ExecutionTierDisplayOrder {
		model := cmp.Or(KanbanModelFor(entry, tier), cliDefault)
		label := Text("tiers." + tier)
		if !supportsEffort {
			parts = append(parts, fmt.Sprintf("%s %s", label, model))
			continue
		}
		parts = append(parts, fmt.Sprintf("%s %s (%s)", label, model, KanbanEffortFor(entry, tier)))
	}
	return strings.Join(parts, " / ")
}

func FormatReviewModelSummary(entry map[string]string) string {
	if _, ok := entry["effort"]; !ok {
		return formatModelEffort(entry["model"], "")
	}
	return formatModelEffort(entry["model"], entry["effort"])
}

func formatModelEffort(model, effort string) string {
	if model == "" {
		model = Text("config.cli_default")
	}
	if effort == "" {
		return model
	}
	return fmt.Sprintf("%s (%s)", model, effort)
}

func formatReviewRoleModes(stages map[string]string) string {
	parts := make([]string, 0, len(ReviewRoles))
	for _, role := range ReviewRoles {
		parts = append(parts, role+"="+stages[role])
	}
	return strings.Join(parts, " ")
}

func formatReviewerRoleLine(cfg *Config, scale, role string) string {
	reviewer := ReviewerFor(cfg, scale, role)
	model, effort := ReviewModelFor(cfg, reviewer, role, scale)
	return role + ": " + reviewer + " " + formatModelEffort(model, effort)
}

func FormatReviewersSummary(cfg *Config) []string {
	var lines []string
	for _, role := range ReviewRoles {
		large := formatReviewerRoleLine(cfg, "large", role)
		small := formatReviewerRoleLine(cfg, "small", role)
		if large == small {
			lines = append(lines, large)
			continue
		}
		lines = append(lines,
			Text("config.large")+" "+large,
			Text("config.small")+" "+small,
		)
	}
	for _, scale := range TaskScales {
		if cfg.CombinedReview[scale]["agent"] != "" {
			lines = append(lines, Text("config."+scale)+" "+formatReviewerRoleLine(cfg, scale, CombinedReviewRole))
		}
	}
	return lines
}

func FormatReviewStagesSummary(stages map[string]map[string]string) []string {
	large := formatReviewRoleModes(stages["large"])
	small := formatReviewRoleModes(stages["small"])
	if large == small {
		return []string{large}
	}
	return []string{
		Text("config.large") + ": " + large,
		Text("config.small") + ": " + small,
	}
}

func FormatConfigLines(cfg *Config, boardPath string) ([]string, error) {
	return FormatConfigLinesFor(cfg, boardPath, ConfiguredLanguage())
}

func FormatConfigLinesFor(cfg *Config, boardPath, stored string, repositoryBinding ...string) ([]string, error) {
	effective, err := Effective(cfg)
	if err != nil {
		return nil, err
	}

	binding := cmp.Or(cfg, effective)
	status := Text("config.complete")
	if !cfg.WelcomeComplete {
		status = Text("config.incomplete")
	}
	var lines []string
	overlayPath, overlayErr := OverlayPath("")
	if overlayErr != nil {
		return nil, overlayErr
	}
	if overlayPath != "" {
		lines = append(lines, Text("config.overlay_file")+": "+overlayPath)
	}
	lines = append(lines, Text("config.welcome")+": "+status)
	lines = append(lines, AgentWarnings()...)
	lines = append(lines, Text("config.kanban_agent")+": "+FormatKanbanAgentsSummary(effective))
	chatAgent := ChatAgentFor(effective)
	lines = append(lines, Text("config.chat_agent")+": "+chatAgent)
	lines = append(lines, Text("config.chat_model")+": "+FormatChatModelSummary(effective, chatAgent, effective.Models.Chat[chatAgent]))
	orchAgent := OrchestratorAgentFor(effective)
	lines = append(lines, Text("config.orchestrator_agent")+": "+orchAgent)
	lines = append(lines, Text("config.orchestrator_model")+": "+FormatOrchestratorModelSummary(effective, orchAgent))
	lines = append(lines, Text("config.launcher")+": "+effective.Launcher)
	lines = append(lines, Text("config.extended_launch_timeouts")+": "+FormatSwitch(effective.ExtendedLaunchTimeouts))
	lines = append(lines, Text("config.executor_code_mode")+": "+FormatSwitch(ExecutorCodeMode(effective)))
	inUse := KanbanAgentsInUse(effective)
	for _, agent := range inUse {
		entry := effective.Models.Kanban[agent]
		label := ""
		if len(inUse) > 1 {
			label = " " + agent
		}
		lines = append(lines, Text("config.kanban_model")+label+": "+FormatKanbanModelSummary(effective, agent, entry))
	}
	lines = append(lines, FormatReviewersSummary(effective)...)
	stageSummaries := FormatReviewStagesSummary(effective.ReviewStages)
	if len(stageSummaries) == 1 {
		lines = append(lines, Text("config.review_stages")+": "+stageSummaries[0])
	} else {
		for _, summary := range stageSummaries {
			lines = append(lines, Text("config.review_stages")+" "+summary)
		}
	}
	lines = append(lines, FormatReviewModeSummary(effective)...)
	lines = append(lines, Text("config.issue_result_on_done")+": "+effective.Issue.ResultOnDone)
	serverURL := ServerURL(binding)
	if binding.Server.URL == "" {
		serverURL += " (" + Text("config.server_default") + ")"
	}
	lines = append(lines, Text("config.server_url")+": "+serverURL)
	lines = append(lines, Text("config.project_name")+": "+cmp.Or(binding.Project.Name, "-"))
	lines = append(lines, Text("config.server_board_path")+": "+cmp.Or(boardPath, Text("config.server_board_unavailable")))
	kind := "unbound"
	if len(repositoryBinding) > 0 && repositoryBinding[0] != "" {
		kind = repositoryBinding[0]
	}
	lines = append(lines, Text("config.repository_binding")+": "+kind)
	lines = append(lines, Text("policy.config_line")+": "+FormatPolicyStatus(cfg.Policy.Status()))
	lines = append(lines, Text("config.git_branch_mode")+": "+effective.Git.BranchMode)
	language := cmp.Or(stored, ResolveLanguage())
	lines = append(lines, Text("config.language")+": "+FormatLanguageSummary(language))
	lines = append(lines, Text("config.agent_language")+": "+effective.AgentLanguage)
	return lines, nil
}

func ReviewModelLines(cfg *Config, agent string) ([]string, error) {
	effective, err := Effective(cfg)
	if err != nil {
		return nil, err
	}
	if !HasReviewTemplate(agent) {
		return nil, choiceError("agent", strings.Join(ReviewAgentNames(), ", "))
	}
	entry := effective.Models.Review[agent]
	return []string{entry["model"], entry["effort"]}, nil
}

func ReviewStageLines(cfg *Config) ([]string, error) {
	effective, err := Effective(cfg)
	if err != nil {
		return nil, err
	}
	lines := make([]string, 0, len(TaskScales)*len(ReviewRoles))
	for _, scale := range TaskScales {
		for _, role := range ReviewRoles {
			lines = append(lines, effective.ReviewStages[scale][role])
		}
	}
	return lines, nil
}

func FormatPolicyStatus(status PolicyStatus) string {
	if status.Source == PolicySourceLocal {
		return Text("policy.source_local")
	}
	return Text("policy.source_"+status.Source, status.Revision, status.Epoch)
}
