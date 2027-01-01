package tui

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/install"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/testassert"
)

func lastViewLine(view string) string {
	lines := strings.Split(ansi.Strip(view), "\n")
	if len(lines) == 0 {
		return ""
	}
	return lines[len(lines)-1]
}

func TestAutoRestartDetailAndOverviewFooters(t *testing.T) {
	preserveLanguageSelection(t)
	config.BindConfigLanguage(&config.Config{Language: "en"})
	home := t.TempDir()

	t.Run("detail and overview render deferred and manual notices at 80 columns", func(t *testing.T) {
		for _, modeCase := range []struct {
			name     string
			mode     autoRestartMode
			setup    func(a *App)
			wantText string
		}{
			{
				name: "deferred",
				mode: autoRestartModeExec,
				setup: func(a *App) {
					a.autoRestart.ready = &readyRestart{
						Executable:    filepath.Join(home, "kander"),
						TargetVersion: "2.1.1",
					}
					a.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'j'}})
				},
				wantText: "↻ v2.1.1 ready · restarts when idle",
			},
			{
				name: "manual notice-only",
				mode: autoRestartModeNoticeOnly,
				setup: func(a *App) {
					a.autoRestart.manualVersion = "2.1.1"
				},
				wantText: "↻ v2.1.1 installed · restart kander",
			},
		} {
			t.Run(modeCase.name, func(t *testing.T) {
				detailApp, _ := newAutoRestartTestApp(t, autoRestartConfig{
					ClientHome:     home,
					RunningVersion: "2.1.0",
					Mode:           modeCase.mode,
				})
				detailApp.Width, detailApp.Height = 80, 24
				detailApp.openDetail()
				modeCase.setup(detailApp)
				detailFooter := lastViewLine(detailApp.View())
				testassert.False(t, displayWidth(detailFooter) > 80, "detail footer overflow: %q", detailFooter)
				testassert.Contains(t, detailFooter, modeCase.wantText, "detail footer=%q", detailFooter)

				ovApp, _ := newAutoRestartTestApp(t, autoRestartConfig{
					ClientHome:     home,
					RunningVersion: "2.1.0",
					Mode:           modeCase.mode,
				})
				ovApp.Width, ovApp.Height = 80, 24
				ovApp.openOverview()
				ovApp.Overview.hasSnapshot = true
				ovApp.Overview.loading = false
				ovApp.Overview.snapshot = OverviewSnapshot{
					Projects: []OverviewProject{{ID: "p-1", Name: "Demo", Current: true}},
				}
				ovApp.Overview.selected = 0
				ovApp.Overview.selectedID = "p-1"
				modeCase.setup(ovApp)
				ovFooter := lastViewLine(ovApp.View())
				testassert.False(t, displayWidth(ovFooter) > 80, "overview footer overflow: %q", ovFooter)
				testassert.Contains(t, ovFooter, modeCase.wantText, "overview footer=%q", ovFooter)
			})
		}
	})

	t.Run("overview restore shows 4s success notice and handoff failure shows failed then manual notice", func(t *testing.T) {
		_, _, capturedPtr := setupStartupRun(t, startupRunOpts{writeConfig: true, language: "en", skipInstall: true, stampVer: true})
		bindStartupService(t)
		clientHome, err := remote.Home()
		testassert.NoErr(t, err)
		stubAutoRestartRunHooks(t, clientHome, "2.1.1", true, false, false)

		stateFile, err := writeRestartState(clientHome, tuiRestartState{
			Schema:            restartStateSchema,
			FromVersion:       "2.1.0",
			SavedAt:           time.Now().UTC(),
			View:              "overview",
			OverviewProjectID: "p-two",
		})
		testassert.NoErr(t, err)
		t.Setenv(envTUIRestartFrom, "2.1.0")
		t.Setenv(envTUIRestartTarget, "2.1.1")
		t.Setenv(envTUIRestartState, stateFile)

		testassert.Eq(t, Run(), 0)
		app := *capturedPtr
		testassert.NotNil(t, app)
		testassert.NotNil(t, app.Overview)
		app.Width, app.Height = 80, 24
		now := app.CopyNoticeUntil.Add(-autoRestartNoticeDuration)
		app.Now = func() time.Time { return now }

		footer := lastViewLine(app.View())
		testassert.Contains(t, footer, "Restarted to v2.1.1", "overview restore must show restarted notice: %q", footer)
		now = now.Add(autoRestartNoticeDuration)
		footerAfter := lastViewLine(app.View())
		testassert.NotContains(t, footerAfter, "Restarted to v2.1.1", "4s notice must expire on overview: %q", footerAfter)

		setupStartupRun(t, startupRunOpts{writeConfig: true, language: "en", skipInstall: true, stampVer: true})
		bindStartupService(t)
		failHome, err := remote.Home()
		testassert.NoErr(t, err)
		stubAutoRestartRunHooks(t, failHome, "2.1.0", true, false, false)

		oldHandoff := handoffProcess
		t.Cleanup(func() { handoffProcess = oldHandoff })
		handoffProcess = func(string, []string, []string) error { return errors.New("exec failed") }

		runs := 0
		var recovered *App
		runBoardTUI = func(a *App) error {
			runs++
			if runs == 1 {
				a.pendingRestartExec = &restartExecPlan{
					ClientHome:    failHome,
					Executable:    filepath.Join(failHome, "kander"),
					FromVersion:   "2.1.0",
					TargetVersion: "2.1.1",
					Snapshot:      tuiRestartState{Schema: restartStateSchema, View: "overview", OverviewProjectID: "p-two"},
				}
				return nil
			}
			recovered = a
			return nil
		}
		testassert.Eq(t, Run(), 0)
		testassert.Eq(t, runs, 2)
		testassert.NotNil(t, recovered)
		testassert.NotNil(t, recovered.Overview)
		recovered.Width, recovered.Height = 80, 24
		fNow := recovered.CopyNoticeUntil.Add(-autoRestartNoticeDuration)
		recovered.Now = func() time.Time { return fNow }

		failFooter := lastViewLine(recovered.View())
		testassert.Contains(t, failFooter, "Auto-restart to v2.1.1 failed", "overview handoff failure must show failure notice: %q", failFooter)
		fNow = fNow.Add(autoRestartNoticeDuration)
		manualFooter := lastViewLine(recovered.View())
		testassert.Contains(t, manualFooter, "↻ v2.1.1 installed · restart kander", "overview handoff failure must fall back to manual notice: %q", manualFooter)
	})
}

