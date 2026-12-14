package board

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/testassert"
)

func deadEndFinding() ReviewFinding {
	return ReviewFinding{ID: "PMQA-01", Tier: "medium", Text: "原始发现", Evidence: "x.go:1"}
}

func deadEndFindings() ReviewFindings {
	f := emptyFindings()
	f.Findings = []ReviewFinding{deadEndFinding()}
	return f
}

func deadEndClose(t *testing.T, root, batch string, roles map[string]ReviewRoleConclusion, superseded map[string]ReviewSupersededRun) (ReviewClosure, error) {
	t.Helper()
	v, err := ReadReviewBatchView(root, batch)
	if err != nil {
		return ReviewClosure{}, err
	}
	r := ReviewCloseRequest{BatchID: batch, ExpectedRevision: v.Batch.Revision, ViewHash: ReviewViewDigest(v), Author: "coordinator", Roles: roles, SupersededRuns: superseded}
	edges, _, err := ReviewClosureEdges(v, r)
	if err != nil {
		return ReviewClosure{}, err
	}
	return CloseReviewBatch(root, r, ReviewGitEvidence{CWD: "/repo", Head: v.Batch.TargetCommit, VerifiedAt: time.Now().UTC().Format(time.RFC3339Nano), Edges: edges})
}

func deadEndReady(t *testing.T, root, id string) {
	t.Helper()
	s := transactionSnapshot(t, root, id)
	text := strings.Replace(s.Text, "## SUMMARY\n\n<FILL_IN>", "## SUMMARY\n\nFixture completion.", 1)
	testassert.NoErr(t, WithTransaction(root, LockScope{Tasks: []string{id}}, func(tx *Transaction) error { return tx.Put(id, "spec.md", text) }))
}

func deadEndDone(t *testing.T, root, id string) error {
	t.Helper()
	deadEndReady(t, root, id)
	_, err := MoveWithOptions(transactionSnapshot(t, root, id).Entry, root, "done", MoveOptions{Result: "completed"})
	return err
}

func deadEndExit(t *testing.T, root, id, state string) {
	t.Helper()
	result := map[string]string{"archived": "cancelled", "trash": "trashed"}[state]
	if s := transactionSnapshot(t, root, id); s.Entry.State == "done" && state == "archived" {
		result = "completed"
	}
	testassert.NoErr(t, testassert.ErrOf(MoveWithOptions(transactionSnapshot(t, root, id).Entry, root, state, MoveOptions{Result: result, Reason: "用户取消", Decision: "decision-1"})))
}

func deadEndExclusion(t *testing.T, root, id string) (e ReviewExclusion, exists bool) {
	t.Helper()
	err := WithTransaction(root, reviewScope(nil, true), func(tx *Transaction) error {
		var err error
		e, exists, err = readMemberExclusion(tx, id)
		return err
	})
	testassert.NoErr(t, err)
	return e, exists
}

func deadEndReclaim(t *testing.T, root, id string) {
	t.Helper()
	moved, err := MoveWithOptions(transactionSnapshot(t, root, id).Entry, root, "review", MoveOptions{})
	testassert.NoErr(t, err)
	testassert.NoErr(t, testassert.ErrOf(MoveWithOptions(moved, root, "working", MoveOptions{Owner: "claude", Decision: "user-reclaim"})))
}

