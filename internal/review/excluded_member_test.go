//go:build unix

package review

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

// The review command itself, not only the board, continues a batch for the
// members that remain: the --task set shrinks, and the advance may name a
// delivery of the member that left.
func TestIncrementalReviewContinuesAfterAMemberLeft(t *testing.T) {
	h, root, _ := archiveHarness(t)
	ids := excludedMemberPlan(t, h, root)
	commandOK(t, "codex", "--task", ids[0], "--task", ids[1], "--batch-id", "batch", "--run-id", "first", h.repo, h.base, h.head, "PMQA", "Frozen lineage goal")
	commandOK(t, "assign", h.repo, dispositionJSON(t, h, "first-assignment", board.ReviewAssignment{RunID: "first", BatchID: "batch", Author: "main", Basis: "no findings", Items: map[string][]string{}}))
	commandOK(t, "aggregate", h.repo, "batch")

	s, err := board.ReadSnapshot(root, ids[1])
	testassert.NoErr(t, err)
	testassert.NoErr(t, testassert.ErrOf(board.MoveWithOptions(s.Entry, root, "trash", board.MoveOptions{Result: "trashed", Reason: "cancelled", Decision: "decision-1"})))
	target := commitFile(t, h.repo, "fix.txt", "fix scope\n", "fix")
	advance := filepath.Join(t.TempDir(), "advance.json")
	data := testkit.MarshalJSON(t, board.ReviewAdvance{PreviousTarget: h.head, Target: target, Reason: "delivery of the member that left", Deliveries: map[string]string{target: ids[1]}})
	testassert.NoErr(t, os.WriteFile(advance, data, 0o600))
	commandOK(t, "codex", "--task", ids[0], "--batch-id", "batch", "--run-id", "second", "--previous-run-id", "first", "--advance-file", advance, h.repo, h.base, target, "PMQA", "Frozen lineage goal")
	run, err := board.ReadReviewRun(root, "second")
	testassert.False(t, err != nil || run.ExecutionStatus != "ok" || len(run.TaskIDs) != 1, "%+v %v", run, err)
}

func excludedMemberPlan(t *testing.T, h *reviewHarness, root string) []string {
	t.Helper()
	ids := []string{"20260907-archive-test-task", "20260907-other-test-task"}
	for _, id := range ids {
		dir := filepath.Join(root, "working", id)
		testassert.NoErr(t, os.MkdirAll(dir, 0700))
		text := "# Lineage fixture\n\n- TYPE: Chore\n- SIZE: small\n- LANGUAGE: zh-CN\n- TASK_GROUP: 20260907-lineage-group\n- OWNER: codex\n- STARTED_AT: 2026-01-01 00:00\n- TASK_BRANCH: fixture\n\n## GOAL\n\nVerify lineage recovery.\n\n## SUMMARY\n\nFixture delivery verified.\n"
		testassert.NoErr(t, os.WriteFile(filepath.Join(dir, "spec.md"), []byte(text), 0600))
	}
	requirements := map[string]string{"PMQA": "required", "Security": "N/A: fixture"}
	p := board.ReviewPlan{Schema: 1, Sealed: true, PlanID: "plan", Author: "main", Basis: "lineage recovery", CWD: h.repo, ReportLanguage: "zh-CN", TaskIDs: ids, Batches: []board.ReviewPlanBatch{{BatchID: "batch", TaskIDs: ids, Base: h.base, TargetCommit: h.head, Requirements: requirements}}}
	commandOK(t, "plan", h.repo, dispositionJSON(t, h, "plan", p))
	t.Setenv("FAKE_CODEX_REPORT", "```kander-findings\n{\"FINDINGS\":[],\"NON_BLOCKING\":[]}\n```")
	return ids
}

// A run prepared before the exit recovers with its own frozen members.
func TestInterruptedIncrementalRunRecoversAfterAMemberLeft(t *testing.T) {
	h, root, _ := archiveHarness(t)
	ids := excludedMemberPlan(t, h, root)
	first := []string{"codex", "--task", ids[0], "--task", ids[1], "--batch-id", "batch", "--run-id", "first", h.repo, h.base, h.head, "PMQA", "Frozen lineage goal"}
	commandOK(t, first...)
	commandOK(t, "assign", h.repo, dispositionJSON(t, h, "first-assignment", board.ReviewAssignment{RunID: "first", BatchID: "batch", Author: "main", Basis: "no findings", Items: map[string][]string{}}))
	target := commitFile(t, h.repo, "fix.txt", "fix scope\n", "fix")
	commandOK(t, "advance", h.repo, dispositionJSON(t, h, "advance", board.ReviewBatchAdvance{BatchID: "batch", ExpectedRevision: 1, Advance: board.ReviewAdvance{PreviousTarget: h.head, Target: target, Reason: "member delivery", Deliveries: map[string]string{target: ids[0]}}}))

	args := []string{"codex", "--task", ids[0], "--task", ids[1], "--batch-id", "batch", "--run-id", "second", "--previous-run-id", "first", h.repo, h.base, target, "PMQA", "Frozen lineage goal"}
	options, remaining, err := parseArchiveOptions(args)
	testassert.NoErr(t, err)
	agent, rest, err := splitAgentArgs(remaining)
	testassert.NoErr(t, err)
	rest, err = hydrateIncremental(root, options, rest, false)
	testassert.NoErr(t, err)
	ctx, err := validateContextMode(agent, rest, false, "")
	testassert.NoErr(t, err)
	fresh, err := archiveInvocation(&ctx, options, rest, root, board.FindingsSchemaReceiver)
	testassert.False(t, err != nil || !fresh, "%v %v", fresh, err)
	testassert.NoErr(t, ctx.archive.phase("launching", "unknown"))
	s, err := board.ReadSnapshot(root, ids[1])
	testassert.NoErr(t, err)
	testassert.NoErr(t, testassert.ErrOf(board.MoveWithOptions(s.Entry, root, "trash", board.MoveOptions{Result: "trashed", Reason: "cancelled", Decision: "decision-1"})))
	code, _, stderr := captureRun(t, args)
	testassert.False(t, code != 2 || strings.Contains(stderr, "incremental batch/members mismatch"), "%d %s", code, stderr)
	run, err := board.ReadReviewRun(root, "second")
	testassert.False(t, err != nil || run.ExecutionStatus != "interrupted" || !slices.Equal(run.SkippedMembers, ids[1:]), "%+v %v", run, err)
}

