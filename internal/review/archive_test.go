//go:build unix

package review

import (
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/board/boardtest"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

func archiveHarness(t *testing.T) (*reviewHarness, string, []string) {
	t.Helper()
	return archiveHarnessFor(t, newCodexHarness(t), "codex")
}

func archiveHarnessFor(t *testing.T, h *reviewHarness, agent string) (*reviewHarness, string, []string) {
	t.Helper()
	root := filepath.Join(h.root, "board")
	boardtest.BindCleanup(t, root)
	for _, state := range board.States {
		testassert.NoErr(t, os.MkdirAll(filepath.Join(root, state), 0700))
	}
	t.Setenv(board.EnvBoardDir, root)
	id := "20260907-archive-test-task"
	dir := filepath.Join(root, "working", id)
	testassert.NoErr(t, os.Mkdir(dir, 0700))
	text := "# 审核\n\n- TYPE: Chore\n- SIZE: small\n- LANGUAGE: zh-CN\n- TASK_BRANCH: task\n\n## GOAL\n\n目标\n"
	testassert.NoErr(t, os.WriteFile(filepath.Join(dir, "spec.md"), []byte(text), 0600))
	testassert.NoErr(t, boardtest.PutTaskRaw(root, id, "working", text))
	requirements := filepath.Join(h.root, "requirements.json")
	testassert.NoErr(t, os.WriteFile(requirements, []byte("{\"PMQA\":\"required\",\"Security\":\"N/A: project\"}"), 0600))
	args := []string{agent, "--task", id, "--task", id, "--run-id", "stable", "--batch-id", "batch", "--requirements-file", requirements, h.repo, h.base, h.head, "PMQA", "原始目标"}
	return h, root, args
}
func TestArchiveCLIOutputRetryAndLanguage(t *testing.T) {
	h, root, args := archiveHarness(t)
	contractMode := filepath.Join(h.root, "contract.mode")
	t.Setenv("FAKE_CODEX_CONTRACT_MODE", contractMode)
	report := "FAIL: 原始审核意见\n" + emptyStructuredReview
	t.Setenv("FAKE_CODEX_REPORT", report)
	code, out, stderr := captureRun(t, args)
	testassert.False(t, code != 0 || out != report+"\n", "%d %q %s", code, out, stderr)
	run, err := boardtest.ReadReviewRun(root, "stable")
	testassert.NoErr(t, err)
	testassert.False(t, run.ExecutionStatus != "ok" || run.SemanticStatus != "unassessed" || run.ReportLanguage != "zh-CN" || len(run.TaskIDs) != 1, "%+v", run)
	testassert.NoErr(t, boardtest.ReviewPublicationComplete(root, "stable"))
	raw, err := boardtest.ReadReviewOriginal(root, "stable", "report.md")
	testassert.False(t, err != nil || string(raw) != out, "%q %v", raw, err)
	prompt, err := boardtest.ReadReviewOriginal(root, "stable", "prompt.txt")
	testassert.False(t, err != nil || !strings.Contains(string(prompt), "review-contract.md"), "%s %v", prompt, err)
	contract, err := boardtest.ReadReviewOriginal(root, "stable", "review-contract.md")
	testassert.False(t, err != nil || !strings.Contains(string(contract), "zh-CN") || run.Hashes["review-contract.md"] != board.ReviewDigest(contract), "contract hash/archive mismatch: %s %v", contract, err)
	mode := strings.TrimSpace(readFile(t, contractMode))
	testassert.True(t, strings.HasPrefix(mode, "-r--------"), "runtime contract mode=%q", mode)
	testassert.
		NoErr(t, os.Remove(h.fake))
	testassert.NoErr(t, os.WriteFile(filepath.Join(h.repo, "dirty.txt"), []byte("user changes"), 0600))
	code, replayed, stderr := captureRun(t, args)
	testassert.False(t, code != 0 || replayed != out, "%d %q %s", code, replayed, stderr)
	s, err := boardtest.ReadSnapshot(root, run.TaskIDs[0])
	testassert.NoErr(t, err)
	indexes, err := board.ParseReviewIndexes(s.Text)
	testassert.False(t, err != nil || len(indexes) != 1, "%v %v", indexes, err)
	args[len(args)-1] = "changed input"
	code, _, _ = captureRun(t, args)
	testassert.NotEq(t, code, 0, "same ID accepted changed input")
}
func TestArchiveCLIFailurePreservesEvidence(t *testing.T) {
	_, root, args := archiveHarness(t)
	t.Setenv("FAKE_CODEX_FAIL", "1")
	code, _, stderr := captureRun(t, args)
	testassert.Eq(t, code, 3, "%d %s", code, stderr)
	run, err := boardtest.ReadReviewRun(root, "stable")
	testassert.NoErr(t, err)
	testassert.False(t, run.ExecutionStatus != "failed" || run.LaunchStatus != "started" || run.FailureReason == "", "%+v", run)
	raw, err := boardtest.ReadReviewOriginal(root, "stable", "error.log")
	testassert.False(t, err != nil || !strings.Contains(string(raw), "fake codex failure"), "%q %v", raw, err)
	testassert.Err(t, testassert.ErrOf(boardtest.ReadReviewOriginal(root, "stable", "report.md")), "fabricated report")
	testassert.NoErr(t, boardtest.ReviewPublicationComplete(root, "stable"))
}
func TestArchiveCLITimeoutAndMalformedOutput(t *testing.T) {
	for _, kind := range []string{"timeout", "empty"} {
		t.Run(kind, func(t *testing.T) {
			h, root, args := archiveHarness(t)
			if kind == "timeout" {
				writeFake(t, h.fake, "#!/bin/sh\ncat >/dev/null\nsleep 5\n")
				t.Setenv("CODEX_REVIEW_MAX_RUNTIME_SECONDS", "1")
			} else {
				writeFake(t, h.fake, "#!/bin/sh\ncat >/dev/null\nexit 0\n")
			}
			code, _, stderr := captureRun(t, args)
			testassert.NotEq(t, code, 0, "accepted %s", stderr)
			run, err := boardtest.ReadReviewRun(root, "stable")
			testassert.NoErr(t, err)
			testassert.False(t, run.ExecutionStatus != "failed" || run.Phase != "finalized", "%+v", run)
			testassert.NoErr(t, boardtest.ReviewPublicationComplete(root, "stable"))
		})
	}
}
func TestArchiveRejectsBeforeReviewerAndNoIntent(t *testing.T) {
	h, root, args := archiveHarness(t)
	args[2] = "20260907-missing-task"
	code, _, _ := captureRun(t, args)
	testassert.NotEq(t, code, 0, "missing card accepted")
	testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Stat(h.argvLog))), "reviewer ran")
	_, exists, err := boardtest.LookupReviewRun(root, "stable")
	testassert.False(t, err != nil || exists, "false run %v %v", exists, err)
}
func TestArchiveOptionsAndRequirementsValidation(t *testing.T) {
	for _, args := range [][]string{
		{"--run-id", "a", "/repo"}, {"--task", "20260907-a-task", "/repo"},
		{"--task", "20260907-a-task", "--batch-id", "../../escape", "/repo"},
		{"--task", "20260907-a-task", "--batch-id", "b", "--run-id", "a", "--run-id", "a", "/repo"},
		{"--unknown", "value", "/repo"},
	} {
		testassert.Err(t, testassert.ErrOf3(parseArchiveOptions(args)), "accepted %v", args)
	}
	h, root, args := archiveHarness(t)
	path := filepath.Join(h.root, "requirements.json")
	testassert.NoErr(t, os.WriteFile(path, []byte("{} broken"), 0600))
	code, _, _ := captureRun(t, args)
	testassert.NotEq(t, code, 0, "invalid requirements accepted")
	_, exists, err := boardtest.LookupReviewRun(root, "stable")
	testassert.False(t, err != nil || exists, "%v %v", exists, err)
}
func TestArchiveExplicitRecoveryDoesNotRerun(t *testing.T) {
	h, root, args := archiveHarness(t)
	options, remaining, err := parseArchiveOptions(args)
	testassert.NoErr(t, err)
	agent, rest, err := splitAgentArgs(remaining)
	testassert.NoErr(t, err)
	ctx, err := validateContextMode(agent, rest, false, "")
	testassert.NoErr(t, err)
	fresh, err := archiveInvocation(&ctx, options, rest, root, board.FindingsSchemaReceiver)
	testassert.False(t, err != nil || !fresh, "%v %v", fresh, err)
	testassert.NoErr(t, ctx.archive.phase("launching", "unknown"))
	testassert.NoErr(t, os.Remove(h.fake))
	code, _, stderr := captureRun(t, args)
	testassert.Eq(t, code, 2, "%d %s", code, stderr)
	run, err := boardtest.ReadReviewRun(root, "stable")
	testassert.NoErr(t, err)
	testassert.False(t, run.ExecutionStatus != "interrupted" || run.LaunchStatus != "unknown", "%+v", run)
	testassert.Err(t, testassert.ErrOf(boardtest.ReadReviewOriginal(root, "stable", "report.md")), "recovery fabricated report")
}

