package board

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/testassert"
)

func receiverRun(t *testing.T, root string, input ReviewInput, report string) ReviewRun {
	t.Helper()
	input.FindingsSchema = FindingsSchemaReceiver
	run, _, err := PrepareReviewRun(root, input, nil, nil, archiveOriginals(), "test")
	testassert.NoErr(t, err)
	run.LaunchStatus, run.ExecutionStatus = "started", "ok"
	run, err = FinalizeReviewRun(root, run, []byte(report))
	testassert.False(t, err != nil || run.ExecutionStatus != "ok" || run.ExitCode != 0, "execution facts: %+v %v", run, err)
	return publishRun(t, root, run.RunID)
}

func zeroInterpretation(run ReviewRun, quote ReviewReportQuote) ReviewInterpretation {
	return ReviewInterpretation{RunID: run.RunID, ReportHash: run.Hashes["report.md"], Author: "receiver", Basis: "Read the full report; the cited statement explicitly confirms both sections contain no findings.", Complete: true, Findings: emptyFindings(), NoFindings: &quote}
}

func TestReceiverInterpretationCompletesWithoutRerunningReviewer(t *testing.T) {
	root := tempBoard(t)
	ids := []string{gateCard(t, root, "receiver-one"), gateCard(t, root, "receiver-two")}
	gatePlan(t, root, ids, archiveRequirements())
	report := "Review complete.\n```kander-findings\n{\"FINDINGS\":[],\"NON_BLOCKING\":[]}\n```No findings in either section.\n"
	run := receiverRun(t, root, archiveInput(ids, "receiver", "PMQA"), report)
	if pending, err := ReviewNeedsInterpretation(root, run.RunID); err != nil || !pending {
		t.Fatalf("pending: %v %v", pending, err)
	}
	view, err := PublishReviewDisposition(root, run.BatchID)
	testassert.False(t, err != nil || len(view.Runs) != 1 || view.Runs[0].FindingsStatus != "pending" || view.Runs[0].Findings != nil, "pending aggregate: %+v %v", view, err)
	testassert.Err(t, AssignReviewFindings(root, ReviewAssignment{RunID: run.RunID, BatchID: run.BatchID, Author: "receiver", Basis: "must wait", Items: map[string][]string{}}), "pending report assigned")
	testassert.Err(t, testassert.ErrOf(ReviewIncrementalContext(root, run.RunID)), "pending report became incremental predecessor")
	testassert.Err(t, testassert.ErrOf(gateClose(t, root, map[string]ReviewRoleConclusion{"PMQA": passRole(run)})), "pending report closed")
	for _, id := range ids {
		p, err := ReviewTaskProgress(root, id)
		testassert.False(t, err != nil || !slices.Contains(p.Pending, "interpretation:"+run.RunID), "progress: %+v %v", p, err)
		// A targeted check must acquire all interpretation member locks.
		if problems, err := CheckReviewEvidence(root, []string{id}); err != nil || len(problems) > 0 {
			t.Fatalf("pending is not corruption: %v %v", problems, err)
		}
		s := transactionSnapshot(t, root, id)
		updateSnapshot(t, root, s, strings.Replace(s.Text, "## SUMMARY\n\n<FILL_IN>", "## SUMMARY\n\nComplete.", 1))
		s = transactionSnapshot(t, root, id)
		testassert.Err(t, testassert.ErrOf(MoveWithOptions(s.Entry, root, "done", MoveOptions{Result: "completed"})), "pending report completed card")
	}
	m := zeroInterpretation(run, ReviewReportQuote{StartLine: 3, EndLine: 4, Quote: "{\"FINDINGS\":[],\"NON_BLOCKING\":[]}\n```No findings in either section."})
	testassert.NoErr(t, InterpretReview(root, m))
	testassert.NoErr(t, InterpretReview(root, m), "identical retry")
	changed := m
	changed.Author = "another-receiver"
	testassert.Err(t, InterpretReview(root, changed), "interpretation overwritten")
	assignGate(t, root, run, map[string][]string{})
	view, err = PublishReviewDisposition(root, run.BatchID)
	testassert.False(t, err != nil || view.Runs[0].FindingsStatus != "ready" || view.Runs[0].Interpretation.Author != m.Author, "ready aggregate: %+v %v", view, err)
	context, err := ReviewIncrementalContext(root, run.RunID)
	testassert.False(t, err != nil || !strings.Contains(string(context), report) || !strings.Contains(string(context), "\"interpretation\""), "incremental context lost original or reading: %s %v", context, err)
	testassert.NoErr(t, testassert.ErrOf(gateClose(t, root, map[string]ReviewRoleConclusion{"PMQA": passRole(run)})))
	testassert.NoErr(t, InterpretReview(root, m), "identical retry after close")
	for _, id := range ids {
		s := transactionSnapshot(t, root, id)
		testassert.NoErr(t, testassert.ErrOf(MoveWithOptions(s.Entry, root, "done", MoveOptions{Result: "completed"})))
		if problems, err := CheckReviewEvidence(root, []string{id}); err != nil || len(problems) > 0 {
			t.Fatalf("interpreted targeted check: %v %v", problems, err)
		}
	}
	after, err := ReadReviewRun(root, run.RunID)
	testassert.False(t, err != nil || !reflect.DeepEqual(run, after), "original run changed: %v", err)
	saved, err := ReadReviewOriginal(root, run.RunID, "report.md")
	testassert.False(t, err != nil || string(saved) != report, "original report changed")
}

