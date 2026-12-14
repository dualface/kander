package board

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

func bindWrapUpFixture(t *testing.T, root string, in *DispatchInput) {
	t.Helper()
	exemptReviewFixture(t, root, in.TaskID)
	in.Kind = "wrap-up"
	in.Base = strings.Repeat("b", 40)
	in.Evidence.WrapUp = &DispatchWrapUpBinding{Artifact: ArtifactReference{in.TaskID, dispatchPath(in.ID, "integration")}, Git: DispatchIntegration{DispatchID: in.ID, TaskID: in.TaskID, CWD: t.TempDir(), SourceCommit: in.Base, ReviewTarget: in.Base, ReviewBase: strings.Repeat("a", 40), TargetCommit: in.Base, TargetRef: "refs/heads/develop", Author: "coordinator", Basis: "structural fixture; no Git verification claimed", VerifiedAt: time.Now().UTC()}}
}

func fixBindingFixture(t *testing.T) (string, DispatchInput, ReviewRun, ReviewFinding) {
	t.Helper()
	root, id, _ := seedGateBoard(t, "binding", archiveRequirements())
	f := ReviewFinding{ID: "PM-01", Tier: "medium", Text: "需要修复", Evidence: "file.go:1"}
	run := gateRun(t, root, archiveInput([]string{id}, "pm-binding", "PMQA"), findingsWith([]ReviewFinding{f}))
	assignGate(t, root, run, map[string][]string{f.ID: {id}})
	s := mustMoveID(t, root, id, "review")
	in := dispatchInput(s, "fix-binding")
	in.Kind, in.Base = "fix", run.Commit
	in.Evidence.Fix = &DispatchFixBinding{BatchID: run.BatchID, Findings: []DispatchFindingReference{{FindingRef: FindingRef{run.RunID, f.ID}}}}
	return root, in, run, f
}

func TestDispatchFixBindingRejectsInvalidSources(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*DispatchInput)
	}{
		{"missing binding", func(in *DispatchInput) { in.Evidence.Fix = nil }},
		{"missing run", func(in *DispatchInput) { in.Evidence.Fix.Findings[0].RunID = "missing" }},
		{"missing finding", func(in *DispatchInput) { in.Evidence.Fix.Findings[0].FindingID = "PM-404" }},
		{"wrong predecessor", func(in *DispatchInput) { in.Evidence.Fix.Findings[0].PreviousRunID = "other" }},
		{"wrong batch", func(in *DispatchInput) { in.Evidence.Fix.BatchID = "other" }},
		{"wrong target", func(in *DispatchInput) { in.Base = strings.Repeat("c", 40) }},
		{"wrong task", func(in *DispatchInput) { in.TaskID = "20260908-foreign-task" }},
		{"duplicate", func(in *DispatchInput) {
			in.Evidence.Fix.Findings = append(in.Evidence.Fix.Findings, in.Evidence.Fix.Findings[0])
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, in, _, _ := fixBindingFixture(t)
			id := in.TaskID
			before := transactionSnapshot(t, root, id)
			tc.change(&in)
			testassert.Err(t, testassert.ErrOf(PrepareDispatch(root, in)), "invalid source accepted")
			after := transactionSnapshot(t, root, id)
			testassert.Eq(t, before.Revision, after.Revision, "invalid evidence mutated card")
		})
	}
}

func TestDispatchFixBindingRelocatesAndReplays(t *testing.T) {
	root, in, _, _ := fixBindingFixture(t)
	d := prepareTestDispatch(t, root, in)
	testassert.NoErr(t, ValidateDispatchEvidence(root, in.TaskID, in.ID))
	testassert.Eq(t, in.Evidence.Fix.Findings[0].Section, "", "prepare mutated caller section")
	testassert.NoErr(t, testassert.ErrOf(dispatchMove(t, root, d, "working")))
	before := transactionSnapshot(t, root, in.TaskID)
	retry := in
	fix := *in.Evidence.Fix
	fix.Findings = append([]DispatchFindingReference(nil), fix.Findings...)
	for i := range fix.Findings {
		fix.Findings[i].Section = ""
	}
	retry.Evidence.Fix = &fix
	replay := prepareTestDispatch(t, root, retry)
	testassert.DeepEq(t, replay.Input.Evidence.Fix.Findings[0].FindingRef, d.Input.Evidence.Fix.Findings[0].FindingRef, "retry changed finding identity")
	testassert.Eq(t, before.Revision, transactionSnapshot(t, root, in.TaskID).Revision, "retry wrote card")
	testassert.NoErr(t, ValidateDispatchEvidence(root, in.TaskID, in.ID), "move invalidated relative identity")
}

func TestDispatchFixExistingAuthorOriginals(t *testing.T) {
	root, in, run, f := fixBindingFixture(t)
	d := ReviewDisposition{RecordID: "author-one", RunID: run.RunID, FindingID: f.ID, BatchID: run.BatchID, TaskID: in.TaskID, Author: "codex", ReportHash: run.Hashes["report.md"], Original: f.Text, Status: "confirmed", Basis: "已复现"}
	s := mustMoveID(t, root, in.TaskID, "working")
	testassert.NoErr(t, SubmitReviewDisposition(root, d, s.Revision))
	testassert.Err(t, testassert.ErrOf(PrepareDispatch(root, in)), "omitted existing author original")
	ref := DispatchAuthorReference{Finding: FindingRef{run.RunID, f.ID}, RecordID: d.RecordID, Author: d.Author, Artifact: ArtifactReference{in.TaskID, dispositionPath(d)}}
	in.Evidence.Fix.Authors = []DispatchAuthorReference{ref}
	in.Evidence.Fix.Authors[0].Author = "coordinator"
	testassert.Err(t, testassert.ErrOf(PrepareDispatch(root, in)), "impersonated original author")
	in.Evidence.Fix.Authors[0] = ref
	grant := prepareTestDispatch(t, root, in)
	testassert.NoErr(t, testassert.ErrOf(dispatchMove(t, root, grant, "working")))
	s = transactionSnapshot(t, root, in.TaskID)
	path := filepath.Join(s.Entry.Path, dispositionPath(d))
	raw := testkit.ReadFile(t, path)
	testassert.NoErr(t, os.Remove(path))
	testassert.Err(t, ValidateDispatchEvidence(root, in.TaskID, in.ID), "missing author original accepted")
	testkit.WriteFile(t, path, raw)
	d.RecordID, d.PreviousRecordID, d.Authorization = "author-two", "author-one", &grant.Authorization
	testassert.NoErr(t, SubmitReviewDisposition(root, d, s.Revision))
	replay := prepareTestDispatch(t, root, in)
	testassert.Len(t, replay.Input.Evidence.Fix.Authors, 1, "retry rebound later author revision")
	testassert.NoErr(t, ValidateDispatchEvidence(root, in.TaskID, in.ID))
}

