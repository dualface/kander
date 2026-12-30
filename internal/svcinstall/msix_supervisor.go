package svcinstall

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/process"
)

const (
	defaultMSIXInitialBackoff         = time.Second
	defaultMSIXMaxBackoff             = 30 * time.Second
	defaultMSIXMaxConsecutiveFailures = 5
	defaultMSIXStableUptime           = 60 * time.Second
	defaultMSIXControlPollInterval    = 50 * time.Millisecond
	defaultMSIXRunningPollInterval    = 500 * time.Millisecond
	defaultMSIXGracefulStopTimeout    = 10 * time.Second
)

type MSIXBackoffPolicy struct {
	InitialBackoff         time.Duration
	MaxBackoff             time.Duration
	MaxConsecutiveFailures int
	StableUptime           time.Duration
	ControlPollInterval    time.Duration
	RunningPollInterval    time.Duration
	GracefulStopTimeout    time.Duration
}

func (p MSIXBackoffPolicy) normalized() MSIXBackoffPolicy {
	if p.InitialBackoff <= 0 {
		p.InitialBackoff = defaultMSIXInitialBackoff
	}
	if p.MaxBackoff <= 0 {
		p.MaxBackoff = defaultMSIXMaxBackoff
	}
	if p.MaxBackoff < p.InitialBackoff {
		p.MaxBackoff = p.InitialBackoff
	}
	if p.MaxConsecutiveFailures <= 0 {
		p.MaxConsecutiveFailures = defaultMSIXMaxConsecutiveFailures
	}
	if p.StableUptime <= 0 {
		p.StableUptime = defaultMSIXStableUptime
	}
	if p.ControlPollInterval <= 0 {
		p.ControlPollInterval = defaultMSIXControlPollInterval
	}
	if p.RunningPollInterval <= 0 {
		p.RunningPollInterval = defaultMSIXRunningPollInterval
	}
	if p.RunningPollInterval < p.ControlPollInterval {
		p.RunningPollInterval = p.ControlPollInterval
	}
	if p.GracefulStopTimeout <= 0 {
		p.GracefulStopTimeout = defaultMSIXGracefulStopTimeout
	}
	return p
}

func computeMSIXBackoff(initial, maxDelay time.Duration, failureCount int) time.Duration {
	if failureCount <= 1 {
		return min(initial, maxDelay)
	}
	delay := initial
	for range failureCount - 1 {
		if delay >= maxDelay/2 {
			return maxDelay
		}
		delay *= 2
	}
	return min(delay, maxDelay)
}

type MSIXChildProcess interface {
	PID() int
	Wait() (exitCode int, err error)
	Terminate() error
}

type MSIXChildStarter func(ctx context.Context, spec Spec) (MSIXChildProcess, error)

type execMSIXChild struct {
	cmd *exec.Cmd
}

func (c *execMSIXChild) PID() int {
	if c.cmd == nil || c.cmd.Process == nil {
		return 0
	}
	return c.cmd.Process.Pid
}

func (c *execMSIXChild) Wait() (int, error) {
	err := c.cmd.Wait()
	if err == nil {
		return 0, nil
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return exitErr.ExitCode(), err
	}
	return -1, err
}

func (c *execMSIXChild) Terminate() error {
	if c.cmd == nil || c.cmd.Process == nil {
		return nil
	}
	err := c.cmd.Process.Kill()
	if errors.Is(err, os.ErrProcessDone) {
		return nil
	}
	return err
}

func msixChildEnvironment(base []string, foldCase bool, clientHome, pfn string) []string {
	filtered := base
	if clientHome != "" {
		filtered = make([]string, 0, len(base))
		for _, entry := range base {
			name, _, _ := strings.Cut(entry, "=")
			same := name == config.EnvClientHome
			if foldCase {
				same = strings.EqualFold(name, config.EnvClientHome)
			}
			if same {
				continue
			}
			filtered = append(filtered, entry)
		}
	}
	extra := []string{process.EnvManaged + "=1"}
	if pfn != "" {
		extra = append(extra, process.EnvMSIXOwner+"="+pfn)
	}
	if clientHome != "" {
		extra = append(extra, config.EnvClientHome+"="+clientHome)
	}
	return process.DaemonEnvironmentOf(filtered, extra...)
}