func TestInterpretationRejectsInvalidEvidenceWithoutPublishing(t *testing.T) {
	root := tempBoard(t)
	ids := []string{gateCard(t, root, "invalid-reading")}
	gatePlan(t, root, ids, archiveRequirements())
	run := receiverRun(t, root, archiveInput(ids, "receiver", "PMQA"), "No findings in either section.\r\n")
	for name, mutate := range map[string]func(*ReviewInterpretation){
		"wrong hash":    func(m *ReviewInterpretation) { m.ReportHash = strings.Repeat("a", 64) },
		"wrong run":     func(m *ReviewInterpretation) { m.RunID = "foreign" },
		"no author":     func(m *ReviewInterpretation) { m.Author = "" },
		"no basis":      func(m *ReviewInterpretation) { m.Basis = "" },
		"partial":       func(m *ReviewInterpretation) { m.Complete = false },
		"missing array": func(m *ReviewInterpretation) { m.Findings.NonBlocking = nil },
		"no zero proof": func(m *ReviewInterpretation) { m.NoFindings = nil },
		"bad quote":     func(m *ReviewInterpretation) { m.NoFindings.Quote = "invented" },
		"bad range":     func(m *ReviewInterpretation) { m.NoFindings.StartLine = 0 },
		"extra range":   func(m *ReviewInterpretation) { m.NoFindings.EndLine = 3 },
		"unused location": func(m *ReviewInterpretation) {
			m.Locations = []LegacyFindingLocation{{FindingID: "PMQA-01"}}
		},
	} {
		t.Run(name, func(t *testing.T) {
			m := zeroInterpretation(run, ReviewReportQuote{StartLine: 1, EndLine: 1, Quote: "No findings in either section."})
			mutate(&m)
			testassert.Err(t, InterpretReview(root, m), "invalid interpretation accepted")
			s := transactionSnapshot(t, root, ids[0])
			if _, err := os.Stat(filepath.Join(s.Entry.Path, interpretationPath(run.RunID))); !os.IsNotExist(err) {
				t.Fatal("rejected interpretation left evidence")
			}
		})
	}
	m := zeroInterpretation(run, ReviewReportQuote{StartLine: 1, EndLine: 1, Quote: "No findings in either section."})
	testassert.NoErr(t, InterpretReview(root, m), "CRLF quote normalization")
}

func TestInterpretedFindingsRetainDispositionAndLineageGates(t *testing.T) {
	root := tempBoard(t)
	id := gateCard(t, root, "interpreted-items")
	gatePlan(t, root, []string{id}, archiveRequirements())
	report := "PMQA-01 medium: missing error handling at a.go:1.\nPMQA-02 low: unclear message at a.go:2."
	run := receiverRun(t, root, archiveInput([]string{id}, "receiver", "PMQA"), report)
	f := ReviewFindings{Findings: []ReviewFinding{{ID: "PMQA-01", Tier: "medium", Text: "Missing error handling", Evidence: "a.go:1"}}, NonBlocking: []ReviewFinding{{ID: "PMQA-02", Tier: "low", Text: "Unclear message", Evidence: "a.go:2"}}}
	m := ReviewInterpretation{RunID: run.RunID, ReportHash: run.Hashes["report.md"], Author: "receiver", Basis: "Read the entire report; both findings transcribed with their severity and source.", Complete: true, Findings: f, Locations: []LegacyFindingLocation{{FindingID: "PMQA-01", StartLine: 1, EndLine: 1, Quote: strings.Split(report, "\n")[0]}, {FindingID: "PMQA-02", StartLine: 2, EndLine: 2, Quote: strings.Split(report, "\n")[1]}}}
	for name, mutate := range map[string]func(*ReviewInterpretation){
		"missing location":   func(m *ReviewInterpretation) { m.Locations = m.Locations[:1] },
		"foreign location":   func(m *ReviewInterpretation) { m.Locations[0].FindingID = "PMQA-03" },
		"duplicate location": func(m *ReviewInterpretation) { m.Locations[1] = m.Locations[0] },
		"duplicate ID":       func(m *ReviewInterpretation) { m.Findings.NonBlocking[0].ID = "PMQA-01" },
		"invalid tier":       func(m *ReviewInterpretation) { m.Findings.Findings[0].Tier = "low" },
		"rewritten quote":    func(m *ReviewInterpretation) { m.Locations[0].Quote = "Different finding" },
		"false zero": func(m *ReviewInterpretation) {
			m.NoFindings = &ReviewReportQuote{StartLine: 1, EndLine: 1, Quote: m.Locations[0].Quote}
		},
	} {
		t.Run(name, func(t *testing.T) {
			data, err := json.Marshal(m)
			testassert.NoErr(t, err)
			var bad ReviewInterpretation
			testassert.NoErr(t, DecodeReviewJSON(data, &bad))
			mutate(&bad)
			testassert.Err(t, InterpretReview(root, bad), "invalid item interpretation accepted")
		})
	}
	m.Findings.Findings[0].Lineage = &FindingRef{RunID: "foreign", FindingID: "PMQA-01"}
	testassert.Err(t, InterpretReview(root, m), "foreign lineage accepted")
	m.Findings.Findings[0].Lineage = nil
	testassert.NoErr(t, InterpretReview(root, m))
	assignGate(t, root, run, map[string][]string{"PMQA-01": {id}, "PMQA-02": {id}})
	testassert.Err(t, testassert.ErrOf(gateClose(t, root, map[string]ReviewRoleConclusion{"PMQA": passRole(run)})), "undisposed interpreted findings closed")
	gateRecord(t, root, run, id, f.Findings[0], "rejected")
	d := ReviewDisposition{RecordID: "advisory", RunID: run.RunID, BatchID: run.BatchID, FindingID: f.NonBlocking[0].ID, TaskID: id, Author: "codex", ReportHash: run.Hashes["report.md"], Original: f.NonBlocking[0].Text, Status: "deferred", Basis: "Optional wording change deferred."}
	testassert.NoErr(t, SubmitReviewDisposition(root, d, transactionSnapshot(t, root, id).Revision))
	testassert.NoErr(t, testassert.ErrOf(gateClose(t, root, map[string]ReviewRoleConclusion{"PMQA": passRole(run)})))
	// A changed card-side interpretation invalidates check and closed evidence.
	s := transactionSnapshot(t, root, id)
	testassert.NoErr(t, os.WriteFile(filepath.Join(s.Entry.Path, interpretationPath(run.RunID)), []byte("{}\n"), 0600))
	if problems, err := CheckReviewEvidence(root, []string{id}); err != nil || len(problems) == 0 {
		t.Fatalf("tampering not detected: %v %v", problems, err)
	}
	testassert.Err(t, testassert.ErrOf(ReviewTaskProgress(root, id)), "closed evidence ignored interpretation corruption")
}

