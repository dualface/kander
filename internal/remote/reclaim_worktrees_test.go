package remote

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/servicectl"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/version"
	"github.com/spf13/cobra"
)

func stoppedProbe(status string) ExecutorProbe {
	return func(_ context.Context, executions []RetainedExecution) []string {
		out := make([]string, len(executions))
		for i := range out {
			out[i] = status
		}
		return out
	}
}

// reclaim runs the reclaim of the fixture card with a stopped-executor probe,
// as a command run outside every worktree does.
func (f *gcFixture) reclaim(change ...func(*TaskWorktreeOptions)) TaskWorktreeReport {
	f.t.Helper()
	opts := TaskWorktreeOptions{Probe: stoppedProbe("stopped"), Mainline: "v2", Checkout: f.checkout}
	for _, c := range change {
		c(&opts)
	}
	return f.s.ReclaimTaskWorktrees(f.t.Context(), gcTask, opts)
}

func (f *gcFixture) requireRemoved(report TaskWorktreeReport, w ExecutionWorktree) {
	f.t.Helper()
	testassert.False(f.t, len(report.Kept) != 0 || len(report.Errors) != 0, "report: %+v", report)
	testassert.True(f.t, os.IsNotExist(testassert.ErrOf(os.Stat(w.Path))), "the worktree stayed")
	testassert.False(f.t, f.branchExists(w.Branch) || f.registered(w.Path), "the branch or the registration stayed")
	intent := filepath.Join(f.root, "worktree-intents", gcTask)
	if _, err := os.Stat(filepath.Join(intent, "g1.json")); w.Generation == 1 && !os.IsNotExist(err) {
		f.t.Fatalf("the intent stayed: %v", err)
	}
}

func TestReclaimRemovesEveryGenerationWithoutRetention(t *testing.T) {
	f := newGCFixture(t)
	card := f.card(gcTask, "done")
	// A card that finished this minute is within every retention period.
	card.finished = "2099-01-02 03:04"
	first, second := f.worktree(gcTask, 1), f.worktree(gcTask, 2)
	report := f.reclaim()
	f.requireRemoved(report, first)
	f.requireRemoved(report, second)
	want := []string{gcTask + "/g1", gcTask + "/g2"}
	var removed []string
	for _, r := range report.Removed {
		removed = append(removed, r.ID)
	}
	slices.Sort(removed)
	testassert.True(t, slices.Equal(removed, want), "removed: %+v", report.Removed)
	testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Stat(filepath.Join(f.root, "worktree-intents", gcTask)))), "the emptied intent directory stayed")
}

// Ignored files, such as a build cache, never keep a worktree.
func TestReclaimRemovesAWorktreeThatHoldsOnlyIgnoredFiles(t *testing.T) {
	f := newGCFixture(t)
	f.card(gcTask, "done")
	w := f.worktree(gcTask, 1)
	f.write(filepath.Join(f.repo, ".git", "info"), "exclude", "cache/\n")
	f.write(w.Path, "cache/build.bin", "artifact\n")
	f.requireRemoved(f.reclaim(), w)
}

