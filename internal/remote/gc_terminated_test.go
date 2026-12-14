package remote

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/config"
	kfs "github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

func (f *gcFixture) terminatedEvidence(state string) string {
	f.t.Helper()
	f.card(gcTask, state)
	f.svc.taskScopes[gcTask] = api.EvidenceCleanup{Ready: true, Terminated: []string{gcTask}}
	ref := api.DeliveryRef(f.s.Info.ID, gcTask, 1, f.base)
	f.pushEvidence(ref)
	return ref
}

func TestGCTerminatedEvidenceRequiresReadyScopeAndInitialTerminalState(t *testing.T) {
	for _, state := range []string{"archived", "trash", "working", "review", "done"} {
		t.Run(state, func(t *testing.T) {
			f := newGCFixture(t)
			ref := f.terminatedEvidence(state)
			active := api.DeliveryRef(f.s.Info.ID, "20261101-active-task", 1, f.base)
			foreign := api.DeliveryRef("p-other", gcTask, 1, f.base)
			branch := "refs/heads/" + api.ExecutionBranch(f.s.Info.ID, gcTask, 1)
			for _, kept := range []string{active, foreign, branch} {
				f.pushEvidence(kept)
			}
			f.card("20261101-active-task", "working")
			want := 0
			if state == "archived" || state == "trash" {
				want = 1
			}
			plan := f.run(true)
			testassert.False(t, plan.EvidenceRefs.Count != want || !f.remoteHas(ref), "plan %+v", plan)
			result := f.run(false)
			testassert.False(t, result.EvidenceRefs.Count != want || f.remoteHas(ref) != (want == 0), "result %+v", result)
			for _, kept := range []string{active, foreign, branch, "refs/heads/v2"} {
				testassert.True(t, f.remoteHas(kept), "deleted unrelated ref %s", kept)
			}
		})
	}
	for _, ready := range []bool{false, true} {
		t.Run(map[bool]string{false: "unsettled-group", true: "settled-group"}[ready], func(t *testing.T) {
			f := newGCFixture(t)
			ref := f.terminatedEvidence("trash")
			group := "20261101-terminal-group"
			f.svc.cards[gcTask].group = group
			scope := api.EvidenceCleanup{Ready: ready, Terminated: []string{gcTask}}
			f.svc.taskScopes[gcTask], f.svc.groupScopes[group] = scope, scope
			got := f.run(false)
			testassert.False(t, f.remoteHas(ref) == ready || got.EvidenceRefs.Count != map[bool]int{false: 0, true: 1}[ready], "%+v", got)
		})
	}
	t.Run("old-server", func(t *testing.T) {
		f := newGCFixture(t)
		ref := f.terminatedEvidence("trash")
		f.svc.taskScopes[gcTask] = api.EvidenceCleanup{Ready: true}
		got := f.run(false)
		testassert.False(t, got.EvidenceRefs.Count != 0 || !f.remoteHas(ref), "%+v", got)
	})
}

func TestGCTerminatedEvidenceWithoutProjectDirectory(t *testing.T) {
	f := newGCFixture(t)
	ref := f.terminatedEvidence("trash")
	testassert.NoErr(t, os.RemoveAll(f.root))
	opts := f.options(false)
	opts.Unidentified = true
	got := f.s.CollectGarbage(t.Context(), opts)
	testassert.False(t, got.EvidenceRefs.Count != 1 || f.remoteHas(ref), "%+v", got)
}

func TestGCTerminatedEvidenceWaitsForEveryWorktree(t *testing.T) {
	f := newGCFixture(t)
	f.terminatedEvidence("trash")
	w := f.worktree(gcTask, 1)
	tip := f.commit(w, "published but unintegrated\n")
	f.svc.cards[gcTask].task.Delivery = &api.DeliveryEvidence{Commit: tip}
	ref := api.DeliveryRef(f.s.Info.ID, gcTask, 1, tip)
	gcGit(t, f.repo, "push", "origin", tip+":"+ref)
	// A newer generation in the retention period protects every task ref.
	f.worktree(gcTask, 2)
	f.svc.cards[gcTask].finished = time.Now().Format("2006-01-02 15:04")
	for _, dry := range []bool{true, false} {
		got := f.run(dry)
		testassert.False(t, got.EvidenceRefs.Count != 0 || len(got.EvidenceRefs.Kept) != 0 || !f.remoteHas(ref), "retention: %+v", got)
	}
	f.svc.cards[gcTask].finished = gcOld
	plan := f.run(true)
	testassert.False(t, plan.Worktrees.Count != 2 || plan.EvidenceRefs.Count != 2 || !exists(t, w.Path) || !f.remoteHas(ref), "plan: %+v", plan)
	got := f.run(false)
	testassert.False(t, got.Worktrees.Count != 2 || got.EvidenceRefs.Count != 2 || exists(t, w.Path) || f.remoteHas(ref), "same pass: %+v", got)
}

