package board

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/config"
	kfs "github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/testassert"
)

// compactionMarker is in every file compaction removes, so a test can look
// for those bytes anywhere else on the board.
const compactionMarker = "compaction-marker-7f3a"

// settledCompactionRun publishes a run with every artifact in its own planned
// batch and closes the batch; the member cards stay where they are.
func settledCompactionRun(t *testing.T, root, runID string, ids ...string) ReviewRun {
	t.Helper()
	batch := runID + "-batch"
	p := ReviewPlan{Schema: 1, Sealed: true, PlanID: "plan-" + runID, Author: "coordinator", Basis: "compaction fixture", CWD: "/repo", ReportLanguage: "en", TaskIDs: ids, Batches: []ReviewPlanBatch{{BatchID: batch, TaskIDs: ids, Base: strings.Repeat("a", 40), TargetCommit: strings.Repeat("b", 40), Requirements: archiveRequirements()}}}
	testassert.NoErr(t, CreateReviewPlan(root, p))
	input := archiveInput(ids, runID, "PMQA")
	input.BatchID = batch
	run, _, err := PrepareReviewRun(root, input, nil, nil, archiveOriginals(), "test")
	testassert.NoErr(t, err)
	for _, name := range []string{"prompt.txt", "review-contract.md", "evidence.txt"} {
		if err = StoreReviewArtifact(root, runID, name, []byte(name+" "+compactionMarker+"\n")); err != nil {
			t.Fatal(err)
		}
	}
	staging, err := ReviewStaging(root, runID)
	testassert.NoErr(t, err)
	for _, name := range []string{"output.raw", "stdout.log", "error.log"} {
		if err = os.WriteFile(filepath.Join(staging, name), []byte(name+" "+compactionMarker+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	run.LaunchStatus, run.ExecutionStatus = "started", "ok"
	if run, err = FinalizeReviewRun(root, run, structuredReport(emptyFindings())); err != nil {
		t.Fatal(err)
	}
	run = publishRun(t, root, runID)
	assignGate(t, root, run, map[string][]string{})
	v, err := ReadReviewBatchView(root, batch)
	testassert.NoErr(t, err)
	r := ReviewCloseRequest{BatchID: batch, ExpectedRevision: v.Batch.Revision, ViewHash: ReviewViewDigest(v), Author: "coordinator", Roles: map[string]ReviewRoleConclusion{"PMQA": passRole(run)}}
	edges, _, err := ReviewClosureEdges(v, r)
	testassert.NoErr(t, err)
	testassert.NoErr(t, testassert.ErrOf(CloseReviewBatch(root, r, ReviewGitEvidence{CWD: "/repo", Head: v.Batch.TargetCommit, VerifiedAt: time.Now().UTC().Format(time.RFC3339Nano), Edges: edges})))
	return run
}

func relocateCards(t *testing.T, root, state string, ids ...string) {
	t.Helper()
	err := WithTransaction(root, LockScope{Tasks: ids, ExclusiveBoard: true}, func(tx *Transaction) error {
		for _, id := range ids {
			if err := tx.Relocate(id, state); err != nil {
				return err
			}
		}
		return nil
	})
	testassert.NoErr(t, err)
}

// compactionBoard is one done card with one settled run.
func compactionBoard(t *testing.T, slug string) (root, id string, run ReviewRun) {
	t.Helper()
	root = tempBoard(t)
	id = pruneCard(t, root, slug, "")
	run = settledCompactionRun(t, root, slug+"-run", id)
	relocateCards(t, root, "done", id)
	return root, id, run
}

func compactAt(t *testing.T, root string, now time.Time, dry bool) (CompactionReport, error) {
	t.Helper()
	return CompactReviewRuns(context.Background(), root, CompactionOptions{OlderThan: 7 * 24 * time.Hour, Now: now, DryRun: dry, KanderVersion: "test"})
}

func compact(t *testing.T, root string, dry bool) CompactionReport {
	t.Helper()
	report, err := compactAt(t, root, time.Now().Add(8*24*time.Hour), dry)
	testassert.NoErr(t, err)
	return report
}

// boardFiles maps every regular file below root, lock files aside, to its digest.
func boardFiles(t *testing.T, root string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		rel = filepath.ToSlash(rel)
		if strings.HasPrefix(rel, ".kander/locks/") {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(data)
		files[rel] = hex.EncodeToString(sum[:])
		return nil
	})
	testassert.NoErr(t, err)
	return files
}

// compactedPath reports whether rel is in the deletion set of run.
func compactedPath(rel, run string) bool {
	control := ".kander/groups/" + reviewControlGroup + "/runs/" + run + "/"
	if rest, ok := strings.CutPrefix(rel, control); ok {
		dir, name, _ := strings.Cut(rest, "/")
		return dir == "inputs" || dir == "staging" || dir == "originals" && slices.Contains(compactedNames, name)
	}
	if i := strings.Index(rel, "/reviews/"+run+"/"); i >= 0 && !strings.HasPrefix(rel, ".kander/") {
		return slices.Contains(compactedNames, rel[i+len("/reviews/"+run+"/"):])
	}
	return false
}

// requireCompacted checks that exactly the deletion set of run went and that
// the only new file is its receipt.
func requireCompacted(t *testing.T, root string, before map[string]string, run string) int {
	t.Helper()
	after := boardFiles(t, root)
	removed := 0
	for rel, sum := range before {
		got, kept := after[rel]
		switch {
		case compactedPath(rel, run) && kept:
			t.Fatalf("%s was not removed", rel)
		case compactedPath(rel, run):
			removed++
		case !kept:
			t.Fatalf("%s was removed", rel)
		case got != sum:
			t.Fatalf("%s changed", rel)
		}
	}
	for rel := range after {
		if _, old := before[rel]; !old && rel != ".kander/groups/"+pruneControlGroup+"/compactions/"+run+".json" {
			t.Fatalf("unexpected new file %s", rel)
		}
	}
	return removed
}

func requireNoReviewProblems(t *testing.T, root string, ids ...string) {
	t.Helper()
	if problems, err := CheckReviewEvidence(root, ids); err != nil || len(problems) > 0 {
		t.Fatalf("check: %v %+v", err, problems)
	}
}

func TestCompactionRemovesOnlyTheCompactedSet(t *testing.T) {
	root, id, run := compactionBoard(t, "compact-set")
	requireNoReviewProblems(t, root, id)
	code, stdout, stderr, err := CheckBoard(root, []string{id}, false)
	testassert.NoErr(t, err)
	before := boardFiles(t, root)

	dry := compact(t, root, true)
	testassert.True(t, maps.Equal(before, boardFiles(t, root)), "dry run changed the board")
	testassert.False(t, len(dry.Runs) != 1 || dry.Runs[0].RunID != run.RunID || dry.Files == 0 || dry.Bytes == 0 || dry.Err != nil, "dry run: %+v", dry)

	report := compact(t, root, false)
	testassert.False(t, !slices.Equal(report.Runs, dry.Runs) || report.Files != dry.Files || report.Bytes != dry.Bytes || report.Err != nil || len(report.Warnings) > 0, "run %+v differs from dry run %+v", report, dry)
	if removed := requireCompacted(t, root, before, run.RunID); removed != report.Files {
		t.Fatalf("removed %d files, reported %d", removed, report.Files)
	}
	// Nothing went through the journal, so the removed bytes cannot be there.
	for rel := range boardFiles(t, root) {
		if strings.HasPrefix(rel, ".kander/operations/") {
			testassert.HasKey(t, before, rel, "compaction wrote journal record %s", rel)
		}
	}

	requireNoReviewProblems(t, root, id)
	code2, stdout2, stderr2, err := CheckBoard(root, []string{id}, false)
	testassert.False(t, err != nil || code2 != code || !slices.Equal(stderr2, stderr), "check changed: %d %v %v (was %d %v)", code2, stderr2, err, code, stderr)
	marker := config.Text("board.check_review_compacted", id, run.RunID)
	testassert.Eq(t, stdout2, stdout+marker+"\n", "check output %q, want %q plus %q", stdout2, stdout, marker)
	if again := compact(t, root, false); again.Files != 0 || len(again.Runs) != 0 || len(again.Skipped) != 0 {
		t.Fatalf("second compaction: %+v", again)
	}
}

func editRun(t *testing.T, root, runID string, edit func(*ReviewRun)) {
	t.Helper()
	path := reviewPath(root, "runs", runID, "run.json")
	var run ReviewRun
	testassert.NoErr(t, readControlJSON(root, path, &run))
	edit(&run)
	testassert.NoErr(t, writeJSON(root, path, run, true))
}

func requireSkipped(t *testing.T, report CompactionReport, run string, condition CompactionCondition) {
	t.Helper()
	testassert.False(t, report.Files != 0 || len(report.Runs) != 0, "compaction removed files: %+v", report)
	i := slices.IndexFunc(report.Skipped, func(s SkippedRun) bool { return s.RunID == run })
	testassert.False(t, i < 0 || !slices.Contains(report.Skipped[i].Conditions, condition) || report.Skipped[i].Reason == "", "%s not skipped for condition %d: %+v", run, condition, report.Skipped)
}

func TestCompactionKeepsRunsThatAreNotSettled(t *testing.T) {
	tests := []struct {
		name      string
		condition CompactionCondition
		arrange   func(t *testing.T) (root string, run string, now time.Time)
	}{
		{"not finalized", CompactionRunFinal, func(t *testing.T) (string, string, time.Time) {
			root, _, run := compactionBoard(t, "compact-phase")
			editRun(t, root, run.RunID, func(r *ReviewRun) { r.Phase = "running" })
			return root, run.RunID, time.Time{}
		}},
		{"not published", CompactionPublished, func(t *testing.T) (string, string, time.Time) {
			root, id, run := compactionBoard(t, "compact-unpublished")
			editRun(t, root, run.RunID, func(r *ReviewRun) { r.Published[id] = false })
			return root, run.RunID, time.Time{}
		}},
		{"batch open", CompactionBatchClosed, func(t *testing.T) (string, string, time.Time) {
			root, _, run := compactionBoard(t, "compact-open")
			testassert.NoErr(t, os.Remove(reviewPath(root, "closures", run.BatchID+".json")))
			return root, run.RunID, time.Time{}
		}},
		{"member working", CompactionMembersFinal, func(t *testing.T) (string, string, time.Time) {
			root := tempBoard(t)
			id := pruneCard(t, root, "compact-working", "")
			return root, settledCompactionRun(t, root, "compact-working-run", id).RunID, time.Time{}
		}},
		{"group unsettled", CompactionGroupSettled, func(t *testing.T) (string, string, time.Time) {
			root := tempBoard(t)
			group := "20261127-compact-group"
			id := pruneCard(t, root, "compact-grouped", group)
			run := settledCompactionRun(t, root, "compact-grouped-run", id)
			pruneCard(t, root, "compact-sibling", group)
			relocateCards(t, root, "done", id)
			return root, run.RunID, time.Time{}
		}},
		{"inside retention", CompactionRetention, func(t *testing.T) (string, string, time.Time) {
			root, _, run := compactionBoard(t, "compact-recent")
			return root, run.RunID, time.Now()
		}},
		{"unsettled successor", CompactionSuccessor, func(t *testing.T) (string, string, time.Time) {
			root, id, run := compactionBoard(t, "compact-chain")
			successor := ReviewRun{Schema: 1, ReviewInput: ReviewInput{RunID: "compact-chain-next", BatchID: run.BatchID, PreviousRunID: run.RunID, TaskIDs: []string{id}}, Phase: "prepared"}
			testassert.NoErr(t, kfs.EnsurePrivateDirectory(root, reviewPath(root, "runs", successor.RunID), true))
			testassert.NoErr(t, writeJSON(root, reviewPath(root, "runs", successor.RunID, "run.json"), successor, false))
			return root, run.RunID, time.Time{}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root, run, now := tt.arrange(t)
			if now.IsZero() {
				now = time.Now().Add(8 * 24 * time.Hour)
			}
			before := boardFiles(t, root)
			report, err := compactAt(t, root, now, false)
			testassert.NoErr(t, err)
			requireSkipped(t, report, run, tt.condition)
			testassert.True(t, maps.Equal(before, boardFiles(t, root)), "an unsettled run changed the board")
		})
	}
}

func TestCompactionSkipsABusyRunWithoutWaiting(t *testing.T) {
	root, id, run := compactionBoard(t, "compact-busy")
	release, err := LockReviewRun(root, run.RunID)
	testassert.NoErr(t, err)
	start := time.Now()
	report := compact(t, root, false)
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("compaction waited %v", elapsed)
	}
	requireSkipped(t, report, run.RunID, CompactionRunLock)
	testassert.NoErr(t, release())
	if report = compact(t, root, false); len(report.Runs) != 1 || len(report.Skipped) != 0 {
		t.Fatalf("released run: %+v", report)
	}
	requireNoReviewProblems(t, root, id)
}

// A settled successor whose execution lock is held keeps its predecessor as a
// busy run (condition 7), not as one with an unsettled successor (condition 8).
func TestCompactionReportsABusySettledSuccessorAsALock(t *testing.T) {
	root := tempBoard(t)
	id := pruneCard(t, root, "compact-busy-chain", "")
	next := pruneCard(t, root, "compact-busy-chain-next", "")
	first := settledCompactionRun(t, root, "compact-busy-chain-run", id)
	second := settledCompactionRun(t, root, "compact-busy-chain-next-run", next)
	editRun(t, root, second.RunID, func(r *ReviewRun) { r.PreviousRunID = first.RunID })
	relocateCards(t, root, "done", id, next)
	release, err := LockReviewRun(root, second.RunID)
	testassert.NoErr(t, err)
	defer release()
	report := compact(t, root, false)
	requireSkipped(t, report, first.RunID, CompactionRunLock)
	i := slices.IndexFunc(report.Skipped, func(s SkippedRun) bool { return s.RunID == first.RunID })
	if slices.Contains(report.Skipped[i].Conditions, CompactionSuccessor) {
		t.Fatalf("a settled successor must not count as unsettled: %+v", report.Skipped[i])
	}
}

// With NoWait a held board lock ends the call at once with board.lock_busy and
// changes nothing; without it the call waits for the lock.
func TestCompactionWithNoWaitSkipsABusyBoard(t *testing.T) {
	root, _, run := compactionBoard(t, "compact-board-busy")
	f, err := kfs.OpenLockFile(root, control(root, "locks", "board.lock"))
	testassert.NoErr(t, err)
	lock, err := kfs.LockExclusive(f)
	testassert.NoErr(t, err)
	before := boardFiles(t, root)
	start := time.Now()
	report, err := CompactReviewRuns(context.Background(), root, CompactionOptions{OlderThan: 7 * 24 * time.Hour, Now: time.Now().Add(8 * 24 * time.Hour), NoWait: true, KanderVersion: "test"})
	var busy *Error
	testassert.False(t, !errors.As(err, &busy) || busy.Code != "board.lock_busy" || len(report.Runs) != 0 || time.Since(start) > 5*time.Second, "a held board lock: %+v %v", report, err)
	testassert.True(t, maps.Equal(before, boardFiles(t, root)), "a busy board must not change")
	testassert.NoErr(t, errors.Join(lock.Unlock(), f.Close()))
	report, err = CompactReviewRuns(context.Background(), root, CompactionOptions{OlderThan: 7 * 24 * time.Hour, Now: time.Now().Add(8 * 24 * time.Hour), NoWait: true, KanderVersion: "test"})
	testassert.False(t, err != nil || len(report.Runs) != 1 || report.Runs[0].RunID != run.RunID, "a free board: %+v %v", report, err)
}

func TestCompactionResumesAfterEachInterruptedStep(t *testing.T) {
	for _, step := range []string{"receipts", "copies", "control"} {
		t.Run(step, func(t *testing.T) {
			root, id, run := compactionBoard(t, "compact-"+step)
			before := boardFiles(t, root)
			interrupted := errors.New("interrupted")
			compactionInterrupt = func(s string) error {
				if s == step {
					return interrupted
				}
				return nil
			}
			t.Cleanup(func() { compactionInterrupt = nil })
			first, err := compactAt(t, root, time.Now().Add(8*24*time.Hour), false)
			testassert.False(t, !errors.Is(err, interrupted) || !errors.Is(first.Err, interrupted), "first round: %+v %v", first, err)
			requireNoReviewProblems(t, root, id)
			compactionInterrupt = nil
			second := compact(t, root, false)
			if removed := requireCompacted(t, root, before, run.RunID); removed != first.Files+second.Files {
				t.Fatalf("removed %d files, reported %d + %d", removed, first.Files, second.Files)
			}
			requireNoReviewProblems(t, root, id)
			if third := compact(t, root, false); third.Files != 0 || len(third.Runs) != 0 {
				t.Fatalf("third round: %+v", third)
			}
		})
	}
}

func TestCompactionProcessesRunsInBatches(t *testing.T) {
	root := tempBoard(t)
	var ids []string
	for _, slug := range []string{"compact-batch-a", "compact-batch-b", "compact-batch-c"} {
		id := pruneCard(t, root, slug, "")
		ids = append(ids, id)
		settledCompactionRun(t, root, slug+"-run", id)
	}
	relocateCards(t, root, "done", ids...)
	old := compactionBatchSize
	compactionBatchSize = 1
	t.Cleanup(func() { compactionBatchSize = old })
	var rounds int
	compactionInterrupt = func(s string) error {
		if s == "control" {
			rounds++
		}
		return nil
	}
	t.Cleanup(func() { compactionInterrupt = nil })
	report := compact(t, root, false)
	testassert.False(t, len(report.Runs) != 3 || rounds != 3, "rounds %d: %+v", rounds, report)
	requireNoReviewProblems(t, root, ids...)
}

func TestCheckStillReportsDamageOfCompactedRuns(t *testing.T) {
	tests := []struct {
		name   string
		damage func(t *testing.T, root, id string, run ReviewRun)
		want   string
	}{
		{"receipt names another run", func(t *testing.T, root, id string, run ReviewRun) {
			editReceipt(t, root, run.RunID, func(r *compactionReceipt) { r.RunID = "other-run" })
		}, "invalid compaction receipt"},
		{"receipt names other members", func(t *testing.T, root, id string, run ReviewRun) {
			editReceipt(t, root, run.RunID, func(r *compactionReceipt) { r.TaskIDs = []string{"20990101-other-task"} })
		}, "invalid compaction receipt"},
		{"unlisted original removed", func(t *testing.T, root, id string, run ReviewRun) {
			testassert.NoErr(t, os.Remove(reviewPath(root, "runs", run.RunID, "originals", "report.md")))
		}, "report.md: hash mismatch"},
		{"listed original changed", func(t *testing.T, root, id string, run ReviewRun) {
			testassert.NoErr(t, os.WriteFile(reviewPath(root, "runs", run.RunID, "originals", "evidence.txt"), []byte("tampered\n"), 0o600))
		}, "evidence.txt: hash mismatch"},
		{"listed card copy changed", func(t *testing.T, root, id string, run ReviewRun) {
			card := transactionSnapshot(t, root, id).Entry.Path
			testassert.NoErr(t, os.WriteFile(filepath.Join(card, "reviews", run.RunID, "error.log"), []byte("tampered\n"), 0o600))
		}, "error.log: hash mismatch"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root, id, run := compactionBoard(t, "compact-damage")
			compact(t, root, false)
			tt.damage(t, root, id, run)
			problems, err := CheckReviewEvidence(root, []string{id})
			testassert.False(t, err != nil || !slices.ContainsFunc(problems, func(p Problem) bool { return strings.Contains(p.Message, tt.want) }), "want %q: %v %+v", tt.want, err, problems)
		})
	}
}

