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
	"runtime"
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
	"github.com/dualface/kander/v2/internal/install"
	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
	"github.com/dualface/kander/v2/internal/version"
)

const (
	probeModeEnv    = "KANDER_WORKER_PROBE_MODE"
	probePIDFileEnv = "KANDER_WORKER_PROBE_PID_FILE"
)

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

		_ = os.WriteFile(os.Getenv(probePIDFileEnv), []byte(os.Getenv(process.EnvManaged)), 0o600)
		return 0
	case "env-owner":
		_ = os.WriteFile(os.Getenv(probePIDFileEnv), []byte(os.Getenv(process.EnvManaged)+"|"+os.Getenv(process.EnvMSIXOwner)), 0o600)
		return 0
	}
	return 2
}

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

func newRigOn(t *testing.T, h *harness) *rig {
	r := &rig{harness: h, sink: &logSink{}, timeout: 2 * time.Second}
	r.exe = filepath.Join(t.TempDir(), "kander")
	r.writeExecutable("v1")
	testassert.
		NoErr(t, os.Link(r.exe, r.exe+".v1"))
	var err error
	r.v1, err = fileIdentity(r.exe)
	testassert.NoErr(t, err)
	r.probe = func() error { return nil }
	r.spawn = func(string, string) (Successor, error) { return nil, errors.New("no spawn expected") }
	return r
}

func (r *rig) writeExecutable(content string) {
	testassert.NoErr(r.t, kfs.WriteExecutableAtomicInherited(filepath.Dir(r.exe), r.exe, []byte(content), true))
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
		testassert.False(t, time.Now().After(deadline), "timed out waiting for %s", what)
		time.Sleep(2 * time.Millisecond)
	}
}

func (r *rig) ticks(n int32) {
	r.t.Helper()
	target := r.identities.Load() + n
	waitFor(r.t, "worker ticks", func() bool { return r.identities.Load() >= target })
}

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
		testassert.NoErr(t, err, "Serve")
	case <-time.After(5 * time.Second):
		t.Fatal("Serve did not return")
	}
}

func homeBytes(t *testing.T, home string) map[string]string {
	t.Helper()
	files := map[string]string{}
	testassert.NoErr(t, filepath.WalkDir(home, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || d.Name() == remote.WorkerLockName || d.Name() == remote.WorkerRecordName || d.Name() == "worker.log" {
			return err
		}
		data, err := os.ReadFile(path)
		files[path] = string(data)
		return err
	}))
	return files
}

