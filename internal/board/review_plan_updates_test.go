package board

import (
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/statemachine/reviewplan"
	"github.com/dualface/kander/v2/internal/testassert"
)

// retargetWorld plans b1 (a..b) and b2 (b..c), both with every role N/A.
func retargetWorld(t *testing.T, slug string, sealed bool) (root, id string, p ReviewPlan) {
	t.Helper()
	root = tempBoard(t)
	id = gateCard(t, root, slug)
	p = ReviewPlan{Schema: 1, Sealed: sealed, PlanID: "plan-" + id, Author: "coordinator", Basis: "fixture", CWD: "/repo", ReportLanguage: "en", TaskIDs: []string{id}, Batches: []ReviewPlanBatch{
		{BatchID: "b1", TaskIDs: []string{id}, Base: sha("a"), TargetCommit: sha("b"), Requirements: noReviewRequirements()},
		{BatchID: "b2", PreviousBatchID: "b1", TaskIDs: []string{id}, Base: sha("b"), TargetCommit: sha("c"), Requirements: noReviewRequirements()},
	}}
	testassert.NoErr(t, CreateReviewPlan(root, p))
	stored, err := ReadReviewPlan(root, p.PlanID)
	testassert.NoErr(t, err)
	return root, id, stored
}

func retarget(root string, p ReviewPlan, batch string, r ReviewBatchRetarget) error {
	return ExtendReviewPlan(root, ReviewPlanExtension{PlanID: p.PlanID, ExpectedRevision: p.Revision, RetargetBatches: map[string]ReviewBatchRetarget{batch: r}, Author: "coordinator", Basis: "the target was written wrong"})
}

// untouched checks that a refused request changed no plan, batch, or copy.
func untouched(t *testing.T, root, id string, p ReviewPlan, batch string) {
	t.Helper()
	got, err := ReadReviewPlan(root, p.PlanID)
	testassert.NoErr(t, err)
	testassert.False(t, got.Revision != p.Revision || reviewJSON(got) != reviewJSON(p) || reviewJSON(readPlanCopy(t, root, id)) != reviewJSON(p), "plan changed: %+v", got)
	b, err := ReadReviewBatch(root, batch)
	testassert.NoErr(t, err)
	testassert.Eq(t, b.Revision, 1, "batch revision %d", b.Revision)
}

func TestRetargetCorrectsAnUnrunBatch(t *testing.T) {
	for _, sealed := range []bool{false, true} {
		t.Run(fmt.Sprintf("sealed=%v", sealed), func(t *testing.T) {
			root, id, p := retargetWorld(t, fmt.Sprintf("retarget-ok-%v", sealed), sealed)
			testassert.NoErr(t, retarget(root, p, "b2", ReviewBatchRetarget{PreviousBase: sha("b"), PreviousTarget: sha("c"), Base: sha("b"), Target: sha("d")}))
			got, err := ReadReviewPlan(root, p.PlanID)
			testassert.NoErr(t, err)
			testassert.False(t, got.Revision != p.Revision+1 || got.Sealed != sealed || got.Batches[1].TargetCommit != sha("d") || got.Batches[0].TargetCommit != sha("b"), "plan: %+v", got)
			testassert.Eq(t, reviewJSON(readPlanCopy(t, root, id)), reviewJSON(got), "card plan copy differs from the plan")
			b, err := ReadReviewBatch(root, "b2")
			testassert.False(t, err != nil || b.TargetCommit != sha("d") || b.Base != sha("b") || b.Revision != 2, "batch: %+v %v", b, err)
			var history struct {
				Previous   ReviewPlan          `json:"previous"`
				Request    ReviewPlanExtension `json:"request"`
				RecordedAt string              `json:"recorded_at"`
			}
			err = WithTransaction(root, reviewScope(nil, true), func(tx *Transaction) error {
				raw, ok, e := tx.ReadGroup(reviewControlGroup, fmt.Sprintf("plan-history/%s/%d.json", p.PlanID, got.Revision))
				testassert.False(t, e != nil || !ok, "plan history missing: %v", e)
				return DecodeReviewJSON(raw, &history)
			})
			testassert.NoErr(t, err)
			r := history.Request.RetargetBatches["b2"]
			testassert.False(t, history.Previous.Batches[1].TargetCommit != sha("c") || r.PreviousTarget != sha("c") || r.Target != sha("d") || history.Request.Author != "coordinator" || history.Request.Basis == "", "history: %+v", history)
			if problems := CheckReviewGate(root, []string{id}); len(problems) > 0 {
				t.Fatalf("%v", problems)
			}
		})
	}
}