func TestDispatchFixIncompleteOriginalRejectedBeforeAttempt(t *testing.T) {
	root, in, run, _ := fixBindingFixture(t)
	d := prepareTestDispatch(t, root, in)
	s := transactionSnapshot(t, root, in.TaskID)
	testassert.NoErr(t, os.Remove(filepath.Join(s.Entry.Path, "reviews", run.RunID, "report.md")))
	testassert.Err(t, testassert.ErrOf(BeginDispatchAttempt(root, in.TaskID, in.ID, d.Revision)), "incomplete original sent")
	current := mustReadDispatch(t, root, in.TaskID, in.ID)
	testassert.False(t, current.Attempts != 0 || current.State != DispatchPrepared, "attempt persisted on invalid evidence")
}

func TestDispatchInputRejectsUnknownEvidenceJSON(t *testing.T) {
	var in DispatchInput
	testassert.Err(t, DecodeReviewJSON([]byte(`{"evidence":{"fix":{"batch_id":"one","findings":[],"typo":true}}}`), &in), "unknown binding silently ignored")
	testassert.Eq(t, string(testkit.MarshalJSON(t, DispatchEvidence{})), "{}")
}

func TestDispatchFixLegacyRequiresExplicitMapping(t *testing.T) {
	root := tempBoard(t)
	id := gateCard(t, root, "legacy-dispatch")
	run := publishRun(t, root, finalizedRun(t, root, archiveInput([]string{id}, "legacy-fix", "PMQA")).RunID)
	in := DispatchInput{ID: "legacy-dispatch", TaskID: id, Kind: "fix", Message: "修复映射问题", Base: run.Commit, Evidence: DispatchEvidence{Fix: &DispatchFixBinding{BatchID: run.BatchID, Findings: []DispatchFindingReference{{FindingRef: FindingRef{run.RunID, "PM-01"}}}}}}
	testassert.Err(t, testassert.ErrOf(PrepareDispatch(root, in)), "legacy prose inferred findings")
	findings := findingsWith([]ReviewFinding{{ID: "PM-01", Tier: "medium", Text: "人工映射条目", Evidence: "report.md:1"}})
	mapping := LegacyFindingMap{RunID: run.RunID, ReportHash: run.Hashes["report.md"], Author: "human", Basis: "显式完整映射", Complete: true, Findings: findings, Locations: []LegacyFindingLocation{{FindingID: "PM-01", StartLine: 1, EndLine: 1, Quote: "PASS"}}}
	testassert.NoErr(t, MapLegacyReview(root, mapping))
	assignGate(t, root, run, map[string][]string{"PM-01": {id}})
	d := prepareTestDispatch(t, root, in)
	testassert.NoErr(t, testassert.ErrOf(BeginDispatchAttempt(root, id, d.Input.ID, d.Revision)))
}

func TestDispatchFixRejectsSupersededRoundAndCarriesLineageAuthors(t *testing.T) {
	root, in, run, f := fixBindingFixture(t)
	s := mustMoveID(t, root, in.TaskID, "working")
	record := ReviewDisposition{RecordID: "prior-author", RunID: run.RunID, FindingID: f.ID, BatchID: run.BatchID, TaskID: in.TaskID, Author: "codex", ReportHash: run.Hashes["report.md"], Original: f.Text, Status: "confirmed", Basis: "已确认原问题"}
	testassert.NoErr(t, SubmitReviewDisposition(root, record, s.Revision))
	nextInput := archiveInput([]string{in.TaskID}, "pm-next", "PMQA")
	nextInput.PreviousRunID, nextInput.ReviewedCommit = run.RunID, run.Commit
	next := gateRun(t, root, nextInput, findingsWith([]ReviewFinding{{ID: "PM-02", Tier: "medium", Text: "前轮仍未关闭", Evidence: "file.go:2", Lineage: &FindingRef{run.RunID, f.ID}}}))
	assignGate(t, root, next, map[string][]string{"PM-02": {in.TaskID}})
	testassert.Err(t, testassert.ErrOf(PrepareDispatch(root, in)), "superseded run dispatched")
	in.Evidence.Fix.Findings = []DispatchFindingReference{{FindingRef: FindingRef{next.RunID, "PM-02"}, PreviousRunID: run.RunID}}
	testassert.Err(t, testassert.ErrOf(PrepareDispatch(root, in)), "prior author omitted from lineage")
	in.Evidence.Fix.Authors = []DispatchAuthorReference{{Finding: FindingRef{run.RunID, f.ID}, RecordID: record.RecordID, Author: record.Author, Artifact: ArtifactReference{in.TaskID, dispositionPath(record)}}}
	prepareTestDispatch(t, root, in)
}

func nonBlockingFixFixture(t *testing.T, blocking bool) (string, DispatchInput, ReviewRun, ReviewFinding, ReviewFinding) {
	t.Helper()
	root, id, _ := seedGateBoard(t, "nonblock", archiveRequirements())
	nb := ReviewFinding{ID: "PM-NB", Tier: "low", Text: "建议整理命名", Evidence: "file.go:3"}
	var blockingFinding ReviewFinding
	var blockingList []ReviewFinding
	items := map[string][]string{nb.ID: {id}}
	if blocking {
		blockingFinding = ReviewFinding{ID: "PM-01", Tier: "medium", Text: "需要修复", Evidence: "file.go:1"}
		blockingList = []ReviewFinding{blockingFinding}
		items[blockingFinding.ID] = []string{id}
	}
	run := gateRun(t, root, archiveInput([]string{id}, "pm-nb", "PMQA"), findingsWith(blockingList, nb))
	assignGate(t, root, run, items)
	s := mustMoveID(t, root, id, "review")
	in := dispatchInput(s, "fix-nb")
	in.Kind, in.Base = "fix", run.Commit
	in.Evidence.Fix = &DispatchFixBinding{BatchID: run.BatchID, Findings: []DispatchFindingReference{{FindingRef: FindingRef{run.RunID, nb.ID}}}}
	return root, in, run, nb, blockingFinding
}

