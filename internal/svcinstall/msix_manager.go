package svcinstall

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/process"
)

const defaultMSIXStopWaitTimeout = 15 * time.Second

type MSIXManager struct {
	RootDir           string
	PackageFamilyName func() (string, bool)
	PackageFullName   func() (string, bool)
	Executable        func() (string, error)
	DefaultClientHome func() (string, error)
	StartupAPI        MSIXStartupAPI
	TaskID            string
	Backoff           MSIXBackoffPolicy
	Now               func() time.Time
	Sleep             func(ctx context.Context, d time.Duration) error
	ChildStarter      MSIXChildStarter
	SupervisorSpawner func(ctx context.Context, executable string, kind Kind, seq uint64) error
	Runtime           map[Kind]MSIXRoleRuntime
	StopWaitTimeout   time.Duration
	WriteStoreFile    func(root, path, text string, replace bool) error
}

func (m *MSIXManager) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

func (m *MSIXManager) taskID() string {
	return cmp.Or(m.TaskID, MSIXStartupTaskID)
}

func (m *MSIXManager) stopWaitTimeout() time.Duration {
	if m.StopWaitTimeout > 0 {
		return m.StopWaitTimeout
	}
	return defaultMSIXStopWaitTimeout
}

func (m *MSIXManager) startupAPI() MSIXStartupAPI {
	if m.StartupAPI != nil {
		return m.StartupAPI
	}
	return defaultMSIXStartupAPI()
}

func (m *MSIXManager) packageFamilyName() (string, error) {
	fn := m.PackageFamilyName
	if fn == nil {
		fn = process.PackageFamilyName
	}
	pfn, ok := fn()
	if !ok || pfn == "" {
		return "", &MSIXNotPackagedError{}
	}
	if err := ValidateMSIXPackageFamilyName(pfn); err != nil {
		return "", err
	}
	return pfn, nil
}

func (m *MSIXManager) packageFullName() (string, bool) {
	fn := m.PackageFullName
	if fn == nil {
		fn = process.PackageFullName
	}
	return fn()
}

func (m *MSIXManager) executable() (string, error) {
	fn := m.Executable
	if fn == nil {
		fn = os.Executable
	}
	return fn()
}

func (m *MSIXManager) defaultClientHome() (string, error) {
	if m.DefaultClientHome != nil {
		return m.DefaultClientHome()
	}
	paths, err := config.GlobalInstallPaths()
	if err != nil {
		return "", err
	}
	return filepath.Join(paths.ShareDir, "client"), nil
}

func (m *MSIXManager) rootDir() (string, error) {
	if m.RootDir != "" {
		return m.RootDir, nil
	}
	paths, err := config.GlobalInstallPaths()
	if err != nil {
		return "", err
	}
	return filepath.Join(paths.ShareDir, msixServicesDirName), nil
}

func (m *MSIXManager) stateDir() (string, string, error) {
	pfn, err := m.packageFamilyName()
	if err != nil {
		return "", "", err
	}
	root, err := m.rootDir()
	if err != nil {
		return "", "", err
	}
	return pfn, filepath.Join(root, pfn), nil
}

func (m *MSIXManager) ensureStateDir() (string, string, error) {
	pfn, err := m.packageFamilyName()
	if err != nil {
		return "", "", err
	}
	root, err := m.rootDir()
	if err != nil {
		return "", "", err
	}
	dir, err := ensureMSIXStateDir(root, pfn)
	if err != nil {
		return "", "", err
	}
	return pfn, dir, nil
}

func (m *MSIXManager) roleRuntime(kind Kind) (MSIXRoleRuntime, bool) {
	if m.Runtime == nil {
		return MSIXRoleRuntime{}, false
	}
	rt, ok := m.Runtime[kind]
	return rt, ok
}

func (m *MSIXManager) withStoreLock(ctx context.Context, dir string, fn func() error) error {
	file, err := fs.OpenLockFile(dir, filepath.Join(dir, msixStoreLockName))
	if err != nil {
		return err
	}
	defer file.Close()
	lock, err := fs.LockExclusiveContext(ctx, file)
	if err != nil {
		return err
	}
	defer lock.Unlock()
	return fn()
}

