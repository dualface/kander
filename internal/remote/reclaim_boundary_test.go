package remote

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
)

// A commit made between the judgement and the removal keeps the worktree and
// the branch: only the judged tip may be removed.
func TestRemoveWorktreeKeepsACommitMadeAfterTheJudgement(t *testing.T) {
	f := newGCFixture(t)
	f.card(gcTask, "done")
	w := f.projectWorktree(f.mainOf(), gcTask, 1)
	report := &GCProject{}
	r := &gcRun{s: f.s, opts: GCOptions{Mainline: "v2"}, root: f.root, report: report, unsure: map[string]bool{}}
	judged := gcWorktree{id: gcTask + "/g1", task: gcTask, intent: w, anchor: f.mainOf(), main: f.mainOf()}
	repos := map[string]*gcRepository{}
	reason, _, deferred, repo := r.judgeWorktree(t.Context(), &judged, repos, map[string][]string{})
	if reason != "" || deferred {
		t.Fatalf("judgement: %q %v", reason, deferred)
	}
	commit := f.commit(w, "late\n")
	if r.removeWorktree(t.Context(), judged, repo, repos) {
		t.Fatal("the worktree was removed")
	}
	want := config.Text("gc.client_tip_changed", f.base, commit)
	if got := keptReason(report.Worktrees, judged.id); got != want {
		t.Fatalf("kept %q, want %q", got, want)
	}
	if _, err := os.Stat(w.Path); err != nil || !f.branchExists(w.Branch) {
		t.Fatalf("the worktree or the branch is gone: %v", err)
	}
}

// A task worktree without an intent keeps the evidence refs of its terminated
// card, in the plan and in the run.
func TestGCKeepsTerminatedEvidenceOfAnUnrecordedWorktree(t *testing.T) {
	f := newGCFixture(t)
	ref := f.terminatedEvidence("archived")
	f.projectWorktree(f.mainOf(), gcTask, 1)
	if err := os.RemoveAll(filepath.Join(f.root, "worktree-intents")); err != nil {
		t.Fatal(err)
	}
	for _, dryRun := range []bool{true, false} {
		opts := f.options(dryRun)
		opts.ScanCheckout = f.checkout
		result := f.s.CollectGarbage(t.Context(), opts)
		if result.EvidenceRefs.Count != 0 || !f.remoteHas(ref) || keptReason(result.Worktrees, gcTask+"/g1") == "" {
			t.Fatalf("dry run %v: %+v", dryRun, result)
		}
	}
}
