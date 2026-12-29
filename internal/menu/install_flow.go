package menu

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/install"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/servicectl"
	"github.com/dualface/kander/v2/internal/svcinstall"
	"github.com/dualface/kander/v2/internal/version"
)

type PostV1GuideInput struct {
	PreSummary        *config.V1ConfigSummary
	ConfigRepaired    bool
	BackupPath        string
	LocalServerListen string
	CWD               string
}

type PostV1GuideResult struct {
	Ran            bool
	Cancelled      bool
	BoundCWD       bool
	Imported       []string
	GuideRecordErr error
}

type StartupInstallOutcome struct {
	RanDoctor      bool
	Confirmed      bool
	V1Guided       bool
	Cancelled      bool
	BoundCWD       bool
	Imported       []string
	GuideRecordErr error
}

var PostV1InstallGuide func(ui install.WizardUI, in PostV1GuideInput) PostV1GuideResult

func NewInstallCommand() *cobra.Command {
	return &cobra.Command{
		Use:  "install",
		Args: command.Args(0, 0),
		RunE: func(*cobra.Command, []string) error {
			if command.JSON() {
				return command.Interactive(config.Text("install.interactive_wizard"))
			}
			return command.Exit(RunInstall())
		},
	}
}

func RunInstall() int {
	if other, ok := runningOtherBinary(); ok {
		config.KeepEmptyOverlay()
		prepareLanguage()
		fmt.Fprint(os.Stderr, other.InstallRefusal())
		return 1
	}
	if err := install.RequireInteractive(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	prepareLanguage()
	code, _ := runInstallFlowOutcome(install.TerminalWizardUI{}, true)
	return code
}

var (
	installWizard  = install.RunWizard
	installBinary  = install.Perform
	installRequest = install.InstallRequest
	installDoctor  = func(run doctorRun, show func(ReportLine)) doctorOutcome { return runDoctor(run, terminalStyle(), show) }
	installReport  = printReportLine
	installHandoff = install.Handoff
	installTools   = CheckTerminalTools
	detectV1       = install.DetectV1Installation
)

func runInstallFlow(ui install.WizardUI, handoff bool) (code int, confirmed bool) {
	code, outcome := runInstallFlowOutcome(ui, handoff)
	return code, outcome.Confirmed
}

func runInstallFlowOutcome(ui install.WizardUI, handoff bool) (int, StartupInstallOutcome) {
	in := wizardInput()
	choice, err := installWizard(ui, in)
	if errors.Is(err, install.ErrWizardCancelled) {
		fmt.Fprintln(os.Stderr, upgradeText(in.Upgrade, "setup.install_cancelled", "setup.upgrade_cancelled"))
		return 1, StartupInstallOutcome{}
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1, StartupInstallOutcome{}
	}
	result, err := installBinary(installRequest())
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1, StartupInstallOutcome{Confirmed: true}
	}
	prepared, onConfigBackup := PreparePendingV1Migration(in.V1Upgrade)
	pending := prepared.Pending
	preSummary := prepared.PreSummary
	savedBackup := prepared.SavedBackup
	server := ServerChoice{Mode: ServerModeRemote, URL: choice.URL}
	if choice.Local {
		server = ServerChoice{Mode: ServerModeLocal, Listen: choice.Listen, URL: install.LocalServerURL(choice.Listen)}
	}
	if install.CurrentHostInstallPolicy().NoServer {
		server = ServerChoice{Mode: ServerModeNone}
	}
	docOutcome := installDoctor(doctorRun{Source: SetupInstall, Language: choice.Language, Server: server,
		Interactive: true, Tools: installTools(), Binaries: pathKanderBinaries(),
		DeferLegacyProjectRepair: in.V1Upgrade || pending, OnConfigBackup: onConfigBackup}, installReport)
	backupPath := cmp.Or(savedBackup, docOutcome.Steps.ConfigBackupPath)
	if in.V1Upgrade || pending {
		SavePendingV1Migration(preSummary, backupPath)
	}
	printBinaryResult(result, in.Upgrade)
	outcome := StartupInstallOutcome{Confirmed: true, RanDoctor: true}
	if (in.V1Upgrade || pending) && PostV1InstallGuide != nil && !v1MigrationGuided() {
		cwd, _ := os.Getwd()
		guide := PostV1InstallGuide(ui, PostV1GuideInput{
			PreSummary:        preSummary,
			ConfigRepaired:    docOutcome.Steps.ConfigRepaired || pending,
			BackupPath:        backupPath,
			LocalServerListen: server.Listen,
			CWD:               cwd,
		})
		if guide.Ran {
			outcome.V1Guided = true
			outcome.Cancelled = guide.Cancelled
			outcome.BoundCWD = guide.BoundCWD
			outcome.Imported = guide.Imported
			outcome.GuideRecordErr = guide.GuideRecordErr
		}
	}
	if !handoff {
		return 0, outcome
	}
	if outcome.V1Guided && !outcome.BoundCWD {
		PrintV1FirstRunSummary(os.Stderr, outcome.Imported, outcome.Cancelled)
		return 0, outcome
	}
	if err := installHandoff(result.RunBinary, choice.Language); err != nil {
		fmt.Fprintln(os.Stderr, config.Text("install.failed_handoff", err.Error()))
		return 1, outcome
	}
	return 0, outcome
}