func TestGCTerminatedEvidenceStaysWhenLocalStateIsUncertain(t *testing.T) {
	for _, cause := range []string{"foreign-identity", "no-identity", "damaged-intent", "unreadable-intent", "damaged-removal", "locked-removal", "moved-removal-branch", "intent-is-directory", "task-is-file"} {
		t.Run(cause, func(t *testing.T) {
			f := newGCFixture(t)
			ref := f.terminatedEvidence("trash")
			opts := f.options(false)
			switch cause {
			case "foreign-identity":
				testassert.NoErr(t, os.Remove(filepath.Join(f.root, projectIdentityName)))
				testassert.NoErr(t, writeProjectIdentity(f.s.Home, f.root, f.s.ServerURL, "p-other"))
			case "no-identity":
				opts.Unidentified = true
			case "damaged-intent":
				f.write(filepath.Join(f.root, "worktree-intents", gcTask), "g1.json", "invalid")
			case "unreadable-intent":
				if runtime.GOOS == "windows" || os.Geteuid() == 0 {
					t.Skip("needs POSIX permissions that bind the user")
				}
				f.write(filepath.Join(f.root, "worktree-intents", gcTask), "g1.json", "{}")
				path := filepath.Join(f.root, "worktree-intents", gcTask, "g1.json")
				testassert.NoErr(t, os.Chmod(path, 0))
				t.Cleanup(func() { _ = os.Chmod(path, 0600) })
			case "damaged-removal":
				f.write(filepath.Join(f.root, "gc-removals", gcTask), "g1.json", "invalid")
			case "locked-removal", "moved-removal-branch":
				w := f.worktree(gcTask, 1)
				f.interruptAfterWorktree(w, f.base)
				if cause == "locked-removal" {
					f.holdLock(filepath.Join(credentialDir(f.s.Home, f.s.ServerURL, f.s.Info.ID, gcTask), "worktree-"+w.ExecutionID+".lock"))
				} else {
					tip := f.commit(ExecutionWorktree{Path: f.repo}, "moved\n")
					gcGit(t, f.repo, "update-ref", "refs/heads/"+w.Branch, tip)
				}
			case "intent-is-directory":
				testassert.NoErr(t, os.MkdirAll(filepath.Join(f.root, "worktree-intents", gcTask, "g1.json"), 0700))
			case "task-is-file":
				f.write(filepath.Join(f.root, "worktree-intents"), gcTask, "invalid")
			}
			source := api.IntegrationSourceRef(f.s.Info.ID, "x-terminated", f.base)
			f.pushEvidence(source)
			scope := f.svc.taskScopes[gcTask]
			scope.Sources = []api.EvidenceSource{{ExecutionID: "x-terminated", Commit: f.base}}
			f.svc.taskScopes[gcTask] = scope
			got := f.s.CollectGarbage(t.Context(), opts)
			testassert.False(t, got.EvidenceRefs.Count != 1 || len(got.EvidenceRefs.Kept) != 0 || !f.remoteHas(ref) || f.remoteHas(source), "%+v", got)
		})
	}
}

func TestGCTerminatedEvidenceNeedsCompleteDirectoryListings(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs POSIX permissions that bind the user")
	}
	for _, relative := range []string{"worktree-intents", "worktree-intents/" + gcTask, "gc-removals", "gc-removals/" + gcTask} {
		t.Run(relative, func(t *testing.T) {
			f := newGCFixture(t)
			ref := f.terminatedEvidence("archived")
			dir := filepath.Join(f.root, filepath.FromSlash(relative))
			testassert.NoErr(t, os.MkdirAll(dir, 0700))
			testassert.NoErr(t, os.Chmod(dir, 0))
			t.Cleanup(func() { _ = os.Chmod(dir, 0700) })
			for _, dry := range []bool{true, false} {
				got := f.run(dry)
				testassert.False(t, got.EvidenceRefs.Count != 0 || !f.remoteHas(ref) || len(got.Errors) == 0, "%+v", got)
			}
		})
	}
}

func TestEvidenceOwnershipValidatesTerminatedEvenWithoutOptIn(t *testing.T) {
	for _, scope := range []api.EvidenceCleanup{
		{Terminated: []string{"../bad"}},
		{Terminated: []string{"20261101-bad*-task"}},
		{Tasks: []string{gcTask}, Terminated: []string{gcTask}},
	} {
		testassert.Err(t, testassert.ErrOf(newEvidenceOwnership("p-test", scope, evidenceCleanupOptions{})), "accepted %+v", scope)
	}
	scope := api.EvidenceCleanup{Terminated: []string{gcTask}}
	ref := api.DeliveryRef("p-test", gcTask, 1, strings.Repeat("a", 40))
	for _, opts := range []evidenceCleanupOptions{{}, {terminated: true}, {confirmed: func(string) bool { return true }}, {terminated: true, confirmed: func(string) bool { return false }}} {
		owned, err := newEvidenceOwnership("p-test", scope, opts)
		testassert.False(t, err != nil || owned.owns(ref), "unexpected ownership %+v: %v", opts, err)
	}
}

func TestGCTerminatedEvidenceDeferredPlanCanCountLessThanTheRun(t *testing.T) {
	f := newGCFixture(t)
	f.card(gcTask, "trash")
	f.svc.taskScopes[gcTask] = api.EvidenceCleanup{Ready: true, Terminated: []string{gcTask}}
	w := f.worktree(gcTask, 1)
	tip := f.commit(w, "delivered\n")
	ref := api.DeliveryRef(f.s.Info.ID, gcTask, 1, tip)
	gcGit(t, w.Path, "push", "origin", tip+":"+ref)
	f.moveTargetPast(w, tip)
	plan := f.run(true)
	testassert.False(t, plan.Worktrees.Count != 0 || len(plan.Worktrees.Deferred) != 1 || plan.EvidenceRefs.Count != 0 || len(plan.EvidenceRefs.Kept) != 0 || !f.remoteHas(ref), "plan %+v", plan)
	got := f.run(false)
	testassert.False(t, got.Incomplete() || got.Worktrees.Count != 1 || got.EvidenceRefs.Count != 1 || f.remoteHas(ref), "run %+v", got)
}

func TestGCTerminatedEvidenceCanGoAfterWorktreeRemovalKeepsItsBranch(t *testing.T) {
	f := newGCFixture(t)
	ref := f.terminatedEvidence("trash")
	w := f.worktree(gcTask, 1)
	wrapGit(t, `case "$*" in *"update-ref -d refs/heads/kander-task/"*) echo "fixture branch deletion failure" >&2; exit 1;; esac
exec "$real" "$@"
`)
	got := f.run(false)
	testassert.False(t, got.Worktrees.Count != 1 || len(got.Branches.Kept) != 1 || !f.branchExists(w.Branch) || exists(t, w.Path) || got.EvidenceRefs.Count != 1 || f.remoteHas(ref), "%+v", got)
}

