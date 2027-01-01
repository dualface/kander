package worker

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/install"
	"github.com/dualface/kander/v2/internal/probe"
	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/statemachine/workerhandover"
	"github.com/dualface/kander/v2/internal/version"
)

const (
	probeTimeout    = 10 * time.Second
	confirmTimeout  = 10 * time.Second
	confirmPoll     = 250 * time.Millisecond
	handoverBackoff = time.Minute
)

type Successor interface {
	PID() int
	Exited() bool
}

type workerLock struct {
	home string
	file *os.File
	lock *fs.ExclusiveLock
}

func (l *workerLock) acquire(ctx context.Context) error {
	file, err := fs.OpenLockFile(l.home, filepath.Join(l.home, remote.WorkerLockName))
	if err != nil {
		return err
	}
	lockCtx, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	defer cancel()
	lock, err := fs.LockExclusiveContext(lockCtx, file)
	if err != nil {
		file.Close()
		return ErrRunning
	}
	l.file, l.lock = file, lock
	return nil
}

func (l *workerLock) release() {
	if l.file == nil {
		return
	}
	_ = l.lock.Unlock()
	_ = l.file.Close()
	l.file, l.lock = nil, nil
}

type handover struct {
	executable string
	identity   os.FileInfo
	failed     os.FileInfo
	failedAt   time.Time
}

func (o *Options) defaultHandover() {
	if o.Executable == nil {
		o.Executable = defaultHandoverExecutable
	}
	if o.Identity == nil {
		o.Identity = fileIdentity
	}
	if o.Probe == nil {
		o.Probe = func(ctx context.Context, executable string) error {
			return probeExecutable(ctx, executable, probeTimeout)
		}
	}
	if o.Spawn == nil {
		managed := o.Managed
		msixOwner := o.MSIXOwner
		o.Spawn = func(home, executable string) (Successor, error) {
			return startSuccessorWithOwner(home, executable, managed, msixOwner)
		}
	}
	if o.Held == nil {
		o.Held = remote.WorkerHeld
	}
	if o.ConfirmTimeout <= 0 {
		o.ConfirmTimeout = confirmTimeout
	}
	if o.ConfirmPoll <= 0 {
		o.ConfirmPoll = confirmPoll
	}
}

func defaultHandoverExecutable() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	if install.Packaged() {
		return exe, nil
	}
	brew, ok := install.FindBrewKander()
	if !ok || brew.Link == "" || brew.Resolved == "" {
		return exe, nil
	}
	exeInfo, err := os.Stat(exe)
	if err != nil {
		return exe, nil
	}
	brewInfo, err := os.Stat(brew.Resolved)
	if err != nil {
		return exe, nil
	}
	if os.SameFile(exeInfo, brewInfo) {
		return brew.Link, nil
	}
	return exe, nil
}

func newHandover(o Options) (*handover, error) {
	executable, err := o.Executable()
	if err != nil {
		return nil, err
	}
	identity, err := o.Identity(executable)
	if err != nil {
		return &handover{executable: executable}, err
	}
	return &handover{executable: executable, identity: identity}, nil
}

func fileIdentity(path string) (os.FileInfo, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	return file.Stat()
}

func probeExecutable(ctx context.Context, executable string, timeout time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	res, err := probe.CaptureContext(ctx, executable, command.VersionArguments())
	if err != nil {
		return err
	}
	if res.Code != 0 {
		return fmt.Errorf("version exited with code %d: %s", res.Code, strings.TrimSpace(res.Stderr))
	}
	if !strings.HasPrefix(res.Stdout, "kander ") {
		return fmt.Errorf("version printed %q, not a kander version", strings.TrimSpace(res.Stdout))
	}
	return nil
}

func startSuccessor(home, executable string, managed bool) (Successor, error) {
	return startSuccessorWithOwner(home, executable, managed, "")
}

func startSuccessorWithOwner(home, executable string, managed bool, msixOwner string) (Successor, error) {
	var env []string
	if managed {
		env = append(env, process.EnvManaged+"=1")
		if msixOwner != "" {
			env = append(env, process.EnvMSIXOwner+"="+msixOwner)
		}
	}
	p, err := remote.StartWorker(home, executable, env...)
	if err != nil {
		return nil, err
	}
	return p, nil
}

func (h *handover) due(o Options) (os.FileInfo, bool) {
	if !h.enabled() {
		return nil, false
	}
	current, err := o.Identity(h.executable)
	if err != nil || os.SameFile(h.identity, current) {
		return nil, false
	}
	if h.failed != nil && os.SameFile(h.failed, current) && o.Now().Sub(h.failedAt) < handoverBackoff {
		return nil, false
	}
	return current, true
}

func (h *handover) path() string {
	if h == nil {
		return ""
	}
	return h.executable
}

func (h *handover) enabled() bool {
	return h != nil && h.identity != nil
}

func (h *handover) fail(o Options, current os.FileInfo) {
	h.failed, h.failedAt = current, o.Now()
}

type handoverResult int

const (
	handoverNone handoverResult = iota
	handoverDone
	handoverTaken
)

type handoverFlow struct {
	state workerhandover.State
}

type handoverStep struct {
	event  workerhandover.Event
	effect func()
}

