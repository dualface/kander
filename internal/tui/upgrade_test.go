package tui

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/i18n/langtest"
	"github.com/dualface/kander/v2/internal/install"
	"github.com/dualface/kander/v2/internal/menu"
)

func newUpgradeTestApp(t *testing.T) *App {
	t.Helper()
	payload := BoardPayload{
		Tasks: []Task{
			{TaskID: "20261225-sample-task", Title: "Sample Task", State: "todo"},
		},
	}
	app := newApp(
		false,
		60,
		tuiPageContext(),
		func() (BoardPayload, error) { return payload, nil },
		func(string) (Task, error) { return payload.Tasks[0], nil },
		"dark",
		3,
		nil,
		func(string) (bool, string) { return true, "" },
	)
	app.Model.SetBoard(payload)
	app.Width, app.Height = 100, 30
	return app
}

func sampleUpgradeReminder(t *testing.T, goos, goarch string, method install.InstallMethod, formula, current, target string, prerelease bool) install.UpgradeReminder {
	t.Helper()
	rem, ok := install.BuildUpgradeReminder(goos, goarch, method, formula, current, target, prerelease)
	if !ok || rem == nil {
		t.Fatalf("BuildUpgradeReminder failed")
	}
	return *rem
}

func TestUpgradeCheckBackgroundLifecycle(t *testing.T) {
	app := newUpgradeTestApp(t)
	rem := sampleUpgradeReminder(t, "linux", "amd64", install.InstallMethodHomebrew, install.BrewFormulaBeta, "2.0.0-rc.4", "2.0.0", false)

	started := make(chan context.Context, 1)
	release := make(chan struct{})
	app.CheckUpgrade = func(ctx context.Context) (*install.UpgradeReminder, error) {
		started <- ctx
		<-release
		r := rem
		return &r, nil
	}
	app.startUpgradeCheck()

	if app.pendingWork != nil || app.workInFlight != 0 {
		t.Fatalf("upgrade check must not occupy pendingWork")
	}
	cmd := app.takePending()
	if cmd == nil {
		t.Fatalf("expected background tea.Cmd for upgrade check")
	}
	if app.workInFlight != 0 {
		t.Fatalf("workInFlight = %d, want 0", app.workInFlight)
	}

	msgCh := make(chan any, 1)
	go func() {
		msgCh <- cmd()
	}()
	checkCtx := <-started
	if checkCtx.Err() != nil {
		t.Fatalf("unexpected cancel while running")
	}
	close(release)
	msg := (<-msgCh).(workMsg)
	if msg.pending {
		t.Fatalf("upgrade check workMsg must not set pending")
	}

	app.applyWork(msg.payload)
	if app.UpgradeReminder == nil || app.UpgradeReminder.Target != "2.0.0" {
		t.Fatalf("UpgradeReminder = %+v, want target 2.0.0", app.UpgradeReminder)
	}
	if app.UpgradeDialog != nil {
		t.Fatalf("reminder must not auto-open popup")
	}

	errApp := newUpgradeTestApp(t)
	errApp.CheckUpgrade = func(context.Context) (*install.UpgradeReminder, error) {
		return nil, errors.New("network down")
	}
	errApp.startUpgradeCheck()
	applyWorkCmd(t, errApp, errApp.takePending())
	if errApp.UpgradeReminder != nil || errApp.CopyNotice != "" || errApp.UpgradeDialog != nil {
		t.Fatalf("check error must stay silent: reminder=%v notice=%q dialog=%v", errApp.UpgradeReminder, errApp.CopyNotice, errApp.UpgradeDialog)
	}

	quitApp := newUpgradeTestApp(t)
	cancelled := make(chan struct{})
	quitApp.CheckUpgrade = func(ctx context.Context) (*install.UpgradeReminder, error) {
		<-ctx.Done()
		close(cancelled)
		r := rem
		return &r, nil
	}
	quitApp.startUpgradeCheck()
	qCmd := quitApp.takePending()
	done := make(chan workMsg, 1)
	go func() {
		done <- qCmd().(workMsg)
	}()
	quitApp.requestQuit()
	<-cancelled
	late := <-done
	quitApp.applyWork(late.payload)
	if quitApp.UpgradeReminder != nil {
		t.Fatalf("late result after quit must be ignored")
	}
}

