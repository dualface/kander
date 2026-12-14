//go:build unix

package review

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
	"github.com/spf13/cobra"
)

func commandOK(t *testing.T, args ...string) string {
	t.Helper()
	code, out, stderr := captureRun(t, args)
	testassert.Eq(t, code, 0, "%v: %d %s", args, code, stderr)
	return out
}

func TestMalformedReviewCanBeInterpretedThroughCLI(t *testing.T) {
	h, root, args := archiveHarness(t)
	id := "20260907-archive-test-task"
	snapshot, err := board.ReadSnapshot(root, id)
	testassert.NoErr(t, err)
	testassert.NoErr(t, board.UpdateDocument(root, id, board.UpdateOptions{Document: "spec.md", ExpectedRevision: snapshot.Revision, Text: snapshot.Text + "\n## SUMMARY\n\nFixture delivery verified.\n"}))
	testassert.False(t, moveCard(id, "review", board.MoveOptions{}) != 0 || moveCard(id, "working", board.MoveOptions{Owner: "codex", Decision: "user-reclaim"}) != 0, "claim fixture")
	requirements := map[string]string{"PMQA": "required", "Security": "N/A: project"}
	p := board.ReviewPlan{Schema: 1, Sealed: true, PlanID: "cycle", Author: "coordinator", Basis: "report interpretation", CWD: h.repo, ReportLanguage: "zh-CN", TaskIDs: []string{id}, Batches: []board.ReviewPlanBatch{{BatchID: "batch", TaskIDs: []string{id}, Base: h.base, TargetCommit: h.head, Requirements: requirements}}}
	commandOK(t, "plan", h.repo, dispositionJSON(t, h, "plan", p))
	t.Setenv("FAKE_CODEX_REPORT", emptyStructuredReview+"No findings in either section.")
	code, output, stderr := captureRun(t, args)
	testassert.False(t, code != 0 || !strings.Contains(stderr, "interpret") || !strings.Contains(stderr, "stable"), "formatting became execution failure: %d %s", code, stderr)
	run, err := board.ReadReviewRun(root, "stable")
	testassert.False(t, err != nil || run.ExecutionStatus != "ok" || run.ExitCode != 0, "execution facts: %+v %v", run, err)
	if code, retry, _ := captureRun(t, args); code != 0 || retry != output {
		t.Fatal("same-ID retry lost original")
	}
	testassert.Contains(t, commandOK(t, "aggregate", h.repo, "batch"), `"findings_status": "pending"`)
	testassert.Contains(t, commandOK(t, "progress", h.repo, id), "interpretation:stable")
	testassert.NotEq(t, moveCard(id, "done", board.MoveOptions{Result: "completed"}), 0, "pending batch completed")
	m := board.ReviewInterpretation{RunID: "stable", ReportHash: run.Hashes["report.md"], Author: "receiver", Basis: "Complete report read: both arrays are empty and the explicit conclusion states no findings.", Complete: true, Findings: board.ReviewFindings{Findings: []board.ReviewFinding{}, NonBlocking: []board.ReviewFinding{}}, NoFindings: &board.ReviewReportQuote{StartLine: 2, EndLine: 3, Quote: "{\"FINDINGS\":[],\"NON_BLOCKING\":[]}\n```No findings in either section."}}
	input := dispositionJSON(t, h, "interpret", m)
	commandOK(t, "interpret", h.repo, input)
	commandOK(t, "interpret", h.repo, input)
	commandOK(t, "assign", h.repo, dispositionJSON(t, h, "assignment", board.ReviewAssignment{RunID: "stable", BatchID: "batch", Author: "receiver", Basis: "explicit zero findings", Items: map[string][]string{}}))
	v, err := board.ReadReviewBatchView(root, "batch")
	testassert.NoErr(t, err)
	r := board.ReviewCloseRequest{BatchID: "batch", ExpectedRevision: v.Batch.Revision, ViewHash: board.ReviewViewDigest(v), Author: "coordinator", Roles: map[string]board.ReviewRoleConclusion{"PMQA": {RunID: "stable", PassedAt: h.head, Basis: "verified original and interpretation"}}}
	commandOK(t, "close", h.repo, dispositionJSON(t, h, "close", r))
	testassert.Eq(t, moveCard(id, "done", board.MoveOptions{Result: "completed"}), 0, "interpreted batch cannot finish")
	after, err := board.ReadReviewRun(root, "stable")
	testassert.False(t, err != nil || !reflect.DeepEqual(run, after), "original execution metadata rewritten: %v", err)
	saved, err := board.ReadReviewOriginal(root, "stable", "report.md")
	testassert.False(t, err != nil || string(saved) != output, "interpretation rewrote original report")
}

