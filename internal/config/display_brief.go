package config

import (
	"cmp"
	"slices"
	"strings"
)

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
	lines = append(lines, formatCombinedReviewSummary(effective)...)
	return append(lines, Text("policy.config_line")+": "+FormatPolicyStatus(cfg.Policy.Status())), nil
}

func formatCombinedReviewSummary(cfg *Config) []string {
	var lines []string
	for _, scale := range []string{"large", "small"} {
		group := cfg.CombinedReview[scale]
		if group["agent"] == "" {
			continue
		}
		value := strings.Join(slices.DeleteFunc([]string{group["agent"], group["model"], group["effort"]}, func(part string) bool { return part == "" }), " ")
		lines = append(lines, Text("config.combined_review")+" "+Text("config."+scale)+": "+value)
	}
	return lines
}