// The reclaim keeps what each protection of the client gc keeps.
func TestReclaimKeepsWorktreeForEachProtectingCondition(t *testing.T) {
	cases := []struct {
		name    string
		prepare func(f *gcFixture, w ExecutionWorktree, o *TaskWorktreeOptions)
		reason  func(f *gcFixture, w ExecutionWorktree) string
		wait    WorktreeWait
	}{
		{"executor alive", func(f *gcFixture, w ExecutionWorktree, o *TaskWorktreeOptions) {
			f.retain(w, "herdr:pane-1")
			o.Probe = stoppedProbe("alive")
		}, func(*gcFixture, ExecutionWorktree) string {
			return config.Text("gc.client_executor", "herdr:pane-1 alive", gcTask)
		}, WorktreeWaitExecutor},
		{"executor unknown", func(f *gcFixture, w ExecutionWorktree, o *TaskWorktreeOptions) {
			f.retain(w, "herdr:pane-1")
			o.Probe = stoppedProbe("unknown")
		}, func(*gcFixture, ExecutionWorktree) string {
			return config.Text("gc.client_executor", "herdr:pane-1 unknown", gcTask)
		}, WorktreeWaitUnconfirmed},
		{"no registered probe", func(f *gcFixture, w ExecutionWorktree, o *TaskWorktreeOptions) {
			f.retain(w, "herdr:pane-1")
			o.Probe = nil
		}, func(*gcFixture, ExecutionWorktree) string {
			return config.Text("gc.client_executor", "herdr:pane-1 unknown", gcTask)
		}, WorktreeWaitUnconfirmed},
		{"command inside the worktree", func(f *gcFixture, w ExecutionWorktree, o *TaskWorktreeOptions) {
			o.Checkout = filepath.Join(w.Path, "sub")
		}, func(*gcFixture, ExecutionWorktree) string { return config.Text("gc.client_inside") }, WorktreeWaitInside},
		{"standing claim", func(f *gcFixture, w ExecutionWorktree, o *TaskWorktreeOptions) {
			f.svc.cards[gcTask].task.Claim = &api.ClaimView{ClientID: f.s.Client.ClientID(), ExecutionID: w.ExecutionID, Generation: 1, Status: api.ClaimActive}
		}, func(*gcFixture, ExecutionWorktree) string { return config.Text("gc.client_claim_valid") }, ""},
		{"unreleased credential", func(f *gcFixture, w ExecutionWorktree, o *TaskWorktreeOptions) {
			f.write(credentialDir(f.s.Home, f.s.ServerURL, f.s.Info.ID, gcTask), w.ExecutionID+".json", "{}")
		}, func(f *gcFixture, w ExecutionWorktree) string {
			return config.Text("gc.client_credential", filepath.Join(credentialDir(f.s.Home, f.s.ServerURL, f.s.Info.ID, gcTask), w.ExecutionID+".json"))
		}, ""},
		{"uncommitted change", func(f *gcFixture, w ExecutionWorktree, o *TaskWorktreeOptions) {
			f.write(w.Path, "work.txt", "edited\n")
		}, func(*gcFixture, ExecutionWorktree) string { return config.Text("gc.client_dirty") }, ""},
		{"untracked file", func(f *gcFixture, w ExecutionWorktree, o *TaskWorktreeOptions) {
			f.write(w.Path, "notes.txt", "draft\n")
		}, func(*gcFixture, ExecutionWorktree) string { return config.Text("gc.client_dirty") }, ""},
		{"unintegrated commit", func(f *gcFixture, w ExecutionWorktree, o *TaskWorktreeOptions) {
			f.commit(w, "local only\n")
		}, nil, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			previous := RegisteredExecutorProbe()
			RegisterExecutorProbe(nil)
			t.Cleanup(func() { RegisterExecutorProbe(previous) })
			f := newGCFixture(t)
			f.card(gcTask, "done")
			w := f.worktree(gcTask, 1)
			report := f.reclaim(func(o *TaskWorktreeOptions) { c.prepare(f, w, o) })
			testassert.False(t, len(report.Removed) != 0 || len(report.Kept) != 1 || report.Kept[0].ID != gcTask+"/g1", "report: %+v", report)
			if c.reason != nil && report.Kept[0].Reason != c.reason(f, w) {
				t.Fatalf("reason %q, want %q", report.Kept[0].Reason, c.reason(f, w))
			}
			testassert.Eq(t, report.Kept[0].Wait, c.wait, "wait")
			_, err := os.Stat(w.Path)
			testassert.False(t, err != nil || !f.branchExists(w.Branch), "the worktree or the branch is gone: %v", err)
		})
	}
}

// A nil probe in the options uses the probe the program registered.
func TestReclaimUsesTheRegisteredProbe(t *testing.T) {
	previous := RegisteredExecutorProbe()
	RegisterExecutorProbe(stoppedProbe("stopped"))
	t.Cleanup(func() { RegisterExecutorProbe(previous) })
	f := newGCFixture(t)
	f.card(gcTask, "done")
	w := f.worktree(gcTask, 1)
	f.retain(w, "herdr:pane-1")
	f.requireRemoved(f.reclaim(func(o *TaskWorktreeOptions) { o.Probe = nil }), w)
}

func TestReclaimLeavesCardsThatAreNotTerminal(t *testing.T) {
	f := newGCFixture(t)
	f.card(gcTask, "review")
	w := f.worktree(gcTask, 1)
	report := f.reclaim()
	testassert.False(t, len(report.Removed) != 0 || len(report.Kept) != 0 || len(report.Errors) != 0, "report: %+v", report)
	_, err := os.Stat(w.Path)
	testassert.False(t, err != nil || !f.branchExists(w.Branch), "a card in review lost its worktree: %v", err)
}

// The reclaim only touches worktrees: review runtime, journal and evidence
// refs of the card stay for kander gc.
func TestReclaimLeavesTheOtherCategoriesOfTheClientGC(t *testing.T) {
	f := newGCFixture(t)
	f.card(gcTask, "done")
	w := f.worktree(gcTask, 1)
	runtime := f.runtimeDir("run-1", false)
	ref := api.DeliveryRef(f.s.Info.ID, gcTask, 1, f.base)
	f.pushEvidence(ref)
	f.write(filepath.Join(f.root, "journal", gcTask), "note.json", "{}")
	f.requireRemoved(f.reclaim(), w)
	for _, path := range []string{runtime, filepath.Join(f.root, "journal", gcTask, "note.json")} {
		testassert.NoErr(t, testassert.ErrOf(os.Stat(path)), "%s is gone", path)
	}
	testassert.True(t, f.remoteHas(ref), "the evidence ref is gone")
}

