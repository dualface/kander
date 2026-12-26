package menu

import (
	"testing"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestExecutionResetPreservesRetiredOverrides(t *testing.T) {
	session, path := projectSession(t, func(c *config.Config) {
		c.ChatAgent = "claude"
		c.KanbanAgents["hard"] = "codex"
	}, `{"orchestrator_agent":42,"models":{"orchestrator":{"codex":{"model":"ignored","effort":false}}},"launcher":"auto"}`)
	original := readProjectFile(t, path)
	testassert.Eq(t, session.Config.ChatAgent, "claude")
	testassert.Eq(t, session.Config.KanbanAgents["hard"], "codex")
	session.SetChatAgent("codex")
	session.SetExecutionAgent("hard", "claude")
	for _, step := range []string{"edit", "reset"} {
		if step == "reset" {
			testassert.NoErr(t, session.RestoreSection("execution"))
			testassert.Eq(t, session.Config.ChatAgent, "claude")
			testassert.Eq(t, session.Config.KanbanAgents["hard"], "codex")
		}
		saved := savedOverlay(t, session, path)
		wantSameObject(t, saved, original, "orchestrator_agent")
		wantSameObject(t, saved, original, "models", "orchestrator")
	}
}
