package worker

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/remote"
)

// envRig runs the refresh supervisor of one environment with an injected clock and resolver.
type envRig struct {
	t        *testing.T
	home     string
	at       atomic.Int64
	sink     *logSink
	o        Options
	e        *environment
	calls    atomic.Int32
	writes   atomic.Int32
	resolver atomic.Pointer[EnvironmentResolver]
}

func newEnvRig(t *testing.T, resolver EnvironmentResolver) *envRig {
	r := &envRig{t: t, home: t.TempDir(), sink: &logSink{}}
	r.at.Store(time.Date(2026, 11, 30, 8, 0, 0, 0, time.UTC).UnixNano())
	r.use(resolver)
	r.o = Options{
		Home:    r.home,
		Logger:  slog.New(slog.NewJSONHandler(r.sink, &slog.HandlerOptions{Level: slog.LevelDebug})),
		Now:     r.now,
		EnvPoll: 2 * time.Millisecond,
		ResolveEnvironment: func(ctx context.Context, service []string) (Resolution, error) {
			r.calls.Add(1)
			return (*r.resolver.Load())(ctx, service)
		},
	}
	t.Cleanup(func() { process.SetBaseEnvironment(nil) })
	return r
}

func (r *envRig) now() time.Time          { return time.Unix(0, r.at.Load()) }
func (r *envRig) advance(d time.Duration) { r.at.Add(int64(d)) }
func (r *envRig) use(resolver EnvironmentResolver) {
	r.resolver.Store(&resolver)
}

// start sets up the environment as Serve does: the fallback, the first resolution, then the
// supervisor.
func (r *envRig) start() {
	r.e = newEnvironment(r.o, nativeEnvPlatform)
	r.e.resolve(r.t.Context())
	r.e.refresh.writeRecord = func() { r.writes.Add(1) }
	r.e.startRefresh(r.t.Context())
	r.t.Cleanup(r.e.stopRefresh)
}

// settle waits for several supervisor polls.
func (r *envRig) settle() { time.Sleep(40 * time.Millisecond) }

func (r *envRig) waitCalls(n int32) {
	r.t.Helper()
	waitFor(r.t, "resolutions", func() bool { return r.calls.Load() >= n })
	r.settle()
	if got := r.calls.Load(); got != n {
		r.t.Fatalf("%d resolutions, want %d", got, n)
	}
}

func (r *envRig) count(level, fragment string) int {
	n := 0
	for line := range strings.SplitSeq(r.sink.text(), "\n") {
		if strings.Contains(line, `"level":"`+level+`"`) && strings.Contains(line, fragment) {
			n++
		}
	}
	return n
}

// resolvedWith resolves to PATH=dir plus extra entries.
func resolvedWith(dir string, extra ...string) EnvironmentResolver {
	return func(context.Context, []string) (Resolution, error) {
		return Resolution{Env: append([]string{"PATH=" + dir}, extra...), Source: envSourceLoginShell, Shell: "/bin/sh"}, nil
	}
}

func failingWith(text string) EnvironmentResolver {
	return func(context.Context, []string) (Resolution, error) { return Resolution{}, errors.New(text) }
}

// blockingUntil blocks a resolution until release closes or its context ends, and counts the
// resolutions that entered.
func blockingUntil(release <-chan struct{}, entered *atomic.Int32, then EnvironmentResolver) EnvironmentResolver {
	return func(ctx context.Context, service []string) (Resolution, error) {
		entered.Add(1)
		select {
		case <-release:
			return then(ctx, service)
		case <-ctx.Done():
			return Resolution{}, ctx.Err()
		}
	}
}

