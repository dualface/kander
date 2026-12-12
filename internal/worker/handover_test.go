package worker

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/config"
	kfs "github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/version"
)

const (
	probeModeEnv    = "KANDER_WORKER_PROBE_MODE"
	probePIDFileEnv = "KANDER_WORKER_PROBE_PID_FILE"
)

// TestMain lets the test binary play the part of a kander executable for the
// default probe: `<test binary> version` behaves as the mode in the
// environment says.
func TestMain(m *testing.M) {
	if mode := os.Getenv(probeModeEnv); mode != "" {
		os.Exit(playProbeTarget(mode))
	}
	os.Exit(m.Run())
}

func playProbeTarget(mode string) int {
	switch mode {
	case "pending-start":
		path := os.Getenv(probePIDFileEnv)
		if err := os.WriteFile(path, []byte("started"), 0o600); err != nil {
			return 1
		}
		for range 1500 {
			if _, err := os.Stat(path + ".finish"); err == nil {
				return 0
			}
			time.Sleep(10 * time.Millisecond)
		}
		return 2
	case "log-cap":
		return serveLogCapChild()
	case "ok":
		fmt.Println("kander v-test")
		return 0
	case "no-prefix":
		fmt.Println("hello")
		return 0
	case "fail":
		fmt.Fprintln(os.Stderr, "no such command")
		return 3
	case "hang":
		// Leave a descendant behind that outlives its parent unless the whole
		// tree is killed.
		child, err := startSleeper()
		if err != nil {
			return 1
		}
		_ = os.WriteFile(os.Getenv(probePIDFileEnv), []byte(strconv.Itoa(child)), 0o600)
		time.Sleep(time.Minute)
		return 0
	case "sleep":
		time.Sleep(time.Minute)
		return 0
	case "env":
		// A started successor reports the managed mode it was given.
		_ = os.WriteFile(os.Getenv(probePIDFileEnv), []byte(os.Getenv(process.EnvManaged)), 0o600)
		return 0
	}
	return 2
}

// startSleeper starts a copy of the test binary that only sleeps and returns
// its process ID.
func startSleeper() (int, error) {
	self, err := os.Executable()
	if err != nil {
		return 0, err
	}
	cmd := exec.Command(self, "version")
	cmd.Env = append(os.Environ(), probeModeEnv+"=sleep")
	if err := cmd.Start(); err != nil {
		return 0, err
	}
	return cmd.Process.Pid, nil
}

// logSink collects the JSON log lines of a worker.
type logSink struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (s *logSink) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.Write(p)
}

func (s *logSink) find(msg string) map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, line := range strings.Split(s.buf.String(), "\n") {
		var record map[string]any
		if json.Unmarshal([]byte(line), &record) == nil && record["msg"] == msg {
			return record
		}
	}
	return nil
}

type fakeSuccessor struct {
	pid    int
	exited atomic.Bool
}

func (f *fakeSuccessor) PID() int     { return f.pid }
func (f *fakeSuccessor) Exited() bool { return f.exited.Load() }

// rig runs Serve against the harness with every process-touching step
// replaced, and a real file standing in for the worker's executable.
type rig struct {
	*harness
	exe        string
	v1         os.FileInfo
	sink       *logSink
	identities atomic.Int32
	probes     atomic.Int32
	spawns     atomic.Int32
	probe      func() error
	spawn      func(home, executable string) (Successor, error)
	timeout    time.Duration
	mu         sync.Mutex
	delivered  []string
}

func newRig(t *testing.T) *rig { return newRigOn(t, newHarness(t)) }

// newRigOn builds a rig on a harness the test prepared, for example one with a
// wrapped server.
func newRigOn(t *testing.T, h *harness) *rig {
	r := &rig{harness: h, sink: &logSink{}, timeout: 2 * time.Second}
	r.exe = filepath.Join(t.TempDir(), "kander")
	r.writeExecutable("v1")
	// Renaming a new file over the old one frees the old inode, and a file
	// system such as ext4 may hand the same number to the next new file, which
	// os.SameFile would then take for the file the worker started with. A hard
	// link keeps the inode of v1 taken until the temporary directory is removed.
	// A running worker holds its own binary open, so this affects tests only.
	if err := os.Link(r.exe, r.exe+".v1"); err != nil {
		t.Fatal(err)
	}
	var err error
	if r.v1, err = fileIdentity(r.exe); err != nil {
		t.Fatal(err)
	}
	r.probe = func() error { return nil }
	r.spawn = func(string, string) (Successor, error) { return nil, errors.New("no spawn expected") }
	return r
}

