package commands

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/dualface/kander/v2/internal/cli"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/rules"
)

func TestOrchestratorHelpAndConfigOutput(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	t.Setenv(config.EnvConfig, cfgPath)
	t.Chdir(dir)
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	cfg.Language = "en"
	cfg.OrchestratorAgent = "claude"
	cfg.Models.Orchestrator["claude"] = map[string]string{"model": "opus-orch", "effort": "max"}
	testassert.NoErr(t, testassert.ErrOf(config.Save(cfg)))

	run := func(args ...string) (int, string, string) {
		t.Helper()
		return commandtest.Capture(func() int {
			return cli.Run(append([]string{"kander"}, args...))
		})
	}

	code, helpOut, errOut := run("orchestrate", "--help")
	testassert.Eq(t, code, 0, "stderr=%s", errOut)
	testassert.Contains(t, helpOut, "orchestrator_agent")
	testassert.Contains(t, helpOut, "models.orchestrator")

	cfgContract, err := rules.File("snippets/commands/config.md")
	testassert.NoErr(t, err)
	testassert.Contains(t, string(cfgContract), "orchestrator_agent")
	testassert.Contains(t, string(cfgContract), "models.orchestrator")

	code, textOut, errOut := run("--lang", "en", "config")
	testassert.Eq(t, code, 0, "stderr=%s", errOut)
	testassert.Contains(t, textOut, "orchestrator agent: claude")
	testassert.Contains(t, textOut, "orchestrator model: opus-orch (max)")

	code, jsonOut, errOut := run("config", "--json")
	testassert.Eq(t, code, 0, "stderr=%s", errOut)
	var doc map[string]any
	testassert.NoErr(t, json.Unmarshal([]byte(jsonOut), &doc))
	testassert.Eq[any](t, doc["orchestrator_agent"], "claude")
	val, ok := config.OverlayGet(doc, "models", "orchestrator", "claude", "model")
	testassert.True(t, ok)
	testassert.Eq[any](t, val, "opus-orch")
	val, ok = config.OverlayGet(doc, "models", "orchestrator", "claude", "effort")
	testassert.True(t, ok)
	testassert.Eq[any](t, val, "max")

	sparseRaw := `{
  "schema_version": 1,
  "welcome_complete": true,
  "language": "en",
  "kanban_agent": "codex",
  "kanban_agents": {"hard": "codex", "standard": "codex", "routine": "codex", "frontier": "codex"},
  "orchestrator_agent": "codex",
  "launcher": "foreground",
  "reviewers": {"large": {"PMQA": "codex", "Security": "codex"}, "small": {"PMQA": "codex", "Security": "codex"}},
  "models": {
    "orchestrator": {
      "codex": {"model": "custom-codex"},
      "claude": {"model": "", "effort": ""}
    }
  }
}
`
	testassert.NoErr(t, os.WriteFile(cfgPath, []byte(sparseRaw), 0o600))

	code, sparseText, errOut := run("--lang", "en", "config")
	testassert.Eq(t, code, 0, "stderr=%s", errOut)
	testassert.Contains(t, sparseText, "orchestrator model: custom-codex (high)")

	code, sparseJSON, errOut := run("config", "--json")
	testassert.Eq(t, code, 0, "stderr=%s", errOut)
	var sparseDoc map[string]any
	testassert.NoErr(t, json.Unmarshal([]byte(sparseJSON), &sparseDoc))
	val, ok = config.OverlayGet(sparseDoc, "models", "orchestrator", "codex", "model")
	testassert.True(t, ok)
	testassert.Eq[any](t, val, "custom-codex")
	val, ok = config.OverlayGet(sparseDoc, "models", "orchestrator", "codex", "effort")
	testassert.True(t, ok)
	testassert.Eq[any](t, val, "high")
	val, ok = config.OverlayGet(sparseDoc, "models", "orchestrator", "claude", "model")
	testassert.True(t, ok)
	testassert.Eq[any](t, val, "")
	val, ok = config.OverlayGet(sparseDoc, "models", "orchestrator", "claude", "effort")
	testassert.True(t, ok)
	testassert.Eq[any](t, val, "")
}
