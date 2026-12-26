package servicectl

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/testassert"
)

func writeStartupProgressFile(dir string, p StartupProgress) error {
	data, err := json.Marshal(p)
	if err != nil {
		return err
	}
	return fs.WriteTextAtomicPrivate(dir, filepath.Join(dir, StartupProgressName), string(data)+"\n", true)
}

func writeTestStartupProgress(t *testing.T, dir string, p StartupProgress) {
	t.Helper()
	testassert.NoErr(t, writeStartupProgressFile(dir, p))
}

func holdTestDataLock(t *testing.T, dir string) func() {
	t.Helper()
	file, err := fs.OpenLockFile(dir, filepath.Join(dir, DataLockName))
	testassert.NoErr(t, err)
	lock, err := fs.LockExclusive(file)
	testassert.NoErr(t, err)
	return func() {
		_ = lock.Unlock()
		_ = file.Close()
	}
}

func TestReadyPollIntervalDefaultAndCadence(t *testing.T) {
	testassert.Eq(t, DefaultReadyPollInterval, time.Second, "default ready poll interval must be 1s")
	dir := t.TempDir()
	release := holdTestDataLock(t, dir)
	defer release()

	var mu sync.Mutex
	var probeTimes []time.Time
	ctl := Controller{
		ReadyPollInterval: 40 * time.Millisecond,
		ProgressInterval:  500 * time.Millisecond,
		LockFreeTimeout:   5 * time.Second,
		ReadyProbe: func(context.Context, string) (api.ServerInfo, bool) {
			mu.Lock()
			probeTimes = append(probeTimes, time.Now())
			count := len(probeTimes)
			mu.Unlock()
			if count >= 4 {
				return api.ServerInfo{PID: 7}, true
			}
			return api.ServerInfo{}, false
		},
	}
	info, err := ctl.WaitForStartup(t.Context(), dir, "http://127.0.0.1:1", "", time.Now().UTC(), nil)
	testassert.NoErr(t, err)
	testassert.Eq(t, info.PID, 7, "pid")
	testassert.True(t, len(probeTimes) == 4, "probes=%d", len(probeTimes))
	for i := 1; i < len(probeTimes); i++ {
		gap := probeTimes[i].Sub(probeTimes[i-1])
		testassert.True(t, gap >= 30*time.Millisecond, "probe gap %d = %v, too frequent", i, gap)
	}
}

func TestWaitForStartupIgnoresCallerDeadlineAndServiceMode(t *testing.T) {
	t.Run("detached wait outlives short caller deadline", func(t *testing.T) {
		dir := t.TempDir()
		release := holdTestDataLock(t, dir)
		defer release()

		var ready atomic.Bool
		hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !ready.Load() {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			switch r.URL.Path {
			case "/api/v1/health":
				_ = json.NewEncoder(w).Encode(api.Health{Ready: true})
			case "/api/v1/server":
				_ = json.NewEncoder(w).Encode(api.ServerInfo{PID: 99, DataDir: dir})
			}
		}))
		defer hs.Close()

		ref := time.Now().UTC()
		writeTestStartupProgress(t, dir, StartupProgress{
			Schema: 1, PID: 99, StartedAt: ref.Add(time.Millisecond).Format(time.RFC3339Nano),
			UpdatedAt: ref.Add(time.Millisecond).Format(time.RFC3339Nano), Step: StartupStepProjects,
			ProjectIndex: 1, ProjectTotal: 1, Project: "demo",
		})
		time.AfterFunc(120*time.Millisecond, func() { ready.Store(true) })

		shortCtx, cancel := context.WithTimeout(t.Context(), 30*time.Millisecond)
		defer cancel()
		var updates atomic.Int32
		ctl := Controller{
			ReadyPollInterval: 25 * time.Millisecond,
			ProgressInterval:  25 * time.Millisecond,
			Progress:          func(StartupProgress) { updates.Add(1) },
		}
		info, err := ctl.WaitForStartup(shortCtx, dir, hs.URL, "", ref, nil)
		testassert.NoErr(t, err)
		testassert.Eq(t, info.PID, 99, "pid")
		testassert.True(t, updates.Load() > 0, "progress updates must arrive")
	})

	t.Run("service start outlives short caller deadline", func(t *testing.T) {
		r := newServiceRig(t, "linux", func(r *serviceRig) func(context.Context, string, ...string) ([]byte, error) {
			return func(ctx context.Context, name string, args ...string) ([]byte, error) {
				line := strings.Join(append([]string{name}, args...), " ")
				r.mu.Lock()
				r.calls = append(r.calls, line)
				r.mu.Unlock()
				if line == "systemctl --user start kander-server.service" {
					time.AfterFunc(120*time.Millisecond, func() { r.ready.Store(true) })
				}
				return nil, nil
			}
		})
		shortCtx, cancel := context.WithTimeout(t.Context(), 30*time.Millisecond)
		defer cancel()
		ctl := Controller{
			Executable:        "/nonexistent/kander",
			Timeout:           2 * time.Second,
			ReadyPollInterval: 25 * time.Millisecond,
			ProgressInterval:  25 * time.Millisecond,
			LockFreeTimeout:   5 * time.Second,
		}
		info, err := ctl.Start(shortCtx, StartOptions{DataDir: r.dataDir})
		testassert.NoErr(t, err)
		testassert.Eq(t, info.PID, 42, "service pid")
	})
}

