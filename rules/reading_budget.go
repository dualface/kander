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
	executorCardContent := []string{
		"snippets/card-content.md#Large Task Documents", "snippets/card-content.md#Contract and Records",
		"snippets/card-content.md#Adverse Conditions",
	}
	standaloneBase := []string{
		"KANDER-AGENTS.md", "snippets/execute-core.md", "KANDER-CODE-RULES.md", "KANDER-COLLABORATION-RULES.md",
		"KANDER-GIT-RULES.md#Branches and Worktrees", "KANDER-GIT-RULES.md#Local Change Protection",
		"KANDER-GIT-RULES.md#Commit and Push", "snippets/git-sync.md", "KANDER-REVIEW-RULES.md#Review Stages",
		"snippets/commands/residual.md#Syntax", "KANDER-REPORTING-RULES.md#Completion Report",
	}
	sharedCheckout := join(every, contracts("next", "show", "update", "check"), executorCardContent, []string{
		"snippets/commands/INDEX.md", "KANDER-CODE-RULES.md", "KANDER-GIT-RULES.md",
		"KANDER-COLLABORATION-RULES.md", "KANDER-KANBAN-RULES.md", "snippets/git-sync.md",
		"snippets/scheduled-execution.md",
	})
	return []RoleReadingBudget{
		{Name: "every session", Limit: 12_000, Files: every},
		{Name: "standalone card creator and starter", Limit: 125_000, Files: join(every, contracts("new", "update", "show", "list", "pick", "start"), []string{
			"snippets/commands/INDEX.md", "KANDER-COLLABORATION-RULES.md", "KANDER-TASK-INTAKE-RULES.md",
			"snippets/scheduled-execution.md",
			"KANDER-KANBAN-RULES.md", "snippets/card-content.md", "snippets/card-assessment.md",
		})},
		{Name: "reviewed card", Limit: 45_000, Files: join(standaloneBase, []string{
			"KANDER-REVIEW-RULES.md#Review Profiles", "snippets/review-batches.md#plan",
			"snippets/review-run.md#Before the First Run",
		})},
		{Name: "card without review", Limit: 40_000, Files: join(standaloneBase, []string{
			"snippets/review-not-applicable.md#Standalone Cards",
		})},
		{Name: "supervised handoff stage", Limit: 85_000, Files: join(sharedCheckout, []string{
			"snippets/execute-core.md#Card Records",
		})},
		{Name: "supervised handoff tail", Limit: 135_000, Files: join(sharedCheckout, []string{
			"snippets/execute-core.md", "snippets/execute-single.md", "KANDER-REVIEW-RULES.md",
			"snippets/card-content.md#Scope Content", "snippets/review-batches.md#plan",
			"snippets/review-run.md#Before the First Run", "snippets/review-run.md#Incremental Re-Review",
		})},
	}
}