func editReceipt(t *testing.T, root, runID string, edit func(*compactionReceipt)) {
	t.Helper()
	path := compactionReceiptPath(root, runID)
	var r compactionReceipt
	testassert.NoErr(t, readControlJSON(root, path, &r))
	edit(&r)
	testassert.NoErr(t, writeJSON(root, path, r, true))
}

func requireBoardCode(t *testing.T, err error, code string) {
	t.Helper()
	var e *Error
	testassert.False(t, !errors.As(err, &e) || e.Code != code, "want %s, got %v", code, err)
}

func TestCompactedRunReadsAndRetries(t *testing.T) {
	root, id, run := compactionBoard(t, "compact-read")
	if compacted, err := ReviewRunCompacted(root, run.RunID); err != nil || compacted {
		t.Fatalf("before: %v %v", compacted, err)
	}
	compact(t, root, false)
	if compacted, err := ReviewRunCompacted(root, run.RunID); err != nil || !compacted {
		t.Fatalf("after: %v %v", compacted, err)
	}
	_, err := ReadReviewOriginal(root, run.RunID, "evidence.txt")
	requireBoardCode(t, err, "board.review_compacted")
	_, err = ReadReviewInput(root, run.RunID, "task-context.md")
	requireBoardCode(t, err, "board.review_compacted")
	if report, err := ReadReviewOriginal(root, run.RunID, "report.md"); err != nil || len(report) == 0 {
		t.Fatalf("report: %q %v", report, err)
	}
	_, _, err = PrepareReviewRun(root, archiveInput([]string{id}, run.RunID, "PMQA"), nil, nil, archiveOriginals(), "test")
	requireBoardCode(t, err, "board.review_run_compacted")
	testassert.NoErr(t, ReviewPublicationComplete(root, run.RunID), "publication of a compacted run")
}