func TestAutoRestartNarrowStatusBarAllLocalesIncludingJapanese(t *testing.T) {
	preserveLanguageSelection(t)
	home := t.TempDir()

	for _, lang := range []string{"ja", "en", "cn", "zh-TW", "ko"} {
		for _, modeCase := range []struct {
			name  string
			setup func(a *App)
		}{
			{
				name: "deferred",
				setup: func(a *App) {
					a.autoRestart.ready = &readyRestart{
						Executable:    filepath.Join(home, "kander"),
						TargetVersion: "2.1.1",
					}
				},
			},
			{
				name: "manual",
				setup: func(a *App) {
					a.autoRestart.manualVersion = "2.1.1"
				},
			},
		} {
			t.Run(lang+"/"+modeCase.name, func(t *testing.T) {
				config.BindConfigLanguage(&config.Config{Language: lang})
				app, _ := newAutoRestartTestApp(t, autoRestartConfig{
					ClientHome:     home,
					RunningVersion: "2.1.0",
					Mode:           autoRestartModeExec,
				})
				app.Context = tuiPageContext()
				rem := sampleUpgradeReminder(t, "linux", "amd64", install.InstallMethodDirect, "", "2.1.0", "2.1.1", false)
				app.UpgradeReminder = &rem
				modeCase.setup(app)

				for _, width := range []int{80, 40} {
					app.Width = width
					bar := ansi.Strip(app.renderStatusBar(themePalette("dark"), width, 3))
					testassert.False(t, strings.Contains(bar, "\n"), "lang=%s width=%d must stay single-line: %q", lang, width, bar)
					testassert.False(t, displayWidth(bar) > width, "lang=%s width=%d overflow=%d bar=%q", lang, width, displayWidth(bar), bar)
					testassert.Contains(t, bar, "↻ v2.1.1", "lang=%s width=%d must keep restart notice visible: %q", lang, width, bar)
					testassert.NotContains(t, bar, config.Text("upgrade.status_entry", "v2.1.1"), "lang=%s width=%d must replace UpgradeReminder: %q", lang, width, bar)
				}
			})
		}
	}
}
