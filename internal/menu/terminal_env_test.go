//go:build !unix

package menu

import (
	"fmt"
	"os"
	"testing"

	"github.com/dualface/kander/v2/internal/i18n/langtest"
	"github.com/dualface/kander/v2/internal/terminal/terminaltest"
)

func TestMain(m *testing.M) {
	terminaltest.Main()
	terminaltest.ClearEnv()
	langtest.Clear()
	hideHostHomebrew()
	if os.Getenv(refreshCrashChildEnv) != "" {
		os.Exit(m.Run())
	}
	leave, err := enterNeutralDir()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	code := m.Run()
	leave()
	os.Exit(code)
}