const gcTask = "20261101-gc-sample-task"

func TestGCRemovesTerminalWorktreeAndBranch(t *testing.T) {
	f := newGCFixture(t)
	f.card(gcTask, "done")
	w := f.worktree(gcTask, 1)
	plan := f.run(true)
	testassert.False(t, plan.Worktrees.Count != 1 || plan.Branches.Count != 1 || plan.Worktrees.Bytes == 0 || plan.Incomplete(), "plan: %+v", plan)
	testassert.False(t, !f.registered(w.Path) || !f.branchExists(w.Branch), "a dry run must not remove the worktree or the branch")
	result := f.run(false)
	testassert.False(t, result.Worktrees.Count != 1 || result.Branches.Count != 1 || result.Incomplete(), "result: %+v", result)
	testassert.False(t, f.registered(w.Path) || f.branchExists(w.Branch), "the worktree and its branch must be gone")
	for _, path := range []string{filepath.Join(f.root, "worktrees", gcTask), filepath.Join(f.root, "worktree-intents", gcTask)} {
		testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Lstat(path))), "%s must be removed once empty", path)
	}
	again := f.run(false)
	testassert.False(t, !again.Empty() || again.Incomplete(), "a second run must find nothing: %+v", again)
}

// Conditions 1 and 2 make an entry a candidate; an entry that fails them is
// neither removed nor reported.
func TestGCLeavesCardsThatAreNotCandidates(t *testing.T) {
	f := newGCFixture(t)
	f.card(gcTask, "working")
	recent := "20261101-gc-recent-task"
	f.card(recent, "done").finished = time.Now().Format("2006-01-02 15:04")
	first, second := f.worktree(gcTask, 1), f.worktree(recent, 1)
	result := f.run(false)
	testassert.False(t, !result.Empty() || result.Incomplete(), "result: %+v", result)
	testassert.False(t, !f.registered(first.Path) || !f.registered(second.Path), "worktrees that are not candidates must stay")
}

func TestGCKeepsWorktreeForEachProtectingCondition(t *testing.T) {
	cases := []struct {
		name    string
		prepare func(f *gcFixture, w ExecutionWorktree)
		reason  func(f *gcFixture, w ExecutionWorktree) string
	}{
		{"standing claim", func(f *gcFixture, w ExecutionWorktree) {
			f.svc.cards[gcTask].task.Claim = &api.ClaimView{ClientID: f.s.Client.ClientID(), ExecutionID: w.ExecutionID, Generation: 1, Status: api.ClaimActive}
		}, func(*gcFixture, ExecutionWorktree) string { return config.Text("gc.client_claim_valid") }},
		{"unreleased credential", func(f *gcFixture, w ExecutionWorktree) {
			f.write(credentialDir(f.s.Home, f.s.ServerURL, f.s.Info.ID, gcTask), w.ExecutionID+".json", "{}")
		}, func(f *gcFixture, w ExecutionWorktree) string {
			return config.Text("gc.client_credential", filepath.Join(credentialDir(f.s.Home, f.s.ServerURL, f.s.Info.ID, gcTask), w.ExecutionID+".json"))
		}},
		{"executor alive", func(f *gcFixture, w ExecutionWorktree) {
			f.retain(w, "herdr:pane-1")
			f.probe = []string{"alive"}
		}, func(*gcFixture, ExecutionWorktree) string {
			return config.Text("gc.client_executor", "herdr:pane-1 alive", gcTask)
		}},
		{"executor unknown", func(f *gcFixture, w ExecutionWorktree) {
			f.retain(w, "herdr:pane-1")
			f.probe = []string{"unknown"}
		}, func(*gcFixture, ExecutionWorktree) string {
			return config.Text("gc.client_executor", "herdr:pane-1 unknown", gcTask)
		}},
		{"lock held", func(f *gcFixture, w ExecutionWorktree) {
			f.holdLock(filepath.Join(credentialDir(f.s.Home, f.s.ServerURL, f.s.Info.ID, gcTask), "worktree-"+w.ExecutionID+".lock"))
		}, func(f *gcFixture, w ExecutionWorktree) string {
			return config.Text("gc.client_locked", filepath.Join(credentialDir(f.s.Home, f.s.ServerURL, f.s.Info.ID, gcTask), "worktree-"+w.ExecutionID+".lock"))
		}},
		{"other repository", func(f *gcFixture, w ExecutionWorktree) {
			other := filepath.Join(t.TempDir(), "other")
			gcGit(t, filepath.Dir(other), "clone", f.bare, other)
			f.checkout = other
		}, nil},
		{"command inside the worktree", func(f *gcFixture, w ExecutionWorktree) {
			f.checkout = filepath.Join(w.Path, "sub")
		}, func(*gcFixture, ExecutionWorktree) string { return config.Text("gc.client_inside") }},
		{"uncommitted change", func(f *gcFixture, w ExecutionWorktree) {
			f.write(w.Path, "work.txt", "edited\n")
		}, func(*gcFixture, ExecutionWorktree) string { return config.Text("gc.client_dirty") }},
		{"untracked file", func(f *gcFixture, w ExecutionWorktree) {
			f.write(w.Path, "notes.txt", "draft\n")
		}, func(*gcFixture, ExecutionWorktree) string { return config.Text("gc.client_dirty") }},
		{"unintegrated commit", func(f *gcFixture, w ExecutionWorktree) {
			f.commit(w, "local only\n")
		}, nil},
		{"delivery without evidence", func(f *gcFixture, w ExecutionWorktree) {
			tip := f.commit(w, "delivered\n")
			f.svc.cards[gcTask].task.Delivery = &api.DeliveryEvidence{TaskID: gcTask, Generation: 1, Commit: tip}
		}, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newGCFixture(t)
			f.card(gcTask, "done")
			w := f.worktree(gcTask, 1)
			c.prepare(f, w)
			before := snapshot(t, w.Path)
			result := f.run(false)
			reason := keptReason(result.Worktrees, gcTask+"/g1")
			testassert.False(t, reason == "" || result.Worktrees.Count != 0 || !result.Incomplete(), "the worktree must be kept with a reason: %+v", result)
			if c.reason != nil && reason != c.reason(f, w) {
				t.Fatalf("reason %q, want %q", reason, c.reason(f, w))
			}
			testassert.False(t, !strings.Contains(snapshotKeys(before), "work.txt") || !sameSnapshot(before, snapshot(t, w.Path)), "the files of a kept worktree must not change")
			testassert.True(t, f.branchExists(w.Branch), "the branch of a kept worktree must stay")
		})
	}
}