func startMSIXChildProcess(_ context.Context, spec Spec, pfn string) (MSIXChildProcess, error) {
	if err := os.MkdirAll(filepath.Dir(spec.WorkDir), 0o700); err != nil {
		return nil, err
	}
	if err := fs.EnsurePrivateDirectory(filepath.Dir(spec.WorkDir), spec.WorkDir, true); err != nil {
		return nil, err
	}
	logDir := filepath.Dir(spec.LogPath)
	if err := os.MkdirAll(filepath.Dir(logDir), 0o700); err != nil {
		return nil, err
	}
	if err := fs.EnsurePrivateDirectory(filepath.Dir(logDir), logDir, true); err != nil {
		return nil, err
	}
	logFile, err := fs.OpenAppendFile(logDir, spec.LogPath)
	if err != nil {
		return nil, err
	}
	cmd := process.Command(spec.Executable, spec.Args...)
	cmd.Dir = spec.WorkDir
	cmd.Stdout = logFile.File
	cmd.Stderr = logFile.File
	cmd.Env = msixChildEnvironment(os.Environ(), runtime.GOOS == "windows", spec.ClientHome, pfn)
	process.Detach(cmd)
	if err := cmd.Start(); err != nil {
		_ = logFile.Close()
		return nil, err
	}
	_ = logFile.Close()
	return &execMSIXChild{cmd: cmd}, nil
}

