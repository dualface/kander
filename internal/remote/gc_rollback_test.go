package remote

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
)

// A second launcher has its own action key. The original failed launch
// remains on disk after the later invocation completes the task.
func rollbackGCFixture(t *testing.T) (*gcFixture, ExecutionWorktree, LocalAction) {
	t.Helper()
	f := newGCFixture(t)
	f.card(gcTask, "done")
	w := f.worktree(gcTask, 1)
	c := Credential{
		ServerURL: f.s.ServerURL, ClientID: f.s.Client.ClientID(), ProjectID: f.s.Info.ID,
		TaskID: gcTask, ExecutionID: w.ExecutionID, Generation: w.Generation,
		Token: "fixture", Session: "codex first", Window: gcPane, Worktree: w.Path, Branch: w.Branch, BaseCommit: w.Base,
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
		AgentCommand: AgentCommandPending, ClaimKey: client.NewKey(),
		ClaimInput: &api.ClaimRequest{ClientID: c.ClientID, ExecutionID: c.ExecutionID, Start: &api.StartInput{Session: c.Session}},
	}
}

func TestGCRolledBackLaunchAllowsReclaim(t *testing.T) {
	for _, mode := range []string{"gc", "worker"} {
		t.Run(mode, func(t *testing.T) {
			f, w, action := rollbackGCFixture(t)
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
			f, w, action := rollbackGCFixture(t)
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
