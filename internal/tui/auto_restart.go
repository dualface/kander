package tui

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	randv2 "math/rand/v2"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/install"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/version"
)

const (
	envTUIRestartFrom   = "KANDER_TUI_RESTART_FROM"
	envTUIRestartTarget = "KANDER_TUI_RESTART_TARGET"
	envTUIRestartDepth  = "KANDER_TUI_RESTART_DEPTH"
	envTUIRestartState  = "KANDER_TUI_RESTART_STATE"

	autoRestartPollInterval   = 2500 * time.Millisecond
	autoRestartInputGrace     = 2 * time.Second
	autoRestartJitterMin      = 100 * time.Millisecond
	autoRestartJitterMax      = 500 * time.Millisecond
	autoRestartNoticeDuration = 4 * time.Second
	maxWindowsRestartDepth    = 5
	restartStateMaxAge        = 10 * time.Minute
	restartStateSchema        = 1
	restartStateDirName       = "tui-restart"
)

var autoRestartBackoffs = []time.Duration{
	5 * time.Second,
	15 * time.Second,
	60 * time.Second,
}

var (
	runningFromGlobalEntry = install.RunningFromGlobalEntry
	isPackagedInstall      = install.Packaged
	handoffProcess         = install.HandoffProcess
	autoRestartClientHome  = remote.Home
	currentRunningVersion  = version.String
	isWindowsPlatform      = func() bool { return runtime.GOOS == "windows" }
)

type autoRestartMode int

const (
	autoRestartModeDisabled autoRestartMode = iota
	autoRestartModeNoticeOnly
	autoRestartModeExec
)

type tuiRestartBootstrap struct {
	Active        bool
	FromVersion   string
	TargetVersion string
	Depth         int
	StateFile     string
}

type autoRestartConfig struct {
	ClientHome     string
	RunningVersion string
	OrigArgs       []string
	Mode           autoRestartMode
	Depth          int
	BlockedTarget  string
	LoopBlocked    bool
	ManualVersion  string
	IsWindows      bool
}

type tuiRestartState struct {
	Schema            int       `json:"schema"`
	FromVersion       string    `json:"from_version"`
	SavedAt           time.Time `json:"saved_at"`
	View              string    `json:"view"`
	ColumnState       string    `json:"column_state"`
	SelectedTaskID    string    `json:"selected_task_id"`
	ShowArchived      bool      `json:"show_archived"`
	Query             string    `json:"query"`
	DetailTaskID      string    `json:"detail_task_id"`
	DetailScroll      int       `json:"detail_scroll"`
	OverviewProjectID string    `json:"overview_project_id"`
	ChatDraft         string    `json:"chat_draft"`
}

type readyRestart struct {
	Executable    string
	TargetVersion string
	ReadyAt       time.Time
}

type restartExecPlan struct {
	ClientHome    string
	Executable    string
	OrigArgs      []string
	FromVersion   string
	TargetVersion string
	NextDepth     int
	StateFile     string
	Snapshot      tuiRestartState
}

type restartRecoveryState struct {
	Snapshot     tuiRestartState
	FailedTarget string
}

type autoRestartProbeOutcome int

const (
	autoRestartOutcomeNone autoRestartProbeOutcome = iota
	autoRestartOutcomeManual
	autoRestartOutcomeReady
	autoRestartOutcomeRetryInspect
	autoRestartOutcomeRetryVerify
)

type cachedWorkerTarget struct {
	Version    string
	Executable string
}

type autoRestartProbeResult struct {
	seq              uint64
	outcome          autoRestartProbeOutcome
	executable       string
	targetVersion    string
	workerVersion    string
	workerExecutable string
	err              error
}