func writeScan(t *testing.T, home string, scan remote.HostScan) {
	t.Helper()
	if err := remote.UpdateHostRecord(home, func(r *remote.HostRecord) error {
		r.Scan = &scan
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestRefreshRunsEveryTenMinutes(t *testing.T) {
	if envRefreshInterval != 10*time.Minute {
		t.Fatalf("the refresh interval is %v", envRefreshInterval)
	}
	r := newEnvRig(t, resolvedWith(filepath.Join(t.TempDir(), "bin")))
	r.start()
	r.advance(envRefreshInterval - time.Second)
	r.waitCalls(1)
	r.advance(time.Second)
	r.waitCalls(2)
	// The next one counts from the end of this one.
	r.advance(envRefreshInterval - time.Second)
	r.waitCalls(2)
	r.advance(time.Second)
	r.waitCalls(3)
}

// Triggers of every source that come while a resolution runs are merged into one more
// resolution after it.
func TestTriggersOfAllSourcesDuringAResolutionRunOneMore(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "bin")
	r := newEnvRig(t, resolvedWith(dir))
	var changed atomic.Pointer[func()]
	r.o.WatchEnvironment = func(ctx context.Context, notify func()) error {
		changed.Store(&notify)
		<-ctx.Done()
		return nil
	}
	r.start()
	waitFor(t, "the watcher", func() bool { return changed.Load() != nil })
	release := make(chan struct{})
	var entered atomic.Int32
	r.use(blockingUntil(release, &entered, resolvedWith(dir)))
	r.e.trigger()
	waitFor(t, "the resolution", func() bool { return entered.Load() == 1 })
	r.e.missed("hc")
	writeScan(t, r.home, remote.HostScan{ScannedAt: r.now()})
	(*changed.Load())()
	r.advance(envNotifyDebounce)
	r.settle()
	close(release)
	r.waitCalls(3)
}

// Triggers that come while a resolution runs are merged into one more resolution after it.
func TestTriggersDuringAResolutionRunOneMore(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "bin")
	r := newEnvRig(t, resolvedWith(dir))
	r.start()
	release := make(chan struct{})
	var entered atomic.Int32
	r.use(blockingUntil(release, &entered, resolvedWith(dir)))
	r.e.trigger()
	waitFor(t, "the resolution", func() bool { return entered.Load() == 1 })
	for range 5 {
		r.e.trigger()
	}
	r.e.missed("hc")
	r.settle()
	if entered.Load() != 1 {
		t.Fatalf("%d resolutions run at once", entered.Load())
	}
	close(release)
	r.waitCalls(3)
}

// A successful refresh replaces the base environment as a whole; a command prepared before it
// keeps the environment it got, and no value reaches the log.
func TestRefreshReplacesTheBaseEnvironment(t *testing.T) {
	oldDir, newDir := filepath.Join(t.TempDir(), "old"), filepath.Join(t.TempDir(), "new")
	r := newEnvRig(t, resolvedWith(oldDir, "WORKER_REFRESH_PROBE=before-7f3a"))
	r.start()
	before := process.Environ()
	prepared := process.Environ()
	r.use(resolvedWith(newDir, "WORKER_REFRESH_PROBE=after-91c2"))
	r.advance(time.Second)
	r.e.trigger()
	waitFor(t, "the new environment", func() bool { return process.Getenv("WORKER_REFRESH_PROBE") == "after-91c2" })
	after := process.Environ()
	if !slices.Contains(after, "WORKER_REFRESH_PROBE=after-91c2") || !strings.HasPrefix(process.Getenv("PATH"), newDir) {
		t.Fatalf("the base environment after the refresh: %v", after)
	}
	if !slices.Equal(prepared, before) {
		t.Fatal("a command prepared before the refresh changed its environment")
	}
	waitFor(t, "the record", func() bool { return r.writes.Load() == 1 })
	if r.e.pathGeneration() != 1 || r.count("INFO", "worker environment PATH changed") != 1 {
		t.Fatalf("PATH generation %d, log %s", r.e.pathGeneration(), r.sink.text())
	}
	if strings.Contains(r.sink.text(), "after-91c2") || strings.Contains(r.sink.text(), newDir) {
		t.Fatal("the log holds a variable value")
	}
}

// A failed refresh keeps the last successful environment and its source, records the error, and
// warns once per error summary within an hour; the recovery is logged.
func TestFailedRefreshKeepsTheLastEnvironment(t *testing.T) {
	r := newEnvRig(t, resolvedWith(filepath.Join(t.TempDir(), "bin"), "WORKER_REFRESH_PROBE=kept"))
	r.start()
	good := process.Environ()
	resolvedAt := r.e.snapshot().resolvedAt
	r.use(failingWith("rc failed"))
	for i := range 3 {
		r.advance(time.Minute)
		r.e.trigger()
		r.waitCalls(int32(2 + i))
	}
	state := r.e.snapshot()
	if !slices.Equal(process.Environ(), good) || state.source != envSourceLoginShell || state.errText != "rc failed" || !state.resolvedAt.Equal(resolvedAt) {
		t.Fatalf("after failed refreshes: %+v", state)
	}
	if n := r.count("WARN", "could not be refreshed"); n != 1 {
		t.Fatalf("%d warnings for one error within an hour", n)
	}
	if n := r.count("DEBUG", "could not be refreshed"); n != 2 {
		t.Fatalf("%d debug lines for the repeats", n)
	}
	// An hour later the timed refresh fails the same way and warns again.
	r.advance(envWarnWindow)
	r.waitCalls(5)
	if n := r.count("WARN", "could not be refreshed"); n != 2 {
		t.Fatalf("%d warnings after an hour", n)
	}
	r.use(resolvedWith(filepath.Join(t.TempDir(), "bin")))
	r.e.trigger()
	r.waitCalls(6)
	if r.e.snapshot().errText != "" || r.count("INFO", "the user environment was resolved again") != 1 {
		t.Fatalf("the recovery: %+v %s", r.e.snapshot(), r.sink.text())
	}
}

// A refresh that succeeds after a failed first resolution makes the user environment the source.
func TestRefreshAfterAFailedFirstResolution(t *testing.T) {
	r := newEnvRig(t, failingWith("no shell"))
	r.start()
	if source := r.e.source(); source != envSourceInherited {
		t.Fatalf("the source after a failed first resolution is %q", source)
	}
	r.use(resolvedWith(filepath.Join(t.TempDir(), "bin")))
	r.e.trigger()
	r.waitCalls(2)
	if source := r.e.source(); source != envSourceLoginShell {
		t.Fatalf("the source after the refresh is %q", source)
	}
	if r.count("INFO", "worker environment source changed") != 1 {
		t.Fatalf("no source change logged: %s", r.sink.text())
	}
}

// A new scan PATH is merged at once, without a resolution; a resolution in progress delays it
// until its end.
func TestScanPathChangeMergesAtOnce(t *testing.T) {
	login := filepath.Join(t.TempDir(), "login")
	r := newEnvRig(t, resolvedWith(login))
	r.start()
	scan := filepath.Join(t.TempDir(), "scan")
	begun := time.Now()
	writeScan(t, r.home, remote.HostScan{Path: scan})
	sep := string(os.PathListSeparator)
	waitFor(t, "the merged PATH", func() bool { return strings.HasPrefix(process.Getenv("PATH"), login+sep+scan) })
	if elapsed := time.Since(begun); elapsed > time.Second {
		t.Fatalf("the merge took %v", elapsed)
	}
	r.waitCalls(1)
	// While a resolution runs, the next change waits for its end and merges the latest scan.
	release := make(chan struct{})
	var entered atomic.Int32
	r.use(blockingUntil(release, &entered, resolvedWith(login)))
	r.e.trigger()
	waitFor(t, "the resolution", func() bool { return entered.Load() == 1 })
	later := filepath.Join(t.TempDir(), "later")
	writeScan(t, r.home, remote.HostScan{Path: later})
	r.settle()
	if strings.Contains(process.Getenv("PATH"), later) {
		t.Fatal("the PATH changed during a resolution")
	}
	close(release)
	waitFor(t, "the later scan", func() bool { return strings.HasPrefix(process.Getenv("PATH"), login+sep+later) })
}

// Without a successful resolution, a scan PATH makes the fallback scan_path.
func TestScanOfAnInheritedWorkerMakesItScanPath(t *testing.T) {
	r := newEnvRig(t, failingWith("no shell"))
	r.start()
	scan := filepath.Join(t.TempDir(), "scan")
	writeScan(t, r.home, remote.HostScan{Path: scan})
	waitFor(t, "the scan source", func() bool { return r.e.source() == envSourceScanPath })
	if !strings.HasPrefix(process.Getenv("PATH"), scan) || r.writes.Load() != 1 {
		t.Fatalf("PATH %q, %d writes", process.Getenv("PATH"), r.writes.Load())
	}
}

// A new scan time resolves again; a host.json change without new scan fields rewrites nothing.
func TestRescanTriggersAResolution(t *testing.T) {
	r := newEnvRig(t, resolvedWith(filepath.Join(t.TempDir(), "bin")))
	r.start()
	if err := remote.UpdateHostRecord(r.home, func(h *remote.HostRecord) error { h.Version = "renamed"; return nil }); err != nil {
		t.Fatal(err)
	}
	r.waitCalls(1)
	if r.writes.Load() != 0 {
		t.Fatal("worker.json was written without a change of its fields")
	}
	writeScan(t, r.home, remote.HostScan{ScannedAt: r.now()})
	r.waitCalls(2)
}

// A refresh whose result equals the recorded state does not rewrite worker.json.
func TestUnchangedRefreshWritesNoRecord(t *testing.T) {
	r := newEnvRig(t, resolvedWith(filepath.Join(t.TempDir(), "bin")))
	r.start()
	r.e.trigger()
	r.waitCalls(2)
	if r.writes.Load() != 0 || r.e.pathGeneration() != 0 {
		t.Fatalf("an unchanged refresh wrote %d records and moved the PATH generation to %d", r.writes.Load(), r.e.pathGeneration())
	}
	r.advance(time.Second)
	r.e.trigger()
	r.waitCalls(3)
	if r.writes.Load() != 1 {
		t.Fatalf("a new attempt time wrote %d records", r.writes.Load())
	}
}

// A lookup that finds nothing triggers a refresh without waiting for it, at most once per name
// within five minutes and once for all names within a minute.
func TestLookPathMissTriggersALimitedRefresh(t *testing.T) {
	r := newEnvRig(t, resolvedWith(filepath.Join(t.TempDir(), "bin")))
	r.e = newEnvironment(r.o, nativeEnvPlatform)
	pending := func() int {
		select {
		case <-r.e.refresh.wake:
			return 1
		default:
			return 0
		}
	}
	defer process.OnLookPathMiss(r.e.missed)()
	if _, err := process.LookPath("kander-missing-hc"); err == nil {
		t.Fatal("the probe program exists")
	}
	if pending() != 1 {
		t.Fatal("a missing program triggered no refresh")
	}
	r.advance(2 * time.Minute)
	_, _ = process.LookPath("kander-missing-hc")
	if pending() != 0 {
		t.Fatal("the same name triggered twice within five minutes")
	}
	r.advance(3 * time.Minute)
	_, _ = process.LookPath("kander-missing-hc")
	if pending() != 1 {
		t.Fatal("the same name triggered nothing after five minutes")
	}
	r.advance(10 * time.Second)
	r.e.missed("git")
	r.advance(10 * time.Second)
	r.e.missed("herdr")
	if pending() != 0 {
		t.Fatal("other names triggered again within a minute")
	}
	r.advance(time.Minute)
	r.e.missed("git")
	if pending() != 1 {
		t.Fatal("another name triggered nothing after a minute")
	}
}

// The caller of a missing lookup does not wait for the refresh it triggers.
func TestLookPathMissDoesNotWaitForTheRefresh(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "bin")
	r := newEnvRig(t, resolvedWith(dir))
	r.start()
	release := make(chan struct{})
	defer close(release)
	var entered atomic.Int32
	r.use(blockingUntil(release, &entered, resolvedWith(dir)))
	defer process.OnLookPathMiss(r.e.missed)()
	_, _ = process.LookPath("kander-missing-a")
	waitFor(t, "the triggered resolution", func() bool { return entered.Load() == 1 })
	r.advance(envMissNameWindow)
	returned := make(chan struct{})
	go func() {
		_, _ = process.LookPath("kander-missing-b")
		close(returned)
	}()
	select {
	case <-returned:
	case <-time.After(time.Second):
		t.Fatal("the lookup waited for the refresh")
	}
}

