package board

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/testassert"
)

func gatePlan(t *testing.T, root string, ids []string, requirements map[string]string) ReviewPlan {
	t.Helper()
	p := ReviewPlan{Schema: 1, Sealed: true, PlanID: "plan-" + ids[0], Author: "coordinator", Basis: "测试契约明确指定适用角色", CWD: "/repo", ReportLanguage: "en", TaskIDs: ids, Batches: []ReviewPlanBatch{{BatchID: "batch", TaskIDs: ids, Base: strings.Repeat("a", 40), TargetCommit: strings.Repeat("b", 40), Requirements: requirements}}}
	testassert.NoErr(t, CreateReviewPlan(root, p))
	return p
}

func historicalPlan(t *testing.T, root string, ids []string, requirements map[string]string) ReviewPlan {
	t.Helper()
	return historicalPlanWithSeal(t, root, ids, requirements, true)
}

func historicalPlanWithSeal(t *testing.T, root string, ids []string, requirements map[string]string, sealed bool) ReviewPlan {
	t.Helper()
	p := ReviewPlan{Schema: 1, Sealed: sealed, PlanID: "plan-" + ids[0], Author: "coordinator", Basis: "historical four-role fixture", CWD: "/repo", ReportLanguage: "en", TaskIDs: ids, Batches: []ReviewPlanBatch{{BatchID: "batch", TaskIDs: ids, Base: strings.Repeat("a", 40), TargetCommit: strings.Repeat("b", 40), Requirements: requirements}}}
	testassert.NoErr(t, createReviewPlan(root, p, false, nil))
	return p
}
func noReviewRequirements() map[string]string {
	return map[string]string{
		"PMQA":     "N/A: fixture; lifecycle-only contract",
		"Security": "N/A: fixture; no security review",
	}
}

func historicalFourRoleRequirements() map[string]string {
	return map[string]string{
		"PM":     "N/A: fixture; lifecycle-only contract",
		"QA":     "N/A: fixture; lifecycle-only contract",
		"CSA":    "N/A: fixture; no security review",
		"Hacker": "N/A: fixture; no external surface",
	}
}
func gateClose(t *testing.T, root string, roles map[string]ReviewRoleConclusion) (ReviewClosure, error) {
	t.Helper()
	v, err := ReadReviewBatchView(root, "batch")
	if err != nil {
		return ReviewClosure{}, err
	}
	r := ReviewCloseRequest{BatchID: "batch", ExpectedRevision: v.Batch.Revision, ViewHash: ReviewViewDigest(v), Author: "coordinator", Roles: roles}
	edges, _, err := ReviewClosureEdges(v, r)
	if err != nil {
		return ReviewClosure{}, err
	}
	return CloseReviewBatch(root, r, ReviewGitEvidence{CWD: "/repo", Head: v.Batch.TargetCommit, VerifiedAt: time.Now().UTC().Format(time.RFC3339Nano), Edges: edges})
}

// Lifecycle tests use an explicit, machine-readable N/A plan. This helper does
// not run Git and is only a fixture for the board's pure structural contract.
func exemptReviewFixture(t *testing.T, root, id string) {
	t.Helper()
	p := ReviewPlan{Schema: 1, Sealed: true, PlanID: "exempt-" + id, Author: "fixture", Basis: "lifecycle-only test", CWD: "/repo", ReportLanguage: "en", TaskIDs: []string{id}, Batches: []ReviewPlanBatch{{BatchID: "exempt-" + id, TaskIDs: []string{id}, Base: strings.Repeat("a", 40), TargetCommit: strings.Repeat("b", 40), Requirements: noReviewRequirements()}}}
	testassert.NoErr(t, CreateReviewPlan(root, p))
	v, err := ReadReviewBatchView(root, p.Batches[0].BatchID)
	testassert.NoErr(t, err)
	r := ReviewCloseRequest{BatchID: v.Batch.BatchID, ExpectedRevision: v.Batch.Revision, ViewHash: ReviewViewDigest(v), Author: "fixture", Roles: map[string]ReviewRoleConclusion{}}
	edges, _, err := ReviewClosureEdges(v, r)
	testassert.NoErr(t, err)
	testassert.NoErr(t, testassert.ErrOf(CloseReviewBatch(root, r, ReviewGitEvidence{CWD: "/repo", Head: v.Batch.TargetCommit, VerifiedAt: time.Now().UTC().Format(time.RFC3339Nano), Edges: edges})))
}

