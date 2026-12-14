package board

import (
	"encoding/json"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/rules"
)

// staleUnplannedRun is the start of path 2: a member of a group has a passing run in
// a batch of no plan, and a reset gives it a new execution cycle.
func staleUnplannedRun(t *testing.T, root string) (string, ReviewRun) {
	t.Helper()
	ids := []string{recoveryMember(t, root, "stale-a"), recoveryMember(t, root, "stale-b")}
	c := coordinatorReconcile(t, root, coordinatorClaim(t, root, ids...))
	run := preparedRun(t, root, archiveInput(ids[:1], "old-run", "PMQA"), archiveRequirements(), nil, false)
	staleReclaim(t, root, ids[0])
	recoverMember(t, root, coordinatorRequestAfter(t, root, c), ids[0])
	deadEndExit(t, root, ids[1], "archived")
	return ids[0], run
}

// preparedRun publishes one successful run. strip rewrites the finalized
// run.json and sidecar.json on disk without a cycle binding, simulating a
// historical run written by an older binary before publishing to cards.
func preparedRun(t *testing.T, root string, in ReviewInput, requirements map[string]string, advance *ReviewAdvance, strip bool) ReviewRun {
	t.Helper()
	run, _, err := PrepareReviewRun(root, in, requirements, advance, archiveOriginals(), "test")
	testassert.NoErr(t, err)
	run.LaunchStatus, run.ExecutionStatus = "started", "ok"
	if run, err = FinalizeReviewRun(root, run, structuredReport(emptyFindings())); err != nil {
		t.Fatal(err)
	}
	if strip {
		for _, name := range []string{"run.json", "sidecar.json"} {
			path := reviewPath(root, "runs", run.RunID, name)
			raw, err := os.ReadFile(path)
			testassert.NoErr(t, err)
			var stored ReviewRun
			testassert.NoErr(t, json.Unmarshal(raw, &stored))
			stored.MemberCycles = nil
			testassert.NoErr(t, os.WriteFile(path, []byte(reviewJSON(stored)), 0o600))
		}
	}
	return publishRun(t, root, run.RunID)
}

func adoptingPlan(t *testing.T, root, id string, requirements map[string]string) ReviewPlan {
	t.Helper()
	p := ReviewPlan{Schema: 1, Sealed: true, PlanID: "plan-" + id, Author: "coordinator", Basis: "fixture", CWD: "/repo", ReportLanguage: "en", TaskIDs: []string{id}, Batches: []ReviewPlanBatch{{BatchID: "batch", TaskIDs: []string{id}, Base: owedCommit(0), TargetCommit: owedCommit(1), Requirements: requirements}}}
	testassert.NoErr(t, CreateReviewPlan(root, p))
	return readOwedPlan(t, root, p.PlanID)
}

func requireStaleRefusal(t *testing.T, root, id string, run ReviewRun) {
	t.Helper()
	assignGate(t, root, run, map[string][]string{})
	_, err := deadEndClose(t, root, "batch", map[string]ReviewRoleConclusion{"PMQA": passRole(run)}, nil)
	testassert.False(t, err == nil || !strings.Contains(err.Error(), "PMQA") || !strings.Contains(err.Error(), id) || !strings.Contains(err.Error(), "superseded_runs"), "the run of the old cycle closed the batch: %v", err)
	err = deadEndDone(t, root, id)
	testassert.ErrContains(t, err, "stale-run:batch/PMQA/"+id, "the old cycle passed done")
	progress, err := ReviewTaskProgress(root, id)
	testassert.False(t, err != nil || !slices.ContainsFunc(progress.NextActions, func(a ReviewNextAction) bool {
		return a.Action == "rerun-current-cycle" && a.Role == "PMQA" && a.TaskID == id && a.BatchID == "batch"
	}), "%+v %v", progress, err)
}

func closeWithCurrentRoot(t *testing.T, root, id string, old ReviewRun) {
	t.Helper()
	next := preparedRun(t, root, archiveInput([]string{id}, "new-run", "PMQA"), nil, nil, false)
	assignGate(t, root, next, map[string][]string{})
	superseded := map[string]ReviewSupersededRun{old.RunID: {Replacement: next.RunID, Basis: "parallel run of the old cycle"}}
	testassert.NoErr(t, testassert.ErrOf(deadEndClose(t, root, "batch", map[string]ReviewRoleConclusion{"PMQA": passRole(next)}, superseded)))
}

func TestRunRecordsTheCycleOfEachMember(t *testing.T) {
	root := tempBoard(t)
	ids := []string{recoveryMember(t, root, "bound-a"), recoveryMember(t, root, "bound-b")}
	run := preparedRun(t, root, archiveInput(ids, "bound", "PMQA"), archiveRequirements(), nil, false)
	stored, err := ReadReviewRun(root, run.RunID)
	testassert.NoErr(t, err)
	for _, id := range ids {
		testassert.Eq(t, stored.MemberCycles[id], planCycle(transactionSnapshot(t, root, id)), "%s: %+v", id, stored.MemberCycles)
	}
}

func TestOldRunCannotCloseAnAdoptedBatchAfterAReset(t *testing.T) {
	root := tempBoard(t)
	id, run := staleUnplannedRun(t, root)
	adoptingPlan(t, root, id, archiveRequirements())
	requireStaleRefusal(t, root, id, run)
}

