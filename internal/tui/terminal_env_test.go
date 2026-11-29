package tui

import (
	"os"
	"testing"

	"github.com/dualface/kander/v2/internal/i18n/langtest"
	"github.com/dualface/kander/v2/internal/install"
	"github.com/dualface/kander/v2/internal/terminal/terminaltest"
)

func TestMain(m *testing.M) {
	terminaltest.ClearEnv()
	langtest.Clear()
	// No test of this package sees the Homebrew kander of the host.
	install.HideBrewKanderForTests()
	os.Exit(m.Run())
}