type autoRestartController struct {
	cfg autoRestartConfig

	statWorkerRecord func(home string) (os.FileInfo, error)
	inspectWorker    func(home string) (remote.WorkerStatus, error)
	globalEntry      func() (string, error)
	sameResolved     func(a, b string) bool
	probeVersion     func(ctx context.Context, path string) (string, error)
	jitter           func() time.Duration
	writeState       func(home string, state tuiRestartState) (string, error)

	lastPollAt      time.Time
	lastStat        os.FileInfo
	hasStat         bool
	probeQueued     bool
	probeVerifyOnly bool
	probeSeq        uint64
	probeInFlight   uint64
	probeCancel     context.CancelFunc

	cachedWorker *cachedWorkerTarget
	retryInspect bool
	retryVerify  bool
	retryAttempt int
	nextRetryAt  time.Time

	ready               *readyRestart
	manualVersion       string
	stickyManualVersion string
	draining            bool
	drainSince          time.Time
	stateWriteAttempt   int
	stateWriteRetryAt   time.Time
}

type autoRestartStatusText struct {
	full  string
	short string
}

func consumeRestartBootstrap() tuiRestartBootstrap {
	from := strings.TrimSpace(os.Getenv(envTUIRestartFrom))
	target := strings.TrimSpace(os.Getenv(envTUIRestartTarget))
	depthRaw := strings.TrimSpace(os.Getenv(envTUIRestartDepth))
	stateFile := strings.TrimSpace(os.Getenv(envTUIRestartState))
	_ = os.Unsetenv(envTUIRestartFrom)
	_ = os.Unsetenv(envTUIRestartTarget)
	_ = os.Unsetenv(envTUIRestartDepth)
	_ = os.Unsetenv(envTUIRestartState)
	depth := 0
	if n, err := strconv.Atoi(depthRaw); err == nil && n > 0 {
		depth = n
	}
	return tuiRestartBootstrap{
		Active:        from != "",
		FromVersion:   from,
		TargetVersion: target,
		Depth:         depth,
		StateFile:     stateFile,
	}
}

func captureAutoRestartConfig(bootstrap tuiRestartBootstrap, origArgs []string) autoRestartConfig {
	runningVer := strings.TrimSpace(currentRunningVersion())
	clientHome, homeErr := autoRestartClientHome()
	fromGlobal, _ := runningFromGlobalEntry()
	packaged := isPackagedInstall()
	isWin := isWindowsPlatform()

	mode := autoRestartModeDisabled
	switch {
	case homeErr != nil || strings.TrimSpace(clientHome) == "" || !fromGlobal:
		mode = autoRestartModeDisabled
	case packaged:
		mode = autoRestartModeNoticeOnly
	case isWin && bootstrap.Depth >= maxWindowsRestartDepth:
		mode = autoRestartModeNoticeOnly
	default:
		mode = autoRestartModeExec
	}

	cfg := autoRestartConfig{
		ClientHome:     clientHome,
		RunningVersion: runningVer,
		OrigArgs:       slices.Clone(origArgs),
		Mode:           mode,
		Depth:          bootstrap.Depth,
		IsWindows:      isWin,
	}
	if bootstrap.Active && mode != autoRestartModeDisabled && bootstrap.FromVersion == runningVer {
		cfg.BlockedTarget = bootstrap.TargetVersion
		cfg.LoopBlocked = bootstrap.TargetVersion == ""
		cfg.ManualVersion = cmp.Or(bootstrap.TargetVersion, runningVer)
	}
	return cfg
}

func newAutoRestartController(cfg autoRestartConfig) *autoRestartController {
	if cfg.Mode == autoRestartModeDisabled {
		return nil
	}
	return &autoRestartController{
		cfg:                 cfg,
		statWorkerRecord:    defaultStatWorkerRecord,
		inspectWorker:       remote.InspectWorker,
		globalEntry:         install.GlobalEntry,
		sameResolved:        defaultSameResolvedFile,
		probeVersion:        install.ProbeBinaryVersion,
		jitter:              defaultAutoRestartJitter,
		writeState:          writeRestartState,
		manualVersion:       cfg.ManualVersion,
		stickyManualVersion: cfg.ManualVersion,
	}
}

