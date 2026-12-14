//go:build unix

package review

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

const mechanicalTaskID = "20260907-archive-test-task"

type mechanicalFixture struct {
	h       *reviewHarness
	root    string
	items   []board.ReviewFinding
	records map[string]string
}

func newMechanicalFixture(t *testing.T, files map[string]string, items ...board.ReviewFinding) *mechanicalFixture {
	t.Helper()
	return newMechanicalFixtureWithRequirements(t, files, map[string]string{"PMQA": "required", "Security": "N/A: fixture"}, items...)
}

func newMechanicalFixtureWithRequirements(t *testing.T, files map[string]string, requirements map[string]string, items ...board.ReviewFinding) *mechanicalFixture {
	t.Helper()
	h := newCodexHarness(t)
	for _, name := range slices.Sorted(maps.Keys(files)) {
		h.head = commitFile(t, h.repo, name, files[name], "seed fixture")
	}
	h, root, _ := archiveHarnessFor(t, h, "codex")
	s, err := board.ReadSnapshot(root, mechanicalTaskID)
	testassert.NoErr(t, err)
	testassert.NoErr(t, board.WithTransaction(root, board.LockScope{Tasks: []string{mechanicalTaskID}}, func(tx *board.Transaction) error {
		return tx.Put(mechanicalTaskID, "spec.md", strings.Replace(s.Text, "- TASK_BRANCH: task\n", "- OWNER: codex\n- TASK_BRANCH: task\n", 1))
	}))
	p := board.ReviewPlan{Schema: 1, Sealed: true, PlanID: "plan", Author: "main", Basis: "mechanical closure regression", CWD: h.repo, ReportLanguage: "zh-CN", TaskIDs: []string{mechanicalTaskID}, Batches: []board.ReviewPlanBatch{{BatchID: "batch", TaskIDs: []string{mechanicalTaskID}, Base: h.base, TargetCommit: h.head, Requirements: requirements}}}
	commandOK(t, "plan", h.repo, dispositionJSON(t, h, "plan", p))
	f := &mechanicalFixture{h: h, root: root, items: items, records: map[string]string{}}
	f.run(t, "stable", "", h.head, items)
	return f
}

func (f *mechanicalFixture) run(t *testing.T, run, previous, commit string, items []board.ReviewFinding) {
	t.Helper()
	f.runRole(t, "PMQA", run, previous, commit, items)
}

func (f *mechanicalFixture) runRole(t *testing.T, role, run, previous, commit string, items []board.ReviewFinding) {
	t.Helper()
	report := board.ReviewFindings{Findings: []board.ReviewFinding{}, NonBlocking: []board.ReviewFinding{}}
	assignment := board.ReviewAssignment{RunID: run, BatchID: "batch", Author: "main", Basis: "fixture attribution", Items: map[string][]string{}}
	for _, item := range items {
		if item.Tier == "low" {
			report.NonBlocking = append(report.NonBlocking, item)
		} else {
			report.Findings = append(report.Findings, item)
		}
		assignment.Items[item.ID] = []string{mechanicalTaskID}
	}
	data := testkit.MarshalJSON(t, report)
	t.Setenv("FAKE_CODEX_REPORT", "```kander-findings\n"+string(data)+"\n```")
	args := []string{"codex", "--task", mechanicalTaskID, "--run-id", run, "--batch-id", "batch"}
	if previous != "" {
		args = append(args, "--previous-run-id", previous)
	}
	args = append(args, f.h.repo, f.h.base, commit, role, "Frozen mechanical closure goal")
	commandOK(t, args...)
	commandOK(t, "assign", f.h.repo, dispositionJSON(t, f.h, run+"-assignment", assignment))
}

func (f *mechanicalFixture) fixed(t *testing.T, index int, commit string, paths ...string) board.ReviewMechanicalAssessment {
	t.Helper()
	return f.fixedRun(t, "stable", index, commit, paths...)
}

func (f *mechanicalFixture) fixedRun(t *testing.T, runID string, index int, commit string, paths ...string) board.ReviewMechanicalAssessment {
	t.Helper()
	item := f.items[index]
	run, err := board.ReadReviewRun(f.root, runID)
	testassert.NoErr(t, err)
	d := board.ReviewDisposition{RecordID: "fix-" + strings.ToLower(item.ID), RunID: runID, BatchID: "batch", FindingID: item.ID, TaskID: mechanicalTaskID, Author: "codex", ReportHash: run.Hashes["report.md"], Original: item.Text, Status: "fixed", Basis: "verified fixture change", FixCommit: commit, Mechanical: item.Mechanical, Verification: "inspected fixture diff"}

	d.PreviousRecordID = f.records[runID+"/"+item.ID]
	if d.PreviousRecordID != "" {
		d.RecordID += "-updated"
	}
	s, err := board.ReadSnapshot(f.root, mechanicalTaskID)
	testassert.NoErr(t, err)
	testassert.NoErr(t, board.SubmitReviewDisposition(f.root, d, s.Revision))
	f.records[runID+"/"+item.ID] = d.RecordID
	args := []string{"diff", "--no-ext-diff", "--no-textconv", "--no-renames", "--binary", "--full-index", "--no-color", run.Commit, commit, "--"}
	slices.Sort(paths)
	for _, name := range paths {
		args = append(args, ":(literal)"+name)
	}
	patch, _, code, err := gitCommand(args, f.h.repo, "")
	testassert.False(t, err != nil || code != 0, "diff: %d %v", code, err)
	return board.ReviewMechanicalAssessment{RecordID: d.RecordID, Finding: board.FindingRef{RunID: d.RunID, FindingID: d.FindingID}, TaskID: d.TaskID, Author: "main", Category: d.Mechanical, ReportedCategory: item.Mechanical, ReportHash: d.ReportHash, FixCommit: commit, Basis: "independent classification", Facts: "verified category-specific fixture facts", Paths: paths, DiffHash: board.ReviewDigest([]byte(patch))}
}