func TestOldRunCannotCloseAnAdoptedBatchAfterAReclaim(t *testing.T) {
	root := tempBoard(t)
	id := gateCard(t, root, "adopted-reclaim")
	run := preparedRun(t, root, archiveInput([]string{id}, "old-run", "PMQA"), archiveRequirements(), nil, false)
	deadEndReclaim(t, root, id)
	adoptingPlan(t, root, id, archiveRequirements())
	requireStaleRefusal(t, root, id, run)
	closeWithCurrentRoot(t, root, id, run)
	testassert.NoErr(t, deadEndDone(t, root, id))
}

func TestAdoptedBatchClosesOnACurrentRunOfANewCommit(t *testing.T) {
	root := tempBoard(t)
	id, old := staleUnplannedRun(t, root)
	adoptingPlan(t, root, id, archiveRequirements())
	assignGate(t, root, old, map[string][]string{})
	in := archiveInput([]string{id}, "new-run", "PMQA")
	in.Commit, in.PreviousRunID, in.ReviewedCommit = owedCommit(2), old.RunID, old.Commit
	advance := &ReviewAdvance{PreviousTarget: old.Commit, Target: in.Commit, Reason: "new cycle delivery", Deliveries: map[string]string{in.Commit: id}}
	next := preparedRun(t, root, in, nil, advance, false)
	assignGate(t, root, next, map[string][]string{})
	testassert.NoErr(t, testassert.ErrOf(deadEndClose(t, root, "batch", map[string]ReviewRoleConclusion{"PMQA": passRole(next)}, nil)))
	testassert.NoErr(t, deadEndDone(t, root, id))
}

func TestAdoptedBatchClosesOnACurrentRunOfTheSameCommit(t *testing.T) {
	root := tempBoard(t)
	id, old := staleUnplannedRun(t, root)
	adoptingPlan(t, root, id, archiveRequirements())
	assignGate(t, root, old, map[string][]string{})
	closeWithCurrentRoot(t, root, id, old)
	testassert.NoErr(t, deadEndDone(t, root, id))
}

func TestOldRunOfAnOpenBatchCannotPassARebind(t *testing.T) {
	root := tempBoard(t)
	id := gateCard(t, root, "open-old-run")
	gatePlan(t, root, []string{id}, archiveRequirements())
	run := gateRun(t, root, archiveInput([]string{id}, "old-run", "PMQA"), emptyFindings())
	deadEndReclaim(t, root, id)
	deadEndRebind(t, root, id)
	requireStaleRefusal(t, root, id, run)
	closeWithCurrentRoot(t, root, id, run)
	testassert.NoErr(t, deadEndDone(t, root, id))
}

func TestUnboundRunStaysEvidenceWhileTheCycleIsUnchanged(t *testing.T) {
	root := tempBoard(t)
	id := recoveryMember(t, root, "unbound-same")
	gatePlan(t, root, []string{id}, archiveRequirements())
	run := preparedRun(t, root, archiveInput([]string{id}, "unbound", "PMQA"), nil, nil, true)
	testassert.Nil(t, run.MemberCycles, "%+v", run.MemberCycles)
	assignGate(t, root, run, map[string][]string{})
	testassert.NoErr(t, testassert.ErrOf(deadEndClose(t, root, "batch", map[string]ReviewRoleConclusion{"PMQA": passRole(run)}, nil)))
	testassert.NoErr(t, deadEndDone(t, root, id))
}

func TestUnboundRunIsNoEvidenceAfterACycleChange(t *testing.T) {
	for _, adopted := range []bool{false, true} {
		root := tempBoard(t)
		id := recoveryMember(t, root, "unbound-changed")
		if adopted {
			run := preparedRun(t, root, archiveInput([]string{id}, "unbound", "PMQA"), archiveRequirements(), nil, true)
			deadEndReclaim(t, root, id)
			adoptingPlan(t, root, id, archiveRequirements())
			requireStaleRefusal(t, root, id, run)
			continue
		}
		gatePlan(t, root, []string{id}, archiveRequirements())
		run := preparedRun(t, root, archiveInput([]string{id}, "unbound", "PMQA"), nil, nil, true)
		deadEndReclaim(t, root, id)
		deadEndRebind(t, root, id)
		requireStaleRefusal(t, root, id, run)
	}
}

func TestSharedLegacyReviewAfterOneMemberChangesCycle(t *testing.T) {
	root := tempBoard(t)
	ids := []string{recoveryMember(t, root, "stable-cycle"), recoveryMember(t, root, "changed-cycle")}
	gatePlan(t, root, ids, archiveRequirements())
	old := preparedRun(t, root, archiveInput(ids, "legacy", "PMQA"), nil, nil, true)
	deadEndReclaim(t, root, ids[1])
	deadEndRebind(t, root, ids[1])
	requireStaleRefusal(t, root, ids[1], old)
	progress, err := ReviewTaskProgress(root, ids[0])
	testassert.NoErr(t, err)
	testassert.False(t, slices.ContainsFunc(progress.NextActions, func(a ReviewNextAction) bool {
		return a.Action == "rerun-current-cycle" && a.TaskID == ids[0]
	}), "the unchanged member lost its own review evidence: %+v", progress.NextActions)
	err = WithTransaction(root, reviewLedgerScope(ids, true), func(tx *Transaction) error {
		for i, id := range ids {
			covers, err := runCoversCycle(tx, old, id)
			if err != nil {
				return err
			}
			testassert.CheckEq(t, covers, (i == 0), "legacy coverage of %s = %v", id, covers)
		}
		return nil
	})
	testassert.NoErr(t, err)
	next := preparedRun(t, root, archiveInput(ids, "current", "PMQA"), nil, nil, false)
	assignGate(t, root, next, map[string][]string{})
	superseded := map[string]ReviewSupersededRun{old.RunID: {Replacement: next.RunID, Basis: "current member cycles"}}
	testassert.NoErr(t, testassert.ErrOf(deadEndClose(t, root, "batch", map[string]ReviewRoleConclusion{"PMQA": passRole(next)}, superseded)))
	for _, id := range ids {
		testassert.NoErr(t, deadEndDone(t, root, id), "completing %s", id)
	}
}

