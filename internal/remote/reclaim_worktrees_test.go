package remote

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/config"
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
	if len(report.Kept) != 0 || len(report.Errors) != 0 {
		f.t.Fatalf("report: %+v", report)
	}
	if _, err := os.Stat(w.Path); !os.IsNotExist(err) {
		f.t.Fatalf("the worktree stayed: %v", err)
	}
	if f.branchExists(w.Branch) || f.registered(w.Path) {
		f.t.Fatal("the branch or the registration stayed")
	}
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
	if !slices.Equal(removed, want) {
		t.Fatalf("removed: %+v", report.Removed)
	}
	if _, err := os.Stat(filepath.Join(f.root, "worktree-intents", gcTask)); !os.IsNotExist(err) {
		t.Fatalf("the emptied intent directory stayed: %v", err)
	}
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
			if len(report.Removed) != 0 || len(report.Kept) != 1 || report.Kept[0].ID != gcTask+"/g1" {
				t.Fatalf("report: %+v", report)
			}
			if c.reason != nil && report.Kept[0].Reason != c.reason(f, w) {
				t.Fatalf("reason %q, want %q", report.Kept[0].Reason, c.reason(f, w))
			}
			if report.Kept[0].Wait != c.wait {
				t.Fatalf("wait %q, want %q", report.Kept[0].Wait, c.wait)
			}
			if _, err := os.Stat(w.Path); err != nil || !f.branchExists(w.Branch) {
				t.Fatalf("the worktree or the branch is gone: %v", err)
			}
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
	if len(report.Removed) != 0 || len(report.Kept) != 0 || len(report.Errors) != 0 {
		t.Fatalf("report: %+v", report)
	}
	if _, err := os.Stat(w.Path); err != nil || !f.branchExists(w.Branch) {
		t.Fatalf("a card in review lost its worktree: %v", err)
	}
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
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("%s is gone: %v", path, err)
		}
	}
	if !f.remoteHas(ref) {
		t.Fatal("the evidence ref is gone")
	}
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
	if len(report.Errors) != 0 || len(report.Kept) != 0 || len(report.Removed) != 1 {
		t.Fatalf("report: %+v", report)
	}
	if f.branchExists(w.Branch) {
		t.Fatal("the branch of the removed worktree stayed")
	}
	if _, err := os.Stat(filepath.Join(f.root, "gc-removals", gcTask)); !os.IsNotExist(err) {
		t.Fatalf("the removal record stayed: %v", err)
	}
}

func TestReclaimNamesTheCheckoutsOfItsRepository(t *testing.T) {
	f := newGCFixture(t)
	f.card(gcTask, "done")
	w := f.worktree(gcTask, 1)
	other := filepath.Join(t.TempDir(), "other")
	gcGit(t, filepath.Dir(other), "clone", f.bare, other)
	for _, dir := range []string{f.repo, w.Path} {
		if got, ok := f.s.TaskCheckout(t.Context(), gcTask, dir); !ok || got != dir {
			t.Fatalf("%s is a checkout of the repository: %q %v", dir, got, ok)
		}
	}
	for _, dir := range []string{other, t.TempDir(), ""} {
		if _, ok := f.s.TaskCheckout(t.Context(), gcTask, dir); ok {
			t.Fatalf("%q is not a checkout of the repository", dir)
		}
	}
	tasks, err := f.s.WorktreeTasks()
	if err != nil || len(tasks) != 1 || tasks[0] != gcTask {
		t.Fatalf("tasks: %v %v", tasks, err)
	}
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
			if err := f.s.SaveCredential(credential); err != nil {
				t.Fatal(err)
			}
			claim := api.ClaimView{ClientID: f.s.Client.ClientID(), ExecutionID: "x-gc-1", Generation: 1, Status: api.ClaimReleased}
			c.change(&claim)
			if err := f.s.ForgetReleasedCredential(api.Task{TaskID: gcTask, Claim: &claim}); err != nil {
				t.Fatal(err)
			}
			_, held, err := f.s.credentialFor(gcTask, "x-gc-1")
			if err != nil || held == c.forgot {
				t.Fatalf("held %v, want forgot %v: %v", held, c.forgot, err)
			}
		})
	}
}

// The client gc keeps and names a task worktree no intent records.
func TestGCKeepsTaskWorktreesWithoutAnIntent(t *testing.T) {
	f := newGCFixture(t)
	f.card(gcTask, "done")
	w := f.projectWorktree(f.mainOf(), gcTask, 1)
	if err := os.RemoveAll(filepath.Join(f.root, "worktree-intents")); err != nil {
		t.Fatal(err)
	}
	for _, dryRun := range []bool{true, false} {
		opts := f.options(dryRun)
		opts.ScanCheckout = f.checkout
		result := f.s.CollectGarbage(t.Context(), opts)
		reason := keptReason(result.Worktrees, gcTask+"/g1")
		if reason != config.Text("gc.client_no_intent", w.Path) || result.Worktrees.Count != 0 || !result.Incomplete() {
			t.Fatalf("dry run %v: %+v", dryRun, result)
		}
	}
	if _, err := os.Stat(w.Path); err != nil || !f.branchExists(w.Branch) {
		t.Fatalf("an unrecorded worktree was removed: %v", err)
	}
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
	if err != nil || string(data) != `{"id":"a/g1","reason":"r"}` {
		t.Fatalf("entry: %s %v", data, err)
	}
}
