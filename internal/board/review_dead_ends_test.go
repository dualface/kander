package board

import (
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

func deadEndFindings() ReviewFindings { return findingsWith([]ReviewFinding{deadEndFinding()}) }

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
	mustPutSpec(t, root, id, strings.Replace(s.Text, "## SUMMARY\n\n<FILL_IN>", "## SUMMARY\n\nFixture completion.", 1))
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
	mustMove(t, root, transactionSnapshot(t, root, id).Entry, state, MoveOptions{Result: result, Reason: "用户取消", Decision: "decision-1"})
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
	moved := mustMove(t, root, transactionSnapshot(t, root, id).Entry, "review", MoveOptions{})
	mustMove(t, root, moved, "working", MoveOptions{Owner: "claude", Decision: "user-reclaim"})
}

func deadEndRebind(t *testing.T, root, id string) ReviewPlan {
	t.Helper()
	progress := mustTaskProgress(t, root, id)
	testassert.NotEq(t, len(progress.RebindCycles), 0, "%+v", progress)

	p := mustReadPlan(t, root, progress.PlanID)
	testassert.NoErr(t, ExtendReviewPlan(root, ReviewPlanExtension{PlanID: p.PlanID, ExpectedRevision: p.Revision, RebindCycles: progress.RebindCycles, Author: "coordinator", Basis: "rebind"}))

	return mustReadPlan(t, root, p.PlanID)
}

func TestReviewRunOutsidePlanRefusedBeforeTheBatchExists(t *testing.T) {
	t.Parallel()
	root, id, p := seedGateBoard(t, "stray-refused", archiveRequirements())
	input := archiveInput([]string{id}, "stray-run", "PMQA")
	input.BatchID = "stray"
	_, _, err := PrepareReviewRun(root, input, archiveRequirements(), nil, archiveOriginals(), "test")
	testassert.False(t, err == nil || !strings.Contains(err.Error(), "extend-plan") || !strings.Contains(err.Error(), p.PlanID), "stray batch: %v", err)
	testassert.Err(t, testassert.ErrOf(ReadReviewBatch(root, "stray")), "refused run left a batch")

	_, exists, err := LookupReviewRun(root, "stray-run")
	testassert.NoErr(t, err)
	testassert.False(t, exists, "refused run persisted")
}

func TestSupersedeRecordClosesTwoRootRuns(t *testing.T) {
	t.Parallel()
	root, id, _ := seedGateBoard(t, "two-roots", archiveRequirements())
	old := archiveInput([]string{id}, "root-old", "PMQA")
	first := gateRun(t, root, old, deadEndFindings())
	assignGate(t, root, first, map[string][]string{"PMQA-01": {id}})
	next := archiveInput([]string{id}, "root-new", "PMQA")
	next.Reviewer = "claude"
	second := gateRun(t, root, next, emptyFindings())
	assignGate(t, root, second, map[string][]string{})
	roles := map[string]ReviewRoleConclusion{"PMQA": {RunID: second.RunID, PassedAt: second.Commit, Basis: "换 reviewer 后的结论"}}
	entry := ReviewSupersededRun{Replacement: second.RunID, Basis: "reviewer 不再可用"}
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
	t.Parallel()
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
	t.Parallel()
	root := memBoard(t)
	id := gateCard(t, root, "chain-gap")
	batch := func(name, previous, base, target string) ReviewPlanBatch {
		return ReviewPlanBatch{BatchID: name, PreviousBatchID: previous, TaskIDs: []string{id}, Base: base, TargetCommit: target, Requirements: noReviewRequirements()}
	}
	a, b, c := sha("a"), sha("b"), sha("c")
	p := ReviewPlan{Schema: 1, Sealed: true, PlanID: "plan-gap", Author: "coordinator", Basis: "fixture", CWD: "/repo", ReportLanguage: "en", TaskIDs: []string{id}, Batches: []ReviewPlanBatch{batch("one", "", a, b), batch("two", "one", c, a)}}
	testassert.ErrContains(t, CreateReviewPlan(root, p), "two", "gap accepted")

	p.Batches[1] = batch("two", "one", b, c)
	testassert.NoErr(t, CreateReviewPlan(root, p))
}

