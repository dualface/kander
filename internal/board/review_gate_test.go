package board

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func gatePlan(t *testing.T, root string, ids []string, requirements map[string]string) ReviewPlan {
	t.Helper()
	p := ReviewPlan{Schema: 1, Sealed: true, PlanID: "plan-" + ids[0], Author: "coordinator", Basis: "测试契约明确指定适用角色", CWD: "/repo", ReportLanguage: "en", TaskIDs: ids, Batches: []ReviewPlanBatch{{BatchID: "batch", TaskIDs: ids, Base: strings.Repeat("a", 40), TargetCommit: strings.Repeat("b", 40), Requirements: requirements}}}
	if err := CreateReviewPlan(root, p); err != nil {
		t.Fatal(err)
	}
	return p
}

func historicalPlan(t *testing.T, root string, ids []string, requirements map[string]string) ReviewPlan {
	t.Helper()
	return historicalPlanWithSeal(t, root, ids, requirements, true)
}

func historicalPlanWithSeal(t *testing.T, root string, ids []string, requirements map[string]string, sealed bool) ReviewPlan {
	t.Helper()
	p := ReviewPlan{Schema: 1, Sealed: sealed, PlanID: "plan-" + ids[0], Author: "coordinator", Basis: "historical four-role fixture", CWD: "/repo", ReportLanguage: "en", TaskIDs: ids, Batches: []ReviewPlanBatch{{BatchID: "batch", TaskIDs: ids, Base: strings.Repeat("a", 40), TargetCommit: strings.Repeat("b", 40), Requirements: requirements}}}
	if err := createReviewPlan(root, p, false, nil); err != nil {
		t.Fatal(err)
	}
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
	if err := CreateReviewPlan(root, p); err != nil {
		t.Fatal(err)
	}
	v, err := ReadReviewBatchView(root, p.Batches[0].BatchID)
	if err != nil {
		t.Fatal(err)
	}
	r := ReviewCloseRequest{BatchID: v.Batch.BatchID, ExpectedRevision: v.Batch.Revision, ViewHash: ReviewViewDigest(v), Author: "fixture", Roles: map[string]ReviewRoleConclusion{}}
	edges, _, err := ReviewClosureEdges(v, r)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = CloseReviewBatch(root, r, ReviewGitEvidence{CWD: "/repo", Head: v.Batch.TargetCommit, VerifiedAt: time.Now().UTC().Format(time.RFC3339Nano), Edges: edges}); err != nil {
		t.Fatal(err)
	}
}

