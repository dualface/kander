package menu

import (
	"context"
	"errors"
	neturl "net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/install"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/servicecmd"
	"github.com/dualface/kander/v2/internal/servicectl"
	"github.com/dualface/kander/v2/internal/svcinstall"
	"github.com/dualface/kander/v2/internal/version"
)

type processVersion struct {
	Running bool
	Version string
	PID     int

	Record remote.WorkerRecord
}

type ServiceOutcome struct {
	Kind svcinstall.Kind

	Before, After processVersion

	Restarted bool

	Newer bool

	Installed bool
	Result    servicecmd.InstallResult

	Retained bool

	Unmanaged  bool
	Definition *svcinstall.Installed

	Background bool

	Packaged         bool
	PackagedStatuses []servicecmd.Status

	Skipped string

	Remote bool

	URL    string
	Listen string
	Server api.VersionInfo
	Err    error
}

var (
	serviceManagerAvailable = svcinstall.Available
	lookupService           = svcinstall.Lookup
	installService          = servicecmd.Install
	inspectServices         = servicecmd.Inspect
	readWorkerProcess       = workerProcess
	readServerProcess       = serverProcess
	stopWorkerProcess       = stopWorker
	stopServerProcess       = stopServer
	probeServer             = checkServer
)

var serviceStepTimeout = 2 * time.Minute

func ServiceManagerAvailable(ctx context.Context) error {
	if install.Packaged() {
		return errors.New(config.Text("setup.msix_services"))
	}
	return serviceManagerAvailable(ctx)
}

func HasManagedV2Service(ctx context.Context) bool {
	for _, kind := range svcinstall.Kinds {
		if inst, found, err := lookupService(ctx, kind); err == nil && found && inst.Managed {
			return true
		}
	}
	return false
}

func UseServiceHooksForTest(
	available func(context.Context) error,
	lookup func(context.Context, svcinstall.Kind) (svcinstall.Installed, bool, error),
	installFn func(context.Context, svcinstall.Kind, servicecmd.ServerOptions) (servicecmd.InstallResult, error),
) func() {
	oldAvail, oldLookup, oldInstall := serviceManagerAvailable, lookupService, installService
	if available != nil {
		serviceManagerAvailable = available
	}
	if lookup != nil {
		lookupService = lookup
	}
	if installFn != nil {
		installService = installFn
	}
	return func() {
		serviceManagerAvailable = oldAvail
		lookupService = oldLookup
		installService = oldInstall
	}
}

func setupServices(choice ServerChoice, r *SetupResult) []ServiceOutcome {
	return setupServicesWith(choice, false, r)
}

func setupServicesWith(choice ServerChoice, quietProgress bool, r *SetupResult) []ServiceOutcome {
	ctx, cancel := context.WithTimeout(context.Background(), serviceStepTimeout)
	defer cancel()
	var out []ServiceOutcome
	policy := install.CurrentHostInstallPolicy()
	if policy.NoServer {
		choice = ServerChoice{Mode: ServerModeNone}
	}
	if choice.Mode == ServerModeNone {
		out = append(out, unmanagedService(ctx, svcinstall.KindServer, r))
	}
	if policy.NoWorkerService {
		out = append(out, unmanagedService(ctx, svcinstall.KindWorker, r))
	}

	if choice.Mode == ServerModeRemote {
		server := remoteServer(ctx, choice.URL)
		if server.Err != nil {
			r.serviceFailure(errors.New(config.Text("setup.server_check_failed", choice.URL, server.Err.Error())))
		}
		out = append(out, server)
	}
	if install.Packaged() {
		return append(out, ServiceOutcome{
			Packaged:         true,
			PackagedStatuses: inspectServices(ctx, svcinstall.Kinds),
		})
	}
	if err := ServiceManagerAvailable(ctx); err != nil {
		reason := config.Text("setup.service_manager_unavailable", err.Error())
		return append(out, ServiceOutcome{Kind: svcinstall.KindWorker, Skipped: reason})
	}
	if choice.Mode == ServerModeLocal {
		serverCtx, serverCancel := context.WithTimeout(context.Background(), serviceStepTimeout)
		opts := serverOptions(serverCtx, choice.Listen)
		var finish func()
		if !quietProgress && !command.JSON() {
			display := servicectl.NewStderrStartupDisplay()
			opts.Progress = display.Update
			finish = display.Finish
		}
		server := setupService(serverCtx, svcinstall.KindServer, opts, localControlURL(choice), r)
		if finish != nil {
			finish()
		}
		serverCancel()
		server.URL, server.Listen = choice.URL, choice.Listen
		out = append(out, server)
	}
	if policy.NoWorkerService {
		out = append(out, ServiceOutcome{Kind: svcinstall.KindWorker, Background: true})
	} else {
		workerCtx, workerCancel := context.WithTimeout(context.Background(), serviceStepTimeout)
		out = append(out, setupService(workerCtx, svcinstall.KindWorker, servicecmd.ServerOptions{}, "", r))
		workerCancel()
	}
	return out
}

