package launch

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

func TestStartOrchestratorUsesIndependentOrchestratorSettingsAndAgentOverride(t *testing.T) {
	testkit.SkipOnWindows(t, "tmux fakes are POSIX")
	root, _, _ := setupBoard(t)
	tmuxLog := filepath.Join(root, "tmux.log")

	cfg := envConfig("codex", "tmux", map[string]string{"large": "codex", "small": "codex"})
	cfg.KanbanAgents["routine"] = "codex"
	cfg.KanbanAgents["standard"] = "codex"
	cfg.KanbanAgents["hard"] = "codex"
	cfg.KanbanAgents["frontier"] = "codex"
	cfg.ChatAgent = "grok"
	cfg.OrchestratorAgent = "claude"
	cfg.Models.Kanban["codex"]["hard_model"] = "codex-hard-model"
	cfg.Models.Kanban["codex"]["hard_effort"] = "low"
	cfg.Models.Kanban["claude"]["hard_model"] = "claude-hard-model"
	cfg.Models.Kanban["claude"]["hard_effort"] = "low"
	cfg.Models.Chat["claude"] = map[string]string{"model": "claude-chat-model", "effort": "medium"}
	cfg.Models.Orchestrator["claude"] = map[string]string{"model": "claude-orch-model", "effort": "max"}
	cfg.Models.Orchestrator["codex"] = map[string]string{"model": "codex-orch-model", "effort": "high"}
	cfg.Models.Orchestrator["cursor"] = map[string]string{"model": "cursor-orch-model"}
	loadEffective = func() (*config.Config, error) { return config.Clone(cfg), nil }

	id, doc := makeTodo(t, root, "orch-routine-card")
	replaceInFile(t, doc, "- SIZE: small", "- SIZE: small\n- DIFFICULTY: routine")

	res, err := startOrchestratorLocal(OrchestrateRequest{
		Root: root, References: []string{id}, Handover: "Orchestrate with default settings.",
	})
	testassert.NoErr(t, err)
	testassert.Eq(t, res.Agent, "claude")

	cmd := lastCommand(t, root)
	testassert.Contains(t, cmd, "claude-orch-model")
	testassert.Contains(t, cmd, "max")
	testassert.NotContains(t, cmd, "claude-hard-model")
	testassert.NotContains(t, cmd, "claude-chat-model")
	testassert.NotContains(t, cmd, "codex-hard-model")

	testassert.NoErr(t, os.WriteFile(tmuxLog, nil, 0o600))
	overrideRes, err := startOrchestratorLocal(OrchestrateRequest{
		Root: root, References: []string{id}, Handover: "Orchestrate with codex override.", Agent: "codex",
	})
	testassert.NoErr(t, err)
	testassert.Eq(t, overrideRes.Agent, "codex")

	overrideCmd := lastCommand(t, root)
	testassert.Contains(t, overrideCmd, "codex-orch-model")
	testassert.Contains(t, overrideCmd, "high")
	testassert.NotContains(t, overrideCmd, "claude-orch-model")
	testassert.NotContains(t, overrideCmd, "codex-hard-model")
	testassert.NotContains(t, overrideCmd, "max")

	testassert.NoErr(t, os.WriteFile(tmuxLog, nil, 0o600))
	cursorRes, err := startOrchestratorLocal(OrchestrateRequest{
		Root: root, References: []string{id}, Handover: "Orchestrate with cursor override.", Agent: "cursor",
	})
	testassert.NoErr(t, err)
	testassert.Eq(t, cursorRes.Agent, "cursor")

	cursorCmd := lastCommand(t, root)
	testassert.Contains(t, cursorCmd, "cursor-orch-model")
	testassert.NotContains(t, cursorCmd, "claude-orch-model")
	testassert.NotContains(t, cursorCmd, "max")

	testassert.NoErr(t, os.WriteFile(tmuxLog, nil, 0o600))
	afterRes, err := startOrchestratorLocal(OrchestrateRequest{
		Root: root, References: []string{id}, Handover: "Next launch must stay on default.",
	})
	testassert.NoErr(t, err)
	testassert.Eq(t, afterRes.Agent, "claude")
	afterCmd := lastCommand(t, root)
	testassert.Contains(t, afterCmd, "claude-orch-model")
	testassert.NotContains(t, afterCmd, "codex-orch-model")
	testassert.NotContains(t, afterCmd, "cursor-orch-model")

	hardAgent, _, err := sessionDefaults(cfg, "hard", "", "")
	testassert.NoErr(t, err)
	testassert.Eq(t, hardAgent, "codex")
	chat := config.ChatSettingsFor(cfg)
	testassert.Eq(t, chat.Agent, "grok")
	testassert.True(t, strings.Contains(cmd, "claude"), "expected claude command in tmux log")
}