func gateCard(t *testing.T, root, slug string) string {
	t.Helper()
	id := archiveCard(t, root, slug)
	s := transactionSnapshot(t, root, id)
	text, err := setMetadata(s.Text, FieldOwner, "codex")
	testassert.NoErr(t, err)
	testassert.NoErr(t, WithTransaction(root, LockScope{Tasks: []string{id}}, func(tx *Transaction) error { return tx.Put(id, "spec.md", text) }))
	return id
}
func structuredReport(f ReviewFindings) []byte {
	return []byte("分析中的 QA-999 不是条目。\n```kander-findings\n" + reviewJSON(f) + "```\n")
}
func gateRun(t *testing.T, root string, input ReviewInput, f ReviewFindings) ReviewRun {
	t.Helper()
	run, _, err := PrepareReviewRun(root, input, nil, nil, archiveOriginals(), "test")
	testassert.NoErr(t, err)
	run.LaunchStatus = "started"
	run.ExecutionStatus = "ok"
	run, err = FinalizeReviewRun(root, run, structuredReport(f))
	testassert.NoErr(t, err)
	return publishRun(t, root, run.RunID)
}
func assignGate(t *testing.T, root string, run ReviewRun, items map[string][]string) {
	t.Helper()
	testassert.NoErr(t, AssignReviewFindings(root, ReviewAssignment{RunID: run.RunID, BatchID: run.BatchID, Author: "coordinator", Basis: "按任务范围明确归属", Items: items}))
}
func emptyFindings() ReviewFindings {
	return ReviewFindings{Findings: []ReviewFinding{}, NonBlocking: []ReviewFinding{}}
}
func gateRecord(t *testing.T, root string, run ReviewRun, id string, f ReviewFinding, status string) ReviewDisposition {
	t.Helper()
	d := ReviewDisposition{RecordID: "record-" + id, RunID: run.RunID, FindingID: f.ID, BatchID: run.BatchID, TaskID: id, Author: "codex", ReportHash: run.Hashes["report.md"], Original: f.Text, Status: status, Basis: "原目标提交源代码与测试记录已逐项验证"}
	s := transactionSnapshot(t, root, id)
	testassert.NoErr(t, SubmitReviewDisposition(root, d, s.Revision))
	return d
}
func passRole(run ReviewRun) ReviewRoleConclusion {
	return ReviewRoleConclusion{RunID: run.RunID, PassedAt: run.Commit, Basis: "已独立核查所有结论及跨角色修复范围"}
}
func TestReviewMissingPlanCannotComplete(t *testing.T) {
	root := tempBoard(t)
	id := gateCard(t, root, "no-plan")
	s := transactionSnapshot(t, root, id)
	updateSnapshot(t, root, s, strings.Replace(s.Text, "## SUMMARY\n\n<FILL_IN>", "## SUMMARY\n\n完成", 1))
	s = transactionSnapshot(t, root, id)
	testassert.ErrContains(t, testassert.ErrOf(MoveWithOptions(s.Entry, root, "done", MoveOptions{Result: "completed"})), "plan required", "missing plan passed")
	p, err := ReviewTaskProgress(root, id)
	testassert.False(t, err != nil || p.Status != "requirements-needed", "%+v %v", p, err)
}
func TestReviewMissingAndFailedRequiredRoles(t *testing.T) {
	for _, failed := range []bool{false, true} {
		t.Run(map[bool]string{false: "never-run", true: "all-failed"}[failed], func(t *testing.T) {
			root := tempBoard(t)
			id := gateCard(t, root, "required")
			gatePlan(t, root, []string{id}, archiveRequirements())
			if failed {
				input := archiveInput([]string{id}, "failed-pm", "PMQA")
				run, _, err := PrepareReviewRun(root, input, nil, nil, archiveOriginals(), "test")
				testassert.NoErr(t, err)
				run.ExecutionStatus = "failed"
				run.LaunchStatus = "started"
				run.ExitCode = 1
				run.FailureReason = "failed fixture"
				testassert.NoErr(t, testassert.ErrOf(FinalizeReviewRun(root, run, nil)))
				publishRun(t, root, run.RunID)
			}
			testassert.Err(t, testassert.ErrOf(gateClose(t, root, map[string]ReviewRoleConclusion{})), "missing roles closed")
			p, err := ReviewTaskProgress(root, id)
			testassert.False(t, err != nil || p.Status != "pending", "valid in-progress state: %+v %v", p, err)
		})
	}
}
func TestStructuredFindingsRejectMissingDuplicateAndProseIDs(t *testing.T) {
	good := emptyFindings()
	f, err := ParseReviewFindings(structuredReport(good))
	testassert.False(t, err != nil || len(f.all()) != 0, "prose ID inferred: %+v %v", f, err)
	for _, report := range []string{"PASS QA-01", "```kander-findings\n{}\n```", "```kander-findings\n{\"FINDINGS\":[],\"NON_BLOCKING\":null}\n```", "```kander-findings\n{\"FINDINGS\":[],\"NON_BLOCKING\":[],\"extra\":1}\n```"} {
		if _, err = ParseReviewFindings([]byte(report)); err == nil {
			t.Fatalf("invalid passed: %s", report)
		}
	}
	item := ReviewFinding{ID: "QA-01", Tier: "medium", Text: "缺陷", Evidence: "x.go:1"}
	good.Findings = []ReviewFinding{item, item}
	testassert.Err(t, testassert.ErrOf(ParseReviewFindings(structuredReport(good))), "duplicate ID passed")
}
func TestSharedFindingRequiresEachAuthorAndNoFindingMemberNeedsNoRecord(t *testing.T) {
	root := tempBoard(t)
	a := gateCard(t, root, "author-a")
	b := gateCard(t, root, "author-b")
	c := gateCard(t, root, "no-findings")
	ids := []string{a, b, c}
	gatePlan(t, root, ids, archiveRequirements())
	f := ReviewFinding{ID: "PM-01", Tier: "medium", Text: "共同问题", Evidence: "x.go:10"}
	findings := emptyFindings()
	findings.Findings = []ReviewFinding{f}
	pm := gateRun(t, root, archiveInput(ids, "pm", "PMQA"), findings)
	assignGate(t, root, pm, map[string][]string{f.ID: {a, b}})
	gateRecord(t, root, pm, a, f, "rejected")
	testassert.Err(t, testassert.ErrOf(ReadReviewBatchView(root, "batch")), "missing cross-card author passed")
	pending := gateRecord(t, root, pm, b, f, "confirmed")
	view, err := ReadReviewBatchView(root, "batch")
	testassert.NoErr(t, err)
	versions := map[string]uint64{}
	for _, id := range ids {
		versions[id] = transactionSnapshot(t, root, id).Revision
	}
	req := ReviewCloseRequest{BatchID: "batch", ExpectedRevision: view.Batch.Revision, ViewHash: ReviewViewDigest(view),
		Author: "coordinator", Roles: map[string]ReviewRoleConclusion{"PMQA": passRole(pm)}}
	gitEvidence := ReviewGitEvidence{CWD: pm.CWD, Head: pm.Commit, VerifiedAt: time.Now().UTC().Format(time.RFC3339Nano),
		Edges: []ReviewGitEdge{{pm.Base, pm.Commit}, {pm.Commit, pm.Commit}}}
	testassert.ErrContains(t, testassert.ErrOf(CloseReviewBatch(root, req, gitEvidence)), "unresolved must-fix: "+pm.RunID+"/"+f.ID, "another author's settled record hid the pending finding")
	for id, revision := range versions {
		if got := transactionSnapshot(t, root, id).Revision; got != revision {
			t.Fatalf("refused closure changed %s revision from %d to %d", id, revision, got)
		}
	}
	pending.PreviousRecordID, pending.RecordID = pending.RecordID, "reassess-"+b
	pending.Status, pending.Basis = "rejected", "Rechecked the referenced code and reproduced the expected behavior"
	testassert.NoErr(t, SubmitReviewDisposition(root, pending, versions[b]))
	before := transactionSnapshot(t, root, c)
	closed, err := gateClose(t, root, map[string]ReviewRoleConclusion{"PMQA": passRole(pm)})
	testassert.NoErr(t, err)
	after := transactionSnapshot(t, root, c)
	testassert.False(t, after.Entry.State != before.Entry.State || closed.RoleStatuses["PMQA"] != "PASS", "no-finding card dispatched or wrong result: %+v", closed)
	for _, id := range ids {
		p, e := ReviewTaskProgress(root, id)
		testassert.False(t, e != nil || p.Status != "closed", "%+v %v", p, e)
	}
	// Removing a member's closure must fail even when checking another member.
	testassert.NoErr(t, os.Remove(filepath.Join(after.Entry.Path, "reviews", "batches", "batch", "closed.json")))
	testassert.Err(t, testassert.ErrOf(ReviewTaskProgress(root, a)), "partial closure publication passed")
}
func TestDispositionOwnershipIdentityAndImmutableOriginal(t *testing.T) {
	root := tempBoard(t)
	id := gateCard(t, root, "owner")
	other := gateCard(t, root, "other")
	ids := []string{id, other}
	gatePlan(t, root, ids, archiveRequirements())
	f := ReviewFinding{ID: "PM-01", Tier: "medium", Text: "原文", Evidence: "x:1"}
	findings := emptyFindings()
	findings.Findings = []ReviewFinding{f}
	run := gateRun(t, root, archiveInput(ids, "pm", "PMQA"), findings)
	assignGate(t, root, run, map[string][]string{f.ID: {id}})
	d := ReviewDisposition{RecordID: "one", RunID: run.RunID, FindingID: f.ID, BatchID: run.BatchID, TaskID: id, Author: "codex", ReportHash: run.Hashes["report.md"], Original: f.Text, Status: "rejected", Basis: "具体代码与契约证据"}
	for name, mutate := range map[string]func(*ReviewDisposition){"author": func(d *ReviewDisposition) { d.Author = "coordinator" }, "card": func(d *ReviewDisposition) { d.TaskID = other }, "round": func(d *ReviewDisposition) { d.FindingID = "PM-OLD" }, "original": func(d *ReviewDisposition) { d.Original = "改写" }, "empty-basis": func(d *ReviewDisposition) { d.Basis = "" }, "delegated": func(d *ReviewDisposition) { d.Status = "delegated" }, "pm-waiver": func(d *ReviewDisposition) {
		d.Status = "waived"
		d.Waiver = &ReviewWaiver{Policy: "accepted-risk", Decision: "用户决定"}
	}} {
		t.Run(name, func(t *testing.T) {
			bad := d
			mutate(&bad)
			s := transactionSnapshot(t, root, bad.TaskID)
			testassert.Err(t, SubmitReviewDisposition(root, bad, s.Revision), "invalid disposition accepted")
		})
	}
	s := transactionSnapshot(t, root, id)
	testassert.NoErr(t, SubmitReviewDisposition(root, d, s.Revision))
	original := transactionSnapshot(t, root, id)
	d.Basis = "覆盖作者结论"
	testassert.Err(t, SubmitReviewDisposition(root, d, original.Revision), "author original overwritten")
}
func TestMechanicalFixAndNonMechanicalRerunGate(t *testing.T) {
	for _, mechanical := range []bool{false, true} {
		t.Run(map[bool]string{false: "logic", true: "documentation"}[mechanical], func(t *testing.T) {
			root := tempBoard(t)
			id := gateCard(t, root, "mechanical")
			gatePlan(t, root, []string{id}, archiveRequirements())
			f := ReviewFinding{ID: "PM-01", Tier: "medium", Text: "缺陷", Evidence: "x:1"}
			findings := emptyFindings()
			findings.Findings = []ReviewFinding{f}
			run := gateRun(t, root, archiveInput([]string{id}, "pm", "PMQA"), findings)
			assignGate(t, root, run, map[string][]string{f.ID: {id}})
			d := ReviewDisposition{RecordID: "fix", RunID: run.RunID, FindingID: f.ID, BatchID: run.BatchID, TaskID: id, Author: "codex", ReportHash: run.Hashes["report.md"], Original: f.Text, Status: "fixed", Basis: "实际修复", FixCommit: strings.Repeat("c", 40), Verification: "逐句核对与引用检索"}
			if mechanical {
				d.Mechanical = "documentation"
			}
			s := transactionSnapshot(t, root, id)
			testassert.NoErr(t, SubmitReviewDisposition(root, d, s.Revision))
			testassert.NoErr(t, AdvanceReviewBatch(root, ReviewBatchAdvance{BatchID: "batch", ExpectedRevision: 1, Advance: ReviewAdvance{PreviousTarget: run.Commit, Target: d.FixCommit, Reason: "member fix", Deliveries: map[string]string{d.FixCommit: id}}}))
			conclusion := passRole(run)
			conclusion.PassedAt = d.FixCommit
			_, err := gateClose(t, root, map[string]ReviewRoleConclusion{"PMQA": conclusion})
			testassert.Err(t, err, "bare mechanical tag bypassed rerun")
			if mechanical {
				v, e := ReadReviewBatchView(root, "batch")
				testassert.Nil(t, e, e)
				r := ReviewCloseRequest{BatchID: "batch", ExpectedRevision: v.Batch.Revision, ViewHash: ReviewViewDigest(v), Author: "coordinator", Roles: map[string]ReviewRoleConclusion{"PMQA": conclusion}, Mechanical: []ReviewMechanicalAssessment{{RecordID: d.RecordID, Finding: FindingRef{RunID: d.RunID, FindingID: d.FindingID}, TaskID: id, Author: "coordinator", Category: "documentation", ReportedCategory: "", ReportHash: d.ReportHash, FixCommit: d.FixCommit, Basis: "Main agent independently classifies missing reviewer label", Facts: "Compared each changed sentence against implementation", Paths: []string{"README.md"}, DiffHash: strings.Repeat("d", 64)}}}
				edges, _, e := ReviewClosureEdges(v, r)
				testassert.Nil(t, e, e)
				claims, e := ReviewMechanicalClaims(v, r)
				checkMechanicalRejections(t, v, r, claims)
				testassert.Nil(t, e, e)
				if _, e = CloseReviewBatch(root, r, ReviewGitEvidence{CWD: "/repo", Head: d.FixCommit, Edges: edges, Mechanical: claims, VerifiedAt: time.Now().UTC().Format(time.RFC3339Nano)}); e != nil {
					t.Fatal(e)
				}
			}
		})
	}
}
func TestExplicitNAAndLegacyCompletedCard(t *testing.T) {
	root := tempBoard(t)
	id := gateCard(t, root, "exempt")
	exemptReviewFixture(t, root, id)
	p, err := ReviewTaskProgress(root, id)
	testassert.False(t, err != nil || p.Status != "closed", "%+v %v", p, err)
	legacy := gateCard(t, root, "legacy")
	testassert.NoErr(t, WithTransaction(root, LockScope{Tasks: []string{legacy}, ExclusiveBoard: true}, func(tx *Transaction) error { return tx.Relocate(legacy, "done") }))
	p, err = ReviewTaskProgress(root, legacy)
	testassert.False(t, err != nil || p.Status != "legacy-untracked", "%+v %v", p, err)
}
func TestLegacyMappingRequiresOriginalLocations(t *testing.T) {
	root := tempBoard(t)
	id := gateCard(t, root, "legacy-map")
	run := finalizedRun(t, root, archiveInput([]string{id}, "old", "PMQA"))
	publishRun(t, root, run.RunID)
	m := LegacyFindingMap{RunID: run.RunID, ReportHash: run.Hashes["report.md"], Author: "human", Basis: "完整逐行人工映射", Complete: true, Findings: emptyFindings()}
	testassert.Err(t, MapLegacyReview(root, m), "empty legacy map accepted")
	m.Findings.NonBlocking = []ReviewFinding{{ID: "OLD-01", Tier: "suggest", Text: "PASS", Evidence: "report.md:1"}}
	m.Locations = []LegacyFindingLocation{{FindingID: "OLD-01", StartLine: 1, EndLine: 1, Quote: "wrong"}}
	testassert.Err(t, MapLegacyReview(root, m), "false original location accepted")
	m.Locations[0].Quote = "PASS"
	m.Findings.NonBlocking[0].Lineage = &FindingRef{RunID: "absent", FindingID: "OLD-00"}
	testassert.Err(t, MapLegacyReview(root, m), "invalid lineage mapping published")
	m.Findings.NonBlocking[0].Lineage = nil
	testassert.NoErr(t, MapLegacyReview(root, m))
	bytes, err := ReadReviewOriginal(root, run.RunID, "report.md")
	testassert.False(t, err != nil || string(bytes) != "PASS\n", "original changed %q %v", bytes, err)
}
func TestPlanExtensionUsesClosedCommitNotArbitraryRolePass(t *testing.T) {
	root := tempBoard(t)
	id := gateCard(t, root, "chain-open")
	p := ReviewPlan{Schema: 1, PlanID: "open", Author: "coordinator", Basis: "batch chain fixture", CWD: "/repo", ReportLanguage: "en", TaskIDs: []string{id}, Batches: []ReviewPlanBatch{{BatchID: "batch", TaskIDs: []string{id}, Base: strings.Repeat("a", 40), TargetCommit: strings.Repeat("b", 40), Requirements: noReviewRequirements()}}}
	testassert.NoErr(t, CreateReviewPlan(root, p))
	next := ReviewPlanBatch{BatchID: "second", PreviousBatchID: "batch", TaskIDs: []string{id}, Base: strings.Repeat("b", 40), TargetCommit: strings.Repeat("c", 40), Requirements: noReviewRequirements()}
	x := ReviewPlanExtension{PlanID: p.PlanID, ExpectedRevision: 1, Batch: &next, Seal: true, Author: "coordinator", Basis: "下一批交付"}
	testassert.Err(t, ExtendReviewPlan(root, x), "unclosed predecessor accepted")
	testassert.NoErr(t, testassert.ErrOf(gateClose(t, root, map[string]ReviewRoleConclusion{})))
	next.Base = strings.Repeat("a", 40)
	testassert.Err(t, ExtendReviewPlan(root, x), "old role/base commit accepted")
	next.Base = strings.Repeat("b", 40)
	testassert.NoErr(t, ExtendReviewPlan(root, x))
	progress, err := ReviewTaskProgress(root, id)
	testassert.False(t, err != nil || !reflect.DeepEqual(progress.Pending, []string{"second"}), "%+v %v", progress, err)
}
func TestReviewJSONRoundTrip(t *testing.T) {
	// Unknown fields cannot silently become an empty disposition or plan.
	var d ReviewDisposition
	testassert.NotNil(t, DecodeReviewJSON([]byte(`{"status":"rejected","unknown":1}`), &d), "unknown field ignored")
	b, _ := json.Marshal(emptyFindings())
	var f ReviewFindings
	testassert.NoErr(t, DecodeReviewJSON(b, &f))
}

