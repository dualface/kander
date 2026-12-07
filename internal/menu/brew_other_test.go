package menu

import "github.com/dualface/kander/v2/internal/install"

// hideHostHomebrew keeps the Homebrew and WinGet kander of the host away from every test of this
// package, in doctor and in the global entry; a test of the warning replaces runningOtherBinary for
// itself.
func hideHostHomebrew() {
	install.HideBrewKanderForTests()
	install.HideWingetKanderForTests()
}
