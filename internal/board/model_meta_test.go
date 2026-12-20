package board

import (
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/testassert"
)

func TestModelRegistriesAreComplete(t *testing.T) {
	t.Parallel()
	seen := map[string]bool{}
	for _, entry := range modelDeadEnds {
		testassert.CheckFalse(t, seen[entry.id], "%s listed twice", entry.id)

		seen[entry.id] = true
		switch entry.class {
		case modelReached:
			testassert.CheckNotNil(t, entry.covers, "%s: a model entry needs a state rule", entry.id)

		case modelDirected:
			package_, test, ok := strings.Cut(entry.proof, ":")
			testassert.CheckFalse(t, !ok || !modelTestExists(t, package_, test), "%s: directed test %q not found", entry.id, entry.proof)

		case modelOutside:
			testassert.CheckNotEq(t, entry.proof, "", "%s: an outside entry needs the reason no test reaches it", entry.id)

		default:
			t.Errorf("%s: unknown class %q", entry.id, entry.class)
		}
	}
	testassert.CheckEq(t, len(modelDeadEnds), 0, "the allow list must stay empty: %d rows", len(modelDeadEnds))

	var ids []string
	for _, inv := range modelInvariants {
		ids = append(ids, inv.id)
		testassert.CheckNotNil(t, inv.check, "%s: every invariant is enabled, so each needs a check", inv.id)
	}
	testassert.CheckTrue(t, slices.Equal(ids, []string{"I1", "I2", "I3", "I6", "I7", "I8", "I10", "I11", "I12"}), "invariant table %v", ids)
}

func modelTestExists(t *testing.T, relative, name string) bool {
	t.Helper()
	files, err := filepath.Glob(filepath.Join("..", "..", relative, "*_test.go"))
	testassert.NoErr(t, err)

	for _, file := range files {
		data, err := boardReadPathBytes(file)
		testassert.NoErr(t, err)

		if strings.Contains(string(data), "func "+name+"(t *testing.T)") {
			return true
		}
	}
	return false
}

func modelPoison() modelOp {
	return modelOp{name: "Z.poison", cli: "injected dead end", shared: true, narrows: []string{modelTailOp},
		guard: func(f *modelFacts, _ int) bool { return f.review.planned() },
		apply: func(w *modelWorld, _ *modelMember, _ *modelFacts) error {
			s, err := w.snapshot(w.members[0])
			if err != nil {
				return err
			}
			w.members[0].stranded = "injected"
			return boardWriteFile(filepath.Join(w.root, s.Entry.Path, "reviews", "plan.json"), []byte("{}\n"), 0o600)
		}}
}

func TestModelVerdictRejectsListDrift(t *testing.T) {
	t.Parallel()
	start := modelInitial(t, false, 1)

	seeds := []modelSeed{{name: "healthy", steps: []string{"H.claim", "R.planNA"}}}
	runs := []modelRun{modelExplore(t, "injected", start, seeds, modelBounds{explore: 1, exit: 1}, append(modelOps(), modelPoison()))}
	listed := []modelDeadEnd{{id: "DE-99", class: modelReached, covers: func(d modelDiagnosis) bool {
		return d.facts.world.members[0].stranded == "injected"
	}}}
	if failures := modelVerdict(runs, listed); len(failures) != 0 {
		t.Fatalf("the listed dead end failed the verdict: %v", failures)
	}
	if failures := modelVerdict(runs, nil); len(failures) == 0 || !strings.Contains(failures[0], "unlisted dead end") {
		t.Fatalf("a dead end removed from the list passed: %v", failures)
	}
	gone := append(slices.Clone(listed), modelDeadEnd{id: "DE-98", class: modelReached, covers: func(modelDiagnosis) bool { return false }})
	if failures := modelVerdict(runs, gone); len(failures) != 1 || !strings.Contains(failures[0], "no longer reaches") {
		t.Fatalf("a listed dead end that disappeared passed: %v", failures)
	}
	failures := modelVerdict(runs, nil)
	testassert.True(t, slices.ContainsFunc(failures, func(f string) bool {
		return strings.Contains(f, "unlisted dead end") && strings.Contains(f, "Z.poison")
	}), "an injected dead end passed: %v", failures)
	testassert.False(t, slices.ContainsFunc(failures, func(f string) bool {
		return strings.Contains(f, "unlisted dead end") && !strings.Contains(f, "Z.poison")
	}), "the injection damaged a state it did not reach: %v", failures)
}

func TestModelAdoptionNeedsConfirmedLiveness(t *testing.T) {
	t.Parallel()
	start := modelInitial(t, false, 1)
	s := &modelSearch{ops: modelOps(), index: map[string]int{}, scratch: t.TempDir()}
	unresolved := []string{"L.begin", "X.write", "L.fail"}
	for _, loss := range []string{"X.exit", "X.probeLost"} {
		t.Run(loss, func(t *testing.T) {
			w := modelWalk(t, s, start, append(slices.Clone(unresolved), loss)...)
			f, err := w.read()
			testassert.NoErr(t, err)
			testassert.False(t, w.members[0].adoptable() || !f.attempts[0].StartUnfinished(), "state %s", f.key())

			for _, op := range s.ops {
				testassert.False(t, op.name == "H.adopt" && op.guard(f, 0), "H.adopt is open without proof of the executor")
			}
			modelAllDone(t, modelWalk(t, s, w, "H.handoff", "F.done"))
		})
	}
}

