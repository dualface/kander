//go:build unix

package review

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

// combinedHarness is the archive harness for a combined review: both roles required, the role
// argument PMQA+Security, and a reviewer that counts its launches in the returned file.
func combinedHarness(t *testing.T) (*reviewHarness, string, []string, string) {
	t.Helper()
	h, root, args := archiveHarness(t)
	testassert.NoErr(t, os.WriteFile(args[10], []byte(`{"PMQA":"required","Security":"required"}`), 0600))
	args[14] = "pmqa+security"
	launches := filepath.Join(h.root, "launches")
	original := h.fake + "-original"
	testassert.NoErr(t, os.Rename(h.fake, original))
	writeFake(t, h.fake, "#!/bin/sh\necho launch >> '"+launches+"'\nexec '"+original+"' \"$@\"\n")
	return h, root, args, launches
}

func launchCount(t *testing.T, path string) int {
	t.Helper()
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return 0
	}
	testassert.NoErr(t, err)
	return strings.Count(string(data), "launch\n")
}

func findingsBlock(t *testing.T, findings board.ReviewFindings) string {
	t.Helper()
	if findings.Findings == nil {
		findings.Findings = []board.ReviewFinding{}
	}
	if findings.NonBlocking == nil {
		findings.NonBlocking = []board.ReviewFinding{}
	}
	data := testkit.MarshalJSON(t, findings)
	return "```kander-findings\n" + string(data) + "\n```\n"
}

// combinedReport is a report with one part per role, each holding its own findings block.
func combinedReport(t *testing.T, pmqa, security board.ReviewFindings) (report, pmqaPart, securityPart string) {
	t.Helper()
	pmqaPart = combinedRoleMarker("PMQA") + "\nRole: PMQA\n" + findingsBlock(t, pmqa)
	securityPart = combinedRoleMarker("Security") + "\nRole: Security\n" + findingsBlock(t, security)
	return pmqaPart + securityPart, pmqaPart, securityPart
}

func TestCombinedReviewRecordsOneRunPerRoleFromOneLaunch(t *testing.T) {
	h, root, args, launches := combinedHarness(t)
	pmqa := board.ReviewFindings{Findings: []board.ReviewFinding{{ID: "PMQA-1", Tier: "medium", Text: "quality defect", Evidence: "b.txt:1"}}}
	security := board.ReviewFindings{NonBlocking: []board.ReviewFinding{{ID: "Security-1", Tier: "low", Text: "hardening note", Evidence: "b.txt:1"}}}
	report, pmqaPart, securityPart := combinedReport(t, pmqa, security)
	t.Setenv("FAKE_CODEX_REPORT", report)
	code, out, stderr := captureRun(t, append([]string{"--json"}, args...))
	testassert.Eq(t, code, 0, "%d %s %s", code, out, stderr)
	testassert.Eq(t, launchCount(t, launches), 1, "reviewer launched")
	result := testkit.UnmarshalJSON[reviewResult](t, []byte(out))
	want := []reviewRunState{{Role: "PMQA", RunID: "stable-pmqa", ExecutionStatus: "ok"}, {Role: "Security", RunID: "stable-security", ExecutionStatus: "ok"}}
	testassert.False(t, !slices.Equal(result.Runs, want) || result.RunID != "" || result.ExecutionStatus != "" || result.BatchID != "batch" || result.Report != report+"\n", "result=%+v", result)
	runs := map[string]board.ReviewRun{}
	for _, id := range []string{"stable-pmqa", "stable-security"} {
		run, err := board.ReadReviewRun(root, id)
		testassert.NoErr(t, err)
		testassert.NoErr(t, board.ReviewPublicationComplete(root, id))
		runs[id] = run
	}
	first, second := runs["stable-pmqa"], runs["stable-security"]
	testassert.False(t, first.Role != "PMQA" || second.Role != "Security" || first.Reviewer != second.Reviewer || first.Base != second.Base || first.Commit != second.Commit || first.BatchID != second.BatchID || !slices.Equal(first.TaskIDs, second.TaskIDs), "pmqa=%+v security=%+v", first, second)
	for id, part := range map[string]string{"stable-pmqa": pmqaPart, "stable-security": securityPart} {
		data, err := board.ReadReviewOriginal(root, id, "report.md")
		testassert.False(t, err != nil || string(data) != part+"\n" && string(data) != part, "%s report=%q err=%v", id, data, err)
		findings, err := board.ParseReviewFindings(data)
		testassert.NoErr(t, err, "%s: %v", id, err)
		for _, item := range append(findings.Findings, findings.NonBlocking...) {
			testassert.True(t, strings.HasPrefix(item.ID, runs[id].Role+"-"), "%s holds %s", id, item.ID)
		}
		raw, err := board.ReadReviewOriginal(root, id, "output.raw")
		testassert.False(t, err != nil || !strings.Contains(string(raw), report), "%s raw=%q err=%v", id, raw, err)
	}
	contract, err := board.ReadReviewOriginal(root, "stable-security", "review-contract.md")
	testassert.False(t, err != nil || !strings.Contains(string(contract), "## Role: PMQA") || !strings.Contains(string(contract), "## Role: Security") || !strings.Contains(string(contract), combinedRoleMarker("Security")), "contract=%s err=%v", contract, err)
	prompt := readFile(t, h.stdinLog)
	testassert.Contains(t, prompt, "You are the PMQA+Security review agent.", "prompt")

	// The same invocation again replays both runs without a reviewer.
	code, out, stderr = captureRun(t, args)
	testassert.False(t, code != 0 || launchCount(t, launches) != 1 || !strings.Contains(out, pmqaPart) || !strings.Contains(out, securityPart), "replay %d %q %s", code, out, stderr)
}