func defaultStatWorkerRecord(home string) (os.FileInfo, error) {
	return os.Stat(filepath.Join(home, remote.WorkerRecordName))
}

func defaultSameResolvedFile(a, b string) bool {
	if strings.TrimSpace(a) == "" || strings.TrimSpace(b) == "" {
		return false
	}
	left, err := os.Stat(a)
	if err != nil {
		return false
	}
	right, err := os.Stat(b)
	return err == nil && os.SameFile(left, right)
}

func defaultAutoRestartJitter() time.Duration {
	span := autoRestartJitterMax - autoRestartJitterMin
	if span <= 0 {
		return autoRestartJitterMin
	}
	return autoRestartJitterMin + time.Duration(randv2.Int64N(int64(span)+1))
}

func autoRestartBackoff(attempt int) time.Duration {
	if attempt < 0 {
		attempt = 0
	}
	if attempt >= len(autoRestartBackoffs) {
		return autoRestartBackoffs[len(autoRestartBackoffs)-1]
	}
	return autoRestartBackoffs[attempt]
}

func sameWorkerFileStat(a, b os.FileInfo) bool {
	if a == nil || b == nil {
		return false
	}
	return a.Size() == b.Size() && a.ModTime().Equal(b.ModTime()) && os.SameFile(a, b)
}

func (a *App) noteUserInput(msg tea.Msg) {
	switch event := msg.(type) {
	case tea.KeyMsg:
		a.lastInputAt = a.Now()
	case tea.MouseMsg:
		if event.Action != tea.MouseActionMotion || event.Button != tea.MouseButtonNone {
			a.lastInputAt = a.Now()
		}
	}
}

func (a *App) isAutoRestartIdle() bool {
	if a.workInFlight > 0 || a.pendingWork != nil || a.pendingShell != nil || a.focusRunning || a.issuesImporting {
		return false
	}
	if a.importInspectPending() || a.importRunCancel != nil || a.overviewSwitchCancel != nil {
		return false
	}
	if a.Chat != nil || a.Options != nil || a.TaskActions != nil || a.StartConfirmation != nil ||
		a.Takeover != nil || a.ImportPrompt != nil || a.Issues != nil ||
		a.UpgradeDialog != nil || a.RulesStatusDialog != nil || a.WhatsNew != nil || a.Help {
		return false
	}
	if a.Searching || a.DetailSearching || a.DetailSelectMode != "" || a.DetailPendingG ||
		a.DetailOp != "" || a.DetailFindWait != "" || a.DetailObjWait != "" || a.MouseSelecting {
		return false
	}
	if !a.lastInputAt.IsZero() && a.Now().Sub(a.lastInputAt) < autoRestartInputGrace {
		return false
	}
	return true
}

func (a *App) showAutoRestartNotice(message string) {
	a.startNotice = nil
	a.CopyNotice = strings.ReplaceAll(printableText(ansi.Strip(message)), "\n", " ")
	a.CopyNoticeUntil = a.Now().Add(autoRestartNoticeDuration)
}

func (a *App) autoRestartStatus() (autoRestartStatusText, bool) {
	c := a.autoRestart
	if c == nil || c.cfg.Mode == autoRestartModeDisabled {
		return autoRestartStatusText{}, false
	}
	if c.manualVersion != "" {
		ver := formatDisplayKanderVersion(c.manualVersion)
		return autoRestartStatusText{
			full:  t("upgrade.restart_manual", ver),
			short: t("upgrade.restart_manual_short", ver),
		}, true
	}
	if c.ready != nil {
		ver := formatDisplayKanderVersion(c.ready.TargetVersion)
		return autoRestartStatusText{
			full:  t("upgrade.restart_deferred", ver),
			short: t("upgrade.restart_deferred_short", ver),
		}, true
	}
	return autoRestartStatusText{}, false
}

func (a *App) cancelAutoRestart() {
	c := a.autoRestart
	if c == nil {
		return
	}
	if c.probeCancel != nil {
		c.probeCancel()
		c.probeCancel = nil
	}
	c.probeQueued = false
	c.probeVerifyOnly = false
	c.probeInFlight = 0
	c.probeSeq++
	c.draining = false
	c.drainSince = time.Time{}
}