func TestServeLogsTheWorkerStart(t *testing.T) {
	r := newRig(t)
	ctx, cancel := context.WithCancel(t.Context())
	done := r.serve(ctx)
	finish(t, done, cancel)
	got := r.sink.find("worker started")
	testassert.False(t, got["version"] != version.String() || got["pid"] != float64(os.Getpid()) || got["executable"] != r.exe, "start log lacks version, pid or executable: %v", got)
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
	testassert.NoErr(t, testassert.ErrOf(b.CreateRequest(t.Context(), "", c.TaskID, api.NewCollabRequest{Kind: api.RequestNote, Message: "fix the test", TargetGeneration: 1})))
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
	testassert.NoErr(t, testassert.ErrOf(os.Stat(oldDir)), "request file was not kept before handover")

	r.writeExecutable("v2")
	select {
	case err := <-done:
		testassert.NoErr(t, err, "a handover ends Serve with nil")
	case <-time.After(5 * time.Second):
		t.Fatal("the worker did not hand over")
	}
	requireRequestDirRemoved(t, oldDir)
	got := r.spawns.Load()
	testassert.False(t, got != 1 || spawnHome != r.home || spawnExe != r.exe, "one start with the recorded path and home expected: n=%d home=%q exe=%q", got, spawnHome, spawnExe)
	testassert.True(t, lockFree, "worker.lock must be released before the new worker starts")
	after := homeBytes(t, r.home)
	testassert.False(t, fmt.Sprint(after) != fmt.Sprint(before), "a handover must not write credentials:\nbefore %v\nafter  %v", before, after)
	log := r.sink.find("worker handed over")
	testassert.False(t, log == nil || log["old_version"] != version.String() || log["executable"] != r.exe || log["new_pid"] != float64(4321), "handover log lacks old version, path or new PID: %v", log)

	r.expectRenewal()
	shown, err := p.Show(t.Context(), c.TaskID)
	testassert.False(t, err != nil || shown.Claim.Generation != c.Generation || r.credential().Generation != c.Generation, "the new worker renews the same claim: %+v %v", shown.Claim, err)
	testassert.Eq(t, r.deliveries(), 1, "a request delivered before the handover is not delivered again")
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

	r.ticks(1)
	testassert.NotNil(t, r.sink.find("replaced worker binary is not usable; handover skipped"), "a failed probe is logged")
	for range 3 {
		r.expectRenewal()
		r.ticks(2)
	}
	testassert.Eq(t, r.probes.Load(), 1, "the failed file identity is not probed again within a minute")
	r.writeExecutable("v3")
	v3, err := fileIdentity(r.exe)
	testassert.NoErr(t, err)
	testassert.False(t, os.SameFile(r.v1, v3), "v3 reuses the inode of v1; the file identity check cannot see the replacement")
	waitFor(t, "an immediate probe of the new identity", func() bool { return r.probes.Load() == 2 })

	r.ticks(1)
	for range 4 {
		r.expectRenewal()
	}
	r.ticks(2)
	testassert.Eq(t, r.probes.Load(), 3, "a minute later the identity is probed again")
	testassert.Eq(t, r.spawns.Load(), 0, "a failed probe never starts a worker")
	finish(t, done, cancel)
}

func TestMissingExecutableIsNotProbed(t *testing.T) {
	r := newRig(t)
	r.claimed("missing")
	ctx, cancel := context.WithCancel(t.Context())
	done := r.serve(ctx)
	r.ticks(2)
	testassert.NoErr(t, os.Remove(r.exe))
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
	testassert.Nil(t, r.sink.find("worker handed over"), "an exited worker is not a handover")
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
	testassert.Nil(t, r.sink.find("worker handed over"), "a worker that holds no lock is not a handover")
	finish(t, done, cancel)
}

func TestProbeExecutable(t *testing.T) {
	self, err := os.Executable()
	testassert.NoErr(t, err)
	for _, tc := range []struct {
		mode string
		ok   bool
	}{{"ok", true}, {"fail", false}, {"no-prefix", false}} {
		t.Run(tc.mode, func(t *testing.T) {
			t.Setenv(probeModeEnv, tc.mode)
			err := probeExecutable(t.Context(), self, 5*time.Second)
			testassert.Eq(t, (err == nil), tc.ok, "mode")
		})
	}
}