func TestDuplicateJSONKeysCannotEraseFindings(t *testing.T) {
	report := []byte("```kander-findings\n{\"FINDINGS\":[{\"id\":\"PM-01\",\"tier\":\"medium\",\"text\":\"bug\",\"evidence\":\"x:1\"}],\"FINDINGS\":[],\"NON_BLOCKING\":[]}\n```")
	testassert.Err(t, testassert.ErrOf(ParseReviewFindings(report)), "duplicate key erased a finding")
}
func TestPlanCannotHideUnplannedRunsOrDeletedPointer(t *testing.T) {
	root := tempBoard(t)
	id := gateCard(t, root, "unplanned")
	run := finalizedRun(t, root, archiveInput([]string{id}, "unplanned", "PMQA"))
	publishRun(t, root, run.RunID)
	p := ReviewPlan{Schema: 1, Sealed: true, PlanID: "exempt-" + id, Author: "fixture", Basis: "fixture", CWD: "/repo", ReportLanguage: "en", TaskIDs: []string{id}, Batches: []ReviewPlanBatch{{BatchID: "exempt-" + id, TaskIDs: []string{id}, Base: run.Base, TargetCommit: run.Commit, Requirements: noReviewRequirements()}}}
	testassert.ErrContains(t, CreateReviewPlan(root, p), "unplanned execution batch: "+run.BatchID, "N/A plan hid existing unplanned runs")

	root = tempBoard(t)
	id = gateCard(t, root, "pointer")
	exemptReviewFixture(t, root, id)
	testassert.NoErr(t, os.Remove(control(root, "groups", reviewControlGroup, "task-plans", id+".json")))
	testassert.Err(t, testassert.ErrOf(ReviewTaskProgress(root, id)), "deleted plan pointer became legacy")
}
func TestConcurrentDispositionAppendUsesRevisionAndPreservesOriginals(t *testing.T) {
	root := tempBoard(t)
	id := gateCard(t, root, "concurrent-disposition")
	gatePlan(t, root, []string{id}, archiveRequirements())
	f := ReviewFinding{ID: "PM-01", Tier: "medium", Text: "原始发现", Evidence: "x:1"}
	findings := emptyFindings()
	findings.Findings = []ReviewFinding{f}
	run := gateRun(t, root, archiveInput([]string{id}, "pm", "PMQA"), findings)
	assignGate(t, root, run, map[string][]string{f.ID: {id}})
	s := transactionSnapshot(t, root, id)
	d := ReviewDisposition{RunID: run.RunID, BatchID: run.BatchID, FindingID: f.ID, TaskID: id, Author: "codex", ReportHash: run.Hashes["report.md"], Original: f.Text, Status: "rejected", Basis: "具体触发条件经复核不成立"}
	results := make(chan error, 2)
	for _, record := range []string{"first", "second"} {
		go func(record string) {
			copy := d
			copy.RecordID = record
			results <- SubmitReviewDisposition(root, copy, s.Revision)
		}(record)
	}
	count := 0
	for i := 0; i < 2; i++ {
		if <-results == nil {
			count++
		}
	}
	testassert.Eq(t, count, 1, "CAS winners=%d", count)
	view, err := ReadReviewBatchView(root, "batch")
	testassert.NoErr(t, err)
	testassert.Eq(t, len(view.Runs[0].Records), 1, "lost or duplicate author records")
}