func TestInterpretedPredecessorSupportsStructuredIncrementalReview(t *testing.T) {
	root := tempBoard(t)
	id := gateCard(t, root, "interpreted-lineage")
	gatePlan(t, root, []string{id}, archiveRequirements())
	report := "PMQA-01 low: unclear message at a.go:1."
	run := receiverRun(t, root, archiveInput([]string{id}, "first", "PMQA"), report)
	f := emptyFindings()
	f.NonBlocking = []ReviewFinding{{ID: "PMQA-01", Tier: "low", Text: "Unclear message", Evidence: "a.go:1"}}
	m := ReviewInterpretation{RunID: run.RunID, ReportHash: run.Hashes["report.md"], Author: "receiver", Basis: "Full report read; the only finding is transcribed.", Complete: true, Findings: f, Locations: []LegacyFindingLocation{{FindingID: "PMQA-01", StartLine: 1, EndLine: 1, Quote: report}}}
	testassert.NoErr(t, InterpretReview(root, m))
	assignGate(t, root, run, map[string][]string{"PMQA-01": {id}})
	gateRecord(t, root, run, id, f.NonBlocking[0], "deferred")
	source, err := ReviewIncrementalContext(root, run.RunID)
	testassert.NoErr(t, err)
	input := run.ReviewInput
	input.RunID, input.PreviousRunID, input.ReviewedCommit, input.Commit = "next", run.RunID, run.Commit, strings.Repeat("c", 40)
	originals := archiveOriginals()
	originals["review-context.md"] = MergeReviewContext(source, "")
	advance := &ReviewAdvance{PreviousTarget: run.Commit, Target: input.Commit, Reason: "new delivery", Deliveries: map[string]string{input.Commit: id}}
	next, _, err := PrepareReviewRun(root, input, nil, advance, originals, "test")
	testassert.NoErr(t, err)
	f.NonBlocking[0].Lineage = &FindingRef{RunID: run.RunID, FindingID: "PMQA-01"}
	next.LaunchStatus, next.ExecutionStatus = "started", "ok"
	next, err = FinalizeReviewRun(root, next, structuredReport(f))
	testassert.False(t, err != nil || next.ExecutionStatus != "ok", "interpreted predecessor rejected: %+v %v", next, err)
	next = publishRun(t, root, next.RunID)
	assignGate(t, root, next, map[string][]string{"PMQA-01": {id}})
	gateRecord(t, root, next, id, f.NonBlocking[0], "deferred")
	testassert.NoErr(t, testassert.ErrOf(gateClose(t, root, map[string]ReviewRoleConclusion{"PMQA": passRole(next)})))
}

