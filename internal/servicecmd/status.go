package servicecmd

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/servicectl"
	"github.com/dualface/kander/v2/internal/svcinstall"
)

type Status struct {
	Service              string    `json:"service"`
	Manager              string    `json:"manager"`
	Location             string    `json:"location"`
	Installed            bool      `json:"installed"`
	Foreign              bool      `json:"foreign"`
	Executable           string    `json:"executable,omitempty"`
	Args                 []string  `json:"args,omitempty"`
	ClientHome           string    `json:"client_home,omitempty"`
	State                string    `json:"state,omitempty"`
	Running              bool      `json:"running"`
	PID                  int       `json:"pid,omitzero"`
	Managed              bool      `json:"managed"`
	EnvSource            string    `json:"env_source,omitempty"`
	EnvResolvedAt        time.Time `json:"env_resolved_at,omitzero"`
	EnvAttemptedAt       time.Time `json:"env_attempted_at,omitzero"`
	EnvError             string    `json:"env_error,omitempty"`
	MissingExecutable    bool      `json:"missing_executable"`
	Warnings             []string  `json:"warnings"`
	StartupTaskID        string    `json:"startup_task_id,omitempty"`
	StartupState         string    `json:"startup_state,omitempty"`
	LoginStartAllowed    *bool     `json:"login_start_allowed,omitempty"`
	StartupBlockedReason string    `json:"startup_blocked_reason,omitempty"`
	StartupError         string    `json:"startup_error,omitempty"`
	ConfigError          string    `json:"config_error,omitempty"`
	SupervisorRunning    bool      `json:"supervisor_running,omitzero"`
	SupervisorPhase      string    `json:"supervisor_phase,omitempty"`
	ConsecutiveFailures  int       `json:"consecutive_failures,omitzero"`
	TotalRestarts        int       `json:"total_restarts,omitzero"`
	LastError            string    `json:"last_error,omitempty"`
	record               remote.WorkerRecord
}

func Inspect(ctx context.Context, kinds []svcinstall.Kind) []Status {
	if isMSIXMode() {
		return inspectMSIX(ctx, kinds)
	}
	var out []Status
	for _, kind := range kinds {
		out = append(out, inspect(ctx, kind))
	}
	return out
}

func inspectMSIX(ctx context.Context, kinds []svcinstall.Kind) []Status {
	if len(kinds) == 0 {
		kinds = svcinstall.Kinds
	}
	mgr := activeMSIXManager()
	roles, err := mgr.Inspect(ctx, kinds)
	if err != nil {
		out := make([]Status, 0, len(kinds))
		for _, kind := range kinds {
			allowed := false
			out = append(out, Status{
				Service:           string(kind),
				Manager:           svcinstall.MSIXManagerName,
				Location:          svcinstall.Location(kind),
				State:             string(svcinstall.MSIXStartupUnknown),
				StartupTaskID:     svcinstall.MSIXStartupTaskID,
				StartupState:      string(svcinstall.MSIXStartupUnknown),
				LoginStartAllowed: &allowed,
				Warnings:          []string{err.Error()},
			})
		}
		return out
	}

	out := make([]Status, 0, len(roles))
	for _, role := range roles {
		allowed := role.LoginStartAllowed
		st := Status{
			Service:              string(role.Kind),
			Manager:              svcinstall.MSIXManagerName,
			Location:             role.Location,
			Installed:            role.Registered,
			State:                string(role.StartupState),
			StartupTaskID:        role.StartupTaskID,
			StartupState:         string(role.StartupState),
			LoginStartAllowed:    &allowed,
			StartupBlockedReason: role.StartupBlockedReason,
			StartupError:         role.StartupError,
			ConfigError:          role.ConfigError,
			SupervisorRunning:    role.SupervisorRunning,
			Warnings:             []string{},
		}
		if role.Supervisor != nil {
			st.SupervisorPhase = string(role.Supervisor.Phase)
			st.ConsecutiveFailures = role.Supervisor.ConsecutiveFailures
			st.TotalRestarts = role.Supervisor.TotalRestarts
			st.LastError = role.Supervisor.LastError
		}
		if role.ConfigError != "" {
			st.Warnings = append(st.Warnings, config.Text("service.msix_config_invalid", role.ConfigError))
		}
		if role.StartupError != "" {
			st.Warnings = append(st.Warnings, config.Text("service.msix_startup_read_failed", role.StartupError))
		}
		switch role.StartupState {
		case svcinstall.MSIXStartupDisabledByUser:
			st.Warnings = append(st.Warnings, config.Text("service.msix_disabled_by_user", role.StartupTaskID))
		case svcinstall.MSIXStartupDisabledByPolicy:
			st.Warnings = append(st.Warnings, config.Text("service.msix_disabled_by_policy", role.StartupTaskID))
		case svcinstall.MSIXStartupDisabled:
			if role.Registered {
				st.Warnings = append(st.Warnings, config.Text("service.msix_startup_not_enabled", role.StartupTaskID, role.Kind))
			}
		}

		if role.Registered && role.Spec != nil {
			st.Executable = role.Spec.Executable
			st.Args = role.Spec.Args
			st.ClientHome = role.Spec.ClientHome
			st.Running = role.Running
			st.Managed = role.Managed
			st.PID = role.PID
			if role.ProcessError != "" {
				st.Warnings = append(st.Warnings, role.ProcessError)
			}
			if st.Running && !st.Managed {
				st.Warnings = append(st.Warnings, config.Text("service.unmanaged_process", role.Kind))
			}
			if role.Kind == svcinstall.KindWorker && st.Running {
				if home, homeErr := svcinstall.SpecHome(*role.Spec); homeErr == nil {
					if ws, wsErr := remote.InspectWorker(home); wsErr == nil && ws.Run == remote.WorkerRunning && ws.RecordState == remote.WorkerRecordRecorded {
						st.applyWorkerRecord(ws.Record)
					}
				}
			}
			if _, statErr := os.Stat(role.Spec.Executable); statErr != nil {
				st.MissingExecutable = true
				st.Warnings = append(st.Warnings, config.Text("service.executable_missing", role.Spec.Executable))
			}
		} else {
			populateUnregisteredMSIXProcess(ctx, role.Kind, &st)
		}

		if role.Registered && role.Supervisor != nil {
			switch role.Supervisor.Phase {
			case svcinstall.MSIXSupervisorCrashLimitReached:
				st.Warnings = append(st.Warnings, config.Text("service.msix_crash_limit", role.Kind, role.Supervisor.ConsecutiveFailures, role.Supervisor.LastExitCode))
			case svcinstall.MSIXSupervisorConflictUnmanaged:
				st.Warnings = append(st.Warnings, config.Text("service.msix_supervisor_conflict", role.Kind))
			case svcinstall.MSIXSupervisorConfigInvalid:
				st.Warnings = append(st.Warnings, config.Text("service.msix_supervisor_config_invalid", role.Kind, role.Supervisor.LastError))
			}
		}

		out = append(out, st)
	}
	return out
}

