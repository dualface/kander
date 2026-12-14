package worker

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/servicectl"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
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
	testassert.Eq(r.t, r.calls.Load(), n)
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
	testassert.NoErr(t, remote.UpdateHostRecord(home, func(r *remote.HostRecord) error { r.Scan = &scan; return nil }))
}

func TestRefreshRunsEveryTenMinutes(t *testing.T) {
	testassert.Eq(t, envRefreshInterval, 10*time.Minute, "the refresh interval is")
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
	testassert.Eq(t, entered.Load(), 1)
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
	testassert.False(t, !slices.Contains(after, "WORKER_REFRESH_PROBE=after-91c2") || !strings.HasPrefix(process.Getenv("PATH"), newDir), "the base environment after the refresh: %v", after)
	testassert.True(t, slices.Equal(prepared, before), "a command prepared before the refresh changed its environment")
	waitFor(t, "the record", func() bool { return r.writes.Load() == 1 })
	if r.e.pathGeneration() != 1 || r.count("INFO", "worker environment PATH changed") != 1 {
		t.Fatalf("PATH generation %d, log %s", r.e.pathGeneration(), r.sink.text())
	}
	testassert.False(t, strings.Contains(r.sink.text(), "after-91c2") || strings.Contains(r.sink.text(), newDir), "the log holds a variable value")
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
	testassert.False(t, !slices.Equal(process.Environ(), good) || state.source != envSourceLoginShell || state.errText != "rc failed" || !state.resolvedAt.Equal(resolvedAt), "after failed refreshes: %+v", state)
	testassert.Eq(t, r.count("WARN", "could not be refreshed"), 1)
	testassert.Eq(t, r.count("DEBUG", "could not be refreshed"), 2)
	// An hour later the timed refresh fails the same way and warns again.
	r.advance(envWarnWindow)
	r.waitCalls(5)
	testassert.Eq(t, r.count("WARN", "could not be refreshed"), 2)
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
	testassert.Eq(t, r.e.source(), envSourceInherited, "the source after a failed first resolution is")
	r.use(resolvedWith(filepath.Join(t.TempDir(), "bin")))
	r.e.trigger()
	r.waitCalls(2)
	testassert.Eq(t, r.e.source(), envSourceLoginShell, "the source after the refresh is")
	testassert.Eq(t, r.count("INFO", "worker environment source changed"), 1, "no source change logged")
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
	elapsed := time.Since(begun)
	testassert.False(t, elapsed > time.Second, "the merge took %v", elapsed)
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
	testassert.NotContains(t, process.Getenv("PATH"), later, "the PATH changed during a resolution")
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
	testassert.NoErr(t, remote.UpdateHostRecord(r.home, func(h *remote.HostRecord) error { h.Version = "renamed"; return nil }))
	r.waitCalls(1)
	testassert.Eq(t, r.writes.Load(), 0, "worker.json was written without a change of its fields")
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
	testassert.Eq(t, r.writes.Load(), 1, "a new attempt time wrote")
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
	testassert.Err(t, testassert.ErrOf(process.LookPath("kander-missing-hc")), "the probe program exists")
	testassert.Eq(t, pending(), 1, "a missing program triggered no refresh")
	r.advance(2 * time.Minute)
	_, _ = process.LookPath("kander-missing-hc")
	testassert.Eq(t, pending(), 0, "the same name triggered twice within five minutes")
	r.advance(3 * time.Minute)
	_, _ = process.LookPath("kander-missing-hc")
	testassert.Eq(t, pending(), 1, "the same name triggered nothing after five minutes")
	r.advance(10 * time.Second)
	r.e.missed("git")
	r.advance(10 * time.Second)
	r.e.missed("herdr")
	testassert.Eq(t, pending(), 0, "other names triggered again within a minute")
	r.advance(time.Minute)
	r.e.missed("git")
	testassert.Eq(t, pending(), 1, "another name triggered nothing after a minute")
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
	testassert.Eq(t, len(r.e.refresh.wake), 0, "another failure triggered a refresh")
	h.noteStartFailure(order, startCodeExecutableNotFound)
	testassert.Eq(t, len(r.e.refresh.wake), 1, "executable_not_found triggered no refresh")
	<-r.e.refresh.wake
	h.noteStartFailure(order, startCodeExecutableNotFound)
	testassert.Eq(t, len(r.e.refresh.wake), 0, "the same start triggered twice within the limit")
}