func (a *App) stopAutoRestartDrain() {
	c := a.autoRestart
	if c == nil || !c.draining {
		return
	}
	c.draining = false
	c.drainSince = time.Time{}
	if a.probe != nil {
		a.probe.suspend.Store(false)
	}
}

func (a *App) autoRestartTick() {
	c := a.autoRestart
	if c == nil || c.cfg.Mode == autoRestartModeDisabled || !a.Running {
		return
	}
	now := a.Now()

	if c.ready != nil {
		if c.hasStat && !c.draining && !c.probeQueued && c.probeInFlight == 0 &&
			(c.lastPollAt.IsZero() || now.Sub(c.lastPollAt) >= autoRestartPollInterval) {
			c.lastPollAt = now
			info, err := c.statWorkerRecord(c.cfg.ClientHome)
			if err != nil {
				if os.IsNotExist(err) {
					c.hasStat = false
					c.lastStat = nil
					c.ready = nil
					c.cachedWorker = nil
					c.retryInspect = false
					c.retryVerify = false
					c.retryAttempt = 0
					c.nextRetryAt = time.Time{}
					c.manualVersion = c.stickyManualVersion
					return
				}
			} else if !sameWorkerFileStat(c.lastStat, info) {
				c.lastStat = info
				c.hasStat = true
				c.cachedWorker = nil
				c.retryInspect = false
				c.retryVerify = false
				c.retryAttempt = 0
				c.nextRetryAt = time.Time{}
				c.probeQueued = true
				c.probeVerifyOnly = false
				return
			}
		}

		if c.probeQueued || c.probeInFlight != 0 {
			c.ready.ReadyAt = time.Time{}
			a.stopAutoRestartDrain()
			return
		}
		if !a.isAutoRestartIdle() || (!c.stateWriteRetryAt.IsZero() && now.Before(c.stateWriteRetryAt)) {
			c.ready.ReadyAt = time.Time{}
			a.stopAutoRestartDrain()
			return
		}
		if c.ready.ReadyAt.IsZero() {
			c.ready.ReadyAt = now.Add(c.jitter())
		}
		if now.Before(c.ready.ReadyAt) {
			return
		}

		if !c.draining {
			c.draining = true
			c.drainSince = now
			if a.probe != nil {
				a.probe.suspend.Store(true)
			}
		}
		if a.probe != nil && a.probe.supported && a.probe.inFlightAt(now) && now.Sub(c.drainSince) < backgroundProbeTimeout {
			return
		}

		snap := a.captureRestartState(c.cfg.RunningVersion)
		writeFn := c.writeState
		if writeFn == nil {
			writeFn = writeRestartState
		}
		stateFile, err := writeFn(c.cfg.ClientHome, snap)
		if err != nil {
			if a.chatDraft != "" {
				c.ready.ReadyAt = time.Time{}
				a.stopAutoRestartDrain()
				delay := autoRestartBackoff(c.stateWriteAttempt)
				c.stateWriteAttempt++
				c.stateWriteRetryAt = now.Add(delay)
				a.showAutoRestartNotice(t("upgrade.restart_failed_notice", formatDisplayKanderVersion(c.ready.TargetVersion)))
				return
			}
			stateFile = ""
		}

		nextDepth := 0
		if c.cfg.IsWindows {
			nextDepth = c.cfg.Depth + 1
		}
		a.pendingRestartExec = &restartExecPlan{
			ClientHome:    c.cfg.ClientHome,
			Executable:    c.ready.Executable,
			OrigArgs:      slices.Clone(c.cfg.OrigArgs),
			FromVersion:   c.cfg.RunningVersion,
			TargetVersion: c.ready.TargetVersion,
			NextDepth:     nextDepth,
			StateFile:     stateFile,
			Snapshot:      snap,
		}
		a.requestQuit()
		return
	}

	if c.probeQueued || c.probeInFlight != 0 || c.draining {
		return
	}

	if c.lastPollAt.IsZero() || now.Sub(c.lastPollAt) >= autoRestartPollInterval {
		c.lastPollAt = now
		info, err := c.statWorkerRecord(c.cfg.ClientHome)
		if err != nil {
			if os.IsNotExist(err) {
				c.hasStat = false
				c.lastStat = nil
				c.cachedWorker = nil
				c.retryInspect = false
				c.retryVerify = false
				c.retryAttempt = 0
				c.nextRetryAt = time.Time{}
				c.manualVersion = c.stickyManualVersion
			}
			return
		}
		changed := !c.hasStat || !sameWorkerFileStat(c.lastStat, info)
		if changed {
			c.lastStat = info
			c.hasStat = true
			c.cachedWorker = nil
			c.retryInspect = false
			c.retryVerify = false
			c.retryAttempt = 0
			c.nextRetryAt = time.Time{}
			c.probeQueued = true
			c.probeVerifyOnly = false
			return
		}
	}

	if !c.hasStat {
		return
	}
	if c.retryInspect && !now.Before(c.nextRetryAt) {
		c.retryInspect = false
		c.probeQueued = true
		c.probeVerifyOnly = false
		return
	}
	if c.retryVerify && c.cachedWorker != nil && !now.Before(c.nextRetryAt) {
		c.retryVerify = false
		c.probeQueued = true
		c.probeVerifyOnly = true
	}
}

