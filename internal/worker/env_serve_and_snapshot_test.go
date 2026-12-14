package worker

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

// The resolution modes of a serving worker in these tests.
const (
	resolveSucceeds int32 = iota
	resolveChanges
	resolveBlocks
)

// refreshServe runs Serve with a resolver whose mode the test switches and a counted
// worker.json writer.
type refreshServe struct {
	*rig
	mode     atomic.Int32
	entered  atomic.Int32
	canceled atomic.Int32
	// heldAtCancel records whether worker.lock was still held when a blocked resolution was
	// canceled.
	heldAtCancel atomic.Bool
	writes       atomic.Int32
	scans        atomic.Int32
	opts         Options
}

func newRefreshServe(t *testing.T) *refreshServe {
	s := &refreshServe{rig: newRig(t)}
	first, second := filepath.Join(t.TempDir(), "first"), filepath.Join(t.TempDir(), "second")
	s.opts = s.options()
	s.opts.EnvPoll = 2 * time.Millisecond
	s.opts.ResolveEnvironment = func(ctx context.Context, _ []string) (Resolution, error) {
		switch s.mode.Load() {
		case resolveChanges:
			return Resolution{Env: []string{"PATH=" + second, "WORKER_SERVE_PROBE=secret-5d1e"}, Source: envSourceLoginShell}, nil
		case resolveBlocks:
			s.entered.Add(1)
			<-ctx.Done()
			held, _ := remote.WorkerHeld(s.home)
			s.heldAtCancel.Store(held)
			s.canceled.Add(1)
			return Resolution{}, ctx.Err()
		}
		return Resolution{Env: []string{"PATH=" + first}, Source: envSourceLoginShell}, nil
	}
	s.opts.WriteRecord = func(home string, r remote.WorkerRecord) error {
		s.writes.Add(1)
		return remote.WriteWorkerRecord(home, r)
	}
	return s
}

func (s *refreshServe) serve(ctx context.Context) <-chan error {
	done := make(chan error, 1)
	go func() { done <- Serve(ctx, s.opts) }()
	waitFor(s.t, "the first resolution", func() bool {
		record, _, _ := remote.ReadWorkerRecord(s.home)
		return !record.EnvAttemptedAt.IsZero()
	})
	return done
}

// rescan writes a new scan time into host.json, which makes the supervisor resolve again.
func (s *refreshServe) rescan() {
	writeScan(s.t, s.home, remote.HostScan{ScannedAt: s.now().Add(time.Duration(s.scans.Add(1)) * time.Second)})
}

// A blocked refresh holds up neither the renewals nor the work rounds; a successful one rewrites
// only the environment fields of worker.json, without any value.
func TestRefreshHoldsUpNoLoop(t *testing.T) {
	s := newRefreshServe(t)
	s.claimed("refresh-loops")
	ctx, cancel := context.WithCancel(t.Context())
	done := s.serve(ctx)
	before := readRecord(t, s.home)
	s.mode.Store(resolveChanges)
	s.advance(time.Second)
	s.rescan()
	waitFor(t, "the refreshed record", func() bool { return readRecord(t, s.home).EnvAttemptedAt.After(before.EnvAttemptedAt) })
	after := readRecord(t, s.home)
	testassert.False(t, after.Version != before.Version || after.PID != before.PID || after.Executable != before.Executable || after.Handover != before.Handover || after.Managed != before.Managed || !after.StartedAt.Equal(before.StartedAt), "a refresh changed other fields: %+v -> %+v", before, after)
	testassert.False(t, strings.Contains(recordBytes(t, s.home), "secret-5d1e") || strings.Contains(s.sink.text(), "secret-5d1e"), "a variable value reached worker.json or the log")
	s.mode.Store(resolveBlocks)
	s.rescan()
	waitFor(t, "the blocked resolution", func() bool { return s.entered.Load() == 1 })
	s.expectRenewal()
	s.ticks(3)
	finish(t, done, cancel)
	testassert.Eq(t, s.canceled.Load(), 1, "Serve returned before the blocked resolution was canceled")
}