func TestRetargetKeepsTheBatchChain(t *testing.T) {
	cases := []struct {
		name  string
		batch string
		r     ReviewBatchRetarget
	}{
		{"base differs from the predecessor target", "b2", ReviewBatchRetarget{PreviousBase: sha("b"), PreviousTarget: sha("c"), Base: sha("e"), Target: sha("d")}},
		{"target of a batch with a successor", "b1", ReviewBatchRetarget{PreviousBase: sha("a"), PreviousTarget: sha("b"), Base: sha("a"), Target: sha("e")}},
		{"stale previous target", "b2", ReviewBatchRetarget{PreviousBase: sha("b"), PreviousTarget: sha("d"), Base: sha("b"), Target: sha("e")}},
		{"stale previous base", "b2", ReviewBatchRetarget{PreviousBase: sha("e"), PreviousTarget: sha("c"), Base: sha("b"), Target: sha("d")}},
		{"nothing changes", "b2", ReviewBatchRetarget{PreviousBase: sha("b"), PreviousTarget: sha("c"), Base: sha("b"), Target: sha("c")}},
		{"short SHA", "b2", ReviewBatchRetarget{PreviousBase: sha("b"), PreviousTarget: sha("c"), Base: sha("b"), Target: "abc"}},
		{"unknown batch", "b9", ReviewBatchRetarget{PreviousBase: sha("b"), PreviousTarget: sha("c"), Base: sha("b"), Target: sha("d")}},
	}
	for i, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			root, id, p := retargetWorld(t, fmt.Sprintf("retarget-chain-%d", i), false)
			testassert.Err(t, retarget(root, p, c.batch, c.r), "accepted")
			untouched(t, root, id, p, "b1")
			untouched(t, root, id, p, "b2")
		})
	}
	t.Run("the base of a batch with a successor may change", func(t *testing.T) {
		root, _, p := retargetWorld(t, "retarget-first-base", false)
		testassert.NoErr(t, retarget(root, p, "b1", ReviewBatchRetarget{PreviousBase: sha("a"), PreviousTarget: sha("b"), Base: sha("e"), Target: sha("b")}))
		got, err := ReadReviewPlan(root, p.PlanID)
		testassert.False(t, err != nil || got.Batches[0].Base != sha("e") || got.Batches[1].Base != sha("b"), "%+v %v", got, err)
	})
}

func TestRetargetRefusesABatchThatHasEvidence(t *testing.T) {
	t.Run("run", func(t *testing.T) {
		root := tempBoard(t)
		id := gateCard(t, root, "retarget-run")
		gatePlan(t, root, []string{id}, archiveRequirements())
		gateRun(t, root, archiveInput([]string{id}, "first", "PMQA"), emptyFindings())
		p, err := ReadReviewPlan(root, "plan-"+id)
		testassert.NoErr(t, err)
		testassert.Err(t, retarget(root, p, "batch", ReviewBatchRetarget{PreviousBase: sha("a"), PreviousTarget: sha("b"), Base: sha("a"), Target: sha("c")}), "a batch with a run was retargeted")
		after, _ := ReadReviewPlan(root, p.PlanID)
		testassert.Eq(t, after.Revision, p.Revision, "plan changed")
	})
	t.Run("advance", func(t *testing.T) {
		root := tempBoard(t)
		id := gateCard(t, root, "retarget-advance")
		gatePlan(t, root, []string{id}, noReviewRequirements())
		testassert.NoErr(t, AdvanceReviewBatch(root, ReviewBatchAdvance{BatchID: "batch", ExpectedRevision: 1, Advance: ReviewAdvance{PreviousTarget: sha("b"), Target: sha("c"), Reason: "member fix", Deliveries: map[string]string{sha("c"): id}}}))
		p, err := ReadReviewPlan(root, "plan-"+id)
		testassert.NoErr(t, err)
		testassert.Err(t, retarget(root, p, "batch", ReviewBatchRetarget{PreviousBase: sha("a"), PreviousTarget: sha("c"), Base: sha("a"), Target: sha("d")}), "an advanced batch was retargeted")
	})
	t.Run("closure", func(t *testing.T) {
		root := tempBoard(t)
		id := gateCard(t, root, "retarget-closed")
		gatePlan(t, root, []string{id}, noReviewRequirements())
		testassert.NoErr(t, testassert.ErrOf(gateClose(t, root, map[string]ReviewRoleConclusion{})))
		p, err := ReadReviewPlan(root, "plan-"+id)
		testassert.NoErr(t, err)
		testassert.Err(t, retarget(root, p, "batch", ReviewBatchRetarget{PreviousBase: sha("a"), PreviousTarget: sha("b"), Base: sha("a"), Target: sha("d")}), "a closed batch was retargeted")
		if problems := CheckReviewGate(root, []string{id}); len(problems) > 0 {
			t.Fatalf("%v", problems)
		}
	})
}