func (f *mechanicalFixture) advance(t *testing.T, target string, commits ...string) {
	t.Helper()
	v, err := board.ReadReviewBatchView(f.root, "batch")
	testassert.NoErr(t, err)
	deliveries := map[string]string{}
	for _, commit := range commits {
		deliveries[commit] = mechanicalTaskID
	}
	a := board.ReviewBatchAdvance{BatchID: "batch", ExpectedRevision: v.Batch.Revision, Advance: board.ReviewAdvance{PreviousTarget: v.Batch.TargetCommit, Target: target, Reason: "fixture fixes", Deliveries: deliveries}}
	commandOK(t, "advance", f.h.repo, dispositionJSON(t, f.h, "advance", a))
}

func (f *mechanicalFixture) request(t *testing.T, run, passed string, assessments ...board.ReviewMechanicalAssessment) (board.ReviewBatchView, board.ReviewCloseRequest) {
	t.Helper()
	v, err := board.ReadReviewBatchView(f.root, "batch")
	testassert.NoErr(t, err)
	return v, board.ReviewCloseRequest{BatchID: "batch", ExpectedRevision: v.Batch.Revision, ViewHash: board.ReviewViewDigest(v), Author: "main", Roles: map[string]board.ReviewRoleConclusion{"PMQA": {RunID: run, PassedAt: passed, Basis: "independently verified"}}, Mechanical: assessments}
}

func (f *mechanicalFixture) reject(t *testing.T, r board.ReviewCloseRequest, want ...string) {
	t.Helper()
	before, err := board.ReadReviewBatchView(f.root, "batch")
	testassert.NoErr(t, err)
	code, _, stderr := captureRun(t, []string{"close", f.h.repo, dispositionJSON(t, f.h, "close", r)})
	testassert.NotEq(t, code, 0, "unreviewed changes accepted")
	for _, s := range want {
		testassert.CheckContains(t, stderr, s, "missing")
	}
	progress, err := board.ReviewTaskProgress(f.root, mechanicalTaskID)
	testassert.False(t, err != nil || progress.Status == "closed", "rejected close published closure: %+v %v", progress, err)
	after, err := board.ReadReviewBatchView(f.root, "batch")
	testassert.False(t, err != nil || !reflect.DeepEqual(before, after), "rejected close mutated batch: %v", err)
}

func mechanicalItem(id, category string) board.ReviewFinding {
	return board.ReviewFinding{ID: id, Tier: "medium", Text: "Remove obsolete fixture content " + id, Evidence: "fixture.txt:1", Mechanical: category}
}

func TestMechanicalClosureScopeGate(t *testing.T) {
	for _, tc := range []struct {
		name, category, before, after string
		extra, late, success          bool
	}{
		{name: "unreported files", category: "documentation", before: "old\n", after: "new\n", extra: true},
		{name: "unreported after fix commit", category: "documentation", before: "old\n", after: "new\n", extra: true, late: true},
		{name: "dead code additions", category: "dead-code", before: "old\n", after: "new\n"},
		{name: "redundant test additions", category: "redundant-test", before: "old\n", after: "new\n"},
		{name: "dead code pure deletion", category: "dead-code", before: "keep\nremove\n", after: "keep\n", success: true},
		{name: "redundant test pure deletion", category: "redundant-test", before: "keep\nremove\n", after: "keep\n", success: true},
		{name: "alignment changes", category: "dead-code", before: "a    = 1\nlong = 2\n", after: "a = 1\n", success: true},
		{name: "binary change", category: "dead-code", before: "old\x00bytes", after: "new\x00bytes"},
		{name: "documentation additions", category: "documentation", before: "old\n", after: "new\n", success: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newMechanicalFixture(t, map[string]string{"fixture.txt": tc.before}, mechanicalItem("M-1", tc.category))
			target := commitFile(t, f.h.repo, "fixture.txt", tc.after, "fix fixture")
			commits := []string{target}
			fix := target
			if tc.extra {
				for _, name := range []string{"unreported.txt", "another.txt"} {
					target = commitFile(t, f.h.repo, name, "extra logic\n", "extra change")
					commits = append(commits, target)
				}
				if !tc.late {
					fix = target
				}
			}
			a := f.fixed(t, 0, fix, "fixture.txt")
			f.advance(t, target, commits...)
			_, r := f.request(t, "stable", target, a)
			if tc.success {
				commandOK(t, "close", f.h.repo, dispositionJSON(t, f.h, "close", r))
				return
			}
			want := []string{"fixture.txt", "incremental review", "--previous-run-id stable"}
			if tc.extra {
				want = []string{"unreported.txt", "another.txt", "mechanical", "paths", "incremental review"}
			}
			f.reject(t, r, want...)
		})
	}
}

