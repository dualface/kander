package tui

import (
	"bytes"
	"context"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/install"
	"github.com/dualface/kander/v2/internal/menu"
)

// stubRunningOtherBinary makes the running binary another binary beside a Homebrew kander.
func stubRunningOtherBinary(t *testing.T, inSourceTree bool) install.OtherBinary {
	t.Helper()
	other := install.OtherBinary{
		Running: "/home/u/.local/bin/kander", Version: "2.0.0-beta.4", InSourceTree: inSourceTree,
		Brew: install.BrewKander{Link: "/home/linuxbrew/.linuxbrew/bin/kander", Formula: install.BrewFormulaBeta, Version: "2.0.0-beta.4"},
	}
	old := runningOtherBinary
	runningOtherBinary = func() (install.OtherBinary, bool) { return other, true }
	t.Cleanup(func() { runningOtherBinary = old })
	return other
}

// enterReader records whether Run waited for Enter.
type enterReader struct{ read bool }

func (r *enterReader) Read(p []byte) (int, error) {
	if r.read {
		return 0, io.EOF
	}
	r.read = true
	return copy(p, "\n"), nil
}

// startupMustNotRun fails the test when Run reaches the copy question, the startup install
// check, or the version refresh.
func startupMustNotRun(t *testing.T) {
	t.Helper()
	oldCopy, oldCheck, oldRefresh := checkStartupCopy, checkStartupInstall, refreshForVersion
	checkStartupCopy = func() (bool, int) { t.Error("offered the binary copy"); return false, 0 }
	checkStartupInstall = func() menu.StartupInstall { t.Error("ran the startup install check"); return menu.StartupInstall{} }
	refreshForVersion = func() menu.VersionRefresh { t.Error("ran the version refresh"); return menu.VersionRefresh{} }
	t.Cleanup(func() { checkStartupCopy, checkStartupInstall, refreshForVersion = oldCopy, oldCheck, oldRefresh })
}

func captureAck(t *testing.T, in io.Reader) *bytes.Buffer {
	t.Helper()
	out := &bytes.Buffer{}
	oldIn, oldOut := doctorAckIn, doctorAckOut
	doctorAckIn, doctorAckOut = in, out
	t.Cleanup(func() { doctorAckIn, doctorAckOut = oldIn, oldOut })
	return out
}

// Another binary beside a Homebrew kander warns, waits for Enter, and opens the board without
// the install flow, the version refresh, or the copy question.
func TestOtherBinaryWarnsAndOpensTheBoard(t *testing.T) {
	startupGateTestEnv(t)
	other := stubRunningOtherBinary(t, false)
	startupMustNotRun(t)
	enter := &enterReader{}
	out := captureAck(t, enter)
	bindStartupService(t)
	if code := Run(); code != 0 {
		t.Fatalf("Run exit=%d", code)
	}
	text := out.String()
	if !enter.read || !strings.HasPrefix(text, other.StartupWarning()) || !strings.HasSuffix(text, config.Text("install.brew_press_enter")) {
		t.Fatalf("waited=%v output:\n%s", enter.read, text)
	}
}

// A development build in a source tree only prints the warning; a missing configuration does
// not bring the first-launch doctor back either.
func TestOtherBinaryInSourceTreeDoesNotWait(t *testing.T) {
	doctorRan, _ := startupGateTestEnv(t)
	if err := os.Remove(os.Getenv(config.EnvConfig)); err != nil {
		t.Fatal(err)
	}
	other := stubRunningOtherBinary(t, true)
	startupMustNotRun(t)
	enter := &enterReader{}
	out := captureAck(t, enter)
	bindStartupService(t)
	if code := Run(); code != 0 {
		t.Fatalf("Run exit=%d", code)
	}
	if enter.read || *doctorRan || !strings.HasPrefix(out.String(), other.StartupWarning()) ||
		strings.Contains(out.String(), config.Text("install.brew_press_enter")) {
		t.Fatalf("waited=%v doctor=%v output:\n%s", enter.read, *doctorRan, out.String())
	}
}

// An update for another binary beside a Homebrew kander names the brew command and offers no
// replacement: no key applies it.
func TestUpdateBesideHomebrewOnlyNamesBrew(t *testing.T) {
	app := updateTestApp()
	app.updateApply = func(context.Context, install.UpdateInfo) (install.UpdateResult, error) {
		t.Error("applied the update")
		return install.UpdateResult{}, nil
	}
	app.receiveUpdateCheck(&install.UpdateInfo{Current: "2.0.0-beta.4", Version: "2.0.0-beta.5", UpgradeWithBrew: install.BrewFormulaBeta}, nil)
	if app.UpdateDialog == nil || !strings.Contains(app.UpdateDialog.message, "brew update && brew upgrade kander-beta") {
		t.Fatalf("dialog=%+v", app.UpdateDialog)
	}
	if cmd := app.handleUpdateKey("y"); cmd != nil || app.UpdateDialog != nil {
		t.Fatalf("y applied or kept the dialog: cmd=%v dialog=%+v", cmd != nil, app.UpdateDialog)
	}
}

// An update for a WinGet kander names the winget command and offers no replacement: no key
// applies it.
func TestUpdateOfWingetKanderOnlyNamesWinget(t *testing.T) {
	app := updateTestApp()
	app.updateApply = func(context.Context, install.UpdateInfo) (install.UpdateResult, error) {
		t.Error("applied the update")
		return install.UpdateResult{}, nil
	}
	app.receiveUpdateCheck(&install.UpdateInfo{Current: "2.0.0-beta.4", Version: "2.0.0-beta.5", Winget: install.WingetPackageBeta}, nil)
	if app.UpdateDialog == nil || !strings.Contains(app.UpdateDialog.message, "winget upgrade --id Dualface.Kander.Beta") {
		t.Fatalf("dialog=%+v", app.UpdateDialog)
	}
	if cmd := app.handleUpdateKey("y"); cmd != nil || app.UpdateDialog != nil {
		t.Fatalf("y applied or kept the dialog: cmd=%v dialog=%+v", cmd != nil, app.UpdateDialog)
	}
}