func (a *App) takeAutoRestart() tea.Cmd {
	c := a.autoRestart
	if c == nil || !c.probeQueued || c.probeInFlight != 0 || !a.Running {
		return nil
	}
	verifyOnly := c.probeVerifyOnly
	var cached *cachedWorkerTarget
	if verifyOnly && c.cachedWorker != nil {
		copied := *c.cachedWorker
		cached = &copied
	}
	c.probeQueued = false
	c.probeVerifyOnly = false
	c.probeSeq++
	seq := c.probeSeq
	c.probeInFlight = seq
	ctx, cancel := context.WithCancel(context.Background())
	c.probeCancel = cancel

	cfg := c.cfg
	inspectWorker := c.inspectWorker
	globalEntry := c.globalEntry
	sameResolved := c.sameResolved
	probeVersion := c.probeVersion

	return func() tea.Msg {
		defer cancel()
		return workMsg{payload: runAutoRestartProbe(ctx, seq, cfg, cached, inspectWorker, globalEntry, sameResolved, probeVersion)}
	}
}

func runAutoRestartProbe(
	ctx context.Context,
	seq uint64,
	cfg autoRestartConfig,
	cached *cachedWorkerTarget,
	inspectWorker func(string) (remote.WorkerStatus, error),
	globalEntry func() (string, error),
	sameResolved func(string, string) bool,
	probeVersion func(context.Context, string) (string, error),
) autoRestartProbeResult {
	var workerVer, workerExe string
	if cached != nil {
		workerVer = cached.Version
		workerExe = cached.Executable
	} else {
		status, err := inspectWorker(cfg.ClientHome)
		if err != nil {
			return autoRestartProbeResult{seq: seq, outcome: autoRestartOutcomeRetryInspect, err: err}
		}
		if status.Run != remote.WorkerRunning || status.RecordState != remote.WorkerRecordRecorded {
			return autoRestartProbeResult{seq: seq, outcome: autoRestartOutcomeNone}
		}
		workerVer = strings.TrimSpace(status.Record.Version)
		workerExe = strings.TrimSpace(status.Record.Executable)
	}
	if workerVer == "" || !version.NeedsUpgrade(cfg.RunningVersion, workerVer) {
		return autoRestartProbeResult{seq: seq, outcome: autoRestartOutcomeNone}
	}
	if cfg.LoopBlocked || (cfg.BlockedTarget != "" && workerVer == cfg.BlockedTarget) {
		return autoRestartProbeResult{seq: seq, outcome: autoRestartOutcomeManual, targetVersion: workerVer}
	}
	if cfg.Mode == autoRestartModeNoticeOnly {
		return autoRestartProbeResult{seq: seq, outcome: autoRestartOutcomeManual, targetVersion: workerVer}
	}

	targetExe, err := globalEntry()
	if err != nil || strings.TrimSpace(targetExe) == "" {
		if err == nil {
			err = errors.New("empty global entry")
		}
		return autoRestartProbeResult{
			seq:              seq,
			outcome:          autoRestartOutcomeRetryVerify,
			workerVersion:    workerVer,
			workerExecutable: workerExe,
			err:              err,
		}
	}
	if workerExe == "" || !sameResolved(targetExe, workerExe) {
		return autoRestartProbeResult{
			seq:              seq,
			outcome:          autoRestartOutcomeRetryVerify,
			workerVersion:    workerVer,
			workerExecutable: workerExe,
			err:              errors.New("global entry does not match worker executable"),
		}
	}

	probedVer, err := probeVersion(ctx, targetExe)
	if err != nil {
		return autoRestartProbeResult{
			seq:              seq,
			outcome:          autoRestartOutcomeRetryVerify,
			workerVersion:    workerVer,
			workerExecutable: workerExe,
			err:              err,
		}
	}
	probedVer = strings.TrimSpace(probedVer)
	if probedVer == "" || !version.NeedsUpgrade(cfg.RunningVersion, probedVer) || version.Compare(probedVer, workerVer) < 0 {
		return autoRestartProbeResult{
			seq:              seq,
			outcome:          autoRestartOutcomeRetryVerify,
			workerVersion:    workerVer,
			workerExecutable: workerExe,
			err:              fmt.Errorf("probed version %q does not satisfy worker version %q", probedVer, workerVer),
		}
	}
	if cfg.BlockedTarget != "" && probedVer == cfg.BlockedTarget {
		return autoRestartProbeResult{seq: seq, outcome: autoRestartOutcomeManual, targetVersion: probedVer}
	}
	return autoRestartProbeResult{
		seq:           seq,
		outcome:       autoRestartOutcomeReady,
		executable:    targetExe,
		targetVersion: probedVer,
	}
}