func TestFailedRunRequiresExplicitSuccessfulReplacement(t *testing.T) {
	root := tempBoard(t)
	id := gateCard(t, root, "failed-replaced")
	gatePlan(t, root, []string{id}, archiveRequirements())
	input := archiveInput([]string{id}, "failed", "PMQA")
	run, _, err := PrepareReviewRun(root, input, nil, nil, archiveOriginals(), "test")
	testassert.NoErr(t, err)
	run.ExecutionStatus = "failed"
	run.LaunchStatus = "started"
	run.ExitCode = 1
	run.FailureReason = "失败原件"
	testassert.NoErr(t, testassert.ErrOf(FinalizeReviewRun(root, run, nil)))
	publishRun(t, root, run.RunID)
	success := gateRun(t, root, archiveInput([]string{id}, "replacement", "PMQA"), emptyFindings())
	assignGate(t, root, success, map[string][]string{})
	view, err := ReadReviewBatchView(root, "batch")
	testassert.NoErr(t, err)
	r := ReviewCloseRequest{BatchID: "batch", ExpectedRevision: view.Batch.Revision, ViewHash: ReviewViewDigest(view), Author: "coordinator", Roles: map[string]ReviewRoleConclusion{"PMQA": passRole(success)}}
	testassert.Err(t, testassert.ErrOf3(ReviewClosureEdges(view, r)), "failed run silently ignored")
	r.ResolvedFailures = map[string]string{"failed": "replacement"}
	testassert.NoErr(t, testassert.ErrOf3(ReviewClosureEdges(view, r)))
}
func TestSecurityWaiverPreservesNonPassStatus(t *testing.T) {
	root := tempBoard(t)
	id := gateCard(t, root, "security-waiver")
	requirements := noReviewRequirements()
	requirements["Security"] = "required"
	gatePlan(t, root, []string{id}, requirements)
	f := ReviewFinding{ID: "Security-01", Tier: "high", Text: "已证实的安全问题", Evidence: "x:1"}
	findings := emptyFindings()
	findings.Findings = []ReviewFinding{f}
	run := gateRun(t, root, archiveInput([]string{id}, "security", "Security"), findings)
	assignGate(t, root, run, map[string][]string{f.ID: {id}})
	d := ReviewDisposition{RecordID: "accepted-risk", RunID: run.RunID, BatchID: run.BatchID, FindingID: f.ID, TaskID: id, Author: "codex", ReportHash: run.Hashes["report.md"], Original: f.Text, Status: "waived", Basis: "已独立确认触发及影响", Waiver: &ReviewWaiver{Policy: "accepted-risk", Decision: "执行代理决定保留已记录的风险"}}
	s := transactionSnapshot(t, root, id)
	testassert.NoErr(t, SubmitReviewDisposition(root, d, s.Revision))
	c, err := gateClose(t, root, map[string]ReviewRoleConclusion{"Security": passRole(run)})
	testassert.False(t, err != nil || c.RoleStatuses["Security"] != "accepted-risk", "waiver became PASS %+v %v", c.RoleStatuses, err)
}

