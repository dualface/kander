package menu

import (
	"context"
	"errors"
	"fmt"
	"os"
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

// kander install informs, asks, and confirms; everything it writes after the confirmation is the
// binary copy and the install steps doctor shares. The command lives here rather than in
// internal/install because the steps need servicecmd, which imports install.

// NewInstallCommand builds kander install.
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

// RunInstall is kander install: the wizard, then the copy, the install steps with the doctor
// report, and the handoff to the installed entry. Another binary beside a Homebrew kander stops
// before the wizard with a non-zero status.
func RunInstall() int {
	// Another binary beside a Homebrew kander is not the global entry: it writes nothing, not
	// even the removal of an empty project overlay while it reads the language, and points at brew
	// and the Homebrew kander instead.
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
	code, _ := runInstallFlow(install.TerminalWizardUI{}, true)
	return code
}

// Seams of the install flow; tests record the order and keep the host untouched.
var (
	installWizard  = install.RunWizard
	installBinary  = install.Perform
	installRequest = install.InstallRequest
	installDoctor  = func(run doctorRun, show func(ReportLine)) doctorOutcome { return runDoctor(run, terminalStyle(), show) }
	installReport  = printReportLine
	installHandoff = install.Handoff
	installTools   = CheckTerminalTools
)

// runInstallFlow runs the wizard and, after the confirmation, the binary copy, the install steps
// with their report, and with handoff the start of the installed entry. confirmed is false when
// the person cancelled; nothing was written then.
func runInstallFlow(ui install.WizardUI, handoff bool) (code int, confirmed bool) {
	in := wizardInput()
	choice, err := installWizard(ui, in)
	if errors.Is(err, install.ErrWizardCancelled) {
		fmt.Fprintln(os.Stderr, upgradeText(in.Upgrade, "setup.install_cancelled", "setup.upgrade_cancelled"))
		return 1, false
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1, false
	}
	result, err := installBinary(installRequest())
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1, true
	}
	server := ServerChoice{Mode: ServerModeRemote, URL: choice.URL}
	if choice.Local {
		server = ServerChoice{Mode: ServerModeLocal, Listen: choice.Listen, URL: install.LocalServerURL(choice.Listen)}
	}
	if install.CurrentHostInstallPolicy().NoServer {
		server = ServerChoice{Mode: ServerModeNone}
	}
	// The report shows each line while doctor runs; the entry follows it.
	installDoctor(doctorRun{Source: SetupInstall, Language: choice.Language, Server: server,
		Interactive: true, Tools: installTools(), Binaries: pathKanderBinaries()}, installReport)
	printBinaryResult(result, in.Upgrade)
	if !handoff {
		return 0, true
	}
	if err := installHandoff(result.RunBinary, choice.Language); err != nil {
		fmt.Fprintln(os.Stderr, config.Text("install.failed_handoff", err.Error()))
		return 1, true
	}
	return 0, true
}

// upgradeText is the text of key, or of upgradeKey when the flow upgrades an earlier install.
func upgradeText(upgrade bool, key, upgradeKey string) string {
	if upgrade {
		return config.Text(upgradeKey)
	}
	return config.Text(key)
}

// printBinaryResult reports the global entry after the report.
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

// wizardInput collects the defaults of the wizard: the configured language and server, the
// Kander-managed worker and server services of this host with the listen address of the server,
// and the processes the steps will restart.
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
	if serviceManagerAvailable(ctx) == nil {
		in.Manager = svcinstall.Manager()
	}
	in.Listen = install.DefaultListen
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
	in.Upgrades = pendingUpgrades(in.ServerURL)
	in.Upgrade = in.WorkerService || in.ServerService || len(in.Upgrades) > 0 || installRecorded()
	if !in.NoServer {
		in.TestServer = func(url string) (install.ServerProbe, error) {
			info, err := probeServer(url)
			return install.ServerProbe{Version: info.ServerVersion, Protocol: info.Protocol}, err
		}
	}
	return in
}

// installRecorded reports whether host.json records a completed install of any version. A
// client home or host.json that cannot be read counts as no record.
func installRecorded() bool {
	home, err := remote.Home()
	if err != nil {
		return false
	}
	record, err := remote.ReadHostRecord(home)
	return err == nil && record.InstalledVersion != ""
}

// pendingUpgrades lists the local worker and server that run an older or development version.
func pendingUpgrades(serverURL string) []install.ProcessUpgrade {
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