func TestCombinedReviewFailsBothRunsTogether(t *testing.T) {
	for name, setup := range map[string]func(t *testing.T){
		"markers out of order": func(t *testing.T) {
			_, pmqaPart, securityPart := combinedReport(t, board.ReviewFindings{}, board.ReviewFindings{})
			t.Setenv("FAKE_CODEX_REPORT", securityPart+pmqaPart)
		},
		"marker missing": func(t *testing.T) {
			t.Setenv("FAKE_CODEX_REPORT", emptyStructuredReview)
		},
		"markers invalid in another language": func(t *testing.T) {
			t.Setenv(config.EnvLang, "cn")
			config.BindConfigLanguage(nil)
			t.Cleanup(func() { config.BindConfigLanguage(nil) })
			t.Setenv("FAKE_CODEX_REPORT", emptyStructuredReview)
		},
		"reviewer failed": func(t *testing.T) {
			t.Setenv("FAKE_CODEX_FAIL", "1")
		},
	} {
		t.Run(name, func(t *testing.T) {
			_, root, args, launches := combinedHarness(t)
			setup(t)
			code, _, stderr := captureRun(t, args)
			testassert.False(t, code == 0 || launchCount(t, launches) != 1, "%d %s", code, stderr)
			var reasons []string
			for _, id := range []string{"stable-pmqa", "stable-security"} {
				run, err := board.ReadReviewRun(root, id)
				testassert.NoErr(t, err)
				testassert.False(t, run.ExecutionStatus != "failed" || run.Phase != "finalized", "%s: %+v", id, run)
				testassert.Err(t, testassert.ErrOf(board.ReadReviewOriginal(root, id, "report.md")), "%s kept a report", id)
				reasons = append(reasons, run.FailureReason)
			}
			testassert.Eq(t, reasons[0], reasons[1], "reasons differ")
			if name != "reviewer failed" {
				testassert.Eq(t, reasons[0], "combined report role markers invalid", "reason")
				for _, id := range []string{"stable-pmqa", "stable-security"} {
					raw, err := board.ReadReviewOriginal(root, id, "output.raw")
					testassert.False(t, err != nil || len(raw) == 0, "%s raw=%q err=%v", id, raw, err)
				}
			}
		})
	}
}

func TestCombinedReviewRefusesBeforeTheReviewerStarts(t *testing.T) {
	refusals := map[string]string{
		"security not required": "needs PMQA and Security required in batch batch, but Security is not",
		"reviewers differ":      "PMQA selects codex and Security selects claude",
		"security pin differs":  "REVIEW_SECURITY_MODEL pins other-model but this combined review runs with",
		"orphan run":            "combined review run stable-pmqa exists but stable-security does not",
		"base ID too long":      "is too long for a combined review",
	}
	for name, setup := range map[string]func(t *testing.T, h *reviewHarness, root string, args []string) []string{
		"security not required": func(t *testing.T, h *reviewHarness, _ string, args []string) []string {
			testassert.NoErr(t, os.WriteFile(args[10], []byte(`{"PMQA":"required","Security":"N/A: project"}`), 0600))
			return args
		},
		"reviewers differ": func(t *testing.T, h *reviewHarness, root string, args []string) []string {
			pinCard(t, root, args[2], "- REVIEW_SECURITY_AGENT: claude\n")
			return args[1:]
		},
		"security pin differs": func(t *testing.T, h *reviewHarness, root string, args []string) []string {
			pinCard(t, root, args[2], "- REVIEW_SECURITY_AGENT: codex\n- REVIEW_SECURITY_MODEL: other-model\n")
			return args
		},
		"orphan run": func(t *testing.T, h *reviewHarness, root string, args []string) []string {
			single := append([]string(nil), args...)
			single[6], single[14] = "stable-pmqa", "PMQA"
			t.Setenv("FAKE_CODEX_REPORT", emptyStructuredReview)
			code, _, stderr := captureRun(t, single)
			testassert.False(t, code != 0, "single run %d %s", code, stderr)
			return args
		},
		"base ID too long": func(t *testing.T, h *reviewHarness, root string, args []string) []string {
			args[6] = strings.Repeat("a", 56)
			return args
		},
	} {
		t.Run(name, func(t *testing.T) {
			h, root, args, launches := combinedHarness(t)
			args = setup(t, h, root, args)
			before := launchCount(t, launches)
			code, _, stderr := captureRun(t, args)
			testassert.False(t, code != 2 || launchCount(t, launches) != before || !strings.Contains(stderr, refusals[name]), "%d %s", code, stderr)
			if name != "orphan run" {
				_, found, err := board.LookupReviewRun(root, "stable-pmqa")
				testassert.False(t, err != nil || found, "run created: %v %v", found, err)
			}
		})
	}
}

func pinCard(t *testing.T, root, id, pins string) {
	t.Helper()
	spec := filepath.Join(root, "working", id, "spec.md")
	text := strings.Replace(readFile(t, spec), "- TASK_BRANCH: task\n", "- TASK_BRANCH: task\n"+pins, 1)
	testassert.NoErr(t, os.WriteFile(spec, []byte(text), 0600))
}

func TestCombinedReviewUsesThePMQAModel(t *testing.T) {
	h, root, args, _ := combinedHarness(t)
	pinCard(t, root, args[2], "- REVIEW_PMQA_AGENT: codex\n- REVIEW_PMQA_MODEL: pmqa-model\n")
	report, _, _ := combinedReport(t, board.ReviewFindings{}, board.ReviewFindings{})
	t.Setenv("FAKE_CODEX_REPORT", report)
	code, _, stderr := captureRun(t, args)
	testassert.False(t, code != 0, "%d %s", code, stderr)
	testassert.Contains(t, readFile(t, h.argvLog), "pmqa-model", "argv")
	for _, id := range []string{"stable-pmqa", "stable-security"} {
		run, err := board.ReadReviewRun(root, id)
		testassert.False(t, err != nil || run.Model != "pmqa-model", "%s: %+v %v", id, run, err)
	}
}