// A removal that a killed run recorded is finished first.
func TestReclaimFinishesAnInterruptedRemoval(t *testing.T) {
	f := newGCFixture(t)
	f.card(gcTask, "done")
	w := f.worktree(gcTask, 1)
	record := gcRemoval{Schema: 1, Repository: f.repo, Path: w.Path, Branch: w.Branch, Tip: f.base, ExecutionID: w.ExecutionID, Generation: 1}
	f.writeJSON(filepath.Join(f.root, "gc-removals", gcTask), "g1.json", record)
	gcGit(t, f.repo, "worktree", "remove", w.Path)
	report := f.reclaim()
	testassert.False(t, len(report.Errors) != 0 || len(report.Kept) != 0 || len(report.Removed) != 1, "report: %+v", report)
	testassert.False(t, f.branchExists(w.Branch), "the branch of the removed worktree stayed")
	testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Stat(filepath.Join(f.root, "gc-removals", gcTask)))), "the removal record stayed")
}

func TestReclaimNamesTheCheckoutsOfItsRepository(t *testing.T) {
	f := newGCFixture(t)
	f.card(gcTask, "done")
	w := f.worktree(gcTask, 1)
	other := filepath.Join(t.TempDir(), "other")
	gcGit(t, filepath.Dir(other), "clone", f.bare, other)
	for _, dir := range []string{f.repo, w.Path} {
		got, ok := f.s.TaskCheckout(t.Context(), gcTask, dir)
		testassert.False(t, !ok || got != dir, "%s is a checkout of the repository: %q %v", dir, got, ok)
	}
	for _, dir := range []string{other, t.TempDir(), ""} {
		testassert.False(t, testassert.OkOf(f.s.TaskCheckout(t.Context(), gcTask, dir)), "%q is not a checkout of the repository", dir)
	}
	tasks, err := f.s.WorktreeTasks()
	testassert.False(t, err != nil || len(tasks) != 1 || tasks[0] != gcTask, "tasks: %v %v", tasks, err)
}

func TestForgetReleasedCredentialRemovesOnlyTheReleasedExecution(t *testing.T) {
	cases := []struct {
		name   string
		change func(*api.ClaimView)
		forgot bool
	}{
		{"released", func(*api.ClaimView) {}, true},
		{"still held", func(c *api.ClaimView) { c.Status = api.ClaimActive }, false},
		{"another host", func(c *api.ClaimView) { c.ClientID = "c-other-host" }, false},
		{"another generation", func(c *api.ClaimView) { c.Generation = 2 }, false},
		{"another execution", func(c *api.ClaimView) { c.ExecutionID = "x-other" }, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newGCFixture(t)
			credential := Credential{ServerURL: f.s.ServerURL, ClientID: f.s.Client.ClientID(), ProjectID: f.s.Info.ID, TaskID: gcTask, ExecutionID: "x-gc-1", Generation: 1, Token: strings.Repeat("a", 64)}
			testassert.NoErr(t, f.s.SaveCredential(credential))
			claim := api.ClaimView{ClientID: f.s.Client.ClientID(), ExecutionID: "x-gc-1", Generation: 1, Status: api.ClaimReleased}
			c.change(&claim)
			testassert.NoErr(t, f.s.ForgetReleasedCredential(api.Task{TaskID: gcTask, Claim: &claim}))
			_, held, err := f.s.credentialFor(gcTask, "x-gc-1")
			testassert.False(t, err != nil || held == c.forgot, "held %v, want forgot %v: %v", held, c.forgot, err)
		})
	}
}

// The client gc keeps and names a task worktree no intent records.
func TestGCKeepsTaskWorktreesWithoutAnIntent(t *testing.T) {
	f := newGCFixture(t)
	f.card(gcTask, "done")
	w := f.projectWorktree(f.mainOf(), gcTask, 1)
	testassert.NoErr(t, os.RemoveAll(filepath.Join(f.root, "worktree-intents")))
	for _, dryRun := range []bool{true, false} {
		opts := f.options(dryRun)
		opts.ScanCheckout = f.checkout
		result := f.s.CollectGarbage(t.Context(), opts)
		reason := keptReason(result.Worktrees, gcTask+"/g1")
		testassert.False(t, reason != config.Text("gc.client_no_intent", w.Path) || result.Worktrees.Count != 0 || !result.Incomplete(), "dry run %v: %+v", dryRun, result)
	}
	_, err := os.Stat(w.Path)
	testassert.False(t, err != nil || !f.branchExists(w.Branch), "an unrecorded worktree was removed: %v", err)
	// A card that is not terminal, and a checkout that is no repository, name nothing.
	f.svc.cards[gcTask].task.State = "working"
	opts := f.options(true)
	opts.ScanCheckout = f.checkout
	if result := f.s.CollectGarbage(t.Context(), opts); len(result.Worktrees.Kept) != 0 {
		t.Fatalf("a working card: %+v", result)
	}
	opts.ScanCheckout = t.TempDir()
	if result := f.s.CollectGarbage(t.Context(), opts); len(result.Worktrees.Kept) != 0 || len(result.Errors) != 0 {
		t.Fatalf("no repository: %+v", result)
	}
}