func TestRetargetAfterAggregateInvalidatesTheOldView(t *testing.T) {
	root := tempBoard(t)
	id := gateCard(t, root, "retarget-aggregate")
	gatePlan(t, root, []string{id}, noReviewRequirements())
	old, err := PublishReviewDisposition(root, "batch")
	testassert.NoErr(t, err)
	p, err := ReadReviewPlan(root, "plan-"+id)
	testassert.NoErr(t, err)
	testassert.NoErr(t, retarget(root, p, "batch", ReviewBatchRetarget{PreviousBase: sha("a"), PreviousTarget: sha("b"), Base: sha("a"), Target: sha("d")}))
	view, err := ReadReviewBatchView(root, "batch")
	testassert.False(t, err != nil || view.Batch.TargetCommit != sha("d") || view.Batch.Revision != 2, "%+v %v", view.Batch, err)
	// The published copies carry the new target, so no copy keeps the old one.
	err = WithTransaction(root, reviewScope([]string{id}, true), func(tx *Transaction) error {
		raw, ok, e := tx.ReadGroup(reviewControlGroup, "dispositions/batch.json")
		testassert.False(t, e != nil || !ok, "aggregate view missing: %v", e)
		text, e := tx.Read(id, "reviews/batches/batch/disposition.json")
		if e != nil {
			return e
		}
		testassert.False(t, string(raw) != reviewJSON(view) || text != reviewJSON(view), "published views were not rewritten")
		return nil
	})
	testassert.NoErr(t, err)
	closeWith := func(v ReviewBatchView, hash string, revision uint64) error {
		r := ReviewCloseRequest{BatchID: "batch", ExpectedRevision: revision, ViewHash: hash, Author: "coordinator", Roles: map[string]ReviewRoleConclusion{}}
		edges, _, e := ReviewClosureEdges(v, r)
		if e != nil {
			return e
		}
		_, e = CloseReviewBatch(root, r, ReviewGitEvidence{CWD: "/repo", Head: v.Batch.TargetCommit, VerifiedAt: "2026-11-18T00:00:00Z", Edges: edges})
		return e
	}
	testassert.Err(t, closeWith(view, ReviewViewDigest(old), old.Batch.Revision), "the view hash from before the correction closed the batch")
	testassert.False(t, batchClosed(t, root), "closure written")
	fresh, err := PublishReviewDisposition(root, "batch")
	testassert.NoErr(t, err)
	testassert.NoErr(t, closeWith(fresh, ReviewViewDigest(fresh), fresh.Batch.Revision))
	if problems := CheckReviewGate(root, []string{id}); len(problems) > 0 {
		t.Fatalf("%v", problems)
	}
}

func TestRetargetExcludesTheOtherExtendOperations(t *testing.T) {
	root, _, p := retargetWorld(t, "retarget-exclusive", false)
	r := map[string]ReviewBatchRetarget{"b2": {PreviousBase: sha("b"), PreviousTarget: sha("c"), Base: sha("b"), Target: sha("d")}}
	for name, x := range map[string]ReviewPlanExtension{
		"seal":          {Seal: true},
		"drop":          {DropBatches: []string{"b2"}},
		"sync":          {SyncTargets: map[string]string{"b2": sha("c")}},
		"rebind":        {RebindCycles: map[string]string{"x": "y"}},
		"decision only": {Decision: "user-1"},
	} {
		x.PlanID, x.ExpectedRevision, x.RetargetBatches, x.Author, x.Basis = p.PlanID, p.Revision, r, "coordinator", "mixed"
		testassert.Err(t, ExtendReviewPlan(root, x), "%s combined with retarget_batches", name)
	}
	if got, _ := ReadReviewPlan(root, p.PlanID); got.Revision != p.Revision {
		t.Fatal("plan changed")
	}
	testassert.Err(t, ExtendReviewPlan(root, ReviewPlanExtension{PlanID: p.PlanID, ExpectedRevision: p.Revision + 1, RetargetBatches: r, Author: "coordinator", Basis: "stale plan"}), "stale plan revision accepted")
}