// A handover pauses the supervisor before it releases worker.lock: the resolution in progress
// is canceled while the lock is held, and nothing writes worker.json afterwards.
func TestHandoverPausesTheRefresh(t *testing.T) {
	s := newRefreshServe(t)
	s.opts.ExitOnHandover = true
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := s.serve(ctx)
	s.mode.Store(resolveBlocks)
	s.rescan()
	waitFor(t, "the blocked resolution", func() bool { return s.entered.Load() == 1 })
	s.writeExecutable("v2")
	select {
	case err := <-done:
		testassert.NoErr(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("the worker did not exit for the handover")
	}
	if s.canceled.Load() != 1 || !s.heldAtCancel.Load() {
		t.Fatalf("canceled %d, lock held at the cancel %v", s.canceled.Load(), s.heldAtCancel.Load())
	}
	writes := s.writes.Load()
	s.rescan()
	time.Sleep(50 * time.Millisecond)
	testassert.False(t, s.writes.Load() != writes || s.entered.Load() != 1, "the worker refreshed after its handover")
}

// A failed handover takes the lock back and resumes the supervisor.
func TestFailedHandoverResumesTheRefresh(t *testing.T) {
	s := newRefreshServe(t)
	s.spawn = func(string, string) (Successor, error) { return nil, errors.New("exec format error") }
	ctx, cancel := context.WithCancel(t.Context())
	done := s.serve(ctx)
	s.mode.Store(resolveBlocks)
	s.rescan()
	waitFor(t, "the blocked resolution", func() bool { return s.entered.Load() == 1 })
	s.writeExecutable("v2")
	waitFor(t, "the start attempt", func() bool { return s.spawns.Load() == 1 })
	waitFor(t, "the lock back", func() bool { held, _ := remote.WorkerHeld(s.home); return held })
	testassert.Eq(t, s.canceled.Load(), 1, "the handover did not cancel the resolution")
	s.rescan()
	waitFor(t, "a resolution after the failed handover", func() bool { return s.entered.Load() == 2 })
	finish(t, done, cancel)
}

// Serve returns after the supervisor and the watcher ended, and nothing writes worker.json
// after it returned.
func TestServeEndsTheRefreshBeforeItReturns(t *testing.T) {
	s := newRefreshServe(t)
	var watching atomic.Bool
	s.opts.WatchEnvironment = func(ctx context.Context, _ func()) error {
		watching.Store(true)
		<-ctx.Done()
		time.Sleep(20 * time.Millisecond)
		watching.Store(false)
		return nil
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := s.serve(ctx)
	waitFor(t, "the watcher", watching.Load)
	s.mode.Store(resolveBlocks)
	s.rescan()
	waitFor(t, "the blocked resolution", func() bool { return s.entered.Load() == 1 })
	finish(t, done, cancel)
	if watching.Load() || s.canceled.Load() != 1 {
		t.Fatalf("after Serve: watching %v, canceled %d", watching.Load(), s.canceled.Load())
	}
	writes := s.writes.Load()
	time.Sleep(50 * time.Millisecond)
	testassert.Eq(t, s.writes.Load(), writes, "worker.json was written after Serve returned")
}

// logMessages lists the messages of the log lines in order.
func (s *logSink) messages() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for line := range strings.SplitSeq(s.buf.String(), "\n") {
		var record map[string]any
		if json.Unmarshal([]byte(line), &record) == nil {
			msg, _ := record["msg"].(string)
			out = append(out, msg)
		}
	}
	return out
}

func (s *logSink) text() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.String()
}

func (s *logSink) environmentWarnings() int {
	n := 0
	for _, msg := range s.messages() {
		if strings.Contains(msg, "user environment could not be resolved") {
			n++
		}
	}
	return n
}