// The wait of a kept entry is for the reclaim alone; kander gc --json keeps its
// shape.
func TestGCEntryJSONHasNoWait(t *testing.T) {
	data, err := json.Marshal(GCEntry{ID: "a/g1", Reason: "r", Wait: WorktreeWaitExecutor})
	testassert.False(t, err != nil || string(data) != `{"id":"a/g1","reason":"r"}`, "entry: %s %v", data, err)
}

// forbiddenInput fails the test when anything reads a question answer.
type forbiddenInput struct{ t *testing.T }

func (r forbiddenInput) Read([]byte) (int, error) {
	r.t.Helper()
	r.t.Error("the self-start read an answer")
	return 0, errors.New("no input")
}

// countStarts counts the calls of the server starter the fixture installed.
func countStarts() *atomic.Int32 {
	var calls atomic.Int32
	next := startLocalServer
	startLocalServer = func(ctx context.Context, o servicectl.StartOptions) (api.ServerInfo, error) {
		calls.Add(1)
		return next(ctx, o)
	}
	return &calls
}

// createBoard makes the project board directory of the default data
// directory, the sign that the default server is the project's server.
func createBoard(t *testing.T, cfg *config.Config) string {
	t.Helper()
	dir, err := servicectl.DataDir("")
	testassert.NoErr(t, err)
	board := filepath.Join(dir, "projects", api.ProjectDirName(cfg.Project.Name), "board")
	testassert.NoErr(t, os.MkdirAll(board, 0o700))
	return dir
}

func TestSelfStartsLocalServerWithoutAsking(t *testing.T) {
	for _, mode := range []string{"pipe", EnvExecutionID, EnvCoordinatorExecutionID, "suspended"} {
		t.Run(mode, func(t *testing.T) {
			cfg, available, _, out := serverGateFixture(t)
			createBoard(t, cfg)
			starts := countStarts()
			serverPromptInput = forbiddenInput{t}
			switch mode {
			case "pipe":
				serverTerminal = func() bool { return false }
			case "suspended":
				defer SuspendServerQuestions()()
			default:
				t.Setenv(mode, "x")
			}
			prompted, err := prepareServer(t.Context(), gateClient(t, cfg), cfg)
			if err != nil || !prompted || starts.Load() != 1 || !available.Load() {
				t.Fatalf("prompted=%v err=%v starts=%d", prompted, err, starts.Load())
			}
			if strings.Contains(out.String(), "[Y/n]") || !strings.Contains(out.String(), "Started the local server "+cfg.Server.URL) {
				t.Fatalf("notice=%q", out.String())
			}
		})
	}
}

func TestSelfStartInJSONModeReportsANotice(t *testing.T) {
	cfg, available, _, out := serverGateFixture(t)
	createBoard(t, cfg)
	starts := countStarts()
	serverPromptInput = forbiddenInput{t}
	var runErr error
	probe := &cobra.Command{Use: "probe", RunE: func(*cobra.Command, []string) error {
		_, runErr = prepareServer(t.Context(), gateClient(t, cfg), cfg)
		return runErr
	}}
	code, stdout, _ := commandtest.Capture(func() int { return commandtest.Run(probe, "--json") })
	if code != 0 || runErr != nil || starts.Load() != 1 || !available.Load() {
		t.Fatalf("code=%d err=%v starts=%d", code, runErr, starts.Load())
	}
	if !strings.Contains(stdout, `"server_self_started"`) || out.Len() != 0 {
		t.Fatalf("stdout=%q stderr=%q", stdout, out.String())
	}
}

func TestSelfStartNeedsTheProjectBoard(t *testing.T) {
	t.Run("interactive still asks", func(t *testing.T) {
		cfg, available, _, out := serverGateFixture(t)
		starts := countStarts()
		serverPromptInput = strings.NewReader("n\n")
		_, err := prepareServer(t.Context(), gateClient(t, cfg), cfg)
		if err == nil || starts.Load() != 0 || available.Load() || !strings.Contains(out.String(), "[Y/n]") {
			t.Fatalf("err=%v starts=%d out=%q", err, starts.Load(), out.String())
		}
	})
	t.Run("noninteractive fails", func(t *testing.T) {
		cfg, available, _, out := serverGateFixture(t)
		starts := countStarts()
		serverTerminal = func() bool { return false }
		_, err := prepareServer(t.Context(), gateClient(t, cfg), cfg)
		dir, _ := servicectl.DataDir("")
		if err == nil || !strings.Contains(err.Error(), "kander server start") || !strings.Contains(err.Error(), dir) || starts.Load() != 0 || available.Load() || out.Len() != 0 {
			t.Fatalf("err=%v starts=%d out=%q", err, starts.Load(), out.String())
		}
	})
}

