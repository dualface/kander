package servicecmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/install"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/servicectl"
	"github.com/dualface/kander/v2/internal/svcinstall"
)

func init() {
	svcinstall.RegisterMSIXRuntime(msixRuntimeHooks())
}

var (
	newMSIXManager            = NewMSIXManager
	msixStartupActivationTask = svcinstall.MSIXStartupActivationTaskID
)

func msixRuntimeHooks() map[svcinstall.Kind]svcinstall.MSIXRoleRuntime {
	return map[svcinstall.Kind]svcinstall.MSIXRoleRuntime{
		svcinstall.KindServer: {
			Probe: probeMSIXRole,
			Stop:  stopMSIXRole,
		},
		svcinstall.KindWorker: {
			Probe: probeMSIXRole,
			Stop:  stopMSIXRole,
		},
	}
}

func NewMSIXManager() *svcinstall.MSIXManager {
	return &svcinstall.MSIXManager{
		Runtime: msixRuntimeHooks(),
	}
}

func isMSIXMode() bool {
	return packaged() || svcinstall.CurrentMSIXManager() != nil
}

func activeMSIXManager() *svcinstall.MSIXManager {
	if mgr := svcinstall.CurrentMSIXManager(); mgr != nil {
		return mgr
	}
	return newMSIXManager()
}

func probeMSIXRole(ctx context.Context, s svcinstall.Spec) (svcinstall.MSIXProcessStatus, error) {
	if s.Kind == svcinstall.KindWorker {
		home := s.ClientHome
		if home == "" {
			var err error
			home, err = remote.Home()
			if err != nil {
				return svcinstall.MSIXProcessStatus{}, err
			}
		}
		status, err := remote.InspectWorker(home)
		if err != nil || status.Run != remote.WorkerRunning {
			return svcinstall.MSIXProcessStatus{}, err
		}
		if status.RecordState != remote.WorkerRecordRecorded {
			return svcinstall.MSIXProcessStatus{Running: true, PID: status.Record.PID}, nil
		}
		return svcinstall.MSIXProcessStatus{
			Running:   true,
			Managed:   status.Record.Managed,
			MSIXOwner: status.Record.MSIXOwner,
			PID:       status.Record.PID,
		}, nil
	}

	target, err := servicectl.ProbeURL(servicectl.ServiceListen(s))
	if err != nil {
		return svcinstall.MSIXProcessStatus{}, err
	}
	wantDataDir := servicectl.ServiceDataDir(s)
	probeCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	info, err := servicectl.Info(probeCtx, target)
	if client.IsUnreachable(err) {
		if wantDataDir != "" {
			if recorded, recErr := servicectl.RecordedURL(wantDataDir); recErr == nil && recorded != "" && recorded != target {
				recCtx, recCancel := context.WithTimeout(ctx, 3*time.Second)
				recInfo, recInfoErr := servicectl.Info(recCtx, recorded)
				recCancel()
				if recInfoErr == nil && servicectl.SameDirectory(recInfo.DataDir, wantDataDir) {
					recRecord, recFound, recReadErr := servicectl.ReadListenRecord(recInfo.DataDir)
					if recReadErr != nil {
						return svcinstall.MSIXProcessStatus{Running: true, PID: recInfo.PID}, recReadErr
					}
					recManaged := recFound && recRecord.Managed && recRecord.PID == recInfo.PID
					recOwner := ""
					if recManaged {
						recOwner = recRecord.MSIXOwner
					}
					return svcinstall.MSIXProcessStatus{
						Running:   true,
						Managed:   recManaged,
						MSIXOwner: recOwner,
						PID:       recInfo.PID,
					}, nil
				}
			}
		}
		return svcinstall.MSIXProcessStatus{}, nil
	}
	if err != nil {
		return svcinstall.MSIXProcessStatus{}, err
	}
	sameData := wantDataDir == "" || servicectl.SameDirectory(info.DataDir, wantDataDir)
	record, found, err := servicectl.ReadListenRecord(info.DataDir)
	if err != nil {
		return svcinstall.MSIXProcessStatus{Running: true, PID: info.PID}, err
	}
	managed := sameData && found && record.Managed && record.PID == info.PID
	owner := ""
	if managed {
		owner = record.MSIXOwner
	}
	return svcinstall.MSIXProcessStatus{
		Running:   true,
		Managed:   managed,
		MSIXOwner: owner,
		PID:       info.PID,
	}, nil
}