func snapshotKeys(m map[string]string) string {
	var keys []string
	for key := range m {
		keys = append(keys, key)
	}
	return strings.Join(keys, "\n")
}

// retain records a retained execution of w with a window and a session.
func (f *gcFixture) retain(w ExecutionWorktree, window string) {
	f.t.Helper()
	value := RetainedExecution{ServerURL: f.s.ServerURL, ClientID: f.s.Client.ClientID(), ProjectID: f.s.Info.ID, TaskID: gcTask, ExecutionID: w.ExecutionID, Generation: w.Generation, Session: "claude s-1", Window: window, Worktree: w.Path}
	f.writeJSON(filepath.Join(f.s.Home, "retained-executions", projectNamespace(f.s.ServerURL, f.s.Info.ID), gcTask), w.ExecutionID+".json", value)
}

func (f *gcFixture) writeJSON(dir, name string, value any) {
	f.t.Helper()
	data, err := json.Marshal(value)
	testassert.NoErr(f.t, err)
	f.write(dir, name, string(data))
}

// holdLock holds the exclusive lock of path until the test ends, as another
// kander process would.
func (f *gcFixture) holdLock(path string) {
	f.t.Helper()
	testassert.NoErr(f.t, kfs.EnsurePrivateDirectory(f.s.Home, filepath.Dir(path), true))
	file, err := kfs.OpenLockFile(f.s.Home, path)
	testassert.NoErr(f.t, err)
	lock, err := kfs.LockExclusive(file)
	testassert.NoErr(f.t, err)
	f.t.Cleanup(func() { _ = lock.Unlock(); _ = file.Close() })
}

func TestGCRemovesStoppedExecutorAndExecutorlessRecords(t *testing.T) {
	f := newGCFixture(t)
	f.card(gcTask, "done")
	w := f.worktree(gcTask, 1)
	f.retain(w, "herdr:pane-1")
	// A hand claim records neither a window nor a session: nothing to probe.
	f.writeJSON(filepath.Join(f.s.Home, "retained-executions", projectNamespace(f.s.ServerURL, f.s.Info.ID), gcTask), "x-hand.json", RetainedExecution{TaskID: gcTask, ExecutionID: "x-hand", Generation: 1})
	result := f.run(false)
	testassert.False(t, result.Worktrees.Count != 1 || result.Incomplete(), "result: %+v", result)
}

func TestGCAcceptsIntegratedTipAndPublishedDelivery(t *testing.T) {
	for _, name := range []string{"integrated", "evidence ref"} {
		t.Run(name, func(t *testing.T) {
			f := newGCFixture(t)
			card := f.card(gcTask, "done")
			w := f.worktree(gcTask, 1)
			tip := f.commit(w, "delivered\n")
			if name == "integrated" {
				gcGit(t, f.repo, "push", "origin", tip+":refs/heads/v2")
			} else {
				card.task.Delivery = &api.DeliveryEvidence{TaskID: gcTask, Generation: 1, Commit: tip}
				gcGit(t, f.repo, "push", "origin", tip+":"+api.DeliveryRef(f.s.Info.ID, gcTask, 1, tip))
			}
			result := f.run(false)
			testassert.False(t, result.Worktrees.Count != 1 || result.Branches.Count != 1 || result.Incomplete(), "result: %+v", result)
			testassert.False(t, f.registered(w.Path) || f.branchExists(w.Branch), "the worktree and its branch must be gone")
		})
	}
}

func TestGCNeverDeletesBranchesOutsideTheTaskNames(t *testing.T) {
	f := newGCFixture(t)
	f.card(gcTask, "done")
	w := f.worktreeOn(gcTask, 1, "feature/gc-sample")
	result := f.run(false)
	testassert.Eq(t, keptReason(result.Worktrees, gcTask+"/g1"), config.Text("gc.client_branch_name", "feature/gc-sample"), "result")
	testassert.False(t, !f.registered(w.Path) || !f.branchExists("feature/gc-sample"), "a branch outside the task branch names must stay")
}

// A new generation has its own lock and directory: while its creation holds
// its lock, removing the old generation leaves it alone.
func TestGCLeavesNewGenerationWhileRemovingOldOne(t *testing.T) {
	f := newGCFixture(t)
	f.card(gcTask, "done")
	old, current := f.worktree(gcTask, 1), f.worktree(gcTask, 2)
	f.holdLock(filepath.Join(credentialDir(f.s.Home, f.s.ServerURL, f.s.Info.ID, gcTask), "worktree-"+current.ExecutionID+".lock"))
	f.write(current.Path, "notes.txt", "in progress\n")
	before := snapshot(t, current.Path)
	result := f.run(false)
	testassert.False(t, result.Worktrees.Count != 1 || keptReason(result.Worktrees, gcTask+"/g2") == "", "result: %+v", result)
	testassert.False(t, f.registered(old.Path) || !f.registered(current.Path) || !f.branchExists(current.Branch), "only the old generation may go")
	testassert.True(t, sameSnapshot(before, snapshot(t, current.Path)), "the new generation must not change")
	testassert.NoErr(t, testassert.ErrOf(os.Lstat(filepath.Join(f.root, "worktree-intents", gcTask, "g2.json"))), "the new generation's intent must stay")
}