// A changed PATH ends the backoff of blocked deliveries, also when the PATH changed while the
// failed resolution ran.
func TestPathChangeEndsTheDeliveryBackoff(t *testing.T) {
	h := newHarness(t)
	h.loop.env = &environment{}
	key := credentialKey{}
	h.loop.failResolution(key, "w", "s", "herdr not found", h.now(), 0)
	testassert.False(t, h.loop.canResolve(key, h.now().Add(time.Second), "w", "s", time.Time{}), "a blocked delivery resolved inside its backoff")
	h.loop.env.pathGen = 1
	testassert.True(t, h.loop.canResolve(key, h.now().Add(time.Second), "w", "s", time.Time{}), "the delivery still waits after the PATH changed")
	// A resolution that began before the change and failed after it is retried too.
	h.loop.failResolution(key, "w", "s", "herdr not found", h.now().Add(2*time.Second), 0)
	testassert.True(t, h.loop.canResolve(key, h.now().Add(3*time.Second), "w", "s", time.Time{}), "a failure of the old PATH restored the backoff")
	h.loop.failResolution(key, "w", "s", "herdr not found", h.now().Add(4*time.Second), 1)
	testassert.False(t, h.loop.canResolve(key, h.now().Add(5*time.Second), "w", "s", time.Time{}), "a failure of the current PATH did not back off")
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
	testassert.Eq(t, r.count("WARN", "cannot be watched"), 1)
	r.advance(envRefreshInterval)
	r.waitCalls(2)
}

// After the first resolution only the refresh supervisor writes the base environment: no other
// file of the package calls the provider.
func TestOnlyTheEnvironmentWritesTheBaseEnvironment(t *testing.T) {
	files, err := filepath.Glob("*.go")
	testassert.NoErr(t, err)
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		data := []byte(testkit.ReadFile(t, file))
		calls := strings.Count(string(data), "process.SetBaseEnvironment(")
		switch file {
		case "environment.go":
			testassert.
				// installLocked is the one writer: newEnvironment sets the fallback through it too.
				Eq(t, calls, 1, "environment.go sets the base environment")
		case "worker.go":
			testassert.
				// The reset once Serve stopped the supervisor.
				False(t, calls != 1 || !strings.Contains(string(data), "defer process.SetBaseEnvironment(nil)"), "worker.go sets the base environment %d times", calls)
		default:
			testassert.Eq(t, calls, 0, "%s sets the base environment", file)
		}
	}
}

func bufferLogger() (*slog.Logger, *bytes.Buffer) {
	var buf bytes.Buffer
	return slog.New(slog.NewJSONHandler(&buf, nil)), &buf
}

func logRecords(t *testing.T, buf *bytes.Buffer) []map[string]any {
	t.Helper()
	var records []map[string]any
	for line := range strings.SplitSeq(strings.TrimSpace(buf.String()), "\n") {
		if line == "" {
			continue
		}
		record := testkit.UnmarshalJSON[map[string]any](t, []byte(line))
		records = append(records, record)
	}
	return records
}

func writeWorkerConfig(t *testing.T, mutate func(map[string]any)) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.json")
	t.Setenv(config.EnvConfig, path)
	t.Chdir(t.TempDir())
	data, err := json.Marshal(config.DefaultConfig())
	testassert.NoErr(t, err)
	doc := testkit.UnmarshalJSON[map[string]any](t, data)
	mutate(doc)
	data, err = json.Marshal(doc)
	testassert.NoErr(t, err)
	testassert.NoErr(t, os.WriteFile(path, data, 0o600))
	return path
}

// A worker that starts with a configuration holding settings of a newer version logs each of
// them once as a warning, by path and kind and never by value.
func TestWorkerLogsIgnoredConfigurationOnce(t *testing.T) {
	writeWorkerConfig(t, func(doc map[string]any) {
		doc["future_top"] = map[string]any{"secret": "value-from-a-newer-version"}
		doc["server"] = map[string]any{"token": "secret-token"}
		doc["agents"] = map[string]any{"badagent": map[string]any{"path": "sh", "dialect": "futuredialect"}}
	})
	logger, buf := bufferLogger()
	logIgnoredConfig(logger)
	records := logRecords(t, buf)
	got := map[string]string{}
	for _, record := range records {
		testassert.Eq(t, record["level"], "WARN", "level")
		path, _ := record["path"].(string)
		kind, _ := record["kind"].(string)
		testassert.NoKey(t, got, path, "%s logged twice", path)
		got[path] = kind
	}
	want := map[string]string{"future_top": config.IgnoredField, "server.token": config.IgnoredField, "agents.badagent.path": config.IgnoredLegacyAgentField, "agents.badagent.dialect": config.IgnoredLegacyAgentField}
	testassert.Eq(t, len(got), len(want), "logged")
	for path, kind := range want {
		testassert.Eq(t, got[path], kind, "logged %v, want %v", got, want)
	}
	for _, secret := range []string{"value-from-a-newer-version", "secret-token", "futuredialect"} {
		testassert.NotContains(t, buf.String(), secret, "a value reached the log")
	}
}