// writeExecutable replaces the file the way an upgrade does: a new file is
// renamed over the old path. The rename goes through internal/fs because the
// worker opens the path every tick, and on Windows that open does not share
// DELETE, so a bare os.Rename of the same moment fails with access denied;
// internal/fs retries that busy rename for a bounded time.
func (r *rig) writeExecutable(content string) {
	if err := kfs.WriteExecutableAtomicInherited(filepath.Dir(r.exe), r.exe, []byte(content), true); err != nil {
		r.t.Fatal(err)
	}
}

func (r *rig) options() Options {
	return Options{
		Home:              r.home,
		CreateRequestFile: testRequestFiles(r.t),
		Tick:              5 * time.Millisecond,
		Logger:            slog.New(slog.NewJSONHandler(r.sink, nil)),
		Now:               r.now,
		Stop:              func(int) error { return nil },
		Resolve: func(AgentAddress) (*Target, error) {
			return &Target{Prompt: func(text string) error {
				r.mu.Lock()
				defer r.mu.Unlock()
				r.delivered = append(r.delivered, text)
				return nil
			}}, nil
		},
		Executable: func() (string, error) { return r.exe, nil },
		Identity: func(path string) (os.FileInfo, error) {
			r.identities.Add(1)
			return fileIdentity(path)
		},
		Probe: func(context.Context, string) error {
			r.probes.Add(1)
			return r.probe()
		},
		Spawn: func(home, executable string) (Successor, error) {
			r.spawns.Add(1)
			return r.spawn(home, executable)
		},
		ConfirmTimeout: r.timeout,
		ConfirmPoll:    5 * time.Millisecond,
	}
}

func (r *rig) deliveries() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.delivered)
}

// serve runs a worker loop once it has recorded its executable; the result
// channel yields Serve's return value.
func (r *rig) serve(ctx context.Context) <-chan error {
	done := make(chan error, 1)
	go func() { done <- Serve(ctx, r.options()) }()
	waitFor(r.t, "the worker start", func() bool { return r.sink.find("worker started") != nil })
	return done
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// ticks waits until the worker checked its executable n more times.
func (r *rig) ticks(n int32) {
	r.t.Helper()
	target := r.identities.Load() + n
	waitFor(r.t, "worker ticks", func() bool { return r.identities.Load() >= target })
}

// expectRenewal advances the clock one renewal interval and waits until the
// credential shows a renewal at the new time.
func (r *rig) expectRenewal() {
	r.t.Helper()
	r.advance(16 * time.Second)
	waitFor(r.t, "a renewal", func() bool { return r.credential().RenewedAt.Equal(r.now()) })
}

func finish(t *testing.T, done <-chan error, cancel context.CancelFunc) {
	t.Helper()
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Serve: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Serve did not return")
	}
}

