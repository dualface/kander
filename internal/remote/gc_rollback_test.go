package remote

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
)

// A second launcher has its own action key. The original failed launch
// remains on disk after the later invocation completes the task.
func rollbackGCFixture(t *testing.T, window string) (*gcFixture, ExecutionWorktree, LocalAction) {
	t.Helper()
	f := newGCFixture(t)
	f.card(gcTask, "done")
	w := f.worktree(gcTask, 1)
	c := Credential{
		ServerURL: f.s.ServerURL, ClientID: f.s.Client.ClientID(), ProjectID: f.s.Info.ID,
		TaskID: gcTask, ExecutionID: w.ExecutionID, Generation: w.Generation,
		Token: "fixture", Session: "codex first", Window: window,
	}
	if window != "" {
		c.Worktree, c.Branch, c.BaseCommit = w.Path, w.Branch, w.Base
	}
	if err := f.s.SaveCredential(c); err != nil {
		t.Fatal(err)
	}
	if err := RemoveCredential(f.s.Home, c); err != nil {
		t.Fatal(err)
	}
	f.writeJSON(f.s.launchActionsDir(), "second.json", LocalAction{
		Schema: 1, Kind: "task-launch", TaskID: gcTask, ExecutionID: "x-gc-2", Phase: "complete",
	})
	return f, w, LocalAction{
		Schema: 1, Kind: "task-launch", TaskID: gcTask, ExecutionID: w.ExecutionID, Phase: "failed",
		Session: c.Session, AgentCommand: AgentCommandPending, ClaimKey: client.NewKey(),
		ClaimInput: &api.ClaimRequest{ClientID: c.ClientID, ExecutionID: c.ExecutionID, Start: &api.StartInput{Session: c.Session}},
	}
}

func TestGCRolledBackLaunchAllowsReclaim(t *testing.T) {
	for _, mode := range []string{"gc", "worker"} {
		t.Run(mode, func(t *testing.T) {
			f, w, action := rollbackGCFixture(t, gcPane)
			f.writeJSON(f.s.launchActionsDir(), "first.json", action)
			if plan := f.run(true); plan.Worktrees.Count != 1 || !f.registered(w.Path) {
				t.Fatalf("settled launch preview: %+v", plan)
			}
			if mode == "worker" {
				opts := f.options(false)
				got := f.s.ReclaimTaskWorktrees(t.Context(), gcTask, TaskWorktreeOptions{
					Checkout: opts.Checkout, Mainline: opts.Mainline, Probe: opts.Probe,
				})
				if len(got.Removed) != 1 || len(got.Errors)+len(got.Kept) != 0 {
					t.Fatalf("worker reclaim: %+v", got)
				}
			} else if got := f.run(false); got.Worktrees.Count != 1 || got.Branches.Count != 1 {
				t.Fatalf("gc: %+v", got)
			}
			if exists(t, w.Path) || f.registered(w.Path) || f.branchExists(w.Branch) || !exists(t, filepath.Join(f.s.launchActionsDir(), "first.json")) {
				t.Fatal("reclamation must remove the tree and branch while preserving the retry receipt")
			}
		})
	}
}

