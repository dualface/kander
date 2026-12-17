//go:build windows

package review

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/board/boardtest"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

const windowsEmptyStructuredReview = "```kander-findings\n{\"FINDINGS\":[],\"NON_BLOCKING\":[]}\n```"

func windowsEvidenceJSON(t *testing.T, h *windowsHarness, name string, value any) string {
	t.Helper()
	data := testkit.MarshalJSON(t, value)
	path := filepath.Join(h.root, name+".json")
	testassert.NoErr(t, os.WriteFile(path, data, 0o600))
	return path
}

func windowsEvidenceOK(t *testing.T, args ...string) string {
	t.Helper()
	code, out, stderr := captureRun(t, args)
	testassert.Eq(t, code, 0, "%v: %d %s", args, code, stderr)
	return out
}

func windowsCWDSpellings(dir string) (slash, lower, trailing string) {
	slash = filepath.ToSlash(dir)
	lower = strings.ToLower(dir[:1]) + dir[1:]
	return slash, lower, dir + `\`
}

func TestWindowsReviewEvidenceAcceptsCWDSpellings(t *testing.T) {
	h := newWindowsHarness(t, "codex")
	root := filepath.Join(h.root, "board")
	boardtest.BindCleanup(t, root)
	for _, state := range board.States {
		testassert.NoErr(t, os.MkdirAll(filepath.Join(root, state), 0o700))
	}
	t.Setenv(board.EnvBoardDir, root)
	id := "20260929-plan-cwd-task"
	testassert.NoErr(t, os.Mkdir(filepath.Join(root, "working", id), 0o700))
	text := "# CWD\n\n- TYPE: Bug\n- SIZE: small\n- LANGUAGE: en\n- OWNER: codex\n- TASK_BRANCH: task\n\n## GOAL\n\nGoal\n"
	testassert.NoErr(t, os.WriteFile(filepath.Join(root, "working", id, "spec.md"), []byte(text), 0o600))
	testassert.NoErr(t, boardtest.PutTaskRaw(root, id, "working", text))
	canonical, err := filepath.EvalSymlinks(h.repo)
	testassert.NoErr(t, err)
	slash, lower, trailing := windowsCWDSpellings(canonical)

	requirements := map[string]string{"PMQA": "required", "Security": "N/A: project"}
	p := board.ReviewPlan{Schema: 1, Sealed: true, PlanID: "cwd-plan", Author: "coordinator", Basis: "slash spelling", CWD: slash, ReportLanguage: "en", TaskIDs: []string{id}, Batches: []board.ReviewPlanBatch{{BatchID: "batch", TaskIDs: []string{id}, Base: h.base, TargetCommit: h.head, Requirements: requirements}}}
	windowsEvidenceOK(t, "plan", lower, windowsEvidenceJSON(t, h, "plan", p))
	stored, err := boardtest.ReadReviewPlan(root, "cwd-plan")
	testassert.False(t, err != nil || stored.CWD != canonical, "plan CWD = %q, want canonical %q (%v)", stored.CWD, canonical, err)

	t.Setenv("FAKE_REVIEW_REPORT", windowsEmptyStructuredReview)
	windowsEvidenceOK(t, "codex", "--task", id, "--run-id", "stable", "--batch-id", "batch", slash, h.base, h.head, "PMQA", "original goal")
	windowsEvidenceOK(t, "assign", trailing, windowsEvidenceJSON(t, h, "assign", board.ReviewAssignment{RunID: "stable", BatchID: "batch", Author: "coordinator", Basis: "explicit zero findings", Items: map[string][]string{}}))
	windowsEvidenceOK(t, "aggregate", slash, "batch")
	v, err := boardtest.ReadReviewBatchView(root, "batch")
	testassert.NoErr(t, err)
	r := board.ReviewCloseRequest{BatchID: "batch", ExpectedRevision: v.Batch.Revision, ViewHash: board.ReviewViewDigest(v), Author: "coordinator", Roles: map[string]board.ReviewRoleConclusion{"PMQA": {RunID: "stable", PassedAt: h.head, Basis: "verified original report"}}}
	windowsEvidenceOK(t, "close", trailing, windowsEvidenceJSON(t, h, "close", r))
	problems := boardtest.CheckReviewGate(root, []string{id})
	testassert.False(t, len(problems) > 0, "gate after close: %+v", problems)

	other := filepath.Join(h.root, "other")
	testassert.NoErr(t, os.Mkdir(other, 0o755))
	gitRepo(t, other, "init", "-q", "-b", "main")
	p.PlanID, p.Batches[0].BatchID = "cwd-other", "batch-other"
	code, _, stderr := captureRun(t, []string{"plan", other, windowsEvidenceJSON(t, h, "plan-other", p)})
	testassert.False(t, code == 0 || !strings.Contains(stderr, "plan CWD mismatch"), "plan for another directory accepted: %d %s", code, stderr)
}
