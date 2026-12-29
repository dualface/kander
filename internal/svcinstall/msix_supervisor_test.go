package svcinstall

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type fakeChild struct {
	pid      int
	exitCode int
	exitErr  error
	release  chan struct{}
	once     sync.Once
	killed   atomic.Bool
}

func newFakeChild(pid, exitCode int, exitErr error, immediate bool) *fakeChild {
	c := &fakeChild{
		pid:      pid,
		exitCode: exitCode,
		exitErr:  exitErr,
		release:  make(chan struct{}),
	}
	if immediate {
		close(c.release)
	}
	return c
}

func (c *fakeChild) PID() int { return c.pid }

func (c *fakeChild) Wait() (int, error) {
	<-c.release
	return c.exitCode, c.exitErr
}

func (c *fakeChild) Finish(code int, err error) {
	c.once.Do(func() {
		c.exitCode = code
		c.exitErr = err
		close(c.release)
	})
}

func (c *fakeChild) Terminate() error {
	c.killed.Store(true)
	c.Finish(1, errors.New("terminated"))
	return nil
}

func TestMSIXSupervisorBoundedBackoffCrashLimitAndDiagnostics(t *testing.T) {
	api := &fakeStartupAPI{state: MSIXStartupDisabled}
	exe := filepath.Join(t.TempDir(), "kander.exe")
	mgr, root := newTestMSIXManager(t, "Kander.LocalTest_abc123", exe, api)
	mgr.Backoff = MSIXBackoffPolicy{
		InitialBackoff:         10 * time.Millisecond,
		MaxBackoff:             25 * time.Millisecond,
		MaxConsecutiveFailures: 4,
		StableUptime:           time.Minute,
		ControlPollInterval:    5 * time.Millisecond,
		GracefulStopTimeout:    50 * time.Millisecond,
	}
	_, wrkCfg := sampleMSIXConfigs(t)
	if _, err := mgr.InstallWorker(t.Context(), wrkCfg, false); err != nil {
		t.Fatal(err)
	}

	var (
		starts  int
		sleeps  []time.Duration
		nowTime = time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	)
	mgr.Now = func() time.Time { return nowTime }
	mgr.Sleep = func(_ context.Context, d time.Duration) error {
		sleeps = append(sleeps, d)
		nowTime = nowTime.Add(d)
		return nil
	}
	mgr.ChildStarter = func(_ context.Context, spec Spec) (MSIXChildProcess, error) {
		starts++
		nowTime = nowTime.Add(time.Second)
		return newFakeChild(1000+starts, 2, errors.New("exit status 2"), true), nil
	}

	err := mgr.SuperviseRole(t.Context(), KindWorker, 0)
	var limitErr *MSIXCrashLimitError
	if !errors.As(err, &limitErr) || limitErr.ConsecutiveFailures != 4 || limitErr.LastExitCode != 2 {
		t.Fatalf("expected MSIXCrashLimitError(4, exit 2), got %v", err)
	}
	if starts != 4 {
		t.Fatalf("starts=%d want 4", starts)
	}
	wantSleeps := []time.Duration{10 * time.Millisecond, 20 * time.Millisecond, 25 * time.Millisecond}
	if !slices.Equal(sleeps, wantSleeps) {
		t.Fatalf("backoff sleeps=%v want %v", sleeps, wantSleeps)
	}

	st, err := mgr.InspectRole(t.Context(), KindWorker)
	if err != nil || st.Supervisor == nil {
		t.Fatalf("inspect after crash limit: %+v %v", st, err)
	}
	if st.SupervisorRunning || st.Supervisor.Phase != MSIXSupervisorCrashLimitReached || st.Supervisor.ConsecutiveFailures != 4 || st.Supervisor.TotalRestarts != 3 {
		t.Fatalf("unexpected supervisor diagnostics: running=%v state=%+v", st.SupervisorRunning, st.Supervisor)
	}
	logRaw, err := os.ReadFile(filepath.Join(root, "Kander.LocalTest_abc123", msixStartupLogName))
	if err != nil || !strings.Contains(string(logRaw), "supervisor_crash_limit_reached") {
		t.Fatalf("startup.log missing crash limit record: %v\n%s", err, string(logRaw))
	}
}