// The production creation of a new generation, run while the gc judges the
// old generation under the old generation's lock, keeps its registration,
// branch and intent: the two hold different locks and touch different paths.
func TestGCRemovesTheOldGenerationWhilePrepareWorktreeCreatesTheNewOne(t *testing.T) {
	f := newGCFixture(t)
	card := f.card(gcTask, "done")
	old := f.worktree(gcTask, 1)
	credential := Credential{ServerURL: f.s.ServerURL, ClientID: f.s.Client.ClientID(), ProjectID: f.s.Info.ID, TaskID: gcTask, ExecutionID: "x-gc-2", Generation: 2, BaseCommit: f.base}
	card.task.Claim = &api.ClaimView{ClientID: credential.ClientID, ExecutionID: credential.ExecutionID, Generation: 2, Status: api.ClaimActive}
	var created ExecutionWorktree
	var prepareErr error
	prepared := false
	f.svc.onShow = func(string) {
		if prepared {
			return
		}
		// The gc holds the old generation's lock here, at its card read.
		prepared = true
		created, prepareErr = f.s.PrepareWorktree(t.Context(), f.repo, f.base, credential)
	}
	result := f.run(false)
	testassert.False(t, prepareErr != nil || !prepared, "PrepareWorktree: %v", prepareErr)
	testassert.False(t, result.Worktrees.Count != 1 || f.registered(old.Path) || f.branchExists(old.Branch), "the old generation goes: %+v", result)
	intent := filepath.Join(f.root, "worktree-intents", gcTask, "g2.json")
	data, err := os.ReadFile(intent)
	var recorded ExecutionWorktree
	if err == nil {
		err = json.Unmarshal(data, &recorded)
	}
	testassert.False(t, err != nil || recorded.ExecutionID != "x-gc-2" || recorded.Path != created.Path, "the new generation's intent must stay: %+v %v", recorded, err)
	testassert.False(t, !f.registered(created.Path) || !f.branchExists(created.Branch), "the new generation must stay registered with its branch: %+v", result.Worktrees)
}

// A dry run never fetches: a target commit this repository lacks is reported
// as decided after the fetch, and nothing in the client directory, the
// repository or the remote changes.
func TestGCDryRunNeitherFetchesNorChangesAnything(t *testing.T) {
	f := newGCFixture(t)
	card := f.card(gcTask, "done")
	w := f.worktree(gcTask, 1)
	tip := f.commit(w, "delivered\n")
	// Another clone integrates the tip and moves the target past it, so this
	// repository has the tip but not the new target commit.
	other := filepath.Join(t.TempDir(), "other")
	gcGit(t, filepath.Dir(other), "clone", f.bare, other)
	gcGit(t, w.Path, "push", "origin", tip+":refs/heads/v2")
	gcGit(t, other, "fetch", "origin", "v2")
	gcGit(t, other, "checkout", "-q", "FETCH_HEAD")
	f.write(other, "later.txt", "later\n")
	gcGit(t, other, "add", "later.txt")
	gcGit(t, other, "commit", "-m", "Later")
	gcGit(t, other, "push", "origin", "HEAD:refs/heads/v2")
	evidence := api.DeliveryRef(f.s.Info.ID, gcTask, 1, tip)
	gcGit(t, w.Path, "push", "origin", tip+":"+evidence)
	f.svc.taskScopes[gcTask] = api.EvidenceCleanup{Ready: true, Tasks: []string{gcTask}}
	card.task.Delivery = nil
	home, refs, remote := snapshot(t, f.s.Home), gcGit(t, f.repo, "for-each-ref"), gcGit(t, f.repo, "ls-remote", "origin")
	plan := f.run(true)
	testassert.False(t, plan.Worktrees.Count != 0 || len(plan.Worktrees.Deferred) != 1 || plan.Worktrees.Deferred[0].ID != gcTask+"/g1" || plan.Incomplete(), "plan: %+v", plan)
	testassert.Eq(t, plan.EvidenceRefs.Count, 1, "the plan must count the evidence ref")
	testassert.False(t, !sameSnapshot(home, snapshot(t, f.s.Home)) || refs != gcGit(t, f.repo, "for-each-ref") || remote != gcGit(t, f.repo, "ls-remote", "origin") || !f.registered(w.Path), "a dry run must change no data file, ref, worktree or remote ref")
	result := f.run(false)
	testassert.False(t, result.Worktrees.Count != 1 || result.EvidenceRefs.Count != 1 || result.Incomplete(), "the run fetches and then removes: %+v", result)
	testassert.NotContains(t, gcGit(t, f.repo, "ls-remote", "origin"), evidence, "the evidence ref must be deleted")
}

// failingGit runs a real Git command that exits non-zero and writes the
// message of a missing revision to stderr.
func failingGit(t *testing.T) error {
	t.Helper()
	dir := t.TempDir()
	if _, err := gitCommand(context.Background(), dir, "init", "-q"); err != nil {
		t.Skipf("git init: %v", err)
	}
	_, err := gitCommand(context.Background(), dir, "rev-parse", "--verify", "refs/heads/no-such-branch")
	testassert.Err(t, err, "rev-parse of a missing ref succeeded")
	return err
}

