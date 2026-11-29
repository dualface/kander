package worker

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/dualface/kander/v2/internal/remote"
)

// The timings of the refresh of the base environment. They are constants: the user decided on a
// fixed interval without a configuration key.
const (
	// envRefreshInterval is the time from the end of one refresh to the next timed one.
	envRefreshInterval = 10 * time.Minute
	// envPollInterval is how often the supervisor checks host.json and its due refreshes.
	envPollInterval = time.Second
	// envMissNameWindow and envMissAnyWindow limit the refreshes a program that was not found
	// asks for: one per name within the first, one for all names within the second.
	envMissNameWindow = 5 * time.Minute
	envMissAnyWindow  = time.Minute
	// envNotifyDebounce is the quiet time after a registry notification before its refresh.
	envNotifyDebounce = 2 * time.Second
	// envWarnWindow is how long the same warning of the environment stays at DEBUG after its
	// WARN.
	envWarnWindow = time.Hour
)

// EnvironmentWatcher reports each change of the environment the user environment comes from
// (on Windows the registry environment keys) by calling changed, until ctx ends. It returns at
// once with an error when it cannot watch, and nil once ctx ended.
type EnvironmentWatcher func(ctx context.Context, changed func()) error

// refreshState is the part of environment the refresh supervisor uses.
type refreshState struct {
	// wake carries one pending trigger; a trigger while one is pending is merged into it.
	wake chan struct{}
	// ctl guards run.
	ctl sync.Mutex
	run *renewals
	// next and stamp belong to the supervisor goroutine; a pause waits for it to end before
	// another one starts, so they are never shared.
	next  time.Time
	stamp fileStamp
	// snapStamp is the stamp of the snapshot file; resolve sets it before the supervisor starts.
	snapStamp fileStamp
	// writeRecord publishes worker.json; Serve sets it before the supervisor starts.
	writeRecord func()
	// triggerMu guards the fields below, which the callers of a trigger share.
	triggerMu sync.Mutex
	misses    map[string]time.Time
	lastMiss  time.Time
	notifyAt  time.Time
}

func (r *refreshState) init() {
	r.wake = make(chan struct{}, 1)
	r.misses = map[string]time.Time{}
}

// fileStamp tells a changed file (host.json, the snapshot file) from an unchanged one without
// reading it.
type fileStamp struct {
	exists  bool
	modTime time.Time
	size    int64
}

func statFile(path string) fileStamp {
	info, err := os.Stat(path)
	if err != nil {
		return fileStamp{}
	}
	return fileStamp{exists: true, modTime: info.ModTime(), size: info.Size()}
}

// warnLimit holds when each warning text was last logged at WARN.
type warnLimit map[string]time.Time

// allow reports whether text may be logged at WARN now, and records it when it may.
func (l warnLimit) allow(text string, now time.Time) bool {
	if last, seen := l[text]; seen && now.Sub(last) < envWarnWindow {
		return false
	}
	for key, last := range l {
		if now.Sub(last) >= envWarnWindow {
			delete(l, key)
		}
	}
	l[text] = now
	return true
}

// trigger asks the supervisor for a refresh without waiting for it.
func (e *environment) trigger() {
	select {
	case e.refresh.wake <- struct{}{}:
	default:
	}
}

// missed is the callback of a lookup that did not find name: it triggers a refresh, at most once
// per name within envMissNameWindow and once for all names within envMissAnyWindow. The caller
// gets its error at once; the refresh only helps the next lookup.
func (e *environment) missed(name string) {
	now := e.o.Now()
	r := &e.refresh
	r.triggerMu.Lock()
	last, seen := r.misses[name]
	limited := (seen && now.Sub(last) < envMissNameWindow) || (!r.lastMiss.IsZero() && now.Sub(r.lastMiss) < envMissAnyWindow)
	if !limited {
		for key, at := range r.misses {
			if now.Sub(at) >= envMissNameWindow {
				delete(r.misses, key)
			}
		}
		r.misses[name], r.lastMiss = now, now
	}
	r.triggerMu.Unlock()
	if !limited {
		e.trigger()
	}
}

// notified is the callback of the environment watcher: a refresh follows once no notification
// came for envNotifyDebounce.
func (e *environment) notified() {
	r := &e.refresh
	r.triggerMu.Lock()
	r.notifyAt = e.o.Now().Add(envNotifyDebounce)
	r.triggerMu.Unlock()
}