func TestArchiveEmptyForeignCommitsLaunchesAndPublishes(t *testing.T) {
	h, root, args := archiveHarness(t)
	t.Setenv("FAKE_CODEX_REPORT", emptyStructuredReview)
	code, _, stderr := captureRun(t, args)
	testassert.False(t, code != 0, "first review: code=%d stderr=%s", code, stderr)
	testassert.NoErr(t, boardtest.AssignReviewFindings(root, board.ReviewAssignment{RunID: "stable", BatchID: "batch", Author: "coordinator", Basis: "empty structured report", Items: map[string][]string{}}))

	target := commitFile(t, h.repo, "fix.txt", "fix", "fix")
	data := testkit.MarshalJSON(t, map[string]any{"previous_target": h.head, "target": target, "reason": "member fix", "deliveries": map[string]string{target: "20260907-archive-test-task"}, "foreign_commits": map[string]string{}})
	advanceFile := filepath.Join(h.root, "advance.json")
	testassert.NoErr(t, os.WriteFile(advanceFile, data, 0o600))
	testassert.NoErr(t, os.Remove(h.argvLog))
	nextArgs := []string{
		"codex", "--task", "20260907-archive-test-task", "--batch-id", "batch",
		"--run-id", "fixed", "--previous-run-id", "stable", "--advance-file", advanceFile,
		h.repo, h.base, target, "PMQA", "原始目标", "fix context", h.head,
	}
	if code, _, stderr := captureRun(t, nextArgs); code != 0 {
		t.Fatalf("incremental review: code=%d stderr=%s", code, stderr)
	}
	testassert.NoErr(t, testassert.ErrOf(os.Stat(h.argvLog)), "reviewer was not launched")
	run, err := boardtest.ReadReviewRun(root, "fixed")
	testassert.NoErr(t, err)
	testassert.False(t, run.Phase != "finalized" || run.LaunchStatus != "started" || run.ExecutionStatus != "ok" || run.Advance == nil || run.Advance.ForeignCommits != nil, "unexpected run state: %+v", run)
	testassert.NoErr(t, boardtest.ReviewPublicationComplete(root, run.RunID))
}

