package tui

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/install"
	"github.com/dualface/kander/v2/internal/menu"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/server"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

func newAutoRestartTestApp(t *testing.T, cfg autoRestartConfig) (*App, *time.Time) {
	t.Helper()
	payload := BoardPayload{
		Tasks: []Task{
			{TaskID: "20270101-first-task", Title: "First Task", State: "todo"},
			{TaskID: "20270101-second-task", Title: "Second Task", State: "todo"},
			{TaskID: "20270101-working-task", Title: "Working Task", State: "working"},
			{TaskID: "20270101-archived-task", Title: "Archived Task", State: "archived"},
		},
	}
	now := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	app := newApp(
		false,
		60,
		tuiPageContext(),
		func() (BoardPayload, error) { return payload, nil },
		func(id string) (Task, error) {
			for _, task := range payload.Tasks {
				if task.TaskID == id {
					task.Document = "# " + task.Title + "\n\nLine 1\nLine 2\nLine 3\nLine 4\nLine 5\n"
					return task, nil
				}
			}
			return Task{}, errors.New("not found")
		},
		"dark",
		3,
		nil,
		func(string) (bool, string) { return true, "" },
	)
	app.Now = func() time.Time { return now }
	app.Model.SetBoard(payload)
	app.Width, app.Height = 100, 30
	app.autoRestart = newAutoRestartController(cfg)
	if app.autoRestart != nil {
		app.autoRestart.jitter = func() time.Duration { return 200 * time.Millisecond }
	}
	return app, &now
}

func runAutoRestartCmd(t *testing.T, app *App) bool {
	t.Helper()
	cmd := app.takeAutoRestart()
	if cmd == nil {
		return false
	}
	msg := cmd().(workMsg)
	app.applyWork(msg.payload)
	return true
}

func stubAutoRestartRunHooks(t *testing.T, clientHome, runningVer string, fromGlobal, packaged, isWin bool) {
	t.Helper()
	oldFrom, oldPkg, oldHome, oldVer, oldWin := runningFromGlobalEntry, isPackagedInstall, autoRestartClientHome, currentRunningVersion, isWindowsPlatform
	runningFromGlobalEntry = func() (bool, error) { return fromGlobal, nil }
	isPackagedInstall = func() bool { return packaged }
	autoRestartClientHome = func() (string, error) { return clientHome, nil }
	currentRunningVersion = func() string { return runningVer }
	isWindowsPlatform = func() bool { return isWin }
	t.Cleanup(func() {
		runningFromGlobalEntry, isPackagedInstall, autoRestartClientHome, currentRunningVersion, isWindowsPlatform = oldFrom, oldPkg, oldHome, oldVer, oldWin
	})
}

func TestAutoRestartEligibility(t *testing.T) {
	home := t.TempDir()
	cases := []struct {
		name       string
		fromGlobal bool
		packaged   bool
		isWin      bool
		depth      int
		wantMode   autoRestartMode
	}{
		{"dev or non-global disabled", false, false, false, 0, autoRestartModeDisabled},
		{"non-global packaged still disabled", false, true, true, 0, autoRestartModeDisabled},
		{"msix notice only", true, true, true, 0, autoRestartModeNoticeOnly},
		{"unix global exec", true, false, false, 0, autoRestartModeExec},
		{"unix ignores windows depth", true, false, false, 8, autoRestartModeExec},
		{"windows below depth cap exec", true, false, true, 4, autoRestartModeExec},
		{"windows at depth cap notice only", true, false, true, 5, autoRestartModeNoticeOnly},
		{"windows above depth cap notice only", true, false, true, 7, autoRestartModeNoticeOnly},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stubAutoRestartRunHooks(t, home, "2.1.0", tc.fromGlobal, tc.packaged, tc.isWin)
			cfg := captureAutoRestartConfig(tuiRestartBootstrap{Depth: tc.depth}, []string{"--lang", "en"})
			testassert.Eq(t, cfg.Mode, tc.wantMode)
			testassert.Eq(t, cfg.RunningVersion, "2.1.0")
			testassert.True(t, slices.Equal(cfg.OrigArgs, []string{"--lang", "en"}))
			ctrl := newAutoRestartController(cfg)
			if tc.wantMode == autoRestartModeDisabled {
				testassert.Nil(t, ctrl)
			} else {
				testassert.NotNil(t, ctrl)
			}
		})
	}
}