func TestAdvanceAndExtensionRejectOtherWorktree(t *testing.T) {
	h, _, _ := archiveHarness(t)
	id := "20260907-archive-test-task"
	requirements := map[string]string{"PMQA": "N/A: fixture", "Security": "N/A: fixture"}
	p := board.ReviewPlan{Schema: 1, PlanID: "cycle", Author: "coordinator", Basis: "CWD binding", CWD: h.repo, ReportLanguage: "zh-CN", TaskIDs: []string{id}, Batches: []board.ReviewPlanBatch{{BatchID: "batch", TaskIDs: []string{id}, Base: h.base, TargetCommit: h.head, Requirements: requirements}}}
	commandOK(t, "plan", h.repo, dispositionJSON(t, h, "plan", p))
	other := filepath.Join(h.root, "other-worktree")
	if _, _, code, err := gitCommand([]string{"worktree", "add", "--detach", other, h.head}, h.repo, ""); err != nil || code != 0 {
		t.Fatalf("worktree: %d %v", code, err)
	}
	next := commitFile(t, other, "fix.txt", "fix", "fix")
	x := board.ReviewBatchAdvance{BatchID: "batch", ExpectedRevision: 1, Advance: board.ReviewAdvance{PreviousTarget: h.head, Target: next, Reason: "fix", Deliveries: map[string]string{next: id}}}
	for _, args := range [][]string{{"advance", other, dispositionJSON(t, h, "advance", x)}, {"extend-plan", other, dispositionJSON(t, h, "extension", board.ReviewPlanExtension{PlanID: "cycle", ExpectedRevision: 1, Seal: true, Author: "coordinator", Basis: "seal"})}} {
		code, _, stderr := captureRun(t, args)
		testassert.False(t, code == 0 || !strings.Contains(stderr, "plan CWD mismatch"), "other worktree accepted: %d %s", code, stderr)
	}
}

func TestMechanicalAssessmentRequiresActualGitScope(t *testing.T) {
	h := newCodexHarness(t)
	next := commitFile(t, h.repo, "README.md", "Document the actual behavior.\n", "docs")
	item := board.ReviewFinding{ID: "PM-01", Tier: "medium", Text: "Documentation mismatch"}
	d := board.ReviewDisposition{RecordID: "fix", RunID: "pm", FindingID: item.ID, TaskID: "20260907-mechanical-task", Status: "fixed", Mechanical: "documentation", ReportHash: strings.Repeat("a", 64), FixCommit: next}
	v := board.ReviewBatchView{Runs: []board.ReviewRunView{{Run: board.ReviewRun{ReviewInput: board.ReviewInput{RunID: "pm", Commit: h.head, Role: "PM"}}, Findings: &board.ReviewFindings{Findings: []board.ReviewFinding{item}}, Records: []board.ReviewDisposition{d}}}}
	r := board.ReviewCloseRequest{Author: "main", Roles: map[string]board.ReviewRoleConclusion{"PM": {RunID: "pm", PassedAt: next}}}
	testassert.Err(t, testassert.ErrOf(verifyMechanicalGit(h.repo, v, r)), "author tag alone bypassed re-review")
	patch, _, code, err := gitCommand([]string{"diff", "--no-ext-diff", "--no-textconv", "--no-renames", "--binary", "--full-index", "--no-color", h.head, next, "--", ":(literal)README.md"}, h.repo, "")
	testassert.False(t, err != nil || code != 0, err)
	a := board.ReviewMechanicalAssessment{RecordID: d.RecordID, Finding: board.FindingRef{RunID: "pm", FindingID: item.ID}, TaskID: d.TaskID, Author: "main", Category: "documentation", ReportedCategory: "", ReportHash: d.ReportHash, FixCommit: next, Basis: "Main agent confirms definition despite absent reviewer label", Facts: "Compared changed sentence with actual behavior; no logic change", Paths: []string{"README.md"}, DiffHash: board.ReviewDigest([]byte(patch))}
	r.Mechanical = []board.ReviewMechanicalAssessment{a}
	testassert.NoErr(t, testassert.ErrOf(verifyMechanicalGit(h.repo, v, r)))
	for _, mutate := range []func(*board.ReviewMechanicalAssessment){func(a *board.ReviewMechanicalAssessment) { a.DiffHash = strings.Repeat("b", 64) }, func(a *board.ReviewMechanicalAssessment) { a.Paths = []string{"missing.md"} }, func(a *board.ReviewMechanicalAssessment) { a.Facts = "" }, func(a *board.ReviewMechanicalAssessment) { a.ReportedCategory = "documentation" }} {
		bad := a
		mutate(&bad)
		r.Mechanical = []board.ReviewMechanicalAssessment{bad}
		testassert.Err(t, testassert.ErrOf(verifyMechanicalGit(h.repo, v, r)), "unverified mechanical claim accepted")
	}
	testassert.NoErr(t, testassert.ErrOf(os.Stat(filepath.Join(h.repo, "README.md"))))
}