func TestHistoricalSecurityTimeoutCanReplayAndClose(t *testing.T) {
	root := tempBoard(t)
	id := gateCard(t, root, "historical-waiver")
	requirements := noReviewRequirements()
	requirements["Security"] = "required"
	gatePlan(t, root, []string{id}, requirements)
	f := ReviewFinding{ID: "Security-01", Tier: "medium", Text: "verified risk", Evidence: "x:1"}
	findings := emptyFindings()
	findings.Findings = []ReviewFinding{f}
	run := gateRun(t, root, archiveInput([]string{id}, "security", "Security"), findings)
	assignGate(t, root, run, map[string][]string{f.ID: {id}})
	const sentAt = "2025-01-02T12:00:00Z"
	const timeoutAt = "2025-01-02T12:15:00Z"
	d := ReviewDisposition{
		RecordID: "legacy-timeout", RunID: run.RunID, BatchID: run.BatchID, FindingID: f.ID,
		TaskID: id, Author: "codex", ReportHash: run.Hashes["report.md"], Original: f.Text,
		Status: "waived", Basis: "historical notice",
		Waiver: &ReviewWaiver{Policy: "timed-out", Decision: "notice delivered", SentAt: sentAt, TimeoutAt: timeoutAt},
	}
	revision := transactionSnapshot(t, root, id).Revision
	for _, tc := range []struct {
		name   string
		waiver ReviewWaiver
	}{
		{"timed-out", *d.Waiver},
		{"sent_at", ReviewWaiver{Policy: "accepted-risk", Decision: "retain the risk", SentAt: sentAt}},
		{"timeout_at", ReviewWaiver{Policy: "accepted-risk", Decision: "retain the risk", TimeoutAt: timeoutAt}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			candidate := d
			candidate.Waiver = &tc.waiver
			testassert.ErrContains(t, SubmitReviewDisposition(root, candidate, revision), "new waivers require accepted-risk and omit legacy timestamps", "unexpected waiver result")
		})
	}

	// Reconstruct the immutable originals written by an older version.
	d.RecordedAt = timeoutAt
	d.SubmittedRevision = revision
	err := WithTransaction(root, reviewScope(run.TaskIDs, false), func(tx *Transaction) error {
		var ledger dispositionLedger
		if _, err := readReviewJSON(tx, ledgerName(run.RunID), &ledger); err != nil {
			return err
		}
		ledger.Records = append(ledger.Records, d)
		if err := tx.Put(id, dispositionPath(d), reviewJSON(d)); err != nil {
			return err
		}
		return tx.PutGroup(reviewControlGroup, ledgerName(run.RunID), reviewJSON(ledger))
	})
	testassert.NoErr(t, err)
	revision = transactionSnapshot(t, root, id).Revision
	testassert.NoErr(t, SubmitReviewDisposition(root, d, revision), "replay of historical waiver")
	if got := transactionSnapshot(t, root, id).Revision; got != revision {
		t.Fatalf("replay changed the revision from %d to %d", revision, got)
	}
	c, err := gateClose(t, root, map[string]ReviewRoleConclusion{"Security": passRole(run)})
	testassert.False(t, err != nil || c.RoleStatuses["Security"] != "timed-out", "historical waiver: %+v %v", c.RoleStatuses, err)
}