func (m *MSIXManager) SuperviseRole(ctx context.Context, kind Kind, expectedSeq uint64) error {
	if _, ok := ParseKind(string(kind)); !ok {
		return &MSIXConfigError{Reason: fmt.Sprintf("unknown service role %q", kind)}
	}
	pfn, dir, err := m.ensureStateDir()
	if err != nil {
		return err
	}
	lockFile, err := fs.OpenLockFile(dir, filepath.Join(dir, msixSupervisorLockName(kind)))
	if err != nil {
		return err
	}
	defer lockFile.Close()
	lockCtx, lockCancel := context.WithTimeout(ctx, 150*time.Millisecond)
	lock, err := fs.LockExclusiveContext(lockCtx, lockFile)
	lockCancel()
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
			return nil
		}
		if errors.Is(err, context.Canceled) && ctx.Err() != nil {
			return nil
		}
		return err
	}
	defer lock.Unlock()

	policy := m.Backoff.normalized()
	fullName, _ := m.packageFullName()
	activeSeq, stopReason, shouldStop, err := m.resolveSupervisorStartSeq(ctx, dir, pfn, kind, expectedSeq)
	if err != nil {
		appendMSIXStartupLog(dir, m.now(), "supervisor_config_error", map[string]any{"role": kind, "error": err.Error()})
		return err
	}
	if shouldStop {
		appendMSIXStartupLog(dir, m.now(), "supervisor_aborted_before_start", map[string]any{"role": kind, "reason": stopReason, "expected_seq": expectedSeq})
		return nil
	}

	state := MSIXSupervisorState{
		Schema:                 MSIXSupervisorStateSchema,
		PackageFamilyName:      pfn,
		PackageFullName:        fullName,
		Kind:                   kind,
		Seq:                    activeSeq,
		SupervisorPID:          os.Getpid(),
		Phase:                  MSIXSupervisorStarting,
		MaxConsecutiveFailures: policy.MaxConsecutiveFailures,
		StartedAt:              m.now().UTC(),
	}
	saveState := func() {
		state.UpdatedAt = m.now().UTC()
		_ = writeMSIXJSON(m.WriteStoreFile, dir, msixSupervisorStateFileName(kind), state)
	}
	saveState()

	consecutiveFailures := 0
	for {
		spec, stopReason, shouldStop, err := m.prepareRoleLaunch(ctx, dir, pfn, kind, activeSeq)
		if err != nil {
			state.Phase = MSIXSupervisorConfigInvalid
			state.ChildPID = 0
			state.LastError = err.Error()
			state.StopReason = "config_invalid"
			saveState()
			appendMSIXStartupLog(dir, m.now(), "supervisor_config_invalid", map[string]any{"role": kind, "error": err.Error()})
			return err
		}
		if shouldStop {
			state.Phase = MSIXSupervisorStopped
			state.ChildPID = 0
			state.NextRetryAt = time.Time{}
			state.StopReason = stopReason
			saveState()
			appendMSIXStartupLog(dir, m.now(), "supervisor_stopped", map[string]any{"role": kind, "reason": stopReason})
			return nil
		}

		if rt, ok := m.roleRuntime(kind); ok && rt.Probe != nil {
			probeCtx, probeCancel := context.WithTimeout(ctx, 3*time.Second)
			ps, probeErr := rt.Probe(probeCtx, spec)
			probeCancel()
			if probeErr == nil && ps.Running {
				if !isOwnedByMSIX(pfn, ps) {
					conflict := &MSIXUnmanagedConflictError{Kind: kind, PID: ps.PID}
					state.Phase = MSIXSupervisorConflictUnmanaged
					state.ChildPID = 0
					state.LastError = conflict.Error()
					state.StopReason = "conflict_unmanaged"
					saveState()
					appendMSIXStartupLog(dir, m.now(), "supervisor_unmanaged_conflict", map[string]any{"role": kind, "pid": ps.PID})
					return conflict
				}
				state.Phase = MSIXSupervisorStopped
				state.ChildPID = ps.PID
				state.StopReason = "already_running_managed"
				saveState()
				appendMSIXStartupLog(dir, m.now(), "supervisor_existing_managed", map[string]any{"role": kind, "pid": ps.PID})
				return nil
			}
		}

		childStartedAt := m.now().UTC()
		state.Phase = MSIXSupervisorRunning
		state.LastChildStartAt = childStartedAt
		state.NextRetryAt = time.Time{}
		state.LastError = ""
		saveState()

		starter := m.ChildStarter
		if starter == nil {
			starter = func(ctx context.Context, s Spec) (MSIXChildProcess, error) {
				return startMSIXChildProcess(ctx, s, pfn)
			}
		}
		child, startErr := starter(ctx, spec)
		if startErr != nil {
			if reason, stopped := m.checkStopRequested(ctx, dir, pfn, kind, activeSeq); stopped {
				state.Phase = MSIXSupervisorStopped
				state.ChildPID = 0
				state.NextRetryAt = time.Time{}
				state.StopReason = reason
				saveState()
				return nil
			}
			consecutiveFailures++
			state.ChildPID = 0
			state.ConsecutiveFailures = consecutiveFailures
			state.LastExitCode = -1
			state.LastExitValid = false
			state.LastExitAt = m.now().UTC()
			state.LastError = startErr.Error()
			if consecutiveFailures >= policy.MaxConsecutiveFailures {
				state.Phase = MSIXSupervisorCrashLimitReached
				state.StopReason = "crash_limit_reached"
				saveState()
				appendMSIXStartupLog(dir, m.now(), "supervisor_crash_limit_reached", map[string]any{"role": kind, "failures": consecutiveFailures, "error": startErr.Error()})
				return &MSIXCrashLimitError{Kind: kind, ConsecutiveFailures: consecutiveFailures, LastExitCode: -1, LastError: startErr.Error()}
			}
			delay := computeMSIXBackoff(policy.InitialBackoff, policy.MaxBackoff, consecutiveFailures)
			state.TotalRestarts++
			state.Phase = MSIXSupervisorBackoff
			state.NextRetryAt = m.now().UTC().Add(delay)
			saveState()
			appendMSIXStartupLog(dir, m.now(), "supervisor_start_retry", map[string]any{"role": kind, "failures": consecutiveFailures, "backoff_ms": delay.Milliseconds(), "error": startErr.Error()})
			if reason, stopped := m.waitBackoff(ctx, dir, pfn, kind, activeSeq, delay, policy.ControlPollInterval); stopped {
				state.Phase = MSIXSupervisorStopped
				state.NextRetryAt = time.Time{}
				state.StopReason = reason
				saveState()
				appendMSIXStartupLog(dir, m.now(), "supervisor_backoff_cancelled", map[string]any{"role": kind, "reason": reason})
				return nil
			}
			continue
		}

		childPID := child.PID()
		state.ChildPID = childPID
		saveState()
		appendMSIXStartupLog(dir, m.now(), "supervisor_child_started", map[string]any{"role": kind, "pid": childPID, "restarts": state.TotalRestarts})

		childDone := make(chan struct{})
		var stopObserved atomic.Bool
		var stopReasonAtomic atomic.Value
		var wg sync.WaitGroup
		wg.Go(func() {
			m.watchRunningChild(ctx, dir, pfn, kind, activeSeq, spec, child, childDone, policy, &stopObserved, &stopReasonAtomic)
		})

		exitCode, waitErr := child.Wait()
		close(childDone)
		wg.Wait()

		exitedAt := m.now().UTC()
		state.ChildPID = 0
		state.LastExitCode = exitCode
		state.LastExitValid = true
		state.LastExitAt = exitedAt

		if stopObserved.Load() {
			reason, _ := stopReasonAtomic.Load().(string)
			state.Phase = MSIXSupervisorStopped
			state.NextRetryAt = time.Time{}
			state.StopReason = cmp.Or(reason, "stop")
			saveState()
			appendMSIXStartupLog(dir, m.now(), "supervisor_child_stopped", map[string]any{"role": kind, "pid": childPID, "exit_code": exitCode, "reason": state.StopReason})
			return nil
		}
		if reason, stopped := m.checkStopRequested(ctx, dir, pfn, kind, activeSeq); stopped {
			state.Phase = MSIXSupervisorStopped
			state.NextRetryAt = time.Time{}
			state.StopReason = reason
			saveState()
			appendMSIXStartupLog(dir, m.now(), "supervisor_child_stopped", map[string]any{"role": kind, "pid": childPID, "exit_code": exitCode, "reason": reason})
			return nil
		}

		if waitErr == nil && exitCode == 0 {
			state.Phase = MSIXSupervisorStopped
			state.StopReason = "normal_exit"
			conflictPID := 0
			if rt, ok := m.roleRuntime(kind); ok && rt.Probe != nil {
				probeCtx, probeCancel := context.WithTimeout(ctx, 3*time.Second)
				ps, probeErr := rt.Probe(probeCtx, spec)
				probeCancel()
				if probeErr == nil && ps.Running {
					if isOwnedByMSIX(pfn, ps) && ps.PID != childPID {
						state.StopReason = "handover"
					} else if !isOwnedByMSIX(pfn, ps) {
						state.Phase = MSIXSupervisorConflictUnmanaged
						state.StopReason = "conflict_unmanaged"
						state.LastError = (&MSIXUnmanagedConflictError{Kind: kind, PID: ps.PID}).Error()
						conflictPID = ps.PID
					}
				}
			}
			saveState()
			appendMSIXStartupLog(dir, m.now(), "supervisor_child_exited_cleanly", map[string]any{"role": kind, "pid": childPID, "reason": state.StopReason})
			if state.Phase == MSIXSupervisorConflictUnmanaged {
				return &MSIXUnmanagedConflictError{Kind: kind, PID: conflictPID}
			}
			return nil
		}

		if rt, ok := m.roleRuntime(kind); ok && rt.Probe != nil {
			probeCtx, probeCancel := context.WithTimeout(ctx, 3*time.Second)
			ps, probeErr := rt.Probe(probeCtx, spec)
			probeCancel()
			if probeErr == nil && ps.Running && !isOwnedByMSIX(pfn, ps) {
				conflict := &MSIXUnmanagedConflictError{Kind: kind, PID: ps.PID}
				state.Phase = MSIXSupervisorConflictUnmanaged
				state.StopReason = "conflict_unmanaged"
				state.LastError = conflict.Error()
				saveState()
				appendMSIXStartupLog(dir, m.now(), "supervisor_unmanaged_conflict", map[string]any{"role": kind, "pid": ps.PID, "exit_code": exitCode})
				return conflict
			}
		}

		if exitedAt.Sub(childStartedAt) >= policy.StableUptime {
			consecutiveFailures = 0
		}
		consecutiveFailures++
		state.ConsecutiveFailures = consecutiveFailures
		if waitErr != nil {
			state.LastError = waitErr.Error()
		} else {
			state.LastError = fmt.Sprintf("exited with code %d", exitCode)
		}
		if consecutiveFailures >= policy.MaxConsecutiveFailures {
			state.Phase = MSIXSupervisorCrashLimitReached
			state.StopReason = "crash_limit_reached"
			saveState()
			appendMSIXStartupLog(dir, m.now(), "supervisor_crash_limit_reached", map[string]any{
				"role":      kind,
				"pid":       childPID,
				"exit_code": exitCode,
				"failures":  consecutiveFailures,
				"restarts":  state.TotalRestarts,
				"error":     state.LastError,
			})
			return &MSIXCrashLimitError{
				Kind:                kind,
				ConsecutiveFailures: consecutiveFailures,
				LastExitCode:        exitCode,
				LastError:           state.LastError,
			}
		}

		delay := computeMSIXBackoff(policy.InitialBackoff, policy.MaxBackoff, consecutiveFailures)
		state.TotalRestarts++
		state.Phase = MSIXSupervisorBackoff
		state.NextRetryAt = exitedAt.Add(delay)
		saveState()
		appendMSIXStartupLog(dir, m.now(), "supervisor_child_crashed", map[string]any{
			"role":       kind,
			"pid":        childPID,
			"exit_code":  exitCode,
			"failures":   consecutiveFailures,
			"restarts":   state.TotalRestarts,
			"backoff_ms": delay.Milliseconds(),
			"error":      state.LastError,
		})

		if reason, stopped := m.waitBackoff(ctx, dir, pfn, kind, activeSeq, delay, policy.ControlPollInterval); stopped {
			state.Phase = MSIXSupervisorStopped
			state.NextRetryAt = time.Time{}
			state.StopReason = reason
			saveState()
			appendMSIXStartupLog(dir, m.now(), "supervisor_backoff_cancelled", map[string]any{"role": kind, "reason": reason})
			return nil
		}
	}
}

