package board

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/testassert"
)

type modelBounds struct {
	explore int
	exit    int
}

const modelBatchSize = 64

type modelEdge struct {
	op    string
	child int
	exit  bool
}

type modelNode struct {
	key       string
	world     *modelWorld
	facts     *modelFacts
	depth     int
	seed      string
	focus     string
	trace     []string
	edges     []modelEdge
	finished  bool
	narrow    []string
	tailed    bool
	expanded  bool
	diagnosis modelDiagnosis
}

type modelSearch struct {
	bounds     modelBounds
	ops        []modelOp
	nodes      []*modelNode
	index      map[string]int
	scratch    string
	nextWorld  atomic.Int64
	violations []string
	pool       *modelWorkerPool
	runID      int
}

type modelChild struct {
	op       string
	exit     bool
	finished bool
	narrow   []string
	key      string
	world    *modelWorld
	facts    *modelFacts
}

type modelExpansion struct {
	children   []modelChild
	violations []string
	err        error
}

func (s *modelSearch) worldRoot() string {
	return fmt.Sprintf("/mem-model/%s/w%d", s.scratch, s.nextWorld.Add(1))
}

func (s *modelSearch) goalReached(w *modelWorld, f *modelFacts) (bool, error) {
	delivered := false
	for _, card := range f.cards {
		if !modelTerminal(card.Entry.State) {
			return false, nil
		}
		delivered = delivered || card.Entry.State == "done"
	}
	if !delivered {
		return true, nil
	}
	c, err := w.clone(s.worldRoot())
	if err != nil {
		return false, err
	}
	defer closeTestStoreForRoot(c.root)
	err = c.reconcileAll()
	var infra modelInfraError
	if errors.As(err, &infra) {
		return false, err
	}
	return err == nil, nil
}

func (n *modelNode) wants(op modelOp, tailOnly bool) bool {
	if op.seedOnly || n.narrow != nil && !slices.Contains(n.narrow, op.name) {
		return false
	}
	if op.name == modelTailOp {
		return !n.tailed
	}
	return !tailOnly
}

func (s *modelSearch) expand(n *modelNode, tailOnly bool) (x modelExpansion) {
	for _, op := range s.ops {
		if !n.wants(op, tailOnly) {
			continue
		}
		targets := []int{-1}
		if !op.shared {
			targets = targets[:0]
			for i, m := range n.world.members {
				if n.focus == "" || n.focus == m.label || op.name == modelTailOp {
					targets = append(targets, i)
				}
			}
		}
		for _, i := range targets {
			if !op.guard(n.facts, i) {
				continue
			}
			c, err := n.world.clone(s.worldRoot())
			if err != nil {
				x.err = err
				return x
			}
			var m *modelMember
			name := op.name
			if i >= 0 {
				m = c.members[i]
				if len(c.members) > 1 {
					name = m.label + ":" + name
				}
			}
			if err = op.apply(c, m, n.facts); err != nil {
				closeTestStoreForRoot(c.root)
				var infra modelInfraError
				if errors.As(err, &infra) {
					x.err = fmt.Errorf("%s: %w", name, err)
					return x
				}
				var broken modelViolation
				if errors.As(err, &broken) {
					x.violations = append(x.violations, fmt.Sprintf("%s: %v", name, err))
				}
				continue
			}
			f, err := c.read()
			if err != nil {
				closeTestStoreForRoot(c.root)
				x.err = fmt.Errorf("%s: %w", name, err)
				return x
			}
			x.violations = append(x.violations, modelCheckInvariants(n.facts, f, name)...)
			key := f.key()
			child := modelChild{op: name, exit: !op.abandons, narrow: op.narrows, key: key, world: c, facts: f}

			if _, known := s.index[key]; known {
				closeTestStoreForRoot(c.root)
				child.world, child.facts = nil, nil
			} else {
				finished, err := s.goalReached(c, f)
				if err != nil {
					closeTestStoreForRoot(c.root)
					x.err = fmt.Errorf("%s: %w", name, err)
					return x
				}
				child.finished = finished
				if err := c.freeze(); err != nil {
					closeTestStoreForRoot(c.root)
					x.err = fmt.Errorf("%s: %w", name, err)
					return x
				}
			}
			x.children = append(x.children, child)
		}
	}
	return x
}