func TestClosedBatchKeepsItsRunsAfterTheCycleChanges(t *testing.T) {
	for name, strip := range map[string]bool{"bound": false, "unbound": true} {
		t.Run(name, func(t *testing.T) {
			root := tempBoard(t)
			id := recoveryMember(t, root, "closed-keeps")
			gatePlan(t, root, []string{id}, archiveRequirements())
			run := preparedRun(t, root, archiveInput([]string{id}, "kept", "PMQA"), nil, nil, strip)
			assignGate(t, root, run, map[string][]string{})
			testassert.NoErr(t, testassert.ErrOf(deadEndClose(t, root, "batch", map[string]ReviewRoleConclusion{"PMQA": passRole(run)}, nil)))
			deadEndReclaim(t, root, id)
			deadEndRebind(t, root, id)
			progress, err := ReviewTaskProgress(root, id)
			testassert.NoErr(t, err)
			testassert.False(t, !slices.Contains(progress.Pending, "cycle-batch:"+id) || slices.ContainsFunc(progress.Pending, func(item string) bool { return strings.HasPrefix(item, "stale-run:") }), "%+v", progress.Pending)
		})
	}
}

// recoveredWithoutPlan resets a member that has no plan and no run.
func recoveredWithoutPlan(t *testing.T, root string) string {
	t.Helper()
	ids, c := blockedGroup(t, root)
	recoverMember(t, root, c, ids[0])
	deadEndExit(t, root, ids[1], "archived")
	return ids[0]
}

func recoveryRecord(t *testing.T, root, id string) (o RecoveryReview, ok bool) {
	t.Helper()
	err := WithTransaction(root, reviewScope(nil, true), func(tx *Transaction) error {
		var e error
		ok, e = readReviewJSON(tx, recoveryReviewName(id), &o)
		return e
	})
	testassert.NoErr(t, err)
	return o, ok
}

func TestResetWithNoPlanLeavesARecovery(t *testing.T) {
	root := tempBoard(t)
	id := recoveredWithoutPlan(t, root)
	if o, ok := recoveryRecord(t, root, id); !ok || o.PlanID != "" || o.RecoveryID == "" {
		t.Fatalf("%+v %v", o, ok)
	}
}

func TestAllNAPlanAfterAResetNeedsARecordedDecision(t *testing.T) {
	root := tempBoard(t)
	id := recoveredWithoutPlan(t, root)
	p := adoptingPlan(t, root, id, noReviewRequirements())
	testassert.NoErr(t, testassert.ErrOf(deadEndClose(t, root, "batch", map[string]ReviewRoleConclusion{}, nil)))
	if err := deadEndDone(t, root, id); err == nil || !strings.Contains(err.Error(), "recovery-review:"+id) || !strings.Contains(err.Error(), "release_obligation") {
		t.Fatalf("an all N/A plan released the recovery: %v", err)
	}
	release := &ReviewObligationRelease{Kind: releaseRecovery, TaskIDs: []string{id}}
	testassert.Err(t, tryExtendOwed(root, p, ReviewPlanExtension{ReleaseObligation: release, Decision: " "}), "a blank decision released the recovery")
	p = extendOwed(t, root, p, ReviewPlanExtension{ReleaseObligation: release, Decision: "user-decision-3"})
	if got := historyDecision(t, root, p); got != "user-decision-3" {
		t.Fatalf("history %q", got)
	}
	testassert.NoErr(t, deadEndDone(t, root, id))
}

func TestPlanWithARequiredRoleTakesTheReviewOfAReset(t *testing.T) {
	root := tempBoard(t)
	id := recoveredWithoutPlan(t, root)
	a, b, c := owedCommit(0), owedCommit(1), owedCommit(2)
	plan := ReviewPlan{Schema: 1, Sealed: true, PlanID: "plan-" + id, Author: "coordinator", Basis: "fixture", CWD: "/repo", ReportLanguage: "en", TaskIDs: []string{id}, Batches: []ReviewPlanBatch{
		{BatchID: "batch", TaskIDs: []string{id}, Base: a, TargetCommit: b, Requirements: noReviewRequirements()},
		{BatchID: "second", PreviousBatchID: "batch", TaskIDs: []string{id}, Base: b, TargetCommit: c, Requirements: archiveRequirements()},
	}}
	testassert.NoErr(t, CreateReviewPlan(root, plan))
	p := readOwedPlan(t, root, plan.PlanID)
	testassert.NoErr(t, testassert.ErrOf(deadEndClose(t, root, "batch", map[string]ReviewRoleConclusion{}, nil)))
	progress, err := ReviewTaskProgress(root, id)
	testassert.False(t, err != nil || !slices.Contains(progress.Pending, "recovery-review:"+id), "an N/A batch discharged a required role: %+v %v", progress, err)
	release := &ReviewObligationRelease{Kind: releaseRecovery, TaskIDs: []string{id}}
	testassert.ErrContains(t, tryExtendOwed(root, p, ReviewPlanExtension{ReleaseObligation: release, Decision: "user-decision"}), "PMQA", "a decision replaced a required role")
	closeOwedBatch(t, root, p.Batches[1])
	testassert.NoErr(t, deadEndDone(t, root, id))
}