// The close of a client of a server lists every fixed record whose fix commit left the batch
// history, and the same batch closes once the author appended the correction records.
func TestRemoteCloseListsRecordsWhoseFixCommitLeftTheHistoryUntilCorrected(t *testing.T) {
	w := newRemoteWorld(t)
	reviewed := w.h.head
	plan := board.ReviewPlan{Schema: 1, Sealed: true, PlanID: "plan", Author: "owner", Basis: "fix commit claims", CWD: w.h.repo, ReportLanguage: "en", TaskIDs: []string{w.task}, Batches: []board.ReviewPlanBatch{{BatchID: "batch", TaskIDs: []string{w.task}, Base: w.h.base, TargetCommit: reviewed, Requirements: map[string]string{"PMQA": "required", "Security": "N/A: fixture"}}}}
	commandOK(t, "plan", w.h.repo, dispositionJSON(t, w.h, "plan", plan))

	items := []board.ReviewFinding{lowItem("L-1"), lowItem("L-2")}
	data, err := json.Marshal(board.ReviewFindings{Findings: []board.ReviewFinding{}, NonBlocking: items})
	testassert.NoErr(t, err)
	t.Setenv("FAKE_CODEX_REPORT", "```kander-findings\n"+string(data)+"\n```")
	commandOK(t, "codex", "--task", w.task, "--run-id", "stable", "--batch-id", "batch", w.h.repo, w.h.base, reviewed, "PMQA", "Frozen goal")
	assignment := board.ReviewAssignment{RunID: "stable", BatchID: "batch", Author: "owner", Basis: "fixture attribution", Items: map[string][]string{"L-1": {w.task}, "L-2": {w.task}}}
	commandOK(t, "assign", w.h.repo, dispositionJSON(t, w.h, "assignment", assignment))

	var run board.ReviewRun
	w.resource(t, "runs", "stable", &run)
	record := func(item board.ReviewFinding, recordID, previous, fix string) {
		t.Helper()
		card, err := w.session.Project.Show(t.Context(), w.task)
		testassert.NoErr(t, err)
		d := board.ReviewDisposition{RecordID: recordID, PreviousRecordID: previous, RunID: "stable", BatchID: "batch", FindingID: item.ID, TaskID: w.task, Author: "codex", ReportHash: run.Hashes["report.md"], Original: item.Text, Status: "fixed", Basis: "fixture fix", FixCommit: fix, Verification: "fixture verification"}
		commandOK(t, "disposition", w.h.repo, dispositionJSON(t, w.h, recordID, d), strconv.FormatUint(card.Revision, 10))
	}
	gitRepo(t, w.h.repo, "checkout", "-q", "-b", "before-rebase")
	before := commitFile(t, w.h.repo, "fix.txt", "fixed\n", "fix")
	gitRepo(t, w.h.repo, "checkout", "-q", "-")
	after := commitFile(t, w.h.repo, "fix.txt", "fixed\n", "fix, rebased")
	record(items[0], "fix-l-1", "", before)
	record(items[1], "fix-l-2", "", before)
	var batch board.ReviewBatch
	w.resource(t, "batches", "batch", &batch)
	advance := board.ReviewBatchAdvance{BatchID: "batch", ExpectedRevision: batch.Revision, Advance: board.ReviewAdvance{PreviousTarget: reviewed, Target: after, Reason: "fixture fixes", Deliveries: map[string]string{after: w.task}}}
	commandOK(t, "advance", w.h.repo, dispositionJSON(t, w.h, "advance", advance))

	closeFile := func(name string) string {
		t.Helper()
		commandOK(t, "aggregate", w.h.repo, "batch")
		v := w.view(t, "batch")
		r := board.ReviewCloseRequest{BatchID: "batch", ExpectedRevision: v.Batch.Revision, ViewHash: board.ReviewViewDigest(v), Author: "owner", Roles: map[string]board.ReviewRoleConclusion{"PMQA": {RunID: "stable", PassedAt: reviewed, Basis: "independently verified"}}}
		return dispositionJSON(t, w.h, name, r)
	}
	code, _, stderr := captureRun(t, []string{"close", w.h.repo, closeFile("close-refused")})
	testassert.NotEq(t, code, 0, "close accepted a fix commit outside the batch history")
	for _, want := range []string{"Git ancestry", w.task, "stable", "L-1", "L-2", "fix-l-1", "fix-l-2", before, "patch-id", "snippets/execute-group-member.md"} {
		testassert.CheckContains(t, stderr, want, "missing")
	}
	got := w.progress(t)
	testassert.False(t, got.Status == "closed", "the refused close left the batch closed: %+v", got)

	record(items[0], "fix-l-1-rebased", "fix-l-1", after)
	record(items[1], "fix-l-2-rebased", "fix-l-2", after)
	commandOK(t, "close", w.h.repo, closeFile("close-corrected"))
	if got := w.progress(t); got.Status != "closed" {
		t.Fatalf("the corrected batch did not close: %+v", got)
	}
}