func TestUpgradeStatusBarAndNarrowWidth(t *testing.T) {
	app := newUpgradeTestApp(t)
	app.HandleKey("u")
	if app.UpgradeDialog != nil {
		t.Fatalf("u without reminder must be a no-op")
	}
	viewBefore := ansi.Strip(app.View())
	if len(app.statusHits) != 3 {
		t.Fatalf("expected 3 status hits without reminder, got %d", len(app.statusHits))
	}

	rem := sampleUpgradeReminder(t, "darwin", "arm64", install.InstallMethodHomebrew, install.BrewFormulaBeta, "2.0.0-rc.4", "2.0.0", false)
	app.UpgradeReminder = &rem
	viewAfter := ansi.Strip(app.View())
	if viewBefore == viewAfter {
		t.Fatalf("expected status bar to show upgrade reminder")
	}
	if !strings.Contains(viewAfter, "v2.0.0") {
		t.Fatalf("status bar missing target version: %s", viewAfter)
	}
	if len(app.statusHits) != 4 || app.statusHits[0].action != statusActionUpgrade {
		t.Fatalf("expected 4 status hits with upgrade first, got %+v", app.statusHits)
	}

	upgradeHit := app.statusHits[0]
	app.HandleMouse(upgradeHit.x, app.Height-1, mouseBtn1Clicked)
	if app.UpgradeDialog == nil {
		t.Fatalf("clicking status bar reminder must open upgrade dialog")
	}
	app.HandleKey("esc")
	if app.UpgradeDialog != nil {
		t.Fatalf("Esc must close upgrade dialog")
	}

	app.Width = 44
	narrow := ansi.Strip(app.View())
	lines := strings.Split(narrow, "\n")
	statusLine := lines[len(lines)-1]
	for _, want := range []string{app.Context.StatusChat, app.Context.StatusOptions, app.Context.StatusHelp} {
		if !strings.Contains(statusLine, want) {
			t.Fatalf("narrow status bar missing %q: %q", want, statusLine)
		}
	}
	actions := map[statusAction]bool{}
	for _, hit := range app.statusHits {
		actions[hit.action] = true
	}
	for _, required := range []statusAction{statusActionChat, statusActionOptions, statusActionHelp} {
		if !actions[required] {
			t.Fatalf("narrow status hits missing action %v: %+v", required, app.statusHits)
		}
	}
}

func TestUpgradeDialogInteractionsAndCopy(t *testing.T) {
	app := newUpgradeTestApp(t)
	app.Width, app.Height = 52, 15
	rem := sampleUpgradeReminder(t, "linux", "amd64", install.InstallMethodDirect, "", "2.0.0-rc.4", "2.0.0", false)
	app.UpgradeReminder = &rem

	var copied string
	copyOK := true
	copyErr := ""
	app.CopyFn = func(s string) (bool, string) {
		copied = s
		return copyOK, copyErr
	}

	app.HandleKey("u")
	if app.UpgradeDialog == nil {
		t.Fatalf("pressing u must open upgrade dialog")
	}

	rendered := ansi.Strip(app.View())
	for _, want := range []string{"v2.0.0-rc.4", "v2.0.0", "kander uninstall"} {
		if !strings.Contains(rendered, want) {
			t.Fatalf("dialog missing %q:\n%s", want, rendered)
		}
	}

	if app.UpgradeDialog.view.TotalLineCount() <= app.UpgradeDialog.view.Height {
		t.Fatalf("expected scrollable content on short screen: total=%d height=%d", app.UpgradeDialog.view.TotalLineCount(), app.UpgradeDialog.view.Height)
	}
	app.HandleKey("j")
	if app.UpgradeDialog.view.YOffset == 0 {
		t.Fatalf("expected j to scroll dialog body")
	}

	app.HandleKey("y")
	if copied != rem.Command {
		t.Fatalf("copied command mismatch:\ngot:  %q\nwant: %q", copied, rem.Command)
	}
	if strings.Contains(copied, "https://brew.sh") {
		t.Fatalf("copied command must not include notes")
	}
	afterCopy := ansi.Strip(app.View())
	if !strings.Contains(afterCopy, config.Text("upgrade.copy_ok")) {
		t.Fatalf("dialog missing copy success message:\n%s", afterCopy)
	}

	copyOK = false
	copyErr = "no clipboard tool"
	app.HandleKey("y")
	afterFail := ansi.Strip(app.View())
	if !strings.Contains(afterFail, "no clipboard tool") {
		t.Fatalf("dialog missing copy failure message:\n%s", afterFail)
	}

	app.HandleKey("esc")
	if app.UpgradeDialog != nil {
		t.Fatalf("Esc must close dialog")
	}
}