func TestSelfStartSkipsAHeldDataLock(t *testing.T) {
	cfg, available, _, _ := serverGateFixture(t)
	dir := createBoard(t, cfg)
	starts := countStarts()
	lockPath := filepath.Join(dir, servicectl.DataLockName)
	file, err := fs.OpenLockFile(dir, lockPath)
	testassert.NoErr(t, err)
	defer file.Close()
	lock, err := fs.LockExclusive(file)
	testassert.NoErr(t, err)
	began := time.Now()
	_, err = prepareServer(t.Context(), gateClient(t, cfg), cfg)
	if time.Since(began) > time.Second || starts.Load() != 0 || available.Load() {
		t.Fatalf("held lock took %v, starts=%d", time.Since(began), starts.Load())
	}
	var failure *command.Failure
	testassert.False(t, err == nil || !errors.As(err, &failure) || failure.Code != CodeUnreachable || !strings.Contains(err.Error(), lockPath) || !strings.Contains(err.Error(), "kander server start"), "err=%v", err)
	testassert.
		// The lock being free again lets the next call start the server.
		NoErr(t, lock.Unlock())
	if _, err := prepareServer(t.Context(), gateClient(t, cfg), cfg); err != nil || starts.Load() != 1 {
		t.Fatalf("after release err=%v starts=%d", err, starts.Load())
	}
}

func TestSelfStartLeavesAFreeLockFileAlone(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, servicectl.DataLockName)
	if held, err := lockHeld(dir, path); held || err != nil {
		t.Fatalf("missing lock file: %v, %v", held, err)
	}
	testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Stat(path))), "the probe created the lock file")
	holder, err := fs.OpenLockFile(dir, path)
	testassert.NoErr(t, err)
	defer holder.Close()
	lock, err := fs.LockExclusive(holder)
	testassert.NoErr(t, err)
	began := time.Now()
	held, err := lockHeld(dir, path)
	testassert.False(t, !held || err != nil || time.Since(began) > 30*time.Millisecond, "held lock: %v, %v after %v", held, err, time.Since(began))
	testassert.NoErr(t, lock.Unlock())
	if held, err := lockHeld(dir, path); held || err != nil {
		t.Fatalf("released lock: %v, %v", held, err)
	}
}

func TestRemoteURLNeverSelfStarts(t *testing.T) {
	cfg, _, _, out := serverGateFixture(t)
	createBoard(t, cfg)
	starts := countStarts()
	cfg.Server.URL = "http://example.invalid"
	c, _ := client.New(cfg.Server.URL, "remote-test")
	c.Retries = 0
	if _, err := prepareServer(t.Context(), c, cfg); err == nil || starts.Load() != 0 || out.Len() != 0 {
		t.Fatalf("remote err=%v starts=%d out=%q", err, starts.Load(), out.String())
	}
}

// A test binary started on its own would run every test again, so without a
// starter the test injected nothing is started, whatever the conditions say.
func TestNoSelfStartFromATestBinaryWithoutInjection(t *testing.T) {
	cfg, available, _, _ := serverGateFixture(t)
	dir := createBoard(t, cfg)
	serverStarterInjected.Store(false)
	startLocalServer = (servicectl.Controller{}).Start
	home := filepath.Join(t.TempDir(), "client")
	t.Setenv(EnvClientHome, home)
	writeCredential(t, home, renewable("e1"))
	_, err := Open(t.Context(), cfg, t.TempDir())
	testassert.False(t, err == nil || available.Load(), "Open started a server: %v", err)
	// Both starters open their log before they run a command, so an absent log
	// means no start was tried.
	for _, log := range []string{filepath.Join(dir, "server.log"), filepath.Join(home, "worker.log")} {
		testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Stat(log))), "a process start was tried: %s", log)
	}
	// Without a server the worker is no concern, so check it with a server up.
	available.Store(true)
	testassert.NoErr(t, testassert.ErrOf(Open(t.Context(), cfg, t.TempDir())))
	testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Stat(filepath.Join(home, "worker.log")))), "the worker start was tried")
}

// A server a concurrent client is starting holds the data lock before it
// listens: the lock alone must not fail this client.
func TestSelfStartWaitsForAServerThatHoldsTheLockWhileStarting(t *testing.T) {
	cfg, available, _, out := serverGateFixture(t)
	dir := createBoard(t, cfg)
	starts := countStarts()
	file, err := fs.OpenLockFile(dir, filepath.Join(dir, servicectl.DataLockName))
	testassert.NoErr(t, err)
	defer file.Close()
	lock, err := fs.LockExclusive(file)
	testassert.NoErr(t, err)
	defer lock.Unlock()
	time.AfterFunc(200*time.Millisecond, func() { available.Store(true) })
	prompted, err := prepareServer(t.Context(), gateClient(t, cfg), cfg)
	if err != nil || prompted || starts.Load() != 0 || out.Len() != 0 {
		t.Fatalf("prompted=%v err=%v starts=%d out=%q", prompted, err, starts.Load(), out.String())
	}
}

