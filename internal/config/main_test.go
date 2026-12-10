package config

import (
	"os"
	"testing"

	"github.com/dualface/kander/v2/internal/i18n/langtest"
)

func TestMain(m *testing.M) {
	// Tests assert English text; start in English whatever the host locale.
	langtest.Clear()
	// Isolate tests from user-installed agent definitions in ~/.local/share/kander/agents/.
	AgentDefinitionDirs = func() []AgentDefinitionDir { return nil }
	ReloadAgentDefinitions()
	os.Exit(m.Run())
}