func TestWorkerLogsNothingWithoutIgnoredConfiguration(t *testing.T) {
	writeWorkerConfig(t, func(map[string]any) {})
	logger, buf := bufferLogger()
	logIgnoredConfig(logger)
	testassert.Eq(t, buf.Len(), 0, "log")
}

// The worker runs in the client home, which may sit below a directory that holds a project
// overlay. Its startup report covers the scope configuration only: the overlay's own ignored
// settings are not logged, and an overlay that does not load does not hide the scope's.
func TestWorkerLogsOnlyTheScopeConfigurationBelowAProjectOverlay(t *testing.T) {
	writeWorkerConfig(t, func(doc map[string]any) { doc["future_top"] = true })
	project := t.TempDir()
	home := filepath.Join(project, "client")
	testassert.NoErr(t, os.MkdirAll(home, 0o700))
	t.Chdir(home)
	overlay := filepath.Join(project, config.OverlayFilename)
	for name, content := range map[string]string{
		"an overlay with ignored keys": `{"future_overlay":{"x":1},"server":{"token":"overlay-secret"}}`,
		"an overlay that is invalid":   `{"tui":"not an object"}`,
	} {
		testassert.NoErr(t, os.WriteFile(overlay, []byte(content), 0o600))
		logger, buf := bufferLogger()
		logIgnoredConfig(logger)
		records := logRecords(t, buf)
		if len(records) != 1 || records[0]["path"] != "future_top" {
			t.Fatalf("%s: log=%s", name, buf.String())
		}
	}
}

// A worker that starts with a configuration that cannot be loaded logs one warning and goes on:
// it takes the worker lock and writes its record, and it ends with status 0 when told to stop.
func TestWorkerStartsWhenTheConfigurationCannotBeLoaded(t *testing.T) {
	path := writeWorkerConfig(t, func(map[string]any) {})
	testassert.NoErr(t, os.WriteFile(path, []byte("{not json"), 0o600))
	home := filepath.Join(t.TempDir(), "client")
	stubPlatformResolver(t)
	var log syncBuffer
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	status := make(chan int, 1)
	go func() { status <- runWorker(ctx, home, &log) }()
	deadline := time.Now().Add(10 * time.Second)
	for {
		if _, state, _ := remote.ReadWorkerRecord(home); state == remote.WorkerRecordRecorded {
			break
		}
		if time.Now().After(deadline) {
			stop()
			t.Fatalf("the worker did not start: exit=%v log=%s", <-status, log.String())
		}
		time.Sleep(10 * time.Millisecond)
	}
	stop()
	if code := <-status; code != 0 {
		t.Fatalf("exit=%d log=%s", code, log.String())
	}
	buf := bytes.NewBufferString(log.String())
	var warnings int
	for _, record := range logRecords(t, buf) {
		if record["level"] == "WARN" && strings.Contains(record["msg"].(string), "could not be loaded") {
			warnings++
		}
	}
	if warnings != 1 {
		t.Fatalf("warnings=%d log=%s", warnings, log.String())
	}
}