func TestPartialRunPublicationCannotCloseEvenWithNoFindings(t *testing.T) {
	root := tempBoard(t)
	a := gateCard(t, root, "partial-a")
	b := gateCard(t, root, "partial-b")
	gatePlan(t, root, []string{a, b}, archiveRequirements())
	run := gateRun(t, root, archiveInput([]string{a, b}, "pm", "PMQA"), emptyFindings())
	assignGate(t, root, run, map[string][]string{})
	s := transactionSnapshot(t, root, b)
	testassert.NoErr(t, os.Remove(filepath.Join(s.Entry.Path, "reviews", run.RunID, "manifest.json")))
	testassert.Err(t, testassert.ErrOf(ReadReviewBatchView(root, "batch")), "partial archive accepted")
}

func TestIncrementalIDsRequireActualPredecessorLineage(t *testing.T) {
	root := tempBoard(t)
	id := gateCard(t, root, "lineage")
	gatePlan(t, root, []string{id}, archiveRequirements())
	f := ReviewFinding{ID: "PM-01", Tier: "medium", Text: "原始 finding", Evidence: "x:1"}
	findings := emptyFindings()
	findings.Findings = []ReviewFinding{f}
	first := gateRun(t, root, archiveInput([]string{id}, "first", "PMQA"), findings)
	input := archiveInput([]string{id}, "next", "PMQA")
	input.PreviousRunID = first.RunID
	input.ReviewedCommit = first.Commit
	input.Commit = strings.Repeat("c", 40)
	testassert.NoErr(t, AdvanceReviewBatch(root, ReviewBatchAdvance{BatchID: "batch", ExpectedRevision: 1, Advance: ReviewAdvance{PreviousTarget: first.Commit, Target: input.Commit, Reason: "fix", Deliveries: map[string]string{input.Commit: id}}}))
	next := gateRun(t, root, input, findings)
	testassert.Err(t, AssignReviewFindings(root, ReviewAssignment{RunID: next.RunID, BatchID: "batch", Author: "coordinator", Basis: "范围", Items: map[string][]string{f.ID: {id}}}), "reused unlinked ID accepted")
	testassert.NoErr(t, WithTransaction(root, reviewScope([]string{id}, true), func(tx *Transaction) error {
		f.Lineage = &FindingRef{RunID: "foreign", FindingID: "PM-01"}
		findings.Findings = []ReviewFinding{f}
		testassert.NotNil(t, validateFindingLineage(tx, next, findings), "cross-run lineage accepted")
		f.Lineage = &FindingRef{RunID: first.RunID, FindingID: "PM-missing"}
		findings.Findings = []ReviewFinding{f}
		testassert.NotNil(t, validateFindingLineage(tx, next, findings), "prose/missing ID lineage accepted")
		f.Lineage = &FindingRef{RunID: first.RunID, FindingID: "PM-01"}
		findings.Findings = []ReviewFinding{f}
		return validateFindingLineage(tx, next, findings)
	}))
}