func TestCombinedReviewRecordsEachRolesPinSources(t *testing.T) {
	_, root, args, _ := combinedHarness(t)
	cfg, err := config.Effective(nil)
	testassert.NoErr(t, err)
	model, _ := config.ReviewModelFor(cfg, "codex", "PMQA", "small")
	testassert.NotEq(t, model, "", "the harness configures no PMQA review model")
	// Security pins the model PMQA takes from the configuration: the review is valid, and each
	// role records where its own value came from.
	pinCard(t, root, args[2], "- REVIEW_SECURITY_AGENT: codex\n- REVIEW_SECURITY_MODEL: "+model+"\n")
	report, _, _ := combinedReport(t, board.ReviewFindings{}, board.ReviewFindings{})
	t.Setenv("FAKE_CODEX_REPORT", report)
	code, _, stderr := captureRun(t, args)
	testassert.False(t, code != 0, "%d %s", code, stderr)
	text := readFile(t, filepath.Join(root, "working", args[2], "spec.md"))
	security, pmqa := resolvedLine(text, "REVIEW_SECURITY_RESOLVED"), resolvedLine(text, "REVIEW_PMQA_RESOLVED")
	testassert.Contains(t, security, "model="+model+"(forced)", "Security record %q:\n%s", security, text)
	testassert.Contains(t, pmqa, "model="+model+"(config:small)", "PMQA record %q:\n%s", pmqa, text)
}

// TestCombinedReviewKeepsTheFixedMarkerReasonWithProcessEvidence uses a reviewer child that exits
// during the recheck, so process evidence is kept while the report itself lacks its markers.
func TestCombinedReviewKeepsTheFixedMarkerReasonWithProcessEvidence(t *testing.T) {
	h, root, args := archiveHarness(t)
	testassert.NoErr(t, os.WriteFile(args[10], []byte(`{"PMQA":"required","Security":"required"}`), 0600))
	args[14] = "PMQA+Security"
	reviewerChild(t, h, "(sleep 0.7) >/dev/null 2>&1 &")
	t.Setenv("FAKE_CODEX_REPORT", emptyStructuredReview)
	code, _, stderr := captureRun(t, args)
	testassert.False(t, code == 0 || !strings.Contains(stderr, "reviews/stable-pmqa/"+board.ReviewProcessEvidence), "%d %s", code, stderr)
	for _, id := range []string{"stable-pmqa", "stable-security"} {
		run, err := board.ReadReviewRun(root, id)
		testassert.NoErr(t, err)
		testassert.False(t, run.ExecutionStatus != "failed" || run.FailureReason != combinedMarkersInvalid, "%s: %+v", id, run)
		evidence, err := board.ReadReviewOriginal(root, id, board.ReviewProcessEvidence)
		testassert.False(t, err != nil || len(evidence) == 0, "%s evidence %q: %v", id, evidence, err)
	}
}

func TestCombinedReviewSecurityInheritsThePMQAPinSource(t *testing.T) {
	_, root, args, _ := combinedHarness(t)
	// Only PMQA pins its model; the Security run records the value it ran with as forced.
	pinCard(t, root, args[2], "- REVIEW_PMQA_AGENT: codex\n- REVIEW_PMQA_MODEL: pmqa-model\n")
	report, _, _ := combinedReport(t, board.ReviewFindings{}, board.ReviewFindings{})
	t.Setenv("FAKE_CODEX_REPORT", report)
	code, _, stderr := captureRun(t, args)
	testassert.False(t, code != 0, "%d %s", code, stderr)
	text := readFile(t, filepath.Join(root, "working", args[2], "spec.md"))
	for _, field := range []string{"REVIEW_PMQA_RESOLVED", "REVIEW_SECURITY_RESOLVED"} {
		line := resolvedLine(text, field)
		testassert.True(t, strings.Contains(line, "model=pmqa-model(forced)"), "%s %q:\n%s", field, line, text)
	}
}

func resolvedLine(text, field string) string {
	for _, line := range strings.Split(text, "\n") {
		if strings.HasPrefix(line, "- "+field+":") {
			return line
		}
	}
	return ""
}

func TestCombinedReviewAdvancesTheBatchOnce(t *testing.T) {
	h, root, args, launches := combinedHarness(t)
	id := args[2]
	// A first attempt fails on its markers; both failed runs settle the batch at the head.
	t.Setenv("FAKE_CODEX_REPORT", emptyStructuredReview)
	code, _, stderr := captureRun(t, args)
	testassert.False(t, code == 0, "first attempt %d %s", code, stderr)
	next := commitFile(t, h.repo, "fix.txt", "fix", "fix")
	advance := dispositionJSON(t, h, "advance", board.ReviewAdvance{PreviousTarget: h.head, Target: next, Reason: "retarget", Deliveries: map[string]string{next: id}})
	report, _, _ := combinedReport(t, board.ReviewFindings{}, board.ReviewFindings{})
	t.Setenv("FAKE_CODEX_REPORT", report)
	retry := []string{"codex", "--task", id, "--batch-id", "batch", "--run-id", "retry", "--advance-file", advance, h.repo, h.base, next, "PMQA+Security", "原始目标"}
	if code, _, stderr := captureRun(t, retry); code != 0 {
		t.Fatalf("advance %d %s", code, stderr)
	}
	for _, runID := range []string{"retry-pmqa", "retry-security"} {
		run, err := board.ReadReviewRun(root, runID)
		testassert.False(t, err != nil || run.ExecutionStatus != "ok" || run.Commit != next, "%s: %+v %v", runID, run, err)
		testassert.NoErr(t, board.ReviewPublicationComplete(root, runID))
	}
	batch, err := board.ReadReviewBatch(root, "batch")
	testassert.False(t, err != nil || batch.TargetCommit != next, "batch=%+v err=%v", batch, err)
	// A retry replays both runs: no reviewer, and the advance is not applied twice.
	before := launchCount(t, launches)
	if code, _, stderr := captureRun(t, retry); code != 0 || launchCount(t, launches) != before {
		t.Fatalf("replay %d %s", code, stderr)
	}
}