func TestUpgradeDialogHomebrewChannelDisplayAndCopy(t *testing.T) {
	cases := []struct {
		name             string
		formula          string
		current, target  string
		targetPrerelease bool
		wantCmd          string
		wantContains     []string
		forbidContains   []string
	}{
		{
			name:             "beta_rc_to_stable_stays_on_beta_formula",
			formula:          install.BrewFormulaBeta,
			current:          "2.0.0-rc.4",
			target:           "2.0.0",
			targetPrerelease: false,
			wantCmd:          "brew update && brew trust dualface/tap && brew upgrade dualface/tap/kander-beta && hash -r",
			wantContains:     []string{"v2.0.0-rc.4", "v2.0.0", "Homebrew (kander-beta)", "brew upgrade dualface/tap/kander-beta"},
			forbidContains:   []string{"brew uninstall", "brew install dualface/tap/kander"},
		},
		{
			name:             "beta_stable_to_next_beta_stays_on_beta_formula",
			formula:          install.BrewFormulaBeta,
			current:          "2.0.3",
			target:           "2.1.0-beta.1",
			targetPrerelease: true,
			wantCmd:          "brew update && brew trust dualface/tap && brew upgrade dualface/tap/kander-beta && hash -r",
			wantContains:     []string{"v2.0.3", "v2.1.0-beta.1", "Homebrew (kander-beta)", "brew upgrade dualface/tap/kander-beta"},
			forbidContains:   []string{"brew uninstall", "brew install dualface/tap/kander"},
		},
		{
			name:             "stable_stays_on_stable_formula",
			formula:          install.BrewFormulaStable,
			current:          "2.0.3",
			target:           "2.0.4",
			targetPrerelease: false,
			wantCmd:          "brew update && brew trust dualface/tap && brew upgrade dualface/tap/kander && hash -r",
			wantContains:     []string{"v2.0.3", "v2.0.4", "Homebrew (kander)", "brew upgrade dualface/tap/kander"},
			forbidContains:   []string{"kander-beta", "brew uninstall"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			app := newUpgradeTestApp(t)
			app.Width, app.Height = 110, 30
			rem := sampleUpgradeReminder(t, "darwin", "arm64", install.InstallMethodHomebrew, tc.formula, tc.current, tc.target, tc.targetPrerelease)
			app.UpgradeReminder = &rem

			var copied string
			app.CopyFn = func(s string) (bool, string) {
				copied = s
				return true, ""
			}

			app.HandleKey("u")
			if app.UpgradeDialog == nil {
				t.Fatalf("pressing u must open upgrade dialog")
			}
			rendered := ansi.Strip(app.View())
			for _, want := range tc.wantContains {
				if !strings.Contains(rendered, want) {
					t.Errorf("dialog missing %q:\n%s", want, rendered)
				}
			}
			for _, bad := range tc.forbidContains {
				if strings.Contains(rendered, bad) {
					t.Errorf("dialog must not contain %q:\n%s", bad, rendered)
				}
			}

			app.HandleKey("y")
			if copied != tc.wantCmd {
				t.Fatalf("copied = %q, want %q", copied, tc.wantCmd)
			}
		})
	}
}

func TestUpgradeKeyBlockedByOverlays(t *testing.T) {
	rem := sampleUpgradeReminder(t, "linux", "amd64", install.InstallMethodHomebrew, install.BrewFormulaStable, "2.0.0", "2.0.1", false)

	t.Run("import_prompt", func(t *testing.T) {
		app := newUpgradeTestApp(t)
		app.UpgradeReminder = &rem
		app.openImportPrompt(menu.AutoImportDecision{
			Status: menu.AutoImportNeeded,
			Plan:   &menu.AutoImportPlan{Summary: "import test"},
		}, false)
		app.HandleKey("u")
		if app.UpgradeDialog != nil {
			t.Fatalf("u must be ignored while ImportPrompt is open")
		}
	})

	t.Run("welcome_overlay", func(t *testing.T) {
		app := newUpgradeTestApp(t)
		app.Model.SetBoard(BoardPayload{})
		app.UpgradeReminder = &rem
		if !app.shouldShowWelcome() {
			t.Fatalf("expected welcome overlay on empty board")
		}
		app.HandleKey("u")
		if app.UpgradeDialog != nil {
			t.Fatalf("u must be ignored while welcome overlay is open")
		}
	})

	t.Run("help_and_search", func(t *testing.T) {
		app := newUpgradeTestApp(t)
		app.UpgradeReminder = &rem
		app.openHelp()
		app.HandleKey("u")
		if app.UpgradeDialog != nil {
			t.Fatalf("u must not open upgrade dialog when Help is open")
		}
		app.Searching = true
		app.HandleKey("u")
		if app.UpgradeDialog != nil || app.Model.Query != "u" {
			t.Fatalf("u must type into search query while searching")
		}
	})
}

func TestHelpListsUpgradeKey(t *testing.T) {
	langtest.PreserveSelection(t, config.CLILanguage, config.ApplyLanguageArgument)
	for _, lang := range []string{"en", "cn", "ja"} {
		config.ApplyLanguageArgument([]string{"--lang=" + lang})
		app := newUpgradeTestApp(t)
		app.Width, app.Height = 120, 40
		app.openHelp()
		rendered := ansi.Strip(app.View())
		want := config.Text("upgrade.help_entry")
		if !strings.Contains(rendered, want) {
			t.Errorf("help in %s missing %q", lang, want)
		}
	}
}