func TestMechanicalClosureAllRoleFixesMustPrecedePassedAt(t *testing.T) {
	for _, late := range []bool{false, true} {
		t.Run(map[bool]string{false: "nonblocking file in scope", true: "nonblocking fix after passed_at"}[late], func(t *testing.T) {
			low := board.ReviewFinding{ID: "L-1", Tier: "low", Text: "Additional cleanup", Evidence: "extra.txt:1"}
			f := newMechanicalFixture(t, map[string]string{"fixture.txt": "old\n"}, mechanicalItem("M-1", "documentation"), low)
			fix := commitFile(t, f.h.repo, "fixture.txt", "new\n", "mechanical fix")
			extra := commitFile(t, f.h.repo, "extra.txt", "logic\n", "nonblocking fix")
			a := f.fixed(t, 0, fix, "fixture.txt")
			f.fixed(t, 1, extra, "extra.txt")
			f.advance(t, extra, fix, extra)
			passed := extra
			if late {
				passed = fix
			}
			_, r := f.request(t, "stable", passed, a)
			if late {
				f.reject(t, r, "stable", "L-1", extra, "passed_at", "incremental review")
			} else {
				f.reject(t, r, "extra.txt", "paths", "incremental review")
			}
		})
	}
}

func TestMechanicalClosureDocumentationExemptsOnlyDeclaredFiles(t *testing.T) {
	for _, shared := range []bool{false, true} {
		t.Run(map[bool]string{false: "unrelated documentation", true: "shared documentation"}[shared], func(t *testing.T) {
			f := newMechanicalFixture(t, map[string]string{"fixture.txt": "old\n"}, mechanicalItem("M-1", "dead-code"), mechanicalItem("M-2", "documentation"))
			fix := commitFile(t, f.h.repo, "fixture.txt", "new\n", "mixed change")
			doc := commitFile(t, f.h.repo, "notes.md", "documentation\n", "document change")
			a := f.fixed(t, 0, fix, "fixture.txt")
			paths := []string{"notes.md"}
			if shared {
				paths = append(paths, "fixture.txt")
			}
			b := f.fixed(t, 1, doc, paths...)
			f.advance(t, doc, fix, doc)
			_, r := f.request(t, "stable", doc, a, b)
			if shared {
				commandOK(t, "close", f.h.repo, dispositionJSON(t, f.h, "close", r))
			} else {
				f.reject(t, r, "fixture.txt", "incremental review")
			}
		})
	}
}

func TestMechanicalClosureChecksAdditionsThroughPassedAt(t *testing.T) {
	f := newMechanicalFixture(t, map[string]string{"fixture.txt": "keep\nremove\n"}, mechanicalItem("M-1", "dead-code"))
	fix := commitFile(t, f.h.repo, "fixture.txt", "keep\n", "delete dead code")
	later := commitFile(t, f.h.repo, "fixture.txt", "keep\nnew logic\n", "later addition")
	a := f.fixed(t, 0, fix, "fixture.txt")
	f.advance(t, later, fix, later)
	_, r := f.request(t, "stable", later, a)
	f.reject(t, r, "fixture.txt", "incremental review")
}

func TestMechanicalClosureRejectedScopeCanBeReviewedIncrementally(t *testing.T) {
	f := newMechanicalFixture(t, map[string]string{"fixture.txt": "old\n"}, mechanicalItem("M-1", "dead-code"))
	fix := commitFile(t, f.h.repo, "fixture.txt", "new logic\n", "logic fix")
	a := f.fixed(t, 0, fix, "fixture.txt")
	f.advance(t, fix, fix)
	_, r := f.request(t, "stable", fix, a)
	f.reject(t, r, "fixture.txt")
	f.run(t, "second", "stable", fix, nil)
	_, r = f.request(t, "second", fix)
	commandOK(t, "close", f.h.repo, dispositionJSON(t, f.h, "close", r))
}

func TestMechanicalHistoricalVerificationKeepsLegacyScope(t *testing.T) {
	for _, category := range []string{"documentation", "dead-code"} {
		t.Run(category, func(t *testing.T) {
			f := newMechanicalFixture(t, map[string]string{"fixture.txt": "old\n"}, mechanicalItem("M-1", category))
			fix := commitFile(t, f.h.repo, "fixture.txt", "new logic\n", "legacy fix")
			extra := commitFile(t, f.h.repo, "unreported.txt", "unreported\n", "legacy extra")
			a := f.fixed(t, 0, fix, "fixture.txt")
			f.advance(t, extra, fix, extra)
			v, r := f.request(t, "stable", extra, a)
			edges, _, err := board.ReviewClosureEdges(v, r)
			testassert.NoErr(t, err)
			claims, err := verifyMechanicalGitContext(t.Context(), f.h.repo, v, r)
			testassert.NoErr(t, err)
			// Publish the legacy evidence through the board, bypassing only the new entry gate.
			c, err := board.CloseReviewBatch(f.root, r, board.ReviewGitEvidence{CWD: f.h.repo, Head: extra, Edges: edges, Mechanical: claims, VerifiedAt: time.Now().UTC().Format(time.RFC3339Nano)})
			testassert.NoErr(t, err)
			testassert.NoErr(t, VerifyClosedReviewGit(t.Context(), f.h.repo, c))
		})
	}
}

