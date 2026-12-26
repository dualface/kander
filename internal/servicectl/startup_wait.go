package servicectl

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
)

const (
	DefaultReadyPollInterval       = time.Second
	DefaultProgressInterval        = 5 * time.Second
	DefaultLockFreeTimeout         = 15 * time.Second
	DefaultReadyUnreachableTimeout = 15 * time.Second
	DefaultLockHeldGrace           = 15 * time.Second
)

type LockHeldOutcome int

const (
	LockHeldExpired LockHeldOutcome = iota
	LockHeldReady
	LockHeldProgress
	LockHeldReleased
)

type LockHeldGraceOptions struct {
	Dir          string
	Grace        time.Duration
	PollInterval time.Duration
	Now          func() time.Time
	ProbeReady   func(context.Context) bool
}

type LockHeldResult struct {
	Outcome  LockHeldOutcome
	Progress StartupProgress
}

func WaitHeldLockGrace(ctx context.Context, o LockHeldGraceOptions) (LockHeldResult, error) {
	waitCtx, cancel := CancelOnlyContext(ctx)
	defer cancel()
	if err := waitCtx.Err(); err != nil {
		return LockHeldResult{}, err
	}
	grace := o.Grace
	if grace <= 0 {
		grace = DefaultLockHeldGrace
	}
	poll := o.PollInterval
	if poll <= 0 {
		poll = DefaultReadyPollInterval
	}
	nowFn := o.Now
	if nowFn == nil {
		nowFn = time.Now
	}

	started := nowFn()
	deadline := started.Add(grace)
	graceCtx, graceCancel := context.WithDeadline(waitCtx, deadline)
	defer graceCancel()

	checkLocal := func() (LockHeldResult, bool, error) {
		if prog, found, readErr := ReadStartupProgress(o.Dir); readErr == nil && found && !prog.IsFinal() {
			return LockHeldResult{Outcome: LockHeldProgress, Progress: prog}, true, nil
		}
		held, lockErr := DataLockHeld(o.Dir)
		if lockErr != nil {
			return LockHeldResult{}, true, lockErr
		}
		if !held {
			return LockHeldResult{Outcome: LockHeldReleased}, true, nil
		}
		return LockHeldResult{}, false, nil
	}

	check := func(probeDeadline time.Time) (LockHeldResult, bool, error) {
		if prog, found, readErr := ReadStartupProgress(o.Dir); readErr == nil && found && !prog.IsFinal() {
			return LockHeldResult{Outcome: LockHeldProgress, Progress: prog}, true, nil
		}
		if o.ProbeReady != nil {
			if probeDeadline.After(deadline) {
				probeDeadline = deadline
			}
			probeCtx, probeCancel := context.WithDeadline(graceCtx, probeDeadline)
			ready := o.ProbeReady(probeCtx)
			probeCancel()
			if ready {
				return LockHeldResult{Outcome: LockHeldReady}, true, nil
			}
			if err := waitCtx.Err(); err != nil {
				return LockHeldResult{}, true, err
			}
		}
		if res, done, err := checkLocal(); done || err != nil {
			return res, true, err
		}
		if graceCtx.Err() != nil {
			return LockHeldResult{Outcome: LockHeldExpired}, true, nil
		}
		return LockHeldResult{}, false, nil
	}

	next := started.Add(poll)
	if res, done, err := check(next); done || err != nil {
		return res, err
	}
	for {
		now := nowFn()
		if !now.Before(deadline) {
			if res, done, err := checkLocal(); done || err != nil {
				return res, err
			}
			return LockHeldResult{Outcome: LockHeldExpired}, nil
		}
		if now.Before(next) {
			target := next
			if target.After(deadline) {
				target = deadline
			}
			timer := time.NewTimer(target.Sub(now))
			select {
			case <-waitCtx.Done():
				timer.Stop()
				return LockHeldResult{}, waitCtx.Err()
			case <-timer.C:
			}
			now = nowFn()
			if !now.Before(deadline) {
				if res, done, err := checkLocal(); done || err != nil {
					return res, err
				}
				return LockHeldResult{Outcome: LockHeldExpired}, nil
			}
			next = next.Add(poll)
		}
		for !next.After(now) {
			next = next.Add(poll)
		}
		if res, done, err := check(next); done || err != nil {
			return res, err
		}
	}
}

type cancelParentKey struct{}

func WithCancelParent(ctx, parent context.Context) context.Context {
	if parent == nil {
		return ctx
	}
	return context.WithValue(ctx, cancelParentKey{}, parent)
}

func cancelSources(ctx context.Context) []context.Context {
	var out []context.Context
	for cur := ctx; cur != nil; {
		out = append(out, cur)
		next, ok := cur.Value(cancelParentKey{}).(context.Context)
		if !ok || next == nil || next == cur {
			break
		}
		cur = next
	}
	return out
}

func CancelErr(ctx context.Context) error {
	for _, src := range cancelSources(ctx) {
		if errors.Is(src.Err(), context.Canceled) {
			return context.Canceled
		}
	}
	return nil
}

