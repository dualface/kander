package launch

import (
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/cli"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/spf13/cobra"
)

func TestStartPromptMentionsNextOnlyForStandaloneCards(t *testing.T) {
	goldenConfig(t)
	const taskID = "20261218-standalone-next-task"
	singleCard := "- LANGUAGE: en\n- SIZE: small\n"

	standalonePrompt, err := startAgentPrompt(taskID, goldenPaths, singleCard)
	testassert.NoErr(t, err)
	testassert.Contains(t, standalonePrompt, "kander next "+taskID, "standalone start prompt must name kander next")

	referenced := map[string]bool{}
	lines := promptCommandLines(t, "start single", standalonePrompt, referenced)
	foundNext := false
	for _, line := range lines {
		if line != "next "+taskID && line != "next --read "+taskID {
			continue
		}
		foundNext = foundNext || line == "next --read "+taskID
		root := cli.NewRoot()
		commandtest.Stub(root, func(*cobra.Command, []string) {})
		code, _, stderr := commandtest.Capture(func() int { return command.Execute(root, strings.Fields(line)) })
		testassert.Eq(t, code, 0, "kander %s rejected: %s", line, stderr)
	}
	testassert.True(t, foundNext, "standalone start prompt parsed lines missing next --read %s: %v", taskID, lines)
}

func TestStandalonePromptsLoadTheCoreRulesOnly(t *testing.T) {
	goldenConfig(t)
	const taskID = "20261222-core-rules-task"
	card := "- LANGUAGE: en\n- SIZE: small\n"
	prompts := map[string]func() (string, error){
		"start":         func() (string, error) { return startAgentPrompt(taskID, goldenPaths, card) },
		"resume":        func() (string, error) { return resumeAgentPrompt(taskID, "continue", goldenPaths, "working", card) },
		"resume review": func() (string, error) { return resumeAgentPrompt(taskID, "continue", goldenPaths, "review", card) },
		"takeover": func() (string, error) {
			return takeoverAgentPrompt(taskID, "continue", goldenPaths, "codex", "working", card)
		},
		"takeover review": func() (string, error) {
			return takeoverAgentPrompt(taskID, "continue", goldenPaths, "codex", "review", card)
		},
	}
	for name, build := range prompts {
		text, err := build()
		testassert.NoErr(t, err)
		testassert.CheckTrue(t, strings.Contains(text, rulesPath(goldenPaths, "snippets/execute-core.md")), "%s does not name execute-core.md: %s", name, text)
		testassert.CheckTrue(t, strings.Contains(text, "kander next --read "+taskID), "%s does not name kander next --read: %s", name, text)
		for _, file := range []string{"KANDER-KANBAN-RULES.md", "KANDER-BASE-RULES.md", "KANDER-LOADING-RULES.md", "snippets/commands/INDEX.md", "snippets/execute-single.md"} {
			testassert.CheckTrue(t, !strings.Contains(text, file), "%s requires %s: %s", name, file, text)
		}
	}

	shared, err := sharedStartAgentPrompt(taskID, goldenPaths, card)
	testassert.NoErr(t, err)
	for _, file := range []string{"KANDER-KANBAN-RULES.md", "snippets/commands/INDEX.md", "snippets/execute-single.md"} {
		testassert.CheckTrue(t, strings.Contains(shared, rulesPath(goldenPaths, file)), "the shared checkout prompt lost %s: %s", file, shared)
	}
}