func TestModelInvariantI7RejectsAdvanceOverOpenFinding(t *testing.T) {
	t.Parallel()
	run := modelRunFacts{id: "run", findings: []string{"PMQA-01"}, assigned: map[string][]string{"PMQA-01": {"card"}}}
	before := &modelFacts{review: modelReviewFacts{batches: []modelBatchFacts{{id: "batch", target: modelCommit(1), runs: []modelRunFacts{run}}}}}
	after := &modelFacts{review: modelReviewFacts{batches: []modelBatchFacts{{id: "batch", target: modelCommit(2), runs: []modelRunFacts{run}}}}}
	testassert.NotNil(t, modelCheckI7(before, after), "an advance over an undisposed finding passed")

	run.records = []ReviewDisposition{{FindingID: "PMQA-01", TaskID: "card"}}
	before.review.batches[0].runs[0] = run
	testassert.NoErr(t, modelCheckI7(before, after))
}

func TestModelDebtFollowsTheOperations(t *testing.T) {
	t.Parallel()
	start := modelInitial(t, false, 1)
	s := &modelSearch{ops: modelOps(), index: map[string]int{}, scratch: t.TempDir()}
	item := "dropped-review:" + start.members[0].id + "/PMQA"
	owed := func(w *modelWorld) []string {
		t.Helper()
		f, err := w.read()
		testassert.NoErr(t, err)

		return f.owed(0)
	}
	w := modelWalk(t, s, start, "H.claim", "R.planChainedRequired", "R.close", "R.dropRequired")
	if got := owed(w); !slices.Equal(got, []string{item}) {
		t.Fatalf("after a drop: %v", got)
	}
	modelRefuses(t, s, w, modelOwingOp)
	if got := owed(modelWalk(t, s, w, "R.cycleBatch", "R.runClean", "R.assign", "R.close")); len(got) != 0 {
		t.Fatalf("a closed required batch left %v", got)
	}
}

func TestModelDoneOwingFailsAGateThatStoppedAsking(t *testing.T) {
	t.Parallel()
	start := modelInitial(t, false, 1)
	s := &modelSearch{ops: modelOps(), index: map[string]int{}, scratch: t.TempDir()}
	w := modelWalk(t, s, start, "H.claim", "R.planChainedRequired", "R.close", "R.dropRequired")
	var broken modelViolation
	if err := w.doneOwing(w.members[0], []string{"recovery-review:other"}); !errors.As(err, &broken) {
		t.Fatalf("a refusal without the debt passed: %v", err)
	}
	before, err := w.read()
	testassert.NoErr(t, err)

	after := *before
	after.cards = slices.Clone(before.cards)
	after.cards[0].Entry.State = "done"
	testassert.NotNil(t, modelCheckI11(before, &after), "a card entered done owing a review")
}

func modelWalk(t *testing.T, s *modelSearch, w *modelWorld, steps ...string) *modelWorld {
	t.Helper()
	w, err := s.applySeed(w, modelSeed{steps: steps})
	testassert.NoErr(t, err)

	t.Cleanup(func() { closeTestStoreForRoot(w.root) })
	return w
}

func modelRefuses(t *testing.T, s *modelSearch, w *modelWorld, step string) {
	t.Helper()
	copied, err := s.applySeed(w, modelSeed{steps: []string{step}})
	if copied != nil {
		closeTestStoreForRoot(copied.root)
	}
	var infra modelInfraError
	testassert.False(t, err == nil || errors.As(err, &infra), "%s: want a refusal, got %v (%v)", step, err, copied != nil)
}

func modelAllDone(t *testing.T, w *modelWorld) {
	t.Helper()
	f, err := w.read()
	testassert.NoErr(t, err)

	for i, s := range f.cards {
		testassert.Eq(t, s.Entry.State, "done", "%s ended in %s", w.members[i].label, s.Entry.State)
	}
}

func TestModelFrozenExpandRunsRebind(t *testing.T) {
	t.Parallel()
	start := modelInitial(t, false, 1)
	s := &modelSearch{ops: modelOps(), index: map[string]int{}, scratch: t.TempDir()}
	w := modelWalk(t, s, start, "A:H.claim", "R.planNA", "A:X.review", "A:H.reclaimDecision")
	f, err := w.read()
	testassert.NoErr(t, err)
	testassert.True(t, f.rebindNeeded(0), "expected rebind fact after reclaim")
	testassert.NoErr(t, w.freeze())
	x := s.expand(&modelNode{world: w, facts: f}, false)
	testassert.NoErr(t, x.err)
	testassert.Eq(t, len(x.violations), 0, "unexpected violations: %v", x.violations)
	var rebound *modelFacts
	for _, ch := range x.children {
		if ch.op == "R.rebind" {
			rebound = ch.facts
		}
		if ch.world != nil {
			closeTestStoreForRoot(ch.world.root)
		}
	}
	testassert.NotNil(t, rebound, "R.rebind did not run on frozen expand")
	testassert.False(t, rebound.rebindNeeded(0), "rebind fact still set after R.rebind")
}
