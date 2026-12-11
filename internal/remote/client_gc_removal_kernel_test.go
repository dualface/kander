package remote

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
	kfs "github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/statemachine/clientgcremoval"
)

type clientGCStepRecord struct {
	before clientgcremoval.State
	event  clientgcremoval.Event
	after  clientgcremoval.State
	ok     bool
}

func recordClientGCSteps(t *testing.T) *[]clientGCStepRecord {
	t.Helper()
	var log []clientGCStepRecord
	prev := clientGCRemovalStepFunc
	clientGCRemovalStepFunc = func(s clientgcremoval.State, e clientgcremoval.Event, p clientgcremoval.Params) (clientgcremoval.State, bool) {
		next, ok := prev(s, e, p)
		log = append(log, clientGCStepRecord{before: s, event: e, after: next, ok: ok})
		return next, ok
	}
	t.Cleanup(func() { clientGCRemovalStepFunc = prev })
	return &log
}

func writeRemovalRecordFixture(t *testing.T, f *gcFixture, task string, w ExecutionWorktree, tip string) string {
	t.Helper()
	rec := gcRemoval{
		Schema:      1,
		Repository:  f.repo,
		Path:        w.Path,
		Branch:      w.Branch,
		Tip:         tip,
		ExecutionID: w.ExecutionID,
		Generation:  w.Generation,
	}
	data, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(f.root, "gc-removals", task, "g1.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append(data, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestClientGCRemovalKernelRefinementFiveStepNormalPath(t *testing.T) {
	f := newGCFixture(t)
	f.card(gcTask, "done")
	w := f.worktree(gcTask, 1)
	intent := filepath.Join(f.root, "worktree-intents", gcTask, "g1.json")
	record := filepath.Join(f.root, "gc-removals", gcTask, "g1.json")

	steps := recordClientGCSteps(t)
	res := f.run(false)
	if res.Incomplete() || exists(t, w.Path) || f.registered(w.Path) || f.branchExists(w.Branch) || exists(t, intent) || exists(t, record) {
		t.Fatalf("normal 5-step removal did not converge: %+v", res)
	}
	// Verify every recorded step matches pure clientgcremoval.Step and hit all 5 transitions.
	var sawWrite, sawDir, sawBranch, sawIntent, sawRecord bool
	for _, rec := range *steps {
		wantNext, wantOK := clientgcremoval.Step(rec.before, rec.event, clientGCRemovalParams)
		if rec.after != wantNext || rec.ok != wantOK {
			t.Fatalf("step %T diverged from kernel: got (%+v,%v) want (%+v,%v)", rec.event, rec.after, rec.ok, wantNext, wantOK)
		}
		switch rec.event.(type) {
		case clientgcremoval.WriteRecord:
			sawWrite = sawWrite || rec.ok
		case clientgcremoval.RemoveWorktreeDir:
			sawDir = sawDir || rec.ok
		case clientgcremoval.DeleteBranch:
			sawBranch = sawBranch || rec.ok
		case clientgcremoval.RemoveIntent:
			sawIntent = sawIntent || rec.ok
		case clientgcremoval.RemoveRecord:
			sawRecord = sawRecord || rec.ok
		}
	}
	if !sawWrite || !sawDir || !sawBranch || !sawIntent || !sawRecord {
		t.Fatalf("missing 5-step events: write=%v dir=%v branch=%v intent=%v record=%v", sawWrite, sawDir, sawBranch, sawIntent, sawRecord)
	}
}

func TestClientGCRemovalKernelPowerLossCuts(t *testing.T) {
	t.Run("cut 1 dir present drops stale record keeping branch and intent", func(t *testing.T) {
		f := newGCFixture(t)
		f.card(gcTask, "working") // active card ensures main GC pass will not re-remove the worktree after stale record drops
		w := f.worktree(gcTask, 1)
		tip := gcGit(t, f.repo, "rev-parse", "refs/heads/"+w.Branch)
		record := writeRemovalRecordFixture(t, f, gcTask, w, tip)
		intent := filepath.Join(f.root, "worktree-intents", gcTask, "g1.json")

		// DryRun preserves the stale record.
		_ = f.run(true)
		if !exists(t, record) {
			t.Fatal("dry run dropped stale removal record")
		}

		// Real run drops the stale record while preserving dir, branch, and intent.
		_ = f.run(false)
		if exists(t, record) || !exists(t, w.Path) || !f.branchExists(w.Branch) || !exists(t, intent) {
			t.Fatal("stale record drop must remove only record and keep dir/branch/intent")
		}
	})

	t.Run("cut 2 dir gone registered pinned refused by DryRun and real run", func(t *testing.T) {
		f := newGCFixture(t)
		f.card(gcTask, "done")
		w := f.worktree(gcTask, 1)
		tip := gcGit(t, f.repo, "rev-parse", "refs/heads/"+w.Branch)
		// Lock worktree in Git so it is pinned (not prunable!), then remove directory to simulate crash.
		gcGit(t, f.repo, "worktree", "lock", "--reason", "pinned test", w.Path)
		if err := os.RemoveAll(w.Path); err != nil {
			t.Fatal(err)
		}
		record := writeRemovalRecordFixture(t, f, gcTask, w, tip)
		intent := filepath.Join(f.root, "worktree-intents", gcTask, "g1.json")

		for _, dryRun := range []bool{true, false} {
			res := f.run(dryRun)
			if !res.Incomplete() || !f.branchExists(w.Branch) || !exists(t, intent) || !exists(t, record) {
				t.Fatalf("dryRun=%v: pinned worktree must keep branch, intent, and record: %+v", dryRun, res)
			}
			if reason := keptReason(res.Worktrees, gcTask+"/g1"); !strings.HasPrefix(reason, config.Text("gc.client_still_registered", w.Path)) {
				t.Fatalf("dryRun=%v: unexpected kept reason %q", dryRun, reason)
			}
		}

		// Unlocking makes it prunable -> DryRun now allows read-only, real run prunes and converges!
		gcGit(t, f.repo, "worktree", "unlock", w.Path)
		dry := f.run(true)
		if dry.Incomplete() || !f.registered(w.Path) || !exists(t, record) || dry.Branches.Count != 1 {
			t.Fatalf("unlocked prunable dry run failed: %+v", dry)
		}
		real := f.run(false)
		if real.Incomplete() || f.registered(w.Path) || f.branchExists(w.Branch) || exists(t, intent) || exists(t, record) {
			t.Fatalf("unlocked prunable real run did not converge: %+v", real)
		}
	})

	t.Run("cut 3 moved branch preserved while intent and record still settle in order", func(t *testing.T) {
		f := newGCFixture(t)
		f.card(gcTask, "done")
		w := f.worktree(gcTask, 1)
		oldTip := gcGit(t, f.repo, "rev-parse", "refs/heads/"+w.Branch)
		newTip := f.commit(w, "moved commit\n")
		if newTip == oldTip {
			t.Fatal("commit did not advance branch")
		}
		gcGit(t, f.repo, "worktree", "remove", "--force", w.Path)
		record := writeRemovalRecordFixture(t, f, gcTask, w, oldTip)
		intent := filepath.Join(f.root, "worktree-intents", gcTask, "g1.json")

		res := f.run(false)
		if !f.branchExists(w.Branch) || exists(t, intent) || exists(t, record) {
			t.Fatalf("moved branch must stay while intent and record settle: %+v", res)
		}
		if reason := keptReason(res.Branches, w.Branch); reason != config.Text("gc.client_branch_moved", oldTip, newTip) {
			t.Fatalf("unexpected branch kept reason: %q", reason)
		}
	})

	t.Run("cut 4 branch already deleted settles intent then record", func(t *testing.T) {
		f := newGCFixture(t)
		f.card(gcTask, "done")
		w := f.worktree(gcTask, 1)
		tip := gcGit(t, f.repo, "rev-parse", "refs/heads/"+w.Branch)
		gcGit(t, f.repo, "worktree", "remove", "--force", w.Path)
		gcGit(t, f.repo, "branch", "-D", w.Branch)
		record := writeRemovalRecordFixture(t, f, gcTask, w, tip)
		intent := filepath.Join(f.root, "worktree-intents", gcTask, "g1.json")

		res := f.run(false)
		if res.Incomplete() || exists(t, intent) || exists(t, record) {
			t.Fatalf("cut 4 did not converge: %+v", res)
		}
	})

	t.Run("cut 5 intent already removed settles record directly", func(t *testing.T) {
		f := newGCFixture(t)
		f.card(gcTask, "done")
		w := f.worktree(gcTask, 1)
		tip := gcGit(t, f.repo, "rev-parse", "refs/heads/"+w.Branch)
		gcGit(t, f.repo, "worktree", "remove", "--force", w.Path)
		gcGit(t, f.repo, "branch", "-D", w.Branch)
		record := writeRemovalRecordFixture(t, f, gcTask, w, tip)
		intent := filepath.Join(f.root, "worktree-intents", gcTask, "g1.json")
		if err := os.Remove(intent); err != nil {
			t.Fatal(err)
		}

		res := f.run(false)
		if res.Incomplete() || exists(t, record) {
			t.Fatalf("cut 5 did not settle remaining record: %+v", res)
		}
	})

	t.Run("damaged record and held lock make zero writes", func(t *testing.T) {
		f := newGCFixture(t)
		f.card(gcTask, "done")
		w := f.worktree(gcTask, 1)
		tip := gcGit(t, f.repo, "rev-parse", "refs/heads/"+w.Branch)
		gcGit(t, f.repo, "worktree", "remove", "--force", w.Path)
		record := filepath.Join(f.root, "gc-removals", gcTask, "g1.json")
		if err := os.MkdirAll(filepath.Dir(record), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(record, []byte("{corrupt"), 0o600); err != nil {
			t.Fatal(err)
		}
		res := f.run(false)
		if !res.Incomplete() || !exists(t, record) || !f.branchExists(w.Branch) {
			t.Fatalf("damaged record must keep branch and record: %+v", res)
		}

		// Valid record but generation lock held -> zero writes.
		writeRemovalRecordFixture(t, f, gcTask, w, tip)
		lockPath := filepath.Join(credentialDir(f.s.Home, f.s.ServerURL, f.s.Info.ID, gcTask), "worktree-"+w.ExecutionID+".lock")
		unlock := holdClientLock(t, f.s.Home, lockPath)
		defer unlock()
		res = f.run(false)
		if !res.Incomplete() || !exists(t, record) || !f.branchExists(w.Branch) {
			t.Fatalf("held lock must keep branch and record: %+v", res)
		}
	})

	t.Run("intent removal failure keeps gc-removals record", func(t *testing.T) {
		if runtime.GOOS == "windows" || os.Geteuid() == 0 {
			t.Skip("requires non-root Unix directory permissions")
		}
		f := newGCFixture(t)
		f.card(gcTask, "done")
		w := f.worktree(gcTask, 1)
		tip := gcGit(t, f.repo, "rev-parse", "refs/heads/"+w.Branch)
		gcGit(t, f.repo, "worktree", "remove", "--force", w.Path)
		record := writeRemovalRecordFixture(t, f, gcTask, w, tip)
		intent := filepath.Join(f.root, "worktree-intents", gcTask, "g1.json")
		intentDir := filepath.Dir(intent)
		if err := os.Chmod(intentDir, 0o500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(intentDir, 0o700) })

		res := f.run(false)
		if !res.Incomplete() || !exists(t, intent) || !exists(t, record) {
			t.Fatalf("intent removal failure must keep gc-removals record: %+v", res)
		}
		// Restore permission and converge on next run.
		if err := os.Chmod(intentDir, 0o700); err != nil {
			t.Fatal(err)
		}
		res = f.run(false)
		if res.Incomplete() || exists(t, intent) || exists(t, record) {
			t.Fatalf("retry after restoring intent dir failed: %+v", res)
		}
	})
}

func holdClientLock(t *testing.T, root, path string) func() {
	t.Helper()
	if err := kfs.EnsurePrivateDirectory(root, filepath.Dir(path), true); err != nil {
		t.Fatal(err)
	}
	file, err := kfs.OpenLockFile(root, path)
	if err != nil {
		t.Fatal(err)
	}
	lock, err := kfs.LockExclusive(file)
	if err != nil {
		_ = file.Close()
		t.Fatal(err)
	}
	return func() {
		_ = lock.Unlock()
		_ = file.Close()
	}
}

func TestClientGCRemovalKernelGuardNegativeControls(t *testing.T) {
	t.Run("mutating UnregisterDryRunCheck to accept pinned alters DryRun refusal", func(t *testing.T) {
		f := newGCFixture(t)
		f.card(gcTask, "done")
		w := f.worktree(gcTask, 1)
		tip := gcGit(t, f.repo, "rev-parse", "refs/heads/"+w.Branch)
		gcGit(t, f.repo, "worktree", "lock", "--reason", "negctrl", w.Path)
		if err := os.RemoveAll(w.Path); err != nil {
			t.Fatal(err)
		}
		writeRemovalRecordFixture(t, f, gcTask, w, tip)

		// Verify pinned is rejected on baseline DryRun.
		if res := f.run(true); !res.Incomplete() {
			t.Fatalf("baseline must refuse pinned worktree in DryRun: %+v", res)
		}
		// Mutate UnregisterDryRunCheck to refuse even when prunable -> flips prunable DryRun!
		gcGit(t, f.repo, "worktree", "unlock", w.Path)
		prev := clientGCRemovalStepFunc
		clientGCRemovalStepFunc = func(s clientgcremoval.State, e clientgcremoval.Event, p clientgcremoval.Params) (clientgcremoval.State, bool) {
			if _, ok := e.(clientgcremoval.UnregisterDryRunCheck); ok {
				return s, false
			}
			return prev(s, e, p)
		}
		defer func() { clientGCRemovalStepFunc = prev }()

		if res := f.run(true); !res.Incomplete() {
			t.Fatalf("negative control failed: mutating UnregisterDryRunCheck did not alter DryRun outcome: %+v", res)
		}
	})

	t.Run("mutating RemoveRecord guard to refuse keeps record after intent goes", func(t *testing.T) {
		f := newGCFixture(t)
		f.card(gcTask, "done")
		w := f.worktree(gcTask, 1)
		tip := gcGit(t, f.repo, "rev-parse", "refs/heads/"+w.Branch)
		gcGit(t, f.repo, "worktree", "remove", "--force", w.Path)
		gcGit(t, f.repo, "branch", "-D", w.Branch)
		record := writeRemovalRecordFixture(t, f, gcTask, w, tip)
		intent := filepath.Join(f.root, "worktree-intents", gcTask, "g1.json")

		prev := clientGCRemovalStepFunc
		clientGCRemovalStepFunc = func(s clientgcremoval.State, e clientgcremoval.Event, p clientgcremoval.Params) (clientgcremoval.State, bool) {
			if _, ok := e.(clientgcremoval.RemoveRecord); ok {
				return s, false
			}
			return prev(s, e, p)
		}
		defer func() { clientGCRemovalStepFunc = prev }()

		_ = f.run(false)
		if exists(t, intent) || !exists(t, record) {
			t.Fatal("negative control failed: mutating RemoveRecord did not stop record removal")
		}
	})

	t.Run("mutating PreflightResume to refuse blocks stale record drop", func(t *testing.T) {
		f := newGCFixture(t)
		f.card(gcTask, "working")
		w := f.worktree(gcTask, 1)
		tip := gcGit(t, f.repo, "rev-parse", "refs/heads/"+w.Branch)
		record := writeRemovalRecordFixture(t, f, gcTask, w, tip)

		prev := clientGCRemovalStepFunc
		clientGCRemovalStepFunc = func(s clientgcremoval.State, e clientgcremoval.Event, p clientgcremoval.Params) (clientgcremoval.State, bool) {
			if _, ok := e.(clientgcremoval.PreflightResume); ok {
				return s, false
			}
			return prev(s, e, p)
		}
		defer func() { clientGCRemovalStepFunc = prev }()

		_ = f.run(false)
		if !exists(t, record) {
			t.Fatal("negative control failed: mutating PreflightResume did not block stale record drop")
		}
	})
}
