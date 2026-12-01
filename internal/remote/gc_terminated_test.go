package remote

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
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
			if plan.EvidenceRefs.Count != want || !f.remoteHas(ref) {
				t.Fatalf("plan %+v", plan)
			}
			result := f.run(false)
			if result.EvidenceRefs.Count != want || f.remoteHas(ref) != (want == 0) {
				t.Fatalf("result %+v", result)
			}
			for _, kept := range []string{active, foreign, branch, "refs/heads/v2"} {
				if !f.remoteHas(kept) {
					t.Fatalf("deleted unrelated ref %s", kept)
				}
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
			if f.remoteHas(ref) == ready || got.EvidenceRefs.Count != map[bool]int{false: 0, true: 1}[ready] {
				t.Fatalf("%+v", got)
			}
		})
	}
	t.Run("old-server", func(t *testing.T) {
		f := newGCFixture(t)
		ref := f.terminatedEvidence("trash")
		f.svc.taskScopes[gcTask] = api.EvidenceCleanup{Ready: true}
		if got := f.run(false); got.EvidenceRefs.Count != 0 || !f.remoteHas(ref) {
			t.Fatalf("%+v", got)
		}
	})
}

func TestGCTerminatedEvidenceWithoutProjectDirectory(t *testing.T) {
	f := newGCFixture(t)
	ref := f.terminatedEvidence("trash")
	if err := os.RemoveAll(f.root); err != nil {
		t.Fatal(err)
	}
	opts := f.options(false)
	opts.Unidentified = true
	if got := f.s.CollectGarbage(t.Context(), opts); got.EvidenceRefs.Count != 1 || f.remoteHas(ref) {
		t.Fatalf("%+v", got)
	}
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
		if got.EvidenceRefs.Count != 0 || len(got.EvidenceRefs.Kept) != 0 || !f.remoteHas(ref) {
			t.Fatalf("retention: %+v", got)
		}
	}
	f.svc.cards[gcTask].finished = gcOld
	plan := f.run(true)
	if plan.Worktrees.Count != 2 || plan.EvidenceRefs.Count != 2 || !exists(t, w.Path) || !f.remoteHas(ref) {
		t.Fatalf("plan: %+v", plan)
	}
	got := f.run(false)
	if got.Worktrees.Count != 2 || got.EvidenceRefs.Count != 2 || exists(t, w.Path) || f.remoteHas(ref) {
		t.Fatalf("same pass: %+v", got)
	}
}

func TestGCTerminatedEvidenceStaysWhenLocalStateIsUncertain(t *testing.T) {
	for _, cause := range []string{"foreign-identity", "no-identity", "damaged-intent", "unreadable-intent", "damaged-removal", "locked-removal", "moved-removal-branch", "intent-is-directory", "task-is-file"} {
		t.Run(cause, func(t *testing.T) {
			f := newGCFixture(t)
			ref := f.terminatedEvidence("trash")
			opts := f.options(false)
			switch cause {
			case "foreign-identity":
				if err := os.Remove(filepath.Join(f.root, projectIdentityName)); err != nil {
					t.Fatal(err)
				}
				if err := writeProjectIdentity(f.s.Home, f.root, f.s.ServerURL, "p-other"); err != nil {
					t.Fatal(err)
				}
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
				if err := os.Chmod(path, 0); err != nil {
					t.Fatal(err)
				}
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
				if err := os.MkdirAll(filepath.Join(f.root, "worktree-intents", gcTask, "g1.json"), 0700); err != nil {
					t.Fatal(err)
				}
			case "task-is-file":
				f.write(filepath.Join(f.root, "worktree-intents"), gcTask, "invalid")
			}
			source := api.IntegrationSourceRef(f.s.Info.ID, "x-terminated", f.base)
			f.pushEvidence(source)
			scope := f.svc.taskScopes[gcTask]
			scope.Sources = []api.EvidenceSource{{ExecutionID: "x-terminated", Commit: f.base}}
			f.svc.taskScopes[gcTask] = scope
			got := f.s.CollectGarbage(t.Context(), opts)
			if got.EvidenceRefs.Count != 1 || len(got.EvidenceRefs.Kept) != 0 || !f.remoteHas(ref) || f.remoteHas(source) {
				t.Fatalf("%+v", got)
			}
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
			if err := os.MkdirAll(dir, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(dir, 0); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(dir, 0700) })
			for _, dry := range []bool{true, false} {
				got := f.run(dry)
				if got.EvidenceRefs.Count != 0 || !f.remoteHas(ref) || len(got.Errors) == 0 {
					t.Fatalf("%+v", got)
				}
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
		if _, err := newEvidenceOwnership("p-test", scope, evidenceCleanupOptions{}); err == nil {
			t.Fatalf("accepted %+v", scope)
		}
	}
	scope := api.EvidenceCleanup{Terminated: []string{gcTask}}
	ref := api.DeliveryRef("p-test", gcTask, 1, strings.Repeat("a", 40))
	for _, opts := range []evidenceCleanupOptions{{}, {terminated: true}, {confirmed: func(string) bool { return true }}, {terminated: true, confirmed: func(string) bool { return false }}} {
		owned, err := newEvidenceOwnership("p-test", scope, opts)
		if err != nil || owned.owns(ref) {
			t.Fatalf("unexpected ownership %+v: %v", opts, err)
		}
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
	if plan := f.run(true); plan.Worktrees.Count != 0 || len(plan.Worktrees.Deferred) != 1 || plan.EvidenceRefs.Count != 0 || len(plan.EvidenceRefs.Kept) != 0 || !f.remoteHas(ref) {
		t.Fatalf("plan %+v", plan)
	}
	if got := f.run(false); got.Incomplete() || got.Worktrees.Count != 1 || got.EvidenceRefs.Count != 1 || f.remoteHas(ref) {
		t.Fatalf("run %+v", got)
	}
}

func TestGCTerminatedEvidenceCanGoAfterWorktreeRemovalKeepsItsBranch(t *testing.T) {
	f := newGCFixture(t)
	ref := f.terminatedEvidence("trash")
	w := f.worktree(gcTask, 1)
	wrapGit(t, `case "$*" in *"update-ref -d refs/heads/kander-task/"*) echo "fixture branch deletion failure" >&2; exit 1;; esac
exec "$real" "$@"
`)
	got := f.run(false)
	if got.Worktrees.Count != 1 || len(got.Branches.Kept) != 1 || !f.branchExists(w.Branch) || exists(t, w.Path) || got.EvidenceRefs.Count != 1 || f.remoteHas(ref) {
		t.Fatalf("%+v", got)
	}
}