func TestAdvanceWithoutPlanExplainsRecovery(t *testing.T) {
	h, _, args := archiveHarness(t)
	t.Setenv("FAKE_CODEX_REPORT", emptyStructuredReview)
	commandOK(t, args...)
	next := commitFile(t, h.repo, "fix.txt", "fix", "fix")
	x := board.ReviewBatchAdvance{BatchID: "batch", ExpectedRevision: 1, Advance: board.ReviewAdvance{PreviousTarget: h.head, Target: next, Reason: "member fix", Deliveries: map[string]string{next: "20260907-archive-test-task"}}}
	code, _, stderr := captureRun(t, []string{"advance", h.repo, dispositionJSON(t, h, "advance-unplanned", x)})
	testassert.False(t, code == 0 || !strings.Contains(stderr, "batch has no review plan; create its plan before advancing"), "%d %s", code, stderr)
	id := "20260907-archive-test-task"
	p := board.ReviewPlan{Schema: 1, Sealed: true, PlanID: "adopt", Author: "main", Basis: "adopt existing batch before advance", CWD: h.repo, ReportLanguage: "zh-CN", TaskIDs: []string{id}, Batches: []board.ReviewPlanBatch{{BatchID: "batch", TaskIDs: []string{id}, Base: h.base, TargetCommit: h.head, Requirements: map[string]string{"PMQA": "required", "Security": "N/A: project"}}}}
	commandOK(t, "plan", h.repo, dispositionJSON(t, h, "adopt", p))
	commandOK(t, "advance", h.repo, dispositionJSON(t, h, "advance-planned", x))
}

const emptyStructuredReview = "```kander-findings\n{\"FINDINGS\":[],\"NON_BLOCKING\":[]}\n```"