func TestWaitForStartupTerminationConditions(t *testing.T) {
	t.Run("stale or absent progress file while lock held keeps waiting", func(t *testing.T) {
		dir := t.TempDir()
		release := holdTestDataLock(t, dir)
		defer release()

		var ready atomic.Bool
		time.AfterFunc(100*time.Millisecond, func() { ready.Store(true) })
		ctl := Controller{
			ReadyPollInterval: 20 * time.Millisecond,
			ProgressInterval:  20 * time.Millisecond,
			LockFreeTimeout:   50 * time.Millisecond,
			ReadyProbe: func(context.Context, string) (api.ServerInfo, bool) {
				if ready.Load() {
					return api.ServerInfo{PID: 10}, true
				}
				return api.ServerInfo{}, false
			},
		}
		info, err := ctl.WaitForStartup(t.Context(), dir, "http://127.0.0.1:1", "", time.Now().UTC(), nil)
		testassert.NoErr(t, err)
		testassert.Eq(t, info.PID, 10, "pid")
	})

	t.Run("ignores older progress file and adopts same-second newer file", func(t *testing.T) {
		dir := t.TempDir()
		release := holdTestDataLock(t, dir)
		defer release()

		baseSec := time.Date(2026, 12, 18, 10, 0, 5, 200_000_000, time.UTC)
		refTime := baseSec.Add(100 * time.Millisecond)
		oldFile := StartupProgress{
			Schema: 1, PID: 1, StartedAt: baseSec.Format(time.RFC3339Nano),
			UpdatedAt: baseSec.Format(time.RFC3339Nano), Step: StartupStepFailed,
		}
		writeTestStartupProgress(t, dir, oldFile)

		var seen []string
		var mu sync.Mutex
		var ready atomic.Bool
		writeDone := make(chan struct{})
		writeErr := make(chan error, 1)
		writeTimer := time.AfterFunc(60*time.Millisecond, func() {
			defer close(writeDone)
			sameSecNewer := StartupProgress{
				Schema: 1, PID: 2, StartedAt: refTime.Add(50 * time.Millisecond).Format(time.RFC3339Nano),
				UpdatedAt: refTime.Add(60 * time.Millisecond).Format(time.RFC3339Nano),
				Step:      StartupStepProjects, ProjectIndex: 1, ProjectTotal: 1, Project: "fresh-proj",
			}
			if err := writeStartupProgressFile(dir, sameSecNewer); err != nil {
				writeErr <- err
			}
		})
		stopReady := make(chan struct{})
		readyDone := make(chan struct{})
		readyTimer := time.AfterFunc(140*time.Millisecond, func() {
			defer close(readyDone)
			select {
			case <-writeDone:
				ready.Store(true)
			case <-stopReady:
			}
		})
		t.Cleanup(func() {
			close(stopReady)
			if !readyTimer.Stop() {
				<-readyDone
			}
			if !writeTimer.Stop() {
				<-writeDone
			}
		})

		ctl := Controller{
			ReadyPollInterval: 20 * time.Millisecond,
			ProgressInterval:  20 * time.Millisecond,
			Progress: func(p StartupProgress) {
				mu.Lock()
				seen = append(seen, p.Project)
				mu.Unlock()
			},
			ReadyProbe: func(context.Context, string) (api.ServerInfo, bool) {
				if ready.Load() {
					return api.ServerInfo{PID: 2}, true
				}
				return api.ServerInfo{}, false
			},
		}
		info, err := ctl.WaitForStartup(t.Context(), dir, "http://127.0.0.1:1", "", refTime, nil)
		testassert.NoErr(t, err)
		<-writeDone
		select {
		case wErr := <-writeErr:
			testassert.NoErr(t, wErr)
		default:
		}
		testassert.Eq(t, info.PID, 2, "pid")
		mu.Lock()
		defer mu.Unlock()
		testassert.True(t, len(seen) > 0 && seen[0] == "fresh-proj", "expected same-second newer file adopted, got %v", seen)
	})

	t.Run("lock free for window fails with server log tail", func(t *testing.T) {
		dir := t.TempDir()
		logPath := filepath.Join(dir, "server.log")
		testassert.NoErr(t, os.WriteFile(logPath, []byte("line-1\nfatal boom\n"), 0o600))
		ctl := Controller{
			ReadyPollInterval: 15 * time.Millisecond,
			ProgressInterval:  50 * time.Millisecond,
			LockFreeTimeout:   60 * time.Millisecond,
			ReadyProbe:        func(context.Context, string) (api.ServerInfo, bool) { return api.ServerInfo{}, false },
		}
		_, err := ctl.WaitForStartup(t.Context(), dir, "http://127.0.0.1:1", logPath, time.Now().UTC(), nil)
		testassert.Err(t, err)
		testassert.Contains(t, err.Error(), "fatal boom")
	})

	t.Run("detached child exited while lock free fails immediately", func(t *testing.T) {
		dir := t.TempDir()
		logPath := filepath.Join(dir, "server.log")
		testassert.NoErr(t, os.WriteFile(logPath, []byte("immediate exit log\n"), 0o600))
		cmd := exec.Command(os.Args[0], "-test.run=^$")
		testassert.NoErr(t, cmd.Start())
		exited := make(chan struct{})
		go func() { _ = cmd.Wait(); close(exited) }()
		<-exited

		started := time.Now()
		ctl := Controller{
			ReadyPollInterval: time.Second,
			ProgressInterval:  time.Second,
			LockFreeTimeout:   15 * time.Second,
			ReadyProbe:        func(context.Context, string) (api.ServerInfo, bool) { return api.ServerInfo{}, false },
		}
		_, err := ctl.waitForStartup(t.Context(), startupWaitOptions{
			dir: dir, target: "http://127.0.0.1:1", logPath: logPath,
			refTime: time.Now().UTC(), child: cmd.Process, childExited: exited,
		})
		testassert.Err(t, err)
		testassert.Contains(t, err.Error(), "immediate exit log")
		testassert.True(t, time.Since(started) < time.Second, "must fail immediately, took %v", time.Since(started))
	})

	t.Run("adopted failed step fails with log tail", func(t *testing.T) {
		dir := t.TempDir()
		release := holdTestDataLock(t, dir)
		defer release()
		logPath := filepath.Join(dir, "server.log")
		testassert.NoErr(t, os.WriteFile(logPath, []byte("crash loop cause\n"), 0o600))
		ref := time.Now().UTC()
		writeTestStartupProgress(t, dir, StartupProgress{
			Schema: 1, PID: 3, StartedAt: ref.Add(time.Millisecond).Format(time.RFC3339Nano),
			UpdatedAt: ref.Add(time.Millisecond).Format(time.RFC3339Nano), Step: StartupStepFailed,
		})
		ctl := Controller{
			ReadyPollInterval: 20 * time.Millisecond,
			ProgressInterval:  20 * time.Millisecond,
			LockFreeTimeout:   5 * time.Second,
			ReadyProbe:        func(context.Context, string) (api.ServerInfo, bool) { return api.ServerInfo{}, false },
		}
		_, err := ctl.WaitForStartup(t.Context(), dir, "http://127.0.0.1:1", logPath, ref, nil)
		testassert.Err(t, err)
		testassert.Contains(t, err.Error(), "crash loop cause")
	})

	t.Run("adopted ready step unreachable for window fails", func(t *testing.T) {
		dir := t.TempDir()
		release := holdTestDataLock(t, dir)
		defer release()
		logPath := filepath.Join(dir, "server.log")
		ref := time.Now().UTC()
		writeTestStartupProgress(t, dir, StartupProgress{
			Schema: 1, PID: 4, StartedAt: ref.Add(time.Millisecond).Format(time.RFC3339Nano),
			UpdatedAt: ref.Add(time.Millisecond).Format(time.RFC3339Nano), Step: StartupStepReady,
		})
		ctl := Controller{
			ReadyPollInterval:       20 * time.Millisecond,
			ProgressInterval:        20 * time.Millisecond,
			ReadyUnreachableTimeout: 60 * time.Millisecond,
			LockFreeTimeout:         5 * time.Second,
			ReadyProbe:              func(context.Context, string) (api.ServerInfo, bool) { return api.ServerInfo{}, false },
		}
		_, err := ctl.WaitForStartup(t.Context(), dir, "http://127.0.0.1:1", logPath, ref, nil)
		testassert.Err(t, err)
		testassert.Contains(t, err.Error(), "127.0.0.1:1")
	})
}