func stopMSIXRole(ctx context.Context, s svcinstall.Spec) error {
	return stopDirect(ctx, s)
}

func installMSIX(ctx context.Context, kind svcinstall.Kind, server ServerOptions) (InstallResult, error) {
	mgr := activeMSIXManager()
	var (
		srvCfg svcinstall.MSIXServerConfig
		wrkCfg svcinstall.MSIXWorkerConfig
		roles  svcinstall.MSIXRoles
	)
	clientHomeEnv := os.Getenv(config.EnvClientHome)
	if kind == svcinstall.KindWorker {
		home, err := remote.Home()
		if err != nil {
			return InstallResult{}, err
		}
		wrkCfg = svcinstall.MSIXWorkerConfig{
			ClientHome: clientHomeEnv,
			LogPath:    filepath.Join(home, "worker.log"),
		}
		if err := svcinstall.ValidateMSIXWorkerConfig(wrkCfg); err != nil {
			return InstallResult{}, err
		}
		roles.Worker = &wrkCfg
	} else {
		dir, err := servicectl.DataDir(server.DataDir)
		if err != nil {
			return InstallResult{}, err
		}
		srvCfg = svcinstall.MSIXServerConfig{
			DataDir:    dir,
			Listen:     server.Listen,
			TTL:        server.TTL.String(),
			Renew:      server.Renew.String(),
			ClientHome: clientHomeEnv,
			LogPath:    filepath.Join(dir, "server.log"),
		}
		if err := svcinstall.ValidateMSIXServerConfig(srvCfg); err != nil {
			return InstallResult{}, err
		}
		roles.Server = &srvCfg
	}

	var result InstallResult
	err := mgr.WithRoleInstallLock(ctx, kind, func() error {
		before, err := mgr.InspectRole(ctx, kind)
		if err != nil {
			return err
		}
		result = InstallResult{
			Service:       string(kind),
			Manager:       svcinstall.MSIXManagerName,
			Location:      before.Location,
			StartupTaskID: before.StartupTaskID,
			StartupState:  string(before.StartupState),
		}
		if before.ConfigError != "" {
			return &svcinstall.MSIXConfigError{Path: before.Location, Reason: before.ConfigError}
		}
		if before.StartupError != "" {
			return errors.New(config.Text("service.msix_startup_read_failed", before.StartupError))
		}
		if before.StartupState.DisabledBySystem() {
			return &svcinstall.MSIXStartupBlockedError{
				TaskID: before.StartupTaskID,
				State:  before.StartupState,
				Action: "enable",
			}
		}

		targetSpec, err := mgr.BuildPreviewSpec(kind, roles)
		if err != nil {
			return err
		}
		result.Executable = targetSpec.Executable
		result.Args = targetSpec.Args
		result.ClientHome = targetSpec.ClientHome

		if err := ensureLog(ctx, targetSpec); err != nil {
			return err
		}

		prepared := svcinstall.Prepared{
			Kind:     kind,
			Location: before.Location,
			Found:    before.Registered && before.Spec != nil,
		}
		if before.Spec != nil {
			prepared.Previous = *before.Spec
		}
		places, err := installPlaces(targetSpec, prepared)
		if err != nil {
			return err
		}
		service, unmanaged, err := findInstallProcesses(ctx, places)
		if err != nil {
			return err
		}

		opCtx := ctx
		if kind == svcinstall.KindServer && service == nil && len(unmanaged) == 0 {
			dataDir, dirErr := servicectl.DataDir(servicectl.ServiceDataDir(targetSpec))
			if dirErr != nil {
				return dirErr
			}
			held, lockErr := servicectl.DataLockHeld(dataDir)
			if lockErr != nil {
				return lockErr
			}
			if held {
				prog, found, readErr := servicectl.ReadStartupProgress(dataDir)
				if readErr != nil || !found || prog.IsFinal() {
					return errors.New(config.Text("remote.server_lock_held", filepath.Join(dataDir, servicectl.DataLockName)))
				}
				waitRef := time.Now().UTC()
				if st, ok := prog.StartedTime(); ok {
					waitRef = st.UTC()
				}
				if err := awaitExistingServerReady(ctx, dataDir, targetSpec, prepared, waitRef, server.Progress); err != nil {
					return err
				}
				var freshCancel context.CancelFunc
				opCtx, freshCancel = servicectl.FreshTimeoutContext(ctx, operationTimeout)
				defer freshCancel()
				places, err = installPlaces(targetSpec, prepared)
				if err != nil {
					return err
				}
				service, unmanaged, err = findInstallProcesses(opCtx, places)
				if err != nil {
					return err
				}
			}
		}

		if service != nil && service.at.claimed && service.msixOwner != before.PackageFamilyName {
			return &svcinstall.MSIXUnmanagedConflictError{Kind: kind, PID: service.pid}
		}
		for _, p := range unmanaged {
			if p.at.claimed {
				if err := p.at.stop(opCtx); err != nil {
					return err
				}
				result.Stopped = processText(kind, p.pid)
			}
		}

		refTime := time.Now().UTC()
		var (
			res        svcinstall.MSIXInstallResult
			installErr error
		)
		if kind == svcinstall.KindWorker {
			res, installErr = mgr.InstallWorker(opCtx, wrkCfg, true)
		} else {
			res, installErr = mgr.InstallServer(opCtx, srvCfg, true)
		}
		if res.Location != "" {
			result.Location = res.Location
		}
		if res.StartupState != "" {
			result.StartupState = string(res.StartupState)
			allowed := res.StartupState.AllowsLoginStart()
			result.LoginStartAllowed = &allowed
		}
		if installErr != nil {
			return installErr
		}
		result.Executable = res.Spec.Executable
		result.Args = res.Spec.Args
		result.ClientHome = res.Spec.ClientHome
		result.Changed = res.Changed
		result.Restarted = res.Restarted

		return awaitMSIXReady(opCtx, mgr, res.Spec, refTime, res.Started, server.Progress)
	})
	return result, err
}

