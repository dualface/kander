package worker

import (
	"bytes"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/servicectl"
)

func workerLogOptions(t *testing.T, home string, own bool) Options {
	t.Helper()
	path := filepath.Join(home, "worker.log")
	if err := os.WriteFile(path, bytes.Repeat([]byte("old line\n"), 1000), 0600); err != nil {
		t.Fatal(err)
	}
	if !own {
		path = filepath.Join(t.TempDir(), "other.log")
	}
	file, err := fs.OpenAppendFile(filepath.Dir(path), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { file.Close() })
	writer := servicectl.NewLogWriter(file.File)
	return Options{Home: home, LogWriter: writer, LogLimit: 100, LogInterval: 5 * time.Millisecond, Logger: slog.New(slog.NewJSONHandler(writer, nil)), Now: time.Now, Tick: 5 * time.Millisecond}
}

func TestWorkerLogCapStopsOnIdleExitAndLeavesOtherFiles(t *testing.T) {
	for _, own := range []bool{true, false} {
		t.Run(map[bool]string{true: "own", false: "other"}[own], func(t *testing.T) {
			home := t.TempDir()
			o := workerLogOptions(t, home, own)
			o.IdleExit = 50 * time.Millisecond
			if err := Serve(t.Context(), o); err != nil {
				t.Fatal(err)
			}
			held, err := remote.WorkerHeld(home)
			if err != nil || held {
				t.Fatal("idle worker kept lock", err)
			}
			archive := filepath.Join(home, "worker.log.1.gz")
			if _, err := os.Stat(archive); own && err != nil || !own && !os.IsNotExist(err) {
				t.Fatal("wrong trim ownership", err)
			}
			// With no lock holder, no later check may touch an oversized log.
			data := bytes.Repeat([]byte("after exit\n"), 1000)
			path := filepath.Join(home, "worker.log")
			if err := os.WriteFile(path, data, 0600); err != nil {
				t.Fatal(err)
			}
			time.Sleep(20 * time.Millisecond)
			got, err := os.ReadFile(path)
			if err != nil || !bytes.Equal(got, data) {
				t.Fatal("capper still ran after idle exit", err)
			}
		})
	}
}

func TestWorkerLogCapStopsBeforeHandoverAndRestartsOnFailure(t *testing.T) {
	for _, managed := range []bool{false, true} {
		t.Run(map[bool]string{false: "failed-spawn", true: "managed-exit"}[managed], func(t *testing.T) {
			r := newHandoverRig(t, newHarness(t))
			o := workerLogOptions(t, r.home, true)
			r.w.o.LogWriter = o.LogWriter
			r.w.o.LogLimit = o.LogLimit
			r.w.o.LogInterval = o.LogInterval
			r.w.o.ExitOnHandover = managed
			r.w.startLogCap(t.Context())
			t.Cleanup(r.w.stopLogCap)
			opened := r.w.logCap
			stopped := func() bool {
				select {
				case <-opened.done:
					return true
				default:
					return false
				}
			}
			r.spawn = func(home, _ string) (Successor, error) {
				held, err := remote.WorkerHeld(home)
				if !stopped() || held || err != nil {
					t.Error("capper outlived lock at spawn", held, err)
				}
				return nil, errors.New("test failed spawn")
			}
			result := r.handover(t)
			if !stopped() {
				t.Fatal("handover kept old capper")
			}
			if managed {
				if result != handoverDone || r.w.logCap != nil || r.lock.file != nil {
					t.Fatal("managed handover retained capper or lock")
				}
			} else {
				if result != handoverNone || r.w.logCap == nil || r.w.logCap == opened || r.lock.file == nil {
					t.Fatal("failed handover did not restart capper under lock")
				}
			}
		})
	}
}

// StartWorker supplies the real detached stdout/stderr handle. The child
// uses run -> runWorker -> Serve in a temporary home and stops by request.
func TestDetachedWorkerLogHandleEnablesCap(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux detached descriptor regression")
	}
	home := t.TempDir()
	file, err := os.Create(filepath.Join(home, "worker.log"))
	if err != nil {
		t.Fatal(err)
	}
	chunk := bytes.Repeat([]byte("old line\n"), 8192)
	for size := 0; size <= servicectl.LogCap; size += len(chunk) {
		if _, err := file.Write(chunk); err != nil {
			file.Close()
			t.Fatal(err)
		}
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}

	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	child, err := remote.StartWorker(home, executable, probeModeEnv+"=log-cap", config.EnvConfig+"="+filepath.Join(t.TempDir(), "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if !child.Exited() {
			p, _ := os.FindProcess(child.PID())
			p.Kill()
			waitFor(t, "test worker exit", child.Exited)
		}
	})
	waitFor(t, "production worker log cap", func() bool { _, err := os.Stat(filepath.Join(home, "worker.log.1.gz")); return err == nil })
	if stopped, err := remote.StopWorker(t.Context(), home, 5*time.Millisecond, 5*time.Second); err != nil || !stopped {
		t.Fatal("temporary worker stop", stopped, err)
	}
	waitFor(t, "detached test worker exit", child.Exited)
}

func serveLogCapChild() int {
	// The subprocess uses the production log wiring, without resolving the
	// developer's login environment or subscribing to registry changes.
	platformResolver = func() EnvironmentResolver { return nil }
	platformWatcher = func() EnvironmentWatcher { return nil }
	return run()
}
