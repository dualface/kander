package rules

type RoleReadingBudget struct {
	Name  string
	Limit int
	Files []string
}

func RoleReadingBudgets() []RoleReadingBudget {
	every := []string{"KANDER-AGENTS.md", "KANDER-BASE-RULES.md", "KANDER-LOADING-RULES.md"}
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
		"snippets/commands/INDEX.md", "KANDER-CODE-RULES.md", "KANDER-GIT-RULES.md",
		"KANDER-COLLABORATION-RULES.md", "KANDER-KANBAN-RULES.md", "snippets/git-sync.md",
		"snippets/card-content.md", "snippets/execute-single.md",
	})
	return []RoleReadingBudget{
		{Name: "every session", Limit: 12_000, Files: every},
		{Name: "standalone card creator and starter", Limit: 125_000, Files: join(every, contracts("new", "update", "show", "list", "pick", "start"), []string{
			"snippets/commands/INDEX.md", "KANDER-COLLABORATION-RULES.md", "KANDER-TASK-INTAKE-RULES.md",
			"snippets/scheduled-execution.md",
			"KANDER-KANBAN-RULES.md", "snippets/card-content.md", "snippets/card-assessment.md",
		})},
		{Name: "reviewed card", Limit: 150_000, Files: join(standaloneBase, []string{
			"KANDER-REVIEW-RULES.md", "snippets/review-run.md", "snippets/review-batches.md#plan",
		})},
		{Name: "card without review", Limit: 100_000, Files: join(standaloneBase, []string{
			"KANDER-REVIEW-RULES.md#Review Stages", "snippets/review-not-applicable.md#Standalone Cards",
		})},
		{Name: "supervised handoff stage", Limit: 100_000, Files: join(every, contracts("next", "show", "update", "check"), []string{
			"snippets/commands/INDEX.md", "KANDER-CODE-RULES.md", "KANDER-GIT-RULES.md",
			"KANDER-COLLABORATION-RULES.md", "KANDER-KANBAN-RULES.md", "snippets/git-sync.md",
			"snippets/card-content.md", "snippets/scheduled-execution.md",
		})},
		{Name: "supervised handoff tail", Limit: 155_000, Files: join(standaloneBase, []string{
			"snippets/scheduled-execution.md", "KANDER-REVIEW-RULES.md",
			"snippets/review-run.md", "snippets/review-batches.md#plan",
		})},
	}
}