// A retarget refines the plan kernel's retarget event: the shape, the admission,
// and the correction of the batch at its position; a refused one leaves every
// projection as it was.
func TestRetargetRefinesKernel(t *testing.T) {
	root, id, p := retargetWorld(t, "retarget-kernel", true)
	ids := []string{id}
	refines(t, root, ids, kernelSteps{}, true, func() error {
		return retarget(root, p, "b1", ReviewBatchRetarget{PreviousBase: sha("a"), PreviousTarget: sha("b"), Base: sha("a"), Target: sha("e")})
	})
	refines(t, root, ids, kernelSteps{
		plan: extendSteps(reviewplan.Extend{Retarget: true}, reviewplan.Admit{Cas: true, OtherOp: true}, reviewplan.Retarget{At: 1, Cas: true, Binding: true, Chain: true, TargetKept: false}),
	}, false, func() error {
		return retarget(root, p, "b2", ReviewBatchRetarget{PreviousBase: sha("b"), PreviousTarget: sha("c"), Base: sha("b"), Target: sha("d")})
	})
}

// sealExits are the two states a started member leaves a plan by.
var sealExits = []string{"archived", "trash"}

func sealExit(t *testing.T, root, id, state string) {
	t.Helper()
	deadEndExit(t, root, id, state)
	testassert.True(t, testassert.OkOf(deadEndExclusion(t, root, id)), "%s has no member exclusion record after the move into %s", id, state)
}

// foundingWorld is an unsealed plan that names two started group cards from the
// start while its only batch names the first card, and that batch is closed.
func foundingWorld(t *testing.T, slug string) *membersWorld {
	t.Helper()
	useEnglish(t)
	root := tempBoard(t)
	w := &membersWorld{root: root, first: gateCard(t, root, slug+"-a"), second: gateCard(t, root, slug+"-b")}
	w.candidate = w.second
	p := ReviewPlan{Schema: 1, PlanID: "plan-" + slug, Author: "coordinator", Basis: "fixture", CWD: "/repo", TaskIDs: []string{w.first, w.second}, Batches: []ReviewPlanBatch{
		{BatchID: "first", TaskIDs: []string{w.first}, Base: sha("a"), TargetCommit: sha("b"), Requirements: noReviewRequirements()},
	}}
	testassert.NoErr(t, CreateReviewPlan(root, p))
	testassert.NoErr(t, testassert.ErrOf(deadEndClose(t, root, "first", map[string]ReviewRoleConclusion{}, nil)))
	w.plan.PlanID = p.PlanID
	w.refresh(t)
	return w
}

// addedWorld is the same plan, except the second card joined it by add_members.
func addedWorld(t *testing.T, slug string) *membersWorld {
	t.Helper()
	w := newMembersWorld(t, slug, false)
	testassert.NoErr(t, w.extend(ReviewPlanExtension{AddMembers: []string{w.second}}))
	w.refresh(t)
	return w
}

// historyFiles counts the plan-history records of the plan.
func historyFiles(t *testing.T, w *membersWorld) int {
	t.Helper()
	n := 0
	for revision := 0; revision < 16; revision++ {
		if _, ok := w.groupFile(t, fmt.Sprintf("plan-history/%s/%d.json", w.plan.PlanID, revision)); ok {
			n++
		}
	}
	return n
}

// requireSealedAndDone seals with a request of only the seal, then follows the
// remaining member to done.
func requireSealedAndDone(t *testing.T, w *membersWorld) {
	t.Helper()
	testassert.NoErr(t, w.extend(ReviewPlanExtension{Seal: true}), "seal")
	w.refresh(t)
	requireSealedPlanFinishes(t, w)
}

func requireSealedPlanFinishes(t *testing.T, w *membersWorld) {
	t.Helper()
	testassert.True(t, w.plan.Sealed, "plan is not sealed: %+v", w.plan)
	p, err := ReviewTaskProgress(w.root, w.first)
	testassert.NoErr(t, err)
	for _, item := range p.Pending {
		testassert.NotEq(t, item, "unsealed-plan", "progress still waits for the seal: %+v", p)
	}
	if problems := CheckReviewGate(w.root, []string{w.first}); len(problems) != 0 {
		t.Fatalf("%v", problems)
	}
	testassert.NoErr(t, deadEndDone(t, w.root, w.first), "move done")
}

