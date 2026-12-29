package servicecmd

import (
	"context"
	"errors"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/install"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/servicectl"
	"github.com/dualface/kander/v2/internal/svcinstall"
	"github.com/dualface/kander/v2/internal/version"
)

func init() { install.RegisterUninstallServices(inspectUninstallServices) }

var (
	workerStopPoll      = 250 * time.Millisecond
	workerStopTimeout   = 30 * time.Second
	readyTimeout        = 20 * time.Second
	readyPoll           = 200 * time.Millisecond
	logOpenRetryTimeout = 3 * time.Second
	logOpenRetryPoll    = 50 * time.Millisecond
)

var (
	globalEntry        = install.GlobalEntry
	packaged           = install.Packaged
	awaitServerReady   = defaultAwaitServerReady
	openAppendLog      = fs.OpenAppendFile
	isSharingViolation = fs.IsSharingViolation
)

type ServerOptions struct {
	Listen, DataDir string
	TTL, Renew      time.Duration
	Progress        func(servicectl.StartupProgress)
}

type InstallResult struct {
	Service           string   `json:"service"`
	Manager           string   `json:"manager"`
	Location          string   `json:"location"`
	Executable        string   `json:"executable"`
	Args              []string `json:"args"`
	ClientHome        string   `json:"client_home,omitempty"`
	Changed           bool     `json:"changed"`
	Stopped           string   `json:"stopped,omitempty"`
	Restarted         bool     `json:"restarted"`
	Linger            string   `json:"linger,omitempty"`
	StartupTaskID     string   `json:"startup_task_id,omitempty"`
	StartupState      string   `json:"startup_state,omitempty"`
	LoginStartAllowed *bool    `json:"login_start_allowed,omitempty"`
}

func spec(kind svcinstall.Kind, server ServerOptions) (svcinstall.Spec, error) {
	entry, err := globalEntry()
	if err != nil {
		return svcinstall.Spec{}, err
	}
	home, err := remote.Home()
	if err != nil {
		return svcinstall.Spec{}, err
	}
	s := svcinstall.Spec{Kind: kind, Executable: entry, ClientHome: os.Getenv(config.EnvClientHome)}
	if kind == svcinstall.KindWorker {
		s.Args, s.WorkDir, s.LogPath = remote.WorkerArguments(), home, filepath.Join(home, "worker.log")
		return s, nil
	}
	dir, err := servicectl.DataDir(server.DataDir)
	if err != nil {
		return svcinstall.Spec{}, err
	}
	s.Args = servicectl.ServerStartArguments(dir, servicectl.StartOptions{Listen: server.Listen, TTL: server.TTL, Renew: server.Renew})
	s.WorkDir, s.LogPath = dir, filepath.Join(dir, "server.log")
	return s, nil
}

func ensureLog(ctx context.Context, s svcinstall.Spec) error {
	if err := os.MkdirAll(filepath.Dir(s.WorkDir), 0o700); err != nil {
		return err
	}
	if err := fs.EnsurePrivateDirectory(filepath.Dir(s.WorkDir), s.WorkDir, true); err != nil {
		return err
	}
	deadline := time.Now().Add(logOpenRetryTimeout)
	for {
		log, err := openAppendLog(s.WorkDir, s.LogPath)
		if err == nil {
			return log.Close()
		}
		if !isSharingViolation(err) || !time.Now().Before(deadline) {
			return err
		}
		wait := min(logOpenRetryPoll, time.Until(deadline))
		if wait <= 0 {
			return err
		}
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return err
		case <-timer.C:
		}
	}
}