func TestMSIXSupervisorResetsFailuresAfterStableUptime(t *testing.T) {
	api := &fakeStartupAPI{state: MSIXStartupDisabled}
	exe := filepath.Join(t.TempDir(), "kander.exe")
	mgr, _ := newTestMSIXManager(t, "Kander.LocalTest_abc123", exe, api)
	mgr.Backoff = MSIXBackoffPolicy{
		InitialBackoff:         10 * time.Millisecond,
		MaxBackoff:             40 * time.Millisecond,
		MaxConsecutiveFailures: 2,
		StableUptime:           30 * time.Second,
		ControlPollInterval:    5 * time.Millisecond,
	}
	_, wrkCfg := sampleMSIXConfigs(t)
	if _, err := mgr.InstallWorker(t.Context(), wrkCfg, false); err != nil {
		t.Fatal(err)
	}

	nowTime := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	var starts int
	mgr.Now = func() time.Time { return nowTime }
	mgr.Sleep = func(_ context.Context, d time.Duration) error {
		nowTime = nowTime.Add(d)
		return nil
	}
	mgr.ChildStarter = func(_ context.Context, _ Spec) (MSIXChildProcess, error) {
		starts++
		switch starts {
		case 1:
			nowTime = nowTime.Add(5 * time.Second)
			return newFakeChild(101, 1, errors.New("crash 1"), true), nil
		case 2:
			nowTime = nowTime.Add(45 * time.Second)
			return newFakeChild(102, 1, errors.New("crash after stable"), true), nil
		default:
			return newFakeChild(103, 0, nil, true), nil
		}
	}

	if err := mgr.SuperviseRole(t.Context(), KindWorker, 0); err != nil {
		t.Fatalf("expected recovery after stable uptime reset, got %v", err)
	}
	if starts != 3 {
		t.Fatalf("starts=%d want 3", starts)
	}
	st, err := mgr.InspectRole(t.Context(), KindWorker)
	if err != nil || st.Supervisor == nil || st.Supervisor.StopReason != "normal_exit" {
		t.Fatalf("unexpected state: %+v %v", st, err)
	}
}

func TestMSIXSupervisorNormalExitAndHandoverDoNotRestart(t *testing.T) {
	for _, tc := range []struct {
		name         string
		probe        MSIXProcessStatus
		wantPhase    MSIXSupervisorPhase
		wantReason   string
		wantConflict bool
	}{
		{"normal exit", MSIXProcessStatus{}, MSIXSupervisorStopped, "normal_exit", false},
		{"managed handover", MSIXProcessStatus{Running: true, Managed: true, MSIXOwner: "Kander.LocalTest_abc123", PID: 9999}, MSIXSupervisorStopped, "handover", false},
		{"foreign managed instance", MSIXProcessStatus{Running: true, Managed: true, PID: 9999}, MSIXSupervisorConflictUnmanaged, "conflict_unmanaged", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			api := &fakeStartupAPI{state: MSIXStartupDisabled}
			exe := filepath.Join(t.TempDir(), "kander.exe")
			mgr, _ := newTestMSIXManager(t, "Kander.LocalTest_abc123", exe, api)
			_, wrkCfg := sampleMSIXConfigs(t)
			if _, err := mgr.InstallWorker(t.Context(), wrkCfg, false); err != nil {
				t.Fatal(err)
			}
			var starts, probeCalls int
			mgr.Runtime = map[Kind]MSIXRoleRuntime{
				KindWorker: {
					Probe: func(context.Context, Spec) (MSIXProcessStatus, error) {
						probeCalls++
						if probeCalls == 1 {
							return MSIXProcessStatus{}, nil
						}
						return tc.probe, nil
					},
				},
			}
			mgr.ChildStarter = func(context.Context, Spec) (MSIXChildProcess, error) {
				starts++
				return newFakeChild(2000, 0, nil, true), nil
			}
			err := mgr.SuperviseRole(t.Context(), KindWorker, 0)
			if tc.wantConflict {
				var conflict *MSIXUnmanagedConflictError
				if !errors.As(err, &conflict) || conflict.PID != 9999 {
					t.Fatalf("expected MSIXUnmanagedConflictError(9999), got %v", err)
				}
			} else if err != nil {
				t.Fatal(err)
			}
			if starts != 1 {
				t.Fatalf("starts=%d want 1", starts)
			}
			st, err := mgr.InspectRole(t.Context(), KindWorker)
			if err != nil || st.Supervisor == nil || st.Supervisor.Phase != tc.wantPhase || st.Supervisor.StopReason != tc.wantReason {
				t.Fatalf("state=%+v err=%v", st.Supervisor, err)
			}
		})
	}
}

