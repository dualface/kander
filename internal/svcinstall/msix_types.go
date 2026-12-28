package svcinstall

import (
	"context"
	"fmt"
	"time"
)

const (
	MSIXManagerName           = "msix"
	MSIXStartupTaskID         = "KanderServicesStartup"
	MSIXStoreSchema           = 1
	MSIXControlSchema         = 1
	MSIXSupervisorStateSchema = 1
)

func MSIXStartupArguments() []string {
	return []string{"service", "msix-startup"}
}

func MSIXSuperviseArguments(kind Kind, seq uint64) []string {
	args := []string{"service", "msix-supervise", "--role", string(kind)}
	if seq > 0 {
		args = append(args, "--seq", fmt.Sprintf("%d", seq))
	}
	return args
}

type MSIXStartupState string

const (
	MSIXStartupDisabled         MSIXStartupState = "disabled"
	MSIXStartupDisabledByUser   MSIXStartupState = "disabled_by_user"
	MSIXStartupEnabled          MSIXStartupState = "enabled"
	MSIXStartupDisabledByPolicy MSIXStartupState = "disabled_by_policy"
	MSIXStartupEnabledByPolicy  MSIXStartupState = "enabled_by_policy"
	MSIXStartupUnknown          MSIXStartupState = "unknown"
)

func (s MSIXStartupState) AllowsLoginStart() bool {
	return s == MSIXStartupEnabled || s == MSIXStartupEnabledByPolicy
}

func (s MSIXStartupState) DisabledBySystem() bool {
	return s == MSIXStartupDisabledByUser || s == MSIXStartupDisabledByPolicy
}

func (s MSIXStartupState) DisableReason() string {
	switch s {
	case MSIXStartupDisabledByUser:
		return "user"
	case MSIXStartupDisabledByPolicy:
		return "policy"
	default:
		return ""
	}
}

type MSIXStartupAPI interface {
	State(ctx context.Context, taskID string) (MSIXStartupState, error)
	Enable(ctx context.Context, taskID string) (MSIXStartupState, error)
	Disable(ctx context.Context, taskID string) error
}

type MSIXNotPackagedError struct{}

func (*MSIXNotPackagedError) Error() string {
	return "MSIX startup service operations require Windows package identity"
}

type MSIXConfigError struct {
	Path   string
	Reason string
	Err    error
}

func (e *MSIXConfigError) Error() string {
	if e.Path != "" && e.Err != nil {
		return fmt.Sprintf("invalid MSIX service configuration %s: %s: %v", e.Path, e.Reason, e.Err)
	}
	if e.Path != "" {
		return fmt.Sprintf("invalid MSIX service configuration %s: %s", e.Path, e.Reason)
	}
	if e.Err != nil {
		return fmt.Sprintf("invalid MSIX service configuration: %s: %v", e.Reason, e.Err)
	}
	return fmt.Sprintf("invalid MSIX service configuration: %s", e.Reason)
}

func (e *MSIXConfigError) Unwrap() error { return e.Err }

type MSIXStartupBlockedError struct {
	TaskID string
	State  MSIXStartupState
	Action string
}

func (e *MSIXStartupBlockedError) Error() string {
	switch e.State {
	case MSIXStartupDisabledByUser:
		return fmt.Sprintf("Windows startup task %s is disabled by user; re-enable it in Windows Settings or Task Manager", e.TaskID)
	case MSIXStartupDisabledByPolicy:
		return fmt.Sprintf("Windows startup task %s is disabled by group policy", e.TaskID)
	case MSIXStartupEnabledByPolicy:
		return fmt.Sprintf("Windows startup task %s is enforced by group policy and cannot be disabled", e.TaskID)
	default:
		return fmt.Sprintf("Windows startup task %s could not %s (state %s)", e.TaskID, e.Action, e.State)
	}
}

type MSIXCrashLimitError struct {
	Kind                Kind
	ConsecutiveFailures int
	LastExitCode        int
	LastError           string
}

func (e *MSIXCrashLimitError) Error() string {
	if e.LastError != "" {
		return fmt.Sprintf("MSIX managed %s reached crash limit (%d consecutive failures, last exit %d): %s", e.Kind, e.ConsecutiveFailures, e.LastExitCode, e.LastError)
	}
	return fmt.Sprintf("MSIX managed %s reached crash limit (%d consecutive failures, last exit %d)", e.Kind, e.ConsecutiveFailures, e.LastExitCode)
}