func TestGitCommandErrorStartsWithThePlainTextAndCarriesTheDiagnostic(t *testing.T) {
	for _, lang := range []string{"en", "cn", "ja"} {
		t.Run(lang, func(t *testing.T) {
			useLanguage(t, lang)
			err := failingGit(t)
			var git *gitError
			testassert.True(t, errors.As(err, &git), "error %T is not a Git error", err)
			plain := config.Text("remote.git_unverified")
			testassert.False(t, git.plain != plain || git.diagnostic == "", "plain %q, diagnostic %q", git.plain, git.diagnostic)
			text := err.Error()
			testassert.False(t, !strings.HasPrefix(text, plain) || !strings.HasSuffix(text, git.diagnostic) || len(text) <= len(plain), "error text %q does not carry the diagnostic %q after %q", text, git.diagnostic, plain)
			testassert.Eq(t, ServerText(err), plain, "server text")
		})
	}
	useLanguage(t, "en")
	testassert.Eq(t, config.Text("remote.git_unverified"), "Git could not verify the requested commit or reference", "plain text changed")
}

func TestGitCommandErrorWithoutStderrIsTheOriginalText(t *testing.T) {
	useLanguage(t, "en")
	dir := t.TempDir()
	if _, err := gitCommand(context.Background(), dir, "init", "-q"); err != nil {
		t.Skipf("git init: %v", err)
	}
	// Probing for an object that is not there exits 1 and writes nothing.
	_, err := gitCommand(context.Background(), dir, "cat-file", "-e", strings.Repeat("1", 40))
	testassert.Err(t, err, "cat-file of a missing object succeeded")
	if want := config.Text("remote.git_unverified"); err.Error() != want {
		t.Fatalf("error text = %q, want %q", err.Error(), want)
	}
	testassert.Eq(t, gitDiagnostic(" \t\r\n \n"), "", "blank stderr gave diagnostic")
}

func TestGitDiagnosticRedactsCredentials(t *testing.T) {
	for _, tc := range []struct{ name, stderr, secret string }{
		{"url user and password", "fatal: unable to access 'https://user:secret@example.invalid/r.git': 403", "secret"},
		{"url user", "fatal: unable to access 'https://user:secret@example.invalid/r.git': 403", "user:"},
		{"password with an at sign", "fatal: repository 'https://user:p@ss@example.invalid/r.git' not found", "p@ss"},
		{"token as user", "fatal: repository 'https://ghp_0123456789abcdefABCD@example.invalid/r.git' not found", "0123456789abcdef"},
		{"authorization header", "> Authorization: Basic dXNlcjpwYXNz\nfatal: failed", "dXNlcjpwYXNz"},
		{"lower case header", "authorization: basic dXNlcjpwYXNz", "dXNlcjpwYXNz"},
		{"extraheader config", "http.extraheader=AUTHORIZATION: basic dXNlcjpwYXNz", "dXNlcjpwYXNz"},
		{"extraheader with a leading line", "warning: x\nhttp.https://example.invalid/.extraheader=AUTHORIZATION: basic dXNlcjpwYXNz\nfatal: y", "dXNlcjpwYXNz"},
		{"github token", "bad credential ghp_0123456789abcdefghij", "ghp_0123456789abcdefghij"},
		{"github pat", "bad credential github_pat_0123456789abcdefghij0123", "github_pat_0123456789abcdefghij0123"},
		{"gitlab pat", "bad credential glpat-0123456789abcdefghij", "glpat-0123456789abcdefghij"},
		{"bearer", "got Bearer 0123456789abcdef from the proxy", "0123456789abcdef"},
		{"query token", "fatal: unable to access 'https://example.invalid/r.git?access_token=abc123def456'", "abc123def456"},
		{"query token among others", "see https://example.invalid/r.git?a=1&token=abc123def456&b=2", "abc123def456"},
		{"assignment", "GITHUB_TOKEN=abc123def456 git push", "abc123def456"},
		{"header keyword in a URL password", "fatal: unable to access 'https://build:demoAuthorization123@proxy.example.invalid/': 407", "demoAuthorization"},
		{"header keyword in a URL password, user", "fatal: unable to access 'https://build:demoAuthorization123@proxy.example.invalid/': 407", "build:"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := gitDiagnostic(tc.stderr)
			testassert.NotContains(t, got, tc.secret, "diagnostic")
			testassert.Contains(t, got, gitRedacted, "diagnostic")
		})
	}
	// Text without a credential is kept as written.
	const plain = "fatal: not a git repository (or any of the parent directories): .git"
	testassert.Eq(t, gitDiagnostic(plain+"\n"), plain, "diagnostic")
	testassert.NotContains(t, gitDiagnostic("fatal: could not read from 'https://example.invalid/r.git'"), gitRedacted, "a URL without user information was redacted")
}

func TestGitDiagnosticIsOneBoundedLineOfValidText(t *testing.T) {
	got := gitDiagnostic("\x1b[31mfatal:\x1b[0m first\r\nsecond\x00\x07\tthird\n\n\x1b]0;title\x07fourth")
	want := "fatal: first second third fourth"
	testassert.False(t, got != want, "diagnostic = %q, want %q", got, want)
	if got := gitDiagnostic("fatal: bad \xff\xfe byte"); !utf8.ValidString(got) || !strings.Contains(got, "fatal: bad") {
		t.Fatalf("diagnostic = %q", got)
	}

	long := strings.Repeat("noise ", 200) + "fatal: the end"
	got = gitDiagnostic(long)
	if n := len([]rune(got)); n != gitDiagnosticLimit || !strings.HasPrefix(got, "...") || !strings.HasSuffix(got, "fatal: the end") {
		t.Fatalf("%d runes: %q", n, got)
	}
	// A multi-byte stderr is cut on a rune boundary and stays within the bound.
	for _, unit := range []string{"路径过长", "ファイル名が長すぎます", "é"} {
		got = gitDiagnostic("fatal: " + strings.Repeat(unit, 400) + "。終")
		if n := len([]rune(got)); !utf8.ValidString(got) || n > gitDiagnosticLimit || !strings.HasSuffix(got, "。終") {
			t.Fatalf("unit %q: %d runes, valid %v", unit, n, utf8.ValidString(got))
		}
	}
	// Output far beyond the input bound still yields a bounded diagnostic.
	if got := gitDiagnostic(strings.Repeat("x", 3*gitDiagnosticInput) + " fatal: tail"); len([]rune(got)) > gitDiagnosticLimit || !strings.HasSuffix(got, "fatal: tail") {
		t.Fatalf("%d runes", len([]rune(got)))
	}
}

