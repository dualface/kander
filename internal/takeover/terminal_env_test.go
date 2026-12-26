package takeover

import (
	"os"
	"testing"

	"github.com/dualface/kander/v2/internal/terminal/terminaltest"
	"github.com/dualface/kander/v2/internal/testtemp"
)

func TestMain(m *testing.M) {
	terminaltest.ClearEnv()
	os.Exit(testtemp.Run(m))
}