func TestInterpretationCannotReplaceStructuredOrHistoricalReports(t *testing.T) {
	for _, schema := range []int{0, 1, FindingsSchemaReceiver} {
		t.Run(string(rune('0'+schema)), func(t *testing.T) {
			root := tempBoard(t)
			id := gateCard(t, root, "stable-report")
			gatePlan(t, root, []string{id}, archiveRequirements())
			input := archiveInput([]string{id}, "stable", "PMQA")
			input.FindingsSchema = schema
			run := gateRun(t, root, input, emptyFindings())
			m := zeroInterpretation(run, ReviewReportQuote{StartLine: 3, EndLine: 3, Quote: "{"})
			testassert.Err(t, InterpretReview(root, m), "stable structured/historical report replaced")
			assignGate(t, root, run, map[string][]string{})
			v, err := ReadReviewBatchView(root, "batch")
			testassert.False(t, err != nil || schema < FindingsSchemaReceiver && v.Runs[0].FindingsStatus != "", "historical view changed: %+v %v", v, err)
		})
	}
}

func TestReviewPublicationAfterControlledHeaderUpdate(t *testing.T) {
	for _, tc := range []struct{ name, newline, header string }{
		{"spaces", "\n", "## REVIEWS  \n"},
		{"header-crlf", "\n", "## REVIEWS\r\n"},
		{"crlf-card", "\r\n", "## REVIEWS \t\r\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := tempBoard(t)
			id := archiveCard(t, root, "header")
			if tc.newline == "\r\n" {
				s := transactionSnapshot(t, root, id)
				// Existing CRLF cards are supported; fixture creation is producer-owned.
				testassert.NoErr(t, WithTransaction(root, LockScope{Tasks: []string{id}}, func(tx *Transaction) error {
					return tx.Put(id, "spec.md", strings.ReplaceAll(s.Text, "\n", "\r\n"))
				}))
			}
			first := finalizedRun(t, root, archiveInput([]string{id}, "first", "PMQA"))
			publishRun(t, root, first.RunID)
			s := transactionSnapshot(t, root, id)
			text := strings.Replace(s.Text, "## REVIEWS\r\n", tc.header, 1)
			if text == s.Text {
				text = strings.Replace(s.Text, "## REVIEWS\n", tc.header, 1)
			}
			text += tc.newline + "## OWNER_NOTE" + tc.newline + "preserve me" + tc.newline
			updateSnapshot(t, root, s, text)
			second := finalizedRun(t, root, archiveInput([]string{id}, "second", "PMQA"))
			publishRun(t, root, second.RunID)
			publishRun(t, root, second.RunID)
			for _, run := range []ReviewRun{first, second} {
				testassert.NoErr(t, ReviewPublicationComplete(root, run.RunID))
			}
			s = transactionSnapshot(t, root, id)
			indexes, err := ParseReviewIndexes(s.Text)
			testassert.False(t, err != nil || len(indexes) != 2 || !strings.HasSuffix(s.Text, "## OWNER_NOTE"+tc.newline+"preserve me"+tc.newline), "%+v %v %q", indexes, err, s.Text)
			code, _, stderr, err := CheckBoard(root, []string{id}, false)
			testassert.False(t, code != 0 || err != nil, "%d %v %v", code, stderr, err)
		})
	}
}

func TestReviewCheckPublicDiagnosticsAndOrder(t *testing.T) {
	root := tempBoard(t)
	ids := []string{archiveCard(t, root, "diagnostic-a"), archiveCard(t, root, "diagnostic-b")}
	for _, runID := range []string{"pm-z", "pm-a"} {
		run := finalizedRun(t, root, archiveInput(ids, runID, "PMQA"))
		publishRun(t, root, run.RunID)
	}
	for i, id := range ids {
		s := transactionSnapshot(t, root, id)
		name := []string{"report.md", "manifest.json"}[i]
		for _, runID := range []string{"pm-a", "pm-z"} {
			testassert.NoErr(t, os.WriteFile(filepath.Join(s.Entry.Path, "reviews", runID, name), []byte("tampered"), 0600))
		}
	}
	var previous []string
	for i := 0; i < 20; i++ {
		code, _, stderr, err := CheckBoard(root, nil, false)
		testassert.False(t, code == 0 || err != nil || len(stderr) != 4, "%d %v %v", code, stderr, err)
		for j, id := range ids {
			for k, runID := range []string{"pm-a", "pm-z"} {
				line := stderr[j*2+k]
				testassert.False(t, !strings.Contains(line, id) || !strings.Contains(line, runID), "missing attribution/order: %s", line)
			}
		}
		testassert.False(t, i > 0 && !reflect.DeepEqual(previous, stderr), "unstable: %v / %v", previous, stderr)
		previous = stderr
	}
}