func TestSealSkipsAnExcludedAddedMember(t *testing.T) {
	for _, state := range sealExits {
		t.Run(state, func(t *testing.T) {
			w := addedWorld(t, "seal-added-"+state)
			sealExit(t, w.root, w.second, state)
			requireSealedAndDone(t, w)
		})
	}
}

func TestSealSkipsAnExcludedFoundingMember(t *testing.T) {
	for _, state := range sealExits {
		t.Run(state, func(t *testing.T) {
			w := foundingWorld(t, "seal-founding-"+state)
			sealExit(t, w.root, w.second, state)
			requireSealedAndDone(t, w)
		})
	}
}

func TestBatchAndSealSkipAnExcludedMember(t *testing.T) {
	w := addedWorld(t, "seal-batch")
	sealExit(t, w.root, w.second, "archived")
	batch := ReviewPlanBatch{BatchID: "second", PreviousBatchID: "first", TaskIDs: []string{w.first}, Base: sha("b"), TargetCommit: sha("c"), Requirements: noReviewRequirements()}
	testassert.NoErr(t, w.extend(ReviewPlanExtension{Batch: &batch, Seal: true}), "batch and seal")
	w.refresh(t)
	testassert.NoErr(t, testassert.ErrOf(deadEndClose(t, w.root, "second", map[string]ReviewRoleConclusion{}, nil)))
	requireSealedPlanFinishes(t, w)
}

func TestSealStillWaitsForAnUnassignedMember(t *testing.T) {
	for name, build := range map[string]func(*testing.T, string) *membersWorld{"founding": foundingWorld, "added": addedWorld} {
		t.Run(name, func(t *testing.T) {
			w := build(t, "seal-waits-"+name)
			history := historyFiles(t, w)
			err := w.extend(ReviewPlanExtension{Seal: true})
			testassert.ErrContains(t, err, "seal requires every member assigned", "seal with an unassigned member")
			if got := readOwedPlan(t, w.root, w.plan.PlanID); got.Revision != w.plan.Revision || got.Sealed {
				t.Fatalf("plan after the refusal: %+v", got)
			}
			if got := historyFiles(t, w); got != history {
				t.Fatalf("plan-history holds %d files, was %d", got, history)
			}
		})
	}
}

func TestSealWaitsForAnUnassignedMemberBesideAnExcludedOne(t *testing.T) {
	useEnglish(t)
	root := tempBoard(t)
	w := &membersWorld{root: root, first: gateCard(t, root, "seal-mixed-a"), second: gateCard(t, root, "seal-mixed-b")}
	third := gateCard(t, root, "seal-mixed-c")
	w.candidate = third
	p := ReviewPlan{Schema: 1, PlanID: "plan-seal-mixed", Author: "coordinator", Basis: "fixture", CWD: "/repo", TaskIDs: []string{w.first, w.second, third}, Batches: []ReviewPlanBatch{
		{BatchID: "first", TaskIDs: []string{w.first}, Base: sha("a"), TargetCommit: sha("b"), Requirements: noReviewRequirements()},
	}}
	testassert.NoErr(t, CreateReviewPlan(root, p))
	testassert.NoErr(t, testassert.ErrOf(deadEndClose(t, root, "first", map[string]ReviewRoleConclusion{}, nil)))
	w.plan.PlanID = p.PlanID
	w.refresh(t)
	sealExit(t, root, w.second, "archived")
	err := w.extend(ReviewPlanExtension{Seal: true})
	testassert.ErrContains(t, err, "seal requires every member assigned", "seal with an unassigned member beside an excluded one")
	if got := readOwedPlan(t, root, w.plan.PlanID); got.Revision != w.plan.Revision || got.Sealed {
		t.Fatalf("plan after the refusal: %+v", got)
	}
}

// A member a batch named before it left was never exempt from the seal; the seal
// reads the same either way.
func TestSealAfterAnAssignedMemberLeaves(t *testing.T) {
	w := addedWorld(t, "seal-assigned")
	batch := ReviewPlanBatch{BatchID: "second", PreviousBatchID: "first", TaskIDs: []string{w.second}, Base: sha("b"), TargetCommit: sha("c"), Requirements: noReviewRequirements()}
	testassert.NoErr(t, w.extend(ReviewPlanExtension{Batch: &batch}))
	w.refresh(t)
	testassert.NoErr(t, testassert.ErrOf(deadEndClose(t, w.root, "second", map[string]ReviewRoleConclusion{}, nil)))
	sealExit(t, w.root, w.second, "archived")
	requireSealedAndDone(t, w)
}