func recordBytes(t *testing.T, home string) string {
	t.Helper()
	deadline := time.Now().Add(workerRecordReadTimeout)
	for {
		data, err := os.ReadFile(filepath.Join(home, remote.WorkerRecordName))
		if err == nil {
			return string(data)
		}
		testassert.False(t, errors.Is(err, os.ErrNotExist) || !time.Now().Before(deadline), err)
		// Match readRecord's tolerance for reads during atomic replacement.
		time.Sleep(min(workerRecordReadRetryInterval, time.Until(deadline)))
	}
}

// The record is written and renewals run while the first resolution runs; the work loop and the
// host agent start once it ended, and the record is written again with its result.
func TestFirstResolutionOrdersTheStart(t *testing.T) {
	r := newRig(t)
	r.claimed("env-order")
	// Native absolute directories: the worker merges with the rules of the platform it runs on.
	scanDir, loginDir := filepath.Join(t.TempDir(), "scan"), filepath.Join(t.TempDir(), "login")
	sep := string(os.PathListSeparator)
	writeScanPath(t, r.home, scanDir)
	release := make(chan struct{})
	opts := r.options()
	opts.AcceptOrders = true
	opts.ResolveEnvironment = func(ctx context.Context, service []string) (Resolution, error) {
		select {
		case <-release:
		case <-ctx.Done():
			return Resolution{}, ctx.Err()
		}
		return Resolution{Env: []string{"PATH=" + loginDir, "KANDER_UNIQUE_PROBE=unique-4c2e9a", "ANDROID_HOME=/x"}, Source: envSourceLoginShell, Shell: "/bin/zsh"}, nil
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- Serve(ctx, opts) }()
	waitFor(t, "the worker start", func() bool { return r.sink.find("worker started") != nil })
	record := readRecord(t, r.home)
	testassert.False(t, record.EnvSource != envSourceScanPath || !record.EnvAttemptedAt.IsZero() || record.Schema != 1, "the record before the resolution: %+v", record)
	path := process.Getenv("PATH")
	testassert.True(t, strings.HasPrefix(path, scanDir), "the fallback PATH is %q", path)
	// The start reads the identity of the executable once; every work round reads it again.
	before := r.identities.Load()
	r.expectRenewal()
	n := r.identities.Load()
	testassert.False(t, n != before, "the work loop ran %d rounds before the resolution ended", n-before)
	testassert.Nil(t, r.sink.find("host agent started"), "the host agent started before the resolution ended")
	close(release)
	r.ticks(1)
	waitFor(t, "the second record", func() bool {
		record, _, _ := remote.ReadWorkerRecord(r.home)
		return record.EnvSource == envSourceLoginShell
	})
	record = readRecord(t, r.home)
	testassert.False(t, record.EnvAttemptedAt.IsZero() || !record.EnvResolvedAt.Equal(record.EnvAttemptedAt) || record.EnvError != "" || record.Schema != 1, "the record after the resolution: %+v", record)
	if path := process.Getenv("PATH"); !strings.HasPrefix(path, loginDir+sep+scanDir) || process.Getenv("ANDROID_HOME") != "/x" {
		t.Fatalf("base environment PATH=%q", path)
	}
	waitFor(t, "the host agent", func() bool { return r.sink.find("host agent started") != nil })
	finish(t, done, cancel)
	messages := strings.Join(r.sink.messages(), "\n")
	testassert.Contains(t, messages, "worker environment\nhost agent started", "the host agent starts right after the resolution")
	info := r.sink.find("worker environment")
	testassert.False(t, info["level"] != "INFO" || info["source"] != envSourceLoginShell || info["shell"] != "/bin/zsh", "environment log %v", info)
	testassert.Eq(t, r.sink.environmentWarnings(), 0)
	for name, text := range map[string]string{"worker.json": recordBytes(t, r.home), "worker.log": r.sink.text()} {
		testassert.NotContains(t, text, "unique-4c2e9a", "%s holds a variable value", name)
	}
	testassert.Eq(t, process.Getenv("KANDER_UNIQUE_PROBE"), os.Getenv("KANDER_UNIQUE_PROBE"), "the base environment outlived Serve")
}