func (m *MSIXManager) spawnSupervisor(ctx context.Context, kind Kind, seq uint64) error {
	exe, err := m.executable()
	if err != nil {
		return err
	}
	if !isValidMSIXFilePath(exe) {
		return &MSIXConfigError{Reason: fmt.Sprintf("invalid current package executable %q", exe)}
	}
	if m.SupervisorSpawner != nil {
		return m.SupervisorSpawner(ctx, exe, kind, seq)
	}
	cmd := exec.Command(exe, MSIXSuperviseArguments(kind, seq)...)
	cmd.Env = process.DaemonEnvironment()
	process.Detach(cmd)
	return cmd.Start()
}

func (m *MSIXManager) Inspect(ctx context.Context, kinds []Kind) ([]MSIXRoleStatus, error) {
	if len(kinds) == 0 {
		kinds = Kinds
	}
	pfn, dir, err := m.stateDir()
	if err != nil {
		return nil, err
	}
	location := filepath.Join(dir, msixStoreFileName)
	var (
		store      MSIXServiceStore
		storeFound bool
		configErr  string
	)
	if _, statErr := os.Stat(dir); statErr == nil {
		var readErr error
		store, storeFound, readErr = readMSIXStoreFile(dir, pfn, m.taskID())
		if readErr != nil {
			configErr = readErr.Error()
		}
	} else if !os.IsNotExist(statErr) {
		configErr = statErr.Error()
	}

	startupState, startupErr := m.startupAPI().State(ctx, m.taskID())
	startupErrText := ""
	if startupErr != nil {
		startupState = MSIXStartupUnknown
		startupErrText = startupErr.Error()
	}

	wantEnabled := storeFound && configErr == "" && !store.Roles.Empty()
	startupSynced := false
	if startupErr == nil && configErr == "" {
		if wantEnabled {
			startupSynced = startupState.AllowsLoginStart()
		} else {
			startupSynced = !startupState.AllowsLoginStart()
		}
	}

	exe, exeErr := m.executable()
	defaultHome, homeErr := m.defaultClientHome()

	statuses := make([]MSIXRoleStatus, 0, len(kinds))
	for _, kind := range kinds {
		st := MSIXRoleStatus{
			Kind:              kind,
			PackageFamilyName: pfn,
			Location:          location,
			ConfigError:       configErr,
			StartupTaskID:     m.taskID(),
			StartupState:      startupState,
			StartupError:      startupErrText,
			StartupSynced:     startupSynced,
		}
		if configErr == "" && storeFound {
			switch kind {
			case KindServer:
				if store.Roles.Server != nil {
					cp := *store.Roles.Server
					st.Registered = true
					st.Server = &cp
				}
			case KindWorker:
				if store.Roles.Worker != nil {
					cp := *store.Roles.Worker
					st.Registered = true
					st.Worker = &cp
				}
			}
		}
		if st.Registered {
			if startupErr != nil {
				st.StartupBlockedReason = "api_error"
			} else if startupState.AllowsLoginStart() {
				st.LoginStartAllowed = true
			} else if reason := startupState.DisableReason(); reason != "" {
				st.StartupBlockedReason = reason
			} else {
				st.StartupBlockedReason = "not_enabled"
			}
			if exeErr == nil && homeErr == nil {
				if spec, ok, err := BuildMSIXRoleSpec(kind, store.Roles, exe, defaultHome); err == nil && ok {
					st.Spec = &spec
				} else if err != nil && st.ConfigError == "" {
					st.ConfigError = err.Error()
					st.LoginStartAllowed = false
				}
			}
		} else if startupErr != nil {
			st.StartupBlockedReason = "api_error"
		} else if reason := startupState.DisableReason(); reason != "" {
			st.StartupBlockedReason = reason
		}

		if held, lockErr := probeMSIXLockHeld(dir, msixSupervisorLockName(kind)); lockErr == nil {
			st.SupervisorRunning = held
		}
		if sup, found, supErr := readMSIXSupervisorStateFile(dir, pfn, kind); supErr == nil && found {
			st.Supervisor = &sup
		}

		if st.Spec != nil {
			if rt, ok := m.roleRuntime(kind); ok && rt.Probe != nil {
				ps, probeErr := rt.Probe(ctx, *st.Spec)
				if probeErr != nil {
					st.ProcessError = probeErr.Error()
				} else {
					st.Running = ps.Running
					st.Managed = isOwnedByMSIX(pfn, ps)
					st.PID = ps.PID
					if ps.Error != "" {
						st.ProcessError = ps.Error
					}
				}
			}
		}
		statuses = append(statuses, st)
	}
	return statuses, nil
}

