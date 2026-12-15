package config

import (
	"cmp"
	"fmt"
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

	language := explicitConfigLanguage(merged)
	bindLanguage(language)
	if layers.scopeConfig, err = Validate(cloneRawObjectDeep(layers.scope)); err != nil {
		return LayeredConfig{}, err
	}
	loaded, _, err := layers.effective()
	if err != nil {
		return LayeredConfig{}, err
	}

	display, err := layers.reference(loaded)
	loaded = layers.withPolicy(loaded)
	if err != nil {
		display = loaded
	} else {
		display = Clone(display)
		if loaded.Policy.Applied() {
			PolicyValuesOf(loaded).ApplyTo(display)
		}
		display.Policy = loaded.Policy
		display.layered = true
	}
	return LayeredConfig{Loaded: loaded, Display: display, Language: language}, nil
}

func (l layerDocuments) reference(loaded *Config) (*Config, error) {
	scope := cloneRawObjectDeep(l.scope)
	DropRetiredKeys(scope)
	layers := []map[string]any{scope}
	var overlay map[string]any
	if l.overlay != nil {
		overlay = cloneRawObjectDeep(l.overlay)
		DropRetiredKeys(overlay)
		layers = append(layers, overlay)
	}
	for _, layer := range layers {
		dropUnknownRoles(layer)
		pruneAgentEntries(layer)
	}
	dropUnfilledSections(layers)

	if name, ok := scope["kanban_agent"].(string); ok && !HasAgent(name) {
		scope["kanban_agent"] = defaultAgentName()
	}
	if name, ok := overlay["kanban_agent"].(string); ok && !HasAgent(name) {
		delete(overlay, "kanban_agent")
	}
	display, _, err := validateLayers(scope, overlay)
	return display, err
}

func dropUnknownRoles(layer map[string]any) {
	unknown := func(value any) bool {
		name, ok := value.(string)
		return ok && name != "" && !HasAgent(name)
	}
	if unknown(layer["chat_agent"]) {
		delete(layer, "chat_agent")
	}
	if agents, ok := layer["kanban_agents"].(map[string]any); ok {
		for _, tier := range ExecutionTiers {
			if unknown(agents[tier]) {
				delete(agents, tier)
			}
		}
		for _, scale := range TaskScales {
			if unknown(agents[scale]) {
				delete(agents, scale)
			}
		}
	}

	if err := reviewersSpec.normalizeField(layer); err != nil {
		return
	}
	reviewers, _ := layer["reviewers"].(map[string]any)
	for _, scale := range TaskScales {
		roles, ok := reviewers[scale].(map[string]any)
		if !ok {
			continue
		}
		for _, role := range historicalReviewRoles {
			if unknown(roles[role]) {
				delete(roles, role)
			}
		}
	}
}

func pruneAgentEntries(layer map[string]any) {
	agents, ok := layer["agents"].(map[string]any)
	if !ok {
		return
	}
	for name, entry := range agents {
		fields, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		pruned := make(map[string]any, len(hostSettingKeys))
		for key := range hostSettingKeys {
			if val, exists := fields[key]; exists {
				pruned[key] = val
			}
		}
		if len(pruned) == 0 && len(fields) > 0 {
			delete(agents, name)
			continue
		}
		agents[name] = pruned
	}
}

func dropUnfilledSections(layers []map[string]any) {
	for _, sec := range structSections {
		if !sec.requiresKnownKey {
			continue
		}
		filled := false
		for _, layer := range layers {
			if obj, ok := asObject(layer[sec.name]); ok && hasKnownKey(obj, sec.known) {
				filled = true
				break
			}
		}
		if filled {
			continue
		}
		for _, layer := range layers {
			delete(layer, sec.name)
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