func (m *MSIXManager) resolveSupervisorStartSeq(ctx context.Context, dir, pfn string, kind Kind, expectedSeq uint64) (uint64, string, bool, error) {
	var (
		activeSeq  uint64
		stopReason string
		shouldStop bool
	)
	err := m.withStoreLock(ctx, dir, func() error {
		ctrl, found, err := readMSIXControlFile(dir, pfn, kind)
		if err != nil {
			return err
		}
		if expectedSeq > 0 {
			if found && (ctrl.Seq > expectedSeq || ctrl.Desired != MSIXRoleDesiredRun) {
				shouldStop = true
				stopReason = cmp.Or(ctrl.Reason, string(ctrl.Desired), "superseded")
				return nil
			}
			activeSeq = expectedSeq
			return nil
		}
		if found {
			if ctrl.Desired != MSIXRoleDesiredRun {
				shouldStop = true
				stopReason = cmp.Or(ctrl.Reason, string(ctrl.Desired))
				return nil
			}
			activeSeq = ctrl.Seq
		}
		return nil
	})
	return activeSeq, stopReason, shouldStop, err
}

func (m *MSIXManager) prepareRoleLaunch(ctx context.Context, dir, pfn string, kind Kind, activeSeq uint64) (Spec, string, bool, error) {
	var (
		spec       Spec
		stopReason string
		shouldStop bool
	)
	err := m.withStoreLock(ctx, dir, func() error {
		if ctx.Err() != nil {
			shouldStop = true
			stopReason = "canceled"
			return nil
		}
		ctrl, found, err := readMSIXControlFile(dir, pfn, kind)
		if err != nil {
			return err
		}
		if found {
			if ctrl.Desired != MSIXRoleDesiredRun {
				shouldStop = true
				stopReason = cmp.Or(ctrl.Reason, string(ctrl.Desired))
				return nil
			}
			if activeSeq > 0 && ctrl.Seq != activeSeq {
				shouldStop = true
				stopReason = "superseded"
				return nil
			}
		}
		store, exists, err := readMSIXStoreFile(dir, pfn, m.taskID())
		if err != nil {
			return err
		}
		if !exists || !store.Roles.Has(kind) {
			shouldStop = true
			stopReason = "removed"
			return nil
		}
		exe, err := m.executable()
		if err != nil {
			return err
		}
		defaultHome, err := m.defaultClientHome()
		if err != nil {
			return err
		}
		built, ok, err := BuildMSIXRoleSpec(kind, store.Roles, exe, defaultHome)
		if err != nil {
			return err
		}
		if !ok {
			shouldStop = true
			stopReason = "removed"
			return nil
		}
		spec = built
		return nil
	})
	return spec, stopReason, shouldStop, err
}