func TestArchivePruneRemovesCompactedRunAndReceipt(t *testing.T) {
	root, id, run := compactionBoard(t, "compact-prune")
	compact(t, root, false)
	relocateCards(t, root, "archived", id)
	report, err := PruneArchived(root)
	testassert.False(t, err != nil || report.Err != nil || !slices.Equal(report.Runs, []string{run.RunID}), "prune: %+v %v", report, err)
	requireExists(t, compactionReceiptPath(root, run.RunID), false)
	requireExists(t, reviewPath(root, "runs", run.RunID), false)
	requirePrunedCheck(t, root, id)
}

// groupedCompactionBoard is a done card of group whose run settled; sibling
// is a second member of the group, still in working.
func groupedCompactionBoard(t *testing.T, slug string) (root string, run ReviewRun, sibling string) {
	t.Helper()
	root = tempBoard(t)
	group := "20261127-" + slug + "-group"
	id := pruneCard(t, root, slug, group)
	run = settledCompactionRun(t, root, slug+"-run", id)
	sibling = pruneCard(t, root, slug+"-sibling", group)
	relocateCards(t, root, "done", id)
	return root, run, sibling
}

// A member whose card the scan cannot list, or whose group is ambiguous, keeps
// every run of the group it may belong to.
func TestCompactionKeepsRunsOfGroupsWithUnreadableMembership(t *testing.T) {
	tests := map[string]func(t *testing.T, root, sibling string){
		"sibling without spec.md": func(t *testing.T, root, sibling string) {
			testassert.NoErr(t, os.Remove(filepath.Join(transactionSnapshot(t, root, sibling).Entry.Path, "spec.md")))
		},
		"sibling with two group lines": func(t *testing.T, root, sibling string) {
			path := filepath.Join(transactionSnapshot(t, root, sibling).Entry.Path, "spec.md")
			data, err := os.ReadFile(path)
			testassert.NoErr(t, err)
			text := strings.Replace(string(data), "- TASK_GROUP: ", "- TASK_GROUP: 20261127-other-group\n- TASK_GROUP: ", 1)
			testassert.NoErr(t, os.WriteFile(path, []byte(text), 0o600))
		},
	}
	for name, damage := range tests {
		t.Run(name, func(t *testing.T) {
			root, run, sibling := groupedCompactionBoard(t, "compact-member")
			// The sibling leaves working, so only its membership can keep the run.
			relocateCards(t, root, "done", sibling)
			damage(t, root, sibling)
			before := boardFiles(t, root)
			requireSkipped(t, compact(t, root, false), run.RunID, CompactionGroupSettled)
			testassert.True(t, maps.Equal(before, boardFiles(t, root)), "an unreadable membership let compaction change the board")
		})
	}
}