func TestCombinedReviewRefusesAnIncrementalRound(t *testing.T) {
	h, _, args, launches := combinedHarness(t)
	report, _, _ := combinedReport(t, board.ReviewFindings{}, board.ReviewFindings{})
	t.Setenv("FAKE_CODEX_REPORT", report)
	if code, _, stderr := captureRun(t, args); code != 0 {
		t.Fatalf("first %d %s", code, stderr)
	}
	next := commitFile(t, h.repo, "fix.txt", "fix", "fix")
	incremental := []string{"codex", "--task", args[2], "--batch-id", "batch", "--run-id", "fixed", "--previous-run-id", "stable", h.repo, h.base, next, "PMQA+Security", "原始目标", "fix context"}
	unbound := []string{"codex", h.repo, h.base, next, "PMQA+Security", "goal", "fix context", h.head}
	for _, call := range [][]string{incremental, unbound} {
		code, _, stderr := captureRun(t, call)
		testassert.False(t, code != 2 || launchCount(t, launches) != 1 || !strings.Contains(stderr, "first round only"), "%v: %d %s", call, code, stderr)
	}
}

func TestUnboundCombinedReviewPrintsTheWholeReport(t *testing.T) {
	h := newCodexHarness(t)
	report := combinedRoleMarker("PMQA") + "\nfirst\n" + combinedRoleMarker("Security") + "\nsecond"
	t.Setenv("FAKE_CODEX_REPORT", report)
	code, out, stderr := h.review("codex", "PMQA+Security", "goal")
	testassert.False(t, code != 0 || strings.TrimSpace(out) != report, "%d %q %s", code, out, stderr)
	testassert.Contains(t, readFile(t, h.stdinLog), "## Role: Security", "prompt")
}

func TestSplitCombinedReport(t *testing.T) {
	pmqa, security := combinedRoleMarker("PMQA"), combinedRoleMarker("Security")
	for _, tc := range []struct {
		name   string
		report string
		parts  [2]string
		ok     bool
	}{
		{"split", "intro\n" + pmqa + "\na\n" + security + "\r\nb", [2]string{pmqa + "\na\n", security + "\r\nb"}, true},
		{"indented markers", "  " + pmqa + "\na\n" + security + "  \nb\n", [2]string{"  " + pmqa + "\na\n", security + "  \nb\n"}, true},
		{"security missing", pmqa + "\na\n", [2]string{}, false},
		{"pmqa repeated", pmqa + "\n" + pmqa + "\n" + security + "\n", [2]string{}, false},
		{"reversed", security + "\n" + pmqa + "\n", [2]string{}, false},
		{"marker inside a line", pmqa + "\nsee " + security + "\n", [2]string{}, false},
	} {
		parts, ok := splitCombinedReport([]byte(tc.report))
		testassert.False(t, ok != tc.ok || string(parts[0]) != tc.parts[0] || string(parts[1]) != tc.parts[1], "%s: %q %v", tc.name, parts, ok)
	}
}

// advanceGateStore is a store whose planned batch already ends with an advance, so
// advanceCombinedBatch decides only on the member set.
type advanceGateStore struct {
	reviewStore
	batch     board.ReviewBatch
	remaining []string
}

func (s advanceGateStore) Batch(string) (board.ReviewBatch, error)     { return s.batch, nil }
func (s advanceGateStore) Remaining([]string) ([]string, error)        { return s.remaining, nil }
func (s advanceGateStore) AdvanceBatch(board.ReviewBatchAdvance) error { return nil }

func TestCombinedAdvanceGateDropsExcludedMembers(t *testing.T) {
	head, next := strings.Repeat("a", 40), strings.Repeat("b", 40)
	advance := board.ReviewAdvance{PreviousTarget: head, Target: next, Reason: "retarget", Deliveries: map[string]string{next: "one"}}
	file := filepath.Join(t.TempDir(), "advance.json")
	testassert.NoErr(t, os.WriteFile(file, []byte(`{"previous_target":"`+head+`","target":"`+next+`","reason":"retarget","deliveries":{"`+next+`":"one"},"foreign_commits":{}}`), 0600))
	batch := board.ReviewBatch{PlanID: "plan", BatchID: "batch", TaskIDs: []string{"one", "two", "left"}, TargetCommit: next, Advances: []board.ReviewAdvance{advance}}
	options := archiveOptions{tasks: []string{"two", "one"}, batchID: "batch", advanceFile: file}
	for _, tc := range []struct {
		remaining []string
		want      bool
	}{
		// "left" has an audited exclusion: the two remaining members are the whole member set.
		{[]string{"one", "two"}, true},
		// Without the exclusion the invocation leaves out a member; the prepare decides.
		{[]string{"one", "two", "left"}, false},
	} {
		got, err := advanceCombinedBatch(reviewContext{}, advanceGateStore{batch: batch, remaining: tc.remaining}, options, false, board.ReviewRun{})
		testassert.False(t, err != nil || got != tc.want, "remaining %v: advanced=%v err=%v", tc.remaining, got, err)
	}
}