func (m *MSIXManager) InspectRole(ctx context.Context, kind Kind) (MSIXRoleStatus, error) {
	if _, ok := ParseKind(string(kind)); !ok {
		return MSIXRoleStatus{}, &MSIXConfigError{Reason: fmt.Sprintf("unknown service role %q", kind)}
	}
	list, err := m.Inspect(ctx, []Kind{kind})
	if err != nil {
		return MSIXRoleStatus{}, err
	}
	return list[0], nil
}

func (m *MSIXManager) InstallServer(ctx context.Context, cfg MSIXServerConfig, startNow bool) (MSIXInstallResult, error) {
	if err := ValidateMSIXServerConfig(cfg); err != nil {
		return MSIXInstallResult{}, err
	}
	cp := cfg
	return m.installRole(ctx, KindServer, func(roles *MSIXRoles) bool {
		changed := !sameServerConfig(roles.Server, &cp)
		roles.Server = &cp
		return changed
	}, startNow)
}

func (m *MSIXManager) InstallWorker(ctx context.Context, cfg MSIXWorkerConfig, startNow bool) (MSIXInstallResult, error) {
	if err := ValidateMSIXWorkerConfig(cfg); err != nil {
		return MSIXInstallResult{}, err
	}
	cp := cfg
	return m.installRole(ctx, KindWorker, func(roles *MSIXRoles) bool {
		changed := !sameWorkerConfig(roles.Worker, &cp)
		roles.Worker = &cp
		return changed
	}, startNow)
}

func (m *MSIXManager) installRole(ctx context.Context, kind Kind, apply func(*MSIXRoles) bool, startNow bool) (MSIXInstallResult, error) {
	pfn, dir, err := m.ensureStateDir()
	if err != nil {
		return MSIXInstallResult{}, err
	}
	location := filepath.Join(dir, msixStoreFileName)
	exe, err := m.executable()
	if err != nil {
		return MSIXInstallResult{}, err
	}
	defaultHome, err := m.defaultClientHome()
	if err != nil {
		return MSIXInstallResult{}, err
	}

	var (
		res          MSIXInstallResult
		previousSpec *Spec
		needRestart  bool
		spawnSeq     uint64
		needSpawn    bool
	)
	res.Kind = kind
	res.Location = location

	err = m.withStoreLock(ctx, dir, func() error {
		store, found, err := readMSIXStoreFile(dir, pfn, m.taskID())
		if err != nil {
			return err
		}
		if !found {
			store = MSIXServiceStore{
				Schema:            MSIXStoreSchema,
				PackageFamilyName: pfn,
				TaskID:            m.taskID(),
			}
		} else if prev, ok, err := BuildMSIXRoleSpec(kind, store.Roles, exe, defaultHome); err == nil && ok {
			previousSpec = &prev
		}

		currentState, apiErr := m.startupAPI().State(ctx, m.taskID())
		if apiErr != nil {
			res.StartupState = MSIXStartupUnknown
			return apiErr
		}
		res.StartupState = currentState
		if currentState.DisabledBySystem() {
			return &MSIXStartupBlockedError{TaskID: m.taskID(), State: currentState, Action: "enable"}
		}

		prevRoles := store.Roles.Clone()
		prevUpdatedAt := store.UpdatedAt
		wasRegistered := found && store.Roles.Has(kind)

		changed := apply(&store.Roles)
		spec, ok, err := BuildMSIXRoleSpec(kind, store.Roles, exe, defaultHome)
		if err != nil {
			return err
		}
		if !ok {
			return &MSIXConfigError{Reason: fmt.Sprintf("role %s was not materialized", kind)}
		}
		res.Spec = spec
		res.Changed = changed || !found

		if res.Changed {
			store.UpdatedAt = m.now().UTC()
			if err := writeMSIXJSON(m.WriteStoreFile, dir, msixStoreFileName, store); err != nil {
				return err
			}
		}

		if !currentState.AllowsLoginStart() {
			newState, enableErr := m.startupAPI().Enable(ctx, m.taskID())
			if enableErr != nil {
				res.StartupState = MSIXStartupUnknown
				res.StartupSynced = false
				return enableErr
			}
			res.StartupState = newState
			if !newState.AllowsLoginStart() {
				res.StartupSynced = false
				if !wasRegistered && res.Changed {
					store.Roles = prevRoles
					store.UpdatedAt = prevUpdatedAt
					_ = writeMSIXJSON(m.WriteStoreFile, dir, msixStoreFileName, store)
				}
				return &MSIXStartupBlockedError{TaskID: m.taskID(), State: newState, Action: "enable"}
			}
		}
		res.StartupSynced = true

		if !startNow {
			return nil
		}

		held, err := probeMSIXLockHeld(dir, msixSupervisorLockName(kind))
		if err != nil {
			return err
		}
		if held && res.Changed {
			needRestart = true
			return nil
		}
		if held {
			ctrl, ctrlFound, ctrlErr := readMSIXControlFile(dir, pfn, kind)
			if ctrlErr == nil && (!ctrlFound || ctrl.Desired == MSIXRoleDesiredRun) {
				return nil
			}
			needRestart = true
			return nil
		}

		if rt, ok := m.roleRuntime(kind); ok && rt.Probe != nil {
			ps, probeErr := rt.Probe(ctx, spec)
			if probeErr == nil && ps.Running {
				if !isOwnedByMSIX(pfn, ps) {
					return &MSIXUnmanagedConflictError{Kind: kind, PID: ps.PID}
				}
				if res.Changed {
					needRestart = true
				}
				return nil
			}
		}

		seq, err := m.writeControlLocked(dir, pfn, kind, MSIXRoleDesiredRun, "install")
		if err != nil {
			return err
		}
		spawnSeq = seq
		needSpawn = true
		return nil
	})
	if err != nil {
		return res, err
	}

	if needRestart {
		stopSpec := res.Spec
		if previousSpec != nil {
			stopSpec = *previousSpec
		}
		if _, err := m.stopRoleInternal(ctx, dir, pfn, kind, &stopSpec, "restart"); err != nil {
			return res, err
		}
		started, err := m.StartRole(ctx, kind)
		res.Started = started
		res.Restarted = err == nil
		return res, err
	}
	if needSpawn {
		if err := m.spawnSupervisor(ctx, kind, spawnSeq); err != nil {
			return res, err
		}
		res.Started = true
	}
	return res, nil
}