func (s *modelSearch) add(world *modelWorld, facts *modelFacts, key string, depth int, seed modelSeed, trace []string) int {
	s.nodes = append(s.nodes, &modelNode{key: key, world: world, facts: facts, depth: depth, seed: seed.name, focus: seed.focus, trace: trace})
	s.index[key] = len(s.nodes) - 1
	return len(s.nodes) - 1
}

func (s *modelSearch) expandAll(ids []int, tailOnly bool) ([]int, error) {
	var added []int
	for batch := range slices.Chunk(ids, modelBatchSize) {
		more, err := s.expandBatch(batch, tailOnly)
		if err != nil {
			return nil, err
		}
		added = append(added, more...)
	}
	return added, nil
}

func (s *modelSearch) expandBatch(ids []int, tailOnly bool) ([]int, error) {
	var results []modelExpansion
	if s.pool != nil {
		results = s.pool.expandBatch(s, ids, tailOnly)
	} else {
		results = make([]modelExpansion, len(ids))
		modelParallel(len(ids), func(at int) { results[at] = s.expand(s.nodes[ids[at]], tailOnly) })
	}
	var added, released []int
	var discarded []string
	for at, id := range ids {
		n, x := s.nodes[id], results[at]
		if x.err != nil {
			return nil, x.err
		}
		n.tailed = true
		n.expanded = n.expanded || !tailOnly
		s.violations = append(s.violations, x.violations...)
		for _, child := range x.children {
			known, seen := s.index[child.key]
			if seen {
				if child.world != nil {
					discarded = append(discarded, child.world.root)
				}
			} else {
				known = s.add(child.world, child.facts, child.key, n.depth+1, modelSeed{name: n.seed, focus: n.focus}, append(slices.Clone(n.trace), child.op))
				s.nodes[known].narrow, s.nodes[known].finished = child.narrow, child.finished
				added = append(added, known)
			}
			n.edges = append(n.edges, modelEdge{child.op, known, child.exit})
		}
		if n.expanded {
			released = append(released, id)
		}
	}
	s.release(released)
	for _, root := range discarded {
		closeTestStoreForRoot(root)
	}
	return added, nil
}

func (s *modelSearch) release(ids []int) {
	for _, id := range ids {
		n := s.nodes[id]
		if n.world != nil {
			closeTestStoreForRoot(n.world.root)
			n.world = nil
			n.facts = nil
		}
	}
}

func (s *modelSearch) run(seeds []modelSeed, start *modelWorld) error {
	level := []int{}
	for _, seed := range seeds {
		w, err := s.applySeed(start, seed)
		if err != nil {
			return fmt.Errorf("seed %s: %w", seed.name, err)
		}
		f, err := w.read()
		if err != nil {
			closeTestStoreForRoot(w.root)
			return err
		}
		key := f.key()
		if _, seen := s.index[key]; seen {
			closeTestStoreForRoot(w.root)
			continue
		}
		finished, err := s.goalReached(w, f)
		if err != nil {
			closeTestStoreForRoot(w.root)
			return err
		}
		if err := w.freeze(); err != nil {
			closeTestStoreForRoot(w.root)
			return err
		}
		id := s.add(w, f, key, 0, seed, w.trace)
		s.nodes[id].finished = finished
		level = append(level, id)
	}
	var err error
	for depth := 0; depth < s.bounds.explore; depth++ {
		if level, err = s.expandAll(level, false); err != nil {
			return err
		}
	}
	for {
		reach := s.demand()
		var tail, full, idle []int
		for id, n := range s.nodes {
			switch {
			case n.world == nil:
			case !reach[id]:
				idle = append(idle, id)
			case !n.tailed:
				tail = append(tail, id)
			case !n.expanded:
				full = append(full, id)
			}
		}
		s.release(idle)

		switch {
		case len(tail) > 0:
			_, err = s.expandBatch(tail[:min(len(tail), modelBatchSize)], true)
		case len(full) > 0:
			_, err = s.expandBatch(full[:min(len(full), modelBatchSize)], false)
		default:
			return nil
		}
		if err != nil {
			return err
		}
	}
}