func TestAutoRestartStatGatedPollingAndWorkerState(t *testing.T) {
	home := t.TempDir()
	workerPath := filepath.Join(home, remote.WorkerRecordName)
	exePath := filepath.Join(home, "kander")
	testassert.NoErr(t, os.WriteFile(exePath, []byte("bin"), 0o700))

	app, now := newAutoRestartTestApp(t, autoRestartConfig{
		ClientHome:     home,
		RunningVersion: "2.1.0",
		Mode:           autoRestartModeExec,
	})
	inspectCalls := 0
	probeCalls := 0
	status := remote.WorkerStatus{
		Run:         remote.WorkerRunning,
		RecordState: remote.WorkerRecordRecorded,
		Record:      remote.WorkerRecord{Version: "2.1.0", Executable: exePath},
	}
	app.autoRestart.inspectWorker = func(string) (remote.WorkerStatus, error) {
		inspectCalls++
		return status, nil
	}
	app.autoRestart.globalEntry = func() (string, error) { return exePath, nil }
	app.autoRestart.probeVersion = func(context.Context, string) (string, error) {
		probeCalls++
		return "2.1.1", nil
	}

	app.autoRestartTick()
	testassert.False(t, runAutoRestartCmd(t, app), "missing worker.json must not inspect")
	testassert.Eq(t, inspectCalls, 0)

	testassert.NoErr(t, os.WriteFile(workerPath, []byte(`{"version":"2.1.0"}`), 0o600))
	*now = now.Add(autoRestartPollInterval)
	app.autoRestartTick()
	testassert.True(t, runAutoRestartCmd(t, app), "first stat must trigger inspect")
	testassert.Eq(t, inspectCalls, 1)
	testassert.Eq(t, probeCalls, 0, "same version must not probe binary")
	_, hasStatus := app.autoRestartStatus()
	testassert.False(t, hasStatus)

	*now = now.Add(autoRestartPollInterval)
	app.autoRestartTick()
	testassert.False(t, runAutoRestartCmd(t, app), "unchanged stat must not re-inspect")
	testassert.Eq(t, inspectCalls, 1)

	status.Record.Version = "2.0.9"
	testassert.NoErr(t, os.WriteFile(workerPath, []byte(`{"version":"2.0.9","pad":1}`), 0o600))
	*now = now.Add(autoRestartPollInterval)
	app.autoRestartTick()
	testassert.True(t, runAutoRestartCmd(t, app))
	testassert.Eq(t, inspectCalls, 2)
	testassert.Eq(t, probeCalls, 0, "downgrade must never probe")

	status = remote.WorkerStatus{
		Run:         remote.WorkerStopped,
		RecordState: remote.WorkerRecordRecorded,
		Record:      remote.WorkerRecord{Version: "2.2.0", Executable: exePath},
	}
	testassert.NoErr(t, os.WriteFile(workerPath, []byte(`{"version":"2.2.0","pad":12}`), 0o600))
	*now = now.Add(autoRestartPollInterval)
	app.autoRestartTick()
	testassert.True(t, runAutoRestartCmd(t, app))
	testassert.Eq(t, probeCalls, 0, "stopped worker must not probe")
	_, hasStatus = app.autoRestartStatus()
	testassert.False(t, hasStatus)

	status = remote.WorkerStatus{
		Run:         remote.WorkerRunning,
		RecordState: remote.WorkerRecordUnknown,
		Record:      remote.WorkerRecord{Version: "2.2.0", Executable: exePath},
	}
	testassert.NoErr(t, os.WriteFile(workerPath, []byte(`{"version":"2.2.0","pad":123}`), 0o600))
	*now = now.Add(autoRestartPollInterval)
	app.autoRestartTick()
	testassert.True(t, runAutoRestartCmd(t, app))
	testassert.Eq(t, probeCalls, 0, "unrecorded worker must not probe")
	_, hasStatus = app.autoRestartStatus()
	testassert.False(t, hasStatus)
}