func TestMSIXSupervisorStopAndRemoveDuringBackoffPreventLateRetry(t *testing.T) {
	for _, action := range []string{"stop", "remove"} {
		t.Run(action, func(t *testing.T) {
			api := &fakeStartupAPI{state: MSIXStartupDisabled}
			exe := filepath.Join(t.TempDir(), "kander.exe")
			mgr, _ := newTestMSIXManager(t, "Kander.LocalTest_abc123", exe, api)
			mgr.Backoff = MSIXBackoffPolicy{
				InitialBackoff:         5 * time.Second,
				MaxBackoff:             10 * time.Second,
				MaxConsecutiveFailures: 5,
				StableUptime:           time.Minute,
				ControlPollInterval:    10 * time.Millisecond,
				GracefulStopTimeout:    50 * time.Millisecond,
			}
			_, wrkCfg := sampleMSIXConfigs(t)
			if _, err := mgr.InstallWorker(t.Context(), wrkCfg, false); err != nil {
				t.Fatal(err)
			}

			var starts atomic.Int32
			firstCrashed := make(chan struct{})
			mgr.ChildStarter = func(context.Context, Spec) (MSIXChildProcess, error) {
				n := starts.Add(1)
				if n == 1 {
					defer close(firstCrashed)
				}
				return newFakeChild(3000+int(n), 1, errors.New("boom"), true), nil
			}

			supDone := make(chan error, 1)
			go func() {
				supDone <- mgr.SuperviseRole(t.Context(), KindWorker, 0)
			}()

			<-firstCrashed
			deadline := time.Now().Add(2 * time.Second)
			for {
				st, err := mgr.InspectRole(t.Context(), KindWorker)
				if err == nil && st.SupervisorRunning && st.Supervisor != nil && st.Supervisor.Phase == MSIXSupervisorBackoff {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("supervisor did not enter backoff phase")
				}
				time.Sleep(10 * time.Millisecond)
			}

			if action == "stop" {
				stopped, err := mgr.StopRole(t.Context(), KindWorker)
				if err != nil || !stopped {
					t.Fatalf("StopRole: stopped=%v err=%v", stopped, err)
				}
			} else {
				rm, err := mgr.RemoveRole(t.Context(), KindWorker)
				if err != nil || !rm.Removed || !rm.Stopped {
					t.Fatalf("RemoveRole: %+v %v", rm, err)
				}
			}

			if err := <-supDone; err != nil {
				t.Fatalf("supervisor returned error on %s during backoff: %v", action, err)
			}
			if got := starts.Load(); got != 1 {
				t.Fatalf("late retry launched after %s during backoff: starts=%d want 1", action, got)
			}
		})
	}
}

func TestMSIXSupervisorActiveStopUsesProtocolAndDoesNotRestart(t *testing.T) {
	api := &fakeStartupAPI{state: MSIXStartupDisabled}
	exe := filepath.Join(t.TempDir(), "kander.exe")
	mgr, _ := newTestMSIXManager(t, "Kander.LocalTest_abc123", exe, api)
	srvCfg, _ := sampleMSIXConfigs(t)
	if _, err := mgr.InstallServer(t.Context(), srvCfg, false); err != nil {
		t.Fatal(err)
	}

	child := newFakeChild(4001, 0, nil, false)
	startedCh := make(chan struct{})
	var starts, protocolStops atomic.Int32

	mgr.Runtime = map[Kind]MSIXRoleRuntime{
		KindServer: {
			Probe: func(context.Context, Spec) (MSIXProcessStatus, error) {
				return MSIXProcessStatus{}, nil
			},
			Stop: func(context.Context, Spec) error {
				protocolStops.Add(1)
				child.Finish(0, nil)
				return nil
			},
		},
	}
	mgr.ChildStarter = func(context.Context, Spec) (MSIXChildProcess, error) {
		starts.Add(1)
		close(startedCh)
		return child, nil
	}

	supDone := make(chan error, 1)
	go func() {
		supDone <- mgr.SuperviseRole(t.Context(), KindServer, 0)
	}()
	<-startedCh

	stopped, err := mgr.StopRole(t.Context(), KindServer)
	if err != nil || !stopped {
		t.Fatalf("StopRole: stopped=%v err=%v", stopped, err)
	}
	if err := <-supDone; err != nil {
		t.Fatalf("supervisor error: %v", err)
	}
	if starts.Load() != 1 || protocolStops.Load() != 1 || child.killed.Load() {
		t.Fatalf("starts=%d protocolStops=%d killed=%v", starts.Load(), protocolStops.Load(), child.killed.Load())
	}
}