func TestArchiveHistoricalProtocolReplayDoesNotUpgrade(t *testing.T) {
	for _, schema := range []int{0, 1} {
		t.Run(itoa(schema), func(t *testing.T) {
			h, root, args := archiveHarness(t)
			options, remaining, err := parseArchiveOptions(args)
			testassert.NoErr(t, err)
			agent, rest, err := splitAgentArgs(remaining)
			testassert.NoErr(t, err)
			ctx, err := validateContextMode(agent, rest, false, "")
			testassert.NoErr(t, err)
			fresh, err := archiveInvocation(&ctx, options, rest, root, schema)
			testassert.False(t, err != nil || !fresh, "historical intent: %v %v", fresh, err)
			testassert.NoErr(t, ctx.archive.phase("running", "started"))
			ctx.archive.report = []byte("No findings in either section.\n")
			code := ctx.archive.finish(0)
			testassert.Eq(t, code, schema, "historical format validation")
			before, err := boardtest.ReadReviewRun(root, "stable")
			testassert.NoErr(t, err)
			testassert.NoErr(t, os.Remove(h.fake))
			got, out, stderr := captureRun(t, args)
			testassert.False(t, got != code || out != string(ctx.archive.report), "historical replay: %d %q %s", got, out, stderr)
			after, err := boardtest.ReadReviewRun(root, "stable")
			testassert.False(t, err != nil || !reflect.DeepEqual(before, after), "historical identity changed: %v", err)
		})
	}
}