func PrintV1FirstRunSummary(w io.Writer, imported []string, cancelled bool) {
	if w == nil {
		w = os.Stderr
	}
	if !cancelled {
		fmt.Fprintln(w, config.Text("migrate.first_run_complete_header"))
	}
	if len(imported) > 0 {
		var lines []string
		for _, root := range imported {
			lines = append(lines, "  cd "+shellQuoteArg(root)+" && kander")
		}
		fmt.Fprintln(w, config.Text("migrate.first_run_open_imported", strings.Join(lines, "\n")))
		return
	}
	fmt.Fprintln(w, config.Text("migrate.first_run_next_unbound"))
}

func shellQuoteArg(s string) string {
	if s == "" {
		return "''"
	}
	safe := true
	for i := range len(s) {
		c := s[i]
		isWinSep := runtime.GOOS == "windows" && c == '\\'
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') ||
			c == '/' || isWinSep || c == '.' || c == '_' || c == '-' || c == ':' || c == '=' || c == '~') {
			safe = false
			break
		}
	}
	if safe {
		return s
	}
	if runtime.GOOS == "windows" {
		return `"` + strings.ReplaceAll(s, `"`, `\"`) + `"`
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func upgradeText(upgrade bool, key, upgradeKey string) string {
	if upgrade {
		return config.Text(upgradeKey)
	}
	return config.Text(key)
}

func printBinaryResult(result install.Result, upgrade bool) {
	fmt.Fprintln(os.Stderr, upgradeText(upgrade, "install.installed", "install.upgraded"))
	fmt.Fprintln(os.Stderr, "  "+config.Text("setup.entry_label")+"  "+tildePath(result.RunBinary)+" ("+version.String()+")")
	if result.LegacyRemoved {
		fmt.Fprintln(os.Stderr, config.Text("install.legacy_removed"))
	} else if len(result.Legacy) > 0 {
		fmt.Fprintln(os.Stderr, config.Text("install.legacy_kept"))
	}
	if result.DestBinary != "" {
		install.WarnPath(result.RunBinary)
	}
}

func wizardInput() install.WizardInput {
	policy := install.CurrentHostInstallPolicy()
	in := install.WizardInput{Version: version.String(), Language: config.ResolveLanguage(),
		NoServer: policy.NoServer, NoWorkerService: policy.NoWorkerService}
	if cfg, err := config.LoadScope(true); err == nil {
		in.Language = cfg.Language
		if !in.NoServer && cfg.Server.URL != "" {
			in.ServerURL = cfg.Server.URL
			in.RemoteDefault = !config.ServerOnThisHost(cfg.Server.URL)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if ServiceManagerAvailable(ctx) == nil {
		in.Manager = svcinstall.Manager()
	}
	in.Listen = install.DefaultListen
	if !install.Packaged() {
		if !in.NoServer {
			if inst, found, err := lookupService(ctx, svcinstall.KindServer); err == nil && found && inst.Managed {
				in.ServerService = true
				if listen := servicectl.ServiceListen(inst.Spec); listen != "" {
					in.Listen = listen
				}
			}
		}
		if inst, found, err := lookupService(ctx, svcinstall.KindWorker); err == nil && found && inst.Managed {
			in.WorkerService = true
		}
	}
	in.Upgrades = pendingUpgrades(in.ServerURL)
	cwd, _ := os.Getwd()
	pendingV1, _, _ := readPendingV1Migration()
	in.V1Upgrade = detectV1(cwd).Detected || pendingV1
	in.Upgrade = in.WorkerService || in.ServerService || len(in.Upgrades) > 0 || installRecorded() || in.V1Upgrade
	if !in.NoServer {
		in.TestServer = func(url string) (install.ServerProbe, error) {
			info, err := probeServer(url)
			return install.ServerProbe{Version: info.ServerVersion, Protocol: info.Protocol}, err
		}
	}
	return in
}

func installRecorded() bool {
	home, err := remote.Home()
	if err != nil {
		return false
	}
	record, err := remote.ReadHostRecord(home)
	return err == nil && record.InstalledVersion != ""
}

func v1MigrationGuided() bool {
	home, err := remote.Home()
	if err != nil {
		return false
	}
	record, err := remote.ReadHostRecord(home)
	return err == nil && record.V1MigrationGuidedAt != ""
}

type PendingV1Migration struct {
	Pending     bool
	PreSummary  *config.V1ConfigSummary
	SavedBackup string
}

func PreparePendingV1Migration(v1Upgrade bool) (PendingV1Migration, func(string)) {
	pending, savedSummary, savedBackup := readPendingV1Migration()
	var preSummary *config.V1ConfigSummary
	if savedSummary != nil {
		preSummary = savedSummary
	} else if v1Upgrade || pending {
		if inspected, ierr := config.InspectV1ConfigMigration(); ierr == nil {
			preSummary = &inspected
		}
	}
	var onConfigBackup func(string)
	if (v1Upgrade || pending) && !v1MigrationGuided() {
		savePendingV1Migration(preSummary, savedBackup)
		onConfigBackup = func(backupPath string) {
			savePendingV1Migration(preSummary, backupPath)
		}
	}
	return PendingV1Migration{
		Pending:     pending,
		PreSummary:  preSummary,
		SavedBackup: savedBackup,
	}, onConfigBackup
}

func SavePendingV1Migration(summary *config.V1ConfigSummary, backupPath string) {
	if !v1MigrationGuided() {
		savePendingV1Migration(summary, backupPath)
	}
}

func readPendingV1Migration() (pending bool, summary *config.V1ConfigSummary, backupPath string) {
	home, err := remote.Home()
	if err != nil {
		return false, nil, ""
	}
	record, err := remote.ReadHostRecord(home)
	if err != nil || !record.V1MigrationPending || record.V1MigrationGuidedAt != "" {
		return false, nil, ""
	}
	return true, record.V1MigrationSummary, record.V1MigrationBackupPath
}

func savePendingV1Migration(summary *config.V1ConfigSummary, backupPath string) {
	home, err := remote.Home()
	if err != nil {
		return
	}
	_ = remote.UpdateHostRecord(home, func(r *remote.HostRecord) error {
		if r.V1MigrationGuidedAt != "" {
			return nil
		}
		r.V1MigrationPending = true
		if summary != nil && r.V1MigrationSummary == nil {
			copied := *summary
			r.V1MigrationSummary = &copied
		}
		if backupPath != "" && r.V1MigrationBackupPath == "" {
			r.V1MigrationBackupPath = backupPath
		}
		return nil
	})
}

func RunPendingV1Guide() StartupInstallOutcome {
	outcome := StartupInstallOutcome{Confirmed: true}
	if PostV1InstallGuide == nil || v1MigrationGuided() {
		return outcome
	}
	_, savedSummary, savedBackup := readPendingV1Migration()
	preSummary := savedSummary
	if preSummary == nil {
		if inspected, err := config.InspectV1ConfigMigration(); err == nil {
			preSummary = &inspected
		}
	}
	cwd, _ := os.Getwd()
	guide := PostV1InstallGuide(install.TerminalWizardUI{}, PostV1GuideInput{
		PreSummary:     preSummary,
		ConfigRepaired: true,
		BackupPath:     savedBackup,
		CWD:            cwd,
	})
	if guide.Ran {
		outcome.V1Guided = true
		outcome.Cancelled = guide.Cancelled
		outcome.BoundCWD = guide.BoundCWD
		outcome.Imported = guide.Imported
		outcome.GuideRecordErr = guide.GuideRecordErr
	}
	return outcome
}

func pendingUpgrades(serverURL string) []install.ProcessUpgrade {
	if install.Packaged() {
		return nil
	}
	var out []install.ProcessUpgrade
	running := version.String()
	policy := install.CurrentHostInstallPolicy()
	if url := serverURLOrDefault(serverURL); !policy.NoServer && config.ServerOnThisHost(url) {
		control := localControlURL(ServerChoice{Mode: ServerModeLocal, URL: url, Listen: serviceListen(url)})
		if p := readServerProcess(control); p.Running && version.NeedsUpgrade(p.Version, running) {
			out = append(out, install.ProcessUpgrade{Name: "server", Version: p.Version, PID: p.PID})
		}
	}
	if !policy.NoWorkerService {
		if p := readWorkerProcess(); p.Running && version.NeedsUpgrade(p.Version, running) {
			out = append(out, install.ProcessUpgrade{Name: "worker", Version: p.Version, PID: p.PID})
		}
	}
	return out
}

func serverURLOrDefault(url string) string {
	if url == "" {
		return config.DefaultServerURL
	}
	return url
}
