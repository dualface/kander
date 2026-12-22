package config

import "cmp"

func FormatBriefConfigLines(cfg *Config, stored string) ([]string, error) {
	effective, err := Effective(cfg)
	if err != nil {
		return nil, err
	}
	lines := []string{
		Text("config.language") + ": " + FormatLanguageSummary(cmp.Or(stored, ResolveLanguage())),
		Text("config.agent_language") + ": " + effective.AgentLanguage,
		Text("config.launcher") + ": " + effective.Launcher,
		Text("config.git_branch_mode") + ": " + effective.Git.BranchMode,
		Text("config.issue_result_on_done") + ": " + effective.Issue.ResultOnDone,
		Text("config.kanban_agent") + ": " + FormatKanbanAgentsSummary(effective),
	}
	lines = append(lines, FormatReviewersSummary(effective)...)
	for _, summary := range FormatReviewStagesSummary(effective.ReviewStages) {
		lines = append(lines, Text("config.review_stages")+": "+summary)
	}
	lines = append(lines, FormatReviewModeSummary(effective)...)
	return append(lines, Text("policy.config_line")+": "+FormatPolicyStatus(cfg.Policy.Status())), nil
}
