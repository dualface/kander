//go:build unix

package board

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
	"golang.org/x/sys/unix"
)

// A special file under a name a review producer writes is kept and reported.
func TestCompactionReportsASpecialFileUnderAKnownName(t *testing.T) {
	root, id, run := compactionBoard(t, "compact-fifo")
	path := filepath.Join(transactionSnapshot(t, root, id).Entry.Path, "reviews", run.RunID, "manifest.json")
	testassert.NoErr(t, os.Remove(path))
	testassert.NoErr(t, syscall.Mkfifo(path, 0o600))
	report := compact(t, root, false)
	requireExists(t, path, true)
	testassert.True(t, slices.ContainsFunc(report.Warnings, func(w string) bool { return strings.HasPrefix(w, path+": ") }), "%s not reported: %v", path, report.Warnings)
}

// A FIFO in place of a compaction receipt fails archive pruning at once: the
// FIFO is kept, and the board lock is free again.
func TestArchivePruneRefusesAFIFOReceiptWithoutBlocking(t *testing.T) {
	root, id, run := compactionBoard(t, "compact-fifo-receipt")
	compact(t, root, false)
	receipt := compactionReceiptPath(root, run.RunID)
	testassert.NoErr(t, os.Remove(receipt))
	testassert.NoErr(t, syscall.Mkfifo(receipt, 0o600))
	relocateCards(t, root, "archived", id)
	done := make(chan error, 1)
	go func() {
		_, err := PruneArchived(root)
		done <- err
	}()
	select {
	case err := <-done:
		testassert.Err(t, err, "prune accepted a FIFO receipt")
	case <-time.After(10 * time.Second):
		t.Fatal("prune blocked on a FIFO receipt")
	}
	requireExists(t, receipt, true)
	requireExists(t, reviewPath(root, "runs", run.RunID, "run.json"), true)
	locks, err := acquire(root, LockScope{ExclusiveBoard: true})
	testassert.NoErr(t, err)
	testassert.NoErr(t, locks.close())
	testassert.Err(t, testassert.ErrOf(ReviewRunCompacted(root, run.RunID)), "a FIFO receipt read as a receipt")
}

func TestBoardRootOverrideAfterCWDDeletion(t *testing.T) {
	if os.Getenv("KANDER_DELETED_CWD_CHILD") == "1" {
		dir := os.Getenv("KANDER_DELETED_CWD_DIR")
		testassert.NoErr(t, os.Chdir(dir))
		testassert.NoErr(t, os.Remove(dir))
		testassert.ErrIs(t, testassert.ErrOf(os.Stat(dir)), os.ErrNotExist, "current directory was not removed")
		// Linux loses getcwd after unlink. Darwin may retain the last path;
		// the explicit board override must succeed in both cases.
		if _, err := os.Getwd(); runtime.GOOS == "linux" && err == nil {
			t.Fatal("cwd still available")
		}
		got, err := BoardRoot()
		testassert.False(t, err != nil || got != os.Getenv(EnvBoardDir), "%q %v", got, err)
		return
	}
	root := tempBoard(t)
	cmd := exec.Command(os.Args[0], "-test.run=^TestBoardRootOverrideAfterCWDDeletion$")
	cmd.Env = append(os.Environ(), "KANDER_DELETED_CWD_CHILD=1", "KANDER_DELETED_CWD_DIR="+t.TempDir(), EnvBoardDir+"="+root)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
}

// backUp copies the receipt of run to its backup; with move it also removes
// the receipt, the state an interrupted round leaves.
func (f *backupFixture) backUp(t *testing.T, run ReviewRun, move bool) {
	t.Helper()
	receipt := compactionReceiptPath(f.root, run.RunID)
	data, err := os.ReadFile(receipt)
	testassert.NoErr(t, err)
	testassert.NoErr(t, ensurePruneDir(f.root, "compaction-backups"))
	testassert.NoErr(t, os.WriteFile(compactionBackupPath(f.root, run.RunID), data, 0o600))
	if move {
		testassert.NoErr(t, os.Remove(receipt))
	}
}