func TestAutoRestartProbeGuardrailsBackoffAndQuitCancel(t *testing.T) {
	home := t.TempDir()
	workerPath := filepath.Join(home, remote.WorkerRecordName)
	exeA := filepath.Join(home, "kander-a")
	exeB := filepath.Join(home, "kander-b")
	testassert.NoErr(t, os.WriteFile(exeA, []byte("a"), 0o700))
	testassert.NoErr(t, os.WriteFile(exeB, []byte("b"), 0o700))
	testassert.NoErr(t, os.WriteFile(workerPath, []byte(`{"version":"2.1.2"}`), 0o600))

	app, now := newAutoRestartTestApp(t, autoRestartConfig{
		ClientHome:     home,
		RunningVersion: "2.1.0",
		Mode:           autoRestartModeExec,
	})
	step := 0
	statCalls := 0
	inspectCalls := 0
	probeCalls := 0
	app.autoRestart.statWorkerRecord = func(h string) (os.FileInfo, error) {
		statCalls++
		return defaultStatWorkerRecord(h)
	}
	app.autoRestart.inspectWorker = func(string) (remote.WorkerStatus, error) {
		inspectCalls++
		return remote.WorkerStatus{
			Run:         remote.WorkerRunning,
			RecordState: remote.WorkerRecordRecorded,
			Record:      remote.WorkerRecord{Version: "2.1.2", Executable: exeA},
		}, nil
	}
	app.autoRestart.globalEntry = func() (string, error) {
		if step == 0 {
			return exeB, nil
		}
		return exeA, nil
	}
	app.autoRestart.probeVersion = func(context.Context, string) (string, error) {
		probeCalls++
		switch step {
		case 1:
			return "", errors.New("probe failed")
		case 2:
			return "2.1.1", nil
		default:
			return "2.1.2", nil
		}
	}

	app.autoRestartTick()
	testassert.True(t, runAutoRestartCmd(t, app))
	testassert.True(t, app.Running, "mismatched executable must not quit")
	testassert.Nil(t, app.autoRestart.ready)
	testassert.Eq(t, app.autoRestart.nextRetryAt, now.Add(5*time.Second))
	testassert.Eq(t, inspectCalls, 1)

	*now = now.Add(4 * time.Second)
	app.autoRestartTick()
	testassert.False(t, runAutoRestartCmd(t, app), "must wait for 5s backoff")

	step = 1
	*now = now.Add(1 * time.Second)
	app.autoRestartTick()
	testassert.True(t, runAutoRestartCmd(t, app))
	testassert.True(t, app.Running, "probe error must not quit")
	testassert.Eq(t, app.autoRestart.nextRetryAt, now.Add(15*time.Second))
	testassert.Eq(t, inspectCalls, 1, "unchanged worker.json retry must not re-run InspectWorker")

	step = 2
	*now = now.Add(15 * time.Second)
	app.autoRestartTick()
	testassert.True(t, runAutoRestartCmd(t, app))
	testassert.True(t, app.Running, "probed version older than worker must not quit")
	testassert.Eq(t, app.autoRestart.nextRetryAt, now.Add(60*time.Second))
	testassert.Eq(t, inspectCalls, 1)

	statsBeforeBackoff := statCalls
	probesBeforeBackoff := probeCalls
	*now = now.Add(2500 * time.Millisecond)
	app.autoRestartTick()
	testassert.False(t, runAutoRestartCmd(t, app), "must stay in 60s backoff at +2.5s")
	testassert.Eq(t, statCalls, statsBeforeBackoff+1, "stat must keep running every 2.5s during 60s backoff")
	testassert.Eq(t, inspectCalls, 1)

	*now = now.Add(2500 * time.Millisecond)
	app.autoRestartTick()
	testassert.False(t, runAutoRestartCmd(t, app), "must stay in 60s backoff at +5s")
	testassert.Eq(t, statCalls, statsBeforeBackoff+2, "stat must keep running at +5s during 60s backoff")
	testassert.Eq(t, inspectCalls, 1)
	testassert.Eq(t, probeCalls, probesBeforeBackoff)

	step = 3
	*now = now.Add(55 * time.Second)
	app.autoRestartTick()
	testassert.True(t, runAutoRestartCmd(t, app))
	testassert.Eq(t, inspectCalls, 1, "60s backoff expiry with unchanged worker.json must not re-run InspectWorker")
	testassert.Eq(t, probeCalls, probesBeforeBackoff+1, "60s backoff expiry must retry binary probe")
	testassert.NotNil(t, app.autoRestart.ready)
	testassert.Eq(t, app.autoRestart.ready.TargetVersion, "2.1.2")

	quitApp, _ := newAutoRestartTestApp(t, autoRestartConfig{
		ClientHome:     home,
		RunningVersion: "2.1.0",
		Mode:           autoRestartModeExec,
	})
	started := make(chan struct{})
	cancelled := make(chan struct{})
	quitApp.autoRestart.inspectWorker = func(string) (remote.WorkerStatus, error) {
		return remote.WorkerStatus{
			Run:         remote.WorkerRunning,
			RecordState: remote.WorkerRecordRecorded,
			Record:      remote.WorkerRecord{Version: "2.1.2", Executable: exeA},
		}, nil
	}
	quitApp.autoRestart.globalEntry = func() (string, error) { return exeA, nil }
	quitApp.autoRestart.probeVersion = func(ctx context.Context, _ string) (string, error) {
		close(started)
		<-ctx.Done()
		close(cancelled)
		return "", ctx.Err()
	}
	quitApp.autoRestartTick()
	cmd := quitApp.takeAutoRestart()
	testassert.NotNil(t, cmd)
	done := make(chan workMsg, 1)
	go func() { done <- cmd().(workMsg) }()
	<-started
	quitApp.HandleKey("q")
	<-cancelled
	<-done
	testassert.False(t, quitApp.Running)
	testassert.Nil(t, quitApp.pendingRestartExec)
}