// homeBytes reads every private file of the client home except the worker's
// own lock, log and record.
func homeBytes(t *testing.T, home string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(home, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || d.Name() == remote.WorkerLockName || d.Name() == remote.WorkerRecordName || d.Name() == "worker.log" {
			return err
		}
		data, err := os.ReadFile(path)
		files[path] = string(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func TestServeLogsTheWorkerStart(t *testing.T) {
	r := newRig(t)
	ctx, cancel := context.WithCancel(t.Context())
	done := r.serve(ctx)
	finish(t, done, cancel)
	got := r.sink.find("worker started")
	if got["version"] != version.String() || got["pid"] != float64(os.Getpid()) || got["executable"] != r.exe {
		t.Fatalf("start log lacks version, pid or executable: %v", got)
	}
}

func TestNoHandoverWhileTheExecutableIsUnchanged(t *testing.T) {
	r := newRig(t)
	r.claimed("unchanged")
	ctx, cancel := context.WithCancel(t.Context())
	done := r.serve(ctx)
	r.ticks(10)
	finish(t, done, cancel)
	if r.probes.Load() != 0 || r.spawns.Load() != 0 {
		t.Fatalf("an unchanged executable must not be probed or replaced: probes=%d spawns=%d", r.probes.Load(), r.spawns.Load())
	}
}

func TestHandoverToTheReplacedBinary(t *testing.T) {
	r := newRig(t)
	p, c := r.claimed("handover", true)
	b := r.project("host-b")
	if _, err := b.CreateRequest(t.Context(), "", c.TaskID, api.NewCollabRequest{Kind: api.RequestFix, Message: "fix the test", TargetGeneration: 1}); err != nil {
		t.Fatal(err)
	}
	successorCtx, stopSuccessor := context.WithCancel(t.Context())
	successor := make(chan error, 1)
	var spawnHome, spawnExe string
	var lockFree bool
	var before map[string]string
	r.spawn = func(home, executable string) (Successor, error) {
		spawnHome, spawnExe = home, executable
		held, err := remote.WorkerHeld(home)
		lockFree = err == nil && !held
		before = homeBytes(t, home)
		// The new worker is a second Serve on the same client home.
		go func() { successor <- Serve(successorCtx, r.options()) }()
		return &fakeSuccessor{pid: 4321}, nil
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := r.serve(ctx)
	r.advance(16 * time.Second)
	waitFor(t, "the first delivery", func() bool { return r.deliveries() == 1 })
	r.mu.Lock()
	line := r.delivered[0]
	r.mu.Unlock()
	oldDir := filepath.Dir(pathFromRequestPointer(t, line))
	if _, err := os.Stat(oldDir); err != nil {
		t.Fatalf("request file was not kept before handover: %v", err)
	}

	r.writeExecutable("v2")
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("a handover ends Serve with nil: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the worker did not hand over")
	}
	requireRequestDirRemoved(t, oldDir)
	if got := r.spawns.Load(); got != 1 || spawnHome != r.home || spawnExe != r.exe {
		t.Fatalf("one start with the recorded path and home expected: n=%d home=%q exe=%q", got, spawnHome, spawnExe)
	}
	if !lockFree {
		t.Fatal("worker.lock must be released before the new worker starts")
	}
	if after := homeBytes(t, r.home); fmt.Sprint(after) != fmt.Sprint(before) {
		t.Fatalf("a handover must not write credentials:\nbefore %v\nafter  %v", before, after)
	}
	log := r.sink.find("worker handed over")
	if log == nil || log["old_version"] != version.String() || log["executable"] != r.exe || log["new_pid"] != float64(4321) {
		t.Fatalf("handover log lacks old version, path or new PID: %v", log)
	}

	r.expectRenewal()
	shown, err := p.Show(t.Context(), c.TaskID)
	if err != nil || shown.Claim.Generation != c.Generation || r.credential().Generation != c.Generation {
		t.Fatalf("the new worker renews the same claim: %+v %v", shown.Claim, err)
	}
	if got := r.deliveries(); got != 1 {
		t.Fatalf("a request delivered before the handover is not delivered again: %d", got)
	}
	finish(t, successor, stopSuccessor)
}

func TestProbeFailureKeepsServingAndBacksOff(t *testing.T) {
	r := newRig(t)
	r.claimed("probe-fails")
	r.probe = func() error { return errors.New("exit 3") }
	ctx, cancel := context.WithCancel(t.Context())
	done := r.serve(ctx)
	r.writeExecutable("v2")
	waitFor(t, "the first probe", func() bool { return r.probes.Load() == 1 })
	// The worker logs the failure and records the failed identity after the
	// probe returns; wait for its next check so both have happened.
	r.ticks(1)
	if r.sink.find("replaced worker binary is not usable; handover skipped") == nil {
		t.Fatal("a failed probe is logged")
	}
	for range 3 {
		r.expectRenewal()
		r.ticks(2)
	}
	if r.probes.Load() != 1 {
		t.Fatalf("the failed file identity is not probed again within a minute: %d", r.probes.Load())
	}
	r.writeExecutable("v3")
	v3, err := fileIdentity(r.exe)
	if err != nil {
		t.Fatal(err)
	}
	if os.SameFile(r.v1, v3) {
		t.Fatal("v3 reuses the inode of v1; the file identity check cannot see the replacement")
	}
	waitFor(t, "an immediate probe of the new identity", func() bool { return r.probes.Load() == 2 })
	// The worker reads the clock for the failure time after the probe returns;
	// wait for its next check before the fake clock moves.
	r.ticks(1)
	for range 4 {
		r.expectRenewal()
	}
	r.ticks(2)
	if r.probes.Load() != 3 {
		t.Fatalf("a minute later the identity is probed again: %d", r.probes.Load())
	}
	if r.spawns.Load() != 0 {
		t.Fatal("a failed probe never starts a worker")
	}
	finish(t, done, cancel)
}

func TestMissingExecutableIsNotProbed(t *testing.T) {
	r := newRig(t)
	r.claimed("missing")
	ctx, cancel := context.WithCancel(t.Context())
	done := r.serve(ctx)
	r.ticks(2)
	if err := os.Remove(r.exe); err != nil {
		t.Fatal(err)
	}
	r.expectRenewal()
	r.ticks(5)
	if r.probes.Load() != 0 || r.spawns.Load() != 0 {
		t.Fatalf("a path that cannot be read is neither probed nor replaced: probes=%d spawns=%d", r.probes.Load(), r.spawns.Load())
	}
	finish(t, done, cancel)
}

func TestSpawnFailureTakesTheLockBackAndBacksOff(t *testing.T) {
	r := newRig(t)
	r.claimed("spawn-fails")
	r.spawn = func(string, string) (Successor, error) { return nil, errors.New("exec format error") }
	ctx, cancel := context.WithCancel(t.Context())
	done := r.serve(ctx)
	r.writeExecutable("v2")
	waitFor(t, "the start attempt", func() bool { return r.spawns.Load() == 1 })
	waitFor(t, "the lock back", func() bool { held, _ := remote.WorkerHeld(r.home); return held })
	r.expectRenewal()
	r.ticks(5)
	if r.probes.Load() != 1 || r.spawns.Load() != 1 {
		t.Fatalf("the same identity is not tried again within a minute: probes=%d spawns=%d", r.probes.Load(), r.spawns.Load())
	}
	finish(t, done, cancel)
}

func TestSuccessorThatExitsIsNotTrusted(t *testing.T) {
	r := newRig(t)
	r.claimed("successor-exits")
	r.spawn = func(string, string) (Successor, error) {
		s := &fakeSuccessor{pid: 4321}
		s.exited.Store(true)
		return s, nil
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := r.serve(ctx)
	r.writeExecutable("v2")
	waitFor(t, "the start attempt", func() bool { return r.spawns.Load() == 1 })
	waitFor(t, "the lock back", func() bool { held, _ := remote.WorkerHeld(r.home); return held })
	r.expectRenewal()
	if r.sink.find("worker handed over") != nil {
		t.Fatal("an exited worker is not a handover")
	}
	finish(t, done, cancel)
}

func TestSuccessorThatNeverTakesTheLockIsNotTrusted(t *testing.T) {
	r := newRig(t)
	r.claimed("successor-idle")
	r.timeout = 50 * time.Millisecond
	r.spawn = func(string, string) (Successor, error) { return &fakeSuccessor{pid: 4321}, nil }
	ctx, cancel := context.WithCancel(t.Context())
	done := r.serve(ctx)
	r.writeExecutable("v2")
	waitFor(t, "the start attempt", func() bool { return r.spawns.Load() == 1 })
	waitFor(t, "the lock back", func() bool { held, _ := remote.WorkerHeld(r.home); return held })
	r.expectRenewal()
	if r.sink.find("worker handed over") != nil {
		t.Fatal("a worker that holds no lock is not a handover")
	}
	finish(t, done, cancel)
}

func TestProbeExecutable(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		mode string
		ok   bool
	}{{"ok", true}, {"fail", false}, {"no-prefix", false}} {
		t.Run(tc.mode, func(t *testing.T) {
			t.Setenv(probeModeEnv, tc.mode)
			err := probeExecutable(t.Context(), self, 5*time.Second)
			if (err == nil) != tc.ok {
				t.Fatalf("mode %s: err=%v", tc.mode, err)
			}
		})
	}
}

func TestProbeExecutableTimeoutReapsTheProcessTree(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	pidFile := filepath.Join(t.TempDir(), "child.pid")
	t.Setenv(probeModeEnv, "hang")
	t.Setenv(probePIDFileEnv, pidFile)
	if err := probeExecutable(t.Context(), self, time.Second); err == nil {
		t.Fatal("a probe past its timeout fails")
	}
	data, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatalf("the probed process never started its child: %v", err)
	}
	pid, err := strconv.Atoi(string(data))
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the descendant to be gone", func() bool {
		_, err := process.ObserveProcess(t.Context(), pid)
		return errors.Is(err, process.ErrProcessGone)
	})
}