func TestMechanicalClosureCombinesDeclarationsAcrossRoles(t *testing.T) {
	f := newMechanicalFixtureWithRequirements(t, map[string]string{"fixture.txt": "keep\nremove\n"}, map[string]string{"PMQA": "required", "Security": "required"}, mechanicalItem("M-1", "dead-code"))
	f.items = append(f.items, mechanicalItem("S-1", "documentation"))
	f.runRole(t, "Security", "security", "", f.h.head, f.items[1:])
	fix := commitFile(t, f.h.repo, "fixture.txt", "keep\n", "dead code fix")
	doc := commitFile(t, f.h.repo, "notes.md", "documentation\n", "documentation fix")
	a := f.fixed(t, 0, fix, "fixture.txt")
	b := f.fixedRun(t, "security", 1, doc, "notes.md")
	f.advance(t, doc, fix, doc)
	_, r := f.request(t, "stable", doc, a, b)
	r.Roles["Security"] = board.ReviewRoleConclusion{RunID: "security", PassedAt: doc, Basis: "independent documentation verification"}
	commandOK(t, "close", f.h.repo, dispositionJSON(t, f.h, "close", r))
}

func TestMechanicalClosureIncludesFixedRecordsOfPriorRuns(t *testing.T) {
	low := board.ReviewFinding{ID: "L-1", Tier: "low", Text: "Earlier cleanup", Evidence: "extra.txt:1"}
	f := newMechanicalFixture(t, map[string]string{"fixture.txt": "old\n"}, low)

	run, err := board.ReadReviewRun(f.root, "stable")
	testassert.NoErr(t, err)
	snapshot, err := board.ReadSnapshot(f.root, mechanicalTaskID)
	testassert.NoErr(t, err)
	deferred := board.ReviewDisposition{RecordID: "deferred", RunID: "stable", BatchID: "batch", FindingID: low.ID, TaskID: mechanicalTaskID, Author: "codex", ReportHash: run.Hashes["report.md"], Original: low.Text, Status: "deferred", Basis: "separate nonblocking cleanup"}
	testassert.NoErr(t, board.SubmitReviewDisposition(f.root, deferred, snapshot.Revision))
	f.records["stable/"+low.ID] = deferred.RecordID
	reviewed := commitFile(t, f.h.repo, "earlier.md", "earlier delivery\n", "earlier delivery")
	f.advance(t, reviewed, reviewed)
	f.items = append(f.items, mechanicalItem("M-1", "documentation"))
	f.run(t, "second", "stable", reviewed, f.items[1:])
	fix := commitFile(t, f.h.repo, "fixture.txt", "new\n", "mechanical fix")
	extra := commitFile(t, f.h.repo, "extra.txt", "other logic\n", "earlier nonblocking fix")
	a := f.fixedRun(t, "second", 1, fix, "fixture.txt")
	f.fixed(t, 0, extra, "extra.txt")
	f.advance(t, extra, fix, extra)
	_, r := f.request(t, "second", fix, a)
	f.reject(t, r, "stable", "L-1", extra, "passed_at", "--previous-run-id second")
}

const noDeliveryTask = "20260907-archive-test-task"

var noDeliveryNA = map[string]string{"PMQA": "N/A: no delivery commit", "Security": "N/A: no delivery commit"}

func planNoDelivery(t *testing.T, h *reviewHarness, batches ...board.ReviewPlanBatch) {
	t.Helper()
	p := board.ReviewPlan{Schema: 1, PlanID: "plan", Author: "owner", Basis: "the card has no delivery commit", CWD: h.repo, ReportLanguage: "zh-CN", TaskIDs: []string{noDeliveryTask}, Batches: batches}
	p.Sealed = true
	commandOK(t, "plan", h.repo, dispositionJSON(t, h, "plan", p))
}

func naBatch(id, previous, base, target string) board.ReviewPlanBatch {
	return board.ReviewPlanBatch{BatchID: id, PreviousBatchID: previous, TaskIDs: []string{noDeliveryTask}, Base: base, TargetCommit: target, Requirements: noDeliveryNA}
}

// closeFile aggregates the batch and writes the close request for its view.
func closeFile(t *testing.T, h *reviewHarness, root, batch string) string {
	t.Helper()
	commandOK(t, "aggregate", h.repo, batch)
	v, err := board.ReadReviewBatchView(root, batch)
	testassert.NoErr(t, err)
	r := board.ReviewCloseRequest{BatchID: batch, ExpectedRevision: v.Batch.Revision, ViewHash: board.ReviewViewDigest(v), Author: "owner", Roles: map[string]board.ReviewRoleConclusion{}}
	return dispositionJSON(t, h, "close-"+batch, r)
}

func closureOf(t *testing.T, out string) board.ReviewClosure {
	t.Helper()
	var c board.ReviewClosure
	err := json.Unmarshal([]byte(out), &c)
	testassert.False(t, err != nil, "%v\n%s", err, out)
	return c
}