// notifyDue reports and clears a debounced notification whose quiet time is over.
func (e *environment) notifyDue(now time.Time) bool {
	r := &e.refresh
	r.triggerMu.Lock()
	defer r.triggerMu.Unlock()
	if r.notifyAt.IsZero() || now.Before(r.notifyAt) {
		return false
	}
	r.notifyAt = time.Time{}
	return true
}

// startRefresh starts the supervisor and the environment watcher; it does nothing while they run
// or for a nil environment. The timed refresh keeps its due time across a pause.
func (e *environment) startRefresh(ctx context.Context) {
	if e == nil {
		return
	}
	r := &e.refresh
	r.ctl.Lock()
	defer r.ctl.Unlock()
	if r.run != nil {
		return
	}
	ctx, cancel := context.WithCancel(ctx)
	run := &renewals{cancel: cancel, done: make(chan struct{})}
	r.run = run
	if r.next.IsZero() {
		r.next = e.o.Now().Add(envRefreshInterval)
	}
	go func() {
		defer close(run.done)
		var watching sync.WaitGroup
		if e.o.WatchEnvironment != nil {
			watching.Go(func() { e.watch(ctx) })
		}
		e.supervise(ctx)
		watching.Wait()
	}()
}

// stopRefresh stops the supervisor and the watcher and waits until they ended. A resolution in
// progress is canceled, which kills its process group, and its result is dropped. After it
// returns the supervisor writes neither the base environment nor worker.json until the next
// startRefresh, which is what a handover needs before it releases worker.lock.
func (e *environment) stopRefresh() {
	if e == nil {
		return
	}
	r := &e.refresh
	r.ctl.Lock()
	run := r.run
	r.run = nil
	r.ctl.Unlock()
	if run == nil {
		return
	}
	run.cancel()
	<-run.done
}

// watch runs the environment watcher; a failure to watch logs a limited warning and leaves the
// timed refresh.
func (e *environment) watch(ctx context.Context) {
	err := e.o.WatchEnvironment(ctx, e.notified)
	if err == nil || ctx.Err() != nil {
		return
	}
	text := envErrorSummary(err.Error())
	e.mu.Lock()
	allowed := e.warns.allow("watch: "+text, e.o.Now())
	e.mu.Unlock()
	if allowed {
		e.o.Logger.Warn("the registry environment cannot be watched; the worker refreshes its environment every 10 minutes", "error", text)
	} else {
		e.o.Logger.Debug("the registry environment cannot be watched", "error", text)
	}
}

// supervise is the refresh supervisor: the only goroutine that refreshes, one resolution at a
// time. A trigger that comes during a resolution waits for its end, and every trigger pending
// then, whatever its source, is merged into one resolution.
func (e *environment) supervise(ctx context.Context) {
	ticker := time.NewTicker(e.o.EnvPoll)
	defer ticker.Stop()
	for {
		woken := false
		select {
		case <-ctx.Done():
			return
		case <-e.refresh.wake:
			woken = true
		case <-ticker.C:
		}
		if e.takePending() || woken {
			e.refreshOnce(ctx)
		}
	}
}

// takePending checks host.json and the snapshot file and reports whether any refresh is pending:
// a trigger, a notification whose quiet time is over, or the timed refresh. It consumes them all,
// so they lead to one resolution.
func (e *environment) takePending() bool {
	e.checkHostRecord()
	e.checkSnapshot()
	pending := false
	select {
	case <-e.refresh.wake:
		pending = true
	default:
	}
	now := e.o.Now()
	if e.notifyDue(now) {
		pending = true
	}
	return pending || !now.Before(e.refresh.next)
}

// refreshOnce resolves the user environment again. A success replaces the base environment as a
// whole; a failure keeps the one in place, which is the last successful one or, when none
// succeeded, the fallback. A canceled resolution changes nothing.
func (e *environment) refreshOnce(ctx context.Context) {
	resolution, err, _ := e.runResolution(ctx)
	if ctx.Err() != nil {
		return
	}
	now := e.o.Now()
	e.mu.Lock()
	before := e.state
	e.state.attemptedAt = now.UTC()
	pathChanged := false
	if err == nil {
		pathChanged = e.installResolutionLocked(resolution)
		if before.errText != "" {
			e.o.Logger.Info("the user environment was resolved again", "source", e.state.source)
		}
	} else {
		e.state.errText = envErrorSummary(err.Error())
		e.logRefreshFailureLocked(now)
	}
	e.logChangesLocked(before.source, pathChanged)
	changed := e.state != before
	e.mu.Unlock()
	e.refresh.next = now.Add(envRefreshInterval)
	e.publish(changed)
}