const fakeCursor = `#!/bin/sh
printf '%s\n' "$@" > "$FAKE_CURSOR_ARGV"
printf '%s\n' "$CURSOR_CONFIG_DIR" > "$FAKE_CURSOR_CONFIG_DIR"
printf '%s\n' "$CURSOR_DATA_DIR" > "$FAKE_CURSOR_DATA_DIR"
instruction=$(cat)
prompt=${instruction#*task file at }
prompt=${prompt%%; read the complete file first*}
contract=$(sed -n 's/^Before reviewing, read the complete review contract at \(.*\) and follow it exactly\.$/\1/p' "$prompt")
{
    cat "$prompt"
    if [ -n "$contract" ]; then
        cat "$contract"
    fi
} > "$FAKE_CURSOR_PROMPT"
pwd -P > "$FAKE_CURSOR_CWD"
if [ -n "${FAKE_CURSOR_TAMPER:-}" ]; then
    printf '%s\n' 'tampered' > "$FAKE_CURSOR_TAMPER"
fi
if [ -n "${FAKE_CURSOR_OWN_CHILD:-}" ]; then
    sleep 30 &
    sleep 1
fi
if [ -n "${FAKE_CURSOR_DETACHED_CHILD:-}" ]; then
    ( sleep 30 & ) &
    sleep 1
fi
if [ -n "${FAKE_CURSOR_FAIL:-}" ]; then
    printf '%s\n' 'fake cursor failure' >&2
    exit 3
fi
if [ -n "${FAKE_CURSOR_BAD_OUTPUT:-}" ]; then
    printf '%s\n' '{}'
else
    printf '{"type":"result","subtype":"success","is_error":false,"result":"%s"}\n' \
        "${FAKE_CURSOR_REPORT:-REPORT BODY}"
fi
exit 0
`

func newCursorHarness(t *testing.T) *reviewHarness {
	t.Helper()
	root := t.TempDir()
	h := &reviewHarness{t: t, root: root, repo: filepath.Join(root, "repo"), tmp: filepath.Join(root, "tmp"), home: filepath.Join(root, "cursor")}
	for _, p := range []string{h.repo, h.tmp, h.home} {
		testassert.NoErr(t, os.Mkdir(p, 0o755))
	}
	h.fake = filepath.Join(root, "fake-cursor")
	h.argvLog = filepath.Join(root, "argv.log")
	h.promptLog = filepath.Join(root, "prompt.log")
	h.cwdLog = filepath.Join(root, "cwd.log")
	h.configDirLog = filepath.Join(root, "config-dir.log")
	h.dataDirLog = filepath.Join(root, "data-dir.log")
	writeFake(t, h.fake, fakeCursor)
	gitRepo(t, h.repo, "init", "-q", "-b", "main")
	h.base = commitFile(t, h.repo, "a.txt", "base\n", "基线")
	h.head = commitFile(t, h.repo, "b.txt", "head\n", "改动")
	real, _ := filepath.EvalSymlinks(h.repo)
	h.repoReal = real
	t.Setenv("GIT_CEILING_DIRECTORIES", root)
	t.Setenv("TMPDIR", h.tmp)
	setupLang(t, filepath.Join(root, "kander-config.json"))
	t.Setenv("CURSOR_CONFIG_DIR", h.home)
	t.Setenv("CURSOR_REVIEW_BIN", h.fake)
	t.Setenv("CURSOR_REVIEW_CHECK_INTERVAL_SECONDS", "1")
	t.Setenv("CURSOR_REVIEW_MAX_RUNTIME_SECONDS", "30")
	t.Setenv("FAKE_CURSOR_ARGV", h.argvLog)
	t.Setenv("FAKE_CURSOR_PROMPT", h.promptLog)
	t.Setenv("FAKE_CURSOR_CWD", h.cwdLog)
	t.Setenv("FAKE_CURSOR_CONFIG_DIR", h.configDirLog)
	t.Setenv("FAKE_CURSOR_DATA_DIR", h.dataDirLog)
	return h
}

func TestCursorOwnChildrenAllowedDetachedRejected(t *testing.T) {
	h := newCursorHarness(t)
	t.Setenv("FAKE_CURSOR_OWN_CHILD", "1")
	code, out, err := h.review("cursor", "PMQA", "确认改动正确")
	testassert.Eq(t, code, 0, "own child code=%d err=%s", code, err)
	testassert.False(t, !strings.Contains(out, "REPORT BODY") || strings.Contains(err, "background child processes"), "out=%q err=%q", out, err)
	t.Setenv("FAKE_CURSOR_OWN_CHILD", "")
	t.Setenv("FAKE_CURSOR_DETACHED_CHILD", "1")
	code, out, err = h.review("cursor", "PMQA", "确认改动正确")
	testassert.False(t, code != 2 || !strings.Contains(err, "background child processes"), "detached code=%d err=%q", code, err)
	testassert.NotContains(t, out, "REPORT BODY", "report must be rejected")
}

func TestCursorIsolationFlags(t *testing.T) {
	h := newCursorHarness(t)
	code, _, err := h.review("cursor", "PMQA", "确认改动正确")
	testassert.Eq(t, code, 0, "code=%d err=%s", code, err)
	argv := strings.Split(strings.TrimRight(readFile(t, h.argvLog), "\n"), "\n")
	assertArg(t, argv, "--output-format", "json")
	testassert.False(t, !slices.Contains(argv, "--print") || !slices.Contains(argv, "--trust") || !slices.Contains(argv, "--yolo"), "argv=%v", argv)
	assertArg(t, argv, "--add-dir", h.repoReal)
	assertArg(t, argv, "--model", "grok-4.7-xhigh")
	for _, banned := range []string{"--sandbox", "--mode", "--effort", "--force"} {
		testassert.False(t, contains(argv, banned), "unexpected %s", banned)
	}
	runtimeConfig := strings.TrimSpace(readFile(t, h.configDirLog))
	runtimeData := strings.TrimSpace(readFile(t, h.dataDirLog))
	testassert.False(t, runtimeConfig != runtimeData || !strings.HasPrefix(runtimeConfig, h.tmp), "config=%s data=%s tmp=%s", runtimeConfig, runtimeData, h.tmp)
	testassert.NotEq(t, runtimeConfig, h.home, "must isolate from user cursor home")
}