func TestAutoRestartIdleGateAndInputGrace(t *testing.T) {
	home := t.TempDir()
	cfg := autoRestartConfig{ClientHome: home, RunningVersion: "2.1.0", Mode: autoRestartModeExec}

	blockers := []struct {
		name  string
		apply func(a *App, now *time.Time)
	}{
		{"workInFlight", func(a *App, _ *time.Time) { a.workInFlight = 1 }},
		{"pendingWork", func(a *App, _ *time.Time) { a.pendingWork = func() any { return nil } }},
		{"pendingShell", func(a *App, _ *time.Time) { a.pendingShell = func() {} }},
		{"focusRunning", func(a *App, _ *time.Time) { a.focusRunning = true }},
		{"issuesImporting", func(a *App, _ *time.Time) { a.issuesImporting = true }},
		{"importInspectPending", func(a *App, _ *time.Time) { a.importInspectQueued = true }},
		{"importRunCancel", func(a *App, _ *time.Time) { a.importRunCancel = func() {} }},
		{"overviewSwitchCancel", func(a *App, _ *time.Time) { a.overviewSwitchCancel = func() {} }},
		{"Chat", func(a *App, _ *time.Time) { a.Chat = &chatBox{} }},
		{"Options", func(a *App, _ *time.Time) { a.Options = &optionsPanel{} }},
		{"TaskActions", func(a *App, _ *time.Time) { a.TaskActions = &taskActions{} }},
		{"StartConfirmation", func(a *App, _ *time.Time) { a.StartConfirmation = &startDialog{} }},
		{"Takeover", func(a *App, _ *time.Time) { a.Takeover = &takeoverState{} }},
		{"ImportPrompt", func(a *App, _ *time.Time) { a.ImportPrompt = &importPromptDialog{} }},
		{"Issues", func(a *App, _ *time.Time) { a.Issues = &issuesState{} }},
		{"UpgradeDialog", func(a *App, _ *time.Time) { a.UpgradeDialog = &upgradeDialog{} }},
		{"RulesStatusDialog", func(a *App, _ *time.Time) { a.RulesStatusDialog = &rulesStatusDialog{} }},
		{"WhatsNew", func(a *App, _ *time.Time) { a.WhatsNew = &whatsNewDialog{} }},
		{"Help", func(a *App, _ *time.Time) { a.Help = true }},
		{"Searching", func(a *App, _ *time.Time) { a.Searching = true }},
		{"DetailSearching", func(a *App, _ *time.Time) { a.DetailSearching = true }},
		{"DetailSelectMode", func(a *App, _ *time.Time) { a.DetailSelectMode = "char" }},
		{"DetailPendingG", func(a *App, _ *time.Time) { a.DetailPendingG = true }},
		{"DetailOp", func(a *App, _ *time.Time) { a.DetailOp = "y" }},
		{"DetailFindWait", func(a *App, _ *time.Time) { a.DetailFindWait = "f" }},
		{"DetailObjWait", func(a *App, _ *time.Time) { a.DetailObjWait = "i" }},
		{"MouseSelecting", func(a *App, _ *time.Time) { a.MouseSelecting = true }},
		{"recentKeyInput", func(a *App, _ *time.Time) {
			a.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'j'}})
		}},
		{"recentMousePress", func(a *App, _ *time.Time) {
			a.Update(tea.MouseMsg{Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
		}},
		{"recentMouseWheel", func(a *App, _ *time.Time) {
			a.Update(tea.MouseMsg{Action: tea.MouseActionPress, Button: tea.MouseButtonWheelDown})
		}},
	}

	for _, tc := range blockers {
		t.Run("blocks/"+tc.name, func(t *testing.T) {
			app, now := newAutoRestartTestApp(t, cfg)
			app.autoRestart.ready = &readyRestart{
				Executable:    filepath.Join(home, "kander"),
				TargetVersion: "2.1.1",
				ReadyAt:       *now,
			}
			tc.apply(app, now)
			testassert.False(t, app.isAutoRestartIdle(), "%s must block idle", tc.name)
			app.autoRestartTick()
			testassert.True(t, app.Running, "%s must defer auto-restart", tc.name)
			testassert.Nil(t, app.pendingRestartExec)
			st, ok := app.autoRestartStatus()
			testassert.True(t, ok)
			testassert.Contains(t, st.full, "v2.1.1")
		})
	}

	t.Run("hover mouse does not reset grace and non-blockers allow restart", func(t *testing.T) {
		app, now := newAutoRestartTestApp(t, cfg)
		app.Model.RefreshError = "temporary timeout"
		app.Model.Stale = true
		app.boardInFlightSeq = 1
		app.Detail = &Task{TaskID: "20270101-first-task", Title: "First Task", State: "todo"}
		app.Update(tea.MouseMsg{Action: tea.MouseActionMotion, Button: tea.MouseButtonNone})
		testassert.True(t, app.lastInputAt.IsZero(), "mouse hover must not update lastInputAt")
		testassert.True(t, app.isAutoRestartIdle(), "read-only detail, stale, refresh error must not block")

		app.Detail = nil
		app.openOverview()
		testassert.True(t, app.isAutoRestartIdle(), "read-only overview must not block")

		app.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'j'}})
		testassert.False(t, app.isAutoRestartIdle())
		*now = now.Add(1999 * time.Millisecond)
		testassert.False(t, app.isAutoRestartIdle())
		*now = now.Add(1 * time.Millisecond)
		testassert.True(t, app.isAutoRestartIdle())
	})
}

func TestAutoRestartJitterAndOSC11Drain(t *testing.T) {
	home := t.TempDir()
	cfg := autoRestartConfig{ClientHome: home, RunningVersion: "2.1.0", Mode: autoRestartModeExec}
	app, now := newAutoRestartTestApp(t, cfg)
	app.autoRestart.jitter = func() time.Duration { return 300 * time.Millisecond }
	app.probe = newBackgroundProbe(backgroundProbePeriod, backgroundProbeTimeout, backgroundProbeHold, backgroundProbeStripGrace, true)
	app.probe.enabled.Store(true)

	app.Chat = &chatBox{}
	app.autoRestart.probeInFlight = 1
	app.applyAutoRestartProbe(autoRestartProbeResult{
		seq:           1,
		outcome:       autoRestartOutcomeReady,
		executable:    filepath.Join(home, "kander"),
		targetVersion: "2.1.1",
	})
	testassert.NotNil(t, app.autoRestart.ready)
	testassert.True(t, app.autoRestart.ready.ReadyAt.IsZero(), "jitter must not start while Chat is open")

	*now = now.Add(time.Second)
	app.autoRestartTick()
	testassert.True(t, app.Running)
	testassert.False(t, app.autoRestart.draining)

	app.Chat = nil
	app.Update(tea.KeyMsg{Type: tea.KeyEsc})
	*now = now.Add(autoRestartInputGrace)
	app.probe.deadline.Store(now.Add(250 * time.Millisecond).UnixNano())
	app.autoRestartTick()
	testassert.True(t, app.Running, "first idle tick must start 300ms stagger instead of quitting")
	testassert.False(t, app.autoRestart.draining, "first idle tick must not enter draining before stagger elapses")
	testassert.False(t, app.probe.suspend.Load())

	*now = now.Add(300 * time.Millisecond)
	app.probe.deadline.Store(now.Add(250 * time.Millisecond).UnixNano())
	app.autoRestartTick()
	testassert.True(t, app.Running, "must wait for in-flight OSC 11 drain")
	testassert.True(t, app.autoRestart.draining, "must enter draining after 300ms idle stagger")
	testassert.True(t, app.probe.suspend.Load(), "must suspend new OSC 11 queries during drain")

	app.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'j'}})
	app.autoRestartTick()
	testassert.False(t, app.autoRestart.draining, "user input during drain must abort drain")
	testassert.True(t, app.autoRestart.ready.ReadyAt.IsZero(), "user input must clear stagger timer")
	testassert.False(t, app.probe.suspend.Load(), "aborting drain must re-enable OSC 11 probe")

	*now = now.Add(autoRestartInputGrace)
	app.autoRestartTick()
	testassert.False(t, app.autoRestart.draining, "must stagger again after returning to idle")
	*now = now.Add(300 * time.Millisecond)
	app.probe.deadline.Store(now.Add(250 * time.Millisecond).UnixNano())
	app.autoRestartTick()
	testassert.True(t, app.Running)
	testassert.True(t, app.probe.suspend.Load())

	app.probe.capture(true, true)
	app.autoRestartTick()
	testassert.False(t, app.Running, "must quit once OSC 11 reply drained")
	testassert.NotNil(t, app.pendingRestartExec)
	testassert.Eq(t, app.pendingRestartExec.TargetVersion, "2.1.1")

	timeoutApp, tNow := newAutoRestartTestApp(t, cfg)
	timeoutApp.autoRestart.jitter = func() time.Duration { return 0 }
	timeoutApp.probe = newBackgroundProbe(backgroundProbePeriod, backgroundProbeTimeout, backgroundProbeHold, backgroundProbeStripGrace, true)
	timeoutApp.probe.enabled.Store(true)
	timeoutApp.probe.deadline.Store(tNow.Add(time.Second).UnixNano())
	timeoutApp.autoRestart.ready = &readyRestart{
		Executable:    filepath.Join(home, "kander"),
		TargetVersion: "2.1.1",
	}
	timeoutApp.autoRestartTick()
	testassert.True(t, timeoutApp.Running)
	*tNow = tNow.Add(backgroundProbeTimeout)
	timeoutApp.autoRestartTick()
	testassert.False(t, timeoutApp.Running, "must quit after 250ms OSC 11 drain timeout")
}