type MSIXUnmanagedConflictError struct {
	Kind Kind
	PID  int
}

func (e *MSIXUnmanagedConflictError) Error() string {
	if e.PID > 0 {
		return fmt.Sprintf("unmanaged %s instance is already running (pid %d)", e.Kind, e.PID)
	}
	return fmt.Sprintf("unmanaged %s instance is already running", e.Kind)
}

type MSIXServerConfig struct {
	DataDir    string `json:"data_dir"`
	Listen     string `json:"listen"`
	TTL        string `json:"ttl"`
	Renew      string `json:"renew"`
	ClientHome string `json:"client_home,omitempty"`
	LogPath    string `json:"log_path"`
}

type MSIXWorkerConfig struct {
	ClientHome string `json:"client_home,omitempty"`
	LogPath    string `json:"log_path"`
}

type MSIXRoles struct {
	Server *MSIXServerConfig `json:"server,omitempty"`
	Worker *MSIXWorkerConfig `json:"worker,omitempty"`
}

func (r MSIXRoles) Has(kind Kind) bool {
	switch kind {
	case KindServer:
		return r.Server != nil
	case KindWorker:
		return r.Worker != nil
	default:
		return false
	}
}

func (r MSIXRoles) Empty() bool {
	return r.Server == nil && r.Worker == nil
}

func (r MSIXRoles) EnabledKinds() []Kind {
	var out []Kind
	if r.Server != nil {
		out = append(out, KindServer)
	}
	if r.Worker != nil {
		out = append(out, KindWorker)
	}
	return out
}

func (r MSIXRoles) Clone() MSIXRoles {
	var out MSIXRoles
	if r.Server != nil {
		cp := *r.Server
		out.Server = &cp
	}
	if r.Worker != nil {
		cp := *r.Worker
		out.Worker = &cp
	}
	return out
}

type MSIXServiceStore struct {
	Schema            int       `json:"schema"`
	PackageFamilyName string    `json:"package_family_name"`
	TaskID            string    `json:"task_id"`
	Roles             MSIXRoles `json:"roles"`
	UpdatedAt         time.Time `json:"updated_at,omitzero"`
}

type MSIXRoleDesired string

const (
	MSIXRoleDesiredRun     MSIXRoleDesired = "run"
	MSIXRoleDesiredStop    MSIXRoleDesired = "stop"
	MSIXRoleDesiredRemoved MSIXRoleDesired = "removed"
)

type MSIXRoleControl struct {
	Schema            int             `json:"schema"`
	PackageFamilyName string          `json:"package_family_name"`
	Kind              Kind            `json:"kind"`
	Seq               uint64          `json:"seq"`
	Desired           MSIXRoleDesired `json:"desired"`
	Reason            string          `json:"reason,omitempty"`
	UpdatedAt         time.Time       `json:"updated_at,omitzero"`
}

type MSIXSupervisorPhase string

const (
	MSIXSupervisorStarting          MSIXSupervisorPhase = "starting"
	MSIXSupervisorRunning           MSIXSupervisorPhase = "running"
	MSIXSupervisorBackoff           MSIXSupervisorPhase = "backoff"
	MSIXSupervisorStopped           MSIXSupervisorPhase = "stopped"
	MSIXSupervisorCrashLimitReached MSIXSupervisorPhase = "crash_limit_reached"
	MSIXSupervisorConflictUnmanaged MSIXSupervisorPhase = "conflict_unmanaged"
	MSIXSupervisorConfigInvalid     MSIXSupervisorPhase = "config_invalid"
)

