package board

import (
	"testing"

	"github.com/dualface/kander/v2/internal/testassert"
)

func TestScheduleGraphLazyWaitEdges(t *testing.T) {
	t.Parallel()
	root := memBoard(t)
	solo := makeReadyTodoCard(t, root, "solo", nil).Entry.TaskID
	tail := makeReadyTodoCard(t, root, "tail", func(text string) string {
		return setPrerequisites(text, solo)
	}).Entry.TaskID
	head := makeReadyTodoCard(t, root, "head", func(text string) string {
		return setHeaderField(text, FieldHandoffTo, tail)
	}).Entry.TaskID
	withReadTx(t, root, func(r *ReadTx) {
		g := r.NewScheduleGraph()
		chain, err := g.InspectHandoffChain(solo, HandoffBindingFact{}, "main")
		testassert.NoErr(t, err)
		testassert.Eq(t, chain.Role, HandoffRoleStandalone)
		testassert.True(t, g.waitEdges == nil)

		calls := 0
		resolve := g.resolveWait
		g.resolveWait = func(id string) (TaskDependencies, error) {
			calls++
			return resolve(id)
		}
		chain, err = g.InspectHandoffChain(head, HandoffBindingFact{}, "main")
		testassert.NoErr(t, err)
		testassert.DeepEq(t, chain.ExternalPrerequisites, []string{solo})
		testassert.Eq(t, calls, len(g.view.Entries))
		deps, err := g.ScheduleDependencies(tail)
		testassert.NoErr(t, err)
		testassert.DeepEq(t, deps, []string{solo})
		chain, err = g.InspectHandoffChain(tail, HandoffBindingFact{}, "main")
		testassert.NoErr(t, err)
		testassert.Eq(t, chain.HeadTaskID, head)
		testassert.Eq(t, calls, len(g.view.Entries))
	})
}

func TestScheduleGraphTemporaryWaitEdges(t *testing.T) {
	t.Parallel()
	root := memBoard(t)
	tail := makeReadyTodoCard(t, root, "tail", nil).Entry.TaskID
	external := makeReadyTodoCard(t, root, "external", func(text string) string {
		return setPrerequisites(text, tail)
	}).Entry.TaskID
	head := makeReadyTodoCard(t, root, "head", func(text string) string {
		return setPrerequisites(setHeaderField(text, FieldHandoffTo, tail), external)
	}).Entry.TaskID
	withReadTx(t, root, func(r *ReadTx) {
		indexed := r.NewScheduleGraph()
		_, err := indexed.ScheduleDependencies(head)
		requireBoardCode(t, err, "board.dependency_cycle")

		g := r.NewScheduleGraph()
		testassert.NoErr(t, g.ensureLoaded())
		delete(g.outgoing, head)
		delete(g.incoming, tail)
		for i := range 2 {
			_, err := g.InspectHandoffChain(head, HandoffBindingFact{}, "main")
			requireBoardCode(t, err, "board.dependency_cycle")
			if i == 0 {
				testassert.True(t, g.waitEdges == nil)
			}
			deps, err := g.ScheduleDependencies(head)
			testassert.NoErr(t, err)
			testassert.DeepEq(t, deps, []string{external})
			testassert.True(t, g.waitEdges != nil)
			testassert.Eq(t, g.outgoing[head], "")
			testassert.Eq(t, len(g.incoming[tail]), 0)
		}
	})
}
