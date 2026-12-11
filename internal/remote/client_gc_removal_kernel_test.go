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

func projectClientGCRemovalDisk(t *testing.T, f *gcFixture, task string, w ExecutionWorktree, recordedTip string) clientgcremoval.State {
	t.Helper()
	dirStatus := clientgcremoval.DirStatusGone
	if exists(t, w.Path) {
		dirStatus = clientgcremoval.DirStatusPresent
	}
	listing := gcGit(t, f.repo, "worktree", "list", "--porcelain", "-z")
	registered, prunable := false, false
	for line := range strings.SplitSeq(listing, "\x00") {
		switch {
		case strings.HasPrefix(line, "worktree "):
			if registered {
				break
			}
			registered = filepath.Clean(strings.TrimPrefix(line, "worktree ")) == filepath.Clean(w.Path)
		case registered && (line == "prunable" || strings.HasPrefix(line, "prunable ")):
			prunable = true
		}
	}
	regStatus := clientGCRemovalRegStatus(registered, prunable)
	if dirStatus == clientgcremoval.DirStatusPresent && registered {
		regStatus = clientgcremoval.RegStatusRegistered
	}
	current := strings.TrimSpace(gcGit(t, f.repo, "for-each-ref", "--format=%(objectname)", "refs/heads/"+w.Branch))
	var branchStatus clientgcremoval.BranchStatus
	switch {
	case current == "":
		branchStatus = clientgcremoval.BranchStatusGone
	case current != recordedTip:
		branchStatus = clientgcremoval.BranchStatusMoved
	default:
		branchStatus = clientgcremoval.BranchStatusMatchesTip
	}
	intent := filepath.Join(f.root, "worktree-intents", task, "g1.json")
	record := filepath.Join(f.root, "gc-removals", task, "g1.json")
	return clientgcremoval.State{
		Dir:           dirStatus,
		Reg:           regStatus,
		Branch:        branchStatus,
		IntentPresent: exists(t, intent),
		RecordPresent: exists(t, record),
	}
}