func TestGCRolledBackLaunchRequiresSettlementAndSafeTree(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*gcFixture, ExecutionWorktree, *LocalAction)
	}{
		{"launching", func(_ *gcFixture, _ ExecutionWorktree, a *LocalAction) { a.Phase = "launching" }},
		{"unresolved", func(_ *gcFixture, _ ExecutionWorktree, a *LocalAction) { a.Phase = "unresolved" }},
		{"uncertain rollback", func(_ *gcFixture, _ ExecutionWorktree, a *LocalAction) {
			a.Phase = "claim-pending"
			a.Result = json.RawMessage(`{"key":"pending"}`)
		}},
		{"pending payload", func(_ *gcFixture, _ ExecutionWorktree, a *LocalAction) {
			a.Result = json.RawMessage(`{"key":"pending"}`)
		}},
		{"foreign task", func(_ *gcFixture, _ ExecutionWorktree, a *LocalAction) { a.TaskID = "other-task" }},
		{"other journal", func(_ *gcFixture, _ ExecutionWorktree, a *LocalAction) { a.Kind = "native-resume-command" }},
		{"missing claim key", func(_ *gcFixture, _ ExecutionWorktree, a *LocalAction) { a.ClaimKey = "" }},
		{"missing claim", func(_ *gcFixture, _ ExecutionWorktree, a *LocalAction) { a.ClaimInput = nil }},
		{"foreign execution", func(_ *gcFixture, _ ExecutionWorktree, a *LocalAction) { a.ClaimInput.ExecutionID = "other-execution" }},
		{"foreign client", func(_ *gcFixture, _ ExecutionWorktree, a *LocalAction) { a.ClaimInput.ClientID = "other-client" }},
		{"credential remains", func(f *gcFixture, w ExecutionWorktree, _ *LocalAction) { f.lostCredential(w) }},
		{"retained executor alive", func(f *gcFixture, _ ExecutionWorktree, _ *LocalAction) { f.probe = []string{"alive"} }},
		{"dirty", func(f *gcFixture, w ExecutionWorktree, _ *LocalAction) { f.write(w.Path, "work.txt", "user edit\n") }},
		{"unintegrated", func(f *gcFixture, w ExecutionWorktree, _ *LocalAction) { f.commit(w, "new commit\n") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, w, action := rollbackGCFixture(t, gcPane)
			tc.change(f, w, &action)
			f.writeJSON(f.s.launchActionsDir(), "first.json", action)
			for _, dry := range []bool{true, false} {
				got := f.run(dry)
				if got.Worktrees.Count != 0 || len(got.Worktrees.Kept) != 1 || !exists(t, w.Path) || !f.registered(w.Path) || !f.branchExists(w.Branch) {
					t.Fatalf("dry=%v: unsafe reclaim: %+v", dry, got)
				}
			}
		})
	}
}