func awaitMSIXReady(ctx context.Context, mgr *svcinstall.MSIXManager, s svcinstall.Spec, refTime time.Time, startedNew bool, progress func(servicectl.StartupProgress)) error {
	if s.Kind == svcinstall.KindServer {
		err := awaitServerReady(ctx, s, refTime, startedNew, progress)
		if err != nil {
			if supErr := msixSupervisorFailure(ctx, mgr, s.Kind, refTime); supErr != nil {
				return supErr
			}
		}
		return err
	}
	wait, cancel := context.WithTimeout(ctx, readyTimeout)
	defer cancel()
	for {
		st, err := mgr.InspectRole(wait, svcinstall.KindWorker)
		if err == nil && st.Running && st.Managed {
			return nil
		}
		if supErr := msixSupervisorFailureFromStatus(st, refTime); err == nil && supErr != nil {
			return supErr
		}
		select {
		case <-wait.Done():
			if supErr := msixSupervisorFailure(context.Background(), mgr, svcinstall.KindWorker, refTime); supErr != nil {
				return supErr
			}
			return errors.New(config.Text("service.not_ready", s.Kind, s.LogPath))
		case <-time.After(readyPoll):
		}
	}
}

func msixSupervisorFailure(ctx context.Context, mgr *svcinstall.MSIXManager, kind svcinstall.Kind, refTime time.Time) error {
	probeCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	st, err := mgr.InspectRole(probeCtx, kind)
	if err != nil {
		return nil
	}
	return msixSupervisorFailureFromStatus(st, refTime)
}

func msixSupervisorFailureFromStatus(st svcinstall.MSIXRoleStatus, refTime time.Time) error {
	if st.SupervisorRunning || st.Supervisor == nil {
		return nil
	}
	if !st.Supervisor.UpdatedAt.IsZero() && st.Supervisor.UpdatedAt.Before(refTime.Add(-time.Second)) {
		return nil
	}
	switch st.Supervisor.Phase {
	case svcinstall.MSIXSupervisorCrashLimitReached:
		return &svcinstall.MSIXCrashLimitError{
			Kind:                st.Kind,
			ConsecutiveFailures: st.Supervisor.ConsecutiveFailures,
			LastExitCode:        st.Supervisor.LastExitCode,
			LastError:           st.Supervisor.LastError,
		}
	case svcinstall.MSIXSupervisorConflictUnmanaged:
		return &svcinstall.MSIXUnmanagedConflictError{Kind: st.Kind}
	case svcinstall.MSIXSupervisorConfigInvalid:
		return &svcinstall.MSIXConfigError{Path: st.Location, Reason: st.Supervisor.LastError}
	}
	return nil
}