func TestReviewOfAnEarlierCycleDoesNotDischargeAReset(t *testing.T) {
	root := tempBoard(t)
	id := recoveredWithoutPlan(t, root)
	p := adoptingPlan(t, root, id, archiveRequirements())
	closeOwedBatch(t, root, p.Batches[0])
	deadEndReclaim(t, root, id)
	deadEndRebind(t, root, id)
	progress, err := ReviewTaskProgress(root, id)
	testassert.False(t, err != nil || !slices.Contains(progress.Pending, "recovery-review:"+id), "a conclusion of the earlier cycle discharged the recovery: %+v %v", progress, err)
}

func TestDroppedRoleStaysOnARecoveryWithNoPlan(t *testing.T) {
	root := tempBoard(t)
	id := recoveredWithoutPlan(t, root)
	a, b, c := owedCommit(0), owedCommit(1), owedCommit(2)
	plan := ReviewPlan{Schema: 1, Sealed: true, PlanID: "plan-" + id, Author: "coordinator", Basis: "fixture", CWD: "/repo", ReportLanguage: "en", TaskIDs: []string{id}, Batches: []ReviewPlanBatch{
		{BatchID: "batch", TaskIDs: []string{id}, Base: a, TargetCommit: b, Requirements: noReviewRequirements()},
		{BatchID: "second", PreviousBatchID: "batch", TaskIDs: []string{id}, Base: b, TargetCommit: c, Requirements: archiveRequirements()},
	}}
	testassert.NoErr(t, CreateReviewPlan(root, plan))
	p := extendOwed(t, root, readOwedPlan(t, root, plan.PlanID), ReviewPlanExtension{DropBatches: []string{"second"}, Decision: "user-decision"})
	release := &ReviewObligationRelease{Kind: releaseRecovery, TaskIDs: []string{id}}
	testassert.Err(t, tryExtendOwed(root, p, ReviewPlanExtension{ReleaseObligation: release, Decision: "another-decision"}), "a drop turned the plan all N/A and let a decision release the recovery")
}

func TestSecondResetKeepsTheRolesADropLeftOnTheRecovery(t *testing.T) {
	root := tempBoard(t)
	ids, c := blockedGroup(t, root)
	c = recoverMember(t, root, c, ids[0])
	deadEndExit(t, root, ids[1], "archived")
	id := ids[0]
	a, b, d := owedCommit(0), owedCommit(1), owedCommit(2)
	security := map[string]string{"PMQA": "N/A: fixture", "Security": "required"}
	plan := ReviewPlan{Schema: 1, Sealed: true, PlanID: "plan-" + id, Author: "coordinator", Basis: "fixture", CWD: "/repo", ReportLanguage: "en", TaskIDs: []string{id}, Batches: []ReviewPlanBatch{
		{BatchID: "batch", TaskIDs: []string{id}, Base: a, TargetCommit: b, Requirements: security},
		{BatchID: "second", PreviousBatchID: "batch", TaskIDs: []string{id}, Base: b, TargetCommit: d, Requirements: archiveRequirements()},
	}}
	testassert.NoErr(t, CreateReviewPlan(root, plan))
	extendOwed(t, root, readOwedPlan(t, root, plan.PlanID), ReviewPlanExtension{DropBatches: []string{"second"}, Decision: "user-decision"})
	staleReclaim(t, root, id)
	recoverMember(t, root, coordinatorRequestAfter(t, root, c), id)
	o, ok := recoveryRecord(t, root, id)
	testassert.False(t, !ok || o.PlanID != plan.PlanID || o.FromBatch != 1 || !slices.Equal(o.Roles, []string{"PMQA", "Security"}), "the second reset forgot a role: %+v %v", o, ok)
}

func TestArchiveCleanupRemovesARecoveryWithNoPlan(t *testing.T) {
	root := tempBoard(t)
	ids, c := blockedGroup(t, root)
	recoverMember(t, root, c, ids[0])
	id := ids[0]
	deadEndExit(t, root, ids[1], "archived")
	deadEndExit(t, root, id, "archived")
	testassert.False(t, testassert.OkOf(recoveryRecord(t, root, id)), "the record of an archived card stayed")
}

func TestDispositionErrorsNameTheFailingField(t *testing.T) {
	run := ReviewRun{ReviewInput: ReviewInput{RunID: "run", BatchID: "batch"}, Hashes: map[string]string{"report.md": "hash"}}
	item := ReviewFinding{ID: "f1", Tier: "low", Text: "original text"}
	assignment := ReviewAssignment{Items: map[string][]string{"f1": {"task"}}, Owners: map[string]string{"task": "codex"}}
	record := ReviewDisposition{
		RecordID: "rec", RunID: "run", FindingID: "f1", BatchID: "batch", TaskID: "task",
		Author: "codex", ReportHash: "hash", Original: "original text", Status: "deferred", Basis: "checked",
	}
	testassert.NoErr(t, validateDisposition(record, run, item, assignment))
	record.Author = "claude"
	err := validateDisposition(record, run, item, assignment)
	testassert.False(t, err == nil || !strings.Contains(err.Error(), `author "claude"`) || !strings.Contains(err.Error(), `owner "codex"`), err)
	record.Author = "codex"
	record.ReportHash = "other"
	err = validateDisposition(record, run, item, assignment)
	testassert.ErrContains(t, err, "report_hash")
	record.ReportHash = "hash"
	record.Status = "fixed"
	record.FixCommit = "2026-09-22T00:30:00Z"
	record.Verification = "go test"
	err = validateDisposition(record, run, item, assignment)
	testassert.ErrContains(t, err, "fix_commit")
	record.FixCommit = strings.Repeat("ab", 20)
	record.Verification = " "
	err = validateDisposition(record, run, item, assignment)
	testassert.ErrContains(t, err, "verification")
}