func TestReviewCheckContinuesAfterInvalidRecords(t *testing.T) {
	for _, corruption := range []string{"entry", "json", "schema", "card"} {
		t.Run(corruption, func(t *testing.T) {
			root := tempBoard(t)
			bad := archiveCard(t, root, "bad-record")
			good := archiveCard(t, root, "other-record")
			run := finalizedRun(t, root, archiveInput([]string{good}, "other-run", "PMQA"))
			publishRun(t, root, run.RunID)
			s := transactionSnapshot(t, root, good)
			testassert.NoErr(t, os.WriteFile(filepath.Join(s.Entry.Path, "reviews", run.RunID, "report.md"), []byte("tamper"), 0600))
			dir := control(root, "groups", reviewControlGroup, "runs", "broken-run")
			switch corruption {
			case "entry":
				testassert.NoErr(t, os.WriteFile(dir, nil, 0600))
			case "json", "schema":
				testassert.NoErr(t, os.Mkdir(dir, 0700))
				data := "{"
				if corruption == "schema" {
					data = "{}"
				}
				testassert.NoErr(t, os.WriteFile(filepath.Join(dir, "run.json"), []byte(data), 0600))
			case "card":
				s := transactionSnapshot(t, root, bad)
				testassert.NoErr(t, os.WriteFile(s.Entry.Document, []byte{0xff}, 0600))
			}
			problems, err := CheckReviewEvidence(root, []string{bad, good})
			testassert.False(t, err != nil || len(problems) < 2, "%+v %v", problems, err)
			found := false
			for _, p := range problems {
				if strings.Contains(p.Message, good) && strings.Contains(p.Message, run.RunID) {
					found = true
				}
			}
			testassert.True(t, found, "remaining card skipped: %+v", problems)
		})
	}
}

func TestReviewPublicationRejectsTerminalMove(t *testing.T) {
	root := tempBoard(t)
	id := archiveCard(t, root, "terminal")
	run := finalizedRun(t, root, archiveInput([]string{id}, "pending", "PMQA"))
	s := transactionSnapshot(t, root, id)
	testassert.NoErr(t, UpdateDocument(root, id, UpdateOptions{Document: "report.md", Text: "Completed fixture", ExpectedRevision: s.Revision}))
	s = transactionSnapshot(t, root, id)
	updateSnapshot(t, root, s, strings.Replace(s.Text, "## SUMMARY\n\n<FILL_IN>", "## SUMMARY\n\nCompleted fixture", 1))
	s = transactionSnapshot(t, root, id)
	// Simulate an externally moved legacy card. The public done gate now rejects
	// this pending publication before movement. Publication must still reject it.
	err := WithTransaction(root, LockScope{Tasks: []string{id}, ExclusiveBoard: true}, func(tx *Transaction) error { return tx.Relocate(id, "done") })
	entry := s.Entry
	entry.State = "done"
	testassert.NoErr(t, err)
	result, failed, err := PublishReviewRun(root, run.RunID)
	testassert.False(t, err != nil || len(failed) != 1 || result.Published[id], "%+v %v %v", result, failed, err)
	testassert.NoErr(t, testassert.ErrOf(ReadReviewOriginal(root, run.RunID, "report.md")))
	code, _, stderr, err := CheckBoard(root, nil, false)
	testassert.False(t, code != 0 || err != nil, "default scope: %d %v %v", code, stderr, err)
	code, _, stderr, err = CheckBoard(root, []string{id}, false)
	testassert.False(t, code == 0 || err != nil || !strings.Contains(strings.Join(stderr, "\n"), run.RunID), "explicit scope: %d %v %v", code, stderr, err)
	testassert.Err(t, testassert.ErrOf(MoveEntry(entry, root, "working")), "terminal card reused")
}

func TestValidateRequirementsAcceptsTwoFourAndSixKeys(t *testing.T) {
	two := map[string]string{"PMQA": "required", "Security": "N/A: no security surface"}
	four := map[string]string{"PM": "required", "QA": "N/A: x", "CSA": "N/A: x", "Hacker": "N/A: x"}
	six := map[string]string{"PM": "N/A: x", "QA": "N/A: x", "CSA": "N/A: x", "Hacker": "N/A: x", "PMQA": "required", "Security": "N/A: x"}
	for _, requirements := range []map[string]string{two, four, six} {
		testassert.NoErr(t, validateRequirements(requirements))
	}
	testassert.NoErr(t, validateNewRequirements(two))
	testassert.ErrContains(t, validateNewRequirements(four), "PMQA and Security", "new four-key")
	testassert.Err(t, validateNewRequirements(six), "new six-key accepted")
	testassert.Err(t, validateRequirements(map[string]string{"PMQA": "required"}), "one key accepted")
	testassert.False(t, !reviewRole("PM") || !reviewRole("QA") || !reviewRole("CSA") || !reviewRole("Hacker") || !reviewRole("PMQA") || !reviewRole("Security"), "historical role names must remain readable")
	testassert.False(t, reviewRole("Owner"), "unknown role")
}

func TestCreateReviewPlanRejectsNewFourAndSixKeyBatches(t *testing.T) {
	root := tempBoard(t)
	id := gateCard(t, root, "new-shape")
	four := map[string]string{"PM": "required", "QA": "N/A: x", "CSA": "N/A: x", "Hacker": "N/A: x"}
	p := ReviewPlan{Schema: 1, Sealed: true, PlanID: "plan-new", Author: "coordinator", Basis: "shape", CWD: "/repo", ReportLanguage: "en", TaskIDs: []string{id}, Batches: []ReviewPlanBatch{{BatchID: "batch", TaskIDs: []string{id}, Base: strings.Repeat("a", 40), TargetCommit: strings.Repeat("b", 40), Requirements: four}}}
	testassert.ErrContains(t, CreateReviewPlan(root, p), "PMQA and Security", "new four-key plan")
	p.Batches[0].Requirements = map[string]string{"PM": "N/A: x", "QA": "N/A: x", "CSA": "N/A: x", "Hacker": "N/A: x", "PMQA": "required", "Security": "N/A: x"}
	testassert.Err(t, CreateReviewPlan(root, p), "new six-key plan accepted")
}