func CancelOnlyContext(parent context.Context) (context.Context, context.CancelFunc) {
	fresh, cancel := context.WithCancel(context.Background())
	if parent == nil {
		return fresh, cancel
	}
	sources := cancelSources(parent)
	for _, src := range sources {
		if errors.Is(src.Err(), context.Canceled) {
			cancel()
			return fresh, cancel
		}
	}
	stops := make([]func() bool, 0, len(sources))
	for _, src := range sources {
		s := src
		stops = append(stops, context.AfterFunc(s, func() {
			if errors.Is(s.Err(), context.Canceled) {
				cancel()
			}
		}))
	}
	return fresh, func() {
		for _, stop := range stops {
			stop()
		}
		cancel()
	}
}

func FreshTimeoutContext(parent context.Context, timeout time.Duration) (context.Context, context.CancelFunc) {
	base, baseCancel := CancelOnlyContext(parent)
	fresh, cancel := context.WithTimeout(base, timeout)
	return WithCancelParent(fresh, base), func() {
		cancel()
		baseCancel()
	}
}

type startupWaitOptions struct {
	dir             string
	target          string
	logPath         string
	refTime         time.Time
	initialProgress *StartupProgress
	child           *os.Process
	childExited     <-chan struct{}
}

func (c Controller) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

func (c Controller) readyPollInterval() time.Duration {
	if c.ReadyPollInterval > 0 {
		return c.ReadyPollInterval
	}
	return DefaultReadyPollInterval
}

func (c Controller) progressInterval() time.Duration {
	if c.ProgressInterval > 0 {
		return c.ProgressInterval
	}
	return DefaultProgressInterval
}

func (c Controller) lockFreeTimeout() time.Duration {
	if c.LockFreeTimeout > 0 {
		return c.LockFreeTimeout
	}
	return DefaultLockFreeTimeout
}

func (c Controller) readyUnreachableTimeout() time.Duration {
	if c.ReadyUnreachableTimeout > 0 {
		return c.ReadyUnreachableTimeout
	}
	return DefaultReadyUnreachableTimeout
}

func (c Controller) lockHeldGrace() time.Duration {
	if c.LockHeldGrace > 0 {
		return c.LockHeldGrace
	}
	return DefaultLockHeldGrace
}

func (c Controller) handleHeldLock(ctx context.Context, dir, target, logPath string) (api.ServerInfo, bool, error) {
	var readyInfo api.ServerInfo
	res, err := WaitHeldLockGrace(ctx, LockHeldGraceOptions{
		Dir:          dir,
		Grace:        c.lockHeldGrace(),
		PollInterval: c.readyPollInterval(),
		Now:          c.now,
		ProbeReady: func(probeCtx context.Context) bool {
			info, ok := c.probeReady(probeCtx, target)
			if ok {
				readyInfo = info
			}
			return ok
		},
	})
	if err != nil {
		return api.ServerInfo{}, true, err
	}
	switch res.Outcome {
	case LockHeldReady:
		return readyInfo, true, nil
	case LockHeldProgress:
		refTime, _ := res.Progress.StartedTime()
		info, err := c.waitForStartup(ctx, startupWaitOptions{
			dir:             dir,
			target:          target,
			logPath:         logPath,
			refTime:         refTime,
			initialProgress: &res.Progress,
		})
		return info, true, err
	case LockHeldReleased:
		return api.ServerInfo{}, false, nil
	default:
		return api.ServerInfo{}, true, errors.New(config.Text("remote.server_lock_held", filepath.Join(dir, DataLockName)))
	}
}

func (c Controller) probeReady(ctx context.Context, target string) (api.ServerInfo, bool) {
	if c.ReadyProbe != nil {
		return c.ReadyProbe(ctx, target)
	}
	if !healthy(ctx, target) {
		return api.ServerInfo{}, false
	}
	probe, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	info, err := Info(probe, target)
	if err != nil {
		return api.ServerInfo{}, false
	}
	return info, true
}

func (c Controller) WaitForStartup(ctx context.Context, dir, target, logPath string, refTime time.Time, initial *StartupProgress) (api.ServerInfo, error) {
	if logPath == "" {
		logPath = filepath.Join(dir, "server.log")
	}
	return c.waitForStartup(ctx, startupWaitOptions{
		dir:             dir,
		target:          target,
		logPath:         logPath,
		refTime:         refTime.UTC(),
		initialProgress: initial,
	})
}