func TestMSIXSupervisorSingleInstanceAndUnmanagedConflict(t *testing.T) {
	t.Run("concurrent login and immediate start run only one supervisor", func(t *testing.T) {
		api := &fakeStartupAPI{state: MSIXStartupDisabled}
		exe := filepath.Join(t.TempDir(), "kander.exe")
		mgr, _ := newTestMSIXManager(t, "Kander.LocalTest_abc123", exe, api)
		_, wrkCfg := sampleMSIXConfigs(t)
		if _, err := mgr.InstallWorker(t.Context(), wrkCfg, false); err != nil {
			t.Fatal(err)
		}

		child := newFakeChild(5001, 0, nil, false)
		startedCh := make(chan struct{})
		var childStarts atomic.Int32
		mgr.ChildStarter = func(context.Context, Spec) (MSIXChildProcess, error) {
			if childStarts.Add(1) == 1 {
				close(startedCh)
			}
			return child, nil
		}

		var supWG sync.WaitGroup
		var seqsMu sync.Mutex
		var spawnedSeqs []uint64
		gate := make(chan struct{})
		mgr.SupervisorSpawner = func(ctx context.Context, _ string, kind Kind, seq uint64) error {
			seqsMu.Lock()
			spawnedSeqs = append(spawnedSeqs, seq)
			seqsMu.Unlock()
			supWG.Go(func() {
				<-gate
				_ = mgr.SuperviseRole(ctx, kind, seq)
			})
			return nil
		}

		var triggerWG sync.WaitGroup
		triggerWG.Go(func() { _, _ = mgr.StartupLogin(t.Context()) })
		triggerWG.Go(func() { _, _ = mgr.StartRole(t.Context(), KindWorker) })
		triggerWG.Wait()
		supWG.Go(func() {
			<-gate
			_ = mgr.SuperviseRole(t.Context(), KindWorker, 0)
		})
		close(gate)

		<-startedCh
		time.Sleep(40 * time.Millisecond)
		if got := childStarts.Load(); got != 1 {
			t.Fatalf("concurrent triggers started %d children, want 1", got)
		}
		seqsMu.Lock()
		for i := 1; i < len(spawnedSeqs); i++ {
			if spawnedSeqs[i] != spawnedSeqs[0] {
				t.Fatalf("concurrent run triggers produced diverging seqs %v", spawnedSeqs)
			}
		}
		seqsMu.Unlock()

		if _, err := mgr.StopRole(t.Context(), KindWorker); err != nil {
			t.Fatal(err)
		}
		supWG.Wait()
	})

	t.Run("existing unmanaged instance is not misclassified or stopped", func(t *testing.T) {
		api := &fakeStartupAPI{state: MSIXStartupDisabled}
		exe := filepath.Join(t.TempDir(), "kander.exe")
		mgr, _ := newTestMSIXManager(t, "Kander.LocalTest_abc123", exe, api)
		srvCfg, _ := sampleMSIXConfigs(t)
		if _, err := mgr.InstallServer(t.Context(), srvCfg, false); err != nil {
			t.Fatal(err)
		}

		var stopCalls, childStarts int
		mgr.Runtime = map[Kind]MSIXRoleRuntime{
			KindServer: {
				Probe: func(context.Context, Spec) (MSIXProcessStatus, error) {
					return MSIXProcessStatus{Running: true, Managed: false, PID: 7777}, nil
				},
				Stop: func(context.Context, Spec) error {
					stopCalls++
					return nil
				},
			},
		}
		mgr.ChildStarter = func(context.Context, Spec) (MSIXChildProcess, error) {
			childStarts++
			return newFakeChild(8888, 0, nil, true), nil
		}

		st, err := mgr.InspectRole(t.Context(), KindServer)
		if err != nil {
			t.Fatal(err)
		}
		if !st.Running || st.Managed || st.PID != 7777 || st.SupervisorRunning {
			t.Fatalf("unmanaged process misclassified: %+v", st)
		}

		_, startErr := mgr.StartRole(t.Context(), KindServer)
		var conflict *MSIXUnmanagedConflictError
		if !errors.As(startErr, &conflict) || conflict.PID != 7777 {
			t.Fatalf("StartRole expected MSIXUnmanagedConflictError, got %v", startErr)
		}

		supErr := mgr.SuperviseRole(t.Context(), KindServer, 0)
		if !errors.As(supErr, &conflict) || childStarts != 0 {
			t.Fatalf("SuperviseRole expected conflict without spawning child: err=%v starts=%d", supErr, childStarts)
		}

		stopped, stopErr := mgr.StopRole(t.Context(), KindServer)
		if stopErr != nil || stopped || stopCalls != 0 {
			t.Fatalf("StopRole must not stop unmanaged instance: stopped=%v calls=%d err=%v", stopped, stopCalls, stopErr)
		}
	})
}