func TestHistoricalFourKeyPlanRetryAndNewBatchAreTwoKey(t *testing.T) {
	root := tempBoard(t)
	id := gateCard(t, root, "legacy-plan")
	four := map[string]string{"PM": "required", "QA": "N/A: fixture", "CSA": "N/A: fixture", "Hacker": "N/A: fixture"}
	p := historicalPlanWithSeal(t, root, []string{id}, four, false)
	testassert.NoErr(t, CreateReviewPlan(root, p), "exact historical retry")
	next := ReviewPlanExtension{
		PlanID: p.PlanID, ExpectedRevision: 1, Author: "coordinator", Basis: "append two-key batch",
		Batch: &ReviewPlanBatch{
			BatchID: "batch-two", PreviousBatchID: "batch", TaskIDs: []string{id},
			Base: strings.Repeat("b", 40), TargetCommit: strings.Repeat("c", 40),
			Requirements: map[string]string{"PMQA": "required", "Security": "N/A: fixture"},
		},
	}
	// The previous batch is still open, so the extension should fail on closure,
	// but the requirements shape must be accepted as two-key. Close first.
	run := gateRun(t, root, archiveInput([]string{id}, "pm", "PM"), emptyFindings())
	assignGate(t, root, run, map[string][]string{})
	testassert.NoErr(t, testassert.ErrOf(PublishReviewDisposition(root, "batch")))
	testassert.NoErr(t, testassert.ErrOf(gateClose(t, root, map[string]ReviewRoleConclusion{"PM": passRole(run)})))
	next.ExpectedRevision = 1
	testassert.NoErr(t, ExtendReviewPlan(root, next))
	fourNext := next
	fourNext.Batch = &ReviewPlanBatch{
		BatchID: "batch-four", PreviousBatchID: "batch-two", TaskIDs: []string{id},
		Base: strings.Repeat("c", 40), TargetCommit: strings.Repeat("d", 40),
		Requirements: four,
	}
	fourNext.ExpectedRevision = 2
	testassert.Err(t, ExtendReviewPlan(root, fourNext), "new four-key extension accepted")
}

func TestHistoricalOpenFourKeyBatchAcceptsPMRunAndCloses(t *testing.T) {
	root := tempBoard(t)
	id := gateCard(t, root, "open-pm")
	requirements := historicalFourRoleRequirements()
	requirements["PM"] = "required"
	historicalPlan(t, root, []string{id}, requirements)
	run := gateRun(t, root, archiveInput([]string{id}, "pm", "PM"), emptyFindings())
	testassert.Eq(t, run.Role, "PM", "role=%s", run.Role)
	assignGate(t, root, run, map[string][]string{})
	testassert.NoErr(t, testassert.ErrOf(PublishReviewDisposition(root, "batch")))
	closure, err := gateClose(t, root, map[string]ReviewRoleConclusion{"PM": passRole(run)})
	testassert.False(t, err != nil || closure.RoleStatuses["PM"] != "PASS", "%+v %v", closure, err)
}

func TestHistoricalReviewViewDigestIsByteStable(t *testing.T) {
	frozen := []byte(`{
  "schema": 1,
  "batch": {
    "task_context_hash": "",
    "schema": 1,
    "batch_id": "batch",
    "task_ids": [
      "card"
    ],
    "base": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
    "target_commit": "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
    "report_language": "",
    "requirements": {
      "CSA": "N/A: fixture",
      "Hacker": "N/A: fixture",
      "PM": "required",
      "QA": "N/A: fixture"
    },
    "advances": null,
    "revision": 1
  },
  "runs": []
}
`)
	var view ReviewBatchView
	testassert.NoErr(t, DecodeReviewJSON(frozen, &view))
	encoded := reviewJSON(view)
	testassert.Eq(t, encoded, string(frozen), "historical view encoding changed\ngot:\n%s\nwant:\n%s", encoded, frozen)
	testassert.Eq(t, ReviewViewDigest(view), ReviewDigest(frozen), "ReviewViewDigest drifted from frozen bytes")
}

func installReviewReadHook(t *testing.T, hook func(string, bool)) {
	t.Helper()
	reviewRunReadHook = hook
	t.Cleanup(func() { reviewRunReadHook = nil })
}

func TestReviewScanStopsAtFirstDamagedEntry(t *testing.T) {
	root := tempBoard(t)
	scanFixtureFill(t, root, 5, ReviewRun{})
	names := listedScanFixtureNames(t, root)
	scanFixtureWrite(t, root, names[1], "{")
	var reads []string
	installReviewReadHook(t, func(name string, scan bool) {
		testassert.True(t, scan, "unexpected named read %s", name)
		reads = append(reads, name)
	})
	testassert.NoErr(t, WithTransaction(root, reviewScope(nil, true), func(tx *Transaction) error {
		runs, err := batchRuns(tx, ReviewBatch{BatchID: "unrelated"})
		testassert.False(t, runs != nil || err == nil || !strings.Contains(err.Error(), names[1]), "first scan: %v, %v", runs, err)
		if !slices.Equal(reads, names[:2]) {
			t.Fatalf("read %v, want %v in directory order", reads, names[:2])
		}
		_, _, other := unplannedReviewRun(tx, ReviewPlan{}, nil, false, false)
		testassert.False(t, scanError(other) != err.Error() || !slices.Equal(reads, names[:2]), "second scan read more or returned another error: %v, %v", reads, other)
		return nil
	}))
}