type MSIXSupervisorState struct {
	Schema                 int                 `json:"schema"`
	PackageFamilyName      string              `json:"package_family_name"`
	PackageFullName        string              `json:"package_full_name,omitempty"`
	Kind                   Kind                `json:"kind"`
	Seq                    uint64              `json:"seq"`
	SupervisorPID          int                 `json:"supervisor_pid,omitzero"`
	ChildPID               int                 `json:"child_pid,omitzero"`
	Phase                  MSIXSupervisorPhase `json:"phase"`
	ConsecutiveFailures    int                 `json:"consecutive_failures,omitzero"`
	MaxConsecutiveFailures int                 `json:"max_consecutive_failures,omitzero"`
	TotalRestarts          int                 `json:"total_restarts,omitzero"`
	LastExitCode           int                 `json:"last_exit_code,omitzero"`
	LastExitValid          bool                `json:"last_exit_valid,omitzero"`
	LastError              string              `json:"last_error,omitempty"`
	StopReason             string              `json:"stop_reason,omitempty"`
	StartedAt              time.Time           `json:"started_at,omitzero"`
	LastChildStartAt       time.Time           `json:"last_child_start_at,omitzero"`
	LastExitAt             time.Time           `json:"last_exit_at,omitzero"`
	NextRetryAt            time.Time           `json:"next_retry_at,omitzero"`
	UpdatedAt              time.Time           `json:"updated_at,omitzero"`
}

type MSIXProcessStatus struct {
	Running   bool   `json:"running"`
	Managed   bool   `json:"managed"`
	MSIXOwner string `json:"msix_owner,omitempty"`
	PID       int    `json:"pid,omitzero"`
	Error     string `json:"error,omitempty"`
}

func isOwnedByMSIX(pfn string, ps MSIXProcessStatus) bool {
	return ps.Running && ps.Managed && pfn != "" && ps.MSIXOwner == pfn
}

type MSIXRoleRuntime struct {
	Probe func(ctx context.Context, spec Spec) (MSIXProcessStatus, error)
	Stop  func(ctx context.Context, spec Spec) error
}

type MSIXRoleStatus struct {
	Kind                 Kind                 `json:"kind"`
	PackageFamilyName    string               `json:"package_family_name"`
	Location             string               `json:"location"`
	Registered           bool                 `json:"registered"`
	Server               *MSIXServerConfig    `json:"server,omitempty"`
	Worker               *MSIXWorkerConfig    `json:"worker,omitempty"`
	Spec                 *Spec                `json:"spec,omitempty"`
	ConfigError          string               `json:"config_error,omitempty"`
	StartupTaskID        string               `json:"startup_task_id"`
	StartupState         MSIXStartupState     `json:"startup_state"`
	StartupError         string               `json:"startup_error,omitempty"`
	LoginStartAllowed    bool                 `json:"login_start_allowed"`
	StartupBlockedReason string               `json:"startup_blocked_reason,omitempty"`
	StartupSynced        bool                 `json:"startup_synced"`
	SupervisorRunning    bool                 `json:"supervisor_running"`
	Supervisor           *MSIXSupervisorState `json:"supervisor,omitempty"`
	Running              bool                 `json:"running"`
	Managed              bool                 `json:"managed"`
	PID                  int                  `json:"pid,omitzero"`
	ProcessError         string               `json:"process_error,omitempty"`
}

type MSIXInstallResult struct {
	Kind          Kind             `json:"kind"`
	Location      string           `json:"location"`
	Changed       bool             `json:"changed"`
	Restarted     bool             `json:"restarted,omitzero"`
	Spec          Spec             `json:"spec"`
	StartupState  MSIXStartupState `json:"startup_state"`
	StartupSynced bool             `json:"startup_synced"`
	Started       bool             `json:"started"`
}

type MSIXRemoveResult struct {
	Kind            Kind             `json:"kind"`
	Location        string           `json:"location"`
	Removed         bool             `json:"removed"`
	OtherRoleActive bool             `json:"other_role_active"`
	StartupState    MSIXStartupState `json:"startup_state"`
	StartupSynced   bool             `json:"startup_synced"`
	Stopped         bool             `json:"stopped"`
}

type MSIXStartupRoleOutcome struct {
	Kind           Kind   `json:"kind"`
	Started        bool   `json:"started"`
	AlreadyRunning bool   `json:"already_running"`
	Error          string `json:"error,omitempty"`
}

type MSIXStartupReport struct {
	PackageFamilyName string                   `json:"package_family_name"`
	Location          string                   `json:"location"`
	Configured        bool                     `json:"configured"`
	Roles             []MSIXStartupRoleOutcome `json:"roles,omitempty"`
}
