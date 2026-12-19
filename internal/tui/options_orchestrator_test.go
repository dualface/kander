package tui

import (
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestExecutionSectionShowsOrchestratorAndChatWithoutCollision(t *testing.T) {
	app, panel := openPanel(t, welcomeConfig(func(c *config.Config) {
		c.ChatAgent = "codex"
		c.OrchestratorAgent = "codex"
		c.Models.Chat["codex"] = map[string]string{"model": "chat-only", "effort": "low"}
		c.Models.Orchestrator["codex"] = map[string]string{"model": "orch-only", "effort": "high"}
	}))
	app.Height = 80
	pumpPanel(panel, panel.openSection(sectionExecution))
	plain := panelText(panel)
	chatTitle := optionTitle(uiText("tui.titles.chat"))
	orchTitle := optionTitle(uiText("tui.titles.orchestrator"))
	launcherTitle := optionTitle(uiText("menu.launcher"))
	ci, oi, li := strings.Index(plain, chatTitle), strings.Index(plain, orchTitle), strings.Index(plain, launcherTitle)
	testassert.True(t, ci >= 0 && oi > ci && li > oi, "order chat=%d orch=%d launcher=%d\n%s", ci, oi, li, plain)

	var chatFields, orchFields int
	for _, row := range panel.rows {
		switch row.modelField.Kind() {
		case "chat":
			chatFields++
		case "orchestrator":
			orchFields++
		}
	}
	testassert.Eq(t, chatFields, 2, "chat model/effort rows")
	testassert.Eq(t, orchFields, 2, "orchestrator model/effort rows")
}

func TestOrchestratorAgentSwitchRebuildsFieldsAndKeepsFocus(t *testing.T) {
	_, panel := openPanel(t)
	pumpPanel(panel, panel.openSection(sectionExecution))
	orchRow := rowByKey(panel, orchestratorFocusKey())
	testassert.NotNil(t, orchRow, "no orchestrator row")
	next := "claude"
	if orchRow.selected == next {
		next = "grok"
	}
	setFieldValue(t, panel, orchestratorFocusKey(), next)
	testassert.Eq(t, focusedKey(panel), orchestratorFocusKey(), "focus")
	testassert.Eq(t, panel.session.Config.OrchestratorAgent, next, "orchestrator_agent")
	testassert.Eq(t, rowByKey(panel, orchestratorFocusKey()).selected, next, "orchestrator row")
	fields := panel.session.OrchestratorModelFieldsFor()
	testassert.False(t, len(fields) == 0 || fields[0].Agent != next, "fields=%+v", fields)
}

func TestCursorOrchestratorOmitsEffortInput(t *testing.T) {
	_, panel := openPanel(t, welcomeConfig(func(c *config.Config) { c.OrchestratorAgent = "cursor" }))
	pumpPanel(panel, panel.openSection(sectionExecution))
	var orchFields int
	for _, row := range panel.rows {
		field := row.modelField
		testassert.False(t, field.Kind() == "orchestrator" && field.FieldName() == "effort", "cursor orchestrator created effort: %+v", field)
		if field.Kind() == "orchestrator" {
			orchFields++
		}
	}
	testassert.Eq(t, orchFields, 1, "orchestrator fields")
}