func TestPassedAtNamesCommitRatherThanTimestamp(t *testing.T) {
	sha := strings.Repeat("ab", 20)
	view := ReviewBatchView{Schema: 1, Batch: ReviewBatch{
		BatchID: "batch", Revision: 1, Base: sha, TargetCommit: sha, TaskIDs: []string{"task"},
		Requirements: map[string]string{"PMQA": "required", "Security": "N/A: repository rule"},
	}, Runs: []ReviewRunView{{
		Run: ReviewRun{ReviewInput: ReviewInput{RunID: "pm", BatchID: "batch", Role: "PMQA", Commit: sha}, ExecutionStatus: "ok"},
	}}}
	request := ReviewCloseRequest{
		BatchID: "batch", ExpectedRevision: 1, ViewHash: ReviewViewDigest(view), Author: "coordinator",
		Roles: map[string]ReviewRoleConclusion{"PMQA": {RunID: "pm", PassedAt: "2026-09-22T00:30:00Z", Basis: "checked"}},
	}
	_, _, err := ReviewClosureEdges(view, request)
	testassert.False(t, err == nil || !strings.Contains(err.Error(), "passed_at") || !strings.Contains(err.Error(), "not a timestamp"), err)
	request.Roles["PMQA"] = ReviewRoleConclusion{RunID: "missing", PassedAt: sha, Basis: "checked"}
	_, _, err = ReviewClosureEdges(view, request)
	testassert.ErrContains(t, err, "required successful role conclusion: PMQA")
}

func TestSameRunFixNamesMechanicalField(t *testing.T) {
	runSHA := strings.Repeat("ab", 20)
	fixSHA := strings.Repeat("cd", 20)
	view := ReviewBatchView{Schema: 1, Batch: ReviewBatch{
		BatchID: "batch", Revision: 1, Base: runSHA, TargetCommit: fixSHA, TaskIDs: []string{"task"},
		Requirements: map[string]string{"PMQA": "required", "Security": "N/A: repository rule"},
	}, Runs: []ReviewRunView{{
		Run:        ReviewRun{ReviewInput: ReviewInput{RunID: "pm", BatchID: "batch", Role: "PMQA", Commit: runSHA}, ExecutionStatus: "ok"},
		Findings:   &ReviewFindings{Findings: []ReviewFinding{{ID: "f1", Tier: "blocking", Text: "text"}}, NonBlocking: []ReviewFinding{}},
		Assignment: &ReviewAssignment{Items: map[string][]string{"f1": {"task"}}},
		Records: []ReviewDisposition{{
			RecordID: "rec", RunID: "pm", FindingID: "f1", TaskID: "task", Status: "fixed", FixCommit: fixSHA,
		}},
	}}}
	request := ReviewCloseRequest{
		BatchID: "batch", ExpectedRevision: 1, ViewHash: ReviewViewDigest(view), Author: "coordinator",
		Roles: map[string]ReviewRoleConclusion{"PMQA": {RunID: "pm", PassedAt: fixSHA, Basis: "checked"}},
	}
	_, _, err := ReviewClosureEdges(view, request)
	testassert.ErrContains(t, err, "disposition.mechanical")
}

func TestOriginalAndIntegratedReviewEvidenceLifecycle(t *testing.T) {
	t.Run("historical-four", func(t *testing.T) {
		root := tempBoard(t)
		id := gateCard(t, root, "original")
		requirements := map[string]string{"PM": "required", "QA": "required", "CSA": "required", "Hacker": "required"}
		historicalPlan(t, root, []string{id}, requirements)
		runHistoricalRoles(t, root, id, []string{"PM", "QA", "CSA", "Hacker"}, requirements)
	})
	t.Run("current-two", func(t *testing.T) {
		root := tempBoard(t)
		id := gateCard(t, root, "current")
		requirements := map[string]string{"PMQA": "required", "Security": "required"}
		gatePlan(t, root, []string{id}, requirements)
		runHistoricalRoles(t, root, id, []string{"PMQA", "Security"}, requirements)
	})
}

func runHistoricalRoles(t *testing.T, root, id string, roles []string, requirements map[string]string) {
	t.Helper()
	conclusions := map[string]ReviewRoleConclusion{}
	originals := map[string]string{}
	for _, role := range roles {
		run := gateRun(t, root, archiveInput([]string{id}, strings.ToLower(role), role), emptyFindings())
		assignGate(t, root, run, map[string][]string{})
		conclusions[role] = passRole(run)
		originals[run.RunID] = reviewJSON(run)
	}
	testassert.NoErr(t, testassert.ErrOf(PublishReviewDisposition(root, "batch")))
	closure, err := gateClose(t, root, conclusions)
	testassert.False(t, err != nil || len(closure.RoleStatuses) != len(requirements), "closure=%+v: %v", closure, err)
	for _, role := range roles {
		if closure.RoleStatuses[role] != "PASS" {
			t.Fatal("missing role conclusion", role)
		}
	}
	for runID, original := range originals {
		if recovered := publishRun(t, root, runID); reviewJSON(recovered) != original {
			t.Fatal("recovery changed original", runID)
		}
	}
	again, err := gateClose(t, root, conclusions)
	if err != nil || !reflect.DeepEqual(closure, again) {
		t.Fatal("closure retry changed evidence", err)
	}
	if code, out, stderr, err := CheckBoard(root, []string{id}, true); err != nil || code != 0 {
		t.Fatalf("%d %s %v %v", code, out, stderr, err)
	}
}