func TestFailedResolutionFallsBack(t *testing.T) {
	for _, tc := range []struct {
		name   string
		scan   string
		source string
	}{
		{"with a scan", filepath.Join(os.TempDir(), "kander-scan", "bin"), envSourceScanPath},
		{"without a scan", "", envSourceInherited},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t)
			if tc.scan != "" {
				writeScanPath(t, r.home, tc.scan)
			}
			opts := r.options()
			opts.ResolveEnvironment = func(context.Context, []string) (Resolution, error) {
				return Resolution{Source: envSourceLoginShell, Shell: "/bin/sh"}, errors.New("rc failed\x1b[0m\n" + strings.Repeat("x", 2000))
			}
			ctx, cancel := context.WithCancel(t.Context())
			done := make(chan error, 1)
			go func() { done <- Serve(ctx, opts) }()
			waitFor(t, "the worker start", func() bool { return r.sink.find("worker started") != nil })
			r.ticks(1)
			record := readRecord(t, r.home)
			finish(t, done, cancel)
			testassert.False(t, record.EnvSource != tc.source || record.EnvAttemptedAt.IsZero() || !record.EnvResolvedAt.IsZero(), "record %+v", record)
			testassert.False(t, len(record.EnvError) == 0 || len(record.EnvError) > envErrorLimit || strings.ContainsAny(record.EnvError, "\x1b\n"), "env_error %q", record.EnvError)
			testassert.Eq(t, r.sink.environmentWarnings(), 1)
			got := r.sink.find("worker environment")
			testassert.False(t, got["source"] != tc.source, "environment log %v", got)
		})
	}
}

// A stop request during the first resolution ends it, and the worker exits without a work round
// and without the host agent: a round with the ended context would spend the stop attempt of a
// lost agent.
func TestStopDuringTheFirstResolution(t *testing.T) {
	r := newRig(t)
	r.claimed("env-stop")
	opts := r.options()
	opts.AcceptOrders = true
	stops := 0
	opts.Stop = func(int) error { stops++; return nil }
	canceled := make(chan struct{})
	opts.ResolveEnvironment = func(ctx context.Context, _ []string) (Resolution, error) {
		<-ctx.Done()
		close(canceled)
		return Resolution{}, ctx.Err()
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- Serve(ctx, opts) }()
	waitFor(t, "the worker start", func() bool { return r.sink.find("worker started") != nil })
	before := r.identities.Load()
	cancel()
	select {
	case <-canceled:
	case <-time.After(5 * time.Second):
		t.Fatal("the resolution was not canceled")
	}
	finish(t, done, cancel)
	n := r.identities.Load()
	testassert.False(t, n != before || stops != 0, "a work round ran after the stop: %d rounds, %d stops", n-before, stops)
	testassert.Nil(t, r.sink.find("host agent started"), "the host agent started after the stop")
}

// A record an older worker wrote, without the environment fields, still reads as recorded.
func TestOlderWorkerRecordWithoutEnvironmentFields(t *testing.T) {
	home := t.TempDir()
	old := `{"schema":1,"version":"2.0.0-beta.8","pid":7,"executable":"/k","handover":true,"managed":true,"started_at":"2026-11-30T00:00:00Z"}` + "\n"
	testassert.NoErr(t, os.WriteFile(filepath.Join(home, remote.WorkerRecordName), []byte(old), 0o600))
	record, state, err := remote.ReadWorkerRecord(home)
	testassert.False(t, err != nil || state != remote.WorkerRecordRecorded || record.EnvSource != "" || record.Version != "2.0.0-beta.8", "record %+v, state %v, err %v", record, state, err)
}

