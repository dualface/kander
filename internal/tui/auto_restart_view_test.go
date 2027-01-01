package tui

import (
	"context"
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

func TestAutoRestartProgramJitterTimerFiresAtExactDelay(t *testing.T) {
	home := t.TempDir()
	app, now := newAutoRestartTestApp(t, autoRestartConfig{
		ClientHome:     home,
		RunningVersion: "2.1.0",
		Mode:           autoRestartModeExec,
	})
	app.autoRestart.jitter = func() time.Duration { return 450 * time.Millisecond }
	app.autoRestart.ready = &readyRestart{
		Executable:    filepath.Join(home, "kander"),
		TargetVersion: "2.1.1",
	}

	prog := program{app: app}
	_, cmd := prog.Update(tickMsg(*now))
	testassert.NotNil(t, cmd)
	testassert.True(t, app.Running, "first idle tick must schedule 450ms timer instead of quitting")
	testassert.False(t, app.autoRestart.draining)
	testassert.False(t, app.autoRestart.jitterQueued, "takePending must consume queued jitter timer")
	scheduledSeq := app.autoRestart.jitterSeq
	testassert.True(t, scheduledSeq > 0)

	*now = now.Add(200 * time.Millisecond)
	_, _ = prog.Update(tickMsg(*now))
	testassert.True(t, app.Running, "+200ms tick must still wait for 450ms stagger")
	testassert.False(t, app.autoRestart.draining)

	*now = now.Add(200 * time.Millisecond)
	_, _ = prog.Update(tickMsg(*now))
	testassert.True(t, app.Running, "+400ms tick must still wait for 450ms stagger")
	testassert.False(t, app.autoRestart.draining)

	*now = now.Add(50 * time.Millisecond)
	_, quitCmd := prog.Update(autoRestartJitterMsg{seq: scheduledSeq})
	testassert.False(t, app.Running, "+450ms jitter message must enter exit without waiting for +600ms tick")
	testassert.NotNil(t, app.pendingRestartExec)
	testassert.NotNil(t, quitCmd)
}

func TestAutoRestartSearchAndOverviewSwitchFooters(t *testing.T) {
	preserveLanguageSelection(t)
	config.BindConfigLanguage(&config.Config{Language: "en"})
	home := t.TempDir()

	t.Run("board search preserves search help and shows deferred restart notice", func(t *testing.T) {
		app, _ := newAutoRestartTestApp(t, autoRestartConfig{
			ClientHome:     home,
			RunningVersion: "2.1.0",
			Mode:           autoRestartModeExec,
		})
		app.Width, app.Height = 80, 24
		app.Model.FocusState("todo")
		app.autoRestart.ready = &readyRestart{
			Executable:    filepath.Join(home, "kander"),
			TargetVersion: "2.1.1",
		}
		app.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'/'}})
		testassert.True(t, app.Searching)

		footer := lastViewLine(app.View())
		testassert.False(t, displayWidth(footer) > 80, "search footer overflow: %q", footer)
		testassert.Contains(t, footer, app.Context.SearchHelp, "search help missing: %q", footer)
		testassert.Contains(t, footer, "↻ v2.1.1 ready · restarts when idle", "deferred notice missing during search: %q", footer)
	})

	t.Run("overview async switch preserves switching progress and shows deferred restart notice", func(t *testing.T) {
		app, _ := newAutoRestartTestApp(t, autoRestartConfig{
			ClientHome:     home,
			RunningVersion: "2.1.0",
			Mode:           autoRestartModeExec,
		})
		app.Width, app.Height = 80, 24
		app.Model.FocusState("todo")
		app.autoRestart.ready = &readyRestart{
			Executable:    filepath.Join(home, "kander"),
			TargetVersion: "2.1.1",
		}
		app.OpenProjectSession = func(ctx context.Context, _, _, _ string) (*remote.Session, []string, error) {
			<-ctx.Done()
			return nil, nil, ctx.Err()
		}
		app.openOverview()
		app.Overview.hasSnapshot = true
		app.Overview.loading = false
		app.Overview.snapshot = OverviewSnapshot{
			ServerURL: "http://127.0.0.1:1",
			Projects: []OverviewProject{
				{ID: "p-1", Name: "Alpha", Current: true},
				{ID: "p-2", Name: "Beta", LocalRoot: home},
			},
		}
		app.Overview.selected = 1
		app.Overview.selectedID = "p-2"

		app.Update(tea.KeyMsg{Type: tea.KeyEnter})
		testassert.NotNil(t, app.Overview.dialog)
		app.Update(tea.KeyMsg{Type: tea.KeyEnter})
		testassert.NotNil(t, app.Overview.switching)
		testassert.NotNil(t, app.overviewSwitchCancel)
		defer app.cancelOverviewSwitch()

		footer := lastViewLine(app.View())
		testassert.False(t, displayWidth(footer) > 80, "switch footer overflow: %q", footer)
		testassert.Contains(t, footer, "Switching to Beta", "switching progress missing: %q", footer)
		testassert.Contains(t, footer, "↻ v2.1.1 ready · restarts when idle", "deferred notice missing during switch: %q", footer)
	})
}