func TestAdvanceRefusesPlannedSuccessorAndDropBatchesLeavesOneWayOut(t *testing.T) {
	t.Parallel()
	root := memBoard(t)
	id := gateCard(t, root, "successor")
	a, b, c, d := sha("a"), sha("b"), sha("c"), sha("d")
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

	stored := mustReadPlan(t, root, p.PlanID)
	testassert.False(t, stored.Sealed || len(stored.Batches) != 1, "%+v", stored)
	testassert.NoErr(t, AdvanceReviewBatch(root, advance))

	again := planned("second", "first", d, c)
	testassert.Err(t, ExtendReviewPlan(root, ReviewPlanExtension{PlanID: p.PlanID, ExpectedRevision: stored.Revision + 1, Batch: &again, Author: "coordinator", Basis: "again"}), "dropped ID came back")
}

func TestDropBatchesRefusesABatchThatRan(t *testing.T) {
	t.Parallel()
	root := memBoard(t)
	id := gateCard(t, root, "drop-ran")
	base, target := archiveInput(nil, "", "PMQA").Base, archiveInput(nil, "", "PMQA").Commit
	p := ReviewPlan{Schema: 1, Sealed: true, PlanID: "plan-drop-ran", Author: "coordinator", Basis: "fixture", CWD: "/repo", ReportLanguage: "en", TaskIDs: []string{id}, Batches: []ReviewPlanBatch{
		{BatchID: "keep", TaskIDs: []string{id}, Base: sha("e"), TargetCommit: base, Requirements: noReviewRequirements()},
		{BatchID: "batch", PreviousBatchID: "keep", TaskIDs: []string{id}, Base: base, TargetCommit: target, Requirements: archiveRequirements()},
	}}
	testassert.NoErr(t, CreateReviewPlan(root, p))

	mustCloseNA(t, root, "keep")
	gateRun(t, root, archiveInput([]string{id}, "ran", "PMQA"), emptyFindings())
	testassert.ErrContains(t, ExtendReviewPlan(root, ReviewPlanExtension{PlanID: p.PlanID, ExpectedRevision: 1, DropBatches: []string{"batch"}, Author: "coordinator", Basis: "drop"}), "no run", "dropped a batch with a run")
}

func TestExclusionNeedsAPlanOrAGroup(t *testing.T) {
	t.Parallel()
	root := memBoard(t)
	s := transactionCard(t, root, "plain-card", false)
	mustMove(t, root, s.Entry, "trash", MoveOptions{Result: "trashed", Reason: "清理", Decision: "decision"})
	testassert.False(t, testassert.OkOf(deadEndExclusion(t, root, s.Entry.TaskID)), "a card of no plan and no group was excluded")
}