func dispositionJSON(t *testing.T, h *reviewHarness, name string, value any) string {
	t.Helper()
	data := testkit.MarshalJSON(t, value)
	path := filepath.Join(h.root, name+".json")
	testassert.NoErr(t, os.WriteFile(path, data, 0600))
	return path
}
func TestDispositionCLIClosesOnlyCompleteRolesAtActualHead(t *testing.T) {
	h, root, args := archiveHarness(t)
	id := "20260907-archive-test-task"
	requirements := map[string]string{"PMQA": "required", "Security": "N/A: project"}
	p := board.ReviewPlan{Schema: 1, Sealed: true, PlanID: "cycle", Author: "coordinator", Basis: "本轮任务契约与仓库规则", CWD: h.repo, ReportLanguage: "zh-CN", TaskIDs: []string{id}, Batches: []board.ReviewPlanBatch{{BatchID: "batch", TaskIDs: []string{id}, Base: h.base, TargetCommit: h.head, Requirements: requirements}}}
	code, _, stderr := captureRun(t, []string{"plan", h.repo, dispositionJSON(t, h, "plan", p)})
	testassert.Eq(t, code, 0, "plan %d %s", code, stderr)
	t.Setenv("FAKE_CODEX_REPORT", emptyStructuredReview)
	code, _, stderr = captureRun(t, args)
	testassert.Eq(t, code, 0, "run %d %s", code, stderr)
	assign := func(run string) {
		t.Helper()
		a := board.ReviewAssignment{RunID: run, BatchID: "batch", Author: "coordinator", Basis: "完整报告无 finding", Items: map[string][]string{}}
		code, _, stderr := captureRun(t, []string{"assign", h.repo, dispositionJSON(t, h, run+"-assignment", a)})
		testassert.Eq(t, code, 0, "assign %d %s", code, stderr)
	}
	assign("stable")
	v, err := board.ReadReviewBatchView(root, "batch")
	testassert.NoErr(t, err)
	r := board.ReviewCloseRequest{BatchID: "batch", ExpectedRevision: v.Batch.Revision, ViewHash: board.ReviewViewDigest(v), Author: "coordinator", Roles: map[string]board.ReviewRoleConclusion{"PM": {RunID: "stable", PassedAt: h.head, Basis: "已独立验证"}}}
	code, _, stderr = captureRun(t, []string{"close", h.repo, dispositionJSON(t, h, "close", r)})
	testassert.NotEq(t, code, 0, "historical role closed a two-key batch")
	r.Roles = map[string]board.ReviewRoleConclusion{"PMQA": {RunID: "stable", PassedAt: h.head, Basis: "已独立验证"}}
	file := dispositionJSON(t, h, "close", r)
	testassert.NoErr(t, os.WriteFile(filepath.Join(h.repo, "uncommitted"), []byte("user change"), 0600))
	code, _, stderr = captureRun(t, []string{"close", h.repo, file})
	testassert.False(t, code == 0 || !strings.Contains(stderr, "clean worktree"), "dirty head accepted: %d %s", code, stderr)
	testassert.NoErr(t, os.Remove(filepath.Join(h.repo, "uncommitted")))
	code, out, stderr := captureRun(t, []string{"close", h.repo, file})
	testassert.False(t, code != 0 || !strings.Contains(out, `"PMQA": "PASS"`), "close %d %s %s", code, out, stderr)
	closure := testkit.UnmarshalJSON[board.ReviewClosure](t, []byte(out))
	commitFile(t, h.repo, "later.txt", "later delivery", "later delivery")
	err = VerifyClosedReviewGit(context.Background(), h.repo, closure)
	testassert.NoErr(t, err, "historical closure failed at later HEAD", err)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	testassert.Err(t, VerifyClosedReviewGit(ctx, h.repo, closure), "canceled recovery accepted")
	code, out, stderr = captureRun(t, []string{"progress", h.repo, id})
	testassert.False(t, code != 0 || !strings.Contains(out, `"status": "closed"`), "progress %d %s %s", code, out, stderr)
}
func TestIncrementalTaskReviewReadsFailingAuthorEvidenceAndRejectsWrongSources(t *testing.T) {
	h, root, args := archiveHarness(t)
	id := "20260907-archive-test-task"
	s, err := board.ReadSnapshot(root, id)
	testassert.NoErr(t, err)
	testassert.NoErr(t, board.WithTransaction(root, board.LockScope{Tasks: []string{id}}, func(tx *board.Transaction) error {
		return tx.Put(id, "spec.md", strings.Replace(s.Text, "- TASK_BRANCH: task\n", "- OWNER: codex\n- TASK_BRANCH: task\n", 1))
	}))
	f := board.ReviewFinding{ID: "PM-01", Tier: "medium", Text: "必须修复的原始缺陷", Evidence: "base.txt:1"}
	report := board.ReviewFindings{Findings: []board.ReviewFinding{f}, NonBlocking: []board.ReviewFinding{}}
	bytes, _ := json.Marshal(report)
	t.Setenv("FAKE_CODEX_REPORT", "```kander-findings\n"+string(bytes)+"\n```")
	code, _, stderr := captureRun(t, args)
	testassert.Eq(t, code, 0, "%d %s", code, stderr)
	testassert.NoErr(t, board.AssignReviewFindings(root, board.ReviewAssignment{RunID: "stable", BatchID: "batch", Author: "coordinator", Basis: "按范围归属", Items: map[string][]string{f.ID: {id}}}))
	run, err := board.ReadReviewRun(root, "stable")
	testassert.NoErr(t, err)
	d := board.ReviewDisposition{RecordID: "author-confirmed", RunID: run.RunID, BatchID: run.BatchID, FindingID: f.ID, TaskID: id, Author: "codex", ReportHash: run.Hashes["report.md"], Original: f.Text, Status: "confirmed", Basis: "执行端核实具体触发路径"}
	s, err = board.ReadSnapshot(root, id)
	testassert.NoErr(t, err)
	code, _, stderr = captureRun(t, []string{"disposition", h.repo, dispositionJSON(t, h, "author", d), itoa(int(s.Revision))})
	testassert.Eq(t, code, 0, "author %d %s", code, stderr)
	context, err := board.ReviewIncrementalContext(root, "stable")
	testassert.False(t, err != nil || !strings.Contains(string(context), d.Basis), "semantic FAIL context rejected: %s %v", context, err)
	next := commitFile(t, h.repo, "fix.txt", "fix", "fix")
	advance := board.ReviewAdvance{PreviousTarget: h.head, Target: next, Reason: "本批任务修复", Deliveries: map[string]string{next: id}}
	advanceFile := dispositionJSON(t, h, "advance", advance)
	t.Setenv("FAKE_CODEX_REPORT", emptyStructuredReview)
	nextArgs := []string{"codex", "--task", id, "--batch-id", "batch", "--run-id", "next", "--previous-run-id", "stable", "--advance-file", advanceFile, h.repo, h.base, next, "PMQA", "原始目标", "实现由其他 Agent 完成。\n独立核对补充材料。"}
	code, _, stderr = captureRun(t, nextArgs)
	testassert.Eq(t, code, 0, "automatic incremental %d %s", code, stderr)
	prompt, err := board.ReadReviewOriginal(root, "next", "prompt.txt")
	testassert.False(t, err != nil || !strings.Contains(string(prompt), f.Text) || !strings.Contains(string(prompt), d.Basis) || !strings.Contains(string(prompt), "PREVIOUS_RUN_ID: stable") || !strings.Contains(string(prompt), nextArgs[len(nextArgs)-1]), "missing verbatim evidence %s %v", prompt, err)
	testassert.False(t, strings.Contains(string(prompt), "KANDER_AUTOMATIC_CONTEXT_BYTES:") || strings.Contains(string(prompt), "Caller supplemental context (verbatim;"), "internal framing exposed in prompt")
	frozen, err := board.ReadReviewOriginal(root, "next", "review-context.md")
	testassert.False(t, err != nil || !strings.HasPrefix(string(frozen), "KANDER_AUTOMATIC_CONTEXT_BYTES:"), "frozen context framing changed")
	// A retry uses the original context, even though the batch now contains next.
	code, _, stderr = captureRun(t, nextArgs)
	testassert.Eq(t, code, 0, "incremental replay %d %s", code, stderr)
	changedSupplement := append([]string{}, nextArgs...)
	changedSupplement[len(changedSupplement)-1] = "changed caller context"
	if code, _, _ := captureRun(t, changedSupplement); code == 0 {
		t.Fatal("changed supplemental context replay accepted")
	}
	wrong := append([]string{}, nextArgs...)
	wrong[4] = "wrong-batch"
	if code, _, _ := captureRun(t, wrong); code == 0 {
		t.Fatal("wrong identity accepted")
	}
	s, err = board.ReadSnapshot(root, id)
	testassert.NoErr(t, err)
	testassert.NoErr(t, os.WriteFile(filepath.Join(s.Entry.Path, "reviews", "stable", "dispositions", d.RecordID+".json"), []byte("tampered"), 0600))
	testassert.Err(t, testassert.ErrOf(board.ReviewIncrementalContext(root, "stable")), "tampered author original accepted")
}
func TestClosureRejectsUnrelatedGitFixCommit(t *testing.T) {
	h := newCodexHarness(t)
	testassert.Err(t, verifyGitEdge(h.repo, board.ReviewGitEdge{Ancestor: h.head, Descendant: h.base}), "reversed ancestry accepted")
	testassert.Err(t, verifyGitEdge(h.repo, board.ReviewGitEdge{Ancestor: strings.Repeat("f", 40), Descendant: h.head}), "missing fix object accepted")
}