func (m *MSIXManager) RemoveRole(ctx context.Context, kind Kind) (MSIXRemoveResult, error) {
	if _, ok := ParseKind(string(kind)); !ok {
		return MSIXRemoveResult{}, &MSIXConfigError{Reason: fmt.Sprintf("unknown service role %q", kind)}
	}
	pfn, dir, err := m.stateDir()
	if err != nil {
		return MSIXRemoveResult{}, err
	}
	location := filepath.Join(dir, msixStoreFileName)
	res := MSIXRemoveResult{Kind: kind, Location: location}
	if _, statErr := os.Stat(dir); os.IsNotExist(statErr) {
		st, apiErr := m.startupAPI().State(ctx, m.taskID())
		if apiErr != nil {
			res.StartupState = MSIXStartupUnknown
			return res, apiErr
		}
		res.StartupState = st
		if st.AllowsLoginStart() {
			if err := m.startupAPI().Disable(ctx, m.taskID()); err != nil {
				return res, err
			}
			after, afterErr := m.startupAPI().State(ctx, m.taskID())
			if afterErr != nil {
				res.StartupState = MSIXStartupUnknown
				return res, afterErr
			}
			res.StartupState = after
			if after.AllowsLoginStart() {
				return res, &MSIXStartupBlockedError{TaskID: m.taskID(), State: after, Action: "disable"}
			}
		}
		res.StartupSynced = true
		return res, nil
	}
	pfn, dir, err = m.ensureStateDir()
	if err != nil {
		return res, err
	}

	var stopSpec *Spec
	err = m.withStoreLock(ctx, dir, func() error {
		store, found, err := readMSIXStoreFile(dir, pfn, m.taskID())
		if err != nil {
			return err
		}
		if found && store.Roles.Has(kind) {
			if exe, exeErr := m.executable(); exeErr == nil {
				if defaultHome, homeErr := m.defaultClientHome(); homeErr == nil {
					if built, ok, specErr := BuildMSIXRoleSpec(kind, store.Roles, exe, defaultHome); specErr == nil && ok {
						stopSpec = &built
					}
				}
			}
			switch kind {
			case KindServer:
				store.Roles.Server = nil
			case KindWorker:
				store.Roles.Worker = nil
			}
			store.UpdatedAt = m.now().UTC()
			if err := writeMSIXJSON(m.WriteStoreFile, dir, msixStoreFileName, store); err != nil {
				return err
			}
			res.Removed = true
		}
		if found {
			res.OtherRoleActive = !store.Roles.Empty()
		}
		_, err = m.writeControlLocked(dir, pfn, kind, MSIXRoleDesiredRemoved, "remove")
		return err
	})
	if err != nil {
		return res, err
	}

	stopped, stopErr := m.waitAndStopRunningRole(ctx, dir, pfn, kind, stopSpec)
	res.Stopped = stopped
	if stopErr != nil {
		return res, stopErr
	}

	err = m.withStoreLock(ctx, dir, func() error {
		store, found, err := readMSIXStoreFile(dir, pfn, m.taskID())
		if err != nil {
			return err
		}
		otherActive := found && !store.Roles.Empty()
		res.OtherRoleActive = otherActive
		if otherActive {
			st, apiErr := m.startupAPI().State(ctx, m.taskID())
			if apiErr != nil {
				res.StartupState = MSIXStartupUnknown
				return apiErr
			}
			res.StartupState = st
			res.StartupSynced = st.AllowsLoginStart()
			return nil
		}

		st, apiErr := m.startupAPI().State(ctx, m.taskID())
		if apiErr != nil {
			res.StartupState = MSIXStartupUnknown
			return apiErr
		}
		res.StartupState = st
		if st.AllowsLoginStart() {
			if err := m.startupAPI().Disable(ctx, m.taskID()); err != nil {
				res.StartupSynced = false
				return err
			}
			after, afterErr := m.startupAPI().State(ctx, m.taskID())
			if afterErr != nil {
				res.StartupState = MSIXStartupUnknown
				res.StartupSynced = false
				return afterErr
			}
			res.StartupState = after
			if after.AllowsLoginStart() {
				res.StartupSynced = false
				return &MSIXStartupBlockedError{TaskID: m.taskID(), State: after, Action: "disable"}
			}
		}
		res.StartupSynced = true
		return nil
	})
	return res, err
}