func TestIntegratedRequirementsRejectIncompleteAndUnknownRoles(t *testing.T) {
	for _, requirements := range []map[string]string{
		{"QA": "required", "Security": "required"},
		{"PM": "required", "QA": "required", "CSA": "required", "Hacker": "required", "PMQA": "required"},
		{"PM": "required", "QA": "required", "CSA": "required", "Hacker": "required", "PMQA": "required", "Other": "required"},
		{"PM": "required", "QA": "required", "CSA": "required", "Hacker": "required"},
		{"PM": "required", "QA": "required", "CSA": "required", "Hacker": "required", "PMQA": "required", "Security": "required"},
	} {
		root := tempBoard(t)
		id := archiveCard(t, root, "invalid-integrated")
		if _, _, err := PrepareReviewRun(root, archiveInput([]string{id}, "invalid", "QA"), requirements, nil, archiveOriginals(), "test"); err == nil {
			t.Fatal("accepted incomplete, unknown, or new four/six-key role set", requirements)
		}
	}
}

func TestWaiversForOriginalAndIntegratedSecurityRoles(t *testing.T) {
	for _, tc := range []struct {
		role       string
		historical bool
		security   bool
	}{
		{"PM", true, false},
		{"QA", true, false},
		{"CSA", true, true},
		{"Hacker", true, true},
		{"PMQA", false, false},
		{"Security", false, true},
	} {
		t.Run(tc.role, func(t *testing.T) {
			root := tempBoard(t)
			id := gateCard(t, root, "waiver-"+strings.ToLower(tc.role))
			var requirements map[string]string
			if tc.historical {
				requirements = historicalFourRoleRequirements()
				requirements[tc.role] = "required"
				historicalPlan(t, root, []string{id}, requirements)
			} else {
				requirements = noReviewRequirements()
				requirements[tc.role] = "required"
				gatePlan(t, root, []string{id}, requirements)
			}
			f := ReviewFinding{ID: tc.role + "-01", Tier: "high", Text: "material risk", Evidence: "x:1"}
			findings := emptyFindings()
			findings.Findings = []ReviewFinding{f}
			run := gateRun(t, root, archiveInput([]string{id}, "risk", tc.role), findings)
			assignGate(t, root, run, map[string][]string{f.ID: {id}})
			d := ReviewDisposition{RecordID: "accepted-risk", RunID: run.RunID, BatchID: run.BatchID, FindingID: f.ID, TaskID: id, Author: "codex", ReportHash: run.Hashes["report.md"], Original: f.Text, Status: "waived", Basis: "verified risk", Waiver: &ReviewWaiver{Policy: "accepted-risk", Decision: "executing agent retains the documented risk"}}
			err := SubmitReviewDisposition(root, d, transactionSnapshot(t, root, id).Revision)
			if !tc.security {
				testassert.Err(t, err, "non-security waiver accepted")
				return
			}
			testassert.NoErr(t, err)
			closure, err := gateClose(t, root, map[string]ReviewRoleConclusion{tc.role: passRole(run)})
			testassert.False(t, err != nil || closure.RoleStatuses[tc.role] != "accepted-risk", "waiver became PASS: %+v %v", closure, err)
		})
	}
}

func TestLegacyMappingIdentifiesUnmappedPredecessor(t *testing.T) {
	root := tempBoard(t)
	id := gateCard(t, root, "legacy-order")
	first := finalizedRun(t, root, archiveInput([]string{id}, "legacy-first", "PMQA"))
	publishRun(t, root, first.RunID)
	input := archiveInput([]string{id}, "legacy-second", "PMQA")
	input.PreviousRunID, input.ReviewedCommit = first.RunID, first.Commit
	second := finalizedRun(t, root, input)
	publishRun(t, root, second.RunID)
	mapping := func(run ReviewRun, findingID string) LegacyFindingMap {
		f := emptyFindings()
		f.NonBlocking = []ReviewFinding{{ID: findingID, Tier: "suggest", Text: "PASS", Evidence: "report.md:1"}}
		return LegacyFindingMap{RunID: run.RunID, ReportHash: run.Hashes["report.md"], Author: "human", Basis: "Complete original mapping", Complete: true, Findings: f, Locations: []LegacyFindingLocation{{FindingID: findingID, StartLine: 1, EndLine: 1, Quote: "PASS"}}}
	}
	next := mapping(second, "OLD-02")
	next.Findings.NonBlocking[0].Lineage = &FindingRef{RunID: first.RunID, FindingID: "OLD-01"}
	err := MapLegacyReview(root, next)
	testassert.Err(t, err, "successor mapped without predecessor")
	t.Logf("successor-first diagnostic: %v", err)
	testassert.CheckFalse(t, !strings.Contains(err.Error(), first.RunID) || !strings.Contains(err.Error(), "legacy mapping required"), "diagnostic does not identify unmapped predecessor: %v", err)
	testassert.NoErr(t, MapLegacyReview(root, mapping(first, "OLD-01")))
	testassert.NoErr(t, MapLegacyReview(root, next))
	for _, run := range []ReviewRun{first, second} {
		data, err := ReadReviewOriginal(root, run.RunID, "report.md")
		testassert.False(t, err != nil || string(data) != "PASS\n", "original %s changed: %q %v", run.RunID, data, err)
	}
}