func populateUnregisteredMSIXProcess(ctx context.Context, kind svcinstall.Kind, st *Status) {
	if kind == svcinstall.KindWorker {
		home, err := remote.Home()
		if err != nil {
			return
		}
		ws, err := remote.InspectWorker(home)
		if err != nil {
			st.Warnings = append(st.Warnings, err.Error())
			return
		}
		if ws.Run != remote.WorkerRunning {
			return
		}
		st.Running = true
		if ws.RecordState == remote.WorkerRecordRecorded {
			st.PID = ws.Record.PID
			st.applyWorkerRecord(ws.Record)
		}
		return
	}
	defaults, err := defaultServerOptions()
	if err != nil {
		return
	}
	target, err := servicectl.ProbeURL(defaults.Listen)
	if err != nil || !servicectl.Local(target) {
		return
	}
	probeCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	info, err := servicectl.Info(probeCtx, target)
	if client.IsUnreachable(err) {
		if dataDir, dirErr := servicectl.DataDir(""); dirErr == nil {
			if recorded, recErr := servicectl.RecordedURL(dataDir); recErr == nil && recorded != "" && recorded != target {
				recCtx, recCancel := context.WithTimeout(ctx, 3*time.Second)
				recInfo, recInfoErr := servicectl.Info(recCtx, recorded)
				recCancel()
				if recInfoErr == nil && servicectl.SameDirectory(recInfo.DataDir, dataDir) {
					st.Running = true
					st.PID = recInfo.PID
				}
			}
		}
		return
	}
	if err != nil {
		return
	}
	st.Running = true
	st.PID = info.PID
}

func (st *Status) applyWorkerRecord(record remote.WorkerRecord) {
	st.record = record
	st.EnvSource = record.EnvSource
	st.EnvResolvedAt = record.EnvResolvedAt
	st.EnvAttemptedAt = record.EnvAttemptedAt
	st.EnvError = record.EnvError
	if env, ok := st.envReport(); ok && env.Warning != "" {
		st.Warnings = append(st.Warnings, env.Warning)
	}
}

