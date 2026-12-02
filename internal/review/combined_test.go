//go:build unix

package review

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/config"
)

// combinedHarness is the archive harness for a combined review: both roles required, the role
// argument PMQA+Security, and a reviewer that counts its launches in the returned file.
func combinedHarness(t *testing.T) (*reviewHarness, string, []string, string) {
	t.Helper()
	h, root, args := archiveHarness(t)
	if err := os.WriteFile(args[10], []byte(`{"PMQA":"required","Security":"required"}`), 0600); err != nil {
		t.Fatal(err)
	}
	args[14] = "pmqa+security"
	launches := filepath.Join(h.root, "launches")
	original := h.fake + "-original"
	if err := os.Rename(h.fake, original); err != nil {
		t.Fatal(err)
	}
	writeFake(t, h.fake, "#!/bin/sh\necho launch >> '"+launches+"'\nexec '"+original+"' \"$@\"\n")
	return h, root, args, launches
}

func launchCount(t *testing.T, path string) int {
	t.Helper()
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return 0
	}
	if err != nil {
		t.Fatal(err)
	}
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
	data, err := json.Marshal(findings)
	if err != nil {
		t.Fatal(err)
	}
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
	if code != 0 {
		t.Fatalf("%d %s %s", code, out, stderr)
	}
	if n := launchCount(t, launches); n != 1 {
		t.Fatalf("reviewer launched %d times", n)
	}
	var result reviewResult
	if err := json.Unmarshal([]byte(out), &result); err != nil {
		t.Fatal(err)
	}
	want := []reviewRunState{{Role: "PMQA", RunID: "stable-pmqa", ExecutionStatus: "ok"}, {Role: "Security", RunID: "stable-security", ExecutionStatus: "ok"}}
	if !slices.Equal(result.Runs, want) || result.RunID != "" || result.ExecutionStatus != "" || result.BatchID != "batch" || result.Report != report+"\n" {
		t.Fatalf("result=%+v", result)
	}
	runs := map[string]board.ReviewRun{}
	for _, id := range []string{"stable-pmqa", "stable-security"} {
		run, err := board.ReadReviewRun(root, id)
		if err != nil {
			t.Fatal(err)
		}
		if err := board.ReviewPublicationComplete(root, id); err != nil {
			t.Fatal(err)
		}
		runs[id] = run
	}
	first, second := runs["stable-pmqa"], runs["stable-security"]
	if first.Role != "PMQA" || second.Role != "Security" || first.Reviewer != second.Reviewer || first.Base != second.Base || first.Commit != second.Commit || first.BatchID != second.BatchID || !slices.Equal(first.TaskIDs, second.TaskIDs) {
		t.Fatalf("pmqa=%+v security=%+v", first, second)
	}
	for id, part := range map[string]string{"stable-pmqa": pmqaPart, "stable-security": securityPart} {
		data, err := board.ReadReviewOriginal(root, id, "report.md")
		if err != nil || string(data) != part+"\n" && string(data) != part {
			t.Fatalf("%s report=%q err=%v", id, data, err)
		}
		findings, err := board.ParseReviewFindings(data)
		if err != nil {
			t.Fatalf("%s: %v", id, err)
		}
		for _, item := range append(findings.Findings, findings.NonBlocking...) {
			if !strings.HasPrefix(item.ID, runs[id].Role+"-") {
				t.Fatalf("%s holds %s", id, item.ID)
			}
		}
		raw, err := board.ReadReviewOriginal(root, id, "output.raw")
		if err != nil || !strings.Contains(string(raw), report) {
			t.Fatalf("%s raw=%q err=%v", id, raw, err)
		}
	}
	contract, err := board.ReadReviewOriginal(root, "stable-security", "review-contract.md")
	if err != nil || !strings.Contains(string(contract), "## Role: PMQA") || !strings.Contains(string(contract), "## Role: Security") || !strings.Contains(string(contract), combinedRoleMarker("Security")) {
		t.Fatalf("contract=%s err=%v", contract, err)
	}
	prompt := readFile(t, h.stdinLog)
	if !strings.Contains(prompt, "You are the PMQA+Security review agent.") {
		t.Fatalf("prompt=%s", prompt)
	}

	// The same invocation again replays both runs without a reviewer.
	code, out, stderr = captureRun(t, args)
	if code != 0 || launchCount(t, launches) != 1 || !strings.Contains(out, pmqaPart) || !strings.Contains(out, securityPart) {
		t.Fatalf("replay %d %q %s", code, out, stderr)
	}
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
			if code == 0 || launchCount(t, launches) != 1 {
				t.Fatalf("%d %s", code, stderr)
			}
			var reasons []string
			for _, id := range []string{"stable-pmqa", "stable-security"} {
				run, err := board.ReadReviewRun(root, id)
				if err != nil {
					t.Fatal(err)
				}
				if run.ExecutionStatus != "failed" || run.Phase != "finalized" {
					t.Fatalf("%s: %+v", id, run)
				}
				if _, err := board.ReadReviewOriginal(root, id, "report.md"); err == nil {
					t.Fatalf("%s kept a report", id)
				}
				reasons = append(reasons, run.FailureReason)
			}
			if reasons[0] != reasons[1] {
				t.Fatalf("reasons differ: %q", reasons)
			}
			if name != "reviewer failed" {
				if reasons[0] != "combined report role markers invalid" {
					t.Fatalf("reason=%q", reasons[0])
				}
				for _, id := range []string{"stable-pmqa", "stable-security"} {
					raw, err := board.ReadReviewOriginal(root, id, "output.raw")
					if err != nil || len(raw) == 0 {
						t.Fatalf("%s raw=%q err=%v", id, raw, err)
					}
				}
			}
		})
	}
}