func TestACanceledSessionNeverSelfStarts(t *testing.T) {
	cfg, available, _, out := serverGateFixture(t)
	createBoard(t, cfg)
	starts := countStarts()
	serverPromptInput = forbiddenInput{t}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := prepareServer(ctx, gateClient(t, cfg), cfg); err == nil || starts.Load() != 0 || available.Load() || out.Len() != 0 {
		t.Fatalf("err=%v starts=%d out=%q", err, starts.Load(), out.String())
	}
}

func serverGateFixture(t *testing.T) (*config.Config, *atomic.Bool, *api.VersionInfo, *bytes.Buffer) {
	t.Helper()
	t.Setenv(EnvClientHome, filepath.Join(t.TempDir(), "client"))
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv(EnvExecutionID, "")
	_ = os.Unsetenv(EnvExecutionID)
	t.Setenv(EnvCoordinatorExecutionID, "")
	_ = os.Unsetenv(EnvCoordinatorExecutionID)
	oldIn, oldTerm, oldOut := serverPromptInput, serverTerminal, stderr
	oldStart, oldRestart := startLocalServer, restartLocalServer
	serverVersionChecks.Clear()
	serverStarterInjected.Store(true)
	t.Cleanup(func() {
		serverStarterInjected.Store(false)
		serverPromptInput = oldIn
		serverTerminal = oldTerm
		stderr = oldOut
		startLocalServer = oldStart
		restartLocalServer = oldRestart
		serverVersionChecks.Clear()
	})
	serverTerminal = func() bool { return true }
	var out bytes.Buffer
	stderr = &out
	var available atomic.Bool
	v := api.VersionInfo{Protocol: api.ProtocolVersion, MinProtocol: api.MinProtocolVersion, ServerVersion: version.String()}
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !available.Load() {
			conn, _, _ := w.(http.Hijacker).Hijack()
			conn.Close()
			return
		}
		switch r.URL.Path {
		case "/api/v1/version":
			_ = json.NewEncoder(w).Encode(v)
		case "/api/v1/projects":
			_ = json.NewEncoder(w).Encode(api.Project{ID: api.ProjectID("gate"), Name: "gate"})
		default:
			if strings.HasSuffix(r.URL.Path, "/tasks") {
				_ = json.NewEncoder(w).Encode(api.TaskList{})
				return
			}
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(hs.Close)
	cfg := config.DefaultConfig()
	cfg.Server.URL = hs.URL
	cfg.Project.Name = "gate"
	startLocalServer = func(ctx context.Context, o servicectl.StartOptions) (api.ServerInfo, error) {
		testassert.Nil(t, ctx.Err(), "startup inherited expired context")
		expected, _ := servicectl.DataDir("")
		testassert.False(t, o.DataDir != expected || o.Listen != servicectl.ListenAddress(hs.URL) || o.TTL != api.DefaultTTL || o.Renew != api.DefaultRenewInterval, "startup=%+v", o)
		available.Store(true)
		return api.ServerInfo{}, nil
	}
	restartLocalServer = func(ctx context.Context, target string) (api.ServerInfo, error) {
		testassert.False(t, ctx.Err() != nil || target != hs.URL, "invalid restart context or target")
		v.ServerVersion = version.String()
		v.Protocol = api.ProtocolVersion
		v.MinProtocol = api.MinProtocolVersion
		return api.ServerInfo{}, nil
	}
	return cfg, &available, &v, &out
}

func gateClient(t *testing.T, cfg *config.Config) *client.Client {
	t.Helper()
	c, err := client.New(config.ServerURL(cfg), "gate-test")
	testassert.NoErr(t, err)
	c.Retries = 0
	return c
}

func TestLocalServerStartPromptDecisions(t *testing.T) {
	for _, input := range []string{"\n", "y\n", "Y\n", "n\n", "N\n", "", "y"} {
		t.Run(strings.ReplaceAll(input, "\n", "ENTER"), func(t *testing.T) {
			cfg, available, _, out := serverGateFixture(t)
			serverPromptInput = strings.NewReader(input)
			_, err := prepareServer(t.Context(), gateClient(t, cfg), cfg)
			want := input == "\n" || input == "y\n" || input == "Y\n"
			if available.Load() != want || (err == nil) != want {
				t.Fatalf("input=%q available=%v err=%v", input, available.Load(), err)
			}
			dir, _ := servicectl.DataDir("")
			for _, part := range []string{cfg.Server.URL, dir, filepath.Join(dir, "projects", api.ProjectDirName("gate"), "board"), filepath.Join(dir, "server.log"), "[Y/n]"} {
				testassert.Contains(t, out.String(), part, "prompt missing")
			}
		})
	}
}

func TestNoninteractiveNeverStartsLocalServer(t *testing.T) {
	for _, mode := range []string{"pipe", EnvExecutionID, EnvCoordinatorExecutionID} {
		t.Run(mode, func(t *testing.T) {
			cfg, available, _, out := serverGateFixture(t)
			if mode == "pipe" {
				serverTerminal = func() bool { return false }
			} else {
				t.Setenv(mode, "")
			}
			_, err := prepareServer(t.Context(), gateClient(t, cfg), cfg)
			dir, _ := servicectl.DataDir("")
			if err == nil || !strings.Contains(err.Error(), "kander server start") || !strings.Contains(err.Error(), dir) || available.Load() || out.Len() != 0 {
				t.Fatalf("noninteractive=%v %q", err, out.String())
			}
		})
	}
}

func TestNonloopbackUnreachableDoesNotPrompt(t *testing.T) {
	cfg, _, _, out := serverGateFixture(t)
	cfg.Server.URL = "http://example.invalid"
	c, _ := client.New(cfg.Server.URL, "remote-test")
	c.Retries = 0
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := prepareServer(ctx, c, cfg)
	if err == nil || out.Len() != 0 {
		t.Fatalf("remote=%v %s", err, out.String())
	}
}

func TestLocalServerVersionHandling(t *testing.T) {
	for _, interactive := range []bool{false, true} {
		for _, incompatible := range []bool{false, true} {
			for _, input := range []string{"y\n", "n\n"} {
				t.Run(strings.Join([]string{map[bool]string{true: "tty", false: "pipe"}[interactive], map[bool]string{true: "incompatible", false: "compatible"}[incompatible], input}, "-"), func(t *testing.T) {
					cfg, available, v, out := serverGateFixture(t)
					available.Store(true)
					v.ServerVersion = "old-version"
					if incompatible {
						v.MinProtocol = api.ProtocolVersion + 1
						v.Protocol = api.ProtocolVersion + 1
					}
					serverTerminal = func() bool { return interactive }
					serverPromptInput = strings.NewReader(input)
					_, err := prepareServer(t.Context(), gateClient(t, cfg), cfg)
					restarted := interactive && input == "y\n"
					testassert.Eq(t, (err != nil), (incompatible && !restarted), "version")
					testassert.Eq(t, (v.ServerVersion == version.String()), restarted, "restart")
					text := out.String()
					if err != nil {
						text += err.Error()
					}
					testassert.False(t, !strings.Contains(text, "old-version") || !strings.Contains(text, version.String()), "missing versions: %q", text)
					testassert.False(t, !interactive && incompatible && !strings.Contains(text, "kander server restart"), text)
					if !interactive && !incompatible {
						out.Reset()
						_, _ = prepareServer(t.Context(), gateClient(t, cfg), cfg)
						testassert.Eq(t, out.Len(), 0, "repeated warning")
					}
				})
			}
		}
	}
}

type delayedServerAnswer struct{ cancel context.CancelFunc }

func (r delayedServerAnswer) Read(p []byte) (int, error) { r.cancel(); copy(p, "y\n"); return 2, nil }

func TestServerPromptOutlivesCallerDeadline(t *testing.T) {
	cfg, _, _, _ := serverGateFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	serverPromptInput = delayedServerAnswer{cancel: cancel}
	// Cancellation during the question models spending more than 15 seconds
	// there; neither startup nor the subsequent handshake uses that deadline.
	prompted, err := prepareServer(ctx, gateClient(t, cfg), cfg)
	testassert.False(t, err != nil || !prompted || !errors.Is(ctx.Err(), context.Canceled), "prompt=%v %v", prompted, err)
}

func TestDefaultServerURLOpensSession(t *testing.T) {
	cfg, available, _, _ := serverGateFixture(t)
	available.Store(true)
	target := cfg.Server.URL
	cfg.Server.URL = ""
	old := config.DefaultServerURL
	config.DefaultServerURL = target
	t.Cleanup(func() { config.DefaultServerURL = old })
	s, err := Open(t.Context(), cfg, t.TempDir())
	testassert.False(t, err != nil || s.ServerURL != target, "default session=%+v %v", s, err)
	testassert.ErrContains(t, RequireBinding(&config.Config{}), "kander init --project <name>", "binding")
}

// deadlineServerAnswer consumes the real command deadline at its question.
type deadlineServerAnswer struct{ ctx context.Context }

func (r deadlineServerAnswer) Read(p []byte) (int, error) { <-r.ctx.Done(); return copy(p, "y\n"), nil }

func TestListAfterStartupOrRestartQuestionRenewsOperationBudget(t *testing.T) {
	for _, restart := range []bool{false, true} {
		t.Run(map[bool]string{false: "startup", true: "restart"}[restart], func(t *testing.T) {
			cfg, available, v, _ := serverGateFixture(t)
			t.Chdir(t.TempDir())
			t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))
			cfg.Language = "en"
			testassert.NoErr(t, testassert.ErrOf(config.Save(cfg)))
			if restart {
				available.Store(true)
				v.ServerVersion = "old-version"
			}
			oldContext, oldOutput := commandContext, stdout
			var output bytes.Buffer
			stdout = &output
			t.Cleanup(func() { commandContext = oldContext; stdout = oldOutput })
			var original context.Context
			commandContext = func() (context.Context, context.CancelFunc) {
				ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
				original = ctx
				serverPromptInput = deadlineServerAnswer{ctx: ctx}
				return ctx, cancel
			}
			// The question is asked only without --json.
			if code := commandtest.Run(NewListCommand(nil)); code != 0 {
				t.Fatalf("list after question exit=%d output=%q", code, output.String())
			}
			testassert.ErrIs(t, original.Err(), context.DeadlineExceeded, "question did not consume original budget")
		})
	}
}

