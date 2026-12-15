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
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/install"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/servicecmd"
	"github.com/dualface/kander/v2/internal/servicectl"
	"github.com/dualface/kander/v2/internal/svcinstall"
	"github.com/dualface/kander/v2/internal/version"
)

// processVersion is what a running server or worker reports about itself.
type processVersion struct {
	Running bool
	Version string
	PID     int
	// Record is the worker.json of a running worker; zero for a server or without a usable one.
	Record remote.WorkerRecord
}

// ServiceOutcome is what the service step did for one service.
type ServiceOutcome struct {
	Kind svcinstall.Kind
	// Before and After are the process before the step and after it.
	Before, After processVersion
	// Restarted reports a process of an older or development version that was stopped so the
	// service runs the current binary.
	Restarted bool
	// Newer reports a process of a newer version, which the step never downgrades.
	Newer bool
	// Installed reports that servicecmd.Install ran; Result is what it did.
	Installed bool
	Result    servicecmd.InstallResult
	// Retained reports a local server service kept while the configuration names another server.
	Retained bool
	// Unmanaged means the embedding host disabled this service in the install steps.
	// Definition, when present, stays installed without any write or process operation.
	Unmanaged  bool
	Definition *svcinstall.Installed
	// Background asks the report to inspect the background worker exactly once.
	Background bool
	// Skipped is the reason the service was not handled.
	Skipped string
	// Remote marks the server on another host, which the step only checks.
	Remote bool
	// URL and Server are the server address and its version answer; Listen is the listen
	// address of a local server.
	URL    string
	Listen string
	Server api.VersionInfo
	Err    error
}

// Seams of the service step: tests replace the service manager, the processes, and the server.
var (
	serviceManagerAvailable = svcinstall.Available
	lookupService           = svcinstall.Lookup
	installService          = servicecmd.Install
	readWorkerProcess       = workerProcess
	readServerProcess       = serverProcess
	stopWorkerProcess       = stopWorker
	stopServerProcess       = stopServer
	probeServer             = checkServer
)

// serviceStepTimeout bounds the whole service step, the waits of the stops and starts included.
const serviceStepTimeout = 2 * time.Minute

// setupServices installs or updates the worker service, and the server service when the server
// runs on this host. A process of an older or development version is stopped first through the
// Kander protocol, so the service manager starts the current binary. A server on another host is
// only checked; a local server service left from before is kept and reported as unused.
func setupServices(choice ServerChoice, r *SetupResult) []ServiceOutcome {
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
	// A server on another host is checked whether or not this host has a service manager: an
	// unreachable server is a failed step, so the install completion is not recorded.
	if choice.Mode == ServerModeRemote {
		server := remoteServer(ctx, choice.URL)
		if server.Err != nil {
			r.fail(errors.New(config.Text("setup.server_check_failed", choice.URL, server.Err.Error())))
		}
		out = append(out, server)
	}
	if err := serviceManagerAvailable(ctx); err != nil {
		reason := config.Text("setup.service_manager_unavailable", err.Error())
		return append(out, ServiceOutcome{Kind: svcinstall.KindWorker, Skipped: reason})
	}
	if choice.Mode == ServerModeLocal {
		server := setupService(ctx, svcinstall.KindServer, serverOptions(ctx, choice.Listen), localControlURL(choice), r)
		server.URL, server.Listen = choice.URL, choice.Listen
		out = append(out, server)
	}
	if policy.NoWorkerService {
		out = append(out, ServiceOutcome{Kind: svcinstall.KindWorker, Background: true})
	} else {
		out = append(out, setupService(ctx, svcinstall.KindWorker, servicecmd.ServerOptions{}, "", r))
	}
	return out
}

// localControlURL is the address the steps read and stop the local server at: the loopback
// address of its listen port, because the authenticated stop and the server information answer
// on loopback only (servicectl.Local), while server.url may name this host by its name or an
// interface address.
func localControlURL(choice ServerChoice) string {
	if choice.Listen != "" {
		if probe, err := servicectl.ProbeURL(choice.Listen); err == nil {
			return probe
		}
	}
	return choice.URL
}