func TestAutoRestartStateSnapshotWriteRestoreCleanupAndDraftGuard(t *testing.T) {
	home := t.TempDir()
	now := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)

	t.Run("board detail and overview restore plus stale cleanup", func(t *testing.T) {
		state := tuiRestartState{
			Schema:         restartStateSchema,
			FromVersion:    "2.1.0",
			SavedAt:        now,
			View:           "board",
			ColumnState:    "todo",
			SelectedTaskID: "20270101-second-task",
			ShowArchived:   true,
			Query:          "Second",
			ChatDraft:      "unsent prompt",
		}
		path, err := writeRestartState(home, state)
		testassert.NoErr(t, err)
		if runtime.GOOS != "windows" {
			info, err := os.Stat(path)
			testassert.NoErr(t, err)
			testassert.Eq(t, info.Mode().Perm(), os.FileMode(0o600))
		}

		stalePath := filepath.Join(restartStateDir(home), "999-old.json")
		freshPath := filepath.Join(restartStateDir(home), "999-fresh.json")
		testassert.NoErr(t, os.WriteFile(stalePath, []byte(`{"schema":1}`), 0o600))
		testassert.NoErr(t, os.WriteFile(freshPath, []byte(`{"schema":1}`), 0o600))
		oldTime := now.Add(-15 * time.Minute)
		testassert.NoErr(t, os.Chtimes(stalePath, oldTime, oldTime))
		freshTime := now.Add(-2 * time.Minute)
		testassert.NoErr(t, os.Chtimes(freshPath, freshTime, freshTime))

		restored := consumeRestartState(home, path, now)
		testassert.NotNil(t, restored)
		testassert.Eq(t, restored.ChatDraft, "unsent prompt")
		testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Stat(path))), "consumed state file must be deleted")
		testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Stat(stalePath))), "stale file >10m must be removed")
		testassert.NoErr(t, testassert.ErrOf(os.Stat(freshPath)), "fresh file must be kept")

		app, _ := newAutoRestartTestApp(t, autoRestartConfig{ClientHome: home, RunningVersion: "2.1.1", Mode: autoRestartModeExec})
		app.applyRestartState(restored)
		testassert.Eq(t, app.chatDraft, "unsent prompt")
		testassert.True(t, app.Model.ShowArchived)
		testassert.Eq(t, app.Model.Query, "Second")
		sel := app.Model.SelectedTask()
		testassert.NotNil(t, sel)
		testassert.Eq(t, sel.TaskID, "20270101-second-task")

		detailApp, _ := newAutoRestartTestApp(t, autoRestartConfig{ClientHome: home, RunningVersion: "2.1.1", Mode: autoRestartModeExec})
		detailApp.applyRestartState(&tuiRestartState{
			Schema:       restartStateSchema,
			View:         "detail",
			DetailTaskID: "20270101-working-task",
			DetailScroll: 4,
			ChatDraft:    "detail draft",
		})
		testassert.NotNil(t, detailApp.Detail)
		testassert.Eq(t, detailApp.Detail.TaskID, "20270101-working-task")
		testassert.Eq(t, detailApp.DetailScroll, 4)
		testassert.Eq(t, detailApp.detailQueuedID, "20270101-working-task")
		testassert.Eq(t, detailApp.chatDraft, "detail draft")

		ovApp, _ := newAutoRestartTestApp(t, autoRestartConfig{ClientHome: home, RunningVersion: "2.1.1", Mode: autoRestartModeExec})
		ovApp.applyRestartState(&tuiRestartState{
			Schema:            restartStateSchema,
			View:              "overview",
			OverviewProjectID: "p-two",
		})
		testassert.NotNil(t, ovApp.Overview)
		ovApp.overviewInFlightSeq = 1
		ovApp.overviewInFlightInst = ovApp.Overview.instance
		ovApp.overviewReadQueued = false
		ovApp.applyOverviewRead(overviewReadResult{
			instance: ovApp.Overview.instance,
			seq:      1,
			snapshot: OverviewSnapshot{
				Projects: []OverviewProject{
					{ID: "p-one", Name: "One", Current: true},
					{ID: "p-two", Name: "Two"},
				},
			},
		})
		testassert.Eq(t, ovApp.Overview.selectedID, "p-two")
		testassert.Eq(t, ovApp.Overview.selected, 1)
	})

	t.Run("invalid corrupt wrong schema outside and symlink fallback silently", func(t *testing.T) {
		dir := restartStateDir(home)
		testassert.NoErr(t, os.MkdirAll(dir, 0o700))

		testassert.Nil(t, consumeRestartState(home, filepath.Join(dir, "missing.json"), now))

		corrupt := filepath.Join(dir, "corrupt.json")
		testassert.NoErr(t, os.WriteFile(corrupt, []byte("{bad"), 0o600))
		testassert.Nil(t, consumeRestartState(home, corrupt, now))
		testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Stat(corrupt))), "corrupt file should still be removed")

		wrongSchema := filepath.Join(dir, "schema2.json")
		raw, _ := json.Marshal(tuiRestartState{Schema: 2, ChatDraft: "x"})
		testassert.NoErr(t, os.WriteFile(wrongSchema, raw, 0o600))
		testassert.Nil(t, consumeRestartState(home, wrongSchema, now))

		outside := filepath.Join(home, "outside.json")
		raw1, _ := json.Marshal(tuiRestartState{Schema: 1, ChatDraft: "outside"})
		testassert.NoErr(t, os.WriteFile(outside, raw1, 0o600))
		testassert.Nil(t, consumeRestartState(home, outside, now))
		testassert.NoErr(t, testassert.ErrOf(os.Stat(outside)), "outside file must not be deleted")

		if runtime.GOOS != "windows" {
			link := filepath.Join(dir, "link.json")
			testassert.NoErr(t, os.Symlink(outside, link))
			testassert.Nil(t, consumeRestartState(home, link, now))
			testassert.NoErr(t, testassert.ErrOf(os.Stat(outside)), "symlink target must not be deleted")
		}
	})

	t.Run("write failure protects chatDraft and allows empty draft", func(t *testing.T) {
		cfg := autoRestartConfig{ClientHome: home, RunningVersion: "2.1.0", Mode: autoRestartModeExec}
		app, nowPtr := newAutoRestartTestApp(t, cfg)
		app.chatDraft = "important draft"
		app.autoRestart.writeState = func(string, tuiRestartState) (string, error) {
			return "", errors.New("disk full")
		}
		app.autoRestart.ready = &readyRestart{
			Executable:    filepath.Join(home, "kander"),
			TargetVersion: "2.1.1",
			ReadyAt:       *nowPtr,
		}
		app.autoRestartTick()
		testassert.True(t, app.Running, "write failure with chatDraft must defer quit")
		testassert.Nil(t, app.pendingRestartExec)
		testassert.NotEq(t, app.transientNotice(), "", "write failure with chatDraft must show notice")

		app.chatDraft = ""
		*nowPtr = nowPtr.Add(5 * time.Second)
		app.autoRestartTick()
		*nowPtr = nowPtr.Add(200 * time.Millisecond)
		app.autoRestartTick()
		testassert.False(t, app.Running, "write failure with empty chatDraft must allow quit")
		testassert.NotNil(t, app.pendingRestartExec)
		testassert.Eq(t, app.pendingRestartExec.StateFile, "")
	})
}