// readOnlyDir makes dir readable but not writable until the test ends or
// restore runs.
func readOnlyDir(t *testing.T, dir string) (restore func()) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions, so a backup could still be removed")
	}
	testassert.NoErr(t, os.Chmod(dir, 0o500))
	restore = func() {
		testassert.NoErr(t, os.Chmod(dir, 0o700))
	}
	t.Cleanup(restore)
	return restore
}

func backupDir(root string) string {
	return filepath.Dir(compactionBackupPath(root, "x"))
}

func pruneWithin(t *testing.T, root string, bound time.Duration) (PruneReport, error) {
	t.Helper()
	type result struct {
		report PruneReport
		err    error
	}
	done := make(chan result, 1)
	go func() {
		report, err := PruneArchived(root)
		done <- result{report, err}
	}()
	select {
	case r := <-done:
		return r.report, r.err
	case <-time.After(bound):
		t.Fatal("prune blocked past the bound")
		return PruneReport{}, nil
	}
}

// A FIFO in place of a compaction backup fails the round at once: the run,
// its receipt and the FIFO stay, and the board lock is free again.
func TestArchivePruneRefusesAFIFOBackupWithoutBlocking(t *testing.T) {
	f := &backupFixture{root: tempBoard(t)}
	run := f.compactedRun(t, "backup-fifo")
	f.archive(t)
	backup := compactionBackupPath(f.root, run.RunID)
	testassert.NoErr(t, ensurePruneDir(f.root, "compaction-backups"))
	testassert.NoErr(t, syscall.Mkfifo(backup, 0o600))
	testassert.ErrContains(t, testassert.ErrOf(pruneWithin(t, f.root, 2*time.Second)), backup, "prune accepted a FIFO backup")
	requireExists(t, reviewPath(f.root, "runs", run.RunID, "run.json"), true)
	requireReceipt(t, f.root, run)
	var st syscall.Stat_t
	if err := syscall.Lstat(backup, &st); err != nil || st.Mode&syscall.S_IFMT != syscall.S_IFIFO {
		t.Fatalf("the FIFO backup did not stay: %v", err)
	}
	testassert.Err(t, testassert.ErrOf(pruneWithin(t, f.root, 2*time.Second)), "the second round accepted the FIFO backup")
}

// A backup that cannot be removed keeps only its own run: an unrelated batch
// goes in the same round, and once the backup can go, so does the run.
func TestArchivePruneKeepsOnlyTheRunOfAStuckBackup(t *testing.T) {
	f := &backupFixture{root: tempBoard(t)}
	a := f.compactedRun(t, "backup-stuck-a")
	b := f.settledRun(t, "backup-stuck-b")
	f.archive(t)
	f.backUp(t, a, true)
	restore := readOnlyDir(t, backupDir(f.root))
	backup := compactionBackupPath(f.root, a.RunID)

	report, err := PruneArchived(f.root)
	testassert.ErrContains(t, err, backup, "want the error of %s", backup)
	testassert.True(t, slices.Equal(report.Runs, []string{b.RunID}), "pruned runs %v, want only %s", report.Runs, b.RunID)
	requireRunPruned(t, f.root, b, true)
	requireRunPruned(t, f.root, a, false)
	requireReceipt(t, f.root, a)

	restore()
	report, err = PruneArchived(f.root)
	testassert.False(t, err != nil || !slices.Equal(report.Runs, []string{a.RunID}), "retry: %+v %v", report, err)
	requireExists(t, backup, false)
	requireRunPruned(t, f.root, a, true)
	requirePrunedCheck(t, f.root, f.cards...)
}