func gateCard(t *testing.T, root, slug string) string {
	t.Helper()
	id := archiveCard(t, root, slug)
	s := transactionSnapshot(t, root, id)
	text, err := setMetadata(s.Text, FieldOwner, "codex")
	if err != nil {
		t.Fatal(err)
	}
	if err = WithTransaction(root, LockScope{Tasks: []string{id}}, func(tx *Transaction) error { return tx.Put(id, "spec.md", text) }); err != nil {
		t.Fatal(err)
	}
	return id
}
func structuredReport(f ReviewFindings) []byte {
	return []byte("分析中的 QA-999 不是条目。\n```kander-findings\n" + reviewJSON(f) + "```\n")
}
func gateRun(t *testing.T, root string, input ReviewInput, f ReviewFindings) ReviewRun {
	t.Helper()
	run, _, err := PrepareReviewRun(root, input, nil, nil, archiveOriginals(), "test")
	if err != nil {
		t.Fatal(err)
	}
	run.LaunchStatus = "started"
	run.ExecutionStatus = "ok"
	run, err = FinalizeReviewRun(root, run, structuredReport(f))
	if err != nil {
		t.Fatal(err)
	}
	return publishRun(t, root, run.RunID)
}
func assignGate(t *testing.T, root string, run ReviewRun, items map[string][]string) {
	t.Helper()
	if err := AssignReviewFindings(root, ReviewAssignment{RunID: run.RunID, BatchID: run.BatchID, Author: "coordinator", Basis: "按任务范围明确归属", Items: items}); err != nil {
		t.Fatal(err)
	}
}
func emptyFindings() ReviewFindings {
	return ReviewFindings{Findings: []ReviewFinding{}, NonBlocking: []ReviewFinding{}}
}
func gateRecord(t *testing.T, root string, run ReviewRun, id string, f ReviewFinding, status string) ReviewDisposition {
	t.Helper()
	d := ReviewDisposition{RecordID: "record-" + id, RunID: run.RunID, FindingID: f.ID, BatchID: run.BatchID, TaskID: id, Author: "codex", ReportHash: run.Hashes["report.md"], Original: f.Text, Status: status, Basis: "原目标提交源代码与测试记录已逐项验证"}
	s := transactionSnapshot(t, root, id)
	if err := SubmitReviewDisposition(root, d, s.Revision); err != nil {
		t.Fatal(err)
	}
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
	if _, err := MoveWithOptions(s.Entry, root, "done", MoveOptions{Result: "completed"}); err == nil || !strings.Contains(err.Error(), "plan required") {
		t.Fatalf("missing plan passed: %v", err)
	}
	p, err := ReviewTaskProgress(root, id)
	if err != nil || p.Status != "requirements-needed" {
		t.Fatalf("%+v %v", p, err)
	}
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
				if err != nil {
					t.Fatal(err)
				}
				run.ExecutionStatus = "failed"
				run.LaunchStatus = "started"
				run.ExitCode = 1
				run.FailureReason = "failed fixture"
				if _, err = FinalizeReviewRun(root, run, nil); err != nil {
					t.Fatal(err)
				}
				publishRun(t, root, run.RunID)
			}
			if _, err := gateClose(t, root, map[string]ReviewRoleConclusion{}); err == nil {
				t.Fatal("missing roles closed")
			}
			p, err := ReviewTaskProgress(root, id)
			if err != nil || p.Status != "pending" {
				t.Fatalf("valid in-progress state: %+v %v", p, err)
			}
		})
	}
}
func TestStructuredFindingsRejectMissingDuplicateAndProseIDs(t *testing.T) {
	good := emptyFindings()
	f, err := ParseReviewFindings(structuredReport(good))
	if err != nil || len(f.all()) != 0 {
		t.Fatalf("prose ID inferred: %+v %v", f, err)
	}
	for _, report := range []string{"PASS QA-01", "```kander-findings\n{}\n```", "```kander-findings\n{\"FINDINGS\":[],\"NON_BLOCKING\":null}\n```", "```kander-findings\n{\"FINDINGS\":[],\"NON_BLOCKING\":[],\"extra\":1}\n```"} {
		if _, err = ParseReviewFindings([]byte(report)); err == nil {
			t.Fatalf("invalid passed: %s", report)
		}
	}
	item := ReviewFinding{ID: "QA-01", Tier: "medium", Text: "缺陷", Evidence: "x.go:1"}
	good.Findings = []ReviewFinding{item, item}
	if _, err = ParseReviewFindings(structuredReport(good)); err == nil {
		t.Fatal("duplicate ID passed")
	}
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
	if _, err := ReadReviewBatchView(root, "batch"); err == nil {
		t.Fatal("missing cross-card author passed")
	}
	pending := gateRecord(t, root, pm, b, f, "confirmed")
	view, err := ReadReviewBatchView(root, "batch")
	if err != nil {
		t.Fatal(err)
	}
	versions := map[string]uint64{}
	for _, id := range ids {
		versions[id] = transactionSnapshot(t, root, id).Revision
	}
	req := ReviewCloseRequest{BatchID: "batch", ExpectedRevision: view.Batch.Revision, ViewHash: ReviewViewDigest(view),
		Author: "coordinator", Roles: map[string]ReviewRoleConclusion{"PMQA": passRole(pm)}}
	gitEvidence := ReviewGitEvidence{CWD: pm.CWD, Head: pm.Commit, VerifiedAt: time.Now().UTC().Format(time.RFC3339Nano),
		Edges: []ReviewGitEdge{{pm.Base, pm.Commit}, {pm.Commit, pm.Commit}}}
	if _, err = CloseReviewBatch(root, req, gitEvidence); err == nil || !strings.Contains(err.Error(), "unresolved must-fix: "+pm.RunID+"/"+f.ID) {
		t.Fatalf("another author's settled record hid the pending finding: %v", err)
	}
	for id, revision := range versions {
		if got := transactionSnapshot(t, root, id).Revision; got != revision {
			t.Fatalf("refused closure changed %s revision from %d to %d", id, revision, got)
		}
	}
	pending.PreviousRecordID, pending.RecordID = pending.RecordID, "reassess-"+b
	pending.Status, pending.Basis = "rejected", "Rechecked the referenced code and reproduced the expected behavior"
	if err := SubmitReviewDisposition(root, pending, versions[b]); err != nil {
		t.Fatal(err)
	}
	before := transactionSnapshot(t, root, c)
	closed, err := gateClose(t, root, map[string]ReviewRoleConclusion{"PMQA": passRole(pm)})
	if err != nil {
		t.Fatal(err)
	}
	after := transactionSnapshot(t, root, c)
	if after.Entry.State != before.Entry.State || closed.RoleStatuses["PMQA"] != "PASS" {
		t.Fatalf("no-finding card dispatched or wrong result: %+v", closed)
	}
	for _, id := range ids {
		p, e := ReviewTaskProgress(root, id)
		if e != nil || p.Status != "closed" {
			t.Fatalf("%+v %v", p, e)
		}
	}
	// Removing a member's closure must fail even when checking another member.
	if err = os.Remove(filepath.Join(after.Entry.Path, "reviews", "batches", "batch", "closed.json")); err != nil {
		t.Fatal(err)
	}
	if _, err = ReviewTaskProgress(root, a); err == nil {
		t.Fatal("partial closure publication passed")
	}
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
			if err := SubmitReviewDisposition(root, bad, s.Revision); err == nil {
				t.Fatal("invalid disposition accepted")
			}
		})
	}
	s := transactionSnapshot(t, root, id)
	if err := SubmitReviewDisposition(root, d, s.Revision); err != nil {
		t.Fatal(err)
	}
	original := transactionSnapshot(t, root, id)
	d.Basis = "覆盖作者结论"
	if err := SubmitReviewDisposition(root, d, original.Revision); err == nil {
		t.Fatal("author original overwritten")
	}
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
			if err := SubmitReviewDisposition(root, d, s.Revision); err != nil {
				t.Fatal(err)
			}
			if err := AdvanceReviewBatch(root, ReviewBatchAdvance{BatchID: "batch", ExpectedRevision: 1, Advance: ReviewAdvance{PreviousTarget: run.Commit, Target: d.FixCommit, Reason: "member fix", Deliveries: map[string]string{d.FixCommit: id}}}); err != nil {
				t.Fatal(err)
			}
			conclusion := passRole(run)
			conclusion.PassedAt = d.FixCommit
			_, err := gateClose(t, root, map[string]ReviewRoleConclusion{"PMQA": conclusion})
			if err == nil {
				t.Fatal("bare mechanical tag bypassed rerun")
			}
			if mechanical {
				v, e := ReadReviewBatchView(root, "batch")
				if e != nil {
					t.Fatal(e)
				}
				r := ReviewCloseRequest{BatchID: "batch", ExpectedRevision: v.Batch.Revision, ViewHash: ReviewViewDigest(v), Author: "coordinator", Roles: map[string]ReviewRoleConclusion{"PMQA": conclusion}, Mechanical: []ReviewMechanicalAssessment{{RecordID: d.RecordID, Finding: FindingRef{RunID: d.RunID, FindingID: d.FindingID}, TaskID: id, Author: "coordinator", Category: "documentation", ReportedCategory: "", ReportHash: d.ReportHash, FixCommit: d.FixCommit, Basis: "Main agent independently classifies missing reviewer label", Facts: "Compared each changed sentence against implementation", Paths: []string{"README.md"}, DiffHash: strings.Repeat("d", 64)}}}
				edges, _, e := ReviewClosureEdges(v, r)
				if e != nil {
					t.Fatal(e)
				}
				claims, e := ReviewMechanicalClaims(v, r)
				checkMechanicalRejections(t, v, r, claims)
				if e != nil {
					t.Fatal(e)
				}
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
	if err != nil || p.Status != "closed" {
		t.Fatalf("%+v %v", p, err)
	}
	legacy := gateCard(t, root, "legacy")
	if err = WithTransaction(root, LockScope{Tasks: []string{legacy}, ExclusiveBoard: true}, func(tx *Transaction) error { return tx.Relocate(legacy, "done") }); err != nil {
		t.Fatal(err)
	}
	p, err = ReviewTaskProgress(root, legacy)
	if err != nil || p.Status != "legacy-untracked" {
		t.Fatalf("%+v %v", p, err)
	}
}
func TestLegacyMappingRequiresOriginalLocations(t *testing.T) {
	root := tempBoard(t)
	id := gateCard(t, root, "legacy-map")
	run := finalizedRun(t, root, archiveInput([]string{id}, "old", "PMQA"))
	publishRun(t, root, run.RunID)
	m := LegacyFindingMap{RunID: run.RunID, ReportHash: run.Hashes["report.md"], Author: "human", Basis: "完整逐行人工映射", Complete: true, Findings: emptyFindings()}
	if err := MapLegacyReview(root, m); err == nil {
		t.Fatal("empty legacy map accepted")
	}
	m.Findings.NonBlocking = []ReviewFinding{{ID: "OLD-01", Tier: "suggest", Text: "PASS", Evidence: "report.md:1"}}
	m.Locations = []LegacyFindingLocation{{FindingID: "OLD-01", StartLine: 1, EndLine: 1, Quote: "wrong"}}
	if err := MapLegacyReview(root, m); err == nil {
		t.Fatal("false original location accepted")
	}
	m.Locations[0].Quote = "PASS"
	m.Findings.NonBlocking[0].Lineage = &FindingRef{RunID: "absent", FindingID: "OLD-00"}
	if err := MapLegacyReview(root, m); err == nil {
		t.Fatal("invalid lineage mapping published")
	}
	m.Findings.NonBlocking[0].Lineage = nil
	if err := MapLegacyReview(root, m); err != nil {
		t.Fatal(err)
	}
	bytes, err := ReadReviewOriginal(root, run.RunID, "report.md")
	if err != nil || string(bytes) != "PASS\n" {
		t.Fatalf("original changed %q %v", bytes, err)
	}
}
func TestPlanExtensionUsesClosedCommitNotArbitraryRolePass(t *testing.T) {
	root := tempBoard(t)
	id := gateCard(t, root, "chain-open")
	p := ReviewPlan{Schema: 1, PlanID: "open", Author: "coordinator", Basis: "batch chain fixture", CWD: "/repo", ReportLanguage: "en", TaskIDs: []string{id}, Batches: []ReviewPlanBatch{{BatchID: "batch", TaskIDs: []string{id}, Base: strings.Repeat("a", 40), TargetCommit: strings.Repeat("b", 40), Requirements: noReviewRequirements()}}}
	if err := CreateReviewPlan(root, p); err != nil {
		t.Fatal(err)
	}
	next := ReviewPlanBatch{BatchID: "second", PreviousBatchID: "batch", TaskIDs: []string{id}, Base: strings.Repeat("b", 40), TargetCommit: strings.Repeat("c", 40), Requirements: noReviewRequirements()}
	x := ReviewPlanExtension{PlanID: p.PlanID, ExpectedRevision: 1, Batch: &next, Seal: true, Author: "coordinator", Basis: "下一批交付"}
	if err := ExtendReviewPlan(root, x); err == nil {
		t.Fatal("unclosed predecessor accepted")
	}
	if _, err := gateClose(t, root, map[string]ReviewRoleConclusion{}); err != nil {
		t.Fatal(err)
	}
	next.Base = strings.Repeat("a", 40)
	if err := ExtendReviewPlan(root, x); err == nil {
		t.Fatal("old role/base commit accepted")
	}
	next.Base = strings.Repeat("b", 40)
	if err := ExtendReviewPlan(root, x); err != nil {
		t.Fatal(err)
	}
	progress, err := ReviewTaskProgress(root, id)
	if err != nil || !reflect.DeepEqual(progress.Pending, []string{"second"}) {
		t.Fatalf("%+v %v", progress, err)
	}
}
func TestReviewJSONRoundTrip(t *testing.T) {
	// Unknown fields cannot silently become an empty disposition or plan.
	var d ReviewDisposition
	if DecodeReviewJSON([]byte(`{"status":"rejected","unknown":1}`), &d) == nil {
		t.Fatal("unknown field ignored")
	}
	b, _ := json.Marshal(emptyFindings())
	var f ReviewFindings
	if err := DecodeReviewJSON(b, &f); err != nil {
		t.Fatal(err)
	}
}

