package board

import (
	"fmt"
	"path/filepath"
	"testing"

	"github.com/dualface/kander/v2/internal/testassert"
)

func BenchmarkScheduleGraph(b *testing.B) {
	store, err := OpenStore(filepath.Join(b.TempDir(), ProjectStoreFilename))
	testassert.NoErr(b, err)
	defer store.Close()
	const (
		solo = "20261227-solo-task"
		head = "20261227-head-task"
		tail = "20261227-tail-task"
	)
	history := func(i int) string { return fmt.Sprintf("20261227-history-%d-task", i) }
	testassert.NoErr(b, store.Write(b.Context(), func(tx *Tx) error {
		for i := range 747 {
			text := testCardSpec("History", "")
			if i%5 != 0 {
				text = setPrerequisites(text, history(i-1))
			}
			if err := tx.PutTaskRaw(history(i), "done", 1, "seed", true, text, "null"); err != nil {
				return err
			}
		}
		for id, text := range map[string]string{
			solo: testCardSpec("Standalone", ""),
			head: setHeaderField(testCardSpec("Head", ""), FieldHandoffTo, tail),
			tail: setPrerequisites(testCardSpec("Tail", ""), history(0)),
		} {
			if err := tx.PutTaskRaw(id, "todo", 1, "seed", true, text, "null"); err != nil {
				return err
			}
		}
		return nil
	}))
	for _, id := range []string{solo, head} {
		b.Run(id, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				err := store.Read(b.Context(), func(r *ReadTx) error {
					_, err := InspectHandoffChain(r, id, HandoffBindingFact{}, "main")
					return err
				})
				testassert.NoErr(b, err)
			}
		})
	}
	b.Run("reuse", func(b *testing.B) {
		b.ReportAllocs()
		testassert.NoErr(b, store.Read(b.Context(), func(r *ReadTx) error {
			g := r.NewScheduleGraph()
			if _, err := g.InspectHandoffChain(head, HandoffBindingFact{}, "main"); err != nil {
				return err
			}
			for b.Loop() {
				if _, err := g.InspectHandoffChain(head, HandoffBindingFact{}, "main"); err != nil {
					return err
				}
				if _, err := g.ScheduleDependencies(tail); err != nil {
					return err
				}
			}
			return nil
		}))
	})
}