func TestReviewScanReturnsOwnedRuns(t *testing.T) {
	root := tempBoard(t)
	prototype := ReviewRun{Hashes: map[string]string{"report.md": "digest"}, Abandonment: &ReviewAbandonment{Decision: "decision"}}
	scanFixtureFill(t, root, 1, prototype)
	reads := 0
	installReviewReadHook(t, func(string, bool) { reads++ })
	testassert.NoErr(t, WithTransaction(root, reviewScope(nil, false), func(tx *Transaction) error {
		b := ReviewBatch{BatchID: "unrelated"}
		first, err := batchRuns(tx, b)
		testassert.False(t, err != nil || len(first) != 1, "first: %v, %v", first, err)
		first[0].TaskIDs[0] = "changed"
		first[0].Hashes["report.md"] = "changed"
		first[0].Abandonment.Decision = "changed"
		testassert.NoErr(t, testassert.ErrOf3(unplannedReviewRun(tx, ReviewPlan{}, nil, false, true)))
		second, err := batchRuns(tx, b)
		testassert.False(t, err != nil || len(second) != 1 || second[0].TaskIDs[0] != "20260907-unrelated-task" ||
			second[0].Hashes["report.md"] != "digest" || second[0].Abandonment.Decision != "decision", "returned values aliased: %v, %v", second, err)
		testassert.Eq(t, reads, 1, "read %d times in one transaction", reads)
		return nil
	}))
	if err := WithTransaction(root, reviewScope(nil, true), func(tx *Transaction) error {
		_, err := batchRuns(tx, ReviewBatch{BatchID: "unrelated"})
		return err
	}); err != nil || reads != 2 {
		t.Fatalf("independent transaction did not read: %d, %v", reads, err)
	}
}

func TestReviewScanWithoutReviewLockDoesNotCache(t *testing.T) {
	root := tempBoard(t)
	scanFixtureFill(t, root, 1, ReviewRun{})
	tx := &Transaction{root: root, scope: LockScope{ReadOnly: true}}
	_, err := batchRuns(tx, ReviewBatch{})
	requireInvalidView(t, err)
	testassert.Nil(t, tx.runs, "unlocked transaction retained the run index")
	testassert.NoErr(t, os.RemoveAll(control(root, "groups", reviewControlGroup, "runs")))
	batch, listed, err := unplannedReviewRun(tx, ReviewPlan{}, nil, false, false)
	testassert.False(t, batch != "" || listed || err != nil || tx.runs != nil, "unlocked rescan: %q, %v, %v, cached=%v", batch, listed, err, tx.runs != nil)
}

func requireInvalidView(t *testing.T, err error) {
	t.Helper()
	var failure *Error
	testassert.False(t, !errors.As(err, &failure) || failure.Code != "board.transaction_invalid", "want board.transaction_invalid, got %v", err)
}

func TestReviewGateViewPreservesCardScope(t *testing.T) {
	root := tempBoard(t)
	a := gateCard(t, root, "scan-view-a")
	b := gateCard(t, root, "scan-view-b")
	outside := "20260907-outside-task"
	scope := reviewScope([]string{a, b}, true)
	testassert.NoErr(t, WithTransaction(root, scope, func(tx *Transaction) error {
		testassert.NoErr(t, testassert.ErrOf(tx.Snapshot(b)))
		view, err := tx.view(reviewScope([]string{a}, true))
		testassert.False(t, err != nil || view.runs != tx.runs, "view failed to share the index: %v", err)
		testassert.NoErr(t, testassert.ErrOf(view.Snapshot(a)))
		_, err = view.Snapshot(b)
		requireInvalidView(t, err)
		for _, invalid := range []LockScope{reviewScope([]string{outside}, true), reviewScope([]string{a}, false), reviewLedgerScope([]string{a}, true)} {
			_, err = tx.view(invalid)
			requireInvalidView(t, err)
		}
		return nil
	}))
}

func TestReviewGateViewFailureDiscardsPartialResults(t *testing.T) {
	root := tempBoard(t)
	ids := scanFixtureExempt(t, root, 0, 3)
	scanFixtureWrite(t, root, "runs/stray", "stray")
	var visited []string
	views := 0
	got := reviewGateProblemsWithView(root, ids, true, func(id string) *Problem {
		visited = append(visited, id)
		return nil
	}, func(tx *Transaction, scope LockScope) (*Transaction, error) {
		views++
		if views == 2 {
			scope.ReadOnly = false
		}
		return tx.view(scope)
	})
	testassert.False(t, got != nil || views != 2 || !slices.Equal(visited, ids), "partial result escaped fallback: %+v; views=%d; fallback visited %v", got, views, visited)
}