func localControlURL(choice ServerChoice) string {
	if choice.Listen != "" {
		if probe, err := servicectl.ProbeURL(choice.Listen); err == nil {
			return probe
		}
	}
	return choice.URL
}

func (r *SetupResult) serviceFailure(err error) {
	r.reportedFailures = append(r.reportedFailures, len(r.Failures))
	r.fail(err)
}

func setupService(ctx context.Context, kind svcinstall.Kind, opts servicecmd.ServerOptions, url string, r *SetupResult) ServiceOutcome {
	outcome := ServiceOutcome{Kind: kind, URL: url}
	read := func() processVersion {
		if kind == svcinstall.KindWorker {
			return readWorkerProcess()
		}
		return readServerProcess(url)
	}
	running := version.String()
	outcome.Before = read()
	if outcome.Before.Running && version.NeedsUpgrade(outcome.Before.Version, running) {
		var err error
		if svcinstall.ManagerStops() {
			if kind == svcinstall.KindWorker {
				err = stopWorkerProcess(ctx)
			} else {
				err = stopServerProcess(ctx, url)
			}
		}
		if err != nil {
			outcome.Err = errors.New(config.Text("setup.service_stop_failed", kind, err.Error()))
			r.serviceFailure(outcome.Err)
			return outcome
		}
		outcome.Restarted = true
	} else if outcome.Before.Running && outcome.Before.Version != running && version.Compare(outcome.Before.Version, running) > 0 {

		outcome.Newer = true
		outcome.After = outcome.Before
		return outcome
	}
	_, existed, _ := lookupService(ctx, kind)
	result, err := installService(ctx, kind, opts)
	outcome.Result = result
	if result.Location != "" && (err == nil || result.Changed || existed) {
		op := FileKeep
		switch {
		case result.Changed && existed:
			op = FileUpdate
		case result.Changed:
			op = FileCreate
		}
		r.add(fileGroupServices, op, result.Location, "")
	}
	if err != nil {
		outcome.Err = err
		r.serviceFailure(errors.New(config.Text("setup.service_install_failed", kind, err.Error())))
		return outcome
	}
	outcome.Installed = true
	outcome.After = read()
	if outcome.Restarted && outcome.After.Running && version.NeedsUpgrade(outcome.After.Version, running) {
		outcome.Err = errors.New(config.Text("setup.service_still_old", kind, outcome.After.Version))
		r.serviceFailure(outcome.Err)
	}
	return outcome
}

func remoteServer(ctx context.Context, url string) ServiceOutcome {
	outcome := ServiceOutcome{Kind: svcinstall.KindServer, URL: url, Remote: true}
	outcome.Server, outcome.Err = probeServer(url)
	if inst, found, err := lookupService(ctx, svcinstall.KindServer); err == nil && found && inst.Managed {
		outcome.Retained = true
	}
	return outcome
}

func serverOptions(ctx context.Context, listen string) servicecmd.ServerOptions {
	opts := servicecmd.ServerOptions{Listen: listen, TTL: api.DefaultTTL, Renew: api.DefaultRenewInterval}
	inst, found, err := lookupService(ctx, svcinstall.KindServer)
	if err != nil || !found || !inst.Managed {
		return opts
	}
	opts.DataDir = servicectl.ServiceDataDir(inst.Spec)
	if value, ok := inst.Spec.Flag("--ttl"); ok {
		if d, err := time.ParseDuration(value); err == nil {
			opts.TTL = d
		}
	}
	if value, ok := inst.Spec.Flag("--renew"); ok {
		if d, err := time.ParseDuration(value); err == nil {
			opts.Renew = d
		}
	}
	return opts
}

func serviceListen(url string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if inst, found, err := lookupService(ctx, svcinstall.KindServer); err == nil && found && inst.Managed {
		if listen := servicectl.ServiceListen(inst.Spec); listen != "" {
			return listen
		}
	}
	if u, err := neturl.Parse(url); err == nil && u.Port() != "" && !servicectl.Local(url) {

		return "127.0.0.1:" + u.Port()
	}
	return servicectl.ListenAddress(url)
}