func rollbackBeforePane(t *testing.T) (*gcFixture, ExecutionWorktree, LocalAction, RetainedExecution, string) {
	t.Helper()
	f, w, a := rollbackGCFixture(t, "")
	dir := filepath.Join(f.s.Home, "retained-executions", projectNamespace(f.s.ServerURL, f.s.Info.ID), gcTask)
	data, err := os.ReadFile(filepath.Join(dir, w.ExecutionID+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var e RetainedExecution
	if err := json.Unmarshal(data, &e); err != nil {
		t.Fatal(err)
	}
	return f, w, a, e, dir
}

// ExerciseRollbackBeforePane lets the external test inject the production
// liveness probe, which imports remote. The worker uses its registered probe.
func ExerciseRollbackBeforePane(t *testing.T, probe ExecutorProbe) {
	t.Helper()
	for _, mode := range []string{"gc", "worker"} {
		t.Run(mode, func(t *testing.T) {
			f, w, a, e, dir := rollbackBeforePane(t)
			if got := probe(t.Context(), []RetainedExecution{e}); len(got) != 1 || got[0] != "unknown" {
				t.Fatalf("session without a window: %v", got)
			}
			opts := f.options(false)
			opts.Probe = probe
			run := func(want int) {
				t.Helper()
				if mode == "worker" {
					got := f.s.ReclaimTaskWorktrees(t.Context(), gcTask, TaskWorktreeOptions{Checkout: opts.Checkout, Mainline: opts.Mainline})
					if len(got.Removed) != want || len(got.Errors) != 0 {
						t.Fatalf("worker: %+v", got)
					}
				} else {
					got := f.s.CollectGarbage(t.Context(), opts)
					if got.Worktrees.Count != want || got.Branches.Count != want {
						t.Fatalf("gc: %+v", got)
					}
				}
			}
			run(0) // No proof yet.
			if mode == "worker" {
				a.Takeover = true
				a.AllocationState = AllocationReady
				a.ClaimInput.Start.Session = "codex"
				e.Worktree, e.Branch, e.BaseCommit = w.Path, w.Branch, w.Base
				f.writeJSON(dir, e.ExecutionID+".json", e)
			}
			f.writeJSON(f.s.launchActionsDir(), "first.json", a)
			other := e
			other.ExecutionID = "other-execution"
			f.writeJSON(dir, other.ExecutionID+".json", other)
			run(0) // Another unknown executor shares the generation.
			if err := os.Remove(filepath.Join(dir, other.ExecutionID+".json")); err != nil {
				t.Fatal(err)
			}
			f.write(w.Path, "unsaved", "edit")
			run(0)
			if err := os.Remove(filepath.Join(w.Path, "unsaved")); err != nil {
				t.Fatal(err)
			}
			opts.DryRun = true
			if plan := f.s.CollectGarbage(t.Context(), opts); plan.Worktrees.Count != 1 || !f.registered(w.Path) {
				t.Fatalf("preview: %+v", plan)
			}
			opts.DryRun = false
			run(1)
			run(0)
			if f.registered(w.Path) || exists(t, w.Path) || f.branchExists(w.Branch) || !exists(t, filepath.Join(dir, w.ExecutionID+".json")) || !exists(t, filepath.Join(f.s.launchActionsDir(), "first.json")) {
				t.Fatal("expected only the worktree and branch to be removed")
			}
		})
	}
}

func TestGCRolledBackProbeRequiresExactUndeliveredRecord(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*LocalAction, *RetainedExecution)
	}{
		{"successful", func(a *LocalAction, _ *RetainedExecution) { a.Phase = "complete" }},
		{"sent", func(a *LocalAction, _ *RetainedExecution) { a.AgentCommand = AgentCommandSent }},
		{"legacy", func(a *LocalAction, _ *RetainedExecution) { a.AgentCommand = "" }},
		{"no start", func(a *LocalAction, _ *RetainedExecution) { a.ClaimInput.Start = nil }},
		{"foreign frozen session", func(a *LocalAction, _ *RetainedExecution) { a.ClaimInput.Start.Session = "codex other" }},
		{"unconfirmed allocation", func(a *LocalAction, e *RetainedExecution) {
			a.ClaimInput.Start.Session, e.Session, a.AllocationState = "codex", "codex", AllocationPending
		}},
		{"other allocated agent", func(a *LocalAction, e *RetainedExecution) {
			a.ClaimInput.Start.Session, e.Session, a.AllocationState = "other", "other", AllocationReady
		}},
		{"invalid allocation", func(a *LocalAction, e *RetainedExecution) {
			a.ClaimInput.Start.Session, e.Session, a.AllocationState, a.Session = "codex", "codex", AllocationReady, "codex bad id"
		}},
		{"unrelated allocation", func(a *LocalAction, e *RetainedExecution) {
			a.ClaimInput.Start.Session, e.Session, a.AllocationState = "codex", "codex other", AllocationReady
		}},
		{"sent after allocation", func(a *LocalAction, e *RetainedExecution) {
			a.ClaimInput.Start.Session, e.Session, a.AllocationState, a.AgentCommand = "codex", "codex", AllocationReady, AgentCommandSent
		}},
		{"non-container allocation", func(a *LocalAction, e *RetainedExecution) {
			a.ClaimInput.Start.Session, e.Session, a.AllocationState = "codex", "codex", AllocationReady
			a.ClaimInput.Start.Window, a.Window, e.Window = "terminal", "terminal", "terminal"
		}},
		{"foreign predecessor", func(a *LocalAction, _ *RetainedExecution) { a.Takeover = true; a.ClaimInput.ExpectedGeneration = 9 }},
		{"unexpected predecessor", func(a *LocalAction, _ *RetainedExecution) { a.ClaimInput.ExpectedGeneration = 9 }},
		{"addressed start", func(a *LocalAction, _ *RetainedExecution) { a.ClaimInput.Start.Window = gcPane }},
		{"addressed receipt", func(a *LocalAction, _ *RetainedExecution) { a.Window = gcPane }},
		{"pid", func(a *LocalAction, _ *RetainedExecution) { a.AgentPID = 1 }},
		{"process start", func(a *LocalAction, _ *RetainedExecution) { a.AgentStart = "1" }},
		{"boot", func(a *LocalAction, _ *RetainedExecution) { a.BootID = "boot" }},
		{"server", func(_ *LocalAction, e *RetainedExecution) { e.ServerURL = "other" }},
		{"client", func(_ *LocalAction, e *RetainedExecution) { e.ClientID = "other" }},
		{"project", func(_ *LocalAction, e *RetainedExecution) { e.ProjectID = "other" }},
		{"task", func(_ *LocalAction, e *RetainedExecution) { e.TaskID = "other" }},
		{"execution", func(_ *LocalAction, e *RetainedExecution) { e.ExecutionID = "other" }},
		{"generation", func(_ *LocalAction, e *RetainedExecution) { e.Generation++ }},
		{"session", func(_ *LocalAction, e *RetainedExecution) { e.Session = "codex other" }},
		{"window", func(_ *LocalAction, e *RetainedExecution) { e.Window = gcPane }},
		{"path", func(_ *LocalAction, e *RetainedExecution) { e.Worktree = "other" }},
		{"branch", func(_ *LocalAction, e *RetainedExecution) { e.Branch = "other" }},
		{"base", func(_ *LocalAction, e *RetainedExecution) { e.BaseCommit = "other" }},
		{"duplicate", func(*LocalAction, *RetainedExecution) {}},
		{"misnamed", func(*LocalAction, *RetainedExecution) {}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, w, a, e, dir := rollbackBeforePane(t)
			e.Worktree = w.Path
			tc.change(&a, &e)
			f.writeJSON(f.s.launchActionsDir(), "first.json", a)
			if tc.name == "duplicate" {
				f.writeJSON(f.s.launchActionsDir(), "another.json", a)
			}
			name := w.ExecutionID + ".json"
			if tc.name == "misnamed" {
				if err := os.Remove(filepath.Join(dir, name)); err != nil {
					t.Fatal(err)
				}
				name = "other.json"
			}
			f.writeJSON(dir, name, e)
			f.probe = []string{"unknown"}
			if got := f.run(false); got.Worktrees.Count != 0 || len(got.Worktrees.Kept) != 1 || !f.registered(w.Path) || !f.branchExists(w.Branch) {
				t.Fatalf("unsafe reclaim: %+v", got)
			}
		})
	}
}

