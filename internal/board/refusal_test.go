package board

import (
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/statemachine/reviewplan"
	"github.com/dualface/kander/v2/internal/testassert"
)

func english(t *testing.T) {
	t.Helper()
	if config.CLILanguage() == "en" && os.Getenv(config.EnvLang) == "en" && os.Getenv(config.EnvLangCLI) == "1" {
		return
	}
	previous := config.CLILanguage()
	t.Setenv(config.EnvLangCLI, "1")
	t.Setenv(config.EnvLang, "en")
	config.ApplyLanguageArgument([]string{"kander", "--lang", "en"})
	t.Cleanup(func() {
		if previous == "" {
			config.ApplyLanguageArgument([]string{"kander"})
			return
		}
		config.ApplyLanguageArgument([]string{"kander", "--lang", previous})
	})
}

func requireRefusal(t *testing.T, err error, code string, want []string, absent ...string) {
	t.Helper()
	e := requireBoardCode(t, err, code)
	for _, part := range want {
		testassert.Contains(t, e.Message, part, "%q missing from %q", part, e.Message)
	}
	for _, part := range absent {
		testassert.NotContains(t, e.Message, part, "%q must not appear in %q", part, e.Message)
	}
}

func TestCloseRequestRefusal(t *testing.T) {
	t.Parallel()
	english(t)
	root, _, _ := seedGateBoard(t, "close-refusal", noReviewRequirements())
	v := mustReadBatchView(t, root, "batch")
	digest := ReviewViewDigest(v)
	good := ReviewCloseRequest{BatchID: "batch", ExpectedRevision: v.Batch.Revision, ViewHash: digest, Author: "coordinator", Roles: map[string]ReviewRoleConclusion{}}
	testassert.NoErr(t, testassert.ErrOf3(ReviewClosureEdges(v, good)))

	for _, tc := range []struct {
		mutate func(*ReviewCloseRequest)
		want   []string
		absent []string
	}{
		{func(r *ReviewCloseRequest) { r.ExpectedRevision = 41 }, []string{"close target/revision/view CAS", "batch batch", "expected_revision is 41", "revision 1", "kander review aggregate"}, []string{"view_hash is"}},
		{func(r *ReviewCloseRequest) { r.ViewHash = strings.Repeat("0", 64) }, []string{"close target/revision/view CAS", "view_hash is " + strings.Repeat("0", 64), "hashes to " + digest, "stdout bytes"}, []string{"expected_revision is"}},
		{func(r *ReviewCloseRequest) { r.ViewHash = "tok-pasted-by-mistake" }, []string{"view_hash is <invalid>", "hashes to " + digest}, []string{"tok-pasted-by-mistake"}},
		{func(r *ReviewCloseRequest) { r.BatchID = "another" }, []string{"close target/revision/view CAS", "batch_id is another", "belongs to batch batch"}, nil},
		{func(r *ReviewCloseRequest) { r.Author = " " }, []string{"close author required", "author must not be empty"}, []string{"CAS"}},
	} {
		req := good
		tc.mutate(&req)
		requireRefusal(t, testassert.ErrOf3(ReviewClosureEdges(v, req)), "board.review_evidence_invalid", tc.want, tc.absent...)
	}
}

func TestCloseKernelRefusal(t *testing.T) {
	t.Parallel()
	english(t)
	state := reviewplan.State{Planned: true, Count: 2, Closed: []bool{false, true}, Touched: make([]bool, 2)}
	allTrue := reviewplan.Close{Revision: true, ViewHash: true, Conclusions: true, Git: true, Current: true, PreviousClosed: true, Bound: true}

	facts := allTrue
	facts.Git, facts.Bound = false, false
	requireRefusal(t, closeRefusal("plan-1", "b0", 0, facts, state), "board.review_evidence_invalid", []string{"batch close refused", "close", "Git, Bound"}, "CAS", "plan state")

	requireRefusal(t, closeRefusal("plan-1", "b1", 1, allTrue, state), "board.review_evidence_invalid", []string{"batch close refused", "every fact true", "batch b1 is already closed"}, "CAS")
	requireRefusal(t, closeRefusal("plan-1", "b2", 2, allTrue, state), "board.review_evidence_invalid", []string{"batch position 2 is not below the batch count 2"}, "CAS")
	unplanned := state
	unplanned.Planned = false
	requireRefusal(t, closeRefusal("plan-1", "b0", 0, allTrue, unplanned), "board.review_evidence_invalid", []string{"plan plan-1 is not planned"}, "CAS")
}