func workerProcess() processVersion {
	home, err := remote.Home()
	if err != nil {
		return processVersion{}
	}
	status, err := remote.InspectWorker(home)
	if err != nil || status.Run != remote.WorkerRunning {
		return processVersion{}
	}
	if status.RecordState != remote.WorkerRecordRecorded {

		return processVersion{Running: true, Version: "dev"}
	}
	return processVersion{Running: true, Version: status.Record.Version, PID: status.Record.PID, Record: status.Record}
}

func serverProcess(url string) processVersion {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	info, err := servicectl.Info(ctx, url)
	if err != nil {
		return processVersion{}
	}
	return processVersion{Running: true, Version: info.Version, PID: info.PID}
}

func stopWorker(ctx context.Context) error {
	home, err := remote.Home()
	if err != nil {
		return err
	}
	_, err = remote.StopWorker(ctx, home, 250*time.Millisecond, 30*time.Second)
	return err
}

func stopServer(ctx context.Context, url string) error {
	_, err := servicectl.Controller{}.Stop(ctx, url)
	return err
}

func checkServer(url string) (api.VersionInfo, error) {
	c, err := client.New(url, "install-check")
	if err != nil {
		return api.VersionInfo{}, err
	}
	c.Retries = 0
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return c.CheckCompatible(ctx)
}

func pidText(pid int) string {
	if pid > 0 {
		return "pid " + strconv.Itoa(pid)
	}
	return config.Text("setup.pid_unknown")
}

func versionPID(p processVersion) string {
	return p.Version + " (" + pidText(p.PID) + ")"
}

func reportServiceOutcomes(outcomes []ServiceOutcome) bool {
	healthy := true
	for _, o := range outcomes {
		if o.Packaged {
			healthy = reportPackagedServices(o.PackagedStatuses) && healthy
			continue
		}
		if o.Unmanaged {
			reportUnmanagedService(o)
			continue
		}
		if o.Background {
			healthy = reportBackgroundWorker() && healthy
			continue
		}
		label := string(o.Kind)
		switch {
		case o.Skipped != "":

			hint(o.Skipped)
			healthy = reportBackgroundWorker() && healthy
		case o.Remote && o.Err != nil:
			healthy = false
			failure(serviceLine(label, config.Text("setup.server_unreachable", o.URL), o.Err.Error()))
		case o.Remote:
			success(serviceLine(label, config.Text("setup.server_remote", o.URL),
				config.Text("setup.server_answer", o.Server.ServerVersion, o.Server.Protocol)))
		case o.Err != nil:
			healthy = false
			failure(serviceLine(label, config.Text("setup.service_failed"), o.Err.Error()))
		case o.Restarted:
			success(serviceLine(label, config.Text("setup.service_restarted"),
				versionPID(o.Before)+" → "+versionPID(o.After), serviceDetail(o)))
		case o.Newer:
			healthy = false
			warning(serviceLine(label, config.Text("setup.service_newer", o.Before.Version, version.String()),
				versionPID(o.After), serviceDetail(o)))
		default:
			text := config.Text("setup.service_running")
			if o.Kind == svcinstall.KindServer {
				text = config.Text("setup.server_local", o.URL, o.Listen)
			}
			success(serviceLine(label, text, describeProcess(o.After), serviceDetail(o)))
		}
		if o.Kind == svcinstall.KindWorker && !o.Remote && o.Err == nil && o.Skipped == "" && o.After.Running {

			reportWorkerEnv(o.After.Record)
		} else if o.Kind == svcinstall.KindWorker && !o.Remote && o.Err == nil && o.Skipped == "" {
			reportEnvDiff(nil)
		}
		if o.Retained {
			hint(config.Text("setup.server_retained"))
			suggest(config.Text("setup.server_retained_action"), "kander service uninstall server")
		}
	}
	return healthy
}