// The backup of a run that is gone and cannot be removed is reported, and an
// unrelated batch still goes.
func TestArchivePruneReportsTheStuckBackupOfAGoneRun(t *testing.T) {
	f := &backupFixture{root: tempBoard(t)}
	b := f.settledRun(t, "backup-gone-b")
	f.archive(t)
	gone := "backup-gone-a-run"
	testassert.NoErr(t, ensurePruneDir(f.root, "compaction-backups"))
	backup := compactionBackupPath(f.root, gone)
	testassert.NoErr(t, os.WriteFile(backup, []byte("{}\n"), 0o600))
	readOnlyDir(t, backupDir(f.root))

	report, err := PruneArchived(f.root)
	testassert.ErrContains(t, err, backup, "want the error of %s", backup)
	testassert.True(t, slices.Equal(report.Runs, []string{b.RunID}), "pruned runs %v, want only %s", report.Runs, b.RunID)
	requireRunPruned(t, f.root, b, true)
	requireExists(t, backup, true)
}

// A run kept for its backup stays kept when the receipt loop keeps another
// run and plans again. A's backup cannot be removed; C's receipt cannot be
// removed (compactions/ is read-only; ensurePruneDir makes the backup
// directory writable again before C's backup is written).
func TestArchivePruneKeepsBackupStuckRunsWhenPlanningAgain(t *testing.T) {
	f := &backupFixture{root: tempBoard(t)}
	a := f.compactedRun(t, "backup-replan-a")
	c := f.compactedRun(t, "backup-replan-c")
	testassert.NotEq(t, a.BatchID, c.BatchID, "A and C must be in different batches")
	f.archive(t)
	f.backUp(t, a, false)
	readOnlyDir(t, backupDir(f.root))
	readOnlyDir(t, filepath.Dir(compactionReceiptPath(f.root, c.RunID)))

	report, err := PruneArchived(f.root)
	testassert.False(t, err == nil || !strings.Contains(err.Error(), compactionBackupPath(f.root, a.RunID)) || !strings.Contains(err.Error(), compactionReceiptPath(f.root, c.RunID)), "want the errors of A's backup and C's receipt, got %v", err)
	testassert.Eq(t, len(report.Runs), 0, "pruned runs %v, want none", report.Runs)
	for _, run := range []ReviewRun{a, c} {
		requireRunPruned(t, f.root, run, false)
		requireReceipt(t, f.root, run)
	}
}

// A run kept for its backup whose run.json planning cannot read could still
// exist, so the round removes nothing: its batch, closure and plan stay. Once
// it reads again, the next round removes everything.
func TestArchivePruneRemovesNothingWhileAStuckRunIsUnreadable(t *testing.T) {
	f := &backupFixture{root: tempBoard(t)}
	a := f.compactedRun(t, "backup-unread-a")
	b := f.settledRun(t, "backup-unread-b")
	f.archive(t)
	f.backUp(t, a, true)
	if os.Geteuid() == 0 {
		t.Skip("root reads a run.json without read permission")
	}
	runFile := reviewPath(f.root, "runs", a.RunID, "run.json")
	testassert.NoErr(t, os.Chmod(runFile, 0))
	t.Cleanup(func() { _ = os.Chmod(runFile, 0o600) })

	report, err := PruneArchived(f.root)
	testassert.ErrContains(t, err, a.RunID, "want the error of %s", a.RunID)
	testassert.False(t, len(report.Runs) != 0 || len(report.Batches) != 0 || len(report.Plans) != 0, "pruned %+v while a stuck run was unreadable", report)
	for _, run := range []ReviewRun{a, b} {
		requireRunPruned(t, f.root, run, false)
		requireExists(t, reviewPath(f.root, "closures", run.BatchID+".json"), true)
	}
	requireExists(t, compactionBackupPath(f.root, a.RunID), true)
	testassert.NoErr(t, os.Chmod(runFile, 0o600))
	report, err = PruneArchived(f.root)
	testassert.False(t, err != nil || !slices.Equal(report.Runs, []string{a.RunID, b.RunID}), "retry: %+v %v", report, err)
	requireExists(t, compactionBackupPath(f.root, a.RunID), false)
	requirePrunedCheck(t, f.root, f.cards...)
}