func TestCombinedReviewRefusesBeforeTheReviewerStarts(t *testing.T) {
	refusals := map[string]string{
		"security not required": "needs PMQA and Security required in batch batch, but Security is not",
		"reviewers differ":      "PMQA selects codex and Security selects claude",
		"security pin differs":  "REVIEW_SECURITY_MODEL pins other-model but a combined review runs with the PMQA value",
		"orphan run":            "combined review run stable-pmqa exists but stable-security does not",
		"base ID too long":      "is too long for a combined review",
	}
	for name, setup := range map[string]func(t *testing.T, h *reviewHarness, root string, args []string) []string{
		"security not required": func(t *testing.T, h *reviewHarness, _ string, args []string) []string {
			if err := os.WriteFile(args[10], []byte(`{"PMQA":"required","Security":"N/A: project"}`), 0600); err != nil {
				t.Fatal(err)
			}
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
			if code, _, stderr := captureRun(t, single); code != 0 {
				t.Fatalf("single run %d %s", code, stderr)
			}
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
			if code != 2 || launchCount(t, launches) != before || !strings.Contains(stderr, refusals[name]) {
				t.Fatalf("%d %s", code, stderr)
			}
			if name != "orphan run" {
				if _, found, err := board.LookupReviewRun(root, "stable-pmqa"); err != nil || found {
					t.Fatalf("run created: %v %v", found, err)
				}
			}
		})
	}
}