// Hold real heartbeat and policy responses at the client boundary. Their
// cancellation must complete while this worker still owns the lock.
type handoverTransport struct {
	t                    *testing.T
	home                 string
	heartbeats, policies atomic.Int32
}

func (p *handoverTransport) checkLock() {
	if held, err := remote.WorkerHeld(p.home); err != nil || !held {
		p.t.Errorf("background work without worker.lock: held=%v err=%v", held, err)
	}
}

func (p *handoverTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	res, err := http.DefaultTransport.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	var active *atomic.Int32
	switch {
	case req.URL.Path == api.HostHeartbeatRoute:
		active = &p.heartbeats
	case strings.HasSuffix(req.URL.Path, "/policy"):
		active = &p.policies
	default:
		return res, nil
	}
	defer res.Body.Close()
	if active.Add(1) != 1 {
		p.t.Errorf("concurrent requests to %s", req.URL.Path)
	}
	defer active.Add(-1)
	<-req.Context().Done()
	p.checkLock()
	return nil, req.Context().Err()
}

func TestHandoverDrainsBackgroundWorkUnderLock(t *testing.T) {
	for _, outcome := range []string{"success", "spawn failure", "confirm failure", "taken", "managed exit"} {
		t.Run(outcome, func(t *testing.T) {
			ctx := t.Context()
			t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))
			if _, err := config.Save(config.DefaultConfig()); err != nil {
				t.Fatal(err)
			}
			r := newRig(t)
			t.Setenv(remote.EnvClientHome, r.home)
			p := &handoverTransport{t: t, home: r.home}
			client.SetDefaultTransport(p)
			defer client.SetDefaultTransport(nil)
			project := r.project("host-a")
			cred := remote.Credential{ServerURL: r.http.URL, ClientID: "host-a", ProjectID: project.ID()}
			if _, err := remote.RegisterProject(r.home, r.http.URL, "demo", t.TempDir(), r.now()); err != nil {
				t.Fatal(err)
			}
			lock := &workerLock{home: r.home}
			if err := lock.acquire(ctx); err != nil {
				t.Fatal(err)
			}
			defer lock.release()
			next := &workerLock{home: r.home}
			defer next.release()
			o := r.options()
			o.AcceptOrders = true
			o.Version = func() string { return "dev" }
			o.HostRescan = time.Hour
			o.ExitOnHandover = outcome == "managed exit"
			o.waitForAckPoll = func(ctx context.Context, _ time.Time) bool { return ctx.Err() == nil }
			self, err := newHandover(o)
			if err != nil {
				t.Fatal(err)
			}
			r.writeExecutable("v2")
			var probes atomic.Int32
			drained := func() {
				t.Helper()
				if p.heartbeats.Load() != 0 || p.policies.Load() != 0 || probes.Load() != 0 {
					t.Fatal("background work survived lock release")
				}
			}
			r.spawn = func(string, string) (Successor, error) {
				drained()
				switch outcome {
				case "spawn failure":
					return nil, errors.New("failed to spawn")
				case "taken":
					if err := next.acquire(ctx); err != nil {
						t.Fatal(err)
					}
					return nil, errors.New("another worker took over")
				}
				return &fakeSuccessor{pid: 123}, nil
			}
			successor := newLoop(o)
			defer successor.stopHost()
			o.Held = func(string) (bool, error) {
				drained()
				if outcome == "confirm failure" {
					return false, errors.New("confirmation failed")
				}
				if err := next.acquire(ctx); err != nil {
					t.Fatal(err)
				}
				successor.startHost(ctx)
				waitFor(t, "successor heartbeat", func() bool { return p.heartbeats.Load() == 1 })
				c, err := client.New(r.http.URL, "host-a")
				if err != nil {
					t.Fatal(err)
				}
				list, err := c.Hosts(ctx)
				if err != nil || len(list.Hosts) != 1 || list.Hosts[0].Conflict != "" || list.Hosts[0].WorkerID != successor.instance {
					t.Fatalf("unexpected hosts during confirmation: %+v, %v", list, err)
				}
				return true, nil
			}
			w := newLoop(o)
			defer w.closeRequestFiles()
			defer w.stopRenewals()
			w.startHost(ctx)
			defer w.stopHost()
			w.startPolicyRefresh(ctx)
			defer w.stopPolicyRefresh()
			defer w.stopAckObservers()
			hint := api.Renewal{PolicyEpoch: "epoch", PolicyRevision: 1}
			w.notePolicy(cred, hint)
			dir, path, err := o.CreateRequestFile("pending")
			if err != nil {
				t.Fatal(err)
			}
			scope := w.keepRequestFile(ctx, keyOf(cred), "request", dir, r.now().Add(requestFileRetention))
			var calls atomic.Int32
			w.startAckObserver(scope, "request", 1, scope.files["request"].srvState, r.now(), "window", "marker", func(ctx context.Context, _ string) (bool, error) {
				probes.Add(1)
				defer probes.Add(-1)
				if calls.Add(1) == 1 {
					<-ctx.Done()
					p.checkLock()
					return false, ctx.Err()
				}
				p.checkLock()
				return true, nil
			})
			waitFor(t, "in-flight background work", func() bool { return p.heartbeats.Load() == 1 && p.policies.Load() == 1 && probes.Load() == 1 })
			got, err := w.tryHandover(ctx, self, lock)
			if err != nil {
				t.Fatal(err)
			}
			switch outcome {
			case "spawn failure", "confirm failure":
				if got != handoverNone || lock.file == nil || scope.ctx.Err() != nil {
					t.Fatalf("failed to resume: %v", got)
				}
				if data, err := os.ReadFile(path); err != nil || string(data) != "pending" {
					t.Fatalf("request lost: %q, %v", data, err)
				}
				w.notePolicy(cred, hint)
				waitFor(t, "resumed background work", func() bool {
					return p.heartbeats.Load() == 1 && p.policies.Load() == 1 && scope.snapshotResults()["request"].note == ackedNote
				})
			default:
				want := handoverDone
				if outcome == "taken" {
					want = handoverTaken
				}
				if got != want || w.hostStop != nil || w.policies != nil || calls.Load() != 1 {
					t.Fatalf("old worker restarted: %v", got)
				}
				successor.stopHost()
				drained()
			}
		})
	}
}