func TestCursorMissingHomeAndSpecSnapshot(t *testing.T) {
	h := newCursorHarness(t)
	missing := filepath.Join(h.root, "absent-cursor-home")
	t.Setenv("CURSOR_CONFIG_DIR", missing)
	code, _, err := h.review("cursor", "PMQA", "确认改动正确")
	testassert.Eq(t, code, 0, "code=%d err=%s", code, err)
	testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Stat(missing))), "must not create missing home")
	spec := filepath.Join(h.root, "spec.md")
	testkit.WriteFile(t, spec, "# 任务契约\n")
	code, _, err = h.review("cursor", "PMQA", spec)
	testassert.Eq(t, code, 0, "code=%d err=%s", code, err)
	prompt := readFile(t, h.promptLog)
	testassert.False(t, strings.Contains(prompt, spec) || !strings.Contains(prompt, "task-spec.md"), "prompt=%s", prompt)
}

func TestCursorIncompleteOutput(t *testing.T) {
	h := newCursorHarness(t)
	t.Setenv("FAKE_CURSOR_BAD_OUTPUT", "1")
	code, out, err := h.review("cursor", "PMQA", "确认改动正确")
	testassert.False(t, code != 1 || !strings.Contains(err, "did not complete with review text"), "code=%d err=%q", code, err)
	testassert.Contains(t, out, "{}", "out")
}

const fakeCustomReviewer = `#!/bin/sh
printf '%s\n' "$@" > "$FAKE_CUSTOM_ARGV"
if [ -n "${FAKE_CUSTOM_STDIN_LOG:-}" ]; then
    if [ -t 0 ]; then
        printf 'tty\n' > "$FAKE_CUSTOM_STDIN_LOG"
    else
        cat > "$FAKE_CUSTOM_STDIN_LOG"
    fi
fi
pwd -P > "$FAKE_CUSTOM_CWD"
if [ -n "${FAKE_CUSTOM_PROMPT_COPY:-}" ] && [ -n "$1" ]; then
    :
fi
i=0
prompt=""
instruction=""
while [ "$#" -gt 0 ]; do
    case "$1" in
        --file) prompt="$2"; shift ;;
        --out) out="$2"; shift ;;
    esac
    instruction="$1"
    shift
done
if [ -n "$prompt" ] && [ -n "${FAKE_CUSTOM_PROMPT_COPY:-}" ]; then
	contract=$(sed -n 's/^Before reviewing, read the complete review contract at \(.*\) and follow it exactly\.$/\1/p' "$prompt")
	{
		cat "$prompt"
		if [ -n "$contract" ]; then
			cat "$contract"
		fi
	} > "$FAKE_CUSTOM_PROMPT_COPY"
	ls -l "$prompt" | awk '{print $1}' > "$FAKE_CUSTOM_PROMPT_MODE"
fi
case "${FAKE_CUSTOM_MODE:-file}" in
    file)
        printf '%s\n' "${FAKE_CUSTOM_REPORT:-FILE REPORT}" > "${out:-$FAKE_CUSTOM_OUT}"
        ;;
    stdout-json)
        printf '{"result":"%s"}\n' "${FAKE_CUSTOM_REPORT:-JSON REPORT}"
        ;;
    stdout-regex)
        printf 'BEGIN %s END\n' "${FAKE_CUSTOM_REPORT:-REGEX REPORT}"
        ;;
    stdout-ndjson)
        printf '%s\n' \
            '{"role":"tool","content":"tool noise"}' \
            '{"role":"meta","content":"session.resume_hint"}' \
            '{"role":"assistant","content":"line one"}' \
            '{"role":"assistant","content":"line two"}'
        ;;
esac
exit 0
`

func writeCustomReviewerConfigUnchecked(t *testing.T, h *reviewHarness, def map[string]any) {
	t.Helper()
	installGlobalAgentDefs(t, map[string]map[string]any{"helper": def})
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	cfg.Launcher = "foreground"
	data := testkit.MarshalJSON(t, cfg)
	testassert.NoErr(t, os.WriteFile(os.Getenv(config.EnvConfig), data, 0o600))
}

func writeCustomReviewerConfig(t *testing.T, h *reviewHarness, def map[string]any) {
	t.Helper()
	writeCustomReviewerConfigUnchecked(t, h, def)
	testassert.NoErr(t, testassert.ErrOf(config.Load(false)))
}

func newCustomHarness(t *testing.T) *reviewHarness {
	t.Helper()
	root := t.TempDir()
	h := &reviewHarness{t: t, root: root, repo: filepath.Join(root, "repo"), tmp: filepath.Join(root, "tmp"), home: filepath.Join(root, "home")}
	for _, p := range []string{h.repo, h.tmp, h.home} {
		testassert.NoErr(t, os.Mkdir(p, 0o755))
	}
	h.fake = filepath.Join(root, "fake-helper")
	h.argvLog = filepath.Join(root, "argv.log")
	h.cwdLog = filepath.Join(root, "cwd.log")
	h.promptLog = filepath.Join(root, "prompt.copy")
	writeFake(t, h.fake, fakeCustomReviewer)
	gitRepo(t, h.repo, "init", "-q", "-b", "main")
	h.base = commitFile(t, h.repo, "a.txt", "base\n", "基线")
	h.head = commitFile(t, h.repo, "b.txt", "head\n", "改动")
	real, _ := filepath.EvalSymlinks(h.repo)
	h.repoReal = real
	t.Setenv("GIT_CEILING_DIRECTORIES", root)
	t.Setenv("TMPDIR", h.tmp)
	t.Setenv("TMP", h.tmp)
	t.Setenv("TEMP", h.tmp)
	t.Setenv("HOME", h.home)
	setupLang(t, filepath.Join(root, "kander-config.json"))
	t.Setenv("FAKE_CUSTOM_ARGV", h.argvLog)
	t.Setenv("FAKE_CUSTOM_CWD", h.cwdLog)
	t.Setenv("HELPER_REVIEW_CHECK_INTERVAL_SECONDS", "1")
	t.Setenv("HELPER_REVIEW_MAX_RUNTIME_SECONDS", "30")
	return h
}