func TestSingleServerEnforcementOnHeldLock(t *testing.T) {
	t.Run("held lock with starting progress waits without spawning", func(t *testing.T) {
		dir := t.TempDir()
		release := holdTestDataLock(t, dir)
		defer release()

		started := time.Now().UTC().Add(-time.Second)
		writeTestStartupProgress(t, dir, StartupProgress{
			Schema: 1, PID: 77, StartedAt: started.Format(time.RFC3339Nano),
			UpdatedAt: started.Format(time.RFC3339Nano), Step: StartupStepProjects,
			ProjectIndex: 1, ProjectTotal: 2, Project: "demo",
		})
		var ready atomic.Bool
		time.AfterFunc(80*time.Millisecond, func() { ready.Store(true) })

		ctl := Controller{
			Executable:        "/nonexistent/must-not-run",
			Unmanaged:         true,
			ReadyPollInterval: 20 * time.Millisecond,
			ProgressInterval:  20 * time.Millisecond,
			ReadyProbe: func(context.Context, string) (api.ServerInfo, bool) {
				if ready.Load() {
					return api.ServerInfo{PID: 77}, true
				}
				return api.ServerInfo{}, false
			},
		}
		info, err := ctl.Start(t.Context(), StartOptions{DataDir: dir, Listen: "127.0.0.1:1"})
		testassert.NoErr(t, err)
		testassert.Eq(t, info.PID, 77, "pid")
	})

	t.Run("held lock with final or no progress fails after grace with server_lock_held", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			step string
		}{
			{"no progress file", ""},
			{"ready progress file", StartupStepReady},
			{"failed progress file", StartupStepFailed},
		} {
			t.Run(tc.name, func(t *testing.T) {
				dir := t.TempDir()
				release := holdTestDataLock(t, dir)
				defer release()
				if tc.step != "" {
					now := time.Now().UTC().Format(time.RFC3339Nano)
					writeTestStartupProgress(t, dir, StartupProgress{
						Schema: 1, PID: 88, StartedAt: now, UpdatedAt: now, Step: tc.step,
					})
				}
				started := time.Now()
				ctl := Controller{
					Executable:        "/nonexistent/must-not-run",
					Unmanaged:         true,
					LockHeldGrace:     80 * time.Millisecond,
					ReadyPollInterval: 20 * time.Millisecond,
					ReadyProbe:        func(context.Context, string) (api.ServerInfo, bool) { return api.ServerInfo{}, false },
				}
				_, err := ctl.Start(t.Context(), StartOptions{DataDir: dir, Listen: "127.0.0.1:1"})
				testassert.Err(t, err)
				testassert.Eq(t, err.Error(), config.Text("remote.server_lock_held", filepath.Join(dir, DataLockName)), "lock held message")
				testassert.True(t, time.Since(started) >= 60*time.Millisecond, "must wait for grace before failing, elapsed=%v", time.Since(started))
			})
		}
	})

	t.Run("held lock with stale ready progress waits for new non-final progress and readiness", func(t *testing.T) {
		dir := t.TempDir()
		release := holdTestDataLock(t, dir)
		defer release()

		old := time.Now().UTC().Add(-time.Minute).Format(time.RFC3339Nano)
		writeTestStartupProgress(t, dir, StartupProgress{
			Schema: 1, PID: 11, StartedAt: old, UpdatedAt: old, Step: StartupStepReady,
		})

		var probes atomic.Int32
		var ready atomic.Bool
		var mu sync.Mutex
		var seen []string
		ctl := Controller{
			Executable:        "/nonexistent/must-not-run",
			Unmanaged:         true,
			LockHeldGrace:     2 * time.Second,
			ReadyPollInterval: 20 * time.Millisecond,
			ProgressInterval:  20 * time.Millisecond,
			Progress: func(p StartupProgress) {
				mu.Lock()
				seen = append(seen, p.Project)
				mu.Unlock()
				if p.Project == "fresh-start" {
					ready.Store(true)
				}
			},
			ReadyProbe: func(context.Context, string) (api.ServerInfo, bool) {
				if probes.Add(1) == 2 {
					now := time.Now().UTC().Format(time.RFC3339Nano)
					writeTestStartupProgress(t, dir, StartupProgress{
						Schema: 1, PID: 78, StartedAt: now, UpdatedAt: now,
						Step: StartupStepProjects, ProjectIndex: 1, ProjectTotal: 1, Project: "fresh-start",
					})
					return api.ServerInfo{}, false
				}
				if ready.Load() {
					return api.ServerInfo{PID: 78}, true
				}
				return api.ServerInfo{}, false
			},
		}
		info, err := ctl.Start(t.Context(), StartOptions{DataDir: dir, Listen: "127.0.0.1:1"})
		testassert.NoErr(t, err)
		testassert.Eq(t, info.PID, 78, "pid")
		testassert.True(t, probes.Load() >= 3, "must probe after observing stale ready and then wait, probes=%d", probes.Load())
		mu.Lock()
		defer mu.Unlock()
		testassert.True(t, len(seen) > 0 && seen[0] == "fresh-start", "must adopt new non-final progress, got %v", seen)
	})

	t.Run("service mode held lock with stale ready progress waits for new non-final progress", func(t *testing.T) {
		r := newServiceRig(t, "linux", func(r *serviceRig) func(context.Context, string, ...string) ([]byte, error) {
			return func(ctx context.Context, name string, args ...string) ([]byte, error) {
				line := strings.Join(append([]string{name}, args...), " ")
				r.mu.Lock()
				r.calls = append(r.calls, line)
				r.mu.Unlock()
				return nil, nil
			}
		})
		release := holdTestDataLock(t, r.dataDir)
		defer release()

		old := time.Now().UTC().Add(-time.Minute).Format(time.RFC3339Nano)
		writeTestStartupProgress(t, r.dataDir, StartupProgress{
			Schema: 1, PID: 12, StartedAt: old, UpdatedAt: old, Step: StartupStepReady,
		})

		var probes atomic.Int32
		var ready atomic.Bool
		var updates atomic.Int32
		ctl := Controller{
			Executable:        "/nonexistent/must-not-run",
			Timeout:           2 * time.Second,
			LockHeldGrace:     2 * time.Second,
			ReadyPollInterval: 20 * time.Millisecond,
			ProgressInterval:  20 * time.Millisecond,
			Progress: func(p StartupProgress) {
				updates.Add(1)
				if p.Project == "svc-proj" {
					ready.Store(true)
				}
			},
			ReadyProbe: func(context.Context, string) (api.ServerInfo, bool) {
				if probes.Add(1) == 2 {
					now := time.Now().UTC().Format(time.RFC3339Nano)
					writeTestStartupProgress(t, r.dataDir, StartupProgress{
						Schema: 1, PID: 42, StartedAt: now, UpdatedAt: now,
						Step: StartupStepProjects, ProjectIndex: 1, ProjectTotal: 1, Project: "svc-proj",
					})
					return api.ServerInfo{}, false
				}
				if ready.Load() {
					return api.ServerInfo{PID: 42}, true
				}
				return api.ServerInfo{}, false
			},
		}
		info, err := ctl.Start(t.Context(), StartOptions{DataDir: r.dataDir})
		testassert.NoErr(t, err)
		testassert.Eq(t, info.PID, 42, "service pid")
		testassert.True(t, updates.Load() > 0, "must display progress updates")
		r.mu.Lock()
		defer r.mu.Unlock()
		for _, call := range r.calls {
			testassert.NotContains(t, call, "systemctl --user start", "must not invoke service start while lock held")
		}
	})

	t.Run("slow probe is bounded by shared held lock grace deadline", func(t *testing.T) {
		dir := t.TempDir()
		release := holdTestDataLock(t, dir)
		defer release()

		var probes atomic.Int32
		var graceProbeTimedOut atomic.Int32
		started := time.Now()
		ctl := Controller{
			Executable:        "/nonexistent/must-not-run",
			Unmanaged:         true,
			LockHeldGrace:     100 * time.Millisecond,
			ReadyPollInterval: 30 * time.Millisecond,
			ReadyProbe: func(ctx context.Context, _ string) (api.ServerInfo, bool) {
				if probes.Add(1) == 1 {
					return api.ServerInfo{}, false
				}
				_, hasDeadline := ctx.Deadline()
				testassert.True(t, hasDeadline, "grace probe must receive a bounded deadline")
				<-ctx.Done()
				testassert.ErrIs(t, ctx.Err(), context.DeadlineExceeded, "grace probe must end on deadline")
				graceProbeTimedOut.Add(1)
				return api.ServerInfo{}, false
			},
		}
		_, err := ctl.Start(t.Context(), StartOptions{DataDir: dir, Listen: "127.0.0.1:1"})
		testassert.Err(t, err)
		testassert.Eq(t, err.Error(), config.Text("remote.server_lock_held", filepath.Join(dir, DataLockName)), "lock held message")
		testassert.True(t, graceProbeTimedOut.Load() >= 3, "slow probes must consume adjacent poll slots without skipping, count=%d", graceProbeTimedOut.Load())
		testassert.True(t, time.Since(started) < 500*time.Millisecond, "slow probe must be cut off at grace deadline, elapsed=%v", time.Since(started))
	})

	t.Run("lock released right before grace deadline is observed instead of failing", func(t *testing.T) {
		dir := t.TempDir()
		release := holdTestDataLock(t, dir)
		released := false
		defer func() {
			if !released {
				release()
			}
		}()

		res, err := WaitHeldLockGrace(t.Context(), LockHeldGraceOptions{
			Dir:          dir,
			Grace:        80 * time.Millisecond,
			PollInterval: 200 * time.Millisecond,
			ProbeReady: func(ctx context.Context) bool {
				<-ctx.Done()
				if !released {
					released = true
					release()
				}
				return false
			},
		})
		testassert.NoErr(t, err)
		testassert.Eq(t, res.Outcome, LockHeldReleased, "must recheck local lock state before expiring")
	})

	t.Run("service mode held lock released during grace falls through to service start", func(t *testing.T) {
		r := newServiceRig(t, "linux", func(r *serviceRig) func(context.Context, string, ...string) ([]byte, error) {
			return func(ctx context.Context, name string, args ...string) ([]byte, error) {
				line := strings.Join(append([]string{name}, args...), " ")
				r.mu.Lock()
				r.calls = append(r.calls, line)
				r.mu.Unlock()
				if line == "systemctl --user start kander-server.service" {
					r.ready.Store(true)
				}
				return nil, nil
			}
		})
		release := holdTestDataLock(t, r.dataDir)
		time.AfterFunc(50*time.Millisecond, release)

		ctl := Controller{
			Executable:        "/nonexistent/must-not-run",
			Timeout:           2 * time.Second,
			LockHeldGrace:     2 * time.Second,
			ReadyPollInterval: 20 * time.Millisecond,
			ProgressInterval:  20 * time.Millisecond,
		}
		info, err := ctl.Start(t.Context(), StartOptions{DataDir: r.dataDir})
		testassert.NoErr(t, err)
		testassert.Eq(t, info.PID, 42, "service pid")
	})

	t.Run("context cancellation during held lock grace stops immediately", func(t *testing.T) {
		dir := t.TempDir()
		release := holdTestDataLock(t, dir)
		defer release()

		ctx, cancel := context.WithCancel(t.Context())
		time.AfterFunc(40*time.Millisecond, cancel)

		started := time.Now()
		ctl := Controller{
			Executable:        "/nonexistent/must-not-run",
			Unmanaged:         true,
			LockHeldGrace:     DefaultLockHeldGrace,
			ReadyPollInterval: DefaultReadyPollInterval,
			ReadyProbe:        func(context.Context, string) (api.ServerInfo, bool) { return api.ServerInfo{}, false },
		}
		_, err := ctl.Start(ctx, StartOptions{DataDir: dir, Listen: "127.0.0.1:1"})
		testassert.ErrIs(t, err, context.Canceled, "must return context.Canceled")
		testassert.True(t, time.Since(started) < time.Second, "must cancel immediately, elapsed=%v", time.Since(started))
	})

	t.Run("concurrent start loser adopts winner progress and waits", func(t *testing.T) {
		dir := t.TempDir()
		release := holdTestDataLock(t, dir)
		defer release()

		winnerStarted := time.Now().UTC().Add(-200 * time.Millisecond)
		loserRef := time.Now().UTC()
		writeTestStartupProgress(t, dir, StartupProgress{
			Schema: 1, PID: 55, StartedAt: winnerStarted.Format(time.RFC3339Nano),
			UpdatedAt: winnerStarted.Format(time.RFC3339Nano), Step: StartupStepProjects,
			ProjectIndex: 1, ProjectTotal: 1, Project: "winner-proj",
		})
		cmd := exec.Command(os.Args[0], "-test.run=^$")
		testassert.NoErr(t, cmd.Start())
		exited := make(chan struct{})
		go func() { _ = cmd.Wait(); close(exited) }()
		<-exited

		var ready atomic.Bool
		time.AfterFunc(80*time.Millisecond, func() { ready.Store(true) })
		var seen []string
		var mu sync.Mutex
		ctl := Controller{
			ReadyPollInterval: 20 * time.Millisecond,
			ProgressInterval:  20 * time.Millisecond,
			Progress: func(p StartupProgress) {
				mu.Lock()
				seen = append(seen, p.Project)
				mu.Unlock()
			},
			ReadyProbe: func(context.Context, string) (api.ServerInfo, bool) {
				if ready.Load() {
					return api.ServerInfo{PID: 55}, true
				}
				return api.ServerInfo{}, false
			},
		}
		info, err := ctl.waitForStartup(t.Context(), startupWaitOptions{
			dir: dir, target: "http://127.0.0.1:1", refTime: loserRef, child: cmd.Process, childExited: exited,
		})
		testassert.NoErr(t, err)
		testassert.Eq(t, info.PID, 55, "winner pid")
		mu.Lock()
		defer mu.Unlock()
		testassert.True(t, len(seen) > 0 && seen[0] == "winner-proj", "loser must adopt winner progress, got %v", seen)
	})
}