func TestMSIXForeignManagedInstanceConflictAndNoStop(t *testing.T) {
	cases := []struct {
		name      string
		msixOwner string
		pid       int
	}{
		{"non-msix service run", "", 4242},
		{"other msix package", "Other.Package_zzz", 4343},
	}
	for _, kind := range Kinds {
		for _, tc := range cases {
			t.Run(string(kind)+"/"+tc.name, func(t *testing.T) {
				api := &fakeStartupAPI{state: MSIXStartupDisabled}
				exe := filepath.Join(t.TempDir(), "kander.exe")
				mgr, _ := newTestMSIXManager(t, "Kander.LocalTest_abc123", exe, api)
				srvCfg, wrkCfg := sampleMSIXConfigs(t)

				var spawns, childStarts, stopCalls int
				mgr.SupervisorSpawner = func(context.Context, string, Kind, uint64) error {
					spawns++
					return nil
				}
				mgr.ChildStarter = func(context.Context, Spec) (MSIXChildProcess, error) {
					childStarts++
					return newFakeChild(8888, 0, nil, true), nil
				}
				mgr.Runtime = map[Kind]MSIXRoleRuntime{
					kind: {
						Probe: func(context.Context, Spec) (MSIXProcessStatus, error) {
							return MSIXProcessStatus{
								Running:   true,
								Managed:   true,
								MSIXOwner: tc.msixOwner,
								PID:       tc.pid,
							}, nil
						},
						Stop: func(context.Context, Spec) error {
							stopCalls++
							return nil
						},
					},
				}

				var (
					installRes MSIXInstallResult
					installErr error
				)
				if kind == KindServer {
					installRes, installErr = mgr.InstallServer(t.Context(), srvCfg, true)
				} else {
					installRes, installErr = mgr.InstallWorker(t.Context(), wrkCfg, true)
				}
				var conflict *MSIXUnmanagedConflictError
				if !errors.As(installErr, &conflict) || conflict.PID != tc.pid || installRes.Started || spawns != 0 {
					t.Fatalf("Install(startNow=true) expected MSIXUnmanagedConflictError(%d) without spawn: res=%+v spawns=%d err=%v", tc.pid, installRes, spawns, installErr)
				}

				started, startErr := mgr.StartRole(t.Context(), kind)
				if !errors.As(startErr, &conflict) || conflict.PID != tc.pid || started || spawns != 0 {
					t.Fatalf("StartRole expected MSIXUnmanagedConflictError(%d) without spawn: started=%v spawns=%d err=%v", tc.pid, started, spawns, startErr)
				}

				supErr := mgr.SuperviseRole(t.Context(), kind, 0)
				if !errors.As(supErr, &conflict) || conflict.PID != tc.pid || childStarts != 0 {
					t.Fatalf("SuperviseRole expected MSIXUnmanagedConflictError(%d) with 0 child starts: starts=%d err=%v", tc.pid, childStarts, supErr)
				}

				st, inspectErr := mgr.InspectRole(t.Context(), kind)
				if inspectErr != nil {
					t.Fatal(inspectErr)
				}
				if !st.Running || st.Managed || st.PID != tc.pid || st.SupervisorRunning {
					t.Fatalf("InspectRole misclassified foreign managed %s: %+v", kind, st)
				}
				if st.Supervisor == nil || st.Supervisor.Phase != MSIXSupervisorConflictUnmanaged {
					t.Fatalf("expected supervisor phase conflict_unmanaged: %+v", st.Supervisor)
				}

				stopped, stopErr := mgr.StopRole(t.Context(), kind)
				if stopErr != nil || stopped || stopCalls != 0 {
					t.Fatalf("StopRole must not stop foreign managed %s: stopped=%v calls=%d err=%v", kind, stopped, stopCalls, stopErr)
				}

				rmRes, rmErr := mgr.RemoveRole(t.Context(), kind)
				if rmErr != nil || !rmRes.Removed || rmRes.Stopped || stopCalls != 0 {
					t.Fatalf("RemoveRole must not stop foreign managed %s: res=%+v calls=%d err=%v", kind, rmRes, stopCalls, rmErr)
				}
			})
		}
	}
}