func (c Controller) waitForStartup(ctx context.Context, o startupWaitOptions) (api.ServerInfo, error) {
	waitCtx, cancel := CancelOnlyContext(ctx)
	defer cancel()
	logPath := o.logPath
	if logPath == "" {
		logPath = filepath.Join(o.dir, "server.log")
	}
	child := o.child
	childExited := o.childExited
	refTime := o.refTime.UTC()

	reapChild := func() {
		if child == nil {
			return
		}
		_ = child.Kill()
		if childExited != nil {
			<-childExited
		}
		child = nil
		childExited = nil
	}

	finishReady := func(info api.ServerInfo) (api.ServerInfo, error) {
		if child != nil && info.PID != child.Pid {
			killErr := child.Kill()
			if childExited != nil {
				select {
				case <-childExited:
				case <-waitCtx.Done():
					return api.ServerInfo{}, errors.Join(waitCtx.Err(), killErr)
				}
			}
			child = nil
			childExited = nil
		}
		if c.Progress != nil {
			if prog, ok, err := ReadStartupProgress(o.dir); err == nil && ok {
				if st, valid := prog.StartedTime(); valid && !st.Before(refTime) {
					c.Progress(prog)
				}
			}
		}
		return info, nil
	}

	var lockFreeSince time.Time
	var readySince time.Time

	checkProgress := func(now time.Time) error {
		prog, ok, err := ReadStartupProgress(o.dir)
		if err != nil || !ok {
			return nil
		}
		st, valid := prog.StartedTime()
		if !valid || st.Before(refTime) {
			return nil
		}
		if c.Progress != nil {
			c.Progress(prog)
		}
		switch prog.Step {
		case StartupStepFailed:
			reapChild()
			return startFailedError(o.dir, logPath)
		case StartupStepReady:
			if readySince.IsZero() {
				readySince = now
			}
		default:
			readySince = time.Time{}
		}
		return nil
	}

	if info, ok := c.probeReady(waitCtx, o.target); ok {
		return finishReady(info)
	}
	if waitCtx.Err() != nil {
		reapChild()
		return api.ServerInfo{}, waitCtx.Err()
	}

	if o.initialProgress != nil {
		if c.Progress != nil {
			c.Progress(*o.initialProgress)
		}
		if o.initialProgress.Step == StartupStepFailed {
			reapChild()
			return api.ServerInfo{}, startFailedError(o.dir, logPath)
		}
		if o.initialProgress.Step == StartupStepReady {
			readySince = c.now()
		}
	}

	if held, lockErr := DataLockHeld(o.dir); lockErr == nil && !held {
		lockFreeSince = c.now()
	}

	readyTicker := time.NewTicker(c.readyPollInterval())
	defer readyTicker.Stop()
	progressTicker := time.NewTicker(c.progressInterval())
	defer progressTicker.Stop()

	for {
		select {
		case <-waitCtx.Done():
			reapChild()
			return api.ServerInfo{}, waitCtx.Err()

		case <-childExited:
			child = nil
			childExited = nil
			if info, ok := c.probeReady(waitCtx, o.target); ok {
				return finishReady(info)
			}
			held, lockErr := DataLockHeld(o.dir)
			if lockErr != nil || !held {
				return api.ServerInfo{}, startFailedError(o.dir, logPath)
			}
			lockFreeSince = time.Time{}
			now := c.now()
			if prog, ok, err := ReadStartupProgress(o.dir); err == nil && ok {
				if st, valid := prog.StartedTime(); valid {
					refTime = st.UTC()
					if c.Progress != nil {
						c.Progress(prog)
					}
					switch prog.Step {
					case StartupStepFailed:
						return api.ServerInfo{}, startFailedError(o.dir, logPath)
					case StartupStepReady:
						if readySince.IsZero() {
							readySince = now
						}
					default:
						readySince = time.Time{}
					}
				}
			}

		case <-progressTicker.C:
			now := c.now()
			if err := checkProgress(now); err != nil {
				return api.ServerInfo{}, err
			}
			if !readySince.IsZero() && now.Sub(readySince) >= c.readyUnreachableTimeout() {
				if info, ok := c.probeReady(waitCtx, o.target); ok {
					return finishReady(info)
				}
				reapChild()
				return api.ServerInfo{}, errors.New(config.Text("server.ready_unreachable", o.target, logPath))
			}

		case <-readyTicker.C:
			if info, ok := c.probeReady(waitCtx, o.target); ok {
				return finishReady(info)
			}
			now := c.now()
			if !readySince.IsZero() && now.Sub(readySince) >= c.readyUnreachableTimeout() {
				reapChild()
				return api.ServerInfo{}, errors.New(config.Text("server.ready_unreachable", o.target, logPath))
			}
			held, lockErr := DataLockHeld(o.dir)
			if lockErr == nil && held {
				lockFreeSince = time.Time{}
			} else {
				if lockFreeSince.IsZero() {
					lockFreeSince = now
				} else if now.Sub(lockFreeSince) >= c.lockFreeTimeout() {
					reapChild()
					if info, ok := c.probeReady(waitCtx, o.target); ok {
						return finishReady(info)
					}
					return api.ServerInfo{}, startFailedError(o.dir, logPath)
				}
			}
		}
	}
}

func startFailedError(dir, logPath string) error {
	tail, readErr := fs.ReadRegularFile(dir, logPath)
	if readErr != nil {
		return fmt.Errorf("%s: %w", config.Text("server.start_failed", logPath, ""), readErr)
	}
	lines := strings.Split(strings.TrimSuffix(string(tail), "\n"), "\n")
	return errors.New(config.Text("server.start_failed", logPath, strings.Join(lines[max(0, len(lines)-20):], "\n")))
}
