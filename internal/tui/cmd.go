package tui

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"time"

	"github.com/dualface/kander/v2/internal/cli"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/install"
	"github.com/dualface/kander/v2/internal/menu"
	"github.com/dualface/kander/v2/internal/remote"
)

func init() {
	cli.DefaultRunner = Run
}

func fail(err error) int {
	fmt.Fprintf(os.Stderr, "kander: %s\n", err)
	return 1
}

func configuredAgentLanguage() string {
	cfg, err := config.Load(false)
	if err != nil {
		return ""
	}
	return cfg.AgentLanguage
}

var runBoardTUI = runTUI

var isInteractiveTerminal = func() bool {
	return isTTY(os.Stdin) && isTTY(os.Stdout)
}

func requireTerminal() error {
	if isInteractiveTerminal() {
		return nil
	}
	return errors.New(t(
		"tui.tui_requires_an_interactive_terminal_stdin_stdout_must_both",
	))
}

var checkStartupCopy = install.CheckStartupCopy

var runStartupDoctor = firstLaunchDoctor
var confirmDoctorContinue = waitDoctorAck

var (
	refreshForVersion       = menu.RefreshForVersion
	checkStartupInstall     = menu.CheckStartupInstall
	runStartupInstall       func() bool
	runStartupInstallResult = menu.RunStartupInstallResult
	runPendingV1Guide       = menu.RunPendingV1Guide
)

var (
	doctorAckIn  io.Reader = os.Stdin
	doctorAckOut io.Writer = os.Stderr
)

func recordInteractiveEnv() {
	home, err := remote.Home()
	if err == nil {
		_, err = remote.RecordInteractiveEnv(home, remote.InteractiveEnvTUI)
	}
	if err != nil {
		slog.Debug("the interactive environment snapshot could not be recorded", "error", err)
	}
}

var runningOtherBinary = install.RunningOtherBinary

func Run() int {
	postInstall := os.Getenv(install.EnvPostInstall) != ""
	_ = os.Unsetenv(install.EnvPostInstall)
	postCopy := os.Getenv(install.EnvPostCopy) != ""
	_ = os.Unsetenv(install.EnvPostCopy)

	if err := requireTerminal(); err != nil {
		return fail(err)
	}
	configExists, err := config.Exists()
	if err != nil {
		return fail(err)
	}
	skipStartup := postInstall || warnOtherBinary()
	if !skipStartup && !postCopy && configExists {
		if handled, code := checkStartupCopy(); handled {
			return code
		}
	}
	entered := false
	var installOutcome menu.StartupInstallOutcome
	if !skipStartup {
		check := checkStartupInstall()
		if check.NotGlobalEntry {
			for _, notice := range refreshForVersion().Notices() {
				fmt.Fprintln(os.Stderr, notice.Text)
			}
		}
		if check.Enter {
			entered = true
			switch {
			case runStartupInstall != nil:
				installOutcome.Confirmed = runStartupInstall()
			case check.V1MigrationPending && !check.StepsPending && len(check.Upgrades) == 0 && !check.NoServices:
				installOutcome = runPendingV1Guide()
			default:
				installOutcome = runStartupInstallResult()
			}
			if installOutcome.Confirmed && !installOutcome.V1Guided {
				confirmDoctorContinue()
			}
		}
	}
	if !skipStartup && !entered && !configExists {
		runStartupDoctor()
		confirmDoctorContinue()
	}
	if !skipStartup {
		recordInteractiveEnv()
	}
	config.BindEffectiveLanguage()
	ctx := tuiPageContext()
	prefs := loadPrefs()
	if prefs.Refresh < minRefreshSecs {
		return fail(fmt.Errorf("%s", t("tui.refresh_interval_must_be_1_second")))
	}
	if !containsString(themes, prefs.Theme) {
		return fail(fmt.Errorf("%s: %s", ctx.UnknownTheme, prefs.Theme))
	}

	cfg, err := config.Load(true)
	if err != nil {
		return fail(err)
	}
	if installOutcome.V1Guided && remote.RequireBinding(cfg) != nil {
		menu.PrintV1FirstRunSummary(doctorAckOut, installOutcome.Imported, installOutcome.Cancelled)
		return 0
	}
	cwd, err := os.Getwd()
	if err != nil {
		return fail(err)
	}
	serviceCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	serverSession, err := remote.Open(serviceCtx, cfg, cwd)
	cancel()
	if err != nil {
		return fail(err)
	}

	restoreServerQuestions := remote.SuspendServerQuestions()
	defer restoreServerQuestions()

	app := newApp(prefs.Single, prefs.Refresh, ctx, nil, nil, prefs.Theme, prefs.Columns, saveColumns, copyToClipboard)
	app.Compact = prefs.Compact
	app.AutoThemes = autoThemes{Light: prefs.ThemeLight, Dark: prefs.ThemeDark}
	app.resolvedTheme = app.themeName()
	app.IssueProvider = cli.IssueProvider
	app.ObserveAgents = observeAgentStatus
	app.OpenProjectSession = defaultOverviewProjectOpener
	app.ChangeWorkDir = os.Chdir
	attachRemoteBoard(app, serverSession)
	initial, err := app.GetBoard()
	if err != nil {
		return fail(err)
	}
	app.MinColumnWidth = clampMinColumnWidth(prefs.MinColumnWidth)
	app.Model.SetBoard(initial)
	app.showJournalWarnings(initial.Warnings)
	if postInstall || !configExists {
		app.openOptionsAt(sectionInterface)
	}
	if err := runBoardTUI(app); err != nil {
		return fail(err)
	}
	return 0
}

func firstLaunchDoctor() {
	_ = menu.Doctor()
}

func waitDoctorAck() {
	fmt.Fprint(doctorAckOut, config.Text("tui.doctor_report_above_press_enter_to_open_the_board"))
	_, _ = bufio.NewReader(doctorAckIn).ReadString('\n')
}

func warnOtherBinary() bool {
	other, ok := runningOtherBinary()
	if !ok {
		return false
	}
	fmt.Fprint(doctorAckOut, other.StartupWarning())
	if other.InSourceTree {
		fmt.Fprintln(doctorAckOut)
		return true
	}
	fmt.Fprint(doctorAckOut, "\n"+config.Text("install.brew_press_enter"))
	_, _ = bufio.NewReader(doctorAckIn).ReadString('\n')
	return true
}