type reviewHarness struct {
	t            *testing.T
	root         string
	repo         string
	tmp          string
	home         string
	fake         string
	argvLog      string
	stdinLog     string
	promptLog    string
	cwdLog       string
	configDirLog string
	dataDirLog   string
	homeLog      string
	specLog      string
	base         string
	head         string
	repoReal     string
}

func writeFake(t *testing.T, path, body string) {
	t.Helper()
	testassert.NoErr(t, os.WriteFile(path, []byte(body), 0o755))
}

const fakeCodex = `#!/bin/sh
printf '%s\n' "$@" > "$FAKE_CODEX_ARGV"
instruction=$(cat)
if [ -n "${FAKE_CODEX_INSTRUCTION:-}" ]; then
    printf '%s' "$instruction" > "$FAKE_CODEX_INSTRUCTION"
fi
prompt=${instruction#*task file at }
prompt=${prompt%%; read the complete file first*}
contract=$(sed -n 's/^Before reviewing, read the complete review contract at \(.*\) and follow it exactly\.$/\1/p' "$prompt")
if [ -n "${FAKE_CODEX_CONTRACT_MODE:-}" ] && [ -n "$contract" ]; then
    ls -l "$contract" | awk '{print $1}' > "$FAKE_CODEX_CONTRACT_MODE"
fi
{
    cat "$prompt"
    if [ -n "$contract" ]; then
        cat "$contract"
    fi
} > "$FAKE_CODEX_STDIN"

out=""
while [ "$#" -gt 0 ]; do
    if [ "$1" = "--output-last-message" ]; then
        out="$2"
    fi
    shift
done

if [ -n "${FAKE_CODEX_TAMPER:-}" ]; then
    printf '%s\n' 'tampered' > "$FAKE_CODEX_TAMPER"
fi
if [ -n "${FAKE_CODEX_FAIL:-}" ]; then
    printf '%s\n' 'fake codex failure' >&2
    exit 3
fi
if [ -n "$out" ]; then
    printf '%s\n' "${FAKE_CODEX_REPORT:-REPORT BODY}" > "$out"
fi
exit 0
`

func newCodexHarness(t *testing.T) *reviewHarness {
	t.Helper()
	root := t.TempDir()
	h := &reviewHarness{
		t: t, root: root,
		repo: filepath.Join(root, "repo"),
		tmp:  filepath.Join(root, "tmp"),
		home: filepath.Join(root, "codex"),
	}
	for _, p := range []string{h.repo, h.tmp, h.home} {
		testassert.NoErr(t, os.Mkdir(p, 0o755))
	}
	h.fake = filepath.Join(root, "fake-codex")
	h.argvLog = filepath.Join(root, "argv.log")
	h.stdinLog = filepath.Join(root, "stdin.log")
	writeFake(t, h.fake, fakeCodex)
	gitRepo(t, h.repo, "init", "-q", "-b", "main")
	h.base = commitFile(t, h.repo, "a.txt", "base\n", "基线")
	h.head = commitFile(t, h.repo, "b.txt", "head\n", "改动")
	real, err := filepath.EvalSymlinks(h.repo)
	if err != nil {
		real = h.repo
	}
	h.repoReal = real
	t.Setenv("GIT_CEILING_DIRECTORIES", root)
	t.Setenv("TMPDIR", h.tmp)
	t.Setenv("TMP", h.tmp)
	t.Setenv("TEMP", h.tmp)
	setupLang(t, filepath.Join(root, "kander-config.json"))
	t.Setenv("CODEX_HOME", h.home)
	t.Setenv("CODEX_REVIEW_BIN", h.fake)
	t.Setenv("CODEX_REVIEW_CHECK_INTERVAL_SECONDS", "1")
	t.Setenv("CODEX_REVIEW_MAX_RUNTIME_SECONDS", "30")
	t.Setenv("FAKE_CODEX_ARGV", h.argvLog)
	t.Setenv("FAKE_CODEX_STDIN", h.stdinLog)
	return h
}

func (h *reviewHarness) review(agent string, extra ...string) (int, string, string) {
	h.t.Helper()
	args := append([]string{agent, h.repo, h.base, h.head}, extra...)
	return captureRun(h.t, args)
}

func (h *reviewHarness) defaultReview(roleTask ...string) (int, string, string) {
	h.t.Helper()
	if len(roleTask) == 0 {
		roleTask = []string{"PMQA", "确认改动正确"}
	}
	return h.review("codex", roleTask...)
}

func TestReviewInstructionEndsAtFileProtocol(t *testing.T) {
	line, err := reviewInstruction("", "PMQA", "/tmp/prompt.md")
	testassert.NoErr(t, err)
	testassert.True(t, strings.HasSuffix(line, "follow it exactly."), "line=%q", line)
}

func TestStdinReviewLanguageLivesInContract(t *testing.T) {
	h := newCodexHarness(t)
	t.Setenv("HOME", h.home)
	instructionLog := filepath.Join(h.root, "instruction.log")
	t.Setenv("FAKE_CODEX_INSTRUCTION", instructionLog)
	code, _, stderr := h.defaultReview()
	testassert.False(t, code != 0, "code=%d stderr=%s", code, stderr)
	language, err := reportLanguageFromConfig()
	testassert.NoErr(t, err)
	data := []byte(testkit.ReadFile(t, instructionLog))
	instruction := strings.TrimRight(string(data), "\n")
	testassert.False(t, !strings.HasSuffix(instruction, "follow it exactly.") || strings.Contains(instruction, "\n"), "instruction=%q", instruction)
	testassert.Contains(t, readFile(t, h.stdinLog), `Hard requirement for every conversation related to this review: communicate with the user in "`+language+`".`, "review contract lacks language")
}