func (a *App) applyAutoRestartProbe(res autoRestartProbeResult) {
	c := a.autoRestart
	if c == nil || res.seq != c.probeInFlight || !a.Running {
		return
	}
	c.probeInFlight = 0
	c.probeCancel = nil
	now := a.Now()

	switch res.outcome {
	case autoRestartOutcomeNone:
		c.ready = nil
		c.cachedWorker = nil
		c.manualVersion = c.stickyManualVersion
		c.retryInspect = false
		c.retryVerify = false
		c.retryAttempt = 0
		c.nextRetryAt = time.Time{}
	case autoRestartOutcomeManual:
		c.ready = nil
		c.cachedWorker = nil
		c.manualVersion = res.targetVersion
		c.retryInspect = false
		c.retryVerify = false
		c.retryAttempt = 0
		c.nextRetryAt = time.Time{}
	case autoRestartOutcomeReady:
		c.manualVersion = ""
		c.cachedWorker = nil
		c.retryInspect = false
		c.retryVerify = false
		c.retryAttempt = 0
		c.nextRetryAt = time.Time{}
		c.stateWriteAttempt = 0
		c.stateWriteRetryAt = time.Time{}
		var readyAt time.Time
		if c.ready != nil && c.ready.Executable == res.executable && c.ready.TargetVersion == res.targetVersion {
			readyAt = c.ready.ReadyAt
		}
		c.ready = &readyRestart{
			Executable:    res.executable,
			TargetVersion: res.targetVersion,
			ReadyAt:       readyAt,
		}
	case autoRestartOutcomeRetryInspect:
		c.ready = nil
		c.cachedWorker = nil
		delay := autoRestartBackoff(c.retryAttempt)
		c.retryAttempt++
		c.retryInspect = true
		c.retryVerify = false
		c.nextRetryAt = now.Add(delay)
	case autoRestartOutcomeRetryVerify:
		c.ready = nil
		c.cachedWorker = &cachedWorkerTarget{
			Version:    res.workerVersion,
			Executable: res.workerExecutable,
		}
		delay := autoRestartBackoff(c.retryAttempt)
		c.retryAttempt++
		c.retryInspect = false
		c.retryVerify = true
		c.nextRetryAt = now.Add(delay)
	}
}