func TestStartupDisplayTerminalNonTerminalAndLocales(t *testing.T) {
	t.Run("terminal clamps width, prints migrated once, clears on finish", func(t *testing.T) {
		t.Cleanup(func() { config.ApplyLanguageArgument(nil) })
		config.ApplyLanguageArgument([]string{"--lang", "cn"})

		var buf bytes.Buffer
		d := NewStartupDisplay(&buf, true)
		d.SetWidth(func() int { return 48 })
		clock := time.Date(2026, 12, 18, 10, 5, 42, 0, time.UTC)
		d.SetClock(func() time.Time { return clock }, 5*time.Second)

		started := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC).Format(time.RFC3339Nano)
		pStarted := time.Date(2026, 12, 18, 10, 2, 32, 0, time.UTC).Format(time.RFC3339Nano)
		d.Update(StartupProgress{
			Schema: 1, PID: 1, StartedAt: started, UpdatedAt: clock.Format(time.RFC3339Nano),
			Step: StartupStepProjects, ProjectIndex: 3, ProjectTotal: 13, Project: "quicktui",
			ProjectStartedAt: pStarted,
			Migration: &StartupMigration{
				Phase: MigrationPhaseWriting, FilesDone: 34120, FilesTotal: 184572,
				BytesDone: 2254857830, BytesTotal: 9556302848,
			},
			Migrated: []StartupMigratedProject{{Project: "golf", Cards: 2210, Files: 187002, Seconds: 241}},
		})
		clock = clock.Add(5 * time.Second)
		d.Update(StartupProgress{
			Schema: 1, PID: 1, StartedAt: started, UpdatedAt: clock.Format(time.RFC3339Nano),
			Step: StartupStepReady,
			Migrated: []StartupMigratedProject{
				{Project: "golf", Cards: 2210, Files: 187002, Seconds: 241},
				{Project: "quicktui", Cards: 1200, Files: 184572, Seconds: 723},
			},
		})
		d.Finish()

		out := buf.String()
		testassert.Contains(t, out, "\r")
		testassert.Contains(t, out, "\x1b[K")
		testassert.Eq(t, strings.Count(out, "golf"), 1, "golf result must be printed exactly once: %q", out)
		testassert.Eq(t, strings.Count(out, "quicktui 迁移完成"), 1, "quicktui result must be printed once: %q", out)
		for _, segment := range strings.Split(out, "\r") {
			if status, _, ok := strings.Cut(segment, "\x1b[K"); ok && !strings.Contains(status, "\n") && status != "" {
				testassert.True(t, ansi.StringWidth(status) <= 48, "status line overflowed width 48: %q (width %d)", status, ansi.StringWidth(status))
			}
		}
	})

	t.Run("non-terminal prints every update without control sequences and honors explicit interval", func(t *testing.T) {
		t.Cleanup(func() { config.ApplyLanguageArgument(nil) })
		config.ApplyLanguageArgument([]string{"--lang", "en"})

		var buf bytes.Buffer
		d := NewStartupDisplay(&buf, false)
		clock := time.Date(2026, 12, 18, 10, 0, 5, 0, time.UTC)
		d.SetClock(func() time.Time { return clock }, 5*time.Second)

		started := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC).Format(time.RFC3339Nano)
		prog := StartupProgress{
			Schema: 1, PID: 1, StartedAt: started, Step: StartupStepProjects,
			ProjectIndex: 1, ProjectTotal: 3, Project: "kander", ProjectStartedAt: started,
			StoreBytes: 1288490189,
		}
		d.Update(prog)
		clock = clock.Add(2 * time.Second)
		d.Update(prog)
		clock = clock.Add(3 * time.Second)
		d.Update(prog)

		out := buf.String()
		testassert.NotContains(t, out, "\r")
		testassert.NotContains(t, out, "\x1b")
		lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
		testassert.Eq(t, len(lines), 2, "expected 2 lines spaced by 5s, got %q", out)
	})

	t.Run("default display does not drop jittered adjacent ticks", func(t *testing.T) {
		t.Cleanup(func() { config.ApplyLanguageArgument(nil) })
		config.ApplyLanguageArgument([]string{"--lang", "en"})

		var buf bytes.Buffer
		d := NewStartupDisplay(&buf, false)
		clock := time.Date(2026, 12, 18, 10, 0, 5, 10_000_000, time.UTC)
		d.SetClock(func() time.Time { return clock }, -1)

		started := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC).Format(time.RFC3339Nano)
		prog := StartupProgress{
			Schema: 1, PID: 1, StartedAt: started, Step: StartupStepProjects,
			ProjectIndex: 1, ProjectTotal: 3, Project: "kander", ProjectStartedAt: started,
		}
		d.Update(prog)
		clock = clock.Add(4990 * time.Millisecond)
		d.Update(prog)
		clock = clock.Add(5000 * time.Millisecond)
		d.Update(prog)

		lines := strings.Split(strings.TrimSuffix(buf.String(), "\n"), "\n")
		testassert.Eq(t, len(lines), 3, "default display must render every waiter tick without double-throttling")
	})

	t.Run("80-column terminal preserves percent and elapsed times across locales", func(t *testing.T) {
		t.Cleanup(func() { config.ApplyLanguageArgument(nil) })
		now := time.Date(2026, 12, 18, 10, 5, 42, 0, time.UTC)
		started := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC).Format(time.RFC3339Nano)
		pStarted := time.Date(2026, 12, 18, 10, 2, 32, 0, time.UTC).Format(time.RFC3339Nano)
		for _, proj := range []string{"quicktui", "very-long-project-name-that-would-otherwise-overflow-80-columns"} {
			prog := StartupProgress{
				Schema: 1, PID: 1, StartedAt: started, UpdatedAt: now.Format(time.RFC3339Nano),
				Step: StartupStepProjects, ProjectIndex: 3, ProjectTotal: 13, Project: proj,
				ProjectStartedAt: pStarted,
				Migration: &StartupMigration{
					Phase: MigrationPhaseWriting, FilesDone: 34120, FilesTotal: 184572,
					BytesDone: 2254857830, BytesTotal: 9556302848,
				},
			}
			for _, lang := range []string{"en", "cn", "ja"} {
				config.ApplyLanguageArgument([]string{"--lang", lang})
				line := FormatStartupStatusForWidth(prog, now, 80)
				testassert.True(t, ansi.StringWidth(line) <= 80, "lang=%s proj=%s width=%d > 80: %q", lang, proj, ansi.StringWidth(line), line)
				testassert.Contains(t, line, "[3/13]")
				testassert.Contains(t, line, "34,120/184,572")
				testassert.Contains(t, line, "18%")
				testassert.Contains(t, line, "3:10")
				testassert.Contains(t, line, "5:42")
			}
		}
	})

	t.Run("55-column terminal preserves percent and elapsed times across locales", func(t *testing.T) {
		t.Cleanup(func() { config.ApplyLanguageArgument(nil) })
		now := time.Date(2026, 12, 18, 10, 5, 42, 0, time.UTC)
		started := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC).Format(time.RFC3339Nano)
		pStarted := time.Date(2026, 12, 18, 10, 2, 32, 0, time.UTC).Format(time.RFC3339Nano)
		for _, proj := range []string{"quicktui", "quicktui-very-long-project-name-0123456789"} {
			for _, phase := range []string{MigrationPhaseWriting, MigrationPhaseScanning} {
				prog := StartupProgress{
					Schema: 1, PID: 1, StartedAt: started, UpdatedAt: now.Format(time.RFC3339Nano),
					Step: StartupStepProjects, ProjectIndex: 3, ProjectTotal: 13, Project: proj,
					ProjectStartedAt: pStarted,
					Migration: &StartupMigration{
						Phase: phase, FilesDone: 34120, FilesTotal: 184572,
						BytesDone: 2254857830, BytesTotal: 9556302848,
					},
				}
				for _, lang := range []string{"en", "cn", "ja"} {
					config.ApplyLanguageArgument([]string{"--lang", lang})
					line := FormatStartupStatusForWidth(prog, now, 55)
					testassert.True(t, ansi.StringWidth(line) <= 55, "lang=%s phase=%s proj=%s width=%d > 55: %q", lang, phase, proj, ansi.StringWidth(line), line)
					testassert.NotContains(t, line, "server.startup_", "lang=%s missing narrow translation: %q", lang, line)
					testassert.NotContains(t, line, "34,120/184,572", "lang=%s phase=%s proj=%s did not switch to narrow template: %q", lang, phase, proj, line)
					testassert.False(t, strings.HasSuffix(line, "18% · 3:"), "lang=%s phase=%s proj=%s truncated elapsed: %q", lang, phase, proj, line)
					testassert.Contains(t, line, "[3/13]", "lang=%s phase=%s proj=%s line=%q", lang, phase, proj, line)
					testassert.Contains(t, line, "18%", "lang=%s phase=%s proj=%s line=%q", lang, phase, proj, line)
					testassert.Contains(t, line, "3:10", "lang=%s phase=%s proj=%s line=%q", lang, phase, proj, line)
					testassert.Contains(t, line, "5:42", "lang=%s phase=%s proj=%s line=%q", lang, phase, proj, line)
				}
			}
		}
	})

	t.Run("60, 70, and unlimited widths keep compact and full output", func(t *testing.T) {
		t.Cleanup(func() { config.ApplyLanguageArgument(nil) })
		now := time.Date(2026, 12, 18, 10, 5, 42, 0, time.UTC)
		started := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC).Format(time.RFC3339Nano)
		pStarted := time.Date(2026, 12, 18, 10, 2, 32, 0, time.UTC).Format(time.RFC3339Nano)
		prog := StartupProgress{
			Schema: 1, PID: 1, StartedAt: started, UpdatedAt: now.Format(time.RFC3339Nano),
			Step: StartupStepProjects, ProjectIndex: 3, ProjectTotal: 13, Project: "quicktui",
			ProjectStartedAt: pStarted,
			Migration: &StartupMigration{
				Phase: MigrationPhaseWriting, FilesDone: 34120, FilesTotal: 184572,
				BytesDone: 2254857830, BytesTotal: 9556302848,
			},
		}
		for _, width := range []int{60, 70, 0} {
			for _, lang := range []string{"en", "cn", "ja"} {
				config.ApplyLanguageArgument([]string{"--lang", lang})
				line := FormatStartupStatusForWidth(prog, now, width)
				if width > 0 {
					testassert.True(t, ansi.StringWidth(line) <= width, "lang=%s width=%d got %d: %q", lang, width, ansi.StringWidth(line), line)
				}
				testassert.Contains(t, line, "[3/13]", "lang=%s width=%d line=%q", lang, width, line)
				testassert.Contains(t, line, "34,120/184,572", "lang=%s width=%d line=%q", lang, width, line)
				testassert.Contains(t, line, "18%", "lang=%s width=%d line=%q", lang, width, line)
				testassert.Contains(t, line, "3:10", "lang=%s width=%d line=%q", lang, width, line)
				testassert.Contains(t, line, "5:42", "lang=%s width=%d line=%q", lang, width, line)
			}
		}
		config.ApplyLanguageArgument([]string{"--lang", "en"})
		scanNow := time.Date(2026, 12, 18, 10, 15, 42, 0, time.UTC)
		scanProjStart := time.Date(2026, 12, 18, 10, 12, 32, 0, time.UTC).Format(time.RFC3339Nano)
		scanProg := StartupProgress{
			Schema: 1, PID: 1, StartedAt: started, UpdatedAt: scanNow.Format(time.RFC3339Nano),
			Step: StartupStepProjects, ProjectIndex: 3, ProjectTotal: 13, Project: "quicktui",
			ProjectStartedAt: scanProjStart,
			Migration: &StartupMigration{
				Phase: MigrationPhaseScanning, FilesDone: 34120, FilesTotal: 184572,
				BytesDone: 2254857830, BytesTotal: 9556302848,
			},
		}
		scanLine := FormatStartupStatusForWidth(scanProg, scanNow, 60)
		testassert.True(t, ansi.StringWidth(scanLine) <= 60, "width=%d > 60: %q", ansi.StringWidth(scanLine), scanLine)
		testassert.Eq(t, scanLine, "kander [3/13] q…: scanning 34,120/184,572 18% · 3:10 · 15:42")
	})

	t.Run("all three locales render localized progress text", func(t *testing.T) {
		t.Cleanup(func() { config.ApplyLanguageArgument(nil) })
		now := time.Date(2026, 12, 18, 10, 5, 0, 0, time.UTC)
		started := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC).Format(time.RFC3339Nano)
		for _, lang := range []string{"cn", "en", "ja"} {
			config.ApplyLanguageArgument([]string{"--lang", lang})
			for _, p := range []StartupProgress{
				{Schema: 1, StartedAt: started, Step: StartupStepEvents},
				{Schema: 1, StartedAt: started, Step: StartupStepRecovery},
				{Schema: 1, StartedAt: started, Step: StartupStepProjects, ProjectIndex: 1, ProjectTotal: 2, Project: "demo", ProjectStartedAt: started, StoreBytes: 2 * 1024 * 1024},
				{Schema: 1, StartedAt: started, Step: StartupStepProjects, ProjectIndex: 1, ProjectTotal: 2, Project: "demo", ProjectStartedAt: started, Migration: &StartupMigration{Phase: MigrationPhaseWriting, FilesDone: 5, FilesTotal: 10, BytesDone: 1024, BytesTotal: 2048}},
			} {
				text := FormatStartupStatus(p, now)
				testassert.False(t, text == "" || strings.Contains(text, "server.startup_"), "lang %s missing translation: %q", lang, text)
			}
			res := config.Text("server.startup_project_migrated", "demo", "10", "0:05")
			testassert.False(t, res == "" || strings.Contains(res, "server.startup_"), "lang %s missing migrated translation: %q", lang, res)
		}
	})
}

