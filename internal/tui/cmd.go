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
var checkUpgradeReminder = install.CheckUpgradeReminder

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
	cwd, err := os.Getwd()
	if err != nil {
		return fail(err)
	}
	skipStartup := postInstall || warnOtherBinary()
	if !skipStartup && !postCopy && configExists {
		if handled, code := checkStartupCopy(); handled {
			return code
		}
	}
	config.BindEffectiveLanguage()
	entered := false
	firstUpgrade := false
	var startupCheck menu.StartupInstall
	var startupDecision *menu.AutoImportDecision
	var installOutcome menu.StartupInstallOutcome
	if !skipStartup {
		check := checkStartupInstall()
		if check.NotGlobalEntry {
			for _, notice := range refreshForVersion().Notices() {
				fmt.Fprintln(os.Stderr, notice.Text)
			}
		}
		pendingV1 := check.V1MigrationPending || hasPendingV1Migration()
		v1Candidate := pendingV1 || detectV1Installation(cwd).Detected
		if v1Candidate {
			inspectCtx, inspectCancel := context.WithTimeout(context.Background(), importInspectTimeout)
			decision, inspectErr := inspectAutoImport(inspectCtx, menu.AutoImportInspectOptions{Dir: cwd})
			inspectCancel()
			if inspectErr == nil {
				switch decision.Status {
				case menu.AutoImportNeeded:
					if decision.Plan != nil {
						firstUpgrade = true
						startupDecision = &decision
						startupCheck = check
						startupCheck.V1MigrationPending = pendingV1
					}
				case menu.AutoImportAlreadyImported:
					if decision.AlreadyImportedByCardID {
						backfillImportedByCardID(decision)
					}
				}
			}
		}
		if !firstUpgrade && check.Enter {
			entered = true
			installOutcome = runStartupWizard(check)
		}
	}
	firstDoctor := !skipStartup && !firstUpgrade && !entered && !configExists
	if firstDoctor {
		runStartupDoctor()
		confirmDoctorContinue()
	}
	if !skipStartup {
		recordInteractiveEnv()
	}
	// The install wizard and first-launch doctor already report Git.
	var gitWarning string
	if !postInstall && !firstDoctor && !installOutcome.RanDoctor {
		gitWarning = remote.GitVersionWarning()
	}
	code := launchBoardSession(cwd, configExists, postInstall, firstUpgrade, startupCheck, startupDecision, installOutcome, true, gitWarning)
	if code != 0 && gitWarning != "" {
		// A failed project open never reaches the board's status bar.
		fmt.Fprintln(os.Stderr, gitWarning)
	}
	return code
}

func runStartupWizard(check menu.StartupInstall) menu.StartupInstallOutcome {
	var outcome menu.StartupInstallOutcome
	switch {
	case runStartupInstall != nil:
		outcome.Confirmed = runStartupInstall()
	case check.V1MigrationPending && !check.StepsPending && len(check.Upgrades) == 0 && !check.NoServices:
		outcome = runPendingV1Guide()
	default:
		outcome = runStartupInstallResult()
	}
	if outcome.Confirmed && !outcome.V1Guided {
		confirmDoctorContinue()
	}
	return outcome
}

func launchBoardSession(
	cwd string,
	configExists, postInstall, firstUpgrade bool,
	startupCheck menu.StartupInstall,
	startupDecision *menu.AutoImportDecision,
	installOutcome menu.StartupInstallOutcome,
	allowAutoImport bool,
	gitWarning string,
) int {
	config.BindEffectiveLanguage()
	ctx := tuiPageContext()
	prefs := loadPrefs()
	if prefs.Refresh < minRefreshSecs {
		return fail(fmt.Errorf("%s", t("tui.refresh_interval_must_be_1_second")))
	}
	if !containsString(themes, prefs.Theme) {
		return fail(fmt.Errorf("%s: %s", ctx.UnknownTheme, prefs.Theme))
	}

	cfg, cfgErr := config.Load(true)
	if cfgErr != nil && !firstUpgrade {
		return fail(cfgErr)
	}
	if installOutcome.V1Guided && cfgErr == nil && remote.RequireBinding(cfg) != nil {
		menu.PrintV1FirstRunSummary(doctorAckOut, installOutcome.Imported, installOutcome.Cancelled)
		return 0
	}

	unbound := cfgErr != nil || remote.RequireBinding(cfg) != nil
	if allowAutoImport && unbound && startupDecision == nil {
		inspectCtx, inspectCancel := context.WithTimeout(context.Background(), importInspectTimeout)
		decision, inspectErr := inspectAutoImport(inspectCtx, menu.AutoImportInspectOptions{Dir: cwd})
		inspectCancel()
		if inspectErr == nil {
			switch decision.Status {
			case menu.AutoImportNeeded:
				if decision.Plan != nil {
					startupDecision = &decision
				}
			case menu.AutoImportBlocked:
				startupDecision = &decision
			case menu.AutoImportAlreadyImported:
				if decision.AlreadyImportedByCardID {
					backfillImportedByCardID(decision)
				}
			}
		}
	}

	var serverSession *remote.Session
	if !unbound || startupDecision == nil {
		if cfgErr != nil {
			return fail(cfgErr)
		}
		serviceCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		var err error
		serverSession, err = remote.Open(serviceCtx, cfg, cwd)
		cancel()
		if err != nil {
			return fail(err)
		}
	}

	app := newApp(prefs.Single, prefs.Refresh, ctx, nil, nil, prefs.Theme, prefs.Columns, saveColumns, copyToClipboard)
	app.pendingGitWarning = gitWarning
	app.Compact = prefs.Compact
	app.AutoThemes = autoThemes{Light: prefs.ThemeLight, Dark: prefs.ThemeDark}
	app.resolvedTheme = app.themeName()
	app.IssueProvider = cli.IssueProvider
	app.ObserveAgents = observeAgentStatus
	app.OpenProjectSession = defaultOverviewProjectOpener
	app.ChangeWorkDir = os.Chdir
	app.MinColumnWidth = clampMinColumnWidth(prefs.MinColumnWidth)
	app.CheckUpgrade = checkUpgradeReminder
	app.startUpgradeCheck()
	app.whatsNewAutoArmed = true

	if serverSession != nil {
		attachRemoteBoard(app, serverSession)
		initial, err := app.GetBoard()
		if err != nil {
			return fail(err)
		}
		app.Model.SetBoard(initial)
		app.showJournalWarnings(initial.Warnings)
	}

	switch {
	case startupDecision != nil:
		app.openImportPrompt(*startupDecision, firstUpgrade)
	default:
		if postInstall || !configExists {
			app.openOptionsAt(sectionInterface)
		}
		if allowAutoImport && serverSession != nil {
			app.startImportInspect(cwd)
		} else if serverSession != nil {
			app.maybeOpenWhatsNew()
		}
	}

	restoreServerQuestions := remote.SuspendServerQuestions()
	err := runBoardTUI(app)
	restoreServerQuestions()
	if err != nil {
		return fail(err)
	}
	if app.importLaunchWizard {
		outcome := runStartupWizard(startupCheck)
		return launchBoardSession(cwd, configExists, postInstall, false, menu.StartupInstall{}, nil, outcome, false, "")
	}
	if app.importExitMessage != "" {
		fmt.Fprintln(doctorAckOut, app.importExitMessage)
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