func TestValidateReviewAdvanceForeignCommits(t *testing.T) {
	h := newCodexHarness(t)
	foreign := commitFile(t, h.repo, "foreign.txt", "foreign", "foreign")
	target := commitFile(t, h.repo, "fix.txt", "fix", "fix")
	taskID := "20260907-archive-test-task"
	ctx := reviewContext{root: h.repo, commit: target}
	advance := func() board.ReviewAdvance {
		return board.ReviewAdvance{
			PreviousTarget: h.head,
			Target:         target,
			Reason:         "member fix after integration",
			Deliveries:     map[string]string{target: taskID},
			ForeignCommits: map[string]string{foreign: "concurrent delivery outside this batch"},
		}
	}
	testassert.NoErr(t, validateReviewAdvance(ctx, advance(), []string{taskID}))

	tests := []struct {
		name string
		edit func(*board.ReviewAdvance)
		want string
	}{
		{"missing", func(a *board.ReviewAdvance) { delete(a.ForeignCommits, foreign) }, "advance must attribute every commit"},
		{"empty reason", func(a *board.ReviewAdvance) { a.ForeignCommits[foreign] = " " }, "foreign commit reason required"},
		{"duplicate", func(a *board.ReviewAdvance) { a.ForeignCommits[target] = "wrongly duplicated" }, "duplicate advance attribution"},
		{"outside range", func(a *board.ReviewAdvance) { a.ForeignCommits[h.base] = "outside range" }, "advance attribution outside range"},
		{"foreign delivery", func(a *board.ReviewAdvance) { a.Deliveries[target] = "20260907-foreign-task" }, "unattributed or foreign delivery"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			candidate := advance()
			test.edit(&candidate)
			testassert.ErrContains(t, validateReviewAdvance(ctx, candidate, []string{taskID}), test.want)
		})
	}
}

func TestArchiveBatchAdvanceRangeAttribution(t *testing.T) {
	h, root, args := archiveHarness(t)
	t.Setenv("FAKE_CODEX_REPORT", "```kander-findings\n{\"FINDINGS\":[],\"NON_BLOCKING\":[]}\n```")
	options, _, err := parseArchiveOptions(args)
	testassert.NoErr(t, err)
	snapshot, err := boardtest.ReadSnapshot(root, options.tasks[0])
	testassert.NoErr(t, err)
	args[len(args)-1] = snapshot.Entry.Document
	code, _, stderr := captureRun(t, args)
	testassert.Eq(t, code, 0, "%d %s", code, stderr)
	testassert.NoErr(t, boardtest.AssignReviewFindings(root, board.ReviewAssignment{RunID: "stable", BatchID: "batch", Author: "coordinator", Basis: "empty structured report", Items: map[string][]string{}}))
	foreign := commitFile(t, h.repo, "foreign.txt", "foreign", "foreign")
	next := commitFile(t, h.repo, "fix.txt", "fix", "fix")
	advance := board.ReviewAdvance{PreviousTarget: h.head, Target: next, Reason: "member fix", Deliveries: map[string]string{next: "20260907-foreign-task"}, ForeignCommits: map[string]string{foreign: "concurrent delivery outside this batch"}}
	path := filepath.Join(h.root, "advance.json")
	snapshot, err = boardtest.ReadSnapshot(root, options.tasks[0])
	testassert.NoErr(t, err)
	updatedSpec := snapshot.Text + "\n## IMPLEMENTATION\n\nFix delivery recorded\n"
	testassert.NoErr(t, boardtest.UpdateDocument(root, options.tasks[0], board.UpdateOptions{Document: "spec.md", Text: updatedSpec, ExpectedRevision: snapshot.Revision}))
	liveSpecPath := filepath.Join(root, snapshot.Entry.Document)
	testassert.NoErr(t, os.WriteFile(liveSpecPath, []byte(updatedSpec), 0o600))
	frozenText, err := boardtest.ReadDocument(root, options.tasks[0], "reviews/stable/task-context.md")
	testassert.NoErr(t, err)
	frozen := filepath.Join(root, snapshot.Entry.Path, "reviews", "stable", "task-context.md")
	testassert.NoErr(t, os.MkdirAll(filepath.Dir(frozen), 0o700))
	testassert.NoErr(t, os.WriteFile(frozen, []byte(frozenText), 0o600))
	nextArgs := []string{"codex", "--task", options.tasks[0], "--batch-id", "batch", "--run-id", "fixed", "--previous-run-id", "stable", "--advance-file", path, h.repo, h.base, next, "PMQA", liveSpecPath, "fix context", h.head}
	writeAdvance := func() {
		t.Helper()
		data := testkit.MarshalJSON(t, advance)
		testassert.NoErr(t, os.WriteFile(path, data, 0600))
	}
	writeAdvance()
	code, _, stderr = captureRun(t, nextArgs)
	testassert.False(t, code != 2 || !strings.Contains(stderr, "unattributed or foreign delivery: "+next), "foreign delivery accepted: %d %s", code, stderr)
	if _, exists, err := boardtest.LookupReviewRun(root, "fixed"); err != nil || exists {
		t.Fatalf("foreign delivery persisted: %v %v", exists, err)
	}
	advance.Deliveries[next] = options.tasks[0]
	writeAdvance()
	code, _, stderr = captureRun(t, nextArgs)
	testassert.False(t, code != 2 || !strings.Contains(stderr, "reviews/stable/task-context.md") || strings.Contains(stderr, "batch binding conflict"), "changed live spec accepted or not pointed at %s: %d %s", frozen, code, stderr)
	if _, exists, err := boardtest.LookupReviewRun(root, "fixed"); err != nil || exists {
		t.Fatalf("changed spec persisted: %v %v", exists, err)
	}
	nextArgs[len(nextArgs)-3] = frozen
	code, _, stderr = captureRun(t, nextArgs)
	testassert.Eq(t, code, 0, "%d %s", code, stderr)
	testassert.NoErr(t, boardtest.ReviewPublicationComplete(root, "fixed"))
	run, err := boardtest.ReadReviewRun(root, "fixed")
	testassert.False(t, err != nil || run.Commit != next || run.PreviousRunID != "stable" || run.ReviewedCommit != h.head, "%+v %v", run, err)
}