func TestDispatchFixBindsNonBlockingFindings(t *testing.T) {
	t.Run("only non-blocking without author originals", func(t *testing.T) {
		root, in, run, nb, _ := nonBlockingFixFixture(t, false)
		d := prepareTestDispatch(t, root, in)
		testassert.Eq(t, d.Input.Evidence.Fix.Findings[0].Section, "NON_BLOCKING", "section")
		text := DispatchEvidenceInstruction(d)
		testassert.False(t, !strings.Contains(text, "NON_BLOCKING: "+run.RunID+"/"+nb.ID) || strings.Contains(text, "FINDING: "+run.RunID+"/"+nb.ID), "instruction missing non-blocking mark: %s", text)
		testassert.NoErr(t, ValidateDispatchEvidence(root, in.TaskID, in.ID))
	})
	t.Run("mixed findings and non-blocking", func(t *testing.T) {
		root, in, run, nb, blocking := nonBlockingFixFixture(t, true)
		in.Evidence.Fix.Findings = []DispatchFindingReference{
			{FindingRef: FindingRef{run.RunID, blocking.ID}},
			{FindingRef: FindingRef{run.RunID, nb.ID}},
		}
		d := prepareTestDispatch(t, root, in)
		sections := map[string]string{}
		for _, ref := range d.Input.Evidence.Fix.Findings {
			sections[ref.FindingID] = ref.Section
		}
		testassert.False(t, sections[blocking.ID] != "FINDINGS" || sections[nb.ID] != "NON_BLOCKING", "%v", sections)
		text := DispatchEvidenceInstruction(d)
		testassert.False(t, !strings.Contains(text, "FINDING: "+run.RunID+"/"+blocking.ID) || !strings.Contains(text, "NON_BLOCKING: "+run.RunID+"/"+nb.ID), "instruction=%s", text)
	})
	t.Run("lineage requires existing author originals", func(t *testing.T) {
		root, in, run, nb, _ := nonBlockingFixFixture(t, false)
		s := mustMoveID(t, root, in.TaskID, "working")
		record := ReviewDisposition{RecordID: "nb-prior", RunID: run.RunID, FindingID: nb.ID, BatchID: run.BatchID, TaskID: in.TaskID, Author: "codex", ReportHash: run.Hashes["report.md"], Original: nb.Text, Status: "deferred", Basis: "下轮再处理"}
		testassert.NoErr(t, SubmitReviewDisposition(root, record, s.Revision))
		nextInput := archiveInput([]string{in.TaskID}, "pm-nb-next", "PMQA")
		nextInput.PreviousRunID, nextInput.ReviewedCommit = run.RunID, run.Commit
		next := gateRun(t, root, nextInput, findingsWith(nil, ReviewFinding{ID: "PM-NB2", Tier: "suggest", Text: "命名仍待整理", Evidence: "file.go:4", Lineage: &FindingRef{run.RunID, nb.ID}}))
		assignGate(t, root, next, map[string][]string{"PM-NB2": {in.TaskID}})
		in.Evidence.Fix.Findings = []DispatchFindingReference{{FindingRef: FindingRef{next.RunID, "PM-NB2"}, PreviousRunID: run.RunID}}
		testassert.Err(t, testassert.ErrOf(PrepareDispatch(root, in)), "prior non-blocking author omitted")
		in.Evidence.Fix.Authors = []DispatchAuthorReference{{Finding: FindingRef{run.RunID, nb.ID}, RecordID: record.RecordID, Author: record.Author, Artifact: ArtifactReference{in.TaskID, dispositionPath(record)}}}
		d := prepareTestDispatch(t, root, in)
		testassert.Eq(t, d.Input.Evidence.Fix.Findings[0].Section, "NON_BLOCKING")
	})
	t.Run("missing versus unassigned errors", func(t *testing.T) {
		root, in, _, nb, _ := nonBlockingFixFixture(t, false)
		in.Evidence.Fix.Findings[0].FindingID = "PM-404"
		testassert.ErrContains(t, testassert.ErrOf(PrepareDispatch(root, in)), "PM-404", "missing")
		in.Evidence.Fix.Findings[0].FindingID = nb.ID
		root2, ids2, _ := seedGateCards(t, archiveRequirements(), "unassigned-nb", "other-owner")
		id, other := ids2[0], ids2[1]
		run2 := gateRun(t, root2, archiveInput(ids2, "pm-ua", "PMQA"), findingsWith(nil, ReviewFinding{ID: "PM-UA", Tier: "recommend", Text: "可延后", Evidence: "a:1"}))
		assignGate(t, root2, run2, map[string][]string{"PM-UA": {other}})
		s := mustMoveID(t, root2, id, "review")
		bad := dispatchInput(s, "fix-ua")
		bad.Kind, bad.Base = "fix", run2.Commit
		bad.Evidence.Fix = &DispatchFixBinding{BatchID: run2.BatchID, Findings: []DispatchFindingReference{{FindingRef: FindingRef{run2.RunID, "PM-UA"}}}}
		_, err := PrepareDispatch(root2, bad)
		testassert.ErrContains(t, err, run2.RunID+"/PM-UA", "unassigned")
		testassert.ErrContains(t, err, other, "unassigned")
	})
}

func TestDispatchFixNonBlockingDispositionOnlyRound(t *testing.T) {
	root, in, run, nb, _ := nonBlockingFixFixture(t, false)
	d := prepareTestDispatch(t, root, in)
	testassert.NoErr(t, testassert.ErrOf(dispatchMove(t, root, d, "working")))
	s := transactionSnapshot(t, root, in.TaskID)
	record := ReviewDisposition{
		RecordID: "nb-done", RunID: run.RunID, FindingID: nb.ID, BatchID: run.BatchID, TaskID: in.TaskID,
		Author: "codex", ReportHash: run.Hashes["report.md"], Original: nb.Text, Status: "deferred",
		Basis: "本轮仅处置, 不改代码", Authorization: &d.Authorization,
	}
	testassert.NoErr(t, SubmitReviewDisposition(root, record, s.Revision))
	s = transactionSnapshot(t, root, in.TaskID)
	testassert.NoErr(t, testassert.ErrOf(MoveWithOptions(s.Entry, root, "review", MoveOptions{Authorization: d.Authorization, DeliveryCommit: run.Commit})))
	completed, err := ReadDispatch(root, in.TaskID, in.ID)
	testassert.False(t, err != nil || completed.State != DispatchCompleted || completed.Completed.DeliveryCommit != run.Commit, "%+v %v", completed, err)
	closed, err := gateClose(t, root, map[string]ReviewRoleConclusion{"PMQA": passRole(run)})
	testassert.NoErr(t, err)
	testassert.False(t, closed.RoleStatuses["PMQA"] != "PASS" || closed.TargetCommit != run.Commit, "%+v", closed)
}

const (
	secretText     = "SECRET-FINDING-TEXT-7c1"
	secretEvidence = "SECRET-EVIDENCE-7c1"
	secretBasis    = "SECRET-BASIS-7c1"
)