func TestLineageFailuresRecoverThroughControlledCLI(t *testing.T) {
	for _, kind := range []string{"no-predecessor", "duplicate-reference", "missing-item", "reused-id", "foreign-predecessor"} {
		t.Run(kind, func(t *testing.T) {
			h, root, _ := archiveHarness(t)
			ids := []string{"20260907-archive-test-task", "20260907-other-test-task"}
			for _, id := range ids {
				dir := filepath.Join(root, "working", id)
				testassert.NoErr(t, os.MkdirAll(dir, 0700))
				text := "# Lineage fixture\n\n- TYPE: Chore\n- SIZE: small\n- LANGUAGE: zh-CN\n- TASK_GROUP: 20260907-lineage-group\n- OWNER: codex\n- STARTED_AT: 2026-01-01 00:00\n- TASK_BRANCH: fixture\n\n## GOAL\n\nVerify lineage recovery.\n\n## SUMMARY\n\nFixture delivery verified.\n"
				testassert.NoErr(t, os.WriteFile(filepath.Join(dir, "spec.md"), []byte(text), 0600))
			}
			requirements := map[string]string{"PMQA": "required", "Security": "N/A: fixture"}
			p := board.ReviewPlan{Schema: 1, Sealed: true, PlanID: "plan", Author: "main", Basis: "lineage recovery", CWD: h.repo, ReportLanguage: "zh-CN", TaskIDs: ids, Batches: []board.ReviewPlanBatch{{BatchID: "batch", TaskIDs: ids, Base: h.base, TargetCommit: h.head, Requirements: requirements}}}
			commandOK(t, "plan", h.repo, dispositionJSON(t, h, "plan", p))
			first := board.ReviewFinding{ID: "PM-01", Tier: "medium", Text: "Original finding", Evidence: "a.txt:1"}
			setReport := func(f board.ReviewFindings) string {
				data := testkit.MarshalJSON(t, f)
				report := "```kander-findings\n" + string(data) + "\n```"
				t.Setenv("FAKE_CODEX_REPORT", report)
				return report + "\n"
			}
			args := func(id, commit, previous string) []string {
				a := []string{"codex", "--task", ids[0], "--task", ids[1], "--batch-id", "batch", "--run-id", id}
				if previous != "" {
					a = append(a, "--previous-run-id", previous)
				}
				return append(a, h.repo, h.base, commit, "PMQA", "Frozen lineage goal")
			}
			assign := func(id string, finding *board.ReviewFinding) {
				t.Helper()
				items := map[string][]string{}
				if finding != nil {
					items[finding.ID] = []string{ids[0]}
				}
				commandOK(t, "assign", h.repo, dispositionJSON(t, h, id+"-assignment", board.ReviewAssignment{RunID: id, BatchID: "batch", Author: "main", Basis: "exact report coverage", Items: items}))
				if finding == nil {
					return
				}
				run, err := board.ReadReviewRun(root, id)
				testassert.NoErr(t, err)
				s, err := board.ReadSnapshot(root, ids[0])
				testassert.NoErr(t, err)
				d := board.ReviewDisposition{RecordID: id + "-author", RunID: id, BatchID: "batch", FindingID: finding.ID, TaskID: ids[0], Author: "codex", ReportHash: run.Hashes["report.md"], Original: finding.Text, Status: "rejected", Basis: "Independently checked source; claimed defect is not present"}
				commandOK(t, "disposition", h.repo, dispositionJSON(t, h, id+"-author", d), itoa(int(s.Revision)))
			}
			previous, target := "", h.head
			if kind != "no-predecessor" {
				setReport(board.ReviewFindings{Findings: []board.ReviewFinding{first}, NonBlocking: []board.ReviewFinding{}})
				commandOK(t, args("first", h.head, "")...)
				assign("first", &first)
				previous = "first"
				target = commitFile(t, h.repo, "fix.txt", "fix scope\n", "fix")
				commandOK(t, "advance", h.repo, dispositionJSON(t, h, "advance", board.ReviewBatchAdvance{BatchID: "batch", ExpectedRevision: 1, Advance: board.ReviewAdvance{PreviousTarget: h.head, Target: target, Reason: "member delivery", Deliveries: map[string]string{target: ids[0]}}}))
			}
			bad := board.ReviewFindings{Findings: []board.ReviewFinding{{ID: "PM-02", Tier: "medium", Text: "Invalid relation", Evidence: "a.txt:1", Lineage: &board.FindingRef{RunID: "first", FindingID: first.ID}}}, NonBlocking: []board.ReviewFinding{}}
			want := "finding lineage must reference unique immediate predecessor item"
			switch kind {
			case "duplicate-reference":
				bad.NonBlocking = []board.ReviewFinding{{ID: "PM-03", Tier: "low", Text: "Duplicate relation", Evidence: "a.txt:1", Lineage: &board.FindingRef{RunID: "first", FindingID: first.ID}}}
			case "missing-item":
				bad.Findings[0].Lineage.FindingID = "PM-MISSING"
				want = "lineage item not in predecessor"
			case "reused-id":
				bad.Findings[0] = first
				want = "reused finding ID requires explicit lineage"
			case "foreign-predecessor":
				bad.Findings[0].Lineage.RunID = "foreign"
			}
			original := setReport(bad)
			testassert.NoErr(t, testassert.ErrOf(board.ParseReviewFindings([]byte(original))), "fixture must be syntactically valid")
			badArgs := args("invalid", target, previous)
			code, output, stderr := captureRun(t, badArgs)
			testassert.False(t, code == 0 || output != original || !strings.Contains(stderr, want), "invalid relation accepted: %d %q %s", code, output, stderr)
			failed, err := board.ReadReviewRun(root, "invalid")
			testassert.False(t, err != nil || failed.ExecutionStatus != "failed" || failed.ExitCode == 0 || !strings.Contains(failed.FailureReason, want), "%+v %v", failed, err)
			if code, _, _ := captureRun(t, badArgs); code == 0 {
				t.Fatal("retry promoted failed output")
			}
			if code, _, _ := captureRun(t, []string{"assign", h.repo, dispositionJSON(t, h, "bad-assignment", board.ReviewAssignment{RunID: "invalid", BatchID: "batch", Author: "main", Basis: "cannot use invalid output", Items: map[string][]string{}})}); code == 0 {
				t.Fatal("invalid relation assigned")
			}
			commandOK(t, "aggregate", h.repo, "batch")
			for _, id := range ids {
				commandOK(t, "progress", h.repo, id)
				testassert.NotEq(t, moveCard(id, "done", board.MoveOptions{Result: "completed"}), 0, "invalid report completed member")
			}
			if previous != "" {
				// Resume the last valid predecessor, retaining the failed attempt as evidence.
				first.Lineage = &board.FindingRef{RunID: "first", FindingID: first.ID}
				setReport(board.ReviewFindings{Findings: []board.ReviewFinding{first}, NonBlocking: []board.ReviewFinding{}})
			} else {
				t.Setenv("FAKE_CODEX_REPORT", emptyStructuredReview)
			}
			if code, _, _ := captureRun(t, args("invalid-predecessor", target, "invalid")); code == 0 {
				t.Fatal("failed report used as semantic predecessor")
			}
			commandOK(t, args("replacement", target, previous)...)
			if previous != "" {
				prompt, err := board.ReadReviewOriginal(root, "replacement", "prompt.txt")
				testassert.False(t, err != nil || !strings.Contains(string(prompt), "Automatic archived review context:") || strings.Contains(string(prompt), "KANDER_AUTOMATIC_CONTEXT_BYTES:") || strings.Contains(string(prompt), "Additional caller-supplied review context:"), "empty supplement prompt framing: %v %s", err, prompt)
			}
			if previous == "" {
				assign("replacement", nil)
			} else {
				assign("replacement", &first)
			}
			v, err := board.ReadReviewBatchView(root, "batch")
			testassert.NoErr(t, err)
			r := board.ReviewCloseRequest{BatchID: "batch", ExpectedRevision: v.Batch.Revision, ViewHash: board.ReviewViewDigest(v), Author: "main", Roles: map[string]board.ReviewRoleConclusion{"PMQA": {RunID: "replacement", PassedAt: target, Basis: "verified valid report and original author conclusions"}}}
			if code, _, _ := captureRun(t, []string{"close", h.repo, dispositionJSON(t, h, "close", r)}); code == 0 {
				t.Fatal("failed attempt implicitly discarded")
			}
			r.ResolvedFailures = map[string]string{"invalid": "replacement"}
			commandOK(t, "close", h.repo, dispositionJSON(t, h, "close", r))
			for _, id := range ids {
				testassert.Eq(t, moveCard(id, "done", board.MoveOptions{Result: "completed"}), 0, "recovered member cannot finish")
			}
			after, err := board.ReadReviewRun(root, "invalid")
			testassert.False(t, err != nil || !reflect.DeepEqual(after, failed), "failed run rewritten")
			saved, err := board.ReadReviewOriginal(root, "invalid", "report.md")
			testassert.False(t, err != nil || string(saved) != original, "invalid original rewritten")
			problems := board.CheckReviewGate(root, ids)
			testassert.False(t, len(problems) > 0, problems)
		})
	}
}

