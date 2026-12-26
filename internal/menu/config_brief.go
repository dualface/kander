package menu

import (
	"fmt"
	"slices"

	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
)

type briefConfigResult struct {
	Language       string                       `json:"language"`
	AgentLanguage  string                       `json:"agent_language"`
	Launcher       string                       `json:"launcher"`
	Git            config.Git                   `json:"git"`
	Issue          config.Issue                 `json:"issue"`
	KanbanAgents   map[string]string            `json:"kanban_agents"`
	Reviewers      map[string]map[string]string `json:"reviewers"`
	ReviewStages   map[string]map[string]string `json:"review_stages"`
	ReviewMode     map[string]string            `json:"review_mode"`
	CombinedReview map[string]map[string]string `json:"combined_review,omitempty"`
	ProjectPolicy  config.PolicyStatus          `json:"project_policy"`
}

func runBriefConfig() int {
	layered, err := config.LoadWithDisplay(false)
	if err != nil {
		return command.Fail(err)
	}
	cfg, shown := layered.Loaded, layered.Display
	notices := slices.Concat(forwardCompatNotices(cfg), policyNotices(cfg))
	for _, warning := range config.AgentWarnings() {
		notices = append(notices, command.Notice{Code: "agent_warning", Message: warning})
	}
	if command.JSON() {
		notifyAll(notices)
		command.MergePendingNotices(mergedNoticeText)
		return command.Result(briefConfigResult{
			Language: shown.Language, AgentLanguage: shown.AgentLanguage, Launcher: shown.Launcher,
			Git: shown.Git, Issue: shown.Issue, KanbanAgents: shown.KanbanAgents,
			Reviewers: shown.Reviewers, ReviewStages: shown.ReviewStages, ReviewMode: shown.ReviewMode,
			CombinedReview: shown.CombinedReview, ProjectPolicy: cfg.Policy.Status(),
		})
	}
	notifyAll(command.MergeNotices(notices, mergedNoticeText))
	lines, err := config.FormatBriefConfigLines(shown, layered.Language)
	if err != nil {
		return command.Fail(err)
	}
	for _, line := range lines {
		fmt.Println(line)
	}
	return 0
}

func mergedNoticeText(first command.Notice, more int) string {
	return config.Text("menu.config_notices_merged", first.Message, more, first.Code)
}