// useEnglish pins the language of the board messages; the lines of a refusal
// follow the language of the process.
func useEnglish(t *testing.T) {
	t.Helper()
	t.Setenv(config.EnvLang, "en")
	t.Setenv(config.EnvLangCLI, "1")
	config.ApplyLanguageArgument([]string{"kander", "--lang", "en"})
	t.Cleanup(func() { config.ApplyLanguageArgument([]string{"kander", "--lang", "cn"}) })
}

// twoFindingFixture is a card in review with one successful PMQA run that holds
// two findings with distinctive prose, both assigned to the card.
func twoFindingFixture(t *testing.T) (string, DispatchInput, ReviewRun, []ReviewFinding) {
	t.Helper()
	useEnglish(t)
	root, id, _ := seedGateBoard(t, "problems", archiveRequirements())
	items := []ReviewFinding{
		{ID: "PM-01", Tier: "medium", Text: secretText + "-one", Evidence: secretEvidence + "-one"},
		{ID: "PM-02", Tier: "medium", Text: secretText + "-two", Evidence: secretEvidence + "-two"},
	}
	run := gateRun(t, root, archiveInput([]string{id}, "pm-problems", "PMQA"), findingsWith(items))
	assignGate(t, root, run, map[string][]string{"PM-01": {id}, "PM-02": {id}})
	s := mustMoveID(t, root, id, "review")
	in := dispatchInput(s, "fix-problems")
	in.Kind, in.Base = "fix", run.Commit
	in.Evidence.Fix = &DispatchFixBinding{BatchID: run.BatchID, Findings: []DispatchFindingReference{
		{FindingRef: FindingRef{run.RunID, "PM-01"}},
		{FindingRef: FindingRef{run.RunID, "PM-02"}},
	}}
	return root, in, run, items
}

// checkProposal runs the check of a new proposal the way the server does: in a
// write transaction on the scope FixProposalScope names, plus the task card.
func checkProposal(t *testing.T, root string, in DispatchInput) error {
	t.Helper()
	scope := FixProposalScope(root, in.Evidence.Fix)
	scope.Tasks = append(scope.Tasks, in.TaskID)
	return WithTransaction(root, scope, func(tx *Transaction) error { return CheckDispatchFixProposal(tx, in) })
}

// checkProposal0 is checkProposal for evidence that may lack a fix binding.
func checkProposal0(t *testing.T, root string, in DispatchInput) error {
	t.Helper()
	if in.Evidence.Fix != nil {
		return checkProposal(t, root, in)
	}
	return WithTransaction(root, LockScope{Groups: []string{reviewControlGroup}, Tasks: []string{in.TaskID}}, func(tx *Transaction) error {
		return CheckDispatchFixProposal(tx, in)
	})
}

func wantLines(t *testing.T, err error, want ...string) string {
	t.Helper()
	requireBoardCode(t, err, "board.dispatch_evidence_invalid", "evidence accepted")
	for _, w := range want {
		testassert.Contains(t, err.Error(), w, "refusal lacks %q:\n%v", w, err)
	}
	return err.Error()
}

func TestFixProposalAcceptsValidEvidenceWithoutStamping(t *testing.T) {
	root, in, _, _ := twoFindingFixture(t)
	testassert.NoErr(t, checkProposal(t, root, in))
	for _, f := range in.Evidence.Fix.Findings {
		testassert.Eq(t, f.Section, "", "the proposal check stamped the caller's binding")
	}
}

func TestFixProposalNamesEachBatchAndFindingProblem(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*DispatchInput, ReviewRun)
		want   []string
	}{
		{"batch missing", func(in *DispatchInput, _ ReviewRun) { in.Evidence.Fix.BatchID = "other" }, []string{`batch_id "other"`, "no such review batch"}},
		{"batch id invalid", func(in *DispatchInput, _ ReviewRun) { in.Evidence.Fix.BatchID = "../x" }, []string{`batch_id "../x"`}},
		{"base is not the target", func(in *DispatchInput, run ReviewRun) { in.Base = strings.Repeat("c", 40) }, []string{`base: provided "` + strings.Repeat("c", 40) + `"`, `"` + strings.Repeat("b", 40) + `"`, "batch batch "}},
		{"task is not a member", func(in *DispatchInput, _ ReviewRun) { in.TaskID = "20260908-foreign-task" }, []string{"task 20260908-foreign-task is not a member of batch batch (members: "}},
		{"no findings", func(in *DispatchInput, _ ReviewRun) { in.Evidence.Fix.Findings = nil }, []string{"findings: empty"}},
		{"duplicate finding", func(in *DispatchInput, run ReviewRun) {
			in.Evidence.Fix.Findings = append(in.Evidence.Fix.Findings, in.Evidence.Fix.Findings[0])
		}, []string{"pm-problems/PM-01: listed more than once"}},
		{"run unavailable", func(in *DispatchInput, _ ReviewRun) { in.Evidence.Fix.Findings[0].RunID = "missing" }, []string{"missing/PM-01: ", "successful run required"}},
		{"finding missing", func(in *DispatchInput, _ ReviewRun) { in.Evidence.Fix.Findings[0].FindingID = "PM-404" }, []string{"pm-problems/PM-404: the finding is not in the published report"}},
		{"wrong predecessor", func(in *DispatchInput, _ ReviewRun) { in.Evidence.Fix.Findings[0].PreviousRunID = "earlier" }, []string{`pm-problems/PM-01: previous_run_id: provided "earlier", the run record holds ""`}},
		{"section", func(in *DispatchInput, _ ReviewRun) { in.Evidence.Fix.Findings[0].Section = "NON_BLOCKING" }, []string{`pm-problems/PM-01: section: provided "NON_BLOCKING", the report holds "FINDINGS"`}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, in, run, _ := twoFindingFixture(t)
			tc.change(&in, run)
			wantLines(t, checkProposal(t, root, in), tc.want...)
		})
	}
}

func TestFixProposalNamesTheTaskOfAFindingNotAssignedToIt(t *testing.T) {
	root, in, run, _ := twoFindingFixture(t)
	other := gateCard(t, root, "other-member")
	in.TaskID = other
	text := wantLines(t, checkProposal(t, root, in), "pm-problems/PM-01: the finding is not assigned to task "+other, "(assigned to: ")
	testassert.Contains(t, text, run.TaskIDs[0], "the line does not name the task the finding is assigned to:\n%s", text)
}

