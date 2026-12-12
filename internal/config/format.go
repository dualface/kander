package config

import (
	"cmp"
	"fmt"
	"strings"
)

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

// KanbanModelFor returns the model id in force for one execution tier.
// An empty tier model falls back to the shared "model" key of legacy configs.
func KanbanModelFor(entry map[string]string, tier string) string {
	if model := entry[tier+"_model"]; model != "" {
		return model
	}
	return entry["model"]
}

// KanbanEffortFor returns the reasoning effort in force for one execution tier.
func KanbanEffortFor(entry map[string]string, tier string) string {
	return entry[tier+"_effort"]
}

func FormatKanbanModelSummary(cfg *Config, agent string, entry map[string]string) string {
	cliDefault := Text("config.cli_default")
	supportsEffort := AgentSupportsEffort(agent)
	parts := make([]string, 0, len(ExecutionTierDisplayOrder))
	for _, tier := range ExecutionTierDisplayOrder {
		model := KanbanModelFor(entry, tier)
		if model == "" {
			model = cliDefault
		}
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

// FormatReviewersSummary returns one line per role when both scales match, or
// large/small-prefixed lines when a role's reviewer or model differs by scale.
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

// FormatReviewStagesSummary returns one line when both scales match, or one line
// per scale (large then small) when they differ.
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

// FormatConfigLines produces the read-only human-readable output of kander
// config. boardPath is the board path the server reported for the bound
// project; an empty path prints as unavailable.
func FormatConfigLines(cfg *Config, boardPath string) ([]string, error) {
	return FormatConfigLinesFor(cfg, boardPath, ConfiguredLanguage())
}

// FormatConfigLinesFor is FormatConfigLines with the language the layers save explicitly (""
// when they save none) already read by the caller, so the files are not read again.
func FormatConfigLinesFor(cfg *Config, boardPath, stored string, repositoryBinding ...string) ([]string, error) {
	effective, err := Effective(cfg)
	if err != nil {
		return nil, err
	}
	// The binding is in force whatever welcome_complete says (clients read it
	// through Load), so it is shown from the loaded config, not from Effective.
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
	language := stored
	if language == "" {
		language = ResolveLanguage()
	}
	lines = append(lines, Text("config.language")+": "+FormatLanguageSummary(language))
	lines = append(lines, Text("config.agent_language")+": "+effective.AgentLanguage)
	return lines, nil
}

// ReviewModelLines returns two lines, model and effort, for the review entry point to read.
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

// ReviewStageLines returns auto|skip|required for large then small, each in ReviewRoles order.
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

// FormatPolicyStatus is the one-line summary of where the project policy values come from.
func FormatPolicyStatus(status PolicyStatus) string {
	if status.Source == PolicySourceLocal {
		return Text("policy.source_local")
	}
	return Text("policy.source_"+status.Source, status.Revision, status.Epoch)
}