func TestHandoverKeepsCompletedAckAcrossPause(t *testing.T) {
	h := newHarness(t)
	w := h.loop
	w.o.waitForAckPoll = func(ctx context.Context, _ time.Time) bool { return ctx.Err() == nil }
	dir, _, err := w.o.CreateRequestFile("pending")
	if err != nil {
		t.Fatal(err)
	}
	scope := w.keepRequestFile(t.Context(), credentialKey{}, "request", dir, h.now().Add(requestFileRetention))
	seen := make(chan struct{})
	w.startAckObserver(scope, "request", 1, scope.files["request"].srvState, h.now(), "window", "marker", func(ctx context.Context, _ string) (bool, error) {
		close(seen)
		<-ctx.Done()
		return true, nil
	})
	<-seen
	w.stopAckObservers()
	h.advance(ackWindow)
	w.resumeAckObservers()
	w.ackObservers.Wait()
	if got := scope.snapshotResults()["request"].note; got != ackedNote {
		t.Fatalf("ack lost across pause: %s", got)
	}
}

func TestHandoverWaitsForDetachedStart(t *testing.T) {
	for _, outcome := range []string{"success", "rollback"} {
		t.Run(outcome, func(t *testing.T) {
			ctx := t.Context()
			const origin = "https://example.invalid/app.git"
			t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))
			if _, err := config.Save(config.DefaultConfig()); err != nil {
				t.Fatal(err)
			}
			var reports atomic.Int32
			h := newHarnessWrapped(t, 0, func(next http.Handler) http.Handler {
				return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					switch {
					case strings.HasSuffix(r.URL.Path, "/start-orders/so-1"):
						_ = json.NewEncoder(w).Encode(api.StartOrder{ID: "so-1", State: api.StartOrderAccepted})
					case strings.HasSuffix(r.URL.Path, "/start-orders/so-1/fail"):
						reports.Add(1)
						_ = json.NewEncoder(w).Encode(api.StartOrder{ID: "so-1", State: api.StartOrderFailed})
					default:
						next.ServeHTTP(w, r)
					}
				})
			})
			t.Setenv(remote.EnvClientHome, h.home)
			cl, err := client.New(h.http.URL, "host-a")
			if err != nil {
				t.Fatal(err)
			}
			project, err := cl.Register(ctx, "app", origin)
			if err != nil {
				t.Fatal(err)
			}
			root := t.TempDir()
			for _, args := range [][]string{{"init", "-q", root}, {"-C", root, "remote", "add", "origin", origin}} {
				if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
					t.Fatalf("git: %v %s", err, out)
				}
			}
			overlay := fmt.Sprintf(`{"server":{"url":%q},"project":{"name":"app"}}`, h.http.URL)
			if err := os.WriteFile(filepath.Join(root, config.OverlayFilename), []byte(overlay), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := remote.RegisterProject(h.home, h.http.URL, "app", root, h.now()); err != nil {
				t.Fatal(err)
			}
			marker := filepath.Join(t.TempDir(), "child")
			t.Setenv(probeModeEnv, "pending-start")
			t.Setenv(probePIDFileEnv, marker)
			r := newRigOn(t, h)
			o := r.options()
			o.AcceptOrders = true
			o.HostRescan = time.Hour
			o.HeartbeatWait = time.Second
			o.Version = func() string { return "dev" }
			var starts atomic.Int32
			o.StartExecutable = func() (string, error) { starts.Add(1); return os.Executable() }
			o.Held = func(string) (bool, error) { return true, nil }
			r.spawn = func(string, string) (Successor, error) {
				if outcome == "rollback" {
					return nil, errors.New("spawn failed")
				}
				return &fakeSuccessor{pid: 123}, nil
			}
			w := newLoop(o)
			lock := &workerLock{home: r.home}
			if err := lock.acquire(ctx); err != nil {
				t.Fatal(err)
			}
			defer lock.release()
			self, err := newHandover(o)
			if err != nil {
				t.Fatal(err)
			}
			r.writeExecutable("v2")
			w.startRenewals(ctx)
			defer w.stopRenewals()
			defer w.stopPolicyRefresh()
			w.startHost(ctx)
			defer w.stopHost()
			host := w.host
			order := queuedOrder{client: cl, order: api.StartOrder{ProjectID: project.ID, ID: "so-1", TaskID: "example", State: api.StartOrderAccepted}}
			host.queue <- order
			waitFor(t, "detached child", func() bool { _, err := os.Stat(marker); return err == nil })
			renewals := w.renewing
			if got, err := w.tryHandover(ctx, self, lock); err != nil || got != handoverNone || lock.file == nil || w.renewing != renewals || r.spawns.Load() != 0 {
				t.Fatalf("released while start pending: %v %v", got, err)
			}
			// Even an already queued order cannot slip between this one and the retry.
			host.queue <- order
			if err := os.WriteFile(marker+".finish", nil, 0o600); err != nil {
				t.Fatal(err)
			}
			waitFor(t, "start settled", func() bool { host.mu.Lock(); defer host.mu.Unlock(); return !host.running && reports.Load() == 1 })
			want := handoverDone
			if outcome == "rollback" {
				want = handoverNone
			}
			if got, err := w.tryHandover(ctx, self, lock); err != nil || got != want || starts.Load() != 1 || r.spawns.Load() != 1 {
				t.Fatalf("retry: %v %v starts=%d spawns=%d", got, err, starts.Load(), r.spawns.Load())
			}
		})
	}
}