func TestFixRunProblemsNameBothValues(t *testing.T) {
	useEnglish(t)
	var run ReviewRun
	run.RunID, run.BatchID, run.Commit, run.PreviousRunID, run.TaskIDs = "r2", "other-batch", strings.Repeat("d", 40), "r1", []string{"20260908-one-task"}
	successor := func(id string) ReviewRun {
		var r ReviewRun
		r.RunID, r.PreviousRunID = id, "r2"
		return r
	}
	in := DispatchInput{TaskID: "20260908-two-task", Base: strings.Repeat("e", 40), Evidence: DispatchEvidence{Fix: &DispatchFixBinding{BatchID: "batch"}}}
	ref := DispatchFindingReference{FindingRef: FindingRef{"r2", "PM-01"}}
	targets := []string{strings.Repeat("a", 40), strings.Repeat("b", 40)}
	text := strings.Join(fixRunCheck{in: in, targets: targets}.problems(run, ref), "\n")
	for _, want := range []string{
		"r2/PM-01: run commit " + run.Commit + " is not on the advance chain of the batch",
		strings.Repeat("a", 40) + ", " + strings.Repeat("b", 40),
		`r2/PM-01: previous_run_id: provided "", the run record holds "r1"`,
		"r2/PM-01: task 20260908-two-task is not in the task_ids of the run (20260908-one-task)",
	} {
		testassert.Contains(t, text, want, "missing %q in:\n%s", want, text)
	}
	run.Commit = targets[0]
	in.Base = strings.Repeat("e", 40)
	text = strings.Join(fixRunCheck{in: in, targets: targets, runs: []ReviewRun{successor("r3"), successor("r4")}}.problems(run, ref), "\n")
	for _, want := range []string{
		"r2/PM-01: base " + in.Base + " is not at or after run commit " + targets[0],
		"r2/PM-01: superseded review round; later run(s): r3, r4",
	} {
		testassert.Contains(t, text, want, "missing %q in:\n%s", want, text)
	}
	// A completed dispatch replays history: later rounds are expected.
	text = strings.Join(fixRunCheck{in: DispatchInput{TaskID: "20260908-one-task", Base: targets[1], Evidence: in.Evidence}, targets: targets, runs: []ReviewRun{successor("r3")}, completed: true}.problems(run, ref), "\n")
	testassert.NotContains(t, text, "superseded", "history replay refused a later round")
}

func TestFixProposalListsEveryProblemInAFixedOrder(t *testing.T) {
	root, in, run, _ := twoFindingFixture(t)
	in.Base = strings.Repeat("c", 40)
	in.Evidence.Fix.Findings = []DispatchFindingReference{
		{FindingRef: FindingRef{run.RunID, "PM-01"}, PreviousRunID: "earlier"},
		{FindingRef: FindingRef{"missing", "PM-02"}},
		{FindingRef: FindingRef{run.RunID, "PM-01"}},
	}
	in.Evidence.Fix.Authors = []DispatchAuthorReference{
		{Finding: FindingRef{run.RunID, "PM-01"}, RecordID: "a", Author: "x", Artifact: ArtifactReference{TaskID: in.TaskID, Path: "../escape"}},
		{Finding: FindingRef{run.RunID, "PM-01"}, RecordID: "b", Author: "x", Artifact: ArtifactReference{TaskID: in.TaskID, Path: "reviews/x.json"}},
		{Finding: FindingRef{run.RunID, "PM-01"}, RecordID: "b", Author: "x", Artifact: ArtifactReference{TaskID: in.TaskID, Path: "reviews/x.json"}},
	}
	text := wantLines(t, checkProposal(t, root, in), "8 problem(s):")
	order := []string{
		"base: provided",
		"pm-problems/PM-01: base " + strings.Repeat("c", 40) + " is not at or after run commit",
		"previous_run_id: provided",
		"missing/PM-02: ",
		"pm-problems/PM-01: listed more than once",
		"authors: reference " + run.RunID + "/PM-01/a has an invalid artifact",
		"authors: reference " + run.RunID + "/PM-01/b is listed more than once",
		"authors: the author originals were not compared with the expected set because 3 finding(s) failed above",
	}
	last := -1
	for _, want := range order {
		i := strings.Index(text, want)
		testassert.False(t, i < 0 || i < last, "%q is missing or out of order in:\n%s", want, text)
		last = i
	}
	testassert.NotContains(t, text, "missing original", "a failed finding still reported author originals:\n%s", text)
}

func TestFixProposalReportsAuthorReferenceProblems(t *testing.T) {
	root, in, run, items := twoFindingFixture(t)
	mustMoveID(t, root, in.TaskID, "working")
	var records []ReviewDisposition
	for _, f := range items {
		s := transactionSnapshot(t, root, in.TaskID)
		d := ReviewDisposition{RecordID: "author-" + strings.ToLower(f.ID), RunID: run.RunID, FindingID: f.ID, BatchID: run.BatchID, TaskID: in.TaskID, Author: "codex", ReportHash: run.Hashes["report.md"], Original: f.Text, Status: "confirmed", Basis: secretBasis}
		testassert.NoErr(t, SubmitReviewDisposition(root, d, s.Revision))
		records = append(records, d)
	}
	ref := func(d ReviewDisposition) DispatchAuthorReference {
		return DispatchAuthorReference{Finding: FindingRef{d.RunID, d.FindingID}, RecordID: d.RecordID, Author: d.Author, Artifact: ArtifactReference{in.TaskID, dispositionPath(d)}}
	}
	// Both originals are missing, then one is referenced with two wrong fields,
	// and a reference to an original that does not exist is not in the lineage.
	missing := func() string { return wantLines(t, checkProposal(t, root, in)) }
	first := missing()
	for _, d := range records {
		line := "authors: missing original finding.run_id=" + run.RunID + " finding.finding_id=" + d.FindingID + " record_id=" + d.RecordID + " author=codex artifact.path=" + dispositionPath(d)
		testassert.Contains(t, first, line, "missing %q in:\n%s", line, first)
	}
	testassert.False(t, strings.Index(first, "finding_id=PM-01 ") > strings.Index(first, "finding_id=PM-02 "), "missing originals are not sorted:\n%s", first)
	// The map the expected originals come from has no order; the text must not.
	for range 20 {
		testassert.Eq(t, missing(), first, "one board state gave two texts")
	}
	wrong := ref(records[0])
	wrong.Author, wrong.Artifact.Path = "coordinator", "reviews/elsewhere.json"
	stranger := DispatchAuthorReference{Finding: FindingRef{run.RunID, "PM-01"}, RecordID: "no-such-record", Author: "codex", Artifact: ArtifactReference{in.TaskID, "reviews/no-such.json"}}
	in.Evidence.Fix.Authors = []DispatchAuthorReference{wrong, stranger}
	text := wantLines(t, checkProposal(t, root, in),
		"authors: reference "+run.RunID+"/PM-01/"+records[0].RecordID+": author: provided \"coordinator\", expected \"codex\"",
		"authors: reference "+run.RunID+"/PM-01/"+records[0].RecordID+": artifact.path: provided \"reviews/elsewhere.json\", expected \""+dispositionPath(records[0])+"\"",
		"authors: reference "+run.RunID+"/PM-01/no-such-record is not an original of the listed findings or their lineage",
		"finding_id=PM-02 record_id="+records[1].RecordID,
	)
	testassert.NotContains(t, text, "finding_id=PM-01 record_id="+records[0].RecordID, "a referenced original was reported missing:\n%s", text)
	in.Evidence.Fix.Authors = []DispatchAuthorReference{ref(records[0]), ref(records[1])}
	testassert.NoErr(t, checkProposal(t, root, in), "complete author references refused")
	// A refusal never carries finding prose or the basis of a record.
	in.Evidence.Fix.Authors = nil
	for _, leak := range []string{secretText, secretEvidence, secretBasis} {
		testassert.NotContains(t, missing(), leak, "the refusal carries %q", leak)
	}
}

