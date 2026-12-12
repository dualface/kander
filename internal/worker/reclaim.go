package worker

import (
	"context"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/statemachine/workerschedule"
)

// The reclaim loop removes the task worktrees of terminal cards of the projects
// registered in host.json, with the protections of `kander gc` and without its
// retention period. It runs beside the renewal and work loops and never extends
// the life of a worker: it neither counts as a live claim nor delays the exit.

const (
	// defaultReclaimInterval is the time between the starts of two rounds.
	defaultReclaimInterval = 10 * time.Minute
	// reclaimRoundBudget bounds one round; a card starts only while its full
	// budget still fits, and the cards left over start the next round.
	reclaimRoundBudget = 2 * time.Minute
	// reclaimOpenTimeout bounds the read-only opens of the registered projects.
	reclaimOpenTimeout = 15 * time.Second
	// reclaimWarnInterval is the least time between two warnings of one card
	// and reason.
	reclaimWarnInterval = 10 * time.Minute
)

// reclaimTarget is one card with a worktree record in one registered project.
type reclaimTarget struct {
	key     string
	task    string
	session *remote.Session
	cfg     *config.Config
}

// startReclaim starts the reclaim loop when the worker reclaims worktrees. It
// does nothing while the loop runs.
func (w *loop) startReclaim(ctx context.Context) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if !scheduleAllows(workerschedule.StartLoop{Enabled: w.o.ReclaimWorktrees, Running: w.reclaiming != nil}) {
		return
	}
	ctx, cancel := context.WithCancel(ctx)
	r := &renewals{cancel: cancel, done: make(chan struct{})}
	w.reclaiming = r
	after := w.o.After
	if after == nil {
		after = time.After
	}
	go func() {
		defer close(r.done)
		for ctx.Err() == nil {
			started := w.o.Now()
			w.reclaimRound(ctx)
			select {
			case <-ctx.Done():
			case <-after(w.o.ReclaimInterval - w.o.Now().Sub(started)):
			}
		}
	}()
}

// stopReclaim cancels the reclaim loop and waits until it has exited, which
// releases every worktree lock it holds.
func (w *loop) stopReclaim() {
	w.mu.Lock()
	r := w.reclaiming
	w.reclaiming = nil
	w.mu.Unlock()
	if r == nil {
		return
	}
	r.cancel()
	<-r.done
}

// reclaimRound serves every card with a worktree record once, within the
// budget of the round. Only the reclaim loop calls it.
func (w *loop) reclaimRound(ctx context.Context) {
	log := w.o.Logger.With("component", "reclaim")
	started := w.o.Now()
	w.forgetReclaimWarnings(started)
	targets := w.reclaimTargets(ctx, log)
	// The round resumes after the last card of the previous one, so a budget
	// that runs out never starves the cards at the end of the order.
	next := slices.IndexFunc(targets, func(t reclaimTarget) bool { return t.key > w.reclaimCursor })
	if next > 0 {
		targets = append(targets[next:], targets[:next]...)
	}
	for _, target := range targets {
		// The round never cancels a card: a removal cut short can leave a
		// directory that no later run takes for clean.
		if !admitReclaimCard(ctx.Err() != nil, w.o.Now().Sub(started)) {
			return
		}
		w.reclaimCard(ctx, log, target)
		w.reclaimCursor = target.key
	}
}

// reclaimProject is the outcome of opening one registered project.
type reclaimProject struct {
	key     string
	reg     remote.ProjectRegistration
	session *remote.Session
	cfg     *config.Config
	tasks   []string
	err     error
}