func TestFinalizeRejectsInvalidFindingRelationships(t *testing.T) {
	for _, kind := range []string{"no-predecessor", "duplicate-reference", "missing-item", "reused-id"} {
		t.Run(kind, func(t *testing.T) {
			root := tempBoard(t)
			id := gateCard(t, root, "lineage")
			gatePlan(t, root, []string{id}, archiveRequirements())
			input := archiveInput([]string{id}, "bad", "PMQA")
			input.FindingsSchema = 1
			originals := archiveOriginals()
			var advance *ReviewAdvance
			if kind != "no-predecessor" {
				prior := input
				prior.RunID = "first"
				f := emptyFindings()
				f.NonBlocking = []ReviewFinding{{ID: "PM-01", Tier: "low", Text: "Prior item", Evidence: "a:1"}}
				run := gateRun(t, root, prior, f)
				assignGate(t, root, run, map[string][]string{"PM-01": {id}})
				gateRecord(t, root, run, id, f.NonBlocking[0], "deferred")
				context, err := ReviewIncrementalContext(root, run.RunID)
				testassert.NoErr(t, err)
				originals["review-context.md"] = MergeReviewContext(context, "")
				input.PreviousRunID, input.ReviewedCommit, input.Commit = run.RunID, run.Commit, strings.Repeat("c", 40)
				advance = &ReviewAdvance{PreviousTarget: run.Commit, Target: input.Commit, Reason: "fix scope", Deliveries: map[string]string{input.Commit: id}}
			}
			f := emptyFindings()
			f.Findings = []ReviewFinding{{ID: "PM-02", Tier: "medium", Text: "Invalid lineage", Evidence: "a:1", Lineage: &FindingRef{RunID: "first", FindingID: "PM-01"}}}
			switch kind {
			case "duplicate-reference":
				f.NonBlocking = []ReviewFinding{{ID: "PM-03", Tier: "low", Text: "Duplicate lineage", Evidence: "a:1", Lineage: &FindingRef{RunID: "first", FindingID: "PM-01"}}}
			case "missing-item":
				f.Findings[0].Lineage.FindingID = "MISSING"
			case "reused-id":
				f.Findings[0].ID, f.Findings[0].Lineage = "PM-01", nil
			}
			report := structuredReport(f)
			testassert.NoErr(t, testassert.ErrOf(ParseReviewFindings(report)))
			run, _, err := PrepareReviewRun(root, input, nil, advance, originals, "test")
			testassert.NoErr(t, err)
			run.LaunchStatus, run.ExecutionStatus = "started", "ok"
			run, err = FinalizeReviewRun(root, run, report)
			testassert.False(t, err != nil || run.ExecutionStatus != "failed" || run.ExitCode == 0 || run.FailureReason == "", "invalid relation became ok: %+v %v", run, err)
			publishRun(t, root, run.RunID)
			testassert.NoErr(t, testassert.ErrOf(ReadReviewBatchView(root, "batch")), "failed relation poisoned aggregate")
			testassert.Err(t, testassert.ErrOf(gateClose(t, root, map[string]ReviewRoleConclusion{"PMQA": passRole(run)})), "invalid relation established PASS")
			bytes, err := ReadReviewOriginal(root, run.RunID, "report.md")
			testassert.False(t, err != nil || string(bytes) != string(report), "report bytes changed")
		})
	}
}

// The Output section of the review contract defines every object of the evidence results on a
// line of its own, that starts with the path of the object, and defines each field there with
// its type: "`name` (type...". A field defined on another object's line, or without a type, does
// not count, so a nested object cannot be described by the wrong array.
var reviewOutputObjects = []struct {
	label string
	types []any
}{
	{"aggregate", []any{ReviewBatchView{}}},
	{"aggregate.batch", []any{ReviewBatch{}}},
	{"aggregate.batch.advances[]", []any{ReviewAdvance{}}},
	{"aggregate.abandoned_runs[]", []any{ReviewAbandonedRun{}}},
	{"aggregate.runs[]", []any{ReviewRunView{}}},
	{"aggregate.runs[].assignment", []any{ReviewAssignment{}}},
	{"aggregate.runs[].run", []any{ReviewRun{}, ReviewInput{}}},
	{"close", []any{ReviewClosure{}}},
	{"close.request", []any{ReviewCloseRequest{}}},
	{"close.request.roles{}", []any{ReviewRoleConclusion{}}},
	{"close.request.superseded_runs{}", []any{ReviewSupersededRun{}}},
	{"close.request.mechanical[]", []any{ReviewMechanicalAssessment{}, FindingRef{}}},
	{"close.request.opinions[]", []any{ReviewOpinion{}}},
	{"close.git", []any{ReviewGitEvidence{}}},
	{"close.git.edges[]", []any{ReviewGitEdge{}}},
	{"close.git.mechanical[]", []any{ReviewMechanicalGit{}}},
	{"progress", []any{ReviewProgress{}}},
	{"progress.exclusion", []any{ReviewExclusion{}}},
	{"progress.next_actions[]", []any{ReviewNextAction{}}},
	{"progress.resolved_batches[]", []any{ReviewBatchResolution{}}},
	{"progress.resolved_batches[].request", []any{ReviewBatchResolutionRequest{}}},
	{"progress.resolved_batches[].request.findings[]", []any{ReviewResolvedFinding{}}},
	{"progress.resolved_batches[].runs[]", []any{ReviewResolvedRun{}}},
	{"progress.resolved_batches[].git", []any{ReviewResolutionGit{}}},
}