func TestBatchCloseVerifiesEveryPredecessorCopy(t *testing.T) {
	root := tempBoard(t)
	member := gateCard(t, root, "chain-member")
	ids := []string{member}
	plan := ReviewPlan{Schema: 1, PlanID: "chain", TaskIDs: ids, Sealed: true, Author: "coordinator",
		Basis: "Three consecutive member reviews", CWD: "/repo", ReportLanguage: "en"}
	previous, base := "", sha("a")
	for _, name := range []string{"b", "c", "d"} {
		b := ReviewPlanBatch{BatchID: name, PreviousBatchID: previous, Base: base, TargetCommit: sha(name),
			TaskIDs: ids, Requirements: archiveRequirements()}
		plan.Batches = append(plan.Batches, b)
		previous, base = b.BatchID, b.TargetCommit
	}
	testassert.NoErr(t, CreateReviewPlan(root, plan))
	for i, b := range plan.Batches {
		input := archiveInput(ids, "review-"+b.BatchID, "PMQA")
		input.BatchID, input.Base, input.Commit = b.BatchID, b.Base, b.TargetCommit
		run := gateRun(t, root, input, emptyFindings())
		assignGate(t, root, run, map[string][]string{})
		roles := map[string]ReviewRoleConclusion{"PMQA": passRole(run)}
		if i < 2 {
			closeNamedBatch(t, root, b.BatchID, roles, nil)
			continue
		}
		view, err := ReadReviewBatchView(root, b.BatchID)
		testassert.NoErr(t, err)
		req := ReviewCloseRequest{BatchID: b.BatchID, ExpectedRevision: view.Batch.Revision, ViewHash: ReviewViewDigest(view),
			Author: "coordinator", Roles: roles}
		edges, _, err := ReviewClosureEdges(view, req)
		testassert.NoErr(t, err)
		git := ReviewGitEvidence{CWD: plan.CWD, Head: b.TargetCommit, VerifiedAt: time.Now().UTC().Format(time.RFC3339Nano), Edges: edges}
		before := transactionSnapshot(t, root, member)
		original := filepath.Join(before.Entry.Path, "reviews", "batches", plan.Batches[0].BatchID, "closed.json")
		saved, err := os.ReadFile(original)
		testassert.NoErr(t, err)
		testassert.NoErr(t, os.WriteFile(original, []byte("{}"), 0600))
		testassert.ErrContains(t, testassert.ErrOf(CloseReviewBatch(root, req, git)), "partial or conflicting closure publication", "last batch accepted a damaged first closure or failed at a different gate")
		if after := transactionSnapshot(t, root, member); after.Revision != before.Revision {
			t.Fatalf("refused close changed member revision from %d to %d", before.Revision, after.Revision)
		}
		testassert.NoErr(t, os.WriteFile(original, saved, 0600))
		testassert.NoErr(t, testassert.ErrOf(CloseReviewBatch(root, req, git)))
	}
	progress, err := ReviewTaskProgress(root, member)
	testassert.False(t, err != nil || progress.Status != "closed", "member after three batches: %+v, %v", progress, err)
}