func TestArchiveLaunchFailureRecordsNotStarted(t *testing.T) {
	h, root, args := archiveHarness(t)
	writeFake(t, h.fake, "#!/nonexistent/kander-test-interpreter\n")
	code, _, stderr := captureRun(t, args)
	testassert.Eq(t, code, 127, "%d %s", code, stderr)
	run, err := boardtest.ReadReviewRun(root, "stable")
	testassert.NoErr(t, err)
	testassert.False(t, run.ExecutionStatus != "not_started" || run.LaunchStatus != "not_started" || run.FailureReason == "", "%+v", run)
	testassert.NoErr(t, boardtest.ReviewPublicationComplete(root, "stable"))
}

func TestArchiveWorktreeRejectionKeepsReportWithoutPassing(t *testing.T) {
	h, root, args := archiveHarness(t)
	t.Setenv("FAKE_CODEX_TAMPER", filepath.Join(h.repo, "a.txt"))
	code, out, stderr := captureRun(t, args)
	testassert.False(t, code != 2 || !strings.Contains(out, "REPORT BODY"), "%d %q %s", code, out, stderr)
	run, err := boardtest.ReadReviewRun(root, "stable")
	testassert.NoErr(t, err)
	testassert.False(t, run.ExecutionStatus != "failed" || run.SemanticStatus != "unassessed" || !strings.Contains(run.FailureReason, "modified"), "%+v", run)
	testassert.NoErr(t, boardtest.ReviewPublicationComplete(root, "stable"))
}

func TestArchiveCleanupFailureCannotPublishOK(t *testing.T) {
	h, root, args := archiveHarness(t)
	script := strings.Replace(fakeCodex, "exit 0\n", `dir=${prompt%/*}
i=0
while [ "$i" -lt 4100 ]; do
    : > "$dir/cleanup-$i"
    i=$((i + 1))
done
exit 0
`, 1)
	writeFake(t, h.fake, script)
	code, out, stderr := captureRun(t, args)
	testassert.False(t, code != 2 || !strings.Contains(out, "REPORT BODY") || !strings.Contains(stderr, "clean"), "%d %q %s", code, out, stderr)
	run, err := boardtest.ReadReviewRun(root, "stable")
	testassert.NoErr(t, err)
	testassert.False(t, run.ExecutionStatus != "failed" || run.FailureReason == "", "%+v", run)
	testassert.NoErr(t, boardtest.ReviewPublicationComplete(root, "stable"))
}

func TestStandaloneReviewIgnoresInvalidBoard(t *testing.T) {
	h := newCodexHarness(t)
	obstruction := filepath.Join(h.root, "not-a-board")
	testassert.NoErr(t, os.WriteFile(obstruction, []byte("unchanged"), 0600))
	t.Setenv(board.EnvBoardDir, obstruction)
	code, _, stderr := h.review("codex", "PMQA", "goal")
	testassert.Eq(t, code, 0, "%d %s", code, stderr)
	data, err := os.ReadFile(obstruction)
	testassert.False(t, err != nil || string(data) != "unchanged", "%s %v", data, err)
}