func (m *MSIXManager) StartRole(ctx context.Context, kind Kind) (bool, error) {
	if _, ok := ParseKind(string(kind)); !ok {
		return false, &MSIXConfigError{Reason: fmt.Sprintf("unknown service role %q", kind)}
	}
	pfn, dir, err := m.ensureStateDir()
	if err != nil {
		return false, err
	}
	exe, err := m.executable()
	if err != nil {
		return false, err
	}
	defaultHome, err := m.defaultClientHome()
	if err != nil {
		return false, err
	}

	var (
		spawnSeq     uint64
		needSpawn    bool
		waitStopping bool
	)
	for range 2 {
		waitStopping = false
		err = m.withStoreLock(ctx, dir, func() error {
			store, found, err := readMSIXStoreFile(dir, pfn, m.taskID())
			if err != nil {
				return err
			}
			if !found || !store.Roles.Has(kind) {
				return &MSIXConfigError{Path: filepath.Join(dir, msixStoreFileName), Reason: fmt.Sprintf("role %s is not configured", kind)}
			}
			spec, ok, err := BuildMSIXRoleSpec(kind, store.Roles, exe, defaultHome)
			if err != nil {
				return err
			}
			if !ok {
				return &MSIXConfigError{Reason: fmt.Sprintf("role %s is not configured", kind)}
			}
			held, err := probeMSIXLockHeld(dir, msixSupervisorLockName(kind))
			if err != nil {
				return err
			}
			if held {
				ctrl, ctrlFound, ctrlErr := readMSIXControlFile(dir, pfn, kind)
				if ctrlErr == nil && (!ctrlFound || ctrl.Desired == MSIXRoleDesiredRun) {
					return nil
				}
				waitStopping = true
				return nil
			}
			if rt, ok := m.roleRuntime(kind); ok && rt.Probe != nil {
				ps, probeErr := rt.Probe(ctx, spec)
				if probeErr == nil && ps.Running {
					if !isOwnedByMSIX(pfn, ps) {
						return &MSIXUnmanagedConflictError{Kind: kind, PID: ps.PID}
					}
					return nil
				}
			}
			seq, err := m.writeControlLocked(dir, pfn, kind, MSIXRoleDesiredRun, "start")
			if err != nil {
				return err
			}
			spawnSeq = seq
			needSpawn = true
			return nil
		})
		if err != nil || !waitStopping {
			break
		}
		if _, waitErr := m.waitAndStopRunningRole(ctx, dir, pfn, kind, nil); waitErr != nil {
			return false, waitErr
		}
	}
	if err != nil {
		return false, err
	}
	if waitStopping {
		return false, fmt.Errorf("MSIX %s supervisor is still stopping", kind)
	}
	if !needSpawn {
		return false, nil
	}
	if err := m.spawnSupervisor(ctx, kind, spawnSeq); err != nil {
		return false, err
	}
	return true, nil
}