func reportPackagedServices(statuses []servicecmd.Status) bool {
	anyActiveOrError := false
	for _, st := range statuses {
		if st.Installed || st.ConfigError != "" || st.StartupError != "" || len(st.Warnings) > 0 {
			if st.Installed || st.ConfigError != "" || st.StartupError != "" {
				anyActiveOrError = true
				break
			}
		}
	}
	if !anyActiveOrError {
		hint(config.Text("setup.msix_services"))
		for _, st := range statuses {
			switch svcinstall.MSIXStartupState(st.StartupState) {
			case svcinstall.MSIXStartupDisabledByUser:
				hint(config.Text("service.msix_disabled_by_user", st.StartupTaskID))
			case svcinstall.MSIXStartupDisabledByPolicy:
				hint(config.Text("service.msix_disabled_by_policy", st.StartupTaskID))
			}
			break
		}
		return reportBackgroundWorker()
	}

	healthy := true
	workerInstalled := false
	for _, st := range statuses {
		if st.Service == string(svcinstall.KindWorker) && st.Installed {
			workerInstalled = true
		}
		headline, details := st.Lines()
		if st.ConfigError != "" || st.StartupError != "" {
			healthy = false
			warning(serviceLine(st.Service, headline, append(details, st.Warnings...)...))
			continue
		}
		if !st.Installed {
			hint(serviceLine(st.Service, headline, details...))
			continue
		}

		problem := st.MissingExecutable ||
			(st.LoginStartAllowed == nil || !*st.LoginStartAllowed) ||
			(st.Running && !st.Managed) ||
			st.SupervisorPhase == string(svcinstall.MSIXSupervisorCrashLimitReached) ||
			st.SupervisorPhase == string(svcinstall.MSIXSupervisorConflictUnmanaged) ||
			st.SupervisorPhase == string(svcinstall.MSIXSupervisorConfigInvalid) ||
			st.SupervisorPhase == string(svcinstall.MSIXSupervisorBackoff)

		if problem {
			healthy = false
			warning(serviceLine(st.Service, headline, append(details, st.Warnings...)...))
		} else if st.Running && st.Managed {
			success(serviceLine(st.Service, headline, details...))
			for _, w := range st.Warnings {
				warning(w)
			}
		} else {
			hint(serviceLine(st.Service, headline, details...))
			for _, w := range st.Warnings {
				warning(w)
			}
		}

		if st.Service == string(svcinstall.KindWorker) {
			if st.Running {
				rec := st.WorkerRecord()
				if rec.Version != "" && version.NeedsUpgrade(rec.Version, version.String()) {
					healthy = false
					executable, _ := os.Executable()
					ws := remote.WorkerStatus{Run: remote.WorkerRunning, Record: rec, RecordState: remote.WorkerRecordRecorded}
					warning(ws.MismatchText(version.String(), executable))
				}
				reportEnvDiff(&rec)
			} else {
				reportEnvDiff(nil)
			}
		}
	}
	if !workerInstalled {
		healthy = reportBackgroundWorker() && healthy
	}
	return healthy
}

func describeProcess(p processVersion) string {
	if !p.Running {
		return config.Text("setup.process_not_running")
	}
	return versionPID(p)
}

func serviceDetail(o ServiceOutcome) string {
	if o.Result.Location == "" {
		return ""
	}
	detail := o.Result.Manager + " · " + o.Result.Location
	if o.Result.Linger != "" {
		detail += " · linger " + o.Result.Linger
	}
	return detail
}

func serviceLine(label, text string, details ...string) string {
	lines := []string{label + "  " + text}
	for _, detail := range details {
		for _, line := range strings.Split(detail, "\n") {
			if strings.TrimSpace(line) != "" {
				lines = append(lines, "  "+line)
			}
		}
	}
	return strings.Join(lines, "\n")
}

func unmanagedService(ctx context.Context, kind svcinstall.Kind, r *SetupResult) ServiceOutcome {
	out := ServiceOutcome{Kind: kind, Unmanaged: true}
	inst, found, err := lookupService(ctx, kind)
	if err != nil {
		r.fail(err)
	} else if found && inst.Managed {
		out.Definition = &inst
	}
	return out
}

func reportUnmanagedService(o ServiceOutcome) {
	if o.Definition == nil {
		return
	}
	hint(config.Text("setup.service_unmanaged", o.Kind))
	suggest(config.Text("setup.service_unmanaged_action"), "kander service uninstall "+string(o.Kind))
	if o.Kind == svcinstall.KindWorker {
		hint(config.Text("setup.worker_unmanaged_start"))
	}
	entry, err := install.GlobalEntry()
	if errors.Is(err, install.ErrNoGlobalEntry) {
		hint(config.Text("setup.service_unmanaged_no_entry", o.Definition.Spec.Executable))
		return
	}
	if err != nil {
		warning(err.Error())
		return
	}
	defined := o.Definition.Spec.Executable
	a, aerr := os.Stat(defined)
	b, berr := os.Stat(entry)
	if aerr != nil || berr != nil || !os.SameFile(a, b) {
		hint(config.Text("setup.service_unmanaged_entry", defined, entry))
	}
}