// Fields of a type that the line of its object does not define as a field:
//   - ReviewRun.Abandonment: an abandoned run is listed in abandoned_runs and never in runs, so no
//     run of a view has it; the contract describes it in a sentence about the stored run record.
//   - ReviewBatch.DeliveryStats: stored on the batch record only and omitted from aggregate.batch
//     and close.view.batch so older clients compute the same view_hash.
//
// The placement tests below check both sentences. A missing field of any other object still fails.
var reviewOutputUndefinedFields = map[string]bool{
	"ReviewRun.Abandonment":     true,
	"ReviewBatch.DeliveryStats": true,
}

func TestReviewContractDefinesEveryResultObjectWithTypes(t *testing.T) {
	data, err := rules.File("snippets/commands/review.md")
	testassert.NoErr(t, err)
	text := string(data)
	start, end := strings.Index(text, "## Output"), strings.Index(text, "## Rejections")
	testassert.False(t, start < 0 || end < start, "the review contract has no Output section")
	lines := strings.Split(text[start:end], "\n")
	for _, object := range reviewOutputObjects {
		prefix := "  - `" + object.label + "` ("
		var line string
		for _, candidate := range lines {
			if strings.HasPrefix(candidate, prefix) {
				line = candidate
				break
			}
		}
		if line == "" {
			t.Errorf("the Output section of review.md has no line for the object `%s`", object.label)
			continue
		}
		for _, value := range object.types {
			kind := reflect.TypeOf(value)
			for i := range kind.NumField() {
				name, _, _ := strings.Cut(kind.Field(i).Tag.Get("json"), ",")
				if name == "" || name == "-" || reviewOutputUndefinedFields[kind.Name()+"."+kind.Field(i).Name] {
					continue
				}
				if !strings.Contains(line, "`"+name+"` (") {
					t.Errorf("%s.%s: the line of `%s` does not define `%s` with its type", kind.Name(), kind.Field(i).Name, object.label, name)
				}
			}
		}
	}
}

// The role of a run is any of the six roles a batch can hold: PMQA and Security for new runs, and
// PM, QA, CSA and Hacker for the runs of historical batches.
func TestReviewContractNamesEveryRunRole(t *testing.T) {
	data, err := rules.File("snippets/commands/review.md")
	testassert.NoErr(t, err)
	var line string
	for _, candidate := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(candidate, "  - `aggregate.runs[].run` (") {
			line = candidate
		}
	}
	// Every role of every requirements set a batch can hold, as the board orders them.
	for size := range 7 {
		requirements := map[string]string{}
		for i := range size {
			requirements[string(rune('a'+i))] = "required"
		}
		for _, role := range reviewRequirementRoles(requirements) {
			testassert.CheckContains(t, line, "`"+role+"`", "the line of aggregate.runs[].run does not name the role `%s` of a %d-role batch", role, size)
		}
	}
	testassert.CheckFalse(t, !strings.Contains(line, "requirements") || strings.Contains(line, "for a new run, and"), "the role of a run is not described by the requirements role set of its batch")
	testassert.CheckNotContains(t, string(data), "the record the `assign` form printed", "review.md still says that assign prints the saved assignment")
}

// An abandoned run leaves the batch: the view lists it in abandoned_runs and never in runs, and the
// closure keeps that view. The contract names the success field of abandon and the closure field, and
// does not offer the abandonment record as a field of the runs of a view.
func TestReviewContractPlacesAbandonedRuns(t *testing.T) {
	data, err := rules.File("snippets/commands/review.md")
	testassert.NoErr(t, err)
	lines := map[string]string{}
	for _, candidate := range strings.Split(string(data), "\n") {
		for _, prefix := range []string{"  - `abandon`: ", "  - `close` (object): ", "  - `aggregate.runs[].run` ("} {
			if strings.HasPrefix(candidate, prefix) {
				lines[prefix] = candidate
			}
		}
	}
	testassert.CheckContains(t, lines["  - `abandon`: "], "`run_id` (string)", "the Output section does not define the run_id that abandon prints")
	testassert.CheckContains(t, lines["  - `close` (object): "], "`abandoned_runs`", "the line of close does not name the abandoned_runs its view keeps")
	run := lines["  - `aggregate.runs[].run` ("]
	testassert.CheckNotContains(t, run, "; `abandonment` (", "the line of aggregate.runs[].run defines abandonment as a field of its entries, but a retired run is listed in abandoned_runs")
	testassert.CheckContains(t, run, "`abandoned_runs`, not in `runs`", "the line of aggregate.runs[].run does not say where a run that carries abandonment is listed")
}

func TestReviewContractExcludesDeliveryStatsFromBatchView(t *testing.T) {
	data, err := rules.File("snippets/commands/review.md")
	testassert.NoErr(t, err)
	var batchLine string
	for _, candidate := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(candidate, "  - `aggregate.batch` (") {
			batchLine = candidate
			break
		}
	}
	testassert.CheckNotContains(t, batchLine, "`delivery_stats` (", "the line of aggregate.batch defines delivery_stats as a field of the view, but aggregateReviewBatch strips it")
	testassert.CheckContains(t, batchLine, "omitted from `aggregate.batch`", "the line of aggregate.batch does not explain that delivery_stats is omitted from the view")
}