func TestFixProposalOnASupersededRoundNamesTheLineageOriginals(t *testing.T) {
	useEnglish(t)
	root, in, run, f := fixBindingFixture(t)
	s := mustMoveID(t, root, in.TaskID, "working")
	record := ReviewDisposition{RecordID: "prior-author", RunID: run.RunID, FindingID: f.ID, BatchID: run.BatchID, TaskID: in.TaskID, Author: "codex", ReportHash: run.Hashes["report.md"], Original: f.Text, Status: "confirmed", Basis: secretBasis}
	testassert.NoErr(t, SubmitReviewDisposition(root, record, s.Revision))
	nextInput := archiveInput([]string{in.TaskID}, "pm-next-round", "PMQA")
	nextInput.PreviousRunID, nextInput.ReviewedCommit = run.RunID, run.Commit
	nextRun := gateRun(t, root, nextInput, findingsWith([]ReviewFinding{{ID: "PM-02", Tier: "medium", Text: secretText, Evidence: secretEvidence, Lineage: &FindingRef{run.RunID, f.ID}}}))
	assignGate(t, root, nextRun, map[string][]string{"PM-02": {in.TaskID}})

	// The first round now has a successor, so a proposal on it names that run.
	wantLines(t, checkProposal(t, root, in), run.RunID+"/"+f.ID+": superseded review round; later run(s): "+nextRun.RunID)
	// A second-round finding that leaves previous_run_id out and forgets the
	// original of the earlier round gets both named.
	in.Evidence.Fix.Findings = []DispatchFindingReference{{FindingRef: FindingRef{nextRun.RunID, "PM-02"}}}
	wantLines(t, checkProposal(t, root, in),
		nextRun.RunID+`/PM-02: previous_run_id: provided "", the run record holds "`+run.RunID+`"`,
		"authors: the author originals were not compared with the expected set because 1 finding(s) failed above",
	)
	in.Evidence.Fix.Findings[0].PreviousRunID = run.RunID
	text := wantLines(t, checkProposal(t, root, in), "authors: missing original finding.run_id="+run.RunID+" finding.finding_id="+f.ID+" record_id=prior-author author=codex artifact.path="+dispositionPath(record))
	for _, leak := range []string{f.Text, secretText, secretEvidence, secretBasis} {
		testassert.NotContains(t, text, leak, "the refusal carries %q", leak)
	}
	// Prepare lists the same problems and never the sender's next step.
	_, err := PrepareDispatch(root, in)
	prepare := wantLines(t, err, "missing original")
	nextStep := config.Text("board.dispatch_problem_next_step")
	testassert.NotContains(t, prepare, nextStep)
	testassert.Contains(t, text, nextStep)
}

// A batch that cannot be read is reported like any other problem, so the sender
// still gets a list, while a failure that says nothing about the evidence stays
// an error.
func TestFixProposalSeparatesEvidenceFailuresFromErrors(t *testing.T) {
	root, in, run, _ := twoFindingFixture(t)
	path := filepath.Join(control(root, "groups", reviewControlGroup), "batches", run.BatchID+".json")
	good := testkit.ReadFile(t, path)
	testkit.WriteFile(t, path, "{broken")
	wantLines(t, checkProposal(t, root, in), "1 problem(s):", "Invalid review evidence")
	// A record whose own batch_id differs from its name is a mismatch.
	testkit.WriteFile(t, path, strings.Replace(good, `"batch_id": "`+run.BatchID+`"`, `"batch_id": "renamed"`, 1))
	wantLines(t, checkProposal(t, root, in), `batch_id: provided "`+run.BatchID+`", the batch record holds "renamed"`)
	// A directory where the record belongs is an I/O failure, not a problem.
	testassert.NoErr(t, os.Remove(path))
	testassert.NoErr(t, os.Mkdir(path, 0o700))
	// The scope never fails and holds no member of a batch it cannot read; the
	// check reads the batch again and returns the failure of the store itself.
	scope := FixProposalScope(root, in.Evidence.Fix)
	testassert.False(t, len(scope.Tasks) != 0 || !slices.Equal(scope.Groups, []string{reviewControlGroup}), "scope of an unreadable batch: %+v", scope)
	scope.Tasks = []string{in.TaskID}
	var e *Error
	err := WithTransaction(root, scope, func(tx *Transaction) error { return CheckDispatchFixProposal(tx, in) })
	testassert.False(t, err == nil || errors.As(err, &e) && e.Code == "board.dispatch_evidence_invalid", "a failure of the store was reported as a problem of the evidence: %v", err)
}

func TestEvidenceProblemClassifiesErrors(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want bool
	}{
		{"review evidence", reviewError("successful run required"), true},
		{"dispatch evidence", dispatchEvidenceError("fix binding required"), true},
		{"wrapped", fmt.Errorf("run-1: %w", reviewError("missing batch")), true},
		{"transaction conflict", kanbanError("board.transaction_conflict"), false},
		{"plain error", errors.New("read: input/output error"), false},
	} {
		_, got := evidenceProblem(tc.err)
		testassert.Eq(t, got, tc.want, tc.name)
	}
}

func TestFixProposalAndPrepareJudgeTheSame(t *testing.T) {
	root, in, _, _ := twoFindingFixture(t)
	for _, valid := range []bool{false, true} {
		if valid {
			in.Evidence.Fix.Findings = in.Evidence.Fix.Findings[:1]
		} else {
			in.Evidence.Fix.Findings[1].PreviousRunID = "earlier"
		}
		proposal := checkProposal(t, root, in)
		_, prepare := PrepareDispatch(root, in)
		testassert.Eq(t, (proposal == nil), (prepare == nil), "valid=%v: proposal %v, prepare %v", valid, proposal, prepare)
	}
}