func TestSealAndAppendKernelRefusal(t *testing.T) {
	t.Parallel()
	english(t)
	state := reviewplan.State{Planned: true, Sealed: true, Count: 3, Closed: make([]bool, 3), Touched: make([]bool, 3)}
	params := reviewplan.Params{MaxBatch: 3}

	requireRefusal(t, sealRefusal("plan-1", state, reviewplan.Seal{Cas: true, AllAssigned: true, NoDropOwed: true, GroupCovered: true}), "board.review_evidence_invalid",
		[]string{"plan extension refused", "seal", "plan plan-1 is sealed"}, "CAS")
	requireRefusal(t, sealRefusal("plan-1", state, reviewplan.Seal{Cas: true, NoDropOwed: true}), "board.review_evidence_invalid", []string{"AllAssigned"}, "CAS", "NoDropOwed")

	open := state
	open.Sealed = false
	full := reviewplan.Append{Cas: true, Binding: true, MembersActive: true, PreviousClosed: true, Requirements: true}
	requireRefusal(t, appendRefusal("plan-1", open, params, full), "board.review_evidence_invalid", []string{"plan extension refused", "append", "the plan holds 3 batches and the kernel allows at most 3"}, "CAS", "sealed")
	requireRefusal(t, appendRefusal("plan-1", state, reviewplan.Params{MaxBatch: 5}, full), "board.review_evidence_invalid", []string{"plan plan-1 is sealed"}, "CAS")

	gap := full
	gap.Binding, gap.PreviousClosed = false, false
	requireRefusal(t, appendRefusal("plan-1", open, params, gap), "board.review_evidence_invalid", []string{"Binding, PreviousClosed"}, "CAS", "allows at most")
	sealing := full
	sealing.Seal = true
	requireRefusal(t, appendRefusal("plan-1", open, params, sealing), "board.review_evidence_invalid", []string{"AllAssigned, NoDropOwed"}, "CAS")
}

func TestRebindRefusal(t *testing.T) {
	t.Parallel()
	english(t)
	d1, d2, d3, d4, d5 := strings.Repeat("1", 64), strings.Repeat("2", 64), strings.Repeat("3", 64), strings.Repeat("4", 64), strings.Repeat("5", 64)
	a, b, c, d := "20260101-a-task", "20260101-b-task", "20260101-c-task", "20260101-d-task"
	changed := map[string]string{a: d1, b: d2, c: d3}
	requested := map[string]string{a: d1, c: d4, d: d5}
	err := rebindRefusal(changed, requested)
	requireRefusal(t, err, "board.review_evidence_invalid", []string{"cycle rebind CAS requires exactly all changed members", "copy rebind_cycles", b + "=" + d2, "did not change: " + d, c + ": " + d4 + ", " + d3, "kander review progress"}, a+"=")

	err = rebindRefusal(map[string]string{a: d1}, map[string]string{a: "tok-pasted-by-mistake"})
	requireRefusal(t, err, "board.review_evidence_invalid", []string{a + ": <invalid>, " + d1}, "tok-pasted-by-mistake")
}

func TestMemberStateRefusal(t *testing.T) {
	t.Parallel()
	english(t)
	for _, state := range []string{"backlog", "todo", "done", "archived", "trash"} {
		t.Run(state, func(t *testing.T) {
			err := memberStateRefusal("task-m", state)
			want := []string{"task-m: working/review", "member task-m is in " + state}
			absent := []string{"remove-member", "kander coordinator"}
			if state == "backlog" || state == "todo" {
				want = append(want, "wait until task-m starts")
			} else {
				absent = append(absent, "wait until")
			}
			requireRefusal(t, err, "board.review_evidence_invalid", want, absent...)
		})
	}
}

