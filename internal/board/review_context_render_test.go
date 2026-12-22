package board

import (
	"bytes"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/testassert"
)

func legacyIncrementalContext(t *testing.T, root, runID string) []byte {
	t.Helper()
	view := mustReadBatchView(t, root, "batch")
	report, err := ReadReviewOriginal(root, runID, "report.md")
	testassert.NoErr(t, err)
	at := slices.IndexFunc(view.Runs, func(v ReviewRunView) bool { return v.Run.RunID == runID })
	testassert.NotEq(t, at, -1)
	ledger := dispositionLedger{Assignment: *view.Runs[at].Assignment, Records: view.Runs[at].Records}
	return fmt.Appendf(nil, "PREVIOUS_RUN_ID: %s\nPrior report (verbatim):\n%s\nAuthor records (verbatim JSON):\n%s\nCurrent batch disposition (tool generated):\n%s", runID, report, reviewJSON(ledger), reviewJSON(view))
}

type contextRound struct {
	run      ReviewRun
	findings ReviewFindings
}

func contextRoundInput(id, name, role, commit string, previous *contextRound) ReviewInput {
	input := archiveInput([]string{id}, name, role)
	input.FindingsSchema = FindingsSchemaReceiver
	input.Commit = commit
	if previous != nil {
		input.PreviousRunID, input.ReviewedCommit = previous.run.RunID, previous.run.Commit
	}
	return input
}

func contextOriginals(t *testing.T, root string, previous *contextRound) map[string][]byte {
	t.Helper()
	originals := archiveOriginals()
	if previous != nil {
		source, err := ReviewIncrementalContext(root, previous.run.RunID)
		testassert.NoErr(t, err)
		originals["review-context.md"] = MergeReviewContext(source, "")
	}
	return originals
}

func contextAdvance(id, commit string, previous *contextRound) *ReviewAdvance {
	if previous == nil || previous.run.Commit == commit {
		return nil
	}
	return &ReviewAdvance{PreviousTarget: previous.run.Commit, Target: commit, Reason: "fix round", Deliveries: map[string]string{commit: id}}
}

func completeContextRound(t *testing.T, root, id string, run ReviewRun, findings ReviewFindings) contextRound {
	t.Helper()
	run.LaunchStatus, run.ExecutionStatus = "started", "ok"
	run, err := FinalizeReviewRun(root, run, structuredReport(findings))
	testassert.NoErr(t, err)
	testassert.Eq(t, run.ExecutionStatus, "ok", run.FailureReason)
	run = publishRun(t, root, run.RunID)
	items := map[string][]string{}
	for _, item := range findings.all() {
		items[item.ID] = []string{id}
	}
	assignGate(t, root, run, items)
	return contextRound{run: run, findings: findings}
}

func runContextRound(t *testing.T, root, id, name, role, commit string, previous *contextRound, findings ReviewFindings) contextRound {
	t.Helper()
	run, _, err := PrepareReviewRun(root, contextRoundInput(id, name, role, commit, previous), nil, contextAdvance(id, commit, previous), contextOriginals(t, root, previous), "test")
	testassert.NoErr(t, err)
	return completeContextRound(t, root, id, run, findings)
}

func contextRecord(t *testing.T, root, id string, round contextRound, item ReviewFinding, d ReviewDisposition) {
	t.Helper()
	d.RunID, d.BatchID, d.FindingID, d.TaskID = round.run.RunID, round.run.BatchID, item.ID, id
	d.Author, d.ReportHash, d.Original = "codex", round.run.Hashes["report.md"], item.Text
	testassert.NoErr(t, SubmitReviewDisposition(root, d, transactionSnapshot(t, root, id).Revision))
}