func TestReviewPublishedLocalDeliveryWithoutOrigin(t *testing.T) {
	h, session, task, requirements := remoteReviewHarness(t, nil, true)
	testassert.True(t, api.IsLocalRemote(session.Info.Remote), session.Info.Remote)
	credential, found, err := session.Credential(task.TaskID)
	testassert.False(t, err != nil || !found, "credential %t %v", found, err)
	credential.Worktree = h.repo
	testassert.NoErr(t, session.SaveCredential(credential))
	current, err := session.Project.Show(t.Context(), task.TaskID)
	testassert.NoErr(t, err)
	text := strings.Replace(current.Text, "- TASK_BRANCH:", "- TASK_BRANCH: local-review-task", 1)
	testassert.NoErr(t, testassert.ErrOf(session.Project.PutDocument(t.Context(), "", task.TaskID, api.Document{Path: "spec.md", Text: text, ExpectedRevision: current.Revision}, credential.Claim())))
	testassert.NoErr(t, testassert.ErrOf(session.MoveTask(t.Context(), task.TaskID, api.Move{State: "review", DeliveryCommit: h.head})))
	report := "Local delivery review\n" + emptyStructuredReview
	t.Setenv("FAKE_CODEX_REPORT", report)
	code, out, stderr := captureRun(t, []string{"codex", "--task", task.TaskID, "--run-id", "local-run", "--batch-id", "local-batch", "--requirements-file", requirements, h.repo, h.base, h.head, "PMQA", "Review local delivery"})
	testassert.False(t, code != 0 || out != report+"\n", "review: %d %q %s", code, out, stderr)
}

const fakePi = `#!/bin/sh
cat > "$FAKE_PI_STDIN"
printf '%s\n' 'PI REPORT BODY'
exit 0
`

