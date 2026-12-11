package worker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
)

// reclaimFixture is the harness server with one registered checkout of its
// project "demo", as host.json records it.
type reclaimFixture struct {
	*harness
	project *client.Project
	session *remote.Session
	repo    string
}

func newReclaimFixture(t *testing.T) *reclaimFixture {
	t.Helper()
	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))
	if _, err := config.Save(config.DefaultConfig()); err != nil {
		t.Fatal(err)
	}
	f := &reclaimFixture{harness: newHarness(t), repo: t.TempDir()}
	f.project = f.harness.project("host-a")
	var err error
	if f.repo, err = filepath.EvalSymlinks(f.repo); err != nil {
		t.Fatal(err)
	}
	f.git("init", "-q")
	f.git("commit", "-q", "--allow-empty", "-m", "Base")
	f.write(filepath.Join(f.repo, config.OverlayFilename), `{"server":{"url":"`+f.http.URL+`"},"project":{"name":"demo"}}`)
	f.write(filepath.Join(f.repo, ".git", "info", "exclude"), config.OverlayFilename+"\n/worktrees/\n")
	if _, err := remote.ClientID(f.home); err != nil {
		t.Fatal(err)
	}
	reg := remote.ProjectRegistration{ServerURL: f.http.URL, Project: "demo", Root: f.repo, RegisteredAt: time.Now()}
	if err := remote.UpdateHostRecord(f.home, func(r *remote.HostRecord) error {
		r.Projects = append(r.Projects, reg)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if f.session, _, err = remote.OpenRegistered(t.Context(), f.home, reg); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *reclaimFixture) git(args ...string) string {
	f.t.Helper()
	out, err := exec.Command("git", append([]string{"-C", f.repo, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "-c", "commit.gpgsign=false"}, args...)...).CombinedOutput()
	if err != nil {
		f.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (f *reclaimFixture) write(path, text string) {
	f.t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		f.t.Fatal(err)
	}
}

// card creates a card, trashing it when terminal, with the worktree of its
// first generation and its intent.
func (f *reclaimFixture) card(slug string, terminal bool) (string, string) {
	f.t.Helper()
	ctx := f.t.Context()
	task, err := f.project.NewTask(ctx, "", api.NewTask{Type: "chore", Slug: slug, Title: slug, Language: "en"})
	if err != nil {
		f.t.Fatal(err)
	}
	if terminal {
		if _, err := f.project.Move(ctx, "", task.TaskID, api.Move{State: "trash", Result: "trashed", Reason: "fixture", Decision: "fixture"}, nil); err != nil {
			f.t.Fatal(err)
		}
	}
	path := filepath.Join(f.repo, "worktrees", task.TaskID, "g1")
	branch := api.ExecutionBranch(f.session.Info.ID, task.TaskID, 1)
	f.git("worktree", "add", "-q", "-b", branch, path, "HEAD")
	root, err := f.session.LocalDataRoot()
	if err != nil {
		f.t.Fatal(err)
	}
	record, err := json.Marshal(remote.ExecutionWorktree{Path: path, Branch: branch, Base: f.git("rev-parse", "HEAD"), ExecutionID: "x-" + slug, Generation: 1, Phase: "ready"})
	if err != nil {
		f.t.Fatal(err)
	}
	f.write(filepath.Join(root, "worktree-intents", task.TaskID, "g1.json"), string(record))
	return task.TaskID, path
}

// reclaimClock holds back the rounds of the reclaim loop until the test asks
// for the next one; every other wait of the worker runs on real time.
type reclaimClock struct {
	next  chan time.Time
	waits chan time.Duration
}

func newReclaimClock(o *Options) *reclaimClock {
	c := &reclaimClock{next: make(chan time.Time), waits: make(chan time.Duration, 16)}
	o.ReclaimWorktrees = true
	o.ReclaimInterval = 10*time.Minute + time.Nanosecond
	o.After = func(d time.Duration) <-chan time.Time {
		if d != 10*time.Minute+time.Nanosecond {
			return time.After(d)
		}
		c.waits <- d
		return c.next
	}
	return c
}

// round waits for the end of the running round.
func (c *reclaimClock) round(t *testing.T) {
	t.Helper()
	select {
	case <-c.waits:
	case <-time.After(waitCap):
		t.Fatal("the reclaim round did not end")
	}
}

func (c *reclaimClock) run(t *testing.T) {
	t.Helper()
	c.next <- time.Now()
	c.round(t)
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// A managed and an unmanaged worker remove the worktrees of terminal cards in
// their first round, after the environment is resolved, and again in every
// later round.
func TestReclaimLoopRemovesWorktreesOfTerminalCards(t *testing.T) {
	for _, managed := range []bool{false, true} {
		t.Run(map[bool]string{false: "unmanaged", true: "managed"}[managed], func(t *testing.T) {
			f := newReclaimFixture(t)
			_, done := f.card("first-card", true)
			_, working := f.card("open-card", false)
			o := f.workerOptions()
			o.Managed = managed
			clock := newReclaimClock(&o)
			var resolved sync.Once
			ready := make(chan struct{})
			o.ResolveEnvironment = func(context.Context, []string) (Resolution, error) {
				resolved.Do(func() { close(ready) })
				return Resolution{Env: os.Environ(), Source: "fixture"}, nil
			}
			o.reclaimTask = func(s *remote.Session, ctx context.Context, task string, opts remote.TaskWorktreeOptions) remote.TaskWorktreeReport {
				select {
				case <-ready:
				default:
					t.Error("the round ran before the environment was resolved")
				}
				if opts.Checkout != "" || opts.Probe != nil || opts.Mainline != config.MainlineBranch(config.DefaultConfig()) {
					t.Errorf("options: %+v", opts)
				}
				if _, deadline := ctx.Deadline(); !deadline {
					t.Error("one card has no budget")
				}
				return s.ReclaimTaskWorktrees(ctx, task, opts)
			}
			stop := serveWorker(t, o)
			defer stop()
			clock.round(t)
			if exists(done) || !exists(working) {
				t.Fatalf("first round: done %v working %v", exists(done), exists(working))
			}
			_, later := f.card("later-card", true)
			clock.run(t)
			if exists(later) || !exists(working) {
				t.Fatalf("second round: later %v working %v", exists(later), exists(working))
			}
		})
	}
}

// A worker that does not reclaim worktrees starts no loop.
func TestWorkerReclaimsOnlyWhenAsked(t *testing.T) {
	f := newReclaimFixture(t)
	_, path := f.card("kept-card", true)
	o := f.workerOptions()
	o.reclaimTask = func(*remote.Session, context.Context, string, remote.TaskWorktreeOptions) remote.TaskWorktreeReport {
		t.Error("reclaim ran")
		return remote.TaskWorktreeReport{}
	}
	o.Now, o.IdleExit = time.Now, 30*time.Millisecond
	o.Tick = 10 * time.Millisecond
	if err := Serve(t.Context(), o); err != nil || !exists(path) {
		t.Fatalf("Serve: %v %v", err, exists(path))
	}
}

// A round that blocks delays neither the renewals nor the idle exit, and the
// stop of the worker cancels it.
func TestReclaimLoopDoesNotHoldTheWorker(t *testing.T) {
	f := newReclaimFixture(t)
	f.card("blocked-card", true)
	o := f.workerOptions()
	newReclaimClock(&o)
	entered, left := make(chan struct{}), make(chan struct{})
	o.reclaimTask = func(_ *remote.Session, ctx context.Context, _ string, _ remote.TaskWorktreeOptions) remote.TaskWorktreeReport {
		close(entered)
		<-ctx.Done()
		close(left)
		return remote.TaskWorktreeReport{}
	}
	o.Now, o.IdleExit = time.Now, 200*time.Millisecond
	o.Tick = 10 * time.Millisecond
	done := make(chan error, 1)
	go func() { done <- Serve(t.Context(), o) }()
	for _, wait := range []<-chan struct{}{entered, left} {
		select {
		case <-wait:
		case <-time.After(waitCap):
			t.Fatal("the round did not start and stop with an idle worker")
		}
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(waitCap):
		t.Fatal("Serve did not return")
	}
}

type recordedLog struct {
	mu    sync.Mutex
	lines []string
}

func (r *recordedLog) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.lines = append(r.lines, string(p))
	return len(p), nil
}

// take returns the recorded lines and forgets them.
func (r *recordedLog) take() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	lines := r.lines
	r.lines = nil
	return lines
}

// matching counts the lines that hold every part.
func matching(lines []string, parts ...string) int {
	count := 0
	for _, line := range lines {
		if !slices.ContainsFunc(parts, func(p string) bool { return !strings.Contains(line, p) }) {
			count++
		}
	}
	return count
}

// Every removal is logged; a kept entry warns once per card and reason in ten
// minutes, and one that waits for the executor is only a debug line.
func TestReclaimLoopLogs(t *testing.T) {
	f := newReclaimFixture(t)
	task, _ := f.card("logged-card", true)
	o := f.workerOptions()
	log := &recordedLog{}
	o.Logger = slog.New(slog.NewTextHandler(log, &slog.HandlerOptions{Level: slog.LevelDebug}))
	o.ReclaimWorktrees = true
	o.reclaimTask = func(*remote.Session, context.Context, string, remote.TaskWorktreeOptions) remote.TaskWorktreeReport {
		return remote.TaskWorktreeReport{
			Removed: []remote.ReclaimedWorktree{{ID: task + "/g1", Path: "/gone"}},
			Kept: []remote.GCEntry{{ID: task + "/g2", Reason: "uncommitted"}, {ID: task + "/g3", Reason: "running", Wait: remote.WorktreeWaitExecutor},
				{ID: task + "/g4", Reason: "unconfirmed", Wait: remote.WorktreeWaitUnconfirmed}},
			Errors: []string{"boom"},
		}
	}
	w := newLoop(o)
	round := func() []string {
		w.reclaimRound(t.Context())
		return log.take()
	}
	check := func(lines []string, warnings int) {
		t.Helper()
		if matching(lines, "level=INFO", "task="+task, "worktree="+task+"/g1", "path=/gone") != 1 ||
			matching(lines, "level=DEBUG", "reason=running") != 1 ||
			matching(lines, "level=WARN", "reason=uncommitted") != warnings ||
			matching(lines, "level=WARN", "reason=unconfirmed") != warnings ||
			matching(lines, "level=WARN", "error=boom") != warnings {
			t.Fatalf("lines (want %d warnings):\n%s", warnings, strings.Join(lines, ""))
		}
	}
	check(round(), 1)
	f.advance(reclaimWarnInterval - time.Second)
	check(round(), 0)
	f.advance(time.Second)
	check(round(), 1)
}

// A project that cannot be opened is a warning and does not stop the round, and
// the cards a spent round left start the next one.
func TestReclaimRoundSkipsBrokenProjectsAndResumesAfterItsBudget(t *testing.T) {
	f := newReclaimFixture(t)
	first, _ := f.card("a-card", true)
	second, _ := f.card("b-card", true)
	if err := remote.UpdateHostRecord(f.home, func(r *remote.HostRecord) error {
		r.Projects = append(r.Projects, remote.ProjectRegistration{ServerURL: f.http.URL, Project: "gone", Root: filepath.Join(f.repo, "gone"), RegisteredAt: time.Now()})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	o := f.workerOptions()
	log := &recordedLog{}
	o.Logger = slog.New(slog.NewTextHandler(log, nil))
	var served []string
	spend := time.Duration(0)
	o.reclaimTask = func(_ *remote.Session, _ context.Context, task string, _ remote.TaskWorktreeOptions) remote.TaskWorktreeReport {
		served = append(served, task)
		f.advance(spend)
		return remote.TaskWorktreeReport{}
	}
	w := newLoop(o)
	// Less than the full budget of one card is left after the first one.
	spend = reclaimRoundBudget - remote.TaskWorktreeTimeout + time.Second
	for range 3 {
		w.reclaimRound(t.Context())
	}
	if want := []string{first, second, first}; !slices.Equal(served, want) {
		t.Fatalf("served %v, want %v", served, want)
	}
	if lines := log.take(); matching(lines, "level=WARN", "project=gone") != 1 {
		t.Fatalf("lines:\n%s", strings.Join(lines, ""))
	}
}

// addHanging registers n projects and returns an open that never returns for
// them, until the test ends, and serves every other registration.
func (f *reclaimFixture) addHanging(n int) (func(context.Context, string, remote.ProjectRegistration) (*remote.Session, *config.Config, error), *atomic.Int32) {
	f.t.Helper()
	if err := remote.UpdateHostRecord(f.home, func(r *remote.HostRecord) error {
		for i := range n {
			r.Projects = append(r.Projects, remote.ProjectRegistration{ServerURL: f.http.URL, Project: fmt.Sprintf("hung-%d", i), Root: f.repo, RegisteredAt: time.Now()})
		}
		return nil
	}); err != nil {
		f.t.Fatal(err)
	}
	release := make(chan struct{})
	f.t.Cleanup(func() { close(release) })
	opens := &atomic.Int32{}
	return func(ctx context.Context, home string, reg remote.ProjectRegistration) (*remote.Session, *config.Config, error) {
		if strings.HasPrefix(reg.Project, "hung-") {
			opens.Add(1)
			<-release
			return nil, nil, errors.New("released")
		}
		return remote.OpenRegistered(ctx, home, reg)
	}, opens
}

// Projects that never open cost the others nothing, and are not opened again
// while the first open is still running.
func TestReclaimRoundServesOtherProjectsWhileOpensHang(t *testing.T) {
	f := newReclaimFixture(t)
	_, path := f.card("served-card", true)
	o := f.workerOptions()
	log := &recordedLog{}
	o.Logger = slog.New(slog.NewTextHandler(log, nil))
	var opens *atomic.Int32
	o.openProject, opens = f.addHanging(9)
	o.reclaimOpenTimeout = 2 * time.Second
	w := newLoop(o)
	w.reclaimRound(t.Context())
	if exists(path) {
		t.Fatal("the card of the healthy project was not served")
	}
	w.reclaimRound(t.Context())
	if got := opens.Load(); got != 9 {
		t.Fatalf("%d opens of hung projects", got)
	}
	if lines := log.take(); matching(lines, "level=WARN", "project=hung-0") != 1 {
		t.Fatalf("lines:\n%s", strings.Join(lines, ""))
	}
}

// A project registered again under another directory is opened although the
// open of the old directory never returned.
func TestReclaimRoundOpensAReplacedRegistration(t *testing.T) {
	f := newReclaimFixture(t)
	_, path := f.card("moved-card", true)
	o := f.workerOptions()
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	o.openProject = func(ctx context.Context, home string, reg remote.ProjectRegistration) (*remote.Session, *config.Config, error) {
		if reg.Root != f.repo {
			<-release
			return nil, nil, errors.New("released")
		}
		return remote.OpenRegistered(ctx, home, reg)
	}
	o.reclaimOpenTimeout = 2 * time.Second
	register := func(root string) {
		if err := remote.UpdateHostRecord(f.home, func(r *remote.HostRecord) error {
			r.Projects[0].Root = root
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	w := newLoop(o)
	register(filepath.Join(f.repo, "old"))
	w.reclaimRound(t.Context())
	register(f.repo)
	w.reclaimRound(t.Context())
	if exists(path) {
		t.Fatal("the replaced registration was not served")
	}
}

// A stop does not wait for an open that ignores its context.
func TestReclaimStopDoesNotWaitForAHungOpen(t *testing.T) {
	f := newReclaimFixture(t)
	o := f.workerOptions()
	var opens *atomic.Int32
	o.openProject, opens = f.addHanging(1)
	o.ReclaimWorktrees, o.reclaimOpenTimeout = true, time.Hour
	w := newLoop(o)
	w.startReclaim(t.Context())
	waitFor(t, "the open", func() bool { return opens.Load() == 1 })
	stopped := make(chan struct{})
	go func() {
		w.stopReclaim()
		close(stopped)
	}()
	select {
	case <-stopped:
	case <-time.After(waitCap):
		t.Fatal("the stop waited for the open")
	}
}

// A handover stops the running round before the lock is released, a failed one
// starts the loop again, and a blocked round delays no renewal.
func TestReclaimLoopStopsForAHandoverAndComesBack(t *testing.T) {
	f := newReclaimFixture(t)
	f.card("handed-card", true)
	r := newRigOn(t, f.harness)
	r.claimed("renewed-card")
	var running atomic.Bool
	var entered atomic.Int32
	o := r.options()
	o.ReclaimWorktrees = true
	o.reclaimTask = func(_ *remote.Session, ctx context.Context, _ string, _ remote.TaskWorktreeOptions) remote.TaskWorktreeReport {
		running.Store(true)
		defer running.Store(false)
		entered.Add(1)
		<-ctx.Done()
		return remote.TaskWorktreeReport{}
	}
	var runningAtSpawn atomic.Bool
	o.Spawn = func(string, string) (Successor, error) {
		runningAtSpawn.Store(running.Load())
		r.spawns.Add(1)
		return nil, errors.New("exec format error")
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- Serve(ctx, o) }()
	waitFor(t, "the first round", func() bool { return entered.Load() == 1 })
	r.expectRenewal()
	r.writeExecutable("v2")
	waitFor(t, "the start attempt", func() bool { return r.spawns.Load() == 1 })
	waitFor(t, "the loop after the failed handover", func() bool { return entered.Load() == 2 })
	if runningAtSpawn.Load() {
		t.Fatal("the round ran while the successor was started")
	}
	finish(t, done, cancel)
	if running.Load() {
		t.Fatal("the round survived the worker")
	}
}