func TestAutoRestartRunBootstrapLoopBreakerAndHandoffFallback(t *testing.T) {
	t.Run("bootstrap unsets env skips startup checks restores state and shows 4s notice", func(t *testing.T) {
		_, _, capturedPtr := setupStartupRun(t, startupRunOpts{
			writeConfig: true,
			language:    "en",
			checkCopy: func() (bool, int) {
				t.Fatal("restart bootstrap must skip checkStartupCopy")
				return true, 1
			},
		})
		oldCheck, oldDoc, oldOther := checkStartupInstall, runStartupDoctor, runningOtherBinary
		checkStartupInstall = func() menu.StartupInstall {
			t.Fatal("restart bootstrap must skip checkStartupInstall")
			return menu.StartupInstall{}
		}
		runStartupDoctor = func() { t.Fatal("restart bootstrap must skip firstDoctor") }
		runningOtherBinary = func() (install.OtherBinary, bool) {
			t.Fatal("restart bootstrap must skip warnOtherBinary")
			return install.OtherBinary{}, false
		}
		t.Cleanup(func() { checkStartupInstall, runStartupDoctor, runningOtherBinary = oldCheck, oldDoc, oldOther })

		home, err := remote.Home()
		testassert.NoErr(t, err)
		stubAutoRestartRunHooks(t, home, "2.1.1", true, false, false)

		store, err := server.Open(server.Options{DataDir: t.TempDir(), Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
		testassert.NoErr(t, err)
		t.Cleanup(func() { _ = store.Close() })
		httpServer := httptest.NewServer(store.Handler())
		t.Cleanup(httpServer.Close)
		cli, err := client.New(httpServer.URL, "restart-host")
		testassert.NoErr(t, err)
		proj, err := cli.Register(t.Context(), "restart-demo", "")
		testassert.NoErr(t, err)
		_, err = cli.Project(proj.ID).NewTask(t.Context(), "", api.NewTask{Type: "feature", Slug: "card-one", Title: "Card One", Language: "en"})
		testassert.NoErr(t, err)
		t2, err := cli.Project(proj.ID).NewTask(t.Context(), "", api.NewTask{Type: "feature", Slug: "card-two", Title: "Card Two", Language: "en"})
		testassert.NoErr(t, err)
		testkit.WriteConfig(t, filepath.Join(".", config.OverlayFilename), map[string]any{
			"server":  map[string]string{"url": httpServer.URL},
			"project": map[string]string{"name": "restart-demo"},
		})

		stateFile, err := writeRestartState(home, tuiRestartState{
			Schema:         restartStateSchema,
			FromVersion:    "2.1.0",
			SavedAt:        time.Now().UTC(),
			View:           "board",
			ColumnState:    "backlog",
			SelectedTaskID: t2.TaskID,
			ChatDraft:      "preserved draft",
		})
		testassert.NoErr(t, err)

		t.Setenv(envTUIRestartFrom, "2.1.0")
		t.Setenv(envTUIRestartTarget, "2.1.1")
		t.Setenv(envTUIRestartDepth, "2")
		t.Setenv(envTUIRestartState, stateFile)

		testassert.Eq(t, Run(), 0)
		testassert.Eq(t, os.Getenv(envTUIRestartFrom), "")
		testassert.Eq(t, os.Getenv(envTUIRestartTarget), "")
		testassert.Eq(t, os.Getenv(envTUIRestartDepth), "")
		testassert.Eq(t, os.Getenv(envTUIRestartState), "")
		testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Stat(stateFile))))

		app := *capturedPtr
		testassert.NotNil(t, app)
		testassert.Eq(t, app.chatDraft, "preserved draft")
		testassert.NotNil(t, app.Model.SelectedTask())
		testassert.Eq(t, app.Model.SelectedTask().TaskID, t2.TaskID)
		testassert.Contains(t, app.CopyNotice, "v2.1.1")
		remaining := app.CopyNoticeUntil.Sub(app.Now())
		testassert.True(t, remaining > 0 && remaining <= autoRestartNoticeDuration+time.Second, "notice duration=%v", remaining)
	})

	t.Run("same version loop breaker disables auto-exec and shows manual notice", func(t *testing.T) {
		_, _, capturedPtr := setupStartupRun(t, startupRunOpts{writeConfig: true, language: "en", skipInstall: true, stampVer: true})
		bindStartupService(t)
		home, err := remote.Home()
		testassert.NoErr(t, err)
		stubAutoRestartRunHooks(t, home, "2.1.0", true, false, false)

		t.Setenv(envTUIRestartFrom, "2.1.0")
		t.Setenv(envTUIRestartTarget, "2.1.1")
		t.Setenv(envTUIRestartDepth, "1")

		testassert.Eq(t, Run(), 0)
		app := *capturedPtr
		testassert.NotNil(t, app)
		testassert.NotNil(t, app.autoRestart)
		testassert.Eq(t, app.autoRestart.cfg.BlockedTarget, "2.1.1")
		testassert.Eq(t, app.CopyNotice, "", "same-version loop break must not show restarted notice")
		st, ok := app.autoRestartStatus()
		testassert.True(t, ok)
		testassert.Contains(t, st.full, "v2.1.1")
		testassert.Contains(t, st.full, "restart kander")

		res := runAutoRestartProbe(t.Context(), 1, app.autoRestart.cfg, nil,
			func(string) (remote.WorkerStatus, error) {
				return remote.WorkerStatus{
					Run:         remote.WorkerRunning,
					RecordState: remote.WorkerRecordRecorded,
					Record:      remote.WorkerRecord{Version: "2.1.1", Executable: "/bin/kander"},
				}, nil
			},
			func() (string, error) { t.Fatal("blocked target must not probe globalEntry"); return "", nil },
			func(string, string) bool { return true },
			func(context.Context, string) (string, error) {
				t.Fatal("blocked target must not probe version")
				return "", nil
			},
		)
		testassert.Eq(t, res.outcome, autoRestartOutcomeManual)
		testassert.Eq(t, res.targetVersion, "2.1.1")
	})

	t.Run("handoff failure removes state file and reopens board with draft and manual notice", func(t *testing.T) {
		setupStartupRun(t, startupRunOpts{writeConfig: true, language: "en", skipInstall: true, stampVer: true})
		bindStartupService(t)
		home, err := remote.Home()
		testassert.NoErr(t, err)
		stubAutoRestartRunHooks(t, home, "2.1.0", true, false, true)

		stateFile, err := writeRestartState(home, tuiRestartState{Schema: restartStateSchema, ChatDraft: "draft"})
		testassert.NoErr(t, err)

		oldHandoff := handoffProcess
		t.Cleanup(func() { handoffProcess = oldHandoff })
		var gotDest string
		var gotArgv, gotEnv []string
		handoffProcess = func(dest string, argv, env []string) error {
			gotDest, gotArgv, gotEnv = dest, argv, env
			return errors.New("exec failed")
		}

		runs := 0
		var secondApp *App
		runBoardTUI = func(app *App) error {
			runs++
			if runs == 1 {
				app.pendingRestartExec = &restartExecPlan{
					ClientHome:    home,
					Executable:    filepath.Join(home, "kander.exe"),
					OrigArgs:      []string{"--lang", "en"},
					FromVersion:   "2.1.0",
					TargetVersion: "2.1.1",
					NextDepth:     1,
					StateFile:     stateFile,
					Snapshot:      tuiRestartState{Schema: restartStateSchema, View: "board", ChatDraft: "survive failure"},
				}
				return nil
			}
			secondApp = app
			return nil
		}

		testassert.Eq(t, Run(), 0)
		testassert.Eq(t, runs, 2, "handoff failure must re-enter board instead of exiting to shell")
		testassert.Eq(t, gotDest, filepath.Join(home, "kander.exe"))
		testassert.True(t, slices.Equal(gotArgv, []string{filepath.Join(home, "kander.exe"), "--lang", "en"}))
		testassert.True(t, slices.Contains(gotEnv, envTUIRestartFrom+"=2.1.0"))
		testassert.True(t, slices.Contains(gotEnv, envTUIRestartTarget+"=2.1.1"))
		testassert.True(t, slices.Contains(gotEnv, envTUIRestartDepth+"=1"))
		testassert.True(t, slices.Contains(gotEnv, envTUIRestartState+"="+stateFile))
		testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Stat(stateFile))), "unconsumed state file must be deleted on handoff error")
		testassert.NotNil(t, secondApp)
		testassert.Eq(t, secondApp.chatDraft, "survive failure")
		testassert.Contains(t, secondApp.CopyNotice, "v2.1.1")
		st, ok := secondApp.autoRestartStatus()
		testassert.True(t, ok)
		testassert.Contains(t, st.full, "v2.1.1")
	})
}