func contextFindings(round int) ReviewFindings {
	f := emptyFindings()
	for i := range 6 {
		item := ReviewFinding{
			ID: fmt.Sprintf("PMQA-%d%d", round, i), Tier: "medium",
			Text:     fmt.Sprintf("第%d轮发现%d：%s尾部标记%d%d", round, i, strings.Repeat("保存路径在普通使用下丢失用户输入。", 12), round, i),
			Evidence: strings.Repeat("internal/board/example.go:120 Observed. ", 4),
		}
		if i < 4 {
			f.Findings = append(f.Findings, item)
		} else {
			item.Tier = "low"
			f.NonBlocking = append(f.NonBlocking, item)
		}
	}
	return f
}

func recordContextRound(t *testing.T, root, id string, round contextRound) {
	t.Helper()
	prefix := round.run.RunID
	long := strings.Repeat("核对了源码与测试记录。", 12)
	gate := round.findings.Findings
	for i, item := range gate[:3] {
		record := fmt.Sprintf("%s-confirmed-%d", prefix, i)
		contextRecord(t, root, id, round, item, ReviewDisposition{RecordID: record, Status: "confirmed", Basis: prefix + " superseded basis " + long})
		contextRecord(t, root, id, round, item, ReviewDisposition{RecordID: fmt.Sprintf("%s-fixed-%d", prefix, i), PreviousRecordID: record, Status: "fixed", FixCommit: sha("c"), Verification: prefix + " verification " + long, Basis: prefix + " fixed basis " + long})
	}
	contextRecord(t, root, id, round, gate[3], ReviewDisposition{RecordID: prefix + "-rejected", Status: "rejected", Ground: DispositionGroundScope, Basis: prefix + " rejected basis"})
	for i, item := range round.findings.NonBlocking {
		contextRecord(t, root, id, round, item, ReviewDisposition{RecordID: fmt.Sprintf("%s-deferred-%d", prefix, i), Status: "deferred", Basis: prefix + " deferred basis " + long})
	}
}

func contextSections(t *testing.T, data []byte) (report string, prior, index []map[string]any) {
	t.Helper()
	_, rest, ok := strings.Cut(string(data), "\nPrior report (verbatim):\n")
	testassert.True(t, ok)
	report, rest, ok = strings.Cut(rest, "\nAuthor dispositions of the prior run (latest record per finding):\n")
	testassert.True(t, ok)
	priorText, indexText, indexed := strings.Cut(rest, "\nEarlier findings of this role in the batch (index):\n")
	testassert.NoErr(t, DecodeReviewJSON([]byte(priorText), &prior))
	if indexed {
		testassert.NoErr(t, DecodeReviewJSON([]byte(indexText), &index))
	}
	return report, prior, index
}

func entryKeys(entry map[string]any) string { return strings.Join(sortedKeys(entry), ",") }