// ExerciseDeferredRollback persists the receipt and credential separately in
// launch order. Recovery can find the original session on the card even after
// the journal has recorded the allocated session.
func ExerciseDeferredRollback(t *testing.T, probe ExecutorProbe) {
	for _, tc := range []struct {
		name, allocation, session string
		updated                   bool
	}{
		{"before allocation", "", "codex", false},
		{"allocation in progress", AllocationPending, "codex", false},
		{"receipt only", AllocationReady, "codex first", false},
		{"credential updated", AllocationReady, "codex first", true},
	} {
		for _, mode := range []string{"gc", "worker"} {
			t.Run(tc.name+"/"+mode, func(t *testing.T) {
				f := newGCFixture(t)
				f.card(gcTask, "done")
				takeover := mode == "worker"
				generation := uint64(1)
				if takeover {
					generation = 3
				}
				w := f.worktree(gcTask, generation)
				c := Credential{
					ServerURL: f.s.ServerURL, ClientID: f.s.Client.ClientID(), ProjectID: f.s.Info.ID,
					TaskID: gcTask, ExecutionID: w.ExecutionID, Generation: generation, Token: "fixture", Session: "codex",
				}
				a := LocalAction{
					Schema: 1, Kind: "task-launch", TaskID: gcTask, ExecutionID: c.ExecutionID, Phase: "claim-pending",
					Session: c.Session, AgentCommand: AgentCommandPending, ClaimKey: client.NewKey(), Takeover: takeover,
					ClaimInput: &api.ClaimRequest{
						ClientID: c.ClientID, ExecutionID: c.ExecutionID, ExpectedGeneration: generation - 1,
						Start: &api.StartInput{Session: c.Session},
					},
				}
				f.writeJSON(f.s.launchActionsDir(), "first.json", a)
				if err := f.s.SaveCredential(c); err != nil {
					t.Fatal(err)
				}
				c.Worktree, c.Branch, c.BaseCommit = w.Path, w.Branch, w.Base
				if err := WriteCredential(f.s.Home, c); err != nil {
					t.Fatal(err)
				}
				a.Session, a.AllocationState = tc.session, tc.allocation
				f.writeJSON(f.s.launchActionsDir(), "first.json", a)
				if tc.updated {
					c.Session = a.Session
					if err := WriteCredential(f.s.Home, c); err != nil {
						t.Fatal(err)
					}
				}
				if err := RemoveCredential(f.s.Home, c); err != nil {
					t.Fatal(err)
				}
				opts := f.options(false)
				opts.Probe = probe
				if got := f.s.CollectGarbage(t.Context(), opts); got.Worktrees.Count != 0 || !f.registered(w.Path) {
					t.Fatalf("unsettled: %+v", got)
				}
				a.Phase = "failed"
				f.writeJSON(f.s.launchActionsDir(), "first.json", a)
				if mode == "worker" {
					got := f.s.ReclaimTaskWorktrees(t.Context(), gcTask, TaskWorktreeOptions{Checkout: opts.Checkout, Mainline: opts.Mainline})
					if len(got.Removed) != 1 || len(got.Errors) != 0 {
						t.Fatalf("reclaim: %+v", got)
					}
				} else if got := f.s.CollectGarbage(t.Context(), opts); got.Worktrees.Count != 1 || got.Branches.Count != 1 {
					t.Fatalf("gc: %+v", got)
				}
				if f.registered(w.Path) || exists(t, w.Path) || f.branchExists(w.Branch) {
					t.Fatal("worktree or branch remains")
				}
			})
		}
	}
}