func TestClientGCRemovalKernelRefinementFiveStepNormalPath(t *testing.T) {
	f := newGCFixture(t)
	f.card(gcTask, "done")
	w := f.worktree(gcTask, 1)
	tip := gcGit(t, f.repo, "rev-parse", "refs/heads/"+w.Branch)
	intent := filepath.Join(f.root, "worktree-intents", gcTask, "g1.json")
	record := filepath.Join(f.root, "gc-removals", gcTask, "g1.json")

	if got := projectClientGCRemovalDisk(t, f, gcTask, w, tip); got != clientgcremoval.Initial(clientGCRemovalParams) {
		t.Fatalf("initial disk+Git projection %+v != Initial %+v", got, clientgcremoval.Initial(clientGCRemovalParams))
	}
	steps := recordClientGCSteps(t)
	res := f.run(false)
	if res.Incomplete() || exists(t, w.Path) || f.registered(w.Path) || f.branchExists(w.Branch) || exists(t, intent) || exists(t, record) {
		t.Fatalf("normal 5-step removal did not converge: %+v", res)
	}
	endProj := projectClientGCRemovalDisk(t, f, gcTask, w, tip)
	if !clientgcremoval.IsConverged(endProj, clientGCRemovalParams) {
		t.Fatalf("end disk+Git projection did not converge: %+v", endProj)
	}
	var sawWrite, sawDir, sawBranch, sawIntent, sawRecord bool
	var lastAfter clientgcremoval.State
	for _, rec := range *steps {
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
		if rec.ok {
			lastAfter = rec.after
		}
	}
	if !sawWrite || !sawDir || !sawBranch || !sawIntent || !sawRecord {
		t.Fatalf("missing 5-step events: write=%v dir=%v branch=%v intent=%v record=%v", sawWrite, sawDir, sawBranch, sawIntent, sawRecord)
	}
	if lastAfter != endProj {
		t.Fatalf("final kernel state %+v != real disk+Git projection %+v", lastAfter, endProj)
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

		wantPinned := clientgcremoval.State{
			Dir: clientgcremoval.DirStatusGone, Reg: clientgcremoval.RegStatusPinned,
			Branch: clientgcremoval.BranchStatusMatchesTip, IntentPresent: true, RecordPresent: true,
		}
		if got := projectClientGCRemovalDisk(t, f, gcTask, w, tip); got != wantPinned {
			t.Fatalf("pinned cut projection = %+v, want %+v", got, wantPinned)
		}
		steps := recordClientGCSteps(t)
		for _, dryRun := range []bool{true, false} {
			*steps = nil
			res := f.run(dryRun)
			if !res.Incomplete() || !f.branchExists(w.Branch) || !exists(t, intent) || !exists(t, record) {
				t.Fatalf("dryRun=%v: pinned worktree must keep branch, intent, and record: %+v", dryRun, res)
			}
			if reason := keptReason(res.Worktrees, gcTask+"/g1"); !strings.HasPrefix(reason, config.Text("gc.client_still_registered", w.Path)) {
				t.Fatalf("dryRun=%v: unexpected kept reason %q", dryRun, reason)
			}
			if got := projectClientGCRemovalDisk(t, f, gcTask, w, tip); got != wantPinned {
				t.Fatalf("dryRun=%v: pinned projection changed unexpectedly to %+v", dryRun, got)
			}
			for _, rec := range *steps {
				if _, isPrune := rec.event.(clientgcremoval.PruneRegistration); isPrune && rec.ok {
					t.Fatalf("dryRun=%v: PruneRegistration must refuse pinned state, got %+v", dryRun, rec)
				}
			}
		}

		// Unlocking (external unlockRegistration) makes it prunable -> DryRun allows read-only, real run prunes and converges!
		gcGit(t, f.repo, "worktree", "unlock", w.Path)
		wantPrunable := wantPinned
		wantPrunable.Reg = clientgcremoval.RegStatusPrunable
		if got := projectClientGCRemovalDisk(t, f, gcTask, w, tip); got != wantPrunable {
			t.Fatalf("post-unlock projection = %+v, want %+v", got, wantPrunable)
		}
		dry := f.run(true)
		if dry.Incomplete() || !f.registered(w.Path) || !exists(t, record) || dry.Branches.Count != 1 {
			t.Fatalf("unlocked prunable dry run failed: %+v", dry)
		}
		real := f.run(false)
		if real.Incomplete() || f.registered(w.Path) || f.branchExists(w.Branch) || exists(t, intent) || exists(t, record) {
			t.Fatalf("unlocked prunable real run did not converge: %+v", real)
		}
		if got := projectClientGCRemovalDisk(t, f, gcTask, w, tip); !clientgcremoval.IsConverged(got, clientGCRemovalParams) {
			t.Fatalf("post-unlock converged projection = %+v", got)
		}
	})

	t.Run("cut 2b transient git worktree prune failure keeps prunable state and retries without unlock", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("shell git wrapper test requires POSIX sh")
		}
		f := newGCFixture(t)
		f.card(gcTask, "done")
		w := f.worktree(gcTask, 1)
		tip := gcGit(t, f.repo, "rev-parse", "refs/heads/"+w.Branch)
		origPath := os.Getenv("PATH")
		wrapGit(t, gcRemoveLeavesRegistration)

		steps := recordClientGCSteps(t)
		res := f.run(false)
		if !res.Incomplete() || exists(t, w.Path) || !f.registered(w.Path) || !f.branchExists(w.Branch) {
			t.Fatalf("transient prune failure must keep registration and branch: %+v", res)
		}
		// Both kernel post-step state AND real Git+disk restart projection must be RegStatusPrunable (NOT Pinned!).
		wantPrunable := clientgcremoval.State{
			Dir: clientgcremoval.DirStatusGone, Reg: clientgcremoval.RegStatusPrunable,
			Branch: clientgcremoval.BranchStatusMatchesTip, IntentPresent: true, RecordPresent: true,
		}
		if got := projectClientGCRemovalDisk(t, f, gcTask, w, tip); got != wantPrunable {
			t.Fatalf("post-failure disk+Git projection = %+v, want %+v", got, wantPrunable)
		}
		var sawPruneStayedPrunable bool
		for _, rec := range *steps {
			if ev, ok := rec.event.(clientgcremoval.PruneRegistration); ok && ev.StillRegistered && ev.StillPrunable && rec.ok {
				if rec.after.Reg != clientgcremoval.RegStatusPrunable {
					t.Fatalf("transient prune failure must keep kernel Reg=Prunable, got %+v", rec.after)
				}
				sawPruneStayedPrunable = true
			}
		}
		if !sawPruneStayedPrunable {
			t.Fatalf("expected PruneRegistration(StillRegistered=true,StillPrunable=true) keeping Prunable, steps=%+v", *steps)
		}

		// Restore real Git: NO unlock needed — DryRun passes read-only and real run converges directly!
		t.Setenv("PATH", origPath)
		dry := f.run(true)
		if dry.Incomplete() || dry.Branches.Count != 1 {
			t.Fatalf("dry run on still-prunable entry failed: %+v", dry)
		}
		real := f.run(false)
		if real.Incomplete() || f.registered(w.Path) || f.branchExists(w.Branch) {
			t.Fatalf("direct retry without unlock did not converge: %+v", real)
		}
		if got := projectClientGCRemovalDisk(t, f, gcTask, w, tip); !clientgcremoval.IsConverged(got, clientGCRemovalParams) {
			t.Fatalf("converged projection after retry = %+v", got)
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

	t.Run("cut 4 branch already deleted settles intent then record via ObserveBranchGone", func(t *testing.T) {
		f := newGCFixture(t)
		f.card(gcTask, "done")
		w := f.worktree(gcTask, 1)
		tip := gcGit(t, f.repo, "rev-parse", "refs/heads/"+w.Branch)
		gcGit(t, f.repo, "worktree", "remove", "--force", w.Path)
		gcGit(t, f.repo, "branch", "-D", w.Branch)
		record := writeRemovalRecordFixture(t, f, gcTask, w, tip)
		intent := filepath.Join(f.root, "worktree-intents", gcTask, "g1.json")

		wantCut4 := clientgcremoval.State{
			Dir: clientgcremoval.DirStatusGone, Reg: clientgcremoval.RegStatusUnregistered,
			Branch: clientgcremoval.BranchStatusGone, IntentPresent: true, RecordPresent: true,
		}
		if got := projectClientGCRemovalDisk(t, f, gcTask, w, tip); got != wantCut4 {
			t.Fatalf("cut 4 disk+Git projection = %+v, want %+v", got, wantCut4)
		}
		steps := recordClientGCSteps(t)
		res := f.run(false)
		if res.Incomplete() || exists(t, intent) || exists(t, record) {
			t.Fatalf("cut 4 did not converge: %+v", res)
		}
		var sawObsBranch bool
		for _, rec := range *steps {
			if _, ok := rec.event.(clientgcremoval.ObserveBranchGone); ok && rec.ok {
				sawObsBranch = true
			}
		}
		if !sawObsBranch {
			t.Fatalf("cut 4 must project missing branch via ObserveBranchGone, steps=%+v", *steps)
		}
		if got := projectClientGCRemovalDisk(t, f, gcTask, w, tip); !clientgcremoval.IsConverged(got, clientGCRemovalParams) {
			t.Fatalf("cut 4 final projection did not converge: %+v", got)
		}
	})

	t.Run("cut 5 intent already removed settles record directly via ObserveIntentGone", func(t *testing.T) {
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

		wantCut5 := clientgcremoval.State{
			Dir: clientgcremoval.DirStatusGone, Reg: clientgcremoval.RegStatusUnregistered,
			Branch: clientgcremoval.BranchStatusGone, IntentPresent: false, RecordPresent: true,
		}
		if got := projectClientGCRemovalDisk(t, f, gcTask, w, tip); got != wantCut5 {
			t.Fatalf("cut 5 disk+Git projection = %+v, want %+v", got, wantCut5)
		}
		steps := recordClientGCSteps(t)
		res := f.run(false)
		if res.Incomplete() || exists(t, record) {
			t.Fatalf("cut 5 did not settle remaining record: %+v", res)
		}
		var sawObsBranch, sawObsIntent bool
		for _, rec := range *steps {
			switch rec.event.(type) {
			case clientgcremoval.ObserveBranchGone:
				sawObsBranch = sawObsBranch || rec.ok
			case clientgcremoval.ObserveIntentGone:
				sawObsIntent = sawObsIntent || rec.ok
			}
		}
		if !sawObsBranch || !sawObsIntent {
			t.Fatalf("cut 5 must project via ObserveBranchGone and ObserveIntentGone: branch=%v intent=%v", sawObsBranch, sawObsIntent)
		}
		if got := projectClientGCRemovalDisk(t, f, gcTask, w, tip); !clientgcremoval.IsConverged(got, clientGCRemovalParams) {
			t.Fatalf("cut 5 final projection did not converge: %+v", got)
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

	t.Run("mutating PruneRegistration to accept pinned invokes git worktree prune on locked entry", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("shell git wrapper test requires POSIX sh")
		}
		f := newGCFixture(t)
		f.card(gcTask, "done")
		w := f.worktree(gcTask, 1)
		tip := gcGit(t, f.repo, "rev-parse", "refs/heads/"+w.Branch)
		gcGit(t, f.repo, "worktree", "lock", "--reason", "neg-pinned", w.Path)
		if err := os.RemoveAll(w.Path); err != nil {
			t.Fatal(err)
		}
		writeRemovalRecordFixture(t, f, gcTask, w, tip)

		prunes := filepath.Join(t.TempDir(), "prunes.log")
		wrapGit(t, `case "$*" in *"worktree prune"*) echo prune >> '`+prunes+`';; esac
exec "$real" "$@"
`)
		// Baseline refuses PruneRegistration on pinned without invoking git worktree prune.
		_ = f.run(false)
		if exists(t, prunes) {
			t.Fatal("baseline must not invoke git worktree prune on a pinned worktree")
		}
		// Mutate PruneRegistration to allow pinned -> git worktree prune is actually called!
		prev := clientGCRemovalStepFunc
		clientGCRemovalStepFunc = func(s clientgcremoval.State, e clientgcremoval.Event, p clientgcremoval.Params) (clientgcremoval.State, bool) {
			if _, ok := e.(clientgcremoval.PruneRegistration); ok && s.Reg == clientgcremoval.RegStatusPinned {
				return s, true
			}
			return prev(s, e, p)
		}
		defer func() { clientGCRemovalStepFunc = prev }()

		_ = f.run(false)
		if !exists(t, prunes) {
			t.Fatal("negative control failed: mutating PruneRegistration on pinned did not invoke git worktree prune")
		}
	})
}