func TestSealOfAStandaloneSingleMemberPlanIsUnchanged(t *testing.T) {
	useEnglish(t)
	root := tempBoard(t)
	s := transactionCard(t, root, "seal-standalone", false)
	id := s.Entry.TaskID
	text, err := setMetadata(readyText(s), FieldOwner, "codex")
	testassert.NoErr(t, err)
	testassert.NoErr(t, WithTransaction(root, LockScope{Tasks: []string{id}, ExclusiveBoard: true}, func(tx *Transaction) error {
		if err := tx.Put(id, "spec.md", text); err != nil {
			return err
		}
		return tx.Relocate(id, "working")
	}))
	p := ReviewPlan{Schema: 1, PlanID: "plan-seal-standalone", Author: "coordinator", Basis: "fixture", CWD: "/repo", TaskIDs: []string{id}, Batches: []ReviewPlanBatch{
		{BatchID: "first", TaskIDs: []string{id}, Base: sha("a"), TargetCommit: sha("b"), Requirements: noReviewRequirements()},
	}}
	testassert.NoErr(t, CreateReviewPlan(root, p))
	testassert.NoErr(t, testassert.ErrOf(deadEndClose(t, root, "first", map[string]ReviewRoleConclusion{}, nil)))
	testassert.NoErr(t, ExtendReviewPlan(root, ReviewPlanExtension{PlanID: p.PlanID, ExpectedRevision: readOwedPlan(t, root, p.PlanID).Revision, Seal: true, Author: "codex", Basis: "the only batch closed"}), "seal")
	testassert.True(t, readOwedPlan(t, root, p.PlanID).Sealed, "the plan is not sealed")
	testassert.NoErr(t, deadEndDone(t, root, id), "move done")
}

func readPlanCopy(t *testing.T, root, id string) ReviewPlan {
	t.Helper()
	var p ReviewPlan
	err := WithTransaction(root, reviewScope([]string{id}, true), func(tx *Transaction) error {
		text, e := tx.Read(id, "reviews/plan.json")
		if e != nil {
			return e
		}
		return json.Unmarshal([]byte(text), &p)
	})
	testassert.NoErr(t, err)
	return p
}

func driftBatchTarget(t *testing.T, root, batchID, target string) {
	t.Helper()
	err := WithTransaction(root, reviewScope(nil, false), func(tx *Transaction) error {
		var b ReviewBatch
		ok, e := readReviewJSON(tx, reviewBatchName(batchID), &b)
		if e != nil {
			return e
		}
		if !ok {
			return reviewError("missing batch")
		}
		b.TargetCommit = target
		b.Revision++
		return tx.PutGroup(reviewControlGroup, reviewBatchName(batchID), reviewJSON(b))
	})
	testassert.NoErr(t, err)
}

func TestAdvanceReviewBatchSyncsPlanTarget(t *testing.T) {
	root := tempBoard(t)
	id := gateCard(t, root, "advance-sync")
	gatePlan(t, root, []string{id}, noReviewRequirements())
	registered := strings.Repeat("b", 40)
	final := strings.Repeat("c", 40)
	testassert.NoErr(t, AdvanceReviewBatch(root, ReviewBatchAdvance{BatchID: "batch", ExpectedRevision: 1, Advance: ReviewAdvance{PreviousTarget: registered, Target: final, Reason: "member fix", Deliveries: map[string]string{final: id}}}))
	batch, err := ReadReviewBatch(root, "batch")
	testassert.False(t, err != nil || batch.TargetCommit != final, "%+v %v", batch, err)
	plan := readPlanCopy(t, root, id)
	testassert.False(t, plan.Batches[0].TargetCommit != final || plan.Revision != 2, "plan not synced: %+v", plan)
	var history struct {
		Previous ReviewPlan `json:"previous"`
	}
	err = WithTransaction(root, reviewScope(nil, true), func(tx *Transaction) error {
		raw, ok, e := tx.ReadGroup(reviewControlGroup, fmt.Sprintf("plan-history/%s/%d.json", plan.PlanID, plan.Revision))
		if e != nil {
			return e
		}
		if !ok {
			return reviewError("missing plan history")
		}
		return json.Unmarshal(raw, &history)
	})
	testassert.NoErr(t, err)
	if history.Previous.Batches[0].TargetCommit != registered {
		t.Fatalf("history lost old target: %+v", history.Previous.Batches[0])
	}
	progress, err := ReviewTaskProgress(root, id)
	testassert.False(t, err != nil || progress.Status != "pending", "%+v %v", progress, err)
	if problems := CheckReviewGate(root, []string{id}); len(problems) > 0 {
		t.Fatalf("%v", problems)
	}
}