func TestRenewedOperationStillHonorsExplicitCancellation(t *testing.T) {
	parent, cancel := context.WithTimeout(t.Context(), time.Minute)
	s := &Session{afterQuestion: true, operationBudget: time.Minute}
	ctx, done := s.OperationContext(parent)
	defer done()
	cancel()
	select {
	case <-ctx.Done():
		testassert.ErrIs(t, ctx.Err(), context.Canceled, ctx.Err())
	case <-time.After(time.Second):
		t.Fatal("explicit cancellation was lost")
	}
}

var errSharedBusy = errors.New("sharing violation")

// stubSharedRead makes errSharedBusy the only busy error and records the sleeps.
// It restores the package hooks, so tests using it must not run in parallel.
func stubSharedRead(t *testing.T) *[]time.Duration {
	t.Helper()
	busy, sleep := sharedReadBusy, sharedReadSleep
	var slept []time.Duration
	sharedReadBusy = func(err error) bool { return errors.Is(err, errSharedBusy) }
	sharedReadSleep = func(d time.Duration) { slept = append(slept, d) }
	t.Cleanup(func() { sharedReadBusy, sharedReadSleep = busy, sleep })
	return &slept
}

func TestSharedReadWaitsStayWithinOneSecond(t *testing.T) {
	var total time.Duration
	for _, wait := range sharedReadWaits {
		total += wait
	}
	testassert.False(t, total > time.Second, "waits sum to %v, above the one second bound", total)
}