// The historical check of a completed fix lists its problems like any other
// check but never tells the sender how to send again. The list lands in the
// checkpoint as the reason of a blocked member, which stays valid JSON, and the
// error that reconcile returns shows its first line and says where the rest is.
func TestCoordinatorHistoryCheckListsProblemsWithoutANextStep(t *testing.T) {
	useEnglish(t)
	root, c, in, run, _ := coordinatorAdvancedFix(t)
	d := mustReadDispatch(t, root, in.TaskID, in.ID)
	sidecar := control(root, "groups", reviewControlGroup, "runs", run.RunID, "sidecar.json")
	testassert.NoErr(t, os.Remove(sidecar))
	scope, err := dispatchEvidenceScope(root, d.Input)
	testassert.NoErr(t, err)
	scope.ReadOnly = true
	err = WithTransaction(root, scope, func(tx *Transaction) error { return validateDispatchFix(tx, d.Input, false, true) })
	reason := wantLines(t, err, "2 problem(s):", run.RunID+"/PM-01: ", "missing sidecar")
	testassert.NotContains(t, reason, config.Text("board.dispatch_problem_next_step"), "the history check tells the sender how to send again:\n%s", reason)
	// The reason is the text of the error, kept as it is in the checkpoint.
	shown := (&CoordinatorBlockedError{Group: c.GroupID, Reason: blockReason(err)}).Error()
	testassert.False(t, strings.Contains(shown, "\n") || !strings.Contains(shown, "2 problem(s):") || !strings.Contains(shown, "kander coordinator show "+c.GroupID), "the error shows more than the first line or lacks the pointer:\n%s", shown)
	member := CoordinatorMember{Blocked: &CoordinatorBlock{Reason: blockReason(err)}}
	data := testkit.MarshalJSON(t, CoordinatorCheckpoint{Members: map[string]CoordinatorMember{in.TaskID: member}})
	var back CoordinatorCheckpoint
	testassert.NoErr(t, json.Unmarshal(data, &back))
	testassert.Eq(t, back.Members[in.TaskID].Blocked.Reason, reason, "the reason did not survive JSON")
	one := (&CoordinatorBlockedError{Group: c.GroupID, Reason: "one line"}).Error()
	testassert.NotContains(t, one, "coordinator show")
	testassert.Contains(t, one, "one line")
	// A blocked state that does not change writes no new revision of the checkpoint.
	testassert.Err(t, testassert.ErrOf(ReconcileCoordinator(t.Context(), root, coordinatorRequest(t, root, c), nil)), "the damaged original was accepted")
	first := mustReadCheckpoint(t, root, c.GroupID)
	testassert.Err(t, testassert.ErrOf(ReconcileCoordinator(t.Context(), root, coordinatorRequest(t, root, first), nil)), "the damaged original was accepted")
	second := mustReadCheckpoint(t, root, c.GroupID)
	testassert.Eq(t, second.Revision, first.Revision, "a repeated block raised the checkpoint revision")
}

// A finding that names a run of another batch is refused with both batch IDs,
// although the members of that batch are not held by the check; the other
// problems of the evidence are still listed.
func TestFixProposalNamesTheBatchOfAForeignRun(t *testing.T) {
	root, in, _, _ := twoFindingFixture(t)
	other := gateCard(t, root, "foreign-member")
	plan := ReviewPlan{Schema: 1, Sealed: true, PlanID: "plan-foreign", Author: "coordinator", Basis: "fixture", CWD: "/repo", ReportLanguage: "en", TaskIDs: []string{other},
		Batches: []ReviewPlanBatch{{BatchID: "foreign-batch", TaskIDs: []string{other}, Base: sha("a"), TargetCommit: sha("b"), Requirements: archiveRequirements()}}}
	testassert.NoErr(t, CreateReviewPlan(root, plan))
	input := archiveInput([]string{other}, "pm-foreign", "PMQA")
	input.BatchID = "foreign-batch"
	foreign := gateRun(t, root, input, findingsWith([]ReviewFinding{{ID: "PM-01", Tier: "medium", Text: "x", Evidence: "y"}}))
	in.Evidence.Fix.Findings[1].PreviousRunID = "earlier"
	in.Evidence.Fix.Findings[0] = DispatchFindingReference{FindingRef: FindingRef{foreign.RunID, "PM-01"}}
	wantLines(t, checkProposal(t, root, in), "3 problem(s):",
		`pm-foreign/PM-01: the run belongs to batch "foreign-batch", but the evidence names batch "`+in.Evidence.Fix.BatchID+`"`,
		"pm-problems/PM-02: previous_run_id: provided \"earlier\"")
}

func TestFixProposalShowsOnlyOneLinePerProblem(t *testing.T) {
	root, in, run, _ := twoFindingFixture(t)
	in.Evidence.Fix.Findings[0].FindingID = "PM-01\nforged: line"
	in.Evidence.Fix.Findings[1].RunID = "bad\x1b[31mrun"
	in.Evidence.Fix.Authors = []DispatchAuthorReference{{Finding: FindingRef{run.RunID, "PM-01\nx"}, RecordID: "r\ny", Artifact: ArtifactReference{in.TaskID, "reviews/a.json"}}}
	in.Base = "base\nforged: line"
	text := wantLines(t, checkProposal(t, root, in), "5 problem(s):", `"pm-problems/PM-01\nforged: line"`)
	testassert.False(t, strings.Contains(text, "\nforged") || strings.Contains(text, "\x1b"), "a control character reached the list:\n%q", text)
	// The header, one line for each problem and the next step: nothing more.
	testassert.Eq(t, strings.Count(text, "\n"), 5+1, "line breaks:\n%q", text)
}

// A reference whose artifact is no valid card path is reported with it, and
// every field of it is still compared with the original.
func TestFixProposalComparesTheAuthorOfABadArtifact(t *testing.T) {
	root, in, run, items := twoFindingFixture(t)
	mustMoveID(t, root, in.TaskID, "working")
	var records []ReviewDisposition
	for _, f := range items {
		s := transactionSnapshot(t, root, in.TaskID)
		d := ReviewDisposition{RecordID: "author-" + strings.ToLower(f.ID), RunID: run.RunID, FindingID: f.ID, BatchID: run.BatchID, TaskID: in.TaskID, Author: "codex", ReportHash: run.Hashes["report.md"], Original: f.Text, Status: "confirmed", Basis: "checked"}
		testassert.NoErr(t, SubmitReviewDisposition(root, d, s.Revision))
		records = append(records, d)
	}
	bad := DispatchAuthorReference{Finding: FindingRef{run.RunID, "PM-01"}, RecordID: records[0].RecordID, Author: "coordinator", Artifact: ArtifactReference{in.TaskID, "../escape"}}
	good := DispatchAuthorReference{Finding: FindingRef{run.RunID, "PM-02"}, RecordID: records[1].RecordID, Author: "codex", Artifact: ArtifactReference{in.TaskID, dispositionPath(records[1])}}
	// The same key twice: the second entry is checked like the first.
	in.Evidence.Fix.Authors = []DispatchAuthorReference{bad, good, good}
	wantLines(t, checkProposal(t, root, in),
		"has an invalid artifact",
		`author: provided "coordinator", expected "codex"`,
		`artifact.path: provided "../escape", expected "`+dispositionPath(records[0])+`"`,
		"reference "+run.RunID+"/PM-02/"+records[1].RecordID+" is listed more than once",
	)
}