func TestGitDiagnosticRedactsBeforeItTruncates(t *testing.T) {
	// A token cut in half by truncation would escape its pattern, so the
	// credential must be replaced while it is still whole.
	stderr := strings.Repeat("x ", 140) + "token ghp_0123456789abcdefghij tail"
	got := gitDiagnostic(stderr)
	testassert.False(t, strings.Contains(got, "ghp_") || strings.Contains(got, "abcdefghij"), "diagnostic %q holds a token fragment", got)
}

func TestServerTextDropsEveryGitDiagnostic(t *testing.T) {
	useLanguage(t, "en")
	plain := config.Text("remote.git_unverified")
	git := &gitError{plain: plain, diagnostic: "fatal: secret-path-detail"}
	other := &gitError{plain: plain, diagnostic: "fatal: another-detail"}

	for name, tc := range map[string]struct {
		err  error
		want string
	}{
		"nil":                        {nil, ""},
		"single":                     {git, plain},
		"without cause":              {&gitError{plain: plain}, plain},
		"join":                       {errors.Join(git, errors.New("recovery required")), plain + "\nrecovery required"},
		"wrapped":                    {fmt.Errorf("fetch delivery: %w", git), "fetch delivery: " + plain},
		"two errors":                 {errors.Join(git, other), plain + "\n" + plain},
		"plain error":                {errors.New("no git here"), "no git here"},
		"%v wrapper":                 {verbWrapper{"fetch delivery", git}, "fetch delivery: " + plain},
		"reworded":                   {fmt.Errorf("delivery unusable: %w", reworded{git}), plain},
		"join of reworded and plain": {errors.Join(reworded{git}, errors.New("recovery required")), plain},
	} {
		t.Run(name, func(t *testing.T) {
			got := ServerText(tc.err)
			testassert.Eq(t, got, tc.want, "server text")
			for _, leak := range []string{"secret-path-detail", "another-detail"} {
				testassert.NotContains(t, got, leak, "server text")
			}
		})
	}
}

// verbWrapper formats its cause with %v, as a caller that wanted no %w would,
// and still exposes it through Unwrap.
type verbWrapper struct {
	op  string
	err error
}

func (w verbWrapper) Error() string { return fmt.Sprintf("%s: %v", w.op, w.err) }
func (w verbWrapper) Unwrap() error { return w.err }

// reworded wraps a Git error but renders its own text, so the Error() of the
// Git error is not a substring of the outer text.
type reworded struct{ git *gitError }

func (r reworded) Error() string { return "the checkout failed" }
func (r reworded) Unwrap() error { return r.git }

func TestServerTextKeepsAShorterGitErrorFromLeavingADiagnosticBehind(t *testing.T) {
	useLanguage(t, "en")
	plain := config.Text("remote.git_unverified")
	bare := &gitError{plain: plain}
	detailed := &gitError{plain: plain, diagnostic: "fatal: kept-out"}
	got := ServerText(errors.Join(bare, detailed))
	testassert.NotContains(t, got, "kept-out", "server text")
}

func TestGitArgsAddLongPathsOnlyOnWindows(t *testing.T) {
	args := []string{"fetch", "--no-tags", "origin", "refs/heads/x"}
	if got := gitArgs("windows", args); strings.Join(got, " ") != "-c core.longpaths=true fetch --no-tags origin refs/heads/x" {
		t.Fatalf("windows arguments = %q", got)
	}
	for _, goos := range []string{"linux", "darwin", "freebsd"} {
		got := gitArgs(goos, args)
		testassert.False(t, strings.Join(got, " ") != strings.Join(args, " "), "%s arguments = %q", goos, got)
	}
	testassert.Eq(t, args[0], "fetch", "the caller's arguments were changed")
}

