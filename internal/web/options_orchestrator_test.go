package web

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestOptionsAPIOrchestratorGlobalProjectAndReset(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	cfg.Language = "en"
	cfg.AgentLanguage = "en"
	cfg.Launcher = "foreground"
	cfg.KanbanAgent = "codex"
	cfg.KanbanAgents = map[string]string{"frontier": "codex", "hard": "codex", "standard": "codex", "routine": "codex"}
	cfg.ChatAgent = "codex"
	cfg.OrchestratorAgent = "codex"
	cfg.Models.Kanban["codex"]["hard_model"] = "codex-hard"
	cfg.Models.Chat["codex"] = map[string]string{"model": "codex-chat", "effort": "medium"}
	cfg.Models.Orchestrator["codex"] = map[string]string{"model": "codex-orch", "effort": "high"}
	cfg.Models.Orchestrator["claude"] = map[string]string{"model": "claude-orch", "effort": "medium"}
	data, err := json.MarshalIndent(cfg, "", "  ")
	testassert.NoErr(t, err)

	env := setupOptionsEnv(t, string(data), "", config.PolicySnapshot{})
	projectName := env.harness.backend.Project().Name

	var global optionsCatalog
	resp := env.harness.do(http.MethodGet, "/api/options?scope=global", "", nil)
	testassert.Eq(t, resp.StatusCode, http.StatusOK)
	testassert.NoErr(t, json.NewDecoder(resp.Body).Decode(&global))
	resp.Body.Close()
	agentF, ok := findField(t, global, "orchestrator.agent")
	testassert.True(t, ok)
	testassert.Eq[any](t, agentF.Value, "codex")
	modelF, ok := findField(t, global, "orchestrator.model")
	testassert.True(t, ok)
	testassert.Eq[any](t, modelF.Value, "codex-orch")
	effortF, ok := findField(t, global, "orchestrator.effort")
	testassert.True(t, ok)
	testassert.Eq[any](t, effortF.Value, "high")

	resp = env.put(`{"scope":"global","changes":[{"id":"orchestrator.agent","value":"claude"},{"id":"orchestrator.model","value":"claude-orch-v2"},{"id":"orchestrator.effort","value":"max"}]}`)
	testassert.Eq(t, resp.StatusCode, http.StatusOK)
	var afterGlobal optionsWriteResponse
	testassert.NoErr(t, json.NewDecoder(resp.Body).Decode(&afterGlobal))
	resp.Body.Close()
	agentF, _ = findField(t, afterGlobal.optionsCatalog, "orchestrator.agent")
	testassert.Eq[any](t, agentF.Value, "claude")
	modelF, _ = findField(t, afterGlobal.optionsCatalog, "orchestrator.model")
	testassert.Eq[any](t, modelF.Value, "claude-orch-v2")
	effortF, _ = findField(t, afterGlobal.optionsCatalog, "orchestrator.effort")
	testassert.Eq[any](t, effortF.Value, "max")

	savedScope, err := config.LoadScope(false)
	testassert.NoErr(t, err)
	testassert.Eq(t, savedScope.OrchestratorAgent, "claude")
	testassert.Eq(t, savedScope.Models.Orchestrator["claude"]["model"], "claude-orch-v2")
	testassert.Eq(t, savedScope.Models.Orchestrator["claude"]["effort"], "max")
	testassert.Eq(t, savedScope.KanbanAgents["hard"], "codex")
	testassert.Eq(t, savedScope.Models.Kanban["codex"]["hard_model"], "codex-hard")
	testassert.Eq(t, savedScope.ChatAgent, "codex")

	resp = env.put(`{"scope":"project","project":"` + projectName + `","changes":[{"id":"orchestrator.agent","value":"codex"},{"id":"orchestrator.model","value":"proj-codex-orch"},{"id":"orchestrator.effort","value":"low"}]}`)
	testassert.Eq(t, resp.StatusCode, http.StatusOK)
	var afterProject optionsWriteResponse
	testassert.NoErr(t, json.NewDecoder(resp.Body).Decode(&afterProject))
	resp.Body.Close()
	agentF, _ = findField(t, afterProject.optionsCatalog, "orchestrator.agent")
	testassert.Eq[any](t, agentF.Value, "codex")
	testassert.Eq(t, agentF.Source, optionSourceProject)
	modelF, _ = findField(t, afterProject.optionsCatalog, "orchestrator.model")
	testassert.Eq[any](t, modelF.Value, "proj-codex-orch")
	effortF, _ = findField(t, afterProject.optionsCatalog, "orchestrator.effort")
	testassert.Eq[any](t, effortF.Value, "low")

	resp = env.harness.do(http.MethodPost, "/api/options/reset-project", `{"project":"`+projectName+`","section":"execution"}`, map[string]string{
		"Content-Type": "application/json",
		csrfHeader:     env.harness.guard.csrfToken,
		"Origin":       env.harness.server.URL,
	})
	testassert.Eq(t, resp.StatusCode, http.StatusOK)
	var afterReset optionsWriteResponse
	testassert.NoErr(t, json.NewDecoder(resp.Body).Decode(&afterReset))
	resp.Body.Close()
	agentF, _ = findField(t, afterReset.optionsCatalog, "orchestrator.agent")
	testassert.Eq[any](t, agentF.Value, "claude")
	testassert.Eq(t, agentF.Source, optionSourceInherited)
	modelF, _ = findField(t, afterReset.optionsCatalog, "orchestrator.model")
	testassert.Eq[any](t, modelF.Value, "claude-orch-v2")
	effortF, _ = findField(t, afterReset.optionsCatalog, "orchestrator.effort")
	testassert.Eq[any](t, effortF.Value, "max")

	resp = env.put(`{"scope":"global","changes":[{"id":"orchestrator.agent","value":"cursor"}]}`)
	testassert.Eq(t, resp.StatusCode, http.StatusOK)
	var cursorResp optionsWriteResponse
	testassert.NoErr(t, json.NewDecoder(resp.Body).Decode(&cursorResp))
	resp.Body.Close()
	agentF, _ = findField(t, cursorResp.optionsCatalog, "orchestrator.agent")
	testassert.Eq[any](t, agentF.Value, "cursor")
	_, hasEffort := findField(t, cursorResp.optionsCatalog, "orchestrator.effort")
	testassert.False(t, hasEffort, "cursor must not expose orchestrator.effort")

	resp = env.put(`{"scope":"global","changes":[{"id":"orchestrator.agent","value":"claude"},{"id":"orchestrator.model","value":""},{"id":"orchestrator.effort","value":""}]}`)
	testassert.Eq(t, resp.StatusCode, http.StatusOK)
	resp.Body.Close()

	resp = env.put(`{"scope":"global","changes":[{"id":"orchestrator.agent","value":"codex"}]}`)
	testassert.Eq(t, resp.StatusCode, http.StatusOK)
	resp.Body.Close()

	resp = env.put(`{"scope":"global","changes":[{"id":"orchestrator.agent","value":"claude"}]}`)
	testassert.Eq(t, resp.StatusCode, http.StatusOK)
	var emptyClaudeResp optionsWriteResponse
	testassert.NoErr(t, json.NewDecoder(resp.Body).Decode(&emptyClaudeResp))
	resp.Body.Close()
	modelF, _ = findField(t, emptyClaudeResp.optionsCatalog, "orchestrator.model")
	testassert.Eq[any](t, modelF.Value, "")
	effortF, _ = findField(t, emptyClaudeResp.optionsCatalog, "orchestrator.effort")
	testassert.Eq[any](t, effortF.Value, "")
	savedAfterEmptySwitch, err := config.LoadScope(false)
	testassert.NoErr(t, err)
	testassert.Eq(t, savedAfterEmptySwitch.Models.Orchestrator["claude"]["model"], "")
	testassert.Eq(t, savedAfterEmptySwitch.Models.Orchestrator["claude"]["effort"], "")
}