// syncBuffer is a log destination that the worker goroutine writes while the test reads it.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func workerLogOptions(t *testing.T, home string, own bool) Options {
	t.Helper()
	path := filepath.Join(home, "worker.log")
	testassert.NoErr(t, os.WriteFile(path, bytes.Repeat([]byte("old line\n"), 1000), 0600))
	if !own {
		path = filepath.Join(t.TempDir(), "other.log")
	}
	file, err := fs.OpenAppendFile(filepath.Dir(path), path)
	testassert.NoErr(t, err)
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
			testassert.NoErr(t, Serve(t.Context(), o))
			held, err := remote.WorkerHeld(home)
			testassert.False(t, err != nil || held, "idle worker kept lock", err)
			archive := filepath.Join(home, "worker.log.1.gz")
			if _, err := os.Stat(archive); own && err != nil || !own && !os.IsNotExist(err) {
				t.Fatal("wrong trim ownership", err)
			}
			// With no lock holder, no later check may touch an oversized log.
			data := bytes.Repeat([]byte("after exit\n"), 1000)
			path := filepath.Join(home, "worker.log")
			testassert.NoErr(t, os.WriteFile(path, data, 0600))
			time.Sleep(20 * time.Millisecond)
			got, err := os.ReadFile(path)
			testassert.False(t, err != nil || !bytes.Equal(got, data), "capper still ran after idle exit", err)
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
				testassert.CheckFalse(t, !stopped() || held || err != nil, "capper outlived lock at spawn", held, err)
				return nil, errors.New("test failed spawn")
			}
			result := r.handover(t)
			testassert.True(t, stopped(), "handover kept old capper")
			if managed {
				testassert.False(t, result != handoverDone || r.w.logCap != nil || r.lock.file != nil, "managed handover retained capper or lock")
			} else {
				testassert.False(t, result != handoverNone || r.w.logCap == nil || r.w.logCap == opened || r.lock.file == nil, "failed handover did not restart capper under lock")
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
	testassert.NoErr(t, err)
	chunk := bytes.Repeat([]byte("old line\n"), 8192)
	for size := 0; size <= servicectl.LogCap; size += len(chunk) {
		if _, err := file.Write(chunk); err != nil {
			file.Close()
			t.Fatal(err)
		}
	}
	testassert.NoErr(t, file.Close())

	executable, err := os.Executable()
	testassert.NoErr(t, err)
	child, err := remote.StartWorker(home, executable, probeModeEnv+"=log-cap", config.EnvConfig+"="+filepath.Join(t.TempDir(), "config.json"))
	testassert.NoErr(t, err)
	t.Cleanup(func() {
		if !child.Exited() {
			p, _ := os.FindProcess(child.PID())
			p.Kill()
			waitFor(t, "test worker exit", child.Exited)
		}
	})
	waitFor(t, "production worker log cap", func() bool { _, err := os.Stat(filepath.Join(home, "worker.log.1.gz")); return err == nil })
	stopped, err := remote.StopWorker(t.Context(), home, 5*time.Millisecond, 5*time.Second)
	testassert.False(t, err != nil || !stopped, "temporary worker stop", stopped, err)
	waitFor(t, "detached test worker exit", child.Exited)
}

func serveLogCapChild() int {
	// The subprocess uses the production log wiring, without resolving the
	// developer's login environment or subscribing to registry changes.
	platformResolver = func() EnvironmentResolver { return nil }
	platformWatcher = func() EnvironmentWatcher { return nil }
	return run()
}

func TestManagedOptionsExitOnHandoverOutsideWindows(t *testing.T) {
	for _, c := range []struct {
		managed      bool
		goos         string
		exitHandover bool
	}{{true, "linux", true}, {true, "darwin", true}, {true, "windows", false}, {false, "linux", false}} {
		o := managedOptions(Options{}, c.managed, c.goos)
		testassert.False(t, o.Managed != c.managed || o.ExitOnHandover != c.exitHandover, "%+v: %+v", c, o)
	}
}