// A compacted abandoned run has no member copy, and check still validates its receipt.
func TestCheckReportsAnInvalidReceiptOfAnAbandonedRun(t *testing.T) {
	edits := map[string]func(*compactionReceipt){
		"run_id":   func(r *compactionReceipt) { r.RunID = "other-run" },
		"task_ids": func(r *compactionReceipt) { r.TaskIDs = []string{"20990101-other-task"} },
	}
	for name, edit := range edits {
		t.Run(name, func(t *testing.T) {
			b := newAbandonBoard(t)
			run := b.unpublished(t, "compact-abandoned")
			testassert.NoErr(t, AbandonReviewRunWithTransaction(b.root, abandonRequest(run.RunID)))
			relocateCards(t, b.root, "done", b.id)
			if report := compact(t, b.root, false); len(report.Runs) != 1 || report.Runs[0].RunID != run.RunID {
				t.Fatalf("abandoned run not compacted: %+v", report)
			}
			requireNoReviewProblems(t, b.root, b.id)
			editReceipt(t, b.root, run.RunID, edit)
			problems, err := CheckReviewEvidence(b.root, []string{b.id})
			testassert.False(t, err != nil || !slices.ContainsFunc(problems, func(p Problem) bool { return strings.Contains(p.Message, "invalid compaction receipt") }), "invalid receipt not reported: %v %+v", err, problems)
		})
	}
}