func TestDuplicateJSONKeysCannotEraseFindings(t *testing.T) {
	report := []byte("```kander-findings\n{\"FINDINGS\":[{\"id\":\"PM-01\",\"tier\":\"medium\",\"text\":\"bug\",\"evidence\":\"x:1\"}],\"FINDINGS\":[],\"NON_BLOCKING\":[]}\n```")
	if _, err := ParseReviewFindings(report); err == nil {
		t.Fatal("duplicate key erased a finding")
	}
}
func TestPlanCannotHideUnplannedRunsOrDeletedPointer(t *testing.T) {
	root := tempBoard(t)
	id := gateCard(t, root, "unplanned")
	run := finalizedRun(t, root, archiveInput([]string{id}, "unplanned", "PMQA"))
	publishRun(t, root, run.RunID)
	p := ReviewPlan{Schema: 1, Sealed: true, PlanID: "exempt-" + id, Author: "fixture", Basis: "fixture", CWD: "/repo", ReportLanguage: "en", TaskIDs: []string{id}, Batches: []ReviewPlanBatch{{BatchID: "exempt-" + id, TaskIDs: []string{id}, Base: run.Base, TargetCommit: run.Commit, Requirements: noReviewRequirements()}}}
	if err := CreateReviewPlan(root, p); err == nil || !strings.Contains(err.Error(), "unplanned execution batch: "+run.BatchID) {
		t.Fatalf("N/A plan hid existing unplanned runs: %v", err)
	}

	root = tempBoard(t)
	id = gateCard(t, root, "pointer")
	exemptReviewFixture(t, root, id)
	if err := os.Remove(control(root, "groups", reviewControlGroup, "task-plans", id+".json")); err != nil {
		t.Fatal(err)
	}
	if _, err := ReviewTaskProgress(root, id); err == nil {
		t.Fatal("deleted plan pointer became legacy")
	}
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
	if count != 1 {
		t.Fatalf("CAS winners=%d", count)
	}
	view, err := ReadReviewBatchView(root, "batch")
	if err != nil {
		t.Fatal(err)
	}
	if len(view.Runs[0].Records) != 1 {
		t.Fatal("lost or duplicate author records")
	}
}