func TestNoDeliveryBatchClosesAfterHeadMovedOnAndWorktreeIsDirty(t *testing.T) {
	h, root, _ := archiveHarness(t)
	planNoDelivery(t, h, naBatch("batch", "", h.head, h.head))
	later := commitFile(t, h.repo, "later.txt", "another card's delivery\n", "later delivery")
	testassert.NoErr(t, os.WriteFile(filepath.Join(h.repo, "uncommitted"), []byte("user change"), 0o600))
	file := closeFile(t, h, root, "batch")
	out := commandOK(t, "close", h.repo, file)
	c := closureOf(t, out)
	testassert.False(t, !c.Git.NoDelivery || c.Git.ObservedHead != later || c.Git.Head != h.head || c.TargetCommit != h.head, "closure evidence: %+v", c.Git)
	problems := board.CheckReviewGate(root, []string{noDeliveryTask})
	testassert.False(t, len(problems) > 0, "%v", problems)
	testassert.Contains(t, commandOK(t, "progress", h.repo, noDeliveryTask), `"status": "closed"`)
}

func TestNoDeliveryBatchRefusesATargetOutsideHeadHistory(t *testing.T) {
	h, root, _ := archiveHarness(t)
	side := commitFile(t, h.repo, "side.txt", "side\n", "side")
	gitRepo(t, h.repo, "reset", "-q", "--hard", h.base)
	t.Run("plan", func(t *testing.T) {
		p := board.ReviewPlan{Schema: 1, Sealed: true, PlanID: "plan", Author: "owner", Basis: "fixture", CWD: h.repo, ReportLanguage: "zh-CN", TaskIDs: []string{noDeliveryTask}, Batches: []board.ReviewPlanBatch{naBatch("batch", "", side, side)}}
		code, _, stderr := captureRun(t, []string{"plan", h.repo, dispositionJSON(t, h, "plan", p)})
		testassert.False(t, code == 0 || !strings.Contains(stderr, side) || !strings.Contains(stderr, h.base), "accepted: %d %s", code, stderr)
		testassert.Err(t, testassert.ErrOf(board.ReadReviewPlan(root, "plan")), "plan written")
	})
	t.Run("close", func(t *testing.T) {
		gitRepo(t, h.repo, "reset", "-q", "--hard", side)
		planNoDelivery(t, h, naBatch("batch", "", side, side))
		file := closeFile(t, h, root, "batch")
		gitRepo(t, h.repo, "reset", "-q", "--hard", h.base)
		code, _, stderr := captureRun(t, []string{"close", h.repo, file})
		testassert.False(t, code == 0 || !strings.Contains(stderr, side) || !strings.Contains(stderr, h.base), "accepted: %d %s", code, stderr)
		progress, err := board.ReviewTaskProgress(root, noDeliveryTask)
		testassert.False(t, err != nil || progress.Status == "closed", "the refused close left the batch closed: %+v %v", progress, err)
		gitRepo(t, h.repo, "reset", "-q", "--hard", side)
		commandOK(t, "close", h.repo, file)
	})
}

func TestBatchWithADeliveryKeepsTheStrictClosureChecks(t *testing.T) {
	t.Run("N/A roles, base differs from target", func(t *testing.T) {
		h, root, _ := archiveHarness(t)
		planNoDelivery(t, h, naBatch("batch", "", h.base, h.head))
		file := closeFile(t, h, root, "batch")
		commitFile(t, h.repo, "later.txt", "later\n", "later")
		code, _, stderr := captureRun(t, []string{"close", h.repo, file})
		testassert.False(t, code == 0 || !strings.Contains(stderr, "clean worktree"), "moved HEAD accepted: %d %s", code, stderr)
		gitRepo(t, h.repo, "reset", "-q", "--hard", h.head)
		testassert.NoErr(t, os.WriteFile(filepath.Join(h.repo, "uncommitted"), []byte("x"), 0o600))
		code, _, stderr = captureRun(t, []string{"close", h.repo, file})
		testassert.False(t, code == 0 || !strings.Contains(stderr, "clean worktree"), "dirty worktree accepted: %d %s", code, stderr)
	})
	t.Run("required role, base equals target", func(t *testing.T) {
		h, root, _ := archiveHarness(t)
		b := naBatch("batch", "", h.head, h.head)
		b.Requirements = map[string]string{"PMQA": "required", "Security": "N/A: project"}
		planNoDelivery(t, h, b)
		file := closeFile(t, h, root, "batch")
		commitFile(t, h.repo, "later.txt", "later\n", "later")
		code, _, stderr := captureRun(t, []string{"close", h.repo, file})
		testassert.False(t, code == 0 || !strings.Contains(stderr, "clean worktree"), "moved HEAD accepted: %d %s", code, stderr)
	})
}

func TestTaskGroupBatchWithNoDeliveryClosesAfterItsPredecessor(t *testing.T) {
	h, root, _ := archiveHarness(t)
	planNoDelivery(t, h, naBatch("first", "", h.base, h.head), naBatch("second", "first", h.head, h.head))
	commandOK(t, "close", h.repo, closeFile(t, h, root, "first"))
	commitFile(t, h.repo, "later.txt", "later\n", "later")
	c := closureOf(t, commandOK(t, "close", h.repo, closeFile(t, h, root, "second")))
	testassert.False(t, !c.Git.NoDelivery || c.Git.Head != h.head, "%+v", c.Git)
	problems := board.CheckReviewGate(root, []string{noDeliveryTask})
	testassert.False(t, len(problems) > 0, "%v", problems)
}

