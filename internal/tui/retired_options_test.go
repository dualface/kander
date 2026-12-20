package tui

import (
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestExecutionSectionRetainsTiersAndChatOnly(t *testing.T) {
	_, panel := openPanel(t, welcomeConfig(func(c *config.Config) {
		c.ChatAgent = "codex"
		c.Models.Chat["codex"] = map[string]string{"model": "chat-only", "effort": "low"}
	}))
	pumpPanel(panel, panel.openSection(sectionExecution))
	for _, tier := range config.ExecutionTiers {
		testassert.NotNil(t, rowByKey(panel, scaleFocusKey(tier)), tier)
	}
	testassert.NotNil(t, rowByKey(panel, chatFocusKey()))
	testassert.NotNil(t, rowByKey(panel, launcherFocusKey()))
	chatFields := 0
	for _, row := range panel.rows {
		testassert.False(t, strings.Contains(row.key, "orchestrator") || row.modelField.Kind() == "orchestrator", "retired option %q", row.key)
		if row.modelField.Kind() == "chat" {
			chatFields++
		}
	}
	testassert.Eq(t, chatFields, 2)
	for _, group := range (&App{}).boardHelpGroups() {
		for _, entry := range group.Entries {
			testassert.NotEq(t, entry.Keys, "z")
		}
	}
}
