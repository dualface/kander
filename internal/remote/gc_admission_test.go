package remote

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/statemachine/clientgcremoval"
)

func TestGCKeepsUnfinishedLaunchWithoutCredential(t *testing.T) {
	for _, receipt := range []string{
		`{"schema":1,"task_id":"` + gcTask + `","execution_id":"x-gc-1","phase":"launching"}`,
		`{`,
	} {
		f := newGCFixture(t)
		ref := f.terminatedEvidence("trash")
		w := f.worktree(gcTask, 1)
		f.launchReceipt("unfinished.json", receipt)
		for _, dry := range []bool{true, false} {
			got := f.run(dry)
			if got.Worktrees.Count != 0 || len(got.Worktrees.Kept) != 1 || !exists(t, w.Path) || got.EvidenceRefs.Count != 0 || !f.remoteHas(ref) {
				t.Fatalf("dry=%t: unfinished launch lost its worktree or evidence: %+v", dry, got)
			}
		}
	}
}

func TestGCFailedRegistrationScanKeepsTerminatedEvidence(t *testing.T) {
	f := newGCFixture(t)
	ref := f.terminatedEvidence("archived")
	opts := f.options(false)
	opts.ScanCheckout = filepath.Join(t.TempDir(), "missing")
	got := f.s.CollectGarbage(t.Context(), opts)
	if got.EvidenceRefs.Count != 0 || !f.remoteHas(ref) {
		t.Fatalf("an incomplete local scan authorized evidence deletion: %+v", got)
	}
}

// Inject refusals at specific steps of the real removal path. A rejected
// observation after an external write must leave the recovery records intact.
func rejectGCStep(t *testing.T, reject func(clientgcremoval.Event) bool) {
	t.Helper()
	previous := clientGCRemovalStepFunc
	rejected := false
	clientGCRemovalStepFunc = func(s clientgcremoval.State, e clientgcremoval.Event, p clientgcremoval.Params) (clientgcremoval.State, bool) {
		if reject(e) {
			rejected = true
			return s, false
		}
		return previous(s, e, p)
	}
	t.Cleanup(func() {
		clientGCRemovalStepFunc = previous
		if !rejected {
			t.Error("the rejected kernel transition was never reached")
		}
	})
}

func TestGCRefusedDirectoryStepBlocksPlanAndRemoval(t *testing.T) {
	f := newGCFixture(t)
	ref := f.terminatedEvidence("trash")
	w := f.worktree(gcTask, 1)
	rejectGCStep(t, func(event clientgcremoval.Event) bool { _, ok := event.(clientgcremoval.RemoveWorktreeDir); return ok })
	for _, dry := range []bool{true, false} {
		got := f.run(dry)
		if got.Worktrees.Count != 0 || got.Branches.Count != 0 || got.EvidenceRefs.Count != 0 ||
			keptReason(got.Worktrees, gcTask+"/g1") != config.Text("gc.client_step_refused") || !f.remoteHas(ref) ||
			!f.registered(w.Path) || !exists(t, w.Path) || exists(t, filepath.Join(f.root, "gc-removals", gcTask, "g1.json")) {
			t.Fatalf("dry=%t: removal passed a refused directory step: %+v", dry, got)
		}
	}
}

func TestGCRefusedStaleDropCannotRestartAsFreshRemoval(t *testing.T) {
	f := newGCFixture(t)
	f.card(gcTask, "done")
	w := f.worktree(gcTask, 1)
	record := writeRemovalRecordFixture(t, f, gcTask, w, f.base)
	rejectGCStep(t, func(event clientgcremoval.Event) bool { _, ok := event.(clientgcremoval.DropStaleRecord); return ok })
	got := f.run(false)
	if !got.Incomplete() || got.Worktrees.Count != 0 || !exists(t, record) || !exists(t, w.Path) || !f.branchExists(w.Branch) {
		t.Fatalf("a rejected restart was bypassed: %+v", got)
	}
}

func TestGCRefusedRecoveryObservationKeepsBothRecords(t *testing.T) {
	for _, stage := range []string{"branch moved", "prune result"} {
		t.Run(stage, func(t *testing.T) {
			f := newGCFixture(t)
			f.card(gcTask, "done")
			w := f.worktree(gcTask, 1)
			record := writeRemovalRecordFixture(t, f, gcTask, w, f.base)
			intent := filepath.Join(f.root, "worktree-intents", gcTask, "g1.json")
			if stage == "branch moved" {
				f.commit(w, "moved\n")
				gcGit(t, f.repo, "worktree", "remove", w.Path)
				rejectGCStep(t, func(event clientgcremoval.Event) bool { _, ok := event.(clientgcremoval.BranchMoved); return ok })
			} else {
				if err := os.RemoveAll(w.Path); err != nil {
					t.Fatal(err)
				}
				calls := 0
				rejectGCStep(t, func(event clientgcremoval.Event) bool {
					if _, ok := event.(clientgcremoval.PruneRegistration); !ok {
						return false
					}
					calls++
					return calls == 2
				})
			}
			got := f.run(false)
			if !got.Incomplete() || !f.branchExists(w.Branch) || !exists(t, record) || !exists(t, intent) {
				t.Fatalf("rejected observation discarded recovery facts: %+v", got)
			}
		})
	}
}

func TestGCRefusedDryRunTailDoesNotCountRemoval(t *testing.T) {
	f := newGCFixture(t)
	f.card(gcTask, "done")
	w := f.worktree(gcTask, 1)
	rejectGCStep(t, func(event clientgcremoval.Event) bool {
		_, ok := event.(clientgcremoval.RemoveIntent)
		return ok
	})
	got := f.run(true)
	if !got.Incomplete() || got.Worktrees.Count != 0 || got.Branches.Count != 0 || !exists(t, w.Path) || !f.branchExists(w.Branch) {
		t.Fatalf("dry run counted a refused plan: %+v", got)
	}
}

func TestGCRefusedObservationAfterGitFailure(t *testing.T) {
	for _, pinned := range []bool{false, true} {
		t.Run(map[bool]string{false: "directory", true: "pinned"}[pinned], func(t *testing.T) {
			f := newGCFixture(t)
			f.card(gcTask, "done")
			w := f.worktree(gcTask, 1)
			if pinned {
				gcGit(t, f.repo, "worktree", "lock", w.Path)
			}
			wrapGit(t, gcRemoveLeavesRegistration)
			rejectGCStep(t, func(event clientgcremoval.Event) bool {
				if pinned {
					_, ok := event.(clientgcremoval.ObservePinned)
					return ok
				}
				step, ok := event.(clientgcremoval.RemoveWorktreeDir)
				return ok && !step.UnregisteredNow
			})
			got := f.run(false)
			record := filepath.Join(f.root, "gc-removals", gcTask, "g1.json")
			intent := filepath.Join(f.root, "worktree-intents", gcTask, "g1.json")
			if keptReason(got.Worktrees, gcTask+"/g1") != config.Text("gc.client_step_refused") ||
				!f.branchExists(w.Branch) || !exists(t, record) || !exists(t, intent) {
				t.Fatalf("a rejected observation lost the recovery facts: %+v", got)
			}
		})
	}
}