func TestNonGitExplicitNAPlanCanCompleteReviewGate(t *testing.T) {
	h, root, _ := archiveHarness(t)
	id := "20260907-archive-test-task"
	cwd := filepath.Join(h.root, "non-git")
	testassert.NoErr(t, os.Mkdir(cwd, 0700))
	requirements := map[string]string{"PMQA": "N/A: review disabled by user", "Security": "N/A: review disabled by user"}
	p := board.ReviewPlan{Schema: 1, Sealed: true, PlanID: "non-git", Author: "owner", Basis: "用户关闭审核，非 Git 项目", CWD: cwd, ReportLanguage: "zh-CN", TaskIDs: []string{id}, Batches: []board.ReviewPlanBatch{{BatchID: "non-git", TaskIDs: []string{id}, Base: "N/A", TargetCommit: "N/A", Requirements: requirements}}}
	if code, _, stderr := captureRun(t, []string{"plan", cwd, dispositionJSON(t, h, "non-git-plan", p)}); code != 0 {
		t.Fatalf("plan %d %s", code, stderr)
	}
	view, err := board.ReadReviewBatchView(root, "non-git")
	testassert.NoErr(t, err)
	r := board.ReviewCloseRequest{BatchID: "non-git", ExpectedRevision: view.Batch.Revision, ViewHash: board.ReviewViewDigest(view), Author: "owner", Roles: map[string]board.ReviewRoleConclusion{}}
	code, out, stderr := captureRun(t, []string{"close", cwd, dispositionJSON(t, h, "non-git-close", r)})
	testassert.False(t, code != 0 || !strings.Contains(out, `"not_applicable"`), "non-Git N/A failed: %d %s %s", code, out, stderr)
}

// record submits one author record for a finding of a run, as the owner would.
func (f *mechanicalFixture) record(t *testing.T, runID string, item board.ReviewFinding, recordID, previous, fix string) {
	t.Helper()
	run, err := board.ReadReviewRun(f.root, runID)
	testassert.NoErr(t, err)
	d := board.ReviewDisposition{RecordID: recordID, PreviousRecordID: previous, RunID: runID, BatchID: "batch", FindingID: item.ID, TaskID: mechanicalTaskID, Author: "codex", ReportHash: run.Hashes["report.md"], Original: item.Text, Status: "fixed", Basis: "fixture fix", FixCommit: fix, Verification: "fixture verification"}
	s, err := board.ReadSnapshot(f.root, mechanicalTaskID)
	testassert.NoErr(t, err)
	testassert.NoErr(t, board.SubmitReviewDisposition(f.root, d, s.Revision))
}

func lowItem(id string) board.ReviewFinding {
	return board.ReviewFinding{ID: id, Tier: "low", Text: "Cleanup " + id, Evidence: "fixture.txt:1"}
}

// closeRefused runs the close command, requires it to fail without a closure, and returns its stderr.
func (f *mechanicalFixture) closeRefused(t *testing.T, r board.ReviewCloseRequest) string {
	t.Helper()
	code, out, stderr := captureRun(t, []string{"close", f.h.repo, dispositionJSON(t, f.h, "close", r)})
	testassert.NotEq(t, code, 0, "close accepted: %s %s", out, stderr)
	progress, err := board.ReviewTaskProgress(f.root, mechanicalTaskID)
	testassert.False(t, err != nil || progress.Status == "closed", "refused close published a closure: %+v %v", progress, err)
	return stderr
}

func TestCloseListsEveryFixedRecordWhoseCommitLeftTheBatchHistory(t *testing.T) {
	f := newMechanicalFixture(t, map[string]string{"fixture.txt": "old\n"}, lowItem("L-1"), lowItem("L-2"))
	reviewed := f.h.head
	// The fix first lands on a side branch. The rebased copy carries the same patch on the delivery branch.
	gitRepo(t, f.h.repo, "checkout", "-q", "-b", "before-rebase")
	before := commitFile(t, f.h.repo, "fix.txt", "fixed\n", "fix")
	gitRepo(t, f.h.repo, "checkout", "-q", "-")
	after := commitFile(t, f.h.repo, "fix.txt", "fixed\n", "fix, rebased")
	f.record(t, "stable", f.items[0], "fix-l-1", "", before)
	f.record(t, "stable", f.items[1], "fix-l-2", "", before)
	f.advance(t, after, after)
	_, r := f.request(t, "stable", reviewed)

	stderr := f.closeRefused(t, r)
	for _, want := range []string{"Git ancestry", mechanicalTaskID, "stable", "L-1", "L-2", "fix-l-1", "fix-l-2", before, "patch-id", "snippets/execute-group-member.md"} {
		testassert.CheckContains(t, stderr, want, "missing")
	}
	testassert.CheckNotContains(t, stderr, "Git commit required", "the missing-commit error replaced the record list")

	// The correction records point at the rebased commit, and the same batch closes.
	f.record(t, "stable", f.items[0], "fix-l-1-rebased", "fix-l-1", after)
	f.record(t, "stable", f.items[1], "fix-l-2-rebased", "fix-l-2", after)
	_, r = f.request(t, "stable", reviewed)
	commandOK(t, "close", f.h.repo, dispositionJSON(t, f.h, "close", r))
}