func TestReviewCardsRefusesMemberOutsideWorkingAndReview(t *testing.T) {
	t.Parallel()
	english(t)
	root := memBoard(t)
	s := transactionCard(t, root, "not-started", false)
	err := WithTransaction(root, reviewScope([]string{s.Entry.TaskID}, true), func(tx *Transaction) error {
		_, e := reviewCards(tx, []string{s.Entry.TaskID}, "en", "")
		return e
	})
	requireRefusal(t, err, "board.review_evidence_invalid", []string{s.Entry.TaskID + ": working/review", "member " + s.Entry.TaskID + " is in backlog"}, "remove-member")
}

func num(v uint64) string { return strconv.FormatUint(v, 10) }

func TestStaleTaskRefusal(t *testing.T) {
	t.Parallel()
	english(t)
	root := memBoard(t)
	id := gateCard(t, root, "stale-task")
	s := transactionSnapshot(t, root, id)
	for _, tc := range []struct {
		state  string
		rev    uint64
		want   []string
		absent []string
	}{
		{"", s.Revision + 7, []string{id, "expected revision " + num(s.Revision+7), "current revision " + num(s.Revision), "kander show --json " + id, "re-read"}, []string{"expected state"}},
		{"review", s.Revision + 7, []string{"expected revision " + num(s.Revision+7), "expected state review, current state working"}, nil},
		{"review", s.Revision, []string{"expected state review, current state working"}, []string{"expected revision"}},
		{"working", s.Revision + 7, []string{"expected revision " + num(s.Revision+7), "expected state working, current state working"}, nil},
	} {
		err := WithTransaction(root, LockScope{Tasks: []string{id}}, func(tx *Transaction) error {
			return testassert.ErrOf(tx.Expect(id, tc.state, tc.rev))
		})
		requireRefusal(t, err, "board.transaction_conflict", tc.want, tc.absent...)
	}
}

func TestMoveExpectRevisionRefusal(t *testing.T) {
	t.Parallel()
	english(t)
	root := memBoard(t)
	id := gateCard(t, root, "move-expect")
	s := transactionSnapshot(t, root, id)
	expected := s.Revision + 3
	_, err := MoveWithOptions(s.Entry, root, "review", MoveOptions{ExpectedRevision: &expected})
	requireRefusal(t, err, "board.transaction_conflict", []string{id, "expected revision " + num(expected), "current revision " + num(s.Revision)})
}

func openPlan(t *testing.T, root string, ids []string) ReviewPlan {
	t.Helper()
	p := ReviewPlan{Schema: 1, PlanID: "plan-" + ids[0], Author: "coordinator", Basis: "测试契约明确指定适用角色", CWD: "/repo", ReportLanguage: "en", TaskIDs: ids,
		Batches: []ReviewPlanBatch{{BatchID: "batch", TaskIDs: ids, Base: sha("a"), TargetCommit: sha("b"), Requirements: noReviewRequirements()}}}
	testassert.NoErr(t, CreateReviewPlan(root, p))

	return p
}

func TestAdvanceRefusals(t *testing.T) {
	t.Parallel()
	english(t)
	root, id, _ := seedGateBoard(t, "advance-refusal", noReviewRequirements())
	registered, final := sha("b"), sha("c")
	advance := func(revision uint64, a ReviewAdvance) error {
		a.Deliveries = map[string]string{final: id}
		return AdvanceReviewBatch(root, ReviewBatchAdvance{BatchID: "batch", ExpectedRevision: revision, Advance: a})
	}

	requireRefusal(t, advance(9, ReviewAdvance{PreviousTarget: registered, Target: final, Reason: "member fix"}), "board.review_evidence_invalid", []string{"batch revision CAS conflict", "expected_revision is 9", "batch batch is at revision 1", "kander review aggregate"}, "target_commit")

	stale := sha("e")
	requireRefusal(t, advance(1, ReviewAdvance{PreviousTarget: stale, Target: final, Reason: "member fix"}), "board.review_evidence_invalid", []string{"batch target CAS conflict", "previous_target is " + stale, "batch batch has target_commit " + registered}, "expected_revision")
	requireRefusal(t, advance(1, ReviewAdvance{PreviousTarget: registered, Target: registered, Reason: " "}), "board.review_evidence_invalid", []string{"batch target invalid", "target " + registered + " equals previous_target", "reason must not be empty"}, "but batch batch has target_commit", "CAS")
	requireRefusal(t, advance(1, ReviewAdvance{PreviousTarget: registered, Target: "abc", Reason: "member fix"}), "board.review_evidence_invalid", []string{"batch target invalid", "target <invalid> is not a full commit SHA"}, "CAS")
	requireRefusal(t, AdvanceReviewBatch(root, ReviewBatchAdvance{BatchID: "missing-batch", ExpectedRevision: 1, Advance: ReviewAdvance{PreviousTarget: registered, Target: final, Reason: "member fix", Deliveries: map[string]string{final: id}}}), "board.review_evidence_invalid", []string{"missing batch: missing-batch"}, "CAS")
}