var (
	msixCheckControlReader = readMSIXControlFile
	msixCheckStoreReader   = readMSIXStoreFile
)

func (m *MSIXManager) checkStopRequested(ctx context.Context, dir, pfn string, kind Kind, activeSeq uint64) (string, bool) {
	if ctx.Err() != nil {
		return "canceled", true
	}
	ctrl, found, err := msixCheckControlReader(dir, pfn, kind)
	if err == nil && found {
		if ctrl.Desired != MSIXRoleDesiredRun {
			return cmp.Or(ctrl.Reason, string(ctrl.Desired)), true
		}
		if activeSeq > 0 && ctrl.Seq != activeSeq {
			return "superseded", true
		}
	}
	store, exists, err := msixCheckStoreReader(dir, pfn, m.taskID())
	if err == nil && (!exists || !store.Roles.Has(kind)) {
		return "removed", true
	}
	return "", false
}

func (m *MSIXManager) watchRunningChild(
	ctx context.Context,
	dir, pfn string,
	kind Kind,
	activeSeq uint64,
	spec Spec,
	child MSIXChildProcess,
	childDone <-chan struct{},
	policy MSIXBackoffPolicy,
	stopObserved *atomic.Bool,
	stopReasonAtomic *atomic.Value,
) {
	triggerStop := func(reason string) {
		stopObserved.Store(true)
		stopReasonAtomic.Store(reason)
		if rt, ok := m.roleRuntime(kind); ok && rt.Stop != nil {
			canProtocolStop := true
			if rt.Probe != nil {
				probeCtx, probeCancel := context.WithTimeout(context.Background(), 2*time.Second)
				ps, probeErr := rt.Probe(probeCtx, spec)
				probeCancel()
				if probeErr != nil || (ps.Running && !isOwnedByMSIX(pfn, ps)) {
					canProtocolStop = false
				}
			}
			if canProtocolStop {
				deadline := time.Now().Add(policy.GracefulStopTimeout)
				stopCtx, cancel := context.WithDeadline(context.Background(), deadline)
				stopDone := make(chan struct{})
				var stopWG sync.WaitGroup
				stopWG.Go(func() {
					select {
					case <-childDone:
						cancel()
					case <-stopDone:
					}
				})
				stopErr := rt.Stop(stopCtx, spec)
				close(stopDone)
				stopWG.Wait()
				cancel()
				if stopErr == nil {
					if remaining := time.Until(deadline); remaining > 0 {
						timer := time.NewTimer(remaining)
						defer timer.Stop()
						select {
						case <-childDone:
							return
						case <-timer.C:
						}
					}
				}
			}
		}
		select {
		case <-childDone:
			return
		default:
			_ = child.Terminate()
		}
	}

	if reason, stopped := m.checkStopRequested(ctx, dir, pfn, kind, activeSeq); stopped {
		triggerStop(reason)
		return
	}
	ticker := time.NewTicker(policy.RunningPollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-childDone:
			return
		case <-ctx.Done():
			triggerStop("canceled")
			return
		case <-ticker.C:
			if reason, stopped := m.checkStopRequested(ctx, dir, pfn, kind, activeSeq); stopped {
				triggerStop(reason)
				return
			}
		}
	}
}

func (m *MSIXManager) waitBackoff(ctx context.Context, dir, pfn string, kind Kind, activeSeq uint64, delay, poll time.Duration) (string, bool) {
	if reason, stopped := m.checkStopRequested(ctx, dir, pfn, kind, activeSeq); stopped {
		return reason, true
	}
	if m.Sleep != nil {
		if err := m.Sleep(ctx, delay); err != nil {
			return "canceled", true
		}
		return m.checkStopRequested(ctx, dir, pfn, kind, activeSeq)
	}
	deadline := m.now().Add(delay)
	for {
		if reason, stopped := m.checkStopRequested(ctx, dir, pfn, kind, activeSeq); stopped {
			return reason, true
		}
		remaining := deadline.Sub(m.now())
		if remaining <= 0 {
			return "", false
		}
		step := min(remaining, poll)
		timer := time.NewTimer(step)
		select {
		case <-ctx.Done():
			timer.Stop()
			return "canceled", true
		case <-timer.C:
		}
	}
}