func (a *App) captureRestartState(fromVersion string) tuiRestartState {
	view := "board"
	detailTaskID := ""
	detailScroll := 0
	overviewProjectID := ""
	if a.Overview != nil {
		view = "overview"
		overviewProjectID = a.Overview.selectedID
	} else if a.Detail != nil {
		view = "detail"
		detailTaskID = a.Detail.TaskID
		detailScroll = max(0, a.DetailScroll)
	}
	selectedTaskID := ""
	if selected := a.Model.SelectedTask(); selected != nil {
		selectedTaskID = selected.TaskID
	}
	return tuiRestartState{
		Schema:            restartStateSchema,
		FromVersion:       fromVersion,
		SavedAt:           a.Now().UTC(),
		View:              view,
		ColumnState:       a.Model.CurrentState(),
		SelectedTaskID:    selectedTaskID,
		ShowArchived:      a.Model.ShowArchived,
		Query:             a.Model.Query,
		DetailTaskID:      detailTaskID,
		DetailScroll:      detailScroll,
		OverviewProjectID: overviewProjectID,
		ChatDraft:         a.chatDraft,
	}
}

func (a *App) applyRestartState(state *tuiRestartState) {
	if state == nil {
		return
	}
	a.chatDraft = state.ChatDraft
	a.Model.ShowArchived = state.ShowArchived
	a.Model.Query = state.Query
	a.Model.Normalize()

	if state.ColumnState != "" {
		a.Model.FocusState(state.ColumnState)
	}
	if state.SelectedTaskID != "" {
		curState := a.Model.CurrentState()
		if idx := slices.IndexFunc(a.Model.TasksFor(curState), func(task Task) bool { return task.TaskID == state.SelectedTaskID }); idx >= 0 {
			a.Model.SelectTaskIndex(curState, idx)
		} else {
			for _, st := range a.Model.States() {
				if idx := slices.IndexFunc(a.Model.TasksFor(st), func(task Task) bool { return task.TaskID == state.SelectedTaskID }); idx >= 0 {
					a.Model.SelectTaskIndex(st, idx)
					break
				}
			}
		}
	}
	a.Model.Normalize()

	switch state.View {
	case "detail":
		if state.DetailTaskID != "" {
			if idx := slices.IndexFunc(a.Model.Tasks, func(task Task) bool { return task.TaskID == state.DetailTaskID }); idx >= 0 {
				task := a.Model.Tasks[idx]
				a.Detail = &task
				a.DetailScroll = max(0, state.DetailScroll)
				a.DetailCursor = [2]int{0, 0}
				a.resetDetailSearch()
				a.resetMouseSelection()
				a.Model.DetailError = ""
				a.clampDetailCursor()
				a.requestDetailRead(task.TaskID)
			}
		}
	case "overview":
		a.openOverview()
		if a.Overview != nil && state.OverviewProjectID != "" {
			a.Overview.selectedID = state.OverviewProjectID
		}
	}
}

func randomRestartHex(byteLen int) string {
	buf := make([]byte, byteLen)
	if _, err := rand.Read(buf); err != nil {
		return strconv.FormatInt(time.Now().UnixNano(), 16)
	}
	return hex.EncodeToString(buf)
}

func restartStateDir(clientHome string) string {
	return filepath.Join(clientHome, restartStateDirName)
}