func TestAutoRestartWindowsDepthCapMSIXStatusBarAndLocales(t *testing.T) {
	home := t.TempDir()

	for _, tc := range []struct {
		name  string
		isWin bool
		depth int
		mode  autoRestartMode
	}{
		{"msix notice only", true, 0, autoRestartModeNoticeOnly},
		{"windows depth cap 5 notice only", true, 5, autoRestartModeNoticeOnly},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testassert.NoErr(t, os.WriteFile(filepath.Join(home, remote.WorkerRecordName), []byte(`{"version":"2.1.2"}`), 0o600))
			app, _ := newAutoRestartTestApp(t, autoRestartConfig{
				ClientHome:     home,
				RunningVersion: "2.1.0",
				Mode:           tc.mode,
				Depth:          tc.depth,
				IsWindows:      tc.isWin,
			})
			app.autoRestart.inspectWorker = func(string) (remote.WorkerStatus, error) {
				return remote.WorkerStatus{
					Run:         remote.WorkerRunning,
					RecordState: remote.WorkerRecordRecorded,
					Record:      remote.WorkerRecord{Version: "2.1.2", Executable: filepath.Join(home, "kander.exe")},
				}, nil
			}
			app.autoRestart.globalEntry = func() (string, error) { t.Fatal("notice-only must not call globalEntry"); return "", nil }
			app.autoRestart.probeVersion = func(context.Context, string) (string, error) {
				t.Fatal("notice-only must not probe binary")
				return "", nil
			}
			app.autoRestartTick()
			testassert.True(t, runAutoRestartCmd(t, app))
			app.autoRestartTick()
			testassert.True(t, app.Running, "notice-only must never auto-quit")
			testassert.Nil(t, app.pendingRestartExec)
			st, ok := app.autoRestartStatus()
			testassert.True(t, ok)
			testassert.Contains(t, st.full, "v2.1.2")
		})
	}

	t.Run("status bar replaces upgrade reminder at 80 and 40 columns", func(t *testing.T) {
		preserveLanguageSelection(t)
		config.BindConfigLanguage(&config.Config{Language: "en"})
		app, now := newAutoRestartTestApp(t, autoRestartConfig{
			ClientHome:     home,
			RunningVersion: "2.1.0",
			Mode:           autoRestartModeExec,
		})
		rem := sampleUpgradeReminder(t, "linux", "amd64", install.InstallMethodDirect, "", "2.1.0", "2.1.1", false)
		app.UpgradeReminder = &rem
		app.autoRestart.ready = &readyRestart{
			Executable:    filepath.Join(home, "kander"),
			TargetVersion: "2.1.1",
			ReadyAt:       now.Add(time.Minute),
		}

		for _, width := range []int{80, 40} {
			app.Width = width
			bar := ansi.Strip(app.renderStatusBar(themePalette("dark"), width, 3))
			testassert.False(t, displayWidth(bar) > width, "width=%d bar=%q (%d)", width, bar, displayWidth(bar))
			testassert.NotContains(t, bar, "u update", "restart status must replace UpgradeReminder at width=%d: %q", width, bar)
			testassert.Contains(t, bar, "c chat", "base entries must stay visible at width=%d: %q", width, bar)
			for _, hit := range app.statusHits {
				testassert.NotEq(t, hit.action, statusActionUpgrade)
				testassert.NotEq(t, hit.action, statusActionNone)
			}
			if width == 80 {
				testassert.Contains(t, bar, "↻ v2.1.1 ready")
			} else {
				testassert.Contains(t, bar, "↻ v2.1.1")
			}
		}
	})

	t.Run("five locales define all auto-restart keys", func(t *testing.T) {
		preserveLanguageSelection(t)
		keys := []string{
			"upgrade.restart_deferred",
			"upgrade.restart_deferred_short",
			"upgrade.restart_manual",
			"upgrade.restart_manual_short",
			"upgrade.restarted_notice",
			"upgrade.restart_failed_notice",
		}
		for _, lang := range []string{"en", "cn", "zh-TW", "ja", "ko"} {
			config.BindConfigLanguage(&config.Config{Language: lang})
			for _, key := range keys {
				got := config.Text(key, "v2.1.1")
				testassert.NotEq(t, got, key, "lang=%s missing key=%s", lang, key)
				testassert.Contains(t, got, "v2.1.1", "lang=%s key=%s missing version placeholder: %q", lang, key, got)
				testassert.False(t, strings.Contains(got, "{{."), "lang=%s key=%s unrendered template: %q", lang, key, got)
			}
		}
	})
}