func TestAdvanceFileSyncsPlannedBatchAndLeavesUnplannedAlone(t *testing.T) {
	t.Run("planned", func(t *testing.T) {
		root := tempBoard(t)
		id := gateCard(t, root, "advance-file-planned")
		gatePlan(t, root, []string{id}, archiveRequirements())
		first := gateRun(t, root, archiveInput([]string{id}, "first", "PMQA"), emptyFindings())
		next := archiveInput([]string{id}, "second", "PMQA")
		next.Commit = strings.Repeat("c", 40)
		next.ReviewedCommit = first.Commit
		next.PreviousRunID = first.RunID
		advance := &ReviewAdvance{PreviousTarget: first.Commit, Target: next.Commit, Reason: "member fix", Deliveries: map[string]string{next.Commit: id}}
		testassert.NoErr(t, testassert.ErrOf3(PrepareReviewRun(root, next, nil, advance, archiveOriginals(), "test")))
		plan := readPlanCopy(t, root, id)
		testassert.False(t, plan.Batches[0].TargetCommit != next.Commit || plan.Revision < 2, "planned advance-file did not sync: %+v", plan)
		testassert.NoErr(t, testassert.ErrOf(ReviewTaskProgress(root, id)))
		if problems := CheckReviewGate(root, []string{id}); len(problems) > 0 {
			t.Fatalf("%v", problems)
		}
	})
	t.Run("unplanned", func(t *testing.T) {
		root := tempBoard(t)
		id := archiveCard(t, root, "advance-file-unplanned")
		first := finalizedRun(t, root, archiveInput([]string{id}, "u1", "PMQA"))
		publishRun(t, root, first.RunID)
		next := archiveInput([]string{id}, "u2", "PMQA")
		next.Commit = strings.Repeat("c", 40)
		next.ReviewedCommit = first.Commit
		next.PreviousRunID = first.RunID
		advance := &ReviewAdvance{PreviousTarget: first.Commit, Target: next.Commit, Reason: "member fix", Deliveries: map[string]string{next.Commit: id}}
		testassert.NoErr(t, testassert.ErrOf3(PrepareReviewRun(root, next, nil, advance, archiveOriginals(), "test")))
		batch, err := ReadReviewBatch(root, "batch")
		testassert.False(t, err != nil || batch.PlanID != "" || batch.TargetCommit != next.Commit, "%+v %v", batch, err)
	})
}

func TestPlanTargetMismatchProgressCheckAndExtendSync(t *testing.T) {
	root := tempBoard(t)
	id := gateCard(t, root, "target-drift")
	gatePlan(t, root, []string{id}, noReviewRequirements())
	registered := strings.Repeat("b", 40)
	final := strings.Repeat("c", 40)
	driftBatchTarget(t, root, "batch", final)
	progress, err := ReviewTaskProgress(root, id)
	testassert.False(t, err == nil || progress.PlanTarget != registered || progress.BatchTarget != final, "%+v %v", progress, err)
	testassert.False(t, !strings.Contains(err.Error(), registered) || !strings.Contains(err.Error(), final), err)
	problems := CheckReviewGate(root, []string{id})
	testassert.False(t, len(problems) != 1 || !strings.Contains(problems[0].Message, registered) || !strings.Contains(problems[0].Message, final), "%v", problems)
	s := transactionSnapshot(t, root, id)
	summary := strings.Replace(s.Text, "## SUMMARY\n\n<FILL_IN>", "## SUMMARY\n\n完成", 1)
	updateSnapshot(t, root, s, summary)
	s = transactionSnapshot(t, root, id)
	testassert.ErrContains(t, testassert.ErrOf(MoveWithOptions(s.Entry, root, "done", MoveOptions{Result: "completed"})), registered, "move done ignored drift")
	next := strings.Repeat("d", 40)
	testassert.ErrContains(t, AdvanceReviewBatch(root, ReviewBatchAdvance{BatchID: "batch", ExpectedRevision: 2, Advance: ReviewAdvance{PreviousTarget: final, Target: next, Reason: "silent repair attempt", Deliveries: map[string]string{next: id}}}), registered, "drifted advance silently repaired plan")
	plan := readPlanCopy(t, root, id)
	testassert.NoErr(t, ExtendReviewPlan(root, ReviewPlanExtension{PlanID: plan.PlanID, ExpectedRevision: plan.Revision, SyncTargets: map[string]string{"batch": final}, Author: "coordinator", Basis: "align legacy plan target to runtime batch"}))
	plan = readPlanCopy(t, root, id)
	testassert.Eq(t, plan.Batches[0].TargetCommit, final, "%+v", plan)
	var history struct {
		Previous ReviewPlan `json:"previous"`
	}
	err = WithTransaction(root, reviewScope(nil, true), func(tx *Transaction) error {
		raw, ok, e := tx.ReadGroup(reviewControlGroup, fmt.Sprintf("plan-history/%s/%d.json", plan.PlanID, plan.Revision))
		if e != nil {
			return e
		}
		if !ok {
			return reviewError("missing plan history")
		}
		return json.Unmarshal(raw, &history)
	})
	testassert.NoErr(t, err)
	if history.Previous.Batches[0].TargetCommit != registered {
		t.Fatalf("history lost old target: %+v", history.Previous.Batches[0])
	}
	progress, err = ReviewTaskProgress(root, id)
	testassert.False(t, err != nil || progress.Status != "pending", "%+v %v", progress, err)
	if problems = CheckReviewGate(root, []string{id}); len(problems) > 0 {
		t.Fatalf("%v", problems)
	}
}

