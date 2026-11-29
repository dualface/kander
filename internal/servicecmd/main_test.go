package servicecmd

import (
	"os"
	"testing"

	"github.com/dualface/kander/v2/internal/i18n/langtest"
)

func TestMain(m *testing.M) {
	// Tests assert English text; start in English whatever the host locale.
	langtest.Clear()
	os.Exit(m.Run())
}