func TestCloseListsAFixCommitThatDoesNotExist(t *testing.T) {
	f := newMechanicalFixture(t, map[string]string{"fixture.txt": "old\n"}, lowItem("L-1"))
	reviewed := f.h.head
	gone := strings.Repeat("a", 40)
	f.record(t, "stable", f.items[0], "fix-l-1", "", gone)
	target := commitFile(t, f.h.repo, "fix.txt", "fixed\n", "fix")
	f.advance(t, target, target)
	_, r := f.request(t, "stable", reviewed)

	stderr := f.closeRefused(t, r)
	for _, want := range []string{"Git ancestry", "L-1", "fix-l-1", gone} {
		testassert.CheckContains(t, stderr, want, "missing")
	}
	testassert.CheckNotContains(t, stderr, "Git commit required", "a missing fix commit is listed as a record, not as a bare commit")
}

// A must-fix finding of an earlier run needs its fix in the history of the conclusion run's commit.
// Here the fix reaches the batch target only through a merge, after the conclusion run reviewed.
func TestCloseListsAMustFixCommitMissingFromTheConclusionRun(t *testing.T) {
	f := newMechanicalFixture(t, map[string]string{"fixture.txt": "old\n"}, board.ReviewFinding{ID: "F-1", Tier: "medium", Text: "Fix F-1", Evidence: "fixture.txt:1"})
	gitRepo(t, f.h.repo, "checkout", "-q", "-b", "side")
	side := commitFile(t, f.h.repo, "side.txt", "fixed\n", "fix")
	gitRepo(t, f.h.repo, "checkout", "-q", "-")
	later := commitFile(t, f.h.repo, "later.txt", "later\n", "later delivery")
	f.record(t, "stable", f.items[0], "fix-f-1", "", side)
	f.advance(t, later, later)
	f.run(t, "second", "stable", later, nil)
	gitRepo(t, f.h.repo, "merge", "-q", "--no-ff", "-m", "merge the fix", "side")
	merged := gitRepo(t, f.h.repo, "rev-parse", "HEAD")
	f.advance(t, merged, side, merged)
	_, r := f.request(t, "second", later)

	stderr := f.closeRefused(t, r)
	for _, want := range []string{"Git ancestry", "F-1", "fix-f-1", side, "is not an ancestor of " + later} {
		testassert.CheckContains(t, stderr, want, "missing")
	}
	testassert.CheckNotContains(t, stderr, "is not an ancestor of "+merged, "the batch target edge holds and must not be listed")
}

// A fix commit equal to the reviewed commit is listed with the other affected records,
// and it does not hide a record whose fix commit a rebase rewrote.
func TestCloseListsAFixCommitEqualToTheReviewedCommitWithTheOthers(t *testing.T) {
	f := newMechanicalFixture(t, map[string]string{"fixture.txt": "old\n"}, lowItem("L-1"), lowItem("L-2"))
	reviewed := f.h.head
	gitRepo(t, f.h.repo, "checkout", "-q", "-b", "before-rebase")
	before := commitFile(t, f.h.repo, "fix.txt", "fixed\n", "fix")
	gitRepo(t, f.h.repo, "checkout", "-q", "-")
	after := commitFile(t, f.h.repo, "fix.txt", "fixed\n", "fix, rebased")
	f.record(t, "stable", f.items[0], "fix-l-1", "", reviewed)
	f.record(t, "stable", f.items[1], "fix-l-2", "", before)
	f.advance(t, after, after)
	_, r := f.request(t, "stable", reviewed)

	stderr := f.closeRefused(t, r)
	for _, want := range []string{"Git ancestry", "2 fixed record", "fix-l-1", "fix-l-2", "must be a later commit", before} {
		testassert.CheckContains(t, stderr, want, "missing")
	}
	testassert.CheckNotContains(t, stderr, "fix must follow reviewed commit", "the early return hid the record list")
}