func (m *MSIXManager) StopRole(ctx context.Context, kind Kind) (bool, error) {
	if _, ok := ParseKind(string(kind)); !ok {
		return false, &MSIXConfigError{Reason: fmt.Sprintf("unknown service role %q", kind)}
	}
	pfn, dir, err := m.ensureStateDir()
	if err != nil {
		return false, err
	}
	return m.stopRoleInternal(ctx, dir, pfn, kind, nil, "stop")
}

func (m *MSIXManager) stopRoleInternal(ctx context.Context, dir, pfn string, kind Kind, knownSpec *Spec, reason string) (bool, error) {
	spec := knownSpec
	err := m.withStoreLock(ctx, dir, func() error {
		if spec == nil {
			store, found, readErr := readMSIXStoreFile(dir, pfn, m.taskID())
			if readErr == nil && found && store.Roles.Has(kind) {
				if exe, exeErr := m.executable(); exeErr == nil {
					if defaultHome, homeErr := m.defaultClientHome(); homeErr == nil {
						if built, ok, specErr := BuildMSIXRoleSpec(kind, store.Roles, exe, defaultHome); specErr == nil && ok {
							spec = &built
						}
					}
				}
			}
		}
		_, err := m.writeControlLocked(dir, pfn, kind, MSIXRoleDesiredStop, reason)
		return err
	})
	if err != nil {
		return false, err
	}
	return m.waitAndStopRunningRole(ctx, dir, pfn, kind, spec)
}

func (m *MSIXManager) waitAndStopRunningRole(ctx context.Context, dir, pfn string, kind Kind, spec *Spec) (bool, error) {
	held, err := probeMSIXLockHeld(dir, msixSupervisorLockName(kind))
	if err != nil {
		return false, err
	}
	if held {
		waitCtx, cancel := context.WithTimeout(ctx, m.stopWaitTimeout())
		defer cancel()
		poll := m.Backoff.normalized().ControlPollInterval
		ticker := time.NewTicker(poll)
		defer ticker.Stop()
		for {
			held, err = probeMSIXLockHeld(dir, msixSupervisorLockName(kind))
			if err != nil {
				return false, err
			}
			if !held {
				return true, nil
			}
			select {
			case <-waitCtx.Done():
				return false, fmt.Errorf("timed out waiting for MSIX %s supervisor to stop: %w", kind, waitCtx.Err())
			case <-ticker.C:
			}
		}
	}

	if spec == nil {
		return false, nil
	}
	rt, ok := m.roleRuntime(kind)
	if !ok || rt.Probe == nil || rt.Stop == nil {
		return false, nil
	}
	ps, err := rt.Probe(ctx, *spec)
	if err != nil || !isOwnedByMSIX(pfn, ps) {
		return false, err
	}
	if err := rt.Stop(ctx, *spec); err != nil {
		return false, err
	}
	return true, nil
}