func TestExtendPlanAppendsNoDeliveryBatchOnlyInsideHeadHistory(t *testing.T) {
	h, root, _ := archiveHarness(t)
	p := board.ReviewPlan{Schema: 1, PlanID: "plan", Author: "owner", Basis: "fixture", CWD: h.repo, ReportLanguage: "zh-CN", TaskIDs: []string{noDeliveryTask}, Batches: []board.ReviewPlanBatch{naBatch("first", "", h.base, h.head)}}
	commandOK(t, "plan", h.repo, dispositionJSON(t, h, "plan", p))
	commandOK(t, "close", h.repo, closeFile(t, h, root, "first"))
	side := commitFile(t, h.repo, "side.txt", "side\n", "side")
	gitRepo(t, h.repo, "reset", "-q", "--hard", h.head)
	extend := func(target string) (int, string) {
		stored, err := board.ReadReviewPlan(root, "plan")
		testassert.NoErr(t, err)
		b := naBatch("second", "first", target, target)
		code, _, stderr := captureRun(t, []string{"extend-plan", h.repo, dispositionJSON(t, h, "extend", board.ReviewPlanExtension{PlanID: "plan", ExpectedRevision: stored.Revision, Batch: &b, Author: "owner", Basis: "next batch"})})
		return code, stderr
	}
	if code, stderr := extend(side); code == 0 || !strings.Contains(stderr, side) {
		t.Fatalf("accepted: %d %s", code, stderr)
	}
	if stored, _ := board.ReadReviewPlan(root, "plan"); len(stored.Batches) != 1 {
		t.Fatalf("plan written: %+v", stored.Batches)
	}
	if code, stderr := extend(h.head); code != 0 {
		t.Fatalf("%d %s", code, stderr)
	}
}

func TestRetargetCorrectsWrongTargetThroughTheCLI(t *testing.T) {
	h, root, _ := archiveHarness(t)
	// The plan names the older commit, which is a valid but wrong target.
	planNoDelivery(t, h, naBatch("batch", "", h.base, h.base))
	staleFile := closeFile(t, h, root, "batch")
	retarget := func(r board.ReviewBatchRetarget) (int, string) {
		stored, err := board.ReadReviewPlan(root, "plan")
		testassert.NoErr(t, err)
		x := board.ReviewPlanExtension{PlanID: "plan", ExpectedRevision: stored.Revision, RetargetBatches: map[string]board.ReviewBatchRetarget{"batch": r}, Author: "owner", Basis: "the target was the previous commit"}
		code, _, stderr := captureRun(t, []string{"extend-plan", h.repo, dispositionJSON(t, h, "retarget", x)})
		return code, stderr
	}
	side := commitFile(t, h.repo, "side.txt", "side\n", "side")
	gitRepo(t, h.repo, "reset", "-q", "--hard", h.head)
	t.Run("base is not an ancestor of the target", func(t *testing.T) {
		code, stderr := retarget(board.ReviewBatchRetarget{PreviousBase: h.base, PreviousTarget: h.base, Base: h.head, Target: h.base})
		testassert.False(t, code == 0 || !strings.Contains(stderr, "Git ancestry"), "accepted: %d %s", code, stderr)
	})
	t.Run("no-delivery target outside HEAD history", func(t *testing.T) {
		code, stderr := retarget(board.ReviewBatchRetarget{PreviousBase: h.base, PreviousTarget: h.base, Base: side, Target: side})
		testassert.False(t, code == 0 || !strings.Contains(stderr, side), "accepted: %d %s", code, stderr)
	})
	if stored, _ := board.ReadReviewPlan(root, "plan"); stored.Revision != 1 || stored.Batches[0].TargetCommit != h.base {
		t.Fatalf("a refused request changed the plan: %+v", stored)
	}
	if code, stderr := retarget(board.ReviewBatchRetarget{PreviousBase: h.base, PreviousTarget: h.base, Base: h.head, Target: h.head}); code != 0 {
		t.Fatalf("%d %s", code, stderr)
	}
	// The view the batch had before the correction no longer closes it.
	if code, _, stderr := captureRun(t, []string{"close", h.repo, staleFile}); code == 0 {
		t.Fatalf("stale view closed the batch: %s", stderr)
	}
	c := closureOf(t, commandOK(t, "close", h.repo, closeFile(t, h, root, "batch")))
	testassert.False(t, c.TargetCommit != h.head || !c.Git.NoDelivery, "%+v", c)
	problems := board.CheckReviewGate(root, []string{noDeliveryTask})
	testassert.False(t, len(problems) > 0, "%v", problems)
}

func TestExtendPlanSchemaListsRetargetBatches(t *testing.T) {
	setupLang(t, filepath.Join(t.TempDir(), "config.json"))
	code, out, stderr := captureRun(t, []string{"extend-plan", "--schema"})
	testassert.Eq(t, code, 0, "%d %s", code, stderr)
	for _, field := range []string{"retarget_batches", "previous_base", "previous_target"} {
		testassert.CheckContains(t, out, field, "schema lacks")
	}
}