// writeSnapshot writes the interactive snapshot of home as a terminal entry would.
func writeSnapshot(t *testing.T, home, command string, at time.Time, env ...string) {
	t.Helper()
	data := testkit.MarshalJSON(t, remote.InteractiveEnv{Schema: 1, RecordedAt: at, Command: command, CwdIsHome: true, Env: env})
	testassert.NoErr(t, fs.WriteTextAtomicPrivate(home, remote.InteractiveEnvPath(home), string(data)+"\n", true))
}

func (r *envRig) record() remote.WorkerRecord {
	var record remote.WorkerRecord
	r.e.describe(&record)
	return record
}

func pathList(dirs ...string) string { return strings.Join(dirs, string(os.PathListSeparator)) }

// A successful resolution never uses the snapshot, also when the snapshot changes later.
func TestResolvedEnvironmentIgnoresTheSnapshot(t *testing.T) {
	login := filepath.Join(t.TempDir(), "login")
	r := newEnvRig(t, resolvedWith(login))
	writeSnapshot(t, r.home, remote.InteractiveEnvDoctor, r.now(), "PATH="+filepath.Join(t.TempDir(), "snap"), "SNAPSHOT_ONLY=a")
	r.start()
	if r.e.source() != envSourceLoginShell || process.Getenv("SNAPSHOT_ONLY") != "" {
		t.Fatalf("source %q, SNAPSHOT_ONLY=%q", r.e.source(), process.Getenv("SNAPSHOT_ONLY"))
	}
	base := process.Environ()
	writeSnapshot(t, r.home, remote.InteractiveEnvTUI, r.now(), "PATH="+filepath.Join(t.TempDir(), "other"), "SNAPSHOT_ONLY=bb")
	r.settle()
	if r.e.source() != envSourceLoginShell || !slices.Equal(process.Environ(), base) || r.writes.Load() != 0 {
		t.Fatalf("a snapshot change after a resolution: source %q, %d writes", r.e.source(), r.writes.Load())
	}
}

// A failed first resolution with a valid snapshot uses it: the snapshot's PATH comes first, the
// scan follows, and worker.json names the snapshot.
func TestFailedFirstResolutionUsesTheSnapshot(t *testing.T) {
	r := newEnvRig(t, failingWith("no shell"))
	snapA, snapB, scan := filepath.Join(t.TempDir(), "a"), filepath.Join(t.TempDir(), "b"), filepath.Join(t.TempDir(), "scan")
	writeScanPath(t, r.home, scan)
	at := time.Date(2026, 11, 30, 7, 0, 0, 0, time.UTC)
	writeSnapshot(t, r.home, remote.InteractiveEnvInstall, at, "PATH="+pathList(snapA, snapB), "SNAPSHOT_ONLY=a")
	r.start()
	if r.e.source() != envSourceSnapshot || process.Getenv("SNAPSHOT_ONLY") != "a" {
		t.Fatalf("source %q", r.e.source())
	}
	path := process.Getenv("PATH")
	testassert.True(t, strings.HasPrefix(path, pathList(snapA, snapB, scan)), "PATH %q", path)
	record := r.record()
	testassert.False(t, record.EnvSource != envSourceSnapshot || !record.EnvSnapshotRecordedAt.Equal(at) || record.EnvSnapshotCommand != remote.InteractiveEnvInstall || record.EnvPathPrimary != 2, "record %+v", record)
	testassert.Eq(t, record.EnvPath[2], scan, "env_path")
	testassert.Eq(t, r.count("WARN", "interactive snapshot"), 1)
	// A refresh that fails again keeps the snapshot; the snapshot is used only while no
	// resolution succeeded.
	r.e.trigger()
	r.waitCalls(2)
	testassert.Eq(t, r.e.source(), envSourceSnapshot, "source after a failed refresh")
}

