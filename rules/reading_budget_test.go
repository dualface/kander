package rules

import (
	"slices"
	"strings"
	"testing"
)

type readingBudgetRole struct {
	name  string
	limit int
	files []string
}

func requiredReading(t *testing.T, name string) int {
	t.Helper()
	name, section, partial := strings.Cut(name, "#")
	data, err := File(name)
	if err != nil {
		t.Fatal(err)
	}
	if partial {
		_, rest, found := strings.Cut(string(data), "\n## "+section+"\n")
		if !found {
			t.Fatalf("%s has no section %s", name, section)
		}
		body, _, _ := strings.Cut(rest, "\n## ")
		return len("## "+section+"\n") + len(body)
	}
	if strings.HasPrefix(name, "snippets/commands/") && name != "snippets/commands/README.md" {
		before, _, found := strings.Cut(string(data), "\n## Output\n")
		if !found {
			t.Fatalf("%s has no Output section", name)
		}
		return len(before)
	}
	return len(data)
}

func readingBudgetRoles() []readingBudgetRole {
	every := []string{"KANDER-AGENTS.md", "KANDER-BASE-RULES.md", "KANDER-LOADING-RULES.md"}
	work := append([]string{
		"snippets/commands/README.md", "KANDER-CODE-RULES.md", "KANDER-GIT-RULES.md",
		"KANDER-COLLABORATION-RULES.md", "KANDER-KANBAN-RULES.md", "KANDER-REVIEW-RULES.md",
		"KANDER-REPORTING-RULES.md", "snippets/review-evidence-gate.md", "snippets/git-sync.md",
		"snippets/git-integrate.md",
	}, every...)
	contracts := func(commands ...string) []string {
		var names []string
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
	return []readingBudgetRole{
		{"every session", 12_000, every},
		{"standalone card creator and starter", 125_000, join(every, contracts("new", "update", "show", "list", "pick", "start"), []string{
			"snippets/commands/README.md", "KANDER-COLLABORATION-RULES.md", "KANDER-TASK-INTAKE-RULES.md",
			"KANDER-TASK-GROUP-RULES.md#Task Splitting and Task Groups",
			"KANDER-KANBAN-RULES.md", "snippets/card-content.md", "snippets/card-assessment.md",
		})},
		{"reviewed card", 150_000, join(standaloneBase, []string{
			"KANDER-REVIEW-RULES.md", "snippets/review-run.md",
		})},
		{"card without review", 100_000, join(standaloneBase, []string{
			"snippets/review-not-applicable.md#Standalone Cards",
		})},
		{"group orchestrator", 468_000, join(work, groupCard, contracts("start", "subscribe", "notify", "dispatch", "review", "dismiss", "list"), []string{
			"KANDER-TASK-GROUP-RULES.md", "snippets/orchestrate-sessions.md", "snippets/orchestrate-start.md",
			"snippets/orchestrate-review.md", "snippets/orchestrate-integrate.md", "snippets/coordinator-checkpoints.md",
			"snippets/failure-recovery.md", "snippets/report-orchestration.md", "snippets/review-run.md", "snippets/review-batches.md",
		})},
	}
}

func TestContractsEndWithOutputAndRejections(t *testing.T) {
	for _, cmd := range contractCommands(t) {
		data, err := File("snippets/commands/" + cmd + ".md")
		if err != nil {
			t.Fatal(err)
		}
		var titles []string
		fenced := false
		for line := range strings.SplitSeq(string(data), "\n") {
			if strings.HasPrefix(line, "```") {
				fenced = !fenced
			}
			if !fenced && strings.HasPrefix(line, "## ") {
				titles = append(titles, line)
			}
		}
		if n := len(titles); n < 2 || titles[n-2] != "## Output" || titles[n-1] != "## Rejections" {
			t.Errorf("%s.md must end with Output and Rejections, the sections read on demand: %v", cmd, titles)
		}
	}
}

func TestRequiredReadingPerRoleStaysInBudget(t *testing.T) {
	for _, role := range readingBudgetRoles() {
		total := 0
		for _, name := range role.files {
			total += requiredReading(t, name)
		}
		t.Logf("%s: %d bytes in %d files, limit %d", role.name, total, len(role.files), role.limit)
		if total > role.limit {
			t.Errorf("%s must read %d bytes, limit %d: move text that only some cases need into a file with its own trigger", role.name, total, role.limit)
		}
	}
}

func TestStandaloneAndBaselineRoleListsStayConsistent(t *testing.T) {
	byName := map[string]readingBudgetRole{}
	for _, role := range readingBudgetRoles() {
		byName[role.name] = role
	}

	for _, name := range []string{"reviewed card", "card without review"} {
		if !slices.Contains(byName[name].files, "snippets/commands/next.md") {
			t.Errorf("%s must include snippets/commands/next.md", name)
		}
	}

	baselineCreator := []string{
		"KANDER-AGENTS.md", "KANDER-BASE-RULES.md", "KANDER-LOADING-RULES.md",
		"snippets/commands/new.md", "snippets/commands/update.md", "snippets/commands/show.md",
		"snippets/commands/list.md", "snippets/commands/pick.md", "snippets/commands/start.md",
		"snippets/commands/README.md", "KANDER-COLLABORATION-RULES.md", "KANDER-TASK-INTAKE-RULES.md",
		"KANDER-TASK-GROUP-RULES.md#Task Splitting and Task Groups",
		"KANDER-KANBAN-RULES.md", "snippets/card-content.md", "snippets/card-assessment.md",
	}
	for _, f := range baselineCreator {
		if !slices.Contains(byName["standalone card creator and starter"].files, f) {
			t.Errorf("standalone card creator and starter lost baseline file %s", f)
		}
	}

	baselineOrchestrator := []string{
		"KANDER-AGENTS.md", "KANDER-BASE-RULES.md", "KANDER-LOADING-RULES.md",
		"snippets/commands/README.md", "KANDER-CODE-RULES.md", "KANDER-GIT-RULES.md",
		"KANDER-COLLABORATION-RULES.md", "KANDER-KANBAN-RULES.md", "KANDER-REVIEW-RULES.md",
		"KANDER-REPORTING-RULES.md", "snippets/review-evidence-gate.md", "snippets/git-sync.md",
		"snippets/git-integrate.md",
		"snippets/commands/show.md", "snippets/commands/update.md", "snippets/commands/move.md",
		"snippets/commands/check.md", "snippets/commands/residual.md", "snippets/commands/coordinator.md",
		"snippets/commands/start.md", "snippets/commands/subscribe.md", "snippets/commands/notify.md",
		"snippets/commands/dispatch.md", "snippets/commands/review.md", "snippets/commands/dismiss.md",
		"snippets/commands/list.md",
		"KANDER-TASK-GROUP-RULES.md", "snippets/orchestrate-sessions.md", "snippets/orchestrate-start.md",
		"snippets/orchestrate-review.md", "snippets/orchestrate-integrate.md", "snippets/coordinator-checkpoints.md",
		"snippets/failure-recovery.md", "snippets/report-orchestration.md", "snippets/review-run.md",
		"snippets/review-batches.md",
	}
	for _, f := range baselineOrchestrator {
		if !slices.Contains(byName["group orchestrator"].files, f) {
			t.Errorf("group orchestrator lost baseline file %s", f)
		}
	}
}