func TestCustomReviewerReservedContractPathRejectedBeforeLaunch(t *testing.T) {
	validOutput := map[string]any{"source": "file", "parse": "raw"}
	for _, test := range []struct {
		name   string
		args   []string
		review map[string]any
	}{
		{"output", []string{"--out", "{output}"}, map[string]any{"cwd": "runtime", "output_name": "REVIEW-CONTRACT.MD", "output": validOutput}},
		{"prompt-child", []string{"--file", "{prompt_file:guide}", "--out", "{output}"}, map[string]any{
			"cwd": "runtime", "output_name": "result.txt", "output": validOutput,
			"prompt_files": []any{map[string]any{"name": "guide", "path": "Review-Contract.md/guide.txt", "template": "{prompt}"}},
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			h := newCustomHarness(t)
			writeCustomReviewerConfigUnchecked(t, h, map[string]any{
				"path":    h.fake,
				"args":    map[string]any{"start": []string{}, "resume": []string{}, "review": test.args},
				"session": map[string]any{"mode": "none"},
				"review":  test.review,
			})
			foundReport := false
			for _, rep := range config.AgentDefinitionReports() {
				if rep.Name == "helper" && rep.Err != nil && strings.Contains(rep.Err.Error(), config.ReviewContractFilename) {
					foundReport = true
				}
			}
			if !foundReport {
				t.Fatalf("expected registry load error mentioning %q, got %+v", config.ReviewContractFilename, config.AgentDefinitionReports())
			}
			code, _, stderr := h.review("helper", "PMQA", "confirm change")
			testassert.NotEq(t, code, 0, "expected non-zero exit for invalid reviewer, got code=0 stderr=%q", stderr)
			testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Stat(h.argvLog))), "reviewer launched")
		})
	}
}

func TestCustomReviewerOutputSources(t *testing.T) {
	h := newCustomHarness(t)
	t.Setenv("FAKE_CUSTOM_OUT", filepath.Join(h.root, "forced-out.txt"))
	cases := []struct {
		name   string
		mode   string
		output map[string]any
		want   string
	}{
		{"file-raw", "file", map[string]any{"source": "file", "parse": "raw"}, "FILE REPORT"},
		{"stdout-json", "stdout-json", map[string]any{"source": "stdout", "parse": "json_field:result"}, "JSON REPORT"},
		{"stdout-regex", "stdout-regex", map[string]any{"source": "stdout", "parse": "regex:BEGIN (.*) END"}, "REGEX REPORT"},
		{"stdout-ndjson", "stdout-ndjson", map[string]any{
			"source": "stdout", "format": "ndjson",
			"select": []any{map[string]any{"json_field": "role", "equals": "assistant"}},
			"parse":  "json_field:content", "join": "\n",
		}, "line one\nline two"},
	}
	for _, item := range cases {
		t.Run(item.name, func(t *testing.T) {
			t.Setenv("FAKE_CUSTOM_MODE", item.mode)
			writeCustomReviewerConfig(t, h, map[string]any{
				"path":    h.fake,
				"args":    map[string]any{"start": []string{}, "resume": []string{}, "review": []string{"--out", "{output}"}},
				"session": map[string]any{"mode": "none"},
				"review": map[string]any{
					"cwd": "runtime", "output_name": "result.txt", "inspection": "INSPECT-TOKEN",
					"home_policy": "optional", "output": item.output,
				},
			})
			code, out, err := h.review("helper", "PMQA", "确认改动正确")
			testassert.Eq(t, code, 0, "code=%d err=%s out=%s", code, err, out)
			testassert.Contains(t, out, item.want, "out")
		})
	}
}

func TestCustomReviewerInspectionInPrompt(t *testing.T) {
	h := newCustomHarness(t)
	t.Setenv("FAKE_CUSTOM_MODE", "file")
	t.Setenv("FAKE_CUSTOM_PROMPT_COPY", h.promptLog)
	writeCustomReviewerConfig(t, h, map[string]any{
		"path":    h.fake,
		"args":    map[string]any{"start": []string{}, "resume": []string{}, "review": []string{"--file", "{prompt_file}", "--out", "{output}"}},
		"session": map[string]any{"mode": "none"},
		"review": map[string]any{
			"cwd": "runtime", "output_name": "result.txt", "inspection": "INSPECT-TOKEN",
			"home_policy": "optional", "output": map[string]any{"source": "file", "parse": "raw"},
		},
	})
	code, _, err := h.review("helper", "PMQA", "确认改动正确")
	testassert.Eq(t, code, 0, "code=%d err=%s", code, err)
	testassert.True(t, strings.Contains(readFile(t, h.promptLog), "INSPECT-TOKEN"), "prompt=%s", readFile(t, h.promptLog))
}