// The snapshot is completed with the variables the worker kind keeps from its service
// environment: TMUX for a worker no service manager started, SSH_AUTH_SOCK for a managed one.
func TestSnapshotKeepsTheServiceVariables(t *testing.T) {
	for _, tc := range []struct {
		managed bool
		name    string
	}{{false, "TMUX"}, {true, "SSH_AUTH_SOCK"}} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(tc.name, "/service/"+tc.name)
			r := newEnvRig(t, failingWith("no shell"))
			r.o.Managed = tc.managed
			writeSnapshot(t, r.home, remote.InteractiveEnvDoctor, r.now(), "PATH="+filepath.Join(t.TempDir(), "snap"))
			r.start()
			if r.e.source() != envSourceSnapshot || process.Getenv(tc.name) != "/service/"+tc.name {
				t.Fatalf("source %q, %s=%q", r.e.source(), tc.name, process.Getenv(tc.name))
			}
		})
	}
}

// Without a usable snapshot a failed first resolution keeps the rules before it: scan_path with
// a scan, inherited without.
func TestFailedFirstResolutionWithoutAUsableSnapshot(t *testing.T) {
	for name, content := range map[string]string{"missing": "", "invalid": `{"schema":2}`, "no PATH": `{"schema":1,"recorded_at":"2026-11-30T07:00:00Z","command":"doctor","env":["A=b"]}`} {
		t.Run(name, func(t *testing.T) {
			r := newEnvRig(t, failingWith("no shell"))
			if content != "" {
				testassert.NoErr(t, os.WriteFile(remote.InteractiveEnvPath(r.home), []byte(content), 0o600))
			}
			r.start()
			testassert.Eq(t, r.e.source(), envSourceInherited, "source")
		})
	}
	r := newEnvRig(t, failingWith("no shell"))
	writeScanPath(t, r.home, filepath.Join(t.TempDir(), "scan"))
	r.start()
	testassert.Eq(t, r.e.source(), envSourceScanPath, "source with a scan")
}

// A refresh that fails after a successful resolution keeps that resolution, never the snapshot.
func TestFailedRefreshDoesNotSwitchToTheSnapshot(t *testing.T) {
	r := newEnvRig(t, resolvedWith(filepath.Join(t.TempDir(), "login")))
	r.start()
	writeSnapshot(t, r.home, remote.InteractiveEnvDoctor, r.now(), "PATH="+filepath.Join(t.TempDir(), "snap"), "SNAPSHOT_ONLY=a")
	r.use(failingWith("rc failed"))
	r.e.trigger()
	r.waitCalls(2)
	if r.e.source() != envSourceLoginShell || process.Getenv("SNAPSHOT_ONLY") != "" {
		t.Fatalf("source %q after a failed refresh", r.e.source())
	}
}

// While the snapshot is the source, a new scan PATH merges after the snapshot's PATH, a new
// snapshot replaces the base environment at the supervisor's next check, and a fallback without
// one switches to a snapshot that appears.
func TestSupervisorFollowsTheSnapshot(t *testing.T) {
	r := newEnvRig(t, failingWith("no shell"))
	r.start()
	testassert.Eq(t, r.e.source(), envSourceInherited, "source")
	snap := filepath.Join(t.TempDir(), "snap")
	writeSnapshot(t, r.home, remote.InteractiveEnvDoctor, r.now(), "PATH="+snap, "SNAPSHOT_PROBE=first")
	waitFor(t, "the snapshot source", func() bool { return r.e.source() == envSourceSnapshot })
	if process.Getenv("SNAPSHOT_PROBE") != "first" || r.writes.Load() != 1 {
		t.Fatalf("SNAPSHOT_PROBE=%q, %d writes", process.Getenv("SNAPSHOT_PROBE"), r.writes.Load())
	}
	scan := filepath.Join(t.TempDir(), "scan")
	writeScan(t, r.home, remote.HostScan{Path: scan})
	waitFor(t, "the merged scan", func() bool { return strings.HasPrefix(process.Getenv("PATH"), pathList(snap, scan)) })
	testassert.Eq(t, r.e.source(), envSourceSnapshot, "source after the scan")
	next := filepath.Join(t.TempDir(), "next")
	writeSnapshot(t, r.home, remote.InteractiveEnvTUI, r.now().Add(time.Minute), "PATH="+next, "SNAPSHOT_PROBE=second-one")
	waitFor(t, "the new snapshot", func() bool { return process.Getenv("SNAPSHOT_PROBE") == "second-one" })
	if !strings.HasPrefix(process.Getenv("PATH"), pathList(next, scan)) || r.record().EnvSnapshotCommand != remote.InteractiveEnvTUI {
		t.Fatalf("PATH %q", process.Getenv("PATH"))
	}
	testassert.NotContains(t, r.sink.text(), "second-one", "the log holds a snapshot value")
}