// logRefreshFailureLocked logs a failed refresh: one WARN per error summary within envWarnWindow,
// DEBUG for the repeats. The caller holds e.mu.
func (e *environment) logRefreshFailureLocked(now time.Time) {
	msg := "the user environment could not be refreshed; external commands keep the environment resolved before"
	if e.resolved == nil {
		msg = fallbackHint(e.state.source)
	}
	if e.warns.allow(e.state.errText, now) {
		e.o.Logger.Warn(msg, "source", e.state.source, "error", e.state.errText)
	} else {
		e.o.Logger.Debug(msg, "source", e.state.source, "error", e.state.errText)
	}
}

// logChangesLocked logs a changed source and a changed PATH, without any value. The caller holds
// e.mu.
func (e *environment) logChangesLocked(sourceBefore string, pathChanged bool) {
	if e.state.source != sourceBefore {
		e.o.Logger.Info("worker environment source changed", "from", sourceBefore, "to", e.state.source)
	}
	if pathChanged {
		e.o.Logger.Info("worker environment PATH changed", "path_generation", e.pathGen)
	}
}

// publish rewrites worker.json when the state it records changed. A changed PATH reaches the
// work loop through the PATH generation, which ends the delivery backoff and lets a not-run stop
// retry.
func (e *environment) publish(changed bool) {
	if changed && e.refresh.writeRecord != nil {
		e.refresh.writeRecord()
	}
}

// checkHostRecord merges a changed scan PATH of host.json into the base environment at once and
// triggers a resolution when the scan ran again. Without a successful resolution the base is the
// fallback, whose source follows the scan: scan_path with a scan PATH, inherited without.
func (e *environment) checkHostRecord() {
	stamp := statFile(filepath.Join(e.o.Home, remote.HostRecordName))
	if stamp == e.refresh.stamp {
		return
	}
	e.refresh.stamp = stamp
	scanPath, scannedAt := readScan(e.o.Home)
	e.mu.Lock()
	if scanPath == e.scanPath && scannedAt.Equal(e.scannedAt) {
		e.mu.Unlock()
		return
	}
	rescanned := !scannedAt.Equal(e.scannedAt)
	before := e.state
	e.scanPath, e.scannedAt = scanPath, scannedAt
	var pathChanged, envChanged bool
	if e.resolved != nil {
		pathChanged, envChanged = e.installLocked(baseFromResolution(e.platform, e.resolved, e.service, e.scanPath, e.o.Managed), e.primaryPath, false)
	} else {
		pathChanged, envChanged = e.installFallbackLocked()
	}
	e.logChangesLocked(before.source, pathChanged)
	changed := e.state != before || envChanged
	e.mu.Unlock()
	e.publish(changed)
	if rescanned {
		e.trigger()
	}
}

// checkSnapshot follows a changed snapshot file while no resolution succeeded: the fallback is
// built again from the snapshot that is there now, or from the scan when none can be used. After
// a successful resolution the snapshot is never used, so a change is only noted.
func (e *environment) checkSnapshot() {
	stamp := statFile(remote.InteractiveEnvPath(e.o.Home))
	if stamp == e.refresh.snapStamp {
		return
	}
	e.refresh.snapStamp = stamp
	e.mu.Lock()
	resolved := e.resolved != nil
	e.mu.Unlock()
	if resolved {
		return
	}
	snap := e.readSnapshot()
	e.mu.Lock()
	if e.resolved != nil {
		e.mu.Unlock()
		return
	}
	before := e.state
	e.snap = snap
	pathChanged, envChanged := e.installFallbackLocked()
	e.logChangesLocked(before.source, pathChanged)
	changed := e.state != before || envChanged
	e.mu.Unlock()
	e.publish(changed)
}

// readSnapshot reads the interactive snapshot; nil when there is none that can be used. A file
// that cannot be used logs a limited warning without its content.
func (e *environment) readSnapshot() *remote.InteractiveEnv {
	snap, ok, err := remote.ReadInteractiveEnv(e.o.Home)
	if err != nil {
		text := envErrorSummary(err.Error())
		e.mu.Lock()
		allowed := e.warns.allow("snapshot: "+text, e.o.Now())
		e.mu.Unlock()
		if allowed {
			e.o.Logger.Warn("the interactive snapshot cannot be used", "error", text)
		} else {
			e.o.Logger.Debug("the interactive snapshot cannot be used", "error", text)
		}
	}
	if !ok {
		return nil
	}
	return &snap
}