func writeRestartState(clientHome string, state tuiRestartState) (string, error) {
	if strings.TrimSpace(clientHome) == "" {
		return "", errors.New("empty client home")
	}
	if err := fs.EnsureInheritedDirectoryPath(clientHome); err != nil {
		return "", err
	}
	dir := restartStateDir(clientHome)
	if err := fs.EnsurePrivateDirectory(clientHome, dir, true); err != nil {
		return "", err
	}
	state.Schema = restartStateSchema
	payload, err := json.Marshal(state)
	if err != nil {
		return "", err
	}
	name := fmt.Sprintf("%d-%s.json", os.Getpid(), randomRestartHex(4))
	target := filepath.Join(dir, name)
	if err := fs.WriteTextAtomicPrivate(dir, target, string(payload)+"\n", false); err != nil {
		return "", err
	}
	return target, nil
}

func isDirectChildOf(dir, target string) bool {
	if strings.TrimSpace(dir) == "" || strings.TrimSpace(target) == "" {
		return false
	}
	dirAbs, err := filepath.Abs(dir)
	if err != nil {
		return false
	}
	targetAbs, err := filepath.Abs(target)
	if err != nil {
		return false
	}
	rel, err := filepath.Rel(dirAbs, targetAbs)
	if err != nil || rel == "." || rel == ".." || strings.ContainsAny(rel, `/\`) {
		return false
	}
	return true
}

func removeRestartStateFile(clientHome, stateFile string) {
	if strings.TrimSpace(clientHome) == "" || strings.TrimSpace(stateFile) == "" {
		return
	}
	dir := restartStateDir(clientHome)
	if !isDirectChildOf(dir, stateFile) {
		return
	}
	_, _ = fs.RemoveRegularFileIfExists(dir, stateFile)
}

func consumeRestartState(clientHome, stateFile string, now time.Time) *tuiRestartState {
	if strings.TrimSpace(clientHome) == "" {
		return nil
	}
	dir := restartStateDir(clientHome)
	defer cleanupStaleRestartStates(clientHome, now)

	if strings.TrimSpace(stateFile) == "" || !isDirectChildOf(dir, stateFile) {
		return nil
	}
	data, err := fs.ReadRegularFile(dir, stateFile)
	_, _ = fs.RemoveRegularFileIfExists(dir, stateFile)
	if err != nil {
		return nil
	}
	var state tuiRestartState
	if err := json.Unmarshal(data, &state); err != nil {
		return nil
	}
	if state.Schema != restartStateSchema {
		return nil
	}
	return &state
}

func cleanupStaleRestartStates(clientHome string, now time.Time) {
	if strings.TrimSpace(clientHome) == "" {
		return
	}
	dir := restartStateDir(clientHome)
	entries, err := fs.ListDirectoryWithLinks(clientHome, dir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if entry.Kind != fs.KindFile || !strings.HasSuffix(entry.Name, ".json") {
			continue
		}
		full := filepath.Join(dir, entry.Name)
		info, err := os.Lstat(full)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		if now.Sub(info.ModTime()) > restartStateMaxAge {
			_, _ = fs.RemoveRegularFileIfExists(dir, full)
		}
	}
}

func buildRestartEnv(base []string, plan *restartExecPlan) []string {
	dropped := []string{
		envTUIRestartFrom,
		envTUIRestartTarget,
		envTUIRestartDepth,
		envTUIRestartState,
		install.EnvPostInstall,
		install.EnvPostCopy,
	}
	out := make([]string, 0, len(base)+4)
	for _, item := range base {
		key, _, ok := strings.Cut(item, "=")
		if ok && slices.ContainsFunc(dropped, func(name string) bool { return strings.EqualFold(key, name) }) {
			continue
		}
		out = append(out, item)
	}
	out = append(out,
		envTUIRestartFrom+"="+plan.FromVersion,
		envTUIRestartTarget+"="+plan.TargetVersion,
		envTUIRestartDepth+"="+strconv.Itoa(plan.NextDepth),
	)
	if plan.StateFile != "" {
		out = append(out, envTUIRestartState+"="+plan.StateFile)
	}
	return out
}