// The check covers every Git relation of a fixed record, not only the edge to the batch target: the fix
// follows the reviewed commit, and the fix of a must-fix finding of the conclusion run precedes passed_at.
func TestCloseListsTheReviewedCommitAndPassedAtRelationsOfAFixCommit(t *testing.T) {
	f := newMechanicalFixture(t, map[string]string{"fixture.txt": "old\n"}, mechanicalItem("M-1", "documentation"), mechanicalItem("M-2", "documentation"))
	reviewed := f.h.head
	gitRepo(t, f.h.repo, "checkout", "-q", "-b", "older", f.h.base)
	older := commitFile(t, f.h.repo, "older.txt", "fixed\n", "fix on an older base")
	gitRepo(t, f.h.repo, "checkout", "-q", "-")
	gitRepo(t, f.h.repo, "checkout", "-q", "-b", "side", reviewed)
	side := commitFile(t, f.h.repo, "fix.txt", "fixed\n", "fix")
	gitRepo(t, f.h.repo, "checkout", "-q", "-")
	passed := commitFile(t, f.h.repo, "other.txt", "other\n", "delivery")
	// The target reaches both the side fix and the older fix, and passed_at precedes the merge.
	gitRepo(t, f.h.repo, "merge", "-q", "--no-ff", "-m", "merge the fixes", "side", "older")
	target := gitRepo(t, f.h.repo, "rev-parse", "HEAD")
	sideFix := f.fixed(t, 0, side, "fix.txt")
	olderFix := f.fixed(t, 1, older, "older.txt")
	f.advance(t, target, side, older, passed, target)
	_, r := f.request(t, "stable", passed, sideFix, olderFix)

	stderr := f.closeRefused(t, r)
	for _, want := range []string{"Git ancestry", "2 fixed record", "fix-m-1", "fix-m-2", side + " is not an ancestor of " + passed, older + " is not an ancestor of " + passed, reviewed + " is not an ancestor of " + older} {
		testassert.CheckContains(t, stderr, want, "missing")
	}
	for _, unwanted := range []string{reviewed + " is not an ancestor of " + side, side + " is not an ancestor of " + target, older + " is not an ancestor of " + target} {
		testassert.CheckNotContains(t, stderr, unwanted, "a relation that holds is listed (")
	}
}

func TestIntegratedReviewCLIAndAliases(t *testing.T) {
	for _, role := range []string{"PMQA", "Security"} {
		t.Run(role, func(t *testing.T) {
			_, root, args := archiveHarness(t)
			requirements := `{"PMQA":"required","Security":"required"}`
			for i, arg := range args {
				if arg == "--requirements-file" {
					testassert.NoErr(t, os.WriteFile(args[i+1], []byte(requirements), 0600))
				}
			}
			args[len(args)-2] = strings.ToLower(role)
			t.Setenv("FAKE_CODEX_REPORT", emptyStructuredReview)
			code, _, stderr := captureRun(t, args)
			testassert.False(t, code != 0, "%d %s", code, stderr)
			run, err := board.ReadReviewRun(root, "stable")
			testassert.False(t, err != nil || run.Role != role || run.ExecutionStatus != "ok", "%+v %v", run, err)
			// Omitting the explicit reviewer exercises the other role-resolution path.
			args[len(args)-2] = strings.ToUpper(role)
			if code, _, stderr := captureRun(t, args[1:]); code != 0 {
				t.Fatalf("alias/retry %d %s", code, stderr)
			}
		})
	}
}

func TestReviewCLIRejectsDeletedRoles(t *testing.T) {
	h := newCodexHarness(t)
	for _, role := range []string{"PM", "QA", "CSA", "Hacker", "CodeSecurityAnalyst"} {
		code, _, stderr := h.review("codex", role, "goal")
		testassert.False(t, code != 2 || !strings.Contains(stderr, "unsupported role: "+role), "%s: %d %s", role, code, stderr)
	}
}

func TestReviewCLIAcceptsHistoricalRoleOnRequiredBatch(t *testing.T) {
	h, root, args := archiveHarness(t)
	id := "20260907-archive-test-task"
	four := map[string]string{"PM": "required", "QA": "N/A: fixture", "CSA": "N/A: fixture", "Hacker": "N/A: fixture"}
	p := board.ReviewPlan{
		Schema: 1, Sealed: true, PlanID: "historical-pm", Author: "coordinator",
		Basis: "historical four-role fixture", CWD: h.repo, ReportLanguage: "zh-CN",
		TaskIDs: []string{id},
		Batches: []board.ReviewPlanBatch{{BatchID: "hist-pm", TaskIDs: []string{id}, Base: h.base, TargetCommit: h.head, Requirements: four}},
	}
	testassert.NoErr(t, board.CreateHistoricalReviewPlan(root, p))
	req := `{"PM":"required","QA":"N/A: fixture","CSA":"N/A: fixture","Hacker":"N/A: fixture"}`
	for i, arg := range args {
		if arg == "--batch-id" {
			args[i+1] = "hist-pm"
		}
		if arg == "--requirements-file" {
			testassert.NoErr(t, os.WriteFile(args[i+1], []byte(req), 0o600))
		}
		if arg == "--run-id" {
			args[i+1] = "hist-pm-run"
		}
	}
	args[len(args)-2] = "PM"
	t.Setenv("FAKE_CODEX_REPORT", emptyStructuredReview)
	code, _, stderr := captureRun(t, args)
	testassert.False(t, code != 0, "%d %s", code, stderr)
	run, err := board.ReadReviewRun(root, "hist-pm-run")
	testassert.False(t, err != nil || run.Role != "PM" || run.ExecutionStatus != "ok", "%+v %v", run, err)
}

func TestReviewCLIRejectsHistoricalRoleOnTwoKeyBatch(t *testing.T) {
	_, _, args := archiveHarness(t)
	args[len(args)-2] = "PM"
	code, _, stderr := captureRun(t, args)
	testassert.False(t, code != 2 || !strings.Contains(stderr, "unsupported role"), "%d %s", code, stderr)
}