func uninstallMSIX(ctx context.Context, kind svcinstall.Kind) (location string, found bool, err error) {
	mgr := activeMSIXManager()
	var res svcinstall.MSIXRemoveResult
	err = mgr.WithRoleInstallLock(ctx, kind, func() error {
		var rmErr error
		res, rmErr = mgr.RemoveRole(ctx, kind)
		return rmErr
	})
	location = res.Location
	if location == "" {
		if loc, locErr := mgr.StoreLocation(); locErr == nil {
			location = loc
		}
	}
	return location, res.Removed, err
}

func inspectUninstallServicesMSIX(ctx context.Context) ([]install.UninstallService, error) {
	mgr := activeMSIXManager()
	statuses, err := mgr.Inspect(ctx, svcinstall.Kinds)
	if err != nil {
		return nil, err
	}
	currentHome, err := remote.Home()
	if err != nil {
		return nil, err
	}
	var (
		services []install.UninstallService
		failed   error
	)
	for _, st := range statuses {
		if st.ConfigError != "" {
			failed = errors.Join(failed, &svcinstall.MSIXConfigError{Path: st.Location, Reason: st.ConfigError})
			break
		}
		if !st.Registered || st.Spec == nil {
			continue
		}
		if !svcinstall.ServesHome(*st.Spec, currentHome) {
			continue
		}
		kind := st.Kind
		services = append(services, install.UninstallService{
			Kind:     string(kind),
			Location: st.Location,
			Unregister: func(ctx context.Context) error {
				_, _, err := uninstallMSIX(ctx, kind)
				return err
			},
		})
	}
	return services, failed
}

func IsMSIXStartupActivation() bool {
	if !packaged() {
		return false
	}
	taskID, ok := msixStartupActivationTask()
	return ok && taskID == svcinstall.MSIXStartupTaskID
}

func RunMSIXStartup() int {
	ctx, cancel := context.WithTimeout(context.Background(), operationTimeout)
	defer cancel()
	if _, err := activeMSIXManager().StartupLogin(ctx); err != nil {
		fmt.Fprintln(os.Stderr, "kander service msix-startup:", err)
		return 1
	}
	return 0
}

func newMSIXStartupCommand() *cobra.Command {
	c := &cobra.Command{
		Use:    "msix-startup",
		Hidden: true,
		Args: func(c *cobra.Command, args []string) error {
			if err := command.NoJSON(); err != nil {
				return err
			}
			return command.Args(0, 0)(c, args)
		},
		RunE: func(*cobra.Command, []string) error {
			return command.Exit(RunMSIXStartup())
		},
	}
	const description = "kander service msix-startup is a command Kander runs internally."
	c.SetHelpFunc(func(c *cobra.Command, _ []string) { fmt.Fprintln(c.OutOrStdout(), description) })
	c.SetUsageFunc(func(c *cobra.Command) error {
		_, err := fmt.Fprint(c.ErrOrStderr(), description)
		return err
	})
	return c
}

func newMSIXSuperviseCommand() *cobra.Command {
	var role string
	var seq uint64
	c := &cobra.Command{
		Use:    "msix-supervise",
		Hidden: true,
		Args: func(c *cobra.Command, args []string) error {
			if err := command.NoJSON(); err != nil {
				return err
			}
			if err := command.Args(0, 0)(c, args); err != nil {
				return err
			}
			if _, ok := svcinstall.ParseKind(role); !ok {
				return command.UsageText("kander service msix-supervise requires --role server or --role worker")
			}
			return nil
		},
		RunE: func(*cobra.Command, []string) error {
			kind, _ := svcinstall.ParseKind(role)
			ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			if err := activeMSIXManager().SuperviseRole(ctx, kind, seq); err != nil {
				fmt.Fprintln(os.Stderr, "kander service msix-supervise:", err)
				return command.Exit(1)
			}
			return nil
		},
	}
	flags := c.Flags()
	flags.StringVar(&role, "role", "", "")
	flags.Uint64Var(&seq, "seq", 0, "")
	const description = "kander service msix-supervise is a command Kander runs internally."
	c.SetHelpFunc(func(c *cobra.Command, _ []string) { fmt.Fprintln(c.OutOrStdout(), description) })
	c.SetUsageFunc(func(c *cobra.Command) error {
		_, err := fmt.Fprint(c.ErrOrStderr(), description)
		return err
	})
	return c
}