func TestAutoRestartProgramDrainTimerCapsOSC11WaitAt250ms(t *testing.T) {
	home := t.TempDir()
	app, now := newAutoRestartTestApp(t, autoRestartConfig{
		ClientHome:     home,
		RunningVersion: "2.1.0",
		Mode:           autoRestartModeExec,
	})
	app.autoRestart.jitter = func() time.Duration { return 210 * time.Millisecond }
	app.autoRestart.ready = &readyRestart{
		Executable:    filepath.Join(home, "kander"),
		TargetVersion: "2.1.1",
	}
	app.Theme = "auto"
	app.probe = newBackgroundProbe(backgroundProbePeriod, backgroundProbeTimeout, backgroundProbeHold, backgroundProbeStripGrace, true)
	app.probe.enabled.Store(true)
	app.probe.lastIssue.Store(now.UnixNano())

	prog := program{app: app}
	_, _ = prog.Update(tickMsg(*now))
	jitterSeq := app.autoRestart.jitterSeq
	testassert.True(t, app.Running)
	testassert.False(t, app.autoRestart.draining)

	*now = now.Add(200 * time.Millisecond)
	app.probe.deadline.Store(now.Add(250 * time.Millisecond).UnixNano())
	_, _ = prog.Update(tickMsg(*now))
	testassert.True(t, app.Running)
	testassert.False(t, app.autoRestart.draining)

	*now = now.Add(10 * time.Millisecond)
	_, drainCmd := prog.Update(autoRestartJitterMsg{seq: jitterSeq})
	testassert.NotNil(t, drainCmd, "entering drain with in-flight OSC 11 must schedule one-shot drain timer")
	testassert.True(t, app.Running)
	testassert.True(t, app.autoRestart.draining)
	testassert.True(t, app.probe.suspend.Load())
	testassert.False(t, app.autoRestart.drainQueued)
	drainSeq := app.autoRestart.drainSeq
	testassert.True(t, drainSeq > 0)

	*now = now.Add(190 * time.Millisecond)
	_, _ = prog.Update(tickMsg(*now))
	testassert.True(t, app.Running, "+400ms tick must still wait while query is in flight")
	testassert.True(t, app.autoRestart.draining)

	*now = now.Add(25 * time.Millisecond)
	app.probe.capture(true, true)

	*now = now.Add(35 * time.Millisecond)
	_, quitCmd := prog.Update(autoRestartDrainMsg{seq: drainSeq})
	testassert.False(t, app.Running, "+460ms drain timer must request quit within 250ms of drain start")
	testassert.NotNil(t, app.pendingRestartExec)
	testassert.NotNil(t, quitCmd)
}

func TestAutoRestartCopyNoticePreservesDeferredRestartHint(t *testing.T) {
	preserveLanguageSelection(t)
	config.BindConfigLanguage(&config.Config{Language: "en"})
	home := t.TempDir()

	newReadyApp := func(t *testing.T) *App {
		t.Helper()
		app, _ := newAutoRestartTestApp(t, autoRestartConfig{
			ClientHome:     home,
			RunningVersion: "2.1.0",
			Mode:           autoRestartModeExec,
		})
		app.Width, app.Height = 80, 24
		app.Model.FocusState("todo")
		app.autoRestart.ready = &readyRestart{
			Executable:    filepath.Join(home, "kander"),
			TargetVersion: "2.1.1",
		}
		return app
	}

	t.Run("board y copy", func(t *testing.T) {
		app := newReadyApp(t)
		app.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
		footer := lastViewLine(app.View())
		testassert.False(t, displayWidth(footer) > 80, "board copy footer overflow: %q", footer)
		testassert.Contains(t, footer, "Copied", "board copy notice missing: %q", footer)
		testassert.Contains(t, footer, "↻ v2.1.1 ready · restarts when idle", "deferred notice hidden by board copy: %q", footer)
	})

	t.Run("detail yy copy", func(t *testing.T) {
		app := newReadyApp(t)
		app.openDetail()
		app.Detail.Document = "Detail body line one\nDetail body line two"
		app.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'j'}})
		app.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
		app.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
		footer := lastViewLine(app.View())
		testassert.False(t, displayWidth(footer) > 80, "detail copy footer overflow: %q", footer)
		testassert.Contains(t, footer, "Copied", "detail copy notice missing: %q", footer)
		testassert.Contains(t, footer, "↻ v2.1.1 ready · restarts when idle", "deferred notice hidden by detail copy: %q", footer)
	})

	t.Run("board y then overview p", func(t *testing.T) {
		app := newReadyApp(t)
		app.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
		app.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'p'}})
		testassert.NotNil(t, app.Overview)
		footer := lastViewLine(app.View())
		testassert.False(t, displayWidth(footer) > 80, "overview copy footer overflow: %q", footer)
		testassert.Contains(t, footer, "Copied", "overview copy notice missing: %q", footer)
		testassert.Contains(t, footer, "↻ v2.1.1 ready · restarts when idle", "deferred notice hidden on overview copy: %q", footer)
	})
}