func TestCustomReviewerStdinNonePromptFiles(t *testing.T) {
	h := newCustomHarness(t)
	t.Setenv("FAKE_CUSTOM_MODE", "file")
	t.Setenv("FAKE_CUSTOM_STDIN_LOG", filepath.Join(h.root, "stdin.log"))
	t.Setenv("FAKE_CUSTOM_PROMPT_COPY", h.promptLog)
	t.Setenv("FAKE_CUSTOM_PROMPT_MODE", filepath.Join(h.root, "prompt.mode"))
	template := "INSPECT={inspection}\nPROMPT={prompt}\n"
	writeCustomReviewerConfig(t, h, map[string]any{
		"path": h.fake,
		"args": map[string]any{
			"start": []string{}, "resume": []string{},
			"review": []string{"--file", "{prompt_file:guide}", "{instruction}", "--out", "{output}"},
		},
		"session": map[string]any{"mode": "none"},
		"review": map[string]any{
			"cwd": "runtime", "output_name": "result.txt", "inspection": "NO-WRITE",
			"home_policy": "optional", "stdin": "none",
			"output":       map[string]any{"source": "file", "parse": "raw"},
			"prompt_files": []any{map[string]any{"name": "guide", "path": "guide.md", "template": template}},
		},
	})
	code, out, err := h.review("helper", "PMQA", "确认改动正确")
	testassert.Eq(t, code, 0, "code=%d err=%s out=%s", code, err, out)
	rendered := readFile(t, h.promptLog)
	testassert.True(t, strings.HasPrefix(rendered, "INSPECT=NO-WRITE\nPROMPT="), "rendered=%q", rendered)
	testassert.Contains(t, rendered, "You are the PMQA review agent", "prompt missing body")
	mode := strings.TrimSpace(readFile(t, filepath.Join(h.root, "prompt.mode")))
	testassert.False(t, mode != "-rw-------" && !strings.Contains(mode, "rw-------"), "mode=%q", mode)
	stdin := readFile(t, filepath.Join(h.root, "stdin.log"))
	testassert.NotContains(t, stdin, "Perform the QA review", "stdin should be empty,")
	argv := strings.Split(strings.TrimRight(readFile(t, h.argvLog), "\n"), "\n")
	testassert.True(t, contains(argv, "--file"), "argv=%v", argv)
}

func TestCustomAndBuiltinHomePolicy(t *testing.T) {
	h := newCustomHarness(t)
	t.Setenv("FAKE_CUSTOM_MODE", "file")
	missing := filepath.Join(h.root, "absent-home")
	t.Setenv("HELPER_HOME", missing)
	writeCustomReviewerConfig(t, h, map[string]any{
		"path":    h.fake,
		"args":    map[string]any{"start": []string{}, "resume": []string{}, "review": []string{"--out", "{output}"}},
		"session": map[string]any{"mode": "none"},
		"review": map[string]any{
			"cwd": "runtime", "output_name": "result.txt", "home_env": "HELPER_HOME",
			"home_policy": "optional", "output": map[string]any{"source": "file", "parse": "raw"},
		},
	})
	code, _, err := h.review("helper", "PMQA", "确认改动正确")
	testassert.Eq(t, code, 0, "optional code=%d err=%s", code, err)
	writeCustomReviewerConfig(t, h, map[string]any{
		"path":    h.fake,
		"args":    map[string]any{"start": []string{}, "resume": []string{}, "review": []string{"--out", "{output}"}},
		"session": map[string]any{"mode": "none"},
		"review": map[string]any{
			"cwd": "runtime", "output_name": "result.txt", "home_env": "HELPER_HOME",
			"home_policy": "required", "output": map[string]any{"source": "file", "parse": "raw"},
		},
	})
	code, _, err = h.review("helper", "PMQA", "确认改动正确")
	testassert.False(t, code != 2 || !strings.Contains(err, "not readable and writable"), "required code=%d err=%q", code, err)
}

func TestCodexNonZeroExitRejectsReportText(t *testing.T) {
	h := newCodexHarness(t)
	writeFake(t, h.fake, `#!/bin/sh
out=""
while [ "$#" -gt 0 ]; do
    if [ "$1" = "--output-last-message" ]; then
        out="$2"
    fi
    shift
done
if [ -n "$out" ]; then
    printf '%s\n' "REPORT BODY" > "$out"
fi
printf '%s\n' 'fake codex failure' >&2
exit 3
`)
	code, out, err := h.defaultReview()
	testassert.False(t, code != 3 || !strings.Contains(err, "fake codex failure"), "code=%d err=%q", code, err)
	testassert.Contains(t, out, "REPORT BODY", "out")
}

func TestBuiltinReviewStdinAndPromptBytes(t *testing.T) {
	for _, agent := range []string{"codex", "claude", "cursor"} {
		t.Run(agent, func(t *testing.T) {
			var h *reviewHarness
			var promptPath string
			switch agent {
			case "codex":
				h = newCodexHarness(t)
				promptPath = h.stdinLog
			case "claude":
				h = newClaudeHarness(t)
				promptPath = h.promptLog
			case "cursor":
				h = newCursorHarness(t)
				promptPath = h.promptLog
			}
			code, _, err := h.review(agent, "PMQA", "确认改动正确")
			testassert.Eq(t, code, 0, "code=%d err=%s", code, err)
			prompt := readFile(t, promptPath)
			testassert.Contains(t, prompt, "You are the PMQA review agent", "prompt missing body")
			wantInspection := map[string]string{
				"codex":  "Use only read-only filesystem and shell operations needed to inspect code.",
				"claude": "Use only read-only inspection: read, search, and shell commands that do not write.",
				"cursor": "Prefer read-only inspection.",
			}[agent]
			testassert.Contains(t, prompt, wantInspection, "prompt missing inspection")
		})
	}
}

func TestBuiltinHomePolicyClaudeVsCursor(t *testing.T) {
	claude := newClaudeHarness(t)
	missing := filepath.Join(claude.root, "absent-claude")
	t.Setenv("CLAUDE_CONFIG_DIR", missing)
	code, _, err := claude.review("claude", "PMQA", "确认改动正确")
	testassert.False(t, code != 2 || !strings.Contains(err, "not readable and writable"), "claude missing home code=%d err=%q", code, err)
	cursor := newCursorHarness(t)
	absent := filepath.Join(cursor.root, "absent-cursor-home")
	t.Setenv("CURSOR_CONFIG_DIR", absent)
	code, _, err = cursor.review("cursor", "PMQA", "确认改动正确")
	testassert.Eq(t, code, 0, "cursor optional home code=%d err=%s", code, err)
}