// A caller that cancels while a board writer holds the lock compacts nothing.
func TestCompactionCancelledWhileWaitingForTheBoardLock(t *testing.T) {
	root, _, _ := compactionBoard(t, "compact-cancel")
	before := boardFiles(t, root)
	locks, err := acquire(root, LockScope{ExclusiveBoard: true})
	testassert.NoErr(t, err)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := CompactReviewRuns(ctx, root, CompactionOptions{OlderThan: 7 * 24 * time.Hour, Now: time.Now().Add(8 * 24 * time.Hour)})
		done <- err
	}()
	time.Sleep(100 * time.Millisecond)
	cancel()
	err = <-done
	testassert.NoErr(t, locks.close())
	testassert.ErrIs(t, err, context.Canceled, "want a cancellation")
	testassert.True(t, maps.Equal(before, boardFiles(t, root)), "a cancelled compaction changed the board")
}

// A round interrupted after the last file of a tree but before the tree itself
// leaves an empty directory; dry run and execution report that run alike.
func TestCompactionReportsAResumedEmptyDirectoryLikeItsDryRun(t *testing.T) {
	root, _, run := compactionBoard(t, "compact-empty")
	compact(t, root, false)
	inputs := reviewPath(root, "runs", run.RunID, "inputs")
	testassert.NoErr(t, os.Mkdir(inputs, 0o700))
	dry := compact(t, root, true)
	testassert.False(t, len(dry.Runs) != 1 || dry.Runs[0] != (CompactedRun{RunID: run.RunID}), "dry run: %+v", dry)
	if report := compact(t, root, false); !slices.Equal(report.Runs, dry.Runs) || report.Files != 0 {
		t.Fatalf("run %+v differs from dry run %+v", report, dry)
	}
	requireExists(t, inputs, false)
	if again := compact(t, root, false); len(again.Runs) != 0 {
		t.Fatalf("third round: %+v", again)
	}
}