// reclaimTargets opens every registered project read-only and lists its cards
// with a worktree record, in a stable order. The projects open at once and share
// one timeout, so one that hangs costs the others nothing, and a canceled round
// leaves at once: an open holds no lock, and parts of it ignore the context.
func (w *loop) reclaimTargets(ctx context.Context, log *slog.Logger) []reclaimTarget {
	record, err := remote.ReadHostRecord(w.o.Home)
	if err != nil {
		w.warnReclaim(log, "host", "host.json could not be read", "error", err)
		return nil
	}
	open, timeout := w.o.openProject, w.o.reclaimOpenTimeout
	if open == nil {
		open = remote.OpenRegistered
	}
	if timeout <= 0 {
		timeout = reclaimOpenTimeout
	}
	openCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	results := make(chan reclaimProject, len(record.Projects))
	pending := map[string]remote.ProjectRegistration{}
	for _, reg := range record.Projects {
		key := reg.ServerURL + "\x00" + reg.Project
		// An open that never returned is not started a second time; a project
		// registered again under another directory is another open.
		opening := key + "\x00" + reg.Root
		if _, busy := w.reclaimOpening.LoadOrStore(opening, true); busy {
			w.warnReclaim(log, key, "registered project is still being opened", "project", reg.Project)
			continue
		}
		pending[key] = reg
		go func() {
			defer w.reclaimOpening.Delete(opening)
			p := reclaimProject{key: key, reg: reg}
			p.session, p.cfg, p.err = open(openCtx, w.o.Home, reg)
			if p.err == nil {
				p.tasks, p.err = p.session.WorktreeTasks()
			}
			results <- p
		}()
	}
	var targets []reclaimTarget
	add := func(p reclaimProject) {
		delete(pending, p.key)
		if p.err != nil {
			if ctx.Err() == nil {
				w.warnReclaim(log, p.key, "registered project could not be read for task worktrees", "project", p.reg.Project, "error", p.err.Error())
			}
			return
		}
		for _, task := range p.tasks {
			targets = append(targets, reclaimTarget{key: p.key + "\x00" + task, task: task, session: p.session, cfg: p.cfg})
		}
	}
	for len(pending) > 0 && openCtx.Err() == nil {
		select {
		case p := <-results:
			add(p)
		case <-openCtx.Done():
		}
	}
	if ctx.Err() != nil {
		return nil
	}
	for key, reg := range pending {
		w.warnReclaim(log, key, "registered project did not open in time", "project", reg.Project)
	}
	slices.SortFunc(targets, func(a, b reclaimTarget) int { return strings.Compare(a.key, b.key) })
	return targets
}

// reclaimCard removes the worktrees of one card in a terminal state.
func (w *loop) reclaimCard(ctx context.Context, log *slog.Logger, target reclaimTarget) {
	ctx, cancel := context.WithTimeout(ctx, remote.TaskWorktreeTimeout)
	defer cancel()
	log = log.With("task", target.task)
	card, err := target.session.Project.Show(ctx, target.task)
	if err != nil {
		w.warnReclaim(log, target.key+"\x00show", "card could not be read", "error", err.Error())
		return
	}
	if !scheduleAllows(workerschedule.Reclaim{Terminal: remote.TerminalState(card.State), Cancelled: ctx.Err() != nil}) {
		return
	}
	reclaim := w.o.reclaimTask
	if reclaim == nil {
		reclaim = (*remote.Session).ReclaimTaskWorktrees
	}
	report := reclaim(target.session, ctx, target.task, remote.TaskWorktreeOptions{Mainline: config.MainlineBranch(target.cfg)})
	for _, removed := range report.Removed {
		log.Info("task worktree removed", "worktree", removed.ID, "path", removed.Path)
	}
	for _, kept := range report.Kept {
		// A running executor is the normal wait; one whose stop cannot be
		// confirmed may keep the worktree for good, so it warns.
		if scheduleAllows(workerschedule.QuietWait{Executor: kept.Wait == remote.WorktreeWaitExecutor, Unconfirmed: kept.Wait == remote.WorktreeWaitUnconfirmed}) {
			log.Debug("task worktree kept", "entry", kept.ID, "reason", kept.Reason)
			continue
		}
		w.warnReclaim(log, target.key+"\x00"+kept.Reason, "task worktree kept", "entry", kept.ID, "reason", kept.Reason)
	}
	for _, failure := range report.Errors {
		w.warnReclaim(log, target.key+"\x00"+failure, "task worktree reclaim failed", "error", failure)
	}
}

// warnReclaim logs a warning at most once in reclaimWarnInterval per key.
func (w *loop) warnReclaim(log *slog.Logger, key, message string, args ...any) {
	now := w.o.Now()
	if last, warned := w.reclaimWarned[key]; warned && now.Sub(last) < reclaimWarnInterval {
		return
	}
	w.reclaimWarned[key] = now
	log.Warn(message, args...)
}

// forgetReclaimWarnings drops the warnings old enough to be repeated.
func (w *loop) forgetReclaimWarnings(now time.Time) {
	for key, at := range w.reclaimWarned {
		if now.Sub(at) >= reclaimWarnInterval {
			delete(w.reclaimWarned, key)
		}
	}
}
