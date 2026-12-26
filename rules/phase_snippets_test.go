package rules

import (
	"regexp"
	"strings"
	"testing"
)

var phaseSnippets = []string{
	"snippets/card-content.md", "snippets/card-assessment.md",
	"snippets/execute-core.md", "snippets/execute-single.md", "snippets/decisions.md", "snippets/failure-recovery.md",
	"snippets/review-evidence-gate.md", "snippets/git-sync.md",
	"snippets/git-integrate.md",
	"snippets/review-run.md", "snippets/review-batches.md", "snippets/review-not-applicable.md",
	"snippets/review-mechanical.md", "snippets/review-recovery.md", "snippets/reviewer-isolation.md",
	"snippets/request-cards.md", "snippets/verify-kander-server.md",
	"snippets/fix-round.md", "snippets/residual-triage.md", "snippets/scheduled-execution.md",
}

func words(t *testing.T, name string) int {
	t.Helper()
	data, err := File(name)
	if err != nil {
		t.Fatal(err)
	}
	return len(strings.Fields(string(data)))
}

func TestPhaseSnippetsStartWithAHeading(t *testing.T) {
	for _, name := range phaseSnippets {
		data, err := File(name)
		if err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(string(data), "\n")
		if !strings.HasPrefix(lines[0], "# ") {
			t.Fatalf("%s must start with a level-one heading: %q", name, lines[0])
		}
	}
}

func TestPublishedFilesCarryNoSourceLine(t *testing.T) {
	for _, name := range Names() {
		data, err := File(name)
		if err != nil {
			t.Fatal(err)
		}
		if regexp.MustCompile(`(?m)^Source: `).Match(data) {
			t.Errorf("%s says where its text came from; the Git history holds that", name)
		}
	}
}

func TestSplitRuleFilesStayShort(t *testing.T) {
	for name, limit := range map[string]int{"KANDER-KANBAN-RULES.md": 4000, "KANDER-GIT-RULES.md": 1050, "KANDER-LOADING-RULES.md": 1000} {
		if n := words(t, name); n > limit {
			t.Fatalf("%s has %d words, limit %d", name, n, limit)
		}
	}
	kanban, _ := File("KANDER-KANBAN-RULES.md")
	for _, title := range []string{"## Claiming, Starting, and Coordination", "## Execution and Completion", "## Termination and Cleanup", "## Failure Recovery", "## Review Evidence Completion Gate"} {
		if strings.Contains(string(kanban), title) {
			t.Fatalf("KANDER-KANBAN-RULES.md still carries %s", title)
		}
	}
	git, _ := File("KANDER-GIT-RULES.md")
	for _, title := range []string{"## Keeping a Task Branch Current", "## Integration and Cleanup"} {
		if strings.Contains(string(git), title) {
			t.Fatalf("KANDER-GIT-RULES.md still carries %s", title)
		}
	}
	loading, _ := File("KANDER-LOADING-RULES.md")
	text := string(loading)
	if strings.Contains(text, "Reading Map "+"by Role") || !strings.Contains(text, "## Phase Snippets") {
		t.Fatal("KANDER-LOADING-RULES.md must replace the reading map with the phase snippet list")
	}
	entry, _ := File("KANDER-AGENTS.md")
	if !strings.Contains(string(entry), "instance facts") || !strings.Contains(string(entry), "the snippets") {
		t.Fatal("Rule Precedence must place Kander prompts: instance facts from the prompt, protocol from rules and snippets")
	}
	for _, name := range phaseSnippets {
		if !strings.Contains(text, "`"+name+"`") {
			t.Fatalf("Phase Snippets does not list %s", name)
		}
	}
	if strings.Contains(text, "(pending)") {
		t.Fatal("Phase Snippets must list no pending rows")
	}
	review, _ := File("KANDER-REVIEW-RULES.md")
	for _, title := range []string{"## Group-Level Review for Task Groups", "**Verification Split Between Orchestrator and Executing Agent**", "## Main Agent Verification Duty", "## Controlled Plans, Author Dispositions, and Batch Closure", "## Evidence Command JSON"} {
		if strings.Contains(string(review), title) {
			t.Fatalf("KANDER-REVIEW-RULES.md still carries %s", title)
		}
	}
}

func TestEntryKeepsLoadingStepAndAddsReadSentence(t *testing.T) {
	agents, _ := File("KANDER-AGENTS.md")
	text := string(agents)
	if !strings.Contains(text, "3. Read `KANDER-LOADING-RULES.md`") {
		t.Fatal("step 3 must still send the session to KANDER-LOADING-RULES.md")
	}
	if !strings.Contains(text, "\n4. Before running any `kander` command in this session") {
		t.Fatal("step 4 must carry the conditional read sentence")
	}
}

func TestEveryTopLevelSnippetIsRegisteredInLoadingRules(t *testing.T) {
	loading, err := File("KANDER-LOADING-RULES.md")
	if err != nil {
		t.Fatal(err)
	}
	text := string(loading)
	for _, name := range Names() {
		if !strings.HasPrefix(name, "snippets/") || name == "snippets/README.md" {
			continue
		}
		if strings.Count(name, "/") != 1 {
			continue
		}
		if !strings.Contains(text, "`"+name+"`") {
			t.Errorf("KANDER-LOADING-RULES.md Phase Snippets does not register %s", name)
		}
	}
}

func TestHandoffWorkflowContractCoverage(t *testing.T) {
	mustContain := func(file string, needles ...string) {
		t.Helper()
		data, err := File(file)
		if err != nil {
			t.Fatalf("read %s: %v", file, err)
		}
		text := string(data)
		for _, needle := range needles {
			if !strings.Contains(text, needle) {
				t.Errorf("%s missing required workflow clause %q", file, needle)
			}
		}
	}
	mustContain("KANDER-AGENTS.md", "`agent_language`", "`LANGUAGE`", "snippets/commands/INDEX.md")
	mustContain("KANDER-LOADING-RULES.md", "two core agent roles", "snippets/scheduled-execution.md")
	mustContain("KANDER-TASK-INTAKE-RULES.md",
		"1. Confirm the plan",
		"2. Confirm the plan",
		"3. Confirm the plan",
		"4. Confirm the plan",
		"HANDOFF_TO",
		"PREREQUISITES",
		"trade-offs",
		"without a persistent supervising agent",
		"Shared-checkout boundary",
		"EXECUTION_MODE: scheduled",
		"建卡启动",
		"建卡执行",
		"只建卡",
		"不建卡",
	)
	mustContain("snippets/card-content.md", "EXECUTION_MODE: self", "EXECUTION_MODE: scheduled")
	mustContain("snippets/scheduled-execution.md",
		"HANDOFF_TO",
		"PREREQUISITES",
		"handed_off",
		"Stop-write",
		"KANDER_HANDOFF_STAGE",
		"KANDER_HANDOFF_TAIL",
		"handoff/<HEAD>.json",
		"excluding unrelated sessions and the tail session itself",
		"kander start plan",
		"kander start authorize",
		"kander start revoke",
		"kander start status",
		"kander start recover",
		"--retry-attempt",
		"kander start report",
	)
	mustContain("snippets/commands/INDEX.md",
		"kander start plan ",
		"kander start authorize ",
		"kander start status ",
		"kander start revoke ",
		"kander start recover ",
		"kander start report ",
	)
}