func TestIncrementalContextKeepsPriorRoundAndIndexesEarlierRounds(t *testing.T) {
	t.Parallel()
	root, id, _ := seedGateBoard(t, "trimmed", map[string]string{"PMQA": "required", "Security": "required"})
	first := runContextRound(t, root, id, "zz-first", "PMQA", sha("b"), nil, contextFindings(1))
	recordContextRound(t, root, id, first)
	security := runContextRound(t, root, id, "security", "Security", sha("b"), nil, findingsWith(nil, ReviewFinding{ID: "Security-01", Tier: "low", Text: "foreign role text", Evidence: "a.go:1"}))
	contextRecord(t, root, id, security, security.findings.NonBlocking[0], ReviewDisposition{RecordID: "security-deferred", Status: "deferred", Basis: "foreign role basis"})
	parallel := runContextRound(t, root, id, "aa-parallel", "PMQA", sha("b"), nil, findingsWith(nil, ReviewFinding{ID: "PMQA-90", Tier: "low", Text: "short", Evidence: "a.go:1"}))
	contextRecord(t, root, id, parallel, parallel.findings.NonBlocking[0], ReviewDisposition{RecordID: "parallel-deferred", Status: "deferred", Basis: "parallel basis"})
	retired := finalizedAbandonable(t, root, id)

	only, err := ReviewIncrementalContext(root, first.run.RunID)
	testassert.NoErr(t, err)
	_, _, index := contextSections(t, only)
	testassert.Eq(t, len(index), 1, "only the parallel run precedes a second round")

	second := runContextRound(t, root, id, "mm-second", "PMQA", sha("c"), &first, contextFindings(2))
	recordContextRound(t, root, id, second)
	third := runContextRound(t, root, id, "cc-third", "PMQA", sha("d"), &second, contextFindings(3))
	recordContextRound(t, root, id, third)

	data, err := ReviewIncrementalContext(root, third.run.RunID)
	testassert.NoErr(t, err)
	original, err := ReadReviewOriginal(root, third.run.RunID, "report.md")
	testassert.NoErr(t, err)
	report, prior, index := contextSections(t, data)
	testassert.Eq(t, report, string(original))
	testassert.Eq(t, bytes.Count(data, original), 1)

	items := third.findings.all()
	testassert.Eq(t, len(prior), len(items))
	wantStatus := []string{"fixed", "fixed", "fixed", "rejected", "deferred", "deferred"}
	wantKeys := map[string]string{
		"fixed":    "basis,finding_id,fix_commit,status,verification",
		"rejected": "basis,finding_id,ground,status",
		"deferred": "basis,finding_id,status",
	}
	for i, entry := range prior {
		testassert.Eq(t, entry["finding_id"], any(items[i].ID))
		testassert.Eq(t, entry["status"], any(wantStatus[i]))
		testassert.Eq(t, entryKeys(entry), wantKeys[wantStatus[i]])
	}

	var order []string
	texts := map[string]string{}
	for _, round := range []contextRound{second, first, parallel} {
		for _, item := range round.findings.all() {
			key := round.run.RunID + "/" + item.ID
			order = append(order, key)
			texts[key] = item.Text
		}
	}
	testassert.Eq(t, len(index), len(order))
	wantIndexKeys := map[string]string{
		"fixed":    "finding_id,fix_commit,run_id,status,text",
		"rejected": "basis,finding_id,ground,run_id,status,text",
		"deferred": "finding_id,run_id,status,text",
	}
	for i, entry := range index {
		key := fmt.Sprintf("%s/%s", entry["run_id"], entry["finding_id"])
		testassert.Eq(t, key, order[i])
		testassert.Eq(t, entryKeys(entry), wantIndexKeys[entry["status"].(string)])
		full := []rune(texts[key])
		testassert.Eq(t, entry["text"], any(string(full[:min(160, len(full))])))
	}

	for _, absent := range []string{"superseded basis", "foreign role", "Security-01", retired, "\"batch\"", "\"runs\"", "\"assignment\"", "report_hash", "\"original\""} {
		testassert.NotContains(t, string(data), absent)
	}
	legacy := legacyIncrementalContext(t, root, third.run.RunID)
	t.Logf("incremental context bytes: new %d, old %d", len(data), len(legacy))
	testassert.True(t, 2*len(data) <= len(legacy), "new %d bytes, old %d bytes", len(data), len(legacy))
}

func finalizedAbandonable(t *testing.T, root, id string) string {
	t.Helper()
	const name = "retired-run"
	run, _, err := PrepareReviewRun(root, contextRoundInput(id, name, "PMQA", sha("b"), nil), nil, nil, archiveOriginals(), "test")
	testassert.NoErr(t, err)
	run.LaunchStatus, run.ExecutionStatus = "started", "ok"
	testassert.NoErr(t, testassert.ErrOf(FinalizeReviewRun(root, run, structuredReport(findingsWith(nil, ReviewFinding{ID: "PMQA-80", Tier: "low", Text: "retired text", Evidence: "a.go:1"})))))
	testassert.NoErr(t, AbandonReviewRunWithTransaction(root, ReviewAbandonRequest{RunID: name, Decision: "user decision", Reason: "writer lost"}))
	return name
}