func (s *modelSearch) demand() map[int]bool {
	distance := s.exitDistances()
	reach := map[int]bool{}
	var frontier []int
	for id, n := range s.nodes {
		if d, ok := distance[id]; n.depth <= s.bounds.explore && (!ok || d > s.bounds.exit) {
			reach[id] = true
			frontier = append(frontier, id)
		}
	}
	for hop := 1; hop < s.bounds.exit; hop++ {
		var next []int
		for _, id := range frontier {
			for _, e := range s.nodes[id].edges {
				if e.exit && !reach[e.child] {
					reach[e.child] = true
					next = append(next, e.child)
				}
			}
		}
		frontier = next
	}
	return reach
}

func modelParallel(count int, task func(int)) {
	work := make(chan int)
	var wg sync.WaitGroup
	for range min(runtime.GOMAXPROCS(0), 2) {
		wg.Go(func() {
			for at := range work {
				task(at)
			}
		})
	}
	for at := range count {
		work <- at
	}
	close(work)
	wg.Wait()
}

func (s *modelSearch) applySeed(start *modelWorld, seed modelSeed) (*modelWorld, error) {
	w, err := start.clone(s.worldRoot())
	if err != nil {
		return nil, err
	}
	for _, step := range seed.steps {
		name, label := step, ""
		if before, after, ok := strings.Cut(step, ":"); ok {
			label, name = before, after
		}
		f, err := w.read()
		if err != nil {
			return nil, err
		}
		i := -1
		for at, m := range w.members {
			if m.label == label || label == "" && !s.opShared(name) && at == 0 {
				i = at
				break
			}
		}
		op, ok := s.op(name)
		if !ok {
			return nil, fmt.Errorf("unknown operation %s", name)
		}
		if !op.guard(f, i) {
			return nil, fmt.Errorf("%s: guard refused", step)
		}
		var m *modelMember
		if i >= 0 {
			m = w.members[i]
		}
		if err = op.apply(w, m, f); err != nil {
			return nil, fmt.Errorf("%s: %w", step, err)
		}
		w.trace = append(w.trace, step)
	}
	return w, nil
}

func (s *modelSearch) op(name string) (modelOp, bool) {
	at := slices.IndexFunc(s.ops, func(op modelOp) bool { return op.name == name })
	if at < 0 {
		return modelOp{}, false
	}
	return s.ops[at], true
}

func (s *modelSearch) opShared(name string) bool { op, ok := s.op(name); return ok && op.shared }

func (s *modelSearch) exitDistances() map[int]int {
	reverse := make([][]int, len(s.nodes))
	for id, n := range s.nodes {
		for _, e := range n.edges {
			if e.exit {
				reverse[e.child] = append(reverse[e.child], id)
			}
		}
	}
	distance := map[int]int{}
	queue := []int{}
	for id, n := range s.nodes {
		if n.finished {
			distance[id] = 0
			queue = append(queue, id)
		}
	}
	for len(queue) > 0 {
		id := queue[0]
		queue = queue[1:]
		for _, parent := range reverse[id] {
			if _, seen := distance[parent]; !seen {
				distance[parent] = distance[id] + 1
				queue = append(queue, parent)
			}
		}
	}
	return distance
}