func TestFailedRunRequiresExplicitSuccessfulReplacement(t *testing.T) {
	root := tempBoard(t)
	id := gateCard(t, root, "failed-replaced")
	gatePlan(t, root, []string{id}, archiveRequirements())
	input := archiveInput([]string{id}, "failed", "PMQA")
	run, _, err := PrepareReviewRun(root, input, nil, nil, archiveOriginals(), "test")
	if err != nil {
		t.Fatal(err)
	}
	run.ExecutionStatus = "failed"
	run.LaunchStatus = "started"
	run.ExitCode = 1
	run.FailureReason = "失败原件"
	if _, err = FinalizeReviewRun(root, run, nil); err != nil {
		t.Fatal(err)
	}
	publishRun(t, root, run.RunID)
	success := gateRun(t, root, archiveInput([]string{id}, "replacement", "PMQA"), emptyFindings())
	assignGate(t, root, success, map[string][]string{})
	view, err := ReadReviewBatchView(root, "batch")
	if err != nil {
		t.Fatal(err)
	}
	r := ReviewCloseRequest{BatchID: "batch", ExpectedRevision: view.Batch.Revision, ViewHash: ReviewViewDigest(view), Author: "coordinator", Roles: map[string]ReviewRoleConclusion{"PMQA": passRole(success)}}
	if _, _, err = ReviewClosureEdges(view, r); err == nil {
		t.Fatal("failed run silently ignored")
	}
	r.ResolvedFailures = map[string]string{"failed": "replacement"}
	if _, _, err = ReviewClosureEdges(view, r); err != nil {
		t.Fatal(err)
	}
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
	if err := SubmitReviewDisposition(root, d, s.Revision); err != nil {
		t.Fatal(err)
	}
	c, err := gateClose(t, root, map[string]ReviewRoleConclusion{"Security": passRole(run)})
	if err != nil || c.RoleStatuses["Security"] != "accepted-risk" {
		t.Fatalf("waiver became PASS %+v %v", c.RoleStatuses, err)
	}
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
			if err := SubmitReviewDisposition(root, candidate, revision); err == nil || !strings.Contains(err.Error(), "new waivers require accepted-risk and omit legacy timestamps") {
				t.Fatalf("unexpected waiver result: %v", err)
			}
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
	if err != nil {
		t.Fatal(err)
	}
	revision = transactionSnapshot(t, root, id).Revision
	if err := SubmitReviewDisposition(root, d, revision); err != nil {
		t.Fatalf("replay of historical waiver: %v", err)
	}
	if got := transactionSnapshot(t, root, id).Revision; got != revision {
		t.Fatalf("replay changed the revision from %d to %d", revision, got)
	}
	c, err := gateClose(t, root, map[string]ReviewRoleConclusion{"Security": passRole(run)})
	if err != nil || c.RoleStatuses["Security"] != "timed-out" {
		t.Fatalf("historical waiver: %+v %v", c.RoleStatuses, err)
	}
}