// A plan sync and its batch advance commit together at the uint64 boundary.
func TestReviewAdvanceAtRevisionCeiling(t *testing.T) {
	for _, tc := range []struct {
		name        string
		batch, plan uint64
	}{
		{"batch", math.MaxUint64 - 1, 10}, {"plan", 10, math.MaxUint64 - 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := tempBoard(t)
			id := gateCard(t, root, "advance-limit")
			gatePlan(t, root, []string{id}, noReviewRequirements())
			plan := readPlanCopy(t, root, id)
			batch, err := ReadReviewBatch(root, "batch")
			testassert.NoErr(t, err)
			plan.Revision, batch.Revision = tc.plan, tc.batch
			testassert.NoErr(t, WithTransaction(root, reviewScope([]string{id}, false), func(tx *Transaction) error {
				if e := putPlanCopies(tx, plan); e != nil {
					return e
				}
				if e := tx.PutGroup(reviewControlGroup, planName(plan.PlanID), reviewJSON(plan)); e != nil {
					return e
				}
				return tx.PutGroup(reviewControlGroup, reviewBatchName(batch.BatchID), reviewJSON(batch))
			}))
			advance := func(from ReviewBatch, target string) error {
				return AdvanceReviewBatch(root, ReviewBatchAdvance{BatchID: from.BatchID, ExpectedRevision: from.Revision,
					Advance: ReviewAdvance{PreviousTarget: from.TargetCommit, Target: target, Reason: "member fix", Deliveries: map[string]string{target: id}}})
			}
			cardRevision := transactionSnapshot(t, root, id).Revision
			testassert.NoErr(t, advance(batch, strings.Repeat("c", 40)))
			before, err := ReadReviewBatch(root, "batch")
			testassert.NoErr(t, err)
			beforePlan := readPlanCopy(t, root, id)
			testassert.Eq(t, transactionSnapshot(t, root, id).Revision, cardRevision+1, "plan copy should advance the card once")
			testassert.False(t, before.Revision != tc.batch+1 || beforePlan.Revision != tc.plan+1, "last accepted revisions: batch %d, plan %d", before.Revision, beforePlan.Revision)
			testassert.ErrContains(t, advance(before, strings.Repeat("d", 40)), "revision overflow", "advance beyond %s ceiling", tc.name)
			after, err := ReadReviewBatch(root, "batch")
			testassert.False(t, err != nil || !reflect.DeepEqual(before, after) || !reflect.DeepEqual(beforePlan, readPlanCopy(t, root, id)), "refusal changed review records: %v", err)
			if wrote := transactionSnapshot(t, root, id).Revision; wrote != cardRevision+1 {
				t.Fatalf("refused advance changed the card revision to %d", wrote)
			}
			central, err := ReadReviewPlan(root, beforePlan.PlanID)
			testassert.False(t, err != nil || !reflect.DeepEqual(beforePlan, central), "stored plan after refusal: %+v, %v", central, err)
		})
	}
}