func TestPiReviewRunsWithoutPiHome(t *testing.T) {
	root := t.TempDir()
	h := &reviewHarness{t: t, root: root, repo: filepath.Join(root, "repo"), tmp: filepath.Join(root, "tmp"), home: filepath.Join(root, "home")}
	for _, p := range []string{h.repo, h.tmp, h.home} {
		testassert.NoErr(t, os.Mkdir(p, 0o755))
	}
	h.fake = filepath.Join(root, "fake-pi")
	h.stdinLog = filepath.Join(root, "stdin.log")
	writeFake(t, h.fake, fakePi)
	gitRepo(t, h.repo, "init", "-q", "-b", "main")
	h.base = commitFile(t, h.repo, "a.txt", "base\n", "base")
	h.head = commitFile(t, h.repo, "b.txt", "head\n", "change")
	t.Setenv("GIT_CEILING_DIRECTORIES", root)
	t.Setenv("TMPDIR", h.tmp)
	setupLang(t, filepath.Join(root, "kander-config.json"))
	// HOME exists but has no .pi directory; the optional home policy must accept it.
	t.Setenv("HOME", h.home)
	t.Setenv("PI_REVIEW_BIN", h.fake)
	t.Setenv("PI_REVIEW_CHECK_INTERVAL_SECONDS", "1")
	t.Setenv("PI_REVIEW_MAX_RUNTIME_SECONDS", "30")
	t.Setenv("FAKE_PI_STDIN", h.stdinLog)

	code, out, err := h.review("pi", "PMQA", "confirm the change")
	testassert.Eq(t, code, 0, "pi review without ~/.pi code=%d err=%s", code, err)
	testassert.Contains(t, out, "PI REPORT BODY", "out=%q err=%q", out, err)
	testassert.Contains(t, readFile(t, h.stdinLog), "task file at ", "stdin instruction")
}

// pinnedArchiveHarness pins the PMQA reviewer on the archive card, requires both
// roles, and reviews the live card spec instead of a goal string.
func pinnedArchiveHarness(t *testing.T, pins string) (*reviewHarness, string, []string, string) {
	t.Helper()
	h, root, args := archiveHarness(t)
	t.Setenv("FAKE_CODEX_REPORT", "```kander-findings\n{\"FINDINGS\":[],\"NON_BLOCKING\":[]}\n```")
	id := args[2]
	spec := filepath.Join(root, "working", id, "spec.md")
	text := strings.Replace(readFile(t, spec), "- TASK_BRANCH: task\n", "- TASK_BRANCH: task\n"+pins, 1)
	testassert.NoErr(t, os.WriteFile(spec, []byte(text), 0600))
	testassert.NoErr(t, os.WriteFile(args[10], []byte(`{"PMQA":"required","Security":"required"}`), 0600))
	args[len(args)-1] = spec
	return h, root, args, spec
}

func TestPinnedReviewRecordsKeepTheBatchContextFrozen(t *testing.T) {
	h, root, args, spec := pinnedArchiveHarness(t, "- REVIEW_PMQA_AGENT: codex\n- REVIEW_PMQA_MODEL: pinned-review\n")
	id := args[2]
	code, _, stderr := captureRun(t, args)
	testassert.False(t, code != 0, "PMQA: %d %s", code, stderr)
	run, err := board.ReadReviewRun(root, "stable")
	testassert.False(t, err != nil || run.Model != "pinned-review", "run=%+v err=%v", run, err)
	testassert.Contains(t, readFile(t, h.argvLog), "pinned-review", "argv")
	testassert.Contains(t, readFile(t, spec), "- REVIEW_PMQA_RESOLVED: agent=codex(forced) model=pinned-review(forced) effort=", "card")
	frozenPath := filepath.Join(filepath.Dir(spec), "reviews", "stable", "task-context.md")
	frozen := readFile(t, frozenPath)
	testassert.False(t, strings.Contains(frozen, "_RESOLVED:") || !strings.Contains(frozen, "- REVIEW_PMQA_MODEL: pinned-review\n"), "frozen context=%s", frozen)

	// Later runs of the batch pass the frozen snapshot, as for every card whose
	// live spec gained a REVIEWS index line; the records never enter it, so the
	// pins still come from the bound card itself.
	security := append([]string(nil), args...)
	security[6], security[len(security)-2], security[len(security)-1] = "security", "Security", frozenPath
	if code, _, stderr := captureRun(t, security); code != 0 {
		t.Fatalf("Security: %d %s", code, stderr)
	}
	card := readFile(t, spec)
	testassert.False(t, !strings.Contains(card, "- REVIEW_SECURITY_RESOLVED: agent=codex(cli) model=") || !strings.Contains(card, "(config:small)"), "card=%s", card)

	// An executor relaunch rewrites EXEC_RESOLVED before the incremental round.
	text, err := board.WithResolvedRecord(readFile(t, spec), board.FieldExecResolved, "agent=claude(config:small)")
	testassert.NoErr(t, err)
	testassert.NoErr(t, os.WriteFile(spec, []byte(text), 0600))
	for _, runID := range []string{"stable", "security"} {
		testassert.NoErr(t, board.AssignReviewFindings(root, board.ReviewAssignment{RunID: runID, BatchID: "batch", Author: "coordinator", Basis: "empty structured report", Items: map[string][]string{}}))
	}
	next := commitFile(t, h.repo, "fix.txt", "fix", "fix")
	advance := filepath.Join(h.root, "advance.json")
	data, _ := json.Marshal(board.ReviewAdvance{PreviousTarget: h.head, Target: next, Reason: "fix", Deliveries: map[string]string{next: id}})
	testassert.NoErr(t, os.WriteFile(advance, data, 0600))
	incremental := []string{"codex", "--task", id, "--batch-id", "batch", "--run-id", "fixed", "--previous-run-id", "stable", "--advance-file", advance, h.repo, h.base, next, "PMQA", frozenPath, "fix context", h.head}
	if code, _, stderr := captureRun(t, incremental); code != 0 {
		t.Fatalf("incremental: %d %s", code, stderr)
	}
	fixed, err := board.ReadReviewRun(root, "fixed")
	testassert.False(t, err != nil || fixed.Model != "pinned-review", "incremental run=%+v err=%v", fixed, err)
}