func TestRunAdvanceRefusal(t *testing.T) {
	t.Parallel()
	english(t)
	root, id, _ := seedGateBoard(t, "run-advance-refusal", archiveRequirements())
	first := gateRun(t, root, archiveInput([]string{id}, "first", "PMQA"), emptyFindings())
	next := archiveInput([]string{id}, "second", "PMQA")
	next.Commit, next.ReviewedCommit, next.PreviousRunID = sha("c"), first.Commit, first.RunID

	requireRefusal(t, testassert.ErrOf3(PrepareReviewRun(root, next, nil, nil, archiveOriginals(), "test")), "board.review_evidence_invalid", []string{"batch target CAS conflict", "batch batch has target_commit " + first.Commit, "this run reviews " + next.Commit, "no --advance-file"})

	stale, other := sha("e"), sha("d")
	requireRefusal(t, testassert.ErrOf3(PrepareReviewRun(root, next, nil, &ReviewAdvance{PreviousTarget: stale, Target: other, Reason: " ", Deliveries: map[string]string{other: id}}, archiveOriginals(), "test")), "board.review_evidence_invalid", []string{"previous_target is " + stale, "advance target " + other + " differs from the run commit " + next.Commit, "reason must not be empty"})
}

func TestPlanExtensionRefusals(t *testing.T) {
	t.Parallel()
	english(t)
	t.Run("only the revision", func(t *testing.T) {
		root := memBoard(t)
		p := openPlan(t, root, []string{gateCard(t, root, "extend-cas")})
		err := ExtendReviewPlan(root, ReviewPlanExtension{PlanID: p.PlanID, ExpectedRevision: 8, Seal: true, Author: "coordinator", Basis: "seal"})
		requireRefusal(t, err, "board.review_evidence_invalid", []string{"plan extension CAS/sealed conflict", "expected_revision is 8", "plan " + p.PlanID + " is at revision 1", "kander show --document reviews/plan.json"}, "is sealed", "Carrying Conclusions Forward")
	})
	t.Run("only the seal", func(t *testing.T) {
		root, id, p := seedGateBoard(t, "extend-sealed", noReviewRequirements())
		batch := ReviewPlanBatch{BatchID: "second", PreviousBatchID: "batch", TaskIDs: []string{id}, Base: sha("b"), TargetCommit: sha("c"), Requirements: noReviewRequirements()}
		err := ExtendReviewPlan(root, ReviewPlanExtension{PlanID: p.PlanID, ExpectedRevision: 1, Batch: &batch, Author: "coordinator", Basis: "more"})
		requireRefusal(t, err, "board.review_evidence_invalid", []string{"plan extension CAS/sealed conflict", "plan " + p.PlanID + " is sealed", "rebind_cycles", "release_obligation", "append-cycle-batch", "Next step: plan " + p.PlanID + " stays sealed", "send that batch again without seal", "new card", "Carrying Conclusions Forward"}, "expected_revision", "at revision", "kander show --document reviews/plan.json")
	})
	t.Run("a plan that is not there", func(t *testing.T) {
		root := memBoard(t)
		err := ExtendReviewPlan(root, ReviewPlanExtension{PlanID: "missing-plan", ExpectedRevision: 1, Seal: true, Author: "coordinator", Basis: "seal"})
		requireRefusal(t, err, "board.review_evidence_invalid", []string{"missing plan: missing-plan"}, "CAS")
	})
}