func TestReboundCycleNeedsABatchBeforeDone(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name  string
		reqs  map[string]string
		close func(t *testing.T, root, id string)
	}{
		{"not applicable", noReviewRequirements(), func(t *testing.T, root, _ string) { mustCloseNA(t, root, "cycle") }},
		{"actual review", archiveRequirements(), func(t *testing.T, root, id string) {
			in := archiveInput([]string{id}, "cycle-run", "PMQA")
			in.BatchID, in.Base, in.Commit = "cycle", archiveInput(nil, "", "PMQA").Commit, sha("f")
			run := gateRun(t, root, in, emptyFindings())
			assignGate(t, root, run, map[string][]string{})
			testassert.NoErr(t, testassert.ErrOf(deadEndClose(t, root, "cycle", map[string]ReviewRoleConclusion{"PMQA": {RunID: run.RunID, PassedAt: run.Commit, Basis: "结论"}}, nil)))
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			root, ids, _ := seedGateCards(t, noReviewRequirements(), "rebound")
			mustCloseNA(t, root, "batch")

			deadEndReclaim(t, root, ids[0])
			p := deadEndRebind(t, root, ids[0])
			err := deadEndDone(t, root, ids[0])
			testassert.False(t, err == nil || !strings.Contains(err.Error(), "cycle-batch:"+ids[0]) || !strings.Contains(err.Error(), "extend-plan"), "rebind alone passed done: %v", err)

			progress := mustTaskProgress(t, root, ids[0])
			testassert.True(t, slices.ContainsFunc(progress.NextActions, func(a ReviewNextAction) bool {
				return a.Action == "append-cycle-batch" && a.TaskID == ids[0]
			}), "%+v", progress)

			batch := ReviewPlanBatch{BatchID: "cycle", PreviousBatchID: "batch", TaskIDs: []string{ids[0]}, Base: p.Batches[0].TargetCommit, TargetCommit: sha("f"), Requirements: c.reqs}
			foreign := batch
			foreign.TaskIDs = []string{gateCard(t, root, "foreign")}
			testassert.Err(t, ExtendReviewPlan(root, ReviewPlanExtension{PlanID: p.PlanID, ExpectedRevision: p.Revision, Batch: &foreign, Author: "coordinator", Basis: "wrong member"}), "a sealed plan took a batch no rebound cycle needs")
			testassert.NoErr(t, ExtendReviewPlan(root, ReviewPlanExtension{PlanID: p.PlanID, ExpectedRevision: p.Revision, Batch: &batch, Author: "coordinator", Basis: "new cycle"}))

			c.close(t, root, ids[0])
			testassert.NoErr(t, deadEndDone(t, root, ids[0]))
		})
	}
}

func TestPlanInputCannotForgeCycleBatches(t *testing.T) {
	t.Parallel()
	root := memBoard(t)
	id := gateCard(t, root, "forged-from")
	p := ReviewPlan{Schema: 1, Sealed: true, PlanID: "plan-forged", Author: "coordinator", Basis: "fixture", CWD: "/repo", ReportLanguage: "en", TaskIDs: []string{id}, CycleBatchFrom: map[string]int{id: 0}, Batches: []ReviewPlanBatch{{BatchID: "batch", TaskIDs: []string{id}, Base: sha("a"), TargetCommit: sha("b"), Requirements: noReviewRequirements()}}}
	testassert.NoErr(t, CreateReviewPlan(root, p))
	testassert.Nil(t, mustReadPlan(t, root, p.PlanID).CycleBatchFrom)
}

func TestSealedPlanTakesNoBatchWithoutAReboundCycle(t *testing.T) {
	t.Parallel()
	root, id, p := seedGateBoard(t, "sealed", noReviewRequirements())
	mustCloseNA(t, root, "batch")
	batch := ReviewPlanBatch{BatchID: "more", PreviousBatchID: "batch", TaskIDs: []string{id}, Base: p.Batches[0].TargetCommit, TargetCommit: sha("f"), Requirements: noReviewRequirements()}
	testassert.Err(t, ExtendReviewPlan(root, ReviewPlanExtension{PlanID: p.PlanID, ExpectedRevision: p.Revision, Batch: &batch, Author: "c", Basis: "more"}), "sealed plan took a batch")
}

func TestDroppingTheOpenBatchOfAReboundCycleOwesItAgain(t *testing.T) {
	t.Parallel()
	root := memBoard(t)
	id := gateCard(t, root, "drop-owed")
	a, b, c := sha("a"), sha("b"), sha("c")
	p := ReviewPlan{Schema: 1, Sealed: true, PlanID: "plan-drop-owed", Author: "coordinator", Basis: "fixture", CWD: "/repo", ReportLanguage: "en", TaskIDs: []string{id}, Batches: []ReviewPlanBatch{{BatchID: "old", TaskIDs: []string{id}, Base: a, TargetCommit: b, Requirements: noReviewRequirements()}, {BatchID: "open", PreviousBatchID: "old", TaskIDs: []string{id}, Base: b, TargetCommit: c, Requirements: noReviewRequirements()}}}
	testassert.NoErr(t, CreateReviewPlan(root, p))

	mustCloseNA(t, root, "old")
	deadEndReclaim(t, root, id)
	rebound := deadEndRebind(t, root, id)
	testassert.NoErr(t, ExtendReviewPlan(root, ReviewPlanExtension{PlanID: p.PlanID, ExpectedRevision: rebound.Revision, DropBatches: []string{"open"}, Author: "coordinator", Basis: "drop"}))
	testassert.NoErr(t, ExtendReviewPlan(root, ReviewPlanExtension{PlanID: p.PlanID, ExpectedRevision: rebound.Revision + 1, Seal: true, Author: "coordinator", Basis: "seal"}))
	testassert.ErrContains(t, deadEndDone(t, root, id), "cycle-batch:"+id, "the old closure passed done for the new cycle")
}