func TestPinnedReviewConflictsFailBeforeTheReviewer(t *testing.T) {
	for name, setup := range map[string]func(args []string) []string{
		"cli reviewer": func(args []string) []string {
			args[0] = "claude"
			return args
		},
		"environment model": func(args []string) []string {
			t.Setenv("CODEX_REVIEW_MODEL", "other-model")
			return args
		},
	} {
		t.Run(name, func(t *testing.T) {
			h, root, args, _ := pinnedArchiveHarness(t, "- REVIEW_PMQA_AGENT: codex\n- REVIEW_PMQA_MODEL: pinned-review\n")
			code, _, stderr := captureRun(t, setup(args))
			testassert.False(t, code != 2 || !strings.Contains(stderr, "REVIEW_PMQA_"), "%d %s", code, stderr)
			_, exists, err := board.LookupReviewRun(root, "stable")
			testassert.False(t, err != nil || exists, "run persisted: %v %v", exists, err)
			testassert.Err(t, testassert.ErrOf(os.Stat(h.argvLog)), "reviewer started")
		})
	}
}

func TestBoundReviewPinningRequiresOneSettingPerRole(t *testing.T) {
	_, root, args, spec := pinnedArchiveHarness(t, "- REVIEW_PMQA_AGENT: codex\n")
	first := args[2]
	second := "20260907-archive-other-task"
	testassert.NoErr(t, os.MkdirAll(filepath.Join(root, "working", second), 0700))
	other := strings.Replace(readFile(t, spec), "- SIZE: small\n", "- SIZE: large\n", 1)
	testassert.NoErr(t, os.WriteFile(filepath.Join(root, "working", second, "spec.md"), []byte(other), 0600))
	pinning, err := boundReviewPinning(root, []string{first, second}, "PMQA")
	testassert.False(t, err != nil || pinning.pin.Agent != "codex" || pinning.scale != "large", "pinning=%+v err=%v", pinning, err)
	unpinned := strings.Replace(other, "- REVIEW_PMQA_AGENT: codex\n", "", 1)
	testassert.NoErr(t, os.WriteFile(filepath.Join(root, "working", second, "spec.md"), []byte(unpinned), 0600))
	if _, err := boundReviewPinning(root, []string{first, second}, "PMQA"); err == nil || !strings.Contains(err.Error(), second) || !strings.Contains(err.Error(), "--contract-decision-file") {
		t.Fatalf("forced vs unset accepted: %v", err)
	}
	if pinning, err := boundReviewPinning(root, []string{second}, "PMQA"); err != nil || pinning.any || pinning.scale != "" {
		t.Fatalf("unpinned card pinning=%+v err=%v", pinning, err)
	}
}

// The coordinator of a single-card batch is no holder: its abandon waits for the
// holder's confirmation, leaves a review request on the member card, and succeeds
// with the same arguments once the holder confirmed. The holder abandons directly.
func TestCoordinatorAbandonWaitsForTheHolder(t *testing.T) {
	r := newCoordinatedRun(t, 1)
	unlock, err := r.store.Lock("coordinated-run")
	testassert.NoErr(t, err)
	defer unlock()
	requirements := map[string]string{"PMQA": "required", "Security": "N/A: repository policy"}
	originals := map[string][]byte{"task-context.md": []byte("frozen task"), "review-context.md": []byte("context")}
	_, _, err = r.store.Prepare(r.input(), requirements, nil, originals, "test")
	r.awaitHolder(err)
	run, _, err := r.store.Prepare(r.input(), requirements, nil, originals, "test")
	testassert.NoErr(t, err)
	run.LaunchStatus, run.ExecutionStatus = "started", "ok"
	run, err = r.store.Finalize(run, []byte(emptyStructuredReview))
	testassert.NoErr(t, err)

	request := board.ReviewAbandonRequest{RunID: run.RunID, Decision: "user decision 2026-11-19", Reason: "the writer secret was lost"}
	data, err := json.Marshal(request)
	testassert.NoErr(t, err)
	input := filepath.Join(t.TempDir(), "abandon.json")
	testassert.NoErr(t, os.WriteFile(input, data, 0o600))
	reviewRequests := func(session *remote.Session) int {
		t.Helper()
		requests, err := session.Project.Requests(t.Context(), r.ids[0])
		testassert.NoErr(t, err)
		count := 0
		for _, request := range requests {
			if request.Kind == api.RequestReview {
				count++
			}
		}
		return count
	}
	before := reviewRequests(r.holder)
	_, err = remoteEvidenceAction(t.Context(), r.coordinate, "/host-b/clone", "abandon", input, nil)
	testassert.True(t, api.IsCode(err, api.CodeEvidenceIncomplete), "want a wait for the holder: %v", err)
	id := regexp.MustCompile(`review-[0-9a-f]{64}`).FindString(err.Error())
	testassert.NotEq(t, id, "", "wait omits the publication: %v", err)
	got := reviewRequests(r.holder)
	testassert.False(t, got != before+1, "the abandon left %d new review requests on the member card, want 1", got-before)
	var stored board.ReviewRun
	if err := readRemoteResource(t.Context(), r.coordinate, "runs", run.RunID, &stored); err != nil || stored.Abandonment != nil {
		t.Fatalf("the run changed before the holder confirmed: %+v %v", stored, err)
	}
	testassert.NoErr(t, testassert.ErrOf(r.holder.ConfirmReviewPublication(t.Context(), id, r.ids[0])))
	testassert.NoErr(t, testassert.ErrOf(remoteEvidenceAction(t.Context(), r.coordinate, "/host-b/clone", "abandon", input, nil)), "the confirmed abandon was refused")
	if err := readRemoteResource(t.Context(), r.coordinate, "runs", run.RunID, &stored); err != nil || stored.Abandonment == nil || stored.Abandonment.Decision != request.Decision {
		t.Fatalf("the run is not abandoned: %+v %v", stored, err)
	}
}