func checkMechanicalRejections(t *testing.T, v ReviewBatchView, r ReviewCloseRequest, claims []ReviewMechanicalGit) {
	t.Helper()
	testassert.Eq(t, len(claims), 1, "expected one claim")
	base := r.Mechanical[0]
	extra := base
	extra.RecordID += "-other"
	for _, rows := range [][]ReviewMechanicalAssessment{nil, {base, base}, {base, extra}} {
		r.Mechanical = rows
		testassert.Err(t, testassert.ErrOf(ReviewMechanicalClaims(v, r)), "missing, duplicate or unused assessment accepted")
	}
	for name, change := range map[string]func(*ReviewMechanicalAssessment){
		"author":    func(a *ReviewMechanicalAssessment) { a.Author += "x" },
		"finding":   func(a *ReviewMechanicalAssessment) { a.Finding.FindingID += "x" },
		"category":  func(a *ReviewMechanicalAssessment) { a.Category += "x" },
		"reported":  func(a *ReviewMechanicalAssessment) { a.ReportedCategory += "x" },
		"report":    func(a *ReviewMechanicalAssessment) { a.ReportHash += "x" },
		"commit":    func(a *ReviewMechanicalAssessment) { a.FixCommit += "x" },
		"basis":     func(a *ReviewMechanicalAssessment) { a.Basis = " " },
		"facts":     func(a *ReviewMechanicalAssessment) { a.Facts = " " },
		"length":    func(a *ReviewMechanicalAssessment) { a.DiffHash = "abcd" },
		"hex":       func(a *ReviewMechanicalAssessment) { a.DiffHash = strings.Repeat("g", 64) },
		"empty":     func(a *ReviewMechanicalAssessment) { a.Paths = nil },
		"order":     func(a *ReviewMechanicalAssessment) { a.Paths = []string{"b", "a"} },
		"duplicate": func(a *ReviewMechanicalAssessment) { a.Paths = []string{"a", "a"} },
		"escape":    func(a *ReviewMechanicalAssessment) { a.Paths = []string{"../a"} },
		"unclean":   func(a *ReviewMechanicalAssessment) { a.Paths = []string{"a/../b"} },
		"absolute":  func(a *ReviewMechanicalAssessment) { a.Paths = []string{"/a"} },
		"unsafe":    func(a *ReviewMechanicalAssessment) { a.Paths = []string{"a\nb"} },
	} {
		row := base
		change(&row)
		r.Mechanical = []ReviewMechanicalAssessment{row}
		testassert.CheckErr(t, testassert.ErrOf(ReviewMechanicalClaims(v, r)), "accepted %s", name)
	}
	r.Mechanical = []ReviewMechanicalAssessment{base}
	altered := claims[0]
	altered.Paths = []string{"other"}
	for _, rows := range [][]ReviewMechanicalGit{nil, {altered}, {claims[0], claims[0]}} {
		testassert.CheckNotNil(t, verifyMechanicalEvidence(v, r, ReviewGitEvidence{Mechanical: rows}), "unbound Git evidence accepted")
	}
}

func scanFixturePlan(t *testing.T, root, batch string, ids []string) ReviewPlan {
	t.Helper()
	p := ReviewPlan{Schema: 1, Sealed: true, PlanID: "plan-" + batch, Author: "fixture", Basis: "review scan test", CWD: "/repo", ReportLanguage: "en", TaskIDs: ids,
		Batches: []ReviewPlanBatch{{BatchID: batch, TaskIDs: ids, Base: strings.Repeat("a", 40), TargetCommit: strings.Repeat("b", 40), Requirements: archiveRequirements()}}}
	testassert.NoErr(t, CreateReviewPlan(root, p))
	return p
}

func scanFixtureReviewed(t *testing.T, root, batch string, ids []string) ReviewRun {
	t.Helper()
	scanFixturePlan(t, root, batch, ids)
	input := archiveInput(ids, "run-"+batch, "PMQA")
	input.BatchID = batch
	run := gateRun(t, root, input, emptyFindings())
	assignGate(t, root, run, map[string][]string{})
	v, err := ReadReviewBatchView(root, batch)
	testassert.NoErr(t, err)
	req := ReviewCloseRequest{BatchID: batch, ExpectedRevision: v.Batch.Revision, ViewHash: ReviewViewDigest(v), Author: "fixture", Roles: map[string]ReviewRoleConclusion{"PMQA": passRole(run)}}
	edges, _, err := ReviewClosureEdges(v, req)
	testassert.NoErr(t, err)
	testassert.NoErr(t, testassert.ErrOf(CloseReviewBatch(root, req, ReviewGitEvidence{CWD: "/repo", Head: v.Batch.TargetCommit, VerifiedAt: time.Now().UTC().Format(time.RFC3339Nano), Edges: edges})))
	return run
}

func scanFixtureExempt(t *testing.T, root string, start, end int) (ids []string) {
	t.Helper()
	for i := start; i < end; i++ {
		id := gateCard(t, root, fmt.Sprintf("scan-exempt-%04d", i))
		exemptReviewFixture(t, root, id)
		ids = append(ids, id)
	}
	return ids
}

func scanFixtureWrite(t *testing.T, root, name, body string) {
	t.Helper()
	path := control(root, "groups", reviewControlGroup, name)
	testassert.NoErr(t, os.MkdirAll(filepath.Dir(path), 0o700))
	testassert.NoErr(t, os.WriteFile(path, []byte(body), 0o600))
}

func scanFixtureFill(t *testing.T, root string, n int, template ReviewRun) {
	t.Helper()
	for i := range n {
		run := template
		run.Schema = 1
		run.RunID = fmt.Sprintf("fill-%04d", i)
		run.BatchID = "unrelated"
		run.TaskIDs = []string{"20260907-unrelated-task"}
		scanFixtureWrite(t, root, reviewRunName(run.RunID), reviewJSON(run))
	}
}