func TestMSIXStartupLoginOnlySpawnsSelectedRoles(t *testing.T) {
	for _, enabled := range Kinds {
		t.Run(string(enabled), func(t *testing.T) {
			api := &fakeStartupAPI{state: MSIXStartupDisabled}
			exe := filepath.Join(t.TempDir(), "kander.exe")
			mgr, _ := newTestMSIXManager(t, "Kander.LocalTest_single", exe, api)
			srvCfg, wrkCfg := sampleMSIXConfigs(t)
			if enabled == KindServer {
				if _, err := mgr.InstallServer(t.Context(), srvCfg, false); err != nil {
					t.Fatal(err)
				}
			} else {
				if _, err := mgr.InstallWorker(t.Context(), wrkCfg, false); err != nil {
					t.Fatal(err)
				}
			}
			var spawned []Kind
			mgr.SupervisorSpawner = func(_ context.Context, _ string, kind Kind, _ uint64) error {
				spawned = append(spawned, kind)
				return nil
			}
			rep, err := mgr.StartupLogin(t.Context())
			if err != nil || !rep.Configured {
				t.Fatalf("StartupLogin: %+v %v", rep, err)
			}
			if !slices.Equal(spawned, []Kind{enabled}) {
				t.Fatalf("spawned=%v want [%s]", spawned, enabled)
			}
		})
	}
}

func TestMSIXWatchRunningChildProbeFailureSkipsProtocolStopAndTerminatesChild(t *testing.T) {
	api := &fakeStartupAPI{state: MSIXStartupDisabled}
	exe := filepath.Join(t.TempDir(), "kander.exe")
	mgr, _ := newTestMSIXManager(t, "Kander.LocalTest_probefail", exe, api)
	_, wrkCfg := sampleMSIXConfigs(t)
	if _, err := mgr.InstallWorker(t.Context(), wrkCfg, false); err != nil {
		t.Fatal(err)
	}

	child := newFakeChild(8123, 0, nil, false)
	started := make(chan struct{})
	var stopCalls atomic.Int32
	mgr.ChildStarter = func(context.Context, Spec) (MSIXChildProcess, error) {
		close(started)
		return child, nil
	}
	mgr.Runtime = map[Kind]MSIXRoleRuntime{
		KindWorker: {
			Probe: func(context.Context, Spec) (MSIXProcessStatus, error) {
				select {
				case <-started:
					return MSIXProcessStatus{}, errors.New("probe timeout")
				default:
					return MSIXProcessStatus{}, nil
				}
			},
			Stop: func(context.Context, Spec) error {
				stopCalls.Add(1)
				return nil
			},
		},
	}

	supDone := make(chan error, 1)
	go func() {
		supDone <- mgr.SuperviseRole(t.Context(), KindWorker, 0)
	}()
	<-started
	if _, err := mgr.StopRole(t.Context(), KindWorker); err != nil {
		t.Fatal(err)
	}
	if err := <-supDone; err != nil {
		t.Fatal(err)
	}
	if stopCalls.Load() != 0 {
		t.Fatalf("protocol stop must be skipped when ownership probe fails: calls=%d", stopCalls.Load())
	}
	if !child.killed.Load() {
		t.Fatal("expected supervisor to terminate its own child directly when probe failed")
	}
}

