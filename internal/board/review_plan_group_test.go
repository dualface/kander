package board

import (
	"slices"
	"testing"

	"github.com/dualface/kander/v2/internal/testassert"
)

func planGroupCard(t *testing.T, root, slug, group string) string {
	t.Helper()
	id := gateCard(t, root, slug)
	testassert.NoErr(t, WithTransaction(root, LockScope{Tasks: []string{id}, ExclusiveBoard: true}, func(tx *Transaction) error {
		s, err := tx.Snapshot(id)
		if err != nil {
			return err
		}
		text, err := setMetadata(s.Text, FieldTaskGroup, group)
		if err != nil {
			return err
		}
		return tx.Put(id, "spec.md", text)
	}))

	return id
}

func TestCreateReviewPlanKeepsTheCallerPlan(t *testing.T) {
	t.Parallel()
	root := memBoard(t)
	zeta := gateCard(t, root, "zeta")
	p := ReviewPlan{Schema: 1, PlanID: "caller-plan", Author: "coordinator", Basis: "fixture", CWD: "/repo", TaskIDs: []string{zeta}, Batches: []ReviewPlanBatch{{BatchID: "caller-batch", TaskIDs: []string{zeta}, Base: sha("a"), TargetCommit: sha("b"), Requirements: noReviewRequirements()}}}
	testassert.NoErr(t, CreateReviewPlanWithTransaction(root, p, nil))

	want := []string{zeta}
	testassert.False(t, !slices.Equal(p.TaskIDs, want) || !slices.Equal(p.Batches[0].TaskIDs, want), "caller plan changed: task_ids %v, batch task_ids %v", p.TaskIDs, p.Batches[0].TaskIDs)

	recorded := readOwedPlan(t, root, p.PlanID)
	testassert.False(t, !slices.IsSorted(recorded.Batches[0].TaskIDs) || !slices.IsSorted(recorded.TaskIDs), "recorded plan not normalized: %+v", recorded)
}

func conflictPlan(planID, batchID string, base, target string, members ...string) ReviewPlan {
	requirements := map[string]string{"PMQA": "N/A: reason-token-pmqa", "Security": "N/A: reason-token-security"}
	return ReviewPlan{Schema: 1, PlanID: planID, Author: "author-token", Basis: "basis-token", CWD: "/cwd-token", TaskIDs: members, Batches: []ReviewPlanBatch{{BatchID: batchID, TaskIDs: members, Base: base, TargetCommit: target, Requirements: requirements}}}
}

func requirePlanIDConflict(t *testing.T, err error, parts ...string) {
	t.Helper()
	testassert.Err(t, err, "the plan was accepted")

	for _, part := range append(parts, "unique across the whole project") {
		testassert.Contains(t, err.Error(), part, "%q missing from %q", part, err)
	}
	for _, secret := range []string{"author-token", "basis-token", "/cwd-token", "reason-token", "N/A:"} {
		testassert.NotContains(t, err.Error(), secret, "%q written in %q", secret, err)
	}
}

func TestPlanIDConflictsNameTheHolderAndTheFields(t *testing.T) {
	t.Parallel()
	t.Run("a batch held by another plan with another binding", func(t *testing.T) {
		useEnglish(t)
		root := memBoard(t)
		first, second := gateCard(t, root, "conflict-first"), planGroupCard(t, root, "conflict-second", "")
		testassert.NoErr(t, CreateReviewPlan(root, conflictPlan("plan-one", "shared", sha("a"), sha("b"), first)))

		err := CreateReviewPlan(root, conflictPlan("plan-two", "shared", sha("a"), sha("c"), second))
		requirePlanIDConflict(t, err, "existing batch/plan mismatch", "batch shared", "plan plan-one (members: "+first+")", "differs from it in: target_commit, task_ids")
	})

	t.Run("a batch of a review run outside any plan", func(t *testing.T) {
		useEnglish(t)
		root := memBoard(t)
		id := gateCard(t, root, "conflict-stray")
		strayFinished(t, root, id, "stray")
		p := strayAdoptingPlan(id, "plan-adopt")
		p.Batches[0].TargetCommit = sha("d")
		err := CreateReviewPlan(root, p)
		requirePlanIDConflict(t, err, "existing batch/plan mismatch", "batch stray", "a review run outside any plan (members: "+id+")", "differs from it in: target_commit.")
	})

	t.Run("a batch that already belongs to a plan with the same binding", func(t *testing.T) {
		useEnglish(t)
		root := memBoard(t)
		holder, id := gateCard(t, root, "conflict-holder"), gateCard(t, root, "conflict-planned")

		planned := conflictPlan("plan-new", "planned", sha("a"), sha("b"), id)
		err := WithTransaction(root, reviewScope([]string{holder, id}, false), func(tx *Transaction) error {
			return tx.PutGroup(reviewControlGroup, reviewBatchName("planned"), reviewJSON(ReviewBatch{Schema: 1, BatchID: "planned", PlanID: "plan-old", TaskIDs: []string{id}, Base: sha("a"), TargetCommit: sha("b"), Requirements: planned.Batches[0].Requirements, ReportLanguage: "zh-CN", Revision: 1}))
		})
		testassert.NoErr(t, err)

		err = CreateReviewPlan(root, planned)
		requirePlanIDConflict(t, err, "batch already planned", "batch planned is already in plan plan-old (members: "+id+")")
	})

	t.Run("a plan ID with another content", func(t *testing.T) {
		useEnglish(t)
		root := memBoard(t)
		id := gateCard(t, root, "conflict-plan")
		testassert.NoErr(t, CreateReviewPlan(root, conflictPlan("plan-one", "first", sha("a"), sha("b"), id)))

		again := conflictPlan("plan-one", "second", sha("a"), sha("b"), id)
		again.Basis = "another-basis-token"
		err := CreateReviewPlan(root, again)
		requirePlanIDConflict(t, err, "immutable review plan conflict", "plan plan-one already exists (members: "+id+")", "differs from it in: basis, batches.")
	})

	t.Run("a member that already has a plan", func(t *testing.T) {
		useEnglish(t)
		root := memBoard(t)
		id := gateCard(t, root, "conflict-member")
		testassert.NoErr(t, CreateReviewPlan(root, conflictPlan("plan-one", "first", sha("a"), sha("b"), id)))

		err := CreateReviewPlan(root, conflictPlan("plan-two", "second", sha("a"), sha("b"), id))
		testassert.ErrContains(t, err, "execution already has a review plan: "+id+" (it belongs to plan plan-one)", "the member refusal does not name its plan")

		for _, secret := range []string{"author-token", "basis-token", "/cwd-token", "reason-token"} {
			testassert.NotContains(t, err.Error(), secret, "%q written in %q", secret, err)
		}
	})
}