func pinCard(t *testing.T, root, id, pins string) {
	t.Helper()
	spec := filepath.Join(root, "working", id, "spec.md")
	text := strings.Replace(readFile(t, spec), "- TASK_BRANCH: task\n", "- TASK_BRANCH: task\n"+pins, 1)
	if err := os.WriteFile(spec, []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestCombinedReviewUsesThePMQAModel(t *testing.T) {
	h, root, args, _ := combinedHarness(t)
	pinCard(t, root, args[2], "- REVIEW_PMQA_AGENT: codex\n- REVIEW_PMQA_MODEL: pmqa-model\n")
	report, _, _ := combinedReport(t, board.ReviewFindings{}, board.ReviewFindings{})
	t.Setenv("FAKE_CODEX_REPORT", report)
	if code, _, stderr := captureRun(t, args); code != 0 {
		t.Fatalf("%d %s", code, stderr)
	}
	if argv := readFile(t, h.argvLog); !strings.Contains(argv, "pmqa-model") {
		t.Fatalf("argv=%s", argv)
	}
	for _, id := range []string{"stable-pmqa", "stable-security"} {
		if run, err := board.ReadReviewRun(root, id); err != nil || run.Model != "pmqa-model" {
			t.Fatalf("%s: %+v %v", id, run, err)
		}
	}
}

func TestCombinedReviewRecordsEachRolesPinSources(t *testing.T) {
	_, root, args, _ := combinedHarness(t)
	cfg, err := config.Effective(nil)
	if err != nil {
		t.Fatal(err)
	}
	model, _ := config.ReviewModelFor(cfg, "codex", "PMQA", "small")
	if model == "" {
		t.Fatal("the harness configures no PMQA review model")
	}
	// Security pins the model PMQA takes from the configuration: the review is valid, and each
	// role records where its own value came from.
	pinCard(t, root, args[2], "- REVIEW_SECURITY_AGENT: codex\n- REVIEW_SECURITY_MODEL: "+model+"\n")
	report, _, _ := combinedReport(t, board.ReviewFindings{}, board.ReviewFindings{})
	t.Setenv("FAKE_CODEX_REPORT", report)
	if code, _, stderr := captureRun(t, args); code != 0 {
		t.Fatalf("%d %s", code, stderr)
	}
	text := readFile(t, filepath.Join(root, "working", args[2], "spec.md"))
	security, pmqa := resolvedLine(text, "REVIEW_SECURITY_RESOLVED"), resolvedLine(text, "REVIEW_PMQA_RESOLVED")
	if !strings.Contains(security, "model="+model+"(forced)") {
		t.Fatalf("Security record %q:\n%s", security, text)
	}
	if !strings.Contains(pmqa, "model="+model+"(config:small)") {
		t.Fatalf("PMQA record %q:\n%s", pmqa, text)
	}
}

// TestCombinedReviewKeepsTheFixedMarkerReasonWithProcessEvidence uses a reviewer child that exits
// during the recheck, so process evidence is kept while the report itself lacks its markers.
func TestCombinedReviewKeepsTheFixedMarkerReasonWithProcessEvidence(t *testing.T) {
	h, root, args := archiveHarness(t)
	if err := os.WriteFile(args[10], []byte(`{"PMQA":"required","Security":"required"}`), 0600); err != nil {
		t.Fatal(err)
	}
	args[14] = "PMQA+Security"
	reviewerChild(t, h, "(sleep 0.7) >/dev/null 2>&1 &")
	t.Setenv("FAKE_CODEX_REPORT", emptyStructuredReview)
	code, _, stderr := captureRun(t, args)
	if code == 0 || !strings.Contains(stderr, "reviews/stable-pmqa/"+board.ReviewProcessEvidence) {
		t.Fatalf("%d %s", code, stderr)
	}
	for _, id := range []string{"stable-pmqa", "stable-security"} {
		run, err := board.ReadReviewRun(root, id)
		if err != nil {
			t.Fatal(err)
		}
		if run.ExecutionStatus != "failed" || run.FailureReason != combinedMarkersInvalid {
			t.Fatalf("%s: %+v", id, run)
		}
		if evidence, err := board.ReadReviewOriginal(root, id, board.ReviewProcessEvidence); err != nil || len(evidence) == 0 {
			t.Fatalf("%s evidence %q: %v", id, evidence, err)
		}
	}
}

func TestCombinedReviewSecurityInheritsThePMQAPinSource(t *testing.T) {
	_, root, args, _ := combinedHarness(t)
	// Only PMQA pins its model; the Security run records the value it ran with as forced.
	pinCard(t, root, args[2], "- REVIEW_PMQA_AGENT: codex\n- REVIEW_PMQA_MODEL: pmqa-model\n")
	report, _, _ := combinedReport(t, board.ReviewFindings{}, board.ReviewFindings{})
	t.Setenv("FAKE_CODEX_REPORT", report)
	if code, _, stderr := captureRun(t, args); code != 0 {
		t.Fatalf("%d %s", code, stderr)
	}
	text := readFile(t, filepath.Join(root, "working", args[2], "spec.md"))
	for _, field := range []string{"REVIEW_PMQA_RESOLVED", "REVIEW_SECURITY_RESOLVED"} {
		if line := resolvedLine(text, field); !strings.Contains(line, "model=pmqa-model(forced)") {
			t.Fatalf("%s %q:\n%s", field, line, text)
		}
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
	if code, _, stderr := captureRun(t, args); code == 0 {
		t.Fatalf("first attempt %d %s", code, stderr)
	}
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
		if err != nil || run.ExecutionStatus != "ok" || run.Commit != next {
			t.Fatalf("%s: %+v %v", runID, run, err)
		}
		if err := board.ReviewPublicationComplete(root, runID); err != nil {
			t.Fatal(err)
		}
	}
	if batch, err := board.ReadReviewBatch(root, "batch"); err != nil || batch.TargetCommit != next {
		t.Fatalf("batch=%+v err=%v", batch, err)
	}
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
		if code != 2 || launchCount(t, launches) != 1 || !strings.Contains(stderr, "first round only") {
			t.Fatalf("%v: %d %s", call, code, stderr)
		}
	}
}

func TestUnboundCombinedReviewPrintsTheWholeReport(t *testing.T) {
	h := newCodexHarness(t)
	report := combinedRoleMarker("PMQA") + "\nfirst\n" + combinedRoleMarker("Security") + "\nsecond"
	t.Setenv("FAKE_CODEX_REPORT", report)
	code, out, stderr := h.review("codex", "PMQA+Security", "goal")
	if code != 0 || strings.TrimSpace(out) != report {
		t.Fatalf("%d %q %s", code, out, stderr)
	}
	if prompt := readFile(t, h.stdinLog); !strings.Contains(prompt, "## Role: Security") {
		t.Fatalf("prompt=%s", prompt)
	}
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
		if ok != tc.ok || string(parts[0]) != tc.parts[0] || string(parts[1]) != tc.parts[1] {
			t.Fatalf("%s: %q %v", tc.name, parts, ok)
		}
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
	if err := os.WriteFile(file, []byte(`{"previous_target":"`+head+`","target":"`+next+`","reason":"retarget","deliveries":{"`+next+`":"one"},"foreign_commits":{}}`), 0600); err != nil {
		t.Fatal(err)
	}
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
		if err != nil || got != tc.want {
			t.Fatalf("remaining %v: advanced=%v err=%v", tc.remaining, got, err)
		}
	}
}