// setupService handles one service of this host.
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
		if kind == svcinstall.KindWorker {
			err = stopWorkerProcess(ctx)
		} else {
			err = stopServerProcess(ctx, url)
		}
		if err != nil {
			outcome.Err = err
			r.fail(errors.New(config.Text("setup.service_stop_failed", kind, err.Error())))
			return outcome
		}
		outcome.Restarted = true
	} else if outcome.Before.Running && outcome.Before.Version != running && version.Compare(outcome.Before.Version, running) > 0 {
		// A newer process is never downgraded: servicecmd.Install would stop a detached process
		// or restart the service for a changed definition, so the service is left as it is.
		outcome.Newer = true
		outcome.After = outcome.Before
		return outcome
	}
	_, existed, _ := lookupService(ctx, kind)
	result, err := installService(ctx, kind, opts)
	outcome.Result = result
	if result.Location != "" {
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
		r.fail(errors.New(config.Text("setup.service_install_failed", kind, err.Error())))
		return outcome
	}
	outcome.Installed = true
	outcome.After = read()
	if outcome.Restarted && outcome.After.Running && version.NeedsUpgrade(outcome.After.Version, running) {
		outcome.Err = errors.New(config.Text("setup.service_still_old", kind, outcome.After.Version))
		r.fail(outcome.Err)
	}
	return outcome
}

// remoteServer checks the server on another host and keeps a local server service as it is.
func remoteServer(ctx context.Context, url string) ServiceOutcome {
	outcome := ServiceOutcome{Kind: svcinstall.KindServer, URL: url, Remote: true}
	outcome.Server, outcome.Err = probeServer(url)
	if inst, found, err := lookupService(ctx, svcinstall.KindServer); err == nil && found && inst.Managed {
		outcome.Retained = true
	}
	return outcome
}

// serverOptions are the options of the local server service: the chosen listen address, and the
// data directory, lease TTL, and renewal interval of the existing definition.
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

// serviceListen is the listen address of the local server: the one of its service definition,
// otherwise the address server.url names.
func serviceListen(url string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if inst, found, err := lookupService(ctx, svcinstall.KindServer); err == nil && found && inst.Managed {
		if listen := servicectl.ServiceListen(inst.Spec); listen != "" {
			return listen
		}
	}
	if u, err := neturl.Parse(url); err == nil && u.Port() != "" && !servicectl.Local(url) {
		// server.url may name this host by its name or an interface address; the local server
		// then listens on that port.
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
		// A worker without a usable record is older than the record itself.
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

// stopWorker stops the worker of this client home through its stop request.
func stopWorker(ctx context.Context) error {
	home, err := remote.Home()
	if err != nil {
		return err
	}
	_, err = remote.StopWorker(ctx, home, 250*time.Millisecond, 30*time.Second)
	return err
}

// stopServer stops the local server the way kander server stop does: through the service manager
// when a server service of this client home is installed (also for a server bound to an
// interface address, which the authenticated stop cannot reach), otherwise through the
// authenticated stop on loopback.
func stopServer(ctx context.Context, url string) error {
	_, err := servicectl.Controller{}.Stop(ctx, url)
	return err
}

// checkServer sends the version request to url and checks the protocol range.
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

// pidText names a pid, or says it is unknown.
func pidText(pid int) string {
	if pid > 0 {
		return "pid " + strconv.Itoa(pid)
	}
	return config.Text("setup.pid_unknown")
}

// versionPID is "<version> (pid N)".
func versionPID(p processVersion) string {
	return p.Version + " (" + pidText(p.PID) + ")"
}

// reportServiceOutcomes writes the services section: one line per service with its detail lines.
func reportServiceOutcomes(outcomes []ServiceOutcome) bool {
	healthy := true
	for _, o := range outcomes {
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
			// Without a service manager the background start stays in charge: report the worker
			// as it runs.
			hint(o.Skipped)
			healthy = reportBackgroundWorker() && healthy
		case o.Remote && o.Err != nil:
			healthy = false
			warning(serviceLine(label, config.Text("setup.server_unreachable", o.URL), o.Err.Error()))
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
			// The record after the services step: the one of the worker that now runs.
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

func describeProcess(p processVersion) string {
	if !p.Running {
		return config.Text("setup.process_not_running")
	}
	return versionPID(p)
}

// serviceDetail names the service manager and the definition the step installed.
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

// serviceLine is a status line "<label>  <text>" with its detail lines indented two columns.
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

// unmanagedService reads a disabled service's definition without probing its process.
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