// A compaction receipt that archive pruning cannot remove keeps its run, and
// the next round removes both.
func TestArchivePruneKeepsARunWhoseReceiptCannotBeRemoved(t *testing.T) {
	root, id, run := compactionBoard(t, "compact-stuck")
	compact(t, root, false)
	receipt := compactionReceiptPath(root, run.RunID)
	data, err := os.ReadFile(receipt)
	testassert.NoErr(t, err)
	testassert.NoErr(t, // A directory in place of the receipt makes its removal fail.
		os.Remove(receipt))
	if err = os.Mkdir(receipt, 0o700); err != nil {
		t.Fatal(err)
	}
	relocateCards(t, root, "archived", id)
	if report, err := PruneArchived(root); err == nil || slices.Contains(report.Runs, run.RunID) {
		t.Fatalf("prune did not keep the run of the stuck receipt: %+v %v", report, err)
	}
	// The kept run still reads its batch, its closure and its plan.
	requireExists(t, reviewPath(root, "runs", run.RunID, "run.json"), true)
	for _, path := range []string{reviewPath(root, "batches", run.BatchID+".json"), reviewPath(root, "closures", run.BatchID+".json"), reviewPath(root, "plans", "plan-"+run.RunID+".json")} {
		requireExists(t, path, true)
	}
	testassert.NoErr(t, testassert.ErrOf(ReadReviewBatch(root, run.BatchID)), "the batch of the kept run")
	testassert.NoErr(t, os.Remove(receipt))
	if err = os.WriteFile(receipt, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if report, err := PruneArchived(root); err != nil || !slices.Contains(report.Runs, run.RunID) {
		t.Fatalf("retry: %+v %v", report, err)
	}
	requireExists(t, receipt, false)
	requireExists(t, reviewPath(root, "runs", run.RunID), false)
	requirePrunedCheck(t, root, id)
}

// Any stored input other than the frozen contexts that a compaction removed
// with inputs/ reads as compacted; before compaction, or under an unsafe name,
// it stays unreadable as before.
func TestCompactedStoredInputReadsAsCompacted(t *testing.T) {
	root, _, run := compactionBoard(t, "compact-input")
	testassert.NoErr(t, os.WriteFile(reviewPath(root, "runs", run.RunID, "inputs", "notes.txt"), []byte("historical input\n"), 0o600))
	unsafe := []string{"", "../run.json", ".hidden", "a/b", `a\b`, "name.", "c:d"}
	for _, name := range append([]string{"evidence.txt", "notes.txt", "never-written.txt"}, unsafe...) {
		_, err := ReadReviewInput(root, run.RunID, name)
		requireBoardCode(t, err, "board.review_evidence_invalid")
	}
	compact(t, root, false)
	for _, name := range []string{"evidence.txt", "notes.txt", "never-written.txt"} {
		_, err := ReadReviewInput(root, run.RunID, name)
		requireBoardCode(t, err, "board.review_compacted")
	}
	for _, name := range unsafe {
		_, err := ReadReviewInput(root, run.RunID, name)
		requireBoardCode(t, err, "board.review_evidence_invalid")
	}
}

// A run whose only removal fails makes no progress: it is skipped, not counted.
func TestCompactionCountsOnlyRunsWithACompletedRemoval(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("directory permissions do not block removal on Windows")
	}
	root, _, run := compactionBoard(t, "compact-stalled")
	compact(t, root, false)
	dir := reviewPath(root, "runs", run.RunID)
	testassert.NoErr(t, os.Mkdir(filepath.Join(dir, "inputs"), 0o700))
	testassert.NoErr(t, os.Chmod(dir, 0o500))
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	report, err := compactAt(t, root, time.Now().Add(8*24*time.Hour), false)
	testassert.False(t, err == nil || len(report.Runs) != 0, "a failed removal counted as progress: %+v %v", report, err)
	if i := slices.IndexFunc(report.Skipped, func(s SkippedRun) bool { return s.RunID == run.RunID }); i < 0 || !slices.Equal(report.Skipped[i].Conditions, []CompactionCondition{CompactionRemoval}) {
		t.Fatalf("the run is not skipped for its removal: %+v", report.Skipped)
	}
}