func jsonObject(t *testing.T, text string) map[string]any {
	t.Helper()
	var object map[string]any
	testassert.False(t, !strings.HasSuffix(text, "\n") || strings.Count(text, "\n") != 1 || json.Unmarshal([]byte(text), &object) != nil, "not one JSON object and a newline: %q", text)
	return object
}

// A review run with --json is one object that holds the report, with nothing on stderr; a run
// that failed before it published evidence is the error object.
func TestReviewRunWithJSON(t *testing.T) {
	h := newCodexHarness(t)
	code, stdout, stderr := h.review("codex", "PMQA", "确认改动正确", "--json")
	testassert.False(t, code != 0 || stderr != "", "code=%d stderr=%q stdout=%q", code, stderr, stdout)
	result := jsonObject(t, stdout)
	testassert.False(t, result["exit_code"] != float64(0) || strings.TrimSpace(result["report"].(string)) == "", "result=%v", result)
	// A role that does not exist is an argument error before any reviewer starts: the usage error object, the status of the text form.
	code, stdout, stderr = h.review("codex", "Nobody", "确认改动正确", "--json")
	testassert.False(t, code != 2 || stdout != "", "code=%d stdout=%q stderr=%q", code, stdout, stderr)
	detail := jsonObject(t, stderr)["error"].(map[string]any)
	testassert.False(t, detail["code"] != "usage" || !strings.Contains(detail["message"].(string), "Nobody"), "stderr=%q", stderr)
}

func TestReviewSchemaWithJSON(t *testing.T) {
	newCodexHarness(t)
	code, stdout, stderr := captureRun(t, []string{"plan", "--schema", "--json"})
	testassert.False(t, code != 0 || stderr != "", "code=%d stderr=%q", code, stderr)
	result := jsonObject(t, stdout)
	testassert.False(t, result["command"] != "plan" || !strings.HasPrefix(result["schema"].(string), "command: plan\n"), "result=%v", result)
}

// A batch aggregated with --json closes with the view_hash of the printed object: the compact
// line is not the text the digest is taken over, so the object carries the digest itself.
func TestAggregateJSONViewHashClosesTheBatch(t *testing.T) {
	w := newRemoteWorld(t)
	w.plan(t, true, w.batch("batch", "", w.h.head, w.h.head))
	code, out, stderr := captureRun(t, []string{"aggregate", w.h.repo, "batch", "--json"})
	var printed struct {
		ViewHash string `json:"view_hash"`
		Batch    struct {
			Revision uint64 `json:"revision"`
		} `json:"batch"`
	}
	err := json.Unmarshal([]byte(out), &printed)
	testassert.False(t, code != 0 || stderr != "" || err != nil || strings.Count(out, "\n") != 1, "aggregate --json: %d %q %q %v", code, out, stderr, err)
	want := board.ReviewViewDigest(w.view(t, "batch"))
	testassert.False(t, printed.ViewHash != want, "view_hash %q, want %q", printed.ViewHash, want)
	testassert.
		// The digest of the compact line is not the one close compares.
		NotEq(t, board.ReviewDigest([]byte(out)), printed.ViewHash, "the compact line hashes to the view digest")
	r := board.ReviewCloseRequest{BatchID: "batch", ExpectedRevision: printed.Batch.Revision, ViewHash: printed.ViewHash, Author: "owner", Roles: map[string]board.ReviewRoleConclusion{}}
	closeJSON := commandOK(t, "close", w.h.repo, dispositionJSON(t, w.h, "close-json", r))
	testassert.Eq(t, closureOf(t, closeJSON).BatchID, "batch", "close")
}

// A run that was only prepared in the archive is not published evidence: a failure after the
// preparation is the error object, with the run in its diagnostic, while a run whose evidence
// reached the cards is the result object with the status of the run.
func TestReviewExitSeparatesPreparedFromPublished(t *testing.T) {
	exit := func(code int, publish bool) (int, string, string) {
		c := &cobra.Command{Use: "probe", RunE: func(*cobra.Command, []string) error {
			resetJSONRun()
			var run board.ReviewRun
			run.RunID, run.BatchID, run.ExecutionStatus = "early-run", "batch", "ok"
			recordRun(run)
			if publish {
				markPublished(run.RunID)
			}
			userError("publication failed")
			return command.Exit(reviewExit(code))
		}}
		return commandtest.Capture(func() int { return commandtest.Run(c, "--json") })
	}
	code, stdout, stderr := exit(2, false)
	testassert.False(t, code != 2 || stdout != "", "prepared only: code=%d stdout=%q stderr=%q", code, stdout, stderr)
	detail := jsonObject(t, stderr)["error"].(map[string]any)
	testassert.False(t, detail["code"] != "review_failed" || !strings.Contains(detail["message"].(string), "publication failed") || !strings.Contains(detail["message"].(string), "early-run"), "prepared only: stderr=%q", stderr)
	code, stdout, _ = exit(1, true)
	result := jsonObject(t, stdout)
	testassert.False(t, code != 1 || result["run_id"] != "early-run" || result["exit_code"] != float64(1), "published: code=%d stdout=%q", code, stdout)
}