func TestReplacementBatchCoversACycleAfterADropOfSeveralBatches(t *testing.T) {
	t.Parallel()
	root := memBoard(t)
	ids := []string{gateCard(t, root, "several-a")}
	a, b, c, d := sha("a"), sha("b"), sha("c"), sha("d")
	p := ReviewPlan{Schema: 1, Sealed: true, PlanID: "plan-several", Author: "coordinator", Basis: "fixture", CWD: "/repo", ReportLanguage: "en", TaskIDs: ids, Batches: []ReviewPlanBatch{
		{BatchID: "both", TaskIDs: ids, Base: a, TargetCommit: b, Requirements: noReviewRequirements()},
		{BatchID: "only-b", PreviousBatchID: "both", TaskIDs: ids, Base: b, TargetCommit: c, Requirements: noReviewRequirements()},
		{BatchID: "only-a", PreviousBatchID: "only-b", TaskIDs: ids[:1], Base: c, TargetCommit: d, Requirements: noReviewRequirements()},
	}}
	testassert.NoErr(t, CreateReviewPlan(root, p))

	mustCloseNA(t, root, "both")
	deadEndReclaim(t, root, ids[0])
	rebound := deadEndRebind(t, root, ids[0])
	testassert.Eq(t, rebound.CycleBatchFrom[ids[0]], 1, "%+v", rebound.CycleBatchFrom)
	testassert.NoErr(t, ExtendReviewPlan(root, ReviewPlanExtension{PlanID: p.PlanID, ExpectedRevision: rebound.Revision, DropBatches: []string{"only-b", "only-a"}, Author: "coordinator", Basis: "drop"}))

	replacement := ReviewPlanBatch{BatchID: "replacement", PreviousBatchID: "both", TaskIDs: ids[:1], Base: b, TargetCommit: d, Requirements: noReviewRequirements()}
	testassert.NoErr(t, ExtendReviewPlan(root, ReviewPlanExtension{PlanID: p.PlanID, ExpectedRevision: rebound.Revision + 1, Batch: &replacement, Seal: true, Author: "coordinator", Basis: "replace"}))

	mustCloseNA(t, root, "replacement")
	testassert.NoErr(t, deadEndDone(t, root, ids[0]))
}

func TestReboundWhileABatchIsOpenOwesNoNewBatch(t *testing.T) {
	t.Parallel()
	root, id, _ := seedGateBoard(t, "open-rebind", noReviewRequirements())
	deadEndReclaim(t, root, id)
	deadEndRebind(t, root, id)
	mustCloseNA(t, root, "batch")
	testassert.NoErr(t, deadEndDone(t, root, id))
}

func TestHintsNameTheRealWayOut(t *testing.T) {
	t.Setenv(config.EnvLang, "en")
	t.Setenv(config.EnvLangCLI, "1")
	config.ApplyLanguageArgument([]string{"kander", "--lang", "en"})
	t.Run("legacy evidence is read only", func(t *testing.T) {
		text := catalogText("board.groups_retired")
		testassert.Contains(t, text, "read-only")
		testassert.CheckNotContains(t, text, "kander dispatch")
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

func catalogText(id string, args ...any) string { return t(id, args...) }