func (s *modelSearch) deadStates() []*modelNode {
	distance := s.exitDistances()
	var dead []*modelNode
	for id, n := range s.nodes {
		if n.depth > s.bounds.explore {
			continue
		}
		if d, ok := distance[id]; ok && d <= s.bounds.exit {
			continue
		}
		dead = append(dead, n)
	}
	slices.SortFunc(dead, func(a, b *modelNode) int { return strings.Compare(a.key, b.key) })
	return dead
}

type modelDiagnosis struct {
	facts  *modelFacts
	mirror string
	tails  []string
	final  string
}

func (d modelDiagnosis) String() string {
	return "reconcile=" + d.mirror + " | tails=" + strings.Join(d.tails, ", ") + " | final=" + d.final
}

func (d modelDiagnosis) has(text string) bool {
	return strings.Contains(d.mirror, text) || strings.Contains(d.final, text) || slices.ContainsFunc(d.tails, func(tail string) bool { return strings.Contains(tail, text) })
}

func (s *modelSearch) diagnose(start *modelWorld, n *modelNode) (d modelDiagnosis, err error) {
	w, err := s.applySeed(start, modelSeed{name: n.seed, steps: n.trace})
	if err != nil {
		return d, fmt.Errorf("replay %s: %w", strings.Join(n.trace, " -> "), err)
	}
	defer closeTestStoreForRoot(w.root)
	if d.facts, err = w.read(); err != nil {
		return d, err
	}
	var infra modelInfraError
	check := func(err error) (string, error) {
		if errors.As(err, &infra) {
			return "", err
		}
		return modelSummary(err), nil
	}
	if d.mirror, err = check(w.reconcileAll()); err != nil {
		return d, err
	}
	for _, m := range w.members {
		tail, err := check(w.finishMember(m))
		if err != nil {
			return d, err
		}
		d.tails = append(d.tails, tail)
	}
	d.final, err = check(w.reconcileAll())
	return d, err
}

type modelRun struct {
	name       string
	operations int
	members    int
	bounds     modelBounds
	states     int
	expanded   int
	dead       []*modelNode
	violations []string
	elapsed    time.Duration
}

func modelExplore(t *testing.T, name string, start *modelWorld, seeds []modelSeed, bounds modelBounds, ops []modelOp) modelRun {
	return modelExploreWithPool(t, name, start, seeds, bounds, ops, nil)
}

func modelExploreWithPool(t *testing.T, name string, start *modelWorld, seeds []modelSeed, bounds modelBounds, ops []modelOp, pool *modelWorkerPool) modelRun {
	t.Helper()
	testassert.NoErr(t, start.freeze())

	begin := time.Now()
	s := &modelSearch{bounds: bounds, ops: ops, index: map[string]int{}, scratch: fmt.Sprintf("%s-%d", name, memoryStoreSeq.Add(1)), pool: pool, runID: int(memoryStoreSeq.Add(1))}
	testassert.NoErr(t, s.run(seeds, start))

	r := modelRun{name: name, operations: len(ops), members: len(start.members), bounds: bounds, states: len(s.nodes), dead: s.deadStates(), violations: s.violations}
	failures := make([]error, len(r.dead))
	modelParallel(len(r.dead), func(at int) { r.dead[at].diagnosis, failures[at] = s.diagnose(start, r.dead[at]) })
	testassert.NoErr(t, errors.Join(failures...))

	for _, n := range s.nodes {
		if n.expanded {
			r.expanded++
		}
	}
	r.elapsed = time.Since(begin)
	return r
}

func modelDigest(runs []modelRun, classify func(*modelNode) string) string {
	h := sha256.New()
	for _, r := range runs {
		fmt.Fprintf(h, "%s %d %d\n", r.name, r.states, len(r.dead))
		for _, n := range r.dead {
			fmt.Fprintf(h, "%s %s\n", classify(n), n.key)
		}
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}