func TestHolderAbandonsDirectlyThroughTheCommand(t *testing.T) {
	r := newCoordinatedRun(t, 1)
	unlock, err := r.store.Lock("coordinated-run")
	testassert.NoErr(t, err)
	defer unlock()
	requirements := map[string]string{"PMQA": "required", "Security": "N/A: repository policy"}
	originals := map[string][]byte{"task-context.md": []byte("frozen task"), "review-context.md": []byte("context")}
	_, _, err = r.store.Prepare(r.input(), requirements, nil, originals, "test")
	r.awaitHolder(err)
	run, _, err := r.store.Prepare(r.input(), requirements, nil, originals, "test")
	testassert.NoErr(t, err)
	run.LaunchStatus, run.ExecutionStatus = "started", "ok"
	run, err = r.store.Finalize(run, []byte(emptyStructuredReview))
	testassert.NoErr(t, err)
	data, err := json.Marshal(board.ReviewAbandonRequest{RunID: run.RunID, Decision: "user decision 2026-11-19", Reason: "the writer secret was lost"})
	testassert.NoErr(t, err)
	input := filepath.Join(t.TempDir(), "abandon.json")
	testassert.NoErr(t, os.WriteFile(input, data, 0o600))
	requests := func() int {
		list, err := r.holder.Project.Requests(t.Context(), r.ids[0])
		testassert.NoErr(t, err)
		return len(list)
	}
	before := requests()
	testassert.NoErr(t, testassert.ErrOf(remoteEvidenceAction(t.Context(), r.holder, "/host-a/clone", "abandon", input, nil)), "the holder was refused")
	var stored board.ReviewRun
	if err := readRemoteResource(t.Context(), r.holder, "runs", run.RunID, &stored); err != nil || stored.Abandonment == nil {
		t.Fatalf("the run is not abandoned: %+v %v", stored, err)
	}
	got := requests()
	testassert.False(t, got != before, "a direct abandon created %d requests", got-before)
}

// With several live members a process that holds no member and coordinates no
// group is refused before any joint material or request exists; the coordinator
// of the group still gets its wait.
func TestStrangerCannotAskForAJointAbandon(t *testing.T) {
	r := newCoordinatedRunKeeping(t, 2, 2, true)
	unlock, err := r.store.Lock("coordinated-run")
	testassert.NoErr(t, err)
	defer unlock()
	requirements := map[string]string{"PMQA": "required", "Security": "N/A: repository policy"}
	originals := map[string][]byte{"task-context.md": []byte("frozen task"), "review-context.md": []byte("context")}
	input := r.input()
	input.TaskIDs = r.ids
	_, _, err = r.store.Prepare(input, requirements, nil, originals, "test")
	testassert.True(t, api.IsCode(err, api.CodeEvidenceIncomplete), "want a wait for the holders: %v", err)
	publication := regexp.MustCompile(`review-[0-9a-f]{64}`).FindString(err.Error())
	for _, id := range r.ids {
		testassert.NoErr(t, testassert.ErrOf(r.holder.ConfirmReviewPublication(t.Context(), publication, id)))
	}
	run, _, err := r.store.Prepare(input, requirements, nil, originals, "test")
	testassert.NoErr(t, err)
	run.LaunchStatus, run.ExecutionStatus = "started", "ok"
	run, err = r.store.Finalize(run, []byte(emptyStructuredReview))
	testassert.NoErr(t, err)
	data, err := json.Marshal(board.ReviewAbandonRequest{RunID: run.RunID, Decision: "user decision 2026-11-19", Reason: "the writer secret was lost"})
	testassert.NoErr(t, err)
	abandonFile := filepath.Join(t.TempDir(), "abandon.json")
	testassert.NoErr(t, os.WriteFile(abandonFile, data, 0o600))
	requests := func() int {
		total := 0
		for _, id := range r.ids {
			list, err := r.holder.Project.Requests(t.Context(), id)
			testassert.NoErr(t, err)
			total += len(list)
		}
		return total
	}
	before := requests()
	_, err = remoteEvidenceAction(t.Context(), r.stranger, "/host-c/clone", "abandon", abandonFile, nil)
	testassert.True(t, api.IsCode(err, api.CodeHeldByOther), "a stranger was not refused: %v", err)
	// A credential of another generation is no authority either, also before the
	// worker has marked it lost.
	for _, id := range r.ids {
		grant := r.grants[id]
		stale := remote.Credential{ServerURL: r.stranger.ServerURL, ClientID: "host-c", ProjectID: r.stranger.Info.ID, TaskID: id, ExecutionID: "stale-" + id, Generation: grant.Claim.Generation + 1, Token: grant.Token}
		testassert.NoErr(t, r.stranger.SaveCredential(stale))
	}
	_, err = remoteEvidenceAction(t.Context(), r.stranger, "/host-c/clone", "abandon", abandonFile, nil)
	testassert.True(t, api.IsCode(err, api.CodeHeldByOther), "a credential of another generation was accepted: %v", err)
	got := requests()
	testassert.False(t, got != before, "a stranger created %d requests", got-before)
	_, err = remoteEvidenceAction(t.Context(), r.coordinate, "/host-b/clone", "abandon", abandonFile, nil)
	testassert.True(t, api.IsCode(err, api.CodeEvidenceIncomplete), "the coordinator was not asked to wait: %v", err)
	if got := requests(); got != before+len(r.ids) {
		t.Fatalf("the coordinator's wait left %d requests, want one per holder", got-before)
	}
}
