package tui

import (
	"os"
	"testing"

	"github.com/dualface/kander/v2/internal/i18n/langtest"
	"github.com/dualface/kander/v2/internal/install"
	"github.com/dualface/kander/v2/internal/terminal/terminaltest"
	"github.com/dualface/kander/v2/internal/testtemp"
	"github.com/mattn/go-runewidth"
)

func TestMain(m *testing.M) {
	terminaltest.ClearEnv()
	langtest.Clear()
	// go-runewidth chose its East Asian width from LC_ALL, LC_CTYPE and LANG in its
	// package init, before TestMain; a CJK locale would count box-drawing and other
	// ambiguous runes as two cells. Measure as in a non-CJK locale, like CI.
	runewidth.EastAsianWidth = false
	runewidth.DefaultCondition = runewidth.NewCondition()
	// No test of this package sees the Homebrew kander of the host.
	install.HideBrewKanderForTests()
	install.HideWingetKanderForTests()
	os.Exit(testtemp.Run(m))
}