// Check reads each receipt by path, so a backup directory it cannot open
// costs no compaction line of a run whose receipt reads, and check still
// prints its output.
func TestCompactedReviewRunsIgnoresAnUnreadableBackupDirectory(t *testing.T) {
	root, id, run := compactionBoard(t, "compact-unlisted")
	compact(t, root, false)
	testassert.NoErr(t, ensurePruneDir(root, "compaction-backups"))
	if os.Geteuid() == 0 {
		t.Skip("root opens a directory without permissions")
	}
	testassert.NoErr(t, os.Chmod(backupDir(root), 0))
	t.Cleanup(func() { _ = os.Chmod(backupDir(root), 0o700) })
	compacted, err := CompactedReviewRuns(root, []string{id})
	testassert.False(t, err != nil || !slices.Equal(compacted[id], []string{run.RunID}), "compacted runs %v %v, want %s", compacted, err, run.RunID)
	_, stdout, _, err := CheckBoard(root, []string{id}, false)
	if marker := config.Text("board.check_review_compacted", id, run.RunID); err != nil || !strings.Contains(stdout, marker+"\n") {
		t.Fatalf("check output %q %v lacks %q", stdout, err, marker)
	}
}

// A symlink in place of a backup is listed as a link and never followed: only
// its run stays, the link and its target are left alone, and an unrelated
// batch still goes.
func TestArchivePruneKeepsOnlyTheRunOfASymlinkBackup(t *testing.T) {
	f := &backupFixture{root: tempBoard(t)}
	a := f.compactedRun(t, "backup-link-a")
	b := f.settledRun(t, "backup-link-b")
	f.archive(t)
	target := filepath.Join(t.TempDir(), "target.json")
	testassert.NoErr(t, os.WriteFile(target, []byte("outside\n"), 0o600))
	testassert.NoErr(t, ensurePruneDir(f.root, "compaction-backups"))
	backup := compactionBackupPath(f.root, a.RunID)
	testassert.NoErr(t, os.Symlink(target, backup))

	report, err := PruneArchived(f.root)
	testassert.ErrContains(t, err, backup, "want the error of %s", backup)
	testassert.True(t, slices.Equal(report.Runs, []string{b.RunID}), "pruned runs %v, want only %s", report.Runs, b.RunID)
	requireRunPruned(t, f.root, b, true)
	requireRunPruned(t, f.root, a, false)
	requireReceipt(t, f.root, a)
	if link, err := os.Readlink(backup); err != nil || link != target {
		t.Fatalf("the symlink backup changed: %q %v", link, err)
	}
	testassert.Eq(t, testkit.ReadFile(t, target), "outside\n")
}

// An entry of runs/ that fails its listing costs check one diagnostic, never
// its summary or the compaction lines it can still find through the receipts.
func TestCheckKeepsItsOutputWhenRunsCannotBeListed(t *testing.T) {
	root, id, run := compactionBoard(t, "compact-runs-link")
	compact(t, root, false)
	testassert.NoErr(t, os.Symlink(t.TempDir(), reviewPath(root, "runs", "zz-link")))
	code, stdout, stderr, err := CheckBoard(root, []string{id}, false)
	testassert.False(t, err != nil || code != 1 || len(stderr) == 0, "check: %d %q %v %v", code, stdout, stderr, err)
	if marker := config.Text("board.check_review_compacted", id, run.RunID); !strings.Contains(stdout, marker+"\n") {
		t.Fatalf("check output %q lacks %q", stdout, marker)
	}
	testassert.True(t, slices.ContainsFunc(stderr, func(line string) bool { return strings.Contains(line, "zz-link") }), "check diagnostics %v do not name the link", stderr)
}

// A top-level symlink already fails the directory listing, so a FIFO covers
// the refusal of a listed non-regular entry beside run.json.
func TestRemovePathRefusesTopLevelSpecialFile(t *testing.T) {
	requireRemovePathRefuses(t, func(dir string) error {
		return unix.Mkfifo(filepath.Join(dir, "fifo"), 0o600)
	})
}