func (f *handoverFlow) advance(event workerhandover.Event) bool {
	next, ok := workerhandover.Step(f.state, event, workerhandover.Params{})
	emitWorkerKernelTrace("workerhandover", f.state, event, next, ok)
	if ok {
		f.state = next
	}
	return ok
}

func (f *handoverFlow) apply(steps ...handoverStep) error {
	for _, step := range steps {
		if !f.advance(step.event) {
			return fmt.Errorf("worker handover rejected %T in phase %d", step.event, f.state.Phase)
		}
		step.effect()
	}
	return nil
}

func (w *loop) tryHandover(ctx context.Context, h *handover, lock *workerLock) (handoverResult, error) {
	current, ok := h.due(w.o)
	if !ok {
		w.host.resumeOrders()
		return handoverNone, nil
	}
	idle := w.host.pauseOrders()
	if !idle {
		return handoverNone, nil
	}
	log := w.o.Logger.With("executable", h.executable)
	probeErr := w.o.Probe(ctx, h.executable)
	if probeErr != nil {
		w.host.resumeOrders()
		log.Warn("replaced worker binary is not usable; handover skipped", "error", probeErr)
		h.fail(w.o, current)
		return handoverNone, nil
	}
	if ctx.Err() != nil {
		w.host.resumeOrders()
		return handoverNone, nil
	}
	clear := w.settleLostMarks(ctx)
	flow := handoverFlow{state: workerhandover.Initial(workerhandover.Params{})}
	if !flow.advance(workerhandover.DrainRenewals{Idle: idle, ProbePassed: probeErr == nil, MarksClear: clear}) {
		if clear {
			w.startRenewals(ctx)
		}
		w.host.resumeOrders()
		log.Warn("a lost lease could not be stopped yet; handover postponed")
		return handoverNone, nil
	}
	if err := flow.apply(
		handoverStep{workerhandover.StopHost{}, func() {
			w.stopHost()
			w.stopHooks()
		}},
		handoverStep{workerhandover.StopPolicy{}, w.stopPolicyRefresh},
		handoverStep{workerhandover.StopObservers{}, w.stopAckObservers},
		handoverStep{workerhandover.StopReclaim{}, w.stopReclaim},
		handoverStep{workerhandover.StopEnvironment{}, w.env.stopRefresh},
		handoverStep{workerhandover.StopLog{}, w.stopLogCap},
		handoverStep{workerhandover.ReleaseLock{}, lock.release},
	); err != nil {
		return handoverNone, err
	}
	if w.o.ExitOnHandover {
		if err := flow.apply(handoverStep{workerhandover.Retire{}, w.closeRequestFiles}); err != nil {
			return handoverNone, err
		}
		log.Info("worker exits for its service manager to start the replaced binary", "old_version", version.String())
		return handoverDone, nil
	}
	next, err := w.o.Spawn(w.o.Home, h.executable)
	if err == nil {
		err = w.confirm(ctx, next)
	}
	if err == nil {
		if err := flow.apply(handoverStep{workerhandover.Retire{}, w.closeRequestFiles}); err != nil {
			return handoverNone, err
		}
		log.Info("worker handed over", "old_version", version.String(), "new_pid", next.PID())
		return handoverDone, nil
	}
	log.Error("worker handover failed; continuing with this binary", "error", err)
	h.fail(w.o, current)
	acquireErr := lock.acquire(ctx)
	if !flow.advance(workerhandover.RetakeLock{Acquired: acquireErr == nil}) {
		if errors.Is(acquireErr, ErrRunning) {
			return handoverTaken, flow.apply(handoverStep{workerhandover.Retire{}, w.closeRequestFiles})
		}
		if acquireErr != nil {
			return handoverNone, acquireErr
		}
		return handoverNone, errors.New("worker handover rejected lock recovery")
	}
	return handoverNone, flow.apply(
		handoverStep{workerhandover.StartLog{}, func() { w.startLogCap(ctx) }},
		handoverStep{workerhandover.StartRenewals{}, func() { w.startRenewals(ctx) }},
		handoverStep{workerhandover.StartPolicy{}, func() { w.startPolicyRefresh(ctx) }},
		handoverStep{workerhandover.StartEnvironment{}, func() { w.env.startRefresh(ctx) }},
		handoverStep{workerhandover.StartReclaim{}, func() { w.startReclaim(ctx) }},
		handoverStep{workerhandover.StartHost{}, func() {
			w.startHost(ctx)
			w.startHooks(ctx)
		}},
		handoverStep{workerhandover.ResumeObservers{}, w.resumeAckObservers},
	)
}

func (w *loop) settleLostMarks(ctx context.Context) bool {
	stopped := map[credentialKey]struct{}{}
	for range 3 {
		for w.stopMarked(ctx, stopped) {
		}
		w.stopRenewals()
		if w.marksClear() {
			return true
		}
		w.startRenewals(ctx)
	}
	return false
}

func (w *loop) confirm(ctx context.Context, next Successor) error {
	timer := time.NewTimer(w.o.ConfirmTimeout)
	defer timer.Stop()
	poll := time.NewTicker(w.o.ConfirmPoll)
	defer poll.Stop()
	for {
		held, err := w.o.Held(w.o.Home)
		if err != nil {
			return err
		}
		if held {
			return nil
		}
		if next.Exited() {
			return errors.New("the started worker exited before it took the lock")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
			return errors.New("the started worker did not take the lock in time")
		case <-poll.C:
		}
	}
}
