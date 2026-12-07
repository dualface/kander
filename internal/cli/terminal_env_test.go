package cli

import (
	"os"
	"testing"

	"github.com/dualface/kander/v2/internal/install"
	"github.com/dualface/kander/v2/internal/terminal/terminaltest"
)

func TestMain(m *testing.M) {
	terminaltest.ClearEnv()
	// No test of this package sees the Homebrew kander of the host.
	install.HideBrewKanderForTests()
	install.HideWingetKanderForTests()
	os.Exit(m.Run())
}