func sameServiceDirectory(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	if !svcinstall.ManagerStops() {
		norm := func(p string) string {
			return strings.ToLower(path.Clean(strings.ReplaceAll(p, `\`, "/")))
		}
		if norm(a) == norm(b) {
			return true
		}
	} else if filepath.Clean(a) == filepath.Clean(b) {
		return true
	}
	idA, errA := fs.DirectoryIdentity(filepath.Dir(a), a)
	if errA != nil {
		return false
	}
	idB, errB := fs.DirectoryIdentity(filepath.Dir(b), b)
	return errB == nil && idA == idB
}

func sameServiceLog(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	if !svcinstall.ManagerStops() {
		normA := path.Clean(strings.ReplaceAll(a, `\`, "/"))
		normB := path.Clean(strings.ReplaceAll(b, `\`, "/"))
		if strings.EqualFold(normA, normB) {
			return true
		}
		if !strings.EqualFold(path.Base(normA), path.Base(normB)) {
			return false
		}
		return sameServiceDirectory(filepath.Dir(a), filepath.Dir(b))
	}
	if filepath.Clean(a) == filepath.Clean(b) {
		return true
	}
	if filepath.Base(a) != filepath.Base(b) {
		return false
	}
	return sameServiceDirectory(filepath.Dir(a), filepath.Dir(b))
}

func Install(ctx context.Context, kind svcinstall.Kind, server ServerOptions) (InstallResult, error) {
	if isMSIXMode() {
		return installMSIX(ctx, kind, server)
	}
	if err := svcinstall.Available(ctx); err != nil {
		return InstallResult{}, err
	}
	s, err := spec(kind, server)
	if err != nil {
		return InstallResult{}, err
	}
	prepared, err := svcinstall.Prepare(ctx, s)
	if err != nil {
		return InstallResult{}, err
	}
	result := InstallResult{Service: string(kind), Manager: svcinstall.ManagerAt(prepared.Location), Location: prepared.Location,
		Executable: s.Executable, Args: s.Args, ClientHome: s.ClientHome}
	deferEnsureLogForUpgrade := !svcinstall.ManagerStops() && prepared.Found && prepared.Changed && sameServiceLog(prepared.Previous.LogPath, s.LogPath)
	if !deferEnsureLogForUpgrade {
		if err := ensureLog(ctx, s); err != nil {
			return result, err
		}
	}
	places, err := installPlaces(s, prepared)
	if err != nil {
		return result, err
	}
	service, unmanaged, err := findInstallProcesses(ctx, places)
	if err != nil {
		return result, err
	}
	opCtx := ctx
	if kind == svcinstall.KindServer && service == nil && len(unmanaged) == 0 {
		dataDir, dirErr := servicectl.DataDir(servicectl.ServiceDataDir(s))
		if dirErr != nil {
			return result, dirErr
		}
		held, lockErr := servicectl.DataLockHeld(dataDir)
		if lockErr != nil {
			return result, lockErr
		}
		if held {
			prog, found, readErr := servicectl.ReadStartupProgress(dataDir)
			if readErr != nil || !found || prog.IsFinal() {
				return result, errors.New(config.Text("remote.server_lock_held", filepath.Join(dataDir, servicectl.DataLockName)))
			}
			waitRef := time.Now().UTC()
			if st, ok := prog.StartedTime(); ok {
				waitRef = st.UTC()
			}
			if err := awaitExistingServerReady(ctx, dataDir, s, prepared, waitRef, server.Progress); err != nil {
				return result, err
			}
			var freshCancel context.CancelFunc
			opCtx, freshCancel = servicectl.FreshTimeoutContext(ctx, operationTimeout)
			defer freshCancel()
			places, err = installPlaces(s, prepared)
			if err != nil {
				return result, err
			}
			service, unmanaged, err = findInstallProcesses(opCtx, places)
			if err != nil {
				return result, err
			}
		}
	}
	if !svcinstall.ManagerStops() && prepared.Changed {
		if err := prepared.Write(opCtx); err != nil {
			return result, err
		}
		result.Changed = true
		result.Location = svcinstall.Location(kind)
		result.Manager = svcinstall.ManagerAt(result.Location)
	}
	for _, p := range unmanaged {
		if p.at.claimed {
			if err := p.at.stop(opCtx); err != nil {
				return result, err
			}
			result.Stopped = processText(kind, p.pid)
		}
	}
	deferEnsureLogInRestart := deferEnsureLogForUpgrade && service != nil
	if deferEnsureLogForUpgrade && !deferEnsureLogInRestart {
		if err := ensureLog(opCtx, s); err != nil {
			return result, err
		}
	}
	if svcinstall.ManagerStops() && prepared.Changed {
		if err := prepared.Write(opCtx); err != nil {
			current, readErr := svcinstall.Prepare(opCtx, s)
			result.Changed = readErr == nil && current.Found && !current.Changed
			return result, errors.Join(err, readErr)
		}
		result.Changed = true
	}
	refTime := time.Now().UTC()
	startedNew := false
	switch {
	case prepared.Changed && (prepared.Found || service != nil), !svcinstall.ManagerStops() && service != nil && version.NeedsUpgrade(service.version, version.String()):
		result.Restarted = true
		startedNew = true
		refTime, err = restart(opCtx, kind, service, s, deferEnsureLogInRestart)
	case service != nil:
	default:
		startedNew = true
		refTime = time.Now().UTC()
		err = svcinstall.Start(opCtx, kind)
	}
	if err != nil {
		return result, err
	}
	if err := awaitReady(opCtx, s, refTime, startedNew, server.Progress); err != nil {
		return result, err
	}
	lingerCtx, lingerCancel := servicectl.FreshTimeoutContext(opCtx, operationTimeout)
	defer lingerCancel()
	if enabled, known, applies := svcinstall.Linger(lingerCtx); applies {
		switch {
		case !known:
			result.Linger = "unknown"
		case enabled:
			result.Linger = "yes"
		default:
			result.Linger = "no"
		}
	}
	return result, nil
}

func findInstallProcesses(ctx context.Context, places []place) (*process, []process, error) {
	var service *process
	var unmanaged []process
	for _, place := range places {
		p, found, err := place.find(ctx)
		if err != nil {
			return nil, nil, err
		}
		if !found {
			continue
		}
		if p.managed {
			if service == nil {
				proc := p
				service = &proc
			}
			continue
		}
		unmanaged = append(unmanaged, p)
	}
	return service, unmanaged, nil
}

type place struct {
	kind                svcinstall.Kind
	home                string
	target, dataDir     string
	claimed, discovered bool
}

type process struct {
	version   string
	at        place
	managed   bool
	msixOwner string
	pid       int
	record    remote.WorkerRecord
}

func placeOf(s svcinstall.Spec) (place, error) {
	if s.Kind == svcinstall.KindWorker {
		home, err := svcinstall.SpecHome(s)
		return place{kind: s.Kind, home: home}, err
	}
	target, err := servicectl.ProbeURL(servicectl.ServiceListen(s))
	return place{kind: s.Kind, target: target}, err
}

func (p place) same(o place) bool {
	if p.kind != o.kind || p.target != o.target {
		return false
	}
	if p.home == o.home {
		return true
	}
	return p.home != "" && o.home != "" && sameServiceDirectory(p.home, o.home)
}

func installPlaces(s svcinstall.Spec, prepared svcinstall.Prepared) ([]place, error) {
	own, err := placeOf(s)
	if err != nil {
		return nil, err
	}
	own.claimed = true
	places := []place{own}
	add := func(p place) {
		for _, known := range places {
			if known.same(p) {
				return
			}
		}
		places = append(places, p)
	}
	if s.Kind == svcinstall.KindServer {
		dir := servicectl.ServiceDataDir(s)
		recorded, err := servicectl.RecordedURL(dir)
		if err != nil {
			return nil, err
		}
		if recorded != "" {
			add(place{kind: s.Kind, target: recorded, dataDir: dir, claimed: true, discovered: true})
		}
	}
	if prepared.Found {
		previous, err := placeOf(prepared.Previous)
		if err != nil {
			return nil, err
		}
		previous.discovered = true
		if !svcinstall.ManagerStops() && prepared.PreviousSchema == 1 {
			previous.claimed = true
			if s.Kind == svcinstall.KindServer {
				previous.dataDir = servicectl.ServiceDataDir(prepared.Previous)
			}
		}
		add(previous)
	}
	return places, nil
}

func runningProcess(ctx context.Context, s svcinstall.Spec) (running, managed bool, pid int, err error) {
	p, running, err := findProcess(ctx, s)
	return running, p.managed, p.pid, err
}

func findProcess(ctx context.Context, s svcinstall.Spec) (process, bool, error) {
	at, err := placeOf(s)
	if err != nil {
		return process{}, false, err
	}
	return at.find(ctx)
}

func (p place) find(ctx context.Context) (process, bool, error) {
	if p.kind == svcinstall.KindWorker {
		status, err := remote.InspectWorker(p.home)
		if err != nil || status.Run != remote.WorkerRunning {
			return process{}, false, err
		}
		if status.RecordState != remote.WorkerRecordRecorded {
			return process{at: p, pid: status.Record.PID}, true, nil
		}
		return process{at: p, version: status.Record.Version, managed: status.Record.Managed, msixOwner: status.Record.MSIXOwner, pid: status.Record.PID, record: status.Record}, true, nil
	}
	probe, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	info, err := servicectl.Info(probe, p.target)
	if client.IsUnreachable(err) || (err != nil && p.discovered) {
		return process{}, false, nil
	}
	if err != nil {
		return process{}, false, err
	}
	if p.dataDir != "" && !servicectl.SameDirectory(info.DataDir, p.dataDir) {
		return process{}, false, nil
	}
	record, found, err := servicectl.ReadListenRecord(info.DataDir)
	if err != nil {
		return process{at: p, pid: info.PID}, true, err
	}
	managed := found && record.Managed && record.PID == info.PID
	owner := ""
	if managed {
		owner = record.MSIXOwner
	}
	return process{at: p, version: info.Version, managed: managed, msixOwner: owner, pid: info.PID}, true, nil
}

func (p place) stop(ctx context.Context) error {
	if p.kind == svcinstall.KindWorker {
		_, err := remote.StopWorker(ctx, p.home, workerStopPoll, workerStopTimeout)
		if errors.Is(err, remote.ErrWorkerStopTimeout) {
			return errors.New(config.Text("install.uninstall_worker_timeout", workerStopTimeout, filepath.Join(p.home, remote.WorkerLockName)))
		}
		return err
	}
	_, err := servicectl.Controller{Unmanaged: true}.Stop(ctx, p.target)
	return err
}

func stopDirect(ctx context.Context, s svcinstall.Spec) error {
	at, err := placeOf(s)
	if err != nil {
		return err
	}
	return at.stop(ctx)
}

func restart(ctx context.Context, kind svcinstall.Kind, service *process, s svcinstall.Spec, prepareLog bool) (time.Time, error) {
	refTime := time.Now().UTC()
	err := svcinstall.Restart(ctx, kind)
	if !errors.Is(err, svcinstall.ErrProtocolStop) {
		return refTime, err
	}
	if service != nil {
		if err := service.at.stop(ctx); err != nil {
			return refTime, err
		}
	}
	if prepareLog {
		if err := ensureLog(ctx, s); err != nil {
			return refTime, err
		}
	}
	refTime = time.Now().UTC()
	return refTime, svcinstall.Start(ctx, kind)
}

func awaitExistingServerReady(ctx context.Context, dataDir string, s svcinstall.Spec, prepared svcinstall.Prepared, refTime time.Time, progress func(servicectl.StartupProgress)) error {
	var initial *servicectl.StartupProgress
	if prog, found, readErr := servicectl.ReadStartupProgress(dataDir); readErr == nil && found && !prog.IsFinal() {
		if st, ok := prog.StartedTime(); ok {
			refTime = st.UTC()
		}
		initial = &prog
	}
	var staticCandidates []string
	addCandidate := func(list []string, u string) []string {
		if u == "" {
			return list
		}
		for _, existing := range list {
			if existing == u {
				return list
			}
		}
		return append(list, u)
	}
	if prepared.Found {
		if prevURL, err := servicectl.ProbeURL(servicectl.ServiceListen(prepared.Previous)); err == nil {
			staticCandidates = addCandidate(staticCandidates, prevURL)
		}
	}
	fallbackTarget, err := servicectl.ProbeURL(servicectl.ServiceListen(s))
	if err != nil {
		return err
	}
	staticCandidates = addCandidate(staticCandidates, fallbackTarget)

	ctl := servicectl.Controller{
		Progress: progress,
		ReadyProbe: func(probeCtx context.Context, _ string) (api.ServerInfo, bool) {
			candidates := make([]string, 0, len(staticCandidates)+1)
			if recorded, recErr := servicectl.RecordedURL(dataDir); recErr == nil && recorded != "" {
				candidates = addCandidate(candidates, recorded)
			}
			for _, u := range staticCandidates {
				candidates = addCandidate(candidates, u)
			}
			for _, u := range candidates {
				checkCtx, cancel := context.WithTimeout(probeCtx, 2*time.Second)
				info, infoErr := servicectl.Info(checkCtx, u)
				cancel()
				if infoErr != nil || !servicectl.SameDirectory(info.DataDir, dataDir) {
					continue
				}
				return info, true
			}
			return api.ServerInfo{}, false
		},
	}
	_, err = ctl.WaitForStartup(ctx, dataDir, fallbackTarget, s.LogPath, refTime, initial)
	return err
}

func defaultAwaitServerReady(ctx context.Context, s svcinstall.Spec, refTime time.Time, startedNew bool, progress func(servicectl.StartupProgress)) error {
	dataDir, err := servicectl.DataDir(servicectl.ServiceDataDir(s))
	if err != nil {
		return err
	}
	target, err := servicectl.ProbeURL(servicectl.ServiceListen(s))
	if err != nil {
		return err
	}
	var initial *servicectl.StartupProgress
	if !startedNew {
		if prog, found, readErr := servicectl.ReadStartupProgress(dataDir); readErr == nil && found && !prog.IsFinal() {
			if st, ok := prog.StartedTime(); ok {
				refTime = st.UTC()
			}
			initial = &prog
		}
	}
	ctl := servicectl.Controller{Progress: progress}
	_, err = ctl.WaitForStartup(ctx, dataDir, target, s.LogPath, refTime, initial)
	return err
}

func awaitReady(ctx context.Context, s svcinstall.Spec, refTime time.Time, startedNew bool, progress func(servicectl.StartupProgress)) error {
	if s.Kind == svcinstall.KindServer {
		return awaitServerReady(ctx, s, refTime, startedNew, progress)
	}
	wait, cancel := context.WithTimeout(ctx, readyTimeout)
	defer cancel()
	for {
		running, _, _, err := runningProcess(wait, s)
		if err == nil && running {
			return nil
		}
		select {
		case <-wait.Done():
			return errors.New(config.Text("service.not_ready", s.Kind, s.LogPath))
		case <-time.After(readyPoll):
		}
	}
}

func Uninstall(ctx context.Context, kind svcinstall.Kind) (location string, found bool, err error) {
	if isMSIXMode() {
		return uninstallMSIX(ctx, kind)
	}
	inst, found, err := svcinstall.LookupForRemoval(ctx, kind)
	if err != nil || !found {
		return svcinstall.Location(kind), false, err
	}
	if !inst.Managed {
		return inst.Location, true, &svcinstall.ForeignError{Location: inst.Location}
	}
	return inst.Location, true, unregister(ctx, inst)
}

func unregister(ctx context.Context, inst svcinstall.Installed) error {
	if err := svcinstall.Remove(ctx, inst.Kind); err != nil {
		return err
	}
	if svcinstall.ManagerStops() {
		return nil
	}
	running, managed, _, err := runningProcess(ctx, inst.Spec)
	if err != nil || !running || !managed {
		return err
	}
	return stopDirect(ctx, inst.Spec)
}

func inspectUninstallServices(ctx context.Context) ([]install.UninstallService, error) {
	if isMSIXMode() {
		return inspectUninstallServicesMSIX(ctx)
	}
	var services []install.UninstallService
	var failed error
	for _, kind := range svcinstall.Kinds {
		inst, found, err := svcinstall.LookupForRemoval(ctx, kind)
		if err != nil {
			failed = errors.Join(failed, err)
			continue
		}
		if !found || !inst.Managed {
			continue
		}
		services = append(services, install.UninstallService{Kind: string(kind), Location: inst.Location,
			Unregister: func(ctx context.Context) error { return unregister(ctx, inst) }})
	}
	return services, failed
}

func processText(kind svcinstall.Kind, pid int) string {
	if pid > 0 {
		return config.Text("service.process_pid", kind, pid)
	}
	return config.Text("service.process", kind)
}

func defaultServerOptions() (ServerOptions, error) {
	cfg, err := config.Load(true)
	if err != nil {
		return ServerOptions{}, err
	}
	return ServerOptions{Listen: servicectl.ListenAddress(config.ServerURL(cfg)), TTL: api.DefaultTTL, Renew: api.DefaultRenewInterval}, nil
}