// The first failure reported for a chain of runs does not depend on the order
// of a map: with two damaged ancestors it is always the first by run ID.
func TestPublishedReviewVerificationNamesTheSameRunEachTime(t *testing.T) {
	root, id, _ := seedGateBoard(t, "chain", archiveRequirements())
	var previous ReviewRun
	var runs []ReviewRun
	for _, name := range []string{"chain-a", "chain-b", "chain-c"} {
		input := archiveInput([]string{id}, name, "PMQA")
		if previous.RunID != "" {
			input.PreviousRunID, input.ReviewedCommit = previous.RunID, previous.Commit
		}
		previous = gateRun(t, root, input, emptyFindings())
		runs = append(runs, previous)
	}
	for _, r := range runs[:2] {
		testassert.NoErr(t, os.Remove(control(root, "groups", reviewControlGroup, "runs", r.RunID, "sidecar.json")))
	}
	verify := func() string {
		err := WithTransaction(root, reviewScope([]string{id}, true), func(tx *Transaction) error { return verifyPublishedReview(tx, runs[2]) })
		testassert.Err(t, err, "damaged ancestors verified")
		return err.Error()
	}
	first := verify()
	testassert.Contains(t, first, "chain-a", "the first ancestor by run ID is not the one named: %s", first)
	for range 30 {
		testassert.Eq(t, verify(), first, "one board state named two runs")
	}
}

// The next step belongs to the proposal check alone, also when the binding has
// the wrong shape, and the lines every check shares never name the sender's
// command.
func TestFixProposalShapeRefusalCarriesTheNextStep(t *testing.T) {
	root, in, _, _ := twoFindingFixture(t)
	next := config.Text("board.dispatch_problem_next_step")
	shapeless := in
	shapeless.Evidence = DispatchEvidence{}
	wantLines(t, checkProposal0(t, root, shapeless), "1 problem(s):", "evidence.fix", next)
	in.Base = sha("c")
	_, err := PrepareDispatch(root, in)
	text := wantLines(t, err, "base: provided")
	testassert.False(t, strings.Contains(text, "kander notify") || strings.Contains(text, next), "a check of the holder tells the sender what to run:\n%s", text)
}

// A dispatch that was prepared is not replayed on a batch the check cannot read.
func TestPreparedFixDispatchIsRefusedOnceItsBatchIsGone(t *testing.T) {
	root, in, run, _ := fixBindingFixture(t)
	useEnglish(t)
	prepareTestDispatch(t, root, in)
	testassert.NoErr(t, os.Remove(control(root, "groups", reviewControlGroup, "batches", run.BatchID+".json")))
	_, err := PrepareDispatch(root, in)
	wantLines(t, err, "1 problem(s):", `batch_id "`+run.BatchID+`": no such review batch`)
}

// A batch record whose own batch_id is not the name it is stored under is for
// the check of a new dispatch; a dispatch already prepared is still replayed.
func TestPreparedFixDispatchIsReplayedOnARenamedBatchRecord(t *testing.T) {
	root, in, run, _ := fixBindingFixture(t)
	prepareTestDispatch(t, root, in)
	path := control(root, "groups", reviewControlGroup, "batches", run.BatchID+".json")
	testkit.WriteFile(t, path, strings.Replace(testkit.ReadFile(t, path), `"batch_id": "`+run.BatchID+`"`, `"batch_id": "renamed"`, 1))
	testassert.NoErr(t, testassert.ErrOf(PrepareDispatch(root, in)), "replay of a prepared dispatch")
	in.ID = "fix-new"
	testassert.Err(t, testassert.ErrOf(PrepareDispatch(root, in)), "a new dispatch was prepared on a renamed batch record")
}

// A batch record under another batch_id adds no member to the scope of a
// proposal, whatever task IDs it lists: the proposal learns the difference.
func TestFixProposalScopeIgnoresARenamedBatchRecord(t *testing.T) {
	root, in, run, _ := twoFindingFixture(t)
	path := control(root, "groups", reviewControlGroup, "batches", run.BatchID+".json")
	var batch ReviewBatch
	testassert.NoErr(t, DecodeReviewJSON([]byte(testkit.ReadFile(t, path)), &batch))
	batch.BatchID, batch.TaskIDs = "renamed", []string{"20260101-ghost-task"}
	testkit.WriteFile(t, path, reviewJSON(batch))
	testassert.Len(t, FixProposalScope(root, in.Evidence.Fix).Tasks, 0, "scope of a renamed batch record")
	wantLines(t, checkProposal(t, root, in), `batch_id: provided "`+run.BatchID+`", the batch record holds "renamed"`)
}

func TestCheckDispatchEvidenceShape(t *testing.T) {
	fix := &DispatchFixBinding{}
	wrap := &DispatchWrapUpBinding{}
	for _, tc := range []struct {
		kind     string
		evidence DispatchEvidence
		detail   string
	}{
		{"fix", DispatchEvidence{Fix: fix}, ""},
		{"fix", DispatchEvidence{}, "fix binding required"},
		{"fix", DispatchEvidence{Fix: fix, WrapUp: wrap}, "fix binding required"},
		{"wrap-up", DispatchEvidence{WrapUp: wrap}, ""},
		{"wrap-up", DispatchEvidence{}, "wrap-up binding required"},
		{"wrap-up", DispatchEvidence{Fix: fix, WrapUp: wrap}, "wrap-up binding required"},
		{"sync", DispatchEvidence{}, ""},
		{"sync", DispatchEvidence{Fix: fix}, "sync cannot carry fix/wrap-up evidence"},
		{"sync", DispatchEvidence{WrapUp: wrap}, "sync cannot carry fix/wrap-up evidence"},
	} {
		t.Run(tc.kind+"/"+tc.detail, func(t *testing.T) {
			err := CheckDispatchEvidenceShape(tc.kind, tc.evidence)
			if tc.detail == "" {
				testassert.NoErr(t, err)
				return
			}
			testassert.Err(t, err)
			testassert.Eq(t, err.Error(), dispatchEvidenceError(tc.detail).Error())
		})
	}
}