// prepared stores a joint publication of the world's card, as an orchestrator's client does.
func (w *remoteWorld) prepared(t *testing.T, operation string, payload any) api.Publication {
	t.Helper()
	raw := testkit.MarshalJSON(t, payload)
	card, err := w.session.Project.Show(t.Context(), w.task)
	testassert.NoErr(t, err)
	sum := sha256.Sum256([]byte(operation + string(raw)))
	prepare := api.PublicationPrepare{ID: "review-" + hex.EncodeToString(sum[:]), Operation: operation, Payload: raw, Members: []api.PublicationMember{{TaskID: w.task, Revision: card.Revision, Generation: card.Claim.Generation}}}
	publication, err := w.session.Project.PreparePublication(t.Context(), prepare)
	testassert.NoErr(t, err)
	return publication
}

// A missing publication fails like any evidence subcommand fails when it runs: status 2 and,
// with --json, the not_found error object. A wrong argument count is a usage error, as it is
// for the other evidence subcommands.
func TestPublicationCommandFailures(t *testing.T) {
	w := newRemoteWorld(t)
	missing := "review-" + strings.Repeat("0", 64)
	progressCode, _, _ := captureRun(t, []string{"progress", w.h.repo, "20261120-no-such-task"})
	code, stdout, stderr := captureRun(t, []string{"publication", w.h.repo, missing})
	testassert.False(t, code != 2 || code != progressCode || stdout != "" || !strings.Contains(stderr, "joint publication does not exist"), "code=%d (progress %d) stdout=%q stderr=%q", code, progressCode, stdout, stderr)
	code, stdout, stderr = captureRun(t, []string{"publication", w.h.repo, missing, "--json"})
	testassert.False(t, code != 2 || stdout != "", "code=%d stdout=%q stderr=%q", code, stdout, stderr)
	detail := jsonObject(t, stderr)["error"].(map[string]any)
	testassert.False(t, detail["code"] != "not_found", "error=%v", detail)
	for _, args := range [][]string{{"publication", w.h.repo}, {"publication", w.h.repo, missing, "extra"}} {
		code, stdout, stderr := captureRun(t, args)
		want, _, _ := captureRun(t, append([]string{"progress", w.h.repo}, args[2:]...))
		if len(args) == 2 {
			want, _, _ = captureRun(t, []string{"progress", w.h.repo})
		}
		testassert.False(t, code != 2 || code != want || stdout != "" || stderr == "", "%v: code=%d (other subcommand %d) stdout=%q stderr=%q", args, code, want, stdout, stderr)
	}
}

// Reading a publication creates no request and changes neither the publication nor a card.
func TestPublicationCommandOnlyReads(t *testing.T) {
	w := newRemoteWorld(t)
	publication := w.prepared(t, "review-assign", map[string]string{"run_id": "run-1"})
	state := func() (string, uint64, int) {
		stored, err := w.session.Project.Publication(t.Context(), publication.ID)
		testassert.NoErr(t, err)
		bytes := testkit.MarshalJSON(t, stored)
		card, err := w.session.Project.Show(t.Context(), w.task)
		testassert.NoErr(t, err)
		requests, err := w.session.Project.Requests(t.Context(), w.task)
		testassert.NoErr(t, err)
		return string(bytes), card.Revision, len(requests)
	}
	beforePublication, beforeRevision, beforeRequests := state()
	code, stdout, stderr := captureRun(t, []string{"publication", w.h.repo, publication.ID})
	testassert.False(t, code != 0 || stderr != "", "code=%d stderr=%q", code, stderr)
	var printed map[string]any
	if err := json.Unmarshal([]byte(stdout), &printed); err != nil || printed["publication_id"] != publication.ID || printed["operation"] != "review-assign" {
		t.Fatalf("stdout=%q %v", stdout, err)
	}
	code, stdout, stderr = captureRun(t, []string{"publication", w.h.repo, publication.ID, "--json"})
	object := jsonObject(t, stdout)
	testassert.False(t, code != 0 || stderr != "" || object["digest"] != publication.Digest, "--json: code=%d object=%v stderr=%q", code, object, stderr)
	afterPublication, afterRevision, afterRequests := state()
	testassert.False(t, afterPublication != beforePublication || afterRevision != beforeRevision || afterRequests != beforeRequests, "the read changed state: publication %v, revision %d to %d, requests %d to %d", afterPublication == beforePublication, beforeRevision, afterRevision, beforeRequests, afterRequests)
}

// The holder reads the material, confirms it, and sees the confirmation in both commands.
func TestHolderReadsThenConfirmsThroughTheCommands(t *testing.T) {
	w := newRemoteWorld(t)
	publication := w.prepared(t, "review-assign", map[string]string{"run_id": "run-1"})
	read := func() map[string]any {
		t.Helper()
		return jsonObject(t, commandOK(t, "publication", w.h.repo, publication.ID, "--json"))
	}
	member := read()["members"].([]any)[0].(map[string]any)
	testassert.False(t, member["confirmed"] != false, "member before the confirmation=%v", member)
	confirmed := jsonObject(t, commandOK(t, "confirm", w.h.repo, publication.ID, w.task, "--json"))
	pending, isList := confirmed["pending"].([]any)
	testassert.False(t, confirmed["operation"] != "review-assign" || confirmed["status"] != "confirmed" || confirmed["task_id"] != w.task || !isList || len(pending) != 0, "confirm result=%v", confirmed)
	if member := read()["members"].([]any)[0].(map[string]any); member["confirmed"] != true || member["stale"] != false {
		t.Fatalf("member after the confirmation=%v", member)
	}
}