type scanReadCounts struct {
	scans int
	named map[string]int
}

func reviewReadOrigin() string {
	var pcs [32]uintptr
	n := runtime.Callers(2, pcs[:])
	frames := runtime.CallersFrames(pcs[:n])
	for {
		frame, more := frames.Next()
		for _, name := range []string{"validateFindingLineage", "reviewAncestors", "ReadReviewRun"} {
			if strings.HasSuffix(frame.Function, "."+name) {
				return name
			}
		}
		if !more {
			return "other"
		}
	}
}

func countCheckRunReads(t *testing.T, check func() (int, string, []string, error)) scanReadCounts {
	t.Helper()
	counts := scanReadCounts{named: map[string]int{}}
	reviewRunReadHook = func(_ string, scan bool) {
		if scan {
			counts.scans++
		} else {
			counts.named[reviewReadOrigin()]++
		}
	}
	defer func() { reviewRunReadHook = nil }()
	code, out, problems, err := check()
	testassert.False(t, code != 0 || len(problems) > 0 || err != nil, "check failed: %d, %q, %q, %v", code, out, problems, err)
	return counts
}

func TestReviewGateReadsIndependentOfCardCount(t *testing.T) {
	root := tempBoard(t)
	scanFixtureExempt(t, root, 0, 10)
	scanFixtureFill(t, root, 30, ReviewRun{})
	run := func() [2]scanReadCounts {
		return [2]scanReadCounts{
			countCheckRunReads(t, func() (int, string, []string, error) { return CheckBoardForImport(root) }),
			countCheckRunReads(t, func() (int, string, []string, error) { return CheckBoard(root, nil, true) }),
		}
	}
	a := run()
	scanFixtureExempt(t, root, 10, 40)
	b := run()
	for mode, before := range a {
		if before.scans != 90 || len(before.named) != 0 || !reflect.DeepEqual(before, b[mode]) {
			t.Errorf("mode %d: 10 cards %+v, 40 cards %+v; want 90 scan reads, no named reads", mode, before, b[mode])
		}
	}
}

func TestReviewGateNamedReadsIndependentOfUnrelatedCards(t *testing.T) {
	root := tempBoard(t)
	scanFixtureExempt(t, root, 0, 10)
	scanFixtureFill(t, root, 30, ReviewRun{})

	fix := gateCard(t, root, "scan-fix")
	scanFixturePlan(t, root, "fix", []string{fix})
	item := ReviewFinding{ID: "PMQA-1", Tier: "low", Text: "original finding", Evidence: "fixture:1"}
	firstInput := archiveInput([]string{fix}, "first", "PMQA")
	firstInput.BatchID = "fix"
	first := gateRun(t, root, firstInput, ReviewFindings{Findings: []ReviewFinding{}, NonBlocking: []ReviewFinding{item}})
	next := archiveInput([]string{fix}, "second", "PMQA")
	next.BatchID, next.PreviousRunID, next.ReviewedCommit, next.Commit = "fix", first.RunID, first.Commit, strings.Repeat("c", 40)
	advance := ReviewAdvance{PreviousTarget: first.Commit, Target: next.Commit, Reason: "fixture fix", Deliveries: map[string]string{next.Commit: fix}}
	testassert.NoErr(t, AdvanceReviewBatch(root, ReviewBatchAdvance{BatchID: "fix", ExpectedRevision: 1, Advance: advance}))
	item.Lineage = &FindingRef{RunID: first.RunID, FindingID: item.ID}
	gateRun(t, root, next, ReviewFindings{Findings: []ReviewFinding{}, NonBlocking: []ReviewFinding{item}})

	receiver := gateCard(t, root, "scan-receiver")
	scanFixturePlan(t, root, "receiver", []string{receiver})
	input := archiveInput([]string{receiver}, "receiver", "PMQA")
	input.BatchID = "receiver"
	run := receiverRun(t, root, input, "Readable report waiting for interpretation.\n")
	testassert.False(t, run.FindingsSchema != FindingsSchemaReceiver || run.ExecutionStatus != "ok" || !run.Published[receiver] || !slices.Contains(run.TaskIDs, receiver), "receiver fixture not published for %s: %+v", receiver, run)

	check := func() (int, string, []string, error) { return CheckBoardForImport(root) }
	c1 := countCheckRunReads(t, check)
	scanFixtureExempt(t, root, 10, 40)
	c2 := countCheckRunReads(t, check)
	t.Logf("C1 %+v; C2 %+v", c1, c2)
	testassert.False(t, c1.scans != 3*33 || !reflect.DeepEqual(c1, c2), "expected 99 scan reads and unchanged named counts: C1 %+v, C2 %+v", c1, c2)
	for _, source := range []string{"validateFindingLineage", "reviewAncestors", "ReadReviewRun"} {
		testassert.CheckNotEq(t, c1.named[source], 0, "no named read from %s", source)
	}
	testassert.Eq(t, c1.named["other"], 0, "unexpected named read sources: %v", c1.named)
}