func TestArchiveLeftoverProcessesRejectButKeepRawOutput(t *testing.T) {
	h, root, args := archiveHarness(t)
	script := strings.Replace(fakeCodex, "exit 0\n", "(sleep 20) >/dev/null 2>&1 &\nexit 0\n", 1)
	writeFake(t, h.fake, script)
	code, out, stderr := captureRun(t, args)
	testassert.False(t, code != 2 || !strings.Contains(out, "REPORT BODY") || !strings.Contains(stderr, "background"), "%d %q %s", code, out, stderr)
	run, err := boardtest.ReadReviewRun(root, "stable")
	testassert.NoErr(t, err)
	testassert.False(t, run.ExecutionStatus != "failed" || !strings.Contains(run.FailureReason, "background"), "%+v", run)
	testassert.NoErr(t, boardtest.ReviewPublicationComplete(root, "stable"))
}

func TestArchiveInvalidUTF8IsRawEvidenceNotValidReport(t *testing.T) {
	h, root, args := archiveHarness(t)
	script := strings.Replace(fakeCodex, "printf '%s\\n' \"$"+"{FAKE_CODEX_REPORT:-REPORT BODY}\" > \"$out\"", "printf '\\377' > \"$out\"", 1)
	writeFake(t, h.fake, script)
	code, out, stderr := captureRun(t, args)
	testassert.NotEq(t, code, 0, "invalid UTF-8 accepted: %q %s", out, stderr)
	data, err := boardtest.ReadReviewOriginal(root, "stable", "output.raw")
	testassert.False(t, err != nil || len(data) != 1 || data[0] != 0xff, "%v %v", data, err)
	testassert.Err(t, testassert.ErrOf(boardtest.ReadReviewOriginal(root, "stable", "report.md")), "invalid UTF-8 report published")
}

func TestArchiveJSONReviewerReplayBytes(t *testing.T) {
	for _, report := range []string{"original report\n" + emptyStructuredReview, "original report\\n\n" + emptyStructuredReview + "\n"} {
		t.Run(report, func(t *testing.T) {
			h, root, args := archiveHarnessFor(t, newClaudeHarness(t), "claude")
			encoded := testkit.MarshalJSON(t, report)
			t.Setenv("FAKE_CLAUDE_REPORT", string(encoded[1:len(encoded)-1]))
			code, first, stderr := captureRun(t, args)
			testassert.Eq(t, code, 0, "%d %s", code, stderr)
			saved, err := boardtest.ReadReviewOriginal(root, "stable", "report.md")
			testassert.NoErr(t, err)
			testassert.NoErr(t, os.Remove(h.fake))
			code, replay, stderr := captureRun(t, args)
			testassert.False(t, code != 0 || first != replay || first != string(saved), "%d first=%q replay=%q saved=%q %s", code, first, replay, saved, stderr)
		})
	}
}

const fakeClaude = `#!/bin/sh
printf '%s\n' "$@" > "$FAKE_CLAUDE_ARGV"
instruction=$(cat)
prompt=${instruction#*task file at }
prompt=${prompt%%; read the complete file first*}
contract=$(sed -n 's/^Before reviewing, read the complete review contract at \(.*\) and follow it exactly\.$/\1/p' "$prompt")
{
    cat "$prompt"
    if [ -n "$contract" ]; then
        cat "$contract"
    fi
} > "$FAKE_CLAUDE_PROMPT"
pwd -P > "$FAKE_CLAUDE_CWD"
printf '%s\n' "$CLAUDE_CONFIG_DIR" > "$FAKE_CLAUDE_HOME"
if [ -n "${FAKE_CLAUDE_SPEC_SNAPSHOT_LOG:-}" ]; then
    spec_path=$(sed -n 's/^Authoritative spec file: \(.*\)\. Read it completely before reviewing\.$/\1/p' "$FAKE_CLAUDE_PROMPT")
    if [ -n "$spec_path" ]; then
        cat "$spec_path" > "$FAKE_CLAUDE_SPEC_SNAPSHOT_LOG"
    fi
fi
if [ -n "${FAKE_CLAUDE_TAMPER:-}" ]; then
    printf '%s\n' 'tampered' > "$FAKE_CLAUDE_TAMPER"
fi
if [ -n "${FAKE_CLAUDE_SLEEP:-}" ]; then
    sleep 30
fi
if [ -n "${FAKE_CLAUDE_DELAYED_TAMPER:-}" ]; then
    (sleep "$FAKE_CLAUDE_TAMPER_DELAY"; printf '%s\n' 'escaped' > "$FAKE_CLAUDE_DELAYED_TAMPER") &
    printf '%s\n' "$!" > "$FAKE_CLAUDE_CHILD_PID"
fi
if [ -n "${FAKE_CLAUDE_FAIL:-}" ]; then
    printf '%s\n' 'fake claude failure' >&2
    exit 3
fi
if [ -n "${FAKE_CLAUDE_BAD_OUTPUT:-}" ]; then
    printf '%s\n' '{}'
else
    printf '{"type":"result","subtype":"success","is_error":false,"result":"%s"}\n' \
        "${FAKE_CLAUDE_REPORT:-REPORT BODY}"
fi
exit 0
`