func TestRetrySharedReadReturnsTheFirstSuccessWithoutSleeping(t *testing.T) {
	slept := stubSharedRead(t)
	calls := 0
	got, err := retrySharedRead(func() (string, error) { calls++; return "first", nil })
	if err != nil || got != "first" || calls != 1 || len(*slept) != 0 {
		t.Fatalf("got %q, %v after %d reads and %v sleeps", got, err, calls, *slept)
	}
}

func TestRetrySharedReadReturnsTheContentOfTheRetryThatSucceeds(t *testing.T) {
	slept := stubSharedRead(t)
	calls := 0
	got, err := retrySharedRead(func() (int, error) {
		calls++
		if calls < 3 {
			return 0, errSharedBusy
		}
		return calls, nil
	})
	testassert.False(t, err != nil || got != 3 || calls != 3, "got %d, %v after %d reads", got, err, calls)
	if len(*slept) != 2 || (*slept)[0] != sharedReadWaits[0] || (*slept)[1] != sharedReadWaits[1] {
		t.Fatalf("slept %v, want the first two waits of %v", *slept, sharedReadWaits)
	}
}

func TestRetrySharedReadDoesNotRetryOtherErrors(t *testing.T) {
	slept := stubSharedRead(t)
	other := os.ErrNotExist
	calls := 0
	_, err := retrySharedRead(func() (int, error) { calls++; return 0, other })
	if err != other || calls != 1 || len(*slept) != 0 {
		t.Fatalf("got %v after %d reads and %v sleeps, want the original error after one read", err, calls, *slept)
	}
}

func TestRetrySharedReadDoesNotRetryAfterTheErrorChanges(t *testing.T) {
	slept := stubSharedRead(t)
	calls := 0
	_, err := retrySharedRead(func() (int, error) {
		calls++
		if calls == 1 {
			return 0, errSharedBusy
		}
		return 0, os.ErrPermission
	})
	if err != os.ErrPermission || calls != 2 || len(*slept) != 1 {
		t.Fatalf("got %v after %d reads and %v sleeps", err, calls, *slept)
	}
}

func TestRetrySharedReadReportsBusyAfterTheLastWait(t *testing.T) {
	slept := stubSharedRead(t)
	calls := 0
	_, err := retrySharedRead(func() (int, error) { calls++; return 0, errSharedBusy })
	if calls != len(sharedReadWaits)+1 || len(*slept) != len(sharedReadWaits) {
		t.Fatalf("%d reads and %d sleeps, want %d and %d", calls, len(*slept), len(sharedReadWaits)+1, len(sharedReadWaits))
	}
	var total time.Duration
	for _, d := range *slept {
		total += d
	}
	testassert.False(t, total > time.Second, "slept %v in total", total)
	testassert.False(t, !errors.Is(err, errSharedBusy) || !strings.HasPrefix(err.Error(), config.Text("remote.credential_busy")), "got %q, want the localized busy text around the original error", err)
}