func TestProbeExecutableTimeoutReapsTheProcessTree(t *testing.T) {
	self, err := os.Executable()
	testassert.NoErr(t, err)
	pidFile := filepath.Join(t.TempDir(), "child.pid")
	t.Setenv(probeModeEnv, "hang")
	t.Setenv(probePIDFileEnv, pidFile)
	testassert.Err(t, probeExecutable(t.Context(), self, time.Second), "a probe past its timeout fails")
	data := []byte(testkit.ReadFile(t, pidFile))
	pid, err := strconv.Atoi(string(data))
	testassert.NoErr(t, err)
	waitFor(t, "the descendant to be gone", func() bool {
		_, err := process.ObserveProcess(t.Context(), pid)
		return errors.Is(err, process.ErrProcessGone)
	})
}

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
	testassert.CheckEq(p.t, active.Add(1), 1, "concurrent requests to %s", req.URL.Path)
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
			testassert.NoErr(t, testassert.ErrOf(config.Save(config.DefaultConfig())))
			r := newRig(t)
			t.Setenv(remote.EnvClientHome, r.home)
			p := &handoverTransport{t: t, home: r.home}
			client.SetDefaultTransport(p)
			defer client.SetDefaultTransport(nil)
			project := r.project("host-a")
			cred := remote.Credential{ServerURL: r.http.URL, ClientID: "host-a", ProjectID: project.ID()}
			testassert.NoErr(t, testassert.ErrOf(remote.RegisterProject(r.home, r.http.URL, api.ProjectID("demo"), "demo", t.TempDir(), r.now())))
			lock := &workerLock{home: r.home}
			testassert.NoErr(t, lock.acquire(ctx))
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
			testassert.NoErr(t, err)
			r.writeExecutable("v2")
			var probes atomic.Int32
			drained := func() {
				t.Helper()
				testassert.False(t, p.heartbeats.Load() != 0 || p.policies.Load() != 0 || probes.Load() != 0, "background work survived lock release")
			}
			r.spawn = func(string, string) (Successor, error) {
				drained()
				switch outcome {
				case "spawn failure":
					return nil, errors.New("failed to spawn")
				case "taken":
					testassert.NoErr(t, next.acquire(ctx))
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
				testassert.NoErr(t, next.acquire(ctx))
				successor.startHost(ctx)
				waitFor(t, "successor heartbeat", func() bool { return p.heartbeats.Load() == 1 })
				c, err := client.New(r.http.URL, "host-a")
				testassert.NoErr(t, err)
				list, err := c.Hosts(ctx)
				testassert.False(t, err != nil || len(list.Hosts) != 1 || list.Hosts[0].Conflict != "" || list.Hosts[0].WorkerID != successor.instance, "unexpected hosts during confirmation: %+v, %v", list, err)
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
			testassert.NoErr(t, err)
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
			testassert.NoErr(t, err)
			switch outcome {
			case "spawn failure", "confirm failure":
				testassert.False(t, got != handoverNone || lock.file == nil || scope.ctx.Err() != nil, "failed to resume: %v", got)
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
				testassert.False(t, got != want || w.hostStop != nil || w.policies != nil || calls.Load() != 1, "old worker restarted: %v", got)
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
	testassert.NoErr(t, err)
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
	testassert.Eq(t, scope.snapshotResults()["request"].note, ackedNote, "ack lost across pause")
}

func TestHandoverWaitsForDetachedStart(t *testing.T) {
	for _, outcome := range []string{"success", "rollback"} {
		t.Run(outcome, func(t *testing.T) {
			ctx := t.Context()
			const origin = "https://example.invalid/app.git"
			t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))
			testassert.NoErr(t, testassert.ErrOf(config.Save(config.DefaultConfig())))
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
			testassert.NoErr(t, err)
			project, err := cl.Register(ctx, "app", origin)
			testassert.NoErr(t, err)
			root := t.TempDir()
			for _, args := range [][]string{{"init", "-q", root}, {"-C", root, "remote", "add", "origin", origin}} {
				out, err := exec.Command("git", args...).CombinedOutput()
				testassert.False(t, err != nil, "git: %v %s", err, out)
			}
			overlay := fmt.Sprintf(`{"server":{"url":%q},"project":{"name":"app"}}`, h.http.URL)
			testassert.NoErr(t, os.WriteFile(filepath.Join(root, config.OverlayFilename), []byte(overlay), 0o600))
			testassert.NoErr(t, testassert.ErrOf(remote.RegisterProject(h.home, h.http.URL, api.ProjectID("app"), "app", root, h.now())))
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
			testassert.NoErr(t, lock.acquire(ctx))
			defer lock.release()
			self, err := newHandover(o)
			testassert.NoErr(t, err)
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

			host.queue <- order
			testassert.NoErr(t, os.WriteFile(marker+".finish", nil, 0o600))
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

func makeBrewHandoverFixture(t *testing.T, target string) (link, oldCellar, newCellar string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("Homebrew symlinks are POSIX")
	}
	prefix := t.TempDir()
	oldDir := filepath.Join(prefix, "Cellar", "kander", "1.0.0", "bin")
	newDir := filepath.Join(prefix, "Cellar", "kander", "1.0.1", "bin")
	binDir := filepath.Join(prefix, "bin")
	for _, dir := range []string{oldDir, newDir, binDir} {
		testassert.NoErr(t, os.MkdirAll(dir, 0o755))
	}
	oldCellar = filepath.Join(oldDir, "kander")
	if target != "" {
		testassert.NoErr(t, os.Symlink(target, oldCellar))
	} else {
		testassert.NoErr(t, os.WriteFile(oldCellar, []byte("v1"), 0o755))
	}
	newCellar = filepath.Join(newDir, "kander")
	testassert.NoErr(t, os.WriteFile(newCellar, []byte("v2"), 0o755))
	link = filepath.Join(binDir, "kander")
	testassert.NoErr(t, os.Symlink(oldCellar, link))
	return link, oldCellar, newCellar
}

func retargetBrewLink(t *testing.T, link, target string) {
	t.Helper()
	tmp := link + ".next"
	testassert.NoErr(t, os.Symlink(target, tmp))
	testassert.NoErr(t, os.Rename(tmp, link))
}

func TestDefaultHandoverExecutableHomebrewSelection(t *testing.T) {
	selfExe, err := os.Executable()
	testassert.NoErr(t, err)

	t.Run("matches homebrew executable", func(t *testing.T) {
		link, oldCellar, _ := makeBrewHandoverFixture(t, selfExe)
		install.RestoreHostInstallPolicyForTest(t)
		install.SetPackagedForTest(t, false)
		install.SetBrewKanderForTest(t, install.BrewKander{
			Link:     link,
			Resolved: oldCellar,
			Formula:  install.BrewFormulaStable,
			Version:  "1.0.0",
		}, true)
		var o Options
		o.defaultHandover()
		h, err := newHandover(o)
		testassert.NoErr(t, err)
		testassert.Eq(t, h.path(), link, "handover path")
		testassert.True(t, h.enabled(), "handover enabled")
	})

	t.Run("non-homebrew executable keeps self", func(t *testing.T) {
		link, otherCellar, _ := makeBrewHandoverFixture(t, "")
		install.RestoreHostInstallPolicyForTest(t)
		install.SetPackagedForTest(t, false)
		install.SetBrewKanderForTest(t, install.BrewKander{
			Link:     link,
			Resolved: otherCellar,
			Formula:  install.BrewFormulaStable,
			Version:  "1.0.0",
		}, true)
		var o Options
		o.defaultHandover()
		got, err := o.Executable()
		testassert.NoErr(t, err)
		testassert.Eq(t, got, selfExe, "non-homebrew worker keeps os.Executable")
	})

	t.Run("packaged mode keeps self", func(t *testing.T) {
		link, oldCellar, _ := makeBrewHandoverFixture(t, selfExe)
		install.RestoreHostInstallPolicyForTest(t)
		install.SetPackagedForTest(t, true)
		install.SetBrewKanderForTest(t, install.BrewKander{
			Link:     link,
			Resolved: oldCellar,
			Formula:  install.BrewFormulaStable,
			Version:  "1.0.0",
		}, true)
		var o Options
		o.defaultHandover()
		got, err := o.Executable()
		testassert.NoErr(t, err)
		testassert.Eq(t, got, selfExe, "packaged worker keeps os.Executable")
	})

	t.Run("no homebrew keeps self", func(t *testing.T) {
		install.RestoreHostInstallPolicyForTest(t)
		install.SetPackagedForTest(t, false)
		install.SetBrewKanderForTest(t, install.BrewKander{}, false)
		var o Options
		o.defaultHandover()
		got, err := o.Executable()
		testassert.NoErr(t, err)
		testassert.Eq(t, got, selfExe, "worker without Homebrew keeps os.Executable")
	})
}

func TestHomebrewSymlinkHandover(t *testing.T) {
	selfExe, err := os.Executable()
	testassert.NoErr(t, err)

	for _, tc := range []struct {
		name           string
		exitOnHandover bool
	}{
		{name: "exit on handover", exitOnHandover: true},
		{name: "spawn successor", exitOnHandover: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			link, oldCellar, newCellar := makeBrewHandoverFixture(t, selfExe)
			install.RestoreHostInstallPolicyForTest(t)
			install.SetPackagedForTest(t, false)
			install.SetBrewKanderForTest(t, install.BrewKander{
				Link:     link,
				Resolved: oldCellar,
				Formula:  install.BrewFormulaStable,
				Version:  "1.0.0",
			}, true)

			r := newRig(t)
			o := r.options()
			o.Executable = nil
			o.Identity = nil
			o.ExitOnHandover = tc.exitOnHandover

			var probedExe, spawnHome, spawnExe string
			var lockFree bool
			nextLock := &workerLock{home: r.home}
			defer nextLock.release()

			o.Probe = func(_ context.Context, executable string) error {
				probedExe = executable
				r.probes.Add(1)
				return nil
			}
			if tc.exitOnHandover {
				o.Spawn = func(string, string) (Successor, error) {
					r.spawns.Add(1)
					return nil, errors.New("managed exit must not spawn")
				}
			} else {
				o.Spawn = func(home, executable string) (Successor, error) {
					spawnHome, spawnExe = home, executable
					r.spawns.Add(1)
					held, err := remote.WorkerHeld(home)
					lockFree = err == nil && !held
					if err := nextLock.acquire(t.Context()); err != nil {
						return nil, err
					}
					return &fakeSuccessor{pid: 5678}, nil
				}
			}

			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			done := make(chan error, 1)
			go func() { done <- Serve(ctx, o) }()
			waitFor(t, "the worker start", func() bool { return r.sink.find("worker started") != nil })

			rec, state, err := remote.ReadWorkerRecord(r.home)
			testassert.NoErr(t, err)
			testassert.Eq(t, state, remote.WorkerRecordRecorded, "worker record state")
			testassert.Eq(t, rec.Executable, link, "worker.json executable")
			testassert.True(t, rec.Handover, "worker.json handover")

			retargetBrewLink(t, link, newCellar)
			select {
			case err := <-done:
				testassert.NoErr(t, err, "Serve")
			case <-time.After(5 * time.Second):
				t.Fatal("the Homebrew worker did not hand over")
			}

			testassert.Eq(t, r.probes.Load(), int32(1), "probe count")
			testassert.Eq(t, probedExe, link, "probed executable")

			if tc.exitOnHandover {
				testassert.Eq(t, r.spawns.Load(), int32(0), "spawn count")
				held, err := remote.WorkerHeld(r.home)
				testassert.NoErr(t, err)
				testassert.False(t, held, "worker.lock released on exit")
				log := r.sink.find("worker exits for its service manager to start the replaced binary")
				testassert.NotNil(t, log, "exit log")
				testassert.Eq(t, log["executable"], any(link), "exit log executable")
				return
			}

			testassert.Eq(t, r.spawns.Load(), int32(1), "spawn count")
			testassert.Eq(t, spawnHome, r.home, "spawn home")
			testassert.Eq(t, spawnExe, link, "spawn executable")
			testassert.True(t, lockFree, "worker.lock released before spawn")
			log := r.sink.find("worker handed over")
			testassert.NotNil(t, log, "handover log")
			testassert.Eq(t, log["executable"], any(link), "handover log executable")
			testassert.Eq(t, log["new_pid"], any(float64(5678)), "handover log new_pid")
		})
	}
}