func newClaudeHarness(t *testing.T) *reviewHarness {
	t.Helper()
	root := t.TempDir()
	h := &reviewHarness{t: t, root: root, repo: filepath.Join(root, "repo"), tmp: filepath.Join(root, "tmp"), home: filepath.Join(root, "claude")}
	for _, p := range []string{h.repo, h.tmp, h.home} {
		testassert.NoErr(t, os.Mkdir(p, 0o755))
	}
	h.fake = filepath.Join(root, "fake-claude")
	h.argvLog = filepath.Join(root, "argv.log")
	h.promptLog = filepath.Join(root, "prompt.log")
	h.cwdLog = filepath.Join(root, "cwd.log")
	h.homeLog = filepath.Join(root, "home.log")
	h.specLog = filepath.Join(root, "spec-snapshot.log")
	writeFake(t, h.fake, fakeClaude)
	gitRepo(t, h.repo, "init", "-q", "-b", "main")
	h.base = commitFile(t, h.repo, "a.txt", "base\n", "基线")
	h.head = commitFile(t, h.repo, "b.txt", "head\n", "改动")
	real, _ := filepath.EvalSymlinks(h.repo)
	h.repoReal = real
	t.Setenv("GIT_CEILING_DIRECTORIES", root)
	t.Setenv("TMPDIR", h.tmp)
	setupLang(t, filepath.Join(root, "kander-config.json"))
	t.Setenv("CLAUDE_CONFIG_DIR", h.home)
	t.Setenv("CLAUDE_REVIEW_BIN", h.fake)
	t.Setenv("CLAUDE_REVIEW_CHECK_INTERVAL_SECONDS", "1")
	t.Setenv("CLAUDE_REVIEW_MAX_RUNTIME_SECONDS", "30")
	t.Setenv("FAKE_CLAUDE_ARGV", h.argvLog)
	t.Setenv("FAKE_CLAUDE_PROMPT", h.promptLog)
	t.Setenv("FAKE_CLAUDE_CWD", h.cwdLog)
	t.Setenv("FAKE_CLAUDE_HOME", h.homeLog)
	t.Setenv("FAKE_CLAUDE_SPEC_SNAPSHOT_LOG", h.specLog)
	t.Setenv("FAKE_CLAUDE_CHILD_PID", filepath.Join(root, "child.pid"))
	return h
}

func TestClaudeIsolationAndReport(t *testing.T) {
	h := newClaudeHarness(t)
	code, out, err := h.review("claude", "PMQA", "确认改动正确")
	testassert.Eq(t, code, 0, "code=%d err=%s", code, err)
	testassert.Contains(t, out, "REPORT BODY", "out")
	argv := strings.Split(strings.TrimRight(readFile(t, h.argvLog), "\n"), "\n")
	assertArg(t, argv, "--permission-mode", "bypassPermissions")
	assertArg(t, argv, "--disallowedTools", "Edit,Write")
	for _, flag := range []string{"--add-dir", "--safe-mode", "--disable-slash-commands", "--no-session-persistence", "--tools"} {
		testassert.False(t, contains(argv, flag), "unexpected %s in %v", flag, argv)
	}
	runtime := strings.TrimSpace(readFile(t, h.cwdLog))
	testassert.NotEq(t, runtime, h.repoReal, "claude must run outside worktree")
	testassert.Eq(t, filepath.Dir(runtime), h.tmp, "runtime parent=%s", filepath.Dir(runtime))
	testassert.True(t, strings.HasPrefix(filepath.Base(runtime), "claude-review."), "runtime=%s", runtime)
}