func TestMSIXPlatformUseForTestAndLookupIsolation(t *testing.T) {
	api := &fakeStartupAPI{state: MSIXStartupDisabled}
	exe := filepath.Join(t.TempDir(), "kander.exe")
	mgr, _ := newTestMSIXManager(t, "Kander.LocalTest_plat", exe, api)
	srvCfg, _ := sampleMSIXConfigs(t)
	UseMSIXForTest(t, mgr)

	if got := Manager(); got != MSIXManagerName {
		t.Fatalf("Manager()=%q want %q", got, MSIXManagerName)
	}
	if _, found, err := Lookup(t.Context(), KindServer); err != nil || found {
		t.Fatalf("expected unregistered Lookup: found=%v err=%v", found, err)
	}
	if _, err := mgr.InstallServer(t.Context(), srvCfg, false); err != nil {
		t.Fatal(err)
	}
	inst, found, err := Lookup(t.Context(), KindServer)
	if err != nil || !found || !inst.Managed || inst.Manager != MSIXManagerName {
		t.Fatalf("Lookup after install: %+v found=%v err=%v", inst, found, err)
	}
	if _, ok, err := ManagedForHome(t.Context(), KindServer, srvCfg.ClientHome); err != nil || !ok {
		t.Fatalf("ManagedForHome matching home: ok=%v err=%v", ok, err)
	}
	if _, ok, err := ManagedForHome(t.Context(), KindServer, filepath.Join(t.TempDir(), "other")); err != nil || ok {
		t.Fatalf("ManagedForHome other home must be false: ok=%v err=%v", ok, err)
	}
}

