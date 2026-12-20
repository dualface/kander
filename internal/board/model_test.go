package board

import (
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"
)

const modelDepthEnv = "KANDER_MODEL_DEPTH"

var (
	modelDefaultBounds = modelScenarioBounds{single: modelBounds{explore: 3, exit: 2}}
	modelFullBounds    = modelScenarioBounds{single: modelBounds{explore: 4, exit: 3}}
)

type modelScenarioBounds struct{ single modelBounds }

type modelSeed struct {
	name  string
	focus string
	steps []string
}

func modelOps() []modelOp {
	return slices.Concat(modelLifecycleOps(), modelReviewOps())
}

func modelSingleSeeds() []modelSeed {
	return []modelSeed{
		{name: "todo"},
		{name: "claimed", steps: []string{"H.claim"}},
		{name: "finding", steps: []string{"H.claim", "R.planRequired", "R.run", "R.assign"}},
		{name: "chained", steps: []string{"H.claim", "R.planChained"}},
		{name: "dropped-required", steps: []string{"H.claim", "R.planChainedRequired", "R.close", "R.dropRequired"}},
		{name: "unresolved", steps: []string{"L.begin", "X.write", "L.fail"}},
		{name: "close-failed", steps: []string{"L.begin", "L.closeFailed"}},
		{name: "two-roots", steps: []string{"H.claim", "R.planRequired", "R.run", "R.assign", "R.runClean"}},
		{name: "stray", steps: []string{"H.claim", "R.planRequired", "R.runClean", "R.assign", "R.close", "U.oldStrayRun"}},
		{name: "old-start", steps: []string{"U.oldStart"}},
		{name: "old-takeover", steps: []string{"U.oldStart", "U.oldTakeover"}},
		{name: "old-start-reclaim", steps: []string{"U.oldStart", "X.review", "U.oldReclaim"}},
	}
}

func modelModeBounds() modelScenarioBounds {
	if os.Getenv(modelDepthEnv) == "full" {
		return modelFullBounds
	}
	return modelDefaultBounds
}

func modelSearches(t *testing.T, bounds modelScenarioBounds, ops []modelOp) []modelRun {
	t.Helper()
	pool, err := startModelWorkerPool(t.Context(), modelWorkerCount())
	if err != nil {
		t.Fatal(err)
	}
	defer pool.close()
	single := modelInitial(t, false, 1)
	runs := []modelRun{modelExploreWithPool(t, "single", single, modelSingleSeeds(), bounds.single, ops, pool)}
	for _, r := range runs {
		t.Logf("%s: operations=%d members=%d explore=%d exit=%d states=%d expanded=%d dead=%d seconds=%.1f", r.name, r.operations, r.members, r.bounds.explore, r.bounds.exit, r.states, r.expanded, len(r.dead), r.elapsed.Seconds())
	}
	return runs
}

func modelVerdict(runs []modelRun, list []modelDeadEnd) []string {
	var failures []string
	hits := map[string]int{}
	for _, r := range runs {
		failures = append(failures, r.violations...)
		for _, n := range r.dead {
			id := modelClassify(list, n.diagnosis)
			if id == "" {
				failures = append(failures, fmt.Sprintf("unlisted dead end in %s\n  path: %s\n  state: %s\n  why: %s", r.name, strings.Join(n.trace, " -> "), n.key, n.diagnosis))
				continue
			}
			hits[id]++
		}
	}
	for _, entry := range list {
		if entry.class == modelReached && hits[entry.id] == 0 {
			failures = append(failures, entry.id+": the model no longer reaches this dead end; remove the row if the fix is deliberate (owner "+entry.owner+")")
		}
	}
	return failures
}

func TestModelCompositeStates(t *testing.T) {
	t.Parallel()
	if modelSubprocess(t, "TestModelCompositeStates") {
		return
	}
	runs := modelSearches(t, modelModeBounds(), modelOps())
	found := map[string][]*modelNode{}
	for _, r := range runs {
		for _, n := range r.dead {
			id := modelClassify(modelDeadEnds, n.diagnosis)
			found[id] = append(found[id], n)
		}
	}
	for _, id := range slices.Sorted(maps.Keys(found)) {
		first := found[id][0]
		t.Logf("%s: %d states; first: %s; %s", id, len(found[id]), strings.Join(first.trace, " -> "), first.diagnosis)
	}
	t.Logf("result digest: %s", modelDigest(runs, func(n *modelNode) string { return modelClassify(modelDeadEnds, n.diagnosis) }))
	for _, failure := range modelVerdict(runs, modelDeadEnds) {
		t.Error(failure)
	}
	for _, failure := range modelRowsAreNeeded(runs, modelDeadEnds) {
		t.Error(failure)
	}
}

func modelRowsAreNeeded(runs []modelRun, list []modelDeadEnd) []string {
	var failures []string
	for at, entry := range list {
		if entry.class != modelReached {
			continue
		}
		without := slices.Delete(slices.Clone(list), at, at+1)
		if !slices.ContainsFunc(modelVerdict(runs, without), func(f string) bool { return strings.HasPrefix(f, "unlisted dead end") }) {
			failures = append(failures, entry.id+": another row covers every state of this row; narrow one of them")
		}
	}
	return failures
}