func TestIncrementalContextCarriesWaiver(t *testing.T) {
	t.Parallel()
	root, id, _ := seedGateBoard(t, "waived", map[string]string{"PMQA": "required", "Security": "required"})
	item := ReviewFinding{ID: "Security-01", Tier: "medium", Text: "Retained risk", Evidence: "a.go:1"}
	round := runContextRound(t, root, id, "security", "Security", sha("b"), nil, findingsWith([]ReviewFinding{item}))
	contextRecord(t, root, id, round, item, ReviewDisposition{RecordID: "waiver", Status: "waived", Basis: "bounded impact", Waiver: &ReviewWaiver{Policy: "accepted-risk", Decision: "executor decision"}})
	data, err := ReviewIncrementalContext(root, round.run.RunID)
	testassert.NoErr(t, err)
	_, prior, _ := contextSections(t, data)
	testassert.Eq(t, len(prior), 1)
	testassert.Eq(t, entryKeys(prior[0]), "basis,finding_id,status,waiver")

	next := runContextRound(t, root, id, "security-next", "Security", sha("c"), &round, emptyFindings())
	data, err = ReviewIncrementalContext(root, next.run.RunID)
	testassert.NoErr(t, err)
	_, _, index := contextSections(t, data)
	testassert.Eq(t, len(index), 1)
	testassert.Eq(t, index[0]["basis"], any("bounded impact"))
}

func TestRunWithLegacyIncrementalContextStaysUsable(t *testing.T) {
	t.Parallel()
	root, id, _ := seedGateBoard(t, "legacy-context", archiveRequirements())
	first := runContextRound(t, root, id, "first", "PMQA", sha("b"), nil, contextFindings(1))
	recordContextRound(t, root, id, first)
	stored := MergeReviewContext(legacyIncrementalContext(t, root, first.run.RunID), "caller supplement")
	input := contextRoundInput(id, "second", "PMQA", sha("c"), &first)
	advance := contextAdvance(id, sha("c"), &first)
	run, _, err := PrepareReviewRun(root, input, nil, advance, contextOriginals(t, root, &first), "test")
	testassert.NoErr(t, err)
	run.InputHashes["review-context.md"] = ReviewDigest(stored)
	testassert.NoErr(t, WithTransaction(root, reviewScope([]string{id}, false), func(tx *Transaction) error {
		if e := tx.putGroupBytes(reviewControlGroup, "runs/second/inputs/review-context.md", stored); e != nil {
			return e
		}
		return tx.PutGroup(reviewControlGroup, reviewRunName("second"), reviewJSON(run))
	}))
	second := completeContextRound(t, root, id, run, emptyFindings())

	read := func() []byte {
		data, err := storeRead(root, func(r *ReadTx) ([]byte, error) { return r.ReadReviewInputFull("second", "review-context.md") })
		return testassert.Must(t, data, err)
	}
	frozen := read()
	testassert.Eq(t, string(frozen), string(stored))
	source, supplement, err := SplitReviewContext(frozen)
	testassert.NoErr(t, err)
	testassert.Eq(t, supplement, "caller supplement")
	testassert.Contains(t, string(source), "Current batch disposition (tool generated):")

	originals := archiveOriginals()
	originals["review-context.md"] = frozen
	retried, fresh, err := PrepareReviewRun(root, input, nil, advance, originals, "test")
	testassert.NoErr(t, err)
	testassert.False(t, fresh, "retry created another run")
	testassert.Eq(t, reviewJSON(retried), reviewJSON(second.run))

	testassert.NoErr(t, testassert.ErrOf(gateClose(t, root, map[string]ReviewRoleConclusion{"PMQA": passRole(second.run)})))
	problems, err := CheckReviewEvidence(root, []string{id})
	testassert.NoErr(t, err)
	testassert.Eq(t, len(problems), 0, problems)
	code, stdout, stderr, err := CheckBoard(root, []string{id}, true)
	testassert.NoErr(t, err)
	testassert.Eq(t, code, 0, "%s %v", stdout, stderr)

	testassert.Eq(t, string(read()), string(stored))
	copied, err := ReadReviewOriginal(root, "second", "review-context.md")
	testassert.NoErr(t, err)
	testassert.Eq(t, string(copied), string(stored))
}