// A start order whose kander start did not find its program triggers a limited refresh; other
// failures do not.
func TestStartOrderNotFoundTriggersARefresh(t *testing.T) {
	r := newEnvRig(t, resolvedWith(filepath.Join(t.TempDir(), "bin")))
	r.e = newEnvironment(r.o, nativeEnvPlatform)
	h := &hostAgent{o: r.o, env: r.e}
	order := api.StartOrder{ID: "so-1", Agent: "claude", Launcher: "herdr"}
	h.noteStartFailure(order, "start_failed")
	if len(r.e.refresh.wake) != 0 {
		t.Fatal("another failure triggered a refresh")
	}
	h.noteStartFailure(order, startCodeExecutableNotFound)
	if len(r.e.refresh.wake) != 1 {
		t.Fatal("executable_not_found triggered no refresh")
	}
	<-r.e.refresh.wake
	h.noteStartFailure(order, startCodeExecutableNotFound)
	if len(r.e.refresh.wake) != 0 {
		t.Fatal("the same start triggered twice within the limit")
	}
}

// A changed PATH ends the backoff of blocked deliveries, also when the PATH changed while the
// failed resolution ran.
func TestPathChangeEndsTheDeliveryBackoff(t *testing.T) {
	h := newHarness(t)
	h.loop.env = &environment{}
	key := credentialKey{}
	h.loop.failResolution(key, "w", "s", "herdr not found", h.now(), 0)
	if h.loop.canResolve(key, h.now().Add(time.Second), "w", "s", time.Time{}) {
		t.Fatal("a blocked delivery resolved inside its backoff")
	}
	h.loop.env.pathGen = 1
	if !h.loop.canResolve(key, h.now().Add(time.Second), "w", "s", time.Time{}) {
		t.Fatal("the delivery still waits after the PATH changed")
	}
	// A resolution that began before the change and failed after it is retried too.
	h.loop.failResolution(key, "w", "s", "herdr not found", h.now().Add(2*time.Second), 0)
	if !h.loop.canResolve(key, h.now().Add(3*time.Second), "w", "s", time.Time{}) {
		t.Fatal("a failure of the old PATH restored the backoff")
	}
	h.loop.failResolution(key, "w", "s", "herdr not found", h.now().Add(4*time.Second), 1)
	if h.loop.canResolve(key, h.now().Add(5*time.Second), "w", "s", time.Time{}) {
		t.Fatal("a failure of the current PATH did not back off")
	}
}