func inspect(ctx context.Context, kind svcinstall.Kind) Status {
	st := Status{Service: string(kind), Manager: svcinstall.Manager(), Location: svcinstall.Location(kind), Warnings: []string{}}
	inst, found, err := svcinstall.Lookup(ctx, kind)
	if err != nil {
		var orphan *svcinstall.LoginOrphan
		if errors.As(err, &orphan) {
			st.Location, st.Manager = orphan.Location, orphan.Manager
		}
		var foreign *svcinstall.ForeignError
		if errors.As(err, &foreign) {
			st.Foreign = true
			st.Location = foreign.Location
			st.Manager = svcinstall.ManagerAt(foreign.Location)
		}
		st.Warnings = append(st.Warnings, err.Error())
		return st
	}
	if !found {
		return st
	}
	st.Manager, st.Location = inst.Manager, inst.Location
	if !inst.Managed {
		st.Foreign = true
		st.Warnings = append(st.Warnings, config.Text("service.foreign_definition", inst.Location))
		return st
	}
	st.Installed = true
	st.Executable, st.Args, st.ClientHome = inst.Spec.Executable, inst.Spec.Args, inst.Spec.ClientHome
	if state, err := svcinstall.StateOf(ctx, kind); err != nil {
		st.Warnings = append(st.Warnings, err.Error())
	} else {
		st.State = state.Active
	}
	p, running, err := findProcess(ctx, inst.Spec)
	if err != nil {
		st.Warnings = append(st.Warnings, err.Error())
	}
	st.Running, st.Managed, st.PID = running, p.managed, p.pid
	if running && !p.managed {
		st.Warnings = append(st.Warnings, config.Text("service.unmanaged_process", kind))
	}
	if running {
		st.applyWorkerRecord(p.record)
	}
	if _, err := os.Stat(inst.Spec.Executable); err != nil {
		st.MissingExecutable = true
		st.Warnings = append(st.Warnings, config.Text("service.executable_missing", inst.Spec.Executable))
	} else if entry, err := globalEntry(); err == nil && !samePath(entry, inst.Spec.Executable) {
		st.Warnings = append(st.Warnings, config.Text("service.executable_not_entry", inst.Spec.Executable, entry, kind))
	}
	return st
}

func samePath(a, b string) bool {
	a, b = filepath.Clean(a), filepath.Clean(b)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

func msixStartupStateLabel(state string) string {
	switch svcinstall.MSIXStartupState(state) {
	case svcinstall.MSIXStartupEnabled:
		return config.Text("service.msix_startup_state_enabled")
	case svcinstall.MSIXStartupDisabled:
		return config.Text("service.msix_startup_state_disabled")
	case svcinstall.MSIXStartupDisabledByUser:
		return config.Text("service.msix_startup_state_disabled_by_user")
	case svcinstall.MSIXStartupDisabledByPolicy:
		return config.Text("service.msix_startup_state_disabled_by_policy")
	case svcinstall.MSIXStartupEnabledByPolicy:
		return config.Text("service.msix_startup_state_enabled_by_policy")
	default:
		return config.Text("service.msix_startup_state_unknown")
	}
}

func (st Status) Lines() (headline string, details []string) {
	if st.Manager == svcinstall.MSIXManagerName {
		if st.Installed {
			headline = config.Text("service.status_installed", st.Service, st.Manager, st.State)
			details = append(details, config.Text("service.status_definition", st.Location))
			if st.Executable != "" {
				details = append(details, config.Text("service.status_command", strings.Join(append([]string{st.Executable}, st.Args...), " ")))
			}
			home := st.ClientHome
			if home == "" {
				home = config.Text("service.status_default_home")
			}
			details = append(details, config.Text("service.status_client_home", home))
		} else {
			headline = config.Text("service.status_not_installed", st.Service, st.Manager)
		}
		if st.StartupTaskID != "" {
			details = append(details, config.Text("service.status_msix_startup", msixStartupStateLabel(st.StartupState), st.StartupTaskID))
		}
		switch {
		case !st.Running:
			details = append(details, config.Text("service.status_stopped"))
		case st.Managed:
			details = append(details, config.Text("service.status_running_managed", st.PID))
		default:
			details = append(details, config.Text("service.status_running_detached", st.PID))
		}
		if st.SupervisorPhase != "" && (st.SupervisorPhase != string(svcinstall.MSIXSupervisorStopped) || st.TotalRestarts > 0 || st.ConsecutiveFailures > 0) {
			if st.LastError != "" {
				details = append(details, config.Text("service.status_msix_supervisor_error", st.SupervisorPhase, st.TotalRestarts, st.ConsecutiveFailures, st.LastError))
			} else {
				details = append(details, config.Text("service.status_msix_supervisor", st.SupervisorPhase, st.TotalRestarts, st.ConsecutiveFailures))
			}
		}
		if env, ok := st.envReport(); ok && st.Running {
			details = append(details, env.Line)
		}
		return headline, details
	}

	switch {
	case st.Foreign:
		return config.Text("service.status_foreign", st.Service, st.Location), nil
	case !st.Installed:
		return config.Text("service.status_not_installed", st.Service, st.Manager), nil
	}
	headline = config.Text("service.status_installed", st.Service, st.Manager, st.State)
	details = append(details, config.Text("service.status_definition", st.Location))
	details = append(details, config.Text("service.status_command", strings.Join(append([]string{st.Executable}, st.Args...), " ")))
	home := st.ClientHome
	if home == "" {
		home = config.Text("service.status_default_home")
	}
	details = append(details, config.Text("service.status_client_home", home))
	switch {
	case !st.Running:
		details = append(details, config.Text("service.status_stopped"))
	case st.Managed:
		details = append(details, config.Text("service.status_running_managed", st.PID))
	default:
		details = append(details, config.Text("service.status_running_detached", st.PID))
	}
	if env, ok := st.envReport(); ok && st.Running {
		details = append(details, env.Line)
	}
	return headline, details
}

func (st Status) envReport() (remote.WorkerEnvReport, bool) {
	return remote.ReportWorkerEnv(st.record)
}

func (st Status) WorkerRecord() remote.WorkerRecord {
	return st.record
}