func (m *MSIXManager) StartupLogin(ctx context.Context) (MSIXStartupReport, error) {
	pfn, dir, err := m.stateDir()
	if err != nil {
		return MSIXStartupReport{}, err
	}
	report := MSIXStartupReport{
		PackageFamilyName: pfn,
		Location:          filepath.Join(dir, msixStoreFileName),
	}
	if _, statErr := os.Stat(dir); os.IsNotExist(statErr) {
		return report, nil
	} else if statErr != nil {
		return report, statErr
	}
	pfn, dir, err = m.ensureStateDir()
	if err != nil {
		return report, err
	}

	type pendingStart struct {
		kind Kind
		seq  uint64
	}
	var (
		toSpawn      []pendingStart
		waitStopping []Kind
	)
	for range 2 {
		waitStopping = nil
		report.Roles = nil
		toSpawn = nil
		err = m.withStoreLock(ctx, dir, func() error {
			store, found, err := readMSIXStoreFile(dir, pfn, m.taskID())
			if err != nil {
				appendMSIXStartupLog(dir, m.now(), "startup_login_config_invalid", map[string]any{"error": err.Error()})
				return err
			}
			if !found || store.Roles.Empty() {
				appendMSIXStartupLog(dir, m.now(), "startup_login_unconfigured", map[string]any{"found": found})
				return nil
			}
			report.Configured = true
			for _, kind := range store.Roles.EnabledKinds() {
				held, lockErr := probeMSIXLockHeld(dir, msixSupervisorLockName(kind))
				if lockErr != nil {
					report.Roles = append(report.Roles, MSIXStartupRoleOutcome{Kind: kind, Error: lockErr.Error()})
					continue
				}
				if held {
					ctrl, ctrlFound, ctrlErr := readMSIXControlFile(dir, pfn, kind)
					if ctrlErr == nil && (!ctrlFound || ctrl.Desired == MSIXRoleDesiredRun) {
						report.Roles = append(report.Roles, MSIXStartupRoleOutcome{Kind: kind, AlreadyRunning: true})
						continue
					}
					waitStopping = append(waitStopping, kind)
				}
			}
			if len(waitStopping) > 0 {
				return nil
			}
			for _, kind := range store.Roles.EnabledKinds() {
				already := false
				for _, r := range report.Roles {
					if r.Kind == kind {
						already = true
						break
					}
				}
				if already {
					continue
				}
				seq, ctrlErr := m.writeControlLocked(dir, pfn, kind, MSIXRoleDesiredRun, "login")
				if ctrlErr != nil {
					report.Roles = append(report.Roles, MSIXStartupRoleOutcome{Kind: kind, Error: ctrlErr.Error()})
					continue
				}
				toSpawn = append(toSpawn, pendingStart{kind: kind, seq: seq})
			}
			return nil
		})
		if err != nil || len(waitStopping) == 0 {
			break
		}
		var waitErrs error
		for _, kind := range waitStopping {
			if _, waitErr := m.waitAndStopRunningRole(ctx, dir, pfn, kind, nil); waitErr != nil {
				waitErrs = errors.Join(waitErrs, waitErr)
			}
		}
		if waitErrs != nil {
			return report, waitErrs
		}
	}
	if err != nil {
		return report, err
	}
	if len(waitStopping) > 0 {
		return report, fmt.Errorf("MSIX supervisor still stopping for roles: %v", waitStopping)
	}

	var spawnErrs error
	for _, item := range toSpawn {
		if err := m.spawnSupervisor(ctx, item.kind, item.seq); err != nil {
			appendMSIXStartupLog(dir, m.now(), "startup_login_spawn_failed", map[string]any{"role": item.kind, "error": err.Error()})
			report.Roles = append(report.Roles, MSIXStartupRoleOutcome{Kind: item.kind, Error: err.Error()})
			spawnErrs = errors.Join(spawnErrs, fmt.Errorf("start %s: %w", item.kind, err))
			continue
		}
		appendMSIXStartupLog(dir, m.now(), "startup_login_spawned", map[string]any{"role": item.kind, "seq": item.seq})
		report.Roles = append(report.Roles, MSIXStartupRoleOutcome{Kind: item.kind, Started: true})
	}
	for _, r := range report.Roles {
		if r.Error != "" && spawnErrs == nil {
			spawnErrs = errors.Join(spawnErrs, fmt.Errorf("start %s: %s", r.Kind, r.Error))
		}
	}
	return report, spawnErrs
}

func (m *MSIXManager) writeControlLocked(dir, pfn string, kind Kind, desired MSIXRoleDesired, reason string) (uint64, error) {
	var nextSeq uint64 = 1
	if existing, found, err := readMSIXControlFile(dir, pfn, kind); err == nil && found {
		if existing.Desired == MSIXRoleDesiredRun && desired == MSIXRoleDesiredRun {
			return existing.Seq, nil
		}
		nextSeq = existing.Seq + 1
	}
	ctrl := MSIXRoleControl{
		Schema:            MSIXControlSchema,
		PackageFamilyName: pfn,
		Kind:              kind,
		Seq:               nextSeq,
		Desired:           desired,
		Reason:            reason,
		UpdatedAt:         m.now().UTC(),
	}
	if err := writeMSIXJSON(m.WriteStoreFile, dir, msixControlFileName(kind), ctrl); err != nil {
		return 0, err
	}
	return nextSeq, nil
}
