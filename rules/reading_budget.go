package rules

type RoleReadingBudget struct {
	Name  string
	Limit int
	Files []string
}

func RoleReadingBudgets() []RoleReadingBudget {
	every := []string{"KANDER-AGENTS.md", "KANDER-BASE-RULES.md", "KANDER-LOADING-RULES.md"}
	work := append([]string{
		"snippets/commands/README.md", "KANDER-CODE-RULES.md", "KANDER-GIT-RULES.md",
		"KANDER-COLLABORATION-RULES.md", "KANDER-KANBAN-RULES.md", "KANDER-REVIEW-RULES.md",
		"KANDER-REPORTING-RULES.md", "snippets/review-evidence-gate.md", "snippets/git-sync.md",
		"snippets/git-integrate.md",
	}, every...)
	contracts := func(commands ...string) []string {
		names := make([]string, 0, len(commands))
		for _, cmd := range commands {
			names = append(names, "snippets/commands/"+cmd+".md")
		}
		return names
	}
	join := func(parts ...[]string) []string {
		var names []string
		for _, part := range parts {
			names = append(names, part...)
		}
		return names
	}
	standaloneBase := join(every, contracts("next", "show", "update", "check"), []string{
		"snippets/commands/README.md", "KANDER-CODE-RULES.md", "KANDER-GIT-RULES.md",
		"KANDER-COLLABORATION-RULES.md", "KANDER-KANBAN-RULES.md", "snippets/git-sync.md",
		"snippets/card-content.md", "snippets/execute-single.md",
	})
	groupCard := contracts("show", "update", "move", "check", "residual", "coordinator")
	return []RoleReadingBudget{
		{Name: "every session", Limit: 12_000, Files: every},
		{Name: "standalone card creator and starter", Limit: 125_000, Files: join(every, contracts("new", "update", "show", "list", "pick", "start"), []string{
			"snippets/commands/README.md", "KANDER-COLLABORATION-RULES.md", "KANDER-TASK-INTAKE-RULES.md",
			"KANDER-TASK-GROUP-RULES.md#Task Splitting and Task Groups",
			"KANDER-KANBAN-RULES.md", "snippets/card-content.md", "snippets/card-assessment.md",
		})},
		{Name: "reviewed card", Limit: 150_000, Files: join(standaloneBase, []string{
			"KANDER-REVIEW-RULES.md", "snippets/review-run.md", "snippets/review-batches.md#plan",
		})},
		{Name: "card without review", Limit: 100_000, Files: join(standaloneBase, []string{
			"KANDER-REVIEW-RULES.md#Review Stages", "snippets/review-not-applicable.md#Standalone Cards",
		})},
		{Name: "group orchestrator", Limit: 468_000, Files: join(work, groupCard, contracts("start", "subscribe", "notify", "dispatch", "review", "dismiss", "list"), []string{
			"KANDER-TASK-GROUP-RULES.md", "snippets/orchestrate-sessions.md", "snippets/orchestrate-start.md",
			"snippets/orchestrate-review.md", "snippets/orchestrate-integrate.md", "snippets/coordinator-checkpoints.md",
			"snippets/failure-recovery.md", "snippets/report-orchestration.md", "snippets/review-run.md", "snippets/review-batches.md",
		})},
	}
}