func deadEndRebind(t *testing.T, root, id string) ReviewPlan {
	t.Helper()
	progress, err := ReviewTaskProgress(root, id)
	testassert.False(t, err != nil || len(progress.RebindCycles) == 0, "%+v %v", progress, err)
	p, err := ReadReviewPlan(root, progress.PlanID)
	testassert.NoErr(t, err)
	testassert.NoErr(t, ExtendReviewPlan(root, ReviewPlanExtension{PlanID: p.PlanID, ExpectedRevision: p.Revision, RebindCycles: progress.RebindCycles, Author: "coordinator", Basis: "rebind"}))
	if p, err = ReadReviewPlan(root, p.PlanID); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestReviewRunOutsidePlanRefusedBeforeTheBatchExists(t *testing.T) {
	root := tempBoard(t)
	id := gateCard(t, root, "stray-refused")
	p := gatePlan(t, root, []string{id}, archiveRequirements())
	input := archiveInput([]string{id}, "stray-run", "PMQA")
	input.BatchID = "stray"
	_, _, err := PrepareReviewRun(root, input, archiveRequirements(), nil, archiveOriginals(), "test")
	testassert.False(t, err == nil || !strings.Contains(err.Error(), "extend-plan") || !strings.Contains(err.Error(), p.PlanID), "stray batch: %v", err)
	testassert.Err(t, testassert.ErrOf(ReadReviewBatch(root, "stray")), "refused run left a batch")
	if _, exists, err := LookupReviewRun(root, "stray-run"); err != nil || exists {
		t.Fatalf("refused run persisted: %v %v", exists, err)
	}
}

func TestSupersedeRecordClosesTwoRootRuns(t *testing.T) {
	root := tempBoard(t)
	id := gateCard(t, root, "two-roots")
	gatePlan(t, root, []string{id}, archiveRequirements())
	old := archiveInput([]string{id}, "root-old", "PMQA")
	first := gateRun(t, root, old, deadEndFindings())
	assignGate(t, root, first, map[string][]string{"PMQA-01": {id}})
	next := archiveInput([]string{id}, "root-new", "PMQA")
	next.Reviewer = "claude"
	second := gateRun(t, root, next, emptyFindings())
	assignGate(t, root, second, map[string][]string{})
	roles := map[string]ReviewRoleConclusion{"PMQA": {RunID: second.RunID, PassedAt: second.Commit, Basis: "换 reviewer 后的结论"}}
	entry := ReviewSupersededRun{Replacement: second.RunID, Basis: "reviewer 不再可用"}
	// The finding of the retired run still needs its author record.
	testassert.Err(t, testassert.ErrOf(deadEndClose(t, root, "batch", roles, map[string]ReviewSupersededRun{first.RunID: entry})), "closed with an undisposed finding of a retired run")
	s := transactionSnapshot(t, root, id)
	d := ReviewDisposition{RecordID: "record-root", RunID: first.RunID, FindingID: "PMQA-01", BatchID: "batch", TaskID: id, Author: "codex", ReportHash: first.Hashes["report.md"], Original: "原始发现", Status: "rejected", Basis: "事实依据"}
	testassert.NoErr(t, SubmitReviewDisposition(root, d, s.Revision))
	testassert.ErrContains(t, testassert.ErrOf(deadEndClose(t, root, "batch", roles, map[string]ReviewSupersededRun{first.RunID: entry})), "parallel twin", "root run retired with no decision")
	blank := entry
	blank.Decision = "  "
	testassert.Err(t, testassert.ErrOf(deadEndClose(t, root, "batch", roles, map[string]ReviewSupersededRun{first.RunID: blank})), "blank decision accepted")
	entry.Decision = "user-decision-7"
	closure, err := deadEndClose(t, root, "batch", roles, map[string]ReviewSupersededRun{first.RunID: entry})
	testassert.NoErr(t, err)
	testassert.Eq(t, closure.Request.SupersededRuns[first.RunID].Decision, "user-decision-7", "decision lost")
	testassert.NoErr(t, deadEndDone(t, root, id))
}

func TestSupersedeDecisionCoversARootAndItsChainOnly(t *testing.T) {
	chain := func(id, previous, commit string) ReviewRunView {
		return ReviewRunView{Run: ReviewRun{ReviewInput: ReviewInput{RunID: id, PreviousRunID: previous, Commit: commit, Reviewer: "codex"}, ExecutionStatus: "ok"}}
	}
	head, runs := chain("head", "", "a"), map[string]ReviewRunView{}
	for _, v := range []ReviewRunView{head, chain("fork", "head", "b"), chain("root", "", "c"), chain("tail", "root", "d")} {
		runs[v.Run.RunID] = v
	}
	decided := func(id string) ReviewSupersededRun {
		return ReviewSupersededRun{Replacement: "head", Basis: "replaced", Decision: "decision-" + id}
	}
	onChain := map[string]bool{"head": true}
	testassert.NoErr(t, testassert.ErrOf(supersededReplacement(runs, onChain, head.Run, runs["root"].Run, map[string]ReviewSupersededRun{"root": decided("root")})))
	testassert.NoErr(t, testassert.ErrOf(supersededReplacement(runs, onChain, head.Run, runs["tail"].Run, map[string]ReviewSupersededRun{"root": decided("root"), "tail": decided("tail")})))
	testassert.Err(t, testassert.ErrOf(supersededReplacement(runs, onChain, head.Run, runs["fork"].Run, map[string]ReviewSupersededRun{"fork": decided("fork")})), "a decision retired a run that continues the conclusion chain")
}

func TestPlanRefusesAGapInTheBatchChain(t *testing.T) {
	root := tempBoard(t)
	id := gateCard(t, root, "chain-gap")
	batch := func(name, previous, base, target string) ReviewPlanBatch {
		return ReviewPlanBatch{BatchID: name, PreviousBatchID: previous, TaskIDs: []string{id}, Base: base, TargetCommit: target, Requirements: noReviewRequirements()}
	}
	a, b, c := strings.Repeat("a", 40), strings.Repeat("b", 40), strings.Repeat("c", 40)
	p := ReviewPlan{Schema: 1, Sealed: true, PlanID: "plan-gap", Author: "coordinator", Basis: "fixture", CWD: "/repo", ReportLanguage: "en", TaskIDs: []string{id}, Batches: []ReviewPlanBatch{batch("one", "", a, b), batch("two", "one", c, a)}}
	testassert.ErrContains(t, CreateReviewPlan(root, p), "two", "gap accepted")
	p.Batches[1] = batch("two", "one", b, c)
	testassert.NoErr(t, CreateReviewPlan(root, p))
}

func TestAdvanceRefusesPlannedSuccessorAndDropBatchesLeavesOneWayOut(t *testing.T) {
	root := tempBoard(t)
	id := gateCard(t, root, "successor")
	a, b, c, d := strings.Repeat("a", 40), strings.Repeat("b", 40), strings.Repeat("c", 40), strings.Repeat("d", 40)
	planned := func(name, previous, base, target string) ReviewPlanBatch {
		return ReviewPlanBatch{BatchID: name, PreviousBatchID: previous, TaskIDs: []string{id}, Base: base, TargetCommit: target, Requirements: noReviewRequirements()}
	}
	p := ReviewPlan{Schema: 1, Sealed: true, PlanID: "plan-successor", Author: "coordinator", Basis: "fixture", CWD: "/repo", ReportLanguage: "en", TaskIDs: []string{id}, Batches: []ReviewPlanBatch{planned("first", "", a, b), planned("second", "first", b, c)}}
	testassert.NoErr(t, CreateReviewPlan(root, p))
	advance := ReviewBatchAdvance{BatchID: "first", ExpectedRevision: 1, Advance: ReviewAdvance{PreviousTarget: b, Target: d, Reason: "fix", Deliveries: map[string]string{d: id}}}
	err := AdvanceReviewBatch(root, advance)
	testassert.False(t, err == nil || !strings.Contains(err.Error(), "extend-plan") || !strings.Contains(err.Error(), "second"), "advance over a successor: %v", err)
	testassert.Err(t, ExtendReviewPlan(root, ReviewPlanExtension{PlanID: p.PlanID, ExpectedRevision: 1, DropBatches: []string{"first"}, Author: "coordinator", Basis: "wrong batch"}), "a drop that is not the tail passed")
	testassert.NoErr(t, ExtendReviewPlan(root, ReviewPlanExtension{PlanID: p.PlanID, ExpectedRevision: 1, DropBatches: []string{"second"}, Author: "coordinator", Basis: "replan"}))
	stored, err := ReadReviewPlan(root, p.PlanID)
	testassert.False(t, err != nil || stored.Sealed || len(stored.Batches) != 1, "%+v %v", stored, err)
	testassert.NoErr(t, AdvanceReviewBatch(root, advance))
	// The record of the dropped batch stays, so its ID cannot return with a new base.
	again := planned("second", "first", d, c)
	testassert.Err(t, ExtendReviewPlan(root, ReviewPlanExtension{PlanID: p.PlanID, ExpectedRevision: stored.Revision + 1, Batch: &again, Author: "coordinator", Basis: "again"}), "dropped ID came back")
}

func TestDropBatchesRefusesABatchThatRan(t *testing.T) {
	root := tempBoard(t)
	id := gateCard(t, root, "drop-ran")
	base, target := archiveInput(nil, "", "PMQA").Base, archiveInput(nil, "", "PMQA").Commit
	head := strings.Repeat("e", 40)
	p := ReviewPlan{Schema: 1, Sealed: true, PlanID: "plan-drop-ran", Author: "coordinator", Basis: "fixture", CWD: "/repo", ReportLanguage: "en", TaskIDs: []string{id}, Batches: []ReviewPlanBatch{
		{BatchID: "keep", TaskIDs: []string{id}, Base: head, TargetCommit: base, Requirements: noReviewRequirements()},
		{BatchID: "batch", PreviousBatchID: "keep", TaskIDs: []string{id}, Base: base, TargetCommit: target, Requirements: archiveRequirements()},
	}}
	testassert.NoErr(t, CreateReviewPlan(root, p))
	testassert.NoErr(t, testassert.ErrOf(deadEndClose(t, root, "keep", map[string]ReviewRoleConclusion{}, nil)))
	gateRun(t, root, archiveInput([]string{id}, "ran", "PMQA"), emptyFindings())
	testassert.ErrContains(t, ExtendReviewPlan(root, ReviewPlanExtension{PlanID: p.PlanID, ExpectedRevision: 1, DropBatches: []string{"batch"}, Author: "coordinator", Basis: "drop"}), "no run", "dropped a batch with a run")
}

func TestMemberExclusionFollowsTheTerminalMove(t *testing.T) {
	root := tempBoard(t)
	ids := []string{gateCard(t, root, "exclude-a"), gateCard(t, root, "exclude-b"), gateCard(t, root, "exclude-c"), gateCard(t, root, "exclude-d")}
	gatePlan(t, root, ids, noReviewRequirements())
	testassert.NoErr(t, testassert.ErrOf(gateClose(t, root, map[string]ReviewRoleConclusion{})))
	deadEndExit(t, root, ids[0], "archived")
	e, ok := deadEndExclusion(t, root, ids[0])
	testassert.False(t, !ok || e.FromState != "working" || e.State != "archived" || e.Result != "cancelled" || e.Decision != "decision-1" || e.PlanID == "" || e.TaskGroup == "", "%+v %v", e, ok)
	deadEndExit(t, root, ids[1], "trash")
	if e, ok = deadEndExclusion(t, root, ids[1]); !ok || e.Result != "trashed" {
		t.Fatalf("%+v %v", e, ok)
	}
	// done is not excluded, done then archived is not either, and trash after done is.
	for _, id := range ids[2:] {
		testassert.NoErr(t, deadEndDone(t, root, id))
		if _, ok = deadEndExclusion(t, root, id); ok {
			t.Fatal("done member excluded")
		}
	}
	deadEndExit(t, root, ids[2], "archived")
	testassert.False(t, testassert.OkOf(deadEndExclusion(t, root, ids[2])), "member archived after done excluded")
	deadEndExit(t, root, ids[3], "trash")
	if e, ok = deadEndExclusion(t, root, ids[3]); !ok || e.FromState != "done" {
		t.Fatalf("%+v %v", e, ok)
	}
}

func TestExclusionNeedsAPlanOrAGroup(t *testing.T) {
	root := tempBoard(t)
	s := transactionCard(t, root, "plain-card", false)
	id := s.Entry.TaskID
	testassert.NoErr(t, testassert.ErrOf(MoveWithOptions(s.Entry, root, "trash", MoveOptions{Result: "trashed", Reason: "清理", Decision: "decision"})))
	testassert.False(t, testassert.OkOf(deadEndExclusion(t, root, id)), "a card of no plan and no group was excluded")
}

func TestPlanWritesSkipMembersThatLeft(t *testing.T) {
	for _, state := range []string{"archived", "trash"} {
		t.Run(state, func(t *testing.T) {
			root := tempBoard(t)
			ids := []string{gateCard(t, root, "stays"), gateCard(t, root, "leaves")}
			gatePlan(t, root, ids, noReviewRequirements())
			deadEndExit(t, root, ids[1], state)
			gone := transactionSnapshot(t, root, ids[1])
			read := func() (copied string) {
				err := WithTransaction(root, reviewScope(ids, true), func(tx *Transaction) error { var e error; copied, e = tx.Read(ids[1], "reviews/plan.json"); return e })
				testassert.NoErr(t, err)
				return copied
			}
			old := read()
			target := strings.Repeat("f", 40)
			advance := ReviewBatchAdvance{BatchID: "batch", ExpectedRevision: 1, Advance: ReviewAdvance{PreviousTarget: strings.Repeat("b", 40), Target: target, Reason: "fix", Deliveries: map[string]string{target: ids[0]}}}
			testassert.NoErr(t, AdvanceReviewBatch(root, advance))
			testassert.False(t, read() != old || transactionSnapshot(t, root, ids[1]).Revision != gone.Revision, "a plan write reached the member that left")
			testassert.NoErr(t, testassert.ErrOf(ReviewTaskProgress(root, ids[0])))
		})
	}
}

func TestMemberArchivedAfterDoneKeepsThePlanWritable(t *testing.T) {
	root := tempBoard(t)
	ids := []string{gateCard(t, root, "late-stays"), gateCard(t, root, "late-done")}
	p := gatePlan(t, root, ids, noReviewRequirements())
	testassert.NoErr(t, testassert.ErrOf(gateClose(t, root, map[string]ReviewRoleConclusion{})))
	testassert.NoErr(t, deadEndDone(t, root, ids[1]))
	deadEndExit(t, root, ids[1], "archived")
	deadEndReclaim(t, root, ids[0])
	stored := deadEndRebind(t, root, ids[0])
	testassert.False(t, stored.PlanID != p.PlanID || len(stored.CycleBatchFrom) != 1, "%+v", stored)
	// The copy of the archived member stays behind; no gate treats that as damage.
	if progress, err := ReviewTaskProgress(root, ids[0]); err != nil || progress.Status != "pending" {
		t.Fatalf("%+v %v", progress, err)
	}
}

func TestDoneGateCoversOnlyMembersNotExcluded(t *testing.T) {
	for _, state := range []string{"archived", "trash"} {
		t.Run(state, func(t *testing.T) {
			root := tempBoard(t)
			ids := []string{gateCard(t, root, "survivor"), gateCard(t, root, "gone")}
			gatePlan(t, root, ids, noReviewRequirements())
			testassert.NoErr(t, testassert.ErrOf(gateClose(t, root, map[string]ReviewRoleConclusion{})))
			// The cycle of the member changes, and it leaves before any rebind.
			deadEndReclaim(t, root, ids[1])
			deadEndExit(t, root, ids[1], state)
			testassert.NoErr(t, deadEndDone(t, root, ids[0]))
		})
	}
}

func TestRunNamesTheMembersThatRemain(t *testing.T) {
	root := tempBoard(t)
	ids := []string{gateCard(t, root, "run-stays"), gateCard(t, root, "run-leaves")}
	gatePlan(t, root, ids, archiveRequirements())
	first := gateRun(t, root, archiveInput(ids, "run-both", "PMQA"), emptyFindings())
	assignGate(t, root, first, map[string][]string{})
	in := archiveInput(ids[:1], "run-early", "PMQA")
	in.PreviousRunID, in.ReviewedCommit = first.RunID, first.Commit
	testassert.Err(t, testassert.ErrOf3(PrepareReviewRun(root, in, nil, nil, archiveOriginals(), "test")), "a run dropped a member that still takes part")
	deadEndExit(t, root, ids[1], "archived")
	second := gateRun(t, root, archiveInput(ids[:1], "run-rest", "PMQA"), emptyFindings())
	assignGate(t, root, second, map[string][]string{})
	roles := map[string]ReviewRoleConclusion{"PMQA": {RunID: second.RunID, PassedAt: second.Commit, Basis: "结论"}}
	superseded := map[string]ReviewSupersededRun{first.RunID: {Replacement: second.RunID, Basis: "并行副本"}}
	testassert.NoErr(t, testassert.ErrOf(deadEndClose(t, root, "batch", roles, superseded)))
	testassert.NoErr(t, deadEndDone(t, root, ids[0]))
}

// The incremental round names fewer members than its predecessor, and holds no
// lock of the member that left.
func TestIncrementalRunAfterAMemberLeft(t *testing.T) {
	root := tempBoard(t)
	ids := []string{gateCard(t, root, "next-stays"), gateCard(t, root, "next-leaves")}
	gatePlan(t, root, ids, archiveRequirements())
	first := gateRun(t, root, archiveInput(ids, "next-first", "PMQA"), deadEndFindings())
	assignGate(t, root, first, map[string][]string{"PMQA-01": {ids[1]}})
	gateRecord(t, root, first, ids[1], deadEndFinding(), "rejected")
	target := strings.Repeat("f", 40)
	advance := ReviewBatchAdvance{BatchID: "batch", ExpectedRevision: 1, Advance: ReviewAdvance{PreviousTarget: first.Commit, Target: target, Reason: "fix", Deliveries: map[string]string{target: ids[0]}}}
	testassert.NoErr(t, AdvanceReviewBatch(root, advance))
	deadEndExit(t, root, ids[1], "trash")
	in := archiveInput(ids[:1], "next-second", "PMQA")
	in.Commit, in.PreviousRunID, in.ReviewedCommit = target, first.RunID, first.Commit
	second := gateRun(t, root, in, emptyFindings())
	assignGate(t, root, second, map[string][]string{})
	testassert.NoErr(t, testassert.ErrOf(gateClose(t, root, map[string]ReviewRoleConclusion{"PMQA": {RunID: second.RunID, PassedAt: second.Commit, Basis: "结论"}})))
	testassert.NoErr(t, deadEndDone(t, root, ids[0]))
}

func TestIncrementalContextAfterAPublishedViewAndAnExit(t *testing.T) {
	root := tempBoard(t)
	ids := []string{gateCard(t, root, "view-stays"), gateCard(t, root, "view-leaves")}
	gatePlan(t, root, ids, archiveRequirements())
	first := gateRun(t, root, archiveInput(ids, "view-first", "PMQA"), emptyFindings())
	assignGate(t, root, first, map[string][]string{})
	deadEndExit(t, root, ids[1], "trash")
	testassert.NoErr(t, testassert.ErrOf(PublishReviewDisposition(root, "batch")))
	testassert.NoErr(t, testassert.ErrOf(ReviewIncrementalContext(root, first.RunID)))
	remaining, err := ReviewRemainingMembers(root, first.TaskIDs)
	testassert.False(t, err != nil || !slices.Equal(remaining, ids[:1]), "%v %v", remaining, err)
}

func TestReplayFinishesARunAfterAMemberLeft(t *testing.T) {
	root := tempBoard(t)
	ids := []string{gateCard(t, root, "replay-stays"), gateCard(t, root, "replay-leaves")}
	gatePlan(t, root, ids, archiveRequirements())
	in := archiveInput(ids, "replay-run", "PMQA")
	if _, fresh, err := PrepareReviewRun(root, in, nil, nil, archiveOriginals(), "test"); err != nil || !fresh {
		t.Fatalf("%v %v", fresh, err)
	}
	deadEndExit(t, root, ids[1], "archived")
	if _, fresh, err := PrepareReviewRun(root, in, nil, nil, archiveOriginals(), "test"); err != nil || fresh {
		t.Fatalf("replay: %v %v", fresh, err)
	}
}

func TestPublicationSkipsAMemberThatLeftDuringTheRun(t *testing.T) {
	root := tempBoard(t)
	ids := []string{gateCard(t, root, "pub-stays"), gateCard(t, root, "pub-leaves")}
	gatePlan(t, root, ids, archiveRequirements())
	run, _, err := PrepareReviewRun(root, archiveInput(ids, "pub-run", "PMQA"), nil, nil, archiveOriginals(), "test")
	testassert.NoErr(t, err)
	run.LaunchStatus, run.ExecutionStatus = "started", "ok"
	if run, err = FinalizeReviewRun(root, run, structuredReport(emptyFindings())); err != nil {
		t.Fatal(err)
	}
	deadEndExit(t, root, ids[1], "archived")
	published := publishRun(t, root, run.RunID)
	testassert.False(t, !allPublished(published) || !slices.Equal(published.SkippedMembers, ids[1:]), "%+v %v", published.Published, published.SkippedMembers)
	if problems, err := CheckReviewEvidence(root, ids); err != nil || len(problems) != 0 {
		t.Fatalf("%+v %v", problems, err)
	}
	assignGate(t, root, published, map[string][]string{})
	testassert.NoErr(t, testassert.ErrOf(gateClose(t, root, map[string]ReviewRoleConclusion{"PMQA": {RunID: run.RunID, PassedAt: run.Commit, Basis: "结论"}})))
	testassert.NoErr(t, deadEndDone(t, root, ids[0]))
}

func TestBatchWithNoMemberLeftNeitherWaitsNorBreaksTheChain(t *testing.T) {
	root := tempBoard(t)
	ids := []string{gateCard(t, root, "void-stays"), gateCard(t, root, "void-leaves")}
	a, b, c := strings.Repeat("a", 40), strings.Repeat("b", 40), strings.Repeat("c", 40)
	p := ReviewPlan{Schema: 1, Sealed: true, PlanID: "plan-void", Author: "coordinator", Basis: "fixture", CWD: "/repo", ReportLanguage: "en", TaskIDs: ids, Batches: []ReviewPlanBatch{
		{BatchID: "void", TaskIDs: ids[1:], Base: a, TargetCommit: b, Requirements: archiveRequirements()},
		{BatchID: "rest", PreviousBatchID: "void", TaskIDs: ids[:1], Base: b, TargetCommit: c, Requirements: noReviewRequirements()},
	}}
	testassert.NoErr(t, CreateReviewPlan(root, p))
	deadEndExit(t, root, ids[1], "trash")
	testassert.NoErr(t, testassert.ErrOf(deadEndClose(t, root, "rest", map[string]ReviewRoleConclusion{}, nil)))
	testassert.NoErr(t, deadEndDone(t, root, ids[0]))
}

func withdrawal(id string, run ReviewRun, exclusion string) ReviewDisposition {
	return ReviewDisposition{RecordID: "withdrawn-" + id, RunID: run.RunID, FindingID: "PMQA-01", BatchID: run.BatchID, TaskID: id, Author: "coordinator", ReportHash: run.Hashes["report.md"], Original: "原始发现", Status: "withdrawn", Basis: "成员已退出", Withdrawal: &ReviewWithdrawal{ExclusionID: exclusion, Decision: "decision-2"}}
}

func TestWithdrawnClosesTheFindingOfAnExcludedMember(t *testing.T) {
	for _, state := range []string{"archived", "trash"} {
		t.Run(state, func(t *testing.T) {
			root := tempBoard(t)
			ids := []string{gateCard(t, root, "author"), gateCard(t, root, "orphan")}
			gatePlan(t, root, ids, archiveRequirements())
			run := gateRun(t, root, archiveInput(ids, "finding-run", "PMQA"), deadEndFindings())
			assignGate(t, root, run, map[string][]string{"PMQA-01": {ids[1]}})
			live := transactionSnapshot(t, root, ids[1])
			testassert.ErrContains(t, SubmitReviewDisposition(root, withdrawal(ids[1], run, "any"), live.Revision), "excluded member", "withdrawn on a live member")
			deadEndExit(t, root, ids[1], state)
			gone := transactionSnapshot(t, root, ids[1])
			progress, err := ReviewTaskProgress(root, ids[1])
			testassert.False(t, err != nil || progress.Status != "excluded" || progress.Exclusion == nil || len(progress.Pending) != 1, "%+v %v", progress, err)
			testassert.ErrContains(t, testassert.ErrOf(PublishReviewDisposition(root, "batch")), "withdrawn", "aggregate before the withdrawal")
			testassert.Err(t, SubmitReviewDisposition(root, withdrawal(ids[1], run, "wrong"), gone.Revision), "wrong exclusion accepted")
			noDecision := withdrawal(ids[1], run, progress.Exclusion.ExclusionID)
			noDecision.Withdrawal.Decision = " "
			testassert.Err(t, SubmitReviewDisposition(root, noDecision, gone.Revision), "blank decision accepted")
			d := withdrawal(ids[1], run, progress.Exclusion.ExclusionID)
			testassert.NoErr(t, SubmitReviewDisposition(root, d, gone.Revision))
			testassert.NoErr(t, SubmitReviewDisposition(root, d, gone.Revision), "replay")
			testassert.Eq(t, transactionSnapshot(t, root, ids[1]).Revision, gone.Revision, "the withdrawal wrote the card")
			v, err := PublishReviewDisposition(root, "batch")
			testassert.NoErr(t, err)
			testassert.False(t, len(v.Runs) != 1 || len(v.Runs[0].Withdrawn) != 1 || v.Runs[0].Withdrawn[0].Status != "withdrawn", "%+v", v.Runs)
			testassert.NoErr(t, testassert.ErrOf(gateClose(t, root, map[string]ReviewRoleConclusion{"PMQA": {RunID: run.RunID, PassedAt: run.Commit, Basis: "结论"}})))
			testassert.NoErr(t, deadEndDone(t, root, ids[0]))
		})
	}
}

func TestAssignmentRefusesAnExcludedMember(t *testing.T) {
	root := tempBoard(t)
	ids := []string{gateCard(t, root, "assign-stays"), gateCard(t, root, "assign-gone")}
	gatePlan(t, root, ids, archiveRequirements())
	run := gateRun(t, root, archiveInput(ids, "assign-run", "PMQA"), deadEndFindings())
	deadEndExit(t, root, ids[1], "trash")
	a := ReviewAssignment{RunID: run.RunID, BatchID: run.BatchID, Author: "coordinator", Basis: "分配", Items: map[string][]string{"PMQA-01": {ids[1]}}}
	testassert.ErrContains(t, AssignReviewFindings(root, a), ids[1], "assigned to an excluded member")
	a.Items["PMQA-01"] = []string{ids[0]}
	testassert.NoErr(t, AssignReviewFindings(root, a))
}

func TestReboundCycleNeedsABatchBeforeDone(t *testing.T) {
	cases := []struct {
		name  string
		batch func(p ReviewPlan, id string) ReviewPlanBatch
		close func(t *testing.T, root, id string)
	}{
		{"not applicable", func(p ReviewPlan, id string) ReviewPlanBatch {
			return ReviewPlanBatch{BatchID: "cycle", PreviousBatchID: "batch", TaskIDs: []string{id}, Base: p.Batches[0].TargetCommit, TargetCommit: strings.Repeat("f", 40), Requirements: noReviewRequirements()}
		}, func(t *testing.T, root, _ string) {
			testassert.NoErr(t, testassert.ErrOf(deadEndClose(t, root, "cycle", map[string]ReviewRoleConclusion{}, nil)))
		}},
		{"actual review", func(p ReviewPlan, id string) ReviewPlanBatch {
			return ReviewPlanBatch{BatchID: "cycle", PreviousBatchID: "batch", TaskIDs: []string{id}, Base: p.Batches[0].TargetCommit, TargetCommit: strings.Repeat("f", 40), Requirements: archiveRequirements()}
		}, func(t *testing.T, root, id string) {
			in := archiveInput([]string{id}, "cycle-run", "PMQA")
			in.BatchID, in.Base, in.Commit = "cycle", archiveInput(nil, "", "PMQA").Commit, strings.Repeat("f", 40)
			run := gateRun(t, root, in, emptyFindings())
			assignGate(t, root, run, map[string][]string{})
			roles := map[string]ReviewRoleConclusion{"PMQA": {RunID: run.RunID, PassedAt: run.Commit, Basis: "结论"}}
			testassert.NoErr(t, testassert.ErrOf(deadEndClose(t, root, "cycle", roles, nil)))
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			root := tempBoard(t)
			ids := []string{gateCard(t, root, "rebound"), gateCard(t, root, "delivered")}
			gatePlan(t, root, ids, noReviewRequirements())
			testassert.NoErr(t, testassert.ErrOf(gateClose(t, root, map[string]ReviewRoleConclusion{})))
			testassert.NoErr(t, deadEndDone(t, root, ids[1]))
			deadEndReclaim(t, root, ids[0])
			p := deadEndRebind(t, root, ids[0])
			if err := deadEndDone(t, root, ids[0]); err == nil || !strings.Contains(err.Error(), "cycle-batch:"+ids[0]) || !strings.Contains(err.Error(), "extend-plan") {
				t.Fatalf("rebind alone passed done: %v", err)
			}
			progress, err := ReviewTaskProgress(root, ids[0])
			testassert.False(t, err != nil || !slices.ContainsFunc(progress.NextActions, func(a ReviewNextAction) bool { return a.Action == "append-cycle-batch" && a.TaskID == ids[0] }), "%+v %v", progress, err)
			batch := c.batch(p, ids[0])
			foreign := batch
			foreign.TaskIDs = ids[1:]
			testassert.Err(t, ExtendReviewPlan(root, ReviewPlanExtension{PlanID: p.PlanID, ExpectedRevision: p.Revision, Batch: &foreign, Author: "coordinator", Basis: "wrong member"}), "a sealed plan took a batch no rebound cycle needs")
			testassert.NoErr(t, ExtendReviewPlan(root, ReviewPlanExtension{PlanID: p.PlanID, ExpectedRevision: p.Revision, Batch: &batch, Author: "coordinator", Basis: "new cycle"}))
			if progress, err = ReviewTaskProgress(root, ids[1]); err != nil || progress.Status != "closed" {
				t.Fatalf("the done member reads a later batch: %+v %v", progress, err)
			}
			c.close(t, root, ids[0])
			testassert.NoErr(t, deadEndDone(t, root, ids[0]))
		})
	}
}

func TestPlanInputCannotForgeCycleBatches(t *testing.T) {
	root := tempBoard(t)
	id := gateCard(t, root, "forged-from")
	p := ReviewPlan{Schema: 1, Sealed: true, PlanID: "plan-forged", Author: "coordinator", Basis: "fixture", CWD: "/repo", ReportLanguage: "en", TaskIDs: []string{id}, CycleBatchFrom: map[string]int{id: 0}, Batches: []ReviewPlanBatch{{BatchID: "batch", TaskIDs: []string{id}, Base: strings.Repeat("a", 40), TargetCommit: strings.Repeat("b", 40), Requirements: noReviewRequirements()}}}
	testassert.NoErr(t, CreateReviewPlan(root, p))
	if stored, err := ReadReviewPlan(root, p.PlanID); err != nil || stored.CycleBatchFrom != nil {
		t.Fatalf("%+v %v", stored, err)
	}
}

func TestSealedPlanTakesNoBatchWithoutAReboundCycle(t *testing.T) {
	root := tempBoard(t)
	id := gateCard(t, root, "sealed")
	p := gatePlan(t, root, []string{id}, noReviewRequirements())
	testassert.NoErr(t, testassert.ErrOf(gateClose(t, root, map[string]ReviewRoleConclusion{})))
	batch := ReviewPlanBatch{BatchID: "more", PreviousBatchID: "batch", TaskIDs: []string{id}, Base: p.Batches[0].TargetCommit, TargetCommit: strings.Repeat("f", 40), Requirements: noReviewRequirements()}
	testassert.Err(t, ExtendReviewPlan(root, ReviewPlanExtension{PlanID: p.PlanID, ExpectedRevision: p.Revision, Batch: &batch, Author: "c", Basis: "more"}), "sealed plan took a batch")
}

func TestDroppingTheOpenBatchOfAReboundCycleOwesItAgain(t *testing.T) {
	root := tempBoard(t)
	id := gateCard(t, root, "drop-owed")
	a, b, c := strings.Repeat("a", 40), strings.Repeat("b", 40), strings.Repeat("c", 40)
	p := ReviewPlan{Schema: 1, Sealed: true, PlanID: "plan-drop-owed", Author: "coordinator", Basis: "fixture", CWD: "/repo", ReportLanguage: "en", TaskIDs: []string{id}, Batches: []ReviewPlanBatch{
		{BatchID: "old", TaskIDs: []string{id}, Base: a, TargetCommit: b, Requirements: noReviewRequirements()},
		{BatchID: "open", PreviousBatchID: "old", TaskIDs: []string{id}, Base: b, TargetCommit: c, Requirements: noReviewRequirements()},
	}}
	testassert.NoErr(t, CreateReviewPlan(root, p))
	testassert.NoErr(t, testassert.ErrOf(deadEndClose(t, root, "old", map[string]ReviewRoleConclusion{}, nil)))
	deadEndReclaim(t, root, id)
	rebound := deadEndRebind(t, root, id)
	testassert.NoErr(t, ExtendReviewPlan(root, ReviewPlanExtension{PlanID: p.PlanID, ExpectedRevision: rebound.Revision, DropBatches: []string{"open"}, Author: "coordinator", Basis: "drop"}))
	testassert.NoErr(t, ExtendReviewPlan(root, ReviewPlanExtension{PlanID: p.PlanID, ExpectedRevision: rebound.Revision + 1, Seal: true, Author: "coordinator", Basis: "seal"}))
	testassert.ErrContains(t, deadEndDone(t, root, id), "cycle-batch:"+id, "the old closure passed done for the new cycle")
}

func TestReplacementBatchCoversACycleAfterADropOfSeveralBatches(t *testing.T) {
	root := tempBoard(t)
	ids := []string{gateCard(t, root, "several-a"), gateCard(t, root, "several-b")}
	a, b, c, d := strings.Repeat("a", 40), strings.Repeat("b", 40), strings.Repeat("c", 40), strings.Repeat("d", 40)
	p := ReviewPlan{Schema: 1, Sealed: true, PlanID: "plan-several", Author: "coordinator", Basis: "fixture", CWD: "/repo", ReportLanguage: "en", TaskIDs: ids, Batches: []ReviewPlanBatch{
		{BatchID: "both", TaskIDs: ids, Base: a, TargetCommit: b, Requirements: noReviewRequirements()},
		{BatchID: "only-b", PreviousBatchID: "both", TaskIDs: ids[1:], Base: b, TargetCommit: c, Requirements: noReviewRequirements()},
		{BatchID: "only-a", PreviousBatchID: "only-b", TaskIDs: ids[:1], Base: c, TargetCommit: d, Requirements: noReviewRequirements()},
	}}
	testassert.NoErr(t, CreateReviewPlan(root, p))
	testassert.NoErr(t, testassert.ErrOf(deadEndClose(t, root, "both", map[string]ReviewRoleConclusion{}, nil)))
	deadEndReclaim(t, root, ids[0])
	rebound := deadEndRebind(t, root, ids[0])
	testassert.Eq(t, rebound.CycleBatchFrom[ids[0]], 2, "%+v", rebound.CycleBatchFrom)
	testassert.NoErr(t, ExtendReviewPlan(root, ReviewPlanExtension{PlanID: p.PlanID, ExpectedRevision: rebound.Revision, DropBatches: []string{"only-b", "only-a"}, Author: "coordinator", Basis: "drop"}))
	replacement := ReviewPlanBatch{BatchID: "replacement", PreviousBatchID: "both", TaskIDs: ids[:1], Base: b, TargetCommit: d, Requirements: noReviewRequirements()}
	testassert.NoErr(t, ExtendReviewPlan(root, ReviewPlanExtension{PlanID: p.PlanID, ExpectedRevision: rebound.Revision + 1, Batch: &replacement, Seal: true, Author: "coordinator", Basis: "replace"}))
	testassert.NoErr(t, testassert.ErrOf(deadEndClose(t, root, "replacement", map[string]ReviewRoleConclusion{}, nil)))
	testassert.NoErr(t, deadEndDone(t, root, ids[0]))
}

func TestReboundWhileABatchIsOpenOwesNoNewBatch(t *testing.T) {
	root := tempBoard(t)
	id := gateCard(t, root, "open-rebind")
	gatePlan(t, root, []string{id}, noReviewRequirements())
	deadEndReclaim(t, root, id)
	deadEndRebind(t, root, id)
	testassert.NoErr(t, testassert.ErrOf(gateClose(t, root, map[string]ReviewRoleConclusion{})))
	testassert.NoErr(t, deadEndDone(t, root, id))
}

func TestPruneRemovesExclusionWithItsPlan(t *testing.T) {
	root := tempBoard(t)
	ids := []string{gateCard(t, root, "prune-a"), gateCard(t, root, "prune-b")}
	gatePlan(t, root, ids, noReviewRequirements())
	name := func(id string) string { return control(root, "groups", reviewControlGroup, "exclusions", id+".json") }
	deadEndExit(t, root, ids[0], "archived")
	testassert.NoErr(t, testassert.ErrOf(os.Stat(name(ids[0]))), "exclusion removed with a live plan")
	deadEndExit(t, root, ids[1], "archived")
	for _, id := range ids {
		if _, err := os.Stat(name(id)); !os.IsNotExist(err) {
			t.Fatalf("exclusion kept: %v", err)
		}
	}
}

// deadEndReconcile reports the block of a member as the failure it is. It keeps
// reconciling from the last stored checkpoint, because a block advances it.
func deadEndReconcile(t *testing.T, root string, c CoordinatorCheckpoint) error {
	t.Helper()
	stored, err := ReadCoordinatorCheckpoint(root, c.GroupID)
	testassert.NoErr(t, err)
	next, err := ReconcileCoordinator(context.Background(), root, coordinatorRequest(t, root, stored), nil)
	if err != nil {
		return err
	}
	if blocked := next.BlockedMembers(); len(blocked) > 0 {
		return errors.New(next.Members[blocked[0]].Blocked.Reason)
	}
	return nil
}

func TestCoordinatorTerminalBranchNeedsTheExclusionRecord(t *testing.T) {
	root := tempBoard(t)
	ids := []string{recoveryMember(t, root, "term-a"), recoveryMember(t, root, "term-b")}
	c := coordinatorClaim(t, root, ids...)
	c, err := ReconcileCoordinator(context.Background(), root, coordinatorRequest(t, root, c), nil)
	testassert.NoErr(t, err)
	deadEndExit(t, root, ids[1], "trash")
	path := control(root, "groups", reviewControlGroup, "exclusions", ids[1]+".json")
	saved, err := os.ReadFile(path)
	testassert.NoErr(t, err)
	testassert.NoErr(t, os.Remove(path))
	testassert.ErrContains(t, deadEndReconcile(t, root, c), "no exclusion record", "missing exclusion passed")
	var e ReviewExclusion
	testassert.NoErr(t, json.Unmarshal(saved, &e))
	e.Result = "cancelled"
	testassert.NoErr(t, os.WriteFile(path, []byte(reviewJSON(e)), 0o600))
	testassert.ErrContains(t, deadEndReconcile(t, root, c), "does not match", "forged exclusion passed")
	testassert.NoErr(t, os.WriteFile(path, saved, 0o600))
	testassert.NoErr(t, deadEndReconcile(t, root, c))
}

func TestCoordinatorLegacyTerminalMemberKeepsResultOnlyCheck(t *testing.T) {
	root := tempBoard(t)
	id := coordinatorCard(t, root, "legacy-member").Entry.TaskID
	coordinatorCard(t, root, "legacy-peer")
	deadEndExit(t, root, id, "archived")
	testassert.NoErr(t, os.Remove(control(root, "groups", reviewControlGroup, "exclusions", id+".json")))
	s := transactionSnapshot(t, root, id)
	err := WithTransaction(root, LockScope{Groups: []string{reviewControlGroup, taskStartGroup}, Tasks: []string{id}, ReadOnly: true}, func(tx *Transaction) error {
		return verifyTerminalExit(tx, s, executionLedger{task: id})
	})
	testassert.NoErr(t, err)
}

func TestCoordinatorMemberArchivedAfterDoneNeedsNoExclusion(t *testing.T) {
	root := tempBoard(t)
	id := gateCard(t, root, "after-done")
	gatePlan(t, root, []string{id}, noReviewRequirements())
	testassert.NoErr(t, testassert.ErrOf(gateClose(t, root, map[string]ReviewRoleConclusion{})))
	testassert.NoErr(t, deadEndDone(t, root, id))
	deadEndExit(t, root, id, "archived")
	s := transactionSnapshot(t, root, id)
	check := func(l executionLedger) error {
		return WithTransaction(root, LockScope{Groups: []string{reviewControlGroup}, Tasks: []string{id}, ReadOnly: true}, func(tx *Transaction) error {
			return verifyTerminalExit(tx, s, l)
		})
	}
	stored := executionLedger{task: id, chain: []ExecutionTransition{{}}}
	testassert.NoErr(t, check(stored))
	if s.Text = strings.Replace(s.Text, "- RESULT: completed", "- RESULT: cancelled", 1); check(stored) == nil {
		t.Fatal("a stored chain with no exclusion passed")
	}
}

func TestHintsNameTheRealWayOut(t *testing.T) {
	t.Setenv(config.EnvLang, "en")
	t.Setenv(config.EnvLangCLI, "1")
	config.ApplyLanguageArgument([]string{"kander", "--lang", "en"})
	t.Run("T-04 stale dispatch", func(t *testing.T) {
		for _, id := range []string{"board.dispatch_conflict", "launch.dispatch_pending"} {
			testassert.Contains(t, catalogText(id, "dispatch-1"), "kander dispatch fail", "%s", id)
		}
	})
	t.Run("T-05 wrap-up grant", func(t *testing.T) {
		text := catalogText("board.wrap_up_grant_hint")
		for _, want := range []string{"no renewal", "report.md", "kander dispatch fail"} {
			testassert.Contains(t, text, want, "%s: %s", want, text)
		}
	})
	t.Run("T-09 interrupted run", func(t *testing.T) {
		root := tempBoard(t)
		id := archiveCard(t, root, "input-conflict")
		in := archiveInput([]string{id}, "replay", "PMQA")
		testassert.NoErr(t, testassert.ErrOf3(PrepareReviewRun(root, in, archiveRequirements(), nil, archiveOriginals(), "test")))
		in.Model = "other"
		_, _, err := PrepareReviewRun(root, in, archiveRequirements(), nil, archiveOriginals(), "test")
		testassert.False(t, err == nil || !strings.Contains(err.Error(), "input conflict") || !strings.Contains(err.Error(), "--run-id"), "replay hint: %v", err)
		testassert.NotContains(t, catalogText("board.review_task_context_frozen_no_snapshot", "batch"), "start a new batch", "impossible hint")
	})
	t.Run("T-10 moved worktree", func(t *testing.T) {
		root := tempBoard(t)
		id := gateCard(t, root, "moved")
		gatePlan(t, root, []string{id}, archiveRequirements())
		in := archiveInput([]string{id}, "moved-run", "PMQA")
		in.CWD = "/moved"
		_, _, err := PrepareReviewRun(root, in, nil, nil, archiveOriginals(), "test")
		testassert.ErrContains(t, err, "recreate the worktree at /repo", "worktree hint")
	})
}

// catalogText reads a message by ID. A test's t shadows the package helper.
func catalogText(id string, args ...any) string { return t(id, args...) }