func TestWaitForStartupSignalCancelAfterTimeoutReapsChild(t *testing.T) {
	dir := t.TempDir()
	unlock := holdTestDataLock(t, dir)
	defer unlock()

	cmd := exec.Command("go", "version")
	if _, err := exec.LookPath("sleep"); err == nil {
		cmd = exec.Command("sleep", "60")
	} else {
		t.Skip("sleep binary not available")
	}
	testassert.NoErr(t, cmd.Start())
	exited := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(exited)
	}()
	t.Cleanup(func() {
		select {
		case <-exited:
		default:
			_ = cmd.Process.Kill()
			<-exited
		}
	})

	sigCtx, sigCancel := context.WithCancel(t.Context())
	defer sigCancel()
	timeoutCtx, timeoutCancel := context.WithTimeout(sigCtx, 40*time.Millisecond)
	defer timeoutCancel()
	ctx := WithCancelParent(timeoutCtx, sigCtx)

	ctl := Controller{
		ReadyPollInterval: 15 * time.Millisecond,
		ProgressInterval:  15 * time.Millisecond,
		ReadyProbe:        func(context.Context, string) (api.ServerInfo, bool) { return api.ServerInfo{}, false },
	}

	errCh := make(chan error, 1)
	go func() {
		_, err := ctl.waitForStartup(ctx, startupWaitOptions{
			dir:         dir,
			target:      "http://127.0.0.1:1",
			logPath:     filepath.Join(dir, "server.log"),
			refTime:     time.Now().UTC(),
			child:       cmd.Process,
			childExited: exited,
		})
		errCh <- err
	}()

	<-timeoutCtx.Done()
	time.Sleep(40 * time.Millisecond)
	select {
	case err := <-errCh:
		t.Fatalf("waitForStartup exited on deadline instead of staying alive: %v", err)
	default:
	}

	sigCancel()
	select {
	case err := <-errCh:
		testassert.ErrIs(t, err, context.Canceled, "parent signal cancellation after deadline must cancel wait")
	case <-time.After(2 * time.Second):
		t.Fatal("waitForStartup did not exit after parent signal cancellation")
	}

	select {
	case <-exited:
	case <-time.After(time.Second):
		t.Fatal("detached child process was not killed and reaped on cancellation")
	}
}