func TestPartialRunPublicationCannotCloseEvenWithNoFindings(t *testing.T) {
	root := tempBoard(t)
	a := gateCard(t, root, "partial-a")
	b := gateCard(t, root, "partial-b")
	gatePlan(t, root, []string{a, b}, archiveRequirements())
	run := gateRun(t, root, archiveInput([]string{a, b}, "pm", "PMQA"), emptyFindings())
	assignGate(t, root, run, map[string][]string{})
	s := transactionSnapshot(t, root, b)
	if err := os.Remove(filepath.Join(s.Entry.Path, "reviews", run.RunID, "manifest.json")); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadReviewBatchView(root, "batch"); err == nil {
		t.Fatal("partial archive accepted")
	}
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
	if err := AdvanceReviewBatch(root, ReviewBatchAdvance{BatchID: "batch", ExpectedRevision: 1, Advance: ReviewAdvance{PreviousTarget: first.Commit, Target: input.Commit, Reason: "fix", Deliveries: map[string]string{input.Commit: id}}}); err != nil {
		t.Fatal(err)
	}
	next := gateRun(t, root, input, findings)
	if err := AssignReviewFindings(root, ReviewAssignment{RunID: next.RunID, BatchID: "batch", Author: "coordinator", Basis: "范围", Items: map[string][]string{f.ID: {id}}}); err == nil {
		t.Fatal("reused unlinked ID accepted")
	}
	if err := WithTransaction(root, reviewScope([]string{id}, true), func(tx *Transaction) error {
		f.Lineage = &FindingRef{RunID: "foreign", FindingID: "PM-01"}
		findings.Findings = []ReviewFinding{f}
		if validateFindingLineage(tx, next, findings) == nil {
			t.Fatal("cross-run lineage accepted")
		}
		f.Lineage = &FindingRef{RunID: first.RunID, FindingID: "PM-missing"}
		findings.Findings = []ReviewFinding{f}
		if validateFindingLineage(tx, next, findings) == nil {
			t.Fatal("prose/missing ID lineage accepted")
		}
		f.Lineage = &FindingRef{RunID: first.RunID, FindingID: "PM-01"}
		findings.Findings = []ReviewFinding{f}
		return validateFindingLineage(tx, next, findings)
	}); err != nil {
		t.Fatal(err)
	}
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
	if err := CreateReviewPlan(root, plan); err != nil {
		t.Fatal(err)
	}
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
		if err != nil {
			t.Fatal(err)
		}
		req := ReviewCloseRequest{BatchID: b.BatchID, ExpectedRevision: view.Batch.Revision, ViewHash: ReviewViewDigest(view),
			Author: "coordinator", Roles: roles}
		edges, _, err := ReviewClosureEdges(view, req)
		if err != nil {
			t.Fatal(err)
		}
		git := ReviewGitEvidence{CWD: plan.CWD, Head: b.TargetCommit, VerifiedAt: time.Now().UTC().Format(time.RFC3339Nano), Edges: edges}
		before := transactionSnapshot(t, root, member)
		original := filepath.Join(before.Entry.Path, "reviews", "batches", plan.Batches[0].BatchID, "closed.json")
		saved, err := os.ReadFile(original)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(original, []byte("{}"), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := CloseReviewBatch(root, req, git); err == nil || !strings.Contains(err.Error(), "partial or conflicting closure publication") {
			t.Fatalf("last batch accepted a damaged first closure or failed at a different gate: %v", err)
		}
		if after := transactionSnapshot(t, root, member); after.Revision != before.Revision {
			t.Fatalf("refused close changed member revision from %d to %d", before.Revision, after.Revision)
		}
		if err := os.WriteFile(original, saved, 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := CloseReviewBatch(root, req, git); err != nil {
			t.Fatal(err)
		}
	}
	progress, err := ReviewTaskProgress(root, member)
	if err != nil || progress.Status != "closed" {
		t.Fatalf("member after three batches: %+v, %v", progress, err)
	}
}

func checkMechanicalRejections(t *testing.T, v ReviewBatchView, r ReviewCloseRequest, claims []ReviewMechanicalGit) {
	t.Helper()
	if len(claims) != 1 {
		t.Fatalf("expected one claim, got %d", len(claims))
	}
	base := r.Mechanical[0]
	extra := base
	extra.RecordID += "-other"
	for _, rows := range [][]ReviewMechanicalAssessment{nil, {base, base}, {base, extra}} {
		r.Mechanical = rows
		if _, err := ReviewMechanicalClaims(v, r); err == nil {
			t.Fatal("missing, duplicate or unused assessment accepted")
		}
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
		if _, err := ReviewMechanicalClaims(v, r); err == nil {
			t.Errorf("accepted %s", name)
		}
	}
	r.Mechanical = []ReviewMechanicalAssessment{base}
	altered := claims[0]
	altered.Paths = []string{"other"}
	for _, rows := range [][]ReviewMechanicalGit{nil, {altered}, {claims[0], claims[0]}} {
		if verifyMechanicalEvidence(v, r, ReviewGitEvidence{Mechanical: rows}) == nil {
			t.Error("unbound Git evidence accepted")
		}
	}
}
