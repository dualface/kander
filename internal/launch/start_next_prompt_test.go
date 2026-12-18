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
	memberCard := "- LANGUAGE: en\n- SIZE: large\n- TASK_GROUP: 20261218-demo-group\n"

	standalonePrompt, err := startAgentPrompt(taskID, goldenPaths, "", singleCard)
	testassert.NoErr(t, err)
	testassert.Contains(t, standalonePrompt, "kander next "+taskID, "standalone start prompt must name kander next")

	memberPrompt, err := startAgentPrompt(taskID, goldenPaths, "20261218-demo-group", memberCard)
	testassert.NoErr(t, err)
	testassert.NotContains(t, memberPrompt, "kander next", "group member start prompt must not name kander next")

	referenced := map[string]bool{}
	lines := promptCommandLines(t, "start single", standalonePrompt, referenced)
	foundNext := false
	for _, line := range lines {
		if line != "next "+taskID {
			continue
		}
		foundNext = true
		root := cli.NewRoot()
		commandtest.Stub(root, func(*cobra.Command, []string) {})
		code, _, stderr := commandtest.Capture(func() int { return command.Execute(root, strings.Fields(line)) })
		testassert.Eq(t, code, 0, "kander %s rejected: %s", line, stderr)
	}
	testassert.True(t, foundNext, "standalone start prompt parsed lines missing next %s: %v", taskID, lines)
}