// An entry of a protected directory that no producer writes is kept and reported.
func TestCompactionReportsUnknownEntriesItKeeps(t *testing.T) {
	root, id, run := compactionBoard(t, "compact-unknown")
	stray := []string{
		reviewPath(root, "runs", run.RunID, "originals", "notes.txt"),
		filepath.Join(transactionSnapshot(t, root, id).Entry.Path, "reviews", run.RunID, "notes.txt"),
	}
	for _, path := range stray {
		testassert.NoErr(t, os.WriteFile(path, []byte("operator note\n"), 0o600))
	}
	report := compact(t, root, false)
	testassert.Eq(t, len(report.Runs), 1, "run not compacted: %+v", report)
	for _, path := range stray {
		requireExists(t, path, true)
		testassert.True(t, slices.ContainsFunc(report.Warnings, func(w string) bool { return strings.HasPrefix(w, path+": ") }), "%s not reported: %v", path, report.Warnings)
	}
}

// twoRoleCompactionBoard is a done card with two settled runs in one batch,
// one per required role.
func twoRoleCompactionBoard(t *testing.T, slug string) (root, id string, runs []ReviewRun) {
	t.Helper()
	root = tempBoard(t)
	id = pruneCard(t, root, slug, "")
	batch := slug + "-batch"
	requirements := map[string]string{"PMQA": "required", "Security": "required"}
	p := ReviewPlan{Schema: 1, Sealed: true, PlanID: "plan-" + slug, Author: "coordinator", Basis: "two-role compaction fixture", CWD: "/repo", ReportLanguage: "en", TaskIDs: []string{id}, Batches: []ReviewPlanBatch{{BatchID: batch, TaskIDs: []string{id}, Base: strings.Repeat("a", 40), TargetCommit: strings.Repeat("b", 40), Requirements: requirements}}}
	testassert.NoErr(t, CreateReviewPlan(root, p))
	roles := map[string]ReviewRoleConclusion{}
	for _, role := range []string{"PMQA", "Security"} {
		input := archiveInput([]string{id}, slug+"-"+strings.ToLower(role), role)
		input.BatchID = batch
		run, _, err := PrepareReviewRun(root, input, nil, nil, archiveOriginals(), "test")
		testassert.NoErr(t, err)
		testassert.NoErr(t, StoreReviewArtifact(root, run.RunID, "evidence.txt", []byte(compactionMarker+"\n")))
		run.LaunchStatus, run.ExecutionStatus = "started", "ok"
		if run, err = FinalizeReviewRun(root, run, structuredReport(emptyFindings())); err != nil {
			t.Fatal(err)
		}
		run = publishRun(t, root, run.RunID)
		assignGate(t, root, run, map[string][]string{})
		roles[role] = passRole(run)
		runs = append(runs, run)
	}
	v, err := ReadReviewBatchView(root, batch)
	testassert.NoErr(t, err)
	r := ReviewCloseRequest{BatchID: batch, ExpectedRevision: v.Batch.Revision, ViewHash: ReviewViewDigest(v), Author: "coordinator", Roles: roles}
	edges, _, err := ReviewClosureEdges(v, r)
	testassert.NoErr(t, err)
	testassert.NoErr(t, testassert.ErrOf(CloseReviewBatch(root, r, ReviewGitEvidence{CWD: "/repo", Head: v.Batch.TargetCommit, VerifiedAt: time.Now().UTC().Format(time.RFC3339Nano), Edges: edges})))
	relocateCards(t, root, "done", id)
	return root, id, runs
}