// Notifications of the watcher are debounced into one refresh after two quiet seconds.
func TestRegistryNotificationsAreDebounced(t *testing.T) {
	r := newEnvRig(t, resolvedWith(filepath.Join(t.TempDir(), "bin")))
	var changed atomic.Pointer[func()]
	r.o.WatchEnvironment = func(ctx context.Context, notify func()) error {
		changed.Store(&notify)
		<-ctx.Done()
		return nil
	}
	r.start()
	waitFor(t, "the watcher", func() bool { return changed.Load() != nil })
	notify := *changed.Load()
	for range 3 {
		notify()
		r.advance(time.Second)
		r.settle()
	}
	r.waitCalls(1)
	r.advance(time.Second)
	r.waitCalls(2)
	r.advance(envNotifyDebounce)
	r.waitCalls(2)
}

// A watcher that cannot watch logs one warning within an hour, and the timed refresh goes on.
func TestWatcherFailureKeepsTheTimedRefresh(t *testing.T) {
	r := newEnvRig(t, resolvedWith(filepath.Join(t.TempDir(), "bin")))
	r.o.WatchEnvironment = func(context.Context, func()) error { return errors.New("access denied") }
	r.start()
	waitFor(t, "the warning", func() bool { return r.count("WARN", "cannot be watched") == 1 })
	r.e.stopRefresh()
	r.e.startRefresh(t.Context())
	waitFor(t, "the repeat", func() bool { return r.count("DEBUG", "cannot be watched") == 1 })
	if n := r.count("WARN", "cannot be watched"); n != 1 {
		t.Fatalf("%d warnings within an hour", n)
	}
	r.advance(envRefreshInterval)
	r.waitCalls(2)
}

// After the first resolution only the refresh supervisor writes the base environment: no other
// file of the package calls the provider.
func TestOnlyTheEnvironmentWritesTheBaseEnvironment(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		calls := strings.Count(string(data), "process.SetBaseEnvironment(")
		switch file {
		case "environment.go":
			// installLocked is the one writer: newEnvironment sets the fallback through it too.
			if calls != 1 {
				t.Fatalf("environment.go sets the base environment %d times", calls)
			}
		case "worker.go":
			// The reset once Serve stopped the supervisor.
			if calls != 1 || !strings.Contains(string(data), "defer process.SetBaseEnvironment(nil)") {
				t.Fatalf("worker.go sets the base environment %d times", calls)
			}
		default:
			if calls != 0 {
				t.Fatalf("%s sets the base environment", file)
			}
		}
	}
}