func TestHostRecordRegistersAndKeepsWhatItDoesNotKnow(t *testing.T) {
	home := t.TempDir()
	at := time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC)
	if previous, err := RegisterProject(home, "http://hosts:7878", "quicktui", "/w/one", at); err != nil || previous != "" {
		t.Fatalf("first registration: %q %v", previous, err)
	}
	if previous, err := RegisterProject(home, "http://hosts:7878", "quicktui", "/w/one", at); err != nil || previous != "" {
		t.Fatalf("same registration: %q %v", previous, err)
	}
	if previous, err := RegisterProject(home, "http://hosts:7878", "quicktui", "/w/two", at); err != nil || previous != "/w/one" {
		t.Fatalf("replacement: %q %v", previous, err)
	}
	testassert.
		// The key is server and project: another server keeps its own registration.
		NoErr(t, testassert.ErrOf(RegisterProject(home, "http://other:7878", "quicktui", "/w/three", at)))
	registered, added, err := RegisterProjectIfMissing(home, "http://hosts:7878", "quicktui", "/w/four", at)
	testassert.False(t, err != nil || added || registered != "/w/two", "if missing kept=%q added=%v %v", registered, added, err)

	// A newer writer's top-level key survives an update.
	path := filepath.Join(home, HostRecordName)
	data := []byte(testkit.ReadFile(t, path))
	raw := testkit.UnmarshalJSON[map[string]any](t, data)
	raw["future"] = map[string]any{"binary": "2.1.0"}
	edited, _ := json.Marshal(raw)
	testassert.NoErr(t, os.WriteFile(path, edited, 0o600))
	testassert.NoErr(t, StoreHostScan(home, HostScan{ScannedAt: at, Path: "/bin", Projects: []ProjectScan{{ServerURL: "http://hosts:7878", Project: "quicktui", Agents: []AgentScan{{Name: "claude", Path: "/bin/claude", Env: map[string]string{"CLAUDE_CONFIG_DIR": "/c"}}}, Launchers: []string{"tmux-session"}}}}))
	data, _ = os.ReadFile(path)
	testassert.Contains(t, string(data), `"binary": "2.1.0"`, "unknown key lost")
	record, err := ReadHostRecord(home)
	testassert.NoErr(t, err)
	reg, ok := record.Registration("http://hosts:7878", "quicktui")
	testassert.False(t, !ok || reg.Root != "/w/two", "registration = %+v %v", reg, ok)
	if scan, ok := record.ScanOf("http://hosts:7878", "quicktui"); !ok || scan.Agents[0].Env["CLAUDE_CONFIG_DIR"] != "/c" {
		t.Fatalf("scan = %+v %v", scan, ok)
	}
	urls := record.ServerURLs()
	testassert.False(t, len(urls) != 2, "servers = %v", urls)
	if runtime.GOOS != "windows" {
		info, err := os.Stat(path)
		if err != nil || info.Mode().Perm() != 0o600 {
			t.Fatalf("host.json mode = %v %v", info.Mode(), err)
		}
	}
	testassert.

		// A record of another schema is not read as this one.
		NoErr(t, os.WriteFile(path, []byte(`{"schema":2,"projects":[]}`), 0o600))
	testassert.ErrIs(t, testassert.ErrOf(ReadHostRecord(home)), ErrHostRecordSchema, "schema 2")
}

func TestHostNameDefaultsToTheClientIDHost(t *testing.T) {
	home := t.TempDir()
	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))
	testassert.NoErr(t, os.WriteFile(filepath.Join(home, "client-id"), []byte("c-0123456789ab-buildbox\n"), 0o600))
	name, err := HostName(home)
	testassert.False(t, err != nil || name != "buildbox", "default name = %q %v", name, err)
	cfg := config.DefaultConfig()
	cfg.Host.Name = "build-b"
	testassert.NoErr(t, testassert.ErrOf(config.Save(cfg)))
	if name, err := HostName(home); err != nil || name != "build-b" {
		t.Fatalf("configured name = %q %v", name, err)
	}
}

func TestInitRegistersTheMainWorktree(t *testing.T) {
	isolatePolicyCommands(t)
	fake := &fakePolicyServer{project: true}
	url := fake.serve(t)
	newPolicyClient(t, url, func(cfg *config.Config) { cfg.Server.URL, cfg.Project.Name = "", "" })
	repo := initRulesRepository(t)
	linked := filepath.Join(t.TempDir(), "linked")
	if out, err := exec.Command("git", "-C", repo, "worktree", "add", "-q", "-b", "side", linked).CombinedOutput(); err != nil {
		t.Fatalf("worktree: %v\n%s", err, out)
	}
	sub := filepath.Join(linked, "sub")
	testassert.NoErr(t, os.Mkdir(sub, 0o755))
	t.Chdir(sub)
	code, out, errOut := runCommand(NewInitCommand, "--server", url, "--project", "golf")
	testassert.Eq(t, code, 0, "code=%d out=%q err=%q", code, out, errOut)
	root := ProjectDir(sub)
	testassert.Contains(t, out, config.Text("host.registration_written", root), "registration not reported")
	home, _ := Home()
	record, err := ReadHostRecord(home)
	testassert.NoErr(t, err)
	reg, ok := record.Registration(url, "golf")
	testassert.False(t, !ok || reg.Root != root, "registration = %+v %v, want root %s", reg, ok, root)

	// A later init of another checkout replaces the registration and says so.
	other := initRulesRepository(t)
	code, out, errOut = runCommand(NewInitCommand, "--server", url, "--project", "golf", other)
	testassert.False(t, code != 0 || !strings.Contains(out, config.Text("host.registration_replaced", ProjectDir(other), root)), "replacement: code=%d out=%q err=%q", code, out, errOut)

	// The JSON result carries the registration.
	t.Chdir(other)
	code, out, _ = runCommand(NewInitCommand, "--json")
	var result struct {
		Registration struct {
			Root     string `json:"root"`
			Replaced string `json:"replaced"`
		} `json:"host_registration"`
	}
	testassert.False(t, code != 0 || json.Unmarshal([]byte(out), &result) != nil || result.Registration.Root != ProjectDir(other) || result.Registration.Replaced != "", "json: code=%d out=%q", code, out)
}

func TestInitOutsideGitRegistersNothing(t *testing.T) {
	isolatePolicyCommands(t)
	fake := &fakePolicyServer{project: true}
	url := fake.serve(t)
	newPolicyClient(t, url, func(cfg *config.Config) { cfg.Server.URL, cfg.Project.Name = "", "" })
	dir, err := os.Getwd()
	testassert.NoErr(t, err)
	code, _, errOut := runCommand(NewInitCommand, "--server", url, "--project", "golf")
	testassert.False(t, code != 0 || !strings.Contains(errOut, config.Text("host.registration_not_git", dir)), "code=%d err=%q", code, errOut)
	home, _ := Home()
	testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Stat(filepath.Join(home, HostRecordName)))), "host.json written outside Git")
}