func TestClaudeInterruptCollectsProcessGroup(t *testing.T) {
	h := newClaudeHarness(t)
	t.Setenv("FAKE_CLAUDE_SLEEP", "1")
	t.Setenv("CLAUDE_REVIEW_MAX_RUNTIME_SECONDS", "30")
	type result struct {
		code int
		err  string
	}
	ch := make(chan result, 1)
	go func() {
		code, _, err := h.review("claude", "PMQA", "确认改动正确")
		ch <- result{code, err}
	}()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(h.argvLog); err == nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	testassert.NoErr(t, testassert.ErrOf(os.Stat(h.argvLog)), "reviewer never started")
	proc, err := os.FindProcess(os.Getpid())
	testassert.NoErr(t, err)
	testassert.NoErr(t, proc.Signal(syscall.SIGINT))
	got := <-ch
	testassert.Eq(t, got.code, 130, "code")
	entries, err := os.ReadDir(h.tmp)
	testassert.NoErr(t, err)
	for _, e := range entries {
		testassert.False(t, strings.HasPrefix(e.Name(), "claude-review."), "runtime leftover %s", e.Name())
	}
}

func TestClaudeTimeout(t *testing.T) {
	h := newClaudeHarness(t)
	t.Setenv("FAKE_CLAUDE_SLEEP", "1")
	t.Setenv("CLAUDE_REVIEW_MAX_RUNTIME_SECONDS", "1")
	code, _, err := h.review("claude", "PMQA", "确认改动正确")
	testassert.False(t, code != 124 || !strings.Contains(err, "Claude review exceeded 1 seconds"), "code=%d err=%q", code, err)
}

const delayedTamperSeconds = 3

func TestClaudeDelayedTamperRejected(t *testing.T) {
	h := newClaudeHarness(t)
	target := filepath.Join(h.repo, "escaped.txt")
	t.Setenv("FAKE_CLAUDE_DELAYED_TAMPER", target)
	t.Setenv("FAKE_CLAUDE_TAMPER_DELAY", strconv.Itoa(delayedTamperSeconds))
	code, _, err := h.review("claude", "PMQA", "确认改动正确")
	testassert.False(t, code != 2 || !strings.Contains(err, "left background child processes"), "code=%d err=%q", code, err)
	time.Sleep(delayedTamperSeconds*time.Second + 300*time.Millisecond)
	testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Stat(target))), "tamper file should not exist")
}

func TestClaudeIncompleteOutput(t *testing.T) {
	h := newClaudeHarness(t)
	t.Setenv("FAKE_CLAUDE_BAD_OUTPUT", "1")
	code, _, err := h.review("claude", "PMQA", "确认改动正确")
	testassert.False(t, code != 1 || !strings.Contains(err, "did not complete with review text"), "code=%d err=%q", code, err)
}

func TestClaudeSpecSnapshot(t *testing.T) {
	h := newClaudeHarness(t)
	specDir := filepath.Join(h.root, "specs")
	testassert.NoErr(t, os.Mkdir(specDir, 0o755))
	spec := filepath.Join(specDir, "spec.md")
	testkit.WriteFile(t, spec, "# 任务契约\n")
	code, _, err := h.review("claude", "PMQA", spec)
	testassert.Eq(t, code, 0, "code=%d err=%s", code, err)
	prompt := readFile(t, h.promptLog)
	testassert.NotContains(t, prompt, spec, "prompt must not name original spec path")
	testassert.Eq(t, readFile(t, h.specLog), "# 任务契约\n", "snapshot mismatch")
}

func TestClaudeIncremental(t *testing.T) {
	h := newClaudeHarness(t)
	fixed := commitFile(t, h.repo, "c.txt", "fix\n", "修复")
	code, _, err := captureRun(t, []string{"claude", h.repo, h.base, fixed, "PMQA", "确认改动正确", "Prior findings: PM-001 closed by c.txt", h.head})
	testassert.Eq(t, code, 0, "code=%d err=%s", code, err)
	prompt := readFile(t, h.promptLog)
	testassert.Contains(t, prompt, "incremental re-review")
}