// A worker without claims exits after the idle time unless it is managed: a service worker
// stays for the starts directed at its host.
func TestOnlyAnUnmanagedWorkerExitsWhenIdle(t *testing.T) {
	r := newRig(t)
	idle := r.options()
	idle.IdleExit = time.Millisecond
	idle.Now = time.Now
	done := make(chan error, 1)
	go func() { done <- Serve(t.Context(), idle) }()
	select {
	case err := <-done:
		testassert.NoErr(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("an unmanaged worker without claims did not exit")
	}

	managed := r.options()
	managed.IdleExit, managed.Now, managed.Managed = time.Millisecond, time.Now, true
	ctx, cancel := context.WithCancel(t.Context())
	done = make(chan error, 1)
	go func() { done <- Serve(ctx, managed) }()
	r.ticks(20)
	select {
	case err := <-done:
		t.Fatalf("a managed worker exited without claims: %v", err)
	default:
	}
	testassert.True(t, readRecord(t, r.home).Managed, "worker.json does not say the worker is managed")
	finish(t, done, cancel)
}

// A managed worker on Linux and macOS leaves the start of the replaced binary to its service
// manager: it releases the lock and exits without starting a successor.
func TestManagedWorkerExitsOnHandoverWithoutStartingASuccessor(t *testing.T) {
	r := newRig(t)
	r.claimed("managed-handover")
	opts := r.options()
	opts.Managed, opts.ExitOnHandover = true, true
	done := make(chan error, 1)
	go func() { done <- Serve(t.Context(), opts) }()
	waitFor(t, "the worker start", func() bool { return r.sink.find("worker started") != nil })
	r.writeExecutable("v2")
	select {
	case err := <-done:
		testassert.NoErr(t, err, "the exit for a replaced binary ends Serve with nil")
	case <-time.After(5 * time.Second):
		t.Fatal("the managed worker did not exit for its replaced binary")
	}
	if r.spawns.Load() != 0 || r.probes.Load() != 1 {
		t.Fatalf("probes=%d spawns=%d, want 1 and 0", r.probes.Load(), r.spawns.Load())
	}
	held, err := remote.WorkerHeld(r.home)
	testassert.False(t, err != nil || held, "worker.lock must be free after the exit: %v %v", held, err)
	testassert.NotNil(t, r.sink.find("worker exits for its service manager to start the replaced binary"), "the exit is not logged")
}

// The successor of a managed worker on Windows stays managed; any other detached worker never
// inherits KANDER_MANAGED.
func TestSuccessorOfAManagedWorkerStaysManaged(t *testing.T) {
	self, err := os.Executable()
	testassert.NoErr(t, err)
	t.Setenv(process.EnvManaged, "1")
	for _, managed := range []bool{true, false} {
		home := t.TempDir()
		out := filepath.Join(t.TempDir(), "env")
		t.Setenv(probeModeEnv, "env")
		t.Setenv(probePIDFileEnv, out)
		p, err := startSuccessor(home, self, managed)
		testassert.NoErr(t, err)
		waitFor(t, "the successor", func() bool { return p.Exited() })
		data := []byte(testkit.ReadFile(t, out))
		want := ""
		if managed {
			want = "1"
		}
		testassert.Eq(t, strings.TrimSpace(string(data)), want, "managed=%v: the successor saw KANDER_MANAGED", managed)
	}
}

// serveUntilHeld starts a worker for home and waits until it holds worker.lock.
func serveUntilHeld(t *testing.T, ctx context.Context, home string) <-chan error {
	t.Helper()
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	done := make(chan error, 1)
	go func() {
		done <- Serve(ctx, Options{Home: home, Tick: 10 * time.Millisecond, IdleExit: time.Hour, Logger: quiet})
	}()
	deadline := time.Now().Add(5 * time.Second)
	for {
		held, err := remote.WorkerLockHeld(home)
		testassert.NoErr(t, err)
		if held {
			return done
		}
		testassert.False(t, time.Now().After(deadline), "the worker never took the lock")
		time.Sleep(10 * time.Millisecond)
	}
}

func TestWorkerExitsOnAStopRequest(t *testing.T) {
	home := t.TempDir()
	done := serveUntilHeld(t, t.Context(), home)
	testassert.NoErr(t, remote.WriteWorkerStopRequest(home, time.Now()))
	select {
	case err := <-done:
		testassert.NoErr(t, err, "the worker did not exit normally")
	case <-time.After(5 * time.Second):
		t.Fatal("the worker did not exit on the stop request")
	}
	if held, err := remote.WorkerLockHeld(home); err != nil || held {
		t.Fatalf("the worker kept its lock: held=%t err=%v", held, err)
	}
	_, found, err := remote.ReadWorkerStopRequest(home)
	testassert.False(t, err != nil || found, "the stop request stays: found=%t err=%v", found, err)
}

func TestWorkerRemovesAnOlderStopRequestAndRuns(t *testing.T) {
	home := t.TempDir()
	testassert.NoErr(t, remote.WriteWorkerStopRequest(home, time.Now().Add(-time.Minute)))
	ctx, cancel := context.WithCancel(t.Context())
	done := serveUntilHeld(t, ctx, home)
	deadline := time.Now().Add(5 * time.Second)
	for {
		_, found, err := remote.ReadWorkerStopRequest(home)
		testassert.NoErr(t, err)
		if !found {
			break
		}
		testassert.False(t, time.Now().After(deadline), "the older stop request was not removed")
		time.Sleep(10 * time.Millisecond)
	}
	held, err := remote.WorkerLockHeld(home)
	testassert.False(t, err != nil || !held, "the worker stopped on an older request: held=%t err=%v", held, err)
	cancel()
	testassert.NoErr(t, <-done)
}