func TestSyncTargetRefusal(t *testing.T) {
	t.Parallel()
	english(t)
	root, _, p := seedGateBoard(t, "sync-refusal", noReviewRequirements())
	drifted, wrong := sha("c"), sha("d")
	driftBatchTarget(t, root, "batch", drifted)
	err := ExtendReviewPlan(root, ReviewPlanExtension{PlanID: p.PlanID, ExpectedRevision: 1, SyncTargets: map[string]string{"batch": wrong}, Author: "coordinator", Basis: "sync"})
	requireRefusal(t, err, "board.review_evidence_invalid", []string{"sync target CAS requires the current batch target", "sync_targets names " + wrong + " for batch batch", "target_commit is " + drifted, "plan_target and batch_target with kander review progress"})
}

func TestResolutionEntryRefusals(t *testing.T) {
	t.Parallel()
	english(t)
	root, id, p := seedGateBoard(t, "resolve-refusal", noReviewRequirements())
	resolve := func(plan string, revision uint64) error {
		x := ReviewPlanExtension{PlanID: plan, ExpectedRevision: revision, ResolveBatch: &ReviewBatchResolutionRequest{BatchID: "stray", CoveringBatchID: "batch"}}
		return WithTransaction(root, reviewScope([]string{id}, false), func(tx *Transaction) error {
			return testassert.ErrOf3(resolutionEntry(tx, x, func(ReviewPlan, batchResolutionFacts) error { return nil }))
		})
	}
	requireRefusal(t, resolve("missing-plan", 1), "board.review_evidence_invalid", []string{"missing plan: missing-plan"}, "CAS")
	requireRefusal(t, resolve(p.PlanID, 6), "board.review_evidence_invalid", []string{"plan extension CAS/sealed conflict", "expected_revision is 6", "plan " + p.PlanID + " is at revision 1"})
}

func TestDispositionPredecessorRefusal(t *testing.T) {
	t.Parallel()
	english(t)
	f := newRecordFixture(t, "PMQA")
	f.assign(t)
	testassert.NoErr(t, f.submit(t, f.recordOf("one", f.a, f.gate, "rejected")))

	two := f.recordOf("two", f.a, f.gate, "rejected")
	two.PreviousRecordID = "one"
	testassert.NoErr(t, f.submit(t, two))

	stale := f.recordOf("three", f.a, f.gate, "rejected")
	stale.PreviousRecordID = "one"
	requireRefusal(t, f.submit(t, stale), "board.review_evidence_invalid", []string{
		"disposition predecessor CAS conflict", "run " + f.run.RunID, "finding " + f.gate.ID, "task " + f.a, "ends at record two", "previous_record_id is one", "kander review aggregate",
	})
	fresh := f.recordOf("four", f.a, f.nonGate, "rejected")
	fresh.PreviousRecordID = "one"
	requireRefusal(t, f.submit(t, fresh), "board.review_evidence_invalid", []string{"ends at record \"\"", "previous_record_id is one"})
	requireRefusal(t, f.submit(t, f.recordOf("five", f.a, f.gate, "rejected")), "board.review_evidence_invalid", []string{"ends at record two", "previous_record_id is \"\""})
}

func TestRebindRequestRefusal(t *testing.T) {
	t.Parallel()
	english(t)
	root, id, p := seedGateBoard(t, "rebind-refusal", noReviewRequirements())
	err := ExtendReviewPlan(root, ReviewPlanExtension{PlanID: p.PlanID, ExpectedRevision: 1, RebindCycles: map[string]string{id: "stale-cycle"}, Author: "coordinator", Basis: "rebind"})
	requireRefusal(t, err, "board.review_evidence_invalid", []string{"cycle rebind CAS requires exactly all changed members", "did not change: " + id, "no member's cycle changed"}, "kander review progress <CWD> <task-id> and write")
}