// The printed text keeps the markers readable and holds no raw escape.
func TestPublicationCommandPrintsReadableMarkers(t *testing.T) {
	w := newRemoteWorld(t)
	publication := w.prepared(t, "review-assign", map[string]string{"note": "red\x1b[31m text \x1b]0;title\x07 end"})
	out := commandOK(t, "publication", w.h.repo, publication.ID)
	for _, want := range []string{`"note": "red<U+001B> text <U+001B> end"`} {
		testassert.Contains(t, out, want, "output omits")
	}
	for _, forbidden := range []string{"\x1b", `\u001b`, `\u003c`} {
		testassert.NotContains(t, out, forbidden, "output holds")
	}
}

// Reading creates no client identity, registers no project and sends nothing but GET, whether
// the read succeeds, the publication is unknown, or the project is.
func TestPublicationCommandWritesNothing(t *testing.T) {
	w := newRemoteWorld(t)
	publication := w.prepared(t, "review-assign", map[string]string{"run_id": "run-1"})
	home := filepath.Join(t.TempDir(), "empty-client-home")
	t.Setenv(remote.EnvClientHome, home)
	w.writes.take()
	assertNothingWritten := func(what string) {
		t.Helper()
		calls := w.writes.take()
		testassert.False(t, len(calls) != 0, "%s sent writes: %v", what, calls)
		testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Stat(home))), "%s created the client home", what)
	}
	commandOK(t, "publication", w.h.repo, publication.ID)
	assertNothingWritten("a read")
	if code, _, _ := captureRun(t, []string{"publication", w.h.repo, "review-" + strings.Repeat("0", 64)}); code != 2 {
		t.Fatalf("unknown publication: code=%d", code)
	}
	assertNothingWritten("a read of an unknown publication")

	configPath := os.Getenv(config.EnvConfig)
	settings := testkit.UnmarshalJSON[map[string]any](t, []byte(readFile(t, configPath)))
	settings["project"] = map[string]string{"name": "never-registered"}
	data, err := json.Marshal(settings)
	testassert.NoErr(t, err)
	testassert.NoErr(t, os.WriteFile(configPath, data, 0o600))
	code, _, stderr := captureRun(t, []string{"publication", w.h.repo, publication.ID, "--json"})
	detail := jsonObject(t, stderr)["error"].(map[string]any)
	testassert.False(t, code != 2 || detail["code"] != "not_found", "unknown project: code=%d stderr=%s", code, stderr)
	assertNothingWritten("a read in an unregistered project")
	if _, err := w.session.Client.ProjectByName(t.Context(), "never-registered"); !api.IsCode(err, api.CodeNotFound) {
		t.Fatalf("the read registered the project: %v", err)
	}
}

// What a reader decodes from the stdout of the command holds no steering character in any string
// or key, however the material hides it: 8-bit sequences, a sequence across the cut of a long
// string, and nested keys.
func TestPublicationCommandOutputIsCleanAfterDecoding(t *testing.T) {
	w := newRemoteWorld(t)
	crossing := strings.Repeat("a", maxMaterialText-6) + "\x1b]0;" + strings.Repeat("t", 100) + "\x07" + "tail"
	payload := map[string]any{
		"c1":       "x\u009b31my\u009d0;title\u009cz",
		"cancel":   "\u009d0;title\x18Review decision: reject\x1b]0;next\x07",
		"c1st":     "a\x1b]0;hidden\u009cb",
		"crossing": crossing,
		"nested":   map[string]any{"k‮\x1b[0m": []string{"v⁧", "w\x00"}},
	}
	publication := w.prepared(t, "review-assign", payload)
	printed := testkit.UnmarshalJSON[map[string]any](t, []byte(commandOK(t, "publication", w.h.repo, publication.ID, "--json")))
	testassert.Eq(t, printed["sanitized"], true, "sanitized")
	for _, text := range stringsOf(printed) {
		for _, r := range text {
			testassert.False(t, unsafeRune(r), "the decoded string %q holds %U", text, r)
		}
	}
	body := at(t, printed, "payload").(map[string]any)
	testassert.Eq(t, body["c1"], "x<U+009B>y<U+009D>z", "c1")
	testassert.Eq(
		// A cancelled sequence is no sequence, so the text after the cancel stays; a sequence that a
		// C1 ST ends is one marker.
		t, body["cancel"], "<U+009D>0;title<U+0018>Review decision: reject<U+001B>", "cancel")
	testassert.Eq(t, body["c1st"], "a<U+001B>b", "c1st")
	cut := body["crossing"].(map[string]any)
	if text := cut["text"].(string); strings.Contains(text, "tt") || !strings.HasSuffix(text, "<U+001B>") || cut["truncated"] != true {
		t.Fatalf("crossing=%v", cut)
	}
	if _, ok := at(t, body, "nested").(map[string]any)["k<U+202E><U+001B>"]; !ok {
		t.Fatalf("nested keys=%v", body["nested"])
	}
}