// When one receipt of a batch cannot be removed, the other run of the batch
// stays with it and keeps its receipt, so its originals still read as compacted.
func TestArchivePruneRestoresTheReceiptOfARunItKeeps(t *testing.T) {
	root, id, runs := twoRoleCompactionBoard(t, "compact-pair")
	if report := compact(t, root, false); len(report.Runs) != 2 {
		t.Fatalf("pair not compacted: %+v", report)
	}
	kept, stuck := runs[0], runs[1]
	receipt := compactionReceiptPath(root, stuck.RunID)
	data, err := os.ReadFile(receipt)
	testassert.NoErr(t, err)
	testassert.NoErr(t, os.Remove(receipt))
	if err = os.Mkdir(receipt, 0o700); err != nil {
		t.Fatal(err)
	}
	relocateCards(t, root, "archived", id)
	if report, err := PruneArchived(root); err == nil || len(report.Runs) != 0 {
		t.Fatalf("prune removed runs of a batch it keeps: %+v %v", report, err)
	}
	requireExists(t, compactionReceiptPath(root, kept.RunID), true)
	_, err = ReadReviewOriginal(root, kept.RunID, "evidence.txt")
	requireBoardCode(t, err, "board.review_compacted")
	testassert.NoErr(t, os.Remove(receipt))
	if err = os.WriteFile(receipt, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if report, err := PruneArchived(root); err != nil || !slices.Equal(report.Runs, []string{kept.RunID, stuck.RunID}) {
		t.Fatalf("retry: %+v %v", report, err)
	}
	for _, run := range runs {
		requireExists(t, compactionReceiptPath(root, run.RunID), false)
		requireExists(t, reviewPath(root, "runs", run.RunID), false)
	}
	requirePrunedCheck(t, root, id)
}

// interruptedPrune stops an archive cleanup after it removed the receipts of
// a two-run batch: runs[0] keeps only its backup, and runs[1] has a directory
// in place of its receipt, whose bytes data holds.
func interruptedPrune(t *testing.T, slug string) (root, id string, runs []ReviewRun, data []byte) {
	t.Helper()
	root, id, runs = twoRoleCompactionBoard(t, slug)
	compact(t, root, false)
	receipt := compactionReceiptPath(root, runs[1].RunID)
	data, err := os.ReadFile(receipt)
	testassert.NoErr(t, err)
	testassert.NoErr(t, os.Remove(receipt))
	testassert.NoErr(t, os.Mkdir(receipt, 0o700))
	relocateCards(t, root, "archived", id)
	halted := errors.New("halted")
	pruneInterrupt = func(string) error { return halted }
	t.Cleanup(func() { pruneInterrupt = nil })
	testassert.ErrIs(t, testassert.ErrOf(PruneArchived(root)), halted, "want the interruption")
	pruneInterrupt = nil
	return root, id, runs, data
}

// An archive cleanup stopped after it removed the receipts leaves their
// backups: while another receipt of the batch stays stuck, the kept run still
// reads as compacted, and the next rounds restore and finally remove it.
func TestArchivePruneKeepsReceiptsAcrossAnInterruption(t *testing.T) {
	root, id, runs, data := interruptedPrune(t, "compact-halt")
	kept, stuck := runs[0], runs[1]
	receipt := compactionReceiptPath(root, stuck.RunID)
	requireExists(t, compactionReceiptPath(root, kept.RunID), false)
	requireExists(t, compactionBackupPath(root, kept.RunID), true)
	_, err := ReadReviewOriginal(root, kept.RunID, "evidence.txt")
	requireBoardCode(t, err, "board.review_compacted")

	if report, err := PruneArchived(root); err == nil || len(report.Runs) != 0 {
		t.Fatalf("a stuck receipt let the batch go: %+v %v", report, err)
	}
	requireExists(t, compactionReceiptPath(root, kept.RunID), true)
	requireExists(t, compactionBackupPath(root, kept.RunID), false)
	_, err = ReadReviewOriginal(root, kept.RunID, "evidence.txt")
	requireBoardCode(t, err, "board.review_compacted")
	testassert.NoErr(t, os.Remove(receipt))
	if err = os.WriteFile(receipt, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if report, err := PruneArchived(root); err != nil || len(report.Runs) != 2 {
		t.Fatalf("retry: %+v %v", report, err)
	}
	for _, run := range runs {
		requireExists(t, compactionReceiptPath(root, run.RunID), false)
		requireExists(t, compactionBackupPath(root, run.RunID), false)
		requireExists(t, reviewPath(root, "runs", run.RunID), false)
	}
	requirePrunedCheck(t, root, id)
}

// A run that an interruption left with only its backup reads as compacted in
// check, as it does with its receipt.
func TestCompactedReviewRunsFindsARunWithOnlyItsBackup(t *testing.T) {
	root, id, runs, _ := interruptedPrune(t, "compact-backup-only")
	kept := runs[0]
	compacted, err := CompactedReviewRuns(root, []string{id})
	testassert.False(t, err != nil || !slices.Equal(compacted[id], []string{kept.RunID}), "compacted runs %v %v, want %s", compacted, err, kept.RunID)
	_, stdout, _, err := CheckBoard(root, []string{id}, false)
	testassert.NoErr(t, err)
	if marker := config.Text("board.check_review_compacted", id, kept.RunID); !strings.Contains(stdout, marker+"\n") {
		t.Fatalf("check output %q lacks %q", stdout, marker)
	}
}

// A run with both its receipt and its backup is listed once; a receipt that
// is invalid wins over a valid backup, as for every other reader.
func TestCompactedReviewRunsPrefersTheReceiptOverItsBackup(t *testing.T) {
	other := func(t *testing.T, data []byte) []byte {
		var r compactionReceipt
		testassert.NoErr(t, json.Unmarshal(data, &r))
		r.TaskIDs = []string{"20260101-other-member-task"}
		return []byte(reviewJSON(r))
	}
	tests := map[string]struct {
		receipt func(t *testing.T, backup []byte) []byte
		want    bool
	}{
		"valid receipt":          {func(_ *testing.T, backup []byte) []byte { return backup }, true},
		"unparsable receipt":     {func(*testing.T, []byte) []byte { return []byte("{not json\n") }, false},
		"receipt of other cards": {other, false},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			root, id, runs, _ := interruptedPrune(t, "compact-both")
			kept := runs[0]
			backup, err := os.ReadFile(compactionBackupPath(root, kept.RunID))
			testassert.NoErr(t, err)
			testassert.NoErr(t, os.WriteFile(compactionReceiptPath(root, kept.RunID), tc.receipt(t, backup), 0o600))
			compacted, err := CompactedReviewRuns(root, []string{id})
			testassert.NoErr(t, err)
			var want []string
			if tc.want {
				want = []string{kept.RunID}
			}
			if !slices.Equal(compacted[id], want) {
				t.Fatalf("compacted runs %v, want %v", compacted[id], want)
			}
		})
	}
}