// Only the refresh supervisor checks the snapshot file.
func TestOnlyTheSupervisorChecksTheSnapshot(t *testing.T) {
	files, err := filepath.Glob("*.go")
	testassert.NoErr(t, err)
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		data := []byte(testkit.ReadFile(t, file))
		calls := strings.Count(string(data), ".checkSnapshot()")
		want := map[bool]int{true: 1, false: 0}[file == "env_refresh.go"]
		testassert.False(t, calls != want, "%s checks the snapshot %d times", file, calls)
	}
}

// worker.json names the variables of the base environment with keyed digests and lists its
// PATH entries with the count of the source's own; the key is private and never replaced.
func TestRecordDescribesTheBaseEnvironment(t *testing.T) {
	login, scan := filepath.Join(t.TempDir(), "login"), filepath.Join(t.TempDir(), "scan")
	r := newEnvRig(t, resolvedWith(pathList(login, login+"2"), "ZED=1", "ALPHA=secret-4b1e"))
	writeScanPath(t, r.home, scan)
	r.start()
	record := r.record()
	testassert.False(t, !slices.IsSorted(record.EnvNames) || !slices.Contains(record.EnvNames, "ALPHA") || !slices.Contains(record.EnvNames, "PATH"), "env_names %v", record.EnvNames)
	key, err := remote.LoadEnvDigestKey(r.home, false)
	testassert.NoErr(t, err)
	testassert.False(t, record.EnvDigestKeyID != remote.EnvDigestKeyID(key) || record.EnvDigest["ALPHA"] != remote.EnvDigest(key, "ALPHA=secret-4b1e"), "digests %v, key id %q", record.EnvDigest, record.EnvDigestKeyID)
	plain := sha256.Sum256([]byte("ALPHA=secret-4b1e"))
	testassert.NotEq(t, record.EnvDigest["ALPHA"], hex.EncodeToString(plain[:8]), "the digest is an unkeyed hash")
	testassert.False(t, record.EnvPathPrimary != 2 || len(record.EnvPath) < 3 || record.EnvPath[2] != scan, "env_path %v, primary %d", record.EnvPath, record.EnvPathPrimary)
	data, _ := json.Marshal(record)
	testassert.NotContains(t, string(data), "secret-4b1e", "worker.json holds a value")
	keyPath := filepath.Join(r.home, remote.EnvDigestKeyName)
	info, err := os.Stat(keyPath)
	testassert.False(t, err != nil || (info.Mode().Perm() != 0o600 && os.PathSeparator == '/'), "key file: %v %v", info, err)
	// A second worker of the home reads the key; it never writes another.
	before, _ := os.ReadFile(keyPath)
	newEnvironment(r.o, nativeEnvPlatform)
	after, _ := os.ReadFile(keyPath)
	testassert.False(t, string(after) != string(before), "the key was replaced")
}

// An inherited environment counts its whole PATH as its own.
func TestInheritedRecordCountsTheWholePath(t *testing.T) {
	a, b := filepath.Join(t.TempDir(), "a"), filepath.Join(t.TempDir(), "b")
	t.Setenv("PATH", pathList(a, b))
	r := newEnvRig(t, failingWith("no shell"))
	r.start()
	record := r.record()
	testassert.False(t, record.EnvSource != envSourceInherited || record.EnvPathPrimary != len(record.EnvPath) || len(record.EnvPath) != 2, "record %+v", record)
}