func TestMSIXSupervisorSteadyStatePollingReducedAndStopResponsive(t *testing.T) {
	p := (MSIXBackoffPolicy{}).normalized()
	if p.ControlPollInterval != defaultMSIXControlPollInterval || p.RunningPollInterval != defaultMSIXRunningPollInterval {
		t.Fatalf("unexpected default poll intervals: control=%v running=%v", p.ControlPollInterval, p.RunningPollInterval)
	}
	if p.RunningPollInterval <= p.ControlPollInterval {
		t.Fatalf("steady-state running poll interval %v must exceed control poll interval %v", p.RunningPollInterval, p.ControlPollInterval)
	}
	clamped := (MSIXBackoffPolicy{ControlPollInterval: 2 * time.Second}).normalized()
	if clamped.RunningPollInterval != 2*time.Second {
		t.Fatalf("running poll interval must not be shorter than explicit control poll interval: got %v", clamped.RunningPollInterval)
	}

	var (
		counting     atomic.Bool
		controlReads atomic.Int64
		storeReads   atomic.Int64
	)
	savedControlReader := msixCheckControlReader
	savedStoreReader := msixCheckStoreReader
	msixCheckControlReader = func(dir, expectedPFN string, kind Kind) (MSIXRoleControl, bool, error) {
		if counting.Load() {
			controlReads.Add(1)
		}
		return savedControlReader(dir, expectedPFN, kind)
	}
	msixCheckStoreReader = func(dir, expectedPFN, expectedTaskID string) (MSIXServiceStore, bool, error) {
		if counting.Load() {
			storeReads.Add(1)
		}
		return savedStoreReader(dir, expectedPFN, expectedTaskID)
	}
	t.Cleanup(func() {
		msixCheckControlReader = savedControlReader
		msixCheckStoreReader = savedStoreReader
	})

	api := &fakeStartupAPI{state: MSIXStartupDisabled}
	exe := filepath.Join(t.TempDir(), "kander.exe")
	mgr := &MSIXManager{
		RootDir:           filepath.Join(t.TempDir(), "msix-services"),
		PackageFamilyName: func() (string, bool) { return "Kander.LocalTest_pollrate", true },
		Executable:        func() (string, error) { return exe, nil },
		DefaultClientHome: func() (string, error) { return filepath.Join(t.TempDir(), "client"), nil },
		StartupAPI:        api,
		Backoff:           MSIXBackoffPolicy{},
	}
	srvCfg, wrkCfg := sampleMSIXConfigs(t)
	if _, err := mgr.InstallServer(t.Context(), srvCfg, false); err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.InstallWorker(t.Context(), wrkCfg, false); err != nil {
		t.Fatal(err)
	}

	var (
		mu       sync.Mutex
		children = map[Kind]*fakeChild{}
		starts   = map[Kind]int{}
	)
	started := make(chan Kind, len(Kinds))
	mgr.ChildStarter = func(_ context.Context, spec Spec) (MSIXChildProcess, error) {
		mu.Lock()
		starts[spec.Kind]++
		ch := newFakeChild(9000+len(children), 0, nil, false)
		children[spec.Kind] = ch
		mu.Unlock()
		started <- spec.Kind
		return ch, nil
	}
	mgr.Runtime = map[Kind]MSIXRoleRuntime{
		KindServer: {
			Probe: func(context.Context, Spec) (MSIXProcessStatus, error) { return MSIXProcessStatus{}, nil },
			Stop: func(context.Context, Spec) error {
				mu.Lock()
				ch := children[KindServer]
				mu.Unlock()
				if ch != nil {
					ch.Finish(0, nil)
				}
				return nil
			},
		},
		KindWorker: {
			Probe: func(context.Context, Spec) (MSIXProcessStatus, error) { return MSIXProcessStatus{}, nil },
			Stop: func(context.Context, Spec) error {
				mu.Lock()
				ch := children[KindWorker]
				mu.Unlock()
				if ch != nil {
					ch.Finish(0, nil)
				}
				return nil
			},
		},
	}

	var supWG sync.WaitGroup
	for _, kind := range Kinds {
		supWG.Go(func() {
			if err := mgr.SuperviseRole(t.Context(), kind, 0); err != nil {
				t.Errorf("SuperviseRole(%s): %v", kind, err)
			}
		})
	}
	for range len(Kinds) {
		<-started
	}
	time.Sleep(100 * time.Millisecond)

	const observeDuration = 1200 * time.Millisecond
	counting.Store(true)
	t0 := time.Now()
	time.Sleep(observeDuration)
	elapsed := time.Since(t0)
	counting.Store(false)

	ctrlCount := controlReads.Load()
	storeCount := storeReads.Load()
	totalReads := ctrlCount + storeCount
	readsPerRolePerSec := float64(totalReads) / float64(len(Kinds)) / elapsed.Seconds()
	baselineReadsPerRolePerSec := 2.0 / defaultMSIXControlPollInterval.Seconds()
	t.Logf("steady-state roles=%d elapsed=%v control_reads=%d store_reads=%d reads_per_role_per_sec=%.2f baseline=%.2f",
		len(Kinds), elapsed.Round(time.Millisecond), ctrlCount, storeCount, readsPerRolePerSec, baselineReadsPerRolePerSec)
	if ctrlCount == 0 || storeCount == 0 {
		t.Fatalf("expected steady-state polling to check control and store files: control=%d store=%d", ctrlCount, storeCount)
	}
	if readsPerRolePerSec >= baselineReadsPerRolePerSec/4 {
		t.Fatalf("steady-state reads/role/s = %.2f is too high compared to baseline %.2f", readsPerRolePerSec, baselineReadsPerRolePerSec)
	}

	stopStart := time.Now()
	stopped, err := mgr.StopRole(t.Context(), KindServer)
	if err != nil || !stopped {
		t.Fatalf("StopRole(server): stopped=%v err=%v", stopped, err)
	}
	rm, err := mgr.RemoveRole(t.Context(), KindWorker)
	if err != nil || !rm.Removed || !rm.Stopped {
		t.Fatalf("RemoveRole(worker): %+v err=%v", rm, err)
	}
	if d := time.Since(stopStart); d > 3*time.Second {
		t.Fatalf("stop+remove took %v, expected well within timeout budget", d)
	}
	supWG.Wait()

	mu.Lock()
	defer mu.Unlock()
	for _, kind := range Kinds {
		if starts[kind] != 1 {
			t.Fatalf("role %s starts=%d want 1 (no late restart)", kind, starts[kind])
		}
	}
}
